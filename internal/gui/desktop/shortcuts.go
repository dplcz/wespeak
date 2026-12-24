package desktop

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"ts3client/internal/gui/store"
)

type shortcutRegistry interface {
	RegisterWith(string, mygo.GlobalShortcutOptions, func()) error
	Unregister(string)
}

// ShortcutController manages both mygo.GlobalShortcut toggle hotkeys and pure-Go HoldKeyMonitor
// bindings (Push-To-Talk and Whisper).
type ShortcutController struct {
	mu           sync.Mutex
	store        *store.AppStore
	toggleWindow func()
	holdMonitor  HoldKeyMonitor
	registry     shortcutRegistry
	registered   map[string]string
	holds        [2]string
	stopCapture  func()
}

// NewShortcutController creates a ShortcutController bound to st and a window toggle callback.
func NewShortcutController(st *store.AppStore, toggleWindow func()) *ShortcutController {
	return &ShortcutController{
		store:        st,
		toggleWindow: toggleWindow,
		holdMonitor:  NewHoldKeyMonitor(),
		registry:     mygo.GlobalShortcut,
		registered:   make(map[string]string),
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

// BindGlobalHotkey is called on the UI thread. Claim the replacement before
// releasing the old shortcut so that a conflict cannot disable a working key.
func (sc *ShortcutController) BindGlobalHotkey(kind, raw string) bool {
	if sc.registered == nil {
		return false // closed
	}
	acc, old := strings.TrimSpace(raw), sc.registered[kind]
	if acc == old {
		return true
	}
	var label string
	var run func()
	switch kind {
	case "mute":
		label, run = "切换麦克风静音", sc.store.ToggleInputMute
	case "deafen":
		label, run = "切换扬声器静音", sc.store.ToggleOutputMute
	case "away":
		label, run = "切换离开状态", sc.store.ToggleAway
	case "show":
		label, run = "显示或隐藏窗口", sc.toggleWindow
	default:
		return false
	}
	if acc != "" {
		opts := mygo.GlobalShortcutOptions{
			Description: label,
			// Wayland desktops may refuse or remap a shortcut after registration.
			OnKeys: func(keys string) {
				sc.store.DispatchUI(func() {
					if sc.registered[kind] != acc {
						return
					}
					if keys == "" {
						sc.registry.Unregister(acc)
						delete(sc.registered, kind)
						sc.store.PushToast(store.ToastNotice{Title: "桌面未授权「" + label + "」快捷键，请重新设置", Type: "error"})
					} else {
						sc.store.PushToast(store.ToastNotice{Title: "桌面为「" + label + "」分配了 " + keys, Type: "info"})
					}
				})
			},
		}
		err := sc.registry.RegisterWith(acc, opts, func() { sc.triggerShortcut(kind, acc, label, run) })
		if err != nil {
			sc.store.PushToast(store.ToastNotice{
				Title: "无法注册「" + label + "」快捷键 " + acc + "，可能已被占用或系统不支持",
				Type:  "error",
			})
			return false
		}
	}
	if old != "" {
		sc.registry.Unregister(old)
	}
	if acc == "" {
		delete(sc.registered, kind)
	} else {
		sc.registered[kind] = acc
	}
	return true
}

// mygo invokes shortcuts on the main thread. Show/focus must be synchronous
// so that Wayland can apply the activation token from this key press.
func (sc *ShortcutController) triggerShortcut(kind, acc, label string, run func()) {
	target := sc.store.RecordingHotkey
	if sc.registered[kind] != acc || run == nil || target == "ptt" || target == "whisper" {
		return
	}
	if kind == "show" && target == "" {
		run()
		return
	}
	sc.store.DispatchUI(func() {
		if sc.registered[kind] != acc || sc.store.RecordingHotkey != target {
			return
		}
		if target == "" {
			run()
			return
		}
		// Windows can deliver WM_HOTKEY instead of a focused key event.
		// Finish the recording without firing the existing command.
		sc.store.CancelHotkeyRecording()
		if target != kind {
			sc.store.PushToast(store.ToastNotice{Title: acc + " 已用于「" + label + "」，请换用其他快捷键", Type: "error"})
		}
	})
}

// Sync applies persisted settings at startup and after a reset. Leave unchanged
// bindings alone, especially an active push-to-talk or whisper key.
func (sc *ShortcutController) Sync() {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	hk := sc.store.Settings.Hotkeys
	sc.BindGlobalHotkey("mute", hk.ToggleInputMute)
	sc.BindGlobalHotkey("deafen", hk.ToggleOutputMute)
	sc.BindGlobalHotkey("away", sc.store.Prefs.ToggleAwayHotkey)
	sc.BindGlobalHotkey("show", sc.store.Prefs.ShowWindowHotkey)

	// Configure hold-down monitor for PTT & Whisper
	next := [2]string{NormalizeHoldKeyName(hk.PushToTalk), NormalizeHoldKeyName(hk.Whisper)}
	if next == sc.holds {
		return
	}
	sc.holds = next
	var holds []HoldKeyBinding
	if k := next[0]; k != "" {
		holds = append(holds, HoldKeyBinding{
			Action:  HoldActionPTT,
			KeyName: k,
			OnChange: func(active bool) {
				sc.dispatchHold(active, sc.store.SetPTT)
			},
		})
	}
	if k := next[1]; k != "" {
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
		sc.registry.Unregister(acc)
	}
	sc.registered = nil
	if sc.holdMonitor != nil {
		sc.holdMonitor.Close()
	}
}
