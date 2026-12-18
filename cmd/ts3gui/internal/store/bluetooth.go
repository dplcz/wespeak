package store

import (
	"context"
	"strings"
	"time"

	"ts3client/cmd/ts3gui/internal/theme"
	"ts3client/service"
)

const (
	BTAudioStateDisconnected = "disconnected"
	BTAudioStateConnecting   = "connecting"
	BTAudioStateConnected    = "connected"
)

// BluetoothAudioUIState tracks the local Bluetooth audio receiver state rendered
// in AudioView and the OS system tray menu.
type BluetoothAudioUIState struct {
	Supported        bool
	State            string
	Devices          []service.BluetoothAudioDeviceDTO
	SelectedDeviceID string
	DeviceID         string
	DeviceName       string
	LoadingDevices   bool
	WakeRouteRunning bool
	Notice           string
	LastError        string
	HeadsetConflict  bool
	Config           service.BluetoothAudioConfigDTO
}

func (s *AppStore) initBluetoothAudioState() {
	s.BluetoothAudio.State = BTAudioStateDisconnected
	if s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if st, err := s.App.BluetoothAudio.Status(context.Background(), service.BluetoothAudioStatusReq{}); err == nil {
		s.applyBluetoothStatus(st)
	}
}

func (s *AppStore) applyBluetoothStatus(st service.BluetoothAudioStatusDTO) {
	s.BluetoothAudio.Supported = st.Supported
	if st.State != "" {
		s.BluetoothAudio.State = st.State
	} else {
		s.BluetoothAudio.State = BTAudioStateDisconnected
	}
	s.BluetoothAudio.DeviceID = st.DeviceID
	s.BluetoothAudio.DeviceName = st.DeviceName
	s.BluetoothAudio.WakeRouteRunning = st.WakeRouteRunning
	s.BluetoothAudio.Notice = st.Notice
	s.BluetoothAudio.LastError = st.LastError
	s.BluetoothAudio.HeadsetConflict = st.BluetoothHeadsetConflict
	s.BluetoothAudio.Config = st.Config

	if st.DeviceID != "" {
		s.BluetoothAudio.SelectedDeviceID = st.DeviceID
	} else if s.BluetoothAudio.SelectedDeviceID == "" && st.Config.LastDeviceID != "" {
		s.BluetoothAudio.SelectedDeviceID = st.Config.LastDeviceID
	}
}

func (s *AppStore) reconcileSelectedBluetoothDevice() {
	devs := s.BluetoothAudio.Devices
	if len(devs) == 0 {
		return
	}
	cur := s.BluetoothAudio.SelectedDeviceID
	if cur != "" {
		for _, d := range devs {
			if d.ID == cur {
				return
			}
		}
	}
	if last := s.BluetoothAudio.Config.LastDeviceID; last != "" {
		for _, d := range devs {
			if d.ID == last {
				s.BluetoothAudio.SelectedDeviceID = d.ID
				return
			}
		}
	}
	s.BluetoothAudio.SelectedDeviceID = devs[0].ID
}

// RefreshBluetoothAudio queries current Bluetooth audio status and paired devices asynchronously.
func (s *AppStore) RefreshBluetoothAudio() {
	if s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if s.BluetoothAudio.LoadingDevices {
		return
	}
	s.BluetoothAudio.LoadingDevices = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		st, stErr := s.App.BluetoothAudio.Status(ctx, service.BluetoothAudioStatusReq{})
		listResp, listErr := s.App.BluetoothAudio.ListDevices(ctx, service.ListBluetoothAudioDevicesReq{})

		s.DispatchUI(func() {
			s.BluetoothAudio.LoadingDevices = false
			if stErr == nil {
				s.applyBluetoothStatus(st)
			}
			if listErr != nil {
				s.BluetoothAudio.LastError = theme.FriendlyError(listErr)
			} else {
				s.BluetoothAudio.Supported = listResp.Supported
				s.BluetoothAudio.Devices = listResp.Devices
				s.reconcileSelectedBluetoothDevice()
			}
			s.notifyTrayDirty()
		})
	}()
}

// SelectBluetoothDevice updates the currently selected paired phone in AudioView.
func (s *AppStore) SelectBluetoothDevice(deviceID string) {
	s.BluetoothAudio.SelectedDeviceID = strings.TrimSpace(deviceID)
}

// ConnectBluetoothAudio connects to deviceID (or the currently selected / last saved device).
func (s *AppStore) ConnectBluetoothAudio(deviceID string) {
	if s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if s.BluetoothAudio.State == BTAudioStateConnecting {
		return
	}

	targetID := strings.TrimSpace(deviceID)
	if targetID == "" {
		targetID = strings.TrimSpace(s.BluetoothAudio.SelectedDeviceID)
	}
	if targetID == "" {
		targetID = strings.TrimSpace(s.BluetoothAudio.Config.LastDeviceID)
	}
	if targetID == "" {
		s.PushToast(ToastNotice{
			Title:       "请先选择已配对的手机设备",
			Description: "请先在系统蓝牙设置中配对手机，然后点击刷新手机",
			Type:        "warning",
		})
		return
	}

	targetName := s.bluetoothDeviceNameFor(targetID)
	s.BluetoothAudio.SelectedDeviceID = targetID
	s.BluetoothAudio.State = BTAudioStateConnecting
	s.BluetoothAudio.DeviceID = targetID
	if targetName != "" {
		s.BluetoothAudio.DeviceName = targetName
	}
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
			s.applyBluetoothStatus(st)
			if err != nil {
				msg := theme.FriendlyError(err)
				s.BluetoothAudio.LastError = msg
				s.PushToast(ToastNotice{
					Title:       "连接手机音频失败",
					Description: msg,
					Type:        "error",
				})
			} else {
				name := st.DeviceName
				if name == "" {
					name = "手机"
				}
				s.PushToast(ToastNotice{
					Title: "已连接手机音频：" + name,
					Type:  "success",
				})
			}
			s.notifyTrayDirty()
		})
	}()
}

// DisconnectBluetoothAudio disconnects the active Bluetooth audio receiver session.
func (s *AppStore) DisconnectBluetoothAudio() {
	if s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		st, err := s.App.BluetoothAudio.Disconnect(ctx, service.DisconnectBluetoothAudioReq{})
		s.DispatchUI(func() {
			s.applyBluetoothStatus(st)
			if err != nil {
				s.PushErrorToast(err)
			} else {
				s.PushToast(ToastNotice{Title: "已断开手机音频", Type: "info"})
			}
			s.notifyTrayDirty()
		})
	}()
}

// WakeBluetoothAudioRoute manually triggers the per-session audio output route refresh ("无声修复").
func (s *AppStore) WakeBluetoothAudioRoute() {
	if s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	if s.BluetoothAudio.State != BTAudioStateConnected || s.BluetoothAudio.WakeRouteRunning {
		return
	}
	s.BluetoothAudio.WakeRouteRunning = true
	s.BluetoothAudio.Notice = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		resp, err := s.App.BluetoothAudio.WakeAudioRoute(ctx, service.WakeBluetoothAudioRouteReq{})
		s.DispatchUI(func() {
			s.BluetoothAudio.WakeRouteRunning = false
			if err != nil {
				msg := theme.FriendlyError(err)
				s.BluetoothAudio.LastError = msg
				s.PushToast(ToastNotice{
					Title:       "修复音频输出失败",
					Description: msg,
					Type:        "warning",
				})
				return
			}
			if resp.Skipped {
				s.BluetoothAudio.Notice = "当前仅检测到 1 个可用播放设备或会话未就绪，已跳过自动唤醒"
				s.PushToast(ToastNotice{
					Title:       "未执行路由刷新",
					Description: s.BluetoothAudio.Notice,
					Type:        "warning",
				})
				return
			}
			s.BluetoothAudio.Notice = ""
			s.PushToast(ToastNotice{
				Title: "已刷新手机音频输出路由",
				Type:  "success",
			})
		})
	}()
}

// SetBluetoothAutoWakeRoute updates and persists whether to automatically wake audio routing after connecting.
func (s *AppStore) SetBluetoothAutoWakeRoute(enabled bool) {
	if s.App == nil || s.App.BluetoothAudio == nil {
		return
	}
	s.BluetoothAudio.Config.AutoWakeRoute = enabled
	val := enabled
	go func() {
		cfg, err := s.App.BluetoothAudio.UpdateConfig(context.Background(), service.UpdateBluetoothAudioConfigReq{
			AutoWakeRoute: &val,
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

// ToggleLastBluetoothAudio toggles the phone audio receiver from quick entry points such as the system tray.
func (s *AppStore) ToggleLastBluetoothAudio() {
	if s.BluetoothAudio.State == BTAudioStateConnected || s.BluetoothAudio.State == BTAudioStateConnecting {
		s.DisconnectBluetoothAudio()
		return
	}
	s.ConnectBluetoothAudio("")
}

// BluetoothQuickTargetName returns the best display name for the active, selected, or last saved phone.
func (s *AppStore) BluetoothQuickTargetName() string {
	if s.BluetoothAudio.DeviceName != "" {
		return s.BluetoothAudio.DeviceName
	}
	if name := s.bluetoothDeviceNameFor(s.BluetoothAudio.SelectedDeviceID); name != "" {
		return name
	}
	if s.BluetoothAudio.Config.LastDeviceName != "" {
		return s.BluetoothAudio.Config.LastDeviceName
	}
	return ""
}

func (s *AppStore) bluetoothDeviceNameFor(deviceID string) string {
	if deviceID == "" {
		return ""
	}
	for _, d := range s.BluetoothAudio.Devices {
		if d.ID == deviceID && strings.TrimSpace(d.Name) != "" {
			return d.Name
		}
	}
	if s.BluetoothAudio.Config.LastDeviceID == deviceID && s.BluetoothAudio.Config.LastDeviceName != "" {
		return s.BluetoothAudio.Config.LastDeviceName
	}
	return ""
}
