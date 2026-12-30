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

type hookFakeCrypto struct {
	fakeCrypto
	mu         sync.Mutex
	touches    []protocol.ClientId
	touchTimes []time.Time
	rehellos   []protocol.ClientId
}

func (c *hookFakeCrypto) TouchPeer(peerID protocol.ClientId, at time.Time) {
	c.mu.Lock()
	c.touches = append(c.touches, peerID)
	c.touchTimes = append(c.touchTimes, at)
	c.mu.Unlock()
}

func (c *hookFakeCrypto) MaybeRehandshakePeer(_ context.Context, peerID protocol.ClientId) {
	c.mu.Lock()
	c.rehellos = append(c.rehellos, peerID)
	c.mu.Unlock()
}

func (c *hookFakeCrypto) counts() (touches, rehellos int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.touches), len(c.rehellos)
}

func signTestMsg(t *testing.T, id *ts3crypto.Identity, cid protocol.ChannelId, uid protocol.Uid, msg ControlMessage) string {
	t.Helper()
	omega, sig, err := SignControlMessage(id, cid, uid, msg)
	if err != nil {
		t.Fatalf("SignControlMessage: %v", err)
	}
	msg.Omega, msg.Sig = omega, sig
	raw, err := EncodeControlMessage(msg)
	if err != nil {
		t.Fatalf("EncodeControlMessage: %v", err)
	}
	return raw
}

func TestTouchPeerAndRehandshakeFromScreenShare(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var sharedKey [32]byte
	for i := range sharedKey {
		sharedKey[i] = byte(i + 3)
	}

	cryptoA := &hookFakeCrypto{fakeCrypto: fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}}
	cryptoB := &hookFakeCrypto{fakeCrypto: fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}}
	cipherA := NewGroupSessionCipher(cryptoA)

	hostB := &fakeHost{id: idB, cid: 10, ownID: 2, ownUID: uidB, peers: map[protocol.ClientId]protocol.Uid{1: uidA}}
	mgrB := NewManager(Config{Host: hostB, Crypto: cryptoB, Transport: &fakeTransport{}})
	defer mgrB.Close()

	// 1. Tampered WVS1 does NOT touch peer and returns false.
	pkt, _, err := cipherA.SealFragment(nil, WVS1Header{
		StreamID: 111, FrameSeq: 1, TimestampMs: 10, FragIdx: 0, FragCnt: 1, IsKeyFrame: true, MediaType: WVS1MediaVideo,
	}, []byte{0, 0, 0, 1, 0x65})
	if err != nil {
		t.Fatalf("SealFragment: %v", err)
	}
	bad := append([]byte(nil), pkt...)
	bad[len(bad)-1] ^= 0xFF
	if mgrB.ConsumeDirectWVS1Frame(1, bad, time.Now()) {
		t.Fatal("expected tampered WVS1 rejected")
	}
	if touches, _ := cryptoB.counts(); touches != 0 {
		t.Fatalf("expected 0 touches on tampered WVS1, got %d", touches)
	}

	// 2. Valid WVS1 touches peer and returns true; replay does NOT touch again.
	if !mgrB.ConsumeDirectWVS1Frame(1, pkt, time.Now()) {
		t.Fatal("expected valid WVS1 accepted")
	}
	if touches, _ := cryptoB.counts(); touches != 1 {
		t.Fatalf("expected 1 touch on valid WVS1, got %d", touches)
	}
	if mgrB.ConsumeDirectWVS1Frame(1, pkt, time.Now()) {
		t.Fatal("expected replayed WVS1 rejected")
	}
	if touches, _ := cryptoB.counts(); touches != 1 {
		t.Fatalf("expected no extra touch on replayed WVS1, got %d", touches)
	}

	// 3. Invalid-signature screen control does NOT touch peer.
	invA := protocol.ClientId(1)
	badStart := `{"op":"share_start","stream_id":111,"codec":"h264","preset":"low","w":640,"h":360,"fps":10}`
	mgrB.HandlePluginCommand(context.Background(), PluginName, badStart, &invA, &uidA)
	if touches, _ := cryptoB.counts(); touches != 1 {
		t.Fatalf("expected no touch on unsigned share_start, got %d", touches)
	}

	// 4. Valid signed share_start touches peer.
	validStart := signTestMsg(t, idA, 10, uidA, ControlMessage{
		Op: OpShareStart, SID: "s1", StreamID: 111, Codec: CodecH264, Preset: PresetLow, W: 640, H: 360, FPS: 10, TS: time.Now().UnixMilli(),
	})
	mgrB.HandlePluginCommand(context.Background(), PluginName, validStart, &invA, &uidA)
	if touches, _ := cryptoB.counts(); touches != 2 {
		t.Fatalf("expected touch on valid signed share_start, got %d", touches)
	}

	// 5. In-channel peer absent from crypto.IsPeerEstablished triggers MaybeRehandshakePeer + DroppedAuth.
	cryptoB.mu.Lock()
	delete(cryptoB.keys, 1)
	cryptoB.mu.Unlock()
	dropsBefore := mgrB.Status().DroppedAuth
	mgrB.HandlePluginCommand(context.Background(), PluginName, validStart, &invA, &uidA)
	_, rehellos := cryptoB.counts()
	if rehellos != 1 || mgrB.Status().DroppedAuth != dropsBefore+1 {
		t.Fatalf("expected 1 rehandshake + droppedAuth+1, got rehellos=%d drops=%d->%d", rehellos, dropsBefore, mgrB.Status().DroppedAuth)
	}
}

type errHost struct {
	id     *ts3crypto.Identity
	cid    protocol.ChannelId
	ownID  protocol.ClientId
	ownUID protocol.Uid
	peers  map[protocol.ClientId]protocol.Uid
	sendFn func(ctx context.Context, name, data string, tm protocol.PluginTargetMode, tgt *protocol.ClientId) error
}

func (h *errHost) CurrentChannelID() protocol.ChannelId { return h.cid }
func (h *errHost) OwnClientID() protocol.ClientId       { return h.ownID }
func (h *errHost) OwnUID() protocol.Uid                 { return h.ownUID }
func (h *errHost) Identity() *ts3crypto.Identity        { return h.id }
func (h *errHost) PeerInCurrentChannel(id protocol.ClientId) (protocol.Uid, bool) {
	u, ok := h.peers[id]
	return u, ok
}
func (h *errHost) SendPluginCmd(ctx context.Context, name, data string, tm protocol.PluginTargetMode, tgt *protocol.ClientId) error {
	if h.sendFn != nil {
		return h.sendFn(ctx, name, data, tm, tgt)
	}
	return nil
}
func (h *errHost) VLANActiveBPS() uint64 { return 0 }
func (h *errHost) PingRTTMs() int        { return 15 }

func TestCriticalControlNotDroppedByCtrlLimit(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var key [32]byte
	key[0] = 5

	var mu sync.Mutex
	var ops []string
	now := time.Unix(1700003000, 0)
	cryptoA := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: key, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}
	hostA := &errHost{
		id: idA, cid: 10, ownID: 1, ownUID: uidA,
		peers: map[protocol.ClientId]protocol.Uid{2: uidB},
		sendFn: func(_ context.Context, _, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) error {
			if msg, err := DecodeControlMessage(data); err == nil {
				mu.Lock()
				ops = append(ops, msg.Op)
				mu.Unlock()
			}
			return nil
		},
	}
	mgr := NewManager(Config{
		Host: hostA, Crypto: cryptoA, Transport: &fakeTransport{},
		Now: func() time.Time { return now },
	})
	defer mgr.Close()

	// Exhaust ctrlLimit completely via non-critical messages.
	for i := 0; i < 10; i++ {
		_ = mgr.sendUnsignedControl(context.Background(), ControlMessage{Op: OpReqIDR, SID: "s1", StreamID: 1}, protocol.PluginTargetModeCurrentChannel, nil)
		_ = mgr.sendUnsignedControl(context.Background(), ControlMessage{Op: OpViewerStats, SID: "s1", StreamID: 1}, protocol.PluginTargetModeCurrentChannel, nil)
	}
	mu.Lock()
	ops = nil
	mu.Unlock()

	tgt := protocol.ClientId(2)
	for _, op := range []string{OpShareStart, OpShareStop, OpWatchStart, OpWatchStop} {
		if err := mgr.sendSignedControl(context.Background(), 10, ControlMessage{Op: op, SID: "s1", StreamID: 7}, protocol.PluginTargetModeClient, &tgt); err != nil {
			t.Fatalf("sendSignedControl(%s): %v", op, err)
		}
	}
	mu.Lock()
	got := append([]string(nil), ops...)
	mu.Unlock()
	if len(got) != 4 || got[0] != OpShareStart || got[1] != OpShareStop || got[2] != OpWatchStart || got[3] != OpWatchStop {
		t.Fatalf("expected all 4 critical ops delivered despite exhausted ctrlLimit, got %v", got)
	}
}

func TestStartWatchCleansUpOnSendError(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var key [32]byte
	key[0] = 11

	wantErr := errors.New("watch_start send failed")
	cryptoB := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: key, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}
	hostB := &errHost{
		id: idB, cid: 10, ownID: 2, ownUID: uidB,
		peers: map[protocol.ClientId]protocol.Uid{1: uidA},
		sendFn: func(_ context.Context, _, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) error {
			if msg, err := DecodeControlMessage(data); err == nil && msg.Op == OpWatchStart {
				return wantErr
			}
			return nil
		},
	}
	mgrB := NewManager(Config{
		Host: hostB, Crypto: cryptoB, Transport: &fakeTransport{},
		Factory: CodecFactory{NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) { return &fakeDecoder{mode: mode}, nil }},
	})
	defer mgrB.Close()

	invA := protocol.ClientId(1)
	rawStart := signTestMsg(t, idA, 10, uidA, ControlMessage{
		Op: OpShareStart, SID: "s1", StreamID: 42, Codec: CodecH264, Preset: PresetLow, W: 640, H: 360, FPS: 10, TS: time.Now().UnixMilli(),
	})
	mgrB.HandlePluginCommand(context.Background(), PluginName, rawStart, &invA, &uidA)

	err := mgrB.StartWatch(context.Background(), 1)
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected StartWatch error %v, got %v", wantErr, err)
	}
	if mgrB.Status().Watching || mgrB.activeFlag.Load() {
		t.Fatalf("expected watch torn down after StartWatch send error, status=%+v active=%v", mgrB.Status(), mgrB.activeFlag.Load())
	}
}

func TestRequestIDRSingleFlightCancelAndBackoff(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var key [32]byte
	key[0] = 17

	var (
		mu         sync.Mutex
		now        = time.Unix(1700004000, 0)
		inFlight   atomic.Int32
		maxConc    atomic.Int32
		idrSent    atomic.Int32
		idrStarted = make(chan struct{}, 4)
		idrCtxDone = make(chan struct{}, 4)
		blockIDR   atomic.Bool
	)
	blockIDR.Store(true)

	cryptoB := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: key, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}
	hostB := &errHost{
		id: idB, cid: 10, ownID: 2, ownUID: uidB,
		peers: map[protocol.ClientId]protocol.Uid{1: uidA},
		sendFn: func(ctx context.Context, _, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) error {
			msg, err := DecodeControlMessage(data)
			if err != nil || msg.Op != OpReqIDR {
				return nil
			}
			cur := inFlight.Add(1)
			for {
				prev := maxConc.Load()
				if cur <= prev || maxConc.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)
			idrSent.Add(1)
			select {
			case idrStarted <- struct{}{}:
			default:
			}
			if blockIDR.Load() {
				<-ctx.Done()
				idrCtxDone <- struct{}{}
				return ctx.Err()
			}
			return nil
		},
	}
	mgrB := NewManager(Config{
		Host: hostB, Crypto: cryptoB, Transport: &fakeTransport{},
		Now:     func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
		Factory: CodecFactory{NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) { return &fakeDecoder{mode: mode}, nil }},
	})
	defer mgrB.Close()

	invA := protocol.ClientId(1)
	rawStart := signTestMsg(t, idA, 10, uidA, ControlMessage{
		Op: OpShareStart, SID: "s1", StreamID: 77, Codec: CodecH264, Preset: PresetLow, W: 640, H: 360, FPS: 10, TS: now.UnixMilli(),
	})
	mgrB.HandlePluginCommand(context.Background(), PluginName, rawStart, &invA, &uidA)

	// 1. Single-flight + cancel on StopWatch.
	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch: %v", err)
	}
	mgrB.mu.Lock()
	ws := mgrB.watch
	mgrB.mu.Unlock()

	mu.Lock()
	now = now.Add(500 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws, IDRReasonLoss, false)
	select {
	case <-idrStarted:
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for first req_idr")
	}
	// Additional requests while in-flight (even exemptCooldown) must not run concurrently.
	mgrB.requestIDR(ws, IDRReasonDecodeSwitch, true)
	mgrB.requestIDR(ws, IDRReasonLoss, true)
	time.Sleep(30 * time.Millisecond)
	if maxConc.Load() != 1 || idrSent.Load() != 1 {
		t.Fatalf("expected single-flight req_idr, maxConc=%d sent=%d", maxConc.Load(), idrSent.Load())
	}

	stopStart := time.Now()
	if err := mgrB.StopWatch(context.Background()); err != nil {
		t.Fatalf("StopWatch: %v", err)
	}
	if time.Since(stopStart) > 1*time.Second {
		t.Fatalf("StopWatch took too long waiting to cancel req_idr: %v", time.Since(stopStart))
	}
	select {
	case <-idrCtxDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected blocked req_idr ctx canceled on StopWatch")
	}

	// 2. Backoff steps under persistent awaitingIDR: 450ms (x3), 1s (x2), 1.5s, and resets after frame.
	blockIDR.Store(false)
	idrSent.Store(0)
	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch #2: %v", err)
	}
	mgrB.mu.Lock()
	ws2 := mgrB.watch
	mgrB.mu.Unlock()

	waitIDR := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(1 * time.Second)
		for time.Now().Before(deadline) && idrSent.Load() < want {
			time.Sleep(10 * time.Millisecond)
		}
		if idrSent.Load() != want {
			t.Fatalf("expected idrSent=%d, got %d", want, idrSent.Load())
		}
	}
	// Retries 1, 2, 3 at 450ms intervals.
	for i := int32(1); i <= 3; i++ {
		mu.Lock()
		now = now.Add(460 * time.Millisecond)
		mu.Unlock()
		mgrB.requestIDR(ws2, IDRReasonLoss, false)
		waitIDR(i)
	}
	// Retry 4 should require 1s (suppressed at 500ms, sent at +550ms).
	mu.Lock()
	now = now.Add(500 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws2, IDRReasonLoss, false)
	time.Sleep(30 * time.Millisecond)
	if idrSent.Load() != 3 {
		t.Fatalf("expected 4th req_idr backed off at 500ms, got %d", idrSent.Load())
	}
	mu.Lock()
	now = now.Add(550 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws2, IDRReasonLoss, false)
	waitIDR(4)

	// Retry 5 at 1s.
	mu.Lock()
	now = now.Add(1050 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws2, IDRReasonLoss, false)
	waitIDR(5)

	// Retry 6 should require 1.5s (suppressed at 1.1s, sent at +450ms).
	mu.Lock()
	now = now.Add(1100 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws2, IDRReasonLoss, false)
	time.Sleep(30 * time.Millisecond)
	if idrSent.Load() != 5 {
		t.Fatalf("expected 6th req_idr backed off to 1.5s, got %d", idrSent.Load())
	}
	mu.Lock()
	now = now.Add(450 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws2, IDRReasonLoss, false)
	waitIDR(6)

	// Simulate recovery clearing idrRetries -> next req_idr allowed at 450ms again.
	mgrB.mu.Lock()
	ws2.idrRetries = 0
	mgrB.mu.Unlock()
	mu.Lock()
	now = now.Add(460 * time.Millisecond)
	mu.Unlock()
	mgrB.requestIDR(ws2, IDRReasonLoss, false)
	waitIDR(7)
}

func TestRapidStopWatchStartWatchOrdering(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var key [32]byte
	key[0] = 23

	var (
		mu          sync.Mutex
		ops         []string
		stopEntered = make(chan struct{})
		releaseStop = make(chan struct{})
		blockOnce   atomic.Bool
	)
	blockOnce.Store(true)

	cryptoB := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: key, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}
	hostB := &errHost{
		id: idB, cid: 10, ownID: 2, ownUID: uidB,
		peers: map[protocol.ClientId]protocol.Uid{1: uidA},
		sendFn: func(_ context.Context, _, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) error {
			msg, err := DecodeControlMessage(data)
			if err != nil {
				return nil
			}
			if msg.Op == OpWatchStop && blockOnce.CompareAndSwap(true, false) {
				close(stopEntered)
				<-releaseStop
			}
			if msg.Op == OpWatchStart || msg.Op == OpWatchStop {
				mu.Lock()
				ops = append(ops, msg.Op)
				mu.Unlock()
			}
			return nil
		},
	}
	mgrB := NewManager(Config{
		Host: hostB, Crypto: cryptoB, Transport: &fakeTransport{},
		Factory: CodecFactory{NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) { return &fakeDecoder{mode: mode}, nil }},
	})
	defer mgrB.Close()

	invA := protocol.ClientId(1)
	rawStart := signTestMsg(t, idA, 10, uidA, ControlMessage{
		Op: OpShareStart, SID: "s1", StreamID: 88, Codec: CodecH264, Preset: PresetLow, W: 640, H: 360, FPS: 10, TS: time.Now().UnixMilli(),
	})
	mgrB.HandlePluginCommand(context.Background(), PluginName, rawStart, &invA, &uidA)

	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch #1: %v", err)
	}

	stopDone := make(chan error, 1)
	startDone := make(chan error, 1)
	go func() { stopDone <- mgrB.StopWatch(context.Background()) }()
	<-stopEntered
	go func() { startDone <- mgrB.StartWatch(context.Background(), 1) }()
	time.Sleep(40 * time.Millisecond)
	close(releaseStop)

	if err := <-stopDone; err != nil {
		t.Fatalf("StopWatch: %v", err)
	}
	if err := <-startDone; err != nil {
		t.Fatalf("StartWatch #2: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), ops...)
	mu.Unlock()
	if len(got) != 3 || got[0] != OpWatchStart || got[1] != OpWatchStop || got[2] != OpWatchStart {
		t.Fatalf("expected causal order [watch_start, watch_stop, watch_start], got %v", got)
	}
	if !mgrB.Status().Watching {
		t.Fatal("expected viewer watching after rapid stop->start")
	}
}

func TestViewerSilentLossResubscribeRecoversSharer(t *testing.T) {
	origSilence := watchResubscribeSilence
	origBackoff := watchResubscribeBackoff
	watchResubscribeSilence = 120 * time.Millisecond
	watchResubscribeBackoff = []time.Duration{120 * time.Millisecond, 240 * time.Millisecond, 400 * time.Millisecond}
	t.Cleanup(func() {
		watchResubscribeSilence = origSilence
		watchResubscribeBackoff = origBackoff
	})

	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var sharedKey [32]byte
	for i := range sharedKey {
		sharedKey[i] = byte(i + 41)
	}

	var (
		mgrA, mgrB *Manager
		capA       *fakeCapturer
		framesB    atomic.Int64
		dropFirst  atomic.Bool
		watchSends atomic.Int32
	)
	dropFirst.Store(true)

	cryptoA := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}
	cryptoB := &fakeCrypto{cid: 10, sid: "s1", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}

	trA := &fakeTransport{
		deliver: func(targets []protocol.ClientId, frame []byte) {
			for _, id := range targets {
				if id == 2 && mgrB != nil {
					mgrB.ConsumeWVS1Frame(1, frame, time.Now())
				}
			}
		},
	}
	hostA := &fakeHost{
		id: idA, cid: 10, ownID: 1, ownUID: uidA,
		peers: map[protocol.ClientId]protocol.Uid{2: uidB},
		sendFn: func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
			if mgrB != nil {
				inv := protocol.ClientId(1)
				u := uidA
				mgrB.HandlePluginCommand(context.Background(), name, data, &inv, &u)
			}
		},
	}
	hostB := &fakeHost{
		id: idB, cid: 10, ownID: 2, ownUID: uidB,
		peers: map[protocol.ClientId]protocol.Uid{1: uidA},
		sendFn: func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
			if msg, err := DecodeControlMessage(data); err == nil && msg.Op == OpWatchStart {
				watchSends.Add(1)
				if dropFirst.CompareAndSwap(true, false) {
					return // simulate silently dropped initial watch_start
				}
			}
			if mgrA != nil {
				inv := protocol.ClientId(2)
				u := uidB
				mgrA.HandlePluginCommand(context.Background(), name, data, &inv, &u)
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
			NewEncoder: func(EncoderConfig) (Encoder, error) { return &fakeEncoder{}, nil },
		},
	})
	mgrB = NewManager(Config{
		Host: hostB, Crypto: cryptoB, Transport: &fakeTransport{},
		Factory: CodecFactory{NewDecoder: func(mode DecodeMode, _, _ int) (Decoder, error) { return &fakeDecoder{mode: mode}, nil }},
		OnFrame: func(YUVFrameEvent) { framesB.Add(1) },
	})
	defer mgrB.Close()
	defer mgrA.Close()

	if err := mgrA.StartShare(context.Background(), 1, false, PresetLow, false); err != nil {
		t.Fatalf("StartShare: %v", err)
	}
	capA.ch <- CapturedFrame{Image: image.NewRGBA(image.Rect(0, 0, 128, 72))}
	time.Sleep(60 * time.Millisecond)

	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch: %v", err)
	}
	// Right after dropped initial watch_start, sharer still has ViewerCount == 0.
	if mgrA.Status().ViewerCount != 0 {
		t.Fatalf("expected ViewerCount=0 after dropped initial watch_start, got %d", mgrA.Status().ViewerCount)
	}

	// Viewer must automatically resubscribe with signed OpWatchStart and recover sharer + video.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (mgrA.Status().ViewerCount == 0 || framesB.Load() == 0) {
		time.Sleep(20 * time.Millisecond)
	}
	if watchSends.Load() < 2 || mgrA.Status().ViewerCount != 1 || framesB.Load() == 0 {
		t.Fatalf("expected silent-loss resubscribe recovery: watchSends=%d viewers=%d framesB=%d",
			watchSends.Load(), mgrA.Status().ViewerCount, framesB.Load())
	}
}
