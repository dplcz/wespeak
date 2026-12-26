package components

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// ChatStage renders the center workspace column: 52px current channel top bar, multi-tab chat &
// separate channel activity toggle, virtualized message stream, and bottom message composer.
func ChatStage(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	ui.Column(c).Fill().MinWidth(0).Background(p.Base).Children(func() {
		// Reconnecting or retained disconnected tab banner (if applicable)
		if sess.StatusBanner != "" {
			ui.Row(c).Padding(7, 14).Gap(8).AlignItems(ui.Center).Background(p.AwaySoft).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Away.Alpha(0.4)).Children(func() {
				ui.Spinner(c)
				ui.Text(c, sess.StatusBanner).FontSize(12.5).TextColor(p.Away).Grow(1)
				if ui.Button(c, "取消重连").Height(24).Clicked() {
					st.Disconnect()
				}
			})
		} else if sess.SessionID != "" && sess.State == service.ConnectionStateDisconnected && !sess.Connecting {
			ui.Row(c).Padding(7, 14).Gap(8).AlignItems(ui.Center).Background(p.Elevated).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(p.IdleDot).Shrink(0)
				ui.Text(c, "与「"+sess.DisplayTitle()+"」的连接已断开，当前仅保留历史记录").FontSize(12.5).TextColor(p.TextSecondary).Grow(1).SingleLine()
				if ui.Button(c, "重新连接").Height(24).Clicked() {
					st.ReconnectSessionTab(sess.SessionID)
				}
				if ui.Button(c, "关闭标签").Height(24).Clicked() {
					st.CloseSessionTab(sess.SessionID)
				}
			})
		}

		// 52px current channel top bar
		channelTopBar(c, st, p, sess)

		// Optional server HostBanner (collapsible, safe http/https image + click URL)
		HostBannerStrip(c, st, p, sess)

		// In-channel experimental VLAN reminder & live quality monitoring strip
		VLANChannelStrip(c, st, p)

		// Chat tab bar + independent Activity Feed toggle
		chatTabBar(c, st, p, sess)

		// Main stream: either Activity Feed or Active Chat Tab
		if sess.ShowActivityFeed {
			renderActivityFeed(c, p, sess)
		} else {
			tab := sess.ActiveChatTab()
			renderMessageStream(c, st, p, sess, tab)
			renderComposer(c, st, p, sess, tab)
		}
	})
}

func channelTopBar(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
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
	ui.Row(c).Height(topH).Shrink(0).Padding(0, padX).Gap(10).AlignItems(ui.Center).
		Background(p.Base).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
		// Channel name, topic, encryption pill
		ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			if hasCh {
				if bmp := st.IconBitmap(ch.IconID); bmp != nil {
					ui.Image(c, bmp).Size(17, 17).Radius(3).Shrink(0).Label(ch.Name + "图标")
				} else {
					ui.Icon(c, theme.IconChannel).Size(17, 17).TextColor(p.TextMuted).Shrink(0)
				}
			} else {
				ui.Icon(c, theme.IconChannel).Size(17, 17).TextColor(p.TextMuted).Shrink(0)
			}
			ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, chName).FontSize(15).Bold().TextColor(p.Text).SingleLine().MinWidth(0)
					if hasCh && ch.VoiceEncrypted {
						ui.Row(c).Gap(4).Padding(2, 7).Radius(999).Background(p.EncryptedSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Icon(c, theme.IconShield).Size(11, 11).TextColor(p.Encrypted)
							if !st.PhoneMode {
								ui.Text(c, "语音已加密").FontSize(11).FontWeight(500).TextColor(p.Encrypted).SingleLine()
							}
						})
					}
					if hasCh {
						VLANTopBarBadge(c, st, p, ch.Name)
					} else if st.VLAN.Status.Enabled {
						VLANTopBarBadge(c, st, p, "")
					}
				})
				if hasCh && strings.TrimSpace(ch.Topic) != "" {
					ui.Text(c, ch.Topic).FontSize(12).TextColor(p.TextMuted).SingleLine()
				}
			})
		})

		// Conditional Request Talk Power button for moderated channels
		if hasCh && ch.NeededTalkPower > 0 && me.TalkPower < ch.NeededTalkPower && !me.TalkPowerGranted {
			lbl := "申请发言"
			if me.TalkPowerRequesting {
				lbl = "取消申请"
			}
			if ui.Button(c, lbl).Height(28).Clicked() {
				st.ToggleTalkPower()
			}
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
		netBtn := ui.ButtonBase(c.Key("net-pill")).Height(28).Padding(0, 10).Gap(6).Radius(999).
			Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer).Tooltip("查看连接状态").Label("连接状态")
		if netBtn.Hovered() || st.NetPopoverOpen {
			netBtn.Background(p.Hover).Border(1, p.Accent.Alpha(0.5))
		}
		netBtn.Children(func() {
			ui.Box(c).Size(7, 7).Radius(4).Background(dotColor).Shrink(0)
			ui.Text(c, theme.FormatLatency(pingMs)).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.Text).SingleLine()
		})
		if netBtn.Clicked() {
			st.NetPopoverOpen = !st.NetPopoverOpen
			if st.NetPopoverOpen && st.IsConnected() {
				st.RefreshConnectionStats()
			}
		}
		NetworkStatusPopover(c, st, netBtn)

		// Right Inspector toggle button
		inspBtn := ui.ButtonBase(c.Key("insp-toggle")).Size(30, 30).Radius(7).Center().Cursor(ui.CursorPointer).
			Tooltip("显示/隐藏详情栏").Label("详情栏")
		if st.Prefs.InspectorOpen {
			inspBtn.Background(p.AccentSoft)
		} else if inspBtn.Hovered() {
			inspBtn.Background(p.Hover)
		}
		inspIconColor := p.TextMuted
		if st.Prefs.InspectorOpen {
			inspIconColor = p.Accent
		}
		inspBtn.Children(func() {
			ui.Icon(c, theme.IconPanel).Size(15, 15).TextColor(inspIconColor)
		})
		if inspBtn.Clicked() {
			st.Prefs.InspectorOpen = !st.Prefs.InspectorOpen
			st.SavePrefs()
		}
	})
}

func chatTabBar(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	padX := float32(12)
	if st.PhoneMode {
		padX = 8
	}
	ui.Row(c).Height(38).Shrink(0).Padding(0, padX).Gap(6).AlignItems(ui.Center).
		Background(p.Base).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
		var closeTabID string
		renderTabs := func() {
			for _, tab := range sess.ChatTabs {
				active := !sess.ShowActivityFeed && sess.ActiveChatTabID == tab.ID
				btn := ui.Row(c.Key("tab-"+tab.ID)).Height(28).Padding(0, 10).Gap(6).Radius(7).
					AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
				fg := p.TextMuted
				if active {
					btn.Background(p.Surface).Border(1, p.Border)
					fg = p.Text
				} else if btn.Hovered() {
					btn.Background(p.Hover)
					fg = p.TextSecondary
				}
				if btn.Clicked() {
					sess.SelectChatTab(tab.ID)
				}
				btn.Children(func() {
					title := tab.Title
					if tab.Kind == service.ChatTargetClient {
						title = "@ " + title
					}
					ui.Text(c, title).FontSize(12.5).FontWeight(chooseWeight(active, 600, 400)).TextColor(fg).SingleLine()
					if tab.Unread > 0 {
						badge := fmt.Sprintf("%d", tab.Unread)
						if tab.Unread > 99 {
							badge = "99+"
						}
						ui.Text(c, badge).FontSize(10).Bold().TextColor(ui.RGB(255, 255, 255)).
							Padding(1, 5).Radius(999).Background(p.Danger).SingleLine()
					}
					if tab.Closable {
						xBtn := ui.ButtonBase(c).Size(16, 16).Radius(4).Center().Cursor(ui.CursorPointer).Label("关闭标签")
						if xBtn.Hovered() {
							xBtn.Background(p.Hover)
						}
						xBtn.Children(func() {
							ui.Icon(c, theme.IconClose).Size(10, 10).TextColor(p.TextMuted)
						})
						if xBtn.Clicked() {
							closeTabID = tab.ID
						}
					}
				})
			}
		}

		if st.PhoneMode {
			ui.ScrollHorizontal(c).Grow(1).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(renderTabs)
		} else {
			renderTabs()
			ui.Spacer(c)
		}
		if closeTabID != "" {
			sess.CloseChatTab(closeTabID)
		}

		// Independent Channel Activity toggle
		actActive := sess.ShowActivityFeed
		actBtn := ui.ButtonBase(c.Key("tab-activity")).Height(28).Padding(0, 8).Gap(5).Radius(7).
			Shrink(0).Cursor(ui.CursorPointer).Label("频道动态")
		fg := p.TextMuted
		if actActive {
			actBtn.Background(p.AccentSoft)
			fg = p.Accent
		} else if actBtn.Hovered() {
			actBtn.Background(p.Hover)
			fg = p.TextSecondary
		}
		actBtn.Children(func() {
			ui.Icon(c, theme.IconActivity).Size(13, 13).TextColor(fg)
			actLabel := "频道动态"
			if st.PhoneMode {
				actLabel = "动态"
			}
			ui.Text(c, actLabel).FontSize(12).FontWeight(chooseWeight(actActive, 600, 400)).TextColor(fg).SingleLine()
		})
		if actBtn.Clicked() {
			sess.ShowActivityFeed = !sess.ShowActivityFeed
		}
	})
}

func renderMessageStream(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, tab *store.ChatTab) {
	if tab == nil {
		ui.Box(c).Grow(1)
		return
	}
	if len(tab.Messages) == 0 {
		ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
			ui.Icon(c, theme.IconChat).Size(32, 32).TextColor(p.TextMuted.Alpha(0.6))
			emptyMsg := "还没有聊天消息，发一句打个招呼吧"
			if tab.Kind == service.ChatTargetServer {
				emptyMsg = "暂无服务器消息"
			} else if tab.Kind == service.ChatTargetClient {
				emptyMsg = "开始和 " + tab.PeerName + " 私聊"
			}
			ui.Text(c, emptyMsg).FontSize(13.5).TextColor(p.TextMuted)
		})
		return
	}

	tab.ListState.Key = func(i int) any { return tab.Messages[i].ID }
	tab.ListState.FollowEnd = true

	ui.Box(c).Grow(1).MinHeight(0).Children(func() {
		ui.List(c, &tab.ListState, len(tab.Messages), func(i int) {
			msg := tab.Messages[i]
			grouped := false
			if i > 0 && !msg.IsPoke && !tab.Messages[i-1].IsPoke &&
				tab.Messages[i-1].SenderID == msg.SenderID &&
				tab.Messages[i-1].SenderUID == msg.SenderUID &&
				msg.At.Sub(tab.Messages[i-1].At) < 3*time.Minute {
				grouped = true
			}
			renderChatRow(c, st, p, msg, grouped)
		}).Fill().Padding(10, 16).Gap(4).Justify(ui.End)

		if !tab.ListState.AtEnd() {
			jumpBtn := ui.PrimaryButton(c, "回到底部").Absolute().Right(18).Bottom(14).Height(28).Radius(999)
			if jumpBtn.Clicked() {
				tab.ListState.ScrollToEnd()
			}
		}
	})
}

func renderChatRow(c *ui.Context, st *store.AppStore, p *theme.Palette, msg store.ChatMessage, grouped bool) {
	if msg.IsPoke {
		ui.Row(c).Padding(6, 0).Children(func() {
			ui.Row(c).Grow(1).Padding(10, 12).Gap(10).Radius(10).AlignItems(ui.Center).
				Background(p.WhisperSoft).Border(1, p.Whisper.Alpha(0.35)).Children(func() {
				ui.Icon(c, theme.IconPoke).Size(16, 16).TextColor(p.Whisper).Shrink(0)
				ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
						ui.Text(c, msg.SenderName+" 戳了你一下").FontSize(13).Bold().TextColor(p.Text)
						ui.Text(c, msg.At.Format("15:04")).FontSize(11).TextColor(p.TextMuted).FontFeatures("tnum")
					})
					if msg.Text != "" {
						maxImgW := float32(320)
						if st.PhoneMode {
							maxImgW = 220
						}
						BBCodeText(c, st, p, msg.Text, BBCodeOptions{
							FontSize:  13,
							TextColor: p.TextSecondary,
							MaxImgW:   maxImgW,
							MaxImgH:   200,
						})
					}
				})
				if ui.Button(c, "回戳").Height(26).Clicked() {
					st.SendPoke(msg.SenderID, msg.SenderName, "回戳一下")
				}
			})
		})
		return
	}

	topPad := float32(6)
	if grouped {
		topPad = 1
	}
	ui.Row(c).Padding(topPad, 0, 2, 0).Gap(10).AlignItems(ui.Start).Children(func() {
		if grouped {
			ui.Box(c).Width(32).Shrink(0)
		} else {
			AvatarBadge(c, p, msg.SenderUID, st.ClientAvatar(msg.SenderID, msg.SenderUID), msg.SenderName, 32, false, false)
		}
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			if !grouped {
				ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
					nameColor := p.Text
					if msg.IsSelf {
						nameColor = p.Accent
					}
					ui.Text(c, msg.SenderName).FontSize(13).Bold().TextColor(nameColor).SingleLine()
					ui.Text(c, msg.At.Format("15:04")).FontSize(11).TextColor(p.TextMuted).FontFeatures("tnum").SingleLine()
				})
			}
			maxImgW := float32(360)
			if st.PhoneMode {
				maxImgW = 240
			}
			BBCodeText(c, st, p, msg.Text, BBCodeOptions{
				FontSize:  13.5,
				TextColor: p.Text,
				MaxImgW:   maxImgW,
				MaxImgH:   240,
			})
		})
	})
}

func renderActivityFeed(c *ui.Context, p *theme.Palette, sess *store.SessionState) {
	if len(sess.ActivityFeed) == 0 {
		ui.Column(c).Grow(1).Center().Gap(6).Children(func() {
			ui.Icon(c, theme.IconActivity).Size(28, 28).TextColor(p.TextMuted)
			ui.Text(c, "暂无频道动态记录").FontSize(13).TextColor(p.TextMuted)
		})
		return
	}
	sess.ActivityList.Key = func(i int) any { return sess.ActivityFeed[i].ID }
	sess.ActivityList.FollowEnd = true
	ui.List(c, &sess.ActivityList, len(sess.ActivityFeed), func(i int) {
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
		ui.Row(c).Padding(4, 14).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
			ui.Text(c, e.At.Format("15:04:05")).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).Shrink(0)
			ui.Text(c, e.Summary).FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
		})
	}).Grow(1).MinHeight(0).PaddingY(8)
}

func renderComposer(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, tab *store.ChatTab) {
	if tab == nil {
		return
	}
	padX := float32(14)
	if st.PhoneMode {
		padX = 10
	}
	ui.Column(c).Shrink(0).Padding(8, padX, 10, padX).Gap(6).
		BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
		// Typing indicator on PM tabs
		if tab.Kind == service.ChatTargetClient && tab.PeerClientID != 0 {
			if at, ok := sess.Composing[tab.PeerClientID]; ok && time.Since(at) < 5*time.Second {
				ui.Text(c, tab.PeerName+" 正在输入…").FontSize(11.5).TextColor(p.TextMuted)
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

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if !st.PhoneMode {
				ui.Text(c, targetBadge).FontSize(11.5).FontWeight(500).TextColor(p.TextSecondary).
					Padding(4, 8).Radius(6).Background(p.Surface).Border(1, p.Border).SingleLine().Shrink(0)
			}

			in := bbcodeTextInput(c, "chat-in-"+tab.ID, &tab.Draft, p, bbcodeInputOptions{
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
			if in.Submitted() && canSend {
				st.SendActiveChatMessage()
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
				if ui.Button(c, pokeLbl).Disabled(!st.IsConnected()).Height(btnH).Clicked() {
					if cl, ok := sess.ClientsByID[tab.PeerClientID]; ok {
						st.OpenPokeModal(cl)
					} else {
						st.SendPoke(tab.PeerClientID, tab.PeerName, "")
					}
				}
			}
			if ui.PrimaryButton(c, "发送").Disabled(!canSend).Height(btnH).Clicked() {
				st.SendActiveChatMessage()
			}
		})
	})
}

func chooseWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}
