package client

import (
	"context"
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
	go func() {
		tr, err := c.activeTransport()
		if err != nil {
			return
		}
		if me, ok := c.book.OwnClient(); ok {
			if me.InputHardwareEnabled == inputHW && me.OutputHardwareEnabled == outputHW {
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tr.SendMessageAndWait(ctx, &protocol.ClientUpdate{
			InputHardwareEnabled:  protocol.Ptr(inputHW),
			OutputHardwareEnabled: protocol.Ptr(outputHW),
		}); err != nil {
			c.cfg.Logger.Printf("[voice] report hardware (in=%v out=%v) failed: %v", inputHW, outputHW, err)
		}
	}()
}

func (c *Client) handleVoicePacket(gen uint64, pkt transport.IncomingVoicePacket) {
	c.mu.Lock()
	stale := c.sessionGen != gen || c.closed
	v := c.voice
	c.mu.Unlock()
	if stale || v == nil {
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
