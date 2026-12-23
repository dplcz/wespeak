package pipeline

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sync"
	"testing"
)

// Independent deterministic sources with a speech-like low-pass envelope.
// The tests use the public frame interface, without priming filter state.
func echoSignal(frames int, seed int64) []float32 {
	rng := rand.New(rand.NewSource(seed))
	samples := make([]float32, frames*echoFrame)
	var prev float32
	for i := range samples {
		prev = 0.76*prev + 0.24*(2*rng.Float32()-1)
		samples[i] = prev * float32(0.48+0.15*math.Sin(float64(i)*0.0011))
	}
	return samples
}

func echoAt(signal []float32, index int) float32 {
	if index < 0 || index >= len(signal) {
		return 0
	}
	return signal[index]
}

func echoDB(before, after float64) float64 { return 10 * math.Log10((before+1e-20)/(after+1e-20)) }

func TestEchoDelayedPaths(t *testing.T) {
	for _, tc := range []struct {
		delay            int
		gain, reflection float32
	}{
		{0, 0.12, 0}, {67, 0.07, 0.02}, {960, 0.8, 0.2}, {2925, -0.36, -0.10}, {9481, 0.11, 0.035}, {14400, 0.25, 0},
	} {
		t.Run(fmt.Sprint(tc.delay), func(t *testing.T) {
			const frames = 70
			ref := echoSignal(frames, 43)
			aec := NewEchoCanceller()
			var mic [echoFrame]float32
			var before, after float64
			for k := range frames {
				offset := k * echoFrame
				aec.PushPlayback(ref[offset:offset+echoFrame], 1)
				for i := range mic {
					pos := offset + i - tc.delay
					mic[i] = tc.gain*echoAt(ref, pos) + tc.reflection*echoAt(ref, pos-107)
					if k >= 40 {
						before += float64(mic[i] * mic[i])
					}
				}
				aec.ProcessCapture(mic[:], 1)
				if k >= 40 {
					for _, v := range mic {
						after += float64(v * v)
					}
				}
			}
			db := echoDB(before, after)
			t.Logf("echo attenuation %.1f dB", db)
			if !(db >= 18) {
				t.Fatalf("poor cancellation %.1f dB", db)
			}
		})
	}
}

func TestEchoDoubleTalkAndQuietNearEnd(t *testing.T) {
	const frames = 90
	ref, near := echoSignal(frames, 31), echoSignal(frames, 55)
	aec := NewEchoCanceller()
	var mic [echoFrame]float32
	var nearPower, errorPower float64
	for k := range frames {
		offset := k * echoFrame
		if k >= 58 {
			clear(ref[offset : offset+echoFrame])
		}
		aec.PushPlayback(ref[offset:offset+echoFrame], 1)
		for i := range mic {
			idx := offset + i
			mic[i] = 0.45*echoAt(ref, idx-1717) + 0.08*echoAt(ref, idx-1781)
			if k >= 25 {
				mic[i] += 0.6 * near[idx]
			}
		}
		aec.ProcessCapture(mic[:], 1)
		for i, v := range mic {
			want := 0.6 * near[offset+i]
			if k >= 25 && k < 58 {
				nearPower += float64(want * want)
				errorPower += float64((v - want) * (v - want))
			}
			if k >= 61 && v != want {
				t.Fatalf("near end changed after playback stopped at %d", k)
			}
		}
	}
	db := echoDB(nearPower, errorPower)
	t.Logf("double-talk near-end signal to error %.1f dB", db)
	if !(db >= 20) {
		t.Fatalf("double-talk signal to error %.1f dB", db)
	}
}

func TestEchoStereoAndRealignment(t *testing.T) {
	const frames = 110
	ref := echoSignal(frames, 76)
	aec := NewEchoCanceller()
	var out, in [2 * echoFrame]float32
	for k := range frames {
		offset := k * echoFrame
		delay := 3*echoFrame + 17
		if k >= 30 {
			delay = 7*echoFrame + 23
		}
		if k >= 62 {
			delay += (k - 62) / 2
		}
		gain := float32(0.33)
		if k >= 80 {
			gain = 0.09
		}
		for i := range echoFrame {
			v := ref[offset+i]
			out[2*i], out[2*i+1] = 0.75*v, 1.25*v
			v = gain * echoAt(ref, offset+i-delay)
			in[2*i], in[2*i+1] = v, 0.6*v
		}
		aec.PushPlayback(out[:], 2)
		clear(out[:]) // the render callback reuses its buffer
		aec.ProcessCapture(in[:], 2)
		if k >= 18 && k < 30 || k >= 50 {
			rms, _ := ComputeAudioLevel(in[:])
			if !(rms < -60) {
				t.Fatalf("stereo residual %.1f dBFS frame %d", rms, k)
			}
		}
	}
}

func TestEchoBypassAndReset(t *testing.T) {
	aec := NewEchoCanceller()
	ref := echoSignal(1, 12)
	original := slices.Clone(ref)
	aec.ProcessCapture(ref, 1)
	if !slices.Equal(ref, original) {
		t.Fatal("no-reference capture was changed")
	}
	var zero [echoFrame]float32
	aec.PushPlayback(ref, 1)
	aec.ProcessCapture(zero[:], 1)
	if zero != ([echoFrame]float32{}) {
		t.Fatal("silent microphone gained a signal")
	}
	aec.PushPlayback(ref, 1)
	aec.ProcessCapture(ref, 1)
	if rms, _ := ComputeAudioLevel(ref); !(rms < -75) {
		t.Fatalf("failed to acquire echo: %.1f", rms)
	}
	aec.Reset()
	copy(ref, original)
	aec.ProcessCapture(ref, 1)
	if !slices.Equal(ref, original) {
		t.Fatal("stale echo after reset")
	}
	for _, ch := range []int{-1, 0, 1, 2, 3} {
		aec.PushPlayback(ref[:20], ch)
		aec.ProcessCapture(ref[:20], ch)
	}
	if !slices.Equal(ref, original) {
		t.Fatal("invalid length modified microphone")
	}
}

func TestEchoRejectsUnrelatedPlayback(t *testing.T) {
	const frames = 60
	aec := NewEchoCanceller()
	near, far := echoSignal(frames, 72), echoSignal(frames, 28)
	original := slices.Clone(near)
	for i := 0; i < len(near); i += echoFrame {
		aec.PushPlayback(far[i:i+echoFrame], 1)
		aec.ProcessCapture(near[i:i+echoFrame], 1)
	}
	if !slices.Equal(near, original) {
		t.Fatal("unrelated playback attenuated near-end speech")
	}
}

func TestEchoPlaybackTiming(t *testing.T) {
	// A capture device can deliver two frames between consecutive writes.
	// Valid pending reference audio should still be consumed once each.
	aec := NewEchoCanceller()
	far := echoSignal(40, 66)
	var mic [echoFrame]float32
	for i := 0; i < len(far); i += 2 * echoFrame {
		aec.PushPlayback(far[i:i+echoFrame], 1)
		aec.PushPlayback(far[i+echoFrame:i+2*echoFrame], 1)
		for k := range 2 {
			offset := i + k*echoFrame
			copy(mic[:], far[offset:offset+echoFrame])
			aec.ProcessCapture(mic[:], 1)
			if rms, _ := ComputeAudioLevel(mic[:]); !(rms < -75) {
				t.Fatalf("unconsumed echo at sample %d", offset)
			}
		}
	}
	// After the last pending frame, a matching old signal is no longer
	// evidence of echo. It must not be cancelled a second time.
	last := far[len(far)-echoFrame:]
	copy(mic[:], last)
	aec.ProcessCapture(mic[:], 1)
	if !slices.Equal(mic[:], last) {
		t.Fatal("stale playback reference was reused")
	}
}

func TestEchoSilentFarEnd(t *testing.T) {
	aec := NewEchoCanceller()
	near := echoSignal(1, 7)
	want := slices.Clone(near)
	var silent [echoFrame]float32
	for range 20 {
		aec.PushPlayback(silent[:], 1)
		aec.ProcessCapture(near, 1)
	}
	if !slices.Equal(near, want) {
		t.Fatal("near end altered during far-end silence")
	}
}

// Repetitive content can have multiple equally strong correlation peaks.
// A bursty capture clock must not repeatedly run out of aligned samples.
func TestEchoPeriodicJitter(t *testing.T) {
	var ref, mic [echoFrame]float32
	for i := range ref {
		x := 2 * math.Pi * float64(i) / echoFrame
		ref[i] = float32(0.09 * (math.Sin(7*x) + math.Sin(22*x) + math.Sin(53*x)))
	}
	for _, delay := range []int{0, 1, 3, 37, 273, 912} {
		aec := NewEchoCanceller()
		for range 3 {
			aec.PushPlayback(ref[:], 1)
		}
		var raw, filtered float64
		for frame := range 44 {
			if frame%3 == 0 {
				for range 3 {
					aec.PushPlayback(ref[:], 1)
				}
			}
			for i := range mic {
				mic[i] = 0.45 * ref[(i+echoFrame-delay)%echoFrame]
				if frame >= 8 {
					raw += float64(mic[i] * mic[i])
				}
			}
			aec.ProcessCapture(mic[:], 1)
			if frame >= 8 {
				for _, x := range mic {
					filtered += float64(x * x)
				}
			}
		}
		if db := echoDB(raw, filtered); !(db >= 20) {
			t.Errorf("delay %d: %.1f dB echo attenuation", delay, db)
		}
	}
}

func TestEchoConcurrentReset(t *testing.T) {
	aec := NewEchoCanceller()
	ref, near := echoSignal(1, 14), echoSignal(1, 30)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 40 {
			aec.PushPlayback(ref, 1)
		}
	})
	wg.Go(func() {
		for range 40 {
			aec.ProcessCapture(near, 1)
		}
	})
	wg.Go(func() {
		for range 12 {
			aec.Reset()
		}
	})
	wg.Wait()
}

func TestEchoNoFrameAllocations(t *testing.T) {
	aec := NewEchoCanceller()
	ref, near := echoSignal(1, 14), echoSignal(1, 30)
	var mic [echoFrame]float32
	if allocs := testing.AllocsPerRun(50, func() {
		aec.PushPlayback(ref, 1)
		copy(mic[:], ref)
		aec.ProcessCapture(mic[:], 1)
		aec.PushPlayback(near, 1)
		copy(mic[:], ref)
		aec.ProcessCapture(mic[:], 1)
	}); allocs != 0 {
		t.Fatalf("allocated %.1f times per pair", allocs)
	}
}

func BenchmarkEcho(b *testing.B) {
	for _, name := range []string{"aligned", "double-talk", "search"} {
		b.Run(name, func(b *testing.B) {
			aec := NewEchoCanceller()
			ref, near := echoSignal(40, 44), echoSignal(40, 19)
			var mic [echoFrame]float32
			offset := 0
			b.ReportAllocs()
			for b.Loop() {
				aec.PushPlayback(ref[offset:offset+echoFrame], 1)
				for i := range mic {
					v := ref[offset+i] * 0.4
					switch name {
					case "search":
						v = near[offset+i]
					case "double-talk":
						if offset > 5*echoFrame {
							v += near[offset+i] * 0.75
						}
					case "aligned":
						v += echoAt(ref, offset+i-56) * 0.1
					}
					mic[i] = v
				}
				aec.ProcessCapture(mic[:], 1)
				offset = (offset + echoFrame) % len(ref)
			}
		})
	}
}
