//go:build !android && !ios

package screenshare

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

const (
	// PluginName is the TS3 plugincmd namespace for FEAT-030 screen sharing.
	PluginName = "wespeak.screen.v1"
	// MaxControlSize caps serialized JSON plugincmd payloads strictly at 1 KiB.
	MaxControlSize = 1024
	// CodecH264 is the unified wire codec identifier.
	CodecH264 = "h264"
	// SrcKindDisplay / SrcKindWindow describe the captured source kind.
	SrcKindDisplay = "display"
	SrcKindWindow  = "window"

	// Control-plane operations.
	OpShareStart  = "share_start"
	OpShareStop   = "share_stop"
	OpWatchStart  = "watch_start"
	OpWatchStop   = "watch_stop"
	OpReqIDR      = "req_idr"
	OpViewerStats = "viewer_stats"
	OpQualityHint = "quality_hint"

	// Quality presets exposed to users.
	PresetLow    = "low"
	PresetMedium = "medium"
	PresetHigh   = "high"

	// Stop reasons.
	StopReasonUser         = "user"
	StopReasonWindowClosed = "window_closed"
	StopReasonChannelLeft  = "channel_left"
	StopReasonError        = "error"

	// Keyframe request reasons.
	IDRReasonLoss         = "loss"
	IDRReasonDecodeSwitch = "decode_switch"
	IDRReasonJoin         = "join"

	// Control-plane signature size (raw P-256 r[32] || s[32]).
	controlSigSize = 64

	// Control-plane token bucket parameters (2 msg/s steady, burst 4).
	ControlRatePerSec = 2.0
	ControlBurst      = 4.0

	// Absolute safety caps.
	MaxAllowedWidth  = 3840
	MaxAllowedHeight = 2160
	MinBitrateBps    = 200_000
	WhisperMaxIDRB   = 48 * 1024
)

var (
	// ErrInvalidControl indicates malformed or oversized wespeak.screen.v1 JSON.
	ErrInvalidControl = errors.New("screenshare: invalid control message")
	// ErrInvalidControlSig indicates missing, UID-mismatched, or invalid prime256v1 signature.
	ErrInvalidControlSig = errors.New("screenshare: invalid control signature")
)

// PresetParams holds internal encoding parameters derived from a user preset and active path.
type PresetParams struct {
	Preset        string
	Width         int
	Height        int
	FPS           int
	BitrateBps    int
	MaxBitrateBps int
	GOPFrames     int
	Clamped       bool
}

// NormalizePreset normalizes arbitrary input to PresetLow, PresetMedium, or PresetHigh.
func NormalizePreset(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case PresetLow:
		return PresetLow
	case PresetHigh:
		return PresetHigh
	default:
		return PresetMedium
	}
}

// ResolvePreset maps user preset ("low"/"medium"/"high") and active transport path
// to the exact capped encoding matrix specified in EXPERIMENTAL_SCREEN_SHARE.md §5.1.
func ResolvePreset(preset string, path TransportPathKind) PresetParams {
	p := NormalizePreset(preset)
	switch path {
	case PathP2PDirect:
		switch p {
		case PresetLow:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 15, BitrateBps: 500_000, MaxBitrateBps: 800_000, GOPFrames: 30}
		case PresetHigh:
			return PresetParams{Preset: p, Width: 1920, Height: 1080, FPS: 30, BitrateBps: 3_500_000, MaxBitrateBps: 5_000_000, GOPFrames: 60}
		default:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 24, BitrateBps: 1_500_000, MaxBitrateBps: 2_200_000, GOPFrames: 48}
		}
	case PathWhisperJumbo:
		switch p {
		case PresetLow:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 12, BitrateBps: 450_000, MaxBitrateBps: 650_000, GOPFrames: 30}
		case PresetHigh:
			return PresetParams{Preset: p, Width: 1600, Height: 900, FPS: 20, BitrateBps: 1_200_000, MaxBitrateBps: 1_600_000, GOPFrames: 40, Clamped: true}
		default:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 20, BitrateBps: 950_000, MaxBitrateBps: 1_300_000, GOPFrames: 40}
		}
	default: // PathWhisperStandard
		switch p {
		case PresetLow:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 10, BitrateBps: 350_000, MaxBitrateBps: 500_000, GOPFrames: 25}
		case PresetHigh:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 15, BitrateBps: 750_000, MaxBitrateBps: 1_000_000, GOPFrames: 30, Clamped: true}
		default:
			return PresetParams{Preset: p, Width: 1280, Height: 720, FPS: 15, BitrateBps: 750_000, MaxBitrateBps: 1_000_000, GOPFrames: 30}
		}
	}
}

// ControlMessage represents a wespeak.screen.v1 plugincmd JSON message.
type ControlMessage struct {
	Op         string  `json:"op"`
	SID        string  `json:"sid,omitempty"`
	StreamID   uint32  `json:"stream_id,omitempty"`
	Codec      string  `json:"codec,omitempty"`
	Preset     string  `json:"preset,omitempty"`
	W          int     `json:"w,omitempty"`
	H          int     `json:"h,omitempty"`
	FPS        int     `json:"fps,omitempty"`
	SrcKind    string  `json:"src_kind,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	LastFrame  uint32  `json:"last_frame,omitempty"`
	RxFPS      float64 `json:"rx_fps,omitempty"`
	LossPct    float64 `json:"loss_pct,omitempty"`
	DropFrames int     `json:"drop_frames,omitempty"`
	RTTMs      int     `json:"rtt_ms,omitempty"`
	DecMode    string  `json:"dec_mode,omitempty"`
	EffW       int     `json:"eff_w,omitempty"`
	EffH       int     `json:"eff_h,omitempty"`
	EffFPS     int     `json:"eff_fps,omitempty"`
	Clamped    bool    `json:"clamped,omitempty"`
	Path       string  `json:"path,omitempty"`
	TS         int64   `json:"ts,omitempty"`
	Omega      string  `json:"omega,omitempty"`
	Sig        string  `json:"sig,omitempty"`
}

// RequiresSignature reports whether op must carry a prime256v1 identity signature.
func RequiresSignature(op string) bool {
	switch op {
	case OpShareStart, OpShareStop, OpWatchStart, OpWatchStop:
		return true
	default:
		return false
	}
}

// EncodeControlMessage marshals msg as compact JSON and enforces MaxControlSize (1 KiB).
func EncodeControlMessage(msg ControlMessage) (string, error) {
	if msg.Op == "" {
		return "", fmt.Errorf("%w: empty op", ErrInvalidControl)
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidControl, err)
	}
	if len(b) > MaxControlSize {
		return "", fmt.Errorf("%w: size %dB > %dB", ErrInvalidControl, len(b), MaxControlSize)
	}
	return string(b), nil
}

// DecodeControlMessage validates size and parses a wespeak.screen.v1 JSON payload.
func DecodeControlMessage(raw string) (ControlMessage, error) {
	if len(raw) == 0 || len(raw) > MaxControlSize {
		return ControlMessage{}, fmt.Errorf("%w: bad length %d", ErrInvalidControl, len(raw))
	}
	var msg ControlMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return ControlMessage{}, fmt.Errorf("%w: %v", ErrInvalidControl, err)
	}
	if msg.Op == "" {
		return ControlMessage{}, fmt.Errorf("%w: missing op", ErrInvalidControl)
	}
	if msg.W < 0 || msg.H < 0 || msg.FPS < 0 || msg.EffW < 0 || msg.EffH < 0 || msg.EffFPS < 0 {
		return ControlMessage{}, fmt.Errorf("%w: negative dimensions or fps", ErrInvalidControl)
	}
	if msg.W > MaxAllowedWidth || msg.H > MaxAllowedHeight || msg.EffW > MaxAllowedWidth || msg.EffH > MaxAllowedHeight {
		return ControlMessage{}, fmt.Errorf("%w: resolution exceeds %dx%d", ErrInvalidControl, MaxAllowedWidth, MaxAllowedHeight)
	}
	return msg, nil
}

// ControlSignDigest computes the canonical SHA-256 digest binding state-changing
// wespeak.screen.v1 control messages to channel, sender UID, and stream metadata.
func ControlSignDigest(cid protocol.ChannelId, uid protocol.Uid, msg ControlMessage) [32]byte {
	h := sha256.New()
	writeField := func(s string) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}
	writeField("wespeak-screen-v1|ctrl-sig")
	writeField(fmt.Sprintf("%d", cid))
	writeField(string(uid))
	writeField(msg.Op)
	writeField(msg.SID)
	writeField(fmt.Sprintf("%d", msg.StreamID))
	writeField(msg.Preset)
	writeField(msg.Codec)
	writeField(fmt.Sprintf("%d", msg.W))
	writeField(fmt.Sprintf("%d", msg.H))
	writeField(fmt.Sprintf("%d", msg.FPS))
	writeField(fmt.Sprintf("%d", msg.TS))
	var out [32]byte
	h.Sum(out[:0])
	return out
}

// SignControlMessage signs msg using the sender's TS3 prime256v1 identity private key.
func SignControlMessage(id *ts3crypto.Identity, cid protocol.ChannelId, uid protocol.Uid, msg ControlMessage) (omega, sig string, err error) {
	if id == nil || id.PrivateKey == nil {
		return "", "", errors.New("screenshare: nil TS3 identity")
	}
	omega, err = id.Omega()
	if err != nil {
		return "", "", err
	}
	digest := ControlSignDigest(cid, uid, msg)
	r, s, err := ecdsa.Sign(rand.Reader, id.PrivateKey, digest[:])
	if err != nil {
		return "", "", err
	}
	var rawSig [controlSigSize]byte
	r.FillBytes(rawSig[0:32])
	s.FillBytes(rawSig[32:64])
	return omega, base64.RawURLEncoding.EncodeToString(rawSig[:]), nil
}

// VerifyControlSignature verifies msg.Omega matches expectedUID and msg.Sig is a valid ECDSA signature.
func VerifyControlSignature(cid protocol.ChannelId, expectedUID protocol.Uid, msg ControlMessage) error {
	if msg.Omega == "" || msg.Sig == "" {
		return fmt.Errorf("%w: missing omega or sig", ErrInvalidControlSig)
	}
	gotUID := ts3crypto.UIDFromOmega(msg.Omega)
	if len(gotUID) != len(expectedUID) || subtle.ConstantTimeCompare([]byte(gotUID), []byte(expectedUID)) != 1 {
		return fmt.Errorf("%w: omega UID mismatch", ErrInvalidControlSig)
	}
	pub, err := ts3crypto.DecodePublicKeyOmega(msg.Omega)
	if err != nil {
		return fmt.Errorf("%w: decode omega: %v", ErrInvalidControlSig, err)
	}
	rawSig, err := base64.RawURLEncoding.DecodeString(msg.Sig)
	if err != nil || len(rawSig) != controlSigSize {
		return fmt.Errorf("%w: invalid signature encoding", ErrInvalidControlSig)
	}
	r := new(big.Int).SetBytes(rawSig[0:32])
	s := new(big.Int).SetBytes(rawSig[32:64])
	digest := ControlSignDigest(cid, expectedUID, msg)
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return fmt.Errorf("%w: ECDSA verification failed", ErrInvalidControlSig)
	}
	return nil
}
