package pipeline

import (
	"math/rand"
	"testing"
)

// TestEchoMultipathRoomAndQuietOnsets models a real desktop/headset acoustic
// leakage path (~88 ms delay, -43 dB coupling, strong reflection beyond 4 ms,
// -72 dBFS noise floor, and silent pauses between bursts) where the old 4 ms
// coherence>0.84 filter stalled at adapt=0 (~0.1-0.5 dB ERLE).
func TestEchoMultipathRoomAndQuietOnsets(t *testing.T) {
	const (
		frames = 250     // 5.0 s
		delay  = 4240    // ~88.3 ms @ 48 kHz
		noise  = 0.00025 // ~-72 dBFS RMS
	)
	type tap struct {
		offset int
		gain   float32
	}
	// Multi-path IR modeled on measured real-device response, including a strong
	// reflection at +4.12 ms (198 samples) outside the old 192-tap window.
	ir := []tap{
		{0, -0.0042},
		{12, +0.0033},
		{72, +0.0032},
		{198, -0.0030},
		{408, +0.0018},
		{720, -0.0009},
	}

	ref := echoSignal(frames, 123)
	// Match active loud remote speech (~-10 dBFS, echo ~-53 dBFS, ENR ~19 dB)
	// with speech-like pauses so regularization handles quiet syllable onsets.
	for i := range ref {
		ref[i] *= 3.0
	}
	for k := range frames {
		if (k >= 50 && k < 65) || (k >= 120 && k < 140) || (k >= 190 && k < 200) {
			clear(ref[k*echoFrame : (k+1)*echoFrame])
		}
	}

	rng := rand.New(rand.NewSource(999))
	aec := NewEchoCanceller()
	var mic [echoFrame]float32
	var before, after float64
	for k := range frames {
		off := k * echoFrame
		aec.PushPlayback(ref[off:off+echoFrame], 1)
		for i := range mic {
			var echo float32
			for _, tp := range ir {
				echo += tp.gain * echoAt(ref, off+i-delay-tp.offset)
			}
			v := echo + noise*float32(rng.NormFloat64())
			mic[i] = v
			if k >= 100 && !((k >= 120 && k < 140) || (k >= 190 && k < 200)) {
				before += float64(v * v)
			}
		}
		aec.ProcessCapture(mic[:], 1)
		if k >= 100 && !((k >= 120 && k < 140) || (k >= 190 && k < 200)) {
			for _, v := range mic {
				after += float64(v * v)
			}
		}
	}
	db := echoDB(before, after)
	t.Logf("multipath room ERLE %.1f dB", db)
	if !(db >= 14) {
		t.Fatalf("poor multipath room ERLE %.1f dB (want >= 14 dB)", db)
	}
}
