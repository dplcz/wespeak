//go:build !android && !ios && !(windows && (amd64 || arm64))

package screenshare

import (
	"context"
	"image"
	"time"
)

// ListH264Encoders returns ErrPlatformUnsupported outside Windows amd64/arm64 in Phase 0.
func ListH264Encoders() ([]EncoderInfo, error) { return nil, ErrPlatformUnsupported }

// MFEncoder is a stub on non-Windows platforms.
type MFEncoder struct{}

// NewMFEncoder returns ErrPlatformUnsupported outside Windows amd64/arm64.
func NewMFEncoder(EncoderConfig) (*MFEncoder, error) { return nil, ErrPlatformUnsupported }

func (*MFEncoder) Info() EncoderInfo                                { return EncoderInfo{} }
func (*MFEncoder) Encode(*NV12Frame, bool) (*EncodedPacket, error)  { return nil, ErrPlatformUnsupported }
func (*MFEncoder) SetBitrate(int) error                             { return ErrPlatformUnsupported }
func (*MFEncoder) Close() error                                     { return nil }

// MFDecoder is a stub on non-Windows platforms.
type MFDecoder struct{}

// NewMFDecoder returns ErrPlatformUnsupported outside Windows amd64/arm64.
func NewMFDecoder(DecodeMode, int, int) (*MFDecoder, error) { return nil, ErrPlatformUnsupported }

func (*MFDecoder) Info() DecoderBackendInfo                         { return DecoderBackendInfo{} }
func (*MFDecoder) Decode([]byte, int64) ([]*DecodedFrame, error)    { return nil, ErrPlatformUnsupported }
func (*MFDecoder) Drain() ([]*DecodedFrame, error)                  { return nil, nil }
func (*MFDecoder) Close() error                                     { return nil }

// CaptureResult summarizes a timed screencapture run.
type CaptureResult struct{}

// CapturePrimaryDisplay returns ErrPlatformUnsupported outside Windows amd64/arm64.
func CapturePrimaryDisplay(context.Context, int, time.Duration, int, int) (*CaptureResult, *image.RGBA, error) {
	return nil, nil, ErrPlatformUnsupported
}

// ProcessCPUTime returns zero outside Windows.
func ProcessCPUTime() time.Duration { return 0 }

// GPUEngineSampler is a no-op stub outside Windows.
type GPUEngineSampler struct{}

func NewGPUEngineSampler(uint32) *GPUEngineSampler { return &GPUEngineSampler{} }
func (*GPUEngineSampler) Sample() (encodePct, decodePct float64, ok bool) {
	return 0, 0, false
}
func (*GPUEngineSampler) Close() {}

// ListCaptureSources returns ErrPlatformUnsupported outside Windows amd64/arm64.
func ListCaptureSources(context.Context) ([]CaptureSource, error) {
	return nil, ErrPlatformUnsupported
}

// StartLiveCapture returns ErrPlatformUnsupported outside Windows amd64/arm64.
func StartLiveCapture(context.Context, bool, uint64, int, bool) (Capturer, error) {
	return nil, ErrPlatformUnsupported
}

// VerifyOpenH264DLL returns ErrPlatformUnsupported outside Windows amd64/arm64.
func VerifyOpenH264DLL(string, string) error {
	return ErrPlatformUnsupported
}
