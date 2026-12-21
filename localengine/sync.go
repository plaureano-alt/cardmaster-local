package localengine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (s *Server) startHomeRefresh(force bool) <-chan struct{} {
	s.homeMu.Lock()
	defer s.homeMu.Unlock()
	if s.homeFlight != nil {
		return s.homeFlight
	}
	if !force && !s.homeLast.IsZero() && time.Since(s.homeLast) < 30*time.Second {
		return nil
	}
	done := make(chan struct{})
	s.homeFlight = done
	s.homeLast = time.Now()
	if !s.launch(func() {
		s.refreshHome()
		s.homeMu.Lock()
		s.homeFlight = nil
		close(done)
		s.homeMu.Unlock()
	}) {
		s.homeFlight = nil
		close(done)
	}
	return done
}

func (s *Server) refreshHome() {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	homes := make([]any, 2)
	for i, lang := range []string{"en", "pt"} {
		data, err := s.fetch("/api/home?lang="+lang, 1024*1024)
		if err != nil || json.Unmarshal(data, &homes[i]) != nil {
			return
		}
		if _, ok := homes[i].(map[string]any); !ok {
			return
		}
	}
	prior := map[string]string{}
	s.cacheMu.RLock()
	version := homeVersion(s.cache)
	oldRefs := map[string]bool{}
	for _, raw := range []json.RawMessage{s.cache.HomeEN, s.cache.HomePT} {
		var previous any
		if json.Unmarshal(raw, &previous) == nil {
			collectAssetRefs(previous, oldRefs)
		}
	}
	hasPrevious := false
	for name := range oldRefs {
		info, err := os.Lstat(filepath.Join(s.cfg.CacheDir, "assets", name))
		if err == nil && info.Mode().IsRegular() {
			hasPrevious = true
		}
	}
	for source, local := range s.cache.AssetMap {
		name := strings.TrimPrefix(local, "/magazine-asset/")
		if local != "/magazine-asset/"+name || !validAssetName(name) {
			continue
		}
		info, err := os.Lstat(filepath.Join(s.cfg.CacheDir, "assets", name))
		if err == nil && info.Mode().IsRegular() {
			prior[source] = local
		}
	}
	s.cacheMu.RUnlock()
	found := map[string]string{}
	assets := map[string][]byte{}
	missing := false
	for i := range homes {
		s.rewriteImages(homes[i], found, assets, prior, &missing)
	}
	if missing && hasPrevious {
		return
	}
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	cacheFilesMu.Lock()
	defer cacheFilesMu.Unlock()
	unlock, err := acquireCacheLock(s.cfg.CacheDir)
	if err != nil {
		return
	}
	defer unlock()
	disk, _, err := readCacheFile(s.cfg.CacheDir)
	if err != nil {
		return
	}
	if !bytes.Equal(version, homeVersion(disk)) {
		s.cache.HomeEN, s.cache.HomePT = disk.HomeEN, disk.HomePT
		s.cache.AssetMap, s.cache.CachedAt = disk.AssetMap, disk.CachedAt
		s.cache.Top10 = mergeBoards(s.cache.Top10, disk.Top10)
		return
	}
	memoryBoards := mergeBoards(s.cache.Top10, disk.Top10)
	next := s.cache
	next.Top10 = mergeBoards(disk.Top10, s.cache.Top10)
	next.CachedAt = time.Now().UTC().Format(time.RFC3339)
	encode := func() []byte {
		next.HomeEN, _ = json.Marshal(homes[0])
		next.HomePT, _ = json.Marshal(homes[1])
		next.AssetMap = make(map[string]string)
		for source, target := range found {
			if target != "" {
				next.AssetMap[source] = target
			}
		}
		raw, _ := json.Marshal(next)
		return raw
	}
	assetDir := filepath.Join(s.cfg.CacheDir, "assets")
	used, err := cacheDiskUsage(s.cfg.CacheDir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(assets))
	var added int64
	for name, data := range assets {
		path := filepath.Join(assetDir, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			names = append(names, name)
			added += int64(len(data))
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		old, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(old, data) {
			return
		}
	}
	sort.Strings(names)
	raw := encode()
	for len(names) > 0 && used+added+int64(len(raw)) >= cacheLimit {
		if hasPrevious {
			return
		}
		name := names[len(names)-1]
		names = names[:len(names)-1]
		for source, target := range found {
			if target == "/magazine-asset/"+name {
				if prior[source] != "" {
					return
				}
				found[source] = ""
			}
		}
		added -= int64(len(assets[name]))
		for _, home := range homes {
			replaceAsset(home, name)
		}
		raw = encode()
	}
	if used+added+int64(len(raw)) >= cacheLimit {
		return
	}
	var created []string
	committed := false
	defer func() {
		if !committed {
			for _, name := range created {
				_ = os.Remove(filepath.Join(assetDir, name))
			}
		}
	}()
	for _, name := range names {
		if err := atomicWriteLocked(filepath.Join(assetDir, name), assets[name]); err != nil {
			return
		}
		created = append(created, name)
	}
	if s.ctx.Err() != nil || atomicWriteLocked(filepath.Join(s.cfg.CacheDir, "cache.json"), raw) != nil {
		return
	}
	s.cache = next
	s.cache.Top10 = memoryBoards
	committed = true
	referenced := map[string]bool{}
	for _, home := range homes {
		collectAssetRefs(home, referenced)
	}
	entries, err := os.ReadDir(assetDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() && !referenced[ent.Name()] {
			_ = os.Remove(filepath.Join(assetDir, ent.Name()))
		}
	}
}
