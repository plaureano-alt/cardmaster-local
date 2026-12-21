//go:build !windows

package localengine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"syscall"
	"testing"
	"time"
)

func TestWildcardRestartRetainsPortAfterHTTPAndWebSocket(t *testing.T) {
	first := startTestServer(t, Config{Addr: ":0", LocalhostOnly: true})
	port := first.Port()
	address := fmt.Sprintf("127.0.0.1:%d", port)
	other, err := listenExclusive("tcp4", address)
	if err == nil {
		_ = other.Close()
		t.Fatal("a second listener acquired the active port")
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("active listener error = %v, want EADDRINUSE", err)
	}

	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	resp, err := client.Get(urlFor(first, "/api/local/status"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	socket := dialTest(t, first)
	sendTest(t, socket, `{"v":0,"t":"room_create","game":"king"}`)
	readUntil(t, socket, "seat_assigned")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = first.Close(ctx)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	second := startTestServer(t, Config{Addr: fmt.Sprintf(":%d", port), LocalhostOnly: true})
	if second.Port() != port {
		t.Fatalf("restart bound port %d, want %d", second.Port(), port)
	}
}
