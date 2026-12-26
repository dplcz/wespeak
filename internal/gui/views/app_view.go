package views

import (
	"runtime"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

const (
	phoneBreakpoint   = 640
	compactBreakpoint = 1120
)

func pal(st *store.AppStore) *theme.Palette {
	if st.Revision != nil {
		st.Revision.Get()
	}
	return st.PaletteTokens()
}

func bgColor(st *store.AppStore, pick func(*theme.Palette) s.Color) s.Attr {
	return s.Background(func() s.Color { return pick(pal(st)) })
}

func fgColor(st *store.AppStore, pick func(*theme.Palette) s.Color) s.Attr {
	return s.TextColor(func() s.Color { return pick(pal(st)) })
}

func bdColor(st *store.AppStore, pick func(*theme.Palette) s.Color) s.Attr {
	return s.BorderColor(func() s.Color { return pick(pal(st)) })
}

func revBool(st *store.AppStore, fn func() bool) func() bool {
	return func() bool {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return fn()
	}
}

func revStr(st *store.AppStore, fn func() string) func() string {
	return func() string {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return fn()
	}
}

// syncSignal mirrors a plain field in AppStore into a local UI signal whenever
// st.Revision changes, without clobbering the signal when it already matches.
func syncSignal[T comparable](st *store.AppStore, sig *ui.Signal[T], read func() T) {
	ui.Watch(func() T {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return read()
	}, func(v, _ T) {
		if sig.Peek() != v {
			sig.Set(v)
		}
	})
}

type windowSnapshot struct {
	w, h   float32
	active bool
	hidden bool
}

type holdPollSnapshot struct {
	keys           []ui.Key
	active         bool
	hidden         bool
	visible        bool
	connected      bool
	blocked        bool
	typing         bool
	waitRelease    bool
	recording      string
	pttRaw         string
	whisperRaw     string
	pttGlobal      bool
	whisperGlobal  bool
	pttPressed     bool
	whisperPressed bool
}

func (a holdPollSnapshot) equal(b holdPollSnapshot) bool {
	return slices.Equal(a.keys, b.keys) &&
		a.active == b.active &&
		a.hidden == b.hidden &&
		a.visible == b.visible &&
		a.connected == b.connected &&
		a.blocked == b.blocked &&
		a.typing == b.typing &&
		a.waitRelease == b.waitRelease &&
		a.recording == b.recording &&
		a.pttRaw == b.pttRaw &&
		a.whisperRaw == b.whisperRaw &&
		a.pttGlobal == b.pttGlobal &&
		a.whisperGlobal == b.whisperGlobal &&
		a.pttPressed == b.pttPressed &&
		a.whisperPressed == b.whisperPressed
}

// AppView is the root retained view mounted once by mygo.
func AppView(st *store.AppStore) {
	c := ui.Current()
	c.SetMenuPresentation(ui.PopoverMenus)
	c.SetTheme(st.PaletteTokens().UI)

	// 1. Keep mygo/ui theme synchronized with Calm Studio Dark/Light mode.
	ui.Watch(func() bool {
		return pal(st).Dark
	}, func(dark, _ bool) {
		c.SetTheme(theme.ForDark(dark).UI)
	})

	// 2. Reactively track window size, activation, and visibility without remounting views.
	size := c.Size()
	winActive := c.WindowActive()
	winHidden := c.WindowHidden()
	ui.Watch(func() windowSnapshot {
		sz := size.Get()
		return windowSnapshot{
			w:      sz.Width,
			h:      sz.Height,
			active: winActive.Get(),
			hidden: winHidden.Get(),
		}
	}, func(ws, _ windowSnapshot) {
		phone := runtime.GOOS == "android" || (ws.w > 0 && ws.w < phoneBreakpoint)
		compact := ws.w > 0 && ws.w < compactBreakpoint
		visible := !ws.hidden
		changed := st.PhoneMode != phone || st.CompactMode != compact || st.WindowActive != ws.active || st.WindowVisible != visible
		st.PhoneMode = phone
		st.CompactMode = compact
		st.WindowActive = ws.active
		st.SetWindowVisible(visible)
		if runtime.GOOS != "android" && st.RecordingHotkey != "" && (!ws.active || ws.hidden) {
			st.CancelHotkeyRecording()
			changed = true
		}
		if changed {
			st.Bump()
		}
	})

	// 3. Drain queued toasts outside owned scopes (c.AddToast writes an internal signal).
	if st.Revision != nil {
		ui.Watch(st.Revision.Get, func(_, _ uint64) {
			if len(st.PendingToasts) == 0 {
				return
			}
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
		})
	}

	// 4. Desktop hotkey recording guard + focused hold-key tracking (PTT / whisper).
	if runtime.GOOS != "android" {
		ui.Watch(func() bool {
			if st.Revision != nil {
				st.Revision.Get()
			}
			kind := st.RecordingHotkey
			if kind == "" {
				return true
			}
			visible := st.ActivePage == store.PageSettings
			if st.ActivePage == store.PageAudio {
				visible = kind == "whisper" || (kind == "ptt" && !st.PhoneMode && st.Voice.CaptureMode == service.CaptureModePTT)
			}
			return visible && winActive.Get() && !winHidden.Get()
		}, func(ok, _ bool) {
			if !ok && st.RecordingHotkey != "" {
				st.CancelHotkeyRecording()
				st.Bump()
			}
		})

		ui.WatchFunc(func() holdPollSnapshot {
			if st.Revision != nil {
				st.Revision.Get()
			}
			keys := c.KeysDown()
			active := winActive.Get()
			hidden := winHidden.Get()
			typing := ui.Untrack(c.FocusTakesText)
			pttRaw := st.Settings.Hotkeys.PushToTalk
			whisperRaw := st.Settings.Hotkeys.Whisper
			_, pttGlobal := st.HoldKeyStatus("ptt", pttRaw)
			_, whisperGlobal := st.HoldKeyStatus("whisper", whisperRaw)
			return holdPollSnapshot{
				keys:           slices.Clone(keys),
				active:         active,
				hidden:         hidden,
				visible:        st.WindowVisible,
				connected:      st.IsConnected(),
				blocked:        st.RecordingHotkey != "" || (st.WindowVisible && active && typing),
				typing:         typing,
				waitRelease:    st.WaitForKeyRelease,
				recording:      st.RecordingHotkey,
				pttRaw:         pttRaw,
				whisperRaw:     whisperRaw,
				pttGlobal:      pttGlobal,
				whisperGlobal:  whisperGlobal,
				pttPressed:     st.PTTPressed,
				whisperPressed: st.WhisperPressed,
			}
		}, func(snap, _ holdPollSnapshot) {
			st.Typing = snap.typing
			st.WindowActive = snap.active
			pollFocusedHoldKeys(st)
		}, func(a, b holdPollSnapshot) bool {
			return a.equal(b)
		})
	}

	// 5. Register window shortcuts.
	registerWindowShortcuts(st)

	// 6. Compose responsive shell keyed only on PhoneMode; active page keyed on ActivePage
	// so background Revision ticks never remount TextInputs, scroll offsets, or drags.
	ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), bgColor(st, func(p *theme.Palette) s.Color { return p.Base })).Children(func() {
			components.MobileTopBar(st)
			ui.Box().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				renderActivePage(st)
			})
			components.MobileBottomNav(st)
		})
		components.MobileOverlays(st)
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), bgColor(st, func(p *theme.Palette) s.Color { return p.Base })).Children(func() {
			components.TitleBar(st)
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				components.NavRail(st)
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					renderActivePage(st)
				})
			})
		})
	})

	// 7. L3 Modals, Alerts, and Quick Command Palette
	components.Modals(st)
	components.CommandPalette(st)
}

func renderActivePage(st *store.AppStore) {
	ui.DynamicOn(func() store.Page {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.ActivePage
	}, func(pg store.Page) {
		switch pg {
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
	})
}

func registerWindowShortcuts(st *store.AppStore) {
	c := ui.Current()

	// Phone back navigation (Android Back / Escape):
	// close overlays -> exit secondary page -> return to call tab -> leave unhandled so Android calls moveTaskToBack(true).
	ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
		ui.Shortcut(0, ui.KeyBack, func() {
			if st.RecordingHotkey != "" {
				return
			}
			handlePhoneBack(st)
		})
		ui.Shortcut(0, ui.KeyEscape, func() {
			if st.RecordingHotkey != "" || c.FocusTakesText() {
				return
			}
			handlePhoneBack(st)
		})
	})

	if runtime.GOOS == "android" {
		return
	}

	// Ctrl+K / Cmd+K opens quick command palette.
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if st.RecordingHotkey != "" || st.Palette == nil || st.Palette.Open == nil {
			return
		}
		st.Palette.Open.Set(!st.Palette.Open.Peek())
	})

	// Ctrl+1..5 switches L1 pages when focus is not taking text.
	pages := []store.Page{
		store.PageWorkspace,
		store.PageBookmarks,
		store.PageIdentities,
		store.PageAudio,
		store.PageSettings,
	}
	for i, pg := range pages {
		target := pg
		ui.Shortcut(ui.Cmd, ui.Key1+ui.Key(i), func() {
			if st.RecordingHotkey != "" || c.FocusTakesText() {
				return
			}
			st.Navigate(target)
		})
	}
}

// handlePhoneBack consumes one Android/phone back press in priority order:
// open overlay/sheet/modal -> secondary page -> Workspace root tab.
// Returns false on the root Workspace tab with nothing open so Android keeps the
// app and call foreground service alive via moveTaskToBack(true).
func handlePhoneBack(st *store.AppStore) bool {
	consumed := false
	switch {
	case st.DismissIdentityQR():
		consumed = true
	case st.Palette != nil && st.Palette.Open != nil && st.Palette.Open.Peek():
		st.Palette.Open.Set(false)
		consumed = true
	case st.DeleteConfirm.Open:
		st.DeleteConfirm.Open = false
		consumed = true
	case st.QuickConnectModalOpen:
		st.QuickConnectModalOpen = false
		consumed = true
	case st.BookmarkModal.Open:
		st.BookmarkModal.Open = false
		consumed = true
	case st.ChannelPasswordModal.Open:
		st.ChannelPasswordModal.Open = false
		consumed = true
	case st.HostMessageModal.Open:
		st.CloseHostMessageModal()
		consumed = true
	case st.PrivilegeKeyModal.Open:
		st.ClosePrivilegeKeyModal()
		consumed = true
	case st.ClientModerationModal.Open:
		st.ClientModerationModal.Open = false
		consumed = true
	case st.MoveClientModal.Open:
		st.MoveClientModal.Open = false
		consumed = true
	case st.ChannelEditorModal.Open:
		st.ChannelEditorModal.Open = false
		consumed = true
	case st.ChannelDeleteModal.Open:
		st.ChannelDeleteModal.Open = false
		consumed = true
	case st.MoveChannelModal.Open:
		st.MoveChannelModal.Open = false
		consumed = true
	case st.ClientGroupsModal.Open:
		st.ClientGroupsModal.Open = false
		consumed = true
	case st.PrivilegeKeysModal.Open:
		st.PrivilegeKeysModal.Open = false
		consumed = true
	case st.ServerEditModal.Open:
		st.ServerEditModal.Open = false
		consumed = true
	case st.BansModal.Open:
		st.BansModal.Open = false
		consumed = true
	case st.ClientDBModal != nil && st.ClientDBModal.Open:
		st.BackClientDBModal()
		consumed = true
	case st.ProfileModal.Open:
		st.ProfileModal.Open = false
		consumed = true
	case st.PokeModal.Open:
		st.PokeModal.Open = false
		consumed = true
	case st.Session().Inbox != nil && st.Session().Inbox.Open:
		st.BackOfflineInbox()
		consumed = true
	case st.WhisperModal.Open:
		st.WhisperModal.Open = false
		consumed = true
	case st.IdentityCreateModal.Open:
		st.IdentityCreateModal.Open = false
		consumed = true
	case st.MobileInspectorOpen:
		st.MobileInspectorOpen = false
		consumed = true
	case st.QuickAudioPopoverOpen:
		st.QuickAudioPopoverOpen = false
		consumed = true
	case st.NetPopoverOpen:
		st.NetPopoverOpen = false
		consumed = true
	case st.MobileSessionSheetOpen:
		st.MobileSessionSheetOpen = false
		consumed = true
	case st.ActivePage == store.PageAudio:
		ret := st.MobileAudioReturnPage
		if ret == "" || ret == store.PageAudio {
			ret = store.PageSettings
		}
		st.Navigate(ret)
		return true
	case st.ActivePage == store.PageIdentities && st.MobileIdentityEditing:
		st.MobileIdentityEditing = false
		consumed = true
	case st.ActivePage == store.PageWorkspace && st.MobileWorkspaceTab == store.MobileTabChat && (st.IsSessionActive() || st.HasSelectedSession()):
		st.MobileWorkspaceTab = store.MobileTabChannels
		consumed = true
	case st.ActivePage != store.PageWorkspace:
		st.Navigate(store.PageWorkspace)
		return true
	}
	if consumed {
		st.Bump()
	}
	return consumed
}
