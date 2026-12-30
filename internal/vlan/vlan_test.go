//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

func TestControlMessageEncodingAndVIPDerivation(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	pub := kp.PublicBytes()
	raw, err := EncodeControlMessage(ControlMessage{
		Op:    OpHello,
		SID:   "abcd1234",
		EPK:   EncodeKeyB64(pub[:]),
		VIP:   DeriveInitialVIP(16, "uid-alice").String(),
		Cap:   &Capabilities{MTU: DefaultMTU, Frag: true},
		Codec: 4,
		Epoch: 1,
	})
	if err != nil {
		t.Fatalf("EncodeControlMessage: %v", err)
	}
	if strings.Contains(raw, `\/`) {
		t.Fatalf("base64.RawURLEncoding should not produce escaped slashes: %s", raw)
	}
	dec, err := DecodeControlMessage(raw)
	if err != nil || dec.Op != OpHello || dec.EPK != EncodeKeyB64(pub[:]) {
		t.Fatalf("DecodeControlMessage failed: msg=%+v err=%v", dec, err)
	}

	// Oversized control payload rejected.
	if _, err := EncodeControlMessage(ControlMessage{Op: OpHello, EPK: strings.Repeat("A", MaxControlJSONBytes)}); !errors.Is(err, ErrControlTooLarge) {
		t.Fatalf("expected ErrControlTooLarge, got %v", err)
	}
	if _, err := DecodeControlMessage(strings.Repeat("x", MaxControlJSONBytes+1)); !errors.Is(err, ErrControlTooLarge) {
		t.Fatalf("expected ErrControlTooLarge on decode, got %v", err)
	}

	// VIP wraps cleanly avoiding .0, .254, .255.
	vip := netip.MustParseAddr("10.244.16.253")
	if got := NextVIP(vip); got.String() != "10.244.16.1" {
		t.Fatalf("NextVIP wrap: got %s want 10.244.16.1", got)
	}
}

func TestReplayWindowCheckDoesNotMutateAndHandlesWindowEdges(t *testing.T) {
	var rw ReplayWindow
	if rw.Check(0) || rw.Commit(0) {
		t.Fatal("seq=0 must always be rejected")
	}
	// Check must not mutate window state before Commit.
	if !rw.Check(10) || !rw.Check(10) {
		t.Fatal("Check must be idempotent without Commit")
	}
	if !rw.Commit(10) {
		t.Fatal("Commit(10) failed")
	}
	if rw.Check(10) || rw.Commit(10) {
		t.Fatal("duplicate seq=10 must be rejected")
	}
	// Out-of-order within window [max-255, max].
	if !rw.Check(5) || !rw.Commit(5) || rw.Check(5) {
		t.Fatal("out-of-order seq=5 should commit once")
	}
	// Advance to 300: 10 and 5 fall outside 256-bit window.
	if !rw.Commit(300) {
		t.Fatal("Commit(300) failed")
	}
	if rw.Check(44) {
		t.Fatal("seq=44 (diff=256) must be rejected")
	}
	if !rw.Check(45) || !rw.Commit(45) {
		t.Fatal("seq=45 (diff=255) must be accepted")
	}
}

func TestFragmentationAndReassemblerBounds(t *testing.T) {
	payload := bytes.Repeat([]byte{0x42, 0x00, 0xFF, 0x7A}, 320) // 1280 B
	frags, err := FragmentPayload(42, payload, 446)
	if err != nil {
		t.Fatalf("FragmentPayload: %v", err)
	}
	if len(frags) != 3 {
		t.Fatalf("expected 3 fragments for 1280B @ 446B chunk, got %d", len(frags))
	}

	now := time.Now()
	r := NewReassembler(250*time.Millisecond, 16)

	// Insert out of order + duplicate fragment 2.
	if _, _, done := r.Add(PayloadIPv4, frags[2], now); done {
		t.Fatal("should not complete after 1 fragment")
	}
	if _, _, done := r.Add(PayloadIPv4, frags[2], now); done {
		t.Fatal("duplicate fragment should not complete")
	}
	if _, _, done := r.Add(PayloadIPv4, frags[0], now); done {
		t.Fatal("should not complete after 2 fragments")
	}
	got, pt, done := r.Add(PayloadIPv4, frags[1], now.Add(50*time.Millisecond))
	if !done || pt != PayloadIPv4 || !bytes.Equal(got, payload) {
		t.Fatalf("reassembly mismatch: done=%v pt=%v len=%d", done, pt, len(got))
	}

	// Timeout eviction after 250ms.
	r.Add(PayloadIPv4, frags[0], now)
	if removed := r.GC(now.Add(260 * time.Millisecond)); removed != 1 {
		t.Fatalf("expected 1 timed-out entry evicted, got %d", removed)
	}

	// Bounded maxInFlight = 16.
	for id := uint16(1); id <= 20; id++ {
		f, _ := FragmentPayload(id, bytes.Repeat([]byte{1}, 600), 446)
		r.Add(PayloadAppRelay, f[0], now.Add(300*time.Millisecond))
	}
	pending, _, _ := r.Snapshot()
	if pending != 16 {
		t.Fatalf("expected pending capped at 16, got %d", pending)
	}
}

func TestWhisperDataPlaneClampsIllegalCodecAndRejectsEOS(t *testing.T) {
	var gotCodec protocol.Codec
	var gotNP bool
	var gotLen int
	dp := NewWhisperDataPlane(
		func(payload []byte, newProtocol bool, _ bool) (uint16, error) {
			gotCodec = protocol.Codec(payload[2])
			gotNP = newProtocol
			gotLen = len(payload)
			return 1, nil
		},
		func() protocol.Codec { return protocol.Codec(255) }, // illegal per Phase 0
		func() bool { return true },
	)

	if dp.MaxPayload([]protocol.ClientId{2}) != 480 {
		t.Fatalf("M=1 max=%d want 480", dp.MaxPayload([]protocol.ClientId{2}))
	}
	if dp.MaxPayload([]protocol.ClientId{2, 3, 4}) != 476 {
		t.Fatalf("M=3 max=%d want 476", dp.MaxPayload([]protocol.ClientId{2, 3, 4}))
	}
	if err := dp.Send([]protocol.ClientId{2}, []byte("short")); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("expected ErrInvalidFrame for short frame, got %v", err)
	}
	frame := make([]byte, MinFrameSize)
	copy(frame[:4], FrameMagic)
	if err := dp.Send([]protocol.ClientId{2}, frame); err != nil {
		t.Fatalf("Send valid min frame: %v", err)
	}
	if gotCodec != protocol.CodecOpusVoice || gotNP || gotLen != 7+MinFrameSize {
		t.Fatalf("unexpected whisper output: codec=%d np=%v len=%d", gotCodec, gotNP, gotLen)
	}
}

type mockVLANBus struct {
	mu      sync.Mutex
	nodes   map[protocol.ClientId]*mockVLANNode
	now     time.Time
	flood   map[protocol.ClientId]int
	dropTX  bool
	capture [][]byte // captured WVL1 frames
}

type mockVLANNode struct {
	bus      *mockVLANBus
	id       protocol.ClientId
	uid      protocol.Uid
	chanID   protocol.ChannelId
	speaking bool
	mgr      *Manager
	mu       sync.Mutex
	rx       []mockPayload
	pongs    []time.Duration
}

type mockPayload struct {
	from  protocol.ClientId
	vip   netip.Addr
	pType PayloadType
	data  []byte
}

func newMockVLANBus() *mockVLANBus {
	return &mockVLANBus{
		nodes: make(map[protocol.ClientId]*mockVLANNode),
		now:   time.Now(),
		flood: make(map[protocol.ClientId]int),
	}
}

func (b *mockVLANBus) addNode(id protocol.ClientId, uid protocol.Uid, cid protocol.ChannelId, cfg Config) *mockVLANNode {
	n := &mockVLANNode{bus: b, id: id, uid: uid, chanID: cid}
	origPayload := cfg.OnPayload
	origPong := cfg.OnDataPong
	cfg.OnPayload = func(from protocol.ClientId, fromVIP netip.Addr, pType PayloadType, payload []byte) {
		n.mu.Lock()
		n.rx = append(n.rx, mockPayload{from: from, vip: fromVIP, pType: pType, data: append([]byte(nil), payload...)})
		n.mu.Unlock()
		if origPayload != nil {
			origPayload(from, fromVIP, pType, payload)
		}
	}
	cfg.OnDataPong = func(from protocol.ClientId, seq uint32, rtt time.Duration) {
		n.mu.Lock()
		n.pongs = append(n.pongs, rtt)
		n.mu.Unlock()
		if origPong != nil {
			origPong(from, seq, rtt)
		}
	}

	dp := &mockVLANDataPlane{node: n}
	n.mgr = NewManager(cfg, n, dp)
	n.mgr.nowFn = func() time.Time {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.now
	}
	b.mu.Lock()
	b.nodes[id] = n
	b.mu.Unlock()
	return n
}

func (b *mockVLANBus) advance(d time.Duration) {
	b.mu.Lock()
	b.now = b.now.Add(d)
	b.mu.Unlock()
}

func (n *mockVLANNode) OwnClientID() protocol.ClientId       { return n.id }
func (n *mockVLANNode) OwnUID() protocol.Uid                 { return n.uid }
func (n *mockVLANNode) CurrentChannelID() protocol.ChannelId { return n.chanID }
func (n *mockVLANNode) CurrentChannelCodec() protocol.Codec  { return protocol.CodecOpusVoice }
func (n *mockVLANNode) IsCurrentChannelVoiceEncrypted() bool { return true }
func (n *mockVLANNode) IsLocalSpeaking() bool                { return n.speaking }
func (n *mockVLANNode) PeerInCurrentChannel(clientID protocol.ClientId) (protocol.Uid, bool) {
	n.bus.mu.Lock()
	defer n.bus.mu.Unlock()
	p, ok := n.bus.nodes[clientID]
	if !ok || p.chanID != n.chanID {
		return "", false
	}
	return p.uid, true
}

func (n *mockVLANNode) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	n.bus.mu.Lock()
	if rem := n.bus.flood[n.id]; rem > 0 {
		n.bus.flood[n.id] = rem - 1
		n.bus.mu.Unlock()
		return &protocol.TS3Error{Code: protocol.ErrClientIsFlooding, ExtraMessage: "retry in 5 ms"}
	}
	var targets []*mockVLANNode
	if target == protocol.PluginTargetModeClient && targetClientID != nil {
		if dst := n.bus.nodes[*targetClientID]; dst != nil {
			targets = append(targets, dst)
		}
	} else {
		// Include sender itself to match Phase 0 verified CurrentChannel(0) self-echo!
		for _, dst := range n.bus.nodes {
			if dst.chanID == n.chanID {
				targets = append(targets, dst)
			}
		}
	}
	now := n.bus.now
	n.bus.mu.Unlock()

	invID := n.id
	invUID := n.uid
	for _, dst := range targets {
		dst.mgr.HandlePluginCommand(ctx, PluginCommandInput{
			Name:       name,
			Data:       data,
			InvokerID:  &invID,
			InvokerUID: &invUID,
			ReceivedAt: now,
		})
	}
	return nil
}

type mockVLANDataPlane struct {
	node *mockVLANNode
}

func (d *mockVLANDataPlane) MaxPayload(targets []protocol.ClientId) int {
	if len(targets) == 0 || len(targets) > HardMaxNodes-1 {
		return 0
	}
	return 487 - (5 + 2*len(targets))
}

func (d *mockVLANDataPlane) Send(targets []protocol.ClientId, frame []byte) error {
	d.node.bus.mu.Lock()
	cp := append([]byte(nil), frame...)
	d.node.bus.capture = append(d.node.bus.capture, cp)
	if d.node.bus.dropTX {
		d.node.bus.mu.Unlock()
		return nil
	}
	var dsts []*mockVLANNode
	for _, tid := range targets {
		if dst := d.node.bus.nodes[tid]; dst != nil {
			dsts = append(dsts, dst)
		}
	}
	now := d.node.bus.now
	d.node.bus.mu.Unlock()

	s2c, err := vproto.S2CVoicePacket{
		VoiceID:  1,
		ClientID: d.node.id,
		Codec:    protocol.CodecOpusVoice,
		Data:     cp,
		Whisper:  true,
	}.Encode()
	if err != nil {
		return err
	}
	for _, dst := range dsts {
		dst.mgr.TryConsumeWhisper(s2c, now)
	}
	return nil
}

func (d *mockVLANDataPlane) Close() error { return nil }

func TestManagerFourNodeMeshSecurityRekeyAndLifecycle(t *testing.T) {
	ctx := context.Background()
	bus := newMockVLANBus()
	cfg := Config{
		MaxNodes:          4,
		MTU:               FragMTU,
		AllowFrag:         true,
		GlobalPPS:         500,
		GlobalBytesPerSec: 512 * 1024,
		YieldToVoice:      true,
		EpochGrace:        10 * time.Second,
		ReassemblyTimeout: 250 * time.Millisecond,
	}

	n1 := bus.addNode(1, "uid-1", 16, cfg)
	n2 := bus.addNode(2, "uid-2", 16, cfg)
	n3 := bus.addNode(3, "uid-3", 16, cfg)
	n4 := bus.addNode(4, "uid-4", 16, cfg)
	n5 := bus.addNode(5, "uid-5", 16, cfg) // 5th node must be rejected by MaxNodes=4

	// Inject 524 flood response once on n1 to verify backoff retry succeeds.
	bus.flood[1] = 1
	for _, n := range []*mockVLANNode{n1, n2, n3, n4} {
		if err := n.mgr.Enable(ctx); err != nil {
			t.Fatalf("node %d Enable: %v", n.id, err)
		}
	}
	if n1.mgr.Stats().CtrlFlood524 != 1 {
		t.Fatalf("expected CtrlFlood524=1, got %d", n1.mgr.Stats().CtrlFlood524)
	}
	// Self-loop must have been filtered on CurrentChannel(0) echo.
	if n1.mgr.Stats().DroppedSelfLoop == 0 {
		t.Fatal("expected DroppedSelfLoop > 0 due to CurrentChannel(0) self-echo")
	}

	// 5th node rejected by MaxNodes=4.
	if err := n5.mgr.Enable(ctx); err != nil {
		t.Fatalf("n5 Enable: %v", err)
	}
	if n1.mgr.Stats().DroppedNodeLimit == 0 {
		t.Fatal("expected n1 to reject 5th node via MaxNodes=4")
	}

	// Broadcast 1280B fragmented payload from n1 -> n2, n3, n4 (3 fragments at M=3).
	msg1280 := bytes.Repeat([]byte{0xDE, 0xAD, 0x00, 0xBE}, 320)
	if err := n1.mgr.SendBroadcast(PayloadIPv4, msg1280); err != nil {
		t.Fatalf("SendBroadcast(1280B): %v", err)
	}
	for _, dst := range []*mockVLANNode{n2, n3, n4} {
		dst.mu.Lock()
		ok := len(dst.rx) == 1 && bytes.Equal(dst.rx[0].data, msg1280)
		dst.mu.Unlock()
		if !ok {
			t.Fatalf("node %d did not receive intact 1280B broadcast", dst.id)
		}
	}

	// Capture an authentic unicast frame from n1 -> n2 for replay & spoofed-seq tests.
	bus.mu.Lock()
	bus.capture = nil
	bus.mu.Unlock()
	if err := n1.mgr.SendUnicast(2, PayloadAppRelay, []byte("secret-uni")); err != nil {
		t.Fatalf("SendUnicast: %v", err)
	}
	bus.mu.Lock()
	origFrame := append([]byte(nil), bus.capture[0]...)
	bus.mu.Unlock()

	origS2C, _ := vproto.S2CVoicePacket{VoiceID: 9, ClientID: 1, Codec: protocol.CodecOpusVoice, Data: origFrame, Whisper: true}.Encode()
	// Replaying the valid frame must be dropped by ReplayWindow.
	beforeReplay := n2.mgr.Stats().ReplayDrops
	if !n2.mgr.TryConsumeWhisper(origS2C, bus.now) {
		t.Fatal("expected WVL1 from whitelisted peer consumed")
	}
	if n2.mgr.Stats().ReplayDrops != beforeReplay+1 {
		t.Fatal("expected ReplayDrops incremented on duplicate frame")
	}

	// Spoofed bad-MAC frame with high seq=999 must NOT poison ReplayWindow.
	spoof := append([]byte(nil), origFrame...)
	binary.BigEndian.PutUint32(spoof[6:10], 999)
	spoof[len(spoof)-1] ^= 0x55
	spoofS2C, _ := vproto.S2CVoicePacket{VoiceID: 10, ClientID: 1, Codec: protocol.CodecOpusVoice, Data: spoof, Whisper: true}.Encode()
	beforeDecErr := n2.mgr.Stats().DecryptErrors
	n2.mgr.TryConsumeWhisper(spoofS2C, bus.now)
	if n2.mgr.Stats().DecryptErrors != beforeDecErr+1 {
		t.Fatal("expected DecryptErrors incremented on spoofed frame")
	}
	if err := n1.mgr.SendUnicast(2, PayloadAppRelay, []byte("after-spoof")); err != nil {
		t.Fatalf("SendUnicast after spoof: %v", err)
	}

	// Non-WVL1 Opus voice and non-whitelisted sender must return false untouched.
	opusS2C, _ := vproto.S2CVoicePacket{VoiceID: 11, ClientID: 1, Codec: protocol.CodecOpusVoice, Data: []byte("opus-audio-frame-bytes-0123456789"), Whisper: true}.Encode()
	if n2.mgr.TryConsumeWhisper(opusS2C, bus.now) {
		t.Fatal("real Opus voice must NOT be consumed")
	}
	unknownS2C, _ := vproto.S2CVoicePacket{VoiceID: 12, ClientID: 99, Codec: protocol.CodecOpusVoice, Data: origFrame, Whisper: true}.Encode()
	if n2.mgr.TryConsumeWhisper(unknownS2C, bus.now) {
		t.Fatal("non-whitelisted sender must NOT be consumed")
	}

	// Nil invoker & spoofed cross-channel UID checks.
	n1.mgr.HandlePluginCommand(ctx, PluginCommandInput{Name: PluginName, Data: `{"op":"leave"}`})
	invID := protocol.ClientId(2)
	wrongUID := protocol.Uid("spoofed-uid")
	n1.mgr.HandlePluginCommand(ctx, PluginCommandInput{Name: PluginName, Data: `{"op":"leave"}`, InvokerID: &invID, InvokerUID: &wrongUID})
	st1 := n1.mgr.Stats()
	if st1.DroppedInvalidCtrl == 0 || st1.DroppedCrossChannel == 0 {
		t.Fatalf("expected invalid/cross-channel drops, got %+v", st1)
	}

	// VoiceYield blocks PayloadAppRelay when speaking, allows DataPong.
	n1.speaking = true
	if err := n1.mgr.SendUnicast(2, PayloadAppRelay, []byte("yield-me")); !errors.Is(err, ErrVoiceYield) {
		t.Fatalf("expected ErrVoiceYield, got %v", err)
	}
	n1.speaking = false

	// DataPing -> DataPong round-trip.
	if _, err := n1.mgr.SendDataPing(2, 32); err != nil {
		t.Fatalf("SendDataPing: %v", err)
	}
	n1.mu.Lock()
	gotPong := len(n1.pongs)
	n1.mu.Unlock()
	if gotPong != 1 {
		t.Fatalf("expected 1 DataPong, got %d", gotPong)
	}

	// RekeyAll: prepare an in-flight epoch-1 frame before rotating to epoch 2, verify grace window accepts it!
	bus.mu.Lock()
	bus.dropTX = true
	bus.capture = nil
	bus.mu.Unlock()
	if err := n1.mgr.SendUnicast(2, PayloadAppRelay, []byte("inflight-e1")); err != nil {
		t.Fatalf("SendUnicast inflight e1: %v", err)
	}
	bus.mu.Lock()
	inFlightE1 := append([]byte(nil), bus.capture[0]...)
	bus.dropTX = false
	bus.mu.Unlock()

	if err := n1.mgr.RekeyAll(ctx); err != nil {
		t.Fatalf("RekeyAll: %v", err)
	}
	// Inside 10s grace window, epoch-1 frame decrypts cleanly.
	bus.advance(3 * time.Second)
	e1S2C, _ := vproto.S2CVoicePacket{VoiceID: 20, ClientID: 1, Codec: protocol.CodecOpusVoice, Data: inFlightE1, Whisper: true}.Encode()
	n2.mu.Lock()
	rxBefore := len(n2.rx)
	n2.mu.Unlock()
	n2.mgr.TryConsumeWhisper(e1S2C, bus.now)
	n2.mu.Lock()
	rxAfter := len(n2.rx)
	n2.mu.Unlock()
	if rxAfter != rxBefore+1 {
		t.Fatal("expected epoch-1 packet accepted during EpochGrace window")
	}
	// After grace expires, another epoch-1 frame fails decryption.
	bus.advance(10 * time.Second)
	e1S2C[1] = 21
	beforeExp := n2.mgr.Stats().DecryptErrors
	n2.mgr.TryConsumeWhisper(e1S2C, bus.now)
	if n2.mgr.Stats().DecryptErrors != beforeExp+1 {
		t.Fatal("expected epoch-1 rejected after EpochGrace expiry")
	}

	// New epoch-2 unicast + broadcast still succeed.
	if err := n1.mgr.SendUnicast(2, PayloadAppRelay, []byte("epoch2-ok")); err != nil {
		t.Fatalf("epoch-2 SendUnicast: %v", err)
	}
	if err := n1.mgr.SendBroadcast(PayloadAppRelay, []byte("epoch2-bcast")); err != nil {
		t.Fatalf("epoch-2 SendBroadcast: %v", err)
	}

	// Channel switch wipes all peer keys and prevents old-channel packets.
	bus.mu.Lock()
	n1.chanID = 99
	bus.mu.Unlock()
	if err := n1.mgr.OnOwnChannelChanged(ctx, 99); err != nil {
		t.Fatalf("OnOwnChannelChanged: %v", err)
	}
	if len(n1.mgr.Stats().Peers) != 0 {
		t.Fatalf("expected peers wiped on channel change, got %+v", n1.mgr.Stats().Peers)
	}
	// Peer leave also wipes immediately.
	n2.mgr.OnPeerLeft(1)
	if _, ok := n2.mgr.peers[1]; ok {
		t.Fatal("expected peer 1 wiped after OnPeerLeft")
	}
}

func TestIPConflictArbitration(t *testing.T) {
	ctx := context.Background()
	bus := newMockVLANBus()
	// Verify tie-breaker: even if forced to the exact same initial VIP, lower UID keeps it and higher UID shifts.
	cfg := Config{MaxNodes: 4, MTU: DefaultMTU, GlobalPPS: 100}
	n1 := bus.addNode(1, "uid-aaa", 16, cfg)
	n2 := bus.addNode(2, "uid-zzz", 16, cfg)

	if err := n1.mgr.Enable(ctx); err != nil {
		t.Fatalf("n1 Enable: %v", err)
	}
	// Force n2's VIP to match n1's VIP right before sending n2's hello.
	sharedVIP := n1.mgr.ownVIP
	if err := n2.mgr.resetSessionLocked(16); err != nil {
		t.Fatalf("n2 reset: %v", err)
	}
	n2.mgr.ownVIP = sharedVIP
	n2.mgr.enabled.Store(true)
	hello := n2.mgr.makeHelloLocked()
	if err := n2.mgr.sendControl(ctx, hello, protocol.PluginTargetModeCurrentChannel, nil); err != nil {
		t.Fatalf("n2 hello: %v", err)
	}

	if n1.mgr.ownVIP != sharedVIP {
		t.Fatalf("lower UID node should keep %s, got %s", sharedVIP, n1.mgr.ownVIP)
	}
	if n2.mgr.ownVIP == sharedVIP {
		t.Fatalf("higher UID node should shift away from %s", sharedVIP)
	}
}
