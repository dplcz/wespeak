package pipeline

import (
	"math"
	"math/rand"
	"testing"
)

func TestEchoRFFTRoundTripAndConvolution(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var x, h, y [echoFFTSize]float32
	var X, H, Y [echoFFTBins]complex64
	var scratch [echoFFTHalf]complex64

	for i := range x {
		x[i] = float32(rng.Float64()*2 - 1)
	}
	echoRFFT(&x, &X, &scratch)
	echoIRFFT(&X, &y, &scratch)

	var maxErr float64
	for i := range x {
		if d := math.Abs(float64(x[i] - y[i])); d > maxErr {
			maxErr = d
		}
	}
	if maxErr > 1e-4 {
		t.Fatalf("round-trip max error %g > 1e-4", maxErr)
	}

	// Verify overlap-save linear convolution for block B=480 with filter length 480.
	const block = 480
	for i := range block {
		h[i] = float32((rng.Float64()*2 - 1) * math.Exp(-float64(i)/120.0))
	}
	echoRFFT(&x, &X, &scratch)
	echoRFFT(&h, &H, &scratch)
	for k := range echoFFTBins {
		Y[k] = X[k] * H[k]
	}
	echoIRFFT(&Y, &y, &scratch)

	maxErr = 0
	const start = echoFFTSize - block // 544
	for i := range block {
		n := start + i
		var want float64
		for j := range block {
			want += float64(x[n-j]) * float64(h[j])
		}
		if d := math.Abs(want - float64(y[n])); d > maxErr {
			maxErr = d
		}
	}
	if maxErr > 1e-3 {
		t.Fatalf("linear convolution max error %g > 1e-3", maxErr)
	}
}
