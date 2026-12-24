package pipeline

import (
	"math"
	"testing"
)

// Some monitors deliver many consecutive frames after initial silence.
// Reproduce a nine-frame capture burst that left three of the 25 measured
// frames untreated (9.2 dB), plus larger batches and shifted sampling phases.
func TestEchoCaptureBursts(t *testing.T) {
	var ref, mic [2 * echoFrame]float32
	for i := range echoFrame {
		phase := 2 * math.Pi * float64(i) / echoFrame
		v := float32(0.09 * (math.Sin(7*phase) + math.Sin(22*phase) + math.Sin(53*phase)))
		ref[2*i], ref[2*i+1] = v, v
	}
	aec := NewEchoCanceller()
	for _, burst := range []int{9, 10, 12} {
		for _, phase := range []int{0, 1, 2, 3, 4, 5, 67, 911} {
			aec.Reset()
			for range 18 {
				aec.PushPlayback(ref[:], 2)
			}
			clear(mic[:])
			aec.ProcessCapture(mic[:], 2)
			var raw, filtered float64
			for n := range 31 {
				if n != 0 && n%burst == 0 {
					for range burst {
						aec.PushPlayback(ref[:], 2)
					}
				}
				for i := range mic {
					mic[i] = ref[(i+2*phase)%len(ref)]
					if n >= 6 {
						raw += float64(mic[i] * mic[i])
					}
				}
				aec.ProcessCapture(mic[:], 2)
				if n >= 6 {
					for _, v := range mic {
						filtered += float64(v * v)
					}
				}
			}
			if db := echoDB(raw, filtered); !(db >= 10) {
				t.Errorf("burst %d phase %d: %.1f dB", burst, phase, db)
			}
		}
	}
}

// A device queue can accept only part of a frame during startup. A
// subsequent signal discontinuity may look like a correlating harmonic
// or an inverted copy. Include the splice itself in the measurement.
func TestEchoPlaybackDiscontinuity(t *testing.T) {
	const queued = 8192 // 16,384 float samples in the stereo queue
	var ref, mic [echoFrame]float32
	for i := range ref {
		phase := 2 * math.Pi * float64(i) / echoFrame
		ref[i] = float32(.09 * (math.Sin(7*phase) + math.Sin(22*phase) + math.Sin(53*phase)))
	}
	aec := NewEchoCanceller()
	for _, lead := range []int{400, 800} {
		for _, offset := range []int{0, 1, 2, 3, 7, 127, 192, 378, 384, 445, 448, 512, 515, 573, 576, 640, 704, 911, 959} {
			aec.Reset()
			for range 20 {
				aec.PushPlayback(ref[:], 1)
			}
			var raw, filtered float64
			for n := range 31 {
				aec.PushPlayback(ref[:], 1)
				for i := range mic {
					pos := n*echoFrame + i - lead
					if pos < 0 {
						mic[i] = 0
						continue
					}
					if pos >= queued {
						pos = pos - queued + offset
					}
					mic[i] = ref[pos%echoFrame]
					if n >= 6 {
						raw += float64(mic[i] * mic[i])
					}
				}
				aec.ProcessCapture(mic[:], 1)
				if n >= 6 {
					for _, v := range mic {
						filtered += float64(v * v)
					}
				}
			}
			if db := echoDB(raw, filtered); !(db >= 10) {
				t.Errorf("lead %d playback resumed at sample %d: %.1f dB", lead, offset, db)
			}
		}
	}
}

// Reproduces two consecutive partial playback writes of 320 stereo frames
// after the 8192-frame ring overflow, which previously left frames 9-11
// unattenuated (9.2 dB) in TestPulseEchoLoopback.
func TestEchoConsecutivePartialWrites(t *testing.T) {
	const lead = 800
	var ref [2 * echoFrame]float32
	for i := range echoFrame {
		phase := 2 * math.Pi * float64(i) / echoFrame
		v := float32(0.09 * (math.Sin(7*phase) + math.Sin(22*phase) + math.Sin(53*phase)))
		ref[2*i], ref[2*i+1] = v, v
	}
	seq := make([]float32, 0, 40*echoFrame)
	for range 8 {
		for i := range echoFrame {
			seq = append(seq, ref[2*i])
		}
	}
	for i := range 512 {
		seq = append(seq, ref[2*i])
	}
	for range 2 {
		for i := range 320 {
			seq = append(seq, ref[2*i])
		}
	}
	for range 30 {
		for i := range echoFrame {
			seq = append(seq, ref[2*i])
		}
	}
	aec := NewEchoCanceller()
	for range 90 {
		aec.PushPlayback(ref[:], 2)
	}
	var mic [2 * echoFrame]float32
	var raw, filtered float64
	for n := range 31 {
		aec.PushPlayback(ref[:], 2)
		for i := range echoFrame {
			pos := n*echoFrame + i - lead
			var v float32
			if pos >= 0 {
				v = seq[pos]
			}
			mic[2*i], mic[2*i+1] = v, v
			if n >= 6 {
				raw += float64(v * v)
			}
		}
		aec.ProcessCapture(mic[:], 2)
		if n >= 6 {
			for i := range echoFrame {
				filtered += float64(mic[2*i] * mic[2*i])
			}
		}
	}
	if db := echoDB(raw, filtered); !(db >= 10) {
		t.Fatalf("consecutive partial writes: %.1f dB (want >= 10 dB)", db)
	}
}
