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

type bannerKey struct {
	banner       string
	disconnected bool
	title        string
	dark         bool
}

type streamViewKey struct {
	showActivity bool
	tabID        string
	phone        bool
}

type chatRowItem struct {
	msg     store.ChatMessage
	grouped bool
}

type topBarIconKey struct {
	bmp   *ui.Bitmap
	label string
	dark  bool
}

type vlanBadgeKey struct {
	hasCh   bool
	chName  string
	enabled bool
	dark    bool
}

// ChatStage renders the center workspace column: 52px current channel top bar, multi-tab chat &
// separate channel activity toggle, virtualized message stream, and bottom message composer.
func ChatStage(st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.Background(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().Base
		}),
	).Children(func() {
		// Reconnecting or retained disconnected tab banner (if applicable)
		ui.DynamicOn(func() bannerKey {
			st.Revision.Get()
			cur := st.Session()
			return bannerKey{
				banner:       cur.StatusBanner,
				disconnected: cur.SessionID != "" && cur.State == service.ConnectionStateDisconnected && !cur.Connecting,
				title:        cur.DisplayTitle(),
				dark:         st.PaletteTokens().Dark,
			}
		}, func(k bannerKey) {
			curP := st.PaletteTokens()
			if k.banner != "" {
				ui.Row().Style(
					s.Padding(7, 14),
					s.Gap(8),
					s.Align(s.Center),
					s.Background(curP.AwaySoft),
					s.BorderColor(curP.Away.Alpha(0.4)),
					s.BorderWidth(0, 0, 1, 0),
				).Children(func() {
					ui.Spinner()
					ui.Text(k.banner).Style(s.FontSize(12.5), s.TextColor(curP.Away), s.Grow(1))
					ui.Button("取消重连").Style(s.Height(24)).OnClick(func() {
						st.Disconnect()
						st.Bump()
					})
				})
				return
			}
			if k.disconnected {
				ui.Row().Style(
					s.Padding(7, 14),
					s.Gap(8),
					s.Align(s.Center),
					s.Background(curP.Elevated),
					s.BorderColor(curP.Border),
					s.BorderWidth(0, 0, 1, 0),
				).Children(func() {
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(curP.IdleDot), s.NoShrink(true))
					ui.Text("与「"+k.title+"」的连接已断开，当前仅保留历史记录").Style(s.FontSize(12.5), s.TextColor(curP.TextSecondary), s.Grow(1), s.SingleLine(true))
					ui.Button("重新连接").Style(s.Height(24)).OnClick(func() {
						st.ReconnectSessionTab(st.Session().SessionID)
						st.Bump()
					})
					ui.Button("关闭标签").Style(s.Height(24)).OnClick(func() {
						st.CloseSessionTab(st.Session().SessionID)
						st.Bump()
					})
				})
			}
		})

		// 52px current channel top bar
		channelTopBar(st, p, sess)

		// Optional server HostBanner (collapsible, safe http/https image + click URL)
		HostBannerStrip(st, p, sess)

		// In-channel experimental VLAN reminder & live quality monitoring strip
		VLANChannelStrip(st, p)

		// Collapsible FEAT-030 screen-share stage / remote share notification strip
		ScreenShareStage(st)

		// Chat tab bar + independent Activity Feed toggle
		chatTabBar(st, p, sess)

		// Main stream: either Activity Feed or Active Chat Tab (keyed so typing/messages never remount composer)
		ui.DynamicOn(func() streamViewKey {
			st.Revision.Get()
			cur := st.Session()
			tabID := ""
			if !cur.ShowActivityFeed {
				if tab := cur.ActiveChatTab(); tab != nil {
					tabID = tab.ID
				}
			}
			return streamViewKey{
				showActivity: cur.ShowActivityFeed,
				tabID:        tabID,
				phone:        st.PhoneMode,
			}
		}, func(k streamViewKey) {
			cur := st.Session()
			curP := st.PaletteTokens()
			if k.showActivity {
				renderActivityFeedWithStore(st, curP, cur)
				return
			}
			tab := cur.ActiveChatTab()
			renderMessageStream(st, curP, cur, tab)
			renderComposer(st, curP, cur, tab)
		})
	})
}

func channelTopBar(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	topH := float32(52)
	padX := float32(14)
	if st.PhoneMode {
		topH = 44
		padX = 12
	}
	ui.Row().Style(
		s.Height(topH),
		s.NoShrink(true),
		s.Padding(0, padX),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().Base
		}),
		s.BorderColor(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().BorderSubtle
		}),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		// Channel name, topic, encryption pill
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.DynamicOn(func() topBarIconKey {
				st.Revision.Get()
				ch, hasCh := st.OwnChannel()
				var bmp *ui.Bitmap
				label := ""
				if hasCh {
					bmp = st.IconBitmap(ch.IconID)
					label = ch.Name + "图标"
				}
				return topBarIconKey{bmp: bmp, label: label, dark: st.PaletteTokens().Dark}
			}, func(k topBarIconKey) {
				if k.bmp != nil {
					ui.Image(k.bmp).Style(s.Width(17), s.Height(17), s.Radius(3), s.NoShrink(true)).Label(k.label)
				} else {
					ui.Icon(theme.IconChannel).Style(s.Width(17), s.Height(17), s.TextColor(st.PaletteTokens().TextMuted), s.NoShrink(true))
				}
			})
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(func() string {
						st.Revision.Get()
						if ch, hasCh := st.OwnChannel(); hasCh && ch.Name != "" {
							return ch.Name
						}
						return "当前频道"
					}).Style(
						s.FontSize(15),
						s.FontWeight(s.Bold),
						s.TextColor(func() s.Color {
							st.Revision.Get()
							return st.PaletteTokens().Text
						}),
						s.SingleLine(true),
						s.MinWidth(0),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						ch, hasCh := st.OwnChannel()
						return hasCh && ch.VoiceEncrypted
					}, func() {
						ui.Row().Style(
							s.Gap(4),
							s.Padding(2, 7),
							s.Radius(999),
							s.Background(func() s.Color {
								st.Revision.Get()
								return st.PaletteTokens().EncryptedSoft
							}),
							s.Align(s.Center),
							s.NoShrink(true),
						).Children(func() {
							ui.Icon(theme.IconShield).Style(s.Width(11), s.Height(11), s.TextColor(func() s.Color {
								st.Revision.Get()
								return st.PaletteTokens().Encrypted
							}))
							if !st.PhoneMode {
								ui.Text("语音已加密").Style(s.FontSize(11), s.FontWeight(500), s.TextColor(func() s.Color {
									st.Revision.Get()
									return st.PaletteTokens().Encrypted
								}), s.SingleLine(true))
							}
						})
					})
					ui.DynamicOn(func() vlanBadgeKey {
						st.Revision.Get()
						ch, hasCh := st.OwnChannel()
						return vlanBadgeKey{
							hasCh:   hasCh,
							chName:  ch.Name,
							enabled: st.VLAN.Status.Enabled,
							dark:    st.PaletteTokens().Dark,
						}
					}, func(k vlanBadgeKey) {
						curP := st.PaletteTokens()
						if k.hasCh {
							VLANTopBarBadge(st, curP, k.chName)
						} else if k.enabled {
							VLANTopBarBadge(st, curP, "")
						}
					})
				})
				ui.Show(func() bool {
					st.Revision.Get()
					ch, hasCh := st.OwnChannel()
					return hasCh && strings.TrimSpace(ch.Topic) != ""
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						ch, _ := st.OwnChannel()
						return ch.Topic
					}).Style(
						s.FontSize(12),
						s.TextColor(func() s.Color {
							st.Revision.Get()
							return st.PaletteTokens().TextMuted
						}),
						s.SingleLine(true),
					)
				})
			})
		})

		// Conditional Request Talk Power button for moderated channels
		ui.Show(func() bool {
			st.Revision.Get()
			ch, hasCh := st.OwnChannel()
			me, _ := st.OwnClient()
			return hasCh && ch.NeededTalkPower > 0 && me.TalkPower < ch.NeededTalkPower && !me.TalkPowerGranted
		}, func() {
			ui.Button(func() string {
				st.Revision.Get()
				if me, _ := st.OwnClient(); me.TalkPowerRequesting {
					return "取消申请"
				}
				return "申请发言"
			}).Style(s.Height(28)).OnClick(func() {
				st.ToggleTalkPower()
				st.Bump()
			})
		})

		// In PhoneMode, latency pill and inspector toggle live in MobileTopBar.
		if st.PhoneMode {
			return
		}

		// Live latency pill -> Network Status Popover
		netHover := ui.NewSignal(false)
		netBtn := ui.ButtonBase().Key("net-pill").Style(
			s.Height(28),
			s.Padding(0, 10),
			s.Gap(6),
			s.Radius(999),
			s.BorderWidth(1),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				st.Revision.Get()
				curP := st.PaletteTokens()
				if netHover.Get() || st.NetPopoverOpen {
					return curP.Hover
				}
				return curP.Surface
			}),
			s.BorderColor(func() s.Color {
				st.Revision.Get()
				curP := st.PaletteTokens()
				if netHover.Get() || st.NetPopoverOpen {
					return curP.Accent.Alpha(0.5)
				}
				return curP.Border
			}),
		).Tooltip("查看连接状态").Label("连接状态").OnHover(netHover.Set).OnClick(func() {
			st.NetPopoverOpen = !st.NetPopoverOpen
			if st.NetPopoverOpen && st.IsConnected() {
				st.RefreshConnectionStats()
			}
			st.Bump()
		})
		netBtn.Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.NoShrink(true), s.Background(func() s.Color {
				st.Revision.Get()
				curP := st.PaletteTokens()
				curSess := st.Session()
				pingMs := curSess.Server.PingMs
				if curSess.LatestStats != nil && curSess.LatestStats.Local.PingMs > 0 {
					pingMs = curSess.LatestStats.Local.PingMs
				}
				loss := 0.0
				if curSess.LatestStats != nil {
					loss = max(curSess.LatestStats.Local.PingLossRate, curSess.LatestStats.VoiceRX.PacketLossRate)
				}
				if !st.IsConnected() {
					return curP.IdleDot
				}
				if pingMs >= 180 || loss >= 0.05 {
					return curP.Danger
				}
				if pingMs >= 90 || loss >= 0.015 {
					return curP.Away
				}
				return curP.Talking
			}))
			ui.Text(func() string {
				st.Revision.Get()
				curSess := st.Session()
				pingMs := curSess.Server.PingMs
				if curSess.LatestStats != nil && curSess.LatestStats.Local.PingMs > 0 {
					pingMs = curSess.LatestStats.Local.PingMs
				}
				return theme.FormatLatency(pingMs)
			}).Style(
				s.FontSize(12),
				s.FontWeight(500),
				s.FontFeatures("tnum"),
				s.TextColor(func() s.Color {
					st.Revision.Get()
					return st.PaletteTokens().Text
				}),
				s.SingleLine(true),
			)
		})
		NetworkStatusPopover(st, netBtn)

		// Right Inspector toggle button
		inspHover := ui.NewSignal(false)
		inspBtn := ui.ButtonBase().Key("insp-toggle").Style(
			s.Width(30),
			s.Height(30),
			s.Radius(7),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				st.Revision.Get()
				curP := st.PaletteTokens()
				if st.Prefs.InspectorOpen {
					return s.Background(curP.AccentSoft)
				}
				if inspHover.Get() {
					return s.Background(curP.Hover)
				}
				return s.Attr{}
			}),
		).Tooltip("显示/隐藏详情栏").Label("详情栏").OnHover(inspHover.Set).OnClick(func() {
			st.Prefs.InspectorOpen = !st.Prefs.InspectorOpen
			st.SavePrefs()
			st.Bump()
		})
		inspBtn.Children(func() {
			ui.Icon(theme.IconPanel).Style(s.Width(15), s.Height(15), s.TextColor(func() s.Color {
				st.Revision.Get()
				curP := st.PaletteTokens()
				if st.Prefs.InspectorOpen {
					return curP.Accent
				}
				return curP.TextMuted
			}))
		})
	})
	_ = p
	_ = sess
}

func chatTabBar(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	padX := float32(12)
	if st.PhoneMode {
		padX = 8
	}
	ui.Row().Style(
		s.Height(38),
		s.NoShrink(true),
		s.Padding(0, padX),
		s.Gap(6),
		s.Align(s.Center),
		s.Background(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().Base
		}),
		s.BorderColor(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().BorderSubtle
		}),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		tabIDs := func() []string {
			st.Revision.Get()
			cur := st.Session()
			ids := make([]string, len(cur.ChatTabs))
			for i, tab := range cur.ChatTabs {
				ids[i] = tab.ID
			}
			return ids
		}
		findTab := func(id string) *store.ChatTab {
			cur := st.Session()
			for _, tab := range cur.ChatTabs {
				if tab.ID == id {
					return tab
				}
			}
			return nil
		}
		renderTabs := func() {
			ui.For(tabIDs, func(id string) string { return id }, func(tabID string) {
				hover := ui.NewSignal(false)
				isActive := func() bool {
					st.Revision.Get()
					cur := st.Session()
					return !cur.ShowActivityFeed && cur.ActiveChatTabID == tabID
				}
				btn := ui.Row().Key("tab-"+tabID).Style(
					s.Height(28),
					s.Padding(0, 10),
					s.Gap(6),
					s.Radius(7),
					s.Align(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						st.Revision.Get()
						curP := st.PaletteTokens()
						if isActive() {
							return s.Of(s.Background(curP.Surface), s.BorderWidth(1), s.BorderColor(curP.Border))
						}
						if hover.Get() {
							return s.Background(curP.Hover)
						}
						return s.Attr{}
					}),
				).OnHover(hover.Set).OnClick(func() {
					st.Session().SelectChatTab(tabID)
					st.Bump()
				})
				btn.Children(func() {
					ui.Text(func() string {
						st.Revision.Get()
						tab := findTab(tabID)
						if tab == nil {
							return ""
						}
						if tab.Kind == service.ChatTargetClient {
							return "@ " + tab.Title
						}
						return tab.Title
					}).Style(
						s.FontSize(12.5),
						s.FontWeight(func() s.Weight {
							return s.Weight(chooseWeight(isActive(), 600, 400))
						}),
						s.TextColor(func() s.Color {
							st.Revision.Get()
							curP := st.PaletteTokens()
							if isActive() {
								return curP.Text
							}
							if hover.Get() {
								return curP.TextSecondary
							}
							return curP.TextMuted
						}),
						s.SingleLine(true),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						tab := findTab(tabID)
						return tab != nil && tab.Unread > 0
					}, func() {
						ui.Text(func() string {
							st.Revision.Get()
							tab := findTab(tabID)
							if tab == nil || tab.Unread <= 0 {
								return ""
							}
							if tab.Unread > 99 {
								return "99+"
							}
							return fmt.Sprintf("%d", tab.Unread)
						}).Style(
							s.FontSize(10),
							s.FontWeight(s.Bold),
							s.TextColor(s.RGB(255, 255, 255)),
							s.Padding(1, 5),
							s.Radius(999),
							s.Background(func() s.Color {
								st.Revision.Get()
								return st.PaletteTokens().Danger
							}),
							s.SingleLine(true),
						)
					})
					ui.Show(func() bool {
						st.Revision.Get()
						tab := findTab(tabID)
						return tab != nil && tab.Closable
					}, func() {
						xHover := ui.NewSignal(false)
						xBtn := ui.ButtonBase().Style(
							s.Width(16),
							s.Height(16),
							s.Radius(4),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								st.Revision.Get()
								if xHover.Get() {
									return s.Background(st.PaletteTokens().Hover)
								}
								return s.Attr{}
							}),
						).Label("关闭标签").OnHover(xHover.Set).OnClick(func() {
							st.Session().CloseChatTab(tabID)
							st.Bump()
						})
						xBtn.Children(func() {
							ui.Icon(theme.IconClose).Style(s.Width(10), s.Height(10), s.TextColor(func() s.Color {
								st.Revision.Get()
								return st.PaletteTokens().TextMuted
							}))
						})
					})
				})
			})
		}

		if st.PhoneMode {
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center)).Children(renderTabs)
		} else {
			renderTabs()
			ui.Spacer()
		}

		// Independent Channel Activity toggle
		actHover := ui.NewSignal(false)
		actActive := func() bool {
			st.Revision.Get()
			return st.Session().ShowActivityFeed
		}
		actFG := func() s.Color {
			st.Revision.Get()
			curP := st.PaletteTokens()
			if st.Session().ShowActivityFeed {
				return curP.Accent
			}
			if actHover.Get() {
				return curP.TextSecondary
			}
			return curP.TextMuted
		}
		actBtn := ui.ButtonBase().Key("tab-activity").Style(
			s.Height(28),
			s.Padding(0, 8),
			s.Gap(5),
			s.Radius(7),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				st.Revision.Get()
				curP := st.PaletteTokens()
				if st.Session().ShowActivityFeed {
					return s.Background(curP.AccentSoft)
				}
				if actHover.Get() {
					return s.Background(curP.Hover)
				}
				return s.Attr{}
			}),
		).Label("频道动态").OnHover(actHover.Set).OnClick(func() {
			cur := st.Session()
			cur.ShowActivityFeed = !cur.ShowActivityFeed
			st.Bump()
		})
		actBtn.Children(func() {
			ui.Icon(theme.IconActivity).Style(s.Width(13), s.Height(13), s.TextColor(actFG))
			actLabel := "频道动态"
			if st.PhoneMode {
				actLabel = "动态"
			}
			ui.Text(actLabel).Style(
				s.FontSize(12),
				s.FontWeight(func() s.Weight {
					return s.Weight(chooseWeight(actActive(), 600, 400))
				}),
				s.TextColor(actFG),
				s.SingleLine(true),
			)
		})
	})
	_ = p
	_ = sess
}

func renderMessageStream(st *store.AppStore, p *theme.Palette, sess *store.SessionState, tab *store.ChatTab) {
	if tab == nil {
		ui.Box().Style(s.Grow(1))
		return
	}
	tabID := tab.ID
	liveTab := func() *store.ChatTab {
		cur := st.Session()
		for _, t := range cur.ChatTabs {
			if t.ID == tabID {
				return t
			}
		}
		return tab
	}

	ui.Show(func() bool {
		st.Revision.Get()
		t := liveTab()
		return t == nil || len(t.Messages) == 0
	}, func() {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(theme.IconChat).Style(s.Width(32), s.Height(32), s.TextColor(func() s.Color {
				st.Revision.Get()
				return st.PaletteTokens().TextMuted.Alpha(0.6)
			}))
			ui.Text(func() string {
				st.Revision.Get()
				t := liveTab()
				if t != nil && t.Kind == service.ChatTargetServer {
					return "暂无服务器消息"
				}
				if t != nil && t.Kind == service.ChatTargetClient {
					return "开始和 " + t.PeerName + " 私聊"
				}
				return "还没有聊天消息，发一句打个招呼吧"
			}).Style(s.FontSize(13.5), s.TextColor(func() s.Color {
				st.Revision.Get()
				return st.PaletteTokens().TextMuted
			}))
		})
	}, func() {
		ui.Box().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			itemsFn := func() []chatRowItem {
				st.Revision.Get()
				t := liveTab()
				if t == nil {
					return nil
				}
				out := make([]chatRowItem, len(t.Messages))
				for i, msg := range t.Messages {
					grouped := false
					if i > 0 && !msg.IsPoke && !t.Messages[i-1].IsPoke &&
						t.Messages[i-1].SenderID == msg.SenderID &&
						t.Messages[i-1].SenderUID == msg.SenderUID &&
						msg.At.Sub(t.Messages[i-1].At) < 3*time.Minute {
						grouped = true
					}
					out[i] = chatRowItem{msg: msg, grouped: grouped}
				}
				return out
			}
			list := ui.List(itemsFn, func(it chatRowItem) uint64 { return it.msg.ID }, func(it chatRowItem, _ ui.ListRow) {
				ui.DynamicOn(func() struct {
					msg     store.ChatMessage
					grouped bool
					dark    bool
					phone   bool
					avatar  *ui.Bitmap
				} {
					st.Revision.Get()
					return struct {
						msg     store.ChatMessage
						grouped bool
						dark    bool
						phone   bool
						avatar  *ui.Bitmap
					}{
						msg:     it.msg,
						grouped: it.grouped,
						dark:    st.PaletteTokens().Dark,
						phone:   st.PhoneMode,
						avatar:  st.ClientAvatar(it.msg.SenderID, it.msg.SenderUID),
					}
				}, func(k struct {
					msg     store.ChatMessage
					grouped bool
					dark    bool
					phone   bool
					avatar  *ui.Bitmap
				}) {
					renderChatRow(st, st.PaletteTokens(), k.msg, k.grouped)
				})
			})
			if tab.ListState.FollowEnd {
				list.FollowEnd()
			}
			list.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(10, 16), s.Gap(4), s.Justify(s.End))

			ui.Watch(func() uint64 {
				st.Revision.Get()
				t := liveTab()
				if t == nil {
					return 0
				}
				return t.ListState.ScrollToEndSeq
			}, func(v, prev uint64) {
				if v != prev && v != 0 {
					list.ScrollToEnd()
				}
			})

			ui.Show(func() bool { return !list.AtEnd() }, func() {
				ui.PrimaryButton("回到底部").Style(s.Position(s.Absolute), s.Right(18), s.Bottom(14), s.Height(28), s.Radius(999)).OnClick(func() {
					if t := liveTab(); t != nil {
						t.ListState.RequestScrollToEnd()
					}
					list.ScrollToEnd()
					st.Bump()
				})
			})
		})
	})
	_ = p
	_ = sess
}

func renderChatRow(st *store.AppStore, p *theme.Palette, msg store.ChatMessage, grouped bool) {
	if msg.IsPoke {
		ui.Row().Style(s.Padding(6, 0)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Padding(10, 12), s.Gap(10), s.Radius(10), s.Align(s.Center), s.Background(p.WhisperSoft), s.BorderWidth(1), s.BorderColor(p.Whisper.Alpha(0.35))).Children(func() {
				ui.Icon(theme.IconPoke).Style(s.Width(16), s.Height(16), s.TextColor(p.Whisper), s.NoShrink(true))
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
						ui.Text(msg.SenderName+" 戳了你一下").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(p.Text))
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
					st.Bump()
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
					ui.Text(msg.SenderName).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(nameColor), s.SingleLine(true))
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
	renderActivityFeedWithStore(nil, p, sess)
}

func renderActivityFeedWithStore(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	revGet := func() {
		if st != nil && st.Revision != nil {
			st.Revision.Get()
		}
	}
	palette := func() *theme.Palette {
		if st != nil {
			return st.PaletteTokens()
		}
		return p
	}
	ui.Show(func() bool {
		revGet()
		return len(sess.ActivityFeed) == 0
	}, func() {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(theme.IconActivity).Style(s.Width(28), s.Height(28), s.TextColor(func() s.Color {
				revGet()
				return palette().TextMuted
			}))
			ui.Text("暂无频道动态记录").Style(s.FontSize(13), s.TextColor(func() s.Color {
				revGet()
				return palette().TextMuted
			}))
		})
	}, func() {
		itemsFn := func() []store.ActivityEntry {
			revGet()
			return sess.ActivityFeed
		}
		list := ui.List(itemsFn, func(e store.ActivityEntry) uint64 { return e.ID }, func(e store.ActivityEntry, _ ui.ListRow) {
			dotColor := func() s.Color {
				revGet()
				curP := palette()
				switch e.Kind {
				case "join":
					return curP.Talking
				case "leave":
					return curP.Danger
				case "warn":
					return curP.Away
				case "server":
					return curP.Accent
				default:
					return curP.TextMuted
				}
			}
			ui.Row().Style(s.Padding(4, 14), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotColor), s.NoShrink(true))
				ui.Text(e.At.Format("15:04:05")).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(func() s.Color {
					revGet()
					return palette().TextMuted
				}), s.NoShrink(true))
				ui.Text(e.Summary).Style(s.FontSize(12.5), s.TextColor(func() s.Color {
					revGet()
					return palette().TextSecondary
				}), s.Grow(1))
			})
		})
		if sess.ActivityList.FollowEnd {
			list.FollowEnd()
		}
		list.Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 0, 8, 0))
		if st != nil {
			ui.Watch(func() uint64 {
				st.Revision.Get()
				return sess.ActivityList.ScrollToEndSeq
			}, func(v, prev uint64) {
				if v != prev && v != 0 {
					list.ScrollToEnd()
				}
			})
		}
	})
}

func renderComposer(st *store.AppStore, p *theme.Palette, sess *store.SessionState, tab *store.ChatTab) {
	if tab == nil {
		return
	}
	padX := float32(14)
	if st.PhoneMode {
		padX = 10
	}
	ui.Column().Style(
		s.NoShrink(true),
		s.Padding(8, padX, 10, padX),
		s.Gap(6),
		s.BorderColor(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().BorderSubtle
		}),
		s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		// Typing indicator on PM tabs
		if tab.Kind == service.ChatTargetClient && tab.PeerClientID != 0 {
			ui.Show(func() bool {
				st.Revision.Get()
				at, ok := sess.Composing[tab.PeerClientID]
				return ok && time.Since(at) < 5*time.Second
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return tab.PeerName + " 正在输入…"
				}).Style(s.FontSize(11.5), s.TextColor(func() s.Color {
					st.Revision.Get()
					return st.PaletteTokens().TextMuted
				}))
			})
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
			if !st.PhoneMode {
				ui.Text(targetBadge).Style(
					s.FontSize(11.5),
					s.FontWeight(500),
					s.TextColor(func() s.Color {
						st.Revision.Get()
						return st.PaletteTokens().TextSecondary
					}),
					s.Padding(4, 8),
					s.Radius(6),
					s.Background(func() s.Color {
						st.Revision.Get()
						return st.PaletteTokens().Surface
					}),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						st.Revision.Get()
						return st.PaletteTokens().Border
					}),
					s.SingleLine(true),
					s.NoShrink(true),
				)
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
				syncRev:     st.Revision,
				getHistory:  func() []string { return tab.RecentSentMessages(st.Prefs.ChatHistoryLimit) },
				getHistRev:  func() uint64 { return tab.SentRevision },
			})
			in.OnChange(func() {
				st.Bump()
			})
			in.OnSubmit(func() {
				if strings.TrimSpace(tab.Draft) != "" && st.IsConnected() {
					st.SendActiveChatMessage()
					st.Bump()
				}
			})

			canSend := func() bool {
				st.Revision.Get()
				return strings.TrimSpace(tab.Draft) != "" && st.IsConnected()
			}
			btnH := float32(32)
			if st.PhoneMode {
				btnH = 36
			}
			if tab.Kind == service.ChatTargetClient && tab.PeerClientID != 0 {
				pokeLbl := "戳一戳"
				if st.PhoneMode {
					pokeLbl = "戳"
				}
				ui.Button(pokeLbl).Disabled(func() bool {
					st.Revision.Get()
					return !st.IsConnected()
				}).Style(s.Height(btnH)).OnClick(func() {
					if cl, ok := sess.ClientsByID[tab.PeerClientID]; ok {
						st.OpenPokeModal(cl)
					} else {
						st.SendPoke(tab.PeerClientID, tab.PeerName, "")
					}
					st.Bump()
				})
			}
			ui.PrimaryButton("发送").Disabled(func() bool { return !canSend() }).Style(s.Height(btnH)).OnClick(func() {
				st.SendActiveChatMessage()
				st.Bump()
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
