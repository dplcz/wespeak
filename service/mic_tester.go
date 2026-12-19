package service

import (
	"context"
	"math"
	"sync"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/audio"
	"ts3client/voice/codec"
	"ts3client/voice/pipeline"
)

type micTester struct {
	mu           sync.Mutex
	cancel       context.CancelFunc
	done         chan struct{}
	capStream    audio.CaptureStream
	playStream   audio.PlaybackStream
	tx           *pipeline.TXProcessor
	dsp          *pipeline.SpeechPreprocessor
	dec          codec.Decoder
	loopback     bool
	masterVolume float64
	inDev        audio.DeviceInfo
	outDev       audio.DeviceInfo
}

func (a *App) startMicTest(sessionID string, loopback bool) (MicTestStatusDTO, error) {
	return a.replaceMicTest(sessionID, loopback, nil)
}

func (a *App) replaceMicTest(sessionID string, loopback bool, expected *micTester) (MicTestStatusDTO, error) {
	sess, err := a.currentSession(sessionID)
	if err != nil {
		return MicTestStatusDTO{}, err
	}
	if sess != nil {
		vs := sess.cli.VoiceStatus()
		if vs.Running {
			return MicTestStatusDTO{
				Running:            false,
				Loopback:           false,
				UsingActiveSession: true,
				InputDevice:        toAudioDeviceDTO(vs.InputDevice),
				OutputDevice:       toAudioDeviceDTO(vs.OutputDevice),
			}, nil
		}
	}

	// A permission prompt may outlive a stop, a reconnect or another test.
	// Reserve this start without holding the lock across device calls.
	a.micTestMu.Lock()
	prev := a.micTest
	if expected != nil && prev != expected {
		a.micTestMu.Unlock()
		return MicTestStatusDTO{}, mapError(context.Canceled)
	}
	a.micTest = nil
	a.micTestID++
	id := a.micTestID
	a.micTestMu.Unlock()
	prev.close()

	a.sessMu.RLock()
	closed := a.closed
	a.sessMu.RUnlock()
	if closed {
		return MicTestStatusDTO{}, newError(ErrCodeNotConnected, "application is closed", nil)
	}

	cfg, err := a.store.Settings.Load()
	if err != nil {
		return MicTestStatusDTO{}, mapError(err)
	}
	mgr, err := a.ensureDeviceManager()
	if err != nil {
		return MicTestStatusDTO{}, err
	}

	capStream, err := mgr.OpenCapture(audio.StreamConfig{
		DeviceID:       cfg.Audio.InputDevice,
		SampleRate:     audio.DefaultSampleRate,
		Channels:       1,
		FrameSize:      audio.DefaultFrameSize,
		BufferDuration: audio.DefaultBufferDuration,
	})
	a.micTestMu.Lock()
	canceled := id != a.micTestID
	a.micTestMu.Unlock()
	if canceled {
		if capStream != nil {
			_ = capStream.Close()
		}
		return MicTestStatusDTO{}, mapError(context.Canceled)
	}
	if err != nil {
		return MicTestStatusDTO{}, mapError(err)
	}

	var (
		playStream audio.PlaybackStream
		dec        codec.Decoder
		outDev     audio.DeviceInfo
	)
	if loopback {
		playStream, err = mgr.OpenPlayback(audio.StreamConfig{
			DeviceID:       cfg.Audio.OutputDevice,
			SampleRate:     audio.DefaultSampleRate,
			Channels:       2,
			FrameSize:      audio.DefaultFrameSize,
			BufferDuration: audio.DefaultBufferDuration,
		})
		if err != nil {
			_ = capStream.Close()
			return MicTestStatusDTO{}, mapError(err)
		}
		outDev = playStream.Device()
		dec, err = codec.NewDecoder(protocol.CodecOpusVoice)
		if err != nil {
			_ = playStream.Close()
			_ = capStream.Close()
			return MicTestStatusDTO{}, mapError(err)
		}
	}

	nsLevel := cfg.Audio.NoiseSuppression
	if nsLevel == "" {
		nsLevel = storage.NoiseSuppressionMedium
	}
	if a.opts.DisableNoiseSuppression {
		nsLevel = storage.NoiseSuppressionOff
	}

	dspCfg := pipeline.DefaultSpeechDSPConfig()
	dspCfg.Enabled = cfg.Audio.SpeechDSPEnabled && !a.opts.DisableSpeechDSP
	dspCfg.DownwardLeveler = nsLevel != storage.NoiseSuppressionOff && !a.opts.DisableSpeechDSP
	dsp := pipeline.NewSpeechPreprocessor(dspCfg)

	mode := cfg.Audio.CaptureMode
	if mode == "" {
		mode = storage.CaptureModeVAD
	}
	vadMode := cfg.Audio.VADMode
	if vadMode == "" {
		vadMode = storage.VADModeAuto
	}
	hangover := time.Duration(cfg.Audio.VADHangoverMs) * time.Millisecond
	if hangover < 0 {
		hangover = pipeline.DefaultVADHangover
	}

	tx := pipeline.NewTXProcessor(pipeline.TXConfig{
		CaptureMode:       mode,
		VADMode:           vadMode,
		VADSensitivity:    cfg.Audio.VADSensitivity,
		VADSensitivitySet: true,
		VADThresholdDB:    cfg.Audio.VADThresholdDB,
		VADHangover:       hangover,
		NoiseSuppression:  nsLevel,
		InputGainDB:       cfg.Audio.InputGainDB,
		Codec:             protocol.CodecOpusVoice,
		Quality:           6,
		QualitySet:        true,
		Preprocessor:      dsp,
	})
	if mode == storage.CaptureModePTT {
		// In offline mic test, keep PTT gate open so the user can test microphone volume and denoising.
		tx.SetPTT(true)
	}

	masterVol := cfg.Audio.MasterVolume
	if masterVol <= 0 {
		masterVol = 1.0
	}

	ctx, cancel := context.WithCancel(context.Background())
	mt := &micTester{
		cancel:       cancel,
		capStream:    capStream,
		playStream:   playStream,
		tx:           tx,
		dsp:          dsp,
		dec:          dec,
		loopback:     loopback,
		masterVolume: masterVol,
		inDev:        capStream.Device(),
		outDev:       outDev,
	}

	a.micTestMu.Lock()
	if id != a.micTestID {
		a.micTestMu.Unlock()
		mt.close()
		return MicTestStatusDTO{}, mapError(context.Canceled)
	}
	mt.done = make(chan struct{})
	a.micTest = mt
	a.wg.Add(1)
	a.micTestMu.Unlock()

	go a.runMicTestLoop(ctx, mt)

	return MicTestStatusDTO{
		Running:      true,
		Loopback:     loopback,
		InputDevice:  toAudioDeviceDTO(mt.inDev),
		OutputDevice: toAudioDeviceDTO(mt.outDev),
	}, nil
}

func (a *App) runMicTestLoop(ctx context.Context, mt *micTester) {
	defer a.wg.Done()
	defer close(mt.done)

	chans := mt.capStream.Channels()
	if chans <= 0 {
		chans = 1
	}
	frameSize := mt.capStream.FrameSize()
	if frameSize <= 0 {
		frameSize = audio.DefaultFrameSize
	}
	pcmBuf := make([]float32, frameSize*chans)
	decMono := make([]float32, audio.DefaultFrameSize)
	var playBuf []float32
	var loopbackClipState [2]float32
	if mt.playStream != nil {
		pChans := mt.playStream.Channels()
		if pChans <= 0 {
			pChans = 2
		}
		pFrame := mt.playStream.FrameSize()
		if pFrame <= 0 {
			pFrame = audio.DefaultFrameSize
		}
		playBuf = make([]float32, pFrame*pChans)
	}

	var lastEmit time.Time
	for {
		if ctx.Err() != nil {
			return
		}
		if err := mt.capStream.ReadFrame(ctx, pcmBuf); err != nil {
			if ctx.Err() != nil {
				return
			}
			a.bus.publish(Event{
				Name: EventVoiceDevice,
				Payload: VoiceDeviceEvent{
					Kind:   AudioDeviceKindCapture,
					Device: toAudioDeviceDTO(mt.inDev),
					Error:  err.Error(),
				},
			})
			return
		}

		now := time.Now()
		res, err := mt.tx.ProcessFrame(pcmBuf, chans, now)
		if err != nil {
			continue
		}

		if lastEmit.IsZero() || now.Sub(lastEmit) >= a.audioLevelInterval {
			lastEmit = now
			vadMode, vadSens, _, _ := mt.tx.VADSettings()
			dynThr := res.Level.NoiseFloorDB
			if vadMode == storage.VADModeAuto {
				dynThr = pipeline.AutoVADDynamicThresholdDB(res.Level.NoiseFloorDB, vadSens)
			} else {
				_, _, thrDB, _ := mt.tx.VADSettings()
				dynThr = thrDB
			}
			a.bus.publish(Event{
				Name: EventAudioLevel,
				Payload: AudioLevelEvent{
					Level: AudioLevelDTO{
						RMSDB:              res.Level.RMSDB,
						PeakDB:             res.Level.PeakDB,
						NoiseFloorDB:       res.Level.NoiseFloorDB,
						DynamicThresholdDB: dynThr,
						SpeechProb:         res.Level.SpeechProb,
						Active:             res.Level.Active,
						Whispering:         false,
					},
				},
			})
		}

		if mt.loopback && mt.playStream != nil && mt.dec != nil && len(res.Packets) > 0 {
			mt.mu.Lock()
			vol := float32(mt.masterVolume)
			mt.mu.Unlock()
			pChans := mt.playStream.Channels()
			if pChans <= 0 {
				pChans = 2
			}
			for _, pkt := range res.Packets {
				if pkt.EndOfStream || len(pkt.Data) == 0 {
					continue
				}
				n, err := mt.dec.DecodeFloat32(pkt.Data, decMono)
				if err != nil || n <= 0 {
					continue
				}
				limit := min(n, len(playBuf)/pChans)
				for i := 0; i < limit; i++ {
					s := decMono[i] * vol
					if pChans == 2 {
						playBuf[i*2] = s
						playBuf[i*2+1] = s
					} else {
						playBuf[i] = s
					}
				}
				for i := limit * pChans; i < len(playBuf); i++ {
					playBuf[i] = 0
				}
				// Use Opus's stateful soft-clipper (linear below full scale, matching Mixer.MixFrame)
				// instead of nonlinear tanh compression that distorts normal-to-loud speech.
				if pChans == 1 || pChans == 2 {
					codec.SoftClipFloat32(playBuf, pChans, loopbackClipState[:pChans])
				}
				for i, v := range playBuf {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						playBuf[i] = 0
					} else if v > 1.0 {
						playBuf[i] = 1.0
					} else if v < -1.0 {
						playBuf[i] = -1.0
					}
				}
				_ = mt.playStream.WriteFrame(playBuf)
			}
		}
	}
}

func (a *App) stopMicTest() MicTestStatusDTO {
	a.micTestMu.Lock()
	a.micTestID++
	mt := a.micTest
	a.micTest = nil
	a.micTestMu.Unlock()
	mt.close()
	return MicTestStatusDTO{Running: false}
}

func (mt *micTester) close() {
	if mt == nil {
		return
	}

	mt.cancel()
	if mt.capStream != nil {
		_ = mt.capStream.Close()
	}
	if mt.done != nil {
		<-mt.done
	}
	if mt.playStream != nil {
		_ = mt.playStream.Close()
	}
	if mt.tx != nil {
		mt.tx.Close()
	}
	if mt.dec != nil {
		mt.dec.Close()
	}
}

func (a *App) syncMicTestSettings(cfg storage.AudioSettings) {
	a.micTestMu.Lock()
	mt := a.micTest
	a.micTestMu.Unlock()
	if mt == nil {
		return
	}

	mode := cfg.CaptureMode
	if mode == "" {
		mode = storage.CaptureModeVAD
	}
	mt.tx.SetCaptureMode(mode)
	mt.tx.SetPTT(mode == storage.CaptureModePTT)

	vadMode := cfg.VADMode
	if vadMode == "" {
		vadMode = storage.VADModeAuto
	}
	mt.tx.SetVADMode(vadMode, cfg.VADSensitivity)
	mt.tx.SetVAD(cfg.VADThresholdDB, time.Duration(cfg.VADHangoverMs)*time.Millisecond)

	ns := cfg.NoiseSuppression
	if ns == "" {
		ns = storage.NoiseSuppressionMedium
	}
	if a.opts.DisableNoiseSuppression {
		ns = storage.NoiseSuppressionOff
	}
	_ = mt.tx.SetNoiseSuppression(ns)
	mt.tx.SetInputGainDB(cfg.InputGainDB)
	if mt.dsp != nil {
		mt.dsp.SetEnabled(cfg.SpeechDSPEnabled && !a.opts.DisableSpeechDSP)
		mt.dsp.SetDownwardLeveler(ns != storage.NoiseSuppressionOff && !a.opts.DisableSpeechDSP)
	}
	mt.mu.Lock()
	if cfg.MasterVolume > 0 {
		mt.masterVolume = cfg.MasterVolume
	}
	mt.mu.Unlock()
}

func (a *App) restartMicTestIfRunning() {
	a.micTestMu.Lock()
	mt := a.micTest
	a.micTestMu.Unlock()
	if mt == nil {
		return
	}
	_, _ = a.replaceMicTest("", mt.loopback, mt)
}
