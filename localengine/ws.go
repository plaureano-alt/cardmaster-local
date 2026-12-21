package localengine

import (
	"errors"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/live"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

type connection struct {
	conn        *ws.Conn
	room        *hub.Room
	seat        *hub.Seat
	watching    *live.Session // writes and cross-goroutine reads hold Server.mu
	taken       bool
	boards      [3]atomic.Bool
	boardWrites [3]sync.Mutex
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
	state := &connection{conn: c}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = c.Close()
		return
	}
	s.sockets[c] = state
	s.mu.Unlock()
	done := make(chan struct{})
	defer func() {
		close(done)
		if state.watching != nil {
			room := state.watching.Room()
			room.LockLobby()
			state.watching.RemoveObserver(c)
			if s.activeSession(room) == state.watching &&
				state.watching.Observers() == 0 && !room.HasReturningOwner() {
				s.retireRoomLocked(room)
			}
			room.UnlockLobby()
		}
		if state.room != nil && state.seat != nil {
			state.room.LockLobby()
			if s.activeSession(state.room) != nil {
				state.room.DetachConnection(state.seat, c)
			}
			state.room.UnlockLobby()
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
		if request, ok := msg.(*protocol.ReqLeaderboard); ok {
			game := request.Game
			if game == "" {
				game = "king"
			}
			index := -1
			switch game {
			case "king":
				index = 0
			case "sueca":
				index = 1
			case "bridge":
				index = 2
			}
			if index < 0 {
				fail(c, protocol.ErrCodeUnknownType)
				continue
			}
			slot := &state.boards[index]
			if !slot.CompareAndSwap(false, true) {
				continue
			}
			if !s.launch(func() {
				board, ok := s.leaderboardForReply(game, done)
				// Keep at most one following worker waiting on a slow socket.
				state.boardWrites[index].Lock()
				defer state.boardWrites[index].Unlock()
				slot.Store(false)
				if ok {
					select {
					case <-done:
					case <-s.ctx.Done():
					default:
						send(c, board)
					}
				}
			}) {
				slot.Store(false)
			}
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

func (s *Server) leaderboardForReply(game string, done <-chan struct{}) (protocol.Leaderboard, bool) {
	select {
	case <-done:
		return protocol.Leaderboard{}, false
	case <-s.ctx.Done():
		return protocol.Leaderboard{}, false
	default:
	}
	call := s.startTopRefresh(game)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	var fresh *protocol.Leaderboard
	select {
	case <-call.done:
		if call.err == nil {
			fresh = &call.board
		}
	case <-timer.C:
	case <-done:
		return protocol.Leaderboard{}, false
	case <-s.ctx.Done():
		return protocol.Leaderboard{}, false
	}
	s.cacheMu.RLock()
	board := s.cache.Top10[game]
	s.cacheMu.RUnlock()
	if fresh != nil {
		board = *fresh
	}
	board.Rows = append([]protocol.LeaderboardEntry{}, board.Rows...)
	board.Game = game
	return board, true
}

func (s *Server) session(code string) *live.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[code]
}

func (s *Server) activeRoomCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func (s *Server) retireRoom(code string) {
	room, err := s.hub.Room(code)
	if err == nil {
		room.LockLobby()
		defer room.UnlockLobby()
		s.retireRoomLocked(room)
		return
	}
	s.mu.Lock()
	delete(s.drivers, s.sessions[code])
	delete(s.sessions, code)
	delete(s.tvRooms, code)
	s.mu.Unlock()
}

func (s *Server) retireRoomLocked(room *hub.Room) {
	s.mu.Lock()
	delete(s.drivers, s.sessions[room.Code])
	delete(s.sessions, room.Code)
	delete(s.tvRooms, room.Code)
	s.mu.Unlock()
	_ = s.hub.Delete(room.Code)
}

// The caller holds the room's lobby fence through the subsequent operation.
func (s *Server) activeSession(room *hub.Room) *live.Session {
	current, err := s.hub.Room(room.Code)
	if err != nil || current != room {
		return nil
	}
	sess := s.session(room.Code)
	if sess == nil || sess.Room() != room {
		return nil
	}
	return sess
}

// The caller holds the lobby fence, so a new occupation cannot race retirement.
func (s *Server) retireIfUnowned(room *hub.Room) {
	if room.HasReturningOwner() {
		return
	}
	if sess := s.activeSession(room); sess != nil && sess.Observers() > 0 {
		return
	}
	s.retireRoomLocked(room)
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
		case hub.SeatDisconnected:
			// A failed socket write can stop a running bot step; retry once
			// the seat's transport has actually been detached.
			if sess.HandIndex() >= 0 {
				s.launch(func() { s.driveAsync(sess) })
			}
		case hub.SeatBot, hub.SeatGone:
			_ = sess.ReleaseSeat(state.Seat)
		}
	case protocol.TSeatRescued:
		s.launch(func() { s.driveAsync(sess) })
	case protocol.TRoom:
		if info, ok := payload.(protocol.Room); ok {
			sess.ForwardRoomToObservers(info)
		}
	}
}

func (s *Server) dispatch(c *connection, msg any) {
	switch m := msg.(type) {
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
		if s.closed {
			s.mu.Unlock()
			s.retireRoom(room.Code)
			return
		}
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
		s.resume(c, room, m.Token)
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
		s.observe(c, room)
	default:
		s.dispatchBound(c, msg)
	}
}

func (s *Server) bind(c *connection, room *hub.Room, sess *live.Session, nick string) bool {
	if sess == nil {
		failErr(c.conn, hub.ErrNoRoom)
		return false
	}
	room.LockLobby()
	defer room.UnlockLobby()
	if s.activeSession(room) != sess {
		failErr(c.conn, hub.ErrNoRoom)
		return false
	}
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

func (s *Server) resume(c *connection, room *hub.Room, token string) {
	room.LockLobby()
	defer room.UnlockLobby()
	sess := s.activeSession(room)
	if sess == nil {
		failErr(c.conn, hub.ErrNoRoom)
		return
	}
	seat, err := room.Resume(token, c.conn)
	if err != nil {
		failErr(c.conn, err)
		return
	}
	c.room, c.seat, c.taken = room, seat, true
	_ = sess.ClaimSeat(seat.Index)
	_ = sess.SendStates()
	_ = sess.ReplayEndgame(seat.Index)
}

func (s *Server) observe(c *connection, room *hub.Room) {
	room.LockLobby()
	defer room.UnlockLobby()
	sess := s.activeSession(room)
	if sess == nil {
		failErr(c.conn, hub.ErrNoRoom)
		return
	}
	_ = room.PublishRoom(func(info protocol.Room) error {
		info.Names = sess.Names()
		send(c.conn, info)
		s.mu.Lock()
		c.watching = sess
		s.mu.Unlock()
		sess.AddObserver(c.conn)
		return nil
	})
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
	var driverFailed bool
	switch m := msg.(type) {
	case *protocol.Emote:
		_, err = c.room.SendEmote(c.seat, m.Emote, time.Now())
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
		err = s.startRoomLocked(c.room, sess, seat, fill)
	case *protocol.Action:
		driveMu := s.driveMutex(sess)
		if driveMu == nil {
			err = hub.ErrNoRoom
			break
		}
		driveMu.Lock()
		if s.ctx.Err() != nil || s.session(c.room.Code) != sess {
			err = hub.ErrNoRoom
		} else {
			var applied bool
			applied, err = sess.ApplyAction(seat, m.Move)
			if err == nil && applied {
				err = s.drivePassErr(sess)
				driverFailed = err != nil
			}
		}
		driveMu.Unlock()
	case *protocol.Leave:
		if sess.Phase() == live.PhaseLobby && sess.Observers() > 0 {
			err = c.room.LeaveKeepingRoom(c.seat)
		} else {
			err = c.room.Leave(c.seat)
		}
		if err == nil {
			if c.room.SeatState(seat) == hub.SeatBot {
				send(c.conn, protocol.SeatRescued{Seat: seat, Reason: protocol.RescueLeft})
			}
			s.retireIfUnowned(c.room)
		}
	case *protocol.ReqScoresheet:
		err = sess.SendScoresheet()
	case *protocol.RematchAnswer:
		driveMu := s.driveMutex(sess)
		if driveMu == nil {
			err = hub.ErrNoRoom
			break
		}
		driveMu.Lock()
		if s.ctx.Err() != nil || s.session(c.room.Code) != sess {
			err = hub.ErrNoRoom
		} else {
			err = sess.HandleRematch(seat, m.Accept)
			if err == nil && sess.GameClosed() {
				s.retireRoomLocked(c.room)
			} else if err == nil {
				err = s.drivePassErr(sess)
				driverFailed = err != nil
			}
		}
		driveMu.Unlock()
	case *protocol.PresentationDone:
		sess.AcknowledgePresentation(m.Turn)
	default:
		fail(c.conn, protocol.ErrCodeUnknownType)
		return
	}
	if err != nil {
		var liveErr *live.Error
		var lobbyErr *hub.LobbyError
		if driverFailed && !errors.As(err, &liveErr) && !errors.As(err, &lobbyErr) {
			send(c.conn, botDriverError())
			return
		}
		failErr(c.conn, err)
	}
}

// The caller holds the room's lobby fence through the first deal.
func (s *Server) startRoomLocked(room *hub.Room, sess *live.Session, host int, fill bool) error {
	var err error
	if host < 0 {
		err = room.StartTableWithoutHost(fill)
	} else {
		err = room.StartLobby(host, fill)
	}
	if err != nil {
		return err
	}
	tiers := make([]string, live.Seats)
	for _, info := range room.Info().Seats {
		if info.I >= 0 && info.I < len(tiers) {
			tiers[info.I] = info.Difficulty
		}
	}
	sess.UseBotTiers(tiers)
	_ = sess.SendRoom()
	err = sess.BeginRandom()
	// A delivery error after the deal does not undo the started hand.
	if err == nil || room.HandIndex() >= 0 {
		s.launch(func() { s.driveAsync(sess) })
	}
	return err
}

func (s *Server) driveMutex(sess *live.Session) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sessions[sess.Room().Code] != sess {
		return nil
	}
	if s.drivers == nil {
		s.drivers = make(map[*live.Session]*sync.Mutex)
	}
	if s.drivers[sess] == nil {
		s.drivers[sess] = &sync.Mutex{}
	}
	return s.drivers[sess]
}

func (s *Server) driveSync(sess *live.Session) error {
	driveMu := s.driveMutex(sess)
	if driveMu == nil {
		return nil
	}
	driveMu.Lock()
	defer driveMu.Unlock()
	if s.ctx.Err() != nil || s.session(sess.Room().Code) != sess {
		return nil
	}
	if err := sess.FillBots(); err != nil {
		return err
	}
	return s.drivePassErr(sess)
}

func (s *Server) driveAsync(sess *live.Session) {
	if err := s.driveSync(sess); err != nil && s.ctx.Err() == nil && s.session(sess.Room().Code) == sess {
		msg := botDriverError()
		_ = sess.Room().Broadcast(msg)
		s.mu.Lock()
		var watchers []*ws.Conn
		for conn, state := range s.sockets {
			if state.watching == sess {
				watchers = append(watchers, conn)
			}
		}
		s.mu.Unlock()
		for _, conn := range watchers {
			send(conn, msg)
		}
	}
}

func botDriverError() protocol.Error {
	return protocol.Error{Code: protocol.ErrCodeIllegal, Why: "bot_driver_failed"}
}

func (s *Server) drivePassErr(sess *live.Session) error {
	// Check retirement and shutdown between bot moves, not only between hands.
	steps := 0
	for s.ctx.Err() == nil {
		if s.session(sess.Room().Code) != sess {
			return nil
		}
		if sess.Phase() == live.PhaseHandEnd {
			if err := sess.PlayNextHand(); err != nil {
				return err
			}
			steps = 0
		}
		if err := sess.Step(); err != nil {
			return err
		}
		if sess.Phase() == live.PhaseHandEnd {
			continue
		}
		if !sess.BotTurn() {
			return nil
		}
		steps++
		if steps >= live.MaxStepsPerHand {
			return errors.New("bot step limit exceeded")
		}
	}
	return nil
}
