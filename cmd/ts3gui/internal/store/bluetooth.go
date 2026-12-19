package store

import (
	"context"
	"strings"
	"time"

	"ts3client/cmd/ts3gui/internal/theme"
	"ts3client/service"
)

const (
	BTAudioStateDisconnected = service.BluetoothAudioStateDisconnected
	BTAudioStateConnecting   = service.BluetoothAudioStateConnecting
	BTAudioStateConnected    = service.BluetoothAudioStateConnected
)

// BluetoothAudioUIState tracks the phone Bluetooth audio receiver state
// rendered in the Audio Settings page and system tray menu.
type BluetoothAudioUIState struct {
	Loaded                   bool
	Supported                bool
	SupportsRouteWake        bool
	LoadingDevices           bool
	Busy                     bool
	WakeRouteRunning         bool
	State                    string
	SelectedDeviceID         string
	DeviceID                 string
	DeviceName               string
	Devices                  []service.BluetoothAudioDeviceDTO
	Config                   service.BluetoothAudioConfigDTO
	Notice                   string
	LastError                string
	BluetoothHeadsetConflict bool
}

// ActiveDisplayName returns the best user-facing phone name for the active or remembered device.
func (bt BluetoothAudioUIState) ActiveDisplayName() string {
	if name := strings.TrimSpace(bt.DeviceName); name != "" {
		return name
	}
	if bt.SelectedDeviceID != "" {
		for _, d := range bt.Devices {
			if d.ID == bt.SelectedDeviceID && strings.TrimSpace(d.Name) != "" {
				return d.Name
			}
		}
	}
	if name := strings.TrimSpace(bt.Config.LastDeviceName); name != "" {
		return name
	}
	return ""
}

// TargetDeviceID returns the currently selected or last remembered Bluetooth device ID.
func (bt BluetoothAudioUIState) TargetDeviceID() string {
	if id := strings.TrimSpace(bt.SelectedDeviceID); id != "" {
		return id
	}
	if id := strings.TrimSpace(bt.DeviceID); id != "" {
		return id
	}
	return strings.TrimSpace(bt.Config.LastDeviceID)
}

func (s *AppStore) initBluetoothAudioSync() {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	st, err := s.App.BluetoothAudio.GetStatus(context.Background(), service.GetBluetoothAudioStatusReq{})
	if err != nil {
		return
	}
	s.applyBluetoothAudioStatus(st)
}

func (s *AppStore) applyBluetoothAudioStatus(st service.BluetoothAudioStatusDTO) {
	s.BluetoothAudio.Supported = st.Supported
	s.BluetoothAudio.SupportsRouteWake = st.SupportsRouteWake
	if st.State != "" {
		s.BluetoothAudio.State = st.State
	} else {
		s.BluetoothAudio.State = BTAudioStateDisconnected
	}
	s.BluetoothAudio.DeviceID = st.DeviceID
	s.BluetoothAudio.DeviceName = st.DeviceName
	s.BluetoothAudio.WakeRouteRunning = st.WakingRoute
	s.BluetoothAudio.Notice = st.RouteWarning
	s.BluetoothAudio.LastError = st.Error
	s.BluetoothAudio.BluetoothHeadsetConflict = st.BluetoothHeadsetConflict
	s.BluetoothAudio.Config = st.Config

	if s.BluetoothAudio.SelectedDeviceID == "" {
		if st.DeviceID != "" {
			s.BluetoothAudio.SelectedDeviceID = st.DeviceID
		} else if st.Config.LastDeviceID != "" {
			s.BluetoothAudio.SelectedDeviceID = st.Config.LastDeviceID
		}
	}
}

// RefreshBluetoothAudio refreshes Bluetooth A2DP Sink status and paired phone list asynchronously.
func (s *AppStore) RefreshBluetoothAudio() {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if s.BluetoothAudio.LoadingDevices {
		return
	}
	s.BluetoothAudio.LoadingDevices = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		st, stErr := s.App.BluetoothAudio.GetStatus(ctx, service.GetBluetoothAudioStatusReq{})
		listResp, listErr := s.App.BluetoothAudio.ListDevices(ctx, service.ListBluetoothAudioDevicesReq{})

		s.DispatchUI(func() {
			s.BluetoothAudio.LoadingDevices = false
			s.BluetoothAudio.Loaded = true
			if stErr == nil {
				s.applyBluetoothAudioStatus(st)
			}
			if listErr != nil {
				if !listResp.Supported && service.CodeOf(listErr) == service.ErrCodeBluetoothUnavailable {
					s.BluetoothAudio.Supported = false
					s.BluetoothAudio.Devices = nil
					s.BluetoothAudio.LastError = ""
				} else {
					s.BluetoothAudio.LastError = theme.FriendlyError(listErr)
				}
				s.notifyTrayDirty()
				return
			}
			s.BluetoothAudio.Supported = listResp.Supported
			s.BluetoothAudio.Devices = listResp.Devices

			// Keep SelectedDeviceID pointing to a valid paired device when possible.
			valid := false
			if s.BluetoothAudio.SelectedDeviceID != "" {
				for _, d := range listResp.Devices {
					if d.ID == s.BluetoothAudio.SelectedDeviceID {
						valid = true
						break
					}
				}
			}
			if !valid {
				if s.BluetoothAudio.Config.LastDeviceID != "" {
					for _, d := range listResp.Devices {
						if d.ID == s.BluetoothAudio.Config.LastDeviceID {
							s.BluetoothAudio.SelectedDeviceID = d.ID
							valid = true
							break
						}
					}
				}
			}
			if !valid && len(listResp.Devices) > 0 {
				s.BluetoothAudio.SelectedDeviceID = listResp.Devices[0].ID
			}
			s.notifyTrayDirty()
		})
	}()
}

// SelectBluetoothAudioDevice sets the active phone dropdown selection.
func (s *AppStore) SelectBluetoothAudioDevice(deviceID string) {
	s.BluetoothAudio.SelectedDeviceID = strings.TrimSpace(deviceID)
	s.notifyTrayDirty()
}

// ConnectBluetoothAudio connects to deviceID (or the currently selected / last used phone).
func (s *AppStore) ConnectBluetoothAudio(deviceID string) {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if s.BluetoothAudio.Busy {
		return
	}
	targetID := strings.TrimSpace(deviceID)
	if targetID == "" {
		targetID = s.BluetoothAudio.TargetDeviceID()
	}
	if targetID == "" {
		s.PushToast(ToastNotice{
			Title:       "请先选择手机设备",
			Description: "请先在系统蓝牙设置中配对手机，再点击刷新设备",
			Type:        "warning",
		})
		return
	}

	targetName := ""
	for _, d := range s.BluetoothAudio.Devices {
		if d.ID == targetID {
			targetName = d.Name
			break
		}
	}
	if targetName == "" && targetID == s.BluetoothAudio.Config.LastDeviceID {
		targetName = s.BluetoothAudio.Config.LastDeviceName
	}

	s.BluetoothAudio.SelectedDeviceID = targetID
	s.BluetoothAudio.Busy = true
	s.BluetoothAudio.State = BTAudioStateConnecting
	s.BluetoothAudio.DeviceID = targetID
	s.BluetoothAudio.DeviceName = targetName
	s.BluetoothAudio.LastError = ""
	s.BluetoothAudio.Notice = ""
	s.notifyTrayDirty()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		st, err := s.App.BluetoothAudio.Connect(ctx, service.ConnectBluetoothAudioReq{
			DeviceID:   targetID,
			DeviceName: targetName,
		})
		s.DispatchUI(func() {
			s.BluetoothAudio.Busy = false
			s.applyBluetoothAudioStatus(st)
			if err != nil {
				s.BluetoothAudio.LastError = theme.FriendlyError(err)
				s.PushErrorToast(err)
				s.notifyTrayDirty()
				return
			}
			label := s.BluetoothAudio.ActiveDisplayName()
			if label == "" {
				label = "手机蓝牙音频"
			}
			message := "请在手机上播放媒体，并检查系统音频输出"
			if st.SupportsRouteWake {
				message = "现在可直接通过电脑耳机收听手机播放的声音"
			}
			s.PushToast(ToastNotice{
				Title:       "已连接 " + label,
				Description: message,
				Type:        "success",
			})
			s.notifyTrayDirty()
		})
	}()
}

// DisconnectBluetoothAudio disconnects the active phone Bluetooth audio receiver cleanly.
func (s *AppStore) DisconnectBluetoothAudio() {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	s.BluetoothAudio.Busy = true
	s.notifyTrayDirty()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		st, err := s.App.BluetoothAudio.Disconnect(ctx, service.DisconnectBluetoothAudioReq{})
		s.DispatchUI(func() {
			s.BluetoothAudio.Busy = false
			s.applyBluetoothAudioStatus(st)
			if err != nil {
				s.PushErrorToast(err)
			} else {
				s.PushToast(ToastNotice{Title: "已断开手机蓝牙音频", Type: "info"})
			}
			s.notifyTrayDirty()
		})
	}()
}

// ToggleBluetoothAudio connects or disconnects the selected/last phone (used by system tray).
func (s *AppStore) ToggleBluetoothAudio() {
	if s.BluetoothAudio.State == BTAudioStateConnected || s.BluetoothAudio.State == BTAudioStateConnecting {
		s.DisconnectBluetoothAudio()
		return
	}
	s.ConnectBluetoothAudio("")
}

// WakeBluetoothAudioRoute manually triggers the single-session audio output refresh ("无声修复").
func (s *AppStore) WakeBluetoothAudioRoute() {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if !s.BluetoothAudio.SupportsRouteWake || s.BluetoothAudio.State != BTAudioStateConnected || s.BluetoothAudio.WakeRouteRunning {
		return
	}
	s.BluetoothAudio.WakeRouteRunning = true
	s.BluetoothAudio.Notice = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		resp, err := s.App.BluetoothAudio.WakeAudioRoute(ctx, service.WakeBluetoothAudioRouteReq{})
		s.DispatchUI(func() {
			s.BluetoothAudio.WakeRouteRunning = false
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			if resp.Skipped {
				s.BluetoothAudio.Notice = "当前系统仅检测到单个可用播放设备，无法自动刷新音频路由"
				s.PushToast(ToastNotice{
					Title:       "已跳过无声修复",
					Description: s.BluetoothAudio.Notice,
					Type:        "info",
				})
				return
			}
			s.BluetoothAudio.Notice = ""
			s.PushToast(ToastNotice{
				Title:       "已刷新手机音频输出",
				Description: "如仍无声，请检查手机音量或重新播放媒体",
				Type:        "success",
			})
		})
	}()
}

// SetBluetoothAudioAutoWake toggles automatic post-connect audio route wake-up and persists it.
func (s *AppStore) SetBluetoothAudioAutoWake(enabled bool) {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	s.BluetoothAudio.Config.AutoWakeRoute = enabled
	go func() {
		cfg, err := s.App.BluetoothAudio.UpdateConfig(context.Background(), service.UpdateBluetoothAudioConfigReq{
			AutoWakeRoute: &enabled,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.BluetoothAudio.Config = cfg
		})
	}()
}

// SetBluetoothAudioWakeMode updates the route wake-up mode ("session" | "global" | "none").
func (s *AppStore) SetBluetoothAudioWakeMode(mode string) {
	if s == nil || s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	s.BluetoothAudio.Config.WakeRouteMode = mode
	go func() {
		cfg, err := s.App.BluetoothAudio.UpdateConfig(context.Background(), service.UpdateBluetoothAudioConfigReq{
			WakeRouteMode: &mode,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.BluetoothAudio.Config = cfg
		})
	}()
}

// ApplyBluetoothAudioEvent applies a pushed service.BluetoothAudioStateChangedEvent on the UI thread.
func (s *AppStore) ApplyBluetoothAudioEvent(p service.BluetoothAudioStateChangedEvent) {
	s.applyBluetoothAudioStatus(p.Status)
	s.notifyTrayDirty()
}
