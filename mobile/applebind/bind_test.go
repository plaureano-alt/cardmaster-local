package applebind

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"cardmaster-local/localengine"
)

func TestProductionPreferredPortsInOrder(t *testing.T) {
	want := []int{8765, 8766, 8767, 8768}
	if !reflect.DeepEqual(preferredPorts, want) {
		t.Fatalf("preferredPorts = %v, want %v", preferredPorts, want)
	}
}

func useFreePreferredPorts(t *testing.T) []int {
	t.Helper()
	var listeners []net.Listener
	var ports []int
	for i := 0; i < 4; i++ {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, ln)
		t.Cleanup(func() { _ = ln.Close() })
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	for _, ln := range listeners {
		if err := ln.Close(); err != nil {
			t.Fatal(err)
		}
	}
	original := preferredPorts
	preferredPorts = ports
	t.Cleanup(func() { preferredPorts = original })
	return ports
}

func TestAppleStartPortHealthStatusAndLANURLs(t *testing.T) {
	useFreePreferredPorts(t)
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		if cfg.LANAddresses != nil {
			t.Fatal("Apple must use native interface discovery")
		}
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	RefreshLAN()
	if got := HealthStatus(); got != "dead" {
		t.Fatalf("missing server = %q", got)
	}
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if port <= 0 || Port() != port || HealthStatus() != "healthy" {
		t.Fatalf("port = %d, current = %d, health = %s", port, Port(), HealthStatus())
	}
	RefreshLAN()
	if LANURLsJSON() != "[]" || InstanceID() == "" || ActiveRooms() != 0 {
		t.Fatalf("URLs = %s, instance = %q, rooms = %d", LANURLsJSON(), InstanceID(), ActiveRooms())
	}
	if _, err := Start(t.TempDir(), true); err == nil {
		t.Fatal("starting twice succeeded")
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if Port() != 0 || InstanceID() != "" || ActiveRooms() != 0 || HealthStatus() != "dead" {
		t.Fatal("stopped server remains visible")
	}
}

func TestApplePreferredPortIsStableAfterRestart(t *testing.T) {
	ports := useFreePreferredPorts(t)
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	cache := t.TempDir()
	for i := 0; i < 2; i++ {
		port, err := Start(cache, true)
		if err != nil {
			t.Fatal(err)
		}
		if port != ports[0] {
			t.Fatalf("cycle %d: preferred port = %d, want %d", i, port, ports[0])
		}
		if err := Stop(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAppleFallsBackWhenPreferredPortIsOccupied(t *testing.T) {
	ports := useFreePreferredPorts(t)
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	occupied, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", ports[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	cache := t.TempDir()
	for cycle := 0; cycle < 2; cycle++ {
		port, err := Start(cache, true)
		if err != nil {
			t.Fatal(err)
		}
		if port != ports[1] || HealthStatus() != "healthy" {
			t.Fatalf("cycle %d: fallback port = %d, health = %s", cycle, port, HealthStatus())
		}
		if err := Stop(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAppleUsesEphemeralPortAfterAllPreferredPortsAreOccupied(t *testing.T) {
	ports := useFreePreferredPorts(t)
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	for _, port := range ports {
		occupied, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = occupied.Close() })
	}
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if port <= 0 || HealthStatus() != "healthy" {
		t.Fatalf("ephemeral port = %d, health = %s", port, HealthStatus())
	}
	for _, blocked := range ports {
		if port == blocked {
			t.Fatalf("ephemeral port %d was occupied", port)
		}
	}
}

func TestAppleDoesNotRetryUnrelatedStartFailure(t *testing.T) {
	useFreePreferredPorts(t)
	original := startLocal
	failure := errors.New("synthetic start failure")
	calls := 0
	startLocal = func(localengine.Config) (*localengine.Server, error) {
		calls++
		return nil, failure
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	if _, err := Start(t.TempDir(), true); !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("error = %v, calls = %d", err, calls)
	}
}

func TestAppleBlockedSiblingAndStopRetry(t *testing.T) {
	useFreePreferredPorts(t)
	originalStart, originalClose := startLocal, closeLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() {
		closeLocal = originalClose
		_ = Stop()
		startLocal = originalStart
	})
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = fmt.Fprint(conn, "POST /api/local/tv-room HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: 128\r\nExpect: 100-continue\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(line, "100 Continue") {
		t.Fatalf("request did not reach handler: %q (%v)", line, err)
	}
	if got := HealthStatus(); got != "healthy" {
		t.Fatalf("blocked sibling health = %q", got)
	}
	closeLocal = func(s *localengine.Server, ctx context.Context) error {
		short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		return s.Close(short)
	}
	if err := Stop(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop error = %v", err)
	}
	if len(draining) != 1 || HealthStatus() != "dead" {
		t.Fatalf("draining = %d, health = %s", len(draining), HealthStatus())
	}
	_ = conn.Close()
	closeLocal = originalClose
	if err := Stop(); err != nil || len(draining) != 0 {
		t.Fatalf("retry error = %v, draining = %d", err, len(draining))
	}
}

func TestAppleHealthStatusDistinguishesTimeoutVsDead(t *testing.T) {
	useFreePreferredPorts(t)
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.CloseListenerForTest(); err != nil {
		t.Fatal(err)
	}
	if got := HealthStatus(); got != "dead" {
		t.Fatalf("closed listener = %q", got)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan string, 1)
	stall := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- r.URL.Path
		<-r.Context().Done()
	})}
	go func() { _ = stall.Serve(ln) }()
	if got := HealthStatus(); got != "unknown" {
		t.Fatalf("timed out listener = %q", got)
	}
	if path := <-entered; path != "/api/local/health" {
		t.Fatalf("probe path = %q", path)
	}
	if server.Closed() || Port() != port {
		t.Fatal("timeout disposed active server")
	}
	_ = stall.Close()
}

func TestAppleHealthRejectsReplacementListener(t *testing.T) {
	useFreePreferredPorts(t)
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"different instance", `{"ok":true,"local_mode":true,"port":%d,"instance_id":"other"}`, http.StatusOK},
		{"malformed", `{`, http.StatusOK},
		{"non-200", ``, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port, err := Start(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = Stop() })
			if err := server.CloseListenerForTest(); err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Fatal(err)
			}
			impostor := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, strings.ReplaceAll(tc.body, "%d", fmt.Sprint(port)))
			})}
			go func() { _ = impostor.Serve(ln) }()
			defer impostor.Close()
			if got := HealthStatus(); got != "dead" {
				t.Fatalf("replacement health = %q", got)
			}
		})
	}
}

type stubUpstreamTransport struct {
	fetchFn func(rawURL string, maxBytes int64) ([]byte, error)
	boardFn func(wsURL, game string) ([]byte, error)
}

func (s stubUpstreamTransport) Fetch(rawURL string, maxBytes int64) ([]byte, error) {
	return s.fetchFn(rawURL, maxBytes)
}

func (s stubUpstreamTransport) FetchLeaderboard(wsURL, game string) ([]byte, error) {
	return s.boardFn(wsURL, game)
}

func TestAppleStartWithTransportUsesNativeUpstream(t *testing.T) {
	useFreePreferredPorts(t)
	fetchSeen := make(chan string, 8)
	boardSeen := make(chan string, 8)
	port, err := StartWithTransport(t.TempDir(), true, stubUpstreamTransport{
		fetchFn: func(rawURL string, maxBytes int64) ([]byte, error) {
			fetchSeen <- rawURL
			return []byte(`{"clippings":[]}`), nil
		},
		boardFn: func(wsURL, game string) ([]byte, error) {
			boardSeen <- game
			return []byte(fmt.Sprintf(`{"v":0,"t":"leaderboard","game":%q,"rows":[{"rank":1,"key":"native","rating":1950}],"me":"hidden"}`, game)), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	if port <= 0 {
		t.Fatalf("port = %d", port)
	}

	gotBoards := map[string]bool{}
	deadline := time.After(3 * time.Second)
	for len(gotBoards) < 3 {
		select {
		case g := <-boardSeen:
			gotBoards[g] = true
		case <-deadline:
			t.Fatalf("timed out waiting for leaderboard calls, got %v", gotBoards)
		}
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/home?lang=en", port))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("home status = %d", resp.StatusCode)
	}
	select {
	case u := <-fetchSeen:
		if !strings.HasPrefix(u, "https://cardmaster.plaureano.com/api/home?lang=") {
			t.Fatalf("unexpected upstream fetch URL %q", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected native Fetch to be invoked")
	}
}
