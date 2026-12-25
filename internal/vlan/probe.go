//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/protocol"
)

const (
	// ProbePluginName is the TS3 plugincmd channel name used by the Phase 0 probe.
	ProbePluginName = "wespeak.vlan.v1"

	// ProbeMagic identifies Phase 0 black-box probe whisper payloads (distinct from WVL1).
	ProbeMagic = "WVP0"

	// ProbeHeaderSize is the fixed Big-Endian header length of a WVP0 frame:
	// Magic(4) + Kind(1) + Codec(1) + TotalLen(2) + RunID(4) + Seq(4).
	ProbeHeaderSize = 16

	// MaxDirectWhisperDataM1 is the maximum VoiceWhisper(NP=0) Data bytes for a single target (487 - 7).
	MaxDirectWhisperDataM1 = 480

	// MinProbeFrameSize matches the minimum WVL1 frame size (10B AAD + 16B GCM tag = 26B).
	MinProbeFrameSize = 26
)

// ProbeKind identifies which Phase 0 subtest generated a WVP0 frame.
type ProbeKind uint8

const (
	ProbeKindPassthrough ProbeKind = 1
	ProbeKindMinFrame    ProbeKind = 2
	ProbeKindCodecMatrix ProbeKind = 3
	ProbeKindRateLadder  ProbeKind = 4
)

func (k ProbeKind) String() string {
	switch k {
	case ProbeKindPassthrough:
		return "passthrough"
	case ProbeKindMinFrame:
		return "min_frame"
	case ProbeKindCodecMatrix:
		return "codec_matrix"
	case ProbeKindRateLadder:
		return "rate_ladder"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(k))
	}
}

// ProbeHeader holds the decoded 16-byte Big-Endian WVP0 header.
type ProbeHeader struct {
	Kind     ProbeKind
	Codec    uint8
	TotalLen uint16
	RunID    uint32
	Seq      uint32
}

// ProbeMismatch describes the first byte-level discrepancy in a received WVP0 frame.
type ProbeMismatch struct {
	Reason   string `json:"reason"`
	WantLen  int    `json:"wantLen"`
	GotLen   int    `json:"gotLen"`
	Offset   int    `json:"offset"`
	WantByte uint8  `json:"wantByte,omitempty"`
	GotByte  uint8  `json:"gotByte,omitempty"`
}

func (m ProbeMismatch) String() string {
	if m.Reason == "length" {
		return fmt.Sprintf("len mismatch want=%d got=%d", m.WantLen, m.GotLen)
	}
	return fmt.Sprintf("%s at offset=%d want=0x%02x got=0x%02x (len=%d)", m.Reason, m.Offset, m.WantByte, m.GotByte, m.GotLen)
}

func splitMix64(x *uint64) uint64 {
	*x += 0x9e3779b97f4a7c15
	z := *x
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// FillProbePayload writes deterministic binary data containing explicit 0x00, 0xFF, \n, \r, \, and space bytes.
func FillProbePayload(dst []byte, runID uint32, kind ProbeKind, codec uint8, seq uint32) {
	seed := (uint64(runID) << 32) ^ uint64(seq) ^ (uint64(kind) << 56) ^ (uint64(codec) << 48)
	var i int
	for i+8 <= len(dst) {
		binary.LittleEndian.PutUint64(dst[i:i+8], splitMix64(&seed))
		i += 8
	}
	if i < len(dst) {
		var tail [8]byte
		binary.LittleEndian.PutUint64(tail[:], splitMix64(&seed))
		copy(dst[i:], tail[:len(dst)-i])
	}
	// Force binary/control bytes that string-based or C-string layers commonly corrupt or truncate.
	if len(dst) >= 6 {
		dst[0] = 0x00
		dst[1] = 0xFF
		dst[2] = '\n'
		dst[3] = '\r'
		dst[4] = '\\'
		dst[5] = ' '
	}
	if len(dst) >= 16 {
		dst[len(dst)/2] = 0x00
		dst[len(dst)-1] = 0x00
	}
}

// BuildProbeFrame encodes a deterministic WVP0 frame of exact totalLen bytes into dst (or allocates if cap is small).
func BuildProbeFrame(dst []byte, runID uint32, kind ProbeKind, codec uint8, seq uint32, totalLen int) ([]byte, error) {
	if totalLen < ProbeHeaderSize {
		return nil, fmt.Errorf("vlan/probe: frame size %d < header %d", totalLen, ProbeHeaderSize)
	}
	if totalLen > MaxDirectWhisperDataM1 {
		return nil, fmt.Errorf("vlan/probe: frame size %d > max direct whisper %d", totalLen, MaxDirectWhisperDataM1)
	}
	if cap(dst) < totalLen {
		dst = make([]byte, totalLen)
	} else {
		dst = dst[:totalLen]
	}
	copy(dst[0:4], ProbeMagic)
	dst[4] = byte(kind)
	dst[5] = codec
	binary.BigEndian.PutUint16(dst[6:8], uint16(totalLen))
	binary.BigEndian.PutUint32(dst[8:12], runID)
	binary.BigEndian.PutUint32(dst[12:16], seq)
	FillProbePayload(dst[ProbeHeaderSize:totalLen], runID, kind, codec, seq)
	return dst, nil
}

// ParseProbeHeader parses the 16-byte WVP0 header without allocating.
func ParseProbeHeader(raw []byte) (ProbeHeader, bool) {
	if len(raw) < ProbeHeaderSize {
		return ProbeHeader{}, false
	}
	if raw[0] != 'W' || raw[1] != 'V' || raw[2] != 'P' || raw[3] != '0' {
		return ProbeHeader{}, false
	}
	return ProbeHeader{
		Kind:     ProbeKind(raw[4]),
		Codec:    raw[5],
		TotalLen: binary.BigEndian.Uint16(raw[6:8]),
		RunID:    binary.BigEndian.Uint32(raw[8:12]),
		Seq:      binary.BigEndian.Uint32(raw[12:16]),
	}, true
}

// VerifyProbeFrame checks raw against the expected deterministic WVP0 frame for hdr.
func VerifyProbeFrame(raw []byte, hdr ProbeHeader, wantScratch []byte) (ProbeMismatch, bool) {
	wantLen := int(hdr.TotalLen)
	if wantLen < ProbeHeaderSize || wantLen > MaxDirectWhisperDataM1 {
		return ProbeMismatch{Reason: "invalid_declared_len", WantLen: ProbeHeaderSize, GotLen: len(raw)}, false
	}
	if len(raw) != wantLen {
		return ProbeMismatch{Reason: "length", WantLen: wantLen, GotLen: len(raw)}, false
	}
	if cap(wantScratch) < wantLen {
		wantScratch = make([]byte, wantLen)
	} else {
		wantScratch = wantScratch[:wantLen]
	}
	FillProbePayload(wantScratch[ProbeHeaderSize:wantLen], hdr.RunID, hdr.Kind, hdr.Codec, hdr.Seq)
	if !bytes.Equal(raw[ProbeHeaderSize:], wantScratch[ProbeHeaderSize:]) {
		for i := ProbeHeaderSize; i < wantLen; i++ {
			if raw[i] != wantScratch[i] {
				return ProbeMismatch{
					Reason:   "byte_mismatch",
					WantLen:  wantLen,
					GotLen:   len(raw),
					Offset:   i,
					WantByte: wantScratch[i],
					GotByte:  raw[i],
				}, false
			}
		}
	}
	return ProbeMismatch{}, true
}

type probePluginPayload struct {
	Op  string `json:"op"`
	Run string `json:"run"`
	Seq uint64 `json:"seq"`
	Pad string `json:"pad,omitempty"`
}

// BuildPluginCmdJSON constructs a valid JSON payload using base64.RawURLEncoding padding
// sized to exactly targetBytes (when targetBytes is at least the minimum envelope length).
func BuildPluginCmdJSON(runID uint32, op string, seq uint64, targetBytes int) (string, error) {
	msg := probePluginPayload{
		Op:  op,
		Run: fmt.Sprintf("%08x", runID),
		Seq: seq,
	}
	base, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	if targetBytes <= len(base) {
		return string(base), nil
	}
	// Adding ,"pad":"..." adds 9 overhead bytes (`,"pad":""`).
	padLen := targetBytes - len(base) - 9
	if padLen < 0 {
		padLen = 0
	}
	rawLen := (padLen * 3) / 4
	if rawLen < 0 {
		rawLen = 0
	}
	raw := make([]byte, rawLen+4)
	var seed uint64 = (uint64(runID) << 32) ^ seq ^ 0x50524f4245
	for i := 0; i < len(raw); i++ {
		raw[i] = byte(splitMix64(&seed))
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	if len(encoded) > padLen {
		encoded = encoded[:padLen]
	}
	msg.Pad = encoded
	out, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	// Trim or pad by 1 character if rawLen rounding left us short/long.
	for len(out) < targetBytes {
		msg.Pad += "A"
		out, err = json.Marshal(msg)
		if err != nil {
			return "", err
		}
	}
	if len(out) > targetBytes && len(msg.Pad) > 0 {
		excess := len(out) - targetBytes
		if excess <= len(msg.Pad) {
			msg.Pad = msg.Pad[:len(msg.Pad)-excess]
			out, err = json.Marshal(msg)
			if err != nil {
				return "", err
			}
		}
	}
	return string(out), nil
}

// ProbeChannelInfo summarizes the channel where the probe runs.
type ProbeChannelInfo struct {
	ID        protocol.ChannelId `json:"id"`
	Name      string             `json:"name"`
	Codec     uint8              `json:"codec"`
	CodecName string             `json:"codecName"`
	Quality   uint8              `json:"quality"`
	Encrypted bool               `json:"encrypted"`
}

// PluginCmdMsg is a normalized incoming notifyplugincmd event.
type PluginCmdMsg struct {
	Name        string
	Data        string
	InvokerID   *protocol.ClientId
	InvokerName *string
	InvokerUID  *protocol.Uid
	ReceivedAt  time.Time
}

// WhisperRx is a callback-scoped incoming VoiceWhisper packet delivered synchronously to ProbeEndpoint's receiver.
// Data MUST NOT be retained beyond the callback without copying.
type WhisperRx struct {
	FromClientID protocol.ClientId
	Codec        uint8
	Data         []byte
	Encrypted    bool
	ReceivedAt   time.Time
	IsEOS        bool
}

// ProbeEndpoint abstracts one TS3 client session for Phase 0 probing (decoupled from ts3client/client).
type ProbeEndpoint interface {
	OwnClientID() protocol.ClientId
	OwnUID() protocol.Uid
	ChannelInfo() ProbeChannelInfo
	PingRTT() time.Duration
	SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error
	PluginCmdEvents() <-chan PluginCmdMsg
	SendWhisper(codec uint8, targetClientID protocol.ClientId, data []byte, encrypted bool) error
	SetWhisperReceiver(fn func(WhisperRx))
}

// ProbeConfig configures the Phase 0 black-box probe suite.
type ProbeConfig struct {
	SkipPluginCmd   bool
	SkipPassthrough bool
	SkipCodecs      bool
	SkipRates       bool

	PluginSizes     []int
	PluginSpacing   time.Duration
	PluginBurst     int
	PluginWait      time.Duration

	PassthroughCount int
	PassthroughSize  int
	MinFrameCount    int

	Codecs         []uint8
	CodecPackets   int
	CodecFrameSize int

	Rates         []int
	RateDuration  time.Duration
	RateFrameSize int
	RateCodec     uint8 // 0 means use channel codec (fallback to CodecOpusVoice = 4)
	RateCooldown  time.Duration

	SettleWait time.Duration
	RunID      uint32 // 0 generates random non-zero ID
}

// DefaultProbeConfig returns the recommended Phase 0 probe parameters from EXPERIMENTAL_CHANNEL_VLAN.md.
func DefaultProbeConfig() ProbeConfig {
	return ProbeConfig{
		PluginSizes:      []int{256, 512, 1024, 1200},
		PluginSpacing:    350 * time.Millisecond,
		PluginBurst:      8,
		PluginWait:       2 * time.Second,
		PassthroughCount: 20,
		PassthroughSize:  MaxDirectWhisperDataM1,
		MinFrameCount:    5,
		Codecs:           []uint8{4, 5, 6, 254, 255},
		CodecPackets:     10,
		CodecFrameSize:   MaxDirectWhisperDataM1,
		Rates:            []int{50, 100, 250, 500},
		RateDuration:     3 * time.Second,
		RateFrameSize:    MaxDirectWhisperDataM1,
		RateCooldown:     1 * time.Second,
		SettleWait:       700 * time.Millisecond,
	}
}

func (c *ProbeConfig) normalize() {
	def := DefaultProbeConfig()
	if len(c.PluginSizes) == 0 && !c.SkipPluginCmd {
		c.PluginSizes = def.PluginSizes
	}
	if c.PluginSpacing <= 0 {
		c.PluginSpacing = def.PluginSpacing
	}
	if c.PluginBurst < 0 {
		c.PluginBurst = 0
	}
	if c.PluginWait <= 0 {
		c.PluginWait = def.PluginWait
	}
	if c.PassthroughCount <= 0 {
		c.PassthroughCount = def.PassthroughCount
	}
	if c.PassthroughSize <= 0 {
		c.PassthroughSize = def.PassthroughSize
	}
	if c.MinFrameCount <= 0 {
		c.MinFrameCount = def.MinFrameCount
	}
	if len(c.Codecs) == 0 && !c.SkipCodecs {
		c.Codecs = def.Codecs
	}
	if c.CodecPackets <= 0 {
		c.CodecPackets = def.CodecPackets
	}
	if c.CodecFrameSize <= 0 {
		c.CodecFrameSize = def.CodecFrameSize
	}
	if len(c.Rates) == 0 && !c.SkipRates {
		c.Rates = def.Rates
	}
	if c.RateDuration <= 0 {
		c.RateDuration = def.RateDuration
	}
	if c.RateFrameSize <= 0 {
		c.RateFrameSize = def.RateFrameSize
	}
	if c.RateCooldown <= 0 {
		c.RateCooldown = def.RateCooldown
	}
	if c.SettleWait <= 0 {
		c.SettleWait = def.SettleWait
	}
	if c.RunID == 0 {
		var b [4]byte
		_, _ = rand.Read(b[:])
		c.RunID = binary.BigEndian.Uint32(b[:])
		if c.RunID == 0 {
			c.RunID = 0x57565030
		}
	}
}

// Validate checks probe configuration bounds before connecting/sending.
func (c ProbeConfig) Validate() error {
	if !c.SkipPassthrough {
		sz := c.PassthroughSize
		if sz == 0 {
			sz = MaxDirectWhisperDataM1
		}
		if sz < ProbeHeaderSize || sz > MaxDirectWhisperDataM1 {
			return fmt.Errorf("vlan/probe: passthrough size %d out of [%d, %d]", sz, ProbeHeaderSize, MaxDirectWhisperDataM1)
		}
	}
	if !c.SkipCodecs {
		sz := c.CodecFrameSize
		if sz == 0 {
			sz = MaxDirectWhisperDataM1
		}
		if sz < ProbeHeaderSize || sz > MaxDirectWhisperDataM1 {
			return fmt.Errorf("vlan/probe: codec frame size %d out of [%d, %d]", sz, ProbeHeaderSize, MaxDirectWhisperDataM1)
		}
	}
	if !c.SkipRates {
		sz := c.RateFrameSize
		if sz == 0 {
			sz = MaxDirectWhisperDataM1
		}
		if sz < ProbeHeaderSize || sz > MaxDirectWhisperDataM1 {
			return fmt.Errorf("vlan/probe: rate frame size %d out of [%d, %d]", sz, ProbeHeaderSize, MaxDirectWhisperDataM1)
		}
		for _, r := range c.Rates {
			if r <= 0 || r > 5000 {
				return fmt.Errorf("vlan/probe: rate %d pps out of [1, 5000]", r)
			}
		}
	}
	return nil
}

// PluginCmdSizeResult captures one plugincmd size/targetmode probe.
type PluginCmdSizeResult struct {
	TargetMode     protocol.PluginTargetMode `json:"targetMode"`
	TargetModeName string                    `json:"targetModeName"`
	SizeBytes      int                       `json:"sizeBytes"`
	SendErr        string                    `json:"sendErr,omitempty"`
	FloodLimited   bool                      `json:"floodLimited,omitempty"`
	FloodRetryMs   int64                     `json:"floodRetryMs,omitempty"`
	Received       bool                      `json:"received"`
	ExactMatch     bool                      `json:"exactMatch"`
	GotBytes       int                       `json:"gotBytes,omitempty"`
	InvokerIDOK    bool                      `json:"invokerIdOk"`
	InvokerUIDOK   bool                      `json:"invokerUidOk"`
	SenderEcho     bool                      `json:"senderEcho,omitempty"`
	LatencyMs      float64                   `json:"latencyMs,omitempty"`
}

// PluginCmdBurstResult captures rapid-fire plugincmd antiflood behavior.
type PluginCmdBurstResult struct {
	SizeBytes    int   `json:"sizeBytes"`
	Attempted    int   `json:"attempted"`
	SentOK       int   `json:"sentOk"`
	Flood524     int   `json:"flood524"`
	OtherErrors  int   `json:"otherErrors"`
	Received     int   `json:"received"`
	ExactMatches int   `json:"exactMatches"`
	MaxRetryMs   int64 `json:"maxRetryMs,omitempty"`
	ElapsedMs    int64 `json:"elapsedMs"`
}

// PluginCmdProbeReport aggregates plugincmd probe results.
type PluginCmdProbeReport struct {
	Sizes []PluginCmdSizeResult `json:"sizes"`
	Burst *PluginCmdBurstResult `json:"burst,omitempty"`
}

// PassthroughResult captures binary passthrough fidelity for VoiceWhisper(NP=0).
type PassthroughResult struct {
	Label           string         `json:"label"`
	Codec           uint8          `json:"codec"`
	FrameSize       int            `json:"frameSize"`
	Sent            int            `json:"sent"`
	TxErrors        int            `json:"txErrors"`
	Received        int            `json:"received"`
	Exact           int            `json:"exact"`
	Corrupt         int            `json:"corrupt"`
	EncryptedRecv   int            `json:"encryptedRecv"`
	CodecPreserved  bool           `json:"codecPreserved"`
	SeenCodecs      []uint8        `json:"seenCodecs,omitempty"`
	UnexpectedEOS   uint64         `json:"unexpectedEos"`
	FirstMismatch   *ProbeMismatch `json:"firstMismatch,omitempty"`
	FirstTxErr      string         `json:"firstTxErr,omitempty"`
}

// CodecProbeResult captures acceptance for a single Codec byte.
type CodecProbeResult struct {
	Codec          uint8          `json:"codec"`
	CodecName      string         `json:"codecName"`
	FrameSize      int            `json:"frameSize"`
	Sent           int            `json:"sent"`
	TxErrors       int            `json:"txErrors"`
	Received       int            `json:"received"`
	Exact          int            `json:"exact"`
	Corrupt        int            `json:"corrupt"`
	LossPct        float64        `json:"lossPct"`
	SeenCodecs     []uint8        `json:"seenCodecs,omitempty"`
	CodecPreserved bool           `json:"codecPreserved"`
	Status         string         `json:"status"`
	FirstMismatch  *ProbeMismatch `json:"firstMismatch,omitempty"`
	FirstTxErr     string         `json:"firstTxErr,omitempty"`
}

// RateTierResult captures one PPS ladder tier.
type RateTierResult struct {
	TargetPPS         int            `json:"targetPps"`
	Codec             uint8          `json:"codec"`
	FrameSize         int            `json:"frameSize"`
	DurationMs        int64          `json:"durationMs"`
	ActualTXPPS       float64        `json:"actualTxPps"`
	Sent              int            `json:"sent"`
	TxErrors          int            `json:"txErrors"`
	Received          int            `json:"received"`
	Exact             int            `json:"exact"`
	Corrupt           int            `json:"corrupt"`
	OutOfOrder        int            `json:"outOfOrder"`
	Duplicates        int            `json:"duplicates"`
	LossPct           float64        `json:"lossPct"`
	TXBytesPerSec     float64        `json:"txBytesPerSec"`
	RXBytesPerSec     float64        `json:"rxBytesPerSec"`
	MaxRxGapMs        float64        `json:"maxRxGapMs"`
	PingBeforeMs      float64        `json:"pingBeforeMs,omitempty"`
	PingAfterMs       float64        `json:"pingAfterMs,omitempty"`
	HealthCmdOK       bool           `json:"healthCmdOk"`
	HealthCmdErr      string         `json:"healthCmdErr,omitempty"`
	UnexpectedEOS     uint64         `json:"unexpectedEos"`
	FirstMismatch     *ProbeMismatch `json:"firstMismatch,omitempty"`
	FirstTxErr        string         `json:"firstTxErr,omitempty"`
}

// ProbeReport contains the full Phase 0 black-box probe results (never includes server address or credentials).
type ProbeReport struct {
	StartedAt     time.Time             `json:"startedAt"`
	CompletedAt   time.Time             `json:"completedAt"`
	RunID         string                `json:"runId"`
	Channel       ProbeChannelInfo      `json:"channel"`
	TXClientID    protocol.ClientId     `json:"txClientId"`
	RXClientID    protocol.ClientId     `json:"rxClientId"`
	PluginCmd     *PluginCmdProbeReport `json:"pluginCmd,omitempty"`
	Passthrough   []PassthroughResult   `json:"passthrough,omitempty"`
	CodecMatrix   []CodecProbeResult    `json:"codecMatrix,omitempty"`
	RateLadder    []RateTierResult      `json:"rateLadder,omitempty"`
	MalformedWVP0 uint64                `json:"malformedWvp0"`
	StaleWVP0     uint64                `json:"staleWvp0"`
	Verdict       string                `json:"verdict"`
	Notes         []string              `json:"notes,omitempty"`
}

// activeCapture collects WVP0 whisper packets for one subtest synchronously inside OnVoice.
type activeCapture struct {
	mu            sync.Mutex
	kind          ProbeKind
	codec         uint8
	expectedSent  int
	received      int
	exact         int
	corrupt       int
	encryptedRecv int
	outOfOrder    int
	duplicates    int
	hasMaxSeq     bool
	maxSeq        uint32
	seen          map[uint32]struct{}
	seenCodecs    map[uint8]struct{}
	hasPrevRx     bool
	prevRxAt      time.Time
	maxRxGap      time.Duration
	firstMismatch *ProbeMismatch
	scratch       []byte
}

func newActiveCapture(kind ProbeKind, codec uint8, expected int) *activeCapture {
	return &activeCapture{
		kind:         kind,
		codec:        codec,
		expectedSent: expected,
		seen:         make(map[uint32]struct{}, expected),
		seenCodecs:   make(map[uint8]struct{}, 2),
	}
}

func (c *activeCapture) record(hdr ProbeHeader, raw []byte, codec uint8, encrypted bool, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.hasPrevRx {
		if gap := at.Sub(c.prevRxAt); gap > c.maxRxGap {
			c.maxRxGap = gap
		}
	}
	c.hasPrevRx = true
	c.prevRxAt = at

	c.received++
	if encrypted {
		c.encryptedRecv++
	}
	c.seenCodecs[codec] = struct{}{}

	if _, dup := c.seen[hdr.Seq]; dup {
		c.duplicates++
	} else {
		c.seen[hdr.Seq] = struct{}{}
	}

	if c.hasMaxSeq && hdr.Seq < c.maxSeq {
		c.outOfOrder++
	}
	if !c.hasMaxSeq || hdr.Seq > c.maxSeq {
		c.maxSeq = hdr.Seq
		c.hasMaxSeq = true
	}

	if mm, ok := VerifyProbeFrame(raw, hdr, c.scratch); ok {
		c.exact++
	} else {
		c.corrupt++
		if c.firstMismatch == nil {
			cp := mm
			c.firstMismatch = &cp
		}
	}
}

func (c *activeCapture) sortedCodecsLocked() []uint8 {
	out := make([]uint8, 0, len(c.seenCodecs))
	for k := range c.seenCodecs {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

type whisperCollector struct {
	runID         uint32
	txID          protocol.ClientId
	rxID          protocol.ClientId
	mu            sync.Mutex
	active        *activeCapture
	malformed     atomic.Uint64
	stale         atomic.Uint64
	unexpectedEOS atomic.Uint64
}

func (w *whisperCollector) setActive(cap *activeCapture) {
	w.mu.Lock()
	w.active = cap
	w.mu.Unlock()
}

func (w *whisperCollector) eosCount() uint64 {
	return w.unexpectedEOS.Load()
}

func (w *whisperCollector) onWhisper(rx WhisperRx) {
	if rx.FromClientID != w.txID {
		return
	}
	if rx.IsEOS {
		w.unexpectedEOS.Add(1)
		return
	}
	hdr, ok := ParseProbeHeader(rx.Data)
	if !ok {
		if len(rx.Data) >= 4 && string(rx.Data[:4]) == ProbeMagic {
			w.malformed.Add(1)
		}
		return
	}
	if hdr.RunID != w.runID {
		w.stale.Add(1)
		return
	}
	w.mu.Lock()
	act := w.active
	w.mu.Unlock()
	if act == nil || act.kind != hdr.Kind {
		return
	}
	act.record(hdr, rx.Data, rx.Codec, rx.Encrypted, rx.ReceivedAt)
}

func probeCodecName(c uint8) string {
	switch protocol.Codec(c) {
	case protocol.CodecOpusVoice:
		return "OpusVoice"
	case protocol.CodecOpusMusic:
		return "OpusMusic"
	default:
		return fmt.Sprintf("Codec(%d)", c)
	}
}

func targetModeName(m protocol.PluginTargetMode) string {
	switch m {
	case protocol.PluginTargetModeCurrentChannel:
		return "CurrentChannel(0)"
	case protocol.PluginTargetModeServer:
		return "Server(1)"
	case protocol.PluginTargetModeClient:
		return "Client(2)"
	case protocol.PluginTargetModeCurrentChannelSubsribedClients:
		return "CurrentChannelSubscribed(3)"
	default:
		return fmt.Sprintf("Mode(%d)", m)
	}
}

// RunPhase0Probe executes the FEAT-029 Phase 0 black-box capability probe between tx and rx.
func RunPhase0Probe(ctx context.Context, tx, rx ProbeEndpoint, cfg ProbeConfig) (*ProbeReport, error) {
	if tx == nil || rx == nil {
		return nil, errors.New("vlan/probe: tx and rx endpoints are required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg.normalize()

	chInfo := tx.ChannelInfo()
	chCodec := chInfo.Codec
	if chCodec == 0 {
		chCodec = uint8(protocol.CodecOpusVoice)
	}
	rateCodec := cfg.RateCodec
	if rateCodec == 0 {
		rateCodec = chCodec
	}

	collector := &whisperCollector{
		runID: cfg.RunID,
		txID:  tx.OwnClientID(),
		rxID:  rx.OwnClientID(),
	}
	rx.SetWhisperReceiver(collector.onWhisper)
	defer rx.SetWhisperReceiver(nil)

	report := &ProbeReport{
		StartedAt:  time.Now().UTC(),
		RunID:      fmt.Sprintf("%08x", cfg.RunID),
		Channel:    chInfo,
		TXClientID: tx.OwnClientID(),
		RXClientID: rx.OwnClientID(),
	}

	if !cfg.SkipPluginCmd {
		report.PluginCmd = runPluginCmdProbe(ctx, tx, rx, cfg)
	}

	if !cfg.SkipPassthrough && ctx.Err() == nil {
		resMain := runPassthroughSubtest(ctx, tx, collector, ProbeKindPassthrough, "480B_binary_null", chCodec, chInfo.Encrypted, cfg.PassthroughCount, cfg.PassthroughSize, cfg.SettleWait)
		resMin := runPassthroughSubtest(ctx, tx, collector, ProbeKindMinFrame, "26B_min_frame", chCodec, chInfo.Encrypted, cfg.MinFrameCount, MinProbeFrameSize, cfg.SettleWait)
		report.Passthrough = []PassthroughResult{resMain, resMin}
	}

	if !cfg.SkipCodecs && ctx.Err() == nil {
		report.CodecMatrix = runCodecMatrixProbe(ctx, tx, collector, chInfo.Encrypted, cfg)
	}

	if !cfg.SkipRates && ctx.Err() == nil {
		report.RateLadder = runRateLadderProbe(ctx, tx, rx, collector, rateCodec, chInfo.Encrypted, cfg)
	}

	report.MalformedWVP0 = collector.malformed.Load()
	report.StaleWVP0 = collector.stale.Load()
	report.CompletedAt = time.Now().UTC()
	report.Verdict, report.Notes = evaluateProbeVerdict(report)
	return report, ctx.Err()
}

func drainPluginEvents(ch <-chan PluginCmdMsg) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func waitPluginPayload(ctx context.Context, ch <-chan PluginCmdMsg, wantData string, timeout time.Duration) (PluginCmdMsg, bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case msg := <-ch:
			if msg.Name == ProbePluginName && msg.Data == wantData {
				return msg, true
			}
		case <-timer.C:
			return PluginCmdMsg{}, false
		case <-ctx.Done():
			return PluginCmdMsg{}, false
		}
	}
}

func checkSenderEcho(ch <-chan PluginCmdMsg, wantData string, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case msg := <-ch:
			if msg.Name == ProbePluginName && msg.Data == wantData {
				return true
			}
		case <-timer.C:
			return false
		}
	}
}

func floodInfo(err error) (isFlood bool, retryMs int64) {
	var tsErr *protocol.TS3Error
	if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrClientIsFlooding {
		if d, ok := tsErr.FloodRetryAfter(); ok {
			return true, d.Milliseconds()
		}
		return true, 0
	}
	return false, 0
}

func runPluginCmdProbe(ctx context.Context, tx, rx ProbeEndpoint, cfg ProbeConfig) *PluginCmdProbeReport {
	out := &PluginCmdProbeReport{}
	rxEvents := rx.PluginCmdEvents()
	txEvents := tx.PluginCmdEvents()
	txID := tx.OwnClientID()
	txUID := tx.OwnUID()
	rxID := rx.OwnClientID()

	var seq uint64
	modes := []protocol.PluginTargetMode{
		protocol.PluginTargetModeClient,
		protocol.PluginTargetModeCurrentChannel,
	}

	for _, mode := range modes {
		for _, sz := range cfg.PluginSizes {
			if ctx.Err() != nil {
				return out
			}
			seq++
			drainPluginEvents(rxEvents)
			drainPluginEvents(txEvents)

			payload, err := BuildPluginCmdJSON(cfg.RunID, "probe", seq, sz)
			if err != nil {
				out.Sizes = append(out.Sizes, PluginCmdSizeResult{
					TargetMode:     mode,
					TargetModeName: targetModeName(mode),
					SizeBytes:      sz,
					SendErr:        err.Error(),
				})
				continue
			}

			var targetPtr *protocol.ClientId
			if mode == protocol.PluginTargetModeClient {
				id := rxID
				targetPtr = &id
			}

			res := PluginCmdSizeResult{
				TargetMode:     mode,
				TargetModeName: targetModeName(mode),
				SizeBytes:      len(payload),
			}
			sendStart := time.Now()
			err = tx.SendPluginCmd(ctx, ProbePluginName, payload, mode, targetPtr)
			if err != nil {
				res.SendErr = err.Error()
				res.FloodLimited, res.FloodRetryMs = floodInfo(err)
			} else {
				msg, ok := waitPluginPayload(ctx, rxEvents, payload, cfg.PluginWait)
				if ok {
					res.Received = true
					res.ExactMatch = msg.Data == payload
					res.GotBytes = len(msg.Data)
					res.InvokerIDOK = msg.InvokerID != nil && *msg.InvokerID == txID
					res.InvokerUIDOK = msg.InvokerUID != nil && *msg.InvokerUID == txUID
					res.LatencyMs = float64(msg.ReceivedAt.Sub(sendStart).Microseconds()) / 1000.0
				}
				if mode == protocol.PluginTargetModeCurrentChannel {
					res.SenderEcho = checkSenderEcho(txEvents, payload, 120*time.Millisecond)
				}
			}
			out.Sizes = append(out.Sizes, res)

			if !sleepCtx(ctx, cfg.PluginSpacing) {
				return out
			}
		}
	}

	if cfg.PluginBurst > 0 && ctx.Err() == nil {
		drainPluginEvents(rxEvents)
		burstSize := 1024
		expected := make(map[string]struct{}, cfg.PluginBurst)
		burst := &PluginCmdBurstResult{
			SizeBytes: burstSize,
			Attempted: cfg.PluginBurst,
		}
		targetID := rxID
		start := time.Now()
		for i := 0; i < cfg.PluginBurst; i++ {
			if ctx.Err() != nil {
				break
			}
			seq++
			payload, err := BuildPluginCmdJSON(cfg.RunID, "burst", seq, burstSize)
			if err != nil {
				burst.OtherErrors++
				continue
			}
			if err := tx.SendPluginCmd(ctx, ProbePluginName, payload, protocol.PluginTargetModeClient, &targetID); err != nil {
				if isFlood, retryMs := floodInfo(err); isFlood {
					burst.Flood524++
					if retryMs > burst.MaxRetryMs {
						burst.MaxRetryMs = retryMs
					}
				} else {
					burst.OtherErrors++
				}
				continue
			}
			burst.SentOK++
			expected[payload] = struct{}{}
		}
		burst.ElapsedMs = time.Since(start).Milliseconds()

		deadline := time.NewTimer(cfg.PluginWait)
		defer deadline.Stop()
		for len(expected) > 0 {
			select {
			case msg := <-rxEvents:
				if msg.Name != ProbePluginName {
					continue
				}
				if _, ok := expected[msg.Data]; ok {
					burst.Received++
					burst.ExactMatches++
					delete(expected, msg.Data)
				}
			case <-deadline.C:
				out.Burst = burst
				return out
			case <-ctx.Done():
				out.Burst = burst
				return out
			}
		}
		out.Burst = burst
	}

	return out
}

func runPassthroughSubtest(ctx context.Context, tx ProbeEndpoint, collector *whisperCollector, kind ProbeKind, label string, codec uint8, encrypted bool, count, frameSize int, settle time.Duration) PassthroughResult {
	rxID := findReceiverID(collector)
	eosBefore := collector.eosCount()
	cap := newActiveCapture(kind, codec, count)
	collector.setActive(cap)
	defer collector.setActive(nil)

	res := PassthroughResult{
		Label:     label,
		Codec:     codec,
		FrameSize: frameSize,
		Sent:      count,
	}

	var buf [MaxDirectWhisperDataM1]byte
	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			break
		}
		frame, err := BuildProbeFrame(buf[:0], collector.runID, kind, codec, uint32(i), frameSize)
		if err != nil {
			res.TxErrors++
			if res.FirstTxErr == "" {
				res.FirstTxErr = err.Error()
			}
			continue
		}
		if err := tx.SendWhisper(codec, rxID, frame, encrypted); err != nil {
			res.TxErrors++
			if res.FirstTxErr == "" {
				res.FirstTxErr = err.Error()
			}
		}
		if i+1 < count && !sleepCtx(ctx, 20*time.Millisecond) {
			break
		}
	}

	waitSettle(ctx, cap, count-res.TxErrors, settle)

	cap.mu.Lock()
	res.Received = cap.received
	res.Exact = cap.exact
	res.Corrupt = cap.corrupt
	res.EncryptedRecv = cap.encryptedRecv
	res.SeenCodecs = cap.sortedCodecsLocked()
	res.FirstMismatch = cap.firstMismatch
	cap.mu.Unlock()

	res.CodecPreserved = len(res.SeenCodecs) == 1 && res.SeenCodecs[0] == codec
	res.UnexpectedEOS = collector.eosCount() - eosBefore
	return res
}

func findReceiverID(collector *whisperCollector) protocol.ClientId {
	return collector.rxID
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func waitSettle(ctx context.Context, cap *activeCapture, targetRecv int, maxWait time.Duration) {
	if targetRecv <= 0 {
		sleepCtx(ctx, maxWait)
		return
	}
	deadline := time.Now().Add(maxWait)
	for {
		cap.mu.Lock()
		got := cap.received
		cap.mu.Unlock()
		if got >= targetRecv {
			return
		}
		rem := time.Until(deadline)
		if rem <= 0 || ctx.Err() != nil {
			return
		}
		step := 15 * time.Millisecond
		if rem < step {
			step = rem
		}
		if !sleepCtx(ctx, step) {
			return
		}
	}
}

func lossPercent(expected, received int) float64 {
	if expected <= 0 {
		return 0
	}
	if received >= expected {
		return 0
	}
	return float64(expected-received) * 100.0 / float64(expected)
}

func runCodecMatrixProbe(ctx context.Context, tx ProbeEndpoint, collector *whisperCollector, encrypted bool, cfg ProbeConfig) []CodecProbeResult {
	results := make([]CodecProbeResult, 0, len(cfg.Codecs))
	var buf [MaxDirectWhisperDataM1]byte
	rxID := collector.rxID

	for _, codecID := range cfg.Codecs {
		if ctx.Err() != nil {
			break
		}
		cap := newActiveCapture(ProbeKindCodecMatrix, codecID, cfg.CodecPackets)
		collector.setActive(cap)

		res := CodecProbeResult{
			Codec:     codecID,
			CodecName: probeCodecName(codecID),
			FrameSize: cfg.CodecFrameSize,
			Sent:      cfg.CodecPackets,
		}
		for i := 0; i < cfg.CodecPackets; i++ {
			if ctx.Err() != nil {
				break
			}
			frame, err := BuildProbeFrame(buf[:0], collector.runID, ProbeKindCodecMatrix, codecID, uint32(i), cfg.CodecFrameSize)
			if err != nil {
				res.TxErrors++
				if res.FirstTxErr == "" {
					res.FirstTxErr = err.Error()
				}
				continue
			}
			if err := tx.SendWhisper(codecID, rxID, frame, encrypted); err != nil {
				res.TxErrors++
				if res.FirstTxErr == "" {
					res.FirstTxErr = err.Error()
				}
			}
			if i+1 < cfg.CodecPackets && !sleepCtx(ctx, 20*time.Millisecond) {
				break
			}
		}

		waitSettle(ctx, cap, cfg.CodecPackets-res.TxErrors, cfg.SettleWait)
		collector.setActive(nil)

		cap.mu.Lock()
		res.Received = cap.received
		res.Exact = cap.exact
		res.Corrupt = cap.corrupt
		res.SeenCodecs = cap.sortedCodecsLocked()
		res.FirstMismatch = cap.firstMismatch
		cap.mu.Unlock()

		res.LossPct = lossPercent(res.Sent-res.TxErrors, res.Received)
		res.CodecPreserved = len(res.SeenCodecs) == 1 && res.SeenCodecs[0] == codecID
		switch {
		case res.Received == 0:
			res.Status = "DROPPED"
		case res.Corrupt > 0:
			res.Status = "CORRUPT"
		case !res.CodecPreserved:
			res.Status = "REWRITTEN"
		case res.Received < res.Sent-res.TxErrors:
			res.Status = "PARTIAL"
		default:
			res.Status = "PASS"
		}
		results = append(results, res)
		if !sleepCtx(ctx, 150*time.Millisecond) {
			break
		}
	}
	return results
}

func runRateLadderProbe(ctx context.Context, tx, rx ProbeEndpoint, collector *whisperCollector, codecID uint8, encrypted bool, cfg ProbeConfig) []RateTierResult {
	results := make([]RateTierResult, 0, len(cfg.Rates))
	rxID := collector.rxID
	rxEvents := rx.PluginCmdEvents()
	var buf [MaxDirectWhisperDataM1]byte
	var healthSeq uint64 = 10000

	for tierIdx, pps := range cfg.Rates {
		if ctx.Err() != nil {
			break
		}
		if tierIdx > 0 && !sleepCtx(ctx, cfg.RateCooldown) {
			break
		}

		expected := int(float64(pps)*cfg.RateDuration.Seconds()) + 1
		cap := newActiveCapture(ProbeKindRateLadder, codecID, expected)
		eosBefore := collector.eosCount()
		collector.setActive(cap)

		pingBefore := tx.PingRTT()
		start := time.Now()
		deadline := start.Add(cfg.RateDuration)
		sent := 0
		txErrors := 0
		firstTxErr := ""

		for {
			if ctx.Err() != nil {
				break
			}
			now := time.Now()
			if !now.Before(deadline) {
				break
			}
			due := start.Add(time.Duration(sent) * time.Second / time.Duration(pps))
			if due.After(now) {
				if !sleepCtx(ctx, due.Sub(now)) {
					break
				}
			}
			frame, err := BuildProbeFrame(buf[:0], collector.runID, ProbeKindRateLadder, codecID, uint32(sent), cfg.RateFrameSize)
			if err != nil {
				txErrors++
				if firstTxErr == "" {
					firstTxErr = err.Error()
				}
				sent++
				continue
			}
			if err := tx.SendWhisper(codecID, rxID, frame, encrypted); err != nil {
				txErrors++
				if firstTxErr == "" {
					firstTxErr = err.Error()
				}
			}
			sent++
		}
		elapsed := time.Since(start)
		waitSettle(ctx, cap, sent-txErrors, cfg.SettleWait)
		collector.setActive(nil)

		cap.mu.Lock()
		res := RateTierResult{
			TargetPPS:     pps,
			Codec:         codecID,
			FrameSize:     cfg.RateFrameSize,
			DurationMs:    elapsed.Milliseconds(),
			Sent:          sent,
			TxErrors:      txErrors,
			Received:      cap.received,
			Exact:         cap.exact,
			Corrupt:       cap.corrupt,
			OutOfOrder:    cap.outOfOrder,
			Duplicates:    cap.duplicates,
			MaxRxGapMs:    float64(cap.maxRxGap.Microseconds()) / 1000.0,
			PingBeforeMs:  float64(pingBefore.Microseconds()) / 1000.0,
			PingAfterMs:   float64(tx.PingRTT().Microseconds()) / 1000.0,
			UnexpectedEOS: collector.eosCount() - eosBefore,
			FirstMismatch: cap.firstMismatch,
			FirstTxErr:    firstTxErr,
		}
		cap.mu.Unlock()

		secs := elapsed.Seconds()
		if secs > 0 {
			res.ActualTXPPS = float64(sent-txErrors) / secs
			res.TXBytesPerSec = float64((sent-txErrors)*cfg.RateFrameSize) / secs
			res.RXBytesPerSec = float64(res.Received*cfg.RateFrameSize) / secs
		}
		res.LossPct = lossPercent(sent-txErrors, res.Received)

		// Verify command control channel stayed responsive after the whisper tier.
		healthSeq++
		drainPluginEvents(rxEvents)
		if payload, err := BuildPluginCmdJSON(cfg.RunID, "health", healthSeq, 128); err == nil {
			targetID := rxID
			hCtx, hCancel := context.WithTimeout(ctx, 3*time.Second)
			err = tx.SendPluginCmd(hCtx, ProbePluginName, payload, protocol.PluginTargetModeClient, &targetID)
			if err != nil {
				if isFlood, retryMs := floodInfo(err); isFlood && retryMs > 0 && retryMs <= 2500 {
					if sleepCtx(hCtx, time.Duration(retryMs)*time.Millisecond) {
						err = tx.SendPluginCmd(hCtx, ProbePluginName, payload, protocol.PluginTargetModeClient, &targetID)
					}
				}
			}
			if err != nil {
				res.HealthCmdErr = err.Error()
			} else if _, ok := waitPluginPayload(hCtx, rxEvents, payload, 2*time.Second); ok {
				res.HealthCmdOK = true
			} else {
				res.HealthCmdErr = "timeout waiting for health plugincmd"
			}
			hCancel()
		}
		results = append(results, res)
	}
	return results
}

func evaluateProbeVerdict(r *ProbeReport) (string, []string) {
	var notes []string
	pluginOK := true
	if r.PluginCmd != nil {
		saw1K := false
		for _, s := range r.PluginCmd.Sizes {
			if s.SizeBytes >= 1024 && s.Received && s.ExactMatch && s.InvokerIDOK && s.InvokerUIDOK {
				saw1K = true
			}
			if s.FloodLimited {
				notes = append(notes, fmt.Sprintf("plugincmd %s %dB hit antiflood 524 (retry %dms)", s.TargetModeName, s.SizeBytes, s.FloodRetryMs))
			}
		}
		if len(r.PluginCmd.Sizes) > 0 && !saw1K {
			pluginOK = false
			notes = append(notes, "plugincmd did not reliably deliver >=1 KiB JSON with invokerid/invokeruid")
		}
		if b := r.PluginCmd.Burst; b != nil && b.Flood524 > 0 {
			notes = append(notes, fmt.Sprintf("plugincmd burst (%d x %dB): %d succeeded, %d hit 524 flood limit (max retry %dms)", b.Attempted, b.SizeBytes, b.SentOK, b.Flood524, b.MaxRetryMs))
		}
	}

	whisperOK := true
	if len(r.Passthrough) > 0 {
		for _, p := range r.Passthrough {
			sentOK := p.Sent - p.TxErrors
			switch {
			case p.Received == 0:
				whisperOK = false
				notes = append(notes, fmt.Sprintf("passthrough %s dropped all packets (check i_client_whisper_power / i_client_needed_whisper_power)", p.Label))
			case p.Corrupt > 0:
				whisperOK = false
				if p.FirstMismatch != nil {
					notes = append(notes, fmt.Sprintf("passthrough %s corrupted: %s", p.Label, p.FirstMismatch))
				} else {
					notes = append(notes, fmt.Sprintf("passthrough %s corrupted: corrupt=%d/%d", p.Label, p.Corrupt, p.Received))
				}
			case sentOK > 0 && p.Exact < sentOK:
				lossPct := lossPercent(sentOK, p.Exact)
				if sentOK >= 10 && lossPct > 50.0 {
					whisperOK = false
					notes = append(notes, fmt.Sprintf("passthrough %s severe loss: exact=%d/%d (%.1f%%)", p.Label, p.Exact, sentOK, lossPct))
				} else {
					notes = append(notes, fmt.Sprintf("warn: passthrough %s minor UDP drop: exact=%d/%d (%.1f%%, no corruption)", p.Label, p.Exact, sentOK, lossPct))
				}
			}
			if p.UnexpectedEOS > 0 {
				notes = append(notes, fmt.Sprintf("passthrough %s observed %d unexpected empty EOS packets", p.Label, p.UnexpectedEOS))
			}
		}
	}

	lowRateOK := true
	if len(r.RateLadder) > 0 {
		for _, tier := range r.RateLadder {
			if tier.TargetPPS <= 100 && (tier.LossPct > 5.0 || tier.Corrupt > 0 || !tier.HealthCmdOK) {
				lowRateOK = false
				notes = append(notes, fmt.Sprintf("rate %dpps: loss=%.1f%% corrupt=%d healthOK=%v", tier.TargetPPS, tier.LossPct, tier.Corrupt, tier.HealthCmdOK))
			}
		}
	}

	switch {
	case pluginOK && whisperOK && lowRateOK:
		return "GO_WHISPER", notes
	case pluginOK && !whisperOK:
		return "NO_GO_WHISPER_PIVOT_RELAY", notes
	case pluginOK && whisperOK && !lowRateOK:
		return "WARN_HIGH_LOSS_OR_THROTTLE", notes
	default:
		return "BLOCKED_CHECK_PERMS_OR_ANTIFLOOD", notes
	}
}

// FormatProbeReport renders a concise human-readable Phase 0 summary table with no secrets or server addresses.
func FormatProbeReport(r *ProbeReport) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "=== FEAT-029 Phase 0 Black-Box Probe Report ===\n")
	fmt.Fprintf(&sb, "RunID: %s | Channel: %q (cid=%d, codec=%d/%s, q=%d, encrypted=%v)\n",
		r.RunID, r.Channel.Name, r.Channel.ID, r.Channel.Codec, r.Channel.CodecName, r.Channel.Quality, r.Channel.Encrypted)
	fmt.Fprintf(&sb, "TX ClientID: %d | RX ClientID: %d | Duration: %s\n",
		r.TXClientID, r.RXClientID, r.CompletedAt.Sub(r.StartedAt).Round(time.Millisecond))

	if r.PluginCmd != nil {
		fmt.Fprintf(&sb, "\n[1] Control Plane: plugincmd (%s)\n", ProbePluginName)
		fmt.Fprintf(&sb, "  %-28s %6s %6s %6s %8s %8s %6s %8s  %s\n",
			"Mode", "Bytes", "Recv", "Exact", "InvID", "InvUID", "Echo", "LatMs", "Error")
		for _, s := range r.PluginCmd.Sizes {
			errStr := s.SendErr
			if s.FloodLimited {
				errStr = fmt.Sprintf("524(retry=%dms)", s.FloodRetryMs)
			}
			fmt.Fprintf(&sb, "  %-28s %6d %6t %6t %8t %8t %6t %8.2f  %s\n",
				s.TargetModeName, s.SizeBytes, s.Received, s.ExactMatch, s.InvokerIDOK, s.InvokerUIDOK, s.SenderEcho, s.LatencyMs, errStr)
		}
		if b := r.PluginCmd.Burst; b != nil {
			fmt.Fprintf(&sb, "  Burst (%dx%dB): sentOK=%d flood524=%d otherErr=%d recv=%d exact=%d maxRetry=%dms elapsed=%dms\n",
				b.Attempted, b.SizeBytes, b.SentOK, b.Flood524, b.OtherErrors, b.Received, b.ExactMatches, b.MaxRetryMs, b.ElapsedMs)
		}
	}

	if len(r.Passthrough) > 0 {
		fmt.Fprintf(&sb, "\n[2] Data Plane: VoiceWhisper(NP=0) Binary Passthrough\n")
		fmt.Fprintf(&sb, "  %-18s %5s %5s %5s %5s %7s %5s %6s %5s  %s\n",
			"Test", "Codec", "Size", "Sent", "Recv", "Exact", "Corr", "EncRx", "EOS", "Note")
		for _, p := range r.Passthrough {
			note := "OK"
			if p.FirstTxErr != "" {
				note = "txErr=" + p.FirstTxErr
			} else if p.FirstMismatch != nil {
				note = p.FirstMismatch.String()
			} else if p.Received == 0 {
				note = "DROPPED"
			} else if !p.CodecPreserved {
				note = fmt.Sprintf("seenCodecs=%v", p.SeenCodecs)
			}
			fmt.Fprintf(&sb, "  %-18s %5d %5d %5d %5d %7d %5d %6d %5d  %s\n",
				p.Label, p.Codec, p.FrameSize, p.Sent, p.Received, p.Exact, p.Corrupt, p.EncryptedRecv, p.UnexpectedEOS, note)
		}
	}

	if len(r.CodecMatrix) > 0 {
		fmt.Fprintf(&sb, "\n[3] Codec Field Acceptance Matrix\n")
		fmt.Fprintf(&sb, "  %-16s %5s %5s %5s %5s %7s %-10s  %s\n",
			"Codec", "Size", "Sent", "Recv", "Exact", "Loss%", "SeenCodecs", "Status")
		for _, c := range r.CodecMatrix {
			fmt.Fprintf(&sb, "  %-16s %5d %5d %5d %5d %6.1f%% %-10s  %s\n",
				fmt.Sprintf("%d(%s)", c.Codec, c.CodecName), c.FrameSize, c.Sent, c.Received, c.Exact, c.LossPct, fmt.Sprint(c.SeenCodecs), c.Status)
		}
	}

	if len(r.RateLadder) > 0 {
		fmt.Fprintf(&sb, "\n[4] Rate / PPS Ladder\n")
		fmt.Fprintf(&sb, "  %6s %7s %5s %5s %5s %5s %4s %4s %6s %8s %7s %8s  %s\n",
			"Target", "TxPPS", "Size", "Sent", "Recv", "Exact", "OOO", "Dup", "Loss%", "RxKB/s", "GapMs", "PingAft", "Health")
		for _, t := range r.RateLadder {
			health := "OK"
			if !t.HealthCmdOK {
				health = "FAIL:" + t.HealthCmdErr
			}
			fmt.Fprintf(&sb, "  %6d %7.1f %5d %5d %5d %5d %4d %4d %5.1f%% %8.1f %7.1f %8.1f  %s\n",
				t.TargetPPS, t.ActualTXPPS, t.FrameSize, t.Sent, t.Received, t.Exact, t.OutOfOrder, t.Duplicates,
				t.LossPct, t.RXBytesPerSec/1024.0, t.MaxRxGapMs, t.PingAfterMs, health)
		}
	}

	fmt.Fprintf(&sb, "\nMalformed WVP0: %d | Stale WVP0: %d\n", r.MalformedWVP0, r.StaleWVP0)
	fmt.Fprintf(&sb, "Verdict: %s\n", r.Verdict)
	for _, n := range r.Notes {
		fmt.Fprintf(&sb, "  - %s\n", n)
	}
	return sb.String()
}
