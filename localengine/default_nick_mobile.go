//go:build android || ios || (!darwin && !linux && !windows)

package localengine

func defaultDesktopNick() string {
	return ""
}
