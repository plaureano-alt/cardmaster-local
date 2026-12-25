//go:build (darwin || linux || windows) && !android && !ios

package localengine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDefaultDesktopNickFromEnv(t *testing.T) {
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{
			name: "macos uses USER",
			goos: "darwin",
			env:  map[string]string{"USER": "pls", "LOGNAME": "other"},
			want: "pls",
		},
		{
			name: "macos falls back to LOGNAME",
			goos: "darwin",
			env:  map[string]string{"USER": "   ", "LOGNAME": "paulo"},
			want: "paulo",
		},
		{
			name: "linux uses USER",
			goos: "linux",
			env:  map[string]string{"USER": "alice"},
			want: "alice",
		},
		{
			name: "windows uses USERNAME",
			goos: "windows",
			env:  map[string]string{"USERNAME": "Paulo", "USER": "ignored"},
			want: "Paulo",
		},
		{
			name: "ignores generic names case-insensitively",
			goos: "darwin",
			env:  map[string]string{"USER": "Admin"},
			want: "",
		},
		{
			name: "ignores mobile and root",
			goos: "linux",
			env:  map[string]string{"USER": "root"},
			want: "",
		},
		{
			name: "sanitizes and truncates",
			goos: "darwin",
			env:  map[string]string{"USER": "  paulo_long_username_exceeding_limit  "},
			want: "paulo_long_username_exce",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := defaultDesktopNickFromEnv(tc.goos, func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHomeIncludesDefaultNickOnlyForLoopback(t *testing.T) {
	t.Setenv("USER", "pls")
	t.Setenv("USERNAME", "pls")

	s, err := Start(Config{Addr: "127.0.0.1:0", LocalhostOnly: true, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	s.cacheMu.Lock()
	s.cache.HomeEN = json.RawMessage(`{"manuals":[],"clippings":[],"meet_players":[]}`)
	s.cache.CachedAt = time.Now().UTC().Format(time.RFC3339)
	s.cacheMu.Unlock()

	check := func(remoteAddr string, wantPresent bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/home?lang=en", nil)
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		s.home(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d", rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		got, ok := body["default_nick"]
		if wantPresent {
			if !ok || got != "pls" {
				t.Fatalf("remoteAddr=%q: got default_nick=%v (ok=%v), want %q", remoteAddr, got, ok, "pls")
			}
		} else if ok {
			t.Fatalf("remoteAddr=%q: unexpected default_nick=%v for non-loopback client", remoteAddr, got)
		}
	}

	check("127.0.0.1:54321", true)
	check("[::1]:54321", true)
	check("192.168.1.42:54321", false)
}
