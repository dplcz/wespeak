package audio

import (
	"encoding/binary"
	"fmt"
	"math"
)

// SampleFormat identifies raw hardware PCM sample encodings encountered when falling back to WASAPI MixFormat.
type SampleFormat uint8

const (
	SampleFormatFloat32 SampleFormat = iota
	SampleFormatInt16
	SampleFormatInt24
	SampleFormatInt32
)

func (f SampleFormat) BytesPerSample() int {
	switch f {
	case SampleFormatFloat32, SampleFormatInt32:
		return 4
	case SampleFormatInt24:
		return 3
	case SampleFormatInt16:
		return 2
	default:
		return 0
	}
}

func (f SampleFormat) String() string {
	switch f {
	case SampleFormatFloat32:
		return "float32"
	case SampleFormatInt16:
		return "int16"
	case SampleFormatInt24:
		return "int24"
	case SampleFormatInt32:
		return "int32"
	default:
		return fmt.Sprintf("SampleFormat(%d)", uint8(f))
	}
}

// DecodePCMToFloat32 decodes interleaved raw little-endian PCM bytes into normalized float32 samples in [-1, 1].
// Returns the number of float32 samples written (frames * channels).
func DecodePCMToFloat32(src []byte, format SampleFormat, dst []float32) int {
	bps := format.BytesPerSample()
	if bps == 0 {
		return 0
	}
	n := len(src) / bps
	if n > len(dst) {
		n = len(dst)
	}
	switch format {
	case SampleFormatFloat32:
		for i := 0; i < n; i++ {
			bits := binary.LittleEndian.Uint32(src[i*4 : i*4+4])
			dst[i] = math.Float32frombits(bits)
		}
	case SampleFormatInt16:
		for i := 0; i < n; i++ {
			v := int16(binary.LittleEndian.Uint16(src[i*2 : i*2+2]))
			dst[i] = float32(v) / 32768.0
		}
	case SampleFormatInt24:
		for i := 0; i < n; i++ {
			off := i * 3
			u := uint32(src[off]) | uint32(src[off+1])<<8 | uint32(src[off+2])<<16
			if u&0x800000 != 0 {
				u |= 0xFF000000 // sign-extend 24-bit to int32
			}
			dst[i] = float32(int32(u)) / 8388608.0
		}
	case SampleFormatInt32:
		for i := 0; i < n; i++ {
			v := int32(binary.LittleEndian.Uint32(src[i*4 : i*4+4]))
			dst[i] = float32(float64(v) / 2147483648.0)
		}
	}
	return n
}

// EncodeFloat32ToPCM encodes normalized float32 samples in [-1, 1] into interleaved raw little-endian PCM bytes.
// Returns the number of bytes written.
func EncodeFloat32ToPCM(src []float32, format SampleFormat, dst []byte) int {
	bps := format.BytesPerSample()
	if bps == 0 {
		return 0
	}
	n := len(src)
	if maxN := len(dst) / bps; n > maxN {
		n = maxN
	}
	switch format {
	case SampleFormatFloat32:
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint32(dst[i*4:i*4+4], math.Float32bits(clampFloat32(src[i])))
		}
	case SampleFormatInt16:
		for i := 0; i < n; i++ {
			v := int16(math.Round(float64(clampFloat32(src[i])) * 32767.0))
			binary.LittleEndian.PutUint16(dst[i*2:i*2+2], uint16(v))
		}
	case SampleFormatInt24:
		for i := 0; i < n; i++ {
			v := int32(math.Round(float64(clampFloat32(src[i])) * 8388607.0))
			off := i * 3
			dst[off] = byte(v)
			dst[off+1] = byte(v >> 8)
			dst[off+2] = byte(v >> 16)
		}
	case SampleFormatInt32:
		for i := 0; i < n; i++ {
			v := int32(math.Round(float64(clampFloat32(src[i])) * 2147483647.0))
			binary.LittleEndian.PutUint32(dst[i*4:i*4+4], uint32(v))
		}
	}
	return n * bps
}

// ConvertChannels remaps interleaved float32 PCM from srcChans to dstChans into dst.
// Returns total samples written (frames * dstChans).
func ConvertChannels(src []float32, srcChans, dstChans int, dst []float32) int {
	if srcChans <= 0 || dstChans <= 0 {
		return 0
	}
	frames := len(src) / srcChans
	if maxFrames := len(dst) / dstChans; frames > maxFrames {
		frames = maxFrames
	}
	if srcChans == dstChans {
		n := frames * dstChans
		copy(dst[:n], src[:n])
		return n
	}

	switch {
	case srcChans == 1 && dstChans == 2:
		for i := 0; i < frames; i++ {
			s := src[i]
			dst[i*2] = s
			dst[i*2+1] = s
		}
	case srcChans == 2 && dstChans == 1:
		for i := 0; i < frames; i++ {
			dst[i] = 0.5 * (src[i*2] + src[i*2+1])
		}
	case dstChans == 1:
		inv := float32(1.0 / float64(srcChans))
		for i := 0; i < frames; i++ {
			var sum float32
			base := i * srcChans
			for c := 0; c < srcChans; c++ {
				sum += src[base+c]
			}
			dst[i] = sum * inv
		}
	case dstChans == 2 && srcChans > 2:
		// Use front Left/Right channels from multichannel endpoints.
		for i := 0; i < frames; i++ {
			base := i * srcChans
			dst[i*2] = src[base]
			dst[i*2+1] = src[base+1]
		}
	default:
		// General multichannel expansion (e.g. mono/stereo -> 4ch/6ch/8ch hardware):
		// populate front channels and zero surround channels.
		for i := 0; i < frames; i++ {
			sBase := i * srcChans
			dBase := i * dstChans
			for c := 0; c < dstChans; c++ {
				if c < srcChans {
					dst[dBase+c] = src[sBase+c]
				} else if srcChans == 1 && c == 1 {
					dst[dBase+c] = src[sBase]
				} else {
					dst[dBase+c] = 0
				}
			}
		}
	}
	return frames * dstChans
}

// LinearResampler performs stateful streaming linear sample-rate conversion for interleaved float32 PCM.
// Designed as a lightweight, zero-allocation fallback when WASAPI AUTOCONVERTPCM is unavailable.
type LinearResampler struct {
	srcRate   int
	dstRate   int
	chans     int
	ratio     float64 // srcRate / dstRate (input frames consumed per output frame)
	pos       float64 // fractional input frame position relative to current input chunk
	prevFrame []float32
	hasPrev   bool
}

// NewLinearResampler creates a streaming resampler from srcRate to dstRate for chans interleaved channels.
func NewLinearResampler(srcRate, dstRate, chans int) (*LinearResampler, error) {
	if srcRate <= 0 || dstRate <= 0 {
		return nil, fmt.Errorf("voice/audio: invalid resample rates %d -> %d", srcRate, dstRate)
	}
	if chans <= 0 || chans > 16 {
		return nil, fmt.Errorf("voice/audio: invalid resampler channel count %d", chans)
	}
	return &LinearResampler{
		srcRate:   srcRate,
		dstRate:   dstRate,
		chans:     chans,
		ratio:     float64(srcRate) / float64(dstRate),
		prevFrame: make([]float32, chans),
	}, nil
}

// Reset clears fractional phase and boundary state.
func (r *LinearResampler) Reset() {
	r.pos = 0
	r.hasPrev = false
	clear(r.prevFrame)
}

// MaxOutputSamples returns a safe upper bound on float32 samples Process may write for inputSamples.
func (r *LinearResampler) MaxOutputSamples(inputSamples int) int {
	inFrames := inputSamples / r.chans
	if inFrames == 0 {
		return 0
	}
	outFrames := int(math.Ceil(float64(inFrames)/r.ratio)) + 2
	return outFrames * r.chans
}

// Process resamples src into dst and returns the number of float32 samples written (outFrames * chans).
func (r *LinearResampler) Process(src, dst []float32) int {
	inFrames := len(src) / r.chans
	if inFrames == 0 {
		return 0
	}
	if r.srcRate == r.dstRate {
		n := inFrames * r.chans
		if n > len(dst) {
			n = (len(dst) / r.chans) * r.chans
		}
		copy(dst[:n], src[:n])
		return n
	}

	maxOutFrames := len(dst) / r.chans
	outFrames := 0
	ch := r.chans

	// Interpolate across previous chunk's final frame when pos < 0 (rare) or between [i, i+1].
	for outFrames < maxOutFrames {
		idx := int(math.Floor(r.pos))
		if idx >= inFrames-1 {
			break
		}
		frac := float32(r.pos - float64(idx))
		outBase := outFrames * ch
		if idx < 0 {
			for c := 0; c < ch; c++ {
				a := r.prevFrame[c]
				b := src[c]
				dst[outBase+c] = a + (b-a)*frac
			}
		} else {
			base0 := idx * ch
			base1 := (idx + 1) * ch
			for c := 0; c < ch; c++ {
				a := src[base0+c]
				b := src[base1+c]
				dst[outBase+c] = a + (b-a)*frac
			}
		}
		outFrames++
		r.pos += r.ratio
	}

	// Preserve the last frame of src so the next chunk seamlessly interpolates from prevFrame -> nextSrc[0].
	lastBase := (inFrames - 1) * ch
	copy(r.prevFrame, src[lastBase:lastBase+ch])
	r.hasPrev = true
	// Shift pos into the next chunk's coordinate space: old index (inFrames-1) becomes -1.
	r.pos -= float64(inFrames)
	if r.pos < -1.0 {
		r.pos = -1.0
	}
	return outFrames * ch
}

func clampFloat32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	if v > 1.0 {
		return 1.0
	}
	if v < -1.0 {
		return -1.0
	}
	return v
}
