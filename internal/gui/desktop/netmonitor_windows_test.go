//go:build windows

package desktop

import (
	"net/netip"
	"testing"
)

func TestWindowsNetworkMonitorLifecycleAndProbe(t *testing.T) {
	m := NewNetworkMonitor(
		func() (netip.Addr, netip.Addr, bool) { return netip.Addr{}, netip.Addr{}, false },
		func() {},
	)
	m.Start()
	// Idempotent Start/Close must not deadlock or panic.
	m.Start()
	m.Close()
	m.Close()

	ip, ok := resolveRouteLocalIP(netip.MustParseAddr("127.0.0.1"))
	if !ok || !ip.IsLoopback() {
		t.Fatalf("expected loopback route for 127.0.0.1, got ip=%v ok=%v", ip, ok)
	}
	if _, ok := bestWindowsInterfaceIndex(netip.MustParseAddr("127.0.0.1")); !ok {
		t.Fatalf("expected valid interface index for 127.0.0.1")
	}
}
