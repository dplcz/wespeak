//go:build !android && !ios

package vlan

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/protocol"
)

func buildMockSTUNSuccess(txID [12]byte, mapped netip.AddrPort) []byte {
	ip := mapped.Addr().Unmap()
	var attrVal []byte
	if ip.Is4() {
		attrVal = make([]byte, 8)
		attrVal[1] = stunFamilyIPv4
		binary.BigEndian.PutUint16(attrVal[2:4], mapped.Port()^uint16(STUNMagicCookie>>16))
		var cookie [4]byte
		binary.BigEndian.PutUint32(cookie[:], STUNMagicCookie)
		raw := ip.As4()
		for i := 0; i < 4; i++ {
			attrVal[4+i] = raw[i] ^ cookie[i]
		}
	} else {
		attrVal = make([]byte, 20)
		attrVal[1] = stunFamilyIPv6
		binary.BigEndian.PutUint16(attrVal[2:4], mapped.Port()^uint16(STUNMagicCookie>>16))
		var mask [16]byte
		binary.BigEndian.PutUint32(mask[0:4], STUNMagicCookie)
		copy(mask[4:16], txID[:])
		raw := ip.As16()
		for i := 0; i < 16; i++ {
			attrVal[4+i] = raw[i] ^ mask[i]
		}
	}
	pkt := make([]byte, STUNHeaderSize+4+len(attrVal))
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingSuccess)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(4+len(attrVal)))
	binary.BigEndian.PutUint32(pkt[4:8], STUNMagicCookie)
	copy(pkt[8:20], txID[:])
	binary.BigEndian.PutUint16(pkt[20:22], stunAttrXORMappedAddress)
	binary.BigEndian.PutUint16(pkt[22:24], uint16(len(attrVal)))
	copy(pkt[24:], attrVal)
	return pkt
}

func startLiveMockSTUNOn(t *testing.T, bindIP net.IP, replyAddr func(from netip.AddrPort) netip.AddrPort, delay time.Duration) (*net.UDPConn, *atomic.Int64) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: bindIP, Port: 0})
	if err != nil {
		t.Fatalf("listen mock stun %s: %v", bindIP, err)
	}
	var hits atomic.Int64
	go func() {
		var buf [1500]byte
		for {
			n, from, err := conn.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			if n < STUNHeaderSize || !IsSTUNPacket(buf[:n]) {
				continue
			}
			hits.Add(1)
			var txID [12]byte
			copy(txID[:], buf[8:20])
			if delay > 0 {
				time.Sleep(delay)
			}
			resp := buildMockSTUNSuccess(txID, replyAddr(from))
			_, _ = conn.WriteToUDPAddrPort(resp, from)
		}
	}()
	t.Cleanup(func() { _ = conn.Close() })
	return conn, &hits
}

func TestLiveSTUNProberConeSymCacheAndInvalidate(t *testing.T) {
	var portMode atomic.Int32
	s1, hits1 := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 1), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:40000")
	}, 0)
	s2, hits2 := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 2), func(netip.AddrPort) netip.AddrPort {
		if portMode.Load() == 0 {
			return netip.MustParseAddrPort("1.2.3.4:40000")
		}
		return netip.MustParseAddrPort("1.2.3.4:40011")
	}, 0)

	// Open real loopback IPv4 socket wrapped in P2PSocket.
	raw, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen client: %v", err)
	}
	sock := NewP2PSocketFromConns(&udpPacketConn{conn: raw, isV6: false, dualStack: false})
	defer sock.Close()

	now := time.Now()
	var nowMu sync.Mutex
	prober := newLiveSTUNProber(stunLiveOptions{
		Servers: []string{
			s1.LocalAddr().String(),
			s2.LocalAddr().String(),
		},
		PerServerTimeout: 600 * time.Millisecond,
		TotalTimeout:     1200 * time.Millisecond,
		SerialGrace:      250 * time.Millisecond,
		CacheTTL:         30 * time.Second,
		NowFn: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
	})
	sock.SetHandlers(prober.handlePacket, nil, nil, nil)
	sock.Start()

	snap := LocalNetworkSnapshot{GlobalIPv6Count: 0}
	cands, nat, delta, err := prober.Probe(context.Background(), sock, snap)
	if err != nil {
		t.Fatalf("cone probe failed: %v", err)
	}
	if nat != NATTypeCone || delta != 0 || len(cands) != 1 || cands[0].Type != CandSRFLX {
		t.Fatalf("unexpected cone result: nat=%s delta=%d cands=%v", nat, delta, cands)
	}
	if hits1.Load() != 1 || hits2.Load() != 1 {
		t.Fatalf("expected 1 hit per server, got %d/%d", hits1.Load(), hits2.Load())
	}

	// Second call within 30s must hit cache without sending new UDP packets.
	_, nat2, _, err := prober.Probe(context.Background(), sock, snap)
	if err != nil || nat2 != NATTypeCone {
		t.Fatalf("cached probe failed: nat=%s err=%v", nat2, err)
	}
	if hits1.Load() != 1 || hits2.Load() != 1 {
		t.Fatalf("cache violated: expected 1/1 hits, got %d/%d", hits1.Load(), hits2.Load())
	}

	// Flip server 2 to symmetric (+11), invalidate cache, verify NATTypeSym & delta=+11.
	portMode.Store(1)
	prober.Invalidate()
	cands, nat, delta, err = prober.Probe(context.Background(), sock, snap)
	if err != nil {
		t.Fatalf("sym probe failed: %v", err)
	}
	if nat != NATTypeSym || delta != 11 || len(cands) != 2 {
		t.Fatalf("unexpected sym result: nat=%s delta=%d cands=%v", nat, delta, cands)
	}
	if hits1.Load() != 2 || hits2.Load() != 2 {
		t.Fatalf("expected 2 hits after invalidate, got %d/%d", hits1.Load(), hits2.Load())
	}

	// Advance clock past CacheTTL and verify refresh happens.
	nowMu.Lock()
	now = now.Add(31 * time.Second)
	nowMu.Unlock()
	_, _, _, _ = prober.Probe(context.Background(), sock, snap)
	if hits1.Load() != 3 || hits2.Load() != 3 {
		t.Fatalf("expected 3 hits after TTL expiry, got %d/%d", hits1.Load(), hits2.Load())
	}
}

func TestLiveSTUNProberSlowFirstFallsBackParallel(t *testing.T) {
	sSlow, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 1), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:50000")
	}, 900*time.Millisecond)
	sFast, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 2), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:50000")
	}, 0)

	raw, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen client: %v", err)
	}
	sock := NewP2PSocketFromConns(&udpPacketConn{conn: raw, isV6: false, dualStack: false})
	defer sock.Close()

	prober := newLiveSTUNProber(stunLiveOptions{
		Servers:          []string{sSlow.LocalAddr().String(), sFast.LocalAddr().String()},
		PerServerTimeout: 700 * time.Millisecond,
		TotalTimeout:     1000 * time.Millisecond,
		SerialGrace:      150 * time.Millisecond,
	})
	sock.SetHandlers(prober.handlePacket, nil, nil, nil)
	sock.Start()

	start := time.Now()
	cands, _, _, err := prober.Probe(context.Background(), sock, LocalNetworkSnapshot{})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected fast server candidate, got err=%v", err)
	}
	if len(cands) != 1 || cands[0].Addr.String() != "1.2.3.4:50000" {
		t.Fatalf("unexpected cands: %v", cands)
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("expected parallel fallback <=1.2s, took %v", elapsed)
	}
}

func TestLiveSTUNDisabledLeavesZeroTraffic(t *testing.T) {
	bus := newMockTS3Bus()
	wan := newMockWAN()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "198.51.100.1", 40000, 0)
	nodeA := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("192.168.1.10:5000"), false, false, NATTypeCone, 0, nil)
	nodeA.p2p.mu.Lock()
	sp := nodeA.p2p.liveSTUN
	up := nodeA.p2p.liveUPnP
	nodeA.p2p.mu.Unlock()
	if sp != nil || up != nil {
		t.Fatalf("expected nil liveSTUN/liveUPnP when disabled, got %v/%v", sp, up)
	}
}

func startMockNATPMPServer(t *testing.T, extIP [4]byte) (*net.UDPConn, *atomic.Int64, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen mock nat-pmp: %v", err)
	}
	var extHits, mapHits, delHits atomic.Int64
	go func() {
		var buf [64]byte
		for {
			n, from, err := conn.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			if n == 2 && buf[0] == 0 && buf[1] == 0 {
				extHits.Add(1)
				var resp [12]byte
				resp[0] = 0
				resp[1] = 128
				copy(resp[8:12], extIP[:])
				_, _ = conn.WriteToUDPAddrPort(resp[:], from)
				continue
			}
			if n == 12 && buf[0] == 0 && buf[1] == 1 {
				intPort := binary.BigEndian.Uint16(buf[4:6])
				extPort := binary.BigEndian.Uint16(buf[6:8])
				lifetime := binary.BigEndian.Uint32(buf[8:12])
				if lifetime == 0 {
					delHits.Add(1)
				} else {
					mapHits.Add(1)
				}
				var resp [16]byte
				resp[0] = 0
				resp[1] = 129
				binary.BigEndian.PutUint16(resp[8:10], intPort)
				binary.BigEndian.PutUint16(resp[10:12], extPort)
				binary.BigEndian.PutUint32(resp[12:16], lifetime)
				_, _ = conn.WriteToUDPAddrPort(resp[:], from)
			}
		}
	}()
	t.Cleanup(func() { _ = conn.Close() })
	return conn, &extHits, &mapHits, &delHits
}

func TestLiveUPnPManagerNATPMPLifecycleAndFilters(t *testing.T) {
	// 1. CGNAT external IP must NOT create a mapping.
	cgnatSrv, _, cgnatMaps, _ := startMockNATPMPServer(t, [4]byte{100, 64, 0, 5})
	cgnatMgr := newLiveUPnPManager(upnpLiveOptions{
		SSDPAddr:         "127.0.0.1:1",
		NATPMPPort:       cgnatSrv.LocalAddr().(*net.UDPAddr).Port,
		DiscoveryTimeout: 150 * time.Millisecond,
		SnapshotFn: func() (LocalNetworkSnapshot, error) {
			return LocalNetworkSnapshot{
				DefaultGateway: "127.0.0.1",
				GatewayPrefix:  "127.0.0.0/8",
				GatewayLocalIP: "127.0.0.1",
			}, nil
		},
	})
	if cands, err := cgnatMgr.EnsureMapping(context.Background(), 43210); err == nil || len(cands) != 0 {
		t.Fatalf("expected CGNAT rejection, got cands=%v err=%v", cands, err)
	}
	if cgnatMaps.Load() != 0 {
		t.Fatalf("CGNAT gateway must not receive map request, got %d", cgnatMaps.Load())
	}

	// 2. Public IPv4 maps, caches, renews at 180s, and cleans up with lifetime=0.
	pubSrv, _, mapHits, delHits := startMockNATPMPServer(t, [4]byte{1, 2, 3, 4})
	now := time.Now()
	var nowMu sync.Mutex
	mgr := newLiveUPnPManager(upnpLiveOptions{
		SSDPAddr:         "127.0.0.1:1",
		NATPMPPort:       pubSrv.LocalAddr().(*net.UDPAddr).Port,
		DiscoveryTimeout: 150 * time.Millisecond,
		CleanupTimeout:   400 * time.Millisecond,
		LeaseSeconds:     300,
		RenewInterval:    180 * time.Second,
		NowFn: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
		SnapshotFn: func() (LocalNetworkSnapshot, error) {
			return LocalNetworkSnapshot{
				DefaultGateway: "127.0.0.1",
				GatewayPrefix:  "127.0.0.0/8",
				GatewayLocalIP: "127.0.0.1",
			}, nil
		},
	})
	cands, err := mgr.EnsureMapping(context.Background(), 43210)
	if err != nil || len(cands) != 1 || cands[0].Type != CandUPnP || cands[0].Addr.String() != "1.2.3.4:43210" {
		t.Fatalf("expected public NAT-PMP candidate, got cands=%v err=%v", cands, err)
	}
	if mapHits.Load() != 1 {
		t.Fatalf("expected 1 map hit, got %d", mapHits.Load())
	}

	// Cached before 180s.
	cands2, err := mgr.EnsureMapping(context.Background(), 43210)
	if err != nil || len(cands2) != 1 || mapHits.Load() != 1 {
		t.Fatalf("expected cached lease without remap, hits=%d err=%v", mapHits.Load(), err)
	}

	// Advance 181s -> MaybeRenew sends Add/Map renewal.
	nowMu.Lock()
	now = now.Add(181 * time.Second)
	nowMu.Unlock()
	mgr.MaybeRenew(context.Background())
	waitForCondition(t, time.Second, "nat-pmp renew", func() bool {
		return mapHits.Load() >= 2
	})

	// Cleanup sends lifetime=0 release.
	mgr.Cleanup()
	if delHits.Load() != 1 {
		t.Fatalf("expected 1 delete hit on cleanup, got %d", delHits.Load())
	}
	mgr.Close()
}

func TestLiveUPnPIGDRenewAndDelete(t *testing.T) {
	var actionsMu sync.Mutex
	var actions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		actionsMu.Lock()
		actions = append(actions, r.Header.Get("SOAPACTION"))
		actionsMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body></s:Body></s:Envelope>`))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL + "/ctl")
	if err != nil {
		t.Fatal(err)
	}
	mgr := newLiveUPnPManager(upnpLiveOptions{
		HTTPTimeout:    500 * time.Millisecond,
		CleanupTimeout: 500 * time.Millisecond,
		LeaseSeconds:   300,
		RenewInterval:  180 * time.Second,
	})
	lease := &activeUPnPLease{
		kind:     upnpLeaseIGD,
		ctrlURL:  u,
		svcType:  upnpWANIPv1,
		localIP:  netip.MustParseAddr("192.168.1.10"),
		extIP:    netip.MustParseAddr("1.2.3.4"),
		intPort:  45000,
		extPort:  45000,
		leaseSec: 300,
	}
	if err := mgr.renewLease(context.Background(), lease); err != nil {
		t.Fatalf("renewLease failed: %v", err)
	}
	mgr.storeLease(lease)
	mgr.Close()

	actionsMu.Lock()
	defer actionsMu.Unlock()
	if len(actions) != 2 || !strings.Contains(actions[0], "AddPortMapping") || !strings.Contains(actions[1], "DeletePortMapping") {
		t.Fatalf("expected AddPortMapping then DeletePortMapping, got %v", actions)
	}
}

func TestP2PTrickleCandEmittedAndProbed(t *testing.T) {
	bus := newMockTS3Bus()
	wan := newMockWAN()
	wan.latency.Store(int64(90 * time.Millisecond)) // keep punching active while slow UPnP returns
	rA := newMockNATRouter(wan, mockNATPortRestricted, "198.51.100.1", 40000, 0)
	rB := newMockNATRouter(wan, mockNATPortRestricted, "198.51.100.2", 50000, 0)

	slowUPnP := func(ip string, port uint16) func(context.Context, uint16) ([]Candidate, error) {
		return func(ctx context.Context, _ uint16) ([]Candidate, error) {
			select {
			case <-time.After(110 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []Candidate{{
				Type:     CandUPnP,
				Addr:     netip.AddrPortFrom(netip.MustParseAddr(ip), port),
				Priority: PrioUPnP,
			}}, nil
		}
	}
	nodeA := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("192.168.1.10:5000"), false, true, NATTypeCone, 0, func(cfg *P2PConfig) {
		cfg.AllowUPnP = true
		cfg.TrickleGrace = 30 * time.Millisecond
		cfg.UPnPHook = slowUPnP("198.51.100.1", 40001)
	})
	nodeB := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("192.168.2.20:6000"), false, true, NATTypeCone, 0, func(cfg *P2PConfig) {
		cfg.AllowUPnP = true
		cfg.TrickleGrace = 30 * time.Millisecond
		cfg.UPnPHook = slowUPnP("198.51.100.2", 50001)
	})

	waitForCondition(t, 2*time.Second, "trickle sent and established", func() bool {
		stA, okA := peerSnapshot(nodeA, nodeB.id)
		stB, okB := peerSnapshot(nodeB, nodeA.id)
		return okA && okB && stA.TrickleCandSent && stB.TrickleCandSent && stA.State == "established" && stB.State == "established"
	})
}

type flood524Host struct {
	Host
}

func (flood524Host) OwnClientID() protocol.ClientId          { return 1 }
func (flood524Host) OwnUID() protocol.Uid                    { return "uid-a" }
func (flood524Host) CurrentChannelID() protocol.ChannelId    { return 1 }
func (flood524Host) PeerInCurrentChannel(protocol.ClientId) (protocol.Uid, bool) {
	return "uid-b", true
}
func (flood524Host) SendPluginCmd(context.Context, string, string, protocol.PluginTargetMode, *protocol.ClientId) error {
	return &protocol.TS3Error{Code: protocol.ErrClientIsFlooding, Message: "client is flooding"}
}

func TestP2PControl524Counter(t *testing.T) {
	pm := NewP2PManager(P2PConfig{Enabled: true}, flood524Host{}, nil, nil)
	err := pm.sendP2PControl(context.Background(), 2, P2PControlMessage{
		Op:    P2POpOffer,
		V:     P2PProtocolVersion,
		PSID:  "abc",
		CID32: 123,
		TS:    time.Now().UnixMilli(),
	})
	if err == nil {
		t.Fatal("expected 524 error")
	}
	st := pm.Stats()
	if st.CtrlFlood524 != 1 || st.CtrlErrors != 1 || st.CtrlSent != 0 {
		t.Fatalf("expected flood524=1 ctrlErr=1 ctrlSent=0, got %+v", st)
	}
}

func TestOpenNATTypePredictsAgainstSymmetric(t *testing.T) {
	pm := NewP2PManager(P2PConfig{Enabled: true}, flood524Host{}, nil, nil)
	p := &p2pPeerSession{
		localNAT:    NATTypeOpen,
		remoteNAT:   NATTypeSym,
		remoteDelta: 1,
		remoteCands: []Candidate{{
			Type:     CandSRFLX,
			Addr:     netip.MustParseAddrPort("198.51.100.2:50000"),
			Priority: PrioSRFLX,
		}},
	}
	_, predict, _, fastFail := pm.buildProbePlanLocked(p)
	if fastFail || len(predict) == 0 || len(predict) > p2pHardMaxPredictPorts {
		t.Fatalf("expected bounded prediction for open<->sym, fastFail=%v len=%d", fastFail, len(predict))
	}
}

func TestSymPredictAnchorsPastObservedPorts(t *testing.T) {
	pm := NewP2PManager(P2PConfig{Enabled: true}, flood524Host{}, nil, nil)
	pPos := &p2pPeerSession{
		localNAT:    NATTypeCone,
		remoteNAT:   NATTypeSym,
		remoteDelta: 11,
		remoteCands: []Candidate{
			{Type: CandSRFLX, Addr: netip.MustParseAddrPort("198.51.100.2:10000"), Priority: PrioSRFLX},
			{Type: CandSRFLX, Addr: netip.MustParseAddrPort("198.51.100.2:10011"), Priority: PrioSRFLX},
		},
	}
	_, predPos, _, _ := pm.buildProbePlanLocked(pPos)
	if len(predPos) == 0 || predPos[0].Addr.Port() != 10022 {
		t.Fatalf("expected +11 prediction to anchor past 10011 at 10022, got %v", predPos)
	}

	pNeg := &p2pPeerSession{
		localNAT:    NATTypeCone,
		remoteNAT:   NATTypeSym,
		remoteDelta: -11,
		remoteCands: []Candidate{
			{Type: CandSRFLX, Addr: netip.MustParseAddrPort("198.51.100.2:10000"), Priority: PrioSRFLX},
			{Type: CandSRFLX, Addr: netip.MustParseAddrPort("198.51.100.2:10011"), Priority: PrioSRFLX},
		},
	}
	_, predNeg, _, _ := pm.buildProbePlanLocked(pNeg)
	if len(predNeg) == 0 || predNeg[0].Addr.Port() != 9989 {
		t.Fatalf("expected -11 prediction to anchor below 10000 at 9989, got %v", predNeg)
	}
}

func TestOnPeerReadyIgnoresCanceledCallerCtxAndSignalingTimeout(t *testing.T) {
	wan := newMockWAN()
	bus := newMockTS3Bus()
	rA := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.10", 40000, 0)
	rB := newMockNATRouter(wan, mockNATPortRestricted, "203.0.113.20", 50000, 0)

	// Start with STUN disabled so we can trigger an explicit retry with an already-canceled ctx.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	a := newMockPeerNode(t, bus, rA, 1, netip.MustParseAddrPort("10.1.0.2:41001"), false, true, NATTypeCone, 0, func(cfg *P2PConfig) {
		cfg.SignalingTimeout = 300 * time.Millisecond
	})
	b := newMockPeerNode(t, bus, rB, 2, netip.MustParseAddrPort("10.2.0.2:42001"), false, true, NATTypeCone, 0, func(cfg *P2PConfig) {
		cfg.SignalingTimeout = 300 * time.Millisecond
	})

	waitForCondition(t, 2*time.Second, "initial establish", func() bool {
		_, _, okA := a.p2p.PeerDirectReady(b.id)
		_, _, okB := b.p2p.PeerDirectReady(a.id)
		return okA && okB
	})

	// Pick initiator, force fallback, and trigger RetryP2P with an already-canceled ctx.
	initNode, peerID := a, b.id
	if !peerIsInitiator(a, b.id) {
		initNode, peerID = b, a.id
	}
	initNode.p2p.demotePeerToFallback(peerID, "forced")
	initNode.p2p.RetryP2P(canceledCtx, peerID)
	waitForCondition(t, 2*time.Second, "re-establish despite canceled caller ctx", func() bool {
		_, _, ok := initNode.p2p.PeerDirectReady(peerID)
		return ok
	})

	// Now verify stuck P2PStateSignaling times out via Maintain instead of hanging forever.
	pm := NewP2PManager(P2PConfig{Enabled: true, SignalingTimeout: 60 * time.Millisecond}, flood524Host{}, nil, nil)
	pm.enabled.Store(true)
	pm.mu.Lock()
	pm.peers[2] = &p2pPeerSession{
		clientID:   2,
		uid:        "uid-b",
		initiator:  true,
		state:      P2PStateSignaling,
		stateSince: time.Now().Add(-100 * time.Millisecond),
	}
	pm.mu.Unlock()
	pm.Maintain(context.Background())
	pm.mu.Lock()
	gotState := pm.peers[2].state
	gotReason := pm.peers[2].fallbackReason
	pm.mu.Unlock()
	if gotState != P2PStateFallback || gotReason != "signaling_timeout" {
		t.Fatalf("expected fallback/signaling_timeout, got state=%s reason=%q", gotState, gotReason)
	}
}

func peerIsInitiator(n *mockPeerNode, target protocol.ClientId) bool {
	n.p2p.mu.Lock()
	defer n.p2p.mu.Unlock()
	p, ok := n.p2p.peers[target]
	return ok && p.initiator
}

func TestPortPoolJumpDetectionSTUNAndLiveProber(t *testing.T) {
	// 1. Fake sequential: 3478-like servers report 3825, 3836 (+11), alt port jumps to 27882.
	s1, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 1), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:3825")
	}, 0)
	s2, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 2), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:3836")
	}, 0)
	sAltJump, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 3), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:27882")
	}, 0)
	sAltOK, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 3), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:3847")
	}, 0)

	// ProbeSTUNDetailed detects jump -> PortPoolJumped=true, SymmetricPattern=port_bucketed, HasDelta=false.
	resJump := ProbeSTUNDetailed(context.Background(), STUNProbeOptions{
		Servers:          []string{s1.LocalAddr().String(), s2.LocalAddr().String()},
		AltPortServers:   []string{sAltJump.LocalAddr().String()},
		Network:          "ip4",
		PerServerTimeout: 500 * time.Millisecond,
	})
	if !resJump.PortPoolJumped || resJump.SymmetricPattern != SymPatternPortBucketed || resJump.HasDelta {
		t.Fatalf("expected port_bucketed jump detection, got %+v", resJump)
	}
	rep := &NATProbeReport{STUNv4: resJump}
	evaluateNATProbeReport(rep)
	if rep.Verdict != "p2p_sym_port_bucketed_fallback" {
		t.Fatalf("expected p2p_sym_port_bucketed_fallback verdict, got %q", rep.Verdict)
	}

	// ProbeSTUNDetailed with consistent alt port (3847 = 3836 + 11) stays sequential.
	resOK := ProbeSTUNDetailed(context.Background(), STUNProbeOptions{
		Servers:          []string{s1.LocalAddr().String(), s2.LocalAddr().String()},
		AltPortServers:   []string{sAltOK.LocalAddr().String()},
		Network:          "ip4",
		PerServerTimeout: 500 * time.Millisecond,
	})
	if resOK.PortPoolJumped || !resOK.HasDelta || resOK.ConstantDelta != 11 {
		t.Fatalf("expected genuine sequential +11 without jump flag, got %+v", resOK)
	}

	// ProbeSTUNDetailed detects fake cone (3478=3825,3825 but alt=27882).
	s2Cone, _ := startLiveMockSTUNOn(t, net.IPv4(127, 0, 0, 2), func(netip.AddrPort) netip.AddrPort {
		return netip.MustParseAddrPort("1.2.3.4:3825")
	}, 0)
	resFakeCone := ProbeSTUNDetailed(context.Background(), STUNProbeOptions{
		Servers:          []string{s1.LocalAddr().String(), s2Cone.LocalAddr().String()},
		AltPortServers:   []string{sAltJump.LocalAddr().String()},
		Network:          "ip4",
		PerServerTimeout: 500 * time.Millisecond,
	})
	if !resFakeCone.PortPoolJumped || resFakeCone.NATType != NATTypeSym || resFakeCone.SymmetricPattern != SymPatternPortBucketed {
		t.Fatalf("expected fake cone to be reclassified port_bucketed sym, got %+v", resFakeCone)
	}

	// liveSTUNProber zeroes delta on jump so peers skip wasted 64-packet prediction spray.
	raw, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	sock := NewP2PSocketFromConns(&udpPacketConn{conn: raw, isV6: false, dualStack: false})
	defer sock.Close()
	prober := newLiveSTUNProber(stunLiveOptions{
		Servers:          []string{s1.LocalAddr().String(), s2.LocalAddr().String()},
		AltPortServers:   []string{sAltJump.LocalAddr().String()},
		PerServerTimeout: 500 * time.Millisecond,
		TotalTimeout:     1500 * time.Millisecond,
		SerialGrace:      250 * time.Millisecond,
	})
	sock.SetHandlers(prober.handlePacket, nil, nil, nil)
	sock.Start()
	_, nat, delta, err := prober.Probe(context.Background(), sock, LocalNetworkSnapshot{})
	if err != nil || nat != NATTypeSym || delta != 0 {
		t.Fatalf("expected liveSTUNProber to zero delta on port-pool jump, got nat=%s delta=%d err=%v", nat, delta, err)
	}
	// Genuine sequential keeps delta=+11.
	prober.Invalidate()
	prober.opts.AltPortServers = []string{sAltOK.LocalAddr().String()}
	_, nat, delta, err = prober.Probe(context.Background(), sock, LocalNetworkSnapshot{})
	if err != nil || nat != NATTypeSym || delta != 11 {
		t.Fatalf("expected liveSTUNProber to keep delta=+11 when alt matches, got nat=%s delta=%d err=%v", nat, delta, err)
	}
}
