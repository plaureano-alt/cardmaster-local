package androidbind

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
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
	lanMu      sync.Mutex
	lanAddrs   []string
)

// UpdateLANAddresses supplies the Android network stack's current LAN addresses.
func UpdateLANAddresses(csv string) {
	var addresses []string
	seen := make(map[string]bool)
	for _, value := range strings.Split(csv, ",") {
		value = strings.TrimSpace(value)
		if strings.Contains(value, ":") {
			continue
		}
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			continue
		}
		address := ip.To4().String()
		if !seen[address] {
			addresses = append(addresses, address)
			seen[address] = true
		}
	}
	mu.Lock()
	defer mu.Unlock()
	lanMu.Lock()
	lanAddrs = addresses
	lanMu.Unlock()
	if server != nil {
		server.RefreshLAN()
	}
}

func currentLANAddresses() ([]string, error) {
	lanMu.Lock()
	defer lanMu.Unlock()
	return append([]string(nil), lanAddrs...), nil
}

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
		LANAddresses:  currentLANAddresses,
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
	if !server.Closed() && resp.StatusCode == http.StatusOK && err == nil &&
		status.OK && status.LocalMode && status.Port == server.Port() && status.InstanceID == server.InstanceID() {
		return "healthy"
	}
	return "dead"
}

func Healthy() bool { return HealthStatus() == "healthy" }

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
