package localengine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/ws"
)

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

func TestTVObserverLeavingKeepsStartedBotRoom(t *testing.T) {
	s := startTestServer(t, Config{})
	code := createTVRoom(t, s, "king")
	tv := dialTest(t, s)
	sendTest(t, tv, fmt.Sprintf(`{"v":0,"t":"observe","code":%q}`, code))
	readUntil(t, tv, "room")
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	sess := s.session(code)
	room.LockLobby()
	err = room.StartTableWithoutHost(true)
	if err == nil {
		err = sess.BeginRandom()
	}
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	if err := tv.Close(); err != nil {
		t.Fatal(err)
	}
	waitForTVObserverRemoval(t, s, code)
	if _, err := s.hub.Room(code); err != nil || s.activeRoomCount() != 1 {
		t.Fatalf("started bot room retired: %v", err)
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
