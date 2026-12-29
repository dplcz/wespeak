//go:build windows

package transport

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// isFatalWriteError reports whether a UDP write error indicates that the local
// network interface or route used by this connected socket is no longer valid.
// Transient errors (e.g. buffer pressure) and net.ErrClosed are ignored.
func isFatalWriteError(err error) bool {
	if err == nil {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case syscall.Errno(windows.WSAEADDRNOTAVAIL),
		syscall.Errno(windows.WSAENETDOWN),
		syscall.Errno(windows.WSAENETUNREACH),
		syscall.Errno(windows.WSAENETRESET),
		syscall.Errno(windows.WSAEHOSTDOWN),
		syscall.Errno(windows.WSAEHOSTUNREACH):
		return true
	default:
		return false
	}
}
