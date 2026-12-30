//go:build !android && !ios

package vlan

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

const (
	defaultLiveSTUNTotalTimeout = 2500 * time.Millisecond
	defaultLiveSTUNSerialGrace  = 600 * time.Millisecond
	defaultLiveSTUNAltTimeout   = 700 * time.Millisecond
	defaultLiveSTUNCacheTTL     = 30 * time.Second
	defaultLiveSTUNFailCacheTTL = 3 * time.Second
	defaultLiveUPnPRenew        = 180 * time.Second
	defaultLiveTrickleGrace     = 400 * time.Millisecond
)

type stunWaitResult struct {
	mapped netip.AddrPort
	from   netip.AddrPort
}

type stunLiveOptions struct {
	Servers          []string
	AltPortServers   []string // nil uses DefaultNon3478STUNServers when Servers is empty
	PerServerTimeout time.Duration
	TotalTimeout     time.Duration
	SerialGrace      time.Duration
	CacheTTL         time.Duration
	NowFn            func() time.Time
	OnLog            func(format string, args ...any)
}

func (o *stunLiveOptions) applyDefaults() {
	if o.PerServerTimeout <= 0 {
		o.PerServerTimeout = defaultSTUNServerTimeout
	}
	if o.TotalTimeout <= 0 {
		o.TotalTimeout = defaultLiveSTUNTotalTimeout
	}
	if o.SerialGrace <= 0 {
		o.SerialGrace = defaultLiveSTUNSerialGrace
	}
	if o.CacheTTL <= 0 {
		o.CacheTTL = defaultLiveSTUNCacheTTL
	}
	if o.NowFn == nil {
		o.NowFn = time.Now
	}
}

// liveSTUNProber sends RFC 5389 Binding Requests through the shared P2PSocket,
// matches replies by TransactionID, caches results for 30s per local port, and
// guarantees zero DNS/UDP traffic when disabled.
type liveSTUNProber struct {
	opts stunLiveOptions

	pendingMu sync.Mutex
	pending   map[[12]byte]chan stunWaitResult

	probeMu    sync.Mutex // serializes STUN refreshes to avoid duplicate waves
	cacheValid bool
	cachePort  uint16
	cacheAt    time.Time
	cacheTTL   time.Duration
	cacheCands []Candidate
	cacheNAT   NATMappingType
	cacheDelta int
	cacheErr   string
}

func newLiveSTUNProber(opts stunLiveOptions) *liveSTUNProber {
	opts.applyDefaults()
	return &liveSTUNProber{
		opts:    opts,
		pending: make(map[[12]byte]chan stunWaitResult),
	}
}

func (p *liveSTUNProber) logf(format string, args ...any) {
	if p.opts.OnLog != nil {
		p.opts.OnLog(format, args...)
	}
}

func (p *liveSTUNProber) Invalidate() {
	p.probeMu.Lock()
	p.cacheValid = false
	p.cacheCands = nil
	p.cacheNAT = NATTypeUnknown
	p.cacheDelta = 0
	p.cacheErr = ""
	p.probeMu.Unlock()
}

func (p *liveSTUNProber) LastError() string {
	p.probeMu.Lock()
	defer p.probeMu.Unlock()
	return p.cacheErr
}

func (p *liveSTUNProber) handlePacket(pkt []byte, from netip.AddrPort) {
	if len(pkt) < STUNHeaderSize || !IsSTUNPacket(pkt) {
		return
	}
	var txID [12]byte
	copy(txID[:], pkt[8:20])
	p.pendingMu.Lock()
	ch, ok := p.pending[txID]
	p.pendingMu.Unlock()
	if !ok {
		return
	}
	mapped, err := ParseSTUNBindingResponse(pkt, txID)
	if err != nil {
		return
	}
	select {
	case ch <- stunWaitResult{mapped: mapped, from: from}:
	default:
	}
}

func (p *liveSTUNProber) Probe(ctx context.Context, sock *P2PSocket, snap LocalNetworkSnapshot) ([]Candidate, NATMappingType, int, error) {
	if sock == nil {
		return nil, NATTypeUnknown, 0, errors.New("p2p stun: nil socket")
	}
	port := sock.LocalPort()
	if port == 0 {
		return nil, NATTypeUnknown, 0, errors.New("p2p stun: socket port is 0")
	}

	p.probeMu.Lock()
	defer p.probeMu.Unlock()

	now := p.opts.NowFn()
	if p.cacheValid && p.cachePort == port && now.Sub(p.cacheAt) < p.cacheTTL {
		if len(p.cacheCands) == 0 && p.cacheErr != "" {
			return nil, p.cacheNAT, p.cacheDelta, errors.New(p.cacheErr)
		}
		return append([]Candidate(nil), p.cacheCands...), p.cacheNAT, p.cacheDelta, nil
	}

	totalCtx, cancel := context.WithTimeout(ctx, p.opts.TotalTimeout)
	defer cancel()

	var localPubV4, localPubV6 []netip.Addr
	for _, a := range snap.Addresses {
		if a.Excluded || a.Scope != "public" {
			continue
		}
		ip, err := netip.ParseAddr(a.Address)
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		if ip.Is4() {
			localPubV4 = append(localPubV4, ip)
		} else if ip.Is6() {
			localPubV6 = append(localPubV6, ip)
		}
	}

	serversV4 := p.opts.Servers
	if len(serversV4) == 0 {
		serversV4 = DefaultSTUNServers
	}
	serversV6 := p.opts.Servers
	if len(serversV6) == 0 {
		serversV6 = DefaultIPv6STUNServers
	}

	type familyOut struct {
		cands []Candidate
		nat   NATMappingType
		delta int
		ok    bool
		err   string
	}
	var wg sync.WaitGroup
	var outV4, outV6 familyOut

	if sock.SupportsIPv4() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outV4.cands, outV4.nat, outV4.delta, outV4.ok, outV4.err = p.probeFamily(totalCtx, sock, "ip4", serversV4, port, localPubV4, PrioSRFLX)
		}()
	}
	if sock.SupportsIPv6() && snap.GlobalIPv6Count > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outV6.cands, outV6.nat, outV6.delta, outV6.ok, outV6.err = p.probeFamily(totalCtx, sock, "ip6", serversV6, port, localPubV6, PrioSRFLX6)
		}()
	}
	wg.Wait()

	var combined []Candidate
	seen := make(map[netip.AddrPort]bool)
	for _, c := range append(outV4.cands, outV6.cands...) {
		if !c.Addr.IsValid() || seen[c.Addr] {
			continue
		}
		seen[c.Addr] = true
		combined = append(combined, c)
	}

	nat := NATTypeUnknown
	delta := 0
	if outV4.ok {
		nat = outV4.nat
		delta = outV4.delta
	}

	p.cacheValid = true
	p.cachePort = port
	p.cacheAt = p.opts.NowFn()
	p.cacheCands = append([]Candidate(nil), combined...)
	p.cacheNAT = nat
	p.cacheDelta = delta
	if len(combined) == 0 {
		p.cacheTTL = defaultLiveSTUNFailCacheTTL
		if p.opts.CacheTTL < p.cacheTTL {
			p.cacheTTL = p.opts.CacheTTL
		}
		errMsg := outV4.err
		if errMsg == "" {
			errMsg = outV6.err
		}
		if errMsg == "" {
			errMsg = "no responses received"
		}
		p.cacheErr = errMsg
		return nil, nat, delta, fmt.Errorf("p2p stun: %s", errMsg)
	}
	p.cacheTTL = p.opts.CacheTTL
	p.cacheErr = ""
	return combined, nat, delta, nil
}

func resolveSTUNTargetsParallel(ctx context.Context, servers []string, network string, maxTargets int) ([]resolvedSTUNTarget, string) {
	limit := len(servers)
	if limit > 4 {
		limit = 4
	}
	type resItem struct {
		idx    int
		server string
		port   uint16
		ip     netip.Addr
		err    string
	}
	results := make([]resItem, limit)
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		raw := servers[i]
		wg.Add(1)
		go func(idx int, server string) {
			defer wg.Done()
			targets, fails := resolveDistinctSTUNTargets(ctx, []string{server}, network, 1)
			if len(targets) > 0 {
				results[idx] = resItem{
					idx:    idx,
					server: targets[0].server,
					port:   targets[0].addr.Port(),
					ip:     targets[0].addr.Addr().Unmap(),
				}
				return
			}
			msg := "no matching address"
			if len(fails) > 0 && fails[0].Error != "" {
				msg = fails[0].Error
			}
			results[idx] = resItem{idx: idx, server: server, err: msg}
		}(i, raw)
	}
	wg.Wait()

	seenIP := make(map[netip.Addr]bool)
	var out []resolvedSTUNTarget
	firstErr := ""
	for _, r := range results {
		if !r.ip.IsValid() {
			if firstErr == "" && r.err != "" {
				firstErr = fmt.Sprintf("%s: %s", r.server, r.err)
			}
			continue
		}
		if seenIP[r.ip] {
			continue
		}
		seenIP[r.ip] = true
		out = append(out, resolvedSTUNTarget{
			server: r.server,
			addr:   netip.AddrPortFrom(r.ip, r.port),
		})
		if len(out) >= maxTargets {
			break
		}
	}
	if len(out) == 0 && firstErr == "" {
		firstErr = "no reachable STUN servers resolved"
	}
	return out, firstErr
}

func (p *liveSTUNProber) probeFamily(ctx context.Context, sock *P2PSocket, network string, servers []string, localPort uint16, localPub []netip.Addr, prio int) ([]Candidate, NATMappingType, int, bool, string) {
	targets, dnsErr := resolveSTUNTargetsParallel(ctx, servers, network, 3)
	if len(targets) == 0 {
		p.logf("[p2p] stun %s dns failed: %s", network, dnsErr)
		return nil, NATTypeUnknown, 0, false, dnsErr
	}

	type inflight struct {
		idx    int
		txID   [12]byte
		ch     chan stunWaitResult
		target resolvedSTUNTarget
	}
	startOne := func(idx int, t resolvedSTUNTarget) (*inflight, bool) {
		req, txID, err := BuildSTUNBindingRequest()
		if err != nil {
			return nil, false
		}
		ch := make(chan stunWaitResult, 1)
		p.pendingMu.Lock()
		p.pending[txID] = ch
		p.pendingMu.Unlock()
		if err := sock.WriteTo(req[:], t.addr); err != nil {
			p.pendingMu.Lock()
			delete(p.pending, txID)
			p.pendingMu.Unlock()
			return nil, false
		}
		return &inflight{idx: idx, txID: txID, ch: ch, target: t}, true
	}
	cleanup := func(in *inflight) {
		if in == nil {
			return
		}
		p.pendingMu.Lock()
		delete(p.pending, in.txID)
		p.pendingMu.Unlock()
	}

	// Fast-serial wave: send target 0 first; once it replies (or SerialGrace passes), send target 1.
	// If fewer than 2 responses arrive and target 2 exists, fire target 2 as backup.
	var active []*inflight
	defer func() {
		for _, in := range active {
			cleanup(in)
		}
	}()

	results := make([]netip.AddrPort, len(targets))
	got := make([]bool, len(targets))
	started := make([]bool, len(targets))
	replyCount := 0

	chans := make([]<-chan stunWaitResult, len(targets))
	launch := func(idx int) bool {
		if idx >= len(targets) || started[idx] {
			return false
		}
		started[idx] = true
		in, ok := startOne(idx, targets[idx])
		if !ok {
			return false
		}
		active = append(active, in)
		chans[idx] = in.ch
		return true
	}

	launch(0)
	if len(active) == 0 && len(targets) > 1 {
		launch(1)
	}
	if len(active) == 0 && len(targets) > 2 {
		launch(2)
	}
	if len(active) == 0 {
		p.logf("[p2p] stun %s write failed across %d targets", network, len(targets))
		return nil, NATTypeUnknown, 0, false, "udp write failed"
	}

	graceTimer := time.NewTimer(p.opts.SerialGrace)
	defer graceTimer.Stop()
	deadlineTimer := time.NewTimer(p.opts.PerServerTimeout)
	defer deadlineTimer.Stop()
	nextIdx := 1
	if started[1] {
		nextIdx = 2
	}

	for replyCount < 2 {
		var c0, c1, c2 <-chan stunWaitResult
		if len(chans) > 0 && !got[0] {
			c0 = chans[0]
		}
		if len(chans) > 1 && !got[1] {
			c1 = chans[1]
		}
		if len(chans) > 2 && !got[2] {
			c2 = chans[2]
		}
		var graceC <-chan time.Time
		if nextIdx < len(targets) {
			graceC = graceTimer.C
		}
		select {
		case res := <-c0:
			results[0] = res.mapped
			got[0] = true
			replyCount++
			if nextIdx < len(targets) && replyCount < 2 {
				launch(nextIdx)
				nextIdx++
				if nextIdx < len(targets) {
					graceTimer.Reset(p.opts.SerialGrace)
				}
			}
		case res := <-c1:
			results[1] = res.mapped
			got[1] = true
			replyCount++
			if nextIdx < len(targets) && replyCount < 2 {
				launch(nextIdx)
				nextIdx++
			}
		case res := <-c2:
			results[2] = res.mapped
			got[2] = true
			replyCount++
		case <-graceC:
			if nextIdx < len(targets) {
				launch(nextIdx)
				nextIdx++
				if nextIdx < len(targets) {
					graceTimer.Reset(p.opts.SerialGrace)
				}
			}
		case <-deadlineTimer.C:
			if nextIdx < len(targets) && replyCount < 2 {
				launch(nextIdx)
				nextIdx++
				deadlineTimer.Reset(p.opts.SerialGrace)
				continue
			}
			goto done
		case <-ctx.Done():
			goto done
		}
		if replyCount >= 2 {
			break
		}
		allDone := true
		for i := range targets {
			if !started[i] || (chans[i] != nil && !got[i]) {
				allDone = false
				break
			}
		}
		if allDone {
			break
		}
	}

done:
	var mapped []netip.AddrPort
	for i := range results {
		if got[i] && results[i].IsValid() {
			mapped = append(mapped, results[i])
		}
	}
	if len(mapped) == 0 {
		msg := fmt.Sprintf("timeout (%d targets tried, ctx=%v)", len(active), ctx.Err())
		p.logf("[p2p] stun %s failed: %s", network, msg)
		return nil, NATTypeUnknown, 0, false, msg
	}

	nat, delta := classifyPairNAT(mapped, localPort, localPub)
	ports := make([]uint16, len(mapped))
	for i, ap := range mapped {
		ports[i] = ap.Port()
	}

	// Cross-check one non-3478 STUN endpoint when IPv4 looks sequential symmetric so we do
	// not waste 64 predicted probes on NATs that bucket dstPort=3478 separately from high ports.
	if network == "ip4" && nat == NATTypeSym && delta != 0 && absInt(delta) <= 16 && ctx.Err() == nil {
		altServers := p.opts.AltPortServers
		if altServers == nil && len(p.opts.Servers) == 0 {
			altServers = DefaultNon3478STUNServers
		}
		if len(altServers) > 0 {
			lastPort := mapped[len(mapped)-1].Port()
			if altAP, altPort, ok := p.probeAltPort(ctx, sock, network, altServers); ok {
				if isPortPoolJump(lastPort, altAP.Port(), delta) {
					p.logf("[p2p] stun ip4: port-pool jump detected (3478=%d delta=%+d alt:%d=%d) -> disabling prediction",
						lastPort, delta, altPort, altAP.Port())
					delta = 0
				} else {
					p.logf("[p2p] stun ip4: alt:%d=%d consistent with sequential delta=%+d", altPort, altAP.Port(), delta)
				}
			}
		}
	}

	p.logf("[p2p] stun %s: nat=%s delta=%d ports=%v", network, nat, delta, ports)
	cands := make([]Candidate, 0, len(mapped))
	seen := make(map[netip.AddrPort]bool, len(mapped))
	for _, ap := range mapped {
		ap = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
		if seen[ap] {
			continue
		}
		seen[ap] = true
		cands = append(cands, Candidate{
			Type:     CandSRFLX,
			Addr:     ap,
			Priority: prio,
		})
	}
	return cands, nat, delta, true, ""
}

func (p *liveSTUNProber) probeAltPort(ctx context.Context, sock *P2PSocket, network string, servers []string) (netip.AddrPort, uint16, bool) {
	altCtx, cancel := context.WithTimeout(ctx, defaultLiveSTUNAltTimeout)
	defer cancel()
	targets, _ := resolveSTUNTargetsParallel(altCtx, servers, network, len(servers))
	for _, t := range targets {
		if altCtx.Err() != nil {
			return netip.AddrPort{}, 0, false
		}
		req, txID, err := BuildSTUNBindingRequest()
		if err != nil {
			continue
		}
		ch := make(chan stunWaitResult, 1)
		p.pendingMu.Lock()
		p.pending[txID] = ch
		p.pendingMu.Unlock()
		if err := sock.WriteTo(req[:], t.addr); err != nil {
			p.pendingMu.Lock()
			delete(p.pending, txID)
			p.pendingMu.Unlock()
			continue
		}
		timer := time.NewTimer(defaultLiveSTUNAltTimeout)
		select {
		case res := <-ch:
			timer.Stop()
			p.pendingMu.Lock()
			delete(p.pending, txID)
			p.pendingMu.Unlock()
			return res.mapped, t.addr.Port(), true
		case <-timer.C:
			p.pendingMu.Lock()
			delete(p.pending, txID)
			p.pendingMu.Unlock()
		case <-altCtx.Done():
			timer.Stop()
			p.pendingMu.Lock()
			delete(p.pending, txID)
			p.pendingMu.Unlock()
			return netip.AddrPort{}, 0, false
		}
	}
	return netip.AddrPort{}, 0, false
}

func classifyPairNAT(mapped []netip.AddrPort, localPort uint16, localPublicIPs []netip.Addr) (NATMappingType, int) {
	if len(mapped) == 0 {
		return NATTypeUnknown, 0
	}
	firstIP := mapped[0].Addr().Unmap()
	firstPort := mapped[0].Port()
	if len(mapped) == 1 {
		if firstPort == localPort && containsAddr(localPublicIPs, firstIP) {
			return NATTypeOpen, 0
		}
		return NATTypeUnknown, 0
	}
	secondIP := mapped[1].Addr().Unmap()
	secondPort := mapped[1].Port()
	if firstIP == secondIP && firstPort == secondPort {
		if firstPort == localPort && containsAddr(localPublicIPs, firstIP) {
			return NATTypeOpen, 0
		}
		return NATTypeCone, 0
	}
	if firstIP == secondIP && firstPort != secondPort {
		return NATTypeSym, int(secondPort) - int(firstPort)
	}
	return NATTypeUnknown, 0
}

type upnpLeaseKind uint8

const (
	upnpLeaseNone upnpLeaseKind = iota
	upnpLeaseIGD
	upnpLeaseNATPMP
)

type activeUPnPLease struct {
	kind     upnpLeaseKind
	ctrlURL  *url.URL
	svcType  string
	gateway  netip.Addr
	pmpPort  int
	localIP  netip.Addr
	extIP    netip.Addr
	intPort  uint16
	extPort  uint16
	renewAt  time.Time
	leaseSec uint32
}

type upnpLiveOptions struct {
	SSDPAddr         string
	NATPMPPort       int
	DiscoveryTimeout time.Duration
	HTTPTimeout      time.Duration
	CleanupTimeout   time.Duration
	LeaseSeconds     uint32
	RenewInterval    time.Duration
	SnapshotFn       func() (LocalNetworkSnapshot, error)
	NowFn            func() time.Time
	OnLog            func(format string, args ...any)
}

func (o *upnpLiveOptions) applyDefaults() {
	if o.DiscoveryTimeout <= 0 {
		o.DiscoveryTimeout = upnpDiscoveryTimeout
	}
	if o.HTTPTimeout <= 0 {
		o.HTTPTimeout = upnpHTTPTimeout
	}
	if o.CleanupTimeout <= 0 {
		o.CleanupTimeout = upnpCleanupTimeout
	}
	if o.LeaseSeconds == 0 {
		o.LeaseSeconds = upnpDefaultLeaseSec
	}
	if o.RenewInterval <= 0 {
		o.RenewInterval = defaultLiveUPnPRenew
	}
	if o.SnapshotFn == nil {
		o.SnapshotFn = CollectLocalNetworkSnapshot
	}
	if o.NowFn == nil {
		o.NowFn = time.Now
	}
}

// liveUPnPManager maintains a single short-lease (300s) UPnP IGD or NAT-PMP UDP mapping
// with SSRF checks, public-IPv4-only filtering, 180s renewal, and 500ms cleanup on exit.
type liveUPnPManager struct {
	opts upnpLiveOptions

	opMu     sync.Mutex
	mu       sync.Mutex
	lease    *activeUPnPLease
	renewing bool
	stopCh   chan struct{}
	closed   bool
	wg       sync.WaitGroup
}

func newLiveUPnPManager(opts upnpLiveOptions) *liveUPnPManager {
	opts.applyDefaults()
	return &liveUPnPManager{
		opts:   opts,
		stopCh: make(chan struct{}),
	}
}

func (m *liveUPnPManager) logf(format string, args ...any) {
	if m.opts.OnLog != nil {
		m.opts.OnLog(format, args...)
	}
}

func (m *liveUPnPManager) EnsureMapping(ctx context.Context, localPort uint16) ([]Candidate, error) {
	if localPort == 0 {
		return nil, nil
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()

	now := m.opts.NowFn()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("p2p upnp: manager closed")
	}
	if m.lease != nil && m.lease.intPort == localPort && now.Before(m.lease.renewAt) {
		c := Candidate{
			Type:     CandUPnP,
			Addr:     netip.AddrPortFrom(m.lease.extIP, m.lease.extPort),
			Priority: PrioUPnP,
		}
		m.mu.Unlock()
		return []Candidate{c}, nil
	}
	oldLease := m.lease
	m.lease = nil
	m.mu.Unlock()

	if oldLease != nil {
		m.releaseLease(oldLease)
	}

	snap, err := m.opts.SnapshotFn()
	if err != nil {
		return nil, err
	}
	gw, err := netip.ParseAddr(snap.DefaultGateway)
	if err != nil || !gw.Unmap().Is4() {
		return nil, errors.New("p2p upnp: no default IPv4 gateway")
	}
	gw = gw.Unmap()
	localIP, err := netip.ParseAddr(snap.GatewayLocalIP)
	if err != nil || !localIP.Unmap().Is4() {
		return nil, errors.New("p2p upnp: no local IPv4 address")
	}
	localIP = localIP.Unmap()
	var gwPrefix netip.Prefix
	if snap.GatewayPrefix != "" {
		gwPrefix, _ = netip.ParsePrefix(snap.GatewayPrefix)
	}

	if lease, err := m.tryUPnPIGD(ctx, gw, gwPrefix, localIP, localPort); err == nil {
		m.storeLease(lease)
		return []Candidate{{
			Type:     CandUPnP,
			Addr:     netip.AddrPortFrom(lease.extIP, lease.extPort),
			Priority: PrioUPnP,
		}}, nil
	}
	if lease, err := m.tryNATPMP(ctx, gw, localIP, localPort); err == nil {
		m.storeLease(lease)
		return []Candidate{{
			Type:     CandUPnP,
			Addr:     netip.AddrPortFrom(lease.extIP, lease.extPort),
			Priority: PrioUPnP,
		}}, nil
	} else {
		return nil, err
	}
}

func (m *liveUPnPManager) storeLease(lease *activeUPnPLease) {
	m.mu.Lock()
	if !m.closed {
		m.lease = lease
	}
	m.mu.Unlock()
}

func (m *liveUPnPManager) tryUPnPIGD(ctx context.Context, gw netip.Addr, gwPrefix netip.Prefix, localIP netip.Addr, localPort uint16) (*activeUPnPLease, error) {
	res := ProbeUPnPIGD(ctx, UPnPProbeOptions{
		Gateway:        gw,
		GatewayPrefix:  gwPrefix,
		LocalIP:        localIP,
		SSDPAddr:       m.opts.SSDPAddr,
		TestPortMap:    false,
		Timeout:        m.opts.DiscoveryTimeout,
		HTTPTimeout:    m.opts.HTTPTimeout,
		CleanupTimeout: m.opts.CleanupTimeout,
	})
	if !res.Found {
		return nil, errors.New("p2p upnp: igd not found")
	}
	if res.ExternalIPClass != "public" {
		return nil, fmt.Errorf("p2p upnp: external ip class %q not public", res.ExternalIPClass)
	}
	extIP, err := netip.ParseAddr(res.ExternalIP)
	if err != nil || !IsPublicUnicastIPv4(extIP) {
		return nil, errors.New("p2p upnp: invalid non-public external ip")
	}
	ctrlURL, err := ValidateSSDPLocation(res.ControlURL, gw, gwPrefix)
	if err != nil {
		return nil, err
	}
	httpClient := newRestrictedHTTPClient(m.opts.HTTPTimeout)
	if err := upnpAddPortMapping(ctx, httpClient, ctrlURL, res.ServiceType, localPort, localPort, localIP, m.opts.LeaseSeconds, upnpMappingDesc); err != nil {
		return nil, err
	}
	return &activeUPnPLease{
		kind:     upnpLeaseIGD,
		ctrlURL:  ctrlURL,
		svcType:  res.ServiceType,
		gateway:  gw,
		localIP:  localIP,
		extIP:    extIP.Unmap(),
		intPort:  localPort,
		extPort:  localPort,
		renewAt:  m.opts.NowFn().Add(m.opts.RenewInterval),
		leaseSec: m.opts.LeaseSeconds,
	}, nil
}

func (m *liveUPnPManager) tryNATPMP(ctx context.Context, gw, localIP netip.Addr, localPort uint16) (*activeUPnPLease, error) {
	pmpPort := m.opts.NATPMPPort
	if pmpPort <= 0 {
		pmpPort = natPMPPort
	}
	res := ProbeNATPMP(ctx, NATPMPProbeOptions{
		Gateway:        gw,
		Port:           pmpPort,
		TestPortMap:    false,
		Timeout:        m.opts.DiscoveryTimeout,
		CleanupTimeout: m.opts.CleanupTimeout,
	})
	if !res.Found {
		return nil, errors.New("p2p nat-pmp: gateway not found")
	}
	if res.ExternalIPClass != "public" {
		return nil, fmt.Errorf("p2p nat-pmp: external ip class %q not public", res.ExternalIPClass)
	}
	extIP, err := netip.ParseAddr(res.ExternalIP)
	if err != nil || !IsPublicUnicastIPv4(extIP) {
		return nil, errors.New("p2p nat-pmp: invalid non-public external ip")
	}
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: gw.AsSlice(), Port: pmpPort})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	mappedPort, _, err := natPMPMapUDP(ctx, conn, localPort, localPort, m.opts.LeaseSeconds, m.opts.DiscoveryTimeout)
	if err != nil {
		return nil, err
	}
	return &activeUPnPLease{
		kind:     upnpLeaseNATPMP,
		gateway:  gw,
		pmpPort:  pmpPort,
		localIP:  localIP,
		extIP:    extIP.Unmap(),
		intPort:  localPort,
		extPort:  mappedPort,
		renewAt:  m.opts.NowFn().Add(m.opts.RenewInterval),
		leaseSec: m.opts.LeaseSeconds,
	}, nil
}

// MaybeRenew triggers a non-blocking renewal when the active lease reaches 60% lifetime (180s).
func (m *liveUPnPManager) MaybeRenew(ctx context.Context) {
	now := m.opts.NowFn()
	m.mu.Lock()
	if m.closed || m.renewing || m.lease == nil || now.Before(m.lease.renewAt) {
		m.mu.Unlock()
		return
	}
	leaseCopy := *m.lease
	m.renewing = true
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			m.mu.Lock()
			m.renewing = false
			m.mu.Unlock()
		}()
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		err := m.renewLease(rctx, &leaseCopy)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed || m.lease == nil || m.lease.intPort != leaseCopy.intPort || m.lease.extPort != leaseCopy.extPort {
			return
		}
		if err != nil {
			m.logf("[p2p] UPnP/NAT-PMP lease renew failed: %v", err)
			m.lease.renewAt = m.opts.NowFn().Add(30 * time.Second)
			return
		}
		m.lease.renewAt = m.opts.NowFn().Add(m.opts.RenewInterval)
	}()
}

func (m *liveUPnPManager) renewLease(ctx context.Context, lease *activeUPnPLease) error {
	switch lease.kind {
	case upnpLeaseIGD:
		httpClient := newRestrictedHTTPClient(m.opts.HTTPTimeout)
		return upnpAddPortMapping(ctx, httpClient, lease.ctrlURL, lease.svcType, lease.extPort, lease.intPort, lease.localIP, lease.leaseSec, upnpMappingDesc)
	case upnpLeaseNATPMP:
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: lease.gateway.AsSlice(), Port: lease.pmpPort})
		if err != nil {
			return err
		}
		defer conn.Close()
		_, _, err = natPMPMapUDP(ctx, conn, lease.intPort, lease.extPort, lease.leaseSec, m.opts.DiscoveryTimeout)
		return err
	default:
		return nil
	}
}

func (m *liveUPnPManager) releaseLease(lease *activeUPnPLease) {
	if lease == nil {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.Background(), m.opts.CleanupTimeout)
	defer cancel()
	switch lease.kind {
	case upnpLeaseIGD:
		httpClient := newRestrictedHTTPClient(m.opts.CleanupTimeout)
		if err := upnpDeletePortMapping(cleanCtx, httpClient, lease.ctrlURL, lease.svcType, lease.extPort); err != nil {
			m.logf("[p2p] UPnP DeletePortMapping failed: %v", err)
		}
	case upnpLeaseNATPMP:
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: lease.gateway.AsSlice(), Port: lease.pmpPort})
		if err != nil {
			return
		}
		defer conn.Close()
		if _, _, err := natPMPMapUDP(cleanCtx, conn, lease.intPort, 0, 0, m.opts.CleanupTimeout); err != nil {
			m.logf("[p2p] NAT-PMP lease cleanup failed: %v", err)
		}
	}
}

// Cleanup deletes any active mapping (<=500ms timeout) without permanently closing the manager.
func (m *liveUPnPManager) Cleanup() {
	m.mu.Lock()
	lease := m.lease
	m.lease = nil
	m.mu.Unlock()
	if lease != nil {
		m.releaseLease(lease)
	}
}

// Close marks the manager closed, deletes any active mapping (<=500ms), and waits for renewals.
func (m *liveUPnPManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopCh)
	lease := m.lease
	m.lease = nil
	m.mu.Unlock()
	if lease != nil {
		m.releaseLease(lease)
	}
	m.wg.Wait()
}
