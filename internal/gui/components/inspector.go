package components

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// InspectorPane renders the collapsible 3-state right contextual details panel:
// Member detail, Channel detail, or Server detail.
func InspectorPane(st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Background(p.Surface))
	if !st.PhoneMode {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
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
		// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Height(headerH), s.NoShrink(true), s.Padding(0, 12, 0, 16), s.Align(s.Center), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(headerTitle).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
			closeBtn := ui.ButtonBase().Style(s.Width(28), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
				Tooltip("收起详情栏").Label("收起详情栏")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if closeBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				closeBtn.Background(p.Hover)
			}
			closeBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconClose).Style(s.Width(14), s.Height(14), s.TextColor(p.TextMuted))
			})
			// TODO(mygo 1.0): this handler changes st.MobileInspectorOpen, st.Prefs.InspectorOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			closeBtn.OnClick(func() {
				if st.PhoneMode {
					st.MobileInspectorOpen = false
				} else {
					st.Prefs.InspectorOpen = false
					st.SavePrefs()
				}
			})
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(16), s.Gap(16)).Children(func() {
			switch sess.InspectorKind {
			case store.InspectClient:
				if cl, ok := sess.ClientsByID[sess.InspectClientID]; ok {
					renderClientInspector(st, p, sess, cl)
					return
				}
				renderServerInspector(st, p, sess)
			case store.InspectChannel:
				if ch, ok := sess.ChannelsByID[sess.InspectChannelID]; ok {
					renderChannelInspector(st, p, sess, ch)
					return
				}
				renderServerInspector(st, p, sess)
			default:
				renderServerInspector(st, p, sess)
			}
		})
	})
}

func renderClientInspector(st *store.AppStore, p *theme.Palette, sess *store.SessionState, cl service.ClientDTO) {
	c := ui.Current()
	isSelf := cl.ID == sess.OwnClientID
	talk := sess.Talkers[cl.ID]
	talking, whispering := talk.Talking, talk.Whispering

	// Hero profile header
	ui.Column().Style(s.Align(s.Center), s.Gap(8), s.Padding(8, 0)).Children(func() {
		AvatarBadge(p, cl.UID, st.ClientAvatar(cl.ID, cl.UID), cl.Name, 58, talking, whispering)
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(cl.Name).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bmp := st.IconBitmap(cl.IconID); bmp != nil {
				ui.Image(bmp).Style(s.Width(16), s.Height(16), s.Radius(3), s.NoShrink(true)).Tooltip("成员图标").Label(cl.Name + "图标")
			}
			if cl.CountryCode != "" {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(strings.ToUpper(cl.CountryCode)).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(p.TextMuted), s.Padding(1, 5), s.Radius(4), s.Background(p.Elevated))
			}
		})
		status := clientStatusLine(cl, talking, whispering)
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(status).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		if cl.IsRecording || cl.IsChannelCommander {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() { clientFlags(p, cl, true) })
		}
	})

	// Quick actions
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !isSelf {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton("发私聊").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.OpenPrivateChat(cl)
			})
			ui.Button("戳一戳").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.OpenPokeModal(cl)
			})
			ui.Button("悄悄话").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.QuickSetWhisperClient(cl)
			})
		})

		ui.Button("发离线消息").Style(s.Height(30)).Disabled(!st.IsConnected() || cl.UID == "").OnClick(func() {
			st.ComposeOfflineMessage(cl.UID)
		})

		// Per-user playback volume slider (0% ~ 400% + Reset)
		inspectorCard(p, "TA 的通话音量", func() {
			vol := st.UserVolumeFor(cl.UID)
			pct := math.Round(vol * 100)
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%.0f%%", pct).Style(s.FontSize(14), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(p.Text), s.Grow(1))
				ui.Button("复位").Disabled(!st.HasCustomUserVolume(cl.UID)).Style(s.Height(24)).OnClick(func() {
					st.ResetUserVolume(cl)
				})
			})
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep vol in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Slider(&vol, 0, 4.0).Style(s.Width(s.Percent(100))).Changed() {
				st.SetUserVolume(cl, vol)
			}
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("0%").Style(s.FontSize(11), s.TextColor(p.TextMuted))
				ui.Spacer()
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("200%").Style(s.FontSize(11), s.TextColor(p.TextMuted))
				ui.Spacer()
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("400%").Style(s.FontSize(11), s.TextColor(p.TextMuted))
			})
		})
	} else {
		ui.Button("编辑个人资料与离开状态").Style(s.Width(s.Percent(100)), s.Height(32)).OnClick(func() {
			st.OpenProfileModal()
		})
	}

	// Groups & roles
	srvGroups := sess.ClientServerGroups(cl)
	chGroup, hasChGroup := sess.ClientChannelGroup(cl)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(srvGroups) > 0 || hasChGroup || sess.State == service.ConnectionStateConnected {
		inspectorCard(p, "所属分组", func() {
			if len(srvGroups) > 0 || hasChGroup {
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					for _, g := range srvGroups {
						// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Row().Style(s.Gap(4), s.Padding(3, 8), s.Radius(6), s.Background(p.AccentSoft), s.Align(s.Center)).Children(func() {
							if bmp := st.IconBitmap(g.IconID); bmp != nil {
								ui.Image(bmp).Style(s.Width(14), s.Height(14), s.Radius(2), s.NoShrink(true)).Label(g.Name + "图标")
							} else if svg, col, ok := builtinGroupIcon(g.IconID, p); ok {
								// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true)).Label(g.Name + "图标")
							}
							// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(g.Name).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.Accent), s.SingleLine(true))
						})
					}
					if hasChGroup {
						// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Row().Style(s.Gap(4), s.Padding(3, 8), s.Radius(6), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Align(s.Center)).Children(func() {
							if bmp := st.IconBitmap(chGroup.IconID); bmp != nil {
								ui.Image(bmp).Style(s.Width(14), s.Height(14), s.Radius(2), s.NoShrink(true)).Label(chGroup.Name + "图标")
							} else if svg, col, ok := builtinGroupIcon(chGroup.IconID, p); ok {
								// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true)).Label(chGroup.Name + "图标")
							}
							// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(chGroup.Name).Style(s.FontSize(11.5), s.TextColor(p.TextSecondary), s.SingleLine(true))
						})
					}
				})
			}
			if sess.State == service.ConnectionStateConnected {
				ui.Button("管理分组").Style(s.Width(s.Percent(100)), s.Height(28)).OnClick(func() {
					st.OpenClientGroupsModal(cl)
				})
			}
		})
	}

	// Description & identity info
	inspectorCard(p, "基本资料", func() {
		if strings.TrimSpace(cl.Description) != "" {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(cl.Description).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary)).Selectable()
			ui.Divider()
		}
		if cl.UID != "" {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("身份标识").Style(s.FontSize(12), s.TextColor(p.TextMuted), s.Width(64))
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(theme.ShortUID(cl.UID)).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Grow(1), s.SingleLine(true))
				copyBtn := ui.ButtonBase().Style(s.Width(24), s.Height(24), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("复制完整身份标识").Label("复制")
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if copyBtn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					copyBtn.Background(p.Hover)
				}
				copyBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconCopy).Style(s.Width(12), s.Height(12), s.TextColor(p.TextMuted))
				})
				copyBtn.OnClick(func() {
					c.WriteClipboard(cl.UID)
					st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
				})
			})
		}
		if sess.ClientDetail != nil && sess.ClientDetail.Client.ID == cl.ID {
			if sess.ClientDetail.ChannelName != "" {
				kvRow(p, "所在频道", sess.ClientDetail.ChannelName)
			}
			if cs := sess.ClientDetail.ConnectionStats; cs != nil {
				if cs.ConnectedMs != nil && *cs.ConnectedMs > 0 {
					kvRow(p, "在线时长", theme.FormatDurationShort(*cs.ConnectedMs))
				}
				if cs.PingMs != nil && *cs.PingMs > 0 {
					kvRow(p, "当前延迟", theme.FormatLatency(*cs.PingMs))
				}
				if cs.C2SPacketlossTotal > 0 {
					kvRow(p, "丢包率", fmt.Sprintf("%.1f%%", cs.C2SPacketlossTotal*100))
				}
			}
		}
		if cl.Platform != "" {
			kvRow(p, "设备平台", cl.Platform)
		}
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !isSelf && sess.State == service.ConnectionStateConnected {
		inspectorCard(p, "管理操作", func() {
			talkLbl := "授予发言权"
			if cl.TalkPowerGranted {
				talkLbl = "撤销发言权"
			}
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("拉到当前频道").Disabled(sess.OwnChannelID == 0 || cl.ChannelID == sess.OwnChannelID).Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.MoveClientToOwnChannel(cl)
				})
				ui.Button("移动频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenMoveClientModal(cl)
				})
			})
			ui.Button(talkLbl).Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
				st.ToggleClientTalkPower(cl)
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("踢出频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenKickModal(cl, "channel")
				})
				ui.Button("踢出服务器").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenKickModal(cl, "server")
				})
				ui.Button("封禁").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenBanModal(cl)
				})
			})
		})
	}
}

func renderChannelInspector(st *store.AppStore, p *theme.Palette, sess *store.SessionState, ch service.ChannelDTO) {
	isCurrent := ch.ID == sess.OwnChannelID
	members := len(sess.ClientsByCh[ch.ID])

	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bmp := st.IconBitmap(ch.IconID); bmp != nil {
				ui.Image(bmp).Style(s.Width(18), s.Height(18), s.Radius(4), s.NoShrink(true)).Label(ch.Name + "图标")
			} else {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconChannel).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(ch.Name).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
		})
		if strings.TrimSpace(ch.Topic) != "" {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(ch.Topic).Style(s.FontSize(13), s.TextColor(p.TextSecondary))
		}
		// Concise capability pills
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Padding(4, 0, 0, 0)).Children(func() {
			if ch.VoiceEncrypted {
				// TODO(mygo 1.0): .TextColor(p.Encrypted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.EncryptedSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("语音已加密").Style(s.FontSize(11), s.TextColor(p.Encrypted), s.Padding(2, 8), s.Radius(999), s.Background(p.EncryptedSoft))
			}
			if ch.HasPassword {
				// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.AwaySoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("需要密码").Style(s.FontSize(11), s.TextColor(p.Away), s.Padding(2, 8), s.Radius(999), s.Background(p.AwaySoft))
			}
			if theme.IsMusicChannel(ch.Codec) {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("音乐模式").Style(s.FontSize(11), s.TextColor(p.Accent), s.Padding(2, 8), s.Radius(999), s.Background(p.AccentSoft))
			}
			if ch.NeededTalkPower > 0 {
				// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.AwaySoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("需申请发言").Style(s.FontSize(11), s.TextColor(p.Away), s.Padding(2, 8), s.Radius(999), s.Background(p.AwaySoft))
			}
		})
	})

	// Quick actions
	ui.Column().Style(s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !isCurrent {
			ui.PrimaryButton("加入此频道").Style(s.Width(s.Percent(100)), s.Height(32)).OnClick(func() {
				st.RequestJoinChannel(ch)
			})
		}
		ui.Row().Style(s.Gap(8)).Children(func() {
			subLbl := "显示成员"
			if ch.Subscribed {
				subLbl = "收起成员"
			}
			ui.Button(subLbl).Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.ToggleChannelSubscription(ch)
			})
			ui.Button("设为悄悄话频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.QuickSetWhisperChannel(ch)
			})
		})
	})

	inspectorCard(p, "频道概况", func() {
		kvRow(p, "当前成员", fmt.Sprintf("%d 人", members))
		if ch.MaxClients != "" && ch.MaxClients != "-1" {
			kvRow(p, "人数上限", ch.MaxClients+" 人")
		} else {
			kvRow(p, "人数上限", "不限")
		}
	})

	desc := ch.Description
	if sess.ChannelDetail != nil && sess.ChannelDetail.Channel.ID == ch.ID && sess.ChannelDetail.Channel.Description != "" {
		desc = sess.ChannelDetail.Channel.Description
	}
	if strings.TrimSpace(desc) != "" {
		inspectorCard(p, "频道说明", func() {
			BBCodeText(st, p, desc, BBCodeOptions{
				FontSize:  12.5,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if sess.State == service.ConnectionStateConnected {
		_, _, _, canUp, canDown := sess.ChannelMoveNeighbors(ch.ID)
		inspectorCard(p, "频道管理", func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("新建子频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					cp := ch
					st.OpenCreateChannelModal(&cp)
				})
				ui.Button("编辑频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenEditChannelModal(ch)
				})
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("上移").Disabled(!canUp).Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.MoveChannelStep(ch, -1)
				})
				ui.Button("下移").Disabled(!canDown).Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.MoveChannelStep(ch, 1)
				})
				ui.Button("移动频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenMoveChannelModal(ch)
				})
			})
			ui.Button("删除频道").Disabled(ch.IsDefault).Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
				st.OpenDeleteChannelModal(ch)
			})
		})
	}
}

func renderServerInspector(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	srv := sess.Server
	name := srv.Name
	if name == "" {
		name = "语音服务器"
	}
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bmp := st.IconBitmap(srv.IconID); bmp != nil {
				ui.Image(bmp).Style(s.Width(18), s.Height(18), s.Radius(4), s.NoShrink(true)).Label("服务器图标")
			} else {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconServer).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(name).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if srv.Platform != "" {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(srv.Platform).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		}
	})

	inspectorCard(p, "服务器概况", func() {
		online := srv.VisibleClientCount
		if srv.OnlineClients != nil && int(*srv.OnlineClients) > online {
			online = int(*srv.OnlineClients)
		}
		if srv.MaxClients > 0 {
			kvRow(p, "在线人数", fmt.Sprintf("%d / %d", online, srv.MaxClients))
		} else {
			kvRow(p, "在线人数", fmt.Sprintf("%d 人", online))
		}
		kvRow(p, "频道总数", fmt.Sprintf("%d 个", srv.ChannelCount))
		if srv.UptimeMs != nil && *srv.UptimeMs > 0 {
			kvRow(p, "运行时长", theme.FormatDurationShort(*srv.UptimeMs))
		}
		if srv.NeededSecurityLevel != nil {
			kvRow(p, "最低等级", fmt.Sprintf("%d", *srv.NeededSecurityLevel))
		}
		if srv.HasPassword != nil {
			pwLbl := "未设置"
			if *srv.HasPassword {
				pwLbl = "已设置"
			}
			kvRow(p, "服务器密码", pwLbl)
		}
		ping := srv.PingMs
		if sess.LatestStats != nil && sess.LatestStats.Local.PingMs > 0 {
			ping = sess.LatestStats.Local.PingMs
		}
		kvRow(p, "当前延迟", theme.FormatLatency(ping))
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if sess.State == service.ConnectionStateConnected {
		if srv.AskForPrivilegekey {
			inspectorCard(p, "权限提示", func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("服务器提示尚未完成初始化授权，如有管理员提供的权限密钥可在此兑换。").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
				ui.PrimaryButton("兑换权限密钥").Style(s.Width(s.Percent(100)), s.Height(32)).OnClick(func() {
					st.OpenPrivilegeKeyModal(sess.SessionID, true)
				})
			})
		}
		inspectorCard(p, "服务器管理", func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("新建频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenCreateChannelModal(nil)
				})
				ui.Button("编辑服务器").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenServerEditModal()
				})
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("管理密钥").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenPrivilegeKeysModal()
				})
				ui.Button("封禁管理").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenBansModal()
				})
			})
			ui.Button("成员数据库与检索").Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
				st.OpenClientDBModal()
			})
			if !srv.AskForPrivilegekey {
				ui.Button("兑换权限密钥").Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
					st.OpenPrivilegeKeyModal(sess.SessionID, false)
				})
			}
		})
	}

	if strings.TrimSpace(srv.WelcomeMessage) != "" {
		inspectorCard(p, "欢迎消息", func() {
			BBCodeText(st, p, srv.WelcomeMessage, BBCodeOptions{
				FontSize:  12.5,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	}
	if strings.TrimSpace(srv.HostMessage) != "" {
		inspectorCard(p, "服务器公告", func() {
			BBCodeText(st, p, srv.HostMessage, BBCodeOptions{
				FontSize:  12.5,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	}
	hostButtonInspectorCard(st, p, sess)
}

func inspectorCard(p *theme.Palette, title string, body func()) {
	// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Padding(12), s.Gap(8), s.Radius(10), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(p.TextMuted))
		body()
	})
}

func kvRow(p *theme.Palette, key, value string) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(key).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.Width(64), s.NoShrink(true))
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(value).Style(s.FontSize(12.5), s.TextColor(p.Text), s.FontFeatures("tnum"), s.Grow(1), s.SingleLine(true))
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
