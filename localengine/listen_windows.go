package localengine

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
)

func isPermissionError(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.WSAEACCES)
}

func isAddressInUse(err error) bool {
	const socketAddressInUse = syscall.Errno(10048)
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, socketAddressInUse)
}

func listenExclusive(network, address string) (net.Listener, error) {
	const exclusiveAddrUse = ^syscall.SO_REUSEADDR
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var optionErr error
		if err := raw.Control(func(fd uintptr) {
			optionErr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, exclusiveAddrUse, 1)
		}); err != nil {
			return err
		}
		return optionErr
	}}
	return config.Listen(context.Background(), network, address)
}
