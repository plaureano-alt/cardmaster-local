package localengine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheUnder2MBCapsAndDownscalesImages(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1600, 1200))
	x := uint32(17)
	for y := 0; y < 1200; y++ {
		for col := 0; col < 1600; col++ {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			img.SetNRGBA(col, y, color.NRGBA{R: uint8(x), G: uint8(x >> 8), B: uint8(x >> 16), A: 255})
		}
	}
	var downloads atomic.Int32
	var clips []map[string]string
	for i := 0; i < 13; i++ {
		clips = append(clips, map[string]string{"title": fmt.Sprint(i), "image": fmt.Sprintf("/magazine-asset/%064x.png", i+1)})
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			_ = json.NewEncoder(w).Encode(map[string]any{"clippings": clips, "padding": strings.Repeat("x", 850000)})
			return
		}
		if strings.HasSuffix(r.URL.Path, fmt.Sprintf("%064x.png", 13)) {
			_, _ = io.WriteString(w, "not an image")
			return
		}
		n := downloads.Add(1)
		for y := 0; y < 100; y++ {
			for x := 0; x < 100; x++ {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(n * 13), G: 35, B: 140, A: 255})
			}
		}
		var encoded bytes.Buffer
		_ = jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 95})
		_, _ = w.Write(encoded.Bytes())
	}))
	defer upstream.Close()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "assets", strings.Repeat("f", 64)+".jpg")
	if err := os.WriteFile(stale, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
		if err != nil {
			t.Fatal(err)
		}
		var home map[string]any
		err = json.NewDecoder(resp.Body).Decode(&home)
		resp.Body.Close()
		if err == nil && home["cached_at"] != nil && home["cached_at"] != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh did not complete")
		}
		time.Sleep(25 * time.Millisecond)
	}
	var total int64
	count := 0
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		total += info.Size()
		if filepath.Dir(path) == filepath.Join(dir, "assets") {
			count++
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			cfg, _, err := image.DecodeConfig(f)
			if err != nil || cfg.Width > 480 {
				return fmt.Errorf("thumbnail %s: width=%d err=%v", path, cfg.Width, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if total >= 2*1024*1024 || count < 2 || downloads.Load() != 12 {
		t.Fatalf("cache bytes=%d images=%d", total, count)
	}
	cache, err := os.ReadFile(filepath.Join(dir, "cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(cache, &saved); err != nil {
		t.Fatal(err)
	}
	var savedHome struct {
		Clippings []struct{ Image string } `json:"clippings"`
	}
	if err := json.Unmarshal(saved["home_en"], &savedHome); err != nil {
		t.Fatal(err)
	}
	kept, skipped := 0, 0
	for _, clip := range savedHome.Clippings {
		if clip.Image == "" {
			skipped++
			continue
		}
		resp, err := http.Get(urlFor(s, clip.Image))
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = image.Decode(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || err != nil {
			t.Fatalf("cached image %q status=%d err=%v", clip.Image, resp.StatusCode, err)
		}
		kept++
	}
	if kept < 2 || skipped < 2 {
		t.Fatalf("expected image budget eviction and corrupt skip: kept=%d skipped=%d", kept, skipped)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale image retained: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", fmt.Sprintf("%064x.png", 13))); !os.IsNotExist(err) {
		t.Fatalf("corrupt image retained: %v", err)
	}
}

func TestAssetHandlerDoesNotFollowLinks(t *testing.T) {
	dir := t.TempDir()
	s := startTestServer(t, Config{CacheDir: dir})
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("private fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("a", 64) + ".jpg"
	if err := os.Symlink(outside, filepath.Join(dir, "assets", name)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(urlFor(s, "/magazine-asset/"+name))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("link served: HTTP %d", resp.StatusCode)
	}
}

func TestStartRejectsLinkedAssetDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "assets")); err != nil {
		t.Fatal(err)
	}
	s, err := Start(Config{Addr: "127.0.0.1:0", CacheDir: dir, UpstreamOrigin: "http://127.0.0.1:1"})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Close(ctx)
		t.Fatal("accepted linked asset directory")
	}
}

func TestCacheBudgetDuringRefresh(t *testing.T) {
	dir := t.TempDir()
	seed := `{"home_en":{"padding":"` + strings.Repeat("x", 2050000) + `"},"home_pt":{},"top10":{},"cached_at":"old"}`
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
	x := uint32(123)
	for y := 0; y < 1000; y++ {
		for col := 0; col < 1000; col++ {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			img.SetNRGBA(col, y, color.NRGBA{R: uint8(x), G: uint8(x >> 8), B: uint8(x >> 16), A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/home" {
			_ = json.NewEncoder(w).Encode(map[string]any{"clippings": []map[string]string{{"image": "/magazine-asset/" + strings.Repeat("b", 64) + ".jpg"}}})
			return
		}
		_, _ = w.Write(encoded.Bytes())
	}))
	defer upstream.Close()
	startTestServer(t, Config{CacheDir: dir, UpstreamOrigin: upstream.URL})
	deadline := time.Now().Add(10 * time.Second)
	for {
		var total int64
		done := false
		before, err := os.Stat(filepath.Join(dir, "cache.json"))
		if info := before; err == nil {
			total += info.Size()
			done = info.Size() < 2050000
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "assets"))
		for _, ent := range entries {
			if info, err := ent.Info(); err == nil && info.Mode().IsRegular() {
				total += info.Size()
			}
		}
		after, err := os.Stat(filepath.Join(dir, "cache.json"))
		if err != nil || before == nil || !os.SameFile(before, after) {
			continue
		}
		if total >= 2*1024*1024 {
			t.Fatalf("budget exceeded during refresh: %d", total)
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestStartEvictsOverBudgetUnreferencedAssets(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(assets, strings.Repeat("a", 64)+".jpg")
	f, err := os.Create(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2 * 1024 * 1024); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte(`{"home_en":{"manuals":[{"title":"preserved"}]},"top10":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTestServer(t, Config{CacheDir: dir})
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("oversized stale asset remains: %v", err)
	}
	resp, err := http.Get(urlFor(s, "/api/home?lang=en"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || !strings.Contains(string(data), "preserved") {
		t.Fatalf("cached home was lost: %s, %v", data, err)
	}
}

func TestStartupRemovesStaleTemps(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		filepath.Join(dir, "cache.json.tmp-old"),
		filepath.Join(dir, "cache.json.tmp-1234"),
		filepath.Join(assets, "cm-asset-tmp-old"),
	}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("stale"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	startTestServer(t, Config{CacheDir: dir})
	for _, path := range paths {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("stale temp not removed: %s (%v)", path, err)
		}
	}
}

func TestAtomicWriteIncludesTempInBudget(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cache.json")
	old := bytes.Repeat([]byte("a"), 1500000)
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(path, bytes.Repeat([]byte("b"), 700000)); err == nil {
		t.Fatal("atomic write accepted data that exceeds the budget while staged")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, old) {
		t.Fatal("refused write changed the original")
	}
	if err := atomicWrite(path, bytes.Repeat([]byte("c"), 300000)); err != nil {
		t.Fatalf("write within budget: %v", err)
	}
	var total int64
	if err := filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if total >= 2*1024*1024 {
		t.Fatalf("cache exceeds budget: %d", total)
	}
}

func TestStartRejectsOverBudgetOtherFilesWithoutRemovingThem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "other.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2 * 1024 * 1024); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Start(Config{Addr: "127.0.0.1:0", CacheDir: dir, UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1"})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Close(ctx)
		t.Fatal("accepted a cache directory already over budget")
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 2*1024*1024 {
		t.Fatalf("other file changed: %v", err)
	}
}

func TestCacheBudgetIncludesActiveTempFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cache.json")
	data := bytes.Repeat([]byte("x"), 1000000)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 16; i++ {
			if err := atomicWrite(path, data); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	observed := false
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var total int64
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			total += info.Size()
			observed = observed || strings.Contains(entry.Name(), ".tmp")
		}
		if total >= 2*1024*1024 {
			t.Fatalf("cache including temporary file reached %d bytes", total)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if !observed {
				t.Fatal("did not observe an active temporary file")
			}
			return
		default:
		}
	}
}

func TestCacheWriteWorker(t *testing.T) {
	dir := os.Getenv("CM_CACHE_WORKER")
	if dir == "" {
		return
	}
	if err := atomicWrite(filepath.Join(dir, "assets", "worker.jpg"), []byte("worker")); err != nil {
		t.Fatal(err)
	}
}

func TestCacheLockAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	unlock, err := acquireCacheLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	defer once.Do(unlock)
	run := func() error {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCacheWriteWorker$")
		cmd.Env = []string{"CM_CACHE_WORKER=" + dir}
		if root := os.Getenv("SystemRoot"); root != "" {
			cmd.Env = append(cmd.Env, "SystemRoot="+root)
		}
		return cmd.Run()
	}
	if err := run(); err == nil {
		t.Fatal("other process wrote while the cache was locked")
	}
	once.Do(unlock)
	if err := run(); err != nil {
		t.Fatalf("other process could not write after unlock: %v", err)
	}
}

func TestStartupDoesNotCleanActiveTemp(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	unlock, err := acquireCacheLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	defer once.Do(unlock)
	path := filepath.Join(dir, "cache.json.tmp-active")
	if err := os.WriteFile(path, []byte("active"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Start(Config{Addr: "127.0.0.1:0", CacheDir: dir, UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1"})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Close(ctx)
		t.Fatal("opened cache during an active transaction")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("active temp was removed: %v", err)
	}
	once.Do(unlock)
	startTestServer(t, Config{CacheDir: dir})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stale temp remained: %v", err)
	}
}

func TestStartupPreservesUnrelatedTemps(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		filepath.Join(dir, "notes.tmp"),
		filepath.Join(dir, ".cache-other"),
		filepath.Join(dir, ".cache-1234"),
		filepath.Join(dir, ".cache.tmp-1234"),
		filepath.Join(dir, ".cache.tmp-other"),
		filepath.Join(assets, "notes.tmp"),
		filepath.Join(assets, ".cache-other"),
	}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	startTestServer(t, Config{CacheDir: dir})
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "preserve" {
			t.Errorf("unrelated file changed: %s (%v)", path, err)
		}
	}
}

func TestStartupPreservesOverBudgetUnrelatedImage(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(assets, "custom.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2 * 1024 * 1024); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Start(Config{Addr: "127.0.0.1:0", CacheDir: dir, UpstreamOrigin: "http://127.0.0.1:1", UpstreamWS: "ws://127.0.0.1:1"})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Close(ctx)
		t.Fatal("accepted an over-budget unrelated image")
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 2*1024*1024 {
		t.Fatalf("unrelated image changed: %v", err)
	}
}
