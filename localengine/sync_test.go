package localengine

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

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
		data, _ := protocol.Encode(protocol.Leaderboard{Game: "sueca", Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: "first", Rating: 1800}}})
		_ = c.WriteText(data)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL, UpstreamWS: "ws" + strings.TrimPrefix(upstream.URL, "http") + "/ws"})
	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"sueca"}`)
	readUntil(t, c, "leaderboard")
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
