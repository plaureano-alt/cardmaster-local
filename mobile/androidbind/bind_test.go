package androidbind

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"cardmaster-local/localengine"
)

func TestUpdateLANAddressesFeedsRunningServer(t *testing.T) {
	// UDP connect selects a local address without enumerating interfaces or sending traffic.
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		t.Skipf("no local route for listener integration: %v", err)
	}
	host := conn.LocalAddr().(*net.UDPAddr).IP.String()
	_ = conn.Close()
	if ip := net.ParseIP(host); ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
		t.Skipf("no usable local IPv4 listener address: %s", host)
	}
	original := startLocal
	var seenMu sync.Mutex
	var seen []string
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		if cfg.LANAddresses == nil {
			t.Fatal("Android must supply addresses instead of enumerating interfaces")
		}
		lookup := cfg.LANAddresses
		cfg.LANAddresses = func() ([]string, error) {
			addrs, err := lookup()
			seenMu.Lock()
			seen = append([]string(nil), addrs...)
			seenMu.Unlock()
			// Translate the selected Android test address to this host's bindable IP.
			if len(addrs) == 2 && addrs[0] == "192.168.1.42" {
				return []string{host}, err
			}
			return nil, err
		}
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() {
		_ = Stop()
		UpdateLANAddresses("")
		startLocal = original
	})
	UpdateLANAddresses("10.0.2.15")
	port, err := Start(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	seenMu.Lock()
	initial := append([]string(nil), seen...)
	seenMu.Unlock()
	if !reflect.DeepEqual(initial, []string{"10.0.2.15"}) || LANURLsJSON() != "[]" {
		t.Fatalf("initial addresses = %v, URLs = %s", initial, LANURLsJSON())
	}
	UpdateLANAddresses("192.168.1.42,10.0.2.15")
	seenMu.Lock()
	updated := append([]string(nil), seen...)
	seenMu.Unlock()
	if !reflect.DeepEqual(updated, []string{"192.168.1.42", "10.0.2.15"}) {
		t.Fatalf("updated addresses = %v", updated)
	}
	var urls []string
	if err := json.Unmarshal([]byte(LANURLsJSON()), &urls); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("http://%s:%d", host, port)
	if !reflect.DeepEqual(urls, []string{want}) {
		t.Fatalf("updated URLs = %v, want %s", urls, want)
	}
	UpdateLANAddresses("")
	if got := LANURLsJSON(); got != "[]" {
		t.Fatalf("removed addresses still advertised: %s", got)
	}
}

func TestUpdateLANAddressesFiltersInvalidIPv4AndReturnsCopy(t *testing.T) {
	UpdateLANAddresses("10.0.2.15, 192.168.1.42,10.0.2.15,::1,::ffff:192.168.1.5,127.0.0.1,169.254.1.2,invalid")
	t.Cleanup(func() { UpdateLANAddresses("") })
	got, err := currentLANAddresses()
	if err != nil || !reflect.DeepEqual(got, []string{"10.0.2.15", "192.168.1.42"}) {
		t.Fatalf("addresses = %v, error = %v", got, err)
	}
	got[0] = "1.2.3.4"
	again, _ := currentLANAddresses()
	if again[0] != "10.0.2.15" {
		t.Fatalf("caller mutated shared addresses: %v", again)
	}
}

func TestStartStopPortAndLANURLsJSON(t *testing.T) {
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { startLocal = original })
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	if port <= 0 || Port() != port {
		t.Fatalf("port = %d, current = %d", port, Port())
	}
	if got := LANURLsJSON(); got != "[]" {
		t.Fatalf("LAN URLs = %s", got)
	}
	if InstanceID() == "" || ActiveRooms() != 0 {
		t.Fatalf("instance = %q, rooms = %d", InstanceID(), ActiveRooms())
	}
	if _, err := Start(t.TempDir(), true); err == nil {
		t.Fatal("starting twice succeeded")
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if Port() != 0 || InstanceID() != "" || ActiveRooms() != 0 {
		t.Fatal("server remains visible after stopping")
	}
}

func TestStopErrorClearsClosedServerAndAllowsRestart(t *testing.T) {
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
	dir := t.TempDir()
	port, err := Start(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "POST /api/local/tv-room HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: 128\r\nExpect: 100-continue\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(line, "100 Continue") {
		t.Fatalf("request did not reach handler: %q (%v)", line, err)
	}
	closeLocal = func(s *localengine.Server, ctx context.Context) error {
		deadline, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		return s.Close(deadline)
	}
	if err := Stop(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop error = %v", err)
	}
	if got := Port(); got != 0 {
		t.Fatalf("closed server still reports port %d", got)
	}
	if len(draining) != 1 {
		t.Fatalf("draining servers = %d, want 1", len(draining))
	}
	_ = conn.Close()
	closeLocal = originalClose
	if err := Stop(); err != nil {
		t.Fatalf("retry stop: %v", err)
	}
	if len(draining) != 0 {
		t.Fatalf("draining servers after retry = %d", len(draining))
	}
	if port, err := Start(dir, true); err != nil || port <= 0 {
		t.Fatalf("restart port = %d, error = %v", port, err)
	}
}

func TestHealthyWhileRequestRemainsBlocked(t *testing.T) {
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() {
		_ = Stop()
		startLocal = original
	})
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprint(conn, "POST /api/local/tv-room HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: 128\r\nExpect: 100-continue\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(line, "100 Continue") {
		t.Fatalf("request did not reach handler: %q (%v)", line, err)
	}
	timer := time.NewTimer(1600 * time.Millisecond)
	defer timer.Stop()
	<-timer.C
	if !Healthy() {
		t.Fatal("active server reported unhealthy while handler was blocked")
	}
	_ = conn.Close()
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if Healthy() {
		t.Fatal("stopped server reported healthy")
	}
}

func TestHealthyDetectsUnexpectedListenerClose(t *testing.T) {
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() {
		_ = Stop()
		startLocal = original
	})
	if _, err := Start(t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	if !Healthy() {
		t.Fatal("running server reported unhealthy")
	}
	if err := server.CloseListenerForTest(); err != nil {
		t.Fatal(err)
	}
	if server.Closed() {
		t.Fatal("listener failure unexpectedly marked server closed")
	}
	if Healthy() {
		t.Fatal("server with a closed listener reported healthy")
	}
}

func TestHealthyRejectsUnexpectedListenerReplacement(t *testing.T) {
	tests := []struct {
		name       string
		localMode  bool
		wrongPort  bool
		wrongID    bool
		statusCode int
		malformed  bool
	}{
		{name: "different instance", localMode: true, wrongID: true, statusCode: http.StatusOK},
		{name: "not local mode", statusCode: http.StatusOK},
		{name: "different port", localMode: true, wrongPort: true, statusCode: http.StatusOK},
		{name: "non-OK status", localMode: true, statusCode: http.StatusServiceUnavailable},
		{name: "malformed status", localMode: true, statusCode: http.StatusOK, malformed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := startLocal
			startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
				cfg.UpstreamOrigin = "http://127.0.0.1:1"
				cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
				return localengine.Start(cfg)
			}
			t.Cleanup(func() {
				_ = Stop()
				startLocal = original
			})
			port, err := Start(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			id := server.InstanceID()
			if err := server.CloseListenerForTest(); err != nil {
				t.Fatal(err)
			}
			if server.Closed() {
				t.Fatal("listener failure unexpectedly marked server closed")
			}
			listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Fatal(err)
			}
			impostor := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/local/health" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tt.statusCode)
				if tt.malformed {
					_, _ = fmt.Fprint(w, "{")
					return
				}
				responsePort, responseID := port, id
				if tt.wrongPort {
					responsePort = 0
				}
				if tt.wrongID {
					responseID = "other"
				}
				_, _ = fmt.Fprintf(w, `{"ok":true,"local_mode":%t,"port":%d,"instance_id":%q}`, tt.localMode, responsePort, responseID)
			})}
			go func() { _ = impostor.Serve(listener) }()
			defer impostor.Close()
			if Healthy() {
				t.Fatal("replacement listener reported healthy")
			}
		})
	}
}

func TestHealthStatusTimeoutIsUnknownAndRefusalIsDead(t *testing.T) {
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { _ = Stop(); startLocal = original })
	if got := HealthStatus(); got != "dead" {
		t.Fatalf("missing server = %q", got)
	}
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := HealthStatus(); got != "healthy" {
		t.Fatalf("live server = %q", got)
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
	defer stall.Close()
	if got := HealthStatus(); got != "unknown" {
		t.Fatalf("timed out live server = %q", got)
	}
	if path := <-entered; path != "/api/local/health" {
		t.Fatalf("probe path = %q", path)
	}
	if server.Closed() || Port() != port {
		t.Fatal("timeout disposed active server")
	}
}

func TestHealthStatusNonOKIsDeadEvenIfBodyStalls(t *testing.T) {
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
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	stall := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})}
	go func() { _ = stall.Serve(ln) }()
	defer stall.Close()
	if got := HealthStatus(); got != "dead" {
		t.Fatalf("non-OK response = %q", got)
	}
}

func TestStopRetriesAllDrainingServersAndClosesActive(t *testing.T) {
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
	failure := errors.New("still draining")
	failing := map[*localengine.Server]bool{}
	calls := map[*localengine.Server]int{}
	closeLocal = func(s *localengine.Server, ctx context.Context) error {
		calls[s]++
		if err := originalClose(s, ctx); err != nil {
			return err
		}
		if failing[s] {
			return failure
		}
		return nil
	}
	dir := t.TempDir()
	if _, err := Start(dir, true); err != nil {
		t.Fatal(err)
	}
	first := server
	failing[first] = true
	if err := Stop(); !errors.Is(err, failure) {
		t.Fatalf("first stop error = %v", err)
	}
	if _, err := Start(dir, true); err != nil {
		t.Fatal(err)
	}
	second := server
	failing[second] = true
	if err := Stop(); !errors.Is(err, failure) || len(draining) != 2 {
		t.Fatalf("second stop error = %v, draining = %d", err, len(draining))
	}
	if _, err := Start(dir, true); err != nil {
		t.Fatal(err)
	}
	third := server
	failing[first] = false
	if err := Stop(); !errors.Is(err, failure) {
		t.Fatalf("third stop error = %v", err)
	}
	if Port() != 0 || len(draining) != 1 || draining[0] != second {
		t.Fatalf("active or draining state is wrong, port = %d, draining = %d", Port(), len(draining))
	}
	if calls[first] != 3 || calls[second] != 2 || calls[third] != 1 {
		t.Fatalf("close calls = %d, %d, %d", calls[first], calls[second], calls[third])
	}
	failing[second] = false
	if err := Stop(); err != nil || len(draining) != 0 {
		t.Fatalf("final retry error = %v, draining = %d", err, len(draining))
	}
}

func TestHealthyRejectsClosedServerEvenIfPortIsReused(t *testing.T) {
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() {
		_ = Stop()
		startLocal = original
	})
	if Healthy() {
		t.Fatal("missing server reported healthy")
	}
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if !Healthy() {
		t.Fatal("running server reported unhealthy")
	}
	if err := server.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if Healthy() {
		t.Fatal("closed server reported healthy")
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	impostor := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"local_mode":true,"port":%d,"instance_id":"other"}`, port)
	})}
	go func() { _ = impostor.Serve(listener) }()
	defer impostor.Close()
	if Healthy() {
		t.Fatal("different instance reported healthy")
	}
}
