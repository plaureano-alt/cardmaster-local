//go:build !windows

package localengine

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"syscall"
	"time"
)

func isPermissionError(err error) bool { return errors.Is(err, os.ErrPermission) }

func isAddressInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

func listenExclusive(network, address string) (net.Listener, error) {
	// This preflight detects existing listeners, but cannot make the
	// check and bind atomic against unrelated processes.
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if number, err := strconv.Atoi(port); err == nil && number > 0 {
		ip := net.ParseIP(host)
		if host == "" || (ip != nil && ip.IsUnspecified()) {
			host = "127.0.0.1"
			if network == "tcp6" || (ip != nil && ip.To4() == nil) {
				host = "::1"
			}
		}
		conn, err := net.DialTimeout(network, net.JoinHostPort(host, port), 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil, syscall.EADDRINUSE
		}
		if errors.Is(err, os.ErrPermission) {
			return nil, err
		}
		if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			return nil, err
		}
	}
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var optionErr error
		if err := raw.Control(func(fd uintptr) {
			// Allow rebinding after close. Do not enable SO_REUSEPORT.
			optionErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		}); err != nil {
			return err
		}
		return optionErr
	}}
	return config.Listen(context.Background(), network, address)
}
