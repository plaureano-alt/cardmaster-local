package localengine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	web "cardmaster-local"
	"cardmaster-local/server/ws"
)

func startTestServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:0"
	}
	if cfg.CacheDir == "" {
		cfg.CacheDir = t.TempDir()
	}
	if cfg.UpstreamOrigin == "" {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
	}
	if cfg.UpstreamWS == "" {
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
	}
	s, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return s
}

func urlFor(s *Server, path string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", s.Port(), path)
}

func dialTest(t *testing.T, s *Server) *ws.Client {
	t.Helper()
	c, err := ws.Dial(strings.Replace(urlFor(s, "/ws"), "http://", "ws://", 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func sendTest(t *testing.T, c *ws.Client, raw string) {
	t.Helper()
	if err := c.WriteText([]byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func readUntil(t *testing.T, c *ws.Client, kind string) map[string]any {
	t.Helper()
	result := make(chan map[string]any, 1)
	errs := make(chan error, 1)
	go func() {
		for {
			_, b, err := c.ReadMessage()
			if err != nil {
				errs <- err
				return
			}
			var msg map[string]any
			if err := json.Unmarshal(b, &msg); err != nil {
				errs <- err
				return
			}
			if msg["t"] == kind || msg["t"] == "error" {
				result <- msg
				return
			}
		}
	}()
	select {
	case msg := <-result:
		if msg["t"] == "error" {
			t.Fatalf("unexpected server error: %v", msg)
		}
		return msg
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		_ = c.Close()
		t.Fatalf("timed out waiting for %s", kind)
	}
	return nil
}

func TestStartEphemeralPortFallback(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	s := startTestServer(t, Config{Addr: occupied.Addr().String(), LocalhostOnly: true})
	if s.Port() == 0 || s.Port() == occupied.Addr().(*net.TCPAddr).Port {
		t.Fatalf("fallback port: %d", s.Port())
	}
	resp, err := http.Get(urlFor(s, "/api/local/status"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status struct {
		LocalMode bool     `json:"local_mode"`
		Port      int      `json:"port"`
		LANURLs   []string `json:"lan_urls"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if !status.LocalMode || status.Port != s.Port() || len(status.LANURLs) != 0 {
		t.Fatalf("status: %+v", status)
	}
	page, err := http.Get(urlFor(s, "/"))
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	body, err := io.ReadAll(page.Body)
	if err != nil || page.StatusCode != 200 || !strings.Contains(string(body), "<html") || strings.Contains(string(body), "login-dialog") {
		t.Fatalf("index status=%d err=%v", page.StatusCode, err)
	}
}

func TestEmbeddedFileSystems(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(string) (io.ReadCloser, error)
		file string
	}{
		{"client", func(name string) (io.ReadCloser, error) { return web.WebFS.Open(name) }, "index.html"},
		{"locales", func(name string) (io.ReadCloser, error) { return web.LocalesFS.Open(name) }, "en.json"},
	} {
		f, err := tc.open(tc.file)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		_ = f.Close()
	}
}

func TestPlayLocalTableVsBots(t *testing.T) {
	s := startTestServer(t, Config{})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_create","game":"king","nick":"Tester"}`)
	readUntil(t, c, "seat_assigned")
	sendTest(t, c, `{"v":0,"t":"room_start"}`)
	state := readUntil(t, c, "state")
	for state["phase"] == "lobby" || state["expected_seat"] != float64(0) {
		state = readUntil(t, c, "state")
	}
	hand, ok := state["hand"].([]any)
	if !ok || len(hand) == 0 {
		t.Fatalf("state missing hand: %v", state)
	}
	legal, ok := state["legal"].(map[string]any)
	if !ok {
		t.Fatalf("state missing legal moves: %v", state)
	}
	var action, event string
	if legal["pass"] == true {
		action, event = `{"pass":true}`, "bid_passed"
	} else if bids, ok := legal["bid"].([]any); ok && len(bids) != 0 {
		action, event = fmt.Sprintf(`{"bid":%q}`, bids[0].(string)), "bid_placed"
	} else if plays, ok := legal["play"].([]any); ok && len(plays) != 0 {
		action, event = fmt.Sprintf(`{"play":%q}`, plays[0].(string)), "trick_played"
	} else {
		t.Fatalf("no playable first decision: %v", legal)
	}
	sendTest(t, c, `{"v":0,"t":"action","move":`+action+`}`)
	frame := readUntil(t, c, event)
	for frame["seat"] != float64(0) {
		frame = readUntil(t, c, event)
	}
}

func TestRoomListRespectsCursor(t *testing.T) {
	s := startTestServer(t, Config{})
	for i := 0; i < 3; i++ {
		c := dialTest(t, s)
		sendTest(t, c, `{"v":0,"t":"room_create","game":"king"}`)
		readUntil(t, c, "seat_assigned")
	}
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_list","limit":1}`)
	first := readUntil(t, c, "rooms")
	rows := first["rooms"].([]any)
	cursor, ok := first["next"].(string)
	if !ok || cursor == "" || len(rows) != 1 {
		t.Fatalf("first page: %v", first)
	}
	firstCode := rows[0].(map[string]any)["code"]
	sendTest(t, c, fmt.Sprintf(`{"v":0,"t":"room_list","limit":1,"after":%q}`, cursor))
	second := readUntil(t, c, "rooms")
	rows = second["rooms"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["code"] == firstCode {
		t.Fatalf("second page: %v", second)
	}
}

func TestLeavingPlayerIsReplacedByBot(t *testing.T) {
	s := startTestServer(t, Config{})
	host := dialTest(t, s)
	sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, host, "seat_assigned")
	room := readUntil(t, host, "room")
	code := room["code"].(string)
	peer := dialTest(t, s)
	sendTest(t, peer, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	assigned := readUntil(t, peer, "seat_assigned")
	seat := int(assigned["seat"].(float64))
	sendTest(t, host, `{"v":0,"t":"room_start"}`)
	readUntil(t, host, "hand_started")
	sendTest(t, peer, `{"v":0,"t":"leave"}`)
	sess := s.session(code)
	deadline := time.Now().Add(5 * time.Second)
	for (sess.Room().SeatState(seat) != "bot" || sess.Actor(seat) != "bot") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := sess.Actor(seat); got != "bot" {
		t.Fatalf("leaving seat is driven by %q, want bot", got)
	}
}

func TestLobbySettingsPublishRoster(t *testing.T) {
	s := startTestServer(t, Config{})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, c, "seat_assigned")
	readUntil(t, c, "room")
	sendTest(t, c, `{"v":0,"t":"room_rename","name":"Friday table"}`)
	room := readUntil(t, c, "room")
	for room["name"] != "Friday table" {
		room = readUntil(t, c, "room")
	}
	sendTest(t, c, `{"v":0,"t":"room_visibility","private":true}`)
	room = readUntil(t, c, "room")
	for room["private"] != true {
		room = readUntil(t, c, "room")
	}
	sendTest(t, c, `{"v":0,"t":"seat_mode","seat":1,"mode":"bot"}`)
	room = readUntil(t, c, "room")
	seats := room["seats"].([]any)
	if seats[1].(map[string]any)["bot_slot"] != true {
		t.Fatalf("bot reservation missing: %v", room)
	}
}

func TestAllGamesStart(t *testing.T) {
	for _, game := range []string{"king", "sueca", "bridge"} {
		t.Run(game, func(t *testing.T) {
			s := startTestServer(t, Config{})
			c := dialTest(t, s)
			sendTest(t, c, fmt.Sprintf(`{"v":0,"t":"room_create","game":%q}`, game))
			readUntil(t, c, "seat_assigned")
			sendTest(t, c, `{"v":0,"t":"room_start"}`)
			readUntil(t, c, "hand_started")
		})
	}
}

func TestObserveAndResume(t *testing.T) {
	s := startTestServer(t, Config{})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_create","game":"king","nick":"Player"}`)
	assignment := readUntil(t, c, "seat_assigned")
	token := assignment["token"].(string)
	room := readUntil(t, c, "room")
	code := room["code"].(string)
	watcher := dialTest(t, s)
	sendTest(t, watcher, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	observed := readUntil(t, watcher, "room")
	if observed["code"] != code {
		t.Fatalf("wrong observed room: %v", observed)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	replacement := dialTest(t, s)
	sendTest(t, replacement, fmt.Sprintf(`{"v":0,"t":"resume","code":%q,"token":%q}`, code, token))
	restored := readUntil(t, replacement, "seat_assigned")
	if restored["token"] != token || restored["seat"] != assignment["seat"] {
		t.Fatalf("wrong resumed seat: %v", restored)
	}
}

func TestTimeoutRescueStaysBotOnNextHand(t *testing.T) {
	s := startTestServer(t, Config{})
	s.hub.SetGrace(30 * time.Millisecond)
	host := dialTest(t, s)
	sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, host, "seat_assigned")
	room := readUntil(t, host, "room")
	code := room["code"].(string)
	peer := dialTest(t, s)
	sendTest(t, peer, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	assignment := readUntil(t, peer, "seat_assigned")
	seat := int(assignment["seat"].(float64))
	sendTest(t, host, `{"v":0,"t":"room_start"}`)
	readUntil(t, host, "hand_started")
	_ = peer.Close()
	sess := s.session(code)
	deadline := time.Now().Add(5 * time.Second)
	for (sess.Room().SeatState(seat) != "bot" || sess.Actor(seat) != "bot") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sess.Room().SeatState(seat) != "bot" || sess.Actor(seat) != "bot" {
		t.Fatal("seat was not rescued")
	}
	if err := sess.FillBots(); err != nil {
		t.Fatal(err)
	}
	if got := sess.Actor(seat); got != "bot" {
		t.Fatalf("rescued seat after refill = %q", got)
	}
}

func TestLoopbackBindHasNoLANURLs(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(addr, func(t *testing.T) {
			probe, err := net.Listen("tcp", addr)
			if err != nil {
				t.Skipf("loopback unavailable: %v", err)
			}
			_ = probe.Close()
			s := startTestServer(t, Config{Addr: addr})
			if got := s.LANURLs(); got != nil {
				t.Fatalf("loopback server advertised LAN URLs: %v", got)
			}
		})
	}
}

func TestSessionEvictedAfterLastPlayerLeaves(t *testing.T) {
	for _, playing := range []bool{false, true} {
		t.Run(fmt.Sprintf("playing=%v", playing), func(t *testing.T) {
			s := startTestServer(t, Config{})
			host := dialTest(t, s)
			sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
			readUntil(t, host, "seat_assigned")
			code := readUntil(t, host, "room")["code"].(string)
			peer := dialTest(t, s)
			sendTest(t, peer, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
			readUntil(t, peer, "seat_assigned")
			if playing {
				sendTest(t, host, `{"v":0,"t":"room_start"}`)
				readUntil(t, host, "hand_started")
			}
			sendTest(t, peer, `{"v":0,"t":"leave"}`)
			sendTest(t, host, `{"v":0,"t":"leave"}`)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				s.mu.Lock()
				count := len(s.sessions)
				s.mu.Unlock()
				_, err := s.hub.Room(code)
				if count == 0 && err != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			s.mu.Lock()
			count := len(s.sessions)
			s.mu.Unlock()
			t.Fatalf("session count after players leave: %d", count)
		})
	}
}

func TestFailedCreationDoesNotLeaveSession(t *testing.T) {
	s := startTestServer(t, Config{})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_create","game":"king","seat_plan":[{"seat":0,"mode":"bot"},{"seat":1,"mode":"bot"},{"seat":2,"mode":"bot"},{"seat":3,"mode":"bot"}]}`)
	type reply struct {
		data []byte
		err  error
	}
	ch := make(chan reply, 1)
	go func() {
		_, data, err := c.ReadMessage()
		ch <- reply{data, err}
	}()
	select {
	case got := <-ch:
		var msg map[string]any
		if got.err != nil || json.Unmarshal(got.data, &msg) != nil || msg["t"] != "error" {
			t.Fatalf("expected rejected creation: %s (%v)", got.data, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("creation did not finish")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		count := len(s.sessions)
		s.mu.Unlock()
		if count == 0 && s.hub.Count() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("failed creation retained a room or session")
}
