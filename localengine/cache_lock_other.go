//go:build !darwin && !linux && !windows

package localengine

import "errors"

func acquireCacheLock(string) (func(), error) {
	return nil, errors.New("cache locking is unavailable on this platform")
}
