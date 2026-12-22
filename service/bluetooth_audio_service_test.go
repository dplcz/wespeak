package service

import (
	"context"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/voice/audio"
	"ts3client/voice/btaudio"
)

func TestBluetoothAudioServiceLifecycleAndEvents(t *testing.T) {
	fb := ts3mock.NewFakeBackend(
		btaudio.Device{ID: "bt-mate90", Name: "Mate 90 Pro Max", IsEnabled: true},
		btaudio.Device{ID: "bt-iphone", Name: "iPhone 16", IsEnabled: true},
	)
	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.BluetoothAudio.pollInterval = 20 * time.Millisecond
	defer app.Close()

	ctx := context.Background()
	evCh, unsub := app.Subscribe(64)
	defer unsub()

	// 1. List paired devices.
	listResp, err := app.BluetoothAudio.ListDevices(ctx, ListBluetoothAudioDevicesReq{})
	if err != nil || !listResp.Supported || len(listResp.Devices) != 2 {
		t.Fatalf("ListDevices() = (%+v, %v), want 2 supported devices", listResp, err)
	}

	// 2. Connect to Mate 90 Pro Max (auto-wakes route and persists LastDeviceID/Name).
	st, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{
		DeviceID:   "bt-mate90",
		DeviceName: "Mate 90 Pro Max",
	})
	if err != nil {
		t.Fatalf("Connect() failed: %v", err)
	}
	if !st.Connected || st.State != BluetoothAudioStateConnected || st.DeviceID != "bt-mate90" || st.DeviceName != "Mate 90 Pro Max" {
		t.Fatalf("unexpected connected status: %+v", st)
	}
	if fb.WakeCalls() != 1 {
		t.Fatalf("expected 1 automatic WakeAudioRoute call, got %d", fb.WakeCalls())
	}
	if st.Config.LastDeviceID != "bt-mate90" || st.Config.LastDeviceName != "Mate 90 Pro Max" {
		t.Fatalf("expected LastDevice persisted in status config, got %+v", st.Config)
	}

	// Verify EventBluetoothAudioStateChanged with Connected=true was published.
	waitForEvent(t, evCh, 2*time.Second, func(ev Event) bool {
		if ev.Name != EventBluetoothAudioStateChanged {
			return false
		}
		p, ok := ev.Payload.(BluetoothAudioStateChangedEvent)
		return ok && p.Status.Connected && p.Status.DeviceID == "bt-mate90"
	})

	// 3. Manual WakeAudioRoute ("Fix No Audio").
	wakeResp, err := app.BluetoothAudio.WakeAudioRoute(ctx, WakeBluetoothAudioRouteReq{})
	if err != nil || !wakeResp.Woken || wakeResp.Skipped || wakeResp.MatchedPID == 0 {
		t.Fatalf("WakeAudioRoute() = (%+v, %v), want Woken=true", wakeResp, err)
	}
	if fb.WakeCalls() != 2 {
		t.Fatalf("expected 2 WakeCalls total, got %d", fb.WakeCalls())
	}

	// 4. Simulate remote phone disconnect -> monitor goroutine emits disconnected state event.
	app.BluetoothAudio.mu.RLock()
	activeSess := app.BluetoothAudio.session.(*ts3mock.FakeSession)
	app.BluetoothAudio.mu.RUnlock()
	activeSess.SetState(btaudio.StateClosed)

	waitForEvent(t, evCh, 2*time.Second, func(ev Event) bool {
		if ev.Name != EventBluetoothAudioStateChanged {
			return false
		}
		p, ok := ev.Payload.(BluetoothAudioStateChangedEvent)
		return ok && p.Status.State == BluetoothAudioStateDisconnected
	})

	// 5. Disconnect cleanly and verify WakeAudioRoute rejects when disconnected.
	discSt, err := app.BluetoothAudio.Disconnect(ctx, DisconnectBluetoothAudioReq{})
	if err != nil || discSt.Connected || discSt.State != BluetoothAudioStateDisconnected {
		t.Fatalf("Disconnect() = (%+v, %v), want disconnected", discSt, err)
	}
	if !activeSess.IsClosed() {
		t.Fatal("expected underlying FakeSession to be closed after Disconnect()")
	}
	if _, err := app.BluetoothAudio.WakeAudioRoute(ctx, WakeBluetoothAudioRouteReq{}); CodeOf(err) != ErrCodeNotConnected {
		t.Fatalf("expected NOT_CONNECTED for offline WakeAudioRoute, got %v", err)
	}

	// 6. Reconnect with empty DeviceID falls back to persisted LastDeviceID ("bt-mate90").
	stReconn, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{})
	if err != nil || !stReconn.Connected || stReconn.DeviceID != "bt-mate90" {
		t.Fatalf("Connect() fallback to LastDeviceID failed: (%+v, %v)", stReconn, err)
	}

	// 7. App.Close() tears down the active session cleanly.
	app.BluetoothAudio.mu.RLock()
	sessBeforeClose := app.BluetoothAudio.session.(*ts3mock.FakeSession)
	app.BluetoothAudio.mu.RUnlock()
	if err := app.Close(); err != nil {
		t.Fatalf("App.Close() failed: %v", err)
	}
	if !sessBeforeClose.IsClosed() {
		t.Fatal("expected App.Close() to close active Bluetooth audio session")
	}
}

func TestBluetoothAudioServiceNonFatalRouteWarningAndConfig(t *testing.T) {
	fb := ts3mock.NewFakeBackend(
		btaudio.Device{ID: "bt-1", Name: "Pixel 9", IsEnabled: true},
	)
	fb.SetWakeErr(btaudio.ErrRouteBounceSkipped)

	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx := context.Background()

	// Non-fatal ErrRouteBounceSkipped must NOT fail Connect(), only set RouteWarning.
	st, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{DeviceID: "bt-1"})
	if err != nil {
		t.Fatalf("Connect() should succeed when route wake-up is skipped, got err: %v", err)
	}
	if !st.Connected || st.RouteWarning == "" {
		t.Fatalf("expected Connected=true with non-empty RouteWarning, got %+v", st)
	}

	// Manual WakeAudioRoute returns Skipped=true with nil error on ErrRouteBounceSkipped.
	wakeResp, err := app.BluetoothAudio.WakeAudioRoute(ctx, WakeBluetoothAudioRouteReq{})
	if err != nil || wakeResp.Woken || !wakeResp.Skipped || wakeResp.Warning == "" {
		t.Fatalf("expected non-fatal skipped response, got (%+v, %v)", wakeResp, err)
	}

	// UpdateConfig validates and persists preferences.
	autoConn := true
	autoWake := false
	mode := "global"
	delay := 400
	cfg, err := app.BluetoothAudio.UpdateConfig(ctx, UpdateBluetoothAudioConfigReq{
		AutoConnect:   &autoConn,
		AutoWakeRoute: &autoWake,
		WakeRouteMode: &mode,
		WakeDelayMs:   &delay,
	})
	if err != nil {
		t.Fatalf("UpdateConfig() failed: %v", err)
	}
	if !cfg.AutoConnect || cfg.AutoWakeRoute || cfg.WakeRouteMode != "global" || cfg.WakeDelayMs != 400 {
		t.Fatalf("unexpected updated config: %+v", cfg)
	}

	badMode := "bogus"
	if _, err := app.BluetoothAudio.UpdateConfig(ctx, UpdateBluetoothAudioConfigReq{WakeRouteMode: &badMode}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for bogus WakeRouteMode, got %v", err)
	}
}

func TestBluetoothAudioServiceUnsupportedAndHeadsetConflict(t *testing.T) {
	fb := ts3mock.NewFakeBackend()
	fb.SetUnsupported(true)

	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		DeviceManager:         fakeBTHeadsetDeviceManager{},
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx := context.Background()
	if _, err := app.BluetoothAudio.ListDevices(ctx, ListBluetoothAudioDevicesReq{}); CodeOf(err) != ErrCodeBluetoothUnavailable {
		t.Fatalf("expected BLUETOOTH_UNAVAILABLE on unsupported host, got %v", err)
	}
	st, err := app.BluetoothAudio.GetStatus(ctx, GetBluetoothAudioStatusReq{})
	if err != nil {
		t.Fatalf("GetStatus() failed: %v", err)
	}
	if st.Supported {
		t.Fatal("expected Supported=false")
	}
	if !st.BluetoothHeadsetConflict {
		t.Fatal("expected BluetoothHeadsetConflict=true when default playback is AirPods Bluetooth headset")
	}
}

type fakeBTHeadsetDeviceManager struct{}

// An implementation without Windows route controls, such as BlueZ.
type systemRoutedBT struct{ btaudio.Backend }

func TestBluetoothAudioSystemRouting(t *testing.T) {
	fake := ts3mock.NewFakeBackend(btaudio.Device{ID: "phone", Name: "Phone", IsEnabled: true})
	defer fake.Close()
	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		BluetoothAudioBackend: systemRoutedBT{fake},
		DeviceManager:         fakeBTHeadsetDeviceManager{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s := app.BluetoothAudio
	got, err := s.Connect(t.Context(), ConnectBluetoothAudioReq{DeviceID: "phone"})
	if err != nil || !got.Connected || !got.Supported || got.SupportsRouteWake ||
		got.RouteWarning != "" || got.BluetoothHeadsetConflict {
		t.Fatalf("status %+v, err %v", got, err)
	}
	wake, err := s.WakeAudioRoute(t.Context(), WakeBluetoothAudioRouteReq{Mode: "global"})
	if err != nil || !wake.Skipped || wake.Woken || fake.WakeCalls() != 0 {
		t.Fatalf("system route modified: %+v, err %v", wake, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if status, err := s.Disconnect(cancelled, DisconnectBluetoothAudioReq{}); CodeOf(err) != ErrCodeCanceled || !status.Connected {
		t.Fatalf("cancelled operation changed state: %+v, err %v", status, err)
	}
}

func (fakeBTHeadsetDeviceManager) ListCaptureDevices() ([]audio.DeviceInfo, error)  { return nil, nil }
func (fakeBTHeadsetDeviceManager) ListPlaybackDevices() ([]audio.DeviceInfo, error) { return nil, nil }
func (fakeBTHeadsetDeviceManager) DefaultCaptureDevice() (audio.DeviceInfo, error) {
	return audio.DeviceInfo{}, audio.ErrNoDefaultDevice
}
func (fakeBTHeadsetDeviceManager) DefaultPlaybackDevice() (audio.DeviceInfo, error) {
	return audio.DeviceInfo{ID: "bt-out", Name: "Headphones (AirPods Pro Stereo Bluetooth)", Kind: audio.DeviceKindPlayback, IsDefault: true}, nil
}
func (fakeBTHeadsetDeviceManager) OpenCapture(audio.StreamConfig) (audio.CaptureStream, error) {
	return nil, audio.ErrUnsupportedPlatform
}
func (fakeBTHeadsetDeviceManager) OpenPlayback(audio.StreamConfig) (audio.PlaybackStream, error) {
	return nil, audio.ErrUnsupportedPlatform
}
func (fakeBTHeadsetDeviceManager) Close() error { return nil }
