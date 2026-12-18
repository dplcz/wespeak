package store

import (
	"sync"
	"testing"
	"time"

	"ts3client/service"
	"ts3client/voice/btaudio"
)

func TestBluetoothAudioStoreRefreshConnectWakeDisconnectAndEvents(t *testing.T) {
	fb := btaudio.NewFakeBackend(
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

	// 1. Refresh populates paired devices and selects the first one.
	uiMu.Lock()
	st.RefreshBluetoothAudio()
	uiMu.Unlock()

	waitUntil("devices refreshed", func() bool {
		return !st.BluetoothAudio.LoadingDevices &&
			st.BluetoothAudio.Supported &&
			len(st.BluetoothAudio.Devices) == 2 &&
			st.BluetoothAudio.SelectedDeviceID == "bt-mate90"
	})

	// 2. Connect establishes session and updates UI state.
	uiMu.Lock()
	st.ConnectBluetoothAudio("bt-mate90")
	uiMu.Unlock()

	waitUntil("bluetooth audio connected", func() bool {
		return st.BluetoothAudio.State == BTAudioStateConnected &&
			st.BluetoothAudio.DeviceID == "bt-mate90" &&
			st.BluetoothAudio.DeviceName == "Mate 90 Pro Max"
	})

	// 3. Manual wake route ("无声修复") invokes backend WakeAudioRoute.
	uiMu.Lock()
	st.WakeBluetoothAudioRoute()
	uiMu.Unlock()

	waitUntil("manual wake completed", func() bool {
		return !st.BluetoothAudio.WakeRouteRunning && fb.WakeCalls() >= 2
	})

	// 4. Toggle auto wake route preference persists via service.
	uiMu.Lock()
	st.SetBluetoothAutoWakeRoute(false)
	uiMu.Unlock()

	waitUntil("auto wake config persisted", func() bool {
		return !st.BluetoothAudio.Config.AutoWakeRoute
	})

	// 5. ApplyEvent updates state and marks tray dirty.
	uiMu.Lock()
	beforeTray := trayDirtyCount
	st.ApplyEvent(service.Event{
		Name: service.EventBluetoothAudioStateChanged,
		Payload: service.BluetoothAudioStateChangedEvent{
			State:                    BTAudioStateConnected,
			DeviceID:                 "bt-mate90",
			DeviceName:               "Mate 90 Pro Max",
			BluetoothHeadsetConflict: true,
			Notice:                   "test notice",
		},
	})
	conflict := st.BluetoothAudio.HeadsetConflict
	notice := st.BluetoothAudio.Notice
	afterTray := trayDirtyCount
	uiMu.Unlock()

	if !conflict || notice != "test notice" || afterTray <= beforeTray {
		t.Fatalf("ApplyEvent did not update BluetoothAudio state/tray: conflict=%v notice=%q tray=%d->%d",
			conflict, notice, beforeTray, afterTray)
	}

	// 6. Disconnect tears down cleanly.
	uiMu.Lock()
	st.DisconnectBluetoothAudio()
	uiMu.Unlock()

	waitUntil("bluetooth audio disconnected", func() bool {
		return st.BluetoothAudio.State == BTAudioStateDisconnected
	})
}
