//go:build android && cgo

package audio

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// AndroidBridge connects voice/audio to the optional Android Kotlin plugin
// (internal/androidvoice) without making voice/audio depend on mygo or UI code.
type AndroidBridge interface {
	HasMicPermission() bool
	RequestMicPermission() (bool, error)
	ListRoutes() ([]DeviceInfo, error)
	SetRoute(kind DeviceKind, routeID string) error
}

var (
	androidBridgeMu sync.RWMutex
	androidBridge   AndroidBridge
)

// SetAndroidBridge installs (or clears when nil) the Android permission and routing bridge.
func SetAndroidBridge(b AndroidBridge) {
	androidBridgeMu.Lock()
	androidBridge = b
	androidBridgeMu.Unlock()
}

func currentAndroidBridge() AndroidBridge {
	androidBridgeMu.RLock()
	b := androidBridge
	androidBridgeMu.RUnlock()
	return b
}

type androidDeviceManager struct{}

func newPlatformDeviceManager() (DeviceManager, error) {
	return &androidDeviceManager{}, nil
}

func defaultAndroidCaptureDevice() DeviceInfo {
	return DeviceInfo{
		ID:        "default",
		Name:      "系统默认麦克风",
		Kind:      DeviceKindCapture,
		IsDefault: true,
	}
}

func defaultAndroidPlaybackDevice() DeviceInfo {
	return DeviceInfo{
		ID:        "default",
		Name:      "系统默认音频输出",
		Kind:      DeviceKindPlayback,
		IsDefault: true,
	}
}

func (m *androidDeviceManager) ListCaptureDevices() ([]DeviceInfo, error) {
	return []DeviceInfo{defaultAndroidCaptureDevice()}, nil
}

func (m *androidDeviceManager) ListPlaybackDevices() ([]DeviceInfo, error) {
	if b := currentAndroidBridge(); b != nil {
		if routes, err := b.ListRoutes(); err == nil && len(routes) > 0 {
			out := make([]DeviceInfo, 0, len(routes))
			hasDefault := false
			for _, r := range routes {
				r.Kind = DeviceKindPlayback
				if r.IsDefault {
					hasDefault = true
				}
				out = append(out, r)
			}
			if !hasDefault {
				out[0].IsDefault = true
			}
			return out, nil
		}
	}
	return []DeviceInfo{defaultAndroidPlaybackDevice()}, nil
}

func (m *androidDeviceManager) DefaultCaptureDevice() (DeviceInfo, error) {
	return defaultAndroidCaptureDevice(), nil
}

func (m *androidDeviceManager) DefaultPlaybackDevice() (DeviceInfo, error) {
	devs, err := m.ListPlaybackDevices()
	if err != nil {
		return DeviceInfo{}, err
	}
	for _, d := range devs {
		if d.IsDefault {
			return d, nil
		}
	}
	if len(devs) == 0 {
		return DeviceInfo{}, ErrNoDefaultDevice
	}
	return devs[0], nil
}

func (m *androidDeviceManager) OpenCapture(cfg StreamConfig) (CaptureStream, error) {
	if err := cfg.Normalize(1); err != nil {
		return nil, err
	}
	if err := ensureAndroidMicPermission(); err != nil {
		return nil, err
	}
	dev, err := m.resolveDevice(DeviceKindCapture, cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	s, err := openAAudioStream(cfg, dev, DeviceKindCapture)
	if err != nil {
		return nil, err
	}
	return &queueCapture{s}, nil
}

func (m *androidDeviceManager) OpenPlayback(cfg StreamConfig) (PlaybackStream, error) {
	if err := cfg.Normalize(2); err != nil {
		return nil, err
	}
	dev, err := m.resolveDevice(DeviceKindPlayback, cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	if b := currentAndroidBridge(); b != nil && dev.ID != "" && dev.ID != "default" {
		if err := b.SetRoute(DeviceKindPlayback, dev.ID); err != nil {
			// Best-effort: let AAudio still open against the current communication device.
		}
	}
	s, err := openAAudioStream(cfg, dev, DeviceKindPlayback)
	if err != nil {
		return nil, err
	}
	return &queuePlayback{s}, nil
}

func (m *androidDeviceManager) Close() error { return nil }

func (m *androidDeviceManager) resolveDevice(kind DeviceKind, requested string) (DeviceInfo, error) {
	var (
		list []DeviceInfo
		err  error
	)
	if kind == DeviceKindCapture {
		list, err = m.ListCaptureDevices()
	} else {
		list, err = m.ListPlaybackDevices()
	}
	if err != nil {
		return DeviceInfo{}, err
	}
	dev, err := matchAudioDevice(list, requested)
	if err != nil {
		return DeviceInfo{}, err
	}
	return dev, nil
}

func ensureAndroidMicPermission() error {
	b := currentAndroidBridge()
	if b == nil {
		// Phase A2 batch 1 allows pure AAudio bring-up before the Kotlin plugin is wired.
		return nil
	}
	if b.HasMicPermission() {
		return nil
	}
	ok, err := b.RequestMicPermission()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrMicrophonePermission, err)
	}
	if !ok {
		return fmt.Errorf("%w: Android RECORD_AUDIO denied", ErrMicrophonePermission)
	}
	return nil
}

// parseAAudioDeviceID extracts an explicit positive numeric AAudio device ID.
// Virtual route names ("default", "speaker", "earpiece", "bluetooth") return 0 (AAUDIO_UNSPECIFIED).
func parseAAudioDeviceID(id string) int32 {
	id = strings.TrimSpace(id)
	if id == "" || strings.EqualFold(id, "default") {
		return 0
	}
	n, err := strconv.ParseInt(id, 10, 32)
	if err != nil || n <= 0 {
		return 0
	}
	return int32(n)
}
