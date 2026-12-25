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
