//go:build !android && !ios

package screenshare

import (
	"errors"
	"math"
	"slices"
	"time"
)

var (
	// ErrPlatformUnsupported is returned on non-Windows desktop platforms in Phase 0.
	ErrPlatformUnsupported = errors.New("screenshare: platform unsupported in Phase 0")
	// ErrMediaFoundationMissing indicates Media Foundation / H.264 MFT components are absent (e.g. Windows N/KN).
	ErrMediaFoundationMissing = errors.New("screenshare: Media Foundation H.264 component missing")
	// ErrHardwareUnavailable indicates no usable hardware H.264 MFT / D3D11VA engine is available.
	ErrHardwareUnavailable = errors.New("screenshare: hardware video acceleration unavailable")
)

// DecodeMode selects how the H.264 decoder is initialized.
type DecodeMode uint8

const (
	DecodeModeAuto DecodeMode = iota
	DecodeModeHardware
	DecodeModeSoftware
)

func (m DecodeMode) String() string {
	switch m {
	case DecodeModeHardware:
		return "hw"
	case DecodeModeSoftware:
		return "sw"
	default:
		return "auto"
	}
}

// NV12Frame holds a tightly packed (or padded) 4:2:0 NV12 frame in BT.709 limited range.
type NV12Frame struct {
	Width    int
	Height   int
	YStride  int
	UVStride int
	Y        []byte
	UV       []byte
}

// Ensure resizes Y and UV buffers for w×h (forcing even dimensions and compact even strides).
func (f *NV12Frame) Ensure(w, h int) {
	w &^= 1
	h &^= 1
	if w < 2 {
		w = 2
	}
	if h < 2 {
		h = 2
	}
	yLen := w * h
	uvLen := w * (h / 2)
	if cap(f.Y) < yLen {
		f.Y = make([]byte, yLen)
	} else {
		f.Y = f.Y[:yLen]
	}
	if cap(f.UV) < uvLen {
		f.UV = make([]byte, uvLen)
	} else {
		f.UV = f.UV[:uvLen]
	}
	f.Width = w
	f.Height = h
	f.YStride = w
	f.UVStride = w
}

// Clone returns a deep copy of f.
func (f *NV12Frame) Clone() *NV12Frame {
	out := &NV12Frame{}
	out.CopyFrom(f)
	return out
}

// CopyFrom copies pixel data from src into f, preserving src dimensions and compacting strides.
func (f *NV12Frame) CopyFrom(src *NV12Frame) {
	f.Ensure(src.Width, src.Height)
	for y := 0; y < f.Height; y++ {
		copy(f.Y[y*f.YStride:y*f.YStride+f.Width], src.Y[y*src.YStride:y*src.YStride+f.Width])
	}
	uvH := f.Height / 2
	for y := 0; y < uvH; y++ {
		copy(f.UV[y*f.UVStride:y*f.UVStride+f.Width], src.UV[y*src.UVStride:y*src.UVStride+f.Width])
	}
}

// EncoderInfo describes an available H.264 encoder MFT.
type EncoderInfo struct {
	Index        int    `json:"index"`
	Name         string `json:"name"`
	Hardware     bool   `json:"hardware"`
	VendorID     uint32 `json:"vendorId,omitempty"`
	Async        bool   `json:"async"`
	BuiltinCLSID bool   `json:"builtinClsid,omitempty"`
}

// EncoderConfig configures an H.264 MFT encoder instance.
type EncoderConfig struct {
	Width         int
	Height        int
	FPS           int
	BitrateBps    int
	MaxBitrateBps int
	GOPFrames     int
	PreferHW      bool
	// ForceSoftware bypasses hardware MFTs and uses CLSID_CMSH264EncoderMFT directly.
	ForceSoftware bool
	// HardwareIndex selects a specific hardware MFT index from ListH264Encoders (>= 0).
	HardwareIndex int
	// UsePeakVBR selects PeakConstrainedVBR instead of CBR.
	UsePeakVBR bool
	// DisableCABAC leaves CABAC off (useful for Baseline profile fallback testing).
	DisableCABAC bool
	// BufferMs overrides VBV buffer size in milliseconds (default 500 ms).
	BufferMs int
}

// EncodedPacket holds one Annex-B H.264 access unit emitted by an encoder.
type EncodedPacket struct {
	Data         []byte
	TimestampHNS int64
	IsKeyFrame   bool
	HasParamSets bool
	RawHadParams bool
	EncodeDur    time.Duration
}

// DecoderBackendInfo summarizes how a decoder instance was initialized and observed.
type DecoderBackendInfo struct {
	RequestedMode      string `json:"requestedMode"`
	ActiveBackend      string `json:"activeBackend"`
	D3D11Aware         bool   `json:"d3d11Aware"`
	D3DManagerBound    bool   `json:"d3dManagerBound"`
	H264AccelFlagSet   bool   `json:"h264AccelFlagSet"`
	H264AccelFlagVal   uint32 `json:"h264AccelFlagVal"`
	DXGIOutputFrames   int    `json:"dxgiOutputFrames"`
	SysMemOutputFrames int    `json:"sysMemOutputFrames"`
	CodedWidth         int    `json:"codedWidth"`
	CodedHeight        int    `json:"codedHeight"`
	CropX              int    `json:"cropX"`
	CropY              int    `json:"cropY"`
	VisibleWidth       int    `json:"visibleWidth"`
	VisibleHeight      int    `json:"visibleHeight"`
	Stride             int    `json:"stride"`
	StreamChanges      int    `json:"streamChanges"`
	AdapterDesc        string `json:"adapterDesc,omitempty"`
}

// DecodedFrame holds one decoded NV12 frame plus decode timing.
type DecodedFrame struct {
	Frame     *NV12Frame
	IsDXGI    bool
	DecodeDur time.Duration
}

// LatencyStats summarizes duration samples in milliseconds.
type LatencyStats struct {
	Count int     `json:"count"`
	MinMs float64 `json:"minMs"`
	AvgMs float64 `json:"avgMs"`
	P50Ms float64 `json:"p50Ms"`
	P95Ms float64 `json:"p95Ms"`
	P99Ms float64 `json:"p99Ms"`
	MaxMs float64 `json:"maxMs"`
}

// SummarizeDurations computes min/avg/p50/p95/p99/max in milliseconds.
func SummarizeDurations(durs []time.Duration) LatencyStats {
	if len(durs) == 0 {
		return LatencyStats{}
	}
	ms := make([]float64, len(durs))
	var sum float64
	for i, d := range durs {
		v := float64(d) / float64(time.Millisecond)
		ms[i] = v
		sum += v
	}
	slices.Sort(ms)
	pct := func(p float64) float64 {
		idx := int(math.Ceil(p*float64(len(ms)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(ms) {
			idx = len(ms) - 1
		}
		return ms[idx]
	}
	return LatencyStats{
		Count: len(ms),
		MinMs: ms[0],
		AvgMs: sum / float64(len(ms)),
		P50Ms: pct(0.50),
		P95Ms: pct(0.95),
		P99Ms: pct(0.99),
		MaxMs: ms[len(ms)-1],
	}
}

// FrameQualityReport holds luma PSNR/MAE and bottom-8-row green-border diagnostics.
type FrameQualityReport struct {
	LumaPSNR          float64 `json:"lumaPsnrDb"`
	LumaMAE           float64 `json:"lumaMae"`
	Bottom8YMAE       float64 `json:"bottom8YMae"`
	Bottom8GreenDelta float64 `json:"bottom8GreenDelta"` // positive if decoded bottom rows shift greenish (Y=U=V=0 -> RGB green)
	Bottom8LooksGreen bool    `json:"bottom8LooksGreen"`
}

// CompareNV12Frames compares decoded against reference (must match visible dimensions).
func CompareNV12Frames(ref, got *NV12Frame) FrameQualityReport {
	w := min(ref.Width, got.Width)
	h := min(ref.Height, got.Height)
	if w <= 0 || h <= 0 {
		return FrameQualityReport{}
	}
	var sumSq, sumAbs float64
	roff, goff := 0, 0
	for y := 0; y < h; y++ {
		ry := ref.Y[roff : roff+w]
		gy := got.Y[goff : goff+w]
		for x := 0; x < w; x++ {
			d := float64(int(gy[x]) - int(ry[x]))
			sumSq += d * d
			if d < 0 {
				sumAbs -= d
			} else {
				sumAbs += d
			}
		}
		roff += ref.YStride
		goff += got.YStride
	}
	n := float64(w * h)
	mse := sumSq / n
	psnr := 99.0
	if mse > 0 {
		psnr = 10.0 * math.Log10((255.0*255.0)/mse)
	}
	yStart := h - 8
	if yStart < 0 {
		yStart = 0
	}
	var bAbs, bCount float64
	roff, goff = yStart*ref.YStride, yStart*got.YStride
	for y := yStart; y < h; y++ {
		ry := ref.Y[roff : roff+w]
		gy := got.Y[goff : goff+w]
		for x := 0; x < w; x++ {
			d := int(gy[x]) - int(ry[x])
			if d < 0 {
				d = -d
			}
			bAbs += float64(d)
			bCount++
		}
		roff += ref.YStride
		goff += got.YStride
	}
	// In YUV, uninitialized zero padding (Y=0, U=0, V=0) converts to bright green.
	// Measure chroma deviation toward (U<32, V<32) in the bottom 4 chroma rows (8 luma rows).
	uvStart := yStart / 2
	uvH := h / 2
	var refG, gotG float64
	var uvCount float64
	roff, goff = uvStart*ref.UVStride, uvStart*got.UVStride
	for y := uvStart; y < uvH; y++ {
		ruv := ref.UV[roff : roff+w]
		guv := got.UV[goff : goff+w]
		for x := 0; x+1 < w; x += 2 {
			refG += float64(128-int(ruv[x])) + float64(128-int(ruv[x+1]))
			gotG += float64(128-int(guv[x])) + float64(128-int(guv[x+1]))
			uvCount += 2
		}
		roff += ref.UVStride
		goff += got.UVStride
	}
	var greenDelta float64
	if uvCount > 0 {
		greenDelta = (gotG - refG) / uvCount
	}
	return FrameQualityReport{
		LumaPSNR:          psnr,
		LumaMAE:           sumAbs / n,
		Bottom8YMAE:       bAbs / bCount,
		Bottom8GreenDelta: greenDelta,
		Bottom8LooksGreen: greenDelta > 25.0,
	}
}
