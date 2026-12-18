package views

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
	"ts3client/voice/btaudio"
)

func TestAudioViewBluetoothCardHeadlessRender(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	fb := btaudio.NewFakeBackend(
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

	render := func() {
		t.Helper()
		tester := ui.NewTester(func(c *ui.Context) {
			AudioView(c, st)
		}, 1024, 900)
		tester.Frame()
	}

	// 1. Unsupported platform state
	st.BluetoothAudio.Supported = false
	render()

	// 2. Supported, no devices yet
	st.BluetoothAudio.Supported = true
	st.BluetoothAudio.Devices = nil
	st.BluetoothAudio.State = store.BTAudioStateDisconnected
	render()

	// 3. Supported, paired device selected, connected + headset conflict warning
	st.BluetoothAudio.Devices = []service.BluetoothAudioDeviceDTO{
		{ID: "bt-1", Name: "Mate 90 Pro Max", IsEnabled: true},
	}
	st.BluetoothAudio.SelectedDeviceID = "bt-1"
	st.BluetoothAudio.DeviceID = "bt-1"
	st.BluetoothAudio.DeviceName = "Mate 90 Pro Max"
	st.BluetoothAudio.State = store.BTAudioStateConnected
	st.BluetoothAudio.BluetoothHeadsetConflict = true
	render()
}
