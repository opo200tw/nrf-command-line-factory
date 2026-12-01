//go:build windows

package main

import (
	"errors"
	"syscall"
)

// WSAEADDRINUSE from winsock2.h; package syscall does not define it on Windows.
const wsaeAddrInUse = syscall.Errno(10048)

func isAddrInUse(err error) bool {
	return errors.Is(err, wsaeAddrInUse)
}
