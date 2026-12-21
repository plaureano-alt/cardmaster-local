package localengine

import (
	"fmt"
	"syscall"
	"testing"
)

func TestWindowsAddressErrorClassification(t *testing.T) {
	occupied := fmt.Errorf("bind: %w", syscall.Errno(10048))
	if !isAddressInUse(occupied) {
		t.Fatal("occupied socket was not recognized")
	}
	if isAddressInUse(syscall.WSAEACCES) || !isPermissionError(syscall.WSAEACCES) {
		t.Fatal("permission denial must not be treated as an occupied port")
	}
}
