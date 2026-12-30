//go:build !android && !ios

package screenshare

import (
	"context"
	"errors"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

func TestControlProtocolAndSignatures(t *testing.T) {
	id, err := ts3crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	uidStr, err := id.UID()
	if err != nil {
		t.Fatalf("id.UID: %v", err)
	}
	uid := protocol.Uid(uidStr)
	cid := protocol.ChannelId(42)

	msg := ControlMessage{
		Op:       OpShareStart,
		SID:      "deadbeef",
		StreamID: 12345,
		Codec:    CodecH264,
		Preset:   PresetMedium,
		W:        1280,
		H:        720,
		FPS:      15,
		SrcKind:  SrcKindDisplay,
		TS:       time.Now().UnixMilli(),
	}
	omega, sig, err := SignControlMessage(id, cid, uid, msg)
	if err != nil {
		t.Fatalf("SignControlMessage: %v", err)
	}
	msg.Omega = omega
	msg.Sig = sig

	raw, err := EncodeControlMessage(msg)
	if err != nil {
		t.Fatalf("EncodeControlMessage: %v", err)
	}
	if len(raw) > MaxControlSize {
		t.Fatalf("encoded control message %dB > %dB", len(raw), MaxControlSize)
	}
	decoded, err := DecodeControlMessage(raw)
	if err != nil {
		t.Fatalf("DecodeControlMessage: %v", err)
	}
	if err := VerifyControlSignature(cid, uid, decoded); err != nil {
		t.Fatalf("VerifyControlSignature valid failed: %v", err)
	}
	// Wrong channel must fail.
	if err := VerifyControlSignature(cid+1, uid, decoded); err == nil {
		t.Fatalf("expected cross-channel signature failure")
	}
	// Tampered preset must fail.
	tampered := decoded
	tampered.Preset = PresetHigh
	if err := VerifyControlSignature(cid, uid, tampered); err == nil {
		t.Fatalf("expected tampered signature failure")
	}
	// Wrong UID must fail.
	if err := VerifyControlSignature(cid, "wrongUID=", decoded); err == nil {
		t.Fatalf("expected UID mismatch signature failure")
	}
	// Oversized resolution rejected by decoder.
	if _, err := DecodeControlMessage(`{"op":"share_start","w":7680,"h":4320}`); err == nil {
		t.Fatalf("expected >4K resolution rejection")
	}
}

func TestPresetMatrixAndAIMDAndBudget(t *testing.T) {
	hiStd := ResolvePreset(PresetHigh, PathWhisperStandard)
	if !hiStd.Clamped || hiStd.Width != 1280 || hiStd.Height != 720 || hiStd.FPS != 15 || hiStd.BitrateBps != 750_000 {
		t.Fatalf("unexpected Whisper high clamp: %+v", hiStd)
	}
	hiJumbo := ResolvePreset(PresetHigh, PathWhisperJumbo)
	if !hiJumbo.Clamped || hiJumbo.Width != 1600 || hiJumbo.Height != 900 || hiJumbo.FPS != 20 {
		t.Fatalf("unexpected Jumbo high clamp: %+v", hiJumbo)
	}
	hiP2P := ResolvePreset(PresetHigh, PathP2PDirect)
	if hiP2P.Clamped || hiP2P.Width != 1920 || hiP2P.Height != 1080 || hiP2P.FPS != 30 || hiP2P.BitrateBps != 3_500_000 {
		t.Fatalf("unexpected P2P high: %+v", hiP2P)
	}

	if got := ComputeWhisperBudget(PathWhisperStandard, 750_000, 150*1024); got != 450_000 {
		t.Fatalf("expected VLAN yield budget 450000, got %d", got)
	}
	if got := ComputeWhisperBudget(PathP2PDirect, 3_500_000, 500*1024); got != 3_500_000 {
		t.Fatalf("expected P2P unaffected by VLAN yield, got %d", got)
	}

	aimd := NewAIMDController(hiP2P)
	b1, f1, ch := aimd.Update(6.0, 2)
	if !ch || b1 >= hiP2P.BitrateBps || f1 != 30 {
		t.Fatalf("expected bitrate drop on 1st congestion: b=%d f=%d ch=%v", b1, f1, ch)
	}
	b2, f2, ch := aimd.Update(8.0, 3)
	if !ch || b2 >= b1 || f2 != 20 {
		t.Fatalf("expected bitrate+fps drop on 2nd congestion: b=%d f=%d ch=%v", b2, f2, ch)
	}
	aimd.Update(0.0, 0)
	aimd.Update(0.0, 0)
	b3, _, ch := aimd.Update(0.0, 0)
	if !ch || b3 <= b2 {
		t.Fatalf("expected recovery after 3 clean intervals: b=%d -> %d ch=%v", b2, b3, ch)
	}
}

func TestFrameReassemblerLossAndIDREviction(t *testing.T) {
	now := time.Now()
	r := NewFrameReassembler(99, 200*time.Millisecond)

	// Fragment a 1000B keyframe into 3 chunks (400B budget).
	keyData := make([]byte, 1000)
	for i := range keyData {
		keyData[i] = byte(i)
	}
	kFrags, err := FragmentFrame(99, 1, 10, true, true, 0, keyData, 400)
	if err != nil || len(kFrags) != 3 {
		t.Fatalf("FragmentFrame keyframe: len=%d err=%v", len(kFrags), err)
	}
	// Deliver out of order: 2, 0, 1.
	if _, ok, _ := r.Add(kFrags[2].Header, kFrags[2].Chunk, now); ok {
		t.Fatalf("incomplete keyframe should not finish")
	}
	if _, ok, _ := r.Add(kFrags[0].Header, kFrags[0].Chunk, now); ok {
		t.Fatalf("incomplete keyframe should not finish")
	}
	got, ok, needIDR := r.Add(kFrags[1].Header, kFrags[1].Chunk, now)
	if !ok || needIDR || !got.IsKeyFrame || len(got.Data) != 1000 {
		t.Fatalf("expected complete keyframe, ok=%v needIDR=%v got=%v", ok, needIDR, got)
	}

	// Start incomplete P frame 2, then timeout -> needIDR=true, awaitingIDR=true.
	pFrags, _ := FragmentFrame(99, 2, 70, false, false, 0, make([]byte, 800), 400)
	r.Add(pFrags[0].Header, pFrags[0].Chunk, now)
	p3Frags, _ := FragmentFrame(99, 3, 130, false, false, 0, make([]byte, 400), 400)
	_, ok, needIDR = r.Add(p3Frags[0].Header, p3Frags[0].Chunk, now.Add(250*time.Millisecond))
	if ok || !needIDR {
		t.Fatalf("expected timeout loss to drop P frame and request IDR, ok=%v needIDR=%v", ok, needIDR)
	}
	if st := r.Stats(); !st.AwaitingIDR || st.IsolatedLossEvents != 1 || st.FramesDropped != 1 {
		t.Fatalf("unexpected loss stats: %+v", st)
	}

	// Next complete IDR (frame 4) evicts older incomplete frames and restores decoding.
	k4, _ := FragmentFrame(99, 4, 200, true, true, 0, make([]byte, 300), 400)
	got, ok, needIDR = r.Add(k4[0].Header, k4[0].Chunk, now.Add(300*time.Millisecond))
	if !ok || needIDR || got.FrameSeq != 4 || r.Stats().AwaitingIDR {
		t.Fatalf("expected IDR frame 4 to recover stream: ok=%v needIDR=%v st=%+v", ok, needIDR, r.Stats())
	}

	// Hard limit > 255 fragments rejected.
	if _, err := FragmentFrame(99, 5, 250, true, true, 0, make([]byte, 256*400), 400); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge for 256 fragments, got %v", err)
	}
}

func TestDecodeStateMachine(t *testing.T) {
	var sm DecodeStateMachine
	sm.ResetForMode(DecodeModeAuto)
	if !sm.RecordInitFailure(ErrHardwareUnavailable) {
		t.Fatalf("auto mode must fall back to SW on HW init failure")
	}
	sm.RecordInitSuccess("sw_cms")
	if sm.Active != "sw" || !sm.FallbackHit {
		t.Fatalf("unexpected auto fallback state: %+v", sm)
	}

	sm.ResetForMode(DecodeModeHardware)
	if sm.RecordInitFailure(ErrHardwareUnavailable) {
		t.Fatalf("manual HW must NOT silently fall back")
	}
	sm.RecordInitSuccess("hw_d3d11va")
	for i := 0; i < 2; i++ {
		fb, fatal := sm.RecordDecodeError(errors.New("dxgi error"))
		if fb || fatal {
			t.Fatalf("should tolerate <3 consecutive errors")
		}
	}
	fb, fatal := sm.RecordDecodeError(errors.New("dxgi error"))
	if fb || !fatal {
		t.Fatalf("manual HW must report fatal error on 3rd consecutive error: fb=%v fatal=%v", fb, fatal)
	}

	sm.ResetForMode(DecodeModeAuto)
	sm.RecordInitSuccess("hw_d3d11va")
	for i := 0; i < 3; i++ {
		fb, fatal = sm.RecordDecodeError(errors.New("dxgi error"))
	}
	if !fb || fatal {
		t.Fatalf("auto HW must silently fall back on 3rd consecutive error: fb=%v fatal=%v", fb, fatal)
	}
}

type fakeCrypto struct {
	mu    sync.Mutex
	cid   protocol.ChannelId
	sid   string
	epoch uint32
	keys  map[protocol.ClientId]protocol.Uid
	key   [32]byte
}

func (f *fakeCrypto) SessionContext() (protocol.ChannelId, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cid, f.sid, f.cid != 0
}
func (f *fakeCrypto) IsPeerEstablished(id protocol.ClientId) (protocol.Uid, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.keys[id]
	return u, ok
}
func (f *fakeCrypto) EstablishedPeers() []protocol.ClientId {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]protocol.ClientId, 0, len(f.keys))
	for id := range f.keys {
		out = append(out, id)
	}
	return out
}
func (f *fakeCrypto) DeriveOwnGroupSubkey(string) (GroupKeyMaterial, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return GroupKeyMaterial{ChannelID: f.cid, Epoch: f.epoch, Key: f.key}, true
}
func (f *fakeCrypto) DerivePeerGroupSubkey(from protocol.ClientId, _ uint8, _ string) (GroupKeyMaterial, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.keys[from]
	if !ok {
		return GroupKeyMaterial{}, false
	}
	return GroupKeyMaterial{ChannelID: f.cid, SenderUID: u, Epoch: f.epoch, Key: f.key}, true
}

type fakeHost struct {
	id      *ts3crypto.Identity
	cid     protocol.ChannelId
	ownID   protocol.ClientId
	ownUID  protocol.Uid
	peers   map[protocol.ClientId]protocol.Uid
	sendFn  func(name, data string, tm protocol.PluginTargetMode, tgt *protocol.ClientId)
	vlanBPS uint64
}

func (h *fakeHost) CurrentChannelID() protocol.ChannelId { return h.cid }
func (h *fakeHost) OwnClientID() protocol.ClientId       { return h.ownID }
func (h *fakeHost) OwnUID() protocol.Uid                 { return h.ownUID }
func (h *fakeHost) Identity() *ts3crypto.Identity        { return h.id }
func (h *fakeHost) PeerInCurrentChannel(id protocol.ClientId) (protocol.Uid, bool) {
	u, ok := h.peers[id]
	return u, ok
}
func (h *fakeHost) SendPluginCmd(_ context.Context, name, data string, tm protocol.PluginTargetMode, tgt *protocol.ClientId) error {
	if h.sendFn != nil {
		h.sendFn(name, data, tm, tgt)
	}
	return nil
}
func (h *fakeHost) VLANActiveBPS() uint64 { return h.vlanBPS }
func (h *fakeHost) PingRTTMs() int        { return 12 }

type fakeTransport struct {
	mu       sync.Mutex
	sentPkts atomic.Int64
	deliver  func(targets []protocol.ClientId, frame []byte)
}

func (t *fakeTransport) PeerInfo(id protocol.ClientId) (PeerTransportInfo, bool) {
	return PeerTransportInfo{ClientID: id, Path: PathWhisperStandard, MaxPayload: 480}, true
}
func (t *fakeTransport) SendToTargets(targets []protocol.ClientId, frame []byte) error {
	if len(targets) == 0 {
		return nil
	}
	t.sentPkts.Add(1)
	if t.deliver != nil {
		cp := append([]byte(nil), frame...)
		t.deliver(targets, cp)
	}
	return nil
}
func (t *fakeTransport) OnPathChanged(func(protocol.ClientId, TransportPathKind)) func() {
	return func() {}
}
func (t *fakeTransport) Close() error { return nil }

type fakeCapturer struct {
	ch   chan CapturedFrame
	once sync.Once
}

func (c *fakeCapturer) Frames() <-chan CapturedFrame { return c.ch }
func (c *fakeCapturer) Err() error                   { return nil }
func (c *fakeCapturer) Stop() error {
	c.once.Do(func() { close(c.ch) })
	return nil
}
func (c *fakeCapturer) IsMinimized() bool { return false }

type fakeEncoder struct {
	forceIDRCount atomic.Int64
}

func (e *fakeEncoder) Info() EncoderInfo { return EncoderInfo{Name: "fake-enc", Hardware: true} }
func (e *fakeEncoder) Encode(_ *NV12Frame, forceIDR bool) (*EncodedPacket, error) {
	if forceIDR {
		e.forceIDRCount.Add(1)
	}
	data := []byte{0, 0, 0, 1, 0x65, 1, 2, 3, 4}
	return &EncodedPacket{Data: data, IsKeyFrame: forceIDR, HasParamSets: forceIDR}, nil
}
func (e *fakeEncoder) SetBitrate(int) error { return nil }
func (e *fakeEncoder) Close() error         { return nil }

type fakeDecoder struct {
	mode DecodeMode
}

func (d *fakeDecoder) Info() DecoderBackendInfo {
	if d.mode == DecodeModeSoftware {
		return DecoderBackendInfo{ActiveBackend: "sw_cms"}
	}
	return DecoderBackendInfo{ActiveBackend: "hw_d3d11va"}
}
func (d *fakeDecoder) Decode(_ []byte, _ int64) ([]*DecodedFrame, error) {
	f := &NV12Frame{}
	f.Ensure(64, 36)
	return []*DecodedFrame{{Frame: f}}, nil
}
func (d *fakeDecoder) Drain() ([]*DecodedFrame, error) { return nil, nil }
func (d *fakeDecoder) Close() error                    { return nil }

func TestManagerZeroViewerGateWatchSwitchAndWindowClose(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA := protocol.Uid(uidAStr)
	uidB := protocol.Uid(uidBStr)
	var sharedKey [32]byte
	for i := range sharedKey {
		sharedKey[i] = byte(i + 7)
	}

	var mgrA, mgrB *Manager
	cryptoA := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}
	cryptoB := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}

	var capA *fakeCapturer
	var encA *fakeEncoder
	var framesB atomic.Int64

	trA := &fakeTransport{
		deliver: func(targets []protocol.ClientId, frame []byte) {
			for _, id := range targets {
				if id == 2 && mgrB != nil {
					mgrB.ConsumeWVS1Frame(1, frame, time.Now())
				}
			}
		},
	}
	trB := &fakeTransport{}

	hostA := &fakeHost{
		id: idA, cid: 10, ownID: 1, ownUID: uidA,
		peers: map[protocol.ClientId]protocol.Uid{2: uidB},
		sendFn: func(name, data string, tm protocol.PluginTargetMode, _ *protocol.ClientId) {
			if mgrB != nil {
				invID := protocol.ClientId(1)
				invUID := uidA
				mgrB.HandlePluginCommand(context.Background(), name, data, &invID, &invUID)
			}
		},
	}
	hostB := &fakeHost{
		id: idB, cid: 10, ownID: 2, ownUID: uidB,
		peers: map[protocol.ClientId]protocol.Uid{1: uidA},
		sendFn: func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
			if mgrA != nil {
				invID := protocol.ClientId(2)
				invUID := uidB
				mgrA.HandlePluginCommand(context.Background(), name, data, &invID, &invUID)
			}
		},
	}

	mgrA = NewManager(Config{
		Host: hostA, Crypto: cryptoA, Transport: trA,
		Factory: CodecFactory{
			StartCap: func(context.Context, bool, uint64, int, bool) (Capturer, error) {
				capA = &fakeCapturer{ch: make(chan CapturedFrame, 4)}
				return capA, nil
			},
			NewEncoder: func(EncoderConfig) (Encoder, error) {
				encA = &fakeEncoder{}
				return encA, nil
			},
			NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) {
				return &fakeDecoder{mode: mode}, nil
			},
		},
	})
	mgrB = NewManager(Config{
		Host: hostB, Crypto: cryptoB, Transport: trB,
		Factory: CodecFactory{
			NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) {
				return &fakeDecoder{mode: mode}, nil
			},
		},
		OnFrame: func(YUVFrameEvent) {
			framesB.Add(1)
		},
	})
	defer mgrA.Close()
	defer mgrB.Close()

	// Cross-channel forged share_start must be rejected.
	forgedID := protocol.ClientId(99)
	forgedUID := protocol.Uid("evilUID=")
	mgrB.HandlePluginCommand(context.Background(), PluginName, `{"op":"share_start","stream_id":1,"codec":"h264"}`, &forgedID, &forgedUID)
	if mgrB.Status().DroppedAuth == 0 || len(mgrB.Status().RemoteShares) != 0 {
		t.Fatalf("expected forged cross-channel share_start rejection")
	}

	// Start sharing a window on A.
	if err := mgrA.StartShare(context.Background(), 123, true, PresetMedium, false); err != nil {
		t.Fatalf("StartShare: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 128, 72))
	capA.ch <- CapturedFrame{Image: img}
	time.Sleep(80 * time.Millisecond)

	// 0-viewer gate: zero video packets sent while nobody watches!
	if trA.sentPkts.Load() != 0 {
		t.Fatalf("expected 0 packets with 0 viewers, got %d", trA.sentPkts.Load())
	}

	// B watches A -> static cached NV12 frame immediately re-encoded as IDR and delivered to B!
	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && framesB.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if framesB.Load() == 0 {
		t.Fatalf("expected viewer B to receive static refeed IDR frame")
	}

	// Hot-switch decode mode on B -> requests IDR (exempt from cooldown) -> stays alive.
	if err := mgrB.SetDecodeMode(DecodeModeSoftware); err != nil {
		t.Fatalf("SetDecodeMode: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if mgrB.Status().DecodeActive != "sw" {
		t.Fatalf("expected decode active=sw after hot-switch, got %q", mgrB.Status().DecodeActive)
	}

	// Close capture channel with Err()==nil -> detects window_closed and stops B watching.
	_ = capA.Stop()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (mgrA.Status().Sharing || mgrB.Status().Watching) {
		time.Sleep(20 * time.Millisecond)
	}
	if mgrA.Status().Sharing || mgrB.Status().Watching {
		t.Fatalf("expected both share and watch stopped after window close (A=%v B=%v)", mgrA.Status().Sharing, mgrB.Status().Watching)
	}
	if stA := mgrA.Status(); stA.TXPackets == 0 || stA.TXBytes == 0 {
		t.Fatalf("expected sharer WVS1 TX stats > 0, got %+v", stA)
	}
	if stB := mgrB.Status(); stB.RXPackets == 0 || stB.RXBytes == 0 {
		t.Fatalf("expected viewer WVS1 RX stats > 0, got %+v", stB)
	}
}

type fakeDirectTransport struct {
	mu      sync.Mutex
	ready   map[protocol.ClientId]int
	sentP2P atomic.Int64
	onPath  func(peer protocol.ClientId, maxPayload int, isDirect bool)
	deliver func(targets []protocol.ClientId, frame []byte)
}

func (d *fakeDirectTransport) PeerDirectReady(id protocol.ClientId) (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, ok := d.ready[id]
	return m, ok && m > 0
}
func (d *fakeDirectTransport) SendDirect(targets []protocol.ClientId, magic [4]byte, frame []byte) ([]protocol.ClientId, []protocol.ClientId, error) {
	if len(frame) < 4 || frame[0] != magic[0] || frame[1] != magic[1] || frame[2] != magic[2] || frame[3] != magic[3] {
		return nil, targets, errors.New("bad magic")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var sent, fb []protocol.ClientId
	for _, id := range targets {
		if m, ok := d.ready[id]; ok && m > 0 && len(frame) <= m {
			sent = append(sent, id)
			d.sentP2P.Add(1)
		} else {
			fb = append(fb, id)
		}
	}
	if len(sent) > 0 && d.deliver != nil {
		cp := append([]byte(nil), frame...)
		d.deliver(sent, cp)
	}
	return sent, fb, nil
}
func (d *fakeDirectTransport) RegisterMagicHandler([4]byte, func(protocol.ClientId, []byte, time.Time)) func() {
	return func() {}
}
func (d *fakeDirectTransport) OnPeerPathChanged(fn func(protocol.ClientId, int, bool)) func() {
	d.mu.Lock()
	d.onPath = fn
	d.mu.Unlock()
	return func() {}
}

type fakeRawWhisper struct {
	sent atomic.Int64
}

func (w *fakeRawWhisper) IsPeerEstablished(protocol.ClientId) (protocol.Uid, bool) { return "uid=", true }
func (w *fakeRawWhisper) IsJumboEnabled() bool                                     { return false }
func (w *fakeRawWhisper) MaxWhisperRawPayload(t []protocol.ClientId) int {
	if len(t) == 0 {
		return 0
	}
	return 480
}
func (w *fakeRawWhisper) SendRawToTargets(t []protocol.ClientId, _ []byte) error {
	if len(t) > 0 {
		w.sent.Add(1)
	}
	return nil
}

func TestHybridScreenTransportP2PAndFallback(t *testing.T) {
	rw := &fakeRawWhisper{}
	wt := NewWhisperScreenTransport(rw)
	dt := &fakeDirectTransport{ready: map[protocol.ClientId]int{2: 1200}}
	ht := NewHybridScreenTransport(wt, dt)
	defer ht.Close()

	// Peer 2 uses P2P direct (1200 B); peer 3 falls back to Whisper (480 B).
	info2, ok := ht.PeerInfo(2)
	if !ok || info2.Path != PathP2PDirect || info2.MaxPayload != 1200 {
		t.Fatalf("expected peer 2 P2P 1200B, got ok=%v info=%+v", ok, info2)
	}
	info3, ok := ht.PeerInfo(3)
	if !ok || info3.Path != PathWhisperStandard || info3.MaxPayload != 480 {
		t.Fatalf("expected peer 3 Whisper 480B, got ok=%v info=%+v", ok, info3)
	}

	// Small frame sent to [2, 3] goes P2P to 2 and Whisper to 3.
	small := make([]byte, 120)
	copy(small[0:4], WVS1Magic[:])
	if err := ht.SendToTargets([]protocol.ClientId{2, 3}, small); err != nil {
		t.Fatalf("SendToTargets small: %v", err)
	}
	if dt.sentP2P.Load() != 1 || rw.sent.Load() != 1 {
		t.Fatalf("expected 1 P2P + 1 Whisper, got p2p=%d whisper=%d", dt.sentP2P.Load(), rw.sent.Load())
	}

	// Large P2P frame (1100 B) sent to [2] goes P2P only, 0 Whisper packets.
	big := make([]byte, 1100)
	copy(big[0:4], WVS1Magic[:])
	if err := ht.SendToTargets([]protocol.ClientId{2}, big); err != nil {
		t.Fatalf("SendToTargets big: %v", err)
	}
	if dt.sentP2P.Load() != 2 || rw.sent.Load() != 1 {
		t.Fatalf("expected 2 P2P + 1 Whisper, got p2p=%d whisper=%d", dt.sentP2P.Load(), rw.sent.Load())
	}
	// Large P2P frame must NOT spill over to Whisper when peer 3 isn't direct.
	if err := ht.SendToTargets([]protocol.ClientId{3}, big); err != nil {
		t.Fatalf("SendToTargets big fallback: %v", err)
	}
	if rw.sent.Load() != 1 {
		t.Fatalf("expected oversized frame skipped on Whisper fallback, got %d", rw.sent.Load())
	}

	// Path change callback maps correctly.
	var gotPath TransportPathKind
	ht.OnPathChanged(func(_ protocol.ClientId, p TransportPathKind) { gotPath = p })
	dt.onPath(2, 1200, true)
	if gotPath != PathP2PDirect {
		t.Fatalf("expected PathP2PDirect, got %v", gotPath)
	}
	dt.onPath(2, 0, false)
	if gotPath != PathWhisperStandard {
		t.Fatalf("expected PathWhisperStandard, got %v", gotPath)
	}
}

func TestFrameReassemblerCompletesAtTimeoutBoundary(t *testing.T) {
	now := time.Now()
	r := NewFrameReassembler(77, 200*time.Millisecond)

	// Insert first fragment of an IDR at t=0, then complete it at t=210ms (just past timeout).
	idrData := make([]byte, 800)
	frags, err := FragmentFrame(77, 1, 10, true, true, 0, idrData, 400)
	if err != nil || len(frags) != 2 {
		t.Fatalf("FragmentFrame: len=%d err=%v", len(frags), err)
	}
	if _, ok, _ := r.Add(frags[0].Header, frags[0].Chunk, now); ok {
		t.Fatalf("should be incomplete")
	}
	got, ok, needIDR := r.Add(frags[1].Header, frags[1].Chunk, now.Add(210*time.Millisecond))
	if !ok || needIDR || got == nil || got.FrameSeq != 1 || len(got.Data) != 800 {
		t.Fatalf("expected completing fragment to finish IDR despite timeout boundary, ok=%v needIDR=%v got=%v", ok, needIDR, got)
	}

	// Meanwhile, an unrelated stale frame MUST still expire when another frame arrives.
	p2, _ := FragmentFrame(77, 2, 70, false, false, 0, make([]byte, 800), 400)
	p3, _ := FragmentFrame(77, 3, 130, false, false, 0, make([]byte, 400), 400)
	r.Add(p2[0].Header, p2[0].Chunk, now.Add(220*time.Millisecond))
	_, ok, needIDR = r.Add(p3[0].Header, p3[0].Chunk, now.Add(450*time.Millisecond))
	if ok || !needIDR || !r.Stats().AwaitingIDR {
		t.Fatalf("expected stale unrelated frame 2 to expire, ok=%v needIDR=%v stats=%+v", ok, needIDR, r.Stats())
	}
}

func TestManagerAwaitingIDRRetryAndWindowedStats(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA := protocol.Uid(uidAStr)
	uidB := protocol.Uid(uidBStr)
	var sharedKey [32]byte
	for i := range sharedKey {
		sharedKey[i] = byte(i + 19)
	}

	var mu sync.Mutex
	var reqIDRs atomic.Int64
	var statsMsgs []ControlMessage
	var mgrB *Manager
	cryptoA := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}
	cryptoB := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}
	cipherA := NewGroupSessionCipher(cryptoA)

	hostB := &fakeHost{
		id: idB, cid: 10, ownID: 2, ownUID: uidB,
		peers: map[protocol.ClientId]protocol.Uid{1: uidA},
		sendFn: func(_, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
			msg, err := DecodeControlMessage(data)
			if err != nil {
				return
			}
			switch msg.Op {
			case OpReqIDR:
				reqIDRs.Add(1)
			case OpViewerStats:
				mu.Lock()
				statsMsgs = append(statsMsgs, msg)
				mu.Unlock()
			}
		},
	}

	var framesB atomic.Int64
	mgrB = NewManager(Config{
		Host: hostB, Crypto: cryptoB, Transport: &fakeTransport{},
		Factory: CodecFactory{
			NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) {
				return &fakeDecoder{mode: mode}, nil
			},
		},
		OnFrame: func(YUVFrameEvent) { framesB.Add(1) },
	})
	defer mgrB.Close()

	// Announce share from A.
	startMsg := ControlMessage{
		Op: OpShareStart, SID: "s1", StreamID: 555, Codec: CodecH264,
		Preset: PresetLow, W: 1280, H: 720, FPS: 10, SrcKind: SrcKindDisplay, TS: time.Now().UnixMilli(),
	}
	omega, sig, err := SignControlMessage(idA, 10, uidA, startMsg)
	if err != nil {
		t.Fatalf("SignControlMessage: %v", err)
	}
	startMsg.Omega, startMsg.Sig = omega, sig
	rawStart, _ := EncodeControlMessage(startMsg)
	invA := protocol.ClientId(1)
	mgrB.HandlePluginCommand(context.Background(), PluginName, rawStart, &invA, &uidA)

	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch: %v", err)
	}
	sendFrag := func(fSeq uint32, isKey bool, idx, cnt uint8) {
		pkt, _, err := cipherA.SealFragment(nil, WVS1Header{
			StreamID: 555, FrameSeq: fSeq, TimestampMs: fSeq * 100,
			FragIdx: idx, FragCnt: cnt, IsKeyFrame: isKey, HasParamSets: isKey,
		}, []byte{0, 0, 0, 1, 0x65, 1, 2, 3, 4})
		if err != nil {
			t.Fatalf("SealFragment: %v", err)
		}
		mgrB.ConsumeWVS1Frame(1, pkt, time.Now())
	}

	// Complete initial IDR #1, then lose fragment 1 of IDR #2 (only fragment 0 arrives) -> awaitingIDR stays true.
	sendFrag(1, true, 0, 1)
	sendFrag(2, false, 0, 2) // incomplete P-frame
	// Force loss via frame #4 gap after completing #3? Even simpler: send incomplete P-frame #2, wait past timeout on retry ticker.
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) && reqIDRs.Load() < 2 {
		time.Sleep(25 * time.Millisecond)
	}
	if reqIDRs.Load() < 2 {
		t.Fatalf("expected active awaitingIDR retry to emit >=2 req_idr without incoming IDR, got %d", reqIDRs.Load())
	}

	// Deliver clean IDR #5 and 4 P-frames; confirm next viewer_stats window reports 0% loss (not cumulative lifetime loss).
	sendFrag(5, true, 0, 1)
	for seq := uint32(6); seq <= 9; seq++ {
		sendFrag(seq, false, 0, 1)
	}
	// Wait for first stats interval (captures initial loss), then wait for second clean stats interval.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(statsMsgs)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(statsMsgs) < 2 {
		t.Fatalf("expected >=2 viewer_stats messages, got %d", len(statsMsgs))
	}
	if statsMsgs[0].LossPct <= 0 {
		t.Fatalf("expected first viewer_stats window to reflect initial loss, got %+v", statsMsgs[0])
	}
	if statsMsgs[1].LossPct != 0 {
		t.Fatalf("expected second clean viewer_stats window to report 0%% loss (not cumulative), got %+v", statsMsgs[1])
	}
}

type recordingEncoderFactory struct {
	mu      sync.Mutex
	configs []EncoderConfig
}

func (r *recordingEncoderFactory) newEncoder(cfg EncoderConfig) (Encoder, error) {
	r.mu.Lock()
	r.configs = append(r.configs, cfg)
	r.mu.Unlock()
	return &fakeEncoder{}, nil
}

func TestManagerShareEncoderCBRForWhisperAndVBRForP2P(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var key [32]byte
	key[0] = 9

	rec := &recordingEncoderFactory{}
	var capA *fakeCapturer
	cryptoA := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: key, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}
	hostA := &fakeHost{id: idA, cid: 10, ownID: 1, ownUID: uidA, peers: map[protocol.ClientId]protocol.Uid{2: uidB}}
	dt := &fakeDirectTransport{ready: map[protocol.ClientId]int{}}
	ht := NewHybridScreenTransport(NewWhisperScreenTransport(&fakeRawWhisper{}), dt)
	defer ht.Close()

	mgrA := NewManager(Config{
		Host: hostA, Crypto: cryptoA, Transport: ht,
		Factory: CodecFactory{
			StartCap: func(context.Context, bool, uint64, int, bool) (Capturer, error) {
				capA = &fakeCapturer{ch: make(chan CapturedFrame, 4)}
				return capA, nil
			},
			NewEncoder: rec.newEncoder,
		},
	})
	defer mgrA.Close()

	if err := mgrA.StartShare(context.Background(), 1, false, PresetLow, false); err != nil {
		t.Fatalf("StartShare: %v", err)
	}
	// Simulate viewer B joining on Whisper path.
	watchMsg := ControlMessage{Op: OpWatchStart, SID: "s1", StreamID: mgrA.Status().ShareStreamID, TS: time.Now().UnixMilli()}
	omega, sig, _ := SignControlMessage(idB, 10, uidB, watchMsg)
	watchMsg.Omega, watchMsg.Sig = omega, sig
	rawWatch, _ := EncodeControlMessage(watchMsg)
	invB := protocol.ClientId(2)
	mgrA.HandlePluginCommand(context.Background(), PluginName, rawWatch, &invB, &uidB)
	capA.ch <- CapturedFrame{Image: image.NewRGBA(image.Rect(0, 0, 128, 72))}
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		rec.mu.Lock()
		n := len(rec.configs)
		rec.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	rec.mu.Lock()
	if len(rec.configs) == 0 || rec.configs[0].UsePeakVBR || rec.configs[0].BufferMs != 250 {
		t.Fatalf("expected Whisper encoder to use CBR (UsePeakVBR=false, BufferMs=250), got %+v", rec.configs)
	}
	rec.mu.Unlock()

	// Upgrade peer B to P2P direct -> encoder should recreate with UsePeakVBR=true, BufferMs=350.
	dt.mu.Lock()
	dt.ready[2] = 1200
	cb := dt.onPath
	dt.mu.Unlock()
	cb(2, 1200, true)
	capA.ch <- CapturedFrame{Image: image.NewRGBA(image.Rect(0, 0, 128, 72))}
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		rec.mu.Lock()
		n := len(rec.configs)
		rec.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.configs) < 2 || !rec.configs[1].UsePeakVBR || rec.configs[1].BufferMs != 350 {
		t.Fatalf("expected P2P encoder to use PeakVBR (UsePeakVBR=true, BufferMs=350), got %+v", rec.configs)
	}
}
