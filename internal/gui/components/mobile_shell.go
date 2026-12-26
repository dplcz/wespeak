package components

import (
	"fmt"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

const mobileKeyboardInsetThreshold = 120

// MobileTopBar renders a compact touch-friendly header for narrow phone viewports
// (< 640dp), replacing the desktop TitleBar without window-drag chrome or Ctrl+K badges.
func MobileTopBar(st *store.AppStore) {
	p := st.PaletteTokens()
	showAudioRoutes := st.ActivePage == store.PageWorkspace && st.IsSessionActive() && st.HasAudioRoutes()

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if showAudioRoutes {
		ui.Column().Style(s.NoShrink(true), s.Width(s.Fill)).Children(func() {
			renderMobileTopBarRow(st, p)
			MobileAudioRouteBar(st)
		})
		return
	}
	renderMobileTopBarRow(st, p)
}

func renderMobileTopBarRow(st *store.AppStore, p *theme.Palette) {
	// TODO(mygo 1.0): .Background(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar := ui.Row().Style(s.Height(48), s.NoShrink(true), s.Padding(0, 10, 0, 12), s.Gap(8), s.Align(s.Center), s.Background(p.Rail), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0))

	bar.Children(func() {
		// Subpage: Audio settings (with back button to caller page)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.ActivePage == store.PageAudio {
			mobileBackButton(p, "返回", func() {
				ret := st.MobileAudioReturnPage
				if ret == "" || ret == store.PageAudio {
					ret = store.PageSettings
				}
				st.Navigate(ret)
			})
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("音频设置").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true))
			if runtime.GOOS != "android" {
				mobileIconButton(p, "mob-audio-refresh", theme.IconRefresh, "刷新设备", false, func() {
					st.RefreshDevices()
					st.RefreshBluetoothAudio()
				})
			}
			return
		}

		// Subpage: Identity detail editing on phone
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.ActivePage == store.PageIdentities && st.MobileIdentityEditing {
			mobileBackButton(p, "返回身份列表", func() {
				st.MobileIdentityEditing = false
			})
			title := "身份详情"
			for _, id := range st.Identities {
				if id.ID == st.SelectedIdentityID {
					title = id.Name
					break
				}
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true))
			return
		}

		// Connected (or retained session) Workspace header
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.ActivePage == store.PageWorkspace && (st.IsSessionActive() || st.HasSelectedSession()) {
			sess := st.Session()
			tabs := st.SessionTabs()
			isConnected := sess.State == service.ConnectionStateConnected
			dotColor := p.IdleDot
			switch {
			case isConnected:
				dotColor = p.Talking
			case sess.Connecting || sess.State == service.ConnectionStateConnecting || sess.State == service.ConnectionStateReconnecting:
				dotColor = p.Away
			}

			// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			srvBtn := ui.ButtonBase().Key("mob-srv-switch").Style(s.Height(34), s.Grow(1), s.MinWidth(0), s.Padding(0, 10), s.Gap(6), s.Radius(8), s.Align(s.Center), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Cursor(s.CursorPointer)).Label("切换服务器")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if srvBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				srvBtn.Background(p.Hover)
			}
			srvBtn.Children(func() {
				// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(sess.DisplayTitle()).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				if len(tabs) > 1 {
					// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%d", len(tabs)).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(p.Accent), s.Padding(1, 5), s.Radius(999), s.Background(p.AccentSoft), s.NoShrink(true))
				}
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconChevronD).Style(s.Width(13), s.Height(13), s.TextColor(p.TextMuted), s.NoShrink(true))
			})
			// TODO(mygo 1.0): this handler changes st.MobileSessionSheetOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			srvBtn.OnClick(func() {
				st.MobileSessionSheetOpen = true
			})

			// Compact live latency pill -> Network Sheet
			pingMs := sess.Server.PingMs
			if sess.LatestStats != nil && sess.LatestStats.Local.PingMs > 0 {
				pingMs = sess.LatestStats.Local.PingMs
			}
			loss := 0.0
			if sess.LatestStats != nil {
				loss = max(sess.LatestStats.Local.PingLossRate, sess.LatestStats.VoiceRX.PacketLossRate)
			}
			netDot := p.Talking
			if !st.IsConnected() {
				netDot = p.IdleDot
			} else if pingMs >= 180 || loss >= 0.05 {
				netDot = p.Danger
			} else if pingMs >= 90 || loss >= 0.015 {
				netDot = p.Away
			}
			// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			netBtn := ui.ButtonBase().Key("mob-net-pill").Style(s.Height(32), s.Padding(0, 8), s.Gap(5), s.Radius(999), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).Label("连接状态")
			netBtn.Children(func() {
				// TODO(mygo 1.0): .Background(netDot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(netDot), s.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(theme.FormatLatency(pingMs)).Style(s.FontSize(11.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
			})
			// TODO(mygo 1.0): this handler changes st.NetPopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			netBtn.OnClick(func() {
				st.NetPopoverOpen = !st.NetPopoverOpen
				if st.NetPopoverOpen && st.IsConnected() {
					st.RefreshConnectionStats()
				}
			})

			OfflineInboxButton(st)
			mobileIconButton(p, "mob-search", theme.IconSearch, "快捷搜索", false, func() {
				st.Palette.Open = true
			})
			mobileIconButton(p, "mob-inspector", theme.IconPanel, "查看详情", st.MobileInspectorOpen, func() {
				st.MobileInspectorOpen = !st.MobileInspectorOpen
			})
			return
		}

		// Top-level disconnected / primary pages
		title := "WeSpeak"
		switch st.ActivePage {
		case store.PageBookmarks:
			title = "服务器书签"
		case store.PageIdentities:
			title = "身份管理"
		case store.PageSettings:
			title = "通用设置"
		}

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.ActivePage == store.PageWorkspace {
				// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(26), s.Height(26), s.Radius(7), s.Background(p.AccentSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconBrand).Style(s.Width(15), s.Height(15), s.TextColor(p.Accent))
				})
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
		})

		if st.ActivePage == store.PageBookmarks {
			mobileIconButton(p, "mob-add-bm", theme.IconPlus, "新建书签", false, func() {
				st.OpenNewBookmarkModal()
			})
		} else if st.ActivePage == store.PageWorkspace {
			mobileIconButton(p, "mob-quick-conn", theme.IconPlus, "快速连接", false, func() {
				st.QuickConnectModalOpen = true
			})
		}
		mobileIconButton(p, "mob-search-top", theme.IconSearch, "快捷搜索", false, func() {
			st.Palette.Open = true
		})
	})
}

type mobileTabItem struct {
	page  store.Page
	label string
	icon  *ui.SVG
}

var mobileBottomTabs = []mobileTabItem{
	{page: store.PageWorkspace, label: "通话", icon: theme.IconVoice},
	{page: store.PageBookmarks, label: "书签", icon: theme.IconBookmark},
	{page: store.PageIdentities, label: "身份", icon: theme.IconIdentity},
	{page: store.PageSettings, label: "设置", icon: theme.IconSettings},
}

// MobileBottomNav renders the 4-tab bottom navigation bar on phone viewports.
// It automatically hides while the soft keyboard is visible so inputs sit directly above it.
func MobileBottomNav(st *store.AppStore) {
	c := ui.Current()
	// TODO(mygo 1.0): c.SafeArea() returns a ui.Reader[ui.Insets] in 1.0: read it with Get in a binding to follow it
	_, _, bottom, _ := c.SafeArea()
	if bottom > mobileKeyboardInsetThreshold {
		return
	}

	p := st.PaletteTokens()
	unread := st.TotalUnreadMessages()

	// TODO(mygo 1.0): .Background(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Height(58), s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 6), s.Gap(2), s.Align(s.Center), s.Background(p.Rail), s.BorderColor(p.BorderSubtle), s.BorderWidth(1, 0, 0, 0)).
		Role(ui.RoleTabList).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, tab := range mobileBottomTabs {
			active := st.ActivePage == tab.page || (tab.page == store.PageSettings && st.ActivePage == store.PageAudio)
			fg := p.TextMuted
			if active {
				fg = p.Accent
			}
			btn := ui.Column().Key("mob-tab-"+string(tab.page)).Style(s.Grow(1), s.Basis(0), s.Height(50), s.Align(s.Center), s.Justify(s.Center), s.Gap(2), s.Radius(10), s.Cursor(s.CursorPointer)).
				Role(ui.RoleTab).Label(tab.label).Checked(active)
			btn.Children(func() {
				pill := ui.Box().Style(s.Width(48), s.Height(26), s.Radius(13), s.Align(s.Center), s.Justify(s.Center))
				if active {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					pill.Background(p.AccentSoft)
				}
				pill.Children(func() {
					// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(tab.icon).Style(s.Width(19), s.Height(19), s.TextColor(fg))
					if tab.page == store.PageWorkspace && st.IsConnected() {
						dotColor := p.Talking
						if st.Voice.OutputMuted || st.Voice.InputMuted {
							dotColor = p.Danger
						}
						// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Border(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Position(s.Absolute), s.Right(8), s.Bottom(2), s.Width(8), s.Height(8), s.Radius(4), s.Background(dotColor), s.BorderWidth(1.5), s.BorderColor(p.Rail))
					}
					if tab.page == store.PageWorkspace && unread > 0 && (!active || st.MobileWorkspaceTab != store.MobileTabChat) {
						badge := fmt.Sprintf("%d", unread)
						if unread > 99 {
							badge = "99+"
						}
						// TODO(mygo 1.0): .Background(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(badge).Style(s.Position(s.Absolute), s.Right(2), s.Top(-2), s.FontSize(9.5), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)), s.Padding(0, 4), s.Radius(999), s.Background(p.Danger), s.SingleLine(true))
					}
				})
				// TODO(mygo 1.0): .FontWeight(chooseWeight(active, 600, 500)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontWeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tab.label).Style(s.FontSize(11), s.FontWeight(s.Weight(chooseWeight(active, 600, 500))), s.TextColor(fg), s.SingleLine(true))
			})
			// TODO(mygo 1.0): this handler changes st.MobileIdentityEditing, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			btn.OnClick(func() {
				if tab.page == store.PageIdentities {
					st.MobileIdentityEditing = false
				}
				st.Navigate(tab.page)
			})
		}
	})
}

// MobileOverlays renders bottom sheets used exclusively in PhoneMode (server switcher,
// network diagnostics, quick audio controls, and contextual inspector).
func MobileOverlays(st *store.AppStore) {
	if !st.PhoneMode {
		return
	}
	p := st.PaletteTokens()
	bg := p.Surface

	// 1. Server session tabs switcher sheet
	mobileSheet(&st.MobileSessionSheetOpen, mobile.SheetOptions{
		Detents:    []float32{0.5, 0.78},
		Background: &bg,
		Label:      "服务器会话",
	}, func() {
		renderMobileSessionSheetBody(st, p)
	})

	// 2. Network diagnostics sheet (replaces desktop anchored popover)
	mobileSheet(&st.NetPopoverOpen, mobile.SheetOptions{
		Detents:    []float32{0.6, 0.88},
		Background: &bg,
		Label:      "连接状态",
	}, func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16)).Children(func() {
			NetworkStatusContent(st)
		})
	})

	// 3. Quick audio controls sheet (replaces desktop anchored popover)
	mobileSheet(&st.QuickAudioPopoverOpen, mobile.SheetOptions{
		Detents:    []float32{0.58, 0.82},
		Background: &bg,
		Label:      "快捷音频控制",
	}, func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16)).Children(func() {
			QuickAudioContent(st, p)
		})
	})

	// 4. Mobile call audio output route picker sheet
	MobileAudioRouteSheet(st)

	// 5. Contextual Inspector bottom sheet (only when viewing a session in workspace)
	if st.ActivePage == store.PageWorkspace && (st.IsSessionActive() || st.HasSelectedSession()) {
		mobileSheet(&st.MobileInspectorOpen, mobile.SheetOptions{
			Detents:    []float32{0.68, 0.92},
			Background: &bg,
			Label:      "详情",
		}, func() {
			InspectorPane(st)
		})
	}
}

type mobileSheetPulseKey struct{ open *bool }

type mobileSheetPulseState struct {
	lastOpen bool
	pulses   int
}

// mobileSheet wraps mobile.Sheet and schedules the follow-up animation frames
// needed in mygo v0.11.1 after open/close transitions so the sheet spring starts
// immediately even when the rest of the view is idle.
func mobileSheet(open *bool, opts mobile.SheetOptions, content func()) {
	c := ui.Current()
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	ps := ui.Local(c.Root(), mobileSheetPulseKey{open}, func() mobileSheetPulseState {
		return mobileSheetPulseState{}
	})
	if *open != ps.lastOpen {
		ps.lastOpen = *open
		ps.pulses = 2
	}
	mobile.Sheet(open, opts, content)
	if ps.pulses > 0 {
		ps.pulses--
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
	}
}

func renderMobileSessionSheetBody(st *store.AppStore, p *theme.Palette) {
	tabs := st.SessionTabs()
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("服务器会话").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
			ui.Button("关闭").Style(s.Height(28)).OnClick(func() {
				st.MobileSessionSheetOpen = false
			})
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(tabs) == 0 {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("当前没有活跃或保留的服务器会话").Style(s.FontSize(13), s.TextColor(p.TextMuted))
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, tab := range tabs {
				isSelected := st.ActiveSessionID == tab.SessionID
				isConnected := tab.State == service.ConnectionStateConnected
				isConnecting := tab.Connecting || tab.State == service.ConnectionStateConnecting
				isReconnecting := tab.State == service.ConnectionStateReconnecting

				dotColor := p.IdleDot
				statusText := "已断开"
				switch {
				case isConnected:
					dotColor = p.Talking
					statusText = "已连接"
				case isReconnecting:
					dotColor = p.Away
					statusText = "重连中"
				case isConnecting:
					dotColor = p.Away
					statusText = "连接中"
				}

				// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				card := ui.Row().Key("mob-sess-"+tab.SessionID).Style(s.Padding(12), s.Gap(10), s.Radius(10), s.Align(s.Center), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle))
				if isSelected {
					// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
					card.Border(1.5, p.Accent)
				}
				card.Children(func() {
					selArea := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer))
					selArea.Children(func() {
						// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Width(9), s.Height(9), s.Radius(5), s.Background(dotColor), s.NoShrink(true))
						ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tab.DisplayTitle()).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(statusText).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
						})
					})
					selArea.OnClick(func() {
						st.SelectSessionTab(tab.SessionID)
						st.MobileSessionSheetOpen = false
					})

					if !isConnected && !isConnecting && !isReconnecting {
						ui.Button("重连").Style(s.Height(30)).OnClick(func() {
							st.ReconnectSessionTab(tab.SessionID)
							st.MobileSessionSheetOpen = false
						})
					}
					closeLbl := "关闭"
					if isConnected || isConnecting || isReconnecting {
						closeLbl = "断开"
					}
					ui.Button(closeLbl).Style(s.Height(30)).OnClick(func() {
						st.CloseSessionTab(tab.SessionID)
						if len(st.SessionTabs()) == 0 {
							st.MobileSessionSheetOpen = false
						}
					})
				})
			}
		})

		// TODO(mygo 1.0): this handler changes st.MobileSessionSheetOpen, st.QuickConnectModalOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.PrimaryButton("快速连接新服务器").Style(s.Width(s.Percent(100)), s.Height(38)).OnClick(func() {
			st.MobileSessionSheetOpen = false
			st.QuickConnectModalOpen = true
		})
	})
}

func mobileBackButton(p *theme.Palette, label string, onClick func()) {
	btn := ui.ButtonBase().Key("mob-back").Style(s.Width(36), s.Height(36), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label(label)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Hover)
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(theme.IconChevronL).Style(s.Width(18), s.Height(18), s.TextColor(p.Text))
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func mobileIconButton(p *theme.Palette, key string, icon *ui.SVG, label string, active bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Style(s.Width(34), s.Height(34), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).Label(label)
	fg := p.TextSecondary
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.AccentSoft)
		fg = p.Accent
	} else if btn.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Hover)
		fg = p.Text
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(fg))
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}
