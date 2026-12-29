//go:build !windows

package desktop

import "net/netip"

// NetworkMonitor is a no-op stub on non-Windows desktop platforms.
type NetworkMonitor struct{}

// NewNetworkMonitor constructs a no-op NetworkMonitor on non-Windows platforms.
func NewNetworkMonitor(func() (local, remote netip.Addr, ok bool), func()) *NetworkMonitor {
	return &NetworkMonitor{}
}

// Start is a no-op on non-Windows platforms.
func (*NetworkMonitor) Start() {}

// Close is a no-op on non-Windows platforms.
func (*NetworkMonitor) Close() {}
