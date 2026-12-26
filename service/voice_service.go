package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice"
	"ts3client/voice/pipeline"
	vproto "ts3client/voice/protocol"
)

// VoiceService exposes real-time voice engine control, mute/deafen, VAD/PTT/Continuous mode,
// RNNoise denoising, TX gain, Speech DSP/AGC, master & per-user volume, and Whisper targeting.
type VoiceService struct {
	app *App
}

func shouldPersist(flag *bool) bool {
	if flag == nil {
		return true
	}
	return *flag
}

// GetStatus returns the live voice status when connected, or persisted audio defaults when offline.
func (s *VoiceService) GetStatus(_ context.Context, req GetVoiceStatusReq) (VoiceStatusDTO, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if sess != nil {
		return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
	}
	cfg, err := s.app.store.Settings.Load()
	if err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	nf := -65.0
	return VoiceStatusDTO{
		Running:            false,
		CaptureMode:        string(cfg.Audio.CaptureMode),
		VADMode:            string(cfg.Audio.VADMode),
		VADSensitivity:     cfg.Audio.VADSensitivity,
		VADThresholdDB:     cfg.Audio.VADThresholdDB,
		VADHangoverMs:      cfg.Audio.VADHangoverMs,
		NoiseFloorDB:       nf,
		DynamicThresholdDB: pipeline.AutoVADDynamicThresholdDB(nf, cfg.Audio.VADSensitivity),
		NoiseSuppression:   string(cfg.Audio.NoiseSuppression),
		InputGainDB:        cfg.Audio.InputGainDB,
		SpeechDSPEnabled:   cfg.Audio.SpeechDSPEnabled,
		MasterVolume:       cfg.Audio.MasterVolume,

		EchoCancellation:          cfg.Audio.EchoCancellation && voice.EchoCancellationSupported(),
		EchoCancellationSupported: voice.EchoCancellationSupported(),
	}, nil
}

// Start activates audio hardware capture/playback and reports hardware availability to the server.
func (s *VoiceService) Start(ctx context.Context, req StartVoiceReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if err := sess.cli.StartVoice(ctx); err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// Stop flushes active speech EOS, stops audio hardware, and reports hardware disabled.
func (s *VoiceService) Stop(ctx context.Context, req StopVoiceReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if err := sess.cli.StopVoice(ctx); err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// SetInputMuted toggles (when Muted == nil) or sets microphone mute, syncing local TX and server state.
func (s *VoiceService) SetInputMuted(ctx context.Context, req SetMuteReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	next := !sess.cli.VoiceStatus().InputMuted
	if req.Muted != nil {
		next = *req.Muted
	} else if !sess.cli.VLANInputMuteKeptLocal() && !sess.cli.VoiceStatus().Running {
		if me, ok := sess.cli.Book().OwnClient(); ok {
			next = !me.InputMuted
		}
	}
	if err := sess.cli.SetInputMuted(ctx, next); err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// SetOutputMuted toggles (when Muted == nil) or sets speaker mute / deafen (also blocks local TX).
func (s *VoiceService) SetOutputMuted(ctx context.Context, req SetMuteReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	next := !sess.cli.VoiceStatus().OutputMuted
	if req.Muted != nil {
		next = *req.Muted
	} else if !sess.cli.VLANOutputMuteKeptLocal() && !sess.cli.VoiceStatus().Running {
		if me, ok := sess.cli.Book().OwnClient(); ok {
			next = !me.OutputMuted
		}
	}
	if err := sess.cli.SetOutputMuted(ctx, next); err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// SetCaptureMode switches microphone transmission mode ("vad" | "ptt" | "continuous").
func (s *VoiceService) SetCaptureMode(ctx context.Context, req SetCaptureModeReq) (VoiceStatusDTO, error) {
	m := storage.CaptureMode(strings.ToLower(strings.TrimSpace(req.Mode)))
	switch m {
	case storage.CaptureModeVAD, storage.CaptureModePTT, storage.CaptureModeContinuous:
	default:
		return VoiceStatusDTO{}, invalidArg("unsupported capture mode %q (want vad|ptt|continuous)", req.Mode)
	}

	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if sess != nil {
		sess.cli.SetCaptureMode(m)
	}
	if shouldPersist(req.Persist) {
		if cfg, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.CaptureMode = m
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		} else if sess == nil {
			s.app.syncMicTestSettings(cfg.Audio)
		}
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetVAD updates Automatic or Manual VAD parameters (mode, sensitivity, thresholdDb, hangoverMs).
func (s *VoiceService) SetVAD(ctx context.Context, req SetVADReq) (VoiceStatusDTO, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}

	cur, err := s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
	if err != nil {
		return VoiceStatusDTO{}, err
	}

	modeStr := strings.ToLower(strings.TrimSpace(req.Mode))
	var mode storage.VADMode
	switch modeStr {
	case "":
		mode = storage.VADMode(cur.VADMode)
	case VADModeAuto, "automatic", "hybrid":
		mode = storage.VADModeAuto
	case VADModeManual, "gate":
		mode = storage.VADModeManual
	default:
		return VoiceStatusDTO{}, invalidArg("unsupported vad mode %q (want auto|manual)", req.Mode)
	}

	sens := cur.VADSensitivity
	if req.Sensitivity != nil {
		v := *req.Sensitivity
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1.0 {
			return VoiceStatusDTO{}, invalidArg("vad sensitivity %.2f out of range [0.0, 1.0]", v)
		}
		sens = v
	}

	thr := cur.VADThresholdDB
	if req.ThresholdDB != nil {
		v := *req.ThresholdDB
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -120 || v > 0 {
			return VoiceStatusDTO{}, invalidArg("vad thresholdDb %.2f out of range [-120, 0]", v)
		}
		thr = v
	}

	hangMs := cur.VADHangoverMs
	if req.HangoverMs != nil {
		v := *req.HangoverMs
		if v < 0 || v > 5000 {
			return VoiceStatusDTO{}, invalidArg("vad hangoverMs %d out of range [0, 5000]", v)
		}
		hangMs = v
	}

	if sess != nil {
		sess.cli.SetVADMode(mode, sens)
		sess.cli.SetVAD(thr, time.Duration(hangMs)*time.Millisecond)
		sess.setVADCache(mode, sens)
	}
	if shouldPersist(req.Persist) {
		if cfg, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.VADMode = mode
			cfg.Audio.VADSensitivity = sens
			cfg.Audio.VADThresholdDB = thr
			cfg.Audio.VADHangoverMs = hangMs
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		} else if sess == nil {
			s.app.syncMicTestSettings(cfg.Audio)
		}
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetNoiseSuppression updates the pure-Go RNNoise neural noise suppressor preset ("off"|"low"|"medium"|"high").
func (s *VoiceService) SetNoiseSuppression(ctx context.Context, req SetNoiseSuppressionReq) (VoiceStatusDTO, error) {
	var level storage.NoiseSuppressionLevel
	switch strings.ToLower(strings.TrimSpace(req.Level)) {
	case NoiseSuppressionOff, "0", "false", "no", "none":
		level = storage.NoiseSuppressionOff
	case NoiseSuppressionLow, "light", "1":
		level = storage.NoiseSuppressionLow
	case NoiseSuppressionMedium, "med", "default", "on", "true", "yes", "2":
		level = storage.NoiseSuppressionMedium
	case NoiseSuppressionHigh, "strong", "max", "3":
		level = storage.NoiseSuppressionHigh
	default:
		return VoiceStatusDTO{}, invalidArg("unsupported noiseSuppression %q (want off|low|medium|high)", req.Level)
	}

	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if sess != nil {
		if err := sess.cli.SetNoiseSuppression(level); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		}
	}
	if shouldPersist(req.Persist) {
		if cfg, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.NoiseSuppression = level
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		} else if sess == nil {
			s.app.syncMicTestSettings(cfg.Audio)
		}
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetInputGain updates the TX microphone trim gain in dB [-24, +24].
func (s *VoiceService) SetInputGain(ctx context.Context, req SetInputGainReq) (VoiceStatusDTO, error) {
	if math.IsNaN(req.GainDB) || math.IsInf(req.GainDB, 0) || req.GainDB < -24.0 || req.GainDB > 24.0 {
		return VoiceStatusDTO{}, invalidArg("gainDb %.2f out of range [-24, 24]", req.GainDB)
	}
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if sess != nil {
		sess.cli.SetInputGainDB(req.GainDB)
	}
	if shouldPersist(req.Persist) {
		if cfg, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.InputGainDB = req.GainDB
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		} else if sess == nil {
			s.app.syncMicTestSettings(cfg.Audio)
		}
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetSpeechDSP toggles (when Enabled == nil) or sets the TX upward/downward AGC preprocessor.
func (s *VoiceService) SetSpeechDSP(ctx context.Context, req SetSpeechDSPReq) (VoiceStatusDTO, error) {
	cur, err := s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	next := !cur.SpeechDSPEnabled
	if req.Enabled != nil {
		next = *req.Enabled
	}

	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if sess != nil {
		sess.cli.SetSpeechDSP(next)
	}
	if shouldPersist(req.Persist) {
		if cfg, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.SpeechDSPEnabled = next
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		} else if sess == nil {
			s.app.syncMicTestSettings(cfg.Audio)
		}
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetEchoCancellation changes the live voice engine and/or its saved default.
// Offline mic tests have no remote playback reference to cancel.
func (s *VoiceService) SetEchoCancellation(ctx context.Context, req SetEchoCancellationReq) (VoiceStatusDTO, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	var enabled bool
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else if sess != nil {
		enabled = !sess.cli.Voice().EchoCancellation()
	} else {
		current, err := s.GetStatus(ctx, GetVoiceStatusReq{})
		if err != nil {
			return VoiceStatusDTO{}, err
		}
		enabled = !current.EchoCancellation
	}
	if enabled && !voice.EchoCancellationSupported() {
		return VoiceStatusDTO{}, invalidArg("software echo cancellation is not supported on this platform")
	}
	// Do not change the active call if the requested settings write fails.
	if shouldPersist(req.Persist) {
		if _, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.EchoCancellation = enabled
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		}
	}
	if sess != nil {
		sess.cli.Voice().SetEchoCancellation(enabled)
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetPTT activates or deactivates Push-To-Talk transmission.
func (s *VoiceService) SetPTT(_ context.Context, req SetPTTReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	sess.cli.SetPTT(req.Active)
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// SetMasterVolume sets playback master volume multiplier [0.0, 4.0].
func (s *VoiceService) SetMasterVolume(ctx context.Context, req SetMasterVolumeReq) (VoiceStatusDTO, error) {
	if math.IsNaN(req.Volume) || math.IsInf(req.Volume, 0) || req.Volume < 0 || req.Volume > 4.0 {
		return VoiceStatusDTO{}, invalidArg("master volume %.2f out of range [0.0, 4.0]", req.Volume)
	}
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if sess != nil {
		sess.cli.SetMasterVolume(req.Volume)
	}
	if shouldPersist(req.Persist) {
		if cfg, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.MasterVolume = req.Volume
			return nil
		}); err != nil {
			return VoiceStatusDTO{}, mapError(err)
		} else if sess == nil {
			s.app.syncMicTestSettings(cfg.Audio)
		}
	}
	return s.GetStatus(ctx, GetVoiceStatusReq{SessionID: req.SessionID})
}

// SetUserVolume sets an individual playback volume multiplier [0.0, 4.0] for a client ID, nickname, or UID.
// Works offline when UID is provided directly.
func (s *VoiceService) SetUserVolume(_ context.Context, req SetUserVolumeReq) (UserVolumeResp, error) {
	if math.IsNaN(req.Volume) || math.IsInf(req.Volume, 0) || req.Volume < 0 || req.Volume > 4.0 {
		return UserVolumeResp{}, invalidArg("user volume %.2f out of range [0.0, 4.0]", req.Volume)
	}
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return UserVolumeResp{}, err
	}
	uid, label, err := resolveVolumeUID(sess, req.ClientID, req.ClientName, req.UID)
	if err != nil {
		return UserVolumeResp{}, err
	}
	if sess != nil {
		sess.cli.SetUserVolume(uid, req.Volume)
	}
	if shouldPersist(req.Persist) {
		if _, err := s.app.store.Settings.SetUserVolume(uid, req.Volume); err != nil {
			return UserVolumeResp{}, mapError(err)
		}
	}
	return UserVolumeResp{
		UID:    uid,
		Label:  label,
		Volume: req.Volume,
	}, nil
}

// DeleteUserVolume resets a client's per-user volume override back to 1.0.
// Works offline when UID is provided directly.
func (s *VoiceService) DeleteUserVolume(_ context.Context, req DeleteUserVolumeReq) (UserVolumeResp, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return UserVolumeResp{}, err
	}
	uid, label, err := resolveVolumeUID(sess, req.ClientID, req.ClientName, req.UID)
	if err != nil {
		return UserVolumeResp{}, err
	}
	if sess != nil {
		sess.cli.DeleteUserVolume(uid)
	}
	if shouldPersist(req.Persist) {
		if _, err := s.app.store.Settings.DeleteUserVolume(uid); err != nil {
			return UserVolumeResp{}, mapError(err)
		}
	}
	return UserVolumeResp{
		UID:    uid,
		Label:  label,
		Volume: 1.0,
	}, nil
}

func resolveVolumeUID(sess *activeSession, clientID uint16, clientName, rawUID string) (uid, label string, err error) {
	if sess != nil {
		b := sess.cli.Book()
		if clientID != 0 {
			cl, ok := b.Client(protocol.ClientId(clientID))
			if !ok {
				return "", "", newError(ErrCodeNotFound, fmt.Sprintf("client #%d not found", clientID), nil)
			}
			if cl.Uid == nil || string(*cl.Uid) == "" {
				return "", "", invalidArg("client [%d] %s has no UID in view", cl.Id, cl.Name)
			}
			return string(*cl.Uid), fmt.Sprintf("[%d] %s", cl.Id, cl.Name), nil
		}
		if tok := strings.TrimSpace(clientName); tok != "" {
			if cl, ok := resolveBookClient(b, tok); ok {
				if cl.Uid == nil || string(*cl.Uid) == "" {
					return "", "", invalidArg("client [%d] %s has no UID in view", cl.Id, cl.Name)
				}
				return string(*cl.Uid), fmt.Sprintf("[%d] %s", cl.Id, cl.Name), nil
			}
			// Fallback: if caller passed a literal UID via ClientName (e.g. CLI token), accept it when rawUID empty.
			if strings.TrimSpace(rawUID) == "" {
				return tok, tok, nil
			}
		}
	} else if clientID != 0 {
		return "", "", newError(ErrCodeNotConnected, "active session required to resolve numeric clientId", nil)
	}

	uid = strings.TrimSpace(rawUID)
	if uid == "" {
		uid = strings.TrimSpace(clientName)
	}
	if uid == "" {
		return "", "", invalidArg("uid, clientId, or clientName is required")
	}
	return uid, uid, nil
}

// SetWhisperTarget configures direct (NP=0) or group (NP=1) whisper recipients.
func (s *VoiceService) SetWhisperTarget(_ context.Context, req SetWhisperTargetReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	b := sess.cli.Book()

	var target *vproto.WhisperTarget
	if req.Target.GroupMode {
		gt, err := parseGroupWhisperTypeDTO(req.Target.GroupType)
		if err != nil {
			return VoiceStatusDTO{}, err
		}
		ta, err := parseGroupWhisperTargetDTO(req.Target.GroupTarget)
		if err != nil {
			return VoiceStatusDTO{}, err
		}
		if (gt == vproto.GroupWhisperServerGroup || gt == vproto.GroupWhisperChannelGroup) && req.Target.TargetID == 0 {
			return VoiceStatusDTO{}, invalidArg("%s whisper requires a non-zero targetId", req.Target.GroupType)
		}
		target = &vproto.WhisperTarget{
			GroupMode:   true,
			GroupType:   gt,
			GroupTarget: ta,
			TargetID:    req.Target.TargetID,
		}
	} else {
		clientIDs := make([]protocol.ClientId, 0, len(req.Target.ClientIDs)+len(req.ClientNames))
		for _, id := range req.Target.ClientIDs {
			clientIDs = append(clientIDs, protocol.ClientId(id))
		}
		for _, tok := range req.ClientNames {
			cl, ok := resolveBookClient(b, tok)
			if !ok {
				return VoiceStatusDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("client %q not found", tok), nil)
			}
			clientIDs = append(clientIDs, cl.Id)
		}

		channelIDs := make([]protocol.ChannelId, 0, len(req.Target.ChannelIDs)+len(req.ChannelNames))
		for _, id := range req.Target.ChannelIDs {
			channelIDs = append(channelIDs, protocol.ChannelId(id))
		}
		for _, tok := range req.ChannelNames {
			ch, ok := resolveBookChannel(b, tok)
			if !ok {
				return VoiceStatusDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("channel %q not found", tok), nil)
			}
			channelIDs = append(channelIDs, ch.Id)
		}

		if len(clientIDs) == 0 && len(channelIDs) == 0 {
			return VoiceStatusDTO{}, invalidArg("at least one whisper client or channel target is required")
		}
		target = &vproto.WhisperTarget{
			GroupMode:  false,
			ClientIDs:  clientIDs,
			ChannelIDs: channelIDs,
		}
	}

	if err := sess.cli.SetWhisperTarget(target); err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// SetWhisperActive enables or disables active whisper transmission.
func (s *VoiceService) SetWhisperActive(_ context.Context, req SetWhisperActiveReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	if err := sess.cli.SetWhisperActive(req.Active); err != nil {
		return VoiceStatusDTO{}, mapError(err)
	}
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}

// ClearWhisper clears configured whisper targets and flushes any active whisper burst.
func (s *VoiceService) ClearWhisper(_ context.Context, req ClearWhisperReq) (VoiceStatusDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VoiceStatusDTO{}, err
	}
	sess.cli.ClearWhisper()
	return toVoiceStatusDTO(sess.id, sess.cli.VoiceStatus()), nil
}
