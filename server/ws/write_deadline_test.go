package ws

import (
	"bufio"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

// deadlinePipe exposes actual entry into a blocked net.Pipe write, and records
// the write deadline installed by production before that write.
type deadlinePipe struct {
	net.Conn
	entered  chan struct{}
	deadline chan time.Time
	once     sync.Once
}

func (p *deadlinePipe) SetWriteDeadline(at time.Time) error {
	p.deadline <- at
	return p.Conn.SetWriteDeadline(at)
}

func (p *deadlinePipe) Write(data []byte) (int, error) {
	p.once.Do(func() { close(p.entered) })
	return p.Conn.Write(data)
}

func blockedWriter(t *testing.T) (*Conn, *deadlinePipe, net.Conn) {
	t.Helper()
	server, peer := net.Pipe()
	p := &deadlinePipe{Conn: server, entered: make(chan struct{}), deadline: make(chan time.Time, 4)}
	c := &Conn{nc: p, bw: bufio.NewWriter(p), br: bufio.NewReader(p)}
	t.Cleanup(func() { _ = c.Close(); _ = peer.Close() })
	return c, p, peer
}

func TestStalledWriteDeadlineClosesSocket(t *testing.T) {
	c, p, peer := blockedWriter(t)
	done := make(chan error, 1)
	go func() { done <- c.WriteText([]byte("roster")) }()
	select {
	case <-p.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("write did not enter transport")
	}
	select {
	case deadline := <-p.deadline:
		if deadline.IsZero() || time.Until(deadline) > 5*time.Second {
			t.Fatalf("unbounded write deadline: %v", deadline)
		}
	default:
		t.Fatal("socket write entered without a failure deadline")
	}
	// Expire the real transport deadline without sleeping or waiting out the
	// production budget. This must release every publication waiting on it.
	if err := p.Conn.SetWriteDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatalf("write error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("deadline did not release writer")
	}
	if err := c.WriteText([]byte("later roster")); !errors.Is(err, ErrClosed) {
		t.Fatalf("failed stream reused: %v", err)
	}
	read := make(chan error, 1)
	go func() { _, err := peer.Read(make([]byte, 1)); read <- err }()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("failed socket left open")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("failed socket left peer open")
	}
}

func TestCloseInterruptsStalledWrite(t *testing.T) {
	c, p, _ := blockedWriter(t)
	written, closed := make(chan error, 1), make(chan error, 1)
	go func() { written <- c.WritePing() }()
	select {
	case <-p.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("ping did not enter transport")
	}
	go func() { closed <- c.Close() }()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close waited behind socket writer")
	}
	select {
	case err := <-written:
		if err == nil {
			t.Fatal("closed write succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not interrupt writer")
	}
}
