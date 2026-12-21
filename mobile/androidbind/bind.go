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
	startLocal = localengine.Start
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
	if server == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := server.Close(ctx)
	if err == nil {
		server = nil
	}
	return err
}
