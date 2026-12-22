//go:build (android && cgo) || aaudio_test

package audio

import (
	"fmt"
	"math"
)

// Normalized AAudio I/O status codes shared between aaudio_android.go and unit tests.
const (
	aaudioStatusOK           = 0
	aaudioStatusTimeout      = 1
	aaudioStatusDisconnected = 2
	aaudioStatusError        = 3
)

// aaudioOpenAttempt describes one concrete AAudio stream configuration fallback step.
type aaudioOpenAttempt struct {
	channels int
	format   SampleFormat
	lowLat   bool
}

// aaudioOpenAttempts returns the ordered fallback matrix for opening an AAudio stream:
// prefer float32 + low-latency + requested channel count, then fall back to normal latency,
// PCM_I16 (for older/low-end HALs), and finally mono playback if stereo is rejected.
func aaudioOpenAttempts(kind DeviceKind, requestedChannels int) []aaudioOpenAttempt {
	if requestedChannels != 1 && requestedChannels != 2 {
		requestedChannels = 2
		if kind == DeviceKindCapture {
			requestedChannels = 1
		}
	}
	chList := []int{requestedChannels}
	if kind == DeviceKindPlayback && requestedChannels == 2 {
		chList = append(chList, 1)
	}
	var out []aaudioOpenAttempt
	for _, ch := range chList {
		for _, f := range []SampleFormat{SampleFormatFloat32, SampleFormatInt16} {
			for _, low := range []bool{true, false} {
				out = append(out, aaudioOpenAttempt{
					channels: ch,
					format:   f,
					lowLat:   low,
				})
			}
		}
	}
	return out
}

// aaudioChunkFrames chooses a bounded hardware I/O chunk size (~20 ms when possible,
// clamped to [10 ms, 50 ms] and aligned to burst size if reasonable).
func aaudioChunkFrames(hwRate, framesPerBurst int) int {
	if hwRate <= 0 {
		hwRate = DefaultSampleRate
	}
	target := max(1, hwRate/50) // 20 ms
	minFrames := max(1, hwRate/100)
	maxFrames := max(minFrames, hwRate/20)
	if framesPerBurst > 0 {
		if framesPerBurst > maxFrames {
			return maxFrames
		}
		// Pick the smallest multiple of framesPerBurst that reaches ~20 ms, clamped to maxFrames.
		n := ((target + framesPerBurst - 1) / framesPerBurst) * framesPerBurst
		if n < minFrames {
			n = minFrames
		}
		if n > maxFrames {
			n = maxFrames
		}
		return n
	}
	return target
}

// aaudioMapResult converts a normalized AAudio status + frame count into a Go error.
// Timeout returns (0, nil) so the worker checks shutdown state without disconnecting the stream.
func aaudioMapResult(op string, status, frames int, detail string) (int, error) {
	switch status {
	case aaudioStatusOK:
		if frames < 0 {
			return 0, fmt.Errorf("voice/audio: %s returned negative frames %d", op, frames)
		}
		return frames, nil
	case aaudioStatusTimeout:
		return 0, nil
	case aaudioStatusDisconnected:
		if detail != "" {
			return 0, fmt.Errorf("%w: %s disconnected (%s)", ErrDeviceInvalidated, op, detail)
		}
		return 0, fmt.Errorf("%w: %s disconnected", ErrDeviceInvalidated, op)
	default:
		if detail != "" {
			return 0, fmt.Errorf("voice/audio: %s failed: %s", op, detail)
		}
		return 0, fmt.Errorf("voice/audio: %s failed (status=%d)", op, status)
	}
}

// aaudioConverter adapts between arbitrary hardware AAudio PCM parameters (e.g. Bluetooth
// SCO 8/16 kHz PCM_I16 mono) and queueStream's fixed target format (48 kHz float32) with
// preallocated scratch buffers so the steady-state I/O loop performs zero heap allocations.
type aaudioConverter struct {
	kind       DeviceKind
	appRate    int
	appChans   int
	hwRate     int
	hwChans    int
	hwFormat   SampleFormat
	chunkBytes int

	resampler *LinearResampler

	// Capture path: raw bytes -> hwF32 -> chanF32 (at hwRate, appChans) -> outF32 (at appRate, appChans)
	// Playback path: pullF32 (at appRate, appChans) -> chanF32 (at appRate, hwChans) -> hwF32 (at hwRate, hwChans) -> raw bytes
	rawBuf  []byte
	hwF32   []float32
	chanF32 []float32
	outF32  []float32
	pullF32 []float32

	// Playback carryover tracks partially written raw hardware bytes across timed-out writes.
	pendingOff int
	pendingEnd int
}

func newAAudioConverter(kind DeviceKind, appRate, appChans, appFrameSize, hwRate, hwChans int, hwFormat SampleFormat, hwChunkFrames int) (*aaudioConverter, error) {
	if appRate <= 0 || hwRate <= 0 {
		return nil, fmt.Errorf("voice/audio: invalid sample rates app=%d hw=%d", appRate, hwRate)
	}
	if appChans <= 0 || hwChans <= 0 {
		return nil, fmt.Errorf("voice/audio: invalid channel counts app=%d hw=%d", appChans, hwChans)
	}
	if hwFormat != SampleFormatFloat32 && hwFormat != SampleFormatInt16 {
		return nil, fmt.Errorf("voice/audio: unsupported AAudio sample format %s", hwFormat)
	}
	if appFrameSize <= 0 {
		appFrameSize = DefaultFrameSize
	}
	if hwChunkFrames <= 0 {
		hwChunkFrames = aaudioChunkFrames(hwRate, 0)
	}

	bps := hwFormat.BytesPerSample()
	c := &aaudioConverter{
		kind:     kind,
		appRate:  appRate,
		appChans: appChans,
		hwRate:   hwRate,
		hwChans:  hwChans,
		hwFormat: hwFormat,
	}

	if kind == DeviceKindCapture {
		if hwRate != appRate {
			r, err := NewLinearResampler(hwRate, appRate, appChans)
			if err != nil {
				return nil, err
			}
			c.resampler = r
		}
		hwSamples := hwChunkFrames * hwChans
		c.rawBuf = make([]byte, hwSamples*bps)
		c.hwF32 = make([]float32, hwSamples)
		c.chanF32 = make([]float32, hwChunkFrames*appChans)
		outCap := hwChunkFrames * appChans
		if c.resampler != nil {
			outCap = max(outCap, c.resampler.MaxOutputSamples(len(c.chanF32)))
		}
		c.outF32 = make([]float32, outCap)
	} else {
		if appRate != hwRate {
			r, err := NewLinearResampler(appRate, hwRate, hwChans)
			if err != nil {
				return nil, err
			}
			c.resampler = r
		}
		// Compute the number of app-rate frames to pull per chunk so the resampled hardware
		// buffer fills at least hwChunkFrames without growing unboundedly.
		pullFrames := hwChunkFrames
		if appRate != hwRate {
			pullFrames = max(1, int(math.Ceil(float64(hwChunkFrames)*float64(appRate)/float64(hwRate)))+2)
		}
		// Cap pullFrames to a modest window (never smaller than appFrameSize if rates match closely).
		if pullFrames > appFrameSize*4 {
			pullFrames = appFrameSize * 4
		}
		c.pullF32 = make([]float32, pullFrames*appChans)
		c.chanF32 = make([]float32, pullFrames*hwChans)
		hwCap := len(c.chanF32)
		if c.resampler != nil {
			hwCap = max(hwCap, c.resampler.MaxOutputSamples(len(c.chanF32)))
		}
		c.hwF32 = make([]float32, hwCap)
		c.rawBuf = make([]byte, hwCap*bps)
		c.chunkBytes = hwChunkFrames * hwChans * bps
	}
	return c, nil
}

// captureBuffer returns the full preallocated capture byte slice for AAudioStream_read.
func (c *aaudioConverter) captureBuffer() []byte {
	return c.rawBuf
}

// convertCapture decodes hwFrames from rawBuf into float32 PCM at (appRate, appChans).
func (c *aaudioConverter) convertCapture(hwFrames int) []float32 {
	if hwFrames <= 0 {
		return nil
	}
	bps := c.hwFormat.BytesPerSample()
	byteCount := hwFrames * c.hwChans * bps
	if byteCount > len(c.rawBuf) {
		byteCount = len(c.rawBuf)
	}
	nHW := DecodePCMToFloat32(c.rawBuf[:byteCount], c.hwFormat, c.hwF32)
	nCh := ConvertChannels(c.hwF32[:nHW], c.hwChans, c.appChans, c.chanF32)
	if c.resampler == nil {
		return c.chanF32[:nCh]
	}
	nOut := c.resampler.Process(c.chanF32[:nCh], c.outF32)
	return c.outF32[:nOut]
}

// preparePlayback returns the slice of encoded hardware bytes ready for AAudioStream_write
// and the frame count contained in it. If a previous write was partial or timed out,
// carryover bytes are returned first without pulling new audio from pullFn.
func (c *aaudioConverter) preparePlayback(pullFn func(dst []float32)) ([]byte, int) {
	if c.pendingOff >= c.pendingEnd {
		pullFn(c.pullF32)
		nCh := ConvertChannels(c.pullF32, c.appChans, c.hwChans, c.chanF32)
		var hwSamples []float32
		if c.resampler == nil {
			hwSamples = c.chanF32[:nCh]
		} else {
			nOut := c.resampler.Process(c.chanF32[:nCh], c.hwF32)
			hwSamples = c.hwF32[:nOut]
		}
		if len(hwSamples) == 0 {
			// Rare phase edge case on extreme upsampling ratios: emit one frame of silence rather than spinning.
			clear(c.rawBuf[:c.hwChans*c.hwFormat.BytesPerSample()])
			c.pendingOff = 0
			c.pendingEnd = c.hwChans * c.hwFormat.BytesPerSample()
		} else {
			c.pendingOff = 0
			c.pendingEnd = EncodeFloat32ToPCM(hwSamples, c.hwFormat, c.rawBuf)
		}
	}
	frameBytes := c.hwChans * c.hwFormat.BytesPerSample()
	rem := c.rawBuf[c.pendingOff:c.pendingEnd]
	frames := len(rem) / frameBytes
	if frames <= 0 {
		c.pendingOff = 0
		c.pendingEnd = 0
		return nil, 0
	}
	return rem[:frames*frameBytes], frames
}

// commitPlayback advances the carryover offset by the number of frames actually written.
func (c *aaudioConverter) commitPlayback(writtenFrames int) {
	if writtenFrames <= 0 {
		return
	}
	frameBytes := c.hwChans * c.hwFormat.BytesPerSample()
	c.pendingOff += writtenFrames * frameBytes
	if c.pendingOff >= c.pendingEnd {
		c.pendingOff = 0
		c.pendingEnd = 0
	}
}

// hasPendingPlayback reports whether unconsumed bytes remain from a partial write.
func (c *aaudioConverter) hasPendingPlayback() bool {
	return c.pendingOff < c.pendingEnd
}
