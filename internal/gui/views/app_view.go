package views

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/desktop"
	"ts3client/internal/gui/store"
)

const (
	phoneBreakpoint   = 640
	compactBreakpoint = 1120
)

// AppView is the root view callback rendered by mygo on every UI frame.
func AppView(c *ui.Context, st *store.AppStore) {
	// 1. Apply Calm Studio Dark/Light theme and responsive breakpoints
	p := st.PaletteTokens()
	c.SetTheme(p.UI)
	c.SetMenuPresentation(ui.PopoverMenus)

	w, _ := c.Size()
	st.PhoneMode = runtime.GOOS == "android" || (w > 0 && w < phoneBreakpoint)
	st.CompactMode = w > 0 && w < compactBreakpoint
	st.WindowActive = c.WindowActive()
	st.SetWindowVisible(!c.WindowHidden())

	// 2. Drain any queued toasts from background events/actions
	if len(st.PendingToasts) > 0 {
		queued := st.PendingToasts
		st.PendingToasts = nil
		for _, t := range queued {
			c.AddToast(ui.Toast{
				Title:       t.Title,
				Description: t.Description,
				Type:        t.Type,
				Timeout:     4 * time.Second,
				Action:      t.ActionLabel,
				OnAction:    t.OnAction,
			})
		}
	}

	// Sample holds before shortcut recording can consume a key and clear its mode.
	st.Typing = c.FocusTakesText()
	if runtime.GOOS != "android" {
		pollFocusedHoldKeys(c, st)
	}
	handleWindowKeys(c, st)

	// 4. Compose responsive shell:
	//    - Phone (< 640dp): MobileTopBar + Full-Width Active Page + MobileBottomNav + Mobile Bottom Sheets
	//    - Tablet / Desktop (>= 640dp): L0 TitleBar + (L1 NavRail | L2 Active Page)
	if st.PhoneMode {
		ui.Column(c).Fill().Background(p.Base).Children(func() {
			components.MobileTopBar(c, st)
			ui.Box(c).Grow(1).MinHeight(0).MinWidth(0).Fill().Children(func() {
				renderActivePage(c, st)
			})
			components.MobileBottomNav(c, st)
		})
		components.MobileOverlays(c, st)
	} else {
		ui.Column(c).Fill().Background(p.Base).Children(func() {
			components.TitleBar(c, st)
			ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
				components.NavRail(c, st)
				ui.Box(c).Grow(1).MinWidth(0).Fill().Children(func() {
					renderActivePage(c, st)
				})
			})
		})
	}

	// 5. L3 Modals, Alerts, and Quick Command Palette
	components.Modals(c, st)
	components.CommandPalette(c, st)
}

func renderActivePage(c *ui.Context, st *store.AppStore) {
	switch st.ActivePage {
	case store.PageBookmarks:
		BookmarksView(c, st)
	case store.PageIdentities:
		IdentitiesView(c, st)
	case store.PageAudio:
		AudioView(c, st)
	case store.PageSettings:
		SettingsView(c, st)
	default:
		WorkspaceView(c, st)
	}
}

func handleWindowKeys(c *ui.Context, st *store.AppStore) {
	// Interactive hotkey recording (desktop only)
	if runtime.GOOS != "android" && st.RecordingHotkey != "" {
		if c.Shortcut(0, ui.KeyEscape) {
			st.CancelHotkeyRecording()
			return
		}
		if acc, ok := capturePressedHotkey(c, st.RecordingHotkey == "ptt" || st.RecordingHotkey == "whisper"); ok {
			kind := st.RecordingHotkey
			st.CancelHotkeyRecording()
			st.SetHotkey(kind, acc)
			st.PushToast(store.ToastNotice{Title: "快捷键已设置为 " + acc, Type: "success"})
			return
		}
		return
	}

	// Phone back navigation (Android Back / Escape):
	// close overlays -> exit secondary page -> return to call tab -> leave unhandled so Android calls moveTaskToBack(true).
	if st.PhoneMode {
		backPressed := c.Shortcut(0, ui.KeyBack) || (!c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape))
		if backPressed && handlePhoneBack(st) {
			return
		}
	}

	if runtime.GOOS == "android" {
		return
	}

	// Ctrl+K / Cmd+K opens quick command palette
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		st.Palette.Open = !st.Palette.Open
		return
	}

	// Ctrl+1..5 switches L1 pages
	if !c.FocusTakesText() {
		pages := []store.Page{
			store.PageWorkspace,
			store.PageBookmarks,
			store.PageIdentities,
			store.PageAudio,
			store.PageSettings,
		}
		for i, pg := range pages {
			if c.Shortcut(ui.Cmd, ui.Key1+ui.Key(i)) {
				st.Navigate(pg)
				return
			}
		}
	}
}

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

// handlePhoneBack consumes one Android/phone back press in priority order:
// open overlay/sheet/modal -> secondary page -> Workspace root tab.
// Returns false on the root Workspace tab with nothing open so Android keeps the
// app and call foreground service alive via moveTaskToBack(true).
func handlePhoneBack(st *store.AppStore) bool {
	switch {
	case st.Palette.Open:
		st.Palette.Open = false
		return true
	case st.DeleteConfirm.Open:
		st.DeleteConfirm.Open = false
		return true
	case st.QuickConnectModalOpen:
		st.QuickConnectModalOpen = false
		return true
	case st.BookmarkModal.Open:
		st.BookmarkModal.Open = false
		return true
	case st.ChannelPasswordModal.Open:
		st.ChannelPasswordModal.Open = false
		return true
	case st.PrivilegeKeyModal.Open:
		st.PrivilegeKeyModal.Open = false
		return true
	case st.ClientModerationModal.Open:
		st.ClientModerationModal.Open = false
		return true
	case st.MoveClientModal.Open:
		st.MoveClientModal.Open = false
		return true
	case st.ChannelEditorModal.Open:
		st.ChannelEditorModal.Open = false
		return true
	case st.ChannelDeleteModal.Open:
		st.ChannelDeleteModal.Open = false
		return true
	case st.ProfileModal.Open:
		st.ProfileModal.Open = false
		return true
	case st.PokeModal.Open:
		st.PokeModal.Open = false
		return true
	case st.WhisperModal.Open:
		st.WhisperModal.Open = false
		return true
	case st.IdentityCreateModal.Open:
		st.IdentityCreateModal.Open = false
		return true
	case st.MobileInspectorOpen:
		st.MobileInspectorOpen = false
		return true
	case st.QuickAudioPopoverOpen:
		st.QuickAudioPopoverOpen = false
		return true
	case st.NetPopoverOpen:
		st.NetPopoverOpen = false
		return true
	case st.MobileSessionSheetOpen:
		st.MobileSessionSheetOpen = false
		return true
	case st.ActivePage == store.PageAudio:
		ret := st.MobileAudioReturnPage
		if ret == "" || ret == store.PageAudio {
			ret = store.PageSettings
		}
		st.Navigate(ret)
		return true
	case st.ActivePage == store.PageIdentities && st.MobileIdentityEditing:
		st.MobileIdentityEditing = false
		return true
	case st.ActivePage == store.PageWorkspace && st.MobileWorkspaceTab == store.MobileTabChat && (st.IsSessionActive() || st.HasSelectedSession()):
		st.MobileWorkspaceTab = store.MobileTabChannels
		return true
	case st.ActivePage != store.PageWorkspace:
		st.Navigate(store.PageWorkspace)
		return true
	default:
		return false
	}
}
