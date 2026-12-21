package androidbind

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"cardmaster-local/localengine"
)

var (
	mu         sync.Mutex
	server     *localengine.Server
	draining   []*localengine.Server
	startLocal = localengine.Start
	closeLocal = (*localengine.Server).Close
)

func Start(cacheDir string, localhostOnly bool) (int, error) {
	mu.Lock()
	defer mu.Unlock()
	if server != nil {
		return 0, errors.New("server already started")
	}
	s, err := startLocal(localengine.Config{
		Addr:          ":0",
		CacheDir:      cacheDir,
		LocalhostOnly: localhostOnly,
	})
	if err != nil {
		return 0, err
	}
	server = s
	return s.Port(), nil
}

func Port() int {
	mu.Lock()
	defer mu.Unlock()
	if server == nil {
		return 0
	}
	return server.Port()
}

// Healthy reports the in-process lifecycle state without a network probe.
func Healthy() bool {
	mu.Lock()
	defer mu.Unlock()
	return server != nil && !server.Closed()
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
