package store

import (
	"context"
	"sync"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
	"ts3client/voice/btaudio"
)

func TestBluetoothAudioStoreActionsAndEventBridge(t *testing.T) {
	fb := ts3mock.NewFakeBackend(
		btaudio.Device{ID: "bt-mate90", Name: "Mate 90 Pro Max", IsEnabled: true},
		btaudio.Device{ID: "bt-iphone", Name: "iPhone 16", IsEnabled: true},
	)
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:             t.TempDir(),
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	trayDirtyCount := 0
	st := NewAppStore(app)
	defer st.WaitPrefs()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.OnTrayDirty = func() {
		trayDirtyCount++
	}

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	// 1. RefreshBluetoothAudio loads paired devices and selects first device.
	uiMu.Lock()
	st.RefreshBluetoothAudio()
	uiMu.Unlock()

	waitUntil("devices loaded and first phone selected", func() bool {
		return st.BluetoothAudio.Loaded &&
			st.BluetoothAudio.Supported &&
			len(st.BluetoothAudio.Devices) == 2 &&
			st.BluetoothAudio.SelectedDeviceID == "bt-mate90"
	})

	// 2. ConnectBluetoothAudio connects and persists last device.
	uiMu.Lock()
	st.ConnectBluetoothAudio("bt-mate90")
	uiMu.Unlock()

	waitUntil("connected to Mate 90 Pro Max", func() bool {
		return !st.BluetoothAudio.Busy &&
			st.BluetoothAudio.State == BTAudioStateConnected &&
			st.BluetoothAudio.DeviceID == "bt-mate90" &&
			st.BluetoothAudio.ActiveDisplayName() == "Mate 90 Pro Max"
	})

	// 3. Manual WakeBluetoothAudioRoute runs and clears WakeRouteRunning.
	uiMu.Lock()
	st.WakeBluetoothAudioRoute()
	uiMu.Unlock()

	waitUntil("manual wake route completed", func() bool {
		return !st.BluetoothAudio.WakeRouteRunning && fb.WakeCalls() >= 2
	})

	// 4. Toggle auto-wake preference persists to service config.
	uiMu.Lock()
	st.SetBluetoothAudioAutoWake(false)
	uiMu.Unlock()

	waitUntil("auto-wake config updated to false", func() bool {
		if st.BluetoothAudio.Config.AutoWakeRoute {
			return false
		}
		dto, err := app.BluetoothAudio.GetStatus(context.Background(), service.GetBluetoothAudioStatusReq{})
		return err == nil && !dto.Config.AutoWakeRoute
	})

	// 5. ApplyEvent handles EventBluetoothAudioStateChanged and marks tray dirty.
	uiMu.Lock()
	beforeTray := trayDirtyCount
	st.ApplyEvent(service.Event{
		Name: service.EventBluetoothAudioStateChanged,
		Payload: service.BluetoothAudioStateChangedEvent{
			Status: service.BluetoothAudioStatusDTO{
				Supported:                true,
				State:                    BTAudioStateConnected,
				Connected:                true,
				DeviceID:                 "bt-mate90",
				DeviceName:               "Mate 90 Pro Max",
				BluetoothHeadsetConflict: true,
				RouteWarning:             "test notice",
			},
		},
	})
	conflict := st.BluetoothAudio.BluetoothHeadsetConflict
	notice := st.BluetoothAudio.Notice
	afterTray := trayDirtyCount
	uiMu.Unlock()

	if !conflict || notice != "test notice" || afterTray <= beforeTray {
		t.Fatalf("ApplyEvent did not update BluetoothAudio state/tray: conflict=%v notice=%q tray=%d->%d",
			conflict, notice, beforeTray, afterTray)
	}

	// 6. ToggleBluetoothAudio disconnects when currently connected.
	uiMu.Lock()
	st.ToggleBluetoothAudio()
	uiMu.Unlock()

	waitUntil("disconnected via ToggleBluetoothAudio", func() bool {
		return !st.BluetoothAudio.Busy && st.BluetoothAudio.State == BTAudioStateDisconnected
	})
}
