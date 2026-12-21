//go:build !android

package views

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/desktop"
	"ts3client/internal/gui/store"
)

func capturePressedHotkey(c *ui.Context, singleHoldKey bool) (string, bool) {
	down := c.KeysDown()
	if len(down) == 0 {
		return "", false
	}
	mods := c.Modifiers()
	for _, k := range down {
		if k == ui.KeyEscape || k == ui.KeyUnknown {
			continue
		}
		name := desktop.KeyNameFromUIKey(k)
		if name == "" {
			continue
		}
		if singleHoldKey {
			return name, true
		}
		var parts []string
		if mods&ui.Cmd != 0 {
			parts = append(parts, "CmdOrCtrl")
		}
		if mods&ui.Alt != 0 {
			parts = append(parts, "Alt")
		}
		if mods&ui.Shift != 0 {
			parts = append(parts, "Shift")
		}
		// Require at least one modifier or F1..F12 for global toggle hotkeys to avoid eating normal typing.
		if len(parts) == 0 && !strings.HasPrefix(name, "F") {
			continue
		}
		parts = append(parts, name)
		return strings.Join(parts, "+"), true
	}
	return "", false
}

func pollFocusedHoldKeys(c *ui.Context, st *store.AppStore) {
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
