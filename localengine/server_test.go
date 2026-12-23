package localengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	web "cardmaster-local"
	"cardmaster-local/server/protocol"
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

func TestClosedTracksServerShutdown(t *testing.T) {
	s := startTestServer(t, Config{})
	if s.Closed() {
		t.Fatal("new server is closed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.Closed() {
		t.Fatal("closed server reported open")
	}
}

func sendTest(t *testing.T, c *ws.Client, raw string) {
	t.Helper()
	if err := c.WriteText([]byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestEmoteBroadcastToRoom(t *testing.T) {
	s := startTestServer(t, Config{})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_create","game":"king","nick":"Tester"}`)
	readUntil(t, c, "seat_assigned")
	room := readUntil(t, c, "room")
	peer := dialTest(t, s)
	sendTest(t, peer, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, room["code"]))
	readUntil(t, peer, "seat_assigned")
	sendTest(t, c, `{"v":0,"t":"emote","emote":"palmas"}`)
	for _, client := range []*ws.Client{c, peer} {
		msg := readUntil(t, client, "emote")
		if msg["emote"] != "palmas" || msg["seat"] != float64(0) {
			t.Fatalf("unexpected emote: %v", msg)
		}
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

func TestStatusHasUniqueInstanceID(t *testing.T) {
	first := startTestServer(t, Config{})
	second := startTestServer(t, Config{})
	if len(first.InstanceID()) != 32 || first.InstanceID() == second.InstanceID() {
		t.Fatalf("invalid instance IDs %q %q", first.InstanceID(), second.InstanceID())
	}
	resp, err := http.Get(urlFor(first, "/api/local/status"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status struct {
		InstanceID string `json:"instance_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status.InstanceID != first.InstanceID() {
		t.Fatalf("status identity %q, error %v", status.InstanceID, err)
	}
}

func TestStatusActiveRoomsTracksRoomLifecycle(t *testing.T) {
	s := startTestServer(t, Config{})
	client := &http.Client{Timeout: time.Second}
	count := func() int {
		t.Helper()
		resp, err := client.Get(urlFor(s, "/api/local/status"))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var status struct {
			ActiveRooms *int `json:"active_rooms"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || status.ActiveRooms == nil {
			t.Fatalf("status %d, active_rooms %v", resp.StatusCode, status.ActiveRooms)
		}
		return *status.ActiveRooms
	}
	if got := count(); got != 0 {
		t.Fatalf("initial active rooms = %d, want 0", got)
	}
	host := dialTest(t, s)
	sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, host, "seat_assigned")
	code := readUntil(t, host, "room")["code"].(string)
	if got := count(); got != 1 {
		t.Fatalf("active rooms after create = %d, want 1", got)
	}
	peer := dialTest(t, s)
	sendTest(t, peer, fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))
	readUntil(t, peer, "seat_assigned")
	sendTest(t, peer, `{"v":0,"t":"leave"}`)
	sendTest(t, host, `{"v":0,"t":"leave"}`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := count(); got == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("active rooms did not reach 0 after players left")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWildcardAvoidsOccupiedLoopback(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	other := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"instance_id":"other"}`)
	})}
	go func() { _ = other.Serve(occupied) }()
	defer other.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	s := startTestServer(t, Config{Addr: fmt.Sprintf("0.0.0.0:%d", port)})
	if s.Port() == port {
		t.Fatalf("wildcard stole occupied loopback port %d", port)
	}
	resp, err := http.Get(urlFor(s, "/api/local/status"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status struct {
		InstanceID string `json:"instance_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status.InstanceID != s.InstanceID() {
		t.Fatalf("wrong status identity %q: %v", status.InstanceID, err)
	}
}

func TestWildcardLoopbackPortIsExclusivelyOwned(t *testing.T) {
	for _, host := range []string{"", "0.0.0.0"} {
		t.Run("host="+host, func(t *testing.T) {
			occupied, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer occupied.Close()
			port := occupied.Addr().(*net.TCPAddr).Port
			s := startTestServer(t, Config{Addr: net.JoinHostPort(host, fmt.Sprint(port))})
			if s.Port() == port {
				t.Fatalf("failed to avoid occupied port %d", port)
			}
			addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(s.Port()))
			other, err := net.Listen("tcp", addr)
			if err == nil {
				_ = other.Close()
				t.Fatalf("another listener acquired %s", addr)
			}
		})
	}
}

func TestLiveWildcardAndLoopbackListenersAreExclusive(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
	}{
		{"wildcard-then-loopback", "0.0.0.0", "127.0.0.1"},
		{"loopback-then-wildcard", "127.0.0.1", "0.0.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, err := net.Listen("tcp4", net.JoinHostPort(tc.first, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close()
			port := first.Addr().(*net.TCPAddr).Port
			second, err := listenExclusive("tcp4", net.JoinHostPort(tc.second, strconv.Itoa(port)))
			if err == nil {
				_ = second.Close()
				t.Fatalf("listener %s shared active %s port %d", tc.second, tc.first, port)
			}
			if !errors.Is(err, syscall.EADDRINUSE) {
				t.Fatalf("second listener error = %v, want EADDRINUSE", err)
			}
		})
	}
}

func TestAdvertisedLANAddressesAreBound(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0"})
	urls := s.LANURLs()
	if len(urls) == 0 {
		t.Skip("no LAN listeners available")
	}
	for _, raw := range urls {
		addr := strings.TrimPrefix(raw, "http://")
		other, err := net.Listen("tcp4", addr)
		if err == nil {
			_ = other.Close()
			t.Fatalf("advertised address was not exclusively bound: %s", addr)
		}
	}
}

func TestBusyLANAddressIsNotAdvertised(t *testing.T) {
	addresses, err := candidateLANAddresses()
	if err != nil {
		t.Fatal(err)
	}
	if len(addresses) == 0 {
		t.Skip("no LAN interfaces available")
	}
	blocker, err := net.Listen("tcp4", net.JoinHostPort(addresses[0], "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	port := blocker.Addr().(*net.TCPAddr).Port
	s := startTestServer(t, Config{Addr: fmt.Sprintf(":%d", port)})
	if s.Port() != port {
		t.Fatalf("unexpected loopback fallback: %d, want %d", s.Port(), port)
	}
	blocked := "http://" + net.JoinHostPort(addresses[0], fmt.Sprint(port))
	for _, advertised := range s.LANURLs() {
		if advertised == blocked {
			t.Fatalf("advertised occupied LAN address: %s", blocked)
		}
	}
}

func TestCloseReleasesLANListeners(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0"})
	urls := s.LANURLs()
	if len(urls) == 0 {
		t.Skip("no LAN listeners available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for _, raw := range urls {
		addr := strings.TrimPrefix(raw, "http://")
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			t.Fatalf("LAN listener not released at %s: %v", addr, err)
		}
		_ = ln.Close()
	}
}

func TestLANURLsFollowInterfaceChanges(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0"})
	urls := s.LANURLs()
	if len(urls) == 0 {
		t.Skip("no LAN listener available for interface simulation")
	}
	target := urls[0]
	host, _, err := net.SplitHostPort(strings.TrimPrefix(target, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	setIPs := func(addresses ...string) {
		s.lanMu.Lock()
		s.lanIPsFn = func() ([]string, error) { return addresses, nil }
		s.lanMu.Unlock()
	}
	setIPs()
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("removed interfaces still advertised: %v", got)
	}
	blocker, err := net.Listen("tcp4", strings.TrimPrefix(target, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	setIPs(host)
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("occupied interface was advertised: %v", got)
	}
	_ = blocker.Close()
	if got := s.LANURLs(); len(got) != 1 || got[0] != target {
		t.Fatalf("new interface not advertised: %v", got)
	}
	other, err := net.Listen("tcp4", strings.TrimPrefix(target, "http://"))
	if err == nil {
		_ = other.Close()
		t.Fatal("new LAN address was advertised without an exclusive listener")
	}
	setIPs()
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("removed interface still advertised: %v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	setIPs(host)
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("closed engine advertised an interface: %v", got)
	}
}

func TestLANSyncDiscoveryFailureKeepsOwnedListeners(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0"})
	urls := s.LANURLs()
	if len(urls) == 0 {
		t.Skip("no LAN listener available for interface simulation")
	}
	target := urls[0]
	host, _, err := net.SplitHostPort(strings.TrimPrefix(target, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	s.lanMu.Lock()
	s.lanIPsFn = func() ([]string, error) { return nil, fmt.Errorf("interface lookup unavailable") }
	s.lanMu.Unlock()
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("unknown interfaces were advertised: %v", got)
	}
	other, err := net.Listen("tcp4", strings.TrimPrefix(target, "http://"))
	if err == nil {
		_ = other.Close()
		t.Fatal("lookup failure released a previously owned listener")
	}
	s.lanMu.Lock()
	s.lanIPsFn = func() ([]string, error) { return []string{host}, nil }
	s.lanMu.Unlock()
	if got := s.LANURLs(); len(got) != 1 || got[0] != target {
		t.Fatalf("listener not preserved after recovery: %v", got)
	}
}

func TestLANSyncPartialInterfaceFailureKeepsOwnedListeners(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0"})
	s.lanMu.Lock()
	owned := make(map[string]net.Listener, len(s.lanListeners))
	for address, listener := range s.lanListeners {
		owned[address] = listener
	}
	s.lanMu.Unlock()
	if len(owned) == 0 {
		t.Skip("no LAN listener available for interface simulation")
	}

	ifaces := []net.Interface{
		{Name: "wifi", Flags: net.FlagUp},
		{Name: "hotspot", Flags: net.FlagUp},
	}
	lookup := func(iface net.Interface) ([]net.Addr, error) {
		if iface.Name == "hotspot" {
			return nil, fmt.Errorf("synthetic address lookup failure")
		}
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.0.2.31"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	s.lanMu.Lock()
	s.lanIPsFn = func() ([]string, error) { return candidateLANAddressesFrom(ifaces, lookup) }
	s.lanMu.Unlock()
	if got := s.LANURLs(); len(got) != 0 {
		t.Errorf("partial discovery advertised uncertain interfaces: %v", got)
	}
	s.lanMu.Lock()
	for address, listener := range owned {
		if s.lanListeners[address] != listener {
			t.Errorf("partial lookup released listener for %s", address)
		}
	}
	s.lanMu.Unlock()
	for address := range owned {
		other, err := net.Listen("tcp4", net.JoinHostPort(address, fmt.Sprint(s.Port())))
		if err == nil {
			_ = other.Close()
			t.Errorf("partial lookup released live socket for %s", address)
		}
	}
}

func TestLANBackgroundBindsNewInterfaceWhileIdle(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0", LANPollInterval: 20 * time.Millisecond})
	s.lanMu.Lock()
	var address string
	for address = range s.lanListeners {
		break
	}
	if address == "" {
		s.lanMu.Unlock()
		t.Skip("no LAN listener available for interface simulation")
	}
	s.lanIPsFn = func() ([]string, error) { return nil, nil }
	if err := s.reconcileLANLocked(); err != nil {
		s.lanMu.Unlock()
		t.Fatal(err)
	}
	s.lanIPsFn = func() ([]string, error) { return []string{address}, nil }
	s.lanMu.Unlock()

	// Do not call LANURLs or an API endpoint: an idle server must bind on its own.
	deadline := time.Now().Add(4 * time.Second)
	for {
		s.lanMu.Lock()
		listener := s.lanListeners[address]
		s.lanMu.Unlock()
		if listener != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("new interface was not bound in the background")
		}
		time.Sleep(10 * time.Millisecond)
	}
	other, err := net.Listen("tcp4", net.JoinHostPort(address, fmt.Sprint(s.Port())))
	if err == nil {
		_ = other.Close()
		t.Fatal("background reconciliation did not exclusively bind the new interface")
	}
}

type advertisedListener struct {
	net.Listener
	address *net.TCPAddr
}

func (l *advertisedListener) Addr() net.Addr { return l.address }

func TestRefreshLANUsesCustomAddressesImmediately(t *testing.T) {
	var addressesMu sync.Mutex
	addresses := []string{"10.0.2.15"}
	denied := false
	cfg := Config{
		Addr: ":0", CacheDir: t.TempDir(), lanPollTicks: make(chan time.Time),
		UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1/ws",
		LANAddresses: func() ([]string, error) {
			addressesMu.Lock()
			defer addressesMu.Unlock()
			if denied {
				return nil, os.ErrPermission
			}
			return append([]string(nil), addresses...), nil
		},
		lanListen: func(network, target string) (net.Listener, error) {
			host, port, err := net.SplitHostPort(target)
			if err != nil {
				return nil, err
			}
			ln, err := listenExclusive("tcp4", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			p, _ := strconv.Atoi(port)
			return &advertisedListener{Listener: ln, address: &net.TCPAddr{IP: net.ParseIP(host), Port: p}}, nil
		},
	}
	s, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	want := fmt.Sprintf("http://10.0.2.15:%d", s.Port())
	if got := s.LANURLs(); len(got) != 1 || got[0] != want {
		t.Fatalf("initial URLs = %v, want %s", got, want)
	}
	addressesMu.Lock()
	denied = true
	addressesMu.Unlock()
	s.RefreshLAN()
	addressesMu.Lock()
	denied = false
	addresses = []string{"192.168.1.42"}
	addressesMu.Unlock()
	s.RefreshLAN()
	s.lanMu.Lock()
	_, old := s.lanListeners["10.0.2.15"]
	_, updated := s.lanListeners["192.168.1.42"]
	s.lanMu.Unlock()
	if old || !updated {
		t.Fatalf("RefreshLAN did not reconcile listeners immediately: old=%t updated=%t", old, updated)
	}
	want = fmt.Sprintf("http://192.168.1.42:%d", s.Port())
	if got := s.LANURLs(); len(got) != 1 || got[0] != want {
		t.Fatalf("updated URLs = %v, want %s", got, want)
	}
}

func TestStartRecoversFromInitialLANDiscoveryFailure(t *testing.T) {
	address := "192.0.2.24"
	ticks := make(chan time.Time)
	reconciled := make(chan struct{}, 1)
	bound := make(chan net.Addr, 1)
	calls := 0
	lookup := func() ([]string, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("synthetic interface lookup failure")
		}
		reconciled <- struct{}{}
		return []string{address}, nil
	}
	s, err := startWithLANIPs(Config{
		Addr: ":0", CacheDir: t.TempDir(), lanPollTicks: ticks,
		UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1/ws",
		lanListen: func(network, target string) (net.Listener, error) {
			_, port, err := net.SplitHostPort(target)
			if err != nil {
				return nil, err
			}
			ln, err := listenExclusive("tcp4", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			bound <- ln.Addr()
			p, err := net.LookupPort("tcp", port)
			if err != nil {
				ln.Close()
				return nil, err
			}
			return &advertisedListener{Listener: ln, address: &net.TCPAddr{IP: net.ParseIP(address), Port: p}}, nil
		},
	}, lookup)
	if err != nil {
		t.Fatalf("solo startup failed after LAN discovery error: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("unknown interfaces advertised at startup: %v", got)
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(urlFor(s, "/"))
	if err != nil {
		t.Fatalf("loopback unavailable: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback status = %d", resp.StatusCode)
	}

	// Drive the background poll without invoking the on-demand reconciliation.
	select {
	case ticks <- time.Now():
	case <-time.After(5 * time.Second):
		t.Fatal("background poll did not receive tick")
	}
	select {
	case <-reconciled:
	case <-time.After(5 * time.Second):
		t.Fatal("background poll did not reconcile")
	}
	var owned net.Addr
	select {
	case owned = <-bound:
	case <-time.After(5 * time.Second):
		t.Fatal("background poll did not bind a listener")
	}
	s.lanMu.Lock()
	listener := s.lanListeners[address]
	s.lanMu.Unlock()
	if listener == nil {
		t.Fatal("background reconciliation did not recover")
	}
	want := "http://" + net.JoinHostPort(address, fmt.Sprint(s.Port()))
	if got := s.LANURLs(); len(got) != 1 || got[0] != want {
		t.Fatalf("recovered LAN URLs = %v, want %s", got, want)
	}
	other, err := net.Listen("tcp4", owned.String())
	if err == nil {
		_ = other.Close()
		t.Fatal("recovered LAN address was not exclusively bound")
	}
}

func TestStartKeepsLoopbackAfterLANPermissionDenial(t *testing.T) {
	s, err := startWithLANIPs(Config{
		Addr: ":0", CacheDir: t.TempDir(), LANPollInterval: 20 * time.Millisecond,
		UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1/ws",
	}, func() ([]string, error) {
		return nil, fmt.Errorf("synthetic interface denial: %w", os.ErrPermission)
	})
	if err != nil {
		t.Fatalf("solo startup failed after LAN permission denial: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("permission-denied interfaces advertised: %v", got)
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(urlFor(s, "/"))
	if err != nil {
		t.Fatalf("loopback unavailable: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback status = %d", resp.StatusCode)
	}
}

func TestLANBackgroundStopsAtShutdown(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0", LANPollInterval: 10 * time.Millisecond})
	calls := make(chan struct{}, 16)
	s.lanMu.Lock()
	s.lanIPsFn = func() ([]string, error) {
		select {
		case calls <- struct{}{}:
		default:
		}
		return nil, nil
	}
	s.lanMu.Unlock()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("background reconciliation never ran")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for len(calls) > 0 {
		<-calls
	}
	select {
	case <-calls:
		t.Fatal("background reconciliation ran after shutdown")
	case <-time.After(40 * time.Millisecond):
	}
}

func TestLANSyncStopsAfterSyntheticPermissionDenial(t *testing.T) {
	calls := 0
	s := &Server{lanIPsFn: func() ([]string, error) {
		calls++
		return nil, fmt.Errorf("synthetic interface error: %w", os.ErrPermission)
	}}
	s.lanMu.Lock()
	first := s.reconcileLANLocked()
	second := s.reconcileLANLocked()
	s.lanMu.Unlock()
	if first == nil || second == nil || calls != 1 {
		t.Fatalf("expected one failed discovery, got calls=%d first=%v second=%v", calls, first, second)
	}
}

func TestLANSyncConcurrentClose(t *testing.T) {
	s := startTestServer(t, Config{Addr: ":0"})
	urls := s.LANURLs()
	if len(urls) == 0 {
		t.Skip("no LAN listener available for interface simulation")
	}
	host, _, err := net.SplitHostPort(strings.TrimPrefix(urls[0], "http://"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 20; i++ {
			var addresses []string
			if i%2 == 0 {
				addresses = []string{host}
			}
			s.lanMu.Lock()
			s.lanIPsFn = func() ([]string, error) { return addresses, nil }
			s.lanMu.Unlock()
			_ = s.LANURLs()
		}
	}()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				_ = s.LANURLs()
			}
		}()
	}
	close(start)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = s.Close(ctx)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("closed engine advertised LAN addresses: %v", got)
	}
}

func TestCloseAfterServingDoesNotReturnClosedListenerError(t *testing.T) {
	cache := t.TempDir()
	for i := 0; i < 50; i++ {
		s, err := Start(Config{
			Addr: "127.0.0.1:0", CacheDir: cache,
			UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1/ws",
		})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(s.URL() + "/api/local/status")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err = s.Close(ctx)
		cancel()
		if err != nil {
			t.Fatalf("iteration %d: close: %v", i, err)
		}
	}
}

func TestVerifyInstanceRequiresMatchingStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
		ok   bool
	}{
		{"matching", 200, `{"instance_id":"this-server"}`, true},
		{"other", 200, `{"instance_id":"another-server"}`, false},
		{"error", 503, `{"instance_id":"this-server"}`, false},
		{"invalid", 200, `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			s := &Server{listener: server.Listener, instanceID: "this-server"}
			err := s.verifyInstance()
			if (err == nil) != tc.ok {
				t.Fatalf("status validation: %v", err)
			}
		})
	}
}

func TestURLMatchesBoundAddress(t *testing.T) {
	for _, tc := range []struct {
		name, address, host string
	}{
		{"loopback", "127.0.0.1:0", "127.0.0.1"},
		{"explicit", "127.0.0.2:0", "127.0.0.2"},
		{"wildcard", "0.0.0.0:0", "127.0.0.1"},
		{"explicit-v6", "[::1]:0", "[::1]"},
		{"wildcard-v6", "[::]:0", "[::1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "explicit" {
				ln, err := net.Listen("tcp4", tc.address)
				if err != nil {
					t.Skipf("address unavailable: %v", err)
				}
				conn, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
				_ = ln.Close()
				if err != nil {
					t.Skipf("address unreachable: %v", err)
				}
				_ = conn.Close()
			}
			if strings.Contains(tc.address, "::") {
				ln, err := net.Listen("tcp6", "[::1]:0")
				if err != nil {
					t.Skipf("IPv6 unavailable: %v", err)
				}
				_ = ln.Close()
			}
			s := startTestServer(t, Config{Addr: tc.address})
			expected := fmt.Sprintf("http://%s:%d", tc.host, s.Port())
			if s.URL() != expected {
				t.Fatalf("URL = %q, want %q", s.URL(), expected)
			}
			client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
			resp, err := client.Get(s.URL() + "/api/local/status")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
		})
	}
}

func TestIPv6OnlyWildcardDoesNotAdvertiseIPv4LAN(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 unavailable: %v", err)
	}
	_ = ln.Close()
	s := startTestServer(t, Config{Addr: "[::]:0"})
	if got := s.LANURLs(); len(got) != 0 {
		t.Fatalf("IPv6-only listener advertised IPv4 URLs: %v", got)
	}
}

func TestLocalhostOnlyIPv6Wildcard(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 unavailable: %v", err)
	}
	_ = ln.Close()
	s := startTestServer(t, Config{Addr: "[::]:0", LocalhostOnly: true})
	if got := s.URL(); got != fmt.Sprintf("http://[::1]:%d", s.Port()) {
		t.Fatalf("unexpected local URL: %s", got)
	}
	if len(s.LANURLs()) != 0 {
		t.Fatalf("local listener advertised LAN addresses: %v", s.LANURLs())
	}
}

func TestLocalhostOnlyRejectsExplicitNonLoopback(t *testing.T) {
	s, err := Start(Config{Addr: "192.0.2.25:0", LocalhostOnly: true, CacheDir: t.TempDir()})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Close(ctx)
		t.Fatal("non-loopback address accepted in local-only mode")
	}
}

type addressOnlyListener struct {
	net.Listener
	address net.Addr
}

func (l addressOnlyListener) Addr() net.Addr { return l.address }

func TestURLRetainsExplicitNonLoopbackAddress(t *testing.T) {
	s := &Server{listener: addressOnlyListener{
		address: &net.TCPAddr{IP: net.ParseIP("192.0.2.25"), Port: 4321},
	}}
	if got := s.URL(); got != "http://192.0.2.25:4321" {
		t.Fatalf("unexpected URL: %s", got)
	}
	if urls := s.LANURLs(); len(urls) != 1 || urls[0] != "http://192.0.2.25:4321" {
		t.Fatalf("advertised addresses do not match explicit listener: %v", urls)
	}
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

func TestLeaderboardRefreshDoesNotBlockLobbyCommands(t *testing.T) {
	arrived := make(chan string, 3)
	release := make(chan struct{})
	var releaseOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		req, ok := msg.(*protocol.ReqLeaderboard)
		if !ok {
			return
		}
		arrived <- req.Game
		select {
		case <-time.After(2 * time.Second):
		case <-release:
		}
		raw, _ = protocol.Encode(protocol.Leaderboard{Game: req.Game, Rows: []protocol.LeaderboardEntry{}})
		_ = c.WriteText(raw)
	}))
	defer upstream.Close()
	defer releaseOnce.Do(func() { close(release) })
	s := startTestServer(t, Config{UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http")})
	for {
		select {
		case game := <-arrived:
			if game == "king" {
				goto ready
			}
		case <-time.After(time.Second):
			t.Fatal("upstream refresh did not start")
		}
	}
ready:
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, c, "seat_assigned")
	readUntil(t, c, "room")
	start := time.Now()
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	sendTest(t, c, `{"v":0,"t":"room_rename","name":"responsive"}`)
	for {
		room := readUntil(t, c, "room")
		if room["name"] == "responsive" {
			break
		}
	}
	if elapsed := time.Since(start); elapsed >= 200*time.Millisecond {
		t.Fatalf("lobby command waited for ranking: %v", elapsed)
	}
	releaseOnce.Do(func() { close(release) })
	readUntil(t, c, "leaderboard")
}

func TestCapturedRoomCannotBeJoinedAfterRetirement(t *testing.T) {
	s := startTestServer(t, Config{})
	host := dialTest(t, s)
	sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
	assignment := readUntil(t, host, "seat_assigned")
	token := assignment["token"].(string)
	code := readUntil(t, host, "room")["code"].(string)
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	sess := s.session(code)
	_ = host.Close()
	deadline := time.Now().Add(time.Second)
	for room.SeatState(0) != "disconnected" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if room.SeatState(0) != "disconnected" {
		t.Fatal("host did not detach")
	}
	accepted := make(chan *ws.Conn, 1)
	release := make(chan struct{})
	socketServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		accepted <- conn
		<-release
		_ = conn.Close()
	}))
	defer socketServer.Close()
	defer close(release)
	client, err := ws.Dial("ws" + strings.TrimPrefix(socketServer.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn := <-accepted
	s.retireRoom(code)
	state := &connection{conn: conn}
	checkGone := func() {
		t.Helper()
		_, raw, err := client.ReadMessage()
		var msg protocol.Error
		if err != nil || json.Unmarshal(raw, &msg) != nil || msg.T != "error" || msg.Code != protocol.ErrCodeNoRoom {
			t.Fatalf("retired room response: %s (%v)", raw, err)
		}
	}
	if s.bind(state, room, sess, "ghost") {
		t.Fatal("captured room accepted a seat after retirement")
	}
	checkGone()
	s.resume(state, room, token)
	checkGone()
	if state.room != nil || state.seat != nil {
		t.Fatal("captured room accepted a resume after retirement")
	}
	s.observe(state, room)
	checkGone()
	if state.watching != nil {
		t.Fatal("captured room accepted an observer after retirement")
	}
}

func TestConcurrentJoinsAndRetirement(t *testing.T) {
	s := startTestServer(t, Config{})
	for round := 0; round < 12; round++ {
		host := dialTest(t, s)
		sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
		readUntil(t, host, "seat_assigned")
		code := readUntil(t, host, "room")["code"].(string)
		peers := make([]*ws.Client, 8)
		for i := range peers {
			peers[i] = dialTest(t, s)
		}
		type outcome struct {
			joined bool
			err    error
		}
		results := make(chan outcome, len(peers))
		gate := make(chan struct{})
		for _, peer := range peers {
			go func(peer *ws.Client) {
				<-gate
				if err := peer.WriteText([]byte(fmt.Sprintf(`{"v":0,"t":"join","code":%q}`, code))); err != nil {
					results <- outcome{err: err}
					return
				}
				for {
					_, data, err := peer.ReadMessage()
					if err != nil {
						results <- outcome{err: err}
						return
					}
					var msg map[string]any
					if err := json.Unmarshal(data, &msg); err != nil {
						results <- outcome{err: err}
						return
					}
					if msg["t"] == "seat_assigned" || msg["t"] == "error" {
						results <- outcome{joined: msg["t"] == "seat_assigned"}
						return
					}
				}
			}(peer)
		}
		leaveErr := make(chan error, 1)
		go func() {
			<-gate
			leaveErr <- host.WriteText([]byte(`{"v":0,"t":"leave"}`))
		}()
		close(gate)
		if err := <-leaveErr; err != nil {
			t.Fatal(err)
		}
		joined := false
		for range peers {
			select {
			case result := <-results:
				if result.err != nil {
					t.Fatal(result.err)
				}
				joined = joined || result.joined
			case <-time.After(3 * time.Second):
				t.Fatal("concurrent join did not finish")
			}
		}
		if joined {
			if _, err := s.hub.Room(code); err != nil || s.session(code) == nil {
				t.Fatalf("successful join has no live room: %v", err)
			}
		}
		for _, peer := range peers {
			_ = peer.Close()
		}
		_ = host.Close()
		s.retireRoom(code)
	}
}

func TestRetiredRoomDoesNotArmDetach(t *testing.T) {
	s := startTestServer(t, Config{})
	host := dialTest(t, s)
	sendTest(t, host, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, host, "seat_assigned")
	code := readUntil(t, host, "room")["code"].(string)
	room, err := s.hub.Room(code)
	if err != nil {
		t.Fatal(err)
	}
	s.retireRoom(code)
	_ = host.Close()
	deadline := time.Now().Add(time.Second)
	for {
		s.mu.Lock()
		count := len(s.sockets)
		s.mu.Unlock()
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket did not close")
		}
		time.Sleep(time.Millisecond)
	}
	if state := room.SeatState(0); state != "connected" {
		t.Fatalf("retired room detached and armed grace: %q", state)
	}
}

func TestAssetServeAvoidsSendfileAndTransfersFullBytes(t *testing.T) {
	var rs io.ReadSeeker = assetReadSeeker{}
	if _, ok := rs.(syscall.Conn); ok {
		t.Fatal("assetReadSeeker must not implement syscall.Conn so net/http cannot call sendfile(2)")
	}
	if _, ok := rs.(io.WriterTo); ok {
		t.Fatal("assetReadSeeker must not implement io.WriterTo")
	}

	dir := t.TempDir()
	assetDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetDir, 0700); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("a", 64) + ".jpg"
	payload := bytes.Repeat([]byte("JPEGDATA"), 1024) // 8192 bytes (> 512-byte sniff prefix)
	if err := os.WriteFile(filepath.Join(assetDir, name), payload, 0600); err != nil {
		t.Fatal(err)
	}

	s := startTestServer(t, Config{CacheDir: dir, LocalhostOnly: true})
	resp, err := http.Get(urlFor(s, "/magazine-asset/"+name))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(body, payload) {
		t.Fatalf("full GET status=%d len=%d want=%d err=%v", resp.StatusCode, len(body), len(payload), err)
	}

	req, err := http.NewRequest(http.MethodGet, urlFor(s, "/magazine-asset/"+name), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-600")
	ranged, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer ranged.Body.Close()
	part, err := io.ReadAll(ranged.Body)
	if err != nil || ranged.StatusCode != http.StatusPartialContent || !bytes.Equal(part, payload[:601]) {
		t.Fatalf("ranged GET status=%d len=%d want=601 err=%v", ranged.StatusCode, len(part), err)
	}
}
