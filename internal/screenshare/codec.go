//go:build !android && !ios

package screenshare

import (
	"image"
	"strings"
)

// CaptureSource describes one selectable monitor or application window.
type CaptureSource struct {
	ID       uint64 `json:"id"`
	IsWindow bool   `json:"isWindow"`
	Title    string `json:"title"`
	App      string `json:"app,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
}

// CapturedFrame delivers an RGBA screenshot frame plus capture timestamp offset.
type CapturedFrame struct {
	Image *image.RGBA
}

// Capturer abstracts a live display/window capture session (mygo/plugins/screencapture on Windows).
type Capturer interface {
	Frames() <-chan CapturedFrame
	Err() error
	Stop() error
	IsMinimized() bool
}

// Encoder abstracts an H.264 Annex-B encoder instance.
type Encoder interface {
	Info() EncoderInfo
	Encode(frame *NV12Frame, forceIDR bool) (*EncodedPacket, error)
	SetBitrate(bitrateBps int) error
	Close() error
}

// Decoder abstracts an H.264 Annex-B decoder instance.
type Decoder interface {
	Info() DecoderBackendInfo
	Decode(annexB []byte, tsHNS int64) ([]*DecodedFrame, error)
	Drain() ([]*DecodedFrame, error)
	Close() error
}

// ParseDecodeMode parses "auto", "hw", or "sw".
func ParseDecodeMode(s string) DecodeMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "hw", "hardware":
		return DecodeModeHardware
	case "sw", "software":
		return DecodeModeSoftware
	default:
		return DecodeModeAuto
	}
}

// DecodeStateMachine tracks requested vs active decode backend, consecutive errors,
// and automatic vs manual-hardware fallback decisions per docs §4.2.5.
type DecodeStateMachine struct {
	Requested   DecodeMode
	Active      string // "", "hw", or "sw"
	LastError   string
	ConsecErrs  int
	FallbackHit bool
}

const MaxConsecutiveDecodeErrors = 3

// ResetForMode sets a new requested decode mode and clears consecutive errors.
func (d *DecodeStateMachine) ResetForMode(mode DecodeMode) {
	d.Requested = mode
	d.ConsecErrs = 0
	d.LastError = ""
	d.FallbackHit = false
}

// RecordInitSuccess records the active backend reported by the decoder.
func (d *DecodeStateMachine) RecordInitSuccess(activeBackend string) {
	if strings.Contains(strings.ToLower(activeBackend), "hw") {
		d.Active = "hw"
	} else {
		d.Active = "sw"
	}
	d.ConsecErrs = 0
	d.LastError = ""
	d.FallbackHit = d.Requested == DecodeModeAuto && d.Active == "sw"
}

// RecordInitFailure returns true when the caller should silently fall back to software decode.
func (d *DecodeStateMachine) RecordInitFailure(err error) (fallbackToSW bool) {
	if err != nil {
		d.LastError = err.Error()
	}
	if d.Requested == DecodeModeAuto {
		d.FallbackHit = true
		return true
	}
	d.Active = ""
	return false
}

// RecordDecodeError tracks consecutive frame decode failures.
// Returns fallbackToSW when Auto hits threshold on HW, or fatalHW when manual HW fails.
func (d *DecodeStateMachine) RecordDecodeError(err error) (fallbackToSW, fatalHW bool) {
	if err != nil {
		d.LastError = err.Error()
	}
	d.ConsecErrs++
	if d.ConsecErrs < MaxConsecutiveDecodeErrors || d.Active != "hw" {
		return false, false
	}
	if d.Requested == DecodeModeAuto {
		d.FallbackHit = true
		d.ConsecErrs = 0
		return true, false
	}
	if d.Requested == DecodeModeHardware {
		d.Active = ""
		return false, true
	}
	return false, false
}

// RecordDecodeSuccess resets consecutive error tracking.
func (d *DecodeStateMachine) RecordDecodeSuccess() {
	d.ConsecErrs = 0
}
