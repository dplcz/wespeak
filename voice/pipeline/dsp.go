package pipeline

import (
	"math"
	"sync"

	"ts3client/voice/codec"
)

// TwoStagePreprocessor is an optional extension of Preprocessor implemented by SpeechPreprocessor.
// Separating pre-VAD cleanup (high-pass filtering) from post-VAD dynamics (AGC, soft noise
// suppression, and soft-clipping) ensures dynamics never attenuate quiet speech onsets before VAD.
type TwoStagePreprocessor interface {
	Preprocessor
	ProcessPreVAD(pcm []float32, channels int)
	ProcessPostVAD(pcm []float32, channels int, speechActive bool, speechProb float64, noiseFloorDB float64)
	StepIdle()
}

// SpeechDSPConfig configures the optional pure-Go TX SpeechPreprocessor (80 Hz high-pass filter,
// slow natural microphone level calibration AGC / downward-only voice ceiling, and soft-clip peak protection).
type SpeechDSPConfig struct {
	Enabled                bool
	DownwardLeveler        bool    // When true and Enabled is false, gently attenuates overly hot speech (>DownwardTargetRMSDB / >DownwardHeadroomPeakDB) without ever boosting quiet audio or noise
	SampleRate             int     // Default 48000 Hz
	HighPassHz             float64 // 2nd-order Butterworth HPF cutoff (default 80 Hz; < 0 disables)
	TargetRMSDB            float64 // Gentle target speech RMS in dBFS for full bidirectional AGC (default -24 dBFS)
	DownwardTargetRMSDB    float64 // Comfortable ceiling RMS in dBFS for downward-only protection (default -16 dBFS)
	MaxGainDB              float64 // Maximum slow AGC boost in dB when Enabled is true (default +12 dB)
	MinGainDB              float64 // Maximum slow attenuation in dB when Enabled is true (default -12 dB)
	DownwardMinGainDB      float64 // Maximum attenuation in dB for downward-only protection (default -6 dB)
	MaxNoiseAttenDB        float64 // Optional broadband pause attenuation in dB (default 0 = disabled to avoid pumping)
	MinSpeechDB            float64 // Minimum post-HPF RMS in dBFS before AGC boosts gain (default -68 dBFS)
	HeadroomPeakDB         float64 // Peak ceiling for full AGC gain cap (default -3.0 dBFS)
	DownwardHeadroomPeakDB float64 // Peak ceiling for downward-only protection (default -1.5 dBFS)
}

// DefaultSpeechDSPConfig returns gentle, low-coloring defaults for optional TX microphone leveling.
// Note: storage.DefaultSettings() leaves SpeechDSPEnabled=false by default; when RNNoise is active,
// DownwardLeveler gently tames overly hot microphones/peaks without ducking normal speech or boosting noise.
func DefaultSpeechDSPConfig() SpeechDSPConfig {
	return SpeechDSPConfig{
		Enabled:                true,
		DownwardLeveler:        false,
		SampleRate:             codec.SampleRate,
		HighPassHz:             80.0,
		TargetRMSDB:            -24.0,
		DownwardTargetRMSDB:    -16.0,
		MaxGainDB:              12.0,
		MinGainDB:              -12.0,
		DownwardMinGainDB:      -6.0,
		MaxNoiseAttenDB:        0,
		MinSpeechDB:            -68.0,
		HeadroomPeakDB:         -3.0,
		DownwardHeadroomPeakDB: -1.5,
	}
}

func (c *SpeechDSPConfig) normalize() {
	if c.SampleRate <= 0 {
		c.SampleRate = codec.SampleRate
	}
	if c.HighPassHz == 0 {
		c.HighPassHz = 80.0
	}
	if c.TargetRMSDB == 0 {
		c.TargetRMSDB = -24.0
	}
	if c.DownwardTargetRMSDB == 0 {
		c.DownwardTargetRMSDB = -16.0
	}
	if c.MaxGainDB == 0 {
		c.MaxGainDB = 12.0
	}
	if c.MinGainDB == 0 {
		c.MinGainDB = -12.0
	}
	if c.DownwardMinGainDB == 0 {
		c.DownwardMinGainDB = -6.0
	}
	if c.DownwardMinGainDB > 0 {
		c.DownwardMinGainDB = -c.DownwardMinGainDB
	}
	if c.MaxGainDB < c.MinGainDB {
		c.MaxGainDB = c.MinGainDB
	}
	if c.MaxNoiseAttenDB < 0 {
		c.MaxNoiseAttenDB = 0
	}
	if c.MinSpeechDB == 0 {
		c.MinSpeechDB = -68.0
	}
	if c.HeadroomPeakDB == 0 {
		c.HeadroomPeakDB = -3.0
	}
	if c.DownwardHeadroomPeakDB == 0 {
		c.DownwardHeadroomPeakDB = -1.5
	}
}

type biquadState struct {
	z1, z2 float64
}

// SpeechPreprocessor is a zero-dependency, allocation-free TX audio preprocessor implementing
// both Preprocessor and TwoStagePreprocessor. It removes DC offset and sub-80 Hz rumble via a
// 2nd-order Butterworth high-pass filter, levels quiet/loud speech via a noise-floor-aware AGC
// without amplifying stationary background noise, and protects peaks with Opus's soft clipper.
type SpeechPreprocessor struct {
	mu              sync.Mutex
	cfg             SpeechDSPConfig
	enabled         bool
	downwardLeveler bool

	// 2nd-order Butterworth HPF coefficients (Direct Form II Transposed)
	hpfActive      bool
	b0, b1, b2     float64
	a1, a2         float64
	hpfState       [2]biquadState
	softClipState  [2]float32
	hasNoiseFloor  bool
	noiseFloorDB   float64
	agcGainDB      float64
	currentGainLin float64
}

// NewSpeechPreprocessor constructs a SpeechPreprocessor from cfg.
func NewSpeechPreprocessor(cfg SpeechDSPConfig) *SpeechPreprocessor {
	cfg.normalize()
	p := &SpeechPreprocessor{
		cfg:             cfg,
		enabled:         cfg.Enabled,
		downwardLeveler: cfg.DownwardLeveler,
		noiseFloorDB:    -65.0,
		currentGainLin:  1.0,
	}
	if cfg.HighPassHz > 0 && cfg.HighPassHz < float64(cfg.SampleRate)*0.45 {
		p.initButterworthHPF(cfg.HighPassHz, float64(cfg.SampleRate))
	}
	return p
}

func (p *SpeechPreprocessor) initButterworthHPF(fc, fs float64) {
	w0 := 2.0 * math.Pi * fc / fs
	cosW0 := math.Cos(w0)
	sinW0 := math.Sin(w0)
	// Butterworth Q = 1 / sqrt(2)
	alpha := sinW0 / math.Sqrt2
	a0 := 1.0 + alpha
	p.b0 = ((1.0 + cosW0) * 0.5) / a0
	p.b1 = -(1.0 + cosW0) / a0
	p.b2 = ((1.0 + cosW0) * 0.5) / a0
	p.a1 = (-2.0 * cosW0) / a0
	p.a2 = (1.0 - alpha) / a0
	p.hpfActive = true
}

// SetEnabled turns full TX speech preprocessing (HPF + bidirectional AGC) on or off at runtime.
func (p *SpeechPreprocessor) SetEnabled(enabled bool) {
	p.mu.Lock()
	if p.enabled != enabled {
		p.enabled = enabled
		p.resetLocked()
	}
	p.mu.Unlock()
}

// Enabled reports whether full TX speech preprocessing (bidirectional AGC) is currently enabled.
func (p *SpeechPreprocessor) Enabled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.enabled
}

// SetDownwardLeveler enables or disables gentle downward-only voice loudness leveling when full AGC is off.
func (p *SpeechPreprocessor) SetDownwardLeveler(enabled bool) {
	p.mu.Lock()
	if p.downwardLeveler != enabled {
		p.downwardLeveler = enabled
		if !p.enabled {
			p.agcGainDB = 0
			p.currentGainLin = 1.0
			p.softClipState = [2]float32{}
		}
	}
	p.mu.Unlock()
}

// DownwardLevelerEnabled reports whether downward-only speech loudness protection is active.
func (p *SpeechPreprocessor) DownwardLevelerEnabled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.downwardLeveler
}

// Reset clears filter delay lines, noise-floor estimate, and AGC gain envelope.
func (p *SpeechPreprocessor) Reset() {
	p.mu.Lock()
	p.resetLocked()
	p.mu.Unlock()
}

func (p *SpeechPreprocessor) resetLocked() {
	p.hpfState = [2]biquadState{}
	p.softClipState = [2]float32{}
	p.hasNoiseFloor = false
	p.noiseFloorDB = -65.0
	p.agcGainDB = 0
	p.currentGainLin = 1.0
}

// CurrentGainDB returns the current adaptive AGC gain in dB (for diagnostics/tests).
func (p *SpeechPreprocessor) CurrentGainDB() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.agcGainDB
}

// NoiseFloorDB returns the current estimated stationary noise floor in dBFS (for diagnostics/tests).
func (p *SpeechPreprocessor) NoiseFloorDB() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.noiseFloorDB
}

// ProcessPreVAD runs only the 80 Hz high-pass filter so VAD evaluates clean, rumble-free audio
// without AGC or noise-gate attenuation suppressing quiet speech onsets.
func (p *SpeechPreprocessor) ProcessPreVAD(pcm []float32, channels int) {
	if len(pcm) == 0 || (channels != 1 && channels != 2) {
		return
	}
	frames := len(pcm) / channels
	if frames == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.enabled {
		return
	}
	p.applyHPFLocked(pcm, channels, frames)
}

// StepIdle gently relaxes AGC gain during extended silence while preserving microphone calibration
// across normal inter-sentence pauses (~0.2 dB/s boost decay, ~10 dB/s attenuation recovery).
func (p *SpeechPreprocessor) StepIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.enabled && !p.downwardLeveler {
		return
	}
	if p.agcGainDB > 0 {
		if !p.enabled {
			p.agcGainDB = 0
		} else {
			p.agcGainDB = math.Max(0, p.agcGainDB-0.004)
		}
	} else if p.agcGainDB < 0 {
		p.agcGainDB = math.Min(0, p.agcGainDB+0.20)
	}
	p.currentGainLin = dbToLinear(p.agcGainDB)
}

// ProcessPostVAD applies slow, natural speech-guided AGC level calibration (or downward-only voice
// ceiling when DownwardLeveler is active and full AGC is disabled), peak protection, and soft-clipping.
func (p *SpeechPreprocessor) ProcessPostVAD(pcm []float32, channels int, speechActive bool, speechProb float64, noiseFloorDB float64) {
	if len(pcm) == 0 || (channels != 1 && channels != 2) {
		return
	}
	frames := len(pcm) / channels
	if frames == 0 {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.enabled && !p.downwardLeveler {
		return
	}

	targetRMSDB := p.cfg.TargetRMSDB
	minGainDB := p.cfg.MinGainDB
	maxGainDB := p.cfg.MaxGainDB
	headroomPeakDB := p.cfg.HeadroomPeakDB
	if !p.enabled {
		// Downward-only mode: never boost quiet audio or background noise, and preserve
		// natural VoIP loudness by only gently taming overly hot microphones/peaks.
		targetRMSDB = p.cfg.DownwardTargetRMSDB
		minGainDB = p.cfg.DownwardMinGainDB
		maxGainDB = 0.0
		headroomPeakDB = p.cfg.DownwardHeadroomPeakDB
		if p.agcGainDB > 0 {
			p.agcGainDB = 0
		}
		if p.agcGainDB < minGainDB {
			p.agcGainDB = minGainDB
		}
	}

	rmsLin, peakLin := measureLinearLevels(pcm[:frames*channels])
	if peakLin <= 1e-7 {
		if p.agcGainDB > 0 {
			p.agcGainDB = math.Max(0, p.agcGainDB-0.004)
		} else if p.agcGainDB < 0 {
			p.agcGainDB = math.Min(0, p.agcGainDB+0.20)
		}
		p.currentGainLin = dbToLinear(p.agcGainDB)
		return
	}

	rawRMSDB := linearToDB(rmsLin)
	rawPeakDB := linearToDB(peakLin)
	if noiseFloorDB > minLevelDB+1 {
		p.noiseFloorDB = clampFloat64(noiseFloorDB, -95.0, -35.0)
		p.hasNoiseFloor = true
	}
	snrDB := rawRMSDB - p.noiseFloorDB

	// Slow natural upward boost (~1.1 s), smooth downward attack (~140 ms), and responsive
	// negative-gain recovery (~240 ms) so sudden loud bursts never leave subsequent normal
	// speech muffled for seconds.
	confidentSpeech := speechActive && rawRMSDB >= p.cfg.MinSpeechDB && (snrDB >= 5.0 || speechProb >= 0.45)
	if confidentSpeech {
		desired := clampFloat64(targetRMSDB-rawRMSDB, minGainDB, maxGainDB)
		peakCap := headroomPeakDB - rawPeakDB
		if desired > peakCap {
			desired = math.Max(minGainDB, peakCap)
		}
		if desired > maxGainDB {
			desired = maxGainDB
		}
		if desired < p.agcGainDB {
			p.agcGainDB += 0.14 * (desired - p.agcGainDB)
		} else if p.agcGainDB < 0 {
			releaseTarget := math.Min(desired, 0.0)
			p.agcGainDB += 0.08 * (releaseTarget - p.agcGainDB)
			if releaseTarget-p.agcGainDB < 0.02 {
				p.agcGainDB = releaseTarget
			}
		} else {
			p.agcGainDB += 0.018 * (desired - p.agcGainDB)
		}
	} else if rawPeakDB+p.agcGainDB > headroomPeakDB {
		// Smooth peak protection against sudden loud bursts/plosives.
		capGain := math.Max(minGainDB, headroomPeakDB-rawPeakDB)
		if capGain > maxGainDB {
			capGain = maxGainDB
		}
		p.agcGainDB += 0.35 * (capGain - p.agcGainDB)
	} else if p.agcGainDB < 0 && rawPeakDB+p.agcGainDB < headroomPeakDB-3.0 {
		// Gently release prior downward attenuation during quiet pauses / hangover tails (~6 dB/s).
		p.agcGainDB = math.Min(0, p.agcGainDB+0.12)
	}

	targetDB := p.agcGainDB
	// Optional broadband pause attenuation (only when full AGC is enabled and MaxNoiseAttenDB > 0).
	if p.enabled && p.cfg.MaxNoiseAttenDB > 0 && !confidentSpeech {
		speechBlend := clampFloat64((snrDB-2.0)/6.0, 0, 1)
		if speechProb >= 0.45 {
			speechBlend = math.Max(speechBlend, 0.85)
		}
		if speechBlend < 1.0 {
			noiseSuppDB := p.cfg.MaxNoiseAttenDB
			if p.agcGainDB > 0 {
				if need := p.agcGainDB + 2.0; need > noiseSuppDB {
					noiseSuppDB = need
				}
			}
			if noiseSuppDB > 24.0 {
				noiseSuppDB = 24.0
			}
			targetDB -= (1.0 - speechBlend) * noiseSuppDB
		}
	}

	p.applySmoothedGainAndSoftClipLocked(pcm, channels, frames, peakLin, targetDB)
}

// Process runs single-stage HPF + standalone noise-floor-aware AGC + soft-clipping in-place
// (used when SpeechPreprocessor is invoked directly outside TXProcessor's two-stage pipeline).
func (p *SpeechPreprocessor) Process(pcm []float32, channels int) {
	if len(pcm) == 0 || (channels != 1 && channels != 2) {
		return
	}
	frames := len(pcm) / channels
	if frames == 0 {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.enabled {
		return
	}

	p.applyHPFLocked(pcm, channels, frames)

	rmsLin, peakLin := measureLinearLevels(pcm[:frames*channels])
	if peakLin <= 1e-7 {
		if p.agcGainDB > 0 {
			p.agcGainDB = math.Max(0, p.agcGainDB-0.04)
		} else if p.agcGainDB < 0 {
			p.agcGainDB = math.Min(0, p.agcGainDB+0.20)
		}
		p.currentGainLin = dbToLinear(p.agcGainDB)
		return
	}
	rawRMSDB := linearToDB(rmsLin)
	rawPeakDB := linearToDB(peakLin)

	// Standalone adaptive noise-floor tracking.
	if !p.hasNoiseFloor {
		p.noiseFloorDB = clampFloat64(rawRMSDB, -80.0, -45.0)
		p.hasNoiseFloor = true
	} else if rawRMSDB < p.noiseFloorDB {
		p.noiseFloorDB += 0.25 * (rawRMSDB - p.noiseFloorDB)
	} else if rawRMSDB < p.noiseFloorDB+6.0 {
		p.noiseFloorDB += 0.015 * (rawRMSDB - p.noiseFloorDB)
	}
	p.noiseFloorDB = clampFloat64(p.noiseFloorDB, -85.0, -35.0)

	snrDB := rawRMSDB - p.noiseFloorDB
	var speechBlend float64
	switch {
	case snrDB <= 4.0:
		speechBlend = 0.0
	case snrDB >= 10.0:
		speechBlend = 1.0
	default:
		speechBlend = (snrDB - 4.0) / 6.0
	}

	if speechBlend >= 0.7 && rawRMSDB >= p.cfg.MinSpeechDB {
		desired := clampFloat64(p.cfg.TargetRMSDB-rawRMSDB, p.cfg.MinGainDB, p.cfg.MaxGainDB)
		peakCap := p.cfg.HeadroomPeakDB - rawPeakDB
		if desired > peakCap {
			desired = math.Max(p.cfg.MinGainDB, peakCap)
		}
		if desired < p.agcGainDB {
			p.agcGainDB += 0.12 * (desired - p.agcGainDB)
		} else if p.agcGainDB < 0 {
			releaseTarget := math.Min(desired, 0.0)
			p.agcGainDB += 0.08 * (releaseTarget - p.agcGainDB)
			if releaseTarget-p.agcGainDB < 0.02 {
				p.agcGainDB = releaseTarget
			}
		} else {
			p.agcGainDB += 0.025 * (desired - p.agcGainDB)
		}
	} else {
		if rawPeakDB+p.agcGainDB > p.cfg.HeadroomPeakDB {
			capGain := math.Max(p.cfg.MinGainDB, p.cfg.HeadroomPeakDB-rawPeakDB)
			p.agcGainDB += 0.35 * (capGain - p.agcGainDB)
		} else if p.agcGainDB > 0 {
			p.agcGainDB = math.Max(0, p.agcGainDB-0.01)
		} else if p.agcGainDB < 0 {
			p.agcGainDB = math.Min(0, p.agcGainDB+0.12)
		}
	}

	targetDB := p.agcGainDB
	if p.cfg.MaxNoiseAttenDB > 0 && speechBlend < 1.0 {
		noiseSuppDB := p.cfg.MaxNoiseAttenDB
		if p.agcGainDB > 0 {
			if need := p.agcGainDB + 4.0; need > noiseSuppDB {
				noiseSuppDB = need
			}
		}
		if noiseSuppDB > 24.0 {
			noiseSuppDB = 24.0
		}
		targetDB -= (1.0 - speechBlend) * noiseSuppDB
	}

	p.applySmoothedGainAndSoftClipLocked(pcm, channels, frames, peakLin, targetDB)
}

func (p *SpeechPreprocessor) applyHPFLocked(pcm []float32, channels, frames int) {
	if !p.hpfActive {
		return
	}
	b0, b1, b2, a1, a2 := p.b0, p.b1, p.b2, p.a1, p.a2
	if channels == 1 {
		z1, z2 := p.hpfState[0].z1, p.hpfState[0].z2
		for i := 0; i < frames; i++ {
			x := float64(pcm[i])
			y := b0*x + z1
			z1 = b1*x - a1*y + z2
			z2 = b2*x - a2*y
			pcm[i] = float32(y)
		}
		p.hpfState[0].z1, p.hpfState[0].z2 = z1, z2
		return
	}
	z1L, z2L := p.hpfState[0].z1, p.hpfState[0].z2
	z1R, z2R := p.hpfState[1].z1, p.hpfState[1].z2
	for i := 0; i < frames; i++ {
		idx := i * 2
		xL := float64(pcm[idx])
		yL := b0*xL + z1L
		z1L = b1*xL - a1*yL + z2L
		z2L = b2*xL - a2*yL
		pcm[idx] = float32(yL)

		xR := float64(pcm[idx+1])
		yR := b0*xR + z1R
		z1R = b1*xR - a1*yR + z2R
		z2R = b2*xR - a2*yR
		pcm[idx+1] = float32(yR)
	}
	p.hpfState[0].z1, p.hpfState[0].z2 = z1L, z2L
	p.hpfState[1].z1, p.hpfState[1].z2 = z1R, z2R
}

func (p *SpeechPreprocessor) applySmoothedGainAndSoftClipLocked(pcm []float32, channels, frames int, peakLin, targetDB float64) {
	targetLin := dbToLinear(targetDB)
	const maxLinPeak = 0.95
	if peakLin*targetLin > maxLinPeak {
		targetLin = maxLinPeak / peakLin
	}

	// Smooth gain transition over the first 5 ms (240 samples/ch) to eliminate frame-edge clicks.
	rampFrames := 240
	if rampFrames > frames {
		rampFrames = frames
	}
	startLin := p.currentGainLin
	delta := targetLin - startLin
	if channels == 1 {
		for i := 0; i < rampFrames; i++ {
			g := float32(startLin + delta*(float64(i+1)/float64(rampFrames)))
			pcm[i] *= g
		}
		gFinal := float32(targetLin)
		for i := rampFrames; i < frames; i++ {
			pcm[i] *= gFinal
		}
	} else {
		for i := 0; i < rampFrames; i++ {
			g := float32(startLin + delta*(float64(i+1)/float64(rampFrames)))
			idx := i * 2
			pcm[idx] *= g
			pcm[idx+1] *= g
		}
		gFinal := float32(targetLin)
		for i := rampFrames; i < frames; i++ {
			idx := i * 2
			pcm[idx] *= gFinal
			pcm[idx+1] *= gFinal
		}
	}
	p.currentGainLin = targetLin

	codec.SoftClipFloat32(pcm[:frames*channels], channels, p.softClipState[:channels])
}

func measureLinearLevels(pcm []float32) (rmsLin, peakLin float64) {
	if len(pcm) == 0 {
		return 0, 0
	}
	var sumSq float64
	for _, s := range pcm {
		v := math.Abs(float64(s))
		if v > peakLin {
			peakLin = v
		}
		sumSq += v * v
	}
	return math.Sqrt(sumSq / float64(len(pcm))), peakLin
}

func dbToLinear(db float64) float64 {
	if db <= minLevelDB {
		return 0
	}
	return math.Pow(10.0, db/20.0)
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
