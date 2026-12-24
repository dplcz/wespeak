package desktop

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// HoldKeyAction identifies a hold-to-activate voice action.
type HoldKeyAction string

const (
	HoldActionPTT     HoldKeyAction = "ptt"
	HoldActionWhisper HoldKeyAction = "whisper"
)

// HoldKeyBinding pairs a normalized key name with an on/off transition callback.
type HoldKeyBinding struct {
	Action   HoldKeyAction
	KeyName  string
	OnChange func(active bool)
}

// HoldKeyMonitor tracks global hold-down / release edges for single keys and mouse side buttons
// using pure-Go OS APIs (zero CGO).
type HoldKeyMonitor interface {
	Configure(bindings []HoldKeyBinding)
	// Available reports whether the configured key is currently monitored globally.
	// Otherwise the view may handle it while the window has focus.
	Available(raw string, action ...HoldKeyAction) bool
	// TriggerDescription returns the desktop's assigned trigger when available.
	TriggerDescription(action HoldKeyAction) string
	Close()
}

// NormalizeHoldKeyName canonicalizes common hotkey aliases (e.g. "xbutton1" -> "Mouse4").
func NormalizeHoldKeyName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	switch lower {
	case "mouse4", "mouse_4", "xbutton1", "x1", "mouse_back", "back":
		return "Mouse4"
	case "mouse5", "mouse_5", "xbutton2", "x2", "mouse_forward", "forward":
		return "Mouse5"
	case "mouse3", "mouse_3", "middle", "mbutton", "middlemouse":
		return "Mouse3"
	case "capslock", "caps_lock", "caps lock", "caps", "capital":
		return "CapsLock"
	case "space", "spacebar":
		return "Space"
	case "enter", "return":
		return "Enter"
	case "\\", "backslash":
		return "\\"
	case "tab":
		return "Tab"
	case "`", "~", "backquote", "grave":
		return "Backquote"
	case "lshift", "rshift", "shift":
		return "Shift"
	case "lctrl", "rctrl", "ctrl", "control":
		return "Ctrl"
	case "lalt", "ralt", "alt", "option":
		return "Alt"
	case "insert", "ins":
		return "Insert"
	case "delete", "del":
		return "Delete"
	case "home":
		return "Home"
	case "end":
		return "End"
	case "pageup", "pgup":
		return "PageUp"
	case "pagedown", "pgdn":
		return "PageDown"
	}
	if len(lower) == 1 && lower[0] >= 'a' && lower[0] <= 'z' {
		return strings.ToUpper(lower)
	}
	if len(lower) == 1 && lower[0] >= '0' && lower[0] <= '9' {
		return lower
	}
	if strings.HasPrefix(lower, "f") && len(lower) <= 3 {
		return strings.ToUpper(lower)
	}
	return s
}

// KeyNameFromUIKey converts a mygo/ui.Key to a canonical key name string.
func KeyNameFromUIKey(k ui.Key) string {
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA)))
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	if k >= ui.KeyF1 && k <= ui.KeyF12 {
		return "F" + strconv.Itoa(int(k-ui.KeyF1)+1)
	}
	switch k {
	case ui.KeySpace:
		return "Space"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyBackslash:
		return "\\"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyBackquote:
		return "Backquote"
	case ui.KeyInsert:
		return "Insert"
	case ui.KeyDelete:
		return "Delete"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyPageUp:
		return "PageUp"
	case ui.KeyPageDown:
		return "PageDown"
	case ui.KeyBack:
		return "Mouse4"
	case ui.KeyForward:
		return "Mouse5"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeyBracketLeft:
		return "["
	case ui.KeyBracketRight:
		return "]"
	case ui.KeySemicolon:
		return ";"
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	default:
		return ""
	}
}

// UIKeyFromName maps a canonical key name back to a mygo/ui.Key (used on non-Windows focused fallback).
func UIKeyFromName(raw string) (ui.Key, bool) {
	name := NormalizeHoldKeyName(raw)
	if len(name) == 1 {
		ch := name[0]
		if ch >= 'A' && ch <= 'Z' {
			return ui.KeyA + ui.Key(ch-'A'), true
		}
		if ch >= '0' && ch <= '9' {
			return ui.Key0 + ui.Key(ch-'0'), true
		}
	}
	switch name {
	case "F1":
		return ui.KeyF1, true
	case "F2":
		return ui.KeyF2, true
	case "F3":
		return ui.KeyF3, true
	case "F4":
		return ui.KeyF4, true
	case "F5":
		return ui.KeyF5, true
	case "F6":
		return ui.KeyF6, true
	case "F7":
		return ui.KeyF7, true
	case "F8":
		return ui.KeyF8, true
	case "F9":
		return ui.KeyF9, true
	case "F10":
		return ui.KeyF10, true
	case "F11":
		return ui.KeyF11, true
	case "F12":
		return ui.KeyF12, true
	case "Space":
		return ui.KeySpace, true
	case "Enter":
		return ui.KeyEnter, true
	case "\\":
		return ui.KeyBackslash, true
	case "Tab":
		return ui.KeyTab, true
	case "Backquote":
		return ui.KeyBackquote, true
	case "Insert":
		return ui.KeyInsert, true
	case "Delete":
		return ui.KeyDelete, true
	case "Home":
		return ui.KeyHome, true
	case "End":
		return ui.KeyEnd, true
	case "PageUp":
		return ui.KeyPageUp, true
	case "PageDown":
		return ui.KeyPageDown, true
	case "Mouse4":
		return ui.KeyBack, true
	case "Mouse5":
		return ui.KeyForward, true
	case "-":
		return ui.KeyMinus, true
	case "=":
		return ui.KeyEqual, true
	case "[":
		return ui.KeyBracketLeft, true
	case "]":
		return ui.KeyBracketRight, true
	case ";":
		return ui.KeySemicolon, true
	case ",":
		return ui.KeyComma, true
	case ".":
		return ui.KeyPeriod, true
	case "/":
		return ui.KeySlash, true
	default:
		return ui.KeyUnknown, false
	}
}
