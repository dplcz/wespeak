package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
	"ts3client/voice/btaudio"
)

func TestAudioViewBluetoothCardHeadlessRender(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	fb := ts3mock.NewFakeBackend(
		btaudio.Device{ID: "bt-1", Name: "Mate 90 Pro Max", IsEnabled: true},
	)
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:             t.TempDir(),
		DeviceManager:         mockAudio,
		BluetoothAudioBackend: fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	st := store.NewAppStore(app)
	defer st.WaitPrefs()

	render := func(expand bool) {
		t.Helper()
		const height = 900
		tester := ui.NewTester(func() {
			AudioView(st)
		}, 1024, height)
		tester.Frame()
		if expand {
			if box, ok := tester.Find("手机蓝牙音频接收"); ok && box.Y+box.H >= height {
				tester.Scroll(ui.Point{X: 512, Y: height / 2}, 0, box.Y-height/2)
				tester.Frame()
			}
			if err := tester.Click("手机蓝牙音频接收"); err != nil {
				t.Fatalf("expand bluetooth section: %v", err)
			}
			advanceFrames(tester, 300*time.Millisecond)
			if st.BluetoothAudio.BluetoothHeadsetConflict && !tester.HasText("蓝牙耳机可能出现卡顿") {
				t.Fatalf("expected Bluetooth headset conflict warning when expanded, texts=%v", tester.Texts())
			}
		}
	}

	// 1. Unsupported platform state (collapsed & expanded)
	st.BluetoothAudio.Supported = false
	render(false)
	render(true)

	// 2. Supported, no devices yet (collapsed & expanded)
	st.BluetoothAudio.Supported = true
	st.BluetoothAudio.Devices = nil
	st.BluetoothAudio.State = store.BTAudioStateDisconnected
	render(false)
	render(true)

	// 3. Supported, paired device selected, connected + headset conflict warning (collapsed & expanded)
	st.BluetoothAudio.Devices = []service.BluetoothAudioDeviceDTO{
		{ID: "bt-1", Name: "Mate 90 Pro Max", IsEnabled: true},
	}
	st.BluetoothAudio.SelectedDeviceID = "bt-1"
	st.BluetoothAudio.DeviceID = "bt-1"
	st.BluetoothAudio.DeviceName = "Mate 90 Pro Max"
	st.BluetoothAudio.State = store.BTAudioStateConnected
	st.BluetoothAudio.BluetoothHeadsetConflict = true
	render(false)
	render(true)
}
