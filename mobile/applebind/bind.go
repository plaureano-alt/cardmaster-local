package applebind

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"syscall"
	"time"

	"cardmaster-local/localengine"
	"cardmaster-local/server/protocol"
)

type UpstreamTransport interface {
	Fetch(rawURL string, maxBytes int64) ([]byte, error)
	FetchLeaderboard(wsURL, game string) ([]byte, error)
}

var (
	mu             sync.Mutex
	server         *localengine.Server
	draining       []*localengine.Server
	startLocal     = localengine.Start
	closeLocal     = (*localengine.Server).Close
	preferredPorts = []int{8765, 8766, 8767, 8768}
)

func Start(cacheDir string, localhostOnly bool) (int, error) {
	return StartWithTransport(cacheDir, localhostOnly, nil)
}

func StartWithTransport(cacheDir string, localhostOnly bool, transport UpstreamTransport) (int, error) {
	mu.Lock()
	defer mu.Unlock()
	if server != nil {
		return 0, errors.New("server already started")
	}
	var fetchHook func(context.Context, string, int64) ([]byte, error)
	var boardHook func(context.Context, string, string) (protocol.Leaderboard, error)
	if transport != nil {
		fetchHook = func(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
			type fetchRes struct {
				data []byte
				err  error
			}
			ch := make(chan fetchRes, 1)
			go func() {
				d, err := transport.Fetch(rawURL, limit)
				ch <- fetchRes{d, err}
			}()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case res := <-ch:
				return res.data, res.err
			}
		}
		boardHook = func(ctx context.Context, rawURL, game string) (protocol.Leaderboard, error) {
			type boardRes struct {
				raw []byte
				err error
			}
			ch := make(chan boardRes, 1)
			go func() {
				raw, err := transport.FetchLeaderboard(rawURL, game)
				ch <- boardRes{raw, err}
			}()
			select {
			case <-ctx.Done():
				return protocol.Leaderboard{}, ctx.Err()
			case res := <-ch:
				if res.err != nil {
					return protocol.Leaderboard{}, res.err
				}
				var envelope protocol.Envelope
				if err := json.Unmarshal(res.raw, &envelope); err != nil || envelope.T != protocol.TLeaderboard {
					return protocol.Leaderboard{}, errors.New("invalid upstream board")
				}
				var board protocol.Leaderboard
				if err := json.Unmarshal(res.raw, &board); err != nil {
					return protocol.Leaderboard{}, errors.New("invalid upstream board")
				}
				return board, nil
			}
		}
	}
	for i := 0; i <= len(preferredPorts); i++ {
		port := 0
		if i < len(preferredPorts) {
			port = preferredPorts[i]
		}
		addr := ":" + strconv.Itoa(port)
		s, err := startLocal(localengine.Config{
			Addr:                addr,
			DisablePortFallback: true,
			CacheDir:            cacheDir,
			LocalhostOnly:       localhostOnly,
			UpstreamFetch:       fetchHook,
			UpstreamBoard:       boardHook,
		})
		if err == nil {
			server = s
			return s.Port(), nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) || addr == ":0" {
			return 0, err
		}
	}
	return 0, errors.New("no local port available")
}

func Port() int {
	mu.Lock()
	defer mu.Unlock()
	if server == nil {
		return 0
	}
	return server.Port()
}

// HealthStatus verifies the retained loopback listener without LAN discovery.
func HealthStatus() string {
	mu.Lock()
	defer mu.Unlock()
	if server == nil || server.Closed() || server.Port() <= 0 {
		return "dead"
	}
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(server.Port()))
	resp, err := client.Get("http://" + address + "/api/local/health")
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() && !server.Closed() {
			return "unknown"
		}
		return "dead"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "dead"
	}
	var status struct {
		OK         bool   `json:"ok"`
		LocalMode  bool   `json:"local_mode"`
		Port       int    `json:"port"`
		InstanceID string `json:"instance_id"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&status)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() && !server.Closed() {
		return "unknown"
	}
	if !server.Closed() && err == nil && status.OK && status.LocalMode &&
		status.Port == server.Port() && status.InstanceID == server.InstanceID() {
		return "healthy"
	}
	return "dead"
}

func LANURLsJSON() string {
	mu.Lock()
	defer mu.Unlock()
	urls := []string{}
	if server != nil {
		urls = append(urls, server.LANURLs()...)
	}
	data, _ := json.Marshal(urls)
	return string(data)
}

func InstanceID() string {
	mu.Lock()
	defer mu.Unlock()
	if server == nil {
		return ""
	}
	return server.InstanceID()
}

func ActiveRooms() int {
	mu.Lock()
	defer mu.Unlock()
	if server == nil {
		return 0
	}
	return server.ActiveRooms()
}

func RefreshLAN() {
	mu.Lock()
	defer mu.Unlock()
	if server != nil {
		server.RefreshLAN()
	}
}

func Stop() error {
	mu.Lock()
	defer mu.Unlock()
	if server == nil && len(draining) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pending := draining
	draining = nil
	active := server
	server = nil
	var result error
	if active != nil {
		if err := closeLocal(active, ctx); err != nil {
			draining = append(draining, active)
			result = errors.Join(result, err)
		}
	}
	for _, s := range pending {
		if err := closeLocal(s, ctx); err != nil {
			draining = append(draining, s)
			result = errors.Join(result, err)
		}
	}
	return result
}
