package views

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/components"
	"ts3client/cmd/ts3gui/internal/desktop"
	"ts3client/cmd/ts3gui/internal/store"
)

const compactBreakpoint = 1120

// AppView is the root view callback rendered by mygo on every UI frame.
func AppView(c *ui.Context, st *store.AppStore) {
	// 1. Apply Calm Studio Dark/Light theme and responsive breakpoint
	p := st.PaletteTokens()
	c.SetTheme(p.UI)
	c.SetMenuPresentation(ui.PopoverMenus)

	w, _ := c.Size()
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

	// 3. Handle interactive shortcut recording mode or window shortcuts
	handleWindowKeys(c, st)

	// 4. Non-Windows focused-window fallback for hold-to-talk / whisper keys
	if runtime.GOOS != "windows" && st.IsConnected() && !c.FocusTakesText() {
		pollFocusedHoldKeys(c, st)
	}

	// 5. Compose L0 TitleBar + (L1 NavRail | L2 Active Page) + L3 Overlays
	ui.Column(c).Fill().Background(p.Base).Children(func() {
		components.TitleBar(c, st)
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			components.NavRail(c, st)
			ui.Box(c).Grow(1).MinWidth(0).Fill().Children(func() {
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
			})
		})
	})

	// 6. L3 Modals, Alerts, and Ctrl+K Command Palette
	components.Modals(c, st)
	components.CommandPalette(c, st)
}

func handleWindowKeys(c *ui.Context, st *store.AppStore) {
	// Interactive hotkey recording
	if st.RecordingHotkey != "" {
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
	if pttKey, ok := desktop.UIKeyFromName(st.Settings.Hotkeys.PushToTalk); ok {
		down := c.KeyDown(pttKey)
		if down != st.PTTPressed {
			st.SetPTT(down)
		}
	}
	if wKey, ok := desktop.UIKeyFromName(st.Settings.Hotkeys.Whisper); ok {
		down := c.KeyDown(wKey)
		if down != st.WhisperPressed {
			st.SetWhisperActive(down)
		}
	}
}
