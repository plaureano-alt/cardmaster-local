package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cardmaster-local/localengine"
)

func run() error {
	addr := flag.String("addr", ":8765", "listen address")
	loopback := flag.Bool("localhost-only", false, "listen only on loopback")
	cacheDir := flag.String("cache-dir", "", "cache directory (defaults to the user cache)")
	upstreamOrigin := flag.String("upstream-origin", "", "news upstream origin (default: CardMaster)")
	upstreamWS := flag.String("upstream-ws", "", "leaderboard upstream websocket (default: CardMaster)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv, err := localengine.Start(localengine.Config{Addr: *addr, LocalhostOnly: *loopback, CacheDir: *cacheDir,
		UpstreamOrigin: *upstreamOrigin, UpstreamWS: *upstreamWS})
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
		Ready      bool     `json:"ready"`
		Port       int      `json:"port"`
		URL        string   `json:"url"`
		LANURLs    []string `json:"lan_urls"`
		InstanceID string   `json:"instance_id"`
	}{true, srv.Port(), srv.URL(), urls, srv.InstanceID()}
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
