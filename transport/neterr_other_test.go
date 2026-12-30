//go:build !windows

package transport

import "syscall"

func testRouteErrnos() []struct {
	name  string
	errno syscall.Errno
} {
	return []struct {
		name  string
		errno syscall.Errno
	}{
		{"netunreach", syscall.ENETUNREACH},
		{"hostunreach", syscall.EHOSTUNREACH},
		{"netdown", syscall.ENETDOWN},
		{"addrnotavail", syscall.EADDRNOTAVAIL},
		{"netreset", syscall.ENETRESET},
		{"hostdown", syscall.EHOSTDOWN},
	}
}

func testTransientErrno() error {
	return syscall.EAGAIN
}

func testPrimaryFatalErrno() syscall.Errno {
	return syscall.ENETUNREACH
}
