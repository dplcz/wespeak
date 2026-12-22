//go:build (android && cgo) || aaudio_test

package audio

import (
	"errors"
	"math"
	"testing"
)

func TestAAudioOpenAttemptsFallbackOrder(t *testing.T) {
	play := aaudioOpenAttempts(DeviceKindPlayback, 2)
	if len(play) != 8 {
		t.Fatalf("expected 8 playback attempts, got %d: %+v", len(play), play)
	}
	wantFirst := aaudioOpenAttempt{channels: 2, format: SampleFormatFloat32, lowLat: true}
	wantLast := aaudioOpenAttempt{channels: 1, format: SampleFormatInt16, lowLat: false}
	if play[0] != wantFirst || play[len(play)-1] != wantLast {
		t.Fatalf("unexpected playback fallback bounds: first=%+v last=%+v", play[0], play[len(play)-1])
	}

	capAttempts := aaudioOpenAttempts(DeviceKindCapture, 1)
	if len(capAttempts) != 4 {
		t.Fatalf("expected 4 capture attempts, got %d: %+v", len(capAttempts), capAttempts)
	}
	if capAttempts[0] != (aaudioOpenAttempt{channels: 1, format: SampleFormatFloat32, lowLat: true}) {
		t.Fatalf("unexpected first capture attempt: %+v", capAttempts[0])
	}
}

func TestAAudioChunkFrames(t *testing.T) {
	cases := []struct {
		name   string
		hwRate int
		burst  int
		want   int
	}{
		{"48k_no_burst", 48000, 0, 960},
		{"48k_burst_192", 48000, 192, 960},
		{"48k_burst_256", 48000, 256, 1024},
		{"16k_sco_burst_160", 16000, 160, 320},
		{"8k_sco_no_burst", 8000, 0, 160},
		{"huge_burst_clamped", 48000, 8192, 2400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := aaudioChunkFrames(tc.hwRate, tc.burst); got != tc.want {
				t.Fatalf("aaudioChunkFrames(%d, %d) = %d, want %d", tc.hwRate, tc.burst, got, tc.want)
			}
		})
	}
}

func TestAAudioMapResult(t *testing.T) {
	if n, err := aaudioMapResult("read", aaudioStatusOK, 240, "OK"); err != nil || n != 240 {
		t.Fatalf("OK got (%d, %v), want (240, nil)", n, err)
	}
	if n, err := aaudioMapResult("read", aaudioStatusTimeout, 0, "TIMEOUT"); err != nil || n != 0 {
		t.Fatalf("TIMEOUT got (%d, %v), want (0, nil)", n, err)
	}
	if _, err := aaudioMapResult("read", aaudioStatusDisconnected, 0, "DISCONNECTED"); !errors.Is(err, ErrDeviceInvalidated) {
		t.Fatalf("DISCONNECTED err = %v, want ErrDeviceInvalidated", err)
	}
	if _, err := aaudioMapResult("write", aaudioStatusError, 0, "UNAVAILABLE"); err == nil || errors.Is(err, ErrDeviceInvalidated) {
		t.Fatalf("ERROR err = %v, want non-invalidated error", err)
	}
}

func TestAAudioConverterCaptureResampleFromSCO(t *testing.T) {
	for _, hwRate := range []int{8000, 16000, 44100, 48000} {
		t.Run("rate_"+itoa(hwRate), func(t *testing.T) {
			chunk := aaudioChunkFrames(hwRate, 0)
			conv, err := newAAudioConverter(DeviceKindCapture, 48000, 1, 960, hwRate, 1, SampleFormatInt16, chunk)
			if err != nil {
				t.Fatal(err)
			}
			in := make([]float32, chunk)
			var totalOut int
			var lastVal float32
			for iter := 0; iter < 10; iter++ {
				for i := range in {
					in[i] = 0.25
				}
				EncodeFloat32ToPCM(in, SampleFormatInt16, conv.captureBuffer())
				out := conv.convertCapture(chunk)
				totalOut += len(out)
				if len(out) > 0 {
					lastVal = out[len(out)-1]
				}
			}
			// 10 * 20ms = 200ms @ 48 kHz = ~9600 samples.
			if totalOut < 9300 || totalOut > 9700 {
				t.Fatalf("unexpected total resampled samples for hwRate=%d: %d", hwRate, totalOut)
			}
			if math.Abs(float64(lastVal-0.25)) > 0.01 {
				t.Fatalf("unexpected resampled DC amplitude for hwRate=%d: %.4f", hwRate, lastVal)
			}
		})
	}
}

func TestAAudioConverterPlaybackCarryoverAndDownsample(t *testing.T) {
	chunk := aaudioChunkFrames(16000, 0) // 320 frames @ 16 kHz mono PCM_I16
	conv, err := newAAudioConverter(DeviceKindPlayback, 48000, 2, 960, 16000, 1, SampleFormatInt16, chunk)
	if err != nil {
		t.Fatal(err)
	}

	pulls := 0
	pullFn := func(dst []float32) {
		pulls++
		for i := range dst {
			dst[i] = 0.5
		}
	}

	raw1, frames1 := conv.preparePlayback(pullFn)
	if pulls != 1 || frames1 <= 0 || len(raw1) != frames1*2 {
		t.Fatalf("initial preparePlayback got pulls=%d frames=%d len=%d", pulls, frames1, len(raw1))
	}

	// Simulate a partial write (first 100 frames) and a timeout (0 frames).
	conv.commitPlayback(100)
	if !conv.hasPendingPlayback() {
		t.Fatal("expected pending playback bytes after partial write")
	}
	raw2, frames2 := conv.preparePlayback(pullFn)
	if pulls != 1 {
		t.Fatalf("must reuse carryover bytes without pulling new audio, pulls=%d", pulls)
	}
	if frames2 != frames1-100 || len(raw2) != frames2*2 {
		t.Fatalf("carryover mismatch: got frames=%d len=%d, want %d", frames2, len(raw2), frames1-100)
	}

	// Timeout writing 0 frames keeps carryover intact.
	conv.commitPlayback(0)
	raw3, frames3 := conv.preparePlayback(pullFn)
	if pulls != 1 || frames3 != frames2 || len(raw3) != len(raw2) {
		t.Fatalf("zero-frame commit corrupted carryover: pulls=%d frames=%d want=%d", pulls, frames3, frames2)
	}

	// Completing the remaining frames clears carryover and triggers next pull.
	conv.commitPlayback(frames3)
	if conv.hasPendingPlayback() {
		t.Fatal("expected carryover cleared after writing all frames")
	}
	_, frames4 := conv.preparePlayback(pullFn)
	if pulls != 2 || frames4 <= 0 {
		t.Fatalf("expected second pull after carryover drained, pulls=%d frames=%d", pulls, frames4)
	}

	// Verify decoded sample value stayed close to 0.5 after stereo->mono + 48k->16k + PCM_I16.
	decoded := make([]float32, frames4)
	DecodePCMToFloat32(raw1[:200], SampleFormatInt16, decoded)
	if math.Abs(float64(decoded[10]-0.5)) > 0.01 {
		t.Fatalf("unexpected playback sample amplitude %.4f, want ~0.5", decoded[10])
	}
}

func TestAAudioConverterZeroAllocSteadyState(t *testing.T) {
	capConv, err := newAAudioConverter(DeviceKindCapture, 48000, 1, 960, 16000, 1, SampleFormatInt16, 320)
	if err != nil {
		t.Fatal(err)
	}
	capAlloc := testing.AllocsPerRun(100, func() {
		_ = capConv.convertCapture(320)
	})
	if capAlloc != 0 {
		t.Fatalf("capture converter allocated %.2f times per run, want 0", capAlloc)
	}

	playConv, err := newAAudioConverter(DeviceKindPlayback, 48000, 2, 960, 48000, 2, SampleFormatFloat32, 960)
	if err != nil {
		t.Fatal(err)
	}
	pull := func(dst []float32) { clear(dst) }
	playAlloc := testing.AllocsPerRun(100, func() {
		_, n := playConv.preparePlayback(pull)
		playConv.commitPlayback(n)
	})
	if playAlloc != 0 {
		t.Fatalf("playback converter allocated %.2f times per run, want 0", playAlloc)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
