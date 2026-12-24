package pipeline

import (
	"math"
	"sync"
)

const (
	echoFFTSize = 1024
	echoFFTHalf = echoFFTSize / 2
	echoFFTBins = echoFFTHalf + 1
)

var (
	echoFFTInitOnce sync.Once
	echoBitRev512   [echoFFTHalf]uint16
	echoTwiddle512  [echoFFTHalf / 2]complex64
	echoRealTwiddle [echoFFTHalf / 2]complex64
)

func initEchoFFTTables() {
	echoFFTInitOnce.Do(func() {
		const bits = 9 // 2^9 = 512
		for i := range echoFFTHalf {
			var r uint16
			v := uint16(i)
			for range bits {
				r = (r << 1) | (v & 1)
				v >>= 1
			}
			echoBitRev512[i] = r
		}
		for k := range echoFFTHalf / 2 {
			a := -2 * math.Pi * float64(k) / float64(echoFFTHalf)
			echoTwiddle512[k] = complex(float32(math.Cos(a)), float32(math.Sin(a)))
		}
		for k := range echoFFTHalf / 2 {
			a := -2 * math.Pi * float64(k) / float64(echoFFTSize)
			echoRealTwiddle[k] = complex(float32(math.Cos(a)), float32(math.Sin(a)))
		}
	})
}

func echoFFT512(buf *[echoFFTHalf]complex64, inverse bool) {
	initEchoFFTTables()
	for i := range echoFFTHalf {
		j := int(echoBitRev512[i])
		if i < j {
			buf[i], buf[j] = buf[j], buf[i]
		}
	}
	for size := 2; size <= echoFFTHalf; size <<= 1 {
		half := size >> 1
		step := echoFFTHalf / size
		for start := 0; start < echoFFTHalf; start += size {
			for k := range half {
				w := echoTwiddle512[k*step]
				if inverse {
					w = complex(real(w), -imag(w))
				}
				u := buf[start+k]
				v := buf[start+k+half] * w
				buf[start+k] = u + v
				buf[start+k+half] = u - v
			}
		}
	}
	if inverse {
		const invN = float32(1.0 / echoFFTHalf)
		for i := range echoFFTHalf {
			buf[i] *= complex(invN, 0)
		}
	}
}

// echoRFFT computes the 513-bin spectrum of a 1024-sample real signal without heap allocations.
func echoRFFT(in *[echoFFTSize]float32, out *[echoFFTBins]complex64, scratch *[echoFFTHalf]complex64) {
	for i := range echoFFTHalf {
		scratch[i] = complex(in[2*i], in[2*i+1])
	}
	echoFFT512(scratch, false)

	z0 := scratch[0]
	out[0] = complex(real(z0)+imag(z0), 0)
	out[echoFFTHalf] = complex(real(z0)-imag(z0), 0)
	zMid := scratch[echoFFTHalf/2]
	out[echoFFTHalf/2] = complex(real(zMid), -imag(zMid))

	for k := 1; k < echoFFTHalf/2; k++ {
		a := scratch[k]
		b := scratch[echoFFTHalf-k]
		br, bi := real(b), -imag(b)
		ar, ai := real(a), imag(a)
		er, ei := 0.5*(ar+br), 0.5*(ai+bi)
		// O = -0.5j * (A - conj(B)) = 0.5 * ((ai - bi) - j*(ar - br))
		or, oi := 0.5*(ai-bi), -0.5*(ar-br)
		w := echoRealTwiddle[k]
		wr, wi := real(w), imag(w)
		tr := wr*or - wi*oi
		ti := wr*oi + wi*or
		out[k] = complex(er+tr, ei+ti)
		out[echoFFTHalf-k] = complex(er-tr, -(ei - ti))
	}
}

// echoIRFFT computes the 1024-sample real inverse FFT from a 513-bin Hermitian spectrum without heap allocations.
func echoIRFFT(in *[echoFFTBins]complex64, out *[echoFFTSize]float32, scratch *[echoFFTHalf]complex64) {
	dc := real(in[0])
	nyq := real(in[echoFFTHalf])
	scratch[0] = complex(0.5*(dc+nyq), 0.5*(dc-nyq))
	mid := in[echoFFTHalf/2]
	scratch[echoFFTHalf/2] = complex(real(mid), -imag(mid))

	for k := 1; k < echoFFTHalf/2; k++ {
		a := in[k]
		b := in[echoFFTHalf-k]
		ar, ai := real(a), imag(a)
		br, bi := real(b), -imag(b)
		er, ei := 0.5*(ar+br), 0.5*(ai+bi)
		wor, woi := 0.5*(ar-br), 0.5*(ai-bi)
		w := echoRealTwiddle[k]
		wr, wi := real(w), -imag(w) // conj(w) = exp(+j 2*pi*k/N)
		or := wr*wor - wi*woi
		oi := wr*woi + wi*wor
		// Z[k] = E + j*O = (er - oi) + j*(ei + or)
		scratch[k] = complex(er-oi, ei+or)
		// Z[N/2-k] = conj(E - j*O) = (er + oi) - j*(ei - or)
		scratch[echoFFTHalf-k] = complex(er+oi, -(ei - or))
	}

	echoFFT512(scratch, true)
	for i := range echoFFTHalf {
		out[2*i] = real(scratch[i])
		out[2*i+1] = imag(scratch[i])
	}
}
