package pipeline

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/thesyncim/gopus"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

const (
	minLevelDB = -120.0

	// DefaultVADThresholdDB is the default manual VAD speech-open energy threshold in dBFS.
	DefaultVADThresholdDB = -45.0
	// DefaultVADSensitivity is the balanced default sensitivity (0.0..1.0) for Automatic VAD.
	DefaultVADSensitivity = 0.5
	// DefaultVADHangover is the default post-speech hold duration before sending EOS.
	DefaultVADHangover = 500 * time.Millisecond
	// DefaultVADHysteresisDB lowers the manual VAD hold threshold while already speaking so soft
	// consonants and unstressed syllables stay continuous without mid-sentence cutouts.
	DefaultVADHysteresisDB = 6.0
	// DefaultVADPreRollFrames buffers 60 ms (3 * 20 ms) of audio prior to VAD onset so initial
	// consonants are preserved instead of clipped when speech begins.
	DefaultVADPreRollFrames = 3
	// DefaultEncoderIdleReset keeps the Opus encoder state warm across short pauses and only
	// resets codec history after extended silence.
	DefaultEncoderIdleReset = 1500 * time.Millisecond

	maxVADPreRollFrames   = 8
	preRollSilenceFloorDB = -90.0
	autoVADMinFloorDB     = -74.0
	autoVADWarmupFrames   = 10 // ~200 ms warm-up for Opus's neural SpeechDetector
	minInputGainDB        = -24.0
	maxInputGainDB        = 24.0
	fadeInSamplesPerCh    = 480 // 10 ms @ 48 kHz
	fadeOutSamplesPerCh   = codec.FrameSamplesPerChannel
	maxNormalFrameStep    = 35 * time.Millisecond
)

// Preprocessor is an optional TX DSP hook invoked during TX processing
// (see TwoStagePreprocessor and SpeechPreprocessor for decoupled pre-VAD HPF + post-VAD AGC).
type Preprocessor interface {
	Process(pcm []float32, channels int)
}

// AudioLevel reports real-time TX microphone energy, estimated noise floor, and speech probability.
type AudioLevel struct {
	RMSDB        float64 `json:"rmsDb"`
	PeakDB       float64 `json:"peakDb"`
	NoiseFloorDB float64 `json:"noiseFloorDb"`
	SpeechProb   float64 `json:"speechProb"`
	Active       bool    `json:"active"`
	Whispering   bool    `json:"whispering"`
}

// ComputeAudioLevel computes RMS and Peak levels in dBFS ([-120, 0]) for float32 PCM.
func ComputeAudioLevel(pcm []float32) (rmsDB, peakDB float64) {
	if len(pcm) == 0 {
		return minLevelDB, minLevelDB
	}
	var sumSq float64
	var peak float64
	for _, s := range pcm {
		v := math.Abs(float64(s))
		if v > peak {
			peak = v
		}
		sumSq += v * v
	}
	rms := math.Sqrt(sumSq / float64(len(pcm)))
	return linearToDB(rms), linearToDB(peak)
}

// AutoVADDynamicThresholdDB returns the indicative SNR-based trigger level (dBFS) for UI meters
// given the current estimated noise floor and automatic VAD sensitivity [0.0, 1.0].
func AutoVADDynamicThresholdDB(noiseFloorDB, sensitivity float64) float64 {
	sens := clampFloat64(sensitivity, 0.0, 1.0)
	snrOpen := 9.0 - 6.0*sens
	thr := noiseFloorDB + snrOpen*0.5
	if thr < autoVADMinFloorDB {
		thr = autoVADMinFloorDB
	}
	if thr > 0 {
		thr = 0
	}
	return thr
}

func linearToDB(v float64) float64 {
	if v <= 1e-6 {
		return minLevelDB
	}
	db := 20.0 * math.Log10(v)
	if db < minLevelDB {
		return minLevelDB
	}
	if db > 0 {
		return 0
	}
	return db
}

// TXConfig configures the TX voice processor.
type TXConfig struct {
	CaptureMode       storage.CaptureMode
	VADMode           storage.VADMode // Empty defaults to VADModeManual if VADThresholdDB != 0, else VADModeAuto
	VADSensitivity    float64         // Automatic VAD sensitivity in [0.0, 1.0] (default 0.5 when VADSensitivitySet is false)
	VADSensitivitySet bool
	VADThresholdDB    float64
	VADHangover       time.Duration
	VADHysteresisDB   float64                       // 0 defaults to DefaultVADHysteresisDB (6 dB); < 0 disables hysteresis
	VADPreRollFrames  int                           // 0 defaults to DefaultVADPreRollFrames (3 = 60 ms); < 0 disables pre-roll
	EncoderIdleReset  time.Duration                 // 0 defaults to DefaultEncoderIdleReset (1500 ms); < 0 resets immediately on EOS
	NoiseSuppression  storage.NoiseSuppressionLevel // Empty defaults to NoiseSuppressionOff for direct TXProcessor construction
	InputGainDB       float64                       // Post-VAD TX trim gain in dB [-24, +24] (default 0)
	Codec             protocol.Codec
	Quality           uint8
	QualitySet        bool
	Encrypted         bool
	Preprocessor      Preprocessor
}

// TXPacket is a ready-to-send encoded voice or whisper packet produced by TXProcessor.
type TXPacket struct {
	VoiceID       uint16
	Codec         protocol.Codec
	Data          []byte // Empty when EndOfStream is true (§4.6)
	EndOfStream   bool
	Encrypted     bool
	IsWhisper     bool
	WhisperTarget *vproto.WhisperTarget
}

// TXResult is produced for every 20ms captured PCM frame.
type TXResult struct {
	Level   AudioLevel
	Packets []TXPacket // 0, 1, or more packets (e.g. pre-roll onset frames or Voice<->Whisper EOS switch)
}

type preRollSlot struct {
	pcm        []float32
	chans      int
	rmsDB      float64
	speechProb float64
}

// TXProcessor drives microphone level metering, Automatic/Manual VAD, PTT/Continuous gating,
// Whisper routing, pre-roll onset preservation, smooth fade-in/out envelopes, Opus encoding,
// and TS3 empty end-of-stream frame generation.
type TXProcessor struct {
	mu sync.Mutex

	mode            storage.CaptureMode
	vadMode         storage.VADMode
	vadSensitivity  float64
	vadThresholdDB  float64
	vadHysteresisDB float64
	vadHangover     time.Duration
	preRollCap      int
	encIdleReset    time.Duration
	inputMuted      bool
	outputMuted     bool // Deafen: suppresses TX locally without mutating server client_input_muted
	pttActive       bool

	whisperTarget *vproto.WhisperTarget
	whisperActive bool

	channelCodec protocol.Codec
	quality      uint8
	encrypted    bool
	preproc      Preprocessor
	denoiser     *RNNoiseDenoiser
	inputGainDB  float64
	inputGainLin float64
	outGainLin   float64
	outClipState [2]float32

	enc       codec.Encoder
	speechDet *gopus.SpeechDetector
	detFrames uint64
	seq       *vproto.VoiceSequence
	pktBuf    []byte
	adaptBuf  []float32
	fadeBuf   []float32
	dspBuf    []float32
	detBuf    []float32

	hasNoiseFloor   bool
	noiseFloorDB    float64
	nonSpeechStreak int
	autoOnsetStreak int
	vadActive       bool
	hangoverElapsed time.Duration
	lastFrameTime   time.Time
	lastBurstEnd    time.Time
	fadedOutPrev    bool

	preRoll      []preRollSlot
	preRollHead  int
	preRollCount int

	transmitting  bool
	txWasWhisper  bool
	txLastTarget  *vproto.WhisperTarget
	txLastCodec   protocol.Codec
	txLastEncrypt bool

	encoderResets uint64 // Diagnostics/testing counter for deferred Opus encoder resets
}

// NewTXProcessor creates a TXProcessor initialized with cfg.
func NewTXProcessor(cfg TXConfig) *TXProcessor {
	mode := cfg.CaptureMode
	if mode == "" {
		mode = storage.CaptureModeVAD
	}
	vadMode := cfg.VADMode
	if vadMode == "" {
		if cfg.VADThresholdDB != 0 {
			vadMode = storage.VADModeManual
		} else {
			vadMode = storage.VADModeAuto
		}
	}
	sens := cfg.VADSensitivity
	if !cfg.VADSensitivitySet && sens == 0 {
		sens = DefaultVADSensitivity
	}
	sens = clampFloat64(sens, 0.0, 1.0)

	vadDB := cfg.VADThresholdDB
	if vadDB == 0 {
		vadDB = DefaultVADThresholdDB
	}
	hystDB := cfg.VADHysteresisDB
	if hystDB == 0 {
		hystDB = DefaultVADHysteresisDB
	} else if hystDB < 0 {
		hystDB = 0
	}
	hangover := cfg.VADHangover
	if hangover < 0 {
		hangover = DefaultVADHangover
	}
	preRollCap := cfg.VADPreRollFrames
	if preRollCap == 0 {
		preRollCap = DefaultVADPreRollFrames
	} else if preRollCap < 0 {
		preRollCap = 0
	}
	if preRollCap > maxVADPreRollFrames {
		preRollCap = maxVADPreRollFrames
	}
	idleReset := cfg.EncoderIdleReset
	if idleReset == 0 {
		idleReset = DefaultEncoderIdleReset
	} else if idleReset < 0 {
		idleReset = 0
	}
	chCodec := cfg.Codec
	if chCodec == 0 {
		chCodec = protocol.CodecOpusVoice
	}
	quality := cfg.Quality
	if !cfg.QualitySet && quality == 0 {
		quality = codec.DefaultQuality
	}

	var preRoll []preRollSlot
	if preRollCap > 0 {
		preRoll = make([]preRollSlot, preRollCap)
		for i := range preRoll {
			preRoll[i].pcm = make([]float32, StereoFrameSamples)
		}
	}

	det, _ := gopus.NewSpeechDetector(codec.SampleRate)
	nsLevel := cfg.NoiseSuppression
	if nsLevel == "" {
		nsLevel = storage.NoiseSuppressionOff
	}
	denoiser, _ := NewRNNoiseDenoiser(nsLevel)
	inGainDB := clampFloat64(cfg.InputGainDB, minInputGainDB, maxInputGainDB)
	inGainLin := dbToLinear(inGainDB)

	return &TXProcessor{
		mode:            mode,
		vadMode:         vadMode,
		vadSensitivity:  sens,
		vadThresholdDB:  vadDB,
		vadHysteresisDB: hystDB,
		vadHangover:     hangover,
		preRollCap:      preRollCap,
		encIdleReset:    idleReset,
		channelCodec:    chCodec,
		quality:         quality,
		encrypted:       cfg.Encrypted,
		preproc:         cfg.Preprocessor,
		denoiser:        denoiser,
		inputGainDB:     inGainDB,
		inputGainLin:    inGainLin,
		outGainLin:      inGainLin,
		speechDet:       det,
		seq:             vproto.NewVoiceSequence(1),
		pktBuf:          make([]byte, vproto.MaxC2SVoiceDataSize),
		adaptBuf:        make([]float32, StereoFrameSamples),
		fadeBuf:         make([]float32, StereoFrameSamples),
		dspBuf:          make([]float32, StereoFrameSamples),
		detBuf:          make([]float32, codec.FrameSamplesPerChannel),
		noiseFloorDB:    -65.0,
		preRoll:         preRoll,
	}
}

// SetChannelAudio updates the active channel's codec, quality, and voice encryption flag.
func (p *TXProcessor) SetChannelAudio(c protocol.Codec, quality uint8, encrypted bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if quality > 10 {
		quality = 10
	}
	codecChanged := p.channelCodec != c
	p.channelCodec = c
	p.quality = quality
	p.encrypted = encrypted

	if codecChanged {
		p.clearPreRollLocked()
		p.vadActive = false
		p.autoOnsetStreak = 0
		p.hangoverElapsed = 0
		p.outGainLin = p.inputGainLin
		p.outClipState = [2]float32{}
		if p.denoiser != nil {
			p.denoiser.Reset()
		}
		if p.enc != nil {
			_ = p.enc.Close()
			p.enc = nil
		}
		return
	}
	if p.enc != nil {
		_ = p.enc.SetQuality(quality)
	}
}

// SetCaptureMode switches between VAD, PTT, and Continuous transmission modes.
func (p *TXProcessor) SetCaptureMode(mode storage.CaptureMode) {
	p.mu.Lock()
	if p.mode != mode {
		p.mode = mode
		p.vadActive = false
		p.hangoverElapsed = 0
		p.clearPreRollLocked()
	}
	p.mu.Unlock()
}

// CaptureMode returns the active capture mode.
func (p *TXProcessor) CaptureMode() storage.CaptureMode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode
}

// SetVAD configures manual VAD energy threshold (dBFS) and hangover duration.
func (p *TXProcessor) SetVAD(thresholdDB float64, hangover time.Duration) {
	p.mu.Lock()
	p.vadThresholdDB = thresholdDB
	if hangover < 0 {
		hangover = 0
	}
	p.vadHangover = hangover
	p.mu.Unlock()
}

// SetVADMode switches between Automatic (neural + adaptive SNR) and Manual (fixed dBFS gate) VAD
// and updates Automatic VAD sensitivity in [0.0, 1.0].
func (p *TXProcessor) SetVADMode(mode storage.VADMode, sensitivity float64) {
	if mode != storage.VADModeAuto && mode != storage.VADModeManual {
		mode = storage.VADModeAuto
	}
	p.mu.Lock()
	if p.vadMode != mode {
		p.vadMode = mode
		p.vadActive = false
		p.autoOnsetStreak = 0
		p.hangoverElapsed = 0
		p.clearPreRollLocked()
	}
	p.vadSensitivity = clampFloat64(sensitivity, 0.0, 1.0)
	p.mu.Unlock()
}

// VADSettings returns the current VAD mode, auto sensitivity, manual threshold, and hangover.
func (p *TXProcessor) VADSettings() (mode storage.VADMode, sensitivity float64, thresholdDB float64, hangover time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.vadMode, p.vadSensitivity, p.vadThresholdDB, p.vadHangover
}

// ResetNoiseEstimate clears the adaptive noise floor, RNNoise state, and neural speech detector (e.g. on mic switch).
func (p *TXProcessor) ResetNoiseEstimate() {
	p.mu.Lock()
	p.hasNoiseFloor = false
	p.noiseFloorDB = -65.0
	p.nonSpeechStreak = 0
	p.autoOnsetStreak = 0
	p.detFrames = 0
	p.outGainLin = p.inputGainLin
	p.outClipState = [2]float32{}
	if p.denoiser != nil {
		p.denoiser.Reset()
	}
	if p.speechDet != nil {
		p.speechDet.Reset()
	}
	p.mu.Unlock()
}

// SetNoiseSuppression updates the pure-Go RNNoise neural noise suppression level live (off|low|medium|high).
func (p *TXProcessor) SetNoiseSuppression(level storage.NoiseSuppressionLevel) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.denoiser == nil {
		d, err := NewRNNoiseDenoiser(level)
		if err != nil {
			return err
		}
		p.denoiser = d
	} else if err := p.denoiser.SetLevel(level); err != nil {
		return err
	}
	// Reset noise floor baseline when switching denoiser level so SNR adapts cleanly.
	p.hasNoiseFloor = false
	p.noiseFloorDB = -65.0
	p.nonSpeechStreak = 0
	p.autoOnsetStreak = 0
	return nil
}

// NoiseSuppression returns the active RNNoise neural noise suppression level.
func (p *TXProcessor) NoiseSuppression() storage.NoiseSuppressionLevel {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.denoiser == nil {
		return storage.NoiseSuppressionOff
	}
	return p.denoiser.Level()
}

// SetInputGainDB sets the post-VAD TX microphone trim gain in dB [-24, +24].
func (p *TXProcessor) SetInputGainDB(db float64) {
	if math.IsNaN(db) || math.IsInf(db, 0) {
		return
	}
	clamped := clampFloat64(db, minInputGainDB, maxInputGainDB)
	lin := dbToLinear(clamped)
	p.mu.Lock()
	p.inputGainDB = clamped
	p.inputGainLin = lin
	if p.outGainLin <= 0 || p.outGainLin > lin {
		p.outGainLin = lin
	}
	p.mu.Unlock()
}

// InputGainDB returns the active TX microphone trim gain in dB.
func (p *TXProcessor) InputGainDB() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inputGainDB
}

// NoiseFloorDB returns the current estimated stationary noise floor in dBFS.
func (p *TXProcessor) NoiseFloorDB() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.noiseFloorDB
}

// SetPTT sets the Push-To-Talk active state.
func (p *TXProcessor) SetPTT(active bool) {
	p.mu.Lock()
	p.pttActive = active
	p.mu.Unlock()
}

// SetInputMuted mutes or unmutes local microphone transmission.
func (p *TXProcessor) SetInputMuted(muted bool) {
	p.mu.Lock()
	p.inputMuted = muted
	if muted {
		p.vadActive = false
		p.hangoverElapsed = 0
		p.clearPreRollLocked()
	}
	p.mu.Unlock()
}

// SetOutputMuted updates local deafen state (when true, TX is blocked locally).
func (p *TXProcessor) SetOutputMuted(muted bool) {
	p.mu.Lock()
	p.outputMuted = muted
	if muted {
		p.vadActive = false
		p.hangoverElapsed = 0
		p.clearPreRollLocked()
	}
	p.mu.Unlock()
}

// SetWhisperTarget installs or clears (when target == nil) the whisper routing target.
func (p *TXProcessor) SetWhisperTarget(target *vproto.WhisperTarget) error {
	if target != nil {
		if err := target.Validate(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if target == nil {
		p.whisperTarget = nil
		p.whisperActive = false
		return nil
	}
	cp := target.Clone()
	p.whisperTarget = &cp
	return nil
}

// SetWhisperActive enables or disables active whisper transmission (requires a configured WhisperTarget).
func (p *TXProcessor) SetWhisperActive(active bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if active && p.whisperTarget == nil {
		return fmt.Errorf("voice/pipeline: cannot enable whisper without a configured whisper target")
	}
	p.whisperActive = active
	return nil
}

// WhisperState returns whether whisper is currently active and a copy of the configured target.
func (p *TXProcessor) WhisperState() (active bool, target *vproto.WhisperTarget) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.whisperTarget != nil {
		cp := p.whisperTarget.Clone()
		target = &cp
	}
	return p.whisperActive, target
}

// SetPreprocessor sets or clears the optional TX DSP hook.
func (p *TXProcessor) SetPreprocessor(pp Preprocessor) {
	p.mu.Lock()
	p.preproc = pp
	p.mu.Unlock()
}

// IsTransmitting reports whether the TX processor is currently in an active voice/whisper burst.
func (p *TXProcessor) IsTransmitting() (talking, whispering bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.transmitting, p.transmitting && p.txWasWhisper
}

// EncoderResets returns how many times the Opus encoder was reset (diagnostics/tests).
func (p *TXProcessor) EncoderResets() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.encoderResets
}

// ProcessFrame evaluates one 20ms captured PCM frame (960 * inputChannels float32 samples),
// running HPF -> Automatic/Manual VAD (with pre-roll & hysteresis) -> post-VAD AGC/limiting ->
// smooth fade envelopes -> Opus encoding -> TS3 packet / EOS emission.
func (p *TXProcessor) ProcessFrame(pcm []float32, inputChannels int, now time.Time) (TXResult, error) {
	if inputChannels != 1 && inputChannels != 2 {
		return TXResult{}, fmt.Errorf("voice/pipeline: unsupported TX input channels %d", inputChannels)
	}
	wantSamples := codec.FrameSamplesPerChannel * inputChannels
	if len(pcm) != wantSamples {
		return TXResult{}, fmt.Errorf("voice/pipeline: TX frame length %d != %d (%dch * 960)", len(pcm), wantSamples, inputChannels)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	// Stage 1: Pre-VAD cleanup & neural noise suppression.
	// On OpusVoice mono channels, RNNoise (preceded by its 80 Hz HPF and headroom guard) runs
	// continuously on every 20 ms frame so its RNN state stays warm and hangover tails stay whisper-quiet.
	// On OpusMusic stereo channels, RNNoise is automatically bypassed so music is never stripped.
	twoStage, isTwoStage := p.preproc.(TwoStagePreprocessor)
	isVoiceChannel := p.channelCodec == protocol.CodecOpusVoice
	var (
		rnnProb  float64
		denoised bool
	)
	if isVoiceChannel && inputChannels == 1 && p.denoiser != nil && p.denoiser.Enabled() {
		rnnProb, denoised = p.denoiser.ProcessMono20ms(pcm)
	} else if isTwoStage && isVoiceChannel {
		twoStage.ProcessPreVAD(pcm, inputChannels)
	} else if !isTwoStage && p.preproc != nil {
		p.preproc.Process(pcm, inputChannels)
	}

	// Stage 2: Measure clean post-denoise/HPF levels, neural speech probability, and adaptive noise floor.
	rmsDB, peakDB := ComputeAudioLevel(pcm)
	frameStep := p.computeFrameStepLocked(now)
	p.lastFrameTime = now

	var gopusProb float64
	if p.vadMode == storage.VADModeAuto && p.speechDet != nil {
		mono := p.monoForDetectorLocked(pcm, inputChannels)
		if prob, err := p.speechDet.AnalyzeFloat32(mono); err == nil {
			gopusProb = float64(prob)
		}
		p.detFrames++
	}

	// Fuse RNNoise's time-aligned speech probability with Opus's SpeechDetector when RNNoise is active.
	// RNNoise responds immediately on speech end (avoiding sluggish tail extension), while both agree ~1.0 on speech.
	speechProb := gopusProb
	openProb := gopusProb
	holdProb := gopusProb
	if denoised {
		if p.detFrames < autoVADWarmupFrames {
			openProb = rnnProb
			holdProb = rnnProb
		} else {
			openProb = 0.65*rnnProb + 0.35*gopusProb
			holdProb = 0.80*rnnProb + 0.20*gopusProb
		}
		if p.vadActive {
			speechProb = holdProb
		} else {
			speechProb = openProb
		}
	}

	p.updateNoiseFloorLocked(rmsDB, speechProb, denoised)
	snrDB := rmsDB - p.noiseFloorDB

	blocked := p.inputMuted || p.outputMuted || !codec.IsOpusCodec(p.channelCodec)

	// Stage 3: Gating decision (Whisper / Continuous / PTT / Auto VAD / Manual VAD).
	var wantTX bool
	var wantWhisper bool
	var activeTarget *vproto.WhisperTarget
	var useVADPreRoll bool
	var fadeOutTail bool

	if blocked {
		p.vadActive = false
		p.autoOnsetStreak = 0
		p.hangoverElapsed = 0
		p.clearPreRollLocked()
	} else if p.whisperActive && p.whisperTarget != nil {
		wantTX = true
		wantWhisper = true
		cp := p.whisperTarget.Clone()
		activeTarget = &cp
		p.vadActive = false
		p.hangoverElapsed = 0
		p.clearPreRollLocked()
	} else {
		switch p.mode {
		case storage.CaptureModeContinuous:
			wantTX = true
			p.clearPreRollLocked()
		case storage.CaptureModePTT:
			wantTX = p.pttActive
			p.clearPreRollLocked()
		default: // CaptureModeVAD
			wantTX, useVADPreRoll, fadeOutTail = p.evalVADLocked(rmsDB, snrDB, openProb, holdProb, denoised, frameStep)
		}
	}

	res := TXResult{
		Level: AudioLevel{
			RMSDB:        rmsDB,
			PeakDB:       peakDB,
			NoiseFloorDB: p.noiseFloorDB,
			SpeechProb:   speechProb,
			Active:       wantTX,
			Whispering:   wantTX && wantWhisper,
		},
	}

	if !wantTX {
		if p.transmitting {
			res.Packets = append(res.Packets, p.buildEOSLocked())
			p.endBurstLocked(now, false)
		}
		if !blocked && p.mode == storage.CaptureModeVAD {
			p.pushPreRollLocked(pcm, inputChannels, rmsDB, speechProb)
		}
		if isTwoStage {
			twoStage.StepIdle()
		}
		p.outGainLin = p.inputGainLin
		return res, nil
	}

	// If switching cleanly between normal Voice and VoiceWhisper mid-burst, close the old stream first.
	if p.transmitting && p.txWasWhisper != wantWhisper {
		res.Packets = append(res.Packets, p.buildEOSLocked())
		p.endBurstLocked(now, true)
	}

	startingBurst := !p.transmitting

	enc, err := p.ensureEncoderLocked()
	if err != nil {
		return res, err
	}

	// Deferred encoder reset: keep codec state warm across short intra-sentence pauses,
	// resetting only after extended silence (or when immediate reset is configured).
	if startingBurst && !p.lastBurstEnd.IsZero() {
		if p.encIdleReset == 0 || now.Sub(p.lastBurstEnd) >= p.encIdleReset {
			enc.Reset()
			p.encoderResets++
		}
	}

	fadeInPending := startingBurst || p.fadedOutPrev
	p.fadedOutPrev = false

	postClipped := false
	if isTwoStage && isVoiceChannel {
		if sp, ok := twoStage.(*SpeechPreprocessor); ok {
			postClipped = sp.Enabled() || sp.DownwardLevelerEnabled()
		} else {
			postClipped = true
		}
	}

	// Stage 4: Flush buffered pre-roll onset frames (post-VAD dynamics + user gain + fade-in on first frame).
	if startingBurst && useVADPreRoll && p.preRollCount > 0 {
		preFrames := p.collectPreRollLocked()
		for _, pf := range preFrames {
			nSamp := codec.FrameSamplesPerChannel * pf.chans
			framePCM := p.dspBuf[:nSamp]
			copy(framePCM, pf.pcm[:nSamp])
			if isTwoStage && isVoiceChannel {
				twoStage.ProcessPostVAD(framePCM, pf.chans, true, pf.speechProb, p.noiseFloorDB)
			}
			p.applyInputGainAndSoftClipLocked(framePCM, pf.chans, denoised, postClipped)
			if fadeInPending {
				framePCM = p.copyWithFadeInLocked(framePCM, pf.chans)
				fadeInPending = false
			}
			pkt, encErr := p.encodePacketLocked(enc, framePCM, pf.chans, wantWhisper, activeTarget)
			if encErr != nil {
				return res, encErr
			}
			res.Packets = append(res.Packets, pkt)
		}
		p.clearPreRollLocked()
	}

	// Stage 5: Apply post-VAD dynamics + user input gain + peak soft-clip + fade envelopes, then Opus encode.
	curPCM := pcm
	needCopy := (isTwoStage && isVoiceChannel) || p.inputGainDB != 0 || denoised
	if needCopy {
		curPCM = p.dspBuf[:wantSamples]
		copy(curPCM, pcm[:wantSamples])
		if isTwoStage && isVoiceChannel {
			twoStage.ProcessPostVAD(curPCM, inputChannels, true, speechProb, p.noiseFloorDB)
		}
		p.applyInputGainAndSoftClipLocked(curPCM, inputChannels, denoised, postClipped)
	}
	switch {
	case fadeInPending && fadeOutTail:
		curPCM = p.copyWithFadeInLocked(curPCM, inputChannels)
		applyHalfCosineFadeOutInPlace(curPCM, inputChannels, fadeOutSamplesPerCh)
		p.fadedOutPrev = true
	case fadeInPending:
		curPCM = p.copyWithFadeInLocked(curPCM, inputChannels)
	case fadeOutTail:
		curPCM = p.copyWithFadeOutLocked(curPCM, inputChannels)
		p.fadedOutPrev = true
	}

	pkt, err := p.encodePacketLocked(enc, curPCM, inputChannels, wantWhisper, activeTarget)
	if err != nil {
		return res, err
	}
	res.Packets = append(res.Packets, pkt)

	p.transmitting = true
	p.txWasWhisper = wantWhisper
	p.txLastTarget = activeTarget
	p.txLastCodec = p.channelCodec
	p.txLastEncrypt = p.encrypted
	return res, nil
}

// FlushEndOfStream emits an explicit empty EOS packet if currently transmitting (e.g. on channel leave or shutdown).
func (p *TXProcessor) FlushEndOfStream() *TXPacket {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.vadActive = false
	p.hangoverElapsed = 0
	p.clearPreRollLocked()
	if !p.transmitting {
		return nil
	}
	pkt := p.buildEOSLocked()
	p.endBurstLocked(time.Now(), true)
	return &pkt
}

// Close releases encoder resources.
func (p *TXProcessor) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clearPreRollLocked()
	if p.enc != nil {
		err := p.enc.Close()
		p.enc = nil
		return err
	}
	return nil
}

func (p *TXProcessor) evalVADLocked(rmsDB, snrDB, openProb, holdProb float64, denoised bool, frameStep time.Duration) (wantTX, usePreRoll, fadeOutTail bool) {
	if p.vadMode == storage.VADModeAuto && (p.speechDet != nil || denoised) {
		sens := p.vadSensitivity
		probOpen := 0.65 - 0.35*sens
		snrOpen := 9.0 - 6.0*sens
		probHold := probOpen * 0.55
		snrHold := math.Max(2.0, snrOpen*0.45)
		aboveFloor := rmsDB > autoVADMinFloorDB
		warmed := denoised || p.detFrames >= autoVADWarmupFrames

		if !p.vadActive {
			neuralOpen := openProb >= probOpen && snrDB >= snrOpen*0.5
			warmupFastOpen := !warmed && snrDB >= snrOpen+3.0 && rmsDB > -65.0
			loudSpeechFastOpen := warmed && snrDB >= snrOpen+6.0 && openProb >= probOpen*0.55 && rmsDB > -65.0
			if aboveFloor && (neuralOpen || warmupFastOpen || loudSpeechFastOpen) {
				// Require 2 consecutive qualifying frames (40 ms) to reject isolated keyboard/mouse
				// clicks; frame 1 is preserved in preRoll so zero onset audio is lost when frame 2 confirms.
				p.autoOnsetStreak++
				if p.autoOnsetStreak >= 2 {
					p.autoOnsetStreak = 0
					p.vadActive = true
					p.hangoverElapsed = 0
					return true, true, false
				}
				return false, false, false
			}
			p.autoOnsetStreak = 0
			return false, false, false
		}

		// Already active: require neural speech evidence (or moderate speech probability + clear SNR)
		// to refresh hangover so a newly turned-on loud fan/white noise (prob ~0.01) can never lock VAD open;
		// brief unvoiced consonants (40-150ms) are smoothly bridged by the 500ms hangover window.
		if aboveFloor && (holdProb >= probHold || (holdProb >= probHold*0.5 && snrDB >= snrHold)) {
			p.hangoverElapsed = 0
			return true, false, false
		}
		return p.advanceHangoverLocked(frameStep)
	}

	// Classic Manual Volume Gate with dual-threshold hysteresis.
	if !p.vadActive {
		if rmsDB >= p.vadThresholdDB {
			p.vadActive = true
			p.hangoverElapsed = 0
			return true, true, false
		}
		return false, false, false
	}

	holdDB := p.vadThresholdDB - p.vadHysteresisDB
	if rmsDB >= holdDB {
		p.hangoverElapsed = 0
		return true, false, false
	}
	return p.advanceHangoverLocked(frameStep)
}

func (p *TXProcessor) advanceHangoverLocked(frameStep time.Duration) (wantTX, usePreRoll, fadeOutTail bool) {
	p.hangoverElapsed += frameStep
	if p.hangoverElapsed < p.vadHangover {
		fadeOut := p.vadHangover >= 2*codec.FrameDuration && p.hangoverElapsed+codec.FrameDuration >= p.vadHangover
		return true, false, fadeOut
	}
	p.vadActive = false
	p.hangoverElapsed = 0
	return false, false, false
}

func (p *TXProcessor) updateNoiseFloorLocked(rmsDB, speechProb float64, denoised bool) {
	minClamp := -85.0
	initClamp := -82.0
	if denoised {
		minClamp = -95.0
		initClamp = -95.0
	}
	if rmsDB <= -118.0 {
		// Exact digital silence: ignore raw hardware SILENT buffers, or gently drift toward
		// the denoised floor when RNNoise suppresses a quiet room all the way to silence.
		if denoised && !p.vadActive {
			if !p.hasNoiseFloor {
				p.noiseFloorDB = -92.0
				p.hasNoiseFloor = true
			} else {
				p.noiseFloorDB += 0.10 * (-95.0 - p.noiseFloorDB)
			}
		}
		return
	}
	if !denoised && rmsDB <= -100.0 {
		// Ignore raw near-zero silence so hardware SILENT frames don't drag noise floor to -120 dBFS.
		return
	}
	if !p.hasNoiseFloor {
		p.noiseFloorDB = clampFloat64(rmsDB, initClamp, -40.0)
		p.hasNoiseFloor = true
		return
	}

	if rmsDB < p.noiseFloorDB {
		p.noiseFloorDB += 0.25 * (rmsDB - p.noiseFloorDB)
		p.nonSpeechStreak = 0
	} else if !p.vadActive {
		if p.vadMode == storage.VADModeAuto && (denoised || (p.speechDet != nil && p.detFrames >= autoVADWarmupFrames)) && speechProb < 0.20 {
			// Require >= 5 consecutive non-speech frames (~100 ms) so isolated keyboard clicks do not
			// raise the floor, while a newly turned-on fan or AC adapts smoothly.
			p.nonSpeechStreak++
			if p.nonSpeechStreak >= 5 {
				p.noiseFloorDB += 0.025 * (rmsDB - p.noiseFloorDB)
			}
		} else if rmsDB < p.noiseFloorDB+8.0 && speechProb < 0.35 {
			p.nonSpeechStreak = 0
			p.noiseFloorDB += 0.015 * (rmsDB - p.noiseFloorDB)
		} else {
			p.nonSpeechStreak = 0
		}
	} else {
		p.nonSpeechStreak = 0
	}

	p.noiseFloorDB = clampFloat64(p.noiseFloorDB, minClamp, -35.0)
}

func (p *TXProcessor) applyInputGainAndSoftClipLocked(pcm []float32, chans int, denoised, postClipped bool) {
	if p.inputGainDB != 0 {
		targetLin := p.inputGainLin
		if p.inputGainDB > 0 {
			_, peakLin := measureLinearLevels(pcm)
			const maxOutPeak = 0.95
			if peakLin > 0 && peakLin*targetLin > maxOutPeak {
				targetLin = maxOutPeak / peakLin
			}
		}
		if p.outGainLin <= 0 {
			p.outGainLin = targetLin
		}
		startLin := p.outGainLin
		if targetLin < p.outGainLin {
			p.outGainLin = targetLin
		} else {
			p.outGainLin += 0.25 * (targetLin - p.outGainLin)
			if math.Abs(p.outGainLin-targetLin) < 1e-4 {
				p.outGainLin = targetLin
			}
		}
		endLin := p.outGainLin
		frames := len(pcm) / chans
		rampFrames := 240 // 5 ms @ 48 kHz
		if rampFrames > frames {
			rampFrames = frames
		}
		delta := endLin - startLin
		if chans == 1 {
			for i := 0; i < rampFrames; i++ {
				g := float32(startLin + delta*(float64(i+1)/float64(rampFrames)))
				pcm[i] *= g
			}
			gEnd := float32(endLin)
			for i := rampFrames; i < frames; i++ {
				pcm[i] *= gEnd
			}
		} else {
			for i := 0; i < rampFrames; i++ {
				g := float32(startLin + delta*(float64(i+1)/float64(rampFrames)))
				idx := i * 2
				pcm[idx] *= g
				pcm[idx+1] *= g
			}
			gEnd := float32(endLin)
			for i := rampFrames; i < frames; i++ {
				idx := i * 2
				pcm[idx] *= gEnd
				pcm[idx+1] *= gEnd
			}
		}
	} else {
		p.outGainLin = 1.0
	}
	// Guard against near-full-scale clipping without double-clipping frames already protected by ProcessPostVAD.
	if p.inputGainDB > 0 || (denoised && !postClipped) {
		codec.SoftClipFloat32(pcm, chans, p.outClipState[:chans])
	}
}

func (p *TXProcessor) monoForDetectorLocked(pcm []float32, chans int) []float32 {
	if chans == 1 {
		return pcm[:codec.FrameSamplesPerChannel]
	}
	out := p.detBuf[:codec.FrameSamplesPerChannel]
	for i := 0; i < codec.FrameSamplesPerChannel; i++ {
		out[i] = 0.5 * (pcm[i*2] + pcm[i*2+1])
	}
	return out
}

func (p *TXProcessor) computeFrameStepLocked(now time.Time) time.Duration {
	if p.lastFrameTime.IsZero() || now.IsZero() {
		return codec.FrameDuration
	}
	dt := now.Sub(p.lastFrameTime)
	if dt > maxNormalFrameStep {
		return dt
	}
	return codec.FrameDuration
}

func (p *TXProcessor) pushPreRollLocked(pcm []float32, chans int, rmsDB, speechProb float64) {
	if p.preRollCap == 0 {
		return
	}
	n := codec.FrameSamplesPerChannel * chans
	var slotIdx int
	if p.preRollCount < p.preRollCap {
		slotIdx = (p.preRollHead + p.preRollCount) % p.preRollCap
		p.preRollCount++
	} else {
		slotIdx = p.preRollHead
		p.preRollHead = (p.preRollHead + 1) % p.preRollCap
	}
	copy(p.preRoll[slotIdx].pcm[:n], pcm[:n])
	p.preRoll[slotIdx].chans = chans
	p.preRoll[slotIdx].rmsDB = rmsDB
	p.preRoll[slotIdx].speechProb = speechProb
}

func (p *TXProcessor) collectPreRollLocked() []preRollSlot {
	if p.preRollCount == 0 {
		return nil
	}
	ordered := make([]preRollSlot, 0, p.preRollCount)
	startEmitting := false
	for i := 0; i < p.preRollCount; i++ {
		slot := p.preRoll[(p.preRollHead+i)%p.preRollCap]
		// Skip leading dead-zero frames (e.g. WASAPI SILENT buffers or synthetic zero silence),
		// emitting from the earliest non-silent onset frame onward.
		if !startEmitting && slot.rmsDB <= preRollSilenceFloorDB {
			continue
		}
		startEmitting = true
		ordered = append(ordered, slot)
	}
	return ordered
}

func (p *TXProcessor) clearPreRollLocked() {
	p.preRollHead = 0
	p.preRollCount = 0
}

func (p *TXProcessor) copyWithFadeInLocked(pcm []float32, chans int) []float32 {
	n := codec.FrameSamplesPerChannel * chans
	out := p.fadeBuf[:n]
	copy(out, pcm[:n])
	applyHalfCosineFadeInInPlace(out, chans, fadeInSamplesPerCh)
	return out
}

func (p *TXProcessor) copyWithFadeOutLocked(pcm []float32, chans int) []float32 {
	n := codec.FrameSamplesPerChannel * chans
	out := p.fadeBuf[:n]
	copy(out, pcm[:n])
	applyHalfCosineFadeOutInPlace(out, chans, fadeOutSamplesPerCh)
	return out
}

func applyHalfCosineFadeInInPlace(pcm []float32, chans, rampFrames int) {
	frames := len(pcm) / chans
	if rampFrames > frames {
		rampFrames = frames
	}
	if rampFrames <= 1 {
		return
	}
	inv := math.Pi / float64(rampFrames)
	if chans == 1 {
		for i := 0; i < rampFrames; i++ {
			w := float32(0.5 * (1.0 - math.Cos(float64(i)*inv)))
			pcm[i] *= w
		}
		return
	}
	for i := 0; i < rampFrames; i++ {
		w := float32(0.5 * (1.0 - math.Cos(float64(i)*inv)))
		idx := i * 2
		pcm[idx] *= w
		pcm[idx+1] *= w
	}
}

func applyHalfCosineFadeOutInPlace(pcm []float32, chans, rampFrames int) {
	frames := len(pcm) / chans
	if rampFrames > frames {
		rampFrames = frames
	}
	if rampFrames <= 1 {
		return
	}
	start := frames - rampFrames
	inv := math.Pi / float64(rampFrames-1)
	if chans == 1 {
		for i := 0; i < rampFrames; i++ {
			w := float32(0.5 * (1.0 + math.Cos(float64(i)*inv)))
			pcm[start+i] *= w
		}
		return
	}
	for i := 0; i < rampFrames; i++ {
		w := float32(0.5 * (1.0 + math.Cos(float64(i)*inv)))
		idx := (start + i) * 2
		pcm[idx] *= w
		pcm[idx+1] *= w
	}
}

func (p *TXProcessor) encodePacketLocked(enc codec.Encoder, pcm []float32, inputChannels int, wantWhisper bool, activeTarget *vproto.WhisperTarget) (TXPacket, error) {
	encChans := enc.Channels()
	encInput := p.adaptChannelsLocked(pcm, inputChannels, encChans)

	maxData := vproto.MaxC2SVoiceDataSize
	if wantWhisper && activeTarget != nil {
		maxData = activeTarget.MaxDataSize()
	}
	if maxData <= 0 {
		return TXPacket{}, vproto.ErrPayloadTooLarge
	}
	if maxData > len(p.pktBuf) {
		maxData = len(p.pktBuf)
	}

	n, err := enc.EncodeFloat32(encInput, p.pktBuf[:maxData])
	if err != nil {
		return TXPacket{}, fmt.Errorf("voice/pipeline: opus encode: %w", err)
	}

	payloadCopy := make([]byte, n)
	copy(payloadCopy, p.pktBuf[:n])

	var targetCopy *vproto.WhisperTarget
	if activeTarget != nil {
		cp := activeTarget.Clone()
		targetCopy = &cp
	}

	return TXPacket{
		VoiceID:       p.seq.Next(),
		Codec:         p.channelCodec,
		Data:          payloadCopy,
		EndOfStream:   false,
		Encrypted:     p.encrypted,
		IsWhisper:     wantWhisper,
		WhisperTarget: targetCopy,
	}, nil
}

func (p *TXProcessor) ensureEncoderLocked() (codec.Encoder, error) {
	if p.enc != nil && p.enc.Codec() == p.channelCodec {
		return p.enc, nil
	}
	if p.enc != nil {
		_ = p.enc.Close()
		p.enc = nil
	}
	enc, err := codec.NewEncoder(p.channelCodec, codec.EncoderOptions{
		Quality:    p.quality,
		QualitySet: true,
	})
	if err != nil {
		return nil, err
	}
	p.enc = enc
	return enc, nil
}

func (p *TXProcessor) adaptChannelsLocked(pcm []float32, srcChans, dstChans int) []float32 {
	if srcChans == dstChans {
		return pcm
	}
	if srcChans == 1 && dstChans == 2 {
		// Upmix mono mic to dual-mono stereo for OpusMusic channels.
		out := p.adaptBuf[:codec.FrameSamplesPerChannel*2]
		for i := 0; i < codec.FrameSamplesPerChannel; i++ {
			s := pcm[i]
			out[i*2] = s
			out[i*2+1] = s
		}
		return out
	}
	// Downmix stereo input to mono for OpusVoice channels.
	out := p.adaptBuf[:codec.FrameSamplesPerChannel]
	for i := 0; i < codec.FrameSamplesPerChannel; i++ {
		out[i] = 0.5 * (pcm[i*2] + pcm[i*2+1])
	}
	return out
}

func (p *TXProcessor) buildEOSLocked() TXPacket {
	var targetCopy *vproto.WhisperTarget
	if p.txLastTarget != nil {
		cp := p.txLastTarget.Clone()
		targetCopy = &cp
	}
	return TXPacket{
		VoiceID:       p.seq.Next(),
		Codec:         p.txLastCodec,
		Data:          nil,
		EndOfStream:   true,
		Encrypted:     p.txLastEncrypt,
		IsWhisper:     p.txWasWhisper,
		WhisperTarget: targetCopy,
	}
}

func (p *TXProcessor) endBurstLocked(now time.Time, forceReset bool) {
	p.transmitting = false
	p.txWasWhisper = false
	p.txLastTarget = nil
	p.fadedOutPrev = false
	p.lastBurstEnd = now
	if forceReset && p.enc != nil {
		p.enc.Reset()
		p.encoderResets++
		p.lastBurstEnd = time.Time{}
	}
}
