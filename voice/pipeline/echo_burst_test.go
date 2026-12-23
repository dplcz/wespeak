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
