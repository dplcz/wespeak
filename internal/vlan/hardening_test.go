//go:build !android && !ios

package vlan

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

type signedMockHost struct {
	id       protocol.ClientId
	uid      protocol.Uid
	cid      protocol.ChannelId
	identity *ts3crypto.Identity
	nodes    map[protocol.ClientId]*signedMockNode
	mu       *sync.Mutex
	dropCtrl bool
}

type signedMockNode struct {
	host *signedMockHost
	mgr  *Manager
}

func (h *signedMockHost) Identity() *ts3crypto.Identity        { return h.identity }
func (h *signedMockHost) OwnClientID() protocol.ClientId       { return h.id }
func (h *signedMockHost) OwnUID() protocol.Uid                 { return h.uid }
func (h *signedMockHost) CurrentChannelID() protocol.ChannelId { return h.cid }
func (h *signedMockHost) CurrentChannelCodec() protocol.Codec  { return protocol.CodecOpusVoice }
func (h *signedMockHost) IsCurrentChannelVoiceEncrypted() bool { return true }
func (h *signedMockHost) IsLocalSpeaking() bool                { return false }
func (h *signedMockHost) PeerInCurrentChannel(id protocol.ClientId) (protocol.Uid, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n, ok := h.nodes[id]; ok && n.host.cid == h.cid {
		return n.host.uid, true
	}
	return "", false
}
func (h *signedMockHost) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetID *protocol.ClientId) error {
	h.mu.Lock()
	if h.dropCtrl {
		h.mu.Unlock()
		return nil
	}
	var targets []*signedMockNode
	if target == protocol.PluginTargetModeClient && targetID != nil {
		if n := h.nodes[*targetID]; n != nil {
			targets = append(targets, n)
		}
	} else {
		for _, n := range h.nodes {
			if n.host.cid == h.cid {
				targets = append(targets, n)
			}
		}
	}
	h.mu.Unlock()

	invID, invUID := h.id, h.uid
	for _, dst := range targets {
		dst.mgr.HandlePluginCommand(ctx, PluginCommandInput{
			Name:       name,
			Data:       data,
			InvokerID:  &invID,
			InvokerUID: &invUID,
			ReceivedAt: dst.mgr.nowFn(),
		})
	}
	return nil
}

func newTestIdentityWithUID(t *testing.T) (*ts3crypto.Identity, protocol.Uid) {
	t.Helper()
	id, err := ts3crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	uid, err := id.UID()
	if err != nil {
		t.Fatalf("UID: %v", err)
	}
	return id, protocol.Uid(uid)
}

func TestControlPlaneSignatureRoundTripAndRejectsSpoof(t *testing.T) {
	idA, uidA := newTestIdentityWithUID(t)
	idB, uidB := newTestIdentityWithUID(t)
	idAttacker, _ := newTestIdentityWithUID(t)

	var mu sync.Mutex
	nodes := make(map[protocol.ClientId]*signedMockNode)
	makeNode := func(cid protocol.ClientId, id *ts3crypto.Identity, uid protocol.Uid) *signedMockNode {
		h := &signedMockHost{id: cid, uid: uid, cid: 1, identity: id, nodes: nodes, mu: &mu}
		dp := NewWhisperDataPlane(func([]byte, bool, bool) (uint16, error) { return 1, nil }, nil, nil)
		cfg := Config{
			MTU:                FragMTU,
			AllowFrag:          true,
			RequireIdentitySig: true,
		}
		n := &signedMockNode{host: h, mgr: NewManager(cfg, h, dp)}
		nodes[cid] = n
		return n
	}

	nA := makeNode(1, idA, uidA)
	nB := makeNode(2, idB, uidB)

	ctx := context.Background()
	if err := nA.mgr.Enable(ctx); err != nil {
		t.Fatalf("nA Enable: %v", err)
	}
	if err := nB.mgr.Enable(ctx); err != nil {
		t.Fatalf("nB Enable: %v", err)
	}

	if stA, stB := nA.mgr.Stats(), nB.mgr.Stats(); len(stA.Peers) != 1 || !stA.Peers[0].Established ||
		len(stB.Peers) != 1 || !stB.Peers[0].Established || stA.SigErrors != 0 || stB.SigErrors != 0 {
		t.Fatalf("expected signed mutual handshake, got A=%+v B=%+v", stA, stB)
	}

	// Verify encoded signed hello fits well within MaxControlJSONBytes (1024 B).
	nA.mgr.mu.Lock()
	hello := nA.mgr.makeHelloLocked()
	nA.mgr.mu.Unlock()
	raw, err := EncodeControlMessage(hello)
	if err != nil {
		t.Fatalf("EncodeControlMessage(signed hello): %v", err)
	}
	if len(raw) >= MaxControlJSONBytes {
		t.Fatalf("signed hello too large: %d >= %d", len(raw), MaxControlJSONBytes)
	}

	invA := protocol.ClientId(1)
	sendTampered := func(msg ControlMessage) {
		b, err := EncodeControlMessage(msg)
		if err != nil {
			t.Fatalf("encode tampered: %v", err)
		}
		nB.mgr.HandlePluginCommand(ctx, PluginCommandInput{
			Name:       PluginName,
			Data:       b,
			InvokerID:  &invA,
			InvokerUID: &uidA,
		})
	}

	// 1. Tamper EPK while keeping original signature.
	badEPK := hello
	badKP, _ := GenerateKeyPair()
	badPub := badKP.PublicBytes()
	badEPK.EPK = EncodeKeyB64(badPub[:])
	sendTampered(badEPK)

	// 2. Tamper Cap.Jumbo while keeping original signature.
	badCap := hello
	capCopy := *hello.Cap
	capCopy.Jumbo = !capCopy.Jumbo
	badCap.Cap = &capCopy
	sendTampered(badCap)

	// 3. Valid signature from attacker key claiming uidA.
	spoof := hello
	omega, sig, err := SignControlMessage(idAttacker, 1, uidA, spoof)
	if err != nil {
		t.Fatalf("SignControlMessage attacker: %v", err)
	}
	spoof.Omega = omega
	spoof.Sig = sig
	sendTampered(spoof)

	// 4. Missing signature when RequireIdentitySig is true.
	unsigned := hello
	unsigned.Omega = ""
	unsigned.Sig = ""
	sendTampered(unsigned)

	stB := nB.mgr.Stats()
	if stB.SigErrors != 4 || stB.DroppedInvalidCtrl != 4 {
		t.Fatalf("expected 4 signature rejections, got sigErr=%d invalid=%d", stB.SigErrors, stB.DroppedInvalidCtrl)
	}
}

func TestJumboCapabilityMismatchAndAutoRekeyAndPeerTimeout(t *testing.T) {
	idA, uidA := newTestIdentityWithUID(t)
	idB, uidB := newTestIdentityWithUID(t)

	var (
		mu         sync.Mutex
		now        = time.Unix(1700000000, 0)
		logsA      []string
		expiredIDs []protocol.ClientId
		nodes      = make(map[protocol.ClientId]*signedMockNode)
	)
	makeNode := func(cid protocol.ClientId, id *ts3crypto.Identity, uid protocol.Uid, jumbo bool) *signedMockNode {
		h := &signedMockHost{id: cid, uid: uid, cid: 1, identity: id, nodes: nodes, mu: &mu}
		dp := NewWhisperDataPlane(func([]byte, bool, bool) (uint16, error) { return 1, nil }, nil, nil)
		dp.SetJumbo(jumbo)
		cfg := Config{
			MTU:                FragMTU,
			AllowFrag:          true,
			AllowJumbo:         jumbo,
			RequireIdentitySig: true,
			RekeyInterval:      10 * time.Second,
			KeepaliveInterval:  5 * time.Second,
			PeerTimeout:        30 * time.Second,
			OnPeerExpired: func(peerID protocol.ClientId) {
				if cid == 1 {
					mu.Lock()
					expiredIDs = append(expiredIDs, peerID)
					mu.Unlock()
				}
			},
			OnLog: func(format string, args ...any) {
				if cid == 1 {
					mu.Lock()
					logsA = append(logsA, format)
					mu.Unlock()
				}
			},
		}
		mgr := NewManager(cfg, h, dp)
		mgr.nowFn = func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		n := &signedMockNode{host: h, mgr: mgr}
		nodes[cid] = n
		return n
	}

	nA := makeNode(1, idA, uidA, true)
	nB := makeNode(2, idB, uidB, false)
	ctx := context.Background()
	if err := nA.mgr.Enable(ctx); err != nil {
		t.Fatalf("nA Enable: %v", err)
	}
	if err := nB.mgr.Enable(ctx); err != nil {
		t.Fatalf("nB Enable: %v", err)
	}

	// Verify peer jumbo capability advertised and mismatch warning logged.
	stA := nA.mgr.Stats()
	stB := nB.mgr.Stats()
	if len(stA.Peers) != 1 || stA.Peers[0].Jumbo != false {
		t.Fatalf("A expected peer B jumbo=false, got %+v", stA.Peers)
	}
	if len(stB.Peers) != 1 || stB.Peers[0].Jumbo != true {
		t.Fatalf("B expected peer A jumbo=true, got %+v", stB.Peers)
	}
	mu.Lock()
	sawWarn := false
	for _, line := range logsA {
		if strings.Contains(line, "jumbo mismatch") {
			sawWarn = true
		}
	}
	mu.Unlock()
	if !sawWarn {
		t.Fatalf("expected jumbo mismatch warning in logsA, got %v", logsA)
	}

	// Maintain sends initial OpPing keepalive.
	if err := nA.mgr.Maintain(ctx); err != nil {
		t.Fatalf("Maintain keepalive: %v", err)
	}
	if nA.mgr.Stats().KeepalivesSent != 1 {
		t.Fatalf("expected KeepalivesSent=1, got %d", nA.mgr.Stats().KeepalivesSent)
	}

	// Advance past RekeyInterval (10s) -> Maintain triggers signed automatic RekeyAll (epoch 1 -> 2).
	mu.Lock()
	now = now.Add(11 * time.Second)
	mu.Unlock()
	if err := nA.mgr.Maintain(ctx); err != nil {
		t.Fatalf("Maintain auto-rekey: %v", err)
	}
	stA = nA.mgr.Stats()
	if stA.RekeyCount != 1 || stA.OwnEpoch != 2 || stA.SigErrors != 0 || nB.mgr.Stats().SigErrors != 0 {
		t.Fatalf("expected auto-rekey epoch=2 count=1 sigErr=0, got A=%+v B.sigErr=%d", stA, nB.mgr.Stats().SigErrors)
	}

	// Advance past PeerTimeout (30s) without any response from B -> Maintain evicts stale peer and calls OnPeerExpired.
	mu.Lock()
	now = now.Add(35 * time.Second)
	nB.host.dropCtrl = true
	mu.Unlock()
	if err := nA.mgr.Maintain(ctx); err != nil {
		t.Fatalf("Maintain expiry: %v", err)
	}
	stA = nA.mgr.Stats()
	if stA.ExpiredPeers != 1 || len(stA.Peers) != 0 {
		t.Fatalf("expected peer evicted, got expired=%d peers=%d", stA.ExpiredPeers, len(stA.Peers))
	}
	mu.Lock()
	gotExpired := append([]protocol.ClientId(nil), expiredIDs...)
	mu.Unlock()
	if len(gotExpired) != 1 || gotExpired[0] != 2 {
		t.Fatalf("expected OnPeerExpired([2]), got %v", gotExpired)
	}
}

func TestTouchPeerAndP2PTouchPeerAndStatsIsolation(t *testing.T) {
	idA, uidA := newTestIdentityWithUID(t)
	idB, uidB := newTestIdentityWithUID(t)

	var (
		mu    sync.Mutex
		now   = time.Unix(1700001000, 0)
		nodes = make(map[protocol.ClientId]*signedMockNode)
	)
	makeNode := func(cid protocol.ClientId, id *ts3crypto.Identity, uid protocol.Uid) *signedMockNode {
		h := &signedMockHost{id: cid, uid: uid, cid: 1, identity: id, nodes: nodes, mu: &mu}
		dp := NewWhisperDataPlane(func([]byte, bool, bool) (uint16, error) { return 1, nil }, nil, nil)
		mgr := NewManager(Config{
			MTU:               FragMTU,
			AllowFrag:         true,
			KeepaliveInterval: 0, // disable OpPing so only TouchPeer keeps peer alive
			PeerTimeout:       30 * time.Second,
		}, h, dp)
		mgr.nowFn = func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		n := &signedMockNode{host: h, mgr: mgr}
		nodes[cid] = n
		return n
	}

	nA := makeNode(1, idA, uidA)
	nB := makeNode(2, idB, uidB)
	ctx := context.Background()
	if err := nA.mgr.Enable(ctx); err != nil {
		t.Fatalf("nA Enable: %v", err)
	}
	if err := nB.mgr.Enable(ctx); err != nil {
		t.Fatalf("nB Enable: %v", err)
	}
	before := nA.mgr.Stats()

	// TouchPeer past PeerTimeout keeps peer alive without altering VLAN traffic counters.
	mu.Lock()
	now = now.Add(20 * time.Second)
	touchAt := now
	mu.Unlock()
	nA.mgr.TouchPeer(2, touchAt)
	// Older timestamp must not rewind lastSeen.
	nA.mgr.TouchPeer(2, touchAt.Add(-15*time.Second))
	// Unknown peer must be ignored.
	nA.mgr.TouchPeer(99, touchAt)

	mu.Lock()
	now = now.Add(20 * time.Second) // 40s since handshake (>30s PeerTimeout), but only 20s since touchAt
	mu.Unlock()
	if err := nA.mgr.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	after := nA.mgr.Stats()
	if after.ExpiredPeers != 0 || len(after.Peers) != 1 {
		t.Fatalf("expected peer kept alive by TouchPeer, got expired=%d peers=%d", after.ExpiredPeers, len(after.Peers))
	}
	if !after.Peers[0].LastSeen.Equal(touchAt) {
		t.Fatalf("expected lastSeen=%v (not rewound), got %v", touchAt, after.Peers[0].LastSeen)
	}
	if after.TXBytes != before.TXBytes || after.RXBytes != before.RXBytes ||
		after.TXPackets != before.TXPackets || after.RXPackets != before.RXPackets {
		t.Fatalf("TouchPeer must not pollute VLAN stats: before=%+v after=%+v", before, after)
	}

	// P2PManager.TouchPeer updates established peer only and resets fastProbes.
	pm := NewP2PManager(P2PConfig{NowFn: func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}}, nA.host, nA.mgr, nil)
	pm.enabled.Store(true)
	oldRecv := touchAt.Add(-10 * time.Second)
	pm.mu.Lock()
	pm.peers[2] = &p2pPeerSession{clientID: 2, state: P2PStateEstablished, lastRecv: oldRecv, fastProbes: 3}
	pm.peers[3] = &p2pPeerSession{clientID: 3, state: P2PStatePunching, lastRecv: oldRecv, fastProbes: 2}
	pm.mu.Unlock()

	newRecv := touchAt.Add(5 * time.Second)
	pm.TouchPeer(2, newRecv)
	pm.TouchPeer(2, oldRecv) // must not rewind
	pm.TouchPeer(3, newRecv) // non-established must not update
	pm.mu.Lock()
	p2, p3 := pm.peers[2], pm.peers[3]
	pm.mu.Unlock()
	if !p2.lastRecv.Equal(newRecv) || p2.fastProbes != 0 {
		t.Fatalf("expected established peer 2 refreshed & fastProbes=0, got lastRecv=%v fastProbes=%d", p2.lastRecv, p2.fastProbes)
	}
	if !p3.lastRecv.Equal(oldRecv) || p3.fastProbes != 2 {
		t.Fatalf("expected punching peer 3 untouched, got lastRecv=%v fastProbes=%d", p3.lastRecv, p3.fastProbes)
	}
}

type failingCtrlHost struct {
	*signedMockHost
	mu       sync.Mutex
	failNext int
	sentOps  []struct {
		op     string
		target protocol.PluginTargetMode
		tgtID  protocol.ClientId
	}
}

func (h *failingCtrlHost) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetID *protocol.ClientId) error {
	var op string
	if msg, err := DecodeControlMessage(data); err == nil {
		op = msg.Op
	}
	var tid protocol.ClientId
	if targetID != nil {
		tid = *targetID
	}
	h.mu.Lock()
	h.sentOps = append(h.sentOps, struct {
		op     string
		target protocol.PluginTargetMode
		tgtID  protocol.ClientId
	}{op: op, target: target, tgtID: tid})
	if op == OpPing && h.failNext > 0 {
		h.failNext--
		h.mu.Unlock()
		return context.DeadlineExceeded
	}
	h.mu.Unlock()
	return h.signedMockHost.SendPluginCmd(ctx, name, data, target, targetID)
}

func (h *failingCtrlHost) countOp(op string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, s := range h.sentOps {
		if s.op == op {
			n++
		}
	}
	return n
}

func TestMaintainFailedPingRetriesEarlyAndRehandshakeOnOpPing(t *testing.T) {
	idA, uidA := newTestIdentityWithUID(t)
	idB, uidB := newTestIdentityWithUID(t)

	var (
		mu    sync.Mutex
		now   = time.Unix(1700002000, 0)
		nodes = make(map[protocol.ClientId]*signedMockNode)
	)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	baseA := &signedMockHost{id: 1, uid: uidA, cid: 1, identity: idA, nodes: nodes, mu: &mu}
	hostA := &failingCtrlHost{signedMockHost: baseA}
	dpA := NewWhisperDataPlane(func([]byte, bool, bool) (uint16, error) { return 1, nil }, nil, nil)
	mgrA := NewManager(Config{
		MTU:               FragMTU,
		AllowFrag:         true,
		KeepaliveInterval: 20 * time.Second,
		PeerTimeout:       75 * time.Second,
	}, hostA, dpA)
	mgrA.nowFn = nowFn
	nodes[1] = &signedMockNode{host: baseA, mgr: mgrA}

	baseB := &signedMockHost{id: 2, uid: uidB, cid: 1, identity: idB, nodes: nodes, mu: &mu}
	dpB := NewWhisperDataPlane(func([]byte, bool, bool) (uint16, error) { return 1, nil }, nil, nil)
	mgrB := NewManager(Config{
		MTU:               FragMTU,
		AllowFrag:         true,
		KeepaliveInterval: 20 * time.Second,
		PeerTimeout:       75 * time.Second,
	}, baseB, dpB)
	mgrB.nowFn = nowFn
	nodes[2] = &signedMockNode{host: baseB, mgr: mgrB}

	ctx := context.Background()
	if err := mgrA.Enable(ctx); err != nil {
		t.Fatalf("mgrA Enable: %v", err)
	}
	if err := mgrB.Enable(ctx); err != nil {
		t.Fatalf("mgrB Enable: %v", err)
	}

	// 1. Failed OpPing retries after 5s backoff (much earlier than 20s KeepaliveInterval).
	hostA.mu.Lock()
	hostA.failNext = 1
	hostA.mu.Unlock()
	if err := mgrA.Maintain(ctx); err == nil {
		t.Fatal("expected first Maintain OpPing to return error")
	}
	if mgrA.Stats().KeepalivesSent != 0 {
		t.Fatalf("expected KeepalivesSent=0 after failure, got %d", mgrA.Stats().KeepalivesSent)
	}
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	if err := mgrA.Maintain(ctx); err != nil {
		t.Fatalf("unexpected error during backoff window: %v", err)
	}
	if hostA.countOp(OpPing) != 1 {
		t.Fatalf("expected no retry before 5s backoff, got %d pings", hostA.countOp(OpPing))
	}
	mu.Lock()
	now = now.Add(4 * time.Second) // total 6s since failed ping (< 20s KeepaliveInterval)
	mu.Unlock()
	if err := mgrA.Maintain(ctx); err != nil {
		t.Fatalf("expected retry ping to succeed at 6s, got %v", err)
	}
	if hostA.countOp(OpPing) != 2 || mgrA.Stats().KeepalivesSent != 1 {
		t.Fatalf("expected 2nd ping attempt & KeepalivesSent=1, got attempts=%d sent=%d", hostA.countOp(OpPing), mgrA.Stats().KeepalivesSent)
	}

	// 2. Simulate one-sided eviction on A while B still thinks A is established.
	// OpPing from B triggers rate-limited unicast OpHello from A and restores mutual establishment.
	mu.Lock()
	now = now.Add(80 * time.Second)
	baseB.dropCtrl = true
	mu.Unlock()
	_ = mgrA.Maintain(ctx)
	if _, est := mgrA.IsPeerEstablished(2); est {
		t.Fatal("expected A to have evicted peer 2")
	}

	// First OpPing while B drops A's reply verifies unicast OpHello + cooldown gating.
	hellosBefore := hostA.countOp(OpHello)
	pingRaw, err := EncodeControlMessage(ControlMessage{Op: OpPing, SID: "s-b", Seq: 9, TS: now.UnixMilli()})
	if err != nil {
		t.Fatalf("encode ping: %v", err)
	}
	invB := protocol.ClientId(2)
	mgrA.HandlePluginCommand(ctx, PluginCommandInput{Name: PluginName, Data: pingRaw, InvokerID: &invB, InvokerUID: &uidB, ReceivedAt: now})
	mgrA.HandlePluginCommand(ctx, PluginCommandInput{Name: PluginName, Data: pingRaw, InvokerID: &invB, InvokerUID: &uidB, ReceivedAt: now.Add(1 * time.Second)})
	// Non-channel peer must be ignored by MaybeRehandshakePeer.
	mgrA.MaybeRehandshakePeer(ctx, 99)
	if got := hostA.countOp(OpHello) - hellosBefore; got != 1 {
		t.Fatalf("expected exactly 1 rate-limited unicast OpHello, got %d", got)
	}
	hostA.mu.Lock()
	last := hostA.sentOps[len(hostA.sentOps)-1]
	hostA.mu.Unlock()
	if last.op != OpHello || last.target != protocol.PluginTargetModeClient || last.tgtID != 2 {
		t.Fatalf("expected unicast OpHello to peer 2, got %+v", last)
	}

	// After cooldown expires and delivery resumes, OpPing heals both sides cleanly.
	mu.Lock()
	now = now.Add(rehelloCooldown + time.Second)
	baseB.dropCtrl = false
	mu.Unlock()
	mgrA.HandlePluginCommand(ctx, PluginCommandInput{Name: PluginName, Data: pingRaw, InvokerID: &invB, InvokerUID: &uidB, ReceivedAt: now})
	if _, est := mgrA.IsPeerEstablished(2); !est {
		t.Fatal("expected A to re-establish peer 2 via OpHello self-healing")
	}
	if _, est := mgrB.IsPeerEstablished(1); !est {
		t.Fatal("expected B to remain mutually established with peer 1")
	}
}
