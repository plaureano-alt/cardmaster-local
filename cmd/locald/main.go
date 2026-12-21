package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"cardmaster-local/localengine"
)

func run() error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	addr := flag.String("addr", ":8765", "listen address")
	loopback := flag.Bool("localhost-only", false, "listen only on loopback")
	cacheDir := flag.String("cache-dir", filepath.Join(cache, "cardmaster-local"), "cache directory")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if host, port, err := net.SplitHostPort(*addr); err == nil && host == "" {
		if port != "0" && !*loopback {
			probe, probeErr := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
			if errors.Is(probeErr, syscall.EADDRINUSE) {
				port = "0"
			} else if probeErr != nil {
				return probeErr
			} else {
				_ = probe.Close()
			}
		}
		*addr = net.JoinHostPort("0.0.0.0", port)
	}
	srv, err := localengine.Start(localengine.Config{Addr: *addr, LocalhostOnly: *loopback, CacheDir: *cacheDir})
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = srv.Close(closeCtx)
	}()
	urls := srv.LANURLs()
	if urls == nil {
		urls = []string{}
	}
	ready := struct {
		Ready   bool     `json:"ready"`
		Port    int      `json:"port"`
		URL     string   `json:"url"`
		LANURLs []string `json:"lan_urls"`
	}{true, srv.Port(), fmt.Sprintf("http://127.0.0.1:%d", srv.Port()), urls}
	if err := json.NewEncoder(os.Stdout).Encode(ready); err != nil {
		return err
	}
	eof := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(eof)
	}()
	select {
	case <-ctx.Done():
	case <-eof:
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
