package voice

import (
	"context"
	"errors"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/audio"
	"ts3client/voice/codec"
	"ts3client/voice/pipeline"
	vproto "ts3client/voice/protocol"
)

// Sender is the minimal transport interface needed by Engine to transmit Voice and VoiceWhisper packets.
type Sender interface {
	SendVoice(payload []byte, encrypted bool) (uint16, error)
	SendVoiceWhisper(payload []byte, newProtocol bool, encrypted bool) (uint16, error)
}

// EngineConfig configures a voice.Engine coordinating audio hardware, Opus codec, jitter buffer/mixer,
// VAD/PTT/Whisper transmission, and talking-state tracking.
type EngineConfig struct {
	Settings                storage.AudioSettings
	DeviceManager           audio.DeviceManager // Nil uses audio.NewDeviceManager() lazily
	EnableCapture           *bool               // Nil defaults to true
	EnablePlayback          *bool               // Nil defaults to true
	DisableNoiseSuppression bool                // When true, disables pure-Go RNNoise neural noise suppression regardless of Settings
	DisableSpeechDSP        bool                // When true, disables built-in TX AGC and downward speech leveling
	UIDResolver             func(protocol.ClientId) string
	TalkTimeout             time.Duration // Default 300ms
	LevelInterval           time.Duration // Throttled AudioLevel event cadence (default 50ms = 20Hz)
	Logger                  *log.Logger

	OnTalkingChanged  func(clientID protocol.ClientId, talking, whispering bool)
	OnAudioLevel      func(level pipeline.AudioLevel)
	OnHardwareChanged func(inputHW, outputHW bool)
	OnDeviceEvent     func(kind audio.DeviceKind, device audio.DeviceInfo, err error)
}

// EngineStatus is a concurrency-safe snapshot of the voice engine's runtime state.
type EngineStatus struct {
	Running           bool                          `json:"running"`
	InputHardware     bool                          `json:"inputHardware"`
	OutputHardware    bool                          `json:"outputHardware"`
	InputDevice       audio.DeviceInfo              `json:"inputDevice"`
	OutputDevice      audio.DeviceInfo              `json:"outputDevice"`
	CaptureMode       storage.CaptureMode           `json:"captureMode"`
	VADMode           storage.VADMode               `json:"vadMode"`
	VADSensitivity    float64                       `json:"vadSensitivity"`
	VADThresholdDB    float64                       `json:"vadThresholdDb"`
	VADHangoverMs     int                           `json:"vadHangoverMs"`
	NoiseFloorDB      float64                       `json:"noiseFloorDb"`
	NoiseSuppression  storage.NoiseSuppressionLevel `json:"noiseSuppression"`
	InputGainDB       float64                       `json:"inputGainDb"`
	EchoCancellation  bool                          `json:"echoCancellation"`
	SpeechDSPEnabled  bool                          `json:"speechDspEnabled"`
	InputMuted        bool                          `json:"inputMuted"`
	OutputMuted       bool                          `json:"outputMuted"`
	MasterVolume      float64                       `json:"masterVolume"`
	ChannelCodec      protocol.Codec                `json:"channelCodec"`
	ChannelQuality    uint8                         `json:"channelQuality"`
	ChannelEncrypted  bool                          `json:"channelEncrypted"`
	Talking           bool                          `json:"talking"`
	Whispering        bool                          `json:"whispering"`
	WhisperActive     bool                          `json:"whisperActive"`
	WhisperTarget     *vproto.WhisperTarget         `json:"whisperTarget,omitempty"`
	LastLevel         pipeline.AudioLevel           `json:"lastLevel"`
	MixerStats        pipeline.MixerStats           `json:"mixerStats"`
	CaptureOverruns   uint64                        `json:"captureOverruns"`
	PlaybackUnderflow uint64                        `json:"playbackUnderflows"`
}

// Engine orchestrates real-time bidirectional voice capture, encoding, UDP packetization,
// decoding, jitter buffering, stereo mixing, playback, and talking-state notifications.
type Engine struct {
	cfg     EngineConfig
	logger  *log.Logger
	dsp     *pipeline.SpeechPreprocessor
	tx      *pipeline.TXProcessor
	mixer   *pipeline.Mixer
	tracker *vproto.TalkTracker
	echo    atomic.Pointer[pipeline.EchoCanceller]

	mu               sync.Mutex
	devMgr           audio.DeviceManager
	ownsDevMgr       bool
	enableCapture    bool
	enablePlayback   bool
	inputDeviceReq   string
	outputDeviceReq  string
	vadThresholdDB   float64
	vadHangover      time.Duration
	inputMuted       bool
	outputMuted      bool
	channelCodec     protocol.Codec
	channelQuality   uint8
	channelEncrypted bool

	sender          Sender
	ownClientID     protocol.ClientId
	localTalking    bool
	localWhisper    bool
	lastLocalSignal time.Time
	dispatchingTalk bool
	pendingTalk     []vproto.TalkChange
	lastLevel       pipeline.AudioLevel
	lastLevelEmit   time.Time

	running        bool
	stopCh         chan struct{}
	wg             sync.WaitGroup
	capRecovering  bool
	playRecovering bool
	capMu          sync.Mutex
	captureID      uint64
	capture        audio.CaptureStream
	captureCancel  context.CancelFunc
	captureDone    chan struct{}
	captureChans   int
	inputHW        bool
	playMu         sync.Mutex
	playbackID     uint64
	playback       audio.PlaybackStream
	outputHW       bool
	lastReportedIn *bool
	lastReportedOu *bool

	txWireBuf []byte // Protected by sendMu
	sendMu    sync.Mutex
}

// NewEngine constructs a stopped voice.Engine configured from cfg.
func NewEngine(cfg EngineConfig) *Engine {
	logger := cfg.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	settings := cfg.Settings
	if settings.CaptureMode == "" {
		settings = storage.DefaultSettings().Audio
	}
	if settings.VADMode == "" {
		settings.VADMode = storage.VADModeAuto
		if settings.VADSensitivity == 0 {
			settings.VADSensitivity = pipeline.DefaultVADSensitivity
		}
	}
	nsLevel := settings.NoiseSuppression
	if nsLevel == "" {
		nsLevel = storage.NoiseSuppressionMedium
	}
	if cfg.DisableNoiseSuppression {
		nsLevel = storage.NoiseSuppressionOff
	}
	if settings.MasterVolume == 0 && cfg.Settings.CaptureMode == "" {
		settings.MasterVolume = 1.0
	}
	if cfg.LevelInterval <= 0 {
		cfg.LevelInterval = 50 * time.Millisecond
	}
	if cfg.TalkTimeout <= 0 {
		cfg.TalkTimeout = vproto.DefaultTalkTimeout
	}

	enableCap := true
	if cfg.EnableCapture != nil {
		enableCap = *cfg.EnableCapture
	}
	enablePlay := true
	if cfg.EnablePlayback != nil {
		enablePlay = *cfg.EnablePlayback
	}

	dspCfg := pipeline.DefaultSpeechDSPConfig()
	dspCfg.Enabled = settings.SpeechDSPEnabled && !cfg.DisableSpeechDSP
	dspCfg.DownwardLeveler = nsLevel != storage.NoiseSuppressionOff && !cfg.DisableSpeechDSP
	dsp := pipeline.NewSpeechPreprocessor(dspCfg)

	hangover := time.Duration(settings.VADHangoverMs) * time.Millisecond
	tx := pipeline.NewTXProcessor(pipeline.TXConfig{
		CaptureMode:       settings.CaptureMode,
		VADMode:           settings.VADMode,
		VADSensitivity:    settings.VADSensitivity,
		VADSensitivitySet: true,
		VADThresholdDB:    settings.VADThresholdDB,
		VADHangover:       hangover,
		NoiseSuppression:  nsLevel,
		InputGainDB:       settings.InputGainDB,
		Codec:             protocol.CodecOpusVoice,
		Quality:           codec.DefaultQuality,
		QualitySet:        true,
		Preprocessor:      dsp,
	})
	mixer := pipeline.NewMixer(pipeline.MixerConfig{
		MasterVolume: settings.MasterVolume,
		UserVolumes:  settings.UserVolumes,
		UIDResolver:  cfg.UIDResolver,
		Logger:       logger,
	})
	if settings.MasterVolume == 0 && cfg.Settings.CaptureMode != "" {
		mixer.SetMasterVolume(0)
	}

	e := &Engine{
		cfg:             cfg,
		logger:          logger,
		dsp:             dsp,
		tx:              tx,
		mixer:           mixer,
		tracker:         vproto.NewTalkTracker(cfg.TalkTimeout),
		devMgr:          cfg.DeviceManager,
		enableCapture:   enableCap,
		enablePlayback:  enablePlay,
		inputDeviceReq:  settings.InputDevice,
		outputDeviceReq: settings.OutputDevice,
		vadThresholdDB:  settings.VADThresholdDB,
		vadHangover:     hangover,
		channelCodec:    protocol.CodecOpusVoice,
		channelQuality:  codec.DefaultQuality,
		txWireBuf:       make([]byte, 512),
	}
	e.SetEchoCancellation(settings.EchoCancellation)
	return e
}

// AttachSession binds the active transport sender and assigned own ClientID.
func (e *Engine) AttachSession(sender Sender, ownClientID protocol.ClientId) {
	e.mu.Lock()
	e.sender = sender
	e.ownClientID = ownClientID
	e.mu.Unlock()
}

// DetachSession unbinds the transport sender, flushes any active TX EOS if still possible,
// resets remote talkers and decoders, and clears local talking indicator.
func (e *Engine) DetachSession(flushEOS bool) {
	if flushEOS {
		_ = e.FlushTX()
	}

	e.mu.Lock()
	e.sender = nil
	ownID := e.ownClientID
	wasLocal := e.localTalking || e.localWhisper
	e.localTalking = false
	e.localWhisper = false
	e.mu.Unlock()

	if wasLocal && ownID != 0 {
		e.emitTalkingChanged(ownID, false, false)
	}
	e.resetRemoteStreams()
	e.resetEcho()
}

func (e *Engine) resetRemoteStreams() {
	e.mixer.Reset()
	e.resetRemoteTalkers()
}

func (e *Engine) resetRemoteTalkers() {
	for _, ch := range e.tracker.Reset() {
		e.emitTalkingChanged(ch.ClientID, false, false)
	}
}

// SetHardwareEnabled updates whether capture and playback hardware should be opened by Start.
func (e *Engine) SetHardwareEnabled(capture, playback bool) {
	e.mu.Lock()
	e.enableCapture = capture
	e.enablePlayback = playback
	e.mu.Unlock()
}

// Start opens configured audio devices (degrading gracefully if capture or playback is unavailable)
// and launches the capture TX and playback/timeout RX loops.
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return nil
	}
	if e.stopCh != nil { // The previous run is still draining its goroutines.
		e.mu.Unlock()
		return context.Canceled
	}
	if e.devMgr == nil && (e.enableCapture || e.enablePlayback) {
		mgr, err := audio.NewDeviceManager()
		if err != nil {
			e.logger.Printf("[voice] audio DeviceManager unavailable: %v", err)
		} else {
			e.devMgr = mgr
			e.ownsDevMgr = true
		}
	}
	e.running = true
	e.stopCh = make(chan struct{})
	stopCh := e.stopCh
	enableCap := e.enableCapture
	enablePlay := e.enablePlayback
	inReq := e.inputDeviceReq
	outReq := e.outputDeviceReq
	chCodec := e.channelCodec
	e.mu.Unlock()

	if enablePlay {
		if err := e.openPlaybackInternal(stopCh, outReq, true); err != nil && !errors.Is(err, context.Canceled) {
			e.logger.Printf("[voice] playback disabled (open failed): %v", err)
		}
	}
	if enableCap {
		capChans := captureChannelsForCodec(chCodec)
		if err := e.openCaptureInternal(stopCh, inReq, capChans, true); err != nil && !errors.Is(err, context.Canceled) {
			e.logger.Printf("[voice] capture disabled (open failed): %v", err)
		}
	}

	e.mu.Lock()
	if !e.running || e.stopCh != stopCh {
		e.mu.Unlock()
		return context.Canceled
	}
	e.wg.Add(1)
	e.mu.Unlock()
	go e.playbackAndTimeoutLoop(stopCh)
	e.reportHardwareIfChanged(true)
	return nil
}

// Stop flushes any active speech burst, closes capture and playback streams, and stops background loops.
func (e *Engine) Stop() error {
	_ = e.FlushTX()

	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		return nil
	}
	e.running = false
	close(e.stopCh)
	e.mu.Unlock()

	e.closeCaptureInternal(nil, "")
	e.wg.Wait()
	e.resetRemoteStreams()
	e.closePlaybackInternal(nil)
	e.mu.Lock()
	e.stopCh = nil
	e.mu.Unlock()
	e.reportHardwareIfChanged(false)
	return nil
}

// Close stops the engine and releases encoder, mixer, and owned DeviceManager resources.
func (e *Engine) Close() error {
	_ = e.Stop()
	e.DetachSession(false)
	_ = e.tx.Close()

	e.mu.Lock()
	mgr := e.devMgr
	owns := e.ownsDevMgr
	e.devMgr = nil
	e.ownsDevMgr = false
	e.mu.Unlock()
	if owns && mgr != nil {
		return mgr.Close()
	}
	return nil
}

// HardwareStatus reports whether capture (input) and playback (output) streams are currently open.
func (e *Engine) HardwareStatus() (inputHW, outputHW bool) {
	e.capMu.Lock()
	in := e.inputHW
	e.capMu.Unlock()
	e.playMu.Lock()
	out := e.outputHW
	e.playMu.Unlock()
	return in, out
}

// SetChannelAudio updates the active channel's codec, quality, and voice encryption flag.
// When moving to a different channel, pass resetStreams=true to flush EOS and reset remote decoders.
func (e *Engine) SetChannelAudio(c protocol.Codec, quality uint8, encrypted bool, resetStreams bool) {
	if resetStreams {
		_ = e.FlushTX()
		e.resetRemoteStreams()
		e.resetEcho()
	}

	e.mu.Lock()
	oldCodec := e.channelCodec
	e.channelCodec = c
	e.channelQuality = quality
	e.channelEncrypted = encrypted
	running := e.running
	stopCh := e.stopCh
	enableCap := e.enableCapture
	inReq := e.inputDeviceReq
	e.mu.Unlock()

	e.tx.SetChannelAudio(c, quality, encrypted)

	// Reopen capture if channel count changed (OpusVoice 1ch <-> OpusMusic 2ch).
	if running && enableCap && captureChannelsForCodec(oldCodec) != captureChannelsForCodec(c) {
		e.capMu.Lock()
		hadCap := e.capture != nil
		e.capMu.Unlock()
		if hadCap {
			if err := e.openCaptureInternal(stopCh, inReq, captureChannelsForCodec(c), true); err != nil {
				e.logger.Printf("[voice] failed to switch capture channels for %s: %v", c, err)
			}
			e.reportHardwareIfChanged(false)
		}
	}
}

// HandleIncomingVoice queues voice data. Only successfully decoded audio
// updates speaking indicators, including when playback hardware is disabled.
func (e *Engine) HandleIncomingVoice(payload []byte, whisper bool, receivedAt time.Time) {
	vp, err := vproto.DecodeS2CVoice(payload, whisper)
	if err != nil {
		return
	}
	if receivedAt.IsZero() {
		receivedAt = time.Now()
	}

	e.mixer.PushPacket(vp, receivedAt)
}

// OnClientLeft clears a remote client's talking state and reclaims its decoder immediately.
func (e *Engine) OnClientLeft(clientID protocol.ClientId) {
	e.mixer.RemoveClient(clientID)
	if ch, changed := e.tracker.Remove(clientID); changed {
		e.emitTalkingChanged(ch.ClientID, false, false)
	}
}

// SendSyntheticFrame injects one 20ms float32 PCM frame through TXProcessor -> Opus -> Transport.
// Useful for automated live verification or programmatic audio injection without a physical microphone.
func (e *Engine) SendSyntheticFrame(pcm []float32, channels int, now time.Time) error {
	if now.IsZero() {
		now = time.Now()
	}
	return e.processAndSendTXFrame(pcm, channels, now)
}

// FlushTX sends an explicit empty end-of-stream packet (§4.6) if currently transmitting.
func (e *Engine) FlushTX() error {
	pkt := e.tx.FlushEndOfStream()
	e.updateLocalTalking(false, false, false, time.Time{})
	if pkt == nil {
		return nil
	}
	return e.sendTXPacket(*pkt)
}

// --- Runtime controls & device management ---

func (e *Engine) ensureDeviceManager() (audio.DeviceManager, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.devMgr != nil {
		return e.devMgr, nil
	}
	mgr, err := audio.NewDeviceManager()
	if err != nil {
		return nil, err
	}
	e.devMgr = mgr
	e.ownsDevMgr = true
	return mgr, nil
}

func (e *Engine) ListCaptureDevices() ([]audio.DeviceInfo, error) {
	mgr, err := e.ensureDeviceManager()
	if err != nil {
		return nil, err
	}
	return mgr.ListCaptureDevices()
}

func (e *Engine) ListPlaybackDevices() ([]audio.DeviceInfo, error) {
	mgr, err := e.ensureDeviceManager()
	if err != nil {
		return nil, err
	}
	return mgr.ListPlaybackDevices()
}

// SetInputDevice selects and (when running) immediately hot-switches the capture device.
func (e *Engine) SetInputDevice(deviceID string) error {
	e.mu.Lock()
	e.inputDeviceReq = deviceID
	running := e.running
	stopCh := e.stopCh
	chCodec := e.channelCodec
	e.mu.Unlock()

	if !running {
		return nil
	}
	_ = e.FlushTX()
	err := e.openCaptureInternal(stopCh, deviceID, captureChannelsForCodec(chCodec), false)
	e.reportHardwareIfChanged(false)
	return err
}

// SetOutputDevice selects and (when running) immediately hot-switches the playback device.
func (e *Engine) SetOutputDevice(deviceID string) error {
	e.mu.Lock()
	e.outputDeviceReq = deviceID
	running := e.running
	stopCh := e.stopCh
	e.mu.Unlock()

	if !running {
		return nil
	}
	err := e.openPlaybackInternal(stopCh, deviceID, false)
	e.reportHardwareIfChanged(false)
	return err
}

func (e *Engine) SetCaptureMode(mode storage.CaptureMode) {
	e.tx.SetCaptureMode(mode)
	if mode != storage.CaptureModeContinuous {
		// If switching away from continuous while idle, next frame or explicit flush clears TX.
		if !e.txActiveNow() {
			_ = e.FlushTX()
		}
	}
}

func (e *Engine) SetVAD(thresholdDB float64, hangover time.Duration) {
	e.mu.Lock()
	e.vadThresholdDB = thresholdDB
	e.vadHangover = hangover
	e.mu.Unlock()
	e.tx.SetVAD(thresholdDB, hangover)
}

// SetVADMode switches between Automatic (neural + adaptive SNR) and Manual (fixed dBFS gate) VAD.
func (e *Engine) SetVADMode(mode storage.VADMode, sensitivity float64) {
	e.tx.SetVADMode(mode, sensitivity)
}

func (e *Engine) SetPTT(active bool) {
	e.tx.SetPTT(active)
	if !active {
		_ = e.FlushTX()
	}
}

func (e *Engine) SetInputMuted(muted bool) {
	e.mu.Lock()
	e.inputMuted = muted
	e.mu.Unlock()
	e.tx.SetInputMuted(muted)
	if muted {
		_ = e.FlushTX()
	}
}

func (e *Engine) SetOutputMuted(muted bool) {
	e.mu.Lock()
	e.outputMuted = muted
	e.mu.Unlock()
	e.mixer.SetOutputMuted(muted)
	e.tx.SetOutputMuted(muted)
	if muted {
		e.resetRemoteTalkers()
		_ = e.FlushTX()
	}
}

func (e *Engine) SetMasterVolume(vol float64) {
	e.mixer.SetMasterVolume(vol)
}

func (e *Engine) SetUserVolume(uid string, vol float64) {
	e.mixer.SetUserVolumeByUID(uid, vol)
}

func (e *Engine) DeleteUserVolume(uid string) {
	e.mixer.DeleteUserVolumeByUID(uid)
}

func (e *Engine) SetWhisperTarget(target *vproto.WhisperTarget) error {
	return e.tx.SetWhisperTarget(target)
}

func (e *Engine) SetWhisperActive(active bool) error {
	if err := e.tx.SetWhisperActive(active); err != nil {
		return err
	}
	if !active {
		_ = e.FlushTX()
	}
	return nil
}

func (e *Engine) ClearWhisper() {
	_ = e.tx.SetWhisperTarget(nil)
	_ = e.FlushTX()
}

func (e *Engine) SetPreprocessor(pp pipeline.Preprocessor) {
	e.tx.SetPreprocessor(pp)
}

// SetSpeechDSP enables or disables the built-in TX upward/downward AGC speech preprocessor.
func (e *Engine) SetSpeechDSP(enabled bool) {
	if e.dsp != nil {
		e.dsp.SetEnabled(enabled)
		e.tx.SetPreprocessor(e.dsp)
	}
}

// SpeechDSPEnabled reports whether the built-in TX upward/downward AGC preprocessor is currently active.
func (e *Engine) SpeechDSPEnabled() bool {
	return e.dsp != nil && e.dsp.Enabled()
}

// SetNoiseSuppression updates the pure-Go RNNoise neural noise suppressor preset live (off|low|medium|high).
func (e *Engine) SetNoiseSuppression(level storage.NoiseSuppressionLevel) error {
	if err := e.tx.SetNoiseSuppression(level); err != nil {
		return err
	}
	if e.dsp != nil {
		e.dsp.SetDownwardLeveler(level != storage.NoiseSuppressionOff && !e.cfg.DisableSpeechDSP)
	}
	return nil
}

// NoiseSuppression returns the active RNNoise neural noise suppression preset.
func (e *Engine) NoiseSuppression() storage.NoiseSuppressionLevel {
	return e.tx.NoiseSuppression()
}

// SetInputGainDB sets the TX microphone trim gain in dB [-24, +24].
func (e *Engine) SetInputGainDB(db float64) {
	e.tx.SetInputGainDB(db)
}

// InputGainDB returns the active TX microphone trim gain in dB.
func (e *Engine) InputGainDB() float64 {
	return e.tx.InputGainDB()
}

// ApplyAudioSettings applies a storage.AudioSettings snapshot live.
func (e *Engine) ApplyAudioSettings(cfg storage.AudioSettings) error {
	e.SetCaptureMode(cfg.CaptureMode)
	if cfg.VADMode != "" {
		e.SetVADMode(cfg.VADMode, cfg.VADSensitivity)
	}
	e.SetVAD(cfg.VADThresholdDB, time.Duration(cfg.VADHangoverMs)*time.Millisecond)
	nsLevel := cfg.NoiseSuppression
	if nsLevel == "" {
		nsLevel = storage.NoiseSuppressionMedium
	}
	if e.cfg.DisableNoiseSuppression {
		nsLevel = storage.NoiseSuppressionOff
	}
	_ = e.SetNoiseSuppression(nsLevel)
	e.SetEchoCancellation(cfg.EchoCancellation)
	e.SetInputGainDB(cfg.InputGainDB)
	e.SetSpeechDSP(cfg.SpeechDSPEnabled && !e.cfg.DisableSpeechDSP)
	e.SetMasterVolume(cfg.MasterVolume)
	e.mixer.SetUserVolumes(cfg.UserVolumes)

	e.mu.Lock()
	inChanged := cfg.InputDevice != e.inputDeviceReq
	outChanged := cfg.OutputDevice != e.outputDeviceReq
	e.mu.Unlock()

	var firstErr error
	if inChanged {
		if err := e.SetInputDevice(cfg.InputDevice); err != nil {
			firstErr = err
		}
	}
	if outChanged {
		if err := e.SetOutputDevice(cfg.OutputDevice); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Status returns a full snapshot of the voice engine's runtime status and stats.
func (e *Engine) Status() EngineStatus {
	e.mu.Lock()
	running := e.running
	vadDB := e.vadThresholdDB
	vadHang := e.vadHangover
	inMuted := e.inputMuted
	outMuted := e.outputMuted
	chCodec := e.channelCodec
	chQual := e.channelQuality
	chEnc := e.channelEncrypted
	lastLvl := e.lastLevel
	talking, whispering := e.localTalking, e.localWhisper
	e.mu.Unlock()

	e.capMu.Lock()
	inHW := e.inputHW
	var inDev audio.DeviceInfo
	var capOverruns uint64
	if e.capture != nil {
		inDev = e.capture.Device()
		capOverruns = e.capture.Overruns()
	}
	e.capMu.Unlock()

	e.playMu.Lock()
	outHW := e.outputHW
	var outDev audio.DeviceInfo
	var playUnderflows uint64
	if e.playback != nil {
		outDev = e.playback.Device()
		playUnderflows = e.playback.Underflows()
	}
	e.playMu.Unlock()

	mixStats := e.mixer.Stats()
	mixStats.ActiveTalkers = e.tracker.Count()
	wActive, wTarget := e.tx.WhisperState()
	vadMode, vadSens, txVadDB, txHang := e.tx.VADSettings()
	_ = vadDB
	_ = vadHang

	return EngineStatus{
		Running:           running,
		InputHardware:     inHW,
		OutputHardware:    outHW,
		InputDevice:       inDev,
		OutputDevice:      outDev,
		CaptureMode:       e.tx.CaptureMode(),
		VADMode:           vadMode,
		VADSensitivity:    vadSens,
		VADThresholdDB:    txVadDB,
		VADHangoverMs:     int(txHang / time.Millisecond),
		NoiseFloorDB:      e.tx.NoiseFloorDB(),
		NoiseSuppression:  e.NoiseSuppression(),
		EchoCancellation:  e.EchoCancellation(),
		InputGainDB:       e.InputGainDB(),
		SpeechDSPEnabled:  e.SpeechDSPEnabled(),
		InputMuted:        inMuted,
		OutputMuted:       outMuted,
		MasterVolume:      e.mixer.MasterVolume(),
		ChannelCodec:      chCodec,
		ChannelQuality:    chQual,
		ChannelEncrypted:  chEnc,
		Talking:           talking,
		Whispering:        whispering,
		WhisperActive:     wActive,
		WhisperTarget:     wTarget,
		LastLevel:         lastLvl,
		MixerStats:        mixStats,
		CaptureOverruns:   capOverruns,
		PlaybackUnderflow: playUnderflows,
	}
}

// --- Internal stream lifecycle & loops ---

func stopped(stopCh <-chan struct{}) bool {
	select {
	case <-stopCh:
		return true
	default:
		return false
	}
}

func (e *Engine) openCaptureInternal(stopCh <-chan struct{}, deviceID string, chans int, allowDefaultFallback bool) error {
	// Opening can block on microphone permission. A stop or newer open wins
	// without holding a lock across the native device call.
	id := e.closeCaptureInternal(stopCh, deviceID)
	if id == 0 {
		return context.Canceled
	}
	mgr, err := e.ensureDeviceManager()
	if err != nil {
		return err
	}

	openWith := func(requested string) (audio.CaptureStream, error) {
		e.capMu.Lock()
		canceled := id != e.captureID || stopped(stopCh)
		e.capMu.Unlock()
		if canceled {
			return nil, context.Canceled
		}
		return mgr.OpenCapture(audio.StreamConfig{
			DeviceID:       requested,
			SampleRate:     codec.SampleRate,
			Channels:       chans,
			FrameSize:      codec.FrameSamplesPerChannel,
			BufferDuration: audio.DefaultBufferDuration,
		})
	}

	stream, err := openWith(deviceID)
	// Microphone permission covers the whole app, including the default device.
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, audio.ErrMicrophonePermission) && allowDefaultFallback && deviceID != "" && deviceID != "default" {
		e.logger.Printf("[voice] requested capture device %q unavailable (%v); falling back to default", deviceID, err)
		stream, err = openWith("")
	}
	e.capMu.Lock()
	if id != e.captureID || stopped(stopCh) {
		e.capMu.Unlock()
		if stream != nil {
			_ = stream.Close()
		}
		return context.Canceled
	}
	if err != nil {
		e.capMu.Unlock()
		e.emitDeviceEvent(audio.DeviceKindCapture, audio.DeviceInfo{}, err)
		return err
	}
	capCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	e.capture = stream
	e.captureCancel = cancel
	e.captureDone = doneCh
	e.captureChans = chans
	e.inputHW = true
	e.capMu.Unlock()

	if e.dsp != nil {
		e.dsp.Reset()
	}
	e.tx.ResetNoiseEstimate()
	e.resetEcho()

	go e.captureLoop(capCtx, stream, doneCh)
	e.emitDeviceEvent(audio.DeviceKindCapture, stream.Device(), nil)
	return nil
}

func (e *Engine) closeCaptureInternal(stopCh <-chan struct{}, deviceID string) uint64 {
	// A device switch may have completed while Start was opening playback.
	e.mu.Lock()
	if stopCh != nil && e.inputDeviceReq != deviceID {
		e.mu.Unlock()
		return 0
	}
	e.capMu.Lock()
	e.mu.Unlock()
	if stopped(stopCh) {
		e.capMu.Unlock()
		return 0
	}
	e.captureID++
	id := e.captureID
	cancel := e.captureCancel
	stream := e.capture
	doneCh := e.captureDone
	e.captureCancel = nil
	e.capture = nil
	e.captureDone = nil
	e.inputHW = false
	e.capMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if stream != nil {
		_ = stream.Close()
	}
	if doneCh != nil {
		<-doneCh
	}
	return id
}

func (e *Engine) openPlaybackInternal(stopCh <-chan struct{}, deviceID string, allowDefaultFallback bool) error {
	id := e.closePlaybackInternal(stopCh)
	if id == 0 {
		return context.Canceled
	}
	mgr, err := e.ensureDeviceManager()
	if err != nil {
		return err
	}

	openWith := func(id string) (audio.PlaybackStream, error) {
		return mgr.OpenPlayback(audio.StreamConfig{
			DeviceID:       id,
			SampleRate:     codec.SampleRate,
			Channels:       2, // Playback fixed 48kHz Stereo (handles mono OpusVoice upmix + stereo OpusMusic)
			FrameSize:      codec.FrameSamplesPerChannel,
			BufferDuration: audio.DefaultBufferDuration,
		})
	}

	stream, err := openWith(deviceID)
	if err != nil && allowDefaultFallback && deviceID != "" && deviceID != "default" {
		e.logger.Printf("[voice] requested playback device %q unavailable (%v); falling back to default", deviceID, err)
		stream, err = openWith("")
	}
	if err != nil {
		e.emitDeviceEvent(audio.DeviceKindPlayback, audio.DeviceInfo{}, err)
		return err
	}

	e.playMu.Lock()
	if id != e.playbackID || stopped(stopCh) {
		e.playMu.Unlock()
		_ = stream.Close()
		return context.Canceled
	}
	e.playback = stream
	e.outputHW = true
	e.playMu.Unlock()

	e.emitDeviceEvent(audio.DeviceKindPlayback, stream.Device(), nil)
	return nil
}

func (e *Engine) closePlaybackInternal(stopCh <-chan struct{}) uint64 {
	e.playMu.Lock()
	if stopped(stopCh) {
		e.playMu.Unlock()
		return 0
	}
	e.playbackID++
	id := e.playbackID
	stream := e.playback
	e.playback = nil
	e.outputHW = false
	e.resetEcho()
	e.playMu.Unlock()
	if stream != nil {
		_ = stream.Close()
	}
	return id
}

func (e *Engine) captureLoop(ctx context.Context, stream audio.CaptureStream, doneCh chan struct{}) {
	defer close(doneCh)

	chans := stream.Channels()
	frameBuf := make([]float32, stream.FrameSize()*chans)

	for {
		err := stream.ReadFrame(ctx, frameBuf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, audio.ErrStreamClosed) {
				return
			}
			// Capture device was invalidated/unplugged: flush EOS, mark HW=false, and attempt async recovery.
			_ = e.FlushTX()
			e.emitDeviceEvent(audio.DeviceKindCapture, stream.Device(), err)

			e.capMu.Lock()
			if e.capture == stream {
				e.capture = nil
				e.captureCancel = nil
				e.captureDone = nil
				e.inputHW = false
			}
			e.capMu.Unlock()
			_ = stream.Close()
			e.reportHardwareIfChanged(false)

			e.scheduleRecovery(audio.DeviceKindCapture)
			return
		}

		// Use the unmodified capture signal, before noise suppression, gain,
		// and the voice gate. Synthetic TX frames are not microphone input.
		if aec := e.echo.Load(); aec != nil {
			aec.ProcessCapture(frameBuf, chans)
		}
		if err := e.processAndSendTXFrame(frameBuf, chans, time.Now()); err != nil {
			e.logger.Printf("[voice] TX frame error: %v", err)
		}
	}
}

func (e *Engine) playbackAndTimeoutLoop(stopCh <-chan struct{}) {
	defer e.wg.Done()

	ticker := time.NewTicker(codec.FrameDuration)
	defer ticker.Stop()

	stereoBuf := make([]float32, pipeline.StereoFrameSamples)

	for {
		select {
		case <-stopCh:
			return
		case now := <-ticker.C:
			// Update indicators in playout order, even with no audio device.
			_, changes := e.mixer.MixFrameWithActivity(stereoBuf, now, e.tracker)
			for _, ch := range changes {
				e.emitTalkingChanged(ch.ClientID, ch.Talking, ch.Whispering)
			}
			for _, ch := range e.tracker.Expire(now) {
				e.emitTalkingChanged(ch.ClientID, false, false)
			}

			// Write to playback stream if open.
			e.playMu.Lock()
			pb := e.playback
			aec := e.echo.Load()
			e.playMu.Unlock()
			if pb == nil {
				continue
			}
			if err := pb.WriteFrame(stereoBuf); err != nil {
				if errors.Is(err, audio.ErrStreamClosed) {
					continue
				}
				e.emitDeviceEvent(audio.DeviceKindPlayback, pb.Device(), err)
				e.closePlaybackInternal(stopCh)
				e.reportHardwareIfChanged(false)
				e.scheduleRecovery(audio.DeviceKindPlayback)
			} else if aec != nil {
				// Reference only accepted, post-volume playback, including
				// silence. A failed or missing device cannot produce echo.
				aec.PushPlayback(stereoBuf, 2)
			}
		}
	}
}

func (e *Engine) scheduleRecovery(kind audio.DeviceKind) {
	e.mu.Lock()
	if !e.running || e.stopCh == nil {
		e.mu.Unlock()
		return
	}
	if kind == audio.DeviceKindCapture {
		if e.capRecovering {
			e.mu.Unlock()
			return
		}
		e.capRecovering = true
	} else {
		if e.playRecovering {
			e.mu.Unlock()
			return
		}
		e.playRecovering = true
	}
	stopCh := e.stopCh
	e.wg.Add(1)
	e.mu.Unlock()

	go e.recoverDevice(kind, stopCh)
}

func (e *Engine) recoverDevice(kind audio.DeviceKind, stopCh <-chan struct{}) {
	defer e.wg.Done()
	defer func() {
		e.mu.Lock()
		if kind == audio.DeviceKindCapture {
			e.capRecovering = false
		} else {
			e.playRecovering = false
		}
		e.mu.Unlock()
	}()

	backoff := 400 * time.Millisecond
	for attempt := 1; attempt <= 3; attempt++ {
		e.mu.Lock()
		running := e.running
		inReq := e.inputDeviceReq
		outReq := e.outputDeviceReq
		chCodec := e.channelCodec
		e.mu.Unlock()
		if !running {
			return
		}

		timer := time.NewTimer(backoff)
		select {
		case <-stopCh:
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2

		e.mu.Lock()
		stillRunning := e.running
		inReq = e.inputDeviceReq
		outReq = e.outputDeviceReq
		chCodec = e.channelCodec
		e.mu.Unlock()
		if !stillRunning {
			return
		}

		var err error
		if kind == audio.DeviceKindCapture {
			err = e.openCaptureInternal(stopCh, inReq, captureChannelsForCodec(chCodec), true)
		} else {
			err = e.openPlaybackInternal(stopCh, outReq, true)
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		if err == nil {
			e.reportHardwareIfChanged(false)
			return
		}
		e.logger.Printf("[voice] %s device recovery attempt %d failed: %v", kind, attempt, err)
	}
}

func (e *Engine) processAndSendTXFrame(pcm []float32, chans int, now time.Time) error {
	res, err := e.tx.ProcessFrame(pcm, chans, now)

	// Throttled AudioLevel reporting
	var emitLevel bool
	e.mu.Lock()
	e.lastLevel = res.Level
	if e.cfg.OnAudioLevel != nil && (e.lastLevelEmit.IsZero() || now.Sub(e.lastLevelEmit) >= e.cfg.LevelInterval) {
		e.lastLevelEmit = now
		emitLevel = true
	}
	e.mu.Unlock()
	if emitLevel {
		e.cfg.OnAudioLevel(res.Level)
	}

	if err != nil {
		e.updateLocalTalking(false, false, false, now)
		return err
	}

	for _, pkt := range res.Packets {
		if sendErr := e.sendTXPacket(pkt); sendErr != nil {
			e.updateLocalTalking(false, false, false, now)
			return sendErr
		}
	}

	talking, whispering := e.tx.IsTransmitting()
	e.updateLocalTalking(talking, whispering, pipeline.HasVoiceSignal(res.Level.RMSDB), now)
	return nil
}

func (e *Engine) sendTXPacket(pkt pipeline.TXPacket) error {
	e.mu.Lock()
	sender := e.sender
	e.mu.Unlock()
	if sender == nil {
		return nil
	}

	e.sendMu.Lock()
	defer e.sendMu.Unlock()

	if pkt.IsWhisper && pkt.WhisperTarget != nil {
		wp := vproto.C2SWhisperPacket{
			VoiceID: pkt.VoiceID,
			Codec:   pkt.Codec,
			Target:  *pkt.WhisperTarget,
			Data:    pkt.Data,
		}
		n, np, err := wp.EncodeInto(e.txWireBuf)
		if err != nil {
			return err
		}
		_, err = sender.SendVoiceWhisper(e.txWireBuf[:n], np, pkt.Encrypted)
		return err
	}

	vp := vproto.C2SVoicePacket{
		VoiceID: pkt.VoiceID,
		Codec:   pkt.Codec,
		Data:    pkt.Data,
	}
	n, err := vp.EncodeInto(e.txWireBuf)
	if err != nil {
		return err
	}
	_, err = sender.SendVoice(e.txWireBuf[:n], pkt.Encrypted)
	return err
}

func (e *Engine) updateLocalTalking(transmitting, whispering, signal bool, now time.Time) {
	e.mu.Lock()
	ownID := e.ownClientID
	// Continuous mode and held keys may keep sending during a pause. Match
	// the remote indicator's hangover without changing what goes on the wire.
	talking := transmitting && !e.inputMuted && !e.outputMuted
	if talking && signal {
		e.lastLocalSignal = now
	} else {
		talking = talking && e.localTalking && e.localWhisper == whispering && now.Sub(e.lastLocalSignal) < e.cfg.TalkTimeout
	}
	whispering = talking && whispering
	changed := e.localTalking != talking || e.localWhisper != whispering
	e.localTalking = talking
	e.localWhisper = whispering
	e.mu.Unlock()

	if changed && ownID != 0 {
		e.emitTalkingChanged(ownID, talking, whispering)
	}
}

func (e *Engine) txActiveNow() bool {
	t, _ := e.tx.IsTransmitting()
	return t
}

func (e *Engine) reportHardwareIfChanged(force bool) {
	inHW, outHW := e.HardwareStatus()
	e.mu.Lock()
	changed := force || e.lastReportedIn == nil || e.lastReportedOu == nil || *e.lastReportedIn != inHW || *e.lastReportedOu != outHW
	if changed {
		inCopy, outCopy := inHW, outHW
		e.lastReportedIn = &inCopy
		e.lastReportedOu = &outCopy
	}
	cb := e.cfg.OnHardwareChanged
	e.mu.Unlock()

	if changed && cb != nil {
		cb(inHW, outHW)
	}
}

func (e *Engine) emitTalkingChanged(clientID protocol.ClientId, talking, whispering bool) {
	if e.cfg.OnTalkingChanged == nil {
		return
	}
	// Muting, leaving, or switching channels can invalidate a batch from the
	// mixer, even inside an earlier callback. Serialize notifications without
	// holding a lock across callbacks, and drop obsolete transitions.
	change := vproto.TalkChange{ClientID: clientID, Talking: talking, Whispering: whispering}
	e.mu.Lock()
	if e.dispatchingTalk {
		e.pendingTalk = append(e.pendingTalk, change)
		e.mu.Unlock()
		return
	}
	e.dispatchingTalk = true
	for {
		on, whisper := e.localTalking, e.localWhisper
		if change.ClientID != e.ownClientID {
			on, whisper = e.tracker.State(change.ClientID)
		}
		if on == change.Talking && whisper == change.Whispering {
			e.mu.Unlock()
			e.cfg.OnTalkingChanged(change.ClientID, on, whisper)
			e.mu.Lock()
		}
		if len(e.pendingTalk) == 0 {
			e.dispatchingTalk = false
			e.mu.Unlock()
			return
		}
		change, e.pendingTalk = e.pendingTalk[0], e.pendingTalk[1:]
	}
}

func (e *Engine) emitDeviceEvent(kind audio.DeviceKind, dev audio.DeviceInfo, err error) {
	if e.cfg.OnDeviceEvent != nil {
		e.cfg.OnDeviceEvent(kind, dev, err)
	}
}

func captureChannelsForCodec(c protocol.Codec) int {
	if c == protocol.CodecOpusMusic {
		return 2
	}
	return 1
}

// Bool returns a pointer to v for optional EngineConfig bool flags.
func Bool(v bool) *bool { return &v }
