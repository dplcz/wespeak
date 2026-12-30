//go:build windows

package transport

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func testRouteErrnos() []struct {
	name  string
	errno syscall.Errno
} {
	return []struct {
		name  string
		errno syscall.Errno
	}{
		{"netunreach", windows.WSAENETUNREACH},
		{"hostunreach", windows.WSAEHOSTUNREACH},
		{"netdown", windows.WSAENETDOWN},
		{"addrnotavail", windows.WSAEADDRNOTAVAIL},
		{"netreset", windows.WSAENETRESET},
		{"hostdown", windows.WSAEHOSTDOWN},
	}
}

func testTransientErrno() error {
	return windows.WSAEWOULDBLOCK
}

func testPrimaryFatalErrno() syscall.Errno {
	return windows.WSAENETUNREACH
}
