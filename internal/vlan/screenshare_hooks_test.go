//go:build !android && !ios

package vlan

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"ts3client/protocol"
)

type stubHost struct {
	ownID protocol.ClientId
	uid   protocol.Uid
	cid   protocol.ChannelId
	peers map[protocol.ClientId]protocol.Uid
	onCmd func(name, data string, tm protocol.PluginTargetMode, tgt *protocol.ClientId)
}

func (h *stubHost) OwnClientID() protocol.ClientId        { return h.ownID }
func (h *stubHost) OwnUID() protocol.Uid                  { return h.uid }
func (h *stubHost) CurrentChannelID() protocol.ChannelId  { return h.cid }
func (h *stubHost) CurrentChannelCodec() protocol.Codec   { return protocol.CodecOpusVoice }
func (h *stubHost) IsCurrentChannelVoiceEncrypted() bool  { return false }
func (h *stubHost) IsLocalSpeaking() bool                 { return false }
func (h *stubHost) PeerInCurrentChannel(id protocol.ClientId) (protocol.Uid, bool) {
	u, ok := h.peers[id]
	return u, ok
}
func (h *stubHost) SendPluginCmd(_ context.Context, name, data string, tm protocol.PluginTargetMode, tgt *protocol.ClientId) error {
	if h.onCmd != nil {
		h.onCmd(name, data, tm, tgt)
	}
	return nil
}

func TestSendRawToTargetsAndGroupSubkeys(t *testing.T) {
	var mu sync.Mutex
	var lastTargets []protocol.ClientId
	var sentCount atomic.Int64

	var mgrA, mgrB *Manager
	hostA := &stubHost{
		ownID: 1, uid: "uidA=", cid: 100,
		peers: map[protocol.ClientId]protocol.Uid{2: "uidB="},
	}
	hostB := &stubHost{
		ownID: 2, uid: "uidB=", cid: 100,
		peers: map[protocol.ClientId]protocol.Uid{1: "uidA="},
	}
	hostA.onCmd = func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
		id, uid := hostA.ownID, hostA.uid
		mgrB.HandlePluginCommand(context.Background(), PluginCommandInput{Name: name, Data: data, InvokerID: &id, InvokerUID: &uid})
	}
	hostB.onCmd = func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
		id, uid := hostB.ownID, hostB.uid
		mgrA.HandlePluginCommand(context.Background(), PluginCommandInput{Name: name, Data: data, InvokerID: &id, InvokerUID: &uid})
	}

	dpA := NewWhisperDataPlane(func(payload []byte, _ bool, _ bool) (uint16, error) {
		sentCount.Add(1)
		n := int(payload[4])
		tgts := make([]protocol.ClientId, n)
		for i := 0; i < n; i++ {
			tgts[i] = protocol.ClientId(payload[5+2*i])<<8 | protocol.ClientId(payload[6+2*i])
		}
		mu.Lock()
		lastTargets = tgts
		mu.Unlock()
		return 1, nil
	}, nil, nil)
	dpB := NewWhisperDataPlane(func([]byte, bool, bool) (uint16, error) { return 1, nil }, nil, nil)

	mgrA = NewManager(Config{Enabled: true, MTU: DefaultMTU, AllowFrag: true}, hostA, dpA)
	mgrB = NewManager(Config{Enabled: true, MTU: DefaultMTU, AllowFrag: true}, hostB, dpB)

	var readyA, leftA, rekeyA, resetA atomic.Int64
	unsub := mgrA.AddGroupCryptoListener(GroupCryptoHooks{
		OnPeerReady:    func(protocol.ClientId, protocol.Uid) { readyA.Add(1) },
		OnPeerLeft:     func(protocol.ClientId) { leftA.Add(1) },
		OnRekey:        func(uint32) { rekeyA.Add(1) },
		OnSessionReset: func() { resetA.Add(1) },
	})
	defer unsub()

	if err := mgrA.Enable(context.Background()); err != nil {
		t.Fatalf("mgrA.Enable: %v", err)
	}
	if err := mgrB.Enable(context.Background()); err != nil {
		t.Fatalf("mgrB.Enable: %v", err)
	}

	// Empty or non-whitelisted target list must send ZERO packets.
	frame := make([]byte, 48)
	copy(frame[0:4], "WVS1")
	if err := mgrA.SendRawToTargets(nil, frame); err != nil {
		t.Fatalf("SendRawToTargets(nil): %v", err)
	}
	if err := mgrA.SendRawToTargets([]protocol.ClientId{99}, frame); err != nil {
		t.Fatalf("SendRawToTargets(unknown): %v", err)
	}
	if sentCount.Load() != 0 {
		t.Fatalf("expected 0 sends for empty/untrusted targets, got %d", sentCount.Load())
	}

	// Mixed list containing whitelisted peer 2 and untrusted 99 must send ONLY to peer 2.
	if err := mgrA.SendRawToTargets([]protocol.ClientId{2, 99, 2}, frame); err != nil {
		t.Fatalf("SendRawToTargets(mixed): %v", err)
	}
	mu.Lock()
	gotTargets := append([]protocol.ClientId(nil), lastTargets...)
	mu.Unlock()
	if len(gotTargets) != 1 || gotTargets[0] != 2 {
		t.Fatalf("expected deduplicated whitelisted target [2], got %v", gotTargets)
	}

	// Domain-separated HKDF subkeys derived by sender A and receiver B must match identically.
	ownSub, ok := mgrA.DeriveOwnGroupSubkey("wespeak-screen-v1|group")
	if !ok {
		t.Fatalf("DeriveOwnGroupSubkey failed")
	}
	peerSub, ok := mgrB.DerivePeerGroupSubkey(1, uint8(ownSub.Epoch&0xFF), "wespeak-screen-v1|group")
	if !ok {
		t.Fatalf("DerivePeerGroupSubkey failed")
	}
	if ownSub.Key != peerSub.Key {
		t.Fatalf("derived screen subkeys mismatch between A and B")
	}
	// Different info prefix must yield a different key.
	otherSub, ok := mgrA.DeriveOwnGroupSubkey("wespeak-other-v1|group")
	if !ok || otherSub.Key == ownSub.Key {
		t.Fatalf("expected domain-separated subkeys to differ")
	}

	if err := mgrA.RekeyAll(context.Background()); err != nil {
		t.Fatalf("RekeyAll: %v", err)
	}
	mgrA.OnPeerLeft(2)
	_ = mgrA.Disable(context.Background())

	if readyA.Load() == 0 || rekeyA.Load() != 1 || leftA.Load() != 1 || resetA.Load() != 1 {
		t.Fatalf("unexpected hook counts: ready=%d rekey=%d left=%d reset=%d", readyA.Load(), rekeyA.Load(), leftA.Load(), resetA.Load())
	}
}
