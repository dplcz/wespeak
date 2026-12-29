package desktop

import (
	"net/netip"
	"testing"
	"time"
)

func TestNetworkChangeFilter(t *testing.T) {
	var (
		connLocal = netip.MustParseAddr("192.168.1.10")
		remote    = netip.MustParseAddr("203.0.113.5")
		active    = true
		curProbe  = routeProbe{localIP: connLocal, ifIndex: 12, ok: true}
		now       = time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)
		triggers  int
	)

	f := newNetworkChangeFilter(
		func() (netip.Addr, netip.Addr, bool) {
			if !active {
				return netip.Addr{}, netip.Addr{}, false
			}
			return connLocal, remote, true
		},
		func(netip.Addr) routeProbe { return curProbe },
		func() { triggers++ },
	)
	f.nowFn = func() time.Time { return now }

	// 1. Offline is a no-op.
	active = false
	f.evaluate()
	if triggers != 0 {
		t.Fatalf("offline should not trigger, got %d", triggers)
	}

	// 2. First matching check primes baseline without triggering.
	active = true
	f.evaluate()
	if triggers != 0 {
		t.Fatalf("initial matching route should not trigger, got %d", triggers)
	}

	// 3. Unrelated adapter change (same local IP & ifIndex) does not trigger.
	f.evaluate()
	if triggers != 0 {
		t.Fatalf("unchanged route should not trigger, got %d", triggers)
	}

	// 4. Loopback server is ignored.
	savedRemote := remote
	remote = netip.MustParseAddr("127.0.0.1")
	curProbe = routeProbe{localIP: netip.MustParseAddr("192.168.42.5"), ifIndex: 24, ok: true}
	f.evaluate()
	if triggers != 0 {
		t.Fatalf("loopback should not trigger, got %d", triggers)
	}
	remote = savedRemote
	curProbe = routeProbe{localIP: connLocal, ifIndex: 12, ok: true}
	f.evaluate()

	// 5. Disabling old NIC with USB tethering active changes localIP & ifIndex -> triggers immediately.
	curProbe = routeProbe{localIP: netip.MustParseAddr("192.168.42.5"), ifIndex: 24, ok: true}
	f.evaluate()
	if triggers != 1 {
		t.Fatalf("route switch should trigger once, got %d", triggers)
	}

	// 6. Duplicate notification while old socket is still tearing down is suppressed by cooldown.
	now = now.Add(500 * time.Millisecond)
	f.evaluate()
	if triggers != 1 {
		t.Fatalf("duplicate notification within cooldown should be suppressed, got %d", triggers)
	}

	// 7. Switching immediately to a third interface bypasses cooldown for the previous tuple.
	curProbe = routeProbe{localIP: netip.MustParseAddr("10.0.0.8"), ifIndex: 31, ok: true}
	f.evaluate()
	if triggers != 2 {
		t.Fatalf("switch to third IP should trigger immediately, got %d", triggers)
	}

	// 8. After reconnecting on 10.0.0.8 / ifIndex 31, same-IP interface switch triggers.
	connLocal = netip.MustParseAddr("10.0.0.8")
	f.evaluate() // updates baseline to connLocal=10.0.0.8, ifIndex=31
	curProbe = routeProbe{localIP: netip.MustParseAddr("10.0.0.8"), ifIndex: 44, ok: true}
	f.evaluate()
	if triggers != 3 {
		t.Fatalf("same-IP ifIndex switch should trigger, got %d", triggers)
	}

	// 9. Route temporarily lost then restored triggers once when connectivity returns.
	connLocal = netip.MustParseAddr("10.0.0.8")
	curProbe = routeProbe{}
	f.evaluate()
	if triggers != 3 {
		t.Fatalf("lost route with no replacement should wait, got %d", triggers)
	}
	now = now.Add(3 * time.Second)
	curProbe = routeProbe{localIP: netip.MustParseAddr("10.0.0.8"), ifIndex: 44, ok: true}
	f.evaluate()
	if triggers != 4 {
		t.Fatalf("recovered route after outage should trigger, got %d", triggers)
	}

	// 10. Fresh filter with immediate localIP mismatch triggers even without prior baseline.
	freshTriggers := 0
	fresh := newNetworkChangeFilter(
		func() (netip.Addr, netip.Addr, bool) {
			return netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("203.0.113.5"), true
		},
		func(netip.Addr) routeProbe {
			return routeProbe{localIP: netip.MustParseAddr("192.168.42.5"), ifIndex: 24, ok: true}
		},
		func() { freshTriggers++ },
	)
	fresh.evaluate()
	if freshTriggers != 1 {
		t.Fatalf("fresh filter local mismatch should trigger once, got %d", freshTriggers)
	}
}
