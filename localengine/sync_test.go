package localengine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

func TestEmptyHomeReturnsWhileBootRefreshIsBlocked(t *testing.T) {
	started := make(chan struct{}, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{UpstreamOrigin: upstream.URL})
	<-started
	request := httptest.NewRequest("GET", "/api/home?lang=en", nil)
	recorder := httptest.NewRecorder()
	start := time.Now()
	s.home(recorder, request)
	if elapsed := time.Since(start); elapsed >= 10*time.Millisecond {
		t.Fatalf("empty home blocked for %v", elapsed)
	}
	var home map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	if home["syncing"] != true || home["local_mode"] != true {
		t.Fatalf("expected syncing local response: %v", home)
	}
}

func TestLeaderboardIncludesGameCacheTime(t *testing.T) {
	dir := t.TempDir()
	seed := `{"home_en":{},"home_pt":{},"cached_at":"2026-12-20T00:00:00Z","top10":{"king":{"game":"king","rows":[],"cached_at":"2026-12-21T10:00:00Z"},"sueca":{"game":"sueca","rows":[],"cached_at":"2026-12-19T10:00:00Z"}}}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	msg := readUntil(t, c, "leaderboard")
	if msg["cached_at"] != "2026-12-21T10:00:00Z" {
		t.Fatalf("missing game-specific timestamp: %v", msg)
	}
}

func TestNewsRefreshKeepsValidImagesWhenAnotherFails(t *testing.T) {
	var revision atomic.Bool
	good := "/magazine-asset/" + strings.Repeat("a", 64) + ".png"
	bad := "/magazine-asset/" + strings.Repeat("b", 64) + ".png"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			items := []map[string]string{{"title": "old", "image": good}}
			if revision.Load() {
				items = []map[string]string{{"title": "new", "image": bad}, {"title": "valid", "image": good}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"clippings": items})
		} else if r.URL.Path == bad {
			http.Error(w, "offline", http.StatusServiceUnavailable)
		} else {
			_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 4, 4)))
		}
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{UpstreamOrigin: upstream.URL})
	<-s.startHomeRefresh(true)
	revision.Store(true)
	s.refreshHome()
	s.cacheMu.RLock()
	raw := append([]byte(nil), s.cache.HomeEN...)
	s.cacheMu.RUnlock()
	var home struct {
		Clippings []struct {
			Title string `json:"title"`
			Image string `json:"image"`
		} `json:"clippings"`
	}
	if err := json.Unmarshal(raw, &home); err != nil || len(home.Clippings) != 2 ||
		home.Clippings[0].Title != "new" || home.Clippings[0].Image != "" || home.Clippings[1].Image == "" {
		t.Fatalf("unexpected refreshed news: %s (%v)", raw, err)
	}
}

func TestUnsupportedNewsImagesDoNotAbortRefresh(t *testing.T) {
	for _, ext := range []string{"webp", "svg"} {
		t.Run(ext, func(t *testing.T) {
			var revision atomic.Bool
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/home" {
					imageURL := "/magazine-asset/" + strings.Repeat("a", 64) + ".png"
					title := "old"
					if revision.Load() {
						imageURL = "/magazine-asset/" + strings.Repeat("c", 64) + "." + ext
						title = "new"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"title": title, "image": imageURL})
				} else if strings.HasSuffix(r.URL.Path, ".png") {
					_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 4, 4)))
				} else {
					_, _ = io.WriteString(w, "unsupported")
				}
			}))
			defer upstream.Close()
			s := startTestServer(t, Config{UpstreamOrigin: upstream.URL})
			<-s.startHomeRefresh(true)
			revision.Store(true)
			s.refreshHome()
			s.cacheMu.RLock()
			raw := string(s.cache.HomeEN)
			s.cacheMu.RUnlock()
			if !strings.Contains(raw, `"title":"new"`) || !strings.Contains(raw, `"image":""`) {
				t.Fatalf("unsupported image broke news: %s", raw)
			}
		})
	}
}

func TestUpstreamTimeoutAndErrorPreservesCache(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			http.Error(w, "offline", http.StatusInternalServerError)
			return
		}
		<-r.Context().Done()
	}))
	defer upstream.Close()
	dir := t.TempDir()
	seed := `{"home_en":{"manuals":[{"title":"Stored manual"}],"clippings":[]},"home_pt":{},"top10":{"king":{"game":"king","rows":[{"rank":1,"key":"a","rating":1234,"games_played":5}]}},"cached_at":"2026-12-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL, UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http") + "/ws"})
	begin := time.Now()
	resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var home map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&home); err != nil {
		t.Fatal(err)
	}
	if time.Since(begin) >= 500*time.Millisecond || home["local_mode"] != true {
		t.Fatalf("home blocked or mode missing: elapsed=%v home=%v", time.Since(begin), home)
	}
	raw, _ := json.Marshal(home["manuals"])
	if !strings.Contains(string(raw), "Stored manual") {
		t.Fatalf("missing cached manual: %s", raw)
	}
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	msg := readUntil(t, c, "leaderboard")
	rows, ok := msg["rows"].([]any)
	if !ok || len(rows) != 1 || rows[0].(map[string]any)["rating"] != float64(1234) {
		t.Fatalf("missing cached rows: %v", msg)
	}
}

func TestTopRefreshIsCachedForNextStart(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			http.Error(w, "offline", http.StatusInternalServerError)
			return
		}
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		request, ok := msg.(*protocol.ReqLeaderboard)
		if !ok || request.Game != "sueca" {
			return
		}
		data, _ := protocol.Encode(protocol.Leaderboard{Game: "sueca", CachedAt: "1999-01-01T00:00:00Z", Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: "first", Rating: 1800}}})
		_ = c.WriteText(data)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL, UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http") + "/ws"})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"sueca"}`)
	first := readUntil(t, c, "leaderboard")
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(first["cached_at"])); err != nil {
		t.Fatalf("fresh leaderboard lacks cache time: %v", first)
	}
	if first["cached_at"] == "1999-01-01T00:00:00Z" {
		t.Fatalf("leaderboard reused upstream time instead of local cache time: %v", first)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, err := os.ReadFile(filepath.Join(dir, "cache.json"))
		if err == nil && strings.Contains(string(raw), `"first"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("updated board was not saved")
		}
		time.Sleep(10 * time.Millisecond)
	}
	next := startTestServer(t, Config{CacheDir: dir})
	c2 := dialTest(t, next)
	sendTest(t, c2, `{"v":0,"t":"req_leaderboard","game":"sueca"}`)
	msg := readUntil(t, c2, "leaderboard")
	rows, ok := msg["rows"].([]any)
	if !ok || len(rows) != 1 || rows[0].(map[string]any)["key"] != "first" {
		t.Fatalf("updated board not loaded: %v", msg)
	}
}

func TestCloseCancelsRefreshWithoutSavingPartialHome(t *testing.T) {
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			_ = json.NewEncoder(w).Encode(map[string]any{"clippings": []map[string]string{{"image": "/magazine-asset/" + strings.Repeat("a", 64) + ".png"}}})
			return
		}
		started <- struct{}{}
		<-r.Context().Done()
		stopped <- struct{}{}
	}))
	defer upstream.Close()
	dir := t.TempDir()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("image refresh did not begin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("refresh request did not stop")
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "cache.json")); !os.IsNotExist(err) {
		t.Fatalf("cancelled refresh saved a partial home: %v", err)
	}
}

func TestUpstreamBoardTLSValidation(t *testing.T) {
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
		data, _ := protocol.Encode(protocol.Leaderboard{Game: "king", Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: "tls", Rating: 1900}}})
		_ = c.WriteText(data)
	}))
	upstream.Config.ErrorLog = log.New(io.Discard, "", 0)
	upstream.StartTLS()
	defer upstream.Close()
	address := "wss" + strings.TrimPrefix(upstream.URL, "https")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := upstreamBoard(ctx, address, "king", nil); err == nil {
		t.Fatal("accepted an untrusted certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	board, err := upstreamBoard(ctx, address, "king", roots)
	if err != nil || len(board.Rows) != 1 || board.Rows[0].Key != "tls" {
		t.Fatalf("trusted board: %+v, %v", board, err)
	}
}

func TestFailedThumbnailRefreshKeepsPriorImage(t *testing.T) {
	var offline atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			title := "first"
			if offline.Load() {
				title = "second"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"clippings": []map[string]string{{
				"title": title, "image": "/magazine-asset/" + strings.Repeat("a", 64) + ".png",
			}}})
			return
		}
		if offline.Load() {
			http.Error(w, "offline", http.StatusInternalServerError)
			return
		}
		img := image.NewRGBA(image.Rect(0, 0, 40, 40))
		img.Set(2, 2, color.RGBA{R: 255, A: 255})
		_ = png.Encode(w, img)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.cacheMu.RLock()
		ready := s.cache.CachedAt != ""
		s.cacheMu.RUnlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("initial refresh did not complete")
		}
		time.Sleep(10 * time.Millisecond)
	}
	readHome := func() (string, string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, "cache.json"))
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			Home struct {
				Clippings []struct {
					Title string `json:"title"`
					Image string `json:"image"`
				} `json:"clippings"`
			} `json:"home_en"`
		}
		if err := json.Unmarshal(raw, &saved); err != nil || len(saved.Home.Clippings) != 1 {
			t.Fatalf("cached home: %v", err)
		}
		return saved.Home.Clippings[0].Title, saved.Home.Clippings[0].Image
	}
	_, old := readHome()
	if old == "" {
		t.Fatal("initial image missing")
	}
	offline.Store(true)
	s.refreshHome()
	title, current := readHome()
	if title != "second" || current != old {
		t.Fatalf("refresh lost prior image: title=%q old=%q new=%q", title, old, current)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", filepath.Base(current))); err != nil {
		t.Fatalf("prior image not present: %v", err)
	}
}

func TestBootBoardsAndConcurrentFreshReplies(t *testing.T) {
	var fresh atomic.Bool
	var mu sync.Mutex
	seen := map[string]int{}
	arrived := make(chan string, 8)
	release := make(chan struct{})
	var releaseOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		req, ok := msg.(*protocol.ReqLeaderboard)
		if !ok {
			return
		}
		key := "boot-" + req.Game
		if fresh.Load() {
			mu.Lock()
			seen[req.Game]++
			mu.Unlock()
			arrived <- req.Game
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			key = "fresh-" + req.Game
		}
		data, _ := protocol.Encode(protocol.Leaderboard{Game: req.Game, Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: key}}})
		_ = c.WriteText(data)
	}))
	defer upstream.Close()
	defer releaseOnce.Do(func() { close(release) })
	s := startTestServer(t, Config{UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http")})
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.cacheMu.RLock()
		ready := true
		for _, game := range []string{"king", "sueca", "bridge"} {
			board := s.cache.Top10[game]
			if len(board.Rows) != 1 || board.Rows[0].Key != "boot-"+game {
				ready = false
			}
		}
		s.cacheMu.RUnlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("boot did not populate all three boards")
		}
		time.Sleep(10 * time.Millisecond)
	}
	fresh.Store(true)
	clients := []*ws.Client{dialTest(t, s), dialTest(t, s), dialTest(t, s)}
	games := []string{"king", "king", "sueca"}
	type answer struct {
		index int
		data  []byte
		err   error
	}
	answers := make(chan answer, len(clients))
	for i, c := range clients {
		sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"`+games[i]+`"}`)
		go func(i int, c *ws.Client) {
			_, data, err := c.ReadMessage()
			answers <- answer{i, data, err}
		}(i, c)
	}
	gamesArrived := map[string]bool{}
	for len(gamesArrived) < 2 {
		select {
		case game := <-arrived:
			gamesArrived[game] = true
		case got := <-answers:
			t.Fatalf("reply arrived before upstream refresh: %s (%v)", got.data, got.err)
		case <-time.After(2 * time.Second):
			t.Fatal("independent game refreshes did not start")
		}
	}
	select {
	case got := <-answers:
		t.Fatalf("reply arrived before refresh completed: %s (%v)", got.data, got.err)
	case <-time.After(100 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	for range clients {
		select {
		case got := <-answers:
			var board protocol.Leaderboard
			if got.err != nil || json.Unmarshal(got.data, &board) != nil || len(board.Rows) != 1 || board.Rows[0].Key != "fresh-"+games[got.index] {
				t.Fatalf("fresh board for %s: %s (%v)", games[got.index], got.data, got.err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("fresh board not returned")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["king"] != 1 || seen["sueca"] != 1 {
		t.Fatalf("in-flight requests not shared by game: %v", seen)
	}
}

func TestFirstHomeReturnsImmediatelyAndRefreshesOnline(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]any{"manuals": []map[string]string{{"title": "Fresh news"}}})
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{UpstreamOrigin: upstream.URL})
	resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(body), `"syncing":true`) {
		t.Fatalf("first home missed syncing status: %s (%v)", body, err)
	}
	<-s.startHomeRefresh(true)
	resp, err = http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(body), "Fresh news") {
		t.Fatalf("refreshed home missed online data: %s (%v)", body, err)
	}
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer offline.Close()
	fallback := startTestServer(t, Config{UpstreamOrigin: offline.URL})
	start := time.Now()
	resp, err = http.Get(urlFor(fallback, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || time.Since(start) > time.Second || !strings.Contains(string(body), `"local_mode":true`) {
		t.Fatalf("offline home: %s (%v, %v)", body, err, time.Since(start))
	}
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer hanging.Close()
	waiting := startTestServer(t, Config{UpstreamOrigin: hanging.URL})
	start = time.Now()
	resp, err = http.Get(urlFor(waiting, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || time.Since(start) > 500*time.Millisecond || !strings.Contains(string(body), `"local_mode":true`) {
		t.Fatalf("timed-out home: %s (%v, %v)", body, err, time.Since(start))
	}
}

func TestSlowOnlineLanguagesRefreshInBackground(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1800 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]any{"manuals": []map[string]string{{"title": "slow online"}}})
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{UpstreamOrigin: upstream.URL})
	start := time.Now()
	resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(data), `"syncing":true`) || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("slow first home blocked: %s (%v, %v)", data, err, time.Since(start))
	}
	<-s.startHomeRefresh(true)
	resp, err = http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(data), "slow online") {
		t.Fatalf("background home missing: %s (%v)", data, err)
	}
}

func TestRefreshPrunesCrashAssetsBeforeStaging(t *testing.T) {
	dir := t.TempDir()
	assetDir := filepath.Join(dir, "assets")
	if err := os.Mkdir(assetDir, 0700); err != nil {
		t.Fatal(err)
	}
	oldName := strings.Repeat("a", 64) + ".jpg"
	orphan := filepath.Join(assetDir, strings.Repeat("b", 64)+".jpg")
	var oldImage bytes.Buffer
	if err := jpeg.Encode(&oldImage, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, oldName), oldImage.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(assetDir, "notes.tmp")
	if err := os.WriteFile(unrelated, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(orphan)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(1800000); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	source := "/magazine-asset/" + strings.Repeat("c", 64) + ".png"
	old := map[string]any{
		"home_en":   map[string]any{"title": "old", "image": "/magazine-asset/" + oldName},
		"home_pt":   map[string]any{},
		"top10":     map[string]any{},
		"asset_map": map[string]string{source: "/magazine-asset/" + oldName},
	}
	data, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			_ = json.NewEncoder(w).Encode(map[string]any{"title": "fresh", "padding": strings.Repeat("x", 200000), "image": source})
			return
		}
		img := image.NewRGBA(image.Rect(0, 0, 40, 40))
		img.Set(2, 2, color.RGBA{R: 255, A: 255})
		_ = png.Encode(w, img)
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	raw, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || !strings.Contains(string(raw), `"fresh"`) {
		t.Fatalf("refresh did not use recovered space: %v", err)
	}
	var saved cacheData
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	var home map[string]any
	if err := json.Unmarshal(saved.HomeEN, &home); err != nil {
		t.Fatal(err)
	}
	newImage, ok := home["image"].(string)
	if !ok || newImage == "" {
		t.Fatalf("missing refreshed thumbnail: %v", home["image"])
	}
	if _, err := os.Stat(filepath.Join(assetDir, filepath.Base(newImage))); err != nil {
		t.Fatalf("refreshed asset missing: %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("crash asset retained: %v", err)
	}
	if data, err := os.ReadFile(unrelated); err != nil || string(data) != "preserve" {
		t.Fatalf("unrelated file changed during refresh: %v", err)
	}
	var total int64
	if err := filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return err
	}); err != nil || total >= cacheLimit {
		t.Fatalf("cache size %d: %v", total, err)
	}
}

func TestPruneKeepsEveryCommittedReference(t *testing.T) {
	dir := t.TempDir()
	assetDir := filepath.Join(dir, "assets")
	if err := os.Mkdir(assetDir, 0700); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("d", 64) + ".jpg"
	if err := os.WriteFile(filepath.Join(assetDir, name), []byte("referenced"), 0600); err != nil {
		t.Fatal(err)
	}
	old := `{"home_en":{"padding":"` + strings.Repeat("x", 1800000) + `"},"home_pt":{},"top10":{},"extra":{"image":"/magazine-asset/` + name + `"}}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"padding": strings.Repeat("y", 800000)})
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	if _, err := os.Stat(filepath.Join(assetDir, name)); err != nil {
		t.Fatalf("still-committed reference was removed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || string(data) != old {
		t.Fatal("uncommittable refresh changed committed cache")
	}
}

func TestFailedThumbnailRefreshReplacesLegacyNewsWithoutImage(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("b", 64) + ".jpg"
	if err := os.WriteFile(filepath.Join(assets, name), []byte("existing image"), 0600); err != nil {
		t.Fatal(err)
	}
	old := `{"home_en":{"clippings":[{"title":"Old","image":"/magazine-asset/` + name + `"}]},"home_pt":{},"top10":{},"cached_at":"2026-12-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			_ = json.NewEncoder(w).Encode(map[string]any{"clippings": []map[string]string{{"title": "New", "image": "/magazine-asset/" + strings.Repeat("a", 64) + ".png"}}})
			return
		}
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	raw, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || !strings.Contains(string(raw), `"title":"New"`) || !strings.Contains(string(raw), `"image":""`) {
		t.Fatalf("news not refreshed without unsupported image: %s (%v)", raw, err)
	}
	if _, err := os.Stat(filepath.Join(assets, name)); !os.IsNotExist(err) {
		t.Fatalf("unreferenced legacy asset retained: %v", err)
	}
}

func TestUncommittableRefreshKeepsOldAssets(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("c", 64) + ".jpg"
	if err := os.WriteFile(filepath.Join(assets, name), []byte("existing image"), 0600); err != nil {
		t.Fatal(err)
	}
	old := `{"home_en":{"padding":"` + strings.Repeat("x", 1700000) + `","image":"/magazine-asset/` + name + `"},"home_pt":{},"top10":{},"cached_at":"2026-12-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"padding": strings.Repeat("y", 800000)})
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	raw, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || string(raw) != old {
		t.Fatal("uncommittable refresh changed cached data")
	}
	if _, err := os.Stat(filepath.Join(assets, name)); err != nil {
		t.Fatalf("old thumbnail removed before commit: %v", err)
	}
}

func TestBoardTimeoutFallsBackToCachedRows(t *testing.T) {
	arrived := make(chan string, 3)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		if req, ok := msg.(*protocol.ReqLeaderboard); ok {
			arrived <- req.Game
		}
		_, _, _ = c.ReadMessage()
	}))
	defer upstream.Close()
	dir := t.TempDir()
	seed := `{"home_en":{},"home_pt":{},"top10":{"king":{"game":"king","rows":[{"rank":1,"key":"cached","rating":1300}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir, UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http")})
	for {
		select {
		case game := <-arrived:
			if game == "king" {
				goto ready
			}
		case <-time.After(time.Second):
			t.Fatal("boot board request did not start")
		}
	}
ready:
	c := dialTest(t, s)
	start := time.Now()
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	msg := readUntil(t, c, "leaderboard")
	rows, ok := msg["rows"].([]any)
	if !ok || len(rows) != 1 || rows[0].(map[string]any)["key"] != "cached" || time.Since(start) > 4*time.Second {
		t.Fatalf("timeout fallback: %v (%v)", msg, time.Since(start))
	}
}

func TestStaleHomeReturnsCacheAndRefreshesInBackground(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	var revision atomic.Int32
	revision.Store(1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		_ = json.NewEncoder(w).Encode(map[string]any{"manuals": []map[string]string{{"title": fmt.Sprintf("version-%d", revision.Load())}}})
	}))
	defer upstream.Close()
	defer once.Do(func() { close(release) })
	dir := t.TempDir()
	seed := `{"home_en":{"manuals":[{"title":"stored"}]},"home_pt":{},"top10":{},"cached_at":"2020-01-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	start := time.Now()
	resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(body), "stored") || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("stale home did not return immediately: %s (%v)", body, err)
	}
	once.Do(func() { close(release) })
	waitVersion := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			s.cacheMu.RLock()
			raw := string(s.cache.HomeEN)
			s.cacheMu.RUnlock()
			if strings.Contains(raw, want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("background refresh missed %s: %s", want, raw)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitVersion("version-1")
	s.cacheMu.Lock()
	s.cache.CachedAt = "2020-01-01T00:00:00Z"
	s.cacheMu.Unlock()
	s.homeMu.Lock()
	s.homeLast = time.Now().Add(-31 * time.Second)
	s.homeMu.Unlock()
	revision.Store(2)
	resp, err = http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(body), "version-1") {
		t.Fatalf("stale data not returned: %s (%v)", body, err)
	}
	waitVersion("version-2")
}

func TestEmptyHomeRetriesAfterBootRefreshFails(t *testing.T) {
	var online atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"manuals": []map[string]string{{"title": "recovered"}}})
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{UpstreamOrigin: upstream.URL})
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.homeMu.Lock()
		done := !s.homeLast.IsZero() && s.homeFlight == nil
		s.homeMu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("boot refresh did not fail")
		}
		time.Sleep(10 * time.Millisecond)
	}
	online.Store(true)
	resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	<-s.startHomeRefresh(true)
	resp, err = http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !strings.Contains(string(body), "recovered") {
		t.Fatalf("empty home did not retry in background: %s (%v)", body, err)
	}
}

func TestRefreshKeepsLegacyImageWhenNewAssetCannotFit(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("e", 64) + ".jpg"
	var oldImage bytes.Buffer
	if err := jpeg.Encode(&oldImage, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, name), oldImage.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	old := `{"home_en":{"padding":"` + strings.Repeat("x", 2000000) + `","image":"/magazine-asset/` + name + `"},"home_pt":{},"top10":{},"cached_at":"2020-01-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
	seed := uint32(131)
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1000; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(seed), G: uint8(seed >> 8), B: uint8(seed >> 16), A: 255})
		}
	}
	var imageData bytes.Buffer
	if err := jpeg.Encode(&imageData, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			_ = json.NewEncoder(w).Encode(map[string]any{"image": "/magazine-asset/" + strings.Repeat("a", 64) + ".png"})
			return
		}
		_, _ = w.Write(imageData.Bytes())
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	raw, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || string(raw) != old {
		t.Fatal("refresh discarded legacy image to make staging space")
	}
	if _, err := os.Stat(filepath.Join(assets, name)); err != nil {
		t.Fatalf("legacy image removed: %v", err)
	}
}

func TestStaleInstanceBoardDoesNotRestoreOldHome(t *testing.T) {
	var online atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		req, ok := msg.(*protocol.ReqLeaderboard)
		if !ok {
			return
		}
		answer, _ := protocol.Encode(protocol.Leaderboard{Game: req.Game, Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: "fresh"}}})
		_ = c.WriteText(answer)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	old := `{"home_en":{"title":"old"},"home_pt":{},"top10":{}}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir, UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http")})
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.topMu.Lock()
		done := len(s.topFlights) == 0
		s.topMu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("boot boards did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	newer := `{"home_en":{"title":"newer"},"home_pt":{},"top10":{}}`
	if err := atomicWrite(filepath.Join(dir, "cache.json"), []byte(newer)); err != nil {
		t.Fatal(err)
	}
	online.Store(true)
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	msg := readUntil(t, c, "leaderboard")
	rows := msg["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["key"] != "fresh" {
		t.Fatalf("fresh board missing: %v", msg)
	}
	data, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || !strings.Contains(string(data), `"newer"`) {
		t.Fatalf("stale board write replaced newer home: %s (%v)", data, err)
	}
}

func TestStaleInstanceRefreshDoesNotEvictNewerAssets(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	oldName := strings.Repeat("a", 64) + ".jpg"
	newName := strings.Repeat("b", 64) + ".jpg"
	source := "/magazine-asset/" + strings.Repeat("c", 64) + ".png"
	for _, name := range []string{oldName, newName} {
		if err := os.WriteFile(filepath.Join(assets, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	makeCache := func(name string) []byte {
		data, _ := json.Marshal(map[string]any{
			"home_en":   map[string]any{"image": "/magazine-asset/" + name},
			"home_pt":   map[string]any{},
			"top10":     map[string]any{},
			"asset_map": map[string]string{source: "/magazine-asset/" + name},
		})
		return data
	}
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), makeCache(oldName), 0600); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var once sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			<-release
			_ = json.NewEncoder(w).Encode(map[string]any{"image": source})
			return
		}
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer upstream.Close()
	defer once.Do(func() { close(release) })
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	if err := atomicWrite(filepath.Join(dir, "cache.json"), makeCache(newName)); err != nil {
		t.Fatal(err)
	}
	once.Do(func() { close(release) })
	s.refreshHome()
	data, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || !strings.Contains(string(data), newName) {
		t.Fatalf("stale refresh replaced newer cache: %s (%v)", data, err)
	}
	if _, err := os.Stat(filepath.Join(assets, newName)); err != nil {
		t.Fatalf("newer asset was evicted: %v", err)
	}
	s.cacheMu.RLock()
	current := string(s.cache.HomeEN)
	s.cacheMu.RUnlock()
	if !strings.Contains(current, newName) {
		t.Fatalf("instance did not adopt the newer cached home: %s", current)
	}
}

func TestHomeRefreshKeepsBoardsFromAnotherInstance(t *testing.T) {
	dir := t.TempDir()
	seed := `{"home_en":{"title":"same"},"home_pt":{},"top10":{"king":{"game":"king","rows":[{"rank":1,"key":"old"}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var once sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		if r.URL.Query().Get("lang") == "en" {
			_, _ = io.WriteString(w, `{"title":"same"}`)
		} else {
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer upstream.Close()
	defer once.Do(func() { close(release) })
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	newer := `{"home_en":{"title":"same"},"home_pt":{},"top10":{"king":{"game":"king","rows":[{"rank":1,"key":"new"}]},"sueca":{"game":"sueca","rows":[{"rank":1,"key":"other"}]}}}`
	if err := atomicWrite(filepath.Join(dir, "cache.json"), []byte(newer)); err != nil {
		t.Fatal(err)
	}
	once.Do(func() { close(release) })
	s.refreshHome()
	data, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || !strings.Contains(string(data), `"new"`) || !strings.Contains(string(data), `"other"`) {
		t.Fatalf("home refresh reverted newer boards: %s (%v)", data, err)
	}
}

func TestFailedRefreshPreservesUnrelatedImages(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"custom.png", "readme.jpg"} {
		if err := os.WriteFile(filepath.Join(assets, name), []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	orphan := filepath.Join(assets, strings.Repeat("a", 64)+".jpg")
	if err := os.WriteFile(orphan, []byte("orphan"), 0600); err != nil {
		t.Fatal(err)
	}
	old := `{"home_en":{"padding":"` + strings.Repeat("x", 1800000) + `"},"home_pt":{},"top10":{}}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"padding": strings.Repeat("y", 800000)})
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("owned orphan was not pruned: %v", err)
	}
	for _, name := range []string{"custom.png", "readme.jpg"} {
		data, err := os.ReadFile(filepath.Join(assets, name))
		if err != nil || string(data) != "preserve" {
			t.Errorf("unrelated image changed: %s (%v)", name, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || string(data) != old {
		t.Fatalf("uncommittable refresh changed cache: %v", err)
	}
}

func TestRefreshPreservesUnownedHashNamedImages(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	png := filepath.Join(assets, strings.Repeat("a", 64)+".png")
	jpg := filepath.Join(assets, strings.Repeat("b", 64)+".jpg")
	for _, path := range []string{png, jpg} {
		if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"title":"refreshed"}`)
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	s.refreshHome()
	if data, err := os.ReadFile(png); err != nil || string(data) != "preserve" {
		t.Fatalf("unowned PNG changed: %q (%v)", data, err)
	}
	if _, err := os.Stat(jpg); !os.IsNotExist(err) {
		t.Fatalf("unreferenced generated JPEG not pruned: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil || !strings.Contains(string(data), "refreshed") {
		t.Fatalf("refresh was not committed: %s (%v)", data, err)
	}
}

// heldLeaderboardWriter delays completion of the first leaderboard socket write
// after its bytes have reached the client.
type heldLeaderboardWriter struct {
	net.Conn
	held    atomic.Bool
	flushed chan struct{}
	release chan struct{}
}

func (c *heldLeaderboardWriter) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if err == nil && bytes.Contains(p, []byte(`"t":"leaderboard"`)) && c.held.CompareAndSwap(false, true) {
		close(c.flushed)
		<-c.release
	}
	return n, err
}

type heldHijacker struct {
	http.ResponseWriter
	flushed chan struct{}
	release chan struct{}
}

func (w *heldHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err != nil {
		return nil, nil, err
	}
	held := &heldLeaderboardWriter{Conn: conn, flushed: w.flushed, release: w.release}
	return held, bufio.NewReadWriter(rw.Reader, bufio.NewWriter(held)), nil
}

func TestLeaderboardImmediateFollowUpAfterResponse(t *testing.T) {
	arrived := make(chan string, 128)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		req, ok := msg.(*protocol.ReqLeaderboard)
		if !ok {
			return
		}
		arrived <- req.Game
		answer, _ := protocol.Encode(protocol.Leaderboard{Game: req.Game, Rows: []protocol.LeaderboardEntry{}})
		_ = c.WriteText(answer)
	}))
	defer upstream.Close()
	s := startTestServer(t, Config{UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http")})
	<-s.startTopRefresh("king").done
	for len(arrived) > 0 {
		<-arrived
	}

	flushed, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveWS(&heldHijacker{ResponseWriter: w, flushed: flushed, release: release}, r)
	}))
	defer server.Close()
	defer releaseOnce.Do(func() { close(release) })
	c, err := ws.Dial(server.URL + "/ws")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	request := `{"v":0,"t":"req_leaderboard","game":"king"}`
	sendTest(t, c, request)
	if board := readUntil(t, c, "leaderboard"); board["game"] != "king" {
		t.Fatalf("unexpected first board: %v", board)
	}
	<-flushed
	sendTest(t, c, request)
	// The first response is already visible, but its socket write has not
	// returned. A new upstream request proves the follow-up was accepted.
	kingRequests := 0
	deadline := time.After(2 * time.Second)
	for kingRequests < 2 {
		select {
		case game := <-arrived:
			if game == "king" {
				kingRequests++
			}
		case <-deadline:
			t.Fatalf("follow-up dropped before socket write returned; saw %d requests", kingRequests)
		}
	}
	releaseOnce.Do(func() { close(release) })
	if board := readUntil(t, c, "leaderboard"); board["game"] != "king" {
		t.Fatalf("unexpected follow-up board: %v", board)
	}
	for i := 0; i < 20; i++ {
		sendTest(t, c, request)
		if board := readUntil(t, c, "leaderboard"); board["game"] != "king" {
			t.Fatalf("round trip %d: %v", i, board)
		}
	}
}

func TestLeaderboardSpamKeepsWorkersBounded(t *testing.T) {
	arrived := make(chan string, 3)
	release := make(chan struct{})
	var once sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		msg, err := protocol.Decode(raw)
		if err != nil {
			return
		}
		req, ok := msg.(*protocol.ReqLeaderboard)
		if !ok {
			return
		}
		select {
		case arrived <- req.Game:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		answer, _ := protocol.Encode(protocol.Leaderboard{Game: req.Game, Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: "fresh"}}})
		_ = c.WriteText(answer)
	}))
	defer upstream.Close()
	defer once.Do(func() { close(release) })
	s := startTestServer(t, Config{UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http")})
	games := map[string]bool{}
	for len(games) < 3 {
		select {
		case game := <-arrived:
			games[game] = true
		case <-time.After(2 * time.Second):
			t.Fatal("boot leaderboard requests did not start")
		}
	}
	c := dialTest(t, s)
	baseline := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	}
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"sueca"}`)
	sendTest(t, c, `{"v":0,"t":"room_list"}`)
	readUntil(t, c, "rooms")
	if growth := runtime.NumGoroutine() - baseline; growth > 8 {
		t.Fatalf("unbounded leaderboard workers: goroutine growth %d", growth)
	}
	once.Do(func() { close(release) })
	waited := make(chan struct{})
	go func() {
		s.bg.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(3 * time.Second):
		t.Fatal("leaderboard workers did not finish")
	}
	sendTest(t, c, `{"v":0,"t":"room_list"}`)
	result := make(chan map[string]int, 1)
	readErr := make(chan error, 1)
	go func() {
		counts := map[string]int{}
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			var msg struct {
				Type string `json:"t"`
				Game string `json:"game"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				readErr <- err
				return
			}
			if msg.Type == "leaderboard" {
				counts[msg.Game]++
			}
			if msg.Type == "rooms" {
				result <- counts
				return
			}
		}
	}()
	select {
	case counts := <-result:
		if counts["king"] != 1 || counts["sueca"] != 1 {
			t.Fatalf("leaderboard replies not bounded per game: %v", counts)
		}
	case err := <-readErr:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("did not receive final room list")
	}
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	if board := readUntil(t, c, "leaderboard"); board["game"] != "king" {
		t.Fatalf("later leaderboard request was not accepted: %v", board)
	}
}
