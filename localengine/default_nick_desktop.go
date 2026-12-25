//go:build (darwin || linux || windows) && !android && !ios

package localengine

import (
	"os"
	"runtime"
	"strings"

	"cardmaster-local/server/live"
)

func defaultDesktopNick() string {
	return defaultDesktopNickFromEnv(runtime.GOOS, os.Getenv)
}

func defaultDesktopNickFromEnv(goos string, getenv func(string) string) string {
	var raw string
	switch goos {
	case "windows":
		raw = getenv("USERNAME")
	default:
		raw = getenv("USER")
		if strings.TrimSpace(raw) == "" {
			raw = getenv("LOGNAME")
		}
	}
	nick := live.SanitizeNick(raw)
	if nick == "" {
		return ""
	}
	switch strings.ToLower(nick) {
	case "root", "admin", "administrator", "user", "guest", "mobile", "nobody", "system", "default":
		return ""
	default:
		return nick
	}
}
