//go:build !windows && (!darwin || ios) && (!linux || android || ohos || (!amd64 && !arm64)) && (!android || !cgo)

package audio

type stubDeviceManager struct{}

func newPlatformDeviceManager() (DeviceManager, error) {
	return &stubDeviceManager{}, nil
}

func (m *stubDeviceManager) ListCaptureDevices() ([]DeviceInfo, error) {
	return nil, ErrUnsupportedPlatform
}

func (m *stubDeviceManager) ListPlaybackDevices() ([]DeviceInfo, error) {
	return nil, ErrUnsupportedPlatform
}

func (m *stubDeviceManager) DefaultCaptureDevice() (DeviceInfo, error) {
	return DeviceInfo{}, ErrUnsupportedPlatform
}

func (m *stubDeviceManager) DefaultPlaybackDevice() (DeviceInfo, error) {
	return DeviceInfo{}, ErrUnsupportedPlatform
}

func (m *stubDeviceManager) OpenCapture(cfg StreamConfig) (CaptureStream, error) {
	if err := cfg.Normalize(1); err != nil {
		return nil, err
	}
	return nil, ErrUnsupportedPlatform
}

func (m *stubDeviceManager) OpenPlayback(cfg StreamConfig) (PlaybackStream, error) {
	if err := cfg.Normalize(2); err != nil {
		return nil, err
	}
	return nil, ErrUnsupportedPlatform
}

func (m *stubDeviceManager) Close() error { return nil }
