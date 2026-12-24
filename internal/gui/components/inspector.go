package components

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// InspectorPane renders the collapsible 3-state right contextual details panel:
// Member detail, Channel detail, or Server detail.
func InspectorPane(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	root := ui.Column(c).Fill().MinHeight(0).Background(p.Surface)
	if !st.PhoneMode {
		root.BorderWidth(0, 0, 0, 1).BorderColor(p.BorderSubtle)
	}
	root.Children(func() {
		// Inspector header
		headerTitle := "服务器详情"
		switch sess.InspectorKind {
		case store.InspectClient:
			headerTitle = "成员详情"
		case store.InspectChannel:
			headerTitle = "频道详情"
		}
		headerH := float32(52)
		if st.PhoneMode {
			headerH = 44
		}
		ui.Row(c).Height(headerH).Shrink(0).Padding(0, 12, 0, 16).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Text(c, headerTitle).FontSize(14).Bold().TextColor(p.Text).Grow(1)
			closeBtn := ui.ButtonBase(c).Size(28, 28).Radius(6).Center().Cursor(ui.CursorPointer).
				Tooltip("收起详情栏").Label("收起详情栏")
			if closeBtn.Hovered() {
				closeBtn.Background(p.Hover)
			}
			closeBtn.Children(func() {
				ui.Icon(c, theme.IconClose).Size(14, 14).TextColor(p.TextMuted)
			})
			if closeBtn.Clicked() {
				if st.PhoneMode {
					st.MobileInspectorOpen = false
				} else {
					st.Prefs.InspectorOpen = false
					st.SavePrefs()
				}
			}
		})

		ui.Scroll(c).Grow(1).MinHeight(0).Padding(16).Gap(16).Children(func() {
			switch sess.InspectorKind {
			case store.InspectClient:
				if cl, ok := sess.ClientsByID[sess.InspectClientID]; ok {
					renderClientInspector(c, st, p, sess, cl)
					return
				}
				renderServerInspector(c, st, p, sess)
			case store.InspectChannel:
				if ch, ok := sess.ChannelsByID[sess.InspectChannelID]; ok {
					renderChannelInspector(c, st, p, sess, ch)
					return
				}
				renderServerInspector(c, st, p, sess)
			default:
				renderServerInspector(c, st, p, sess)
			}
		})
	})
}

func renderClientInspector(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, cl service.ClientDTO) {
	isSelf := cl.ID == sess.OwnClientID
	talk := sess.Talkers[cl.ID]
	talking, whispering := talk.Talking, talk.Whispering

	// Hero profile header
	ui.Column(c).AlignItems(ui.Center).Gap(8).Padding(8, 0).Children(func() {
		AvatarBadge(c, p, cl.UID, st.ClientAvatar(cl.ID, cl.UID), cl.Name, 58, talking, whispering)
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, cl.Name).FontSize(16).Bold().TextColor(p.Text)
			if bmp := st.IconBitmap(cl.IconID); bmp != nil {
				ui.Image(c, bmp).Size(16, 16).Radius(3).Shrink(0).Tooltip("成员图标").Label(cl.Name + "图标")
			}
			if cl.CountryCode != "" {
				ui.Text(c, strings.ToUpper(cl.CountryCode)).FontSize(10.5).Bold().TextColor(p.TextMuted).
					Padding(1, 5).Radius(4).Background(p.Elevated)
			}
		})
		status := clientStatusLine(cl, talking, whispering)
		ui.Text(c, status).FontSize(12).TextColor(p.TextMuted)
		if cl.IsRecording || cl.IsChannelCommander {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() { clientFlags(c, p, cl, true) })
		}
	})

	// Quick actions
	if !isSelf {
		ui.Row(c).Gap(8).Children(func() {
			if ui.PrimaryButton(c, "发私聊").Grow(1).Height(30).Clicked() {
				st.OpenPrivateChat(cl)
			}
			if ui.Button(c, "戳一戳").Grow(1).Height(30).Clicked() {
				st.OpenPokeModal(cl)
			}
			if ui.Button(c, "悄悄话").Grow(1).Height(30).Clicked() {
				st.QuickSetWhisperClient(cl)
			}
		})

		if ui.Button(c, "发离线消息").Height(30).Disabled(!st.IsConnected() || cl.UID == "").Clicked() {
			st.ComposeOfflineMessage(cl.UID)
		}

		// Per-user playback volume slider (0% ~ 400% + Reset)
		inspectorCard(c, p, "TA 的通话音量", func() {
			vol := st.UserVolumeFor(cl.UID)
			pct := math.Round(vol * 100)
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "%.0f%%", pct).FontSize(14).Bold().FontFeatures("tnum").TextColor(p.Text).Grow(1)
				if ui.Button(c, "复位").Disabled(!st.HasCustomUserVolume(cl.UID)).Height(24).Clicked() {
					st.ResetUserVolume(cl)
				}
			})
			if ui.Slider(c, &vol, 0, 4.0).WidthPercent(100).Changed() {
				st.SetUserVolume(cl, vol)
			}
			ui.Row(c).Children(func() {
				ui.Text(c, "0%").FontSize(11).TextColor(p.TextMuted)
				ui.Spacer(c)
				ui.Text(c, "200%").FontSize(11).TextColor(p.TextMuted)
				ui.Spacer(c)
				ui.Text(c, "400%").FontSize(11).TextColor(p.TextMuted)
			})
		})
	} else {
		if ui.Button(c, "编辑个人资料与离开状态").WidthPercent(100).Height(32).Clicked() {
			st.OpenProfileModal()
		}
	}

	// Groups & roles
	srvGroups := sess.ClientServerGroups(cl)
	chGroup, hasChGroup := sess.ClientChannelGroup(cl)
	if len(srvGroups) > 0 || hasChGroup || sess.State == service.ConnectionStateConnected {
		inspectorCard(c, p, "所属分组", func() {
			if len(srvGroups) > 0 || hasChGroup {
				ui.Row(c).Wrap().Gap(6).Children(func() {
					for _, g := range srvGroups {
						ui.Row(c).Gap(4).Padding(3, 8).Radius(6).Background(p.AccentSoft).AlignItems(ui.Center).Children(func() {
							if bmp := st.IconBitmap(g.IconID); bmp != nil {
								ui.Image(c, bmp).Size(14, 14).Radius(2).Shrink(0).Label(g.Name + "图标")
							} else if svg, col, ok := builtinGroupIcon(g.IconID, p); ok {
								ui.Icon(c, svg).Size(12, 12).TextColor(col).Shrink(0).Label(g.Name + "图标")
							}
							ui.Text(c, g.Name).FontSize(11.5).FontWeight(500).TextColor(p.Accent).SingleLine()
						})
					}
					if hasChGroup {
						ui.Row(c).Gap(4).Padding(3, 8).Radius(6).Background(p.Elevated).Border(1, p.BorderSubtle).AlignItems(ui.Center).Children(func() {
							if bmp := st.IconBitmap(chGroup.IconID); bmp != nil {
								ui.Image(c, bmp).Size(14, 14).Radius(2).Shrink(0).Label(chGroup.Name + "图标")
							} else if svg, col, ok := builtinGroupIcon(chGroup.IconID, p); ok {
								ui.Icon(c, svg).Size(12, 12).TextColor(col).Shrink(0).Label(chGroup.Name + "图标")
							}
							ui.Text(c, chGroup.Name).FontSize(11.5).TextColor(p.TextSecondary).SingleLine()
						})
					}
				})
			}
			if sess.State == service.ConnectionStateConnected {
				if ui.Button(c, "管理分组").WidthPercent(100).Height(28).Clicked() {
					st.OpenClientGroupsModal(cl)
				}
			}
		})
	}

	// Description & identity info
	inspectorCard(c, p, "基本资料", func() {
		if strings.TrimSpace(cl.Description) != "" {
			ui.Text(c, cl.Description).FontSize(12.5).TextColor(p.TextSecondary).Selectable()
			ui.Divider(c)
		}
		if cl.UID != "" {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "身份标识").FontSize(12).TextColor(p.TextMuted).Width(64)
				ui.Text(c, theme.ShortUID(cl.UID)).FontSize(12).TextColor(p.TextSecondary).Grow(1).SingleLine()
				copyBtn := ui.ButtonBase(c).Size(24, 24).Radius(5).Center().Cursor(ui.CursorPointer).Tooltip("复制完整身份标识").Label("复制")
				if copyBtn.Hovered() {
					copyBtn.Background(p.Hover)
				}
				copyBtn.Children(func() { ui.Icon(c, theme.IconCopy).Size(12, 12).TextColor(p.TextMuted) })
				if copyBtn.Clicked() {
					c.WriteClipboard(cl.UID)
					st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
				}
			})
		}
		if sess.ClientDetail != nil && sess.ClientDetail.Client.ID == cl.ID {
			if sess.ClientDetail.ChannelName != "" {
				kvRow(c, p, "所在频道", sess.ClientDetail.ChannelName)
			}
			if cs := sess.ClientDetail.ConnectionStats; cs != nil {
				if cs.ConnectedMs != nil && *cs.ConnectedMs > 0 {
					kvRow(c, p, "在线时长", theme.FormatDurationShort(*cs.ConnectedMs))
				}
				if cs.PingMs != nil && *cs.PingMs > 0 {
					kvRow(c, p, "当前延迟", theme.FormatLatency(*cs.PingMs))
				}
				if cs.C2SPacketlossTotal > 0 {
					kvRow(c, p, "丢包率", fmt.Sprintf("%.1f%%", cs.C2SPacketlossTotal*100))
				}
			}
		}
		if cl.Platform != "" {
			kvRow(c, p, "设备平台", cl.Platform)
		}
	})

	if !isSelf && sess.State == service.ConnectionStateConnected {
		inspectorCard(c, p, "管理操作", func() {
			talkLbl := "授予发言权"
			if cl.TalkPowerGranted {
				talkLbl = "撤销发言权"
			}
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "拉到当前频道").Disabled(sess.OwnChannelID == 0 || cl.ChannelID == sess.OwnChannelID).Grow(1).Height(30).Clicked() {
					st.MoveClientToOwnChannel(cl)
				}
				if ui.Button(c, "移动频道").Grow(1).Height(30).Clicked() {
					st.OpenMoveClientModal(cl)
				}
			})
			if ui.Button(c, talkLbl).WidthPercent(100).Height(30).Clicked() {
				st.ToggleClientTalkPower(cl)
			}
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "踢出频道").Grow(1).Height(30).Clicked() {
					st.OpenKickModal(cl, "channel")
				}
				if ui.Button(c, "踢出服务器").Grow(1).Height(30).Clicked() {
					st.OpenKickModal(cl, "server")
				}
				if ui.Button(c, "封禁").Grow(1).Height(30).Clicked() {
					st.OpenBanModal(cl)
				}
			})
		})
	}
}

func renderChannelInspector(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, ch service.ChannelDTO) {
	isCurrent := ch.ID == sess.OwnChannelID
	members := len(sess.ClientsByCh[ch.ID])

	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if bmp := st.IconBitmap(ch.IconID); bmp != nil {
				ui.Image(c, bmp).Size(18, 18).Radius(4).Shrink(0).Label(ch.Name + "图标")
			} else {
				ui.Icon(c, theme.IconChannel).Size(18, 18).TextColor(p.Accent)
			}
			ui.Text(c, ch.Name).FontSize(16).Bold().TextColor(p.Text).Grow(1)
		})
		if strings.TrimSpace(ch.Topic) != "" {
			ui.Text(c, ch.Topic).FontSize(13).TextColor(p.TextSecondary)
		}
		// Concise capability pills
		ui.Row(c).Wrap().Gap(6).Padding(4, 0, 0, 0).Children(func() {
			if ch.VoiceEncrypted {
				ui.Text(c, "语音已加密").FontSize(11).TextColor(p.Encrypted).Padding(2, 8).Radius(999).Background(p.EncryptedSoft)
			}
			if ch.HasPassword {
				ui.Text(c, "需要密码").FontSize(11).TextColor(p.Away).Padding(2, 8).Radius(999).Background(p.AwaySoft)
			}
			if theme.IsMusicChannel(ch.Codec) {
				ui.Text(c, "音乐模式").FontSize(11).TextColor(p.Accent).Padding(2, 8).Radius(999).Background(p.AccentSoft)
			}
			if ch.NeededTalkPower > 0 {
				ui.Text(c, "需申请发言").FontSize(11).TextColor(p.Away).Padding(2, 8).Radius(999).Background(p.AwaySoft)
			}
		})
	})

	// Quick actions
	ui.Column(c).Gap(8).Children(func() {
		if !isCurrent {
			if ui.PrimaryButton(c, "加入此频道").WidthPercent(100).Height(32).Clicked() {
				st.RequestJoinChannel(ch)
			}
		}
		ui.Row(c).Gap(8).Children(func() {
			subLbl := "显示成员"
			if ch.Subscribed {
				subLbl = "收起成员"
			}
			if ui.Button(c, subLbl).Grow(1).Height(30).Clicked() {
				st.ToggleChannelSubscription(ch)
			}
			if ui.Button(c, "设为悄悄话频道").Grow(1).Height(30).Clicked() {
				st.QuickSetWhisperChannel(ch)
			}
		})
	})

	inspectorCard(c, p, "频道概况", func() {
		kvRow(c, p, "当前成员", fmt.Sprintf("%d 人", members))
		if ch.MaxClients != "" && ch.MaxClients != "-1" {
			kvRow(c, p, "人数上限", ch.MaxClients+" 人")
		} else {
			kvRow(c, p, "人数上限", "不限")
		}
	})

	desc := ch.Description
	if sess.ChannelDetail != nil && sess.ChannelDetail.Channel.ID == ch.ID && sess.ChannelDetail.Channel.Description != "" {
		desc = sess.ChannelDetail.Channel.Description
	}
	if strings.TrimSpace(desc) != "" {
		inspectorCard(c, p, "频道说明", func() {
			BBCodeText(c, st, p, desc, BBCodeOptions{
				FontSize:  12.5,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	}

	if sess.State == service.ConnectionStateConnected {
		_, _, _, canUp, canDown := sess.ChannelMoveNeighbors(ch.ID)
		inspectorCard(c, p, "频道管理", func() {
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "新建子频道").Grow(1).Height(30).Clicked() {
					cp := ch
					st.OpenCreateChannelModal(&cp)
				}
				if ui.Button(c, "编辑频道").Grow(1).Height(30).Clicked() {
					st.OpenEditChannelModal(ch)
				}
			})
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "上移").Disabled(!canUp).Grow(1).Height(30).Clicked() {
					st.MoveChannelStep(ch, -1)
				}
				if ui.Button(c, "下移").Disabled(!canDown).Grow(1).Height(30).Clicked() {
					st.MoveChannelStep(ch, 1)
				}
				if ui.Button(c, "移动频道").Grow(1).Height(30).Clicked() {
					st.OpenMoveChannelModal(ch)
				}
			})
			if ui.Button(c, "删除频道").Disabled(ch.IsDefault).WidthPercent(100).Height(30).Clicked() {
				st.OpenDeleteChannelModal(ch)
			}
		})
	}
}

func renderServerInspector(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	srv := sess.Server
	name := srv.Name
	if name == "" {
		name = "语音服务器"
	}
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if bmp := st.IconBitmap(srv.IconID); bmp != nil {
				ui.Image(c, bmp).Size(18, 18).Radius(4).Shrink(0).Label("服务器图标")
			} else {
				ui.Icon(c, theme.IconServer).Size(18, 18).TextColor(p.Accent)
			}
			ui.Text(c, name).FontSize(16).Bold().TextColor(p.Text).Grow(1)
		})
		if srv.Platform != "" {
			ui.Text(c, srv.Platform).FontSize(12).TextColor(p.TextMuted)
		}
	})

	inspectorCard(c, p, "服务器概况", func() {
		online := srv.VisibleClientCount
		if srv.OnlineClients != nil && int(*srv.OnlineClients) > online {
			online = int(*srv.OnlineClients)
		}
		if srv.MaxClients > 0 {
			kvRow(c, p, "在线人数", fmt.Sprintf("%d / %d", online, srv.MaxClients))
		} else {
			kvRow(c, p, "在线人数", fmt.Sprintf("%d 人", online))
		}
		kvRow(c, p, "频道总数", fmt.Sprintf("%d 个", srv.ChannelCount))
		if srv.UptimeMs != nil && *srv.UptimeMs > 0 {
			kvRow(c, p, "运行时长", theme.FormatDurationShort(*srv.UptimeMs))
		}
		if srv.NeededSecurityLevel != nil {
			kvRow(c, p, "最低等级", fmt.Sprintf("%d", *srv.NeededSecurityLevel))
		}
		if srv.HasPassword != nil {
			pwLbl := "未设置"
			if *srv.HasPassword {
				pwLbl = "已设置"
			}
			kvRow(c, p, "服务器密码", pwLbl)
		}
		ping := srv.PingMs
		if sess.LatestStats != nil && sess.LatestStats.Local.PingMs > 0 {
			ping = sess.LatestStats.Local.PingMs
		}
		kvRow(c, p, "当前延迟", theme.FormatLatency(ping))
	})

	if sess.State == service.ConnectionStateConnected {
		if srv.AskForPrivilegekey {
			inspectorCard(c, p, "权限提示", func() {
				ui.Text(c, "服务器提示尚未完成初始化授权，如有管理员提供的权限密钥可在此兑换。").FontSize(12.5).TextColor(p.TextSecondary)
				if ui.PrimaryButton(c, "兑换权限密钥").WidthPercent(100).Height(32).Clicked() {
					st.OpenPrivilegeKeyModal(sess.SessionID, true)
				}
			})
		}
		inspectorCard(c, p, "服务器管理", func() {
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "新建频道").Grow(1).Height(30).Clicked() {
					st.OpenCreateChannelModal(nil)
				}
				if ui.Button(c, "编辑服务器").Grow(1).Height(30).Clicked() {
					st.OpenServerEditModal()
				}
			})
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "管理密钥").Grow(1).Height(30).Clicked() {
					st.OpenPrivilegeKeysModal()
				}
				if ui.Button(c, "封禁管理").Grow(1).Height(30).Clicked() {
					st.OpenBansModal()
				}
			})
			if ui.Button(c, "成员数据库与检索").WidthPercent(100).Height(30).Clicked() {
				st.OpenClientDBModal()
			}
			if !srv.AskForPrivilegekey {
				if ui.Button(c, "兑换权限密钥").WidthPercent(100).Height(30).Clicked() {
					st.OpenPrivilegeKeyModal(sess.SessionID, false)
				}
			}
		})
	}

	if strings.TrimSpace(srv.WelcomeMessage) != "" {
		inspectorCard(c, p, "欢迎消息", func() {
			BBCodeText(c, st, p, srv.WelcomeMessage, BBCodeOptions{
				FontSize:  12.5,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	}
	if strings.TrimSpace(srv.HostMessage) != "" {
		inspectorCard(c, p, "服务器公告", func() {
			BBCodeText(c, st, p, srv.HostMessage, BBCodeOptions{
				FontSize:  12.5,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	}
	hostButtonInspectorCard(c, st, p, sess)
}

func inspectorCard(c *ui.Context, p *theme.Palette, title string, body func()) {
	ui.Column(c).Padding(12).Gap(8).Radius(10).Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
		ui.Text(c, title).FontSize(12).Bold().TextColor(p.TextMuted)
		body()
	})
}

func kvRow(c *ui.Context, p *theme.Palette, key, value string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, key).FontSize(12).TextColor(p.TextMuted).Width(64).Shrink(0)
		ui.Text(c, value).FontSize(12.5).TextColor(p.Text).FontFeatures("tnum").Grow(1).SingleLine()
	})
}

func clientStatusLine(cl service.ClientDTO, talking, whispering bool) string {
	switch {
	case whispering:
		return "正在发送悄悄话"
	case talking:
		return "正在说话"
	case cl.IsAway && cl.AwayMessage != "":
		return "离开：" + cl.AwayMessage
	case cl.IsAway:
		return "离开状态"
	case cl.OutputMuted:
		return "已全静音"
	case cl.InputMuted:
		return "已闭麦"
	default:
		return "在线"
	}
}
