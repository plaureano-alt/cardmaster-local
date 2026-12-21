package localengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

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
	found := map[string]string{}
	assets := map[string][]byte{}
	for i := range homes {
		s.rewriteImages(homes[i], found, assets)
	}
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	next := s.cache
	next.CachedAt = time.Now().UTC().Format(time.RFC3339)
	encode := func() []byte {
		next.HomeEN, _ = json.Marshal(homes[0])
		next.HomePT, _ = json.Marshal(homes[1])
		raw, _ := json.Marshal(next)
		return raw
	}
	total := func(raw []byte) int {
		n := len(raw)
		for _, b := range assets {
			n += len(b)
		}
		return n
	}
	raw := encode()
	for name := range assets {
		if total(raw) < cacheLimit {
			break
		}
		delete(assets, name)
		for _, home := range homes {
			replaceAsset(home, name)
		}
		raw = encode()
	}
	if total(raw) >= cacheLimit {
		return
	}
	assetDir := filepath.Join(s.cfg.CacheDir, "assets")
	entries, err := os.ReadDir(assetDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			if _, keep := assets[ent.Name()]; !keep {
				if err := os.Remove(filepath.Join(assetDir, ent.Name())); err != nil {
					return
				}
			}
		}
	}
	cachePath := filepath.Join(s.cfg.CacheDir, "cache.json")
	oldSize := int64(0)
	if info, err := os.Stat(cachePath); err == nil {
		oldSize = info.Size()
	}
	writeFirst := int64(len(raw)) < oldSize
	if writeFirst {
		if err := atomicWrite(cachePath, raw); err != nil {
			return
		}
	}
	for name, data := range assets {
		if err := atomicWrite(filepath.Join(assetDir, name), data); err != nil {
			return
		}
	}
	if !writeFirst && atomicWrite(cachePath, raw) != nil {
		return
	}
	s.cache = next
}
