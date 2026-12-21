package localengine

import (
	"bufio"
	"bytes"
	"encoding/json"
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
	for _, body := range []string{`{"game":"other"}`, `{`, `{"game":"king"}{}`} {
		resp, err := http.Post(urlFor(s, "/api/local/tv-room"), "application/json", strings.NewReader(body))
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
	startTVRoom(t, s, "UNKNOWN-00", http.StatusNotFound)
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
		s.drive(sess)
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
			s.drive(sess)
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
	for _, event := range sess.Events() {
		if event.Type == protocol.THandStarted {
			hands = append(hands, event.Payload.(protocol.HandStarted).Index)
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

func TestConcurrentDriverRequestsCoalesceAndRetry(t *testing.T) {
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
		s.drive(sess)
	}()
	select {
	case <-bots.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first driver did not reach bot")
	}
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		s.drive(sess)
	}()
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("concurrent request did not coalesce")
	}
	release()
	select {
	case <-firstDone:
	case <-time.After(10 * time.Second):
		t.Fatal("coalesced driver did not finish")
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
