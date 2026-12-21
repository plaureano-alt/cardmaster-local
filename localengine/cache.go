package localengine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"cardmaster-local/server/protocol"
)

const cacheLimit = 2 * 1024 * 1024

// Serialize local transactions; an advisory file lock also fences other processes.
var cacheFilesMu sync.Mutex

type cacheData struct {
	HomeEN   json.RawMessage                 `json:"home_en"`
	HomePT   json.RawMessage                 `json:"home_pt"`
	Top10    map[string]protocol.Leaderboard `json:"top10"`
	AssetMap map[string]string               `json:"asset_map,omitempty"`
	CachedAt string                          `json:"cached_at"`
}

var assetPattern = regexp.MustCompile(`^[a-f0-9]{64}\.(png|jpg|jpeg|webp|svg)$`)

func validAssetName(name string) bool { return assetPattern.MatchString(name) }

func (s *Server) loadCache() error {
	cacheFilesMu.Lock()
	defer cacheFilesMu.Unlock()
	unlock, err := acquireCacheLock(s.cfg.CacheDir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := cleanTemps(s.cfg.CacheDir); err != nil {
		return err
	}
	cachePath := filepath.Join(s.cfg.CacheDir, "cache.json")
	var data []byte
	info, err := os.Lstat(cachePath)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() >= cacheLimit {
			return fmt.Errorf("invalid cache file")
		}
		data, err = os.ReadFile(cachePath)
		if err != nil {
			return err
		}
		if len(data) >= cacheLimit {
			return fmt.Errorf("cache file too large")
		}
		_ = json.Unmarshal(data, &s.cache)
	} else if !os.IsNotExist(err) {
		return err
	}
	if s.cache.Top10 == nil {
		s.cache.Top10 = map[string]protocol.Leaderboard{}
	}
	entries, err := os.ReadDir(filepath.Join(s.cfg.CacheDir, "assets"))
	if err != nil {
		return err
	}
	type candidate struct {
		name string
		size int64
		mod  time.Time
	}
	var files []candidate
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("invalid asset entry")
		}
		files = append(files, candidate{entry.Name(), info.Size(), info.ModTime()})
	}
	total, err := cacheDiskUsage(s.cfg.CacheDir)
	if err != nil {
		return err
	}
	if total < cacheLimit {
		return nil
	}
	var content any
	if len(data) > 0 && json.Unmarshal(data, &content) != nil {
		return fmt.Errorf("invalid cache data")
	}
	referenced := map[string]bool{}
	collectAssetRefs(content, referenced)
	sort.Slice(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			return files[i].name < files[j].name
		}
		return files[i].mod.Before(files[j].mod)
	})
	var remove []candidate
	for _, file := range files {
		if total < cacheLimit {
			break
		}
		if !referenced[file.name] && isCacheAsset(file.name) {
			remove = append(remove, file)
			total -= file.size
		}
	}
	if total >= cacheLimit {
		return fmt.Errorf("referenced cache exceeds limit")
	}
	for _, file := range remove {
		if err := os.Remove(filepath.Join(s.cfg.CacheDir, "assets", file.name)); err != nil {
			return err
		}
	}
	return nil
}

func isCacheAsset(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".svg":
		return true
	default:
		return false
	}
}

func cleanTemps(dir string) error {
	for _, parent := range []string{dir, filepath.Join(dir, "assets")} {
		entries, err := os.ReadDir(parent)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			owned := parent == dir && strings.HasPrefix(name, "cache.json.tmp-")
			owned = owned || parent != dir && strings.HasPrefix(name, "cm-asset-tmp-")
			if !owned {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("invalid temporary file")
			}
			if err := os.Remove(filepath.Join(parent, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectAssetRefs(value any, referenced map[string]bool) {
	switch v := value.(type) {
	case map[string]any:
		for _, item := range v {
			collectAssetRefs(item, referenced)
		}
	case []any:
		for _, item := range v {
			collectAssetRefs(item, referenced)
		}
	case string:
		const prefix = "/magazine-asset/"
		if strings.HasPrefix(v, prefix) && validAssetName(strings.TrimPrefix(v, prefix)) {
			referenced[strings.TrimPrefix(v, prefix)] = true
		}
	}
}

func readCacheFile(dir string) (cacheData, bool, error) {
	var result cacheData
	data, exists, err := readCacheBytes(dir)
	if err != nil || !exists {
		return result, exists, err
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result, false, err
	}
	return result, true, nil
}

func readCacheBytes(dir string) ([]byte, bool, error) {
	path := filepath.Join(dir, "cache.json")
	before, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !before.Mode().IsRegular() || before.Size() >= cacheLimit {
		return nil, false, fmt.Errorf("invalid cache file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return nil, false, fmt.Errorf("invalid cache file")
	}
	data, err := io.ReadAll(io.LimitReader(f, cacheLimit))
	if err != nil || len(data) >= cacheLimit {
		return nil, false, fmt.Errorf("invalid cache data")
	}
	return data, true, nil
}

func homeVersion(c cacheData) []byte {
	data, err := json.Marshal(struct {
		HomeEN   json.RawMessage   `json:"home_en"`
		HomePT   json.RawMessage   `json:"home_pt"`
		AssetMap map[string]string `json:"asset_map,omitempty"`
	}{c.HomeEN, c.HomePT, c.AssetMap})
	if err != nil {
		return nil
	}
	return data
}

func mergeBoards(preferred, extra map[string]protocol.Leaderboard) map[string]protocol.Leaderboard {
	result := make(map[string]protocol.Leaderboard, len(preferred)+len(extra))
	for game, board := range preferred {
		result[game] = board
	}
	for game, board := range extra {
		if _, ok := result[game]; !ok {
			result[game] = board
		}
	}
	return result
}

func atomicWrite(path string, data []byte) error {
	cacheFilesMu.Lock()
	defer cacheFilesMu.Unlock()
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "assets" {
		dir = filepath.Dir(dir)
	}
	unlock, err := acquireCacheLock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	return atomicWriteLocked(path, data)
}

func cacheDiskUsage(dir string) (int64, error) {
	var size int64
	for _, parent := range []string{dir, filepath.Join(dir, "assets")} {
		entries, err := os.ReadDir(parent)
		if err != nil {
			return 0, err
		}
		for _, entry := range entries {
			if entry.IsDir() && parent == dir {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return 0, err
			}
			if !info.Mode().IsRegular() {
				return 0, fmt.Errorf("invalid cache entry")
			}
			size += info.Size()
		}
	}
	return size, nil
}

func atomicWriteLocked(path string, data []byte) error {
	stageDir := filepath.Dir(path)
	dir := stageDir
	prefix := "cache.json.tmp-"
	if filepath.Base(stageDir) == "assets" {
		dir = filepath.Dir(stageDir)
		prefix = "cm-asset-tmp-"
	}
	used, err := cacheDiskUsage(dir)
	if err != nil {
		return err
	}
	if used+int64(len(data)) >= cacheLimit {
		return fmt.Errorf("cache budget exhausted")
	}
	f, err := os.CreateTemp(stageDir, prefix+"*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

func thumbnail(raw []byte) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16000000 {
		return nil, fmt.Errorf("invalid image")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	w, h := cfg.Width, cfg.Height
	if w > 480 {
		h = h * 480 / w
		w = 480
	}
	if h < 1 {
		h = 1
	}
	if h > 16000 {
		return nil, fmt.Errorf("image too tall")
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	b := img.Bounds()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, img.At(b.Min.X+x*cfg.Width/w, b.Min.Y+y*cfg.Height/h))
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 72}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (s *Server) fetch(path string, limit int64) ([]byte, error) {
	return s.fetchWithContext(s.ctx, path, limit)
}

func (s *Server) fetchWithContext(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.cfg.UpstreamOrigin, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, fmt.Errorf("upstream content unavailable")
	}
	return data, nil
}

func (s *Server) rewriteImages(value any, found map[string]string, assets map[string][]byte, prior map[string]string, missing *bool) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = s.rewriteImages(item, found, assets, prior, missing)
		}
	case []any:
		for i, item := range v {
			v[i] = s.rewriteImages(item, found, assets, prior, missing)
		}
	case string:
		const prefix = "/magazine-asset/"
		if !strings.HasPrefix(v, prefix) || !validAssetName(strings.TrimPrefix(v, prefix)) {
			return v
		}
		if result, ok := found[v]; ok {
			return result
		}
		found[v] = prior[v]
		raw, err := s.fetch(v, 10*1024*1024)
		if err != nil {
			if found[v] == "" {
				*missing = true
			}
			return found[v]
		}
		jpg, err := thumbnail(raw)
		if err != nil {
			if found[v] == "" {
				*missing = true
			}
			return found[v]
		}
		sum := sha256.Sum256(jpg)
		name := hex.EncodeToString(sum[:]) + ".jpg"
		assets[name] = jpg
		found[v] = prefix + name
		return found[v]
	}
	return value
}

func replaceAsset(value any, name string) {
	switch v := value.(type) {
	case map[string]any:
		for k, item := range v {
			if text, ok := item.(string); ok && text == "/magazine-asset/"+name {
				v[k] = ""
			} else {
				replaceAsset(item, name)
			}
		}
	case []any:
		for i, item := range v {
			if text, ok := item.(string); ok && text == "/magazine-asset/"+name {
				v[i] = ""
			} else {
				replaceAsset(item, name)
			}
		}
	}
}
