package desktop

import (
	"net"
	"net/netip"
	"time"
)

const (
	defaultNetworkDebounce = 350 * time.Millisecond
	defaultTriggerCooldown = 2 * time.Second
)

type routeProbe struct {
	localIP netip.Addr
	ifIndex uint32
	ok      bool
}

type triggerRecord struct {
	connLocal netip.Addr
	newLocal  netip.Addr
	remote    netip.Addr
	ifIndex   uint32
	at        time.Time
}

// networkChangeFilter debounces and filters OS network/route change notifications
// against the active connected UDP socket's bound local IP and best egress interface.
// Owned exclusively by a single goroutine (or unit test).
type networkChangeFilter struct {
	getEndpoints func() (local, remote netip.Addr, ok bool)
	probeFn      func(remote netip.Addr) routeProbe
	onChange     func()
	nowFn        func() time.Time
	cooldown     time.Duration

	hasBaseline   bool
	baseConnLocal netip.Addr
	baseRemote    netip.Addr
	baseIfIndex   uint32
	sawRouteLost  bool
	lastTrigger   triggerRecord
}

func newNetworkChangeFilter(
	getEndpoints func() (local, remote netip.Addr, ok bool),
	probeFn func(remote netip.Addr) routeProbe,
	onChange func(),
) *networkChangeFilter {
	return &networkChangeFilter{
		getEndpoints: getEndpoints,
		probeFn:      probeFn,
		onChange:     onChange,
		nowFn:        time.Now,
		cooldown:     defaultTriggerCooldown,
	}
}

func (f *networkChangeFilter) evaluate() {
	if f.getEndpoints == nil || f.probeFn == nil || f.onChange == nil {
		return
	}
	connLocal, remote, ok := f.getEndpoints()
	if !ok || !remote.IsValid() {
		f.hasBaseline = false
		f.sawRouteLost = false
		return
	}
	connLocal = connLocal.Unmap()
	remote = remote.Unmap()
	if remote.IsLoopback() {
		return
	}

	cur := f.probeFn(remote)
	if !cur.ok {
		// Route temporarily unavailable (e.g. old NIC disabled before new route finishes DHCP).
		f.sawRouteLost = true
		return
	}
	curLocal := cur.localIP.Unmap()
	localMismatch := connLocal.IsValid() && !connLocal.IsUnspecified() && curLocal.IsValid() && curLocal != connLocal

	if !f.hasBaseline || f.baseRemote != remote || f.baseConnLocal != connLocal {
		if localMismatch {
			f.fire(connLocal, curLocal, remote, cur.ifIndex)
			return
		}
		f.hasBaseline = true
		f.baseRemote = remote
		f.baseConnLocal = connLocal
		f.baseIfIndex = cur.ifIndex
		f.sawRouteLost = false
		return
	}

	ifIndexChanged := f.baseIfIndex != 0 && cur.ifIndex != 0 && cur.ifIndex != f.baseIfIndex
	if localMismatch || ifIndexChanged || f.sawRouteLost {
		f.fire(connLocal, curLocal, remote, cur.ifIndex)
	}
}

func (f *networkChangeFilter) fire(connLocal, newLocal, remote netip.Addr, ifIndex uint32) {
	now := f.nowFn()
	if !f.lastTrigger.at.IsZero() &&
		now.Sub(f.lastTrigger.at) < f.cooldown &&
		f.lastTrigger.connLocal == connLocal &&
		f.lastTrigger.newLocal == newLocal &&
		f.lastTrigger.remote == remote &&
		f.lastTrigger.ifIndex == ifIndex {
		return
	}
	f.lastTrigger = triggerRecord{
		connLocal: connLocal,
		newLocal:  newLocal,
		remote:    remote,
		ifIndex:   ifIndex,
		at:        now,
	}
	f.hasBaseline = true
	f.baseRemote = remote
	f.baseConnLocal = newLocal
	f.baseIfIndex = ifIndex
	f.sawRouteLost = false
	f.onChange()
}

// resolveRouteLocalIP asks the OS routing table which local source IP would be
// chosen to reach remote without sending any packets on the wire.
func resolveRouteLocalIP(remote netip.Addr) (netip.Addr, bool) {
	remote = remote.Unmap()
	if !remote.IsValid() {
		return netip.Addr{}, false
	}
	dst := &net.UDPAddr{
		IP:   remote.AsSlice(),
		Port: 9987,
		Zone: remote.Zone(),
	}
	conn, err := net.DialUDP("udp", nil, dst)
	if err != nil {
		return netip.Addr{}, false
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr == nil {
		return netip.Addr{}, false
	}
	ip, ok := netip.AddrFromSlice(addr.IP)
	if !ok {
		return netip.Addr{}, false
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		return netip.Addr{}, false
	}
	return ip, true
}
