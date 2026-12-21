package localengine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/live"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

type gatedBotProvider struct {
	entered   chan struct{}
	release   chan struct{}
	calls     atomic.Int32
	failFirst bool
	failure   error
}

type gatedBot struct {
	plugin.BotPlayer
	provider *gatedBotProvider
}

func (p *gatedBotProvider) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	bot, err := king.NewBotProvider().NewBot(tier, seed)
	if err != nil {
		return nil, err
	}
	return &gatedBot{BotPlayer: bot, provider: p}, nil
}

func (b *gatedBot) Decide(view, legal any) (map[string]any, error) {
	if b.provider.calls.Add(1) == 1 {
		close(b.provider.entered)
		<-b.provider.release
		if b.provider.failure != nil {
			return nil, b.provider.failure
		}
		if b.provider.failFirst {
			return nil, fmt.Errorf("synthetic first bot failure")
		}
	}
	return b.BotPlayer.Decide(view, legal)
}

type failStateConn struct {
	net.Conn
	failed chan struct{}
}

func (c *failStateConn) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte(`"t":"state"`)) {
		select {
		case <-c.failed:
		default:
			close(c.failed)
		}
		_ = c.Conn.Close()
		return 0, net.ErrClosed
	}
	return c.Conn.Write(data)
}

type failStateWriter struct {
	http.ResponseWriter
	failed chan struct{}
}

type heldTurnObserver struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

type heldRematchObserver struct {
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	kinds   []string
}

func (w *heldRematchObserver) WriteText(raw []byte) error {
	var frame struct {
		Type string `json:"t"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return err
	}
	if frame.Type != protocol.TState && frame.Type != protocol.THandStarted {
		return nil
	}
	if frame.Type == protocol.TState {
		select {
		case <-w.entered:
		default:
			close(w.entered)
			<-w.release
		}
	}
	w.mu.Lock()
	w.kinds = append(w.kinds, frame.Type)
	w.mu.Unlock()
	return nil
}

func (w *heldTurnObserver) WriteText(raw []byte) error {
	var state protocol.State
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	if state.T == protocol.TState && state.ExpectedSeat != nil && *state.ExpectedSeat == 0 &&
		state.Trick != nil && len(state.Trick.Plays) == 3 {
		w.once.Do(func() {
			close(w.entered)
			<-w.release
		})
	}
	return nil
}

func startHumanBotFixture(t *testing.T, beneficiary int, provider plugin.BotProvider) (*Server, *live.Session, *ws.Client) {
	t.Helper()
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	sess := s.session(code)
	phone := dialTest(t, s)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, phone, "seat_assigned")
	room.LockLobby()
	sess.UseBotProvider(provider)
	sess.UseBotTiers([]string{"h0", "h0", "h0", "h0"})
	err = room.StartTableWithoutHost(true)
	if err == nil {
		err = sess.BeginAt(beneficiary)
	}
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	return s, sess, phone
}

func readDriverError(t *testing.T, c *ws.Client) map[string]any {
	t.Helper()
	frames := make(chan map[string]any, 1)
	errs := make(chan error, 1)
	go func() {
		for {
			_, raw, err := c.ReadMessage()
			if err != nil {
				errs <- err
				return
			}
			var frame map[string]any
			if err := json.Unmarshal(raw, &frame); err != nil {
				errs <- err
				return
			}
			if frame["t"] == "error" {
				frames <- frame
				return
			}
		}
	}()
	select {
	case frame := <-frames:
		return frame
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		_ = c.Close()
		t.Fatal("timed out waiting for driver error")
	}
	return nil
}

func firstLegalPlay(t *testing.T, s *live.Session, seat int) string {
	t.Helper()
	var legal struct {
		Play []string `json:"play"`
	}
	if err := json.Unmarshal(s.StateFor(seat).Legal, &legal); err != nil || len(legal.Play) == 0 {
		t.Fatalf("seat %d has no legal play: %+v, %v", seat, legal, err)
	}
	return legal.Play[0]
}

func (w failStateWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err != nil {
		return nil, nil, err
	}
	fault := &failStateConn{Conn: conn, failed: w.failed}
	return fault, bufio.NewReadWriter(rw.Reader, bufio.NewWriter(fault)), nil
}

func createTVRoom(t *testing.T, s *Server, game string) string {
	t.Helper()
	resp, err := http.Post(urlFor(s, "/api/local/tv-room"), "application/json", strings.NewReader(fmt.Sprintf(`{"game":%q}`, game)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d", resp.StatusCode)
	}
	var result struct {
		Code string `json:"code"`
		Game string `json:"game"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || result.Code == "" || result.Game != game {
		t.Fatalf("create response = %+v, %v", result, err)
	}
	return result.Code
}

func startTVRoom(t *testing.T, s *Server, code string, want int) {
	t.Helper()
	resp, err := http.Post(urlFor(s, "/api/local/tv-room/"+code+"/start"), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("start status = %d, want %d", resp.StatusCode, want)
	}
	if want == http.StatusOK {
		var result struct {
			Started bool   `json:"started"`
			Code    string `json:"code"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || !result.Started || result.Code != code {
			t.Fatalf("start response = %+v, %v", result, err)
		}
	}
}

func TestTVRoomCreateObserveJoinStart(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	room, err := s.hub.Room(code)
	if err != nil || room.Info().Host != nil {
		t.Fatalf("initial room = %v, error = %v", room, err)
	}
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	phone := dialTest(t, s)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q,"nick":"Phone"}`, code))
	readUntil(t, phone, "seat_assigned")
	if info := room.Info(); info.Host == nil || *info.Host != 0 {
		t.Fatalf("host = %v, want 0", info.Host)
	}
	startTVRoom(t, s, code, http.StatusOK)
	readUntil(t, tv, "hand_started")
	state := readUntil(t, tv, "state")
	if hand, exists := state["hand"]; exists && hand != nil {
		if cards, ok := hand.([]any); !ok || len(cards) != 0 {
			t.Fatalf("observer received a private hand: %v", hand)
		}
	}
	startTVRoom(t, s, code, http.StatusConflict)
}

func TestTVRoomRetiredWhenOnlyObserverDisconnects(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	if err := tv.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.activeRoomCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if count := s.activeRoomCount(); count != 0 {
		t.Fatalf("active rooms = %d", count)
	}
	if _, err := s.hub.Room(code); err == nil {
		t.Fatal("room remains in hub")
	}
}

func TestTVUnattachedRoomRetiresAfterGrace(t *testing.T) {
	s := startTestServer(t, Config{TVAttachGrace: 50 * time.Millisecond})
	code := createTVRoom(t, s, "king")
	if got := s.ActiveRooms(); got != 1 {
		t.Fatalf("active rooms = %d before grace", got)
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.ActiveRooms() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := s.ActiveRooms(); got != 0 {
		t.Fatalf("active rooms = %d after grace", got)
	}
	if _, err := s.hub.Room(code); err == nil {
		t.Fatal("unattached room remains in hub")
	}
}

func TestTVAttachGraceKeepsOccupiedOrStartedRoom(t *testing.T) {
	for _, mode := range []string{"observer", "human", "started"} {
		t.Run(mode, func(t *testing.T) {
			s := startTestServer(t, Config{TVAttachGrace: 100 * time.Millisecond})
			code := createTVRoom(t, s, "king")
			switch mode {
			case "observer":
				c := dialTest(t, s)
				sendTest(t, c, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
				readUntil(t, c, "room")
			case "human":
				c := dialTest(t, s)
				sendTest(t, c, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
				readUntil(t, c, "seat_assigned")
			case "started":
				startTVRoom(t, s, code, http.StatusOK)
			}
			time.Sleep(250 * time.Millisecond)
			if _, err := s.hub.Room(code); err != nil {
				t.Fatalf("%s room retired: %v", mode, err)
			}
		})
	}
}

func TestTVRoomStartsWithoutHumans(t *testing.T) {
	for _, game := range []string{"king", "sueca", "bridge"} {
		t.Run(game, func(t *testing.T) {
			s := startTestServer(t, Config{})
			code := createTVRoom(t, s, game)
			tv := dialTest(t, s)
			sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
			readUntil(t, tv, "room")
			startTVRoom(t, s, code, http.StatusOK)
			readUntil(t, tv, "hand_started")
			startTVRoom(t, s, code, http.StatusConflict)
			room, err := s.hub.Room(code)
			if err != nil {
				t.Fatal(err)
			}
			for _, seat := range room.Info().Seats {
				if seat.Conn != "bot" {
					t.Fatalf("seat %d = %s, want bot", seat.I, seat.Conn)
				}
			}
		})
	}
}

func TestTVRoomStartsWithSeveralHumans(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := startTestServer(t, Config{})
			code := createTVRoom(t, s, "king")
			for i := 0; i < count; i++ {
				phone := dialTest(t, s)
				sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
				readUntil(t, phone, "seat_assigned")
			}
			startTVRoom(t, s, code, http.StatusOK)
			room, err := s.hub.Room(code)
			if err != nil {
				t.Fatal(err)
			}
			for _, seat := range room.Info().Seats {
				want := "bot"
				if seat.I < count {
					want = "human"
				}
				if seat.Conn != want {
					t.Fatalf("seat %d = %s, want %s", seat.I, seat.Conn, want)
				}
			}
			if room.HandIndex() != 0 {
				t.Fatalf("hand index = %d, want 0", room.HandIndex())
			}
		})
	}
}

func TestTVRoomRequiresLastObserverToLeave(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	first := dialTest(t, s)
	second := dialTest(t, s)
	for _, tv := range []*ws.Client{first, second} {
		sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
		readUntil(t, tv, "room")
	}
	sess := s.session(code)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for sess.Observers() != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := sess.Observers(); got != 1 {
		t.Fatalf("observer count = %d, want 1", got)
	}
	room := sess.Room()
	room.LockLobby()
	room.UnlockLobby()
	if _, err := s.hub.Room(code); err != nil {
		t.Fatalf("room retired with an observer present: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for s.activeRoomCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.activeRoomCount() != 0 {
		t.Fatal("room remained after its last observer left")
	}
}

func TestTVRoomRejectsInvalidRequests(t *testing.T) {
	s := startTestServer(t, Config{})
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for _, body := range []string{`{"game":"other"}`, `{`, `{"game":"king"}{}`} {
		resp, err := client.Post(urlFor(s, "/api/local/tv-room"), "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("request %q returned %d", body, resp.StatusCode)
		}
	}
	if s.activeRoomCount() != 0 {
		t.Fatal("invalid request created a room")
	}
	resp, err := client.Post(urlFor(s, "/api/local/tv-room/UNKNOWN-00/start"), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("start status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}
}

func TestTVPostOriginAndContentType(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	for _, path := range []string{"/api/local/tv-room", "/api/local/tv-room/" + code + "/start"} {
		for _, tc := range []struct {
			name, origin, site, contentType string
			want                            int
		}{
			{"foreign origin", "http://example.com", "", "application/json", http.StatusForbidden},
			{"cross site", "", "cross-site", "application/json", http.StatusForbidden},
			{"plain text", "", "", "text/plain", http.StatusUnsupportedMediaType},
			{"form", "", "", "application/x-www-form-urlencoded", http.StatusUnsupportedMediaType},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				req, err := http.NewRequest(http.MethodPost, urlFor(s, path), strings.NewReader(`{"game":"king"}`))
				if err != nil {
					t.Fatal(err)
				}
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.site != "" {
					req.Header.Set("Sec-Fetch-Site", tc.site)
				}
				req.Header.Set("Content-Type", tc.contentType)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != tc.want {
					t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
				}
			})
		}
		req, err := http.NewRequest(http.MethodPost, urlFor(s, path), strings.NewReader(`{"game":"king"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", s.URL())
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := http.StatusCreated
		if strings.HasSuffix(path, "/start") {
			want = http.StatusOK
		}
		if resp.StatusCode != want {
			t.Fatalf("same-origin status = %d, want %d", resp.StatusCode, want)
		}
	}
}

func TestHealthDoesNotDiscoverLAN(t *testing.T) {
	var calls atomic.Int32
	s := startTestServer(t, Config{LANAddresses: func() ([]string, error) {
		calls.Add(1)
		return nil, nil
	}})
	before := calls.Load()
	resp, err := http.Get(urlFor(s, "/api/local/health"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		OK         bool   `json:"ok"`
		LocalMode  bool   `json:"local_mode"`
		Port       int    `json:"port"`
		InstanceID string `json:"instance_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !body.OK || !body.LocalMode || body.Port != s.Port() || body.InstanceID != s.InstanceID() {
		t.Fatalf("health status = %d, body = %+v", resp.StatusCode, body)
	}
	if calls.Load() != before {
		t.Fatal("health performed LAN discovery")
	}
}

func waitForTVObserverRemoval(t *testing.T, s *Server, code string) {
	t.Helper()
	sess := s.session(code)
	if sess == nil {
		t.Fatal("session missing before observer removal")
	}
	deadline := time.Now().Add(5 * time.Second)
	for sess.Observers() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sess.Observers() != 0 {
		t.Fatal("observer was not removed")
	}
	room := sess.Room()
	room.LockLobby()
	room.UnlockLobby()
}

func TestTVObserverLeavingKeepsActiveHumanRoom(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	phone := dialTest(t, s)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, phone, "seat_assigned")
	startTVRoom(t, s, code, http.StatusOK)
	if err := tv.Close(); err != nil {
		t.Fatal(err)
	}
	waitForTVObserverRemoval(t, s, code)
	if _, err := s.hub.Room(code); err != nil || s.activeRoomCount() != 1 {
		t.Fatalf("active human room retired: %v", err)
	}
}

func TestTVObserverLeavingKeepsWaitingRoomWithDisconnectedOwner(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	phone := dialTest(t, s)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, phone, "seat_assigned")
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	if err := phone.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for room.SeatState(0) != hub.SeatDisconnected && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if room.SeatState(0) != hub.SeatDisconnected {
		t.Fatal("phone did not disconnect")
	}
	if err := tv.Close(); err != nil {
		t.Fatal(err)
	}
	waitForTVObserverRemoval(t, s, code)
	if _, err := s.hub.Room(code); err != nil || s.activeRoomCount() != 1 {
		t.Fatalf("waiting owner room retired: %v", err)
	}
}

func TestTVObserverLeavingRetiresStartedBotRoom(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	startTVRoom(t, s, code, http.StatusOK)
	readUntil(t, tv, "hand_started")
	if err := tv.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.activeRoomCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if count := s.activeRoomCount(); count != 0 {
		t.Fatalf("started bot room remains: %d", count)
	}
	if _, err := s.hub.Room(code); err == nil {
		t.Fatal("started bot room remains in hub")
	}
}

func TestTVWaitingRoomSurvivesLastPhoneLeave(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	phone := dialTest(t, s)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, phone, "seat_assigned")
	sendTest(t, phone, `{"v":0,"t":"leave"}`)
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for room.SeatState(0) != hub.SeatGone && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	room.LockLobby()
	room.UnlockLobby()
	if _, err := s.hub.Room(code); err != nil || s.activeRoomCount() != 1 {
		t.Fatalf("waiting TV room retired after phone left: %v", err)
	}
	next := dialTest(t, s)
	sendTest(t, next, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, next, "seat_assigned")
}

// A room-list reply is a barrier: frames sent during observe precede it.
func initialObserverFrames(t *testing.T, c *ws.Client, code string) []string {
	t.Helper()
	sendTest(t, c, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	sendTest(t, c, `{"v":0,"t":"room_list"}`)
	done := make(chan []string, 1)
	errs := make(chan error, 1)
	go func() {
		var kinds []string
		for {
			_, raw, err := c.ReadMessage()
			if err != nil {
				errs <- err
				return
			}
			var frame struct {
				Type string `json:"t"`
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				errs <- err
				return
			}
			if frame.Type == "rooms" {
				done <- kinds
				return
			}
			kinds = append(kinds, frame.Type)
		}
	}()
	select {
	case kinds := <-done:
		return kinds
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		_ = c.Close()
		t.Fatal("timed out waiting for observer barrier")
	}
	return nil
}

func TestLateObserversRespectSnapshotOptIn(t *testing.T) {
	for _, isTV := range []bool{false, true} {
		t.Run(fmt.Sprintf("tv=%v", isTV), func(t *testing.T) {
			s := startTestServer(t, Config{})
			var code string
			var host *ws.Client
			if isTV {
				code = createTVRoom(t, s, "king")
			} else {
				host = dialTest(t, s)
				sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
				readUntil(t, host, "seat_assigned")
				code = readUntil(t, host, "room")["code"].(string)
			}
			players := 4
			if host != nil {
				players--
			}
			for i := 0; i < players; i++ {
				phone := dialTest(t, s)
				sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
				readUntil(t, phone, "seat_assigned")
			}
			if isTV {
				startTVRoom(t, s, code, http.StatusOK)
			} else {
				sendTest(t, host, `{"v":0,"t":"room_start"}`)
				readUntil(t, host, "hand_started")
			}
			tv := dialTest(t, s)
			kinds := initialObserverFrames(t, tv, code)
			stateCount := 0
			for _, kind := range kinds {
				if kind == "state" {
					stateCount++
				}
			}
			want := 0
			if isTV {
				want = 1
			}
			if len(kinds) == 0 || kinds[0] != "room" || stateCount != want {
				t.Fatalf("initial frames = %v, want room and %d states", kinds, want)
			}
		})
	}
}

func TestStartRoomDrivesBotsAfterInitialSocketFailure(t *testing.T) {
	s := startTestServer(t, Config{})
	room, err := s.hub.Create("king")
	if err != nil {
		t.Fatal(err)
	}
	if err := room.ConfigureLobby(live.Seats, "", false, 0); err != nil {
		t.Fatal(err)
	}
	var seed int64 = 1
	for rand.New(rand.NewSource(seed)).Intn(live.Seats) != 0 {
		seed++
	}
	sess := live.NewWithSource(room, rand.NewSource(seed))
	sess.DelegateRescueDrive()
	s.mu.Lock()
	s.sessions[room.Code] = sess
	s.tvRooms[room.Code] = true
	s.mu.Unlock()

	accepted := make(chan *ws.Conn, 1)
	hold := make(chan struct{})
	failed := make(chan struct{})
	peerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(failStateWriter{ResponseWriter: w, failed: failed}, r)
		if err != nil {
			return
		}
		accepted <- conn
		<-hold
	}))
	t.Cleanup(func() { close(hold); peerServer.Close() })
	peer, err := ws.Dial(peerServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	conn := <-accepted
	seat, _, err := room.Join(live.Seats, conn)
	if err != nil {
		t.Fatal(err)
	}
	reply := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/local/tv-room/"+room.Code+"/start", nil)
	s.startTVRoom(reply, req)
	if reply.Code != http.StatusOK || room.HandIndex() != 0 {
		t.Fatalf("started room response=%d hand=%d", reply.Code, room.HandIndex())
	}
	select {
	case <-failed:
	default:
		t.Fatal("initial state write was not the failure")
	}
	countPlays := func() int {
		n := 0
		for _, event := range sess.Events() {
			if event.Type == protocol.TTrickPlayed {
				n++
			}
		}
		return n
	}
	deadline := time.Now().Add(5 * time.Second)
	for countPlays() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if countPlays() == 0 {
		t.Fatal("bot driver did not run after the failed initial write")
	}
	room.LockLobby()
	room.DetachConnection(seat, conn)
	room.UnlockLobby()
	deadline = time.Now().Add(5 * time.Second)
	for countPlays() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := countPlays(); got < 3 {
		t.Fatalf("bot play stalled after disconnect: %d plays", got)
	}
}

func TestBotDriverStopsWhenRoomRetires(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	sess := s.session(code)
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{})}
	sess.UseBotProvider(bots)
	room.LockLobby()
	err = room.StartTableWithoutHost(true)
	if err == nil {
		err = sess.BeginRandom()
	}
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.driveAsync(sess)
	}()
	select {
	case <-bots.entered:
	case <-time.After(5 * time.Second):
		close(bots.release)
		t.Fatal("bot did not start")
	}
	s.retireRoom(code)
	close(bots.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("retired room's driver did not stop")
	}
	if calls := bots.calls.Load(); calls != 1 {
		t.Fatalf("driver made %d bot decisions after retirement began", calls)
	}
}

func TestConcurrentDriversDoNotSkipHands(t *testing.T) {
	s := startTestServer(t, Config{})
	room, err := s.hub.Create("king")
	if err != nil {
		t.Fatal(err)
	}
	code := room.Code
	sess := live.NewWithSource(room, rand.NewSource(1))
	sess.DelegateRescueDrive()
	s.mu.Lock()
	s.sessions[code] = sess
	s.mu.Unlock()
	sess.UseBotTiers([]string{"h0", "h0", "h0", "h0"})
	err = sess.BeginAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Drive(); err != nil || sess.Phase() != live.PhaseHandEnd {
		t.Fatalf("first hand did not finish: phase=%s err=%v", sess.Phase(), err)
	}
	phone := dialTest(t, s)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, phone, "seat_assigned")
	room.LockLobby()
	room.UnlockLobby()

	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < 128; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			s.driveAsync(sess)
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		<-start
		_ = phone.Close()
	}()
	close(start)
	workers.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for room.SeatState(0) != hub.SeatDisconnected && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if room.SeatState(0) != hub.SeatDisconnected {
		t.Fatal("phone disconnect was not processed")
	}
	room.LockLobby()
	room.UnlockLobby()
	// Include any driver launched by the disconnect callback.
	s.bg.Wait()
	var hands []int
	tricks := 0
	ended := false
	for _, event := range sess.Events() {
		switch event.Type {
		case protocol.TTrickWon:
			tricks++
		case protocol.THandEnded:
			hand := event.Payload.(protocol.HandEnded)
			if len(hand.Totals) != live.Seats {
				t.Fatalf("completed hand missing scores: %+v", hand)
			}
			ended = true
		case protocol.THandStarted:
			if len(hands) > 0 && (!ended || tricks != 13) {
				t.Fatalf("next hand began before 13 completed tricks and scores: tricks=%d ended=%v", tricks, ended)
			}
			hands = append(hands, event.Payload.(protocol.HandStarted).Index)
			tricks, ended = 0, false
		}
	}
	if len(hands) < 2 {
		t.Fatalf("no following hand: %v", hands)
	}
	for i, hand := range hands {
		if hand != i {
			t.Fatalf("hand sequence is not consecutive: %v", hands)
		}
	}
}

func TestHumanActionReceivesBotFailure(t *testing.T) {
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{}), failFirst: true}
	close(bots.release)
	_, sess, phone := startHumanBotFixture(t, 3, bots)
	play := firstLegalPlay(t, sess, 0)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"action","move":{"play":%q}}`, play))
	frame := readDriverError(t, phone)
	if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != "bot_driver_failed" {
		t.Fatalf("unexpected error frame: %v", frame)
	}
	if bots.calls.Load() != 1 {
		t.Fatalf("expected one failed bot decision, got %d", bots.calls.Load())
	}
	playerMoved := false
	for _, event := range sess.Events() {
		if event.Type == protocol.TTrickPlayed && event.Payload.(protocol.TrickPlayed).Seat == 0 {
			playerMoved = true
		}
	}
	if !playerMoved {
		t.Fatal("human play was not applied before the bot failure")
	}
}

func TestIllegalHumanActionKeepsRejectionReason(t *testing.T) {
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{})}
	close(bots.release)
	_, _, phone := startHumanBotFixture(t, 3, bots)
	sendTest(t, phone, `{"v":0,"t":"action","move":{}}`)
	frame := readDriverError(t, phone)
	if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != live.WhyBadMove {
		t.Fatalf("unexpected rejection: %v", frame)
	}
	if bots.calls.Load() != 0 {
		t.Fatal("rejected human move drove a bot")
	}
}

func TestHumanActionReportsTypedBotFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"live", live.NewError(protocol.ErrCodeIllegal, live.WhyBadMove)},
		{"lobby", &hub.LobbyError{Code: protocol.ErrCodeRoomFull}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bots := &gatedBotProvider{
				entered: make(chan struct{}), release: make(chan struct{}),
				failure: fmt.Errorf("wrapped: %w", tc.err),
			}
			close(bots.release)
			_, sess, phone := startHumanBotFixture(t, 3, bots)
			play := firstLegalPlay(t, sess, 0)
			sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"action","move":{"play":%q}}`, play))
			frame := readDriverError(t, phone)
			if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != "bot_driver_failed" {
				t.Fatalf("unexpected bot failure: %v", frame)
			}
		})
	}
}

func TestHumanActionBotFailureReachesBothHumansAndTV(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	sess := s.session(code)
	phones := []*ws.Client{dialTest(t, s), dialTest(t, s)}
	for _, phone := range phones {
		sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
		readUntil(t, phone, "seat_assigned")
	}
	tv := dialTest(t, s)
	initialObserverFrames(t, tv, code)
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{}), failFirst: true}
	close(bots.release)
	room := sess.Room()
	room.LockLobby()
	sess.UseBotProvider(bots)
	sess.UseBotTiers([]string{"h0", "h0", "h0", "h0"})
	err := room.StartTableWithoutHost(true)
	if err == nil {
		err = sess.BeginAt(3)
	}
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	play := firstLegalPlay(t, sess, 0)
	sendTest(t, phones[0], fmt.Sprintf(`{"v":0,"t":"action","move":{"play":%q}}`, play))
	readUntil(t, phones[1], "trick_played")
	play = firstLegalPlay(t, sess, 1)
	sendTest(t, phones[1], fmt.Sprintf(`{"v":0,"t":"action","move":{"play":%q}}`, play))
	for i, client := range []*ws.Client{phones[1], phones[0], tv} {
		frame := readDriverError(t, client)
		if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != "bot_driver_failed" {
			t.Fatalf("client %d got unexpected error: %v", i, frame)
		}
	}
	if bots.calls.Load() != 1 {
		t.Fatalf("expected one failed bot decision, got %d", bots.calls.Load())
	}
}

func TestRematchBotFailureReachesBothHumansAndTV(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	sess := s.session(code)
	sess.UseBotTiers([]string{"h0", "h0", "h0", "h0"})
	if err := sess.BeginAt(0); err != nil {
		t.Fatal(err)
	}
	for hand := 0; hand < protocol.HandsPerGame; hand++ {
		if err := sess.Drive(); err != nil {
			t.Fatalf("drive hand %d: %v", hand, err)
		}
		if hand+1 < protocol.HandsPerGame {
			if err := sess.PlayNextHand(); err != nil {
				t.Fatalf("advance hand %d: %v", hand, err)
			}
		}
	}
	if !sess.GameEnded() {
		t.Fatal("game did not reach the rematch poll")
	}
	phones := []*ws.Client{dialTest(t, s), dialTest(t, s)}
	for seat, phone := range phones {
		sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
		readUntil(t, phone, "seat_assigned")
		if err := sess.ReplayEndgame(seat); err != nil {
			t.Fatal(err)
		}
	}
	if pending := sess.RematchPending(); len(pending) != 2 {
		t.Fatalf("expected both humans in rematch poll: %v", pending)
	}
	tv := dialTest(t, s)
	initialObserverFrames(t, tv, code)
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{}), failFirst: true}
	close(bots.release)
	sess.UseBotProvider(bots)
	sendTest(t, phones[0], `{"v":0,"t":"rematch_answer","accept":true}`)
	sendTest(t, phones[0], `{"v":0,"t":"room_list"}`)
	readUntil(t, phones[0], "rooms")
	if pending := sess.RematchPending(); len(pending) != 1 || pending[0] != 1 {
		t.Fatalf("first rematch answer not accepted: %v", pending)
	}
	sendTest(t, phones[1], `{"v":0,"t":"rematch_answer","accept":true}`)
	for i, client := range []*ws.Client{phones[1], phones[0], tv} {
		frame := readDriverError(t, client)
		if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != "bot_driver_failed" {
			t.Fatalf("client %d got unexpected error: %v", i, frame)
		}
	}
	if sess.GameEnded() || sess.HandIndex() != 0 || bots.calls.Load() != 1 {
		t.Fatalf("rematch was not started before bot failure: ended=%v hand=%d calls=%d", sess.GameEnded(), sess.HandIndex(), bots.calls.Load())
	}
}

func TestAsyncBotFailureIsBroadcast(t *testing.T) {
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{}), failFirst: true}
	close(bots.release)
	s, sess, phone := startHumanBotFixture(t, 0, bots)
	tv := dialTest(t, s)
	initialObserverFrames(t, tv, sess.Room().Code)
	s.launch(func() { s.driveAsync(sess) })
	for _, client := range []*ws.Client{phone, tv} {
		frame := readDriverError(t, client)
		if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != "bot_driver_failed" {
			t.Fatalf("unexpected async error frame: %v", frame)
		}
	}
	if bots.calls.Load() != 1 {
		t.Fatalf("expected one failed bot decision, got %d", bots.calls.Load())
	}
}

func TestAsyncBotFailureReachesAllBotTVObserver(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	watchers := []*ws.Client{dialTest(t, s), dialTest(t, s)}
	for _, tv := range watchers {
		initialObserverFrames(t, tv, code)
	}
	sess := s.session(code)
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{}), failFirst: true}
	close(bots.release)
	sess.UseBotProvider(bots)
	room := sess.Room()
	room.LockLobby()
	err := room.StartTableWithoutHost(true)
	if err == nil {
		err = sess.BeginAt(0)
	}
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	s.launch(func() { s.driveAsync(sess) })
	for _, tv := range watchers {
		frame := readDriverError(t, tv)
		if frame["code"] != protocol.ErrCodeIllegal || frame["why"] != "bot_driver_failed" {
			t.Fatalf("unexpected observer error frame: %v", frame)
		}
	}
}

func TestCloseDeadlineWhileHumanActionDriverStalls(t *testing.T) {
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(bots.release) })
	defer release()
	s, sess, phone := startHumanBotFixture(t, 3, bots)
	play := firstLegalPlay(t, sess, 0)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"action","move":{"play":%q}}`, play))
	select {
	case <-bots.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("bot did not enter its decision")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	result := make(chan error, 1)
	go func() { result <- s.Close(ctx) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) >= 300*time.Millisecond {
			t.Fatalf("Close returned %v after %v", err, time.Since(started))
		}
	case <-time.After(300 * time.Millisecond):
		release()
		<-result
		t.Fatal("Close did not honor its deadline while the bot held the lobby")
	}
	release()
}

func TestHumanActionWaitsForPriorBotSnapshot(t *testing.T) {
	bots := &gatedBotProvider{entered: make(chan struct{}), release: make(chan struct{})}
	close(bots.release)
	s, sess, phone := startHumanBotFixture(t, 0, bots)
	watcher := &heldTurnObserver{entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(watcher.release) })
	defer release()
	sess.AddObserver(watcher)
	s.launch(func() { s.driveAsync(sess) })
	select {
	case <-watcher.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("bot snapshot did not reach observer")
	}
	play := firstLegalPlay(t, sess, 0)
	sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"action","move":{"play":%q}}`, play))
	played := make(chan error, 1)
	go func() {
		for {
			_, raw, err := phone.ReadMessage()
			if err != nil {
				played <- err
				return
			}
			var frame struct {
				Type string `json:"t"`
				Seat int    `json:"seat"`
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				played <- err
				return
			}
			if frame.Type == protocol.TTrickPlayed && frame.Seat == 0 {
				played <- nil
				return
			}
		}
	}()
	select {
	case err := <-played:
		t.Fatalf("human action ran before prior snapshot completed: %v", err)
	case <-time.After(time.Second):
	}
	release()
	select {
	case err := <-played:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("human action did not run after snapshot completed")
	}
}

func TestConcurrentRematchAnswersWaitForObserverSnapshot(t *testing.T) {
	s := startTestServer(t, Config{})
	room, err := s.hub.Create("king")
	if err != nil {
		t.Fatal(err)
	}
	sess := live.NewWithSource(room, rand.NewSource(1))
	sess.DelegateRescueDrive()
	sess.EnableObserverState()
	sess.UseBotTiers([]string{"h0", "h0", "h0", "h0"})
	s.mu.Lock()
	s.sessions[room.Code] = sess
	s.mu.Unlock()
	if err := sess.BeginAt(0); err != nil {
		t.Fatal(err)
	}
	for hand := 0; hand < protocol.HandsPerGame; hand++ {
		if err := sess.Drive(); err != nil {
			t.Fatalf("drive hand %d: %v", hand, err)
		}
		if hand+1 < protocol.HandsPerGame {
			if err := sess.PlayNextHand(); err != nil {
				t.Fatalf("advance hand %d: %v", hand, err)
			}
		}
	}
	if !sess.GameEnded() {
		t.Fatal("game did not reach the rematch poll")
	}
	phones := []*ws.Client{dialTest(t, s), dialTest(t, s)}
	for seat, phone := range phones {
		sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, room.Code))
		readUntil(t, phone, "seat_assigned")
		if err := sess.ReplayEndgame(seat); err != nil {
			t.Fatal(err)
		}
	}
	if len(sess.RematchPending()) != 2 {
		t.Fatalf("expected both humans in rematch poll: %v", sess.RematchPending())
	}
	watcher := &heldRematchObserver{entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(watcher.release) })
	defer release()
	driveMu := s.driveMutex(sess)
	snapshotDone := make(chan struct{})
	go func() {
		driveMu.Lock()
		defer driveMu.Unlock()
		defer close(snapshotDone)
		sess.AddObserver(watcher)
	}()
	select {
	case <-watcher.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("observer snapshot was not captured")
	}
	newHand := make(chan error, 1)
	go func() {
		for {
			_, raw, err := phones[0].ReadMessage()
			if err != nil {
				newHand <- err
				return
			}
			var frame struct {
				Type string `json:"t"`
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				newHand <- err
				return
			}
			if frame.Type == protocol.THandStarted {
				newHand <- nil
				return
			}
		}
	}()
	var sent sync.WaitGroup
	for _, phone := range phones {
		sent.Add(1)
		go func(phone *ws.Client) {
			defer sent.Done()
			if err := phone.WriteText([]byte(`{"v":0,"t":"rematch_answer","accept":true}`)); err != nil {
				t.Errorf("send rematch: %v", err)
			}
		}(phone)
	}
	sent.Wait()
	select {
	case err := <-newHand:
		t.Fatalf("rematch hand preceded captured observer snapshot: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	select {
	case <-snapshotDone:
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot did not complete")
	}
	select {
	case err := <-newHand:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rematch did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		watcher.mu.Lock()
		kinds := append([]string(nil), watcher.kinds...)
		watcher.mu.Unlock()
		if len(kinds) >= 2 {
			if kinds[0] != protocol.TState || kinds[1] != protocol.THandStarted {
				t.Fatalf("observer order = %v", kinds)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("observer did not receive rematch hand: %v", kinds)
		}
		time.Sleep(time.Millisecond)
	}
	if sess.HandIndex() != 0 || sess.GameEnded() {
		t.Fatalf("rematch did not progress to a new first hand: hand=%d ended=%v", sess.HandIndex(), sess.GameEnded())
	}
}

func TestRetiredSessionDropsDriverMutex(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	sess := s.session(code)
	driveMu := s.driveMutex(sess)
	if driveMu == nil {
		t.Fatal("active session has no driver mutex")
	}
	driveMu.Lock()
	done := make(chan error, 1)
	go func() { done <- s.driveSync(sess) }()
	s.retireRoom(code)
	s.mu.Lock()
	_, retained := s.drivers[sess]
	s.mu.Unlock()
	if retained {
		driveMu.Unlock()
		t.Fatal("retired session retained a driver mutex")
	}
	if s.driveMutex(sess) != nil {
		driveMu.Unlock()
		t.Fatal("retired session acquired a new driver mutex")
	}
	driveMu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retired session's driver did not stop")
	}
}

func TestConcurrentDriverRequestsSerializeAndRetry(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	sess := s.session(code)
	bots := &gatedBotProvider{
		entered: make(chan struct{}), release: make(chan struct{}), failFirst: true,
	}
	release := sync.OnceFunc(func() { close(bots.release) })
	defer release()
	sess.UseBotProvider(bots)
	sess.UseBotTiers([]string{"h0", "h0", "h0", "h0"})
	room.LockLobby()
	err = room.StartTableWithoutHost(true)
	if err == nil {
		err = sess.BeginAt(0)
	}
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		s.driveAsync(sess)
	}()
	select {
	case <-bots.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first driver did not reach bot")
	}
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		s.driveAsync(sess)
	}()
	select {
	case <-secondDone:
		t.Fatal("concurrent driver ran before the first finished")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case <-firstDone:
	case <-time.After(10 * time.Second):
		t.Fatal("first driver did not finish")
	}
	select {
	case <-secondDone:
	case <-time.After(10 * time.Second):
		t.Fatal("queued driver did not finish")
	}
	if bots.calls.Load() < 2 {
		t.Fatalf("pending request was lost after failure: %d calls", bots.calls.Load())
	}
}

func TestTVLateObserverGetsPublicStateAfterRoom(t *testing.T) {
	for _, game := range []string{"king", "sueca", "bridge"} {
		t.Run(game, func(t *testing.T) {
			s := startTestServer(t, Config{})
			code := createTVRoom(t, s, game)
			phone := dialTest(t, s)
			sendTest(t, phone, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
			readUntil(t, phone, "seat_assigned")
			startTVRoom(t, s, code, http.StatusOK)
			tv := dialTest(t, s)
			sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
			readUntil(t, tv, "room")
			state := readUntil(t, tv, "state")
			if hand := state["hand"]; hand != nil {
				cards, ok := hand.([]any)
				if !ok || len(cards) != 0 {
					t.Fatalf("observer received a private hand: %v", hand)
				}
			}
			if state["you"] != float64(-1) {
				t.Fatalf("observer identity = %v", state["you"])
			}
			if legal := state["legal"]; legal != nil {
				t.Fatalf("observer received private actions: %v", legal)
			}
		})
	}
}
