package views

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// WorkspaceView renders either the Disconnected Welcome / Quick-Start Hub or the Connected
// workspace (3-column adaptive desktop/tablet split or full-screen Channel/Chat tabs on phone).
func WorkspaceView(st *store.AppStore) {
	if !st.IsSessionActive() && !st.HasSelectedSession() {
		if st.PhoneMode {
			mobileWelcomeHubView(st)
			return
		}
		welcomeHubView(st)
		return
	}
	if st.PhoneMode {
		mobileConnectedWorkspaceView(st)
		return
	}
	connectedWorkspaceView(st)
}

func mobileWelcomeHubView(st *store.AppStore) {
	p := st.PaletteTokens()

	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Background(p.Base), s.Padding(14, 14, 18, 14), s.Gap(14)).Children(func() {
		// Compact hero intro
		ui.Column().Style(s.Gap(3)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("开始语音频道通话").Style(s.FontSize(19), s.FontWeight(s.Bold), s.TextColor(p.Text))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("输入服务器地址快速进入，或从常用书签一键连接").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
		})

		// Full-width Quick Connect card
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Percent(100)), s.Padding(14), s.Gap(12), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconBrand).Style(s.Width(17), s.Height(17), s.TextColor(p.Accent))
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("快速直连").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text))
			})
			components.QuickConnectFormBody(st)
		})

		// Favorite Bookmarks section (single-column cards)
		ui.Column().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("常用书签").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
				ui.Button("管理书签").Style(s.Height(30)).OnClick(func() {
					st.Navigate(store.PageBookmarks)
				})
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(st.Bookmarks) == 0 {
				// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(s.Width(s.Percent(100)), s.Padding(20, 14), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconBookmark).Style(s.Width(26), s.Height(26), s.TextColor(p.TextMuted))
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("暂无常用书签").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("添加常去的语音服务器，下次一步直达").Style(s.FontSize(12), s.TextColor(p.TextMuted), s.TextAlign(s.Center))
					ui.Button("新建书签").Style(s.Height(34)).OnClick(func() {
						st.OpenNewBookmarkModal()
					})
				})
			} else {
				limit := min(4, len(st.Bookmarks))
				for i := 0; i < limit; i++ {
					bm := st.Bookmarks[i]
					// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					card := ui.Row().Key("mob-fav-"+bm.ID).Style(s.Width(s.Percent(100)), s.Padding(12, 14), s.Gap(10), s.Radius(12), s.Align(s.Center), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Cursor(s.CursorPointer))
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if card.Hovered() {
						// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						card.Background(p.Elevated).Border(1, p.Accent.Alpha(0.6))
					}
					card.OnClick(func() {
						st.ConnectBookmark(bm.ID)
					})
					card.Children(func() {
						// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Width(34), s.Height(34), s.Radius(8), s.Background(p.AccentSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Icon(theme.IconServer).Style(s.Width(16), s.Height(16), s.TextColor(p.Accent))
						})
						ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(bm.Name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(bm.Address).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
						})
						// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("连接 →").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(p.Accent), s.NoShrink(true), s.SingleLine(true))
					})
				}
			}
		})

		// Compact Audio Ready card (no single-row truncation on narrow screens)
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		audioCard := ui.Row().Style(s.Width(s.Percent(100)), s.Padding(12, 14), s.Gap(10), s.Radius(12), s.Align(s.Center), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Cursor(s.CursorPointer))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if audioCard.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			audioCard.Background(p.Elevated)
		}
		audioCard.OnClick(func() {
			st.Navigate(store.PageAudio)
		})
		audioCard.Children(func() {
			// TODO(mygo 1.0): .Background(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(p.Talking), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconMic).Style(s.Width(16), s.Height(16), s.TextColor(p.TextSecondary), s.NoShrink(true))
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("音频与试麦设置").Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode)).Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.SingleLine(true))
			})
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconChevronR).Style(s.Width(16), s.Height(16), s.TextColor(p.TextMuted), s.NoShrink(true))
		})
	})
}

func mobileConnectedWorkspaceView(st *store.AppStore) {
	p := st.PaletteTokens()
	unread := st.TotalUnreadMessages()

	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Background(p.Base)).Children(func() {
		// Full-width Channel / Chat mode switcher bar
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Height(42), s.NoShrink(true), s.Padding(5, 12), s.Gap(8), s.Align(s.Center), s.Background(p.Surface), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			renderMobileWorkspacePill(p, "mob-ws-ch", theme.IconChannel, "频道", 0,
				st.MobileWorkspaceTab == store.MobileTabChannels,
				func() { st.MobileWorkspaceTab = store.MobileTabChannels })
			renderMobileWorkspacePill(p, "mob-ws-chat", theme.IconChat, "聊天", unread,
				st.MobileWorkspaceTab == store.MobileTabChat,
				func() { st.MobileWorkspaceTab = store.MobileTabChat })
		})

		// Active full-width pane
		ui.Box().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			if st.MobileWorkspaceTab == store.MobileTabChat {
				components.ChatStage(st)
			} else {
				components.ChannelTreePane(st)
			}
		})
	})
}

func renderMobileWorkspacePill(p *theme.Palette, key string, icon *ui.SVG, label string, badgeCount int, active bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Style(s.Grow(1), s.Basis(0), s.Height(32), s.Radius(8), s.Gap(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label(label)
	fg := p.TextSecondary
	if active {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.45))
		fg = p.Accent
	} else {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Elevated).Border(1, p.BorderSubtle)
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(fg), s.NoShrink(true))
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true))
		if badgeCount > 0 {
			badge := fmt.Sprintf("%d", badgeCount)
			if badgeCount > 99 {
				badge = "99+"
			}
			// TODO(mygo 1.0): .Background(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(badge).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)), s.Padding(1, 5), s.Radius(999), s.Background(p.Danger), s.SingleLine(true))
		}
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func welcomeHubView(st *store.AppStore) {
	p := st.PaletteTokens()

	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Base)).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(28, 36), s.Gap(22)).Children(func() {
			// Hero intro
			ui.Column().Style(s.Gap(4)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("开始语音频道通话").Style(s.FontSize(24), s.FontWeight(s.Bold), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("输入服务器地址快速进入，或从常用书签一键连接").Style(s.FontSize(13.5), s.TextColor(p.TextMuted))
			})

			// 2-column responsive layout: Quick Connect card + Favorite Bookmarks 2x2 grid
			ui.Row().Style(s.Gap(20), s.Align(s.Start), s.Wrap(true)).Children(func() {
				// Left: Quick Connect card
				// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(s.Basis(380), s.Grow(1), s.MaxWidth(460), s.Padding(20), s.Gap(14), s.Radius(14), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Icon(theme.IconBrand).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("快速直连").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text))
					})
					components.QuickConnectFormBody(st)
				})

				// Right: Favorite Bookmarks 2x2 grid
				ui.Column().Style(s.Basis(380), s.Grow(1), s.Gap(12)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("常用书签").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
						ui.Button("管理书签").Style(s.Height(28)).OnClick(func() {
							st.Navigate(store.PageBookmarks)
						})
					})

					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if len(st.Bookmarks) == 0 {
						// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Column().Style(s.Height(220), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Radius(14), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Icon(theme.IconBookmark).Style(s.Width(30), s.Height(30), s.TextColor(p.TextMuted))
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("暂无常用书签").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("添加常去的语音服务器，下次一步直达").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
							ui.Button("新建书签").OnClick(func() {
								st.OpenNewBookmarkModal()
							})
						})
					} else {
						limit := min(4, len(st.Bookmarks))
						ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(12)).Children(func() {
							for i := 0; i < limit; i++ {
								bm := st.Bookmarks[i]
								// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								card := ui.Column().Key("fav-"+bm.ID).Style(s.Padding(14), s.Gap(8), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Cursor(s.CursorPointer))
								// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
								if card.Hovered() {
									// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
									// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
									card.Background(p.Elevated).Border(1, p.Accent.Alpha(0.6))
								}
								card.OnClick(func() {
									st.ConnectBookmark(bm.ID)
								})
								card.Children(func() {
									ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
										// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Box().Style(s.Width(28), s.Height(28), s.Radius(7), s.Background(p.AccentSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
											// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
											ui.Icon(theme.IconServer).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent))
										})
										// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(bm.Name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true))
									})
									// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(bm.Address).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
									if bm.Nickname != "" {
										// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text("昵称："+bm.Nickname).Style(s.FontSize(11.5), s.TextColor(p.TextSecondary), s.SingleLine(true))
									}
									ui.Row().Style(s.Justify(s.End)).Children(func() {
										// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text("一键连接 →").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Accent))
									})
								})
							}
						})
					}
				})
			})
		})

		// Bottom Microphone Ready Status Bar
		micName := "系统默认麦克风"
		for _, d := range st.CaptureDevices {
			if (st.Settings.Audio.InputDevice == "" && d.IsDefault) || d.ID == st.Settings.Audio.InputDevice {
				micName = theme.DeviceDisplayName(d.Name, d.IsDefault)
				break
			}
		}
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Height(44), s.NoShrink(true), s.Padding(0, 24), s.Gap(10), s.Align(s.Center), s.Background(p.Surface), s.BorderColor(p.BorderSubtle), s.BorderWidth(1, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): .Background(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(p.Talking), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconMic).Style(s.Width(14), s.Height(14), s.TextColor(p.TextSecondary), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("麦克风就绪："+micName).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("·").Style(s.TextColor(p.TextMuted))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode)).Style(s.FontSize(12.5), s.TextColor(p.TextMuted), s.SingleLine(true))
			ui.Spacer()
			ui.Button("试麦与音频设置 →").Style(s.Height(28)).OnClick(func() {
				st.Navigate(store.PageAudio)
			})
		})
	})
}

func connectedWorkspaceView(st *store.AppStore) {
	p := st.PaletteTokens()
	leftW := st.Prefs.LeftSplitWidth
	if leftW < 230 {
		leftW = 284
	}

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Primary horizontal split: Left Channel Tree + (Center Chat + optional Right Inspector)
		// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep leftW in a *ui.Signal and pass it
		// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
		split := ui.Split(&leftW, func() {
			components.ChannelTreePane(st)
		}, func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Prefs.InspectorOpen && !st.CompactMode {
				rightW := st.Prefs.RightInspectorWidth
				if rightW < 250 {
					rightW = 296
				}
				// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep rightW in a *ui.Signal and pass it
				// TODO(mygo 1.0): SplitSecond is a split's .Second in 1.0, called before Style
				inner := ui.Split(&rightW, func() {
					components.ChatStage(st)
				}, func() {
					components.InspectorPane(st)
				}).SplitSecond().SplitReset(296).Style(s.Width(s.Fill), s.Height(s.Fill))
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if inner.Changed() {
					st.Prefs.RightInspectorWidth = rightW
					st.SavePrefs()
				}
			} else {
				components.ChatStage(st)
			}
		}).SplitReset(284).Style(s.Width(s.Fill), s.Height(s.Fill))
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if split.Changed() {
			st.Prefs.LeftSplitWidth = leftW
			st.SavePrefs()
		}

		// Compact window (< 1120px): slide-over inspector drawer when opened
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.CompactMode && st.Prefs.InspectorOpen {
			backdrop := ui.Box().Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(0, 0, 0, 0.35)))
			// TODO(mygo 1.0): this handler changes st.Prefs.InspectorOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			backdrop.OnClick(func() {
				st.Prefs.InspectorOpen = false
				st.SavePrefs()
			})
			// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Width(300), s.Shadow(s.BoxShadow{X: -4, Y: 0, Blur: 20, Spread: 0, Color: s.RGBA(0, 0, 0, 0.3)}), s.Background(p.Surface)).Children(func() {
				components.InspectorPane(st)
			})
		}
	})
}
