package localengine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	mrand "math/rand"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	web "cardmaster-local"
	"cardmaster-local/server/hub"
	"cardmaster-local/server/live"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

type Config struct {
	Addr                string
	DisablePortFallback bool
	LocalhostOnly       bool
	CacheDir            string
	UpstreamOrigin      string
	UpstreamWS          string
	UpstreamFetch       func(ctx context.Context, rawURL string, limit int64) ([]byte, error)
	UpstreamBoard       func(ctx context.Context, rawURL, game string) (protocol.Leaderboard, error)
	LANPollInterval     time.Duration
	TVAttachGrace       time.Duration
	LANAddresses        func() ([]string, error)
	lanPollTicks        <-chan time.Time
	lanListen           func(string, string) (net.Listener, error)
}

type Server struct {
	cfg               Config
	listener          net.Listener
	lanMu             sync.Mutex
	lanListeners      map[string]net.Listener
	lanIPsFn          func() ([]string, error)
	lanDynamic        bool
	lanClosed         bool
	lanDenied         error
	lanLastError      string
	lanInitialUnknown bool
	http              *http.Server
	cancel            context.CancelFunc
	ctx               context.Context
	hub               *hub.Hub
	mu                sync.Mutex
	closed            bool
	bg                sync.WaitGroup
	sessions          map[string]*live.Session
	tvRooms           map[string]bool
	drivers           map[*live.Session]*sync.Mutex
	sockets           map[*ws.Conn]*connection
	cacheMu           sync.RWMutex
	cache             cacheData
	refresh           sync.Mutex
	homeMu            sync.Mutex
	homeFlight        chan struct{}
	homeLast          time.Time
	topMu             sync.Mutex
	topFlights        map[string]*topCall
	instanceID        string
}

func Start(cfg Config) (*Server, error) {
	lookup := cfg.LANAddresses
	if lookup == nil {
		lookup = candidateLANAddresses
	}
	return startWithLANIPs(cfg, lookup)
}

func startWithLANIPs(cfg Config, lanIPsFn func() ([]string, error)) (*Server, error) {
	if cfg.Addr == "" {
		cfg.Addr = ":8765"
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(host)
	wildcard := host == "" || (ip != nil && ip.IsUnspecified())
	ipv6Wildcard := wildcard && ip != nil && ip.To4() == nil
	network := "tcp"
	if wildcard {
		if ipv6Wildcard {
			host, network = "::1", "tcp6"
		} else {
			host, network = "127.0.0.1", "tcp4"
		}
	} else if cfg.LocalhostOnly {
		if host == "localhost" {
			host, network = "127.0.0.1", "tcp4"
		} else if ip == nil || !ip.IsLoopback() {
			return nil, errors.New("localhost-only requires a loopback address")
		}
	}
	var identity [16]byte
	if _, err := rand.Read(identity[:]); err != nil {
		return nil, err
	}
	listener, err := listenExclusive(network, net.JoinHostPort(host, port))
	if isAddressInUse(err) && port != "0" && !cfg.DisablePortFallback {
		listener, err = listenExclusive(network, net.JoinHostPort(host, "0"))
	}
	if err != nil {
		return nil, err
	}
	if cfg.CacheDir == "" {
		base, e := os.UserCacheDir()
		if e != nil {
			listener.Close()
			return nil, e
		}
		cfg.CacheDir = filepath.Join(base, "cardmaster-local")
	}
	if err := os.MkdirAll(filepath.Join(cfg.CacheDir, "assets"), 0700); err != nil {
		listener.Close()
		return nil, err
	}
	if info, err := os.Lstat(filepath.Join(cfg.CacheDir, "assets")); err != nil || !info.IsDir() {
		listener.Close()
		return nil, errors.New("invalid asset directory")
	}
	if cfg.UpstreamOrigin == "" {
		cfg.UpstreamOrigin = "https://cardmaster.plaureano.com"
	}
	if cfg.UpstreamWS == "" {
		cfg.UpstreamWS = "wss://cardmaster.plaureano.com/ws"
	}
	if cfg.LANPollInterval <= 0 {
		cfg.LANPollInterval = 3 * time.Second
	}
	if cfg.TVAttachGrace <= 0 {
		cfg.TVAttachGrace = 30 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{cfg: cfg, listener: listener, ctx: ctx, cancel: cancel, hub: hub.NewHub(), sessions: map[string]*live.Session{}, tvRooms: map[string]bool{}, sockets: map[*ws.Conn]*connection{}, instanceID: hex.EncodeToString(identity[:])}
	s.hub.SetListener(s)
	if err := s.loadCache(); err != nil {
		cancel()
		listener.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/local/status", s.status)
	mux.HandleFunc("/api/local/health", s.health)
	mux.HandleFunc("/api/local/tv-room", s.createTVRoom)
	mux.HandleFunc("/api/local/tv-room/", s.startTVRoom)
	mux.HandleFunc("/api/home", s.home)
	mux.HandleFunc("/magazine-asset/", s.asset)
	mux.HandleFunc("/ws", s.serveWS)
	mux.Handle("/locales/", http.StripPrefix("/locales/", http.FileServer(http.FS(web.LocalesFS))))
	mux.Handle("/", http.FileServer(http.FS(web.WebFS)))
	var ready atomic.Bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() && r.URL.Path != "/api/local/status" && r.URL.Path != "/api/local/health" {
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	})
	s.http = &http.Server{Handler: handler}
	s.lanDynamic = wildcard && !cfg.LocalhostOnly && !ipv6Wildcard
	s.lanIPsFn = lanIPsFn
	s.lanListeners = make(map[string]net.Listener)
	abort := func() {
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		if s.Close(ctx) != nil {
			_ = s.http.Close()
		}
		stop()
	}
	go func() { _ = s.http.Serve(s.listener) }()
	if s.lanDynamic {
		s.lanMu.Lock()
		s.lanInitialUnknown = s.syncLANLocked() != nil
		s.lanMu.Unlock()
	}
	if wildcard {
		if err := s.verifyInstance(); err != nil {
			abort()
			return nil, err
		}
	}
	ready.Store(true)
	if s.lanDynamic {
		s.launch(s.pollLAN)
	}
	s.startHomeRefresh(false)
	for _, game := range []string{"king", "sueca", "bridge"} {
		s.startTopRefresh(game)
	}
	return s, nil
}

func (s *Server) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *Server) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) InstanceID() string { return s.instanceID }

func (s *Server) ActiveRooms() int { return s.activeRoomCount() }

func (s *Server) pollLAN() {
	ticks := s.cfg.lanPollTicks
	if ticks == nil {
		ticker := time.NewTicker(s.cfg.LANPollInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticks:
			s.lanMu.Lock()
			if !s.lanClosed {
				_ = s.syncLANLocked()
			}
			s.lanMu.Unlock()
		}
	}
}

func (s *Server) verifyInstance() error {
	client := &http.Client{
		Timeout:       time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(s.URL() + "/api/local/status")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var status struct {
		InstanceID string `json:"instance_id"`
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New("status endpoint unavailable")
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&status); err != nil {
		return err
	}
	if status.InstanceID != s.instanceID {
		return errors.New("status identity mismatch")
	}
	return nil
}

func (s *Server) Close(ctx context.Context) error {
	s.cancel()
	s.lanMu.Lock()
	s.lanClosed = true
	listeners := make([]net.Listener, 0, len(s.lanListeners)+1)
	listeners = append(listeners, s.listener)
	for _, ln := range s.lanListeners {
		listeners = append(listeners, ln)
	}
	s.lanMu.Unlock()
	s.mu.Lock()
	s.closed = true
	for c := range s.sockets {
		_ = c.Close()
	}
	s.mu.Unlock()
	err := s.http.Shutdown(ctx)
	for _, ln := range listeners {
		_ = ln.Close()
	}
	done := make(chan struct{})
	go func() {
		for _, code := range s.hub.Codes() {
			s.retireRoom(code)
		}
		s.bg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		if err == nil {
			err = ctx.Err()
		}
	}
	return err
}

func (s *Server) launch(fn func()) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.bg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.bg.Done()
		fn()
	}()
	return true
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"local_mode": true, "port": s.Port(), "lan_urls": s.LANURLs(), "instance_id": s.InstanceID(), "active_rooms": s.activeRoomCount()})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "local_mode": true, "port": s.Port(), "instance_id": s.InstanceID()})
}

func allowTVPost(w http.ResponseWriter, r *http.Request, requireJSON bool) bool {
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) > 0 {
		origin, err := url.Parse(origins[0])
		if len(origins) != 1 || err != nil || origin.Scheme != "http" || origin.Host != r.Host ||
			origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return false
		}
	}
	if requireJSON {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
			return false
		}
	}
	return true
}

func (s *Server) createTVRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !allowTVPost(w, r, true) {
		return
	}
	var input struct {
		Game string `json:"game"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&input); err != nil || !knownGame(input.Game) {
		http.Error(w, "invalid game", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	room, err := s.hub.Create(input.Game)
	if err != nil {
		http.Error(w, "room unavailable", http.StatusInternalServerError)
		return
	}
	if err := room.ConfigureLobby(live.Seats, "", false, 0); err != nil {
		s.retireRoom(room.Code)
		http.Error(w, "room unavailable", http.StatusInternalServerError)
		return
	}
	sess := live.NewWithSource(room, mrand.NewSource(time.Now().UnixNano()))
	sess.DelegateRescueDrive()
	sess.EnableObserverState()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.retireRoom(room.Code)
		http.Error(w, "server closed", http.StatusServiceUnavailable)
		return
	}
	s.sessions[room.Code] = sess
	s.tvRooms[room.Code] = true
	s.mu.Unlock()
	s.launch(func() {
		timer := time.NewTimer(s.cfg.TVAttachGrace)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		room.LockLobby()
		defer room.UnlockLobby()
		if s.activeSession(room) == sess && sess.Phase() == live.PhaseLobby &&
			sess.Observers() == 0 && !room.HasReturningOwner() {
			s.retireRoomLocked(room)
		}
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"code": room.Code, "game": input.Game})
}

func (s *Server) startTVRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !allowTVPost(w, r, r.ContentLength != 0) {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/local/tv-room/")
	code, suffix, ok := strings.Cut(path, "/")
	if !ok || suffix != "start" {
		http.NotFound(w, r)
		return
	}
	room, err := s.hub.Room(code)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	room.LockLobby()
	defer room.UnlockLobby()
	s.mu.Lock()
	tv := s.tvRooms[code]
	s.mu.Unlock()
	sess := s.activeSession(room)
	if !tv || sess == nil {
		http.NotFound(w, r)
		return
	}
	if sess.Phase() != live.PhaseLobby {
		http.Error(w, "room cannot start", http.StatusConflict)
		return
	}
	// Once dealt, a failed seated-socket delivery cannot undo the start.
	if err := s.startRoomLocked(room, sess, -1, true); err != nil && room.HandIndex() < 0 {
		http.Error(w, "room cannot start", http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{"started": true, "code": code})
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	s.cacheMu.RLock()
	raw := s.cache.HomeEN
	if lang == "pt" {
		raw = s.cache.HomePT
	}
	empty := len(raw) == 0 || string(raw) == "null" || string(raw) == "{}"
	cachedAt := s.cache.CachedAt
	s.cacheMu.RUnlock()
	if empty {
		s.startHomeRefresh(true)
	} else if when, err := time.Parse(time.RFC3339, cachedAt); err != nil || time.Since(when) > 30*time.Second {
		s.startHomeRefresh(false)
	}
	s.homeMu.Lock()
	syncing := s.homeFlight != nil
	s.homeMu.Unlock()
	s.cacheMu.RLock()
	raw = s.cache.HomeEN
	if lang == "pt" {
		raw = s.cache.HomePT
	}
	var home map[string]any
	_ = json.Unmarshal(raw, &home)
	if home == nil {
		home = map[string]any{}
	}
	home["cached_at"] = s.cache.CachedAt
	s.cacheMu.RUnlock()
	home["local_mode"] = true
	home["syncing"] = syncing
	home["lan_urls"] = s.LANURLs()
	if isLoopbackRemoteAddr(r.RemoteAddr) {
		if nick := defaultDesktopNick(); nick != "" {
			home["default_nick"] = nick
		}
	}
	for _, key := range []string{"manuals", "clippings", "meet_players"} {
		if _, ok := home[key]; !ok {
			home[key] = []any{}
		}
	}
	if _, ok := home["clippings_by_game"]; !ok {
		home["clippings_by_game"] = map[string]any{}
	}
	if _, ok := home["portraits"]; !ok {
		home["portraits"] = map[string]any{}
	}
	writeJSON(w, home)
}

type assetReadSeeker struct {
	r *os.File
}

func (a assetReadSeeker) Read(p []byte) (int, error) { return a.r.Read(p) }

func (a assetReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return a.r.Seek(offset, whence)
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Path)
	if r.URL.Path != "/magazine-asset/"+name || !validAssetName(name) {
		http.NotFound(w, r)
		return
	}
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	path := filepath.Join(s.cfg.CacheDir, "assets", name)
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		http.NotFound(w, r)
		return
	}
	// Wrap f so net/http never switches to Darwin sendfile(2), which fails after
	// the 512-byte sniff prefix inside the macOS App Sandbox.
	http.ServeContent(w, r, name, after.ModTime(), assetReadSeeker{r: f})
}

func portString(port int) string { return strconv.Itoa(port) }
