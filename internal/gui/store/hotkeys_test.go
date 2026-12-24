package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
	"ts3client/storage"
)

func newHotkeyStore(t *testing.T) (*AppStore, func()) {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(),
		BluetoothAudioBackend: ts3mock.NewFakeBackend(),
	})
	if err != nil {
		t.Fatal(err)
	}
	st := NewAppStore(app)
	t.Cleanup(func() {
		st.Shutdown()
		app.Close()
	})
	st.Prefs.EnableSoundEffects = false
	posted := make(chan func(), 16)
	st.Dispatch = func(f func()) { posted <- f }
	return st, func() {
		t.Helper()
		select {
		case f := <-posted:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("missing hotkey callback")
		}
	}
}

func TestHotkeySavePreservesNewerEdits(t *testing.T) {
	st, step := newHotkeyStore(t)
	st.SetHotkey("mute", "CmdOrCtrl+\\")
	st.Settings.Audio.MasterVolume = 0.37
	step()
	if st.Settings.Audio.MasterVolume != 0.37 {
		t.Errorf("a completed hotkey write overwrote a newer volume setting")
	}
	st.SetHotkey("mute", "Alt+Enter")
	st.SetHotkey("mute", "")
	step()
	if got := st.Settings.Hotkeys.ToggleInputMute; got != "" {
		t.Errorf("a completed hotkey write undid a newer clear: %q", got)
	}
	step()
	cfg, err := st.App.Connection.GetSettings(t.Context(), service.GetSettingsReq{})
	if err != nil || cfg.Settings.Hotkeys.ToggleInputMute != "" {
		t.Errorf("cleared shortcut did not persist: %+v, %v", cfg.Settings.Hotkeys, err)
	}
}

func TestHotkeyWriteFailureRestoresKey(t *testing.T) {
	st, step := newHotkeyStore(t)
	st.SetHotkey("deafen", "Alt+Enter")
	step()
	if err := os.WriteFile(filepath.Join(st.App.ConfigDir(), storage.SettingsFileName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	st.PendingToasts = nil
	st.SetHotkey("deafen", "")
	step()
	if got := st.Settings.Hotkeys.ToggleOutputMute; got != "Alt+Enter" {
		t.Errorf("failed clear lost previously saved binding: %q", got)
	}
	if len(st.PendingToasts) != 1 || st.PendingToasts[0].Type != "error" {
		t.Errorf("failed clear reported %+v", st.PendingToasts)
	}
}

func TestHotkeyRepeatedWriteFailureRestoresLastSavedBinding(t *testing.T) {
	st, step := newHotkeyStore(t)
	active := ""
	st.BindGlobalHotkey = func(kind, acc string) bool {
		active = acc
		return true
	}
	st.SetHotkey("show", "Alt+Enter")
	step()
	if err := os.Mkdir(filepath.Join(st.App.ConfigDir(), prefsFileName+".tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	st.PendingToasts = nil
	st.SetHotkey("show", "CmdOrCtrl+\\")
	st.SetHotkey("show", "")
	step()
	step()
	saved := LoadGUIPrefs(st.App.ConfigDir()).ShowWindowHotkey
	if saved != "Alt+Enter" || active != saved || st.Prefs.ShowWindowHotkey != saved {
		t.Fatalf("saved %q, active %q, shown %q", saved, active, st.Prefs.ShowWindowHotkey)
	}
	if len(st.PendingToasts) != 1 || st.PendingToasts[0].Type != "error" {
		t.Fatalf("failed changes reported %+v", st.PendingToasts)
	}
}
