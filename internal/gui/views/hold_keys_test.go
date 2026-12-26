package views

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestFocusedHoldFallback(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{
		ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(),
		BluetoothAudioBackend: ts3mock.NewFakeBackend(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	st := store.NewAppStore(app)
	defer st.Shutdown()
	st.DefaultSession.State = service.ConnectionStateConnected
	st.Voice.InputMuted = true
	st.Settings.Hotkeys.PushToTalk = "V"
	st.Settings.Hotkeys.Whisper = "F4"
	st.GlobalHoldKey = func(action, k string) (string, bool) { return "", action == "whisper" && k == "F4" }
	st.WhisperPressed = true // Received from the native monitor.
	tester := ui.NewTester(func() {
		c := ui.Current()
		winActive := c.WindowActive()
		winHidden := c.WindowHidden()
		ui.WatchFunc(func() holdPollSnapshot {
			if st.Revision != nil {
				st.Revision.Get()
			}
			keys := c.KeysDown()
			active := winActive.Get()
			hidden := winHidden.Get()
			typing := ui.Untrack(c.FocusTakesText)
			pttRaw := st.Settings.Hotkeys.PushToTalk
			whisperRaw := st.Settings.Hotkeys.Whisper
			_, pttGlobal := st.HoldKeyStatus("ptt", pttRaw)
			_, whisperGlobal := st.HoldKeyStatus("whisper", whisperRaw)
			return holdPollSnapshot{
				keys:           slices.Clone(keys),
				active:         active,
				hidden:         hidden,
				visible:        st.WindowVisible,
				connected:      st.IsConnected(),
				blocked:        st.RecordingHotkey != "" || (st.WindowVisible && active && typing),
				typing:         typing,
				waitRelease:    st.WaitForKeyRelease,
				recording:      st.RecordingHotkey,
				pttRaw:         pttRaw,
				whisperRaw:     whisperRaw,
				pttGlobal:      pttGlobal,
				whisperGlobal:  whisperGlobal,
				pttPressed:     st.PTTPressed,
				whisperPressed: st.WhisperPressed,
			}
		}, func(snap, _ holdPollSnapshot) {
			st.Typing = snap.typing
			st.WindowActive = snap.active
			pollFocusedHoldKeys(st)
		}, func(a, b holdPollSnapshot) bool {
			return a.equal(b)
		})
	}, 400, 300)
	tester.SetWindowActive(true)
	tester.Frame()
	tester.KeyPress(0, ui.KeyV)
	tester.Frame()
	if !st.PTTPressed || !st.WhisperPressed {
		t.Fatal("fallback must handle V without overwriting the global F4 press")
	}
	tester.SetWindowActive(false)
	tester.Frame()
	if st.PTTPressed || !st.WhisperPressed {
		t.Fatal("blur should release only the focused binding")
	}
	st.BeginHotkeyRecording("ptt")
	st.Bump()
	if st.WhisperPressed {
		t.Fatal("recording a shortcut left the previous hold active")
	}
	tester.SetWindowActive(true)
	tester.KeyPress(0, ui.KeyV)
	tester.Frame()
	st.CancelHotkeyRecording()
	st.Bump()
	tester.Frame()
	if st.PTTPressed {
		t.Fatal("recording key activated the microphone before release")
	}
	tester.KeyUp(0, ui.KeyV)
	tester.Frame()
	tester.KeyPress(0, ui.KeyV)
	tester.Frame()
	if !st.PTTPressed {
		t.Fatal("fresh press did not activate the fallback")
	}
	st.SetWindowVisible(false)
	if st.PTTPressed {
		t.Fatal("hidden window left the microphone active")
	}
	st.SetWindowVisible(true)
	tester.Frame()
	if !st.PTTPressed {
		t.Fatal("window did not recover its focused binding")
	}
	st.GlobalHoldKey = func(string, string) (string, bool) { return "", true }
	st.Bump()
	tester.Frame()
	if st.PTTPressed {
		t.Fatal("switching to the native monitor kept a stale window press")
	}
}

func TestHoldHintUsesApprovedShortcutPerAction(t *testing.T) {
	st := &store.AppStore{}
	st.Settings.Hotkeys.PushToTalk, st.Settings.Hotkeys.Whisper = "V", "V"
	st.GlobalHoldKey = func(action, key string) (string, bool) { return "Meta+V", action == "ptt" }
	hint := holdKeyHint(st, true)
	if !strings.Contains(hint, "Meta+V") || !strings.Contains(hint, "悄悄话仅在当前窗口生效") {
		t.Fatalf("incorrect binding hint: %q", hint)
	}
}
