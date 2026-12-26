//go:build !android

package views

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/desktop"
	"ts3client/internal/gui/store"
)

// Listen on the focused recording button so a quick tap between frames is
// retained, and Enter/Space cannot activate the button and cancel recording.
// Use a separate widget ID: the next Enter press after recording must not
// click the newly assigned shortcut button and restart recording.
func hotkeyRecorder(st *store.AppStore, kind, label string) ui.Element {
	button := ui.PrimaryButton(label).Key("recording-" + kind)
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
	return button.Focus().HandleInput(func(ev ui.InputEvent) bool {
		if st.RecordingHotkey != kind || ev.Kind != ui.InputKeyDown {
			return false
		}
		if ev.Repeat {
			return true
		}
		key := ev.Key
		if key == ui.KeyEscape {
			st.CancelHotkeyRecording()
			return true
		}
		name := desktop.KeyNameFromUIKey(key)
		if kind != "ptt" && kind != "whisper" {
			name = globalHotkey(key, ev.Mods)
		}
		if name != "" {
			st.CancelHotkeyRecording()
			st.SetHotkey(kind, name)
		}
		return true
	})
}

func globalHotkey(key ui.Key, mods ui.Modifiers) string {
	name := desktop.KeyNameFromUIKey(key)
	if name == "" || key == ui.KeyBack || key == ui.KeyForward {
		return ""
	}
	if key == ui.KeyBackquote {
		name = "`"
	}
	var parts []string
	if mods&ui.Cmd != 0 {
		parts = append(parts, "CmdOrCtrl")
	}
	if ui.Cmd != ui.Ctrl && mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if ui.Cmd != ui.Super && mods&ui.Super != 0 {
		parts = append(parts, "Super")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	// Allow the two explicit single-key bindings without making ordinary
	// letters and numbers system-wide shortcuts.
	if len(parts) == 0 {
		if key == ui.KeyEnter || key == ui.KeyBackslash || (key >= ui.KeyF1 && key <= ui.KeyF12) {
			return name
		}
		return ""
	}
	return strings.Join(append(parts, name), "+")
}

func pollFocusedHoldKeys(st *store.AppStore) {
	c := ui.Current()
	if st.WaitForKeyRelease && st.RecordingHotkey == "" && len(c.KeysDown()) == 0 {
		st.WaitForKeyRelease = false
	}
	blocked := st.HoldKeysBlocked() || !st.IsConnected()
	poll := func(action, raw string, pressed bool, focused *bool, set func(bool)) {
		if _, global := st.HoldKeyStatus(action, raw); !blocked && global {
			// A newly available monitor ignores keys already down. Clear
			// only the old window press so it cannot outlive its owner.
			if *focused {
				set(false)
			}
			return
		}
		key, ok := desktop.UIKeyFromName(raw)
		down := !blocked && !st.WaitForKeyRelease && st.WindowActive && st.WindowVisible && ok && c.KeyDown(key)
		if down != pressed {
			set(down)
			*focused = down
		}
	}
	poll("ptt", st.Settings.Hotkeys.PushToTalk, st.PTTPressed, &st.FocusedPTT, st.SetPTT)
	poll("whisper", st.Settings.Hotkeys.Whisper, st.WhisperPressed, &st.FocusedWhisper, st.SetWhisperActive)
}

func holdKeyHint(st *store.AppStore, includeWhisper bool) string {
	var hints []string
	describe := func(action, label, key string) {
		if key == "" {
			return
		}
		if trigger, global := st.HoldKeyStatus(action, key); global {
			if trigger != "" {
				hints = append(hints, label+"的系统快捷键为 "+trigger+"。")
			}
			return
		}
		if _, ok := desktop.UIKeyFromName(key); !ok {
			hints = append(hints, key+" 在当前环境不可用，请换用字母键或功能键。")
		} else {
			hints = append(hints, label+"仅在当前窗口生效。")
		}
	}
	describe("ptt", "按键说话", st.Settings.Hotkeys.PushToTalk)
	if includeWhisper {
		describe("whisper", "悄悄话", st.Settings.Hotkeys.Whisper)
	}
	if len(hints) == 0 {
		return "点击按钮后按下要设置的键，按 Esc 取消。按住型快捷键也可使用鼠标侧键。"
	}
	if runtime.GOOS == "darwin" {
		hints = append(hints, "后台使用需在系统设置的“隐私与安全性”中允许输入监控。")
	}
	return strings.Join(hints, " ")
}
