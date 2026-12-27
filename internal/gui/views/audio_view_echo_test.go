package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestAudioViewEchoCancellation(t *testing.T) {
	dir := t.TempDir()
	// Reopen the same settings directory between a wide desktop layout and
	// a narrow window. Only the OS capability, not the width, gates AEC.
	run := func(width int, before bool) {
		t.Helper()
		app, err := service.NewApp(service.AppOptions{ConfigDir: dir, DeviceManager: ts3mock.NewAudioDeviceManager()})
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close()
		st := store.NewAppStore(app)
		defer st.WaitPrefs()
		posted := make(chan func(), 8)
		st.Dispatch = func(f func()) { posted <- f }
		st.Bootstrap()
		st.PhoneMode = width < 640
		const height = 700
		view := ui.NewTester(func() { AudioView(st) }, float32(width), height)
		view.Frame()
		const label = "回声消除开关"
		hide := func() {
			t.Helper()
			if _, ok := view.Find(label); ok {
				t.Fatal("software AEC shown on unsupported platform")
			}
			if _, ok := view.Find("回声消除"); ok {
				t.Fatal("orphaned title on unsupported platform")
			}
		}
		expandProcessing := func() {
			t.Helper()
			if secBox, ok := view.Find("声音处理"); ok && secBox.Y+secBox.H >= height {
				view.Scroll(ui.Point{X: float32(width) / 2, Y: height / 2}, 0, secBox.Y-height/2)
				view.Frame()
			}
			if err := view.Click("声音处理"); err != nil {
				t.Fatalf("width %d: expand 声音处理: %v", width, err)
			}
			advanceFrames(view, 300*time.Millisecond)
		}
		if !st.Voice.EchoCancellationSupported {
			hide()
			expandProcessing()
			hide()
			return
		}
		if st.Voice.EchoCancellation != before || st.Settings.Audio.EchoCancellation != before {
			t.Fatalf("width %d: expected %v after bootstrap", width, before)
		}
		expandProcessing()
		box, ok := view.Find(label)
		if !ok {
			t.Fatal("missing switch")
		}
		if box.Y+box.H >= height {
			view.Scroll(ui.Point{X: float32(width) / 2, Y: height / 2}, 0, box.Y-height/2)
			view.Frame()
		}
		if box, ok = view.Find(label); !ok || box.W <= 0 || box.X < 0 || box.X+box.W > float32(width) || box.Y < 0 || box.Y+box.H > height {
			t.Fatalf("width %d: switch outside viewport %+v", width, box)
		}
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		if !st.EchoCancellationSaving {
			t.Fatal("no settings write started")
		}
		deadline := time.After(3 * time.Second)
		for st.EchoCancellationSaving {
			select {
			case f := <-posted:
				f()
			case <-deadline:
				t.Fatal("settings write timed out")
			}
		}
		view.Frame()
		loaded, err := app.Connection.GetSettings(t.Context(), service.GetSettingsReq{})
		if err != nil || st.Voice.EchoCancellation == before || st.Settings.Audio.EchoCancellation == before || loaded.Settings.Audio.EchoCancellation == before {
			t.Fatalf("width %d: toggle did not reach voice settings and disk: %v", width, err)
		}

		st.Voice.EchoCancellationSupported = false
		st.Bump()
		view.Frame()
		hide()
	}
	run(1000, false)
	run(360, true)
}
