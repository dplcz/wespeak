//go:build !android

package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestHotkeyRecording(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	st := store.NewAppStore(app)
	defer st.Shutdown()
	st.ActivePage = store.PageSettings
	st.DefaultSession.State = service.ConnectionStateConnected
	st.Voice.InputMuted = true
	st.Voice.CaptureMode = service.CaptureModePTT
	hk := &st.Settings.Hotkeys
	st.Prefs.ShowWindowHotkey, st.Prefs.ToggleAwayHotkey = "F1", "F2"
	hk.ToggleInputMute, hk.ToggleOutputMute = "F3", "F4"
	hk.PushToTalk, hk.Whisper = "F5", "F6"
	view := ui.NewTester(func() { AppView(st) }, 1200, 2200)
	view.SetWindowActive(true)
	view.Frame()
	if err := view.Click("快捷键"); err != nil {
		t.Fatalf("expand 快捷键: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if err := view.Click("全局快捷切换"); err != nil {
		t.Fatalf("expand 全局快捷切换: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	begin := func(t *testing.T, label, action string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		if st.RecordingHotkey != action {
			t.Fatalf("clicked %q, recording %q, want %q", label, st.RecordingHotkey, action)
		}
	}
	for _, tc := range []struct {
		action string
		value  *string
		mods   ui.Modifiers
		key    ui.Key
		want   string
	}{
		{"show", &st.Prefs.ShowWindowHotkey, ui.Cmd | ui.Alt, ui.KeyY, "CmdOrCtrl+Alt+Y"},
		{"away", &st.Prefs.ToggleAwayHotkey, ui.Alt, ui.KeyEnter, "Alt+Enter"},
		{"mute", &hk.ToggleInputMute, ui.Cmd, ui.KeyBackslash, "CmdOrCtrl+\\"},
		{"deafen", &hk.ToggleOutputMute, 0, ui.KeyF8, "F8"},
		{"ptt", &hk.PushToTalk, 0, ui.KeyEnter, "Enter"},
		{"whisper", &hk.Whisper, 0, ui.KeyBackslash, "\\"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			begin(t, *tc.value, tc.action)
			if tc.action == "ptt" || tc.action == "whisper" {
				view.KeyPress(0, tc.key)
				view.Frame()
				if st.PTTPressed || st.WhisperPressed {
					t.Fatal("recording activated a voice key")
				}
				view.KeyUp(0, tc.key)
				view.Frame()
				view.KeyPress(0, tc.key)
				view.Frame()
				if st.PTTPressed != (tc.action == "ptt") || st.WhisperPressed != (tc.action == "whisper") {
					t.Errorf("fresh %s press did not activate its binding", tc.action)
				}
				view.KeyUp(0, tc.key)
				view.Frame()
				if st.PTTPressed || st.WhisperPressed {
					t.Error("release left a voice key active")
				}
			} else {
				view.Key(tc.mods, tc.key)
				view.Frame()
			}
			if st.RecordingHotkey != "" || *tc.value != tc.want || !view.HasText(tc.want) {
				t.Fatalf("%s recorded %q, want %q (recording=%q)", tc.action, *tc.value, tc.want, st.RecordingHotkey)
			}
		})
	}
	t.Run("record only new presses", func(t *testing.T) {
		before := st.Prefs.ShowWindowHotkey
		view.KeyPress(0, ui.KeyF9)
		begin(t, before, "show")
		view.KeyUp(0, ui.KeyF9)
		view.KeyRepeat(ui.Cmd, ui.KeyG)
		view.Key(0, ui.KeyF)
		view.Key(0, ui.KeySpace)
		if st.RecordingHotkey != "show" {
			t.Fatalf("recording unexpectedly quit with %q", st.Prefs.ShowWindowHotkey)
		}
		view.Key(0, ui.KeyEscape)
		if st.RecordingHotkey != "" || st.Prefs.ShowWindowHotkey != before {
			t.Fatal("escape failed to cancel")
		}
	})
	t.Run("app shortcut", func(t *testing.T) {
		begin(t, st.Prefs.ShowWindowHotkey, "show")
		view.Key(ui.Cmd, ui.KeyK)
		if st.Palette.Open.Peek() || st.Prefs.ShowWindowHotkey != "CmdOrCtrl+K" {
			t.Fatal("application shortcut intercepted the recording")
		}
	})
	t.Run("audio settings", func(t *testing.T) {
		begin(t, hk.ToggleInputMute, "mute")
		st.ActivePage = store.PageAudio
		st.Bump()
		view.Frame()
		if st.RecordingHotkey != "" {
			t.Fatal("recording outlived its settings button")
		}
		begin(t, hk.PushToTalk, "ptt")
		view.Key(0, ui.KeyBackslash)
		if err := view.Click("悄悄话设置"); err != nil {
			t.Fatalf("expand whisper section: %v", err)
		}
		advanceFrames(view, 300*time.Millisecond)
		begin(t, "设置快捷键", "whisper")
		view.Key(0, ui.KeyEnter)
		if hk.PushToTalk != "\\" || hk.Whisper != "Enter" {
			t.Fatalf("audio settings PTT=%q, whisper=%q", hk.PushToTalk, hk.Whisper)
		}
		begin(t, "设置快捷键", "whisper")
		view.SetWindowActive(false)
		view.Frame()
		if st.RecordingHotkey != "" {
			t.Fatal("recording should stop on blur")
		}
	})
}

// Each action must accept either key without a modifier. Start from different
// labels so a previous binding cannot make the next click pass by accident.
func TestStandaloneGlobalHotkeys(t *testing.T) {
	for _, tc := range []struct {
		kind string
		key  ui.Key
		want string
	}{
		{"show", ui.KeyEnter, "Enter"}, {"show", ui.KeyBackslash, "\\"},
		{"away", ui.KeyEnter, "Enter"}, {"away", ui.KeyBackslash, "\\"},
		{"mute", ui.KeyEnter, "Enter"}, {"mute", ui.KeyBackslash, "\\"},
		{"deafen", ui.KeyEnter, "Enter"}, {"deafen", ui.KeyBackslash, "\\"},
	} {
		t.Run(tc.kind+"/"+tc.want, func(t *testing.T) {
			app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			st := store.NewAppStore(app)
			defer st.Shutdown()
			st.ActivePage = store.PageSettings
			st.Prefs.ShowWindowHotkey, st.Prefs.ToggleAwayHotkey = "F1", "F2"
			st.Settings.Hotkeys.ToggleInputMute, st.Settings.Hotkeys.ToggleOutputMute = "F3", "F4"
			var registered string
			st.BindGlobalHotkey = func(kind, key string) bool {
				if kind == tc.kind {
					registered = key
				}
				return true
			}
			view := ui.NewTester(func() { AppView(st) }, 1200, 2200)
			view.SetWindowActive(true)
			view.Frame()
			if err := view.Click("快捷键"); err != nil {
				t.Fatalf("expand 快捷键: %v", err)
			}
			advanceFrames(view, 300*time.Millisecond)
			if err := view.Click("全局快捷切换"); err != nil {
				t.Fatalf("expand 全局快捷切换: %v", err)
			}
			advanceFrames(view, 300*time.Millisecond)
			label := map[string]string{"show": "F1", "away": "F2", "mute": "F3", "deafen": "F4"}[tc.kind]
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			if st.RecordingHotkey != tc.kind {
				t.Fatalf("recording %q, want %q", st.RecordingHotkey, tc.kind)
			}
			view.Key(0, tc.key)
			view.Frame()
			if registered != tc.want || st.RecordingHotkey != "" || !view.HasText(tc.want) {
				t.Fatalf("unmodified %q: registered=%q, still recording=%q", tc.want, registered, st.RecordingHotkey)
			}
			st.WaitPrefs()
			cfg, err := app.Connection.GetSettings(t.Context(), service.GetSettingsReq{})
			if err != nil {
				t.Fatal(err)
			}
			prefs := store.LoadGUIPrefs(app.ConfigDir())
			saved := map[string]string{
				"show": prefs.ShowWindowHotkey, "away": prefs.ToggleAwayHotkey,
				"mute": cfg.Settings.Hotkeys.ToggleInputMute, "deafen": cfg.Settings.Hotkeys.ToggleOutputMute,
			}
			if saved[tc.kind] != tc.want {
				t.Fatalf("on disk: %q, want %q", saved[tc.kind], tc.want)
			}
		})
	}
}
