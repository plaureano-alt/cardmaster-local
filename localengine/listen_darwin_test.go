//go:build darwin

package localengine

import (
	"net"
	"syscall"
	"testing"
)

func TestListenerEnablesAddressReuseWithoutPortReuse(t *testing.T) {
	listener, err := listenExclusive("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	raw, err := listener.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var addressReuse, portReuse int
	var addressErr, portErr error
	if err := raw.Control(func(fd uintptr) {
		addressReuse, addressErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR)
		portReuse, portErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEPORT)
	}); err != nil {
		t.Fatal(err)
	}
	if addressErr != nil || portErr != nil || addressReuse == 0 || portReuse != 0 {
		t.Fatalf("SO_REUSEADDR=%d (%v), SO_REUSEPORT=%d (%v)", addressReuse, addressErr, portReuse, portErr)
	}
}
