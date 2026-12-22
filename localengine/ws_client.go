package localengine

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"cardmaster-local/server/protocol"
)

func normalizeUpstreamBoard(board protocol.Leaderboard, game string) (protocol.Leaderboard, error) {
	if board.Game != game {
		return protocol.Leaderboard{}, errors.New("invalid upstream board")
	}
	if len(board.Rows) > 10 {
		board.Rows = board.Rows[:10]
	}
	board.Me = ""
	board.Window = nil
	return board, nil
}

type topCall struct {
	done  chan struct{}
	board protocol.Leaderboard
	err   error
}

func (s *Server) startTopRefresh(game string) *topCall {
	s.topMu.Lock()
	defer s.topMu.Unlock()
	if call := s.topFlights[game]; call != nil {
		return call
	}
	if s.topFlights == nil {
		s.topFlights = map[string]*topCall{}
	}
	call := &topCall{done: make(chan struct{})}
	s.topFlights[game] = call
	if !s.launch(func() {
		board, err := s.refreshTop(game)
		s.topMu.Lock()
		call.board, call.err = board, err
		delete(s.topFlights, game)
		close(call.done)
		s.topMu.Unlock()
	}) {
		call.err = context.Canceled
		delete(s.topFlights, game)
		close(call.done)
	}
	return call
}

func (s *Server) refreshTop(game string) (protocol.Leaderboard, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	var (
		board protocol.Leaderboard
		err   error
	)
	if s.cfg.UpstreamBoard != nil {
		board, err = s.cfg.UpstreamBoard(ctx, s.cfg.UpstreamWS, game)
		if err == nil {
			board, err = normalizeUpstreamBoard(board, game)
		}
	} else {
		board, err = defaultUpstreamBoard(ctx, s.cfg.UpstreamWS, game)
	}
	if err != nil {
		return board, err
	}
	board.CachedAt = time.Now().UTC().Format(time.RFC3339)
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.ctx.Err() != nil {
		return board, s.ctx.Err()
	}
	next := s.cache
	next.Top10 = make(map[string]protocol.Leaderboard, len(s.cache.Top10)+1)
	for k, v := range s.cache.Top10 {
		next.Top10[k] = v
	}
	next.Top10[game] = board
	cacheFilesMu.Lock()
	unlock, lockErr := acquireCacheLock(s.cfg.CacheDir)
	if lockErr == nil {
		disk, exists, readErr := readCacheFile(s.cfg.CacheDir)
		if readErr == nil {
			if !exists {
				disk = s.cache
			} else {
				next.HomeEN, next.HomePT = disk.HomeEN, disk.HomePT
				next.AssetMap, next.CachedAt = disk.AssetMap, disk.CachedAt
				for key, value := range disk.Top10 {
					if _, found := next.Top10[key]; !found {
						next.Top10[key] = value
					}
				}
			}
			previous := disk.Top10
			disk.Top10 = make(map[string]protocol.Leaderboard, len(previous)+1)
			for key, value := range previous {
				disk.Top10[key] = value
			}
			disk.Top10[game] = board
			if raw, err := json.Marshal(disk); err == nil && s.ctx.Err() == nil {
				_ = atomicWriteLocked(filepath.Join(s.cfg.CacheDir, "cache.json"), raw)
			}
		}
		unlock()
	}
	cacheFilesMu.Unlock()
	s.cache = next
	return board, nil
}
