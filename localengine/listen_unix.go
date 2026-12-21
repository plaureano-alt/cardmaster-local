//go:build !windows

package localengine

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
)

func isPermissionError(err error) bool { return errors.Is(err, os.ErrPermission) }

func isAddressInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

func listenExclusive(network, address string) (net.Listener, error) {
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var optionErr error
		if err := raw.Control(func(fd uintptr) {
			optionErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 0)
		}); err != nil {
			return err
		}
		return optionErr
	}}
	return config.Listen(context.Background(), network, address)
}
