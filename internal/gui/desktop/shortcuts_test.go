package desktop

import (
	"errors"
	"testing"

	"github.com/egoist/mygo"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

type testShortcutRegistry struct {
	actions  map[string]func()
	opts     map[string]mygo.GlobalShortcutOptions
	attempts int
}

func (r *testShortcutRegistry) RegisterWith(acc string, opts mygo.GlobalShortcutOptions, fn func()) error {
	r.attempts++
	if r.actions[acc] != nil {
		return errors.New("shortcut already in use")
	}
	r.actions[acc], r.opts[acc] = fn, opts
	return nil
}

func (r *testShortcutRegistry) Unregister(acc string) {
	delete(r.actions, acc)
	delete(r.opts, acc)
}

func TestGlobalShortcutPersistenceAndConflicts(t *testing.T) {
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
	shown := 0
	registry := &testShortcutRegistry{actions: make(map[string]func()), opts: make(map[string]mygo.GlobalShortcutOptions)}
	start := func() *ShortcutController {
		sc := NewShortcutController(st, func() { shown++ })
		sc.registry = registry
		st.BindGlobalHotkey = sc.BindGlobalHotkey
		st.OnHotkeysDirty = sc.Sync
		sc.Sync()
		return sc
	}
	const show = "\\"
	const mute = "Enter"
	sc := start()
	st.SetHotkey("show", show)
	st.SetHotkey("mute", mute)
	st.SetHotkey("away", "CmdOrCtrl+\\")
	st.SetHotkey("deafen", "Alt+Enter")
	sc.Sync()
	if registry.attempts != 4 || len(registry.actions) != 4 {
		t.Fatalf("unexpected registrations: attempts=%d, active=%d", registry.attempts, len(registry.actions))
	}

	st.PendingToasts = nil
	st.SetHotkey("show", mute)
	if len(st.PendingToasts) != 1 || st.PendingToasts[0].Type != "error" || st.Prefs.ShowWindowHotkey != show {
		t.Fatalf("duplicate shortcut must fail without changing the binding: %+v %q", st.PendingToasts, st.Prefs.ShowWindowHotkey)
	}
	if registry.actions[show] == nil || registry.actions[mute] == nil {
		t.Fatal("a conflict lost an existing shortcut")
	}
	sc.Close()
	if len(registry.actions) != 0 {
		t.Fatal("shortcuts remained registered on close")
	}
	// Read both files again. Avoid Bootstrap's unrelated device refresh.
	cfg, err := app.Connection.GetSettings(t.Context(), service.GetSettingsReq{})
	if err != nil {
		t.Fatal(err)
	}
	st.Settings, st.Prefs = cfg.Settings, store.LoadGUIPrefs(app.ConfigDir())
	sc = start()
	defer sc.Close()
	if len(registry.actions) != 4 || registry.actions[show] == nil || registry.actions[mute] == nil {
		t.Fatal("saved global shortcuts failed to register on restart")
	}
	trigger := registry.actions[show]
	st.PendingToasts = nil
	st.BeginHotkeyRecording("mute")
	trigger()
	if st.RecordingHotkey != "" || len(st.PendingToasts) != 1 || st.PendingToasts[0].Type != "error" || st.Settings.Hotkeys.ToggleInputMute != mute {
		t.Fatalf("registered key intercepted while recording: %+v", st.PendingToasts)
	}
	st.SetWindowVisible(false)
	st.Dispatch = func(func()) { t.Fatal("window activation must not wait for an update") }
	trigger()
	st.Dispatch = nil
	st.BeginHotkeyRecording("ptt")
	trigger()
	st.CancelHotkeyRecording()
	st.SetHotkey("show", "")
	trigger() // pending message from the old registration
	if shown != 1 || registry.actions[show] != nil || len(registry.actions) != 3 || store.LoadGUIPrefs(app.ConfigDir()).ShowWindowHotkey != "" {
		t.Fatalf("show calls=%d, active shortcuts=%d", shown, len(registry.actions))
	}
	st.PendingToasts = nil
	registry.opts[mute].OnKeys("")
	if len(st.PendingToasts) != 1 || st.PendingToasts[0].Type != "error" || registry.actions[mute] != nil {
		t.Fatalf("desktop refusal went unnoticed: %+v", st.PendingToasts)
	}
}
