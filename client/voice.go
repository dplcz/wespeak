package client

import (
	"context"
	"errors"
	"time"

	"ts3client/internal/packet"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/transport"
	"ts3client/voice"
	"ts3client/voice/audio"
	"ts3client/voice/codec"
	"ts3client/voice/pipeline"
	vproto "ts3client/voice/protocol"
)

func (c *Client) newVoiceEngine() *voice.Engine {
	settings := storage.DefaultSettings().Audio
	if c.cfg.Voice.AudioSettings != nil {
		settings = *c.cfg.Voice.AudioSettings
	}
	enableCap := c.cfg.Voice.Enabled && !c.cfg.Voice.DisableCapture
	enablePlay := c.cfg.Voice.Enabled && !c.cfg.Voice.DisablePlayback

	return voice.NewEngine(voice.EngineConfig{
		Settings:                settings,
		DeviceManager:           c.cfg.Voice.DeviceManager,
		EnableCapture:           voice.Bool(enableCap),
		EnablePlayback:          voice.Bool(enablePlay),
		DisableNoiseSuppression: c.cfg.Voice.DisableNoiseSuppression,
		DisableSpeechDSP:        c.cfg.Voice.DisableSpeechDSP,
		UIDResolver: func(clid protocol.ClientId) string {
			if cl, ok := c.book.Client(clid); ok && cl.Uid != nil {
				return string(*cl.Uid)
			}
			return ""
		},
		TalkTimeout:   c.cfg.Voice.TalkTimeout,
		LevelInterval: c.cfg.Voice.LevelInterval,
		Logger:        c.cfg.Logger,
		OnTalkingChanged: func(clientID protocol.ClientId, talking, whispering bool) {
			if c.book.SetClientTalking(clientID, talking, whispering) {
				c.bus.publish(ClientTalkingChangedEvent{
					BaseEvent:  nowBase(),
					ClientID:   clientID,
					Talking:    talking,
					Whispering: whispering,
				})
			}
		},
		OnAudioLevel: func(level pipeline.AudioLevel) {
			c.bus.publish(AudioLevelEvent{
				BaseEvent: nowBase(),
				Level:     level,
			})
		},
		OnHardwareChanged: func(inputHW, outputHW bool) {
			if !c.cfg.Voice.Enabled {
				return
			}
			c.reportVoiceHardwareAsync(inputHW, outputHW)
		},
		OnDeviceEvent: func(kind audio.DeviceKind, dev audio.DeviceInfo, err error) {
			c.bus.publish(VoiceDeviceEvent{
				BaseEvent: nowBase(),
				Kind:      kind,
				Device:    dev,
				Err:       err,
			})
		},
	})
}

func (c *Client) reportVoiceHardwareAsync(inputHW, outputHW bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.hwReportMu.Lock()
	c.hwReportIn = inputHW
	c.hwReportOut = outputHW
	c.hwReportPending = true
	if c.hwReportRunning {
		c.hwReportMu.Unlock()
		c.mu.Unlock()
		return
	}
	c.hwReportRunning = true
	c.hwReportMu.Unlock()
	c.wg.Add(1)
	c.mu.Unlock()

	go c.runHardwareReportWorker()
}

func (c *Client) runHardwareReportWorker() {
	defer c.wg.Done()
	for {
		c.hwReportMu.Lock()
		if !c.hwReportPending {
			c.hwReportRunning = false
			c.hwReportMu.Unlock()
			return
		}
		inHW := c.hwReportIn
		outHW := c.hwReportOut
		c.hwReportPending = false
		c.hwReportMu.Unlock()

		select {
		case <-c.stopCh:
			c.hwReportMu.Lock()
			c.hwReportRunning = false
			c.hwReportPending = false
			c.hwReportMu.Unlock()
			return
		default:
		}

		tr, err := c.activeTransport()
		if err != nil {
			continue
		}
		sendInHW, sendOutHW := inHW, outHW
		if c.isVLANEnabled() {
			// Hold server hardware flags at 1 while VLAN is active so VoiceWhisper fallback stays alive.
			c.setVLANServerHWDeferred(!inHW, !outHW)
			sendInHW, sendOutHW = true, true
		}
		if me, ok := c.book.OwnClient(); ok {
			if me.InputHardwareEnabled == sendInHW && me.OutputHardwareEnabled == sendOutHW {
				continue
			}
		}

		if err := c.sendClientUpdateWithFloodRetry(context.Background(), tr, &protocol.ClientUpdate{
			InputHardwareEnabled:  protocol.Ptr(sendInHW),
			OutputHardwareEnabled: protocol.Ptr(sendOutHW),
		}); err != nil {
			c.cfg.Logger.Printf("[voice] report hardware (in=%v out=%v) failed: %v", sendInHW, sendOutHW, err)
		}
	}
}

// sendClientUpdateWithFloodRetry retries internal state synchronization updates (such as hardware
// or post-reconnect mute alignment) up to 2 times when the server replies with 524 ErrClientIsFlooding.
func (c *Client) sendClientUpdateWithFloodRetry(parent context.Context, tr *transport.Client, msg *protocol.ClientUpdate) error {
	for attempt := 0; attempt < 3; attempt++ {
		reqCtx, cancel := context.WithTimeout(parent, 5*time.Second)
		err := tr.SendMessageAndWait(reqCtx, msg)
		cancel()
		if err == nil {
			return nil
		}
		var tsErr *protocol.TS3Error
		if !errors.As(err, &tsErr) || tsErr.Code != protocol.ErrClientIsFlooding || attempt == 2 {
			return err
		}
		delay := 500 * time.Millisecond
		if hint, ok := tsErr.FloodRetryAfter(); ok {
			delay = hint
		}
		if delay < 100*time.Millisecond {
			delay = 100 * time.Millisecond
		}
		if delay > 2*time.Second {
			delay = 2 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-c.stopCh:
			timer.Stop()
			return ErrClientClosed
		case <-parent.Done():
			timer.Stop()
			return parent.Err()
		}
	}
	return nil
}

// syncPostReconnectVoiceState reconciles local mute/deafen and hardware flags with the newly
// established server session after an automatic reconnect.
func (c *Client) syncPostReconnectVoiceState(ctx context.Context) {
	tr, err := c.activeTransport()
	if err != nil || c.voice == nil {
		return
	}
	vs := c.voice.Status()
	update := &protocol.ClientUpdate{}
	needSend := false

	if vs.InputMuted && !c.isVLANEnabled() {
		update.InputMuted = protocol.Ptr(true)
		needSend = true
	}
	if vs.OutputMuted && !c.isVLANEnabled() {
		update.OutputMuted = protocol.Ptr(true)
		needSend = true
	}
	if c.cfg.Voice.Enabled {
		wantInHW, wantOutHW := vs.InputHardware, vs.OutputHardware
		if c.isVLANEnabled() {
			c.setVLANServerHWDeferred(!vs.InputHardware, !vs.OutputHardware)
			wantInHW, wantOutHW = true, true
		}
		if me, ok := c.book.OwnClient(); ok {
			if me.InputHardwareEnabled != wantInHW {
				update.InputHardwareEnabled = protocol.Ptr(wantInHW)
				needSend = true
			}
			if me.OutputHardwareEnabled != wantOutHW {
				update.OutputHardwareEnabled = protocol.Ptr(wantOutHW)
				needSend = true
			}
		}
	}
	if !needSend {
		return
	}
	if err := c.sendClientUpdateWithFloodRetry(ctx, tr, update); err != nil {
		c.cfg.Logger.Printf("[voice] post-reconnect state sync failed: %v", err)
	}
}

func (c *Client) handleVoicePacket(gen uint64, pkt transport.IncomingVoicePacket) {
	c.mu.Lock()
	stale := c.sessionGen != gen || c.closed
	v := c.voice
	rawFn := c.rawWhisperHandler
	c.mu.Unlock()
	if stale {
		return
	}
	if pkt.Type == packet.TypeVoiceWhisper {
		if c.tryConsumeVLANWhisper(pkt.Payload, pkt.ReceivedAt) {
			return
		}
		if c.tryConsumeScreenWhisper(pkt.Payload, pkt.ReceivedAt) {
			return
		}
		if rawFn != nil && rawFn(pkt) {
			return
		}
	}
	if v == nil {
		return
	}
	v.HandleIncomingVoice(pkt.Payload, pkt.Type == packet.TypeVoiceWhisper, pkt.ReceivedAt)
}

func (c *Client) syncVoiceChannelState(resetStreams bool) {
	if c.voice == nil {
		return
	}
	me, ok := c.book.OwnClient()
	if !ok {
		return
	}
	ch, ok := c.book.Channel(me.Channel)
	if !ok {
		return
	}
	quality := codec.DefaultQuality
	if ch.CodecQuality != nil {
		quality = *ch.CodecQuality
	}
	encrypted, _ := c.book.IsChannelVoiceEncrypted(ch.Id)
	c.voice.SetChannelAudio(ch.Codec, quality, encrypted, resetStreams)
}

// --- Public Voice SDK API ---

// Voice returns the underlying voice.Engine for advanced audio/DSP control.
func (c *Client) Voice() *voice.Engine { return c.voice }

// VoiceStatus returns a snapshot of current audio hardware, codec, VAD/PTT, whisper, and mixer stats.
func (c *Client) VoiceStatus() voice.EngineStatus {
	if c.voice == nil {
		return voice.EngineStatus{}
	}
	return c.voice.Status()
}

// TransportStats returns a snapshot of UDP speech, control, and keepalive counters.
func (c *Client) TransportStats() transport.ConnectionStats {
	c.mu.Lock()
	tr := c.tr
	c.mu.Unlock()
	if tr == nil {
		return transport.ConnectionStats{}
	}
	return tr.Stats()
}

// ListCaptureDevices returns all active OS audio input devices.
func (c *Client) ListCaptureDevices() ([]audio.DeviceInfo, error) {
	return c.voice.ListCaptureDevices()
}

// ListPlaybackDevices returns all active OS audio output devices.
func (c *Client) ListPlaybackDevices() ([]audio.DeviceInfo, error) {
	return c.voice.ListPlaybackDevices()
}

// StartVoice starts audio capture/playback and synchronizes hardware availability with the server.
func (c *Client) StartVoice(ctx context.Context) error {
	c.voice.SetHardwareEnabled(!c.cfg.Voice.DisableCapture, !c.cfg.Voice.DisablePlayback)
	_ = c.voice.Stop()
	if err := c.voice.Start(); err != nil {
		return err
	}
	inHW, outHW := c.voice.HardwareStatus()
	if c.State() == StateConnected {
		_ = c.SetAudioHardware(ctx, inHW, outHW)
	}
	return nil
}

// StopVoice flushes any active speech burst, stops local audio hardware, and reports hardware=false.
func (c *Client) StopVoice(ctx context.Context) error {
	if err := c.voice.Stop(); err != nil {
		return err
	}
	if c.State() == StateConnected {
		_ = c.SetAudioHardware(ctx, false, false)
	}
	return nil
}

// SetInputDevice hot-switches the active capture device.
func (c *Client) SetInputDevice(deviceID string) error {
	return c.voice.SetInputDevice(deviceID)
}

// SetOutputDevice hot-switches the active playback device.
func (c *Client) SetOutputDevice(deviceID string) error {
	return c.voice.SetOutputDevice(deviceID)
}

// SetCaptureMode switches between VAD, PTT, and Continuous microphone modes.
func (c *Client) SetCaptureMode(mode storage.CaptureMode) {
	c.voice.SetCaptureMode(mode)
}

// SetVAD configures manual VAD threshold in dBFS and hangover duration.
func (c *Client) SetVAD(thresholdDB float64, hangover time.Duration) {
	c.voice.SetVAD(thresholdDB, hangover)
}

// SetVADMode switches between Automatic (neural + adaptive SNR) and Manual (fixed dBFS gate) VAD.
func (c *Client) SetVADMode(mode storage.VADMode, sensitivity float64) {
	c.voice.SetVADMode(mode, sensitivity)
}

// SetSpeechDSP enables or disables the built-in TX upward/downward AGC speech preprocessor.
func (c *Client) SetSpeechDSP(enabled bool) {
	c.voice.SetSpeechDSP(enabled)
}

// SetNoiseSuppression updates the pure-Go RNNoise neural noise suppressor preset (off|low|medium|high).
func (c *Client) SetNoiseSuppression(level storage.NoiseSuppressionLevel) error {
	return c.voice.SetNoiseSuppression(level)
}

// SetInputGainDB sets the TX microphone trim gain in dB [-24, +24].
func (c *Client) SetInputGainDB(db float64) {
	c.voice.SetInputGainDB(db)
}

// SetPTT toggles Push-To-Talk state (turning off flushes an explicit TS3 end-of-stream packet).
func (c *Client) SetPTT(active bool) {
	c.voice.SetPTT(active)
}

// SetMasterVolume sets the playback master volume multiplier [0.0, 4.0].
func (c *Client) SetMasterVolume(vol float64) {
	c.voice.SetMasterVolume(vol)
}

// SetUserVolume sets an individual volume multiplier [0.0, 4.0] for a client UID.
func (c *Client) SetUserVolume(uid string, vol float64) {
	c.voice.SetUserVolume(uid, vol)
}

// DeleteUserVolume resets a client UID's volume override back to 1.0.
func (c *Client) DeleteUserVolume(uid string) {
	c.voice.DeleteUserVolume(uid)
}

// SetWhisperTarget configures direct (NP=0) or group (NP=1) whisper recipients.
func (c *Client) SetWhisperTarget(target *vproto.WhisperTarget) error {
	return c.voice.SetWhisperTarget(target)
}

// SetWhisperActive enables or disables active whisper transmission.
func (c *Client) SetWhisperActive(active bool) error {
	return c.voice.SetWhisperActive(active)
}

// ClearWhisper clears whisper targets and flushes any active whisper stream.
func (c *Client) ClearWhisper() {
	c.voice.ClearWhisper()
}

// ApplyAudioSettings applies a persisted storage.AudioSettings snapshot live.
func (c *Client) ApplyAudioSettings(settings storage.AudioSettings) error {
	return c.voice.ApplyAudioSettings(settings)
}

// SendSyntheticVoiceFrame injects one 20ms float32 PCM frame through TX -> Opus -> Transport.
func (c *Client) SendSyntheticVoiceFrame(pcm []float32, channels int) error {
	return c.voice.SendSyntheticFrame(pcm, channels, time.Now())
}

// FlushVoiceTX sends an explicit empty TS3 end-of-stream voice packet (§4.6) if currently transmitting.
func (c *Client) FlushVoiceTX() error {
	return c.voice.FlushTX()
}

// SetRawWhisperHandler installs an optional pre-dispatch hook invoked synchronously on incoming
// VoiceWhisper packets before voice.Engine processes them. When fn returns true, the packet is
// treated as consumed and will not enter the Opus mixer or talking/whispering indicators.
// pkt.Payload is valid only for the duration of the callback; copy it if retained asynchronously.
func (c *Client) SetRawWhisperHandler(fn func(pkt transport.IncomingVoicePacket) bool) {
	c.mu.Lock()
	c.rawWhisperHandler = fn
	c.mu.Unlock()
}

// SendRawWhisper transmits a raw C2S VoiceWhisper payload without touching voice.Engine or Opus.
func (c *Client) SendRawWhisper(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
	tr, err := c.activeTransport()
	if err != nil {
		return 0, err
	}
	return tr.SendVoiceWhisper(payload, newProtocol, encrypted)
}
