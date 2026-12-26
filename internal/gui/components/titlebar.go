package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// TitleBar renders the 40px custom frameless header (TitleBarHidden), keeping clear of native OS
// window controls via c.TitleBar(), while hosting the brand mark, active server tab (with M7
// multi-server '+' slot), and the Ctrl+K quick search bar.
func TitleBar(st *store.AppStore) {
	c := ui.Current()
	p := st.PaletteTokens()
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	tb := c.TitleBar()
	barHeight := max(float32(40), tb.Height)
	leftPad := max(float32(12), tb.Left+10)
	rightPad := max(float32(12), tb.Right+8)
	tabs := st.SessionTabs()

	// TODO(mygo 1.0): .Height(barHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(rightPad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar := ui.Row().Style(s.Height(barHeight), s.NoShrink(true), s.Padding(0, rightPad, 0, leftPad), s.Gap(10), s.Align(s.Center), s.Background(p.Rail), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).DragWindow()

	bar.Children(func() {
		// Left: App emblem + retained server tab pills + '+' quick connect slot
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(24), s.Height(24), s.Radius(6), s.Background(p.AccentSoft), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconBrand).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent))
			})
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("WeSpeak").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))

			hasConnectingTab := false
			for _, tab := range tabs {
				if tab.Connecting || tab.State == service.ConnectionStateConnecting {
					hasConnectingTab = true
				}
				renderServerTab(st, p, tab)
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.DefaultSession.Connecting && !hasConnectingTab {
				// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Away.Alpha(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Key("tab-connecting").Style(s.Height(26), s.Padding(0, 10, 0, 10), s.Gap(6), s.Radius(7), s.Align(s.Center), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Away.Alpha(0.5))).Children(func() {
					// TODO(mygo 1.0): .Background(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(p.Away), s.NoShrink(true))
					// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("连接中…").Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.Away), s.SingleLine(true))
				})
			}

			addBtn := ui.ButtonBase().Style(s.Width(26), s.Height(26), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
				Tooltip("快速连接服务器").Label("快速连接")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if addBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				addBtn.Background(p.Hover)
			}
			addBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconPlus).Style(s.Width(14), s.Height(14), s.TextColor(p.TextSecondary))
			})
			// TODO(mygo 1.0): this handler changes st.QuickConnectModalOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			addBtn.OnClick(func() {
				st.QuickConnectModalOpen = true
			})
		})

		// Center drag spacer + Ctrl+K command trigger
		// TODO(mygo 1.0): .Height(barHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Grow(1), s.Height(barHeight)).DragWindow()

		searchW := float32(280)
		if st.CompactMode {
			searchW = 190
		}
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		searchBtn := ui.ButtonBase().Style(s.Width(searchW), s.Height(28), s.Padding(0, 10), s.Gap(8), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Cursor(s.CursorPointer)).Label("打开快捷命令")
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if searchBtn.Hovered() {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			searchBtn.Background(p.Hover).Border(1, p.Accent.Alpha(0.5))
		}
		searchBtn.Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconSearch).Style(s.Width(13), s.Height(13), s.TextColor(p.TextMuted), s.NoShrink(true))
			placeholder := "搜索频道、成员或命令…"
			if st.CompactMode {
				placeholder = "快捷搜索…"
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(placeholder).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.Grow(1), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Ctrl+K").Style(s.FontSize(10.5), s.TextColor(p.TextMuted), s.Padding(1, 5), s.Radius(4), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this handler changes st.Palette.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		searchBtn.OnClick(func() {
			st.Palette.Open = true
		})
		OfflineInboxButton(st)

		// TODO(mygo 1.0): .Height(barHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Grow(1), s.Height(barHeight)).DragWindow()
	})
}

func renderServerTab(st *store.AppStore, p *theme.Palette, tab *store.SessionState) {
	isSelected := st.ActivePage == store.PageWorkspace && st.ActiveSessionID == tab.SessionID
	isConnected := tab.State == service.ConnectionStateConnected
	isConnecting := tab.Connecting || tab.State == service.ConnectionStateConnecting
	isReconnecting := tab.State == service.ConnectionStateReconnecting

	dotColor := p.IdleDot
	statusLabel := "已断开"
	statusColor := p.TextMuted
	closeTip := "关闭标签页"
	switch {
	case isConnected:
		dotColor = p.Talking
		statusLabel = ""
		closeTip = "断开并关闭标签"
	case isReconnecting:
		dotColor = p.Away
		statusLabel = "重连中"
		statusColor = p.Away
		closeTip = "取消并关闭标签"
	case isConnecting:
		dotColor = p.Away
		statusLabel = "连接中"
		statusColor = p.Away
		closeTip = "取消并关闭标签"
	}

	bg := p.Elevated.Alpha(0.6)
	border := p.BorderSubtle
	titleColor := p.TextSecondary
	if !isConnected && !isConnecting && !isReconnecting {
		titleColor = p.TextMuted
	}
	if isSelected {
		bg = p.Surface
		border = p.Border
		if isConnected {
			border = p.Accent.Alpha(0.55)
		}
		titleColor = p.Text
	}

	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	pill := ui.Row().Key("srv-tab-"+tab.SessionID).Style(s.Height(26), s.Padding(0, 6, 0, 8), s.Gap(4), s.Radius(7), s.Align(s.Center), s.Background(bg), s.BorderWidth(1), s.BorderColor(border))
	pill.Children(func() {
		selectBtn := ui.ButtonBase().Key("srv-tab-sel-"+tab.SessionID).Style(s.Height(24), s.Padding(0, 4, 0, 2), s.Gap(6), s.Radius(5), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(tab.DisplayTitle())
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if selectBtn.Hovered() && !isSelected {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			selectBtn.Background(p.Hover)
		}
		selectBtn.Children(func() {
			// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(titleColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tab.DisplayTitle()).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(titleColor), s.MaxWidth(150), s.SingleLine(true))
			if statusLabel != "" {
				// TODO(mygo 1.0): .TextColor(statusColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(statusLabel).Style(s.FontSize(10.5), s.TextColor(statusColor), s.SingleLine(true))
			}
		})
		selectBtn.OnClick(func() {
			st.SelectSessionTab(tab.SessionID)
		})

		closeBtn := ui.ButtonBase().Key("srv-tab-close-"+tab.SessionID).Style(s.Width(18), s.Height(18), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip(closeTip).Label(closeTip)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if closeBtn.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			closeBtn.Background(p.DangerSoft)
		}
		closeBtn.Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconClose).Style(s.Width(12), s.Height(12), s.TextColor(p.TextMuted))
		})
		closeBtn.OnClick(func() {
			st.CloseSessionTab(tab.SessionID)
		})
	})
}
