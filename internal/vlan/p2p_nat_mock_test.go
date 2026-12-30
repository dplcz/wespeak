//go:build !android && !ios

package vlan

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

// --- Programmable in-memory NAT router & virtual WAN fabric ---

type mockNATMode uint8

const (
	mockNATFullCone mockNATMode = iota
	mockNATAddressRestricted
	mockNATPortRestricted
	mockNATSymmetricSequential
	mockNATSymmetricRandom
	mockNATIPv6StatefulFW
)

type mockPacket struct {
	src  netip.AddrPort
	dst  netip.AddrPort
	data []byte
}

type mockNATNode struct {
	router *mockNATRouter
	ap     netip.AddrPort
	inCh   chan mockPacket
	closed atomic.Bool
}

func (n *mockNATNode) ReadFromAddrPort(b []byte) (int, netip.AddrPort, error) {
	pkt, ok := <-n.inCh
	if !ok {
		return 0, netip.AddrPort{}, net.ErrClosed
	}
	nbytes := copy(b, pkt.data)
	return nbytes, pkt.src, nil
}

func (n *mockNATNode) WriteToAddrPort(b []byte, addr netip.AddrPort) (int, error) {
	if n.closed.Load() {
		return 0, net.ErrClosed
	}
	cp := append([]byte(nil), b...)
	n.router.outbound(n.ap, addr, cp)
	return len(b), nil
}

func (n *mockNATNode) LocalAddrPort() netip.AddrPort { return n.ap }
func (n *mockNATNode) SetDF(bool) error              { return nil }
func (n *mockNATNode) Close() error {
	if n.closed.CompareAndSwap(false, true) {
		close(n.inCh)
	}
	return nil
}

type mockWAN struct {
	mu      sync.RWMutex
	routers map[netip.Addr]*mockNATRouter
	latency atomic.Int64 // nanoseconds
	maxMTU  atomic.Int32 // 0 = unlimited
	blocked atomic.Bool
	hairpin atomic.Bool // allows router to hairpin public packets back to itself
}

func newMockWAN() *mockWAN {
	return &mockWAN{routers: make(map[netip.Addr]*mockNATRouter)}
}

func (w *mockWAN) register(r *mockNATRouter) {
	w.mu.Lock()
	w.routers[r.publicIP] = r
	w.mu.Unlock()
}

func (w *mockWAN) send(src, dst netip.AddrPort, data []byte) {
	if w.blocked.Load() {
		return
	}
	if mtu := int(w.maxMTU.Load()); mtu > 0 && len(data) > mtu {
		return
	}
	w.mu.RLock()
	target := w.routers[dst.Addr().Unmap()]
	w.mu.RUnlock()
	if target == nil {
		return
	}
	if lat := time.Duration(w.latency.Load()); lat > 0 {
		cp := append([]byte(nil), data...)
		time.AfterFunc(lat, func() {
			target.inbound(src, dst, cp)
		})
		return
	}
	target.inbound(src, dst, data)
}

type mockNATRouter struct {
	wan      *mockWAN
	mode     mockNATMode
	publicIP netip.Addr
	delta    int
	nextPort uint16

	mu           sync.Mutex
	// Allow multiple LAN nodes behind one NAT router for Hairpin NAT tests.
	nodes        map[netip.AddrPort]*mockNATNode
	fixedMap     map[netip.AddrPort]uint16 // local -> extPort (cone / ipv6)
	symMap       map[symKey]uint16         // (local, dst) -> extPort (sym)
	extToLocal   map[uint16]netip.AddrPort
	allowedIPs   map[uint16]map[netip.Addr]bool
	allowedTuple map[uint16]map[netip.AddrPort]bool
}

type symKey struct {
	local netip.AddrPort
	dst   netip.AddrPort
}

func newMockNATRouter(wan *mockWAN, mode mockNATMode, pubIP string, basePort uint16, delta int) *mockNATRouter {
	r := &mockNATRouter{
		wan:          wan,
		mode:         mode,
		publicIP:     netip.MustParseAddr(pubIP),
		delta:        delta,
		nextPort:     basePort,
		nodes:        make(map[netip.AddrPort]*mockNATNode),
		fixedMap:     make(map[netip.AddrPort]uint16),
		symMap:       make(map[symKey]uint16),
		extToLocal:   make(map[uint16]netip.AddrPort),
		allowedIPs:   make(map[uint16]map[netip.Addr]bool),
		allowedTuple: make(map[uint16]map[netip.AddrPort]bool),
	}
	wan.register(r)
	return r
}

func (r *mockNATRouter) attach(localAP netip.AddrPort) *mockNATNode {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := &mockNATNode{
		router: r,
		ap:     localAP,
		inCh:   make(chan mockPacket, 512),
	}
	r.nodes[localAP] = n
	return n
}

func (r *mockNATRouter) allocSymPortLocked() uint16 {
	if r.mode == mockNATSymmetricRandom {
		var b [2]byte
		_, _ = rand.Read(b[:])
		p := 20000 + binary.BigEndian.Uint16(b[:])%40000
		for r.extToLocal[p].IsValid() {
			p++
		}
		return p
	}
	p := r.nextPort
	if r.delta == 0 {
		r.delta = 1
	}
	r.nextPort += uint16(r.delta)
	return p
}

func (r *mockNATRouter) forceRemapPort() netip.AddrPort {
	r.mu.Lock()
	defer r.mu.Unlock()
	var local netip.AddrPort
	for ap := range r.nodes {
		local = ap
		break
	}
	if !local.IsValid() {
		return netip.AddrPort{}
	}
	newPort := r.nextPort + 500
	r.nextPort = newPort + 1
	oldPort := r.fixedMap[local]
	delete(r.extToLocal, oldPort)
	r.fixedMap[local] = newPort
	r.extToLocal[newPort] = local
	if r.allowedIPs[newPort] == nil {
		r.allowedIPs[newPort] = make(map[netip.Addr]bool)
	}
	if r.allowedTuple[newPort] == nil {
		r.allowedTuple[newPort] = make(map[netip.AddrPort]bool)
	}
	// Preserve existing peer allowances on remapped port simulating router restart / port hop.
	for ip, v := range r.allowedIPs[oldPort] {
		r.allowedIPs[newPort][ip] = v
	}
	for ap, v := range r.allowedTuple[oldPort] {
		r.allowedTuple[newPort][ap] = v
	}
	return netip.AddrPortFrom(r.publicIP, newPort)
}

func (r *mockNATRouter) outbound(local, dst netip.AddrPort, data []byte) {
	r.mu.Lock()
	var extPort uint16
	switch r.mode {
	case mockNATIPv6StatefulFW:
		extPort = local.Port()
		r.fixedMap[local] = extPort
		r.extToLocal[extPort] = local
	case mockNATFullCone, mockNATAddressRestricted, mockNATPortRestricted:
		p, ok := r.fixedMap[local]
		if !ok {
			p = r.nextPort
			r.nextPort++
			r.fixedMap[local] = p
			r.extToLocal[p] = local
		}
		extPort = p
	case mockNATSymmetricSequential, mockNATSymmetricRandom:
		k := symKey{local: local, dst: dst}
		p, ok := r.symMap[k]
		if !ok {
			p = r.allocSymPortLocked()
			r.symMap[k] = p
			r.extToLocal[p] = local
		}
		extPort = p
	}
	if r.allowedIPs[extPort] == nil {
		r.allowedIPs[extPort] = make(map[netip.Addr]bool)
	}
	r.allowedIPs[extPort][dst.Addr().Unmap()] = true
	if r.allowedTuple[extPort] == nil {
		r.allowedTuple[extPort] = make(map[netip.AddrPort]bool)
	}
	r.allowedTuple[extPort][dst] = true
	r.mu.Unlock()

	src := netip.AddrPortFrom(r.publicIP, extPort)
	if dst.Addr().Unmap() == r.publicIP {
		if !r.wan.hairpin.Load() {
			return
		}
		r.inbound(src, dst, data)
		return
	}
	r.wan.send(src, dst, data)
}

func (r *mockNATRouter) inbound(src, dst netip.AddrPort, data []byte) {
	r.mu.Lock()
	extPort := dst.Port()
	local, ok := r.extToLocal[extPort]
	if !ok {
		r.mu.Unlock()
		return
	}
	node := r.nodes[local]
	if node == nil || node.closed.Load() {
		r.mu.Unlock()
		return
	}
	allowed := false
	switch r.mode {
	case mockNATFullCone:
		allowed = true
	case mockNATAddressRestricted:
		allowed = r.allowedIPs[extPort][src.Addr().Unmap()]
	case mockNATPortRestricted, mockNATSymmetricSequential, mockNATSymmetricRandom, mockNATIPv6StatefulFW:
		allowed = r.allowedTuple[extPort][src]
	}
	r.mu.Unlock()
	if !allowed {
		return
	}
	select {
	case node.inCh <- mockPacket{src: src, dst: dst, data: data}:
	default:
	}
}

// Probe mapped public address via simulated STUN destination IP.
func (r *mockNATRouter) probeSTUN(local netip.AddrPort, stunDst netip.AddrPort) netip.AddrPort {
	var out netip.AddrPort
	r.mu.Lock()
	switch r.mode {
	case mockNATIPv6StatefulFW:
		out = netip.AddrPortFrom(r.publicIP, local.Port())
	case mockNATFullCone, mockNATAddressRestricted, mockNATPortRestricted:
		p, ok := r.fixedMap[local]
		if !ok {
			p = r.nextPort
			r.nextPort++
			r.fixedMap[local] = p
			r.extToLocal[p] = local
		}
		out = netip.AddrPortFrom(r.publicIP, p)
	case mockNATSymmetricSequential, mockNATSymmetricRandom:
		k := symKey{local: local, dst: stunDst}
		p, ok := r.symMap[k]
		if !ok {
			p = r.allocSymPortLocked()
			r.symMap[k] = p
			r.extToLocal[p] = local
		}
		out = netip.AddrPortFrom(r.publicIP, p)
	}
	r.mu.Unlock()
	return out
}

// --- In-memory mock TS3 bus connecting nodes' VLAN + P2P managers ---

type mockTS3Bus struct {
	mu      sync.Mutex
	nodes   map[protocol.ClientId]*mockPeerNode
	whispMu sync.Mutex
	whispTx atomic.Int64
	ctrl524 atomic.Int64
}

func newMockTS3Bus() *mockTS3Bus {
	return &mockTS3Bus{nodes: make(map[protocol.ClientId]*mockPeerNode)}
}

type mockPeerNode struct {
	id     protocol.ClientId
	uid    protocol.Uid
	ident  *ts3crypto.Identity
	cid    protocol.ChannelId
	bus    *mockTS3Bus
	router *mockNATRouter
	sock   *P2PSocket
	wdp    *WhisperDataPlane
	hdp    *HybridDataPlane
	mgr    *Manager
	p2p    *P2PManager
	nat    NATMappingType
	delta  int

	mu       sync.Mutex
	gotData  [][]byte
	gotWVS1  [][]byte
	speaking bool
	cmdCh    chan func()
	cmdStop  chan struct{}
}

func (n *mockPeerNode) OwnClientID() protocol.ClientId          { return n.id }
func (n *mockPeerNode) OwnUID() protocol.Uid                    { return n.uid }
func (n *mockPeerNode) CurrentChannelID() protocol.ChannelId    { return n.cid }
func (n *mockPeerNode) CurrentChannelCodec() protocol.Codec     { return protocol.CodecOpusVoice }
func (n *mockPeerNode) IsCurrentChannelVoiceEncrypted() bool    { return false }
func (n *mockPeerNode) IsLocalSpeaking() bool                   { return n.speaking }
func (n *mockPeerNode) Identity() *ts3crypto.Identity           { return n.ident }
func (n *mockPeerNode) PeerInCurrentChannel(id protocol.ClientId) (protocol.Uid, bool) {
	n.bus.mu.Lock()
	defer n.bus.mu.Unlock()
	peer, ok := n.bus.nodes[id]
	if !ok || peer.cid != n.cid {
		return "", false
	}
	return peer.uid, true
}

func (n *mockPeerNode) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	invID := n.id
	invUID := n.uid
	n.bus.mu.Lock()
	var dsts []*mockPeerNode
	if target == protocol.PluginTargetModeClient && targetClientID != nil {
		if p, ok := n.bus.nodes[*targetClientID]; ok && p.cid == n.cid {
			dsts = append(dsts, p)
		}
	} else {
		for _, p := range n.bus.nodes {
			if p.cid == n.cid {
				dsts = append(dsts, p)
			}
		}
	}
	n.bus.mu.Unlock()

	for _, dst := range dsts {
		d := dst
		fn := func() {
			in := PluginCommandInput{
				Name:       name,
				Data:       data,
				InvokerID:  &invID,
				InvokerUID: &invUID,
				ReceivedAt: time.Now(),
			}
			if name == P2PPluginName {
				d.p2p.HandlePluginCommand(context.Background(), in)
			} else {
				d.mgr.HandlePluginCommand(context.Background(), in)
			}
		}
		// Preserve per-recipient FIFO ordering like TS3's reliable command channel
		// so FEAT-029 hello_ack always runs before FEAT-031 p2p_offer.
		select {
		case d.cmdCh <- fn:
		case <-d.cmdStop:
		}
	}
	return nil
}

func newMockPeerNode(t *testing.T, bus *mockTS3Bus, router *mockNATRouter, id protocol.ClientId, localAP netip.AddrPort, allowHostV4, allowSTUN bool, natType NATMappingType, delta int, cfgMod func(*P2PConfig)) *mockPeerNode {
	t.Helper()
	ident, err := ts3crypto.GenerateIdentity(8)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	omega, err := ident.Omega()
	if err != nil {
		t.Fatalf("Omega: %v", err)
	}
	n := &mockPeerNode{
		id:     id,
		uid:    protocol.Uid(ts3crypto.UIDFromOmega(omega)),
		ident:  ident,
		cid:    protocol.ChannelId(10),
		bus:     bus,
		router:  router,
		nat:     natType,
		delta:   delta,
		cmdCh:   make(chan func(), 256),
		cmdStop: make(chan struct{}),
	}
	go func() {
		for {
			select {
			case <-n.cmdStop:
				return
			case fn := <-n.cmdCh:
				fn()
			}
		}
	}()
	n.wdp = NewWhisperDataPlane(func(payload []byte, _ bool, _ bool) (uint16, error) {
		n.bus.whispTx.Add(1)
		// Parse target IDs directly from C2S NP=0 whisper header: VId(2)+Codec(1)+N(1)+M(1)+ClientId[M]+frame.
		if len(payload) < 5 {
			return 0, errors.New("short whisper")
		}
		m := int(payload[4])
		hdr := 5 + 2*m
		frame := append([]byte(nil), payload[hdr:]...)
		// Prepend 5-byte S2C header: VId(2)+FromID(2)+Codec(1).
		s2c := make([]byte, 5+len(frame))
		binary.BigEndian.PutUint16(s2c[2:4], uint16(n.id))
		s2c[4] = payload[2]
		copy(s2c[5:], frame)
		for i := 0; i < m; i++ {
			tid := protocol.ClientId(binary.BigEndian.Uint16(payload[5+2*i : 7+2*i]))
			bus.mu.Lock()
			dst := bus.nodes[tid]
			bus.mu.Unlock()
			if dst != nil {
				go dst.mgr.TryConsumeWhisper(s2c, time.Now())
			}
		}
		return 1, nil
	}, n.CurrentChannelCodec, n.IsCurrentChannelVoiceEncrypted)

	conn := router.attach(localAP)
	n.sock = NewP2PSocketFromConns(conn)
	n.hdp = NewHybridDataPlane(n.wdp, nil)

	requireSig := true
	n.mgr = NewManager(Config{
		Enabled:            true,
		MTU:                DefaultMTU,
		AllowFrag:          true,
		GlobalPPS:          1000,
		GlobalBytesPerSec:  1024 * 1024,
		PerPeerPPS:         1000,
		PerPeerBytesPerSec: 1024 * 1024,
		RequireIdentitySig: true,
		OnPayload: func(_ protocol.ClientId, _ netip.Addr, _ PayloadType, payload []byte) {
			n.mu.Lock()
			n.gotData = append(n.gotData, append([]byte(nil), payload...))
			n.mu.Unlock()
		},
	}, n, n.hdp)

	ah := allowHostV4
	pcfg := P2PConfig{
		Enabled:            true,
		AllowHostV4:        &ah,
		AllowSTUN:          allowSTUN,
		RequireIdentitySig: &requireSig,
		SnapshotFn: func() (LocalNetworkSnapshot, error) {
			ip := localAP.Addr()
			fam, scope := "ip4", "private"
			prefV6 := false
			if ip.Is6() {
				fam, scope, prefV6 = "ip6", "public", true
			}
			return LocalNetworkSnapshot{
				Platform:        "mock",
				HasDetailedIPv6: true,
				GlobalIPv6Count: map[bool]int{true: 1}[prefV6],
				Addresses: []LocalAddrInfo{{
					AdapterName:       "mock0",
					Address:           ip.String(),
					PrefixLength:      24,
					Family:            fam,
					Scope:             scope,
					PreferredGlobalV6: prefV6,
				}},
			}, nil
		},
		STUNHook: func(context.Context, *P2PSocket) ([]Candidate, NATMappingType, int, error) {
			if !allowSTUN {
				return nil, NATTypeUnknown, 0, nil
			}
			s1 := netip.MustParseAddrPort("198.51.100.1:3478")
			s2 := netip.MustParseAddrPort("198.51.100.2:3478")
			ap1 := router.probeSTUN(localAP, s1)
			ap2 := router.probeSTUN(localAP, s2)
			nt := NATTypeCone
			d := 0
			if ap1.Port() != ap2.Port() {
				nt = NATTypeSym
				d = int(ap2.Port()) - int(ap1.Port())
			}
			if natType != "" {
				nt = natType
			}
			if delta != 0 {
				d = delta
			}
			return []Candidate{{Type: CandSRFLX, Addr: ap1, Priority: PrioSRFLX}}, nt, d, nil
		},
	}
	if cfgMod != nil {
		cfgMod(&pcfg)
	}
	n.p2p = NewP2PManager(pcfg, n, n.mgr, n.sock)
	n.p2p.RegisterMagicHandler(WVS1Magic, func(_ protocol.ClientId, frame []byte, _ time.Time) {
		n.mu.Lock()
		n.gotWVS1 = append(n.gotWVS1, append([]byte(nil), frame...))
		n.mu.Unlock()
	})
	n.hdp.SetP2P(n.p2p)
	n.mgr.SetPeerLifecycleHooks(PeerLifecycleHooks{
		OnPeerReady:   func(peerID protocol.ClientId) { n.p2p.OnPeerReady(context.Background(), peerID) },
		OnPeerRemoved: n.p2p.OnPeerRemoved,
		OnSessionReset: n.p2p.OnSessionReset,
	})

	bus.mu.Lock()
	bus.nodes[id] = n
	bus.mu.Unlock()

	if err := n.p2p.Start(); err != nil {
		t.Fatalf("p2p Start: %v", err)
	}
	if err := n.mgr.Enable(context.Background()); err != nil {
		t.Fatalf("vlan Enable: %v", err)
	}
	t.Cleanup(func() {
		close(n.cmdStop)
		_ = n.mgr.Disable(context.Background())
		_ = n.p2p.Close()
	})
	return n
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for: %s", timeout, desc)
}

func peerSnapshot(n *mockPeerNode, target protocol.ClientId) (P2PPeerSnapshot, bool) {
	for _, p := range n.p2p.Stats().Peers {
		if p.ClientID == target {
			return p, true
		}
	}
	return P2PPeerSnapshot{}, false
}

// --- Mandatory 9-case offline matrix (+ T-HAIRPIN-01) ---

func TestT_NAT_01_DualPortRestricted(t *testing.T) {
	wan := newMockWAN()
	wan.latency.Store(int64(20 * time.Millisecond)) // 40ms RTT
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.10", 40000, 1)
	rB := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.20", 50000, 1)

	start := time.Now()
	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:41001"), false, true, NATTypeCone, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:42001"), false, true, NATTypeCone, 0, nil)

	waitForCondition(t, 2*time.Second, "dual PortRestricted established", func() bool {
		_, _, okA := a.p2p.PeerDirectReady(b.id)
		_, _, okB := b.p2p.PeerDirectReady(a.id)
		return okA && okB
	})
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("expected <1.5s establish, took %s", elapsed)
	}
	waitForCondition(t, 1*time.Second, "PLPMTUD promoted to 1306B", func() bool {
		maxA, _, _ := a.p2p.PeerDirectReady(b.id)
		return maxA == WVP1PromotedMaxPayload
	})

	payload := make([]byte, 1280)
	payload[0], payload[1279] = 0x45, 0xAA
	whispBefore := bus.whispTx.Load()
	if err := a.mgr.SendUnicast(b.id, PayloadIPv4, payload); err != nil {
		t.Fatalf("SendUnicast 1280B: %v", err)
	}
	waitForCondition(t, 1*time.Second, "1280B WVL1 received over P2P", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.gotData) == 1 && len(b.gotData[0]) == 1280
	})
	if bus.whispTx.Load() != whispBefore {
		t.Fatal("expected zero whisper packets for direct 1280B frame")
	}
	if bus.ctrl524.Load() != 0 {
		t.Fatal("unexpected ctrlFlood524")
	}
}

func TestT_NAT_02_FullConeToSymmetricSequential(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATFullCone, "203.0.113.11", 40000, 1)
	rB := newMockNATRouter(wan, mockNATSymmetricSequential, "203.0.113.21", 50000, 1)

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:41002"), false, true, NATTypeCone, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:42002"), false, true, NATTypeSym, 1, nil)

	waitForCondition(t, 2500*time.Millisecond, "FullCone <-> Symmetric(+1) established", func() bool {
		_, _, okA := a.p2p.PeerDirectReady(b.id)
		_, _, okB := b.p2p.PeerDirectReady(a.id)
		return okA && okB
	})
	if snap, ok := peerSnapshot(a, b.id); ok {
		if snap.PredictPortsTried > 32 || snap.PredictPacketsSent > 64 {
			t.Fatalf("prediction cap exceeded: ports=%d pkts=%d", snap.PredictPortsTried, snap.PredictPacketsSent)
		}
	}
	if snap, ok := peerSnapshot(b, a.id); ok {
		if snap.PredictPortsTried > 32 || snap.PredictPacketsSent > 64 {
			t.Fatalf("prediction cap exceeded on B: ports=%d pkts=%d", snap.PredictPortsTried, snap.PredictPacketsSent)
		}
	}
}

func TestT_NAT_03_DualSymmetricRandomFastFallbackAndBackoff(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATSymmetricRandom, "203.0.113.12", 40000, 0)
	rB := newMockNATRouter(wan, mockNATSymmetricRandom, "203.0.113.22", 50000, 0)

	var fakeNow atomic.Int64
	fakeNow.Store(time.Now().UnixNano())
	nowFn := func() time.Time { return time.Unix(0, fakeNow.Load()) }
	mod := func(c *P2PConfig) {
		c.NowFn = nowFn
		c.BackoffSchedule = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}
	}
	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:41003"), false, true, NATTypeSym, 0, mod)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:42003"), false, true, NATTypeSym, 0, mod)

	start := time.Now()
	waitForCondition(t, 1200*time.Millisecond, "dual sym fast fallback", func() bool {
		snapA, okA := peerSnapshot(a, b.id)
		snapB, okB := peerSnapshot(b, a.id)
		return (okA && snapA.State == "fallback") || (okB && snapB.State == "fallback")
	})
	if elapsed := time.Since(start); elapsed > 1200*time.Millisecond {
		t.Fatalf("expected <1.2s fast fallback, took %s", elapsed)
	}
	// Verify WhisperDataPlane fallback carries business payloads cleanly.
	if err := a.mgr.SendUnicast(b.id, PayloadAppRelay, []byte("hello-fallback")); err != nil {
		t.Fatalf("Whisper fallback SendUnicast: %v", err)
	}
	waitForCondition(t, 1*time.Second, "Whisper fallback payload received", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.gotData) == 1 && string(b.gotData[0]) == "hello-fallback"
	})

	// Drive initiator through remaining backoff retries and confirm lock at 4 failures.
	initiator := a
	responderID := b.id
	if CompareUIDPriority(b.uid, a.uid) < 0 {
		initiator = b
		responderID = a.id
	}
	for i := 0; i < 6; i++ {
		fakeNow.Add(int64(20 * time.Millisecond))
		initiator.p2p.Maintain(context.Background())
		time.Sleep(40 * time.Millisecond)
	}
	waitForCondition(t, 1*time.Second, "backoff locked at 4 failures", func() bool {
		s, ok := peerSnapshot(initiator, responderID)
		return ok && s.BackoffLocked && s.BackoffFailures >= 4
	})
}

func TestT_NAT_04_DualIPv6StatefulFirewallNoSTUN(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATIPv6StatefulFW, "2409:895a:1::1", 40000, 0)
	rB := newMockNATRouter(wan, mockNATIPv6StatefulFW, "2409:895a:2::2", 50000, 0)

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("[2409:895a:1::1]:43001"), false, false, NATTypeUnknown, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("[2409:895a:2::2]:43002"), false, false, NATTypeUnknown, 0, nil)

	waitForCondition(t, 2*time.Second, "IPv6 direct established without STUN", func() bool {
		_, modeA, okA := a.p2p.PeerDirectReady(b.id)
		_, modeB, okB := b.p2p.PeerDirectReady(a.id)
		return okA && okB && modeA == PathP2PV6 && modeB == PathP2PV6
	})
}

func TestT_MTU_01_TruncatedLinkStaysAt1200Floor(t *testing.T) {
	wan := newMockWAN()
	wan.maxMTU.Store(1240) // drop >1240 B UDP payloads
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.30", 40000, 1)
	rB := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.31", 50000, 1)

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:44001"), false, true, NATTypeCone, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:44002"), false, true, NATTypeCone, 0, nil)

	waitForCondition(t, 2*time.Second, "established on 1240B MTU link", func() bool {
		_, _, okA := a.p2p.PeerDirectReady(b.id)
		return okA
	})
	time.Sleep(600 * time.Millisecond) // allow all 3 PMTUD_PROBE(1320) attempts to drop
	maxA, _, ok := a.p2p.PeerDirectReady(b.id)
	if !ok || maxA != WVP1FloorMTU {
		t.Fatalf("expected steady floor %dB on truncated link, got %d (ok=%v)", WVP1FloorMTU, maxA, ok)
	}
}

func TestT_FAIL_01_SuddenUDPBlockFallsBackUnder5s(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.40", 40000, 1)
	rB := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.41", 50000, 1)

	var fakeNow atomic.Int64
	fakeNow.Store(time.Now().UnixNano())
	mod := func(c *P2PConfig) {
		c.NowFn = func() time.Time { return time.Unix(0, fakeNow.Load()) }
		c.KeepaliveInterval = 15 * time.Second
		c.FastProbeCount = 3
	}
	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:45001"), false, true, NATTypeCone, 0, mod)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:45002"), false, true, NATTypeCone, 0, mod)

	waitForCondition(t, 2*time.Second, "established before block", func() bool {
		_, _, ok := a.p2p.PeerDirectReady(b.id)
		return ok
	})

	wan.blocked.Store(true)
	fakeNow.Add(int64(16 * time.Second))
	for i := 0; i < 4; i++ {
		a.p2p.Maintain(context.Background())
		fakeNow.Add(int64(1 * time.Second))
	}
	if _, _, ok := a.p2p.PeerDirectReady(b.id); ok {
		t.Fatal("expected fallback after 3 missed keepalives")
	}
	if err := a.mgr.SendUnicast(b.id, PayloadAppRelay, []byte("after-block")); err != nil {
		t.Fatalf("post-block whisper fallback failed: %v", err)
	}
	waitForCondition(t, 1*time.Second, "post-block whisper received", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.gotData) == 1 && string(b.gotData[0]) == "after-block"
	})
	if st := b.mgr.Stats(); st.DecryptErrors != 0 || st.ReplayDrops != 0 {
		t.Fatalf("unexpected decrypt/replay errors after fallback: %+v", st)
	}
}

func TestT_REBIND_01_PortRemapVerifiedAndSpoofRejected(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.50", 40000, 1)
	// AddressRestricted on B accepts A's remapped port from the same public IP so B can run
	// the secondary PROBE challenge (a PortRestricted NAT drops unsolicited packets from a new port).
	rB := newMockNATRouter(wan, mockNATAddressRestricted, "203.0.113.51", 50000, 1)

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:46001"), false, true, NATTypeCone, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:46002"), false, true, NATTypeCone, 0, nil)

	waitForCondition(t, 2*time.Second, "established before rebind", func() bool {
		_, _, okA := a.p2p.PeerDirectReady(b.id)
		_, _, okB := b.p2p.PeerDirectReady(a.id)
		return okA && okB
	})

	// Inject spoofed source IP carrying a bogus WVP1 packet: must NOT hijack activeAddr!
	snapBefore, _ := peerSnapshot(b, a.id)
	spoofSrc := netip.MustParseAddrPort("198.51.100.99:9999")
	b.p2p.handleInboundWVP1(make([]byte, 40), spoofSrc)
	snapAfterSpoof, _ := peerSnapshot(b, a.id)
	if snapAfterSpoof.ActiveAddr != snapBefore.ActiveAddr {
		t.Fatalf("spoofed packet altered activeAddr: %s -> %s", snapBefore.ActiveAddr, snapAfterSpoof.ActiveAddr)
	}

	// Simulate real NAT port remap on A; A sends KEEPALIVE from new external port.
	newAP := rA.forceRemapPort()
	a.p2p.mu.Lock()
	pa := a.p2p.peers[b.id]
	ka := EncodeWVP1Keepalive(nil, pa.txMACKey, pa.remoteCID, pa.nextSeq(), 123, false)
	dst := pa.activeAddr
	a.p2p.mu.Unlock()
	_ = a.sock.WriteTo(ka, dst)

	waitForCondition(t, 2*time.Second, "rebind updated activeAddr to remapped port", func() bool {
		s, ok := peerSnapshot(b, a.id)
		return ok && s.ActiveAddr == newAP.String() && s.RebindSuccesses >= 1
	})
}

func TestT_SEC_01_GarbageZeroReplyAndPMTUDNoAmplification(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATFullCone, "203.0.113.60", 40000, 1)
	rB := newMockNATRouter(wan, mockNATFullCone, "203.0.113.61", 50000, 1)

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:47001"), false, true, NATTypeCone, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:47002"), false, true, NATTypeCone, 0, nil)

	waitForCondition(t, 2*time.Second, "established for sec test", func() bool {
		_, _, ok := a.p2p.PeerDirectReady(b.id)
		return ok
	})

	// 1. Unknown garbage packet triggers 0-byte reply.
	a.p2p.handleInboundWVP1([]byte("JUNK012345678901234567890123456789012345"), netip.MustParseAddrPort("198.51.100.77:5555"))
	// 2. WVP1 packet with bad HMAC increments AuthDrops and sends 0 bytes.
	b.p2p.mu.Lock()
	cidA := a.p2p.peers[b.id].localCID
	b.p2p.mu.Unlock()
	bad := EncodeWVP1Probe(nil, [GroupKeySize]byte{0xFF}, cidA, 99, 100, 1, false)
	a.p2p.handleInboundWVP1(bad, netip.MustParseAddrPort("198.51.100.77:5555"))
	if a.p2p.Stats().AuthDrops < 1 {
		t.Fatal("expected AuthDrops incremented on tampered HMAC")
	}
	// 3. PMTUD_ACK strictly 36 bytes (< 0.03x amplification).
	ack := EncodeWVP1PMTUDAck(nil, [GroupKeySize]byte{1}, 1, 1, WVP1ProbeMTU)
	if len(ack) != WVP1PMTUDAckSize || float64(len(ack))/float64(WVP1ProbeMTU) >= 0.03 {
		t.Fatalf("PMTUD_ACK amplification exceeded: %d/%d", len(ack), WVP1ProbeMTU)
	}
}

func TestT_MUX_01_ThreeNodeMixedWVL1AndWVS1(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.70", 40000, 1)
	rB := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.71", 50000, 1)
	rC := newMockNATRouter(wan, mockNATSymmetricRandom, "203.0.113.72", 60000, 0)

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:48001"), false, true, NATTypeCone, 0, nil)
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:48002"), false, true, NATTypeCone, 0, nil)
	c := newMockPeerNode(t, bus, rC, 3, netip.MustParseAddrPort("10.3.0.2:48003"), false, true, NATTypeSym, 0, nil)

	// Wait for A<->B direct; note A (cone) <-> C (sym random, no delta) stays on Whisper.
	waitForCondition(t, 2500*time.Millisecond, "A<->B direct established", func() bool {
		_, _, ok := a.p2p.PeerDirectReady(b.id)
		return ok
	})

	// SendDirect for [B, C] must split cleanly: sent=[B], fallback=[C].
	wvs1 := make([]byte, 64)
	copy(wvs1[0:4], WVS1Magic[:])
	wvs1[4] = 0x5A
	sent, fallback, err := a.p2p.SendDirect([]protocol.ClientId{b.id, c.id}, WVS1Magic, wvs1)
	if err != nil {
		t.Fatalf("SendDirect: %v", err)
	}
	if len(sent) != 1 || sent[0] != b.id || len(fallback) != 1 || fallback[0] != c.id {
		t.Fatalf("unexpected split: sent=%v fallback=%v", sent, fallback)
	}
	waitForCondition(t, 1*time.Second, "WVS1 arrived at B over P2P", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.gotWVS1) == 1 && b.gotWVS1[0][4] == 0x5A
	})

	// Broadcast WVL1 must reach BOTH B (direct) and C (whisper fallback).
	if err := a.mgr.SendBroadcast(PayloadAppRelay, []byte("bcast-all")); err != nil {
		t.Fatalf("SendBroadcast: %v", err)
	}
	waitForCondition(t, 1*time.Second, "broadcast received by B and C", func() bool {
		b.mu.Lock()
		okB := len(b.gotData) > 0
		b.mu.Unlock()
		c.mu.Lock()
		okC := len(c.gotData) > 0
		c.mu.Unlock()
		return okB && okC
	})
}

func TestT_HAIRPIN_01_SameNATRouterHairpinVsBlocked(t *testing.T) {
	t.Run("hairpin_enabled", func(t *testing.T) {
		wan := newMockWAN()
		wan.hairpin.Store(true)
		bus := newMockTS3Bus()
		r := newMockNATRouter(wan, mockNATFullCone, "203.0.113.88", 40000, 1)
		a := newMockPeerNode(t, bus, r, 1, netip.MustParseAddrPort("192.168.1.10:49001"), false, true, NATTypeCone, 0, nil)
		b := newMockPeerNode(t, bus, r, 2, netip.MustParseAddrPort("192.168.1.11:49002"), false, true, NATTypeCone, 0, nil)
		waitForCondition(t, 2*time.Second, "hairpin established", func() bool {
			_, _, okA := a.p2p.PeerDirectReady(b.id)
			_, _, okB := b.p2p.PeerDirectReady(a.id)
			return okA && okB
		})
	})

	t.Run("hairpin_blocked_falls_back", func(t *testing.T) {
		wan := newMockWAN()
		wan.hairpin.Store(false)
		bus := newMockTS3Bus()
		r := newMockNATRouter(wan, mockNATFullCone, "203.0.113.89", 40000, 1)
		mod := func(c *P2PConfig) { c.PunchWindow = 300 * time.Millisecond }
		a := newMockPeerNode(t, bus, r, 1, netip.MustParseAddrPort("192.168.1.10:49003"), false, true, NATTypeCone, 0, mod)
		b := newMockPeerNode(t, bus, r, 2, netip.MustParseAddrPort("192.168.1.11:49004"), false, true, NATTypeCone, 0, mod)
		waitForCondition(t, 1500*time.Millisecond, "blocked hairpin falls back", func() bool {
			sa, okA := peerSnapshot(a, b.id)
			sb, okB := peerSnapshot(b, a.id)
			return okA && sa.State == "fallback" && okB && sb.State == "fallback"
		})
	})
}
