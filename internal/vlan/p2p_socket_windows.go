//go:build windows && !android && !ios

package vlan

import (
	"net"

	"golang.org/x/sys/windows"
)

const (
	winIPDontFragment = 14 // IP_DONTFRAGMENT in ws2ipdef.h
	winIPv6DontFrag   = 14 // IPV6_DONTFRAG in ws2ipdef.h
)

func setUDPDontFragment(conn *net.UDPConn, isV6 bool, enabled bool) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	val := 0
	if enabled {
		val = 1
	}
	var sockErr error
	ctrlErr := raw.Control(func(fd uintptr) {
		if isV6 {
			sockErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IPV6, winIPv6DontFrag, val)
		}
		// Best-effort on dual-stack sockets for IPv4-mapped sends as well.
		if err4 := windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, winIPDontFragment, val); err4 != nil && sockErr == nil && !isV6 {
			sockErr = err4
		}
	})
	if ctrlErr != nil {
		return ctrlErr
	}
	return sockErr
}
