//go:build !android && !ios

package screenshare

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

func TestNACKCodecAndMalformedPackets(t *testing.T) {
	// Valid 1-entry roundtrip.
	one := []NACKEntry{{FrameSeq: 42, BaseFrag: 3, Mask: 0b0000_0000_0010_1001}}
	raw, err := EncodeNACKPayload(one)
	if err != nil {
		t.Fatalf("EncodeNACKPayload(1): %v", err)
	}
	got, err := DecodeNACKPayload(raw)
	if err != nil || len(got) != 1 || got[0] != one[0] {
		t.Fatalf("DecodeNACKPayload(1): got=%+v err=%v", got, err)
	}

	// Valid max-entry (16) roundtrip + wire size check via GroupSessionCipher.
	maxEntries := make([]NACKEntry, WVS1NACKMaxEntries)
	for i := range maxEntries {
		maxEntries[i] = NACKEntry{
			FrameSeq: uint32(100 + i),
			BaseFrag: uint8(i * 2),
			Mask:     0x55AA,
		}
	}
	maxRaw, err := EncodeNACKPayload(maxEntries)
	if err != nil {
		t.Fatalf("EncodeNACKPayload(16): %v", err)
	}
	if len(maxRaw) != 114 {
		t.Fatalf("expected max NACK plaintext 114B, got %dB", len(maxRaw))
	}
	var key [32]byte
	key[0] = 0x42
	fc := &fakeCrypto{cid: 1, sid: "s", epoch: 1, key: key, keys: map[protocol.ClientId]protocol.Uid{2: "u2"}}
	cipher := NewGroupSessionCipher(fc)
	sealed, seq, err := cipher.SealFragment(nil, WVS1Header{
		StreamID:  777,
		FragIdx:   0,
		FragCnt:   1,
		MediaType: WVS1MediaNACK,
	}, maxRaw)
	if err != nil {
		t.Fatalf("SealFragment NACK: %v", err)
	}
	if seq == 0 || len(sealed) != 154 {
		t.Fatalf("expected sealed max NACK 154B with non-zero seq, got len=%d seq=%d", len(sealed), seq)
	}
	hdr, plain, err := cipher.OpenFragment(2, sealed)
	if err != nil || hdr.MediaType != WVS1MediaNACK || hdr.StreamID != 777 || !bytes.Equal(plain, maxRaw) {
		t.Fatalf("OpenFragment NACK failed: hdr=%+v err=%v", hdr, err)
	}
	// Replay must be rejected by ReplayWindow256.
	if _, _, err := cipher.OpenFragment(2, sealed); !errors.Is(err, ErrReplay) {
		t.Fatalf("expected ErrReplay on replayed NACK, got %v", err)
	}
	gotMax, err := DecodeNACKPayload(plain)
	if err != nil || len(gotMax) != WVS1NACKMaxEntries {
		t.Fatalf("DecodeNACKPayload(16): len=%d err=%v", len(gotMax), err)
	}

	// Encoder rejections.
	if _, err := EncodeNACKPayload(nil); err == nil {
		t.Fatalf("expected error on empty entries")
	}
	if _, err := EncodeNACKPayload(make([]NACKEntry, WVS1NACKMaxEntries+1)); err == nil {
		t.Fatalf("expected error on >max entries")
	}
	if _, err := EncodeNACKPayload([]NACKEntry{{FrameSeq: 0, BaseFrag: 0, Mask: 1}}); err == nil {
		t.Fatalf("expected error on frameSeq=0")
	}
	if _, err := EncodeNACKPayload([]NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 0}}); err == nil {
		t.Fatalf("expected error on mask=0")
	}
	if _, err := EncodeNACKPayload([]NACKEntry{{FrameSeq: 1, BaseFrag: 250, Mask: 1 << 5}}); err == nil {
		t.Fatalf("expected error on frag index 255 >= WVS1MaxFragCount")
	}

	// Decoder malformed cases.
	badCases := [][]byte{
		{},
		{WVS1NACKVersion},
		{WVS1NACKVersion + 1, 1, 0, 0, 0, 1, 0, 0, 1},
		{WVS1NACKVersion, 0},
		{WVS1NACKVersion, WVS1NACKMaxEntries + 1},
		{WVS1NACKVersion, 1, 0, 0, 0, 1, 0, 0},             // truncated
		{WVS1NACKVersion, 1, 0, 0, 0, 1, 0, 0, 1, 0xFF},    // trailing byte
		{WVS1NACKVersion, 1, 0, 0, 0, 0, 0, 0, 1},          // frameSeq=0
		{WVS1NACKVersion, 1, 0, 0, 0, 1, 0, 0, 0},          // mask=0
		{WVS1NACKVersion, 1, 0, 0, 0, 1, 255, 0, 1},        // baseFrag=255
		{WVS1NACKVersion, 1, 0, 0, 0, 1, 250, 0x00, 0x20},  // baseFrag+5=255
	}
	for i, bc := range badCases {
		if _, err := DecodeNACKPayload(bc); err == nil {
			t.Fatalf("case %d: expected decode error for %x", i, bc)
		}
	}
}

func TestRTXCacheBoundsTTLPathAndClear(t *testing.T) {
	now := time.Now()
	c := newRTXCache(4, 20, 500*time.Millisecond)

	put := func(frameSeq uint32, fragIdx uint8, isP2P bool, payload []byte, at time.Time) {
		c.Put(WVS1Header{
			StreamID:  11,
			FrameSeq:  frameSeq,
			FragIdx:   fragIdx,
			FragCnt:   4,
			MediaType: WVS1MediaVideo,
		}, payload, isP2P, at)
	}

	put(1, 0, false, []byte("aaaa"), now)
	put(1, 1, false, []byte("bbbb"), now)
	put(1, 0, true, []byte("PPPP"), now) // same (stream, frame, frag) on P2P must not collide

	// Whisper lookup sees "aaaa" and "bbbb" (and deduplicates overlapping entries).
	got := c.Lookup(11, false, []NACKEntry{
		{FrameSeq: 1, BaseFrag: 0, Mask: 0b0011},
		{FrameSeq: 1, BaseFrag: 1, Mask: 0b0001},
	}, now.Add(10*time.Millisecond))
	if len(got) != 2 || string(got[0].Chunk) != "aaaa" || string(got[1].Chunk) != "bbbb" {
		t.Fatalf("unexpected whisper lookup: %+v", got)
	}
	// Mutating returned slice must not corrupt cache.
	got[0].Chunk[0] = 'Z'
	got2 := c.Lookup(11, false, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 1}}, now.Add(10*time.Millisecond))
	if len(got2) != 1 || string(got2[0].Chunk) != "aaaa" {
		t.Fatalf("cache slice aliased caller buffer: %+v", got2)
	}
	// P2P lookup sees "PPPP".
	gotP2P := c.Lookup(11, true, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 1}}, now.Add(10*time.Millisecond))
	if len(gotP2P) != 1 || string(gotP2P[0].Chunk) != "PPPP" {
		t.Fatalf("unexpected P2P lookup: %+v", gotP2P)
	}

	// Byte limit eviction (maxBytes=20): currently 12 bytes stored; adding 10 bytes evicts oldest "aaaa".
	put(2, 0, false, []byte("0123456789"), now.Add(20*time.Millisecond))
	if res := c.Lookup(11, false, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 1}}, now.Add(30*time.Millisecond)); len(res) != 0 {
		t.Fatalf("expected oldest entry evicted by maxBytes, got %+v", res)
	}

	// TTL eviction.
	if res := c.Lookup(11, false, []NACKEntry{{FrameSeq: 2, BaseFrag: 0, Mask: 1}}, now.Add(600*time.Millisecond)); len(res) != 0 {
		t.Fatalf("expected entry expired by TTL, got %+v", res)
	}

	// Clear wipes slice bytes.
	put(3, 0, false, []byte("secret"), now.Add(700*time.Millisecond))
	var saved []byte
	for i := range c.ring {
		if c.ring[i].occupied {
			saved = c.ring[i].chunk
		}
	}
	c.Clear()
	for _, b := range saved {
		if b != 0 {
			t.Fatalf("expected Clear() to zero cached bytes, found %d", b)
		}
	}
}

func TestFrameReassemblerNACKAndOutOfOrderDelivery(t *testing.T) {
	now := time.Now()
	r := NewFrameReassembler(50, 350*time.Millisecond)

	// 1. Keyframe 1 completes.
	k1, _ := FragmentFrame(50, 1, 0, true, true, WVS1MediaVideo, []byte("KEY1"), 10)
	frames, needIDR := r.AddBatch(k1[0].Header, k1[0].Chunk, now)
	if needIDR || len(frames) != 1 || frames[0].FrameSeq != 1 {
		t.Fatalf("expected IDR 1 complete, frames=%v needIDR=%v", frames, needIDR)
	}

	// 2. Frame 2 (4 frags): deliver 0 and 2 (missing hole 1, missing trailing 3).
	p2Data := bytes.Repeat([]byte("A"), 40)
	p2, _ := FragmentFrame(50, 2, 50, false, false, WVS1MediaVideo, p2Data, 10)
	r.AddBatch(p2[0].Header, p2[0].Chunk, now.Add(5*time.Millisecond))
	r.AddBatch(p2[2].Header, p2[2].Chunk, now.Add(10*time.Millisecond))

	// Minor reordering (2ms < reorder grace) emits 0 spurious NACKs.
	if early := r.CollectNACKs(now.Add(12*time.Millisecond), 45*time.Millisecond, 4, WVS1NACKMaxEntries); len(early) != 0 {
		t.Fatalf("expected mild reordering suppressed inside grace window, got %+v", early)
	}
	// Once reorder grace elapses (20ms > 10ms), CollectNACKs requests hole frag 1 ONLY (not trailing frag 3 yet).
	nacks := r.CollectNACKs(now.Add(22*time.Millisecond), 45*time.Millisecond, 4, WVS1NACKMaxEntries)
	if len(nacks) != 1 || nacks[0].FrameSeq != 2 || nacks[0].BaseFrag != 1 || nacks[0].Mask != 0x0001 {
		t.Fatalf("expected NACK for frag 1 only after reorder grace, got %+v", nacks)
	}
	// Retry interval suppresses repeat before 45ms.
	if again := r.CollectNACKs(now.Add(40*time.Millisecond), 45*time.Millisecond, 4, WVS1NACKMaxEntries); len(again) != 0 {
		t.Fatalf("expected retry suppressed before retryInterval, got %+v", again)
	}

	// 3. Complete frames 3 and 4 while frame 2 is still missing frags 1 & 3.
	// Must buffer in ready queue WITHOUT triggering awaitingIDR!
	p3, _ := FragmentFrame(50, 3, 100, false, false, WVS1MediaVideo, []byte("FRAME3"), 100)
	p4, _ := FragmentFrame(50, 4, 150, false, false, WVS1MediaVideo, []byte("FRAME4"), 100)
	f3, needIDR := r.AddBatch(p3[0].Header, p3[0].Chunk, now.Add(42*time.Millisecond))
	if needIDR || len(f3) != 0 || r.Stats().AwaitingIDR {
		t.Fatalf("frame 3 should be held for ordering without awaitingIDR: f3=%v needIDR=%v st=%+v", f3, needIDR, r.Stats())
	}
	f4, needIDR := r.AddBatch(p4[0].Header, p4[0].Chunk, now.Add(45*time.Millisecond))
	if needIDR || len(f4) != 0 || r.Stats().AwaitingIDR {
		t.Fatalf("frame 4 should be held for ordering without awaitingIDR: f4=%v needIDR=%v st=%+v", f4, needIDR, r.Stats())
	}

	// Cross-frame gap now exposes trailing frag 3 of frame 2 immediately!
	nacks = r.CollectNACKs(now.Add(46*time.Millisecond), 45*time.Millisecond, 4, WVS1NACKMaxEntries)
	if len(nacks) != 1 || nacks[0].FrameSeq != 2 || nacks[0].BaseFrag != 3 || nacks[0].Mask != 0x0001 {
		t.Fatalf("expected cross-frame NACK for trailing frag 3, got %+v", nacks)
	}

	// Verify maxRetries stops requesting frag 1 after 4 total attempts.
	for attempt := 2; attempt <= 4; attempt++ {
		at := now.Add(22*time.Millisecond + time.Duration(attempt-1)*50*time.Millisecond)
		n := r.CollectNACKs(at, 45*time.Millisecond, 4, WVS1NACKMaxEntries)
		if len(n) == 0 {
			t.Fatalf("attempt %d: expected retry NACK", attempt)
		}
	}
	if exhausted := r.CollectNACKs(now.Add(222*time.Millisecond), 45*time.Millisecond, 4, WVS1NACKMaxEntries); len(exhausted) != 0 {
		for _, e := range exhausted {
			if e.FrameSeq == 2 && e.BaseFrag <= 1 && e.Mask&(uint16(1)<<(1-e.BaseFrag)) != 0 {
				t.Fatalf("expected frag 1 stopped after maxRetries=4, got %+v", exhausted)
			}
		}
	}

	// 4. Deliver missing frags 1 and 3 of frame 2 -> returns [2, 3, 4] strictly ordered!
	r.AddBatch(p2[1].Header, p2[1].Chunk, now.Add(180*time.Millisecond))
	out, needIDR := r.AddBatch(p2[3].Header, p2[3].Chunk, now.Add(190*time.Millisecond))
	if needIDR || len(out) != 3 {
		t.Fatalf("expected [2,3,4] flushed in order, got len=%d needIDR=%v", len(out), needIDR)
	}
	if out[0].FrameSeq != 2 || !bytes.Equal(out[0].Data, p2Data) ||
		out[1].FrameSeq != 3 || string(out[1].Data) != "FRAME3" ||
		out[2].FrameSeq != 4 || string(out[2].Data) != "FRAME4" {
		t.Fatalf("unexpected out-of-order flush contents: seqs=[%d,%d,%d]", out[0].FrameSeq, out[1].FrameSeq, out[2].FrameSeq)
	}

	// 5. True timeout of missing frame 5 clears ready frame 6 and requests IDR.
	p5, _ := FragmentFrame(50, 5, 250, false, false, WVS1MediaVideo, bytes.Repeat([]byte("B"), 20), 10)
	p6, _ := FragmentFrame(50, 6, 300, false, false, WVS1MediaVideo, []byte("FRAME6"), 100)
	r.AddBatch(p5[0].Header, p5[0].Chunk, now.Add(250*time.Millisecond))
	r.AddBatch(p6[0].Header, p6[0].Chunk, now.Add(280*time.Millisecond))
	if !r.GC(now.Add(620*time.Millisecond)) || !r.Stats().AwaitingIDR || len(r.ready) != 0 {
		t.Fatalf("expected GC to expire frame 5, clear ready queue, and await IDR: st=%+v ready=%d", r.Stats(), len(r.ready))
	}

	// 6. Paced in-order frame (0% loss) emits ZERO NACKs.
	r.Reset(51)
	big, _ := FragmentFrame(51, 1, 0, true, true, WVS1MediaVideo, bytes.Repeat([]byte("C"), 200), 10)
	cur := now.Add(1 * time.Second)
	for i, frag := range big {
		r.AddBatch(frag.Header, frag.Chunk, cur)
		if i < len(big)-1 {
			if n := r.CollectNACKs(cur, 45*time.Millisecond, 4, WVS1NACKMaxEntries); len(n) != 0 {
				t.Fatalf("0%% loss paced frag %d emitted unexpected NACK: %+v", i, n)
			}
		}
		cur = cur.Add(10 * time.Millisecond)
	}

	// 8. While awaitingIDR with an active incomplete IDR in flight, P-frames strictly after it
	// must be held in order (never discarded and never emitted before the IDR), while older P-frames are rejected.
	r.Reset(52)
	k10, _ := FragmentFrame(52, 10, 0, true, true, WVS1MediaVideo, bytes.Repeat([]byte("K"), 20), 10)
	p9, _ := FragmentFrame(52, 9, 0, false, false, WVS1MediaVideo, []byte("OLD"), 10)
	p11, _ := FragmentFrame(52, 11, 50, false, false, WVS1MediaVideo, []byte("NEXT"), 10)
	base := now.Add(2 * time.Second)
	if fs, need := r.AddBatch(k10[0].Header, k10[0].Chunk, base); need || len(fs) != 0 {
		t.Fatalf("expected incomplete IDR 10, fs=%v need=%v", fs, need)
	}
	if fs, need := r.AddBatch(p9[0].Header, p9[0].Chunk, base.Add(5*time.Millisecond)); need || len(fs) != 0 || len(r.frames) != 1 {
		t.Fatalf("expected stale P 9 rejected while awaiting IDR 10: fs=%v need=%v pending=%d", fs, need, len(r.frames))
	}
	if fs, need := r.AddBatch(p11[0].Header, p11[0].Chunk, base.Add(10*time.Millisecond)); need || len(fs) != 0 || !r.Stats().AwaitingIDR {
		t.Fatalf("expected P 11 buffered behind incomplete IDR 10 (not emitted early): fs=%v need=%v st=%+v", fs, need, r.Stats())
	}
	out, needIDR = r.AddBatch(k10[1].Header, k10[1].Chunk, base.Add(20*time.Millisecond))
	if needIDR || len(out) != 2 || out[0].FrameSeq != 10 || out[1].FrameSeq != 11 || string(out[1].Data) != "NEXT" {
		t.Fatalf("expected [IDR 10, P 11] flushed in order, got len=%d needIDR=%v", len(out), needIDR)
	}

	// 7. Adaptive timeout bounds check.
	if got := AdaptiveReassemblyTimeout(WhisperReassemblyTimeout, 30, false); got != WhisperReassemblyTimeout {
		t.Fatalf("clean timeout should stay base, got %v", got)
	}
	if got := AdaptiveReassemblyTimeout(WhisperReassemblyTimeout, 12, true); got != WhisperReassemblyTimeout {
		t.Fatalf("low RTT timeout should stay base, got %v", got)
	}
	if got := AdaptiveReassemblyTimeout(P2PReassemblyTimeout, 30, true); got != 240*time.Millisecond {
		t.Fatalf("expected P2P RTT=30ms timeout 240ms, got %v", got)
	}
	if got := AdaptiveReassemblyTimeout(WhisperReassemblyTimeout, 100, true); got != 450*time.Millisecond {
		t.Fatalf("expected RTT=100ms timeout 450ms, got %v", got)
	}
	if got := AdaptiveReassemblyTimeout(WhisperReassemblyTimeout, 300, true); got != 900*time.Millisecond {
		t.Fatalf("expected RTT=300ms timeout clamped 900ms, got %v", got)
	}
}

type sizedFakeEncoder struct {
	idrSize int
	pSize   int
	seq     atomic.Int64
}

func (e *sizedFakeEncoder) Info() EncoderInfo { return EncoderInfo{Name: "sized-fake", Hardware: false} }
func (e *sizedFakeEncoder) Encode(_ *NV12Frame, forceIDR bool) (*EncodedPacket, error) {
	n := e.pSize
	if forceIDR {
		n = e.idrSize
	}
	data := make([]byte, n)
	data[3] = 1
	if forceIDR {
		data[4] = 0x65
	} else {
		data[4] = 0x41
	}
	binary.BigEndian.PutUint32(data[5:9], uint32(e.seq.Add(1)))
	return &EncodedPacket{Data: data, IsKeyFrame: forceIDR, HasParamSets: forceIDR}, nil
}
func (e *sizedFakeEncoder) SetBitrate(int) error { return nil }
func (e *sizedFakeEncoder) Close() error         { return nil }

type recordingTransport struct {
	mu      sync.Mutex
	maxP    int
	path    TransportPathKind
	onSend  func(targets []protocol.ClientId, frame []byte)
	sentLog []struct {
		targets []protocol.ClientId
		frame   []byte
	}
}

func (t *recordingTransport) PeerInfo(id protocol.ClientId) (PeerTransportInfo, bool) {
	return PeerTransportInfo{ClientID: id, Path: t.path, MaxPayload: t.maxP}, true
}
func (t *recordingTransport) SendToTargets(targets []protocol.ClientId, frame []byte) error {
	if len(targets) == 0 {
		return nil
	}
	cpTargets := append([]protocol.ClientId(nil), targets...)
	cpFrame := append([]byte(nil), frame...)
	t.mu.Lock()
	t.sentLog = append(t.sentLog, struct {
		targets []protocol.ClientId
		frame   []byte
	}{targets: cpTargets, frame: cpFrame})
	fn := t.onSend
	t.mu.Unlock()
	if fn != nil {
		fn(cpTargets, cpFrame)
	}
	return nil
}
func (t *recordingTransport) OnPathChanged(func(protocol.ClientId, TransportPathKind)) func() {
	return func() {}
}
func (t *recordingTransport) Close() error { return nil }

type rttFakeHost struct {
	fakeHost
	rttMs int
}

func (h *rttFakeHost) PingRTTMs() int { return h.rttMs }

type lossyLink struct {
	mu       sync.Mutex
	closed   bool
	rng      *rand.Rand
	dropProb float64
	minDelay time.Duration
	maxDelay time.Duration
	timers   []*time.Timer
	dropped  atomic.Int64
	passed   atomic.Int64
}

func (l *lossyLink) forward(dst func([]byte, time.Time), pkt []byte) {
	cp := append([]byte(nil), pkt...)
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	if l.dropProb > 0 && l.rng.Float64() < l.dropProb {
		l.dropped.Add(1)
		l.mu.Unlock()
		return
	}
	delay := l.minDelay
	if l.maxDelay > l.minDelay {
		delay += time.Duration(l.rng.Int63n(int64(l.maxDelay - l.minDelay)))
	}
	l.passed.Add(1)
	if delay <= 0 {
		l.mu.Unlock()
		go dst(cp, time.Now())
		return
	}
	tm := time.AfterFunc(delay, func() {
		l.mu.Lock()
		closed := l.closed
		l.mu.Unlock()
		if !closed {
			dst(cp, time.Now())
		}
	})
	l.timers = append(l.timers, tm)
	l.mu.Unlock()
}

func (l *lossyLink) close() {
	l.mu.Lock()
	l.closed = true
	for _, tm := range l.timers {
		tm.Stop()
	}
	l.timers = nil
	l.mu.Unlock()
}

func runSimulatedPairTest(t *testing.T, dropProb float64, totalFrames int, frameGap time.Duration) (decoded int64, idrReqs int64, nackA, nackB NACKStats, txA, rxB uint64) {
	t.Helper()
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidA, uidB := protocol.Uid(uidAStr), protocol.Uid(uidBStr)
	var sharedKey [32]byte
	for i := range sharedKey {
		sharedKey[i] = byte(i + 31)
	}

	var mgrA, mgrB *Manager
	var capA *fakeCapturer
	var framesB atomic.Int64
	var reqIDRs atomic.Int64

	linkAB := &lossyLink{
		rng:      rand.New(rand.NewSource(20261230)),
		dropProb: dropProb,
		minDelay: 12 * time.Millisecond,
		maxDelay: 18 * time.Millisecond,
	}
	linkBA := &lossyLink{
		rng:      rand.New(rand.NewSource(20261231)),
		dropProb: dropProb,
		minDelay: 12 * time.Millisecond,
		maxDelay: 18 * time.Millisecond,
	}
	defer linkAB.close()
	defer linkBA.close()

	trA := &recordingTransport{
		maxP: 476,
		path: PathWhisperStandard,
		onSend: func(targets []protocol.ClientId, frame []byte) {
			for _, id := range targets {
				if id == 2 && mgrB != nil {
					linkAB.forward(func(pkt []byte, at time.Time) {
						mgrB.ConsumeWVS1Frame(1, pkt, at)
					}, frame)
				}
			}
		},
	}
	trB := &recordingTransport{
		maxP: 476,
		path: PathWhisperStandard,
		onSend: func(targets []protocol.ClientId, frame []byte) {
			for _, id := range targets {
				if id == 1 && mgrA != nil {
					linkBA.forward(func(pkt []byte, at time.Time) {
						mgrA.ConsumeWVS1Frame(2, pkt, at)
					}, frame)
				}
			}
		},
	}

	cryptoA := &fakeCrypto{cid: 10, sid: "sim", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{2: uidB}}
	cryptoB := &fakeCrypto{cid: 10, sid: "sim", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}

	hostA := &rttFakeHost{
		fakeHost: fakeHost{
			id: idA, cid: 10, ownID: 1, ownUID: uidA,
			peers: map[protocol.ClientId]protocol.Uid{2: uidB},
			sendFn: func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
				if mgrB != nil {
					inv := protocol.ClientId(1)
					u := uidA
					mgrB.HandlePluginCommand(context.Background(), name, data, &inv, &u)
				}
			},
		},
		rttMs: 30,
	}
	hostB := &rttFakeHost{
		fakeHost: fakeHost{
			id: idB, cid: 10, ownID: 2, ownUID: uidB,
			peers: map[protocol.ClientId]protocol.Uid{1: uidA},
			sendFn: func(name, data string, _ protocol.PluginTargetMode, _ *protocol.ClientId) {
				if msg, err := DecodeControlMessage(data); err == nil && msg.Op == OpReqIDR {
					reqIDRs.Add(1)
				}
				if mgrA != nil {
					inv := protocol.ClientId(2)
					u := uidB
					mgrA.HandlePluginCommand(context.Background(), name, data, &inv, &u)
				}
			},
		},
		rttMs: 30,
	}

	mgrA = NewManager(Config{
		Host: hostA, Crypto: cryptoA, Transport: trA,
		Factory: CodecFactory{
			StartCap: func(context.Context, bool, uint64, int, bool) (Capturer, error) {
				capA = &fakeCapturer{ch: make(chan CapturedFrame, 8)}
				return capA, nil
			},
			NewEncoder: func(EncoderConfig) (Encoder, error) {
				// ~3.2KB IDR (8 frags), ~1.2KB P-frame (3 frags) over 436B Whisper chunks.
				return &sizedFakeEncoder{idrSize: 3200, pSize: 1200}, nil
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
		OnFrame: func(YUVFrameEvent) { framesB.Add(1) },
	})
	defer func() {
		linkAB.close()
		linkBA.close()
		mgrB.Close()
		mgrA.Close()
	}()

	if err := mgrA.StartShare(context.Background(), 1, false, PresetLow, false); err != nil {
		t.Fatalf("StartShare: %v", err)
	}
	if err := mgrB.StartWatch(context.Background(), 1); err != nil {
		t.Fatalf("StartWatch: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 128, 72))
	for i := 0; i < totalFrames; i++ {
		capA.ch <- CapturedFrame{Image: img}
		time.Sleep(frameGap)
	}
	time.Sleep(450 * time.Millisecond)

	// Print detailed stats on simulated run for diagnosis.
	ls := mgrB.Status().LossStats
	t.Logf("  lossStats: completed=%d dropped=%d isolated=%d burst=%d awaiting=%v lastSeq=%d linkAB(pass=%d drop=%d) linkBA(pass=%d drop=%d)",
		ls.FramesCompleted, ls.FramesDropped, ls.IsolatedLossEvents, ls.BurstLossEvents, ls.AwaitingIDR, ls.LastFrameSeq,
		linkAB.passed.Load(), linkAB.dropped.Load(), linkBA.passed.Load(), linkBA.dropped.Load())
	return framesB.Load(), reqIDRs.Load(), mgrA.NACKStats(), mgrB.NACKStats(), mgrA.Status().TXPackets, mgrB.Status().RXPackets
}

func TestManagerNACKZeroLossAndThirtyPercentLoss(t *testing.T) {
	t.Run("ZeroLoss", func(t *testing.T) {
		const total = 18
		decoded, idrReqs, nackA, nackB, txA, rxB := runSimulatedPairTest(t, 0.0, total, 90*time.Millisecond)
		t.Logf("0%% loss: decoded=%d/%d idrReqs=%d txA=%d rxB=%d nackSent=%d rtxSent=%d",
			decoded, total, idrReqs, txA, rxB, nackB.NACKSent, nackA.RTXSentPackets)
		if nackB.NACKSent != 0 || nackA.RTXSentPackets != 0 {
			t.Fatalf("expected 0 NACK / 0 RTX at 0%% loss, got nackSent=%d rtxSent=%d", nackB.NACKSent, nackA.RTXSentPackets)
		}
		if decoded < total-1 {
			t.Fatalf("expected near-complete delivery at 0%% loss, got %d/%d", decoded, total)
		}
	})

	t.Run("ThirtyPercentBidirectionalLoss", func(t *testing.T) {
		const total = 45
		decoded, idrReqs, nackA, nackB, txA, rxB := runSimulatedPairTest(t, 0.30, total, 95*time.Millisecond)
		deliveryPct := float64(decoded) * 100.0 / float64(total)
		t.Logf("30%% bidir loss (~30ms RTT): decoded=%d/%d (%.1f%%) idrReqs=%d txA=%d rxB=%d nackSent=%d nackRecv=%d rtxSent=%d rtxRateDrop=%d",
			decoded, total, deliveryPct, idrReqs, txA, rxB, nackB.NACKSent, nackA.NACKRecv, nackA.RTXSentPackets, nackA.RTXRateDropped)
		if nackB.NACKSent == 0 || nackA.RTXSentPackets == 0 {
			t.Fatalf("expected active NACK/RTX under 30%% loss, got nackSent=%d rtxSent=%d", nackB.NACKSent, nackA.RTXSentPackets)
		}
		if decoded < total/2 {
			t.Fatalf("expected >=50%% frames recovered under 30%% loss with NACK, got %d/%d (%.1f%%)", decoded, total, deliveryPct)
		}
	})
}

func TestManagerNACKSecurityAndRateLimit(t *testing.T) {
	idA, _ := ts3crypto.GenerateIdentity(0)
	idB, _ := ts3crypto.GenerateIdentity(0)
	idC, _ := ts3crypto.GenerateIdentity(0)
	uidAStr, _ := idA.UID()
	uidBStr, _ := idB.UID()
	uidCStr, _ := idC.UID()
	uidA, uidB, uidC := protocol.Uid(uidAStr), protocol.Uid(uidBStr), protocol.Uid(uidCStr)
	var sharedKey [32]byte
	for i := range sharedKey {
		sharedKey[i] = byte(i + 55)
	}

	cryptoA := &fakeCrypto{cid: 10, sid: "sec", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{2: uidB, 3: uidC}}
	cryptoB := &fakeCrypto{cid: 10, sid: "sec", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}
	cryptoC := &fakeCrypto{cid: 10, sid: "sec", epoch: 1, key: sharedKey, keys: map[protocol.ClientId]protocol.Uid{1: uidA}}
	cipherB := NewGroupSessionCipher(cryptoB)
	cipherC := NewGroupSessionCipher(cryptoC)

	trA := &recordingTransport{maxP: 476, path: PathWhisperStandard}
	hostA := &fakeHost{
		id: idA, cid: 10, ownID: 1, ownUID: uidA,
		peers: map[protocol.ClientId]protocol.Uid{2: uidB, 3: uidC},
	}

	var capA *fakeCapturer
	mgrA := NewManager(Config{
		Host: hostA, Crypto: cryptoA, Transport: trA,
		Factory: CodecFactory{
			StartCap: func(context.Context, bool, uint64, int, bool) (Capturer, error) {
				capA = &fakeCapturer{ch: make(chan CapturedFrame, 4)}
				return capA, nil
			},
			NewEncoder: func(EncoderConfig) (Encoder, error) {
				// Large IDR (24KB -> ~56 fragments) to test rate limiter burst cap.
				return &sizedFakeEncoder{idrSize: 24000, pSize: 2000}, nil
			},
		},
	})
	defer mgrA.Close()

	if err := mgrA.StartShare(context.Background(), 1, false, PresetLow, false); err != nil {
		t.Fatalf("StartShare: %v", err)
	}
	streamID := mgrA.Status().ShareStreamID

	// Helper to send signed watch_start/watch_stop.
	sendWatchOp := func(op string, id *ts3crypto.Identity, cid protocol.ClientId, uid protocol.Uid) {
		msg := ControlMessage{Op: op, SID: "sec", StreamID: streamID, TS: time.Now().UnixMilli()}
		omega, sig, _ := SignControlMessage(id, 10, uid, msg)
		msg.Omega, msg.Sig = omega, sig
		raw, _ := EncodeControlMessage(msg)
		inv := cid
		mgrA.HandlePluginCommand(context.Background(), PluginName, raw, &inv, &uid)
	}

	// Wait until at least minTX packets are sent and TX stays idle for quietFor
	// so async paceSendGroup/RTX workers finish before asserting zero extra TX.
	waitTXQuiescent := func(minTX uint64, quietFor, timeout time.Duration) uint64 {
		t.Helper()
		dl := time.Now().Add(timeout)
		last := mgrA.Status().TXPackets
		lastChange := time.Now()
		for time.Now().Before(dl) {
			cur := mgrA.Status().TXPackets
			if cur != last {
				last = cur
				lastChange = time.Now()
			} else if cur >= minTX && time.Since(lastChange) >= quietFor {
				return cur
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for quiescent TX >= %d (got %d)", minTX, mgrA.Status().TXPackets)
		return 0
	}

	// Only viewer 2 subscribes. Peer 3 is in-channel & established but NOT watching.
	sendWatchOp(OpWatchStart, idB, 2, uidB)
	capA.ch <- CapturedFrame{Image: image.NewRGBA(image.Rect(0, 0, 128, 72))}
	txBefore := waitTXQuiescent(50, 100*time.Millisecond, 2*time.Second)

	makeNACK := func(c *GroupSessionCipher, sid uint32, entries []NACKEntry) []byte {
		payload, err := EncodeNACKPayload(entries)
		if err != nil {
			t.Fatalf("EncodeNACKPayload: %v", err)
		}
		pkt, _, err := c.SealFragment(nil, WVS1Header{
			StreamID:  sid,
			FragIdx:   0,
			FragCnt:   1,
			MediaType: WVS1MediaNACK,
		}, payload)
		if err != nil {
			t.Fatalf("SealFragment: %v", err)
		}
		return pkt
	}

	// 1. Non-viewer peer 3 sends valid encrypted NACK -> must be dropped, 0 packets sent.
	mgrA.ConsumeWVS1Frame(3, makeNACK(cipherC, streamID, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 1}}), time.Now())
	time.Sleep(50 * time.Millisecond)
	if st := mgrA.NACKStats(); st.NACKDropped == 0 || st.RTXSentPackets != 0 || mgrA.Status().TXPackets != txBefore {
		t.Fatalf("expected non-viewer NACK dropped with 0 RTX: stats=%+v tx=%d->%d", st, txBefore, mgrA.Status().TXPackets)
	}

	// 2. Authorized viewer 2 sends NACK with wrong streamID -> must be dropped, 0 packets sent.
	mgrA.ConsumeWVS1Frame(2, makeNACK(cipherB, streamID+1, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 1}}), time.Now())
	time.Sleep(50 * time.Millisecond)
	if st := mgrA.NACKStats(); st.NACKDropped < 2 || st.RTXSentPackets != 0 {
		t.Fatalf("expected wrong streamID NACK dropped: stats=%+v", st)
	}

	// 3. Authorized viewer 2 sends malformed NACK -> dropped as malformed.
	badPkt, _, _ := cipherB.SealFragment(nil, WVS1Header{
		StreamID:  streamID,
		FragIdx:   0,
		FragCnt:   1,
		MediaType: WVS1MediaNACK,
	}, []byte{99, 1, 0, 0, 0, 1, 0, 0, 1})
	mgrA.ConsumeWVS1Frame(2, badPkt, time.Now())
	time.Sleep(30 * time.Millisecond)
	if st := mgrA.NACKStats(); st.NACKMalformed == 0 || st.RTXSentPackets != 0 {
		t.Fatalf("expected malformed NACK rejected: stats=%+v", st)
	}

	// Record original WVS1 seq of (frame 1, frag 0).
	trA.mu.Lock()
	var origSeq uint32
	for _, item := range trA.sentLog {
		if len(item.frame) >= WVS1AADSize {
			s := binary.BigEndian.Uint32(item.frame[10:14])
			if origSeq == 0 || s < origSeq {
				origSeq = s
			}
		}
	}
	trA.mu.Unlock()
	// 4. Add viewer 3 as active viewer too, wait for its join IDR to finish sending, then viewer 2 requests frag 0..1 -> unicast ONLY to [2]!
	txPreJoin := mgrA.Status().TXPackets
	sendWatchOp(OpWatchStart, idC, 3, uidC)
	waitTXQuiescent(txPreJoin+50, 100*time.Millisecond, 2*time.Second)
	trA.mu.Lock()
	baseLogLen := len(trA.sentLog)
	trA.mu.Unlock()
	mgrA.ConsumeWVS1Frame(2, makeNACK(cipherB, streamID, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 0b0011}}), time.Now())
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && mgrA.NACKStats().RTXSentPackets < 2 {
		time.Sleep(15 * time.Millisecond)
	}
	trA.mu.Lock()
	newItems := trA.sentLog[baseLogLen:]
	trA.mu.Unlock()
	if len(newItems) < 2 {
		t.Fatalf("expected 2 unicast RTX packets, got %d", len(newItems))
	}
	for _, item := range newItems {
		if len(item.targets) != 1 || item.targets[0] != 2 {
			t.Fatalf("expected RTX strictly unicast to viewer 2, got targets=%v", item.targets)
		}
		rtxSeq := binary.BigEndian.Uint32(item.frame[10:14])
		if rtxSeq <= origSeq {
			t.Fatalf("expected RTX to use fresh WVS1 seq > %d, got %d", origSeq, rtxSeq)
		}
	}

	// 5. Rate limiter enforcement: viewer 2 immediately requests 50 fragments -> capped by Whisper burst (24).
	bigReq := []NACKEntry{
		{FrameSeq: 1, BaseFrag: 2, Mask: 0xFFFF},
		{FrameSeq: 1, BaseFrag: 18, Mask: 0xFFFF},
		{FrameSeq: 1, BaseFrag: 34, Mask: 0xFFFF},
	}
	mgrA.ConsumeWVS1Frame(2, makeNACK(cipherB, streamID, bigReq), time.Now())
	time.Sleep(80 * time.Millisecond)
	st := mgrA.NACKStats()
	if st.RTXRateDropped == 0 {
		t.Fatalf("expected Whisper RTX rate limiter to drop excess burst, stats=%+v", st)
	}
	if st.RTXSentPackets > 28 {
		t.Fatalf("expected RTX burst capped near 24 (<=28 with tiny elapsed refill), got %d", st.RTXSentPackets)
	}

	// 6. Both viewers stop -> 0 viewers => cache cleared, 0 packets on further NACK.
	sendWatchOp(OpWatchStop, idB, 2, uidB)
	sendWatchOp(OpWatchStop, idC, 3, uidC)
	txAfterStop := waitTXQuiescent(mgrA.Status().TXPackets, 60*time.Millisecond, 1*time.Second)
	mgrA.ConsumeWVS1Frame(2, makeNACK(cipherB, streamID, []NACKEntry{{FrameSeq: 1, BaseFrag: 0, Mask: 1}}), time.Now())
	time.Sleep(50 * time.Millisecond)
	if mgrA.Status().TXPackets != txAfterStop {
		t.Fatalf("expected 0 packets sent with 0 viewers, tx=%d->%d", txAfterStop, mgrA.Status().TXPackets)
	}
}
