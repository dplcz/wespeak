package views

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/service"
)

const (
	phoneBreakpoint   = 640
	compactBreakpoint = 1120
)

// AppView is the root view callback rendered by mygo on every UI frame.
func AppView(st *store.AppStore) {
	// 1. Apply Calm Studio Dark/Light theme and responsive breakpoints
	c := ui.Current()
	p := st.PaletteTokens()
	c.SetTheme(p.UI)
	c.SetMenuPresentation(ui.PopoverMenus)

	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, _ := c.Size()
	st.PhoneMode = runtime.GOOS == "android" || (w > 0 && w < phoneBreakpoint)
	st.CompactMode = w > 0 && w < compactBreakpoint
	// TODO(mygo 1.0): c.WindowActive() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	st.WindowActive = c.WindowActive()
	// TODO(mygo 1.0): c.WindowHidden() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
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
		pollFocusedHoldKeys(st)
	}
	handleWindowKeys(st)

	// 4. Compose responsive shell:
	//    - Phone (< 640dp): MobileTopBar + Full-Width Active Page + MobileBottomNav + Mobile Bottom Sheets
	//    - Tablet / Desktop (>= 640dp): L0 TitleBar + (L1 NavRail | L2 Active Page)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if st.PhoneMode {
		// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Base)).Children(func() {
			components.MobileTopBar(st)
			ui.Box().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				renderActivePage(st)
			})
			components.MobileBottomNav(st)
		})
		components.MobileOverlays(st)
	} else {
		// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Base)).Children(func() {
			components.TitleBar(st)
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				components.NavRail(st)
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					renderActivePage(st)
				})
			})
		})
	}

	// 5. L3 Modals, Alerts, and Quick Command Palette
	components.Modals(st)
	components.CommandPalette(st)
}

func renderActivePage(st *store.AppStore) {
	switch st.ActivePage {
	case store.PageBookmarks:
		BookmarksView(st)
	case store.PageIdentities:
		IdentitiesView(st)
	case store.PageAudio:
		AudioView(st)
	case store.PageSettings:
		SettingsView(st)
	default:
		WorkspaceView(st)
	}
}

func handleWindowKeys(st *store.AppStore) {
	// While recording, leave even application shortcuts to the recording button.
	c := ui.Current()
	if kind := st.RecordingHotkey; runtime.GOOS != "android" && kind != "" {
		visible := st.ActivePage == store.PageSettings
		if st.ActivePage == store.PageAudio {
			visible = kind == "whisper" || (kind == "ptt" && !st.PhoneMode && st.Voice.CaptureMode == service.CaptureModePTT)
		}
		// TODO(mygo 1.0): c.WindowActive() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): c.WindowHidden() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
		if !visible || !c.WindowActive() || c.WindowHidden() {
			st.CancelHotkeyRecording()
		}
		return
	}

	// Phone back navigation (Android Back / Escape):
	// close overlays -> exit secondary page -> return to call tab -> leave unhandled so Android calls moveTaskToBack(true).
	if st.PhoneMode {
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		backPressed := c.Shortcut(0, ui.KeyBack) || (!c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape))
		if backPressed && handlePhoneBack(st) {
			return
		}
	}

	if runtime.GOOS == "android" {
		return
	}

	// Ctrl+K / Cmd+K opens quick command palette
	// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
	// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		st.Palette.Open = !st.Palette.Open
		return
	}

	// Ctrl+1..5 switches L1 pages
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !c.FocusTakesText() {
		pages := []store.Page{
			store.PageWorkspace,
			store.PageBookmarks,
			store.PageIdentities,
			store.PageAudio,
			store.PageSettings,
		}
		for i, pg := range pages {
			// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
			// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
			if c.Shortcut(ui.Cmd, ui.Key1+ui.Key(i)) {
				st.Navigate(pg)
				return
			}
		}
	}
}

// handlePhoneBack consumes one Android/phone back press in priority order:
// open overlay/sheet/modal -> secondary page -> Workspace root tab.
// Returns false on the root Workspace tab with nothing open so Android keeps the
// app and call foreground service alive via moveTaskToBack(true).
func handlePhoneBack(st *store.AppStore) bool {
	switch {
	case st.DismissIdentityQR():
		return true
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
	case st.HostMessageModal.Open:
		st.CloseHostMessageModal()
		return true
	case st.PrivilegeKeyModal.Open:
		st.ClosePrivilegeKeyModal()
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
	case st.MoveChannelModal.Open:
		st.MoveChannelModal.Open = false
		return true
	case st.ClientGroupsModal.Open:
		st.ClientGroupsModal.Open = false
		return true
	case st.PrivilegeKeysModal.Open:
		st.PrivilegeKeysModal.Open = false
		return true
	case st.ServerEditModal.Open:
		st.ServerEditModal.Open = false
		return true
	case st.BansModal.Open:
		st.BansModal.Open = false
		return true
	case st.ClientDBModal != nil && st.ClientDBModal.Open:
		st.BackClientDBModal()
		return true
	case st.ProfileModal.Open:
		st.ProfileModal.Open = false
		return true
	case st.PokeModal.Open:
		st.PokeModal.Open = false
		return true
	case st.Session().Inbox != nil && st.Session().Inbox.Open:
		st.BackOfflineInbox()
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
