package localengine

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	cacheKernel = syscall.NewLazyDLL("kernel32.dll")
	cacheLock   = cacheKernel.NewProc("LockFileEx")
	cacheUnlock = cacheKernel.NewProc("UnlockFileEx")
)

const (
	lockFailImmediately = 1
	lockExclusive       = 2
)

func acquireCacheLock(dir string) (func(), error) {
	path := filepath.Join(dir, ".cache.lock")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid cache lock")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("invalid cache lock")
	}
	current, err := os.Lstat(path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(current, info) {
		_ = f.Close()
		return nil, fmt.Errorf("invalid cache lock")
	}
	var overlap syscall.Overlapped
	result, _, callErr := cacheLock.Call(f.Fd(), lockFailImmediately|lockExclusive, 0, 1, 0, uintptr(unsafe.Pointer(&overlap)))
	if result == 0 {
		_ = f.Close()
		return nil, fmt.Errorf("cache lock: %v", callErr)
	}
	return func() {
		_, _, _ = cacheUnlock.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlap)))
		_ = f.Close()
	}, nil
}
