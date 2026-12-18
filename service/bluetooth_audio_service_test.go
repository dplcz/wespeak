package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/voice/audio"
	"ts3client/voice/btaudio"
)

func TestBluetoothAudioServiceConnectWakeDisconnectAndEvents(t *testing.T) {
	fb := btaudio.NewFakeBackend(
		btaudio.Device{ID: "bt-mate90", Name: "Mate 90 Pro Max", IsEnabled: true},
		btaudio.Device{ID: "bt-iphone", Name: "iPhone 16", IsEnabled: true},
	)
	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Close()

	evCh, unsub := app.Subscribe(32)
	defer unsub()

	ctx := context.Background()

	// 1. ListDevices returns paired devices.
	listResp, err := app.BluetoothAudio.ListDevices(ctx, ListBluetoothAudioDevicesReq{})
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if !listResp.Supported || len(listResp.Devices) != 2 || listResp.Devices[0].Name != "Mate 90 Pro Max" {
		t.Fatalf("unexpected ListDevices response: %+v", listResp)
	}

	// 2. Connect establishes session, runs automatic route wake-up, and persists last device.
	st, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{
		DeviceID: "bt-mate90",
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !st.Supported || st.State != btStateConnected || st.DeviceID != "bt-mate90" || st.DeviceName != "Mate 90 Pro Max" {
		t.Fatalf("unexpected status after Connect: %+v", st)
	}
	if fb.WakeCalls() != 1 {
		t.Fatalf("expected 1 automatic WakeAudioRoute call, got %d", fb.WakeCalls())
	}

	cfg, err := app.BluetoothAudio.GetConfig(ctx, GetBluetoothAudioConfigReq{})
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if cfg.LastDeviceID != "bt-mate90" || cfg.LastDeviceName != "Mate 90 Pro Max" {
		t.Fatalf("expected last device persisted, got %+v", cfg)
	}

	// 3. Manual WakeAudioRoute ("无声修复") succeeds and returns matched session metadata.
	wakeResp, err := app.BluetoothAudio.WakeAudioRoute(ctx, WakeBluetoothAudioRouteReq{})
	if err != nil {
		t.Fatalf("WakeAudioRoute: %v", err)
	}
	if !wakeResp.Woken || wakeResp.Skipped || wakeResp.Mode != "session" || wakeResp.MatchedPID == 0 {
		t.Fatalf("unexpected WakeAudioRoute response: %+v", wakeResp)
	}
	if fb.WakeCalls() != 2 {
		t.Fatalf("expected 2 WakeAudioRoute calls total, got %d", fb.WakeCalls())
	}

	// 4. Disconnect tears down session and is idempotent.
	st2, err := app.BluetoothAudio.Disconnect(ctx, DisconnectBluetoothAudioReq{})
	if err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if st2.State != btStateDisconnected {
		t.Fatalf("expected disconnected state, got %+v", st2)
	}
	if _, err := app.BluetoothAudio.Disconnect(ctx, DisconnectBluetoothAudioReq{}); err != nil {
		t.Fatalf("second Disconnect should be idempotent, got %v", err)
	}

	// 5. Verify state change events were published on the event bus.
	var states []string
	deadline := time.After(500 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-evCh:
			if ev.Name == EventBluetoothAudioStateChanged {
				if p, ok := ev.Payload.(BluetoothAudioStateChangedEvent); ok {
					states = append(states, p.State)
					if p.State == btStateDisconnected {
						break drain
					}
				}
			}
		case <-deadline:
			break drain
		}
	}
	if len(states) < 3 || states[0] != btStateConnecting || states[len(states)-1] != btStateDisconnected {
		t.Fatalf("unexpected BluetoothAudio state event sequence: %v", states)
	}
}

func TestBluetoothAudioServiceNonFatalRouteBounceSkipped(t *testing.T) {
	fb := btaudio.NewFakeBackend(btaudio.Device{ID: "bt-1", Name: "Phone", IsEnabled: true})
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
	st, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{DeviceID: "bt-1"})
	if err != nil {
		t.Fatalf("Connect must succeed even when route bounce is skipped, got %v", err)
	}
	if st.State != btStateConnected || st.Notice == "" {
		t.Fatalf("expected connected state with non-fatal notice, got %+v", st)
	}

	wakeResp, err := app.BluetoothAudio.WakeAudioRoute(ctx, WakeBluetoothAudioRouteReq{})
	if err != nil {
		t.Fatalf("manual WakeAudioRoute should return Skipped=true rather than error, got %v", err)
	}
	if wakeResp.Woken || !wakeResp.Skipped || wakeResp.Notice == "" {
		t.Fatalf("unexpected skipped WakeAudioRoute response: %+v", wakeResp)
	}
}

func TestBluetoothAudioServiceRemoteStatePollingAndAppClose(t *testing.T) {
	fb := btaudio.NewFakeBackend(btaudio.Device{ID: "bt-1", Name: "Phone", IsEnabled: true})
	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.BluetoothAudio.pollInterval = 20 * time.Millisecond

	evCh, unsub := app.Subscribe(32)
	defer unsub()

	ctx := context.Background()
	if _, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{DeviceID: "bt-1"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	app.BluetoothAudio.mu.Lock()
	fakeSess := app.BluetoothAudio.session.(*btaudio.FakeSession)
	app.BluetoothAudio.mu.Unlock()

	// Simulate remote phone disconnecting A2DP.
	fakeSess.SetState(btaudio.StateClosed)

	deadline := time.After(time.Second)
	sawRemoteDisconnect := false
	for !sawRemoteDisconnect {
		select {
		case ev := <-evCh:
			if ev.Name == EventBluetoothAudioStateChanged {
				if p, ok := ev.Payload.(BluetoothAudioStateChangedEvent); ok && p.State == btStateDisconnected {
					sawRemoteDisconnect = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for polled remote disconnect event")
		}
	}

	// App.Close() must cleanly close the underlying session.
	if err := app.Close(); err != nil {
		t.Fatalf("App.Close: %v", err)
	}
	if !fakeSess.IsClosed() {
		t.Fatal("expected App.Close() to close active Bluetooth audio session")
	}
}

func TestBluetoothAudioServiceConfigErrorsAndHeadsetConflict(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	mockAudio.SetDevices(
		[]audio.DeviceInfo{{ID: "mic-1", Name: "USB Mic", Kind: audio.DeviceKindCapture, IsDefault: true}},
		[]audio.DeviceInfo{{ID: "bt-spk", Name: "Sony WH-1000XM5 Bluetooth Stereo", Kind: audio.DeviceKindPlayback, IsDefault: true}},
	)
	fb := btaudio.NewFakeBackend(btaudio.Device{ID: "bt-1", Name: "Phone", IsEnabled: true})

	app, err := NewApp(AppOptions{
		ConfigDir:             t.TempDir(),
		DeviceManager:         mockAudio,
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx := context.Background()

	// Bluetooth headset conflict should be flagged when default playback device is a BT headset.
	st, err := app.BluetoothAudio.Status(ctx, BluetoothAudioStatusReq{})
	if err != nil {
		t.Fatal(err)
	}
	if !st.BluetoothHeadsetConflict {
		t.Fatal("expected BluetoothHeadsetConflict=true for Bluetooth playback headset")
	}

	// UpdateConfig persists changes and rejects invalid arguments.
	autoConn := true
	autoWake := false
	mode := "global"
	delayMs := 350
	cfg, err := app.BluetoothAudio.UpdateConfig(ctx, UpdateBluetoothAudioConfigReq{
		AutoConnect:   &autoConn,
		AutoWakeRoute: &autoWake,
		WakeRouteMode: &mode,
		WakeDelayMs:   &delayMs,
	})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if !cfg.AutoConnect || cfg.AutoWakeRoute || cfg.WakeRouteMode != "global" || cfg.WakeDelayMs != 350 {
		t.Fatalf("unexpected updated config: %+v", cfg)
	}

	badMode := "invalid"
	if _, err := app.BluetoothAudio.UpdateConfig(ctx, UpdateBluetoothAudioConfigReq{WakeRouteMode: &badMode}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected ErrCodeInvalidArgument for bad mode, got %q (%v)", CodeOf(err), err)
	}

	// WakeAudioRoute while disconnected returns ErrCodeNotConnected.
	if _, err := app.BluetoothAudio.WakeAudioRoute(ctx, WakeBluetoothAudioRouteReq{}); CodeOf(err) != ErrCodeNotConnected {
		t.Fatalf("expected ErrCodeNotConnected when waking without session, got %q (%v)", CodeOf(err), err)
	}

	// Unsupported platform behavior.
	fb.SetUnsupported(true)
	listResp, err := app.BluetoothAudio.ListDevices(ctx, ListBluetoothAudioDevicesReq{})
	if err != nil || listResp.Supported || len(listResp.Devices) != 0 {
		t.Fatalf("expected graceful Supported=false on unsupported host, got (%+v, %v)", listResp, err)
	}
	if _, err := app.BluetoothAudio.Connect(ctx, ConnectBluetoothAudioReq{DeviceID: "bt-1"}); CodeOf(err) != ErrCodeBluetoothUnavailable || !errors.Is(err, btaudio.ErrUnsupported) {
		t.Fatalf("expected ErrCodeBluetoothUnavailable, got %q (%v)", CodeOf(err), err)
	}
}
