package service

import (
	"context"
	"strings"

	"ts3client/storage"
	"ts3client/voice/audio"
)

// AudioDeviceService enumerates OS audio capture/playback endpoints and hot-switches active devices.
// Works both offline (before connecting) and online (hot-switching the running voice engine).
type AudioDeviceService struct {
	app *App
}

// ListDevices lists all active OS capture and playback endpoints alongside currently active device IDs.
func (s *AudioDeviceService) ListDevices(_ context.Context, req ListAudioDevicesReq) (ListAudioDevicesResp, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return ListAudioDevicesResp{}, err
	}

	var (
		caps    []audio.DeviceInfo
		plays   []audio.DeviceInfo
		capErr  error
		playErr error
		resp    = ListAudioDevicesResp{
			CaptureDevices:  []AudioDeviceDTO{},
			PlaybackDevices: []AudioDeviceDTO{},
		}
	)

	if sess != nil {
		vs := sess.cli.VoiceStatus()
		resp.ActiveInputID = vs.InputDevice.ID
		resp.ActiveOutputID = vs.OutputDevice.ID
		caps, capErr = sess.cli.ListCaptureDevices()
		plays, playErr = sess.cli.ListPlaybackDevices()
	} else {
		mgr, err := s.app.ensureDeviceManager()
		if err != nil {
			return ListAudioDevicesResp{}, err
		}
		caps, capErr = mgr.ListCaptureDevices()
		plays, playErr = mgr.ListPlaybackDevices()
		if cfg, lerr := s.app.store.Settings.Load(); lerr == nil {
			resp.ActiveInputID = cfg.Audio.InputDevice
			resp.ActiveOutputID = cfg.Audio.OutputDevice
		}
	}

	if capErr != nil {
		resp.CaptureError = capErr.Error()
	} else {
		resp.CaptureDevices = make([]AudioDeviceDTO, len(caps))
		for i, d := range caps {
			resp.CaptureDevices[i] = toAudioDeviceDTO(d)
		}
	}
	if playErr != nil {
		resp.PlaybackError = playErr.Error()
	} else {
		resp.PlaybackDevices = make([]AudioDeviceDTO, len(plays))
		for i, d := range plays {
			resp.PlaybackDevices[i] = toAudioDeviceDTO(d)
		}
	}
	return resp, nil
}

// SetInputDevice selects (and hot-switches when connected) the active microphone capture device.
// Pass "" or "default" to select the OS default device.
func (s *AudioDeviceService) SetInputDevice(_ context.Context, req SetAudioDeviceReq) (SetAudioDeviceResp, error) {
	dev := strings.TrimSpace(req.DeviceID)
	if strings.EqualFold(dev, "default") {
		dev = ""
	}

	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return SetAudioDeviceResp{}, err
	}

	var resp SetAudioDeviceResp
	if sess != nil {
		if err := sess.cli.SetInputDevice(dev); err != nil {
			return SetAudioDeviceResp{}, mapError(err)
		}
		vs := sess.cli.VoiceStatus()
		resp.Device = toAudioDeviceDTO(vs.InputDevice)
		resp.Hardware = vs.InputHardware
	} else {
		resp.Device = AudioDeviceDTO{
			ID:        dev,
			Name:      dev,
			Kind:      AudioDeviceKindCapture,
			IsDefault: dev == "",
		}
	}

	if shouldPersist(req.Persist) {
		if _, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.InputDevice = dev
			return nil
		}); err != nil {
			return SetAudioDeviceResp{}, mapError(err)
		}
		resp.Persisted = true
	}
	return resp, nil
}

// SetOutputDevice selects (and hot-switches when connected) the active speaker/headphone playback device.
// Pass "" or "default" to select the OS default device.
func (s *AudioDeviceService) SetOutputDevice(_ context.Context, req SetAudioDeviceReq) (SetAudioDeviceResp, error) {
	dev := strings.TrimSpace(req.DeviceID)
	if strings.EqualFold(dev, "default") {
		dev = ""
	}

	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return SetAudioDeviceResp{}, err
	}

	var resp SetAudioDeviceResp
	if sess != nil {
		if err := sess.cli.SetOutputDevice(dev); err != nil {
			return SetAudioDeviceResp{}, mapError(err)
		}
		vs := sess.cli.VoiceStatus()
		resp.Device = toAudioDeviceDTO(vs.OutputDevice)
		resp.Hardware = vs.OutputHardware
	} else {
		resp.Device = AudioDeviceDTO{
			ID:        dev,
			Name:      dev,
			Kind:      AudioDeviceKindPlayback,
			IsDefault: dev == "",
		}
	}

	if shouldPersist(req.Persist) {
		if _, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.OutputDevice = dev
			return nil
		}); err != nil {
			return SetAudioDeviceResp{}, mapError(err)
		}
		resp.Persisted = true
	}
	return resp, nil
}
