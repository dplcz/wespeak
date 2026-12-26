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
	tb := c.TitleBar()
	barHeight := func() s.Length {
		return s.Px(max(float32(40), tb.Get().Height))
	}
	hoverBG := s.LightDark(theme.ForDark(false).Hover, theme.ForDark(true).Hover)
	accentHalf := s.LightDark(theme.ForDark(false).Accent.Alpha(0.5), theme.ForDark(true).Accent.Alpha(0.5))

	bar := ui.Row().Style(
		s.Height(barHeight),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			b := tb.Get()
			return s.Padding(0, max(float32(12), b.Right+8), 0, max(float32(12), b.Left+10))
		}),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Rail }),
		s.BorderColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().BorderSubtle }),
		s.BorderWidth(0, 0, 1, 0),
	).DragWindow()

	bar.Children(func() {
		// Left: App emblem + retained server tab pills + '+' quick connect slot
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Box().Style(
				s.Width(24),
				s.Height(24),
				s.Radius(6),
				s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().AccentSoft }),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				ui.Icon(theme.IconBrand).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Accent }),
				)
			})
			ui.Text("WeSpeak").Style(
				s.FontSize(13),
				s.FontWeight(s.Bold),
				s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Text }),
				s.SingleLine(true),
			)

			ui.For(func() []*store.SessionState {
				if st.Revision != nil {
					st.Revision.Get()
				}
				return st.SessionTabs()
			}, func(tab *store.SessionState) string {
				return tab.SessionID
			}, func(tab *store.SessionState) {
				renderServerTab(st, tab)
			})

			ui.Show(func() bool {
				if st.Revision != nil {
					st.Revision.Get()
				}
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
				ui.Row().Key("tab-connecting").Style(
					s.Height(26),
					s.Padding(0, 10, 0, 10),
					s.Gap(6),
					s.Radius(7),
					s.Align(s.Center),
					s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Surface }),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Away.Alpha(0.5) }),
				).Children(func() {
					ui.Box().Style(
						s.Width(7),
						s.Height(7),
						s.Radius(4),
						s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Away }),
						s.NoShrink(true),
					)
					ui.Text("连接中…").Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Away }),
						s.SingleLine(true),
					)
				})
			})

			ui.ButtonBase().Style(
				s.Width(26),
				s.Height(26),
				s.Radius(7),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(hoverBG)),
			).Tooltip("快速连接服务器").Label("快速连接").Children(func() {
				ui.Icon(theme.IconPlus).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().TextSecondary }),
				)
			}).OnClick(func() {
				st.QuickConnectModalOpen = true
				st.Bump()
			})
		})

		// Center drag spacer + Ctrl+K command trigger
		ui.Box().Style(s.Grow(1), s.Height(barHeight)).DragWindow()

		ui.ButtonBase().Style(
			s.Width(func() s.Length {
				if st.Revision != nil {
					st.Revision.Get()
				}
				if st.CompactMode {
					return s.Px(190)
				}
				return s.Px(280)
			}),
			s.Height(28),
			s.Padding(0, 10),
			s.Gap(8),
			s.Radius(8),
			s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Surface }),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Border }),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBG), s.BorderColor(accentHalf)),
		).Label("打开快捷命令").Children(func() {
			ui.Icon(theme.IconSearch).Style(
				s.Width(13),
				s.Height(13),
				s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().TextMuted }),
				s.NoShrink(true),
			)
			ui.Text(func() string {
				if st.Revision != nil {
					st.Revision.Get()
				}
				if st.CompactMode {
					return "快捷搜索…"
				}
				return "搜索频道、成员或命令…"
			}).Style(
				s.FontSize(12),
				s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().TextMuted }),
				s.Grow(1),
				s.SingleLine(true),
			)
			ui.Text("Ctrl+K").Style(
				s.FontSize(10.5),
				s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().TextMuted }),
				s.Padding(1, 5),
				s.Radius(4),
				s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Elevated }),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().BorderSubtle }),
				s.SingleLine(true),
			)
		}).OnClick(func() {
			st.Palette.Open.Set(true)
		})
		OfflineInboxButton(st)

		ui.Box().Style(s.Grow(1), s.Height(barHeight)).DragWindow()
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

		bg = p.Elevated.Alpha(0.6)
		border = p.BorderSubtle
		titleColor = p.TextSecondary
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
		return
	}

	ui.Row().Key("srv-tab-"+tab.SessionID).Style(
		s.Height(26),
		s.Padding(0, 6, 0, 8),
		s.Gap(4),
		s.Radius(7),
		s.Align(s.Center),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			_, _, _, _, _, bg, border, _, _ := tabState()
			return s.Of(s.Background(bg), s.BorderColor(border))
		}),
	).Children(func() {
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
				s.FontSize(12.5),
				s.FontWeight(s.Semibold),
				s.TextColor(func() s.Color {
					_, _, _, titleCol, _, _, _, _, _ := tabState()
					return titleCol
				}),
				s.MaxWidth(150),
				s.SingleLine(true),
			)
			ui.Show(func() bool {
				_, _, _, _, _, _, _, statusLabel, _ := tabState()
				return statusLabel != ""
			}, func() {
				ui.Text(func() string {
					_, _, _, _, _, _, _, statusLabel, _ := tabState()
					return statusLabel
				}).Style(
					s.FontSize(10.5),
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
