package pipeline

import (
	"fmt"
	"math"
	"sync"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

const minLevelDB = -120.0

// Preprocessor is an optional TX DSP hook invoked before VAD evaluation and Opus encoding
// (reserved for future Noise Suppression / Automatic Gain Control plugins).
type Preprocessor interface {
	Process(pcm []float32, channels int)
}

// AudioLevel reports real-time TX microphone energy in dBFS.
type AudioLevel struct {
	RMSDB      float64 `json:"rmsDb"`
	PeakDB     float64 `json:"peakDb"`
	Active     bool    `json:"active"`
	Whispering bool    `json:"whispering"`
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
	CaptureMode    storage.CaptureMode
	VADThresholdDB float64
	VADHangover    time.Duration
	Codec          protocol.Codec
	Quality        uint8
	QualitySet     bool
	Encrypted      bool
	Preprocessor   Preprocessor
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
	Packets []TXPacket // 0, 1, or 2 packets (2 when switching directly between normal Voice and Whisper)
}

// TXProcessor drives microphone level metering, VAD/PTT/Continuous gating, Whisper routing,
// Opus encoding, and TS3 empty end-of-stream frame generation.
type TXProcessor struct {
	mu sync.Mutex

	mode           storage.CaptureMode
	vadThresholdDB float64
	vadHangover    time.Duration
	inputMuted     bool
	outputMuted    bool // Deafen: suppresses TX locally without mutating server client_input_muted
	pttActive      bool

	whisperTarget *vproto.WhisperTarget
	whisperActive bool

	channelCodec protocol.Codec
	quality      uint8
	encrypted    bool
	preproc      Preprocessor

	enc       codec.Encoder
	seq       *vproto.VoiceSequence
	pktBuf    []byte
	adaptBuf  []float32
	lastVoice time.Time

	transmitting  bool
	txWasWhisper  bool
	txLastTarget  *vproto.WhisperTarget
	txLastCodec   protocol.Codec
	txLastEncrypt bool
}

// NewTXProcessor creates a TXProcessor initialized with cfg.
func NewTXProcessor(cfg TXConfig) *TXProcessor {
	mode := cfg.CaptureMode
	if mode == "" {
		mode = storage.CaptureModeVAD
	}
	vadDB := cfg.VADThresholdDB
	if vadDB == 0 {
		vadDB = -45.0
	}
	hangover := cfg.VADHangover
	if hangover < 0 {
		hangover = 300 * time.Millisecond
	}
	chCodec := cfg.Codec
	if chCodec == 0 {
		chCodec = protocol.CodecOpusVoice
	}
	quality := cfg.Quality
	if !cfg.QualitySet && quality == 0 {
		quality = codec.DefaultQuality
	}
	return &TXProcessor{
		mode:           mode,
		vadThresholdDB: vadDB,
		vadHangover:    hangover,
		channelCodec:   chCodec,
		quality:        quality,
		encrypted:      cfg.Encrypted,
		preproc:        cfg.Preprocessor,
		seq:            vproto.NewVoiceSequence(1),
		pktBuf:         make([]byte, vproto.MaxC2SVoiceDataSize),
		adaptBuf:       make([]float32, StereoFrameSamples),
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
	p.mode = mode
	p.mu.Unlock()
}

// CaptureMode returns the active capture mode.
func (p *TXProcessor) CaptureMode() storage.CaptureMode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode
}

// SetVAD configures the VAD energy threshold (dBFS) and hangover duration.
func (p *TXProcessor) SetVAD(thresholdDB float64, hangover time.Duration) {
	p.mu.Lock()
	p.vadThresholdDB = thresholdDB
	if hangover < 0 {
		hangover = 0
	}
	p.vadHangover = hangover
	p.mu.Unlock()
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
	p.mu.Unlock()
}

// SetOutputMuted updates local deafen state (when true, TX is blocked locally).
func (p *TXProcessor) SetOutputMuted(muted bool) {
	p.mu.Lock()
	p.outputMuted = muted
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

// ProcessFrame evaluates one 20ms captured PCM frame (960 * inputChannels float32 samples),
// applies gating/VAD/PTT/Whisper logic, encodes with Opus when active, and produces TXPackets.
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

	if p.preproc != nil {
		p.preproc.Process(pcm, inputChannels)
	}

	rmsDB, peakDB := ComputeAudioLevel(pcm)

	blocked := p.inputMuted || p.outputMuted || !codec.IsOpusCodec(p.channelCodec)

	var wantTX bool
	var wantWhisper bool
	var activeTarget *vproto.WhisperTarget

	if !blocked {
		if p.whisperActive && p.whisperTarget != nil {
			wantTX = true
			wantWhisper = true
			cp := p.whisperTarget.Clone()
			activeTarget = &cp
		} else {
			switch p.mode {
			case storage.CaptureModeContinuous:
				wantTX = true
			case storage.CaptureModePTT:
				wantTX = p.pttActive
			default: // CaptureModeVAD
				if rmsDB >= p.vadThresholdDB {
					p.lastVoice = now
					wantTX = true
				} else if !p.lastVoice.IsZero() && now.Sub(p.lastVoice) < p.vadHangover {
					wantTX = true
				}
			}
		}
	}

	res := TXResult{
		Level: AudioLevel{
			RMSDB:      rmsDB,
			PeakDB:     peakDB,
			Active:     wantTX,
			Whispering: wantTX && wantWhisper,
		},
	}

	if !wantTX {
		if p.transmitting {
			res.Packets = append(res.Packets, p.buildEOSLocked())
			p.endBurstLocked()
		}
		return res, nil
	}

	// If switching cleanly between normal Voice and VoiceWhisper mid-burst, close the old stream first.
	if p.transmitting && p.txWasWhisper != wantWhisper {
		res.Packets = append(res.Packets, p.buildEOSLocked())
		p.endBurstLocked()
	}

	enc, err := p.ensureEncoderLocked()
	if err != nil {
		return res, err
	}

	encChans := enc.Channels()
	encInput := p.adaptChannelsLocked(pcm, inputChannels, encChans)

	maxData := vproto.MaxC2SVoiceDataSize
	if wantWhisper && activeTarget != nil {
		maxData = activeTarget.MaxDataSize()
	}
	if maxData <= 0 {
		return res, vproto.ErrPayloadTooLarge
	}
	if maxData > len(p.pktBuf) {
		maxData = len(p.pktBuf)
	}

	n, err := enc.EncodeFloat32(encInput, p.pktBuf[:maxData])
	if err != nil {
		return res, fmt.Errorf("voice/pipeline: opus encode: %w", err)
	}

	payloadCopy := make([]byte, n)
	copy(payloadCopy, p.pktBuf[:n])

	vid := p.seq.Next()
	pkt := TXPacket{
		VoiceID:       vid,
		Codec:         p.channelCodec,
		Data:          payloadCopy,
		EndOfStream:   false,
		Encrypted:     p.encrypted,
		IsWhisper:     wantWhisper,
		WhisperTarget: activeTarget,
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
	if !p.transmitting {
		return nil
	}
	pkt := p.buildEOSLocked()
	p.endBurstLocked()
	return &pkt
}

// Close releases encoder resources.
func (p *TXProcessor) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.enc != nil {
		err := p.enc.Close()
		p.enc = nil
		return err
	}
	return nil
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

func (p *TXProcessor) endBurstLocked() {
	p.transmitting = false
	p.txWasWhisper = false
	p.txLastTarget = nil
	if p.enc != nil {
		p.enc.Reset()
	}
}
