package desktop

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"ts3client/cmd/ts3gui/internal/store"
)

// ShortcutController manages both mygo.GlobalShortcut toggle hotkeys and pure-Go HoldKeyMonitor
// bindings (Push-To-Talk and Whisper).
type ShortcutController struct {
	mu           sync.Mutex
	store        *store.AppStore
	toggleWindow func()
	holdMonitor  HoldKeyMonitor
	registered   []string
	stopCapture  func()
}

// NewShortcutController creates a ShortcutController bound to st and a window toggle callback.
func NewShortcutController(st *store.AppStore, toggleWindow func()) *ShortcutController {
	return &ShortcutController{
		store:        st,
		toggleWindow: toggleWindow,
		holdMonitor:  NewHoldKeyMonitor(),
	}
}

func (sc *ShortcutController) GlobalHoldKey(action, raw string) (string, bool) {
	a := HoldKeyAction(action)
	if !sc.holdMonitor.Available(raw, a) {
		return "", false
	}
	return sc.holdMonitor.TriggerDescription(a), true
}

// SetRecordingKind starts or stops native hold-key capture (supporting CapsLock and mouse side buttons)
// whenever the user enters or exits recording mode for a hold-type hotkey ("ptt" or "whisper").
func (sc *ShortcutController) SetRecordingKind(kind string) {
	sc.mu.Lock()
	if sc.stopCapture != nil {
		sc.stopCapture()
		sc.stopCapture = nil
	}
	if kind != "ptt" && kind != "whisper" {
		sc.mu.Unlock()
		return
	}
	targetKind := kind
	sc.stopCapture = StartHoldKeyCapture(func(keyName string) {
		sc.store.DispatchUI(func() {
			if sc.store.RecordingHotkey != targetKind {
				return
			}
			sc.store.CancelHotkeyRecording()
			sc.store.SetHotkey(targetKind, keyName)
			sc.store.PushToast(store.ToastNotice{Title: "快捷键已设置为 " + keyName, Type: "success"})
		})
	}, func() {
		sc.store.DispatchUI(func() {
			if sc.store.RecordingHotkey == targetKind {
				sc.store.CancelHotkeyRecording()
			}
		})
	})
	sc.mu.Unlock()
}

// Sync re-registers all configured global toggle shortcuts and hold-to-talk/whisper keys.
func (sc *ShortcutController) Sync() {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	for _, acc := range sc.registered {
		mygo.GlobalShortcut.Unregister(acc)
	}
	sc.registered = nil

	register := func(raw string, fn func()) {
		acc := strings.TrimSpace(raw)
		if acc == "" || fn == nil {
			return
		}
		if err := mygo.GlobalShortcut.Register(acc, fn); err == nil {
			sc.registered = append(sc.registered, acc)
		}
	}

	hk := sc.store.Settings.Hotkeys
	register(hk.ToggleInputMute, func() {
		sc.store.DispatchUI(func() { sc.store.ToggleInputMute() })
	})
	register(hk.ToggleOutputMute, func() {
		sc.store.DispatchUI(func() { sc.store.ToggleOutputMute() })
	})
	register(sc.store.Prefs.ToggleAwayHotkey, func() {
		sc.store.DispatchUI(func() { sc.store.ToggleAway() })
	})
	register(sc.store.Prefs.ShowWindowHotkey, func() {
		if sc.toggleWindow != nil {
			mygo.RunOnMain(sc.toggleWindow)
		}
	})

	// Configure hold-down monitor for PTT & Whisper
	var holds []HoldKeyBinding
	if k := NormalizeHoldKeyName(hk.PushToTalk); k != "" {
		holds = append(holds, HoldKeyBinding{
			Action:  HoldActionPTT,
			KeyName: k,
			OnChange: func(active bool) {
				sc.dispatchHold(active, sc.store.SetPTT)
			},
		})
	}
	if k := NormalizeHoldKeyName(hk.Whisper); k != "" {
		holds = append(holds, HoldKeyBinding{
			Action:  HoldActionWhisper,
			KeyName: k,
			OnChange: func(active bool) {
				sc.dispatchHold(active, sc.store.SetWhisperActive)
			},
		})
	}
	sc.holdMonitor.Configure(holds)
}

// Always forward releases, even if the user started recording a binding
// or focused the chat input between the press and the release.
func (sc *ShortcutController) dispatchHold(active bool, set func(bool)) {
	sc.store.DispatchUI(func() {
		if active && (!sc.store.IsConnected() || sc.store.HoldKeysBlocked()) {
			return
		}
		set(active)
	})
}

// Close unregisters all global shortcuts and stops the hold-key monitor cleanly.
func (sc *ShortcutController) Close() {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.stopCapture != nil {
		sc.stopCapture()
		sc.stopCapture = nil
	}
	for _, acc := range sc.registered {
		mygo.GlobalShortcut.Unregister(acc)
	}
	sc.registered = nil
	if sc.holdMonitor != nil {
		sc.holdMonitor.Close()
	}
}
