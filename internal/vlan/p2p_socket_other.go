//go:build !windows && !android && !ios

package vlan

import "net"

func setUDPDontFragment(_ *net.UDPConn, _ bool, _ bool) error {
	// Non-Windows DF sockopt will be expanded when targeting Linux/macOS desktop builds.
	return nil
}
