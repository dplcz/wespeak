package pipeline

import (
	"fmt"
	"math"
	"sync"

	rnnoise "github.com/VoiceBlender/rnnoise-go"
	"github.com/VoiceBlender/rnnoise-go/model"

	"ts3client/storage"
	"ts3client/voice/codec"
)

const (
	rnnoiseScaleIn        = float32(32768.0)
	rnnoiseScaleOut       = float32(1.0 / 32768.0)
	rnnoiseHop48k         = 480 // 10 ms @ 48 kHz; two hops per 20 ms TS3 Opus frame
	rnnoiseHPFHz          = 80.0
	rnnoiseHeadroomCeil   = 0.70 // ~-3.1 dBFS ceiling keeps RNNoise inside its optimal dynamic range
	rnnoiseMinPreGain     = 0.25 // up to -12 dB temporary pre-scaling for severely overdriven peaks
	rnnoisePreGainRelease = 0.10 // ~100 ms smooth release back to unity per 10 ms hop
)

// RNNoiseDenoiser wraps Xiph's RNNoise recurrent neural network (via pure-Go zero-CGO rnnoise-go)
// preceded by an 80 Hz 2nd-order Butterworth high-pass filter and a smooth per-hop headroom scaler.
// It processes 48 kHz mono 20 ms frames (two 10 ms hops) with zero heap allocations on the audio
// hot path and time-aligns RNNoise's 20 ms lookahead speech probability with its denoised PCM output.
type RNNoiseDenoiser struct {
	mu      sync.Mutex
	level   storage.NoiseSuppressionLevel
	denoise *rnnoise.Denoiser

	// 80 Hz 2nd-order Butterworth HPF (RNNoise's internal HPF is only ~18.75 Hz DC-blocking;
	// adding an 80 Hz cutoff before RNNoise strips 50/60 Hz mains hum and breath plosives).
	b0, b1, b2 float64
	a1, a2     float64
	hpfState   biquadState

	// Smooth pre-RNNoise headroom scaler (per 10 ms hop) preventing high-level or clipped
	// microphone peaks from overloading RNNoise's int16 domain and causing speech mis-suppression.
	preGain     float64
	prevHopGain float64

	// Pre-allocated scratch for zero-allocation 20 ms processing (2 * 480 samples).
	scaleBuf [codec.FrameSamplesPerChannel]float32

	// 1-frame shift register to align RNNoise's 20 ms lookahead VAD probability with out[t].
	prevVAD float64
	hasPrev bool
}

// NewRNNoiseDenoiser creates a pure-Go 48 kHz RNNoise denoiser configured to level.
// Passing NoiseSuppressionOff returns a valid disabled denoiser without allocating RNN state
// until enabled via SetLevel.
func NewRNNoiseDenoiser(level storage.NoiseSuppressionLevel) (*RNNoiseDenoiser, error) {
	d := &RNNoiseDenoiser{
		level:       storage.NoiseSuppressionOff,
		preGain:     1.0,
		prevHopGain: 1.0,
	}
	d.initButterworthHPF(rnnoiseHPFHz, float64(codec.SampleRate))
	if level == "" {
		level = storage.NoiseSuppressionOff
	}
	if err := d.SetLevel(level); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *RNNoiseDenoiser) initButterworthHPF(fc, fs float64) {
	w0 := 2.0 * math.Pi * fc / fs
	cosW0 := math.Cos(w0)
	sinW0 := math.Sin(w0)
	alpha := sinW0 / math.Sqrt2
	a0 := 1.0 + alpha
	d.b0 = ((1.0 + cosW0) * 0.5) / a0
	d.b1 = -(1.0 + cosW0) / a0
	d.b2 = ((1.0 + cosW0) * 0.5) / a0
	d.a1 = (-2.0 * cosW0) / a0
	d.a2 = (1.0 - alpha) / a0
}

func rnnoisePresetOptions(level storage.NoiseSuppressionLevel, m *rnnoise.Model) (rnnoise.Options, error) {
	opts := rnnoise.Options{
		SampleRate: codec.SampleRate,
		Model:      m,
		Fast:       true,
	}
	switch level {
	case storage.NoiseSuppressionLow:
		// Gentle -18 dB floor keeps subtle room ambiance and preserves very quiet whispers.
		opts.GainFloorDB = -18.0
		opts.Aggressiveness = 0.80
	case storage.NoiseSuppressionMedium:
		// Balanced VoIP default: upstream neural curve with -32 dB floor crushes fans/hiss
		// and 500 ms hangover tails without introducing harsh dead-air gating.
		opts.GainFloorDB = -32.0
		opts.Aggressiveness = 1.00
	case storage.NoiseSuppressionHigh:
		// Strong suppression for noisy rooms, loud fans, and mechanical keyboards, while keeping
		// a -42 dB gain floor so transient high-level vocal harmonics never suffer complete cutouts.
		opts.GainFloorDB = -42.0
		opts.Aggressiveness = 1.10
	default:
		return rnnoise.Options{}, fmt.Errorf("voice/pipeline: unsupported noise suppression level %q", level)
	}
	return opts, nil
}

// SetLevel switches the noise suppression preset live (off|low|medium|high).
func (d *RNNoiseDenoiser) SetLevel(level storage.NoiseSuppressionLevel) error {
	if level == "" {
		level = storage.NoiseSuppressionOff
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if level == storage.NoiseSuppressionOff {
		d.level = storage.NoiseSuppressionOff
		d.denoise = nil
		d.resetStateLocked()
		return nil
	}
	if d.level == level && d.denoise != nil {
		return nil
	}
	m, err := model.Load()
	if err != nil {
		return fmt.Errorf("voice/pipeline: load RNNoise model: %w", err)
	}
	opts, err := rnnoisePresetOptions(level, m)
	if err != nil {
		return err
	}
	dn, err := rnnoise.New(opts)
	if err != nil {
		return fmt.Errorf("voice/pipeline: init RNNoise (%s): %w", level, err)
	}
	d.level = level
	d.denoise = dn
	d.resetStateLocked()
	return nil
}

// Level returns the active noise suppression preset.
func (d *RNNoiseDenoiser) Level() storage.NoiseSuppressionLevel {
	if d == nil {
		return storage.NoiseSuppressionOff
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.level
}

// Enabled reports whether neural noise suppression is currently active.
func (d *RNNoiseDenoiser) Enabled() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.level != storage.NoiseSuppressionOff && d.denoise != nil
}

// Reset clears the RNNoise recurrent state, overlap-add buffers, HPF memory, headroom scaler, and VAD alignment.
func (d *RNNoiseDenoiser) Reset() {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.denoise != nil {
		d.denoise.Reset()
	}
	d.resetStateLocked()
	d.mu.Unlock()
}

func (d *RNNoiseDenoiser) resetStateLocked() {
	d.hpfState = biquadState{}
	d.preGain = 1.0
	d.prevHopGain = 1.0
	d.prevVAD = 0
	d.hasPrev = false
}

// ProcessMono20ms denoises one 48 kHz mono 20 ms float32 frame (960 samples in [-1, 1]) in-place.
// It returns (alignedSpeechProb, true) when active, where alignedSpeechProb is shifted by 1 frame
// (20 ms) to time-align RNNoise's lookahead VAD estimate with the synthesized denoised output.
func (d *RNNoiseDenoiser) ProcessMono20ms(pcm []float32) (alignedSpeechProb float64, active bool) {
	if d == nil || len(pcm) != codec.FrameSamplesPerChannel {
		return 0, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.level == storage.NoiseSuppressionOff || d.denoise == nil {
		return 0, false
	}

	// 1. Pre-RNNoise 80 Hz Butterworth HPF in unit float32 domain.
	b0, b1, b2, a1, a2 := d.b0, d.b1, d.b2, d.a1, d.a2
	z1, z2 := d.hpfState.z1, d.hpfState.z2
	for i := 0; i < codec.FrameSamplesPerChannel; i++ {
		x := float64(pcm[i])
		y := b0*x + z1
		z1 = b1*x - a1*y + z2
		z2 = b2*x - a2*y
		d.scaleBuf[i] = float32(y)
	}
	d.hpfState.z1, d.hpfState.z2 = z1, z2

	// 2. Run two 10 ms (480-sample) RNNoise hops in-place with smooth pre-RNNoise headroom
	// protection so sudden mic volume jumps or HPF overshoots never overload RNNoise's int16
	// operating range or trigger spectral speech mis-suppression.
	var curVAD float64
	for hop := 0; hop < 2; hop++ {
		off := hop * rnnoiseHop48k
		seg := d.scaleBuf[off : off+rnnoiseHop48k]

		var hopPeak float64
		for i := 0; i < rnnoiseHop48k; i++ {
			v := math.Abs(float64(seg[i]))
			if v > hopPeak {
				hopPeak = v
			}
		}

		targetGain := 1.0
		if hopPeak > rnnoiseHeadroomCeil {
			targetGain = rnnoiseHeadroomCeil / hopPeak
			if targetGain < rnnoiseMinPreGain {
				targetGain = rnnoiseMinPreGain
			}
		}
		curGain := d.preGain
		if curGain <= 0 || curGain > 1.0 {
			curGain = 1.0
		}
		if targetGain < curGain {
			// Immediate attack ensures the current hop stays within RNNoise headroom.
			curGain = targetGain
		} else if targetGain > curGain {
			// Smooth release back toward targetGain without ever exceeding ceiling.
			curGain += rnnoisePreGainRelease * (targetGain - curGain)
			if targetGain-curGain < 0.001 {
				curGain = targetGain
			}
		}

		inScale := float32(curGain) * rnnoiseScaleIn
		for i := 0; i < rnnoiseHop48k; i++ {
			seg[i] *= inScale
		}

		v, err := d.denoise.Process(seg, seg)
		if err != nil {
			d.preGain = 1.0
			d.prevHopGain = 1.0
			return 0, false
		}
		if fv := float64(v); fv > curVAD {
			curVAD = fv
		}

		// 3. Restore unity gain using max(prevHopGain, curGain) so RNNoise's 10 ms overlap-add
		// synthesis boundary never overshoots on sudden attacks or smooth releases.
		restoreDenom := d.prevHopGain
		if curGain > restoreDenom {
			restoreDenom = curGain
		}
		if restoreDenom < rnnoiseMinPreGain {
			restoreDenom = rnnoiseMinPreGain
		}
		outScale := rnnoiseScaleOut / float32(restoreDenom)
		for i := 0; i < rnnoiseHop48k; i++ {
			s := seg[i] * outScale
			if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
				s = 0
			}
			pcm[off+i] = s
		}

		d.prevHopGain = curGain
		d.preGain = curGain
	}

	// 4. Time-align RNNoise's lookahead VAD probability (Delay() == 20 ms == 1 frame) with out[t].
	if curVAD < 0 || math.IsNaN(curVAD) {
		curVAD = 0
	} else if curVAD > 1 {
		curVAD = 1
	}
	aligned := curVAD
	if d.hasPrev {
		aligned = d.prevVAD
	}
	d.prevVAD = curVAD
	d.hasPrev = true
	return aligned, true
}
