//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/protocol"
)

func TestProbeFrameRoundTripAndCorruptionDetection(t *testing.T) {
	frame, err := BuildProbeFrame(nil, 0x12345678, ProbeKindPassthrough, 4, 7, MaxDirectWhisperDataM1)
	if err != nil {
		t.Fatalf("BuildProbeFrame(480): %v", err)
	}
	if len(frame) != MaxDirectWhisperDataM1 {
		t.Fatalf("len=%d want %d", len(frame), MaxDirectWhisperDataM1)
	}
	payload := frame[ProbeHeaderSize:]
	for _, want := range []byte{0x00, 0xFF, '\n', '\r', '\\', ' '} {
		if !bytes.ContainsRune(payload, rune(want)) && bytes.IndexByte(payload, want) < 0 {
			t.Fatalf("expected binary marker byte 0x%02x in payload", want)
		}
	}

	hdr, ok := ParseProbeHeader(frame)
	if !ok {
		t.Fatal("ParseProbeHeader returned false")
	}
	if hdr.Kind != ProbeKindPassthrough || hdr.Codec != 4 || hdr.TotalLen != MaxDirectWhisperDataM1 || hdr.RunID != 0x12345678 || hdr.Seq != 7 {
		t.Fatalf("unexpected header: %+v", hdr)
	}
	if mm, ok := VerifyProbeFrame(frame, hdr, nil); !ok {
		t.Fatalf("VerifyProbeFrame failed on valid frame: %s", mm)
	}

	// Minimum 26B frame (matches WVL1 empty ping wire size).
	minFrame, err := BuildProbeFrame(nil, 1, ProbeKindMinFrame, 5, 0, MinProbeFrameSize)
	if err != nil {
		t.Fatalf("BuildProbeFrame(26): %v", err)
	}
	if minHdr, ok := ParseProbeHeader(minFrame); !ok {
		t.Fatal("ParseProbeHeader(26) failed")
	} else if _, ok := VerifyProbeFrame(minFrame, minHdr, nil); !ok {
		t.Fatal("VerifyProbeFrame(26) failed")
	}

	// Byte mutation at offset 123.
	corrupt := append([]byte(nil), frame...)
	corrupt[123] ^= 0xAA
	mm, ok := VerifyProbeFrame(corrupt, hdr, nil)
	if ok || mm.Reason != "byte_mismatch" || mm.Offset != 123 || mm.WantByte != frame[123] || mm.GotByte != corrupt[123] {
		t.Fatalf("unexpected mismatch report: ok=%v mm=%+v", ok, mm)
	}

	// Truncation detection.
	mm, ok = VerifyProbeFrame(frame[:400], hdr, nil)
	if ok || mm.Reason != "length" || mm.WantLen != 480 || mm.GotLen != 400 {
		t.Fatalf("unexpected length mismatch: ok=%v mm=%+v", ok, mm)
	}

	// Bad magic and oversized builds rejected.
	bad := append([]byte(nil), frame...)
	bad[0] = 'X'
	if _, ok := ParseProbeHeader(bad); ok {
		t.Fatal("expected bad magic rejected")
	}
	if _, err := BuildProbeFrame(nil, 1, ProbeKindPassthrough, 4, 0, MaxDirectWhisperDataM1+1); err == nil {
		t.Fatal("expected oversized frame error")
	}
}

func TestBuildPluginCmdJSONExactSizes(t *testing.T) {
	for _, sz := range []int{256, 512, 1024, 1200} {
		s, err := BuildPluginCmdJSON(0xdeadbeef, "probe", 1, sz)
		if err != nil {
			t.Fatalf("BuildPluginCmdJSON(%d): %v", sz, err)
		}
		if len(s) != sz {
			t.Fatalf("size mismatch: got %d want %d", len(s), sz)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(s), &obj); err != nil {
			t.Fatalf("invalid JSON for size %d: %v", sz, err)
		}
	}
}

type fakeProbeHub struct {
	mu           sync.Mutex
	endpoints    map[protocol.ClientId]*fakeProbeEndpoint
	dropCodec    map[uint8]bool
	corruptSeq   map[uint32]bool
	rewriteCodec map[uint8]uint8
	floodAfter   int
	pluginSent   int
	dropEveryN   int
	whisperSent  int
}

type fakeProbeEndpoint struct {
	hub   *fakeProbeHub
	id    protocol.ClientId
	uid   protocol.Uid
	ch    ProbeChannelInfo
	pcCh  chan PluginCmdMsg
	mu    sync.Mutex
	wRecv func(WhisperRx)
}

func newFakePair() (*fakeProbeHub, *fakeProbeEndpoint, *fakeProbeEndpoint) {
	hub := &fakeProbeHub{
		endpoints:    make(map[protocol.ClientId]*fakeProbeEndpoint),
		dropCodec:    make(map[uint8]bool),
		corruptSeq:   make(map[uint32]bool),
		rewriteCodec: make(map[uint8]uint8),
	}
	ch := ProbeChannelInfo{ID: 7, Name: "lab", Codec: 4, CodecName: "OpusVoice", Quality: 6, Encrypted: true}
	tx := &fakeProbeEndpoint{hub: hub, id: 1, uid: "uid-tx", ch: ch, pcCh: make(chan PluginCmdMsg, 64)}
	rx := &fakeProbeEndpoint{hub: hub, id: 2, uid: "uid-rx", ch: ch, pcCh: make(chan PluginCmdMsg, 64)}
	hub.endpoints[1] = tx
	hub.endpoints[2] = rx
	return hub, tx, rx
}

func (e *fakeProbeEndpoint) OwnClientID() protocol.ClientId       { return e.id }
func (e *fakeProbeEndpoint) OwnUID() protocol.Uid                 { return e.uid }
func (e *fakeProbeEndpoint) ChannelInfo() ProbeChannelInfo        { return e.ch }
func (e *fakeProbeEndpoint) PingRTT() time.Duration               { return 12 * time.Millisecond }
func (e *fakeProbeEndpoint) PluginCmdEvents() <-chan PluginCmdMsg { return e.pcCh }
func (e *fakeProbeEndpoint) SetWhisperReceiver(fn func(WhisperRx)) {
	e.mu.Lock()
	e.wRecv = fn
	e.mu.Unlock()
}

func (e *fakeProbeEndpoint) SendPluginCmd(_ context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	e.hub.mu.Lock()
	e.hub.pluginSent++
	if e.hub.floodAfter > 0 && e.hub.pluginSent > e.hub.floodAfter {
		e.hub.mu.Unlock()
		return &protocol.TS3Error{Code: protocol.ErrClientIsFlooding, ExtraMessage: "retry in 1500 ms"}
	}
	id := e.id
	uid := e.uid
	msg := PluginCmdMsg{
		Name:       name,
		Data:       data,
		InvokerID:  &id,
		InvokerUID: &uid,
		ReceivedAt: time.Now(),
	}
	var targets []*fakeProbeEndpoint
	if target == protocol.PluginTargetModeClient && targetClientID != nil {
		if dst := e.hub.endpoints[*targetClientID]; dst != nil {
			targets = append(targets, dst)
		}
	} else {
		for _, dst := range e.hub.endpoints {
			targets = append(targets, dst)
		}
	}
	e.hub.mu.Unlock()
	for _, dst := range targets {
		select {
		case dst.pcCh <- msg:
		default:
		}
	}
	return nil
}

func (e *fakeProbeEndpoint) SendWhisper(codec uint8, targetClientID protocol.ClientId, data []byte, encrypted bool) error {
	e.hub.mu.Lock()
	e.hub.whisperSent++
	if e.hub.dropCodec[codec] {
		e.hub.mu.Unlock()
		return nil
	}
	if e.hub.dropEveryN > 0 && e.hub.whisperSent%e.hub.dropEveryN == 0 {
		e.hub.mu.Unlock()
		return nil
	}
	outCodec := codec
	if rw, ok := e.hub.rewriteCodec[codec]; ok {
		outCodec = rw
	}
	cp := append([]byte(nil), data...)
	if hdr, ok := ParseProbeHeader(cp); ok && e.hub.corruptSeq[hdr.Seq] {
		if len(cp) > ProbeHeaderSize+10 {
			cp[ProbeHeaderSize+10] ^= 0xFF
		}
	}
	dst := e.hub.endpoints[targetClientID]
	e.hub.mu.Unlock()
	if dst == nil {
		return nil
	}
	dst.mu.Lock()
	fn := dst.wRecv
	dst.mu.Unlock()
	if fn != nil {
		fn(WhisperRx{
			FromClientID: e.id,
			Codec:        outCodec,
			Data:         cp,
			Encrypted:    encrypted,
			ReceivedAt:   time.Now(),
			IsEOS:        len(cp) == 0,
		})
	}
	return nil
}

func TestRunPhase0ProbeCleanGo(t *testing.T) {
	_, tx, rx := newFakePair()
	cfg := ProbeConfig{
		RunID:            0x11223344,
		PluginSizes:      []int{256, 1024},
		PluginSpacing:    5 * time.Millisecond,
		PluginBurst:      4,
		PluginWait:       500 * time.Millisecond,
		PassthroughCount: 5,
		PassthroughSize:  MaxDirectWhisperDataM1,
		MinFrameCount:    3,
		Codecs:           []uint8{4, 5, 6, 255},
		CodecPackets:     3,
		CodecFrameSize:   MaxDirectWhisperDataM1,
		Rates:            []int{50, 100},
		RateDuration:     200 * time.Millisecond,
		RateFrameSize:    MaxDirectWhisperDataM1,
		RateCooldown:     20 * time.Millisecond,
		SettleWait:       200 * time.Millisecond,
	}

	report, err := RunPhase0Probe(context.Background(), tx, rx, cfg)
	if err != nil {
		t.Fatalf("RunPhase0Probe: %v", err)
	}
	if report.Verdict != "GO_WHISPER" {
		t.Fatalf("expected GO_WHISPER, got %s\n%s", report.Verdict, FormatProbeReport(report))
	}
	if len(report.Passthrough) != 2 || report.Passthrough[0].Exact != 5 || report.Passthrough[1].Exact != 3 {
		t.Fatalf("unexpected passthrough results: %+v", report.Passthrough)
	}
	// Check CurrentChannel(0) sender echo detection worked.
	sawEcho := false
	for _, s := range report.PluginCmd.Sizes {
		if s.TargetMode == protocol.PluginTargetModeCurrentChannel && s.SenderEcho {
			sawEcho = true
		}
	}
	if !sawEcho {
		t.Fatal("expected SenderEcho=true for CurrentChannel(0) in fake hub")
	}
	out := FormatProbeReport(report)
	if !strings.Contains(out, "GO_WHISPER") || !strings.Contains(out, "480B_binary_null") {
		t.Fatalf("unexpected report output:\n%s", out)
	}
}

func TestRunPhase0ProbeDetectsFaults(t *testing.T) {
	hub, tx, rx := newFakePair()
	hub.dropCodec[255] = true
	hub.rewriteCodec[6] = 4
	hub.corruptSeq[2] = true
	hub.floodAfter = 5

	cfg := ProbeConfig{
		RunID:            0xAABBCCDD,
		PluginSizes:      []int{256, 1024},
		PluginSpacing:    5 * time.Millisecond,
		PluginBurst:      4,
		PluginWait:       300 * time.Millisecond,
		PassthroughCount: 4,
		PassthroughSize:  MaxDirectWhisperDataM1,
		MinFrameCount:    2,
		Codecs:           []uint8{4, 6, 255},
		CodecPackets:     2,
		CodecFrameSize:   128,
		SkipRates:        true,
		SettleWait:       150 * time.Millisecond,
	}

	report, err := RunPhase0Probe(context.Background(), tx, rx, cfg)
	if err != nil {
		t.Fatalf("RunPhase0Probe: %v", err)
	}
	if report.Verdict != "NO_GO_WHISPER_PIVOT_RELAY" {
		t.Fatalf("expected NO_GO_WHISPER_PIVOT_RELAY, got %s\n%s", report.Verdict, FormatProbeReport(report))
	}
	if report.Passthrough[0].Corrupt == 0 || report.Passthrough[0].FirstMismatch == nil {
		t.Fatalf("expected passthrough corruption detected: %+v", report.Passthrough[0])
	}
	if report.PluginCmd.Burst == nil || report.PluginCmd.Burst.Flood524 == 0 {
		t.Fatalf("expected flood 524 counted in burst: %+v", report.PluginCmd.Burst)
	}
	statuses := map[uint8]string{}
	for _, c := range report.CodecMatrix {
		statuses[c.Codec] = c.Status
	}
	if statuses[6] != "REWRITTEN" || statuses[255] != "DROPPED" {
		t.Fatalf("unexpected codec statuses: %+v", statuses)
	}
}

func TestEvaluateProbeVerdictMinorMinFrameDropIsWarnNotNoGo(t *testing.T) {
	r := &ProbeReport{
		PluginCmd: &PluginCmdProbeReport{
			Sizes: []PluginCmdSizeResult{
				{SizeBytes: 1024, Received: true, ExactMatch: true, InvokerIDOK: true, InvokerUIDOK: true},
			},
		},
		Passthrough: []PassthroughResult{
			{Label: "480B_binary_null", Sent: 20, Received: 20, Exact: 20},
			{Label: "26B_min_frame", Sent: 5, Received: 3, Exact: 3, Corrupt: 0, UnexpectedEOS: 0},
		},
		RateLadder: []RateTierResult{
			{TargetPPS: 50, LossPct: 1.3, HealthCmdOK: true},
			{TargetPPS: 100, LossPct: 0.0, HealthCmdOK: true},
		},
	}
	verdict, notes := evaluateProbeVerdict(r)
	if verdict != "GO_WHISPER" {
		t.Fatalf("expected GO_WHISPER on minor 26B UDP drop, got %s notes=%v", verdict, notes)
	}
	if len(notes) == 0 || !strings.Contains(notes[0], "minor UDP drop") {
		t.Fatalf("expected warning note for minor drop, got %v", notes)
	}
}
