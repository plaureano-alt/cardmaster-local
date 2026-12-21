package localengine

import (
	"errors"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/live"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

type connection struct {
	conn     *ws.Conn
	room     *hub.Room
	seat     *hub.Seat
	watching *live.Session
	taken    bool
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
	}
	c, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = c.Close()
		return
	}
	s.sockets[c] = true
	s.mu.Unlock()
	state := &connection{conn: c}
	defer func() {
		if state.watching != nil {
			state.watching.RemoveObserver(c)
		}
		if state.room != nil && state.seat != nil {
			state.room.DetachConnection(state.seat, c)
		}
		_ = c.Close()
		s.mu.Lock()
		delete(s.sockets, c)
		s.mu.Unlock()
	}()
	for {
		op, data, err := c.ReadMessage()
		if err != nil || op == ws.OpClose {
			return
		}
		msg, err := protocol.Decode(data)
		if err != nil {
			fail(c, protocol.ErrCodeUnknownType)
			if errors.Is(err, protocol.ErrVersion) {
				return
			}
			continue
		}
		if _, ok := msg.(*protocol.ReqLeaderboard); ok {
			s.dispatch(state, msg)
			continue
		}
		if state.room != nil && state.seat != nil {
			state.room.LockLobby()
			used := state.room.UseConnection(state.seat, c, func() { s.dispatch(state, msg) })
			state.room.UnlockLobby()
			if !used {
				fail(c, protocol.ErrCodeSeatTaken)
			}
		} else {
			s.dispatch(state, msg)
		}
	}
}

func send(c *ws.Conn, msg any) {
	if data, err := protocol.Encode(msg); err == nil {
		_ = c.WriteText(data)
	}
}

func fail(c *ws.Conn, code string) { send(c, protocol.Error{Code: code}) }

func failErr(c *ws.Conn, err error) {
	code := hub.ErrorCode(err)
	if code == "" {
		code = protocol.ErrCodeIllegal
	}
	fail(c, code)
}

func knownGame(game string) bool { return game == "king" || game == "sueca" || game == "bridge" }

func (s *Server) session(code string) *live.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[code]
}

func (s *Server) retireRoom(code string) {
	_ = s.hub.Delete(code)
	s.mu.Lock()
	delete(s.sessions, code)
	s.mu.Unlock()
}

// The caller holds the lobby fence, so a new occupation cannot race retirement.
func (s *Server) retireIfUnowned(room *hub.Room) {
	for i := 0; i < room.SeatCount(); i++ {
		if room.SeatHasOwner(i) {
			return
		}
	}
	s.retireRoom(room.Code)
}

func (s *Server) OnRoomEvent(code, eventType string, payload any) {
	sess := s.session(code)
	if sess == nil {
		return
	}
	switch eventType {
	case protocol.TSeatState:
		state, ok := payload.(protocol.SeatState)
		if !ok {
			return
		}
		switch state.State {
		case hub.SeatConnected:
			_ = sess.ClaimSeat(state.Seat)
		case hub.SeatBot, hub.SeatGone:
			_ = sess.ReleaseSeat(state.Seat)
		}
	case protocol.TSeatRescued:
		s.launch(func() {
			if sess.FillBots() == nil {
				s.drive(sess)
			}
		})
	case protocol.TRoom:
		if info, ok := payload.(protocol.Room); ok {
			sess.ForwardRoomToObservers(info)
		}
	}
}

func (s *Server) dispatch(c *connection, msg any) {
	switch m := msg.(type) {
	case *protocol.ReqLeaderboard:
		game := m.Game
		if game == "" {
			game = "king"
		}
		if !knownGame(game) {
			fail(c.conn, protocol.ErrCodeUnknownType)
			return
		}
		call := s.startTopRefresh(game)
		timer := time.NewTimer(3 * time.Second)
		var fresh *protocol.Leaderboard
		select {
		case <-call.done:
			if call.err == nil {
				fresh = &call.board
			}
		case <-timer.C:
		case <-s.ctx.Done():
		}
		timer.Stop()
		s.cacheMu.RLock()
		board := s.cache.Top10[game]
		s.cacheMu.RUnlock()
		if fresh != nil {
			board = *fresh
		}
		board.Rows = append([]protocol.LeaderboardEntry{}, board.Rows...)
		board.Game = game
		send(c.conn, board)
	case *protocol.RoomList:
		rows := []protocol.RoomSummary{}
		cursors := []string{}
		for _, room := range s.hub.RoomsNewestFirst() {
			if row, cursor, ok := room.WaitingSummary(); ok {
				if sess := s.session(room.Code); sess != nil {
					info := room.Info()
					if info.Host != nil {
						row.Host = sess.Nick(*info.Host)
					}
				}
				rows = append(rows, row)
				cursors = append(cursors, cursor)
			}
		}
		limit := 20
		if m.Limit != nil {
			limit = *m.Limit
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 50 {
			limit = 50
		}
		offset := 0
		for i, cursor := range cursors {
			if cursor == m.After && m.After != "" {
				offset = i + 1
				break
			}
		}
		end := offset + limit
		if end > len(rows) {
			end = len(rows)
		}
		page := protocol.Rooms{Rooms: rows[offset:end]}
		if end < len(rows) {
			page.Next = cursors[end-1]
		}
		send(c.conn, page)
	case *protocol.RoomCreate:
		if c.taken || c.watching != nil {
			fail(c.conn, protocol.ErrCodeAlreadyInRoom)
			return
		}
		if !knownGame(m.Game) {
			fail(c.conn, protocol.ErrCodeUnknownType)
			return
		}
		room, err := s.hub.Create(m.Game)
		if err != nil {
			failErr(c.conn, err)
			return
		}
		name := ""
		if m.Name != nil {
			name = live.SanitizeRoomName(*m.Name)
		}
		if err = room.ConfigureLobby(live.Seats, name, m.Private, m.Bots, m.SeatPlan...); err != nil {
			s.retireRoom(room.Code)
			failErr(c.conn, err)
			return
		}
		sess := live.NewWithSource(room, rand.NewSource(time.Now().UnixNano()))
		sess.DelegateRescueDrive()
		s.mu.Lock()
		s.sessions[room.Code] = sess
		s.mu.Unlock()
		if !s.bind(c, room, sess, m.Nick) {
			s.retireRoom(room.Code)
		}
	case *protocol.Join:
		if c.taken || c.watching != nil {
			fail(c.conn, protocol.ErrCodeAlreadyInRoom)
			return
		}
		room, err := s.hub.Room(m.Code)
		if err != nil {
			failErr(c.conn, err)
			return
		}
		s.bind(c, room, s.session(room.Code), m.Nick)
	case *protocol.Resume:
		if c.taken || c.watching != nil {
			fail(c.conn, protocol.ErrCodeAlreadyInRoom)
			return
		}
		room, err := s.hub.Room(m.Code)
		if err != nil {
			failErr(c.conn, err)
			return
		}
		seat, err := room.Resume(m.Token, c.conn)
		if err != nil {
			failErr(c.conn, err)
			return
		}
		c.room, c.seat, c.taken = room, seat, true
		if sess := s.session(room.Code); sess != nil {
			_ = sess.ClaimSeat(seat.Index)
			_ = sess.SendStates()
			_ = sess.ReplayEndgame(seat.Index)
		}
	case *protocol.Observe:
		if c.taken || c.watching != nil {
			fail(c.conn, protocol.ErrCodeAlreadyInRoom)
			return
		}
		room, err := s.hub.Room(m.Code)
		if err != nil {
			failErr(c.conn, err)
			return
		}
		sess := s.session(room.Code)
		if sess == nil {
			fail(c.conn, protocol.ErrCodeIllegal)
			return
		}
		_ = room.PublishRoom(func(info protocol.Room) error {
			sess.AddObserver(c.conn)
			c.watching = sess
			info.Names = sess.Names()
			send(c.conn, info)
			return nil
		})
	default:
		s.dispatchBound(c, msg)
	}
}

func (s *Server) bind(c *connection, room *hub.Room, sess *live.Session, nick string) bool {
	if sess == nil {
		fail(c.conn, protocol.ErrCodeIllegal)
		return false
	}
	room.LockLobby()
	defer room.UnlockLobby()
	seat, _, err := room.Join(live.Seats, c.conn)
	if err != nil {
		failErr(c.conn, err)
		return false
	}
	c.room, c.seat, c.taken = room, seat, true
	_ = sess.ClaimSeat(seat.Index)
	_, _ = sess.SetNick(seat.Index, nick)
	_ = room.SendToSeat(seat.Index, sess.StateFor(seat.Index))
	return true
}

func (s *Server) dispatchBound(c *connection, msg any) {
	if c.room == nil || c.seat == nil {
		fail(c.conn, protocol.ErrCodeIllegal)
		return
	}
	sess := s.session(c.room.Code)
	if sess == nil {
		fail(c.conn, protocol.ErrCodeIllegal)
		return
	}
	seat := c.seat.Index
	var err error
	switch m := msg.(type) {
	case *protocol.RoomRename:
		err = c.room.Rename(seat, live.SanitizeRoomName(m.Name))
		if err == nil {
			err = sess.SendRoom()
		}
	case *protocol.RoomVisibility:
		err = c.room.SetPrivate(seat, m.Private)
		if err == nil {
			err = sess.SendRoom()
		}
	case *protocol.SeatMode:
		err = c.room.SetSeatMode(seat, m.Seat, m.Mode, m.Difficulty)
		if err == nil {
			err = sess.SendRoom()
		}
	case *protocol.SetNick:
		if sess.Phase() != live.PhaseLobby {
			fail(c.conn, protocol.ErrCodePhasePlaying)
			return
		}
		_, err = sess.SetNick(seat, m.Nick)
	case *protocol.RoomStart:
		fill := m.FillBots == nil || *m.FillBots
		err = c.room.StartLobby(seat, fill)
		if err == nil {
			tiers := make([]string, live.Seats)
			for _, info := range c.room.Info().Seats {
				if info.I >= 0 && info.I < len(tiers) {
					tiers[info.I] = info.Difficulty
				}
			}
			sess.UseBotTiers(tiers)
			_ = sess.SendRoom()
			err = sess.BeginRandom()
			if err == nil {
				s.launch(func() { s.drive(sess) })
			}
		}
	case *protocol.Action:
		err = sess.HandleAction(seat, m.Move)
		if err == nil && sess.Phase() == live.PhaseHandEnd {
			s.launch(func() { s.drive(sess) })
		}
	case *protocol.Leave:
		err = c.room.Leave(c.seat)
		if err == nil {
			if c.room.SeatState(seat) == hub.SeatBot {
				send(c.conn, protocol.SeatRescued{Seat: seat, Reason: protocol.RescueLeft})
			}
			s.retireIfUnowned(c.room)
		}
	case *protocol.ReqScoresheet:
		err = sess.SendScoresheet()
	case *protocol.RematchAnswer:
		err = sess.HandleRematch(seat, m.Accept)
		if err == nil && sess.GameClosed() {
			s.retireRoom(c.room.Code)
		} else if err == nil {
			s.launch(func() { s.drive(sess) })
		}
	case *protocol.PresentationDone:
		sess.AcknowledgePresentation(m.Turn)
	default:
		fail(c.conn, protocol.ErrCodeUnknownType)
		return
	}
	if err != nil {
		failErr(c.conn, err)
	}
}

func (s *Server) drive(sess *live.Session) {
	for s.ctx.Err() == nil {
		if s.session(sess.Room().Code) != sess {
			return
		}
		if sess.Phase() == live.PhaseHandEnd {
			if err := sess.PlayNextHand(); err != nil {
				return
			}
		}
		if err := sess.Drive(); err != nil || sess.Phase() != live.PhaseHandEnd {
			return
		}
	}
}
