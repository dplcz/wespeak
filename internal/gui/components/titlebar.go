package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// TitleBar keeps native caption buttons and the command palette reachable
// even when a user retains more server tabs than can fit in the window.
func TitleBar(st *store.AppStore) {
	tb := ui.Current().TitleBar()
	height := func() s.Length { return s.Px(max(float32(48), tb.Get().Height)) }
	ui.Row().DragWindow().Style(
		s.Height(height), s.NoShrink(true), s.Align(s.Center), s.Gap(12),
		s.Dynamic(func() s.Attr {
			b := tb.Get()
			return s.Padding(0, max(float32(16), b.Right+10), 0, max(float32(20), b.Left+12))
		}),
		s.Background(s.Palette.Background),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Row().DragWindow().Style(s.Gap(9), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Box().Style(s.Width(27), s.Height(27), s.Radius(8),
				s.Background(s.Palette.Accent), s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Icon(theme.IconBrand).Style(s.Width(22), s.Height(22), s.TextColor(s.Palette.AccentText))
			})
			ui.Text("WeSpeak").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Bold), s.SingleLine(true))
		})

		ui.Show(func() bool {
			st.Revision.Get()
			return len(st.Sessions) > 0 || st.DefaultSession.Connecting
		}, func() {
			ui.ScrollView().Style(
				s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MinWidth(0),
				s.Height(height), s.Align(s.Center), s.Gap(3),
			).Children(func() {
				ui.For(func() []*store.SessionState {
					st.Revision.Get()
					return st.SessionTabs()
				}, func(tab *store.SessionState) string { return tab.SessionID },
					func(tab *store.SessionState) { renderServerTab(st, tab) })
				ui.Show(func() bool {
					st.Revision.Get()
					if !st.DefaultSession.Connecting {
						return false
					}
					for _, tab := range st.SessionTabs() {
						if tab.Connecting || tab.State == service.ConnectionStateConnecting {
							return false
						}
					}
					return true
				}, func() {
					ui.Text("连接中…").Key("tab-connecting").Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
		ui.ButtonBase().Label("快速连接").Tooltip("快速连接服务器").Style(
			s.Width(30), s.Height(30), s.NoShrink(true), s.Radius(6),
			s.Align(s.Center), s.Justify(s.Center), theme.ControlFeedback,
		).OnClick(func() {
			st.QuickConnectModalOpen = true
			st.Bump()
		}).Children(func() {
			ui.Icon(theme.IconPlus).Style(s.Width(17), s.Height(17), s.TextColor(s.Palette.TextMuted))
		})

		ui.Box().Style(s.Grow(1), s.MinWidth(16), s.Height(height)).DragWindow()
		compact := func() bool { st.Revision.Get(); return st.CompactMode }
		ui.ButtonBase().Label("打开快捷命令").Style(
			s.Width(284), s.When(compact, s.Width(196)), s.NoShrink(true),
			s.Height(32), s.Padding(0, 12), s.Gap(9), s.Radius(7), s.Align(s.Center),
			s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
			s.TextColor(s.Palette.TextMuted), theme.ControlFeedback,
		).OnClick(func() { st.Palette.Open.Set(true) }).Children(func() {
			ui.Icon(theme.IconSearch).Style(s.Width(16), s.Height(16), s.NoShrink(true))
			ui.Text(func() string {
				if compact() {
					return "搜索与命令"
				}
				return "搜索频道、成员或命令"
			}).Style(s.FontSize(theme.SizeMeta), s.MinWidth(0), s.Grow(1), s.SingleLine(true))
			ui.Text("Ctrl+K").Style(s.FontSize(theme.SizeMeta), s.FontWeight(s.Medium), s.SingleLine(true))
		})
		OfflineInboxButton(st)
	})
}

func renderServerTab(st *store.AppStore, tab *store.SessionState) {
	hoverBG := s.LightDark(theme.ForDark(false).Hover, theme.ForDark(true).Hover)
	dangerSoft := s.LightDark(theme.ForDark(false).DangerSoft, theme.ForDark(true).DangerSoft)

	tabState := func() (p *theme.Palette, isSelected bool, dotColor, titleColor, statusColor, bg, border s.Color, statusLabel, closeTip string) {
		if st.Revision != nil {
			st.Revision.Get()
		}
		p = st.PaletteTokens()
		isSelected = st.ActivePage == store.PageWorkspace && st.ActiveSessionID == tab.SessionID
		isConnected := tab.State == service.ConnectionStateConnected
		isConnecting := tab.Connecting || tab.State == service.ConnectionStateConnecting
		isReconnecting := tab.State == service.ConnectionStateReconnecting

		dotColor = p.IdleDot
		statusLabel = "已断开"
		statusColor = p.TextMuted
		closeTip = "关闭标签页"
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

		bg = s.Transparent
		border = s.Transparent
		titleColor = p.TextSecondary
		if !isConnected && !isConnecting && !isReconnecting {
			titleColor = p.TextMuted
		}
		if isSelected {
			bg = p.Surface
			border = p.Accent
			titleColor = p.Text
		}
		return
	}

	row := ui.Row().Key("srv-tab-"+tab.SessionID).Style(
		s.Height(36), s.NoShrink(true),
		s.Padding(0, 6, 0, 8),
		s.Gap(4),
		s.Radius(5, 5, 0, 0),
		s.Align(s.Center),
		s.BorderWidth(0, 0, 2, 0),
		s.Dynamic(func() s.Attr {
			_, _, _, _, _, bg, border, _, _ := tabState()
			return s.Of(s.Background(bg), s.BorderColor(border))
		}),
	)
	size := ui.Current().Size()
	ui.Watch(func() float32 {
		st.Revision.Get()
		if st.ActivePage == store.PageWorkspace && st.ActiveSessionID == tab.SessionID {
			return size.Get().Width
		}
		return 0
	}, func(width, _ float32) {
		if width > 0 {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
		}
	})
	row.Children(func() {
		ui.ButtonBase().Key("srv-tab-sel-"+tab.SessionID).Style(
			s.Height(24),
			s.Padding(0, 4, 0, 2),
			s.Gap(6),
			s.Radius(5),
			s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBG)),
		).Label(func() string {
			if st.Revision != nil {
				st.Revision.Get()
			}
			return tab.DisplayTitle()
		}).Children(func() {
			ui.Box().Style(
				s.Width(7),
				s.Height(7),
				s.Radius(4),
				s.Background(func() s.Color {
					_, _, dot, _, _, _, _, _, _ := tabState()
					return dot
				}),
				s.NoShrink(true),
			)
			ui.Text(func() string {
				if st.Revision != nil {
					st.Revision.Get()
				}
				return tab.DisplayTitle()
			}).Style(
				s.FontSize(theme.SizeBody),
				s.FontWeight(s.Semibold),
				s.TextColor(func() s.Color {
					_, _, _, titleCol, _, _, _, _, _ := tabState()
					return titleCol
				}),
				s.MaxWidth(168),
				s.SingleLine(true),
			).TooltipTruncated()
			ui.Show(func() bool {
				_, _, _, _, _, _, _, statusLabel, _ := tabState()
				return statusLabel != ""
			}, func() {
				ui.Text(func() string {
					_, _, _, _, _, _, _, statusLabel, _ := tabState()
					return statusLabel
				}).Style(
					s.FontSize(theme.SizeMeta),
					s.TextColor(func() s.Color {
						_, _, _, _, statusCol, _, _, _, _ := tabState()
						return statusCol
					}),
					s.SingleLine(true),
				)
			})
		}).OnClick(func() {
			st.SelectSessionTab(tab.SessionID)
		})

		ui.ButtonBase().Key("srv-tab-close-"+tab.SessionID).Style(
			s.Width(18),
			s.Height(18),
			s.Radius(4),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(dangerSoft)),
		).Tooltip(func() string {
			_, _, _, _, _, _, _, _, closeTip := tabState()
			return closeTip
		}).Label(func() string {
			_, _, _, _, _, _, _, _, closeTip := tabState()
			return closeTip
		}).Children(func() {
			ui.Icon(theme.IconClose).Style(
				s.Width(12),
				s.Height(12),
				s.TextColor(func() s.Color {
					p, _, _, _, _, _, _, _, _ := tabState()
					return p.TextMuted
				}),
			)
		}).OnClick(func() {
			st.CloseSessionTab(tab.SessionID)
		})
	})
}
