package audio

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"
)

// 20 ms contains exactly 10 and 20 cycles, so the two tones are orthogonal.
const verifyFrames = DefaultFrameSize

func verifyTone() []float32 {
	buf := make([]float32, 2*verifyFrames)
	for i := range verifyFrames {
		phase := 2 * math.Pi * 500 * float64(i) / DefaultSampleRate
		buf[2*i] = float32(0.25 * math.Sin(phase))
		buf[2*i+1] = float32(0.25 * math.Sin(2*phase))
	}
	return buf
}

// Measure in-phase and quadrature energy, allowing for a constant phase delay.
// A silent, swapped, mixed or badly damaged channel must fail.
func verifyStereo(pcm []float32) error {
	if len(pcm) != 2*verifyFrames {
		return fmt.Errorf("received %d samples, want %d", len(pcm), 2*verifyFrames)
	}
	for ch := range 2 {
		var power float64
		var re, im [2]float64
		for i := range verifyFrames {
			v := float64(pcm[i*2+ch])
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1 {
				return fmt.Errorf("invalid sample at %d, channel %d", i, ch)
			}
			power += v * v
			for j := range 2 {
				angle := 2 * math.Pi * float64(500*(j+1)*i) / DefaultSampleRate
				s, c := math.Sincos(angle)
				re[j] += v * c
				im[j] += v * s
			}
		}
		if power < 0.001*verifyFrames {
			return fmt.Errorf("channel %d too quiet (RMS %.5f)", ch, math.Sqrt(power/verifyFrames))
		}
		share := func(k int) float64 { return 2 * (re[k]*re[k] + im[k]*im[k]) / (verifyFrames * power) }
		if share(ch) < 0.93 || share(1-ch) > 0.0025 {
			return fmt.Errorf("channel %d: expected tone %.1f%%, other tone %.1f%%", ch, 100*share(ch), 100*share(1-ch))
		}
	}
	return nil
}

func TestVerifyStereoDetector(t *testing.T) {
	if err := verifyStereo(verifyTone()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"silent", "swapped", "mixed", "one-sided", "non-finite", "leak"} {
		pcm := verifyTone()
		for i := 0; i < len(pcm); i += 2 {
			switch tc {
			case "silent":
				pcm[i], pcm[i+1] = 0, 0
			case "swapped":
				pcm[i], pcm[i+1] = pcm[i+1], pcm[i]
			case "mixed":
				pcm[i], pcm[i+1] = (pcm[i]+pcm[i+1])/2, (pcm[i]+pcm[i+1])/2
			case "one-sided":
				pcm[i] = 0
			case "non-finite":
				pcm[i] = float32(math.NaN())
			case "leak":
				pcm[i] += 0.10 * pcm[i+1]
			}
		}
		if verifyStereo(pcm) == nil {
			t.Errorf("%s incorrectly accepted", tc)
		}
	}
}

func verifyStream(kind DeviceKind) *queueStream {
	return &queueStream{
		cfg:    StreamConfig{SampleRate: DefaultSampleRate, FrameSize: verifyFrames, Channels: 2, BufferDuration: DefaultBufferDuration},
		device: DeviceInfo{Kind: kind},
		ring:   NewFloat32Ring(verifyFrames * 8),
		ready:  make(chan struct{}, 1), done: make(chan struct{}),
	}
}

func verifyRead(t *testing.T, in *queueCapture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	got := make([]float32, verifyFrames*2)
	if err := in.ReadFrame(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := verifyStereo(got); err != nil {
		t.Fatal(err)
	}
}

func TestVerifySyntheticStream(t *testing.T) {
	out := &queuePlayback{verifyStream(DeviceKindPlayback)}
	in := &queueCapture{verifyStream(DeviceKindCapture)}
	size, err := queueBufferSamples(out.cfg)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, size)
	for frame := range 100 {
		if err := out.WriteFrame(verifyTone()); err != nil {
			t.Fatal(err)
		}
		for range queueBufferCount {
			out.playback(buf)
			// Split at a different stereo boundary on each frame.
			at := 2 * (1 + frame%(size/2-1))
			in.capture(buf[:at])
			in.capture(buf[at:])
		}
		verifyRead(t, in)
	}
	if in.Overruns() != 0 || out.Underflows() != 0 {
		t.Fatalf("overruns=%d underflows=%d", in.Overruns(), out.Underflows())
	}
	t.Log("100 synthetic frames, left 500 Hz / right 1000 Hz, no overruns or underflows")
}
