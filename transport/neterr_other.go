//go:build !windows

package transport

import (
	"errors"
	"syscall"
)

// isFatalWriteError reports whether a UDP write error indicates that the local
// network interface or route used by this connected socket is no longer valid.
// Transient errors (e.g. EAGAIN/ENOBUFS) and net.ErrClosed are ignored.
func isFatalWriteError(err error) bool {
	if err == nil {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case syscall.EADDRNOTAVAIL,
		syscall.ENETDOWN,
		syscall.ENETUNREACH,
		syscall.ENETRESET,
		syscall.EHOSTDOWN,
		syscall.EHOSTUNREACH:
		return true
	default:
		return false
	}
}
