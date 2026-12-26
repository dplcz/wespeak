package components

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// ChatStage renders the center workspace column: 52px current channel top bar, multi-tab chat &
// separate channel activity toggle, virtualized message stream, and bottom message composer.
func ChatStage(st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Background(p.Base)).Children(func() {
		// Reconnecting or retained disconnected tab banner (if applicable)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if sess.StatusBanner != "" {
			// TODO(mygo 1.0): .Background(p.AwaySoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .BorderColor(p.Away.Alpha(0.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Padding(7, 14), s.Gap(8), s.Align(s.Center), s.Background(p.AwaySoft), s.BorderColor(p.Away.Alpha(0.4)), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Spinner()
				// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(sess.StatusBanner).Style(s.FontSize(12.5), s.TextColor(p.Away), s.Grow(1))
				ui.Button("取消重连").Style(s.Height(24)).OnClick(func() {
					st.Disconnect()
				})
			})
		} else if sess.SessionID != "" && sess.State == service.ConnectionStateDisconnected && !sess.Connecting {
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .BorderColor(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Padding(7, 14), s.Gap(8), s.Align(s.Center), s.Background(p.Elevated), s.BorderColor(p.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				// TODO(mygo 1.0): .Background(p.IdleDot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(p.IdleDot), s.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("与「"+sess.DisplayTitle()+"」的连接已断开，当前仅保留历史记录").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1), s.SingleLine(true))
				ui.Button("重新连接").Style(s.Height(24)).OnClick(func() {
					st.ReconnectSessionTab(sess.SessionID)
				})
				ui.Button("关闭标签").Style(s.Height(24)).OnClick(func() {
					st.CloseSessionTab(sess.SessionID)
				})
			})
		}

		// 52px current channel top bar
		channelTopBar(st, p, sess)

		// Optional server HostBanner (collapsible, safe http/https image + click URL)
		HostBannerStrip(st, p, sess)

		// In-channel experimental VLAN reminder & live quality monitoring strip
		VLANChannelStrip(st, p)

		// Chat tab bar + independent Activity Feed toggle
		chatTabBar(st, p, sess)

		// Main stream: either Activity Feed or Active Chat Tab
		if sess.ShowActivityFeed {
			renderActivityFeed(p, sess)
		} else {
			tab := sess.ActiveChatTab()
			renderMessageStream(st, p, sess, tab)
			renderComposer(st, p, sess, tab)
		}
	})
}

func channelTopBar(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	ch, hasCh := st.OwnChannel()
	me, _ := st.OwnClient()
	chName := "当前频道"
	if hasCh && ch.Name != "" {
		chName = ch.Name
	}

	topH := float32(52)
	padX := float32(14)
	if st.PhoneMode {
		topH = 44
		padX = 12
	}
	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Height(topH), s.NoShrink(true), s.Padding(0, padX), s.Gap(10), s.Align(s.Center), s.Background(p.Base), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		// Channel name, topic, encryption pill
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if hasCh {
				if bmp := st.IconBitmap(ch.IconID); bmp != nil {
					ui.Image(bmp).Style(s.Width(17), s.Height(17), s.Radius(3), s.NoShrink(true)).Label(ch.Name + "图标")
				} else {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconChannel).Style(s.Width(17), s.Height(17), s.TextColor(p.TextMuted), s.NoShrink(true))
				}
			} else {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconChannel).Style(s.Width(17), s.Height(17), s.TextColor(p.TextMuted), s.NoShrink(true))
			}
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(chName).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true), s.MinWidth(0))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if hasCh && ch.VoiceEncrypted {
						// TODO(mygo 1.0): .Background(p.EncryptedSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Row().Style(s.Gap(4), s.Padding(2, 7), s.Radius(999), s.Background(p.EncryptedSoft), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Encrypted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Icon(theme.IconShield).Style(s.Width(11), s.Height(11), s.TextColor(p.Encrypted))
							if !st.PhoneMode {
								// TODO(mygo 1.0): .TextColor(p.Encrypted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("语音已加密").Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Encrypted), s.SingleLine(true))
							}
						})
					}
					if hasCh {
						VLANTopBarBadge(st, p, ch.Name)
					} else if st.VLAN.Status.Enabled {
						VLANTopBarBadge(st, p, "")
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if hasCh && strings.TrimSpace(ch.Topic) != "" {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(ch.Topic).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
				}
			})
		})

		// Conditional Request Talk Power button for moderated channels
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hasCh && ch.NeededTalkPower > 0 && me.TalkPower < ch.NeededTalkPower && !me.TalkPowerGranted {
			lbl := "申请发言"
			if me.TalkPowerRequesting {
				lbl = "取消申请"
			}
			ui.Button(lbl).Style(s.Height(28)).OnClick(func() {
				st.ToggleTalkPower()
			})
		}

		// In PhoneMode, latency pill and inspector toggle live in MobileTopBar.
		if st.PhoneMode {
			return
		}

		// Live latency pill -> Network Status Popover
		pingMs := sess.Server.PingMs
		if sess.LatestStats != nil && sess.LatestStats.Local.PingMs > 0 {
			pingMs = sess.LatestStats.Local.PingMs
		}
		loss := 0.0
		if sess.LatestStats != nil {
			loss = max(sess.LatestStats.Local.PingLossRate, sess.LatestStats.VoiceRX.PacketLossRate)
		}
		dotColor := p.Talking
		if !st.IsConnected() {
			dotColor = p.IdleDot
		} else if pingMs >= 180 || loss >= 0.05 {
			dotColor = p.Danger
		} else if pingMs >= 90 || loss >= 0.015 {
			dotColor = p.Away
		}
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		netBtn := ui.ButtonBase().Key("net-pill").Style(s.Height(28), s.Padding(0, 10), s.Gap(6), s.Radius(999), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Cursor(s.CursorPointer)).Tooltip("查看连接状态").Label("连接状态")
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if netBtn.Hovered() || st.NetPopoverOpen {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			netBtn.Background(p.Hover).Border(1, p.Accent.Alpha(0.5))
		}
		netBtn.Children(func() {
			// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(theme.FormatLatency(pingMs)).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this handler changes st.NetPopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		netBtn.OnClick(func() {
			st.NetPopoverOpen = !st.NetPopoverOpen
			if st.NetPopoverOpen && st.IsConnected() {
				st.RefreshConnectionStats()
			}
		})
		NetworkStatusPopover(st, netBtn)

		// Right Inspector toggle button
		inspBtn := ui.ButtonBase().Key("insp-toggle").Style(s.Width(30), s.Height(30), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
			Tooltip("显示/隐藏详情栏").Label("详情栏")
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if st.Prefs.InspectorOpen {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			inspBtn.Background(p.AccentSoft)
		} else if inspBtn.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			inspBtn.Background(p.Hover)
		}
		inspIconColor := p.TextMuted
		if st.Prefs.InspectorOpen {
			inspIconColor = p.Accent
		}
		inspBtn.Children(func() {
			// TODO(mygo 1.0): .TextColor(inspIconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconPanel).Style(s.Width(15), s.Height(15), s.TextColor(inspIconColor))
		})
		// TODO(mygo 1.0): this handler changes st.Prefs.InspectorOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		inspBtn.OnClick(func() {
			st.Prefs.InspectorOpen = !st.Prefs.InspectorOpen
			st.SavePrefs()
		})
	})
}

func chatTabBar(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	padX := float32(12)
	if st.PhoneMode {
		padX = 8
	}
	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Height(38), s.NoShrink(true), s.Padding(0, padX), s.Gap(6), s.Align(s.Center), s.Background(p.Base), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		var closeTabID string
		renderTabs := func() {
			for _, tab := range sess.ChatTabs {
				active := !sess.ShowActivityFeed && sess.ActiveChatTabID == tab.ID
				btn := ui.Row().Key("tab-"+tab.ID).Style(s.Height(28), s.Padding(0, 10), s.Gap(6), s.Radius(7), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer))
				fg := p.TextMuted
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if active {
					// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					btn.Background(p.Surface).Border(1, p.Border)
					fg = p.Text
				} else if btn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					btn.Background(p.Hover)
					fg = p.TextSecondary
				}
				btn.OnClick(func() {
					sess.SelectChatTab(tab.ID)
				})
				btn.Children(func() {
					title := tab.Title
					if tab.Kind == service.ChatTargetClient {
						title = "@ " + title
					}
					// TODO(mygo 1.0): .FontWeight(chooseWeight(active, 600, 400)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontWeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Weight(chooseWeight(active, 600, 400))), s.TextColor(fg), s.SingleLine(true))
					if tab.Unread > 0 {
						badge := fmt.Sprintf("%d", tab.Unread)
						if tab.Unread > 99 {
							badge = "99+"
						}
						// TODO(mygo 1.0): .Background(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(badge).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)), s.Padding(1, 5), s.Radius(999), s.Background(p.Danger), s.SingleLine(true))
					}
					if tab.Closable {
						xBtn := ui.ButtonBase().Style(s.Width(16), s.Height(16), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label("关闭标签")
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						if xBtn.Hovered() {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							xBtn.Background(p.Hover)
						}
						xBtn.Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Icon(theme.IconClose).Style(s.Width(10), s.Height(10), s.TextColor(p.TextMuted))
						})
						// TODO(mygo 1.0): this handler changes closeTabID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						xBtn.OnClick(func() {
							closeTabID = tab.ID
						})
					}
				})
			}
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.PhoneMode {
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center)).Children(renderTabs)
		} else {
			renderTabs()
			ui.Spacer()
		}
		if closeTabID != "" {
			sess.CloseChatTab(closeTabID)
		}

		// Independent Channel Activity toggle
		actActive := sess.ShowActivityFeed
		actBtn := ui.ButtonBase().Key("tab-activity").Style(s.Height(28), s.Padding(0, 8), s.Gap(5), s.Radius(7), s.NoShrink(true), s.Cursor(s.CursorPointer)).Label("频道动态")
		fg := p.TextMuted
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if actActive {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			actBtn.Background(p.AccentSoft)
			fg = p.Accent
		} else if actBtn.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			actBtn.Background(p.Hover)
			fg = p.TextSecondary
		}
		actBtn.Children(func() {
			// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconActivity).Style(s.Width(13), s.Height(13), s.TextColor(fg))
			actLabel := "频道动态"
			if st.PhoneMode {
				actLabel = "动态"
			}
			// TODO(mygo 1.0): .FontWeight(chooseWeight(actActive, 600, 400)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontWeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(actLabel).Style(s.FontSize(12), s.FontWeight(s.Weight(chooseWeight(actActive, 600, 400))), s.TextColor(fg), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this handler changes sess.ShowActivityFeed, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		actBtn.OnClick(func() {
			sess.ShowActivityFeed = !sess.ShowActivityFeed
		})
	})
}

func renderMessageStream(st *store.AppStore, p *theme.Palette, sess *store.SessionState, tab *store.ChatTab) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if tab == nil {
		ui.Box().Style(s.Grow(1))
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(tab.Messages) == 0 {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted.Alpha(0.6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconChat).Style(s.Width(32), s.Height(32), s.TextColor(p.TextMuted.Alpha(0.6)))
			emptyMsg := "还没有聊天消息，发一句打个招呼吧"
			if tab.Kind == service.ChatTargetServer {
				emptyMsg = "暂无服务器消息"
			} else if tab.Kind == service.ChatTargetClient {
				emptyMsg = "开始和 " + tab.PeerName + " 私聊"
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(emptyMsg).Style(s.FontSize(13.5), s.TextColor(p.TextMuted))
		})
		return
	}

	tab.ListState.Key = func(i int) any { return tab.Messages[i].ID }
	tab.ListState.FollowEnd = true

	ui.Box().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&tab.ListState, len(tab.Messages), func(i int) {
			msg := tab.Messages[i]
			grouped := false
			if i > 0 && !msg.IsPoke && !tab.Messages[i-1].IsPoke &&
				tab.Messages[i-1].SenderID == msg.SenderID &&
				tab.Messages[i-1].SenderUID == msg.SenderUID &&
				msg.At.Sub(tab.Messages[i-1].At) < 3*time.Minute {
				grouped = true
			}
			renderChatRow(st, p, msg, grouped)
		}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(10, 16), s.Gap(4), s.Justify(s.End))

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !tab.ListState.AtEnd() {
			jumpBtn := ui.PrimaryButton("回到底部").Style(s.Position(s.Absolute), s.Right(18), s.Bottom(14), s.Height(28), s.Radius(999))
			jumpBtn.OnClick(func() {
				tab.ListState.ScrollToEnd()
			})
		}
	})
}

func renderChatRow(st *store.AppStore, p *theme.Palette, msg store.ChatMessage, grouped bool) {
	if msg.IsPoke {
		ui.Row().Style(s.Padding(6, 0)).Children(func() {
			// TODO(mygo 1.0): .Background(p.WhisperSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Whisper.Alpha(0.35)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Grow(1), s.Padding(10, 12), s.Gap(10), s.Radius(10), s.Align(s.Center), s.Background(p.WhisperSoft), s.BorderWidth(1), s.BorderColor(p.Whisper.Alpha(0.35))).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Whisper) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconPoke).Style(s.Width(16), s.Height(16), s.TextColor(p.Whisper), s.NoShrink(true))
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(msg.SenderName+" 戳了你一下").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(p.Text))
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(msg.At.Format("15:04")).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.FontFeatures("tnum"))
					})
					if msg.Text != "" {
						maxImgW := float32(320)
						if st.PhoneMode {
							maxImgW = 220
						}
						BBCodeText(st, p, msg.Text, BBCodeOptions{
							FontSize:  13,
							TextColor: p.TextSecondary,
							MaxImgW:   maxImgW,
							MaxImgH:   200,
						})
					}
				})
				ui.Button("回戳").Style(s.Height(26)).OnClick(func() {
					st.SendPoke(msg.SenderID, msg.SenderName, "回戳一下")
				})
			})
		})
		return
	}

	topPad := float32(6)
	if grouped {
		topPad = 1
	}
	ui.Row().Style(s.Padding(topPad, 0, 2, 0), s.Gap(10), s.Align(s.Start)).Children(func() {
		if grouped {
			ui.Box().Style(s.Width(32), s.NoShrink(true))
		} else {
			AvatarBadge(p, msg.SenderUID, st.ClientAvatar(msg.SenderID, msg.SenderUID), msg.SenderName, 32, false, false)
		}
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			if !grouped {
				ui.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
					nameColor := p.Text
					if msg.IsSelf {
						nameColor = p.Accent
					}
					// TODO(mygo 1.0): .TextColor(nameColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(msg.SenderName).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(nameColor), s.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(msg.At.Format("15:04")).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true))
				})
			}
			maxImgW := float32(360)
			if st.PhoneMode {
				maxImgW = 240
			}
			BBCodeText(st, p, msg.Text, BBCodeOptions{
				FontSize:  13.5,
				TextColor: p.Text,
				MaxImgW:   maxImgW,
				MaxImgH:   240,
			})
		})
	})
}

func renderActivityFeed(p *theme.Palette, sess *store.SessionState) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(sess.ActivityFeed) == 0 {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconActivity).Style(s.Width(28), s.Height(28), s.TextColor(p.TextMuted))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("暂无频道动态记录").Style(s.FontSize(13), s.TextColor(p.TextMuted))
		})
		return
	}
	sess.ActivityList.Key = func(i int) any { return sess.ActivityFeed[i].ID }
	sess.ActivityList.FollowEnd = true
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&sess.ActivityList, len(sess.ActivityFeed), func(i int) {
		e := sess.ActivityFeed[i]
		dotColor := p.TextMuted
		switch e.Kind {
		case "join":
			dotColor = p.Talking
		case "leave":
			dotColor = p.Danger
		case "warn":
			dotColor = p.Away
		case "server":
			dotColor = p.Accent
		}
		ui.Row().Style(s.Padding(4, 14), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotColor), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(e.At.Format("15:04:05")).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.TextMuted), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(e.Summary).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1))
		})
	}).Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 0, 8, 0))
}

func renderComposer(st *store.AppStore, p *theme.Palette, sess *store.SessionState, tab *store.ChatTab) {
	if tab == nil {
		return
	}
	padX := float32(14)
	if st.PhoneMode {
		padX = 10
	}
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.NoShrink(true), s.Padding(8, padX, 10, padX), s.Gap(6), s.BorderColor(p.BorderSubtle), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		// Typing indicator on PM tabs
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if tab.Kind == service.ChatTargetClient && tab.PeerClientID != 0 {
			if at, ok := sess.Composing[tab.PeerClientID]; ok && time.Since(at) < 5*time.Second {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tab.PeerName+" 正在输入…").Style(s.FontSize(11.5), s.TextColor(p.TextMuted))
			}
		}

		targetBadge := "发送到 当前频道"
		placeholder := "输入消息，按 Enter 发送…"
		if st.PhoneMode {
			placeholder = "发送到当前频道…"
		}
		switch tab.Kind {
		case service.ChatTargetServer:
			targetBadge = "发送到 全部服务器"
			placeholder = "向服务器所有成员发送消息…"
			if st.PhoneMode {
				placeholder = "发送到服务器…"
			}
		case service.ChatTargetClient:
			targetBadge = "私聊 " + tab.PeerName
			placeholder = "向 " + tab.PeerName + " 发送私聊消息…"
			if st.PhoneMode {
				placeholder = "私聊 " + tab.PeerName + "…"
			}
		}

		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !st.PhoneMode {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(targetBadge).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.TextSecondary), s.Padding(4, 8), s.Radius(6), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.SingleLine(true), s.NoShrink(true))
			}

			in := bbcodeTextInput("chat-in-"+tab.ID, &tab.Draft, p, bbcodeInputOptions{
				label:       "聊天消息输入框",
				placeholder: placeholder,
				popupAbove:  true,
				grow:        1,
				hasMinWidth: true,
				minWidth:    0,
				phoneMode:   st.PhoneMode,
				history:     tab.RecentSentMessages(st.Prefs.ChatHistoryLimit),
				historyRev:  tab.SentRevision,
			})
			canSend := strings.TrimSpace(tab.Draft) != "" && st.IsConnected()
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if in.Submitted() && canSend {
				st.SendActiveChatMessage()
			}
			btnH := float32(32)
			if st.PhoneMode {
				btnH = 36
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if tab.Kind == service.ChatTargetClient && tab.PeerClientID != 0 {
				pokeLbl := "戳一戳"
				if st.PhoneMode {
					pokeLbl = "戳"
				}
				ui.Button(pokeLbl).Disabled(!st.IsConnected()).Style(s.Height(btnH)).OnClick(func() {
					if cl, ok := sess.ClientsByID[tab.PeerClientID]; ok {
						st.OpenPokeModal(cl)
					} else {
						st.SendPoke(tab.PeerClientID, tab.PeerName, "")
					}
				})
			}
			ui.PrimaryButton("发送").Disabled(!canSend).Style(s.Height(btnH)).OnClick(func() {
				st.SendActiveChatMessage()
			})
		})
	})
}

func chooseWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}
