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
	// The pre-bind probe detects pre-existing live wildcard or loopback
	// listeners. SO_REUSEADDR=1 permits TIME_WAIT reuse, but does not
	// atomically prevent a later unrelated external wildcard bind on Darwin.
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
