package androidbind

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"cardmaster-local/localengine"
)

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
	if _, err := fmt.Fprint(conn, "POST /api/local/tv-room HTTP/1.1\r\nHost: localhost\r\nContent-Length: 128\r\nExpect: 100-continue\r\n\r\n"); err != nil {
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
	_ = conn.Close()
	closeLocal = originalClose
	if port, err := Start(dir, true); err != nil || port <= 0 {
		t.Fatalf("restart port = %d, error = %v", port, err)
	}
}

func TestHealthyRequiresServingMatchingInstance(t *testing.T) {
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
