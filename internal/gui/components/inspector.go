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

type inspectorViewKey struct {
	sessionID string
	kind      store.InspectorKind
	clientID  uint16
	channelID uint64
	hasTarget bool
	self      bool
	connected bool
	dark      bool
	phone     bool
}

type inspectorAvatarKey struct {
	uid        string
	bmp        *ui.Bitmap
	name       string
	talking    bool
	whispering bool
	dark       bool
}

type inspectorIconKey struct {
	bmp   *ui.Bitmap
	label string
	dark  bool
}

// InspectorPane renders the collapsible 3-state right contextual details panel:
// Member detail, Channel detail, or Server detail.
func InspectorPane(st *store.AppStore) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Background(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().Surface
		}),
		s.Dynamic(func() s.Attr {
			st.Revision.Get()
			if st.PhoneMode {
				return s.Attr{}
			}
			return s.Of(s.BorderWidth(0, 0, 0, 1), s.BorderColor(st.PaletteTokens().BorderSubtle))
		}),
	).Children(func() {
		// Inspector header
		headerH := float32(52)
		if st.PhoneMode {
			headerH = 44
		}
		ui.Row().Style(
			s.Height(headerH),
			s.NoShrink(true),
			s.Padding(0, 12, 0, 16),
			s.Align(s.Center),
			s.BorderColor(func() s.Color {
				st.Revision.Get()
				return st.PaletteTokens().BorderSubtle
			}),
			s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Text(func() string {
				st.Revision.Get()
				switch st.Session().InspectorKind {
				case store.InspectClient:
					return "成员详情"
				case store.InspectChannel:
					return "频道详情"
				default:
					return "服务器详情"
				}
			}).Style(
				s.FontSize(theme.SizeBody),
				s.FontWeight(s.Semibold),
				s.TextColor(func() s.Color {
					st.Revision.Get()
					return st.PaletteTokens().Text
				}),
				s.Grow(1),
			)
			closeHover := ui.NewSignal(false)
			closeBtn := ui.ButtonBase().Style(
				s.Width(32),
				s.Height(32),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					st.Revision.Get()
					if closeHover.Get() {
						return s.Background(st.PaletteTokens().Hover)
					}
					return s.Attr{}
				}),
			).Tooltip("收起详情栏").Label("收起详情栏").OnHover(closeHover.Set).OnClick(func() {
				if st.PhoneMode {
					st.MobileInspectorOpen = false
				} else {
					st.Prefs.InspectorOpen = false
					st.SavePrefs()
				}
				st.Bump()
			})
			closeBtn.Children(func() {
				ui.Icon(theme.IconClose).Style(s.Width(14), s.Height(14), s.TextColor(func() s.Color {
					st.Revision.Get()
					return st.PaletteTokens().TextMuted
				}))
			})
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(16), s.Gap(16)).Children(func() {
			ui.DynamicOn(func() inspectorViewKey {
				st.Revision.Get()
				sess := st.Session()
				k := inspectorViewKey{
					sessionID: sess.SessionID,
					kind:      sess.InspectorKind,
					connected: sess.State == service.ConnectionStateConnected,
					dark:      st.PaletteTokens().Dark,
					phone:     st.PhoneMode,
				}
				switch sess.InspectorKind {
				case store.InspectClient:
					k.clientID = sess.InspectClientID
					if _, ok := sess.ClientsByID[sess.InspectClientID]; ok {
						k.hasTarget = true
						k.self = sess.InspectClientID == sess.OwnClientID
					}
				case store.InspectChannel:
					k.channelID = sess.InspectChannelID
					if _, ok := sess.ChannelsByID[sess.InspectChannelID]; ok {
						k.hasTarget = true
					}
				default:
					k.hasTarget = true
				}
				return k
			}, func(k inspectorViewKey) {
				sess := st.Session()
				p := st.PaletteTokens()
				switch k.kind {
				case store.InspectClient:
					if cl, ok := sess.ClientsByID[k.clientID]; ok {
						renderClientInspector(st, p, sess, cl)
						return
					}
					renderServerInspector(st, p, sess)
				case store.InspectChannel:
					if ch, ok := sess.ChannelsByID[k.channelID]; ok {
						renderChannelInspector(st, p, sess, ch)
						return
					}
					renderServerInspector(st, p, sess)
				default:
					renderServerInspector(st, p, sess)
				}
			})
		})
	})
}

func renderClientInspector(st *store.AppStore, p *theme.Palette, sess *store.SessionState, initial service.ClientDTO) {
	c := ui.Current()
	clID := initial.ID
	liveCl := func() service.ClientDTO {
		if cl, ok := sess.ClientsByID[clID]; ok {
			return cl
		}
		return initial
	}
	isSelf := clID == sess.OwnClientID

	// Member profile
	ui.Column().Style(s.Align(s.Center), s.Gap(8), s.Padding(8, 0)).Children(func() {
		ui.DynamicOn(func() inspectorAvatarKey {
			st.Revision.Get()
			cl := liveCl()
			talk := sess.Talkers[cl.ID]
			return inspectorAvatarKey{
				uid:        cl.UID,
				bmp:        st.ClientAvatar(cl.ID, cl.UID),
				name:       cl.Name,
				talking:    talk.Talking,
				whispering: talk.Whispering,
				dark:       p.Dark,
			}
		}, func(k inspectorAvatarKey) {
			AvatarBadge(p, k.uid, k.bmp, k.name, 58, k.talking, k.whispering)
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				st.Revision.Get()
				return liveCl().Name
			}).Style(s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
			ui.DynamicOn(func() inspectorIconKey {
				st.Revision.Get()
				cl := liveCl()
				return inspectorIconKey{bmp: st.IconBitmap(cl.IconID), label: cl.Name + "图标", dark: p.Dark}
			}, func(k inspectorIconKey) {
				if k.bmp != nil {
					ui.Image(k.bmp).Style(s.Width(16), s.Height(16), s.Radius(3), s.NoShrink(true)).Tooltip("成员图标").Label(k.label)
				}
			})
			ui.DynamicOn(func() string {
				st.Revision.Get()
				return strings.ToUpper(liveCl().CountryCode)
			}, func(code string) {
				if code != "" {
					ui.Text(code).Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted), s.NoShrink(true))
				}
			})
		})
		ui.Text(func() string {
			st.Revision.Get()
			cl := liveCl()
			talk := sess.Talkers[cl.ID]
			return clientStatusLine(cl, talk.Talking, talk.Whispering)
		}).Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted))
		ui.DynamicOn(func() struct{ rec, cmd bool } {
			st.Revision.Get()
			cl := liveCl()
			return struct{ rec, cmd bool }{cl.IsRecording, cl.IsChannelCommander}
		}, func(f struct{ rec, cmd bool }) {
			if f.rec || f.cmd {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					clientFlags(p, liveCl(), true)
				})
			}
		})
	})

	// Quick actions
	if !isSelf {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton("发私聊").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.OpenPrivateChat(liveCl())
				st.Bump()
			})
			ui.Button("戳一戳").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.OpenPokeModal(liveCl())
				st.Bump()
			})
			ui.Button("悄悄话").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.QuickSetWhisperClient(liveCl())
				st.Bump()
			})
		})

		ui.Button("发离线消息").Style(s.Height(30)).Disabled(func() bool {
			st.Revision.Get()
			return !st.IsConnected() || liveCl().UID == ""
		}).OnClick(func() {
			st.ComposeOfflineMessage(liveCl().UID)
		})

		// Per-user playback volume slider (0% ~ 400% + Reset)
		vol := ui.NewSignal(st.UserVolumeFor(liveCl().UID))
		ui.Watch(func() float64 {
			st.Revision.Get()
			return st.UserVolumeFor(liveCl().UID)
		}, func(v, _ float64) {
			if math.Abs(vol.Peek()-v) > 1e-6 {
				vol.Set(v)
			}
		})
		inspectorCard(p, "TA 的通话音量", func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("%.0f%%", math.Round(vol.Get()*100))
				}).Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(p.Text), s.Grow(1))
				ui.Button("复位").Disabled(func() bool {
					st.Revision.Get()
					return !st.HasCustomUserVolume(liveCl().UID)
				}).Style(s.Height(24)).OnClick(func() {
					st.ResetUserVolume(liveCl())
					vol.Set(1.0)
					st.Bump()
				})
			})
			ui.Slider(vol, 0, 4.0).Style(s.Width(s.Percent(100))).OnChange(func() {
				st.SetUserVolume(liveCl(), vol.Peek())
				st.Bump()
			})
			ui.Row().Children(func() {
				ui.Text("0%").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted))
				ui.Spacer()
				ui.Text("200%").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted))
				ui.Spacer()
				ui.Text("400%").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted))
			})
		})
	} else {
		ui.Button("编辑个人资料与离开状态").Style(s.Width(s.Percent(100)), s.Height(32)).OnClick(func() {
			st.OpenProfileModal()
			st.Bump()
		})
	}

	// Groups & roles
	groupsSignature := func() string {
		st.Revision.Get()
		cl := liveCl()
		var b strings.Builder
		for _, g := range sess.ClientServerGroups(cl) {
			fmt.Fprintf(&b, "s:%d:%s:%d:%v;", g.ID, g.Name, g.IconID, st.IconBitmap(g.IconID) != nil)
		}
		if cg, ok := sess.ClientChannelGroup(cl); ok {
			fmt.Fprintf(&b, "c:%d:%s:%d:%v;", cg.ID, cg.Name, cg.IconID, st.IconBitmap(cg.IconID) != nil)
		}
		fmt.Fprintf(&b, "conn:%v", sess.State == service.ConnectionStateConnected)
		return b.String()
	}
	ui.DynamicOn(groupsSignature, func(_ string) {
		cl := liveCl()
		srvGroups := sess.ClientServerGroups(cl)
		chGroup, hasChGroup := sess.ClientChannelGroup(cl)
		if len(srvGroups) == 0 && !hasChGroup && sess.State != service.ConnectionStateConnected {
			return
		}
		inspectorCard(p, "所属分组", func() {
			if len(srvGroups) > 0 || hasChGroup {
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					for _, g := range srvGroups {
						ui.Row().Style(s.Gap(4), s.MaxWidth(s.Percent(100)), s.Align(s.Center)).Children(func() {
							if bmp := st.IconBitmap(g.IconID); bmp != nil {
								ui.Image(bmp).Style(s.Width(14), s.Height(14), s.Radius(2), s.NoShrink(true)).Label(g.Name + "图标")
							} else if svg, col, ok := builtinGroupIcon(g.IconID, p); ok {
								ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true)).Label(g.Name + "图标")
							}
							ui.Text(g.Name).Style(s.FontSize(theme.SizeMeta), s.FontWeight(s.Medium), s.TextColor(p.Accent), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
						})
					}
					if hasChGroup {
						ui.Row().Style(s.Gap(4), s.MaxWidth(s.Percent(100)), s.Align(s.Center)).Children(func() {
							if bmp := st.IconBitmap(chGroup.IconID); bmp != nil {
								ui.Image(bmp).Style(s.Width(14), s.Height(14), s.Radius(2), s.NoShrink(true)).Label(chGroup.Name + "图标")
							} else if svg, col, ok := builtinGroupIcon(chGroup.IconID, p); ok {
								ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true)).Label(chGroup.Name + "图标")
							}
							ui.Text(chGroup.Name).Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextSecondary), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
						})
					}
				})
			}
			if sess.State == service.ConnectionStateConnected {
				ui.Button("管理分组").Style(s.Width(s.Percent(100)), s.Height(28)).OnClick(func() {
					st.OpenClientGroupsModal(liveCl())
					st.Bump()
				})
			}
		})
	})

	// Description & identity info
	basicInfoSig := func() string {
		st.Revision.Get()
		cl := liveCl()
		var b strings.Builder
		fmt.Fprintf(&b, "d:%s|u:%s|p:%s|", cl.Description, cl.UID, cl.Platform)
		if sess.ClientDetail != nil && sess.ClientDetail.Client.ID == cl.ID {
			fmt.Fprintf(&b, "ch:%s|", sess.ClientDetail.ChannelName)
			if cs := sess.ClientDetail.ConnectionStats; cs != nil {
				if cs.ConnectedMs != nil {
					fmt.Fprintf(&b, "c:%d|", *cs.ConnectedMs)
				}
				if cs.PingMs != nil {
					fmt.Fprintf(&b, "ping:%.1f|", *cs.PingMs)
				}
				fmt.Fprintf(&b, "loss:%.3f", cs.C2SPacketlossTotal)
			}
		}
		return b.String()
	}
	ui.DynamicOn(basicInfoSig, func(_ string) {
		cl := liveCl()
		inspectorCard(p, "基本资料", func() {
			if strings.TrimSpace(cl.Description) != "" {
				ui.Text(cl.Description).Style(s.FontSize(theme.SizeBody), s.TextColor(p.TextSecondary)).Selectable()
				ui.Divider()
			}
			if cl.UID != "" {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("身份标识").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted), s.Width(64))
					ui.Text(theme.ShortUID(cl.UID)).Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextSecondary), s.Grow(1), s.SingleLine(true))
					copyHover := ui.NewSignal(false)
					copyBtn := ui.ButtonBase().Style(
						s.Width(24),
						s.Height(24),
						s.Radius(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							if copyHover.Get() {
								return s.Background(p.Hover)
							}
							return s.Attr{}
						}),
					).Tooltip("复制完整身份标识").Label("复制").OnHover(copyHover.Set).OnClick(func() {
						c.WriteClipboard(cl.UID)
						st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
					})
					copyBtn.Children(func() {
						ui.Icon(theme.IconCopy).Style(s.Width(12), s.Height(12), s.TextColor(p.TextMuted))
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
	})

	if !isSelf && sess.State == service.ConnectionStateConnected {
		inspectorCard(p, "管理操作", func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("拉到当前频道").Disabled(func() bool {
					st.Revision.Get()
					cl := liveCl()
					return sess.OwnChannelID == 0 || cl.ChannelID == sess.OwnChannelID
				}).Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.MoveClientToOwnChannel(liveCl())
					st.Bump()
				})
				ui.Button("移动频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenMoveClientModal(liveCl())
					st.Bump()
				})
			})
			ui.Button(func() string {
				st.Revision.Get()
				if liveCl().TalkPowerGranted {
					return "撤销发言权"
				}
				return "授予发言权"
			}).Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
				st.ToggleClientTalkPower(liveCl())
				st.Bump()
			})
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Button("踢出频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenKickModal(liveCl(), "channel")
					st.Bump()
				})
				ui.Button("踢出服务器").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenKickModal(liveCl(), "server")
					st.Bump()
				})
				ui.Button("封禁").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenBanModal(liveCl())
					st.Bump()
				})
			})
		})
	}
}

func renderChannelInspector(st *store.AppStore, p *theme.Palette, sess *store.SessionState, initial service.ChannelDTO) {
	chID := initial.ID
	liveCh := func() service.ChannelDTO {
		if ch, ok := sess.ChannelsByID[chID]; ok {
			return ch
		}
		return initial
	}

	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() inspectorIconKey {
				st.Revision.Get()
				ch := liveCh()
				return inspectorIconKey{bmp: st.IconBitmap(ch.IconID), label: ch.Name + "图标", dark: p.Dark}
			}, func(k inspectorIconKey) {
				if k.bmp != nil {
					ui.Image(k.bmp).Style(s.Width(18), s.Height(18), s.Radius(4), s.NoShrink(true)).Label(k.label)
				} else {
					ui.Icon(theme.IconChannel).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				}
			})
			ui.Text(func() string {
				st.Revision.Get()
				return liveCh().Name
			}).Style(s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
		})
		ui.Show(func() bool {
			st.Revision.Get()
			return strings.TrimSpace(liveCh().Topic) != ""
		}, func() {
			ui.Text(func() string {
				st.Revision.Get()
				return liveCh().Topic
			}).Style(s.FontSize(theme.SizeBody), s.TextColor(p.TextSecondary))
		})
		// Only show capabilities that apply to this channel.
		ui.DynamicOn(func() struct {
			enc, pw, music, talk bool
		} {
			st.Revision.Get()
			ch := liveCh()
			return struct{ enc, pw, music, talk bool }{
				enc:   ch.VoiceEncrypted,
				pw:    ch.HasPassword,
				music: theme.IsMusicChannel(ch.Codec),
				talk:  ch.NeededTalkPower > 0,
			}
		}, func(f struct{ enc, pw, music, talk bool }) {
			if !f.enc && !f.pw && !f.music && !f.talk {
				return
			}
			ui.Row().Style(s.Wrap(true), s.Gap(12), s.Padding(4, 0, 0, 0)).Children(func() {
				if f.enc {
					ui.Text("语音已加密").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.Encrypted))
				}
				if f.pw {
					ui.Text("需要密码").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.Away))
				}
				if f.music {
					ui.Text("音乐模式").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.Accent))
				}
				if f.talk {
					ui.Text("需申请发言").Style(s.FontSize(theme.SizeMeta), s.TextColor(p.Away))
				}
			})
		})
	})

	// Quick actions
	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Show(func() bool {
			st.Revision.Get()
			return chID != sess.OwnChannelID
		}, func() {
			ui.PrimaryButton("加入此频道").Style(s.Width(s.Percent(100)), s.Height(32)).OnClick(func() {
				st.RequestJoinChannel(liveCh())
				st.Bump()
			})
		})
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button(func() string {
				st.Revision.Get()
				if liveCh().Subscribed {
					return "收起成员"
				}
				return "显示成员"
			}).Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.ToggleChannelSubscription(liveCh())
				st.Bump()
			})
			ui.Button("设为悄悄话频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
				st.QuickSetWhisperChannel(liveCh())
				st.Bump()
			})
		})
	})

	inspectorCard(p, "频道概况", func() {
		kvRowBound(p, "当前成员", func() string {
			st.Revision.Get()
			return fmt.Sprintf("%d 人", len(sess.ClientsByCh[chID]))
		})
		kvRowBound(p, "人数上限", func() string {
			st.Revision.Get()
			ch := liveCh()
			if ch.MaxClients != "" && ch.MaxClients != "-1" {
				return ch.MaxClients + " 人"
			}
			return "不限"
		})
	})

	ui.DynamicOn(func() string {
		st.Revision.Get()
		desc := liveCh().Description
		if sess.ChannelDetail != nil && sess.ChannelDetail.Channel.ID == chID && sess.ChannelDetail.Channel.Description != "" {
			desc = sess.ChannelDetail.Channel.Description
		}
		return desc
	}, func(desc string) {
		if strings.TrimSpace(desc) == "" {
			return
		}
		inspectorCard(p, "频道说明", func() {
			BBCodeText(st, p, desc, BBCodeOptions{
				FontSize:  theme.SizeBody,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	})

	if sess.State == service.ConnectionStateConnected {
		inspectorCard(p, "频道管理", func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("新建子频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					cp := liveCh()
					st.OpenCreateChannelModal(&cp)
					st.Bump()
				})
				ui.Button("编辑频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenEditChannelModal(liveCh())
					st.Bump()
				})
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("上移").Disabled(func() bool {
					st.Revision.Get()
					_, _, _, canUp, _ := sess.ChannelMoveNeighbors(chID)
					return !canUp
				}).Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.MoveChannelStep(liveCh(), -1)
					st.Bump()
				})
				ui.Button("下移").Disabled(func() bool {
					st.Revision.Get()
					_, _, _, _, canDown := sess.ChannelMoveNeighbors(chID)
					return !canDown
				}).Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.MoveChannelStep(liveCh(), 1)
					st.Bump()
				})
				ui.Button("移动频道").Style(s.Grow(1), s.Height(30)).OnClick(func() {
					st.OpenMoveChannelModal(liveCh())
					st.Bump()
				})
			})
			ui.Button("删除频道").Disabled(func() bool {
				st.Revision.Get()
				return liveCh().IsDefault
			}).Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
				st.OpenDeleteChannelModal(liveCh())
				st.Bump()
			})
		})
	}
}

func renderServerInspector(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() inspectorIconKey {
				st.Revision.Get()
				return inspectorIconKey{bmp: st.IconBitmap(sess.Server.IconID), label: "服务器图标", dark: p.Dark}
			}, func(k inspectorIconKey) {
				if k.bmp != nil {
					ui.Image(k.bmp).Style(s.Width(18), s.Height(18), s.Radius(4), s.NoShrink(true)).Label(k.label)
				} else {
					ui.Icon(theme.IconServer).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				}
			})
			ui.Text(func() string {
				st.Revision.Get()
				if sess.Server.Name != "" {
					return sess.Server.Name
				}
				return "语音服务器"
			}).Style(s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
		})
		ui.Show(func() bool {
			st.Revision.Get()
			return sess.Server.Platform != ""
		}, func() {
			ui.Text(func() string {
				st.Revision.Get()
				return sess.Server.Platform
			}).Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted))
		})
	})

	serverStatsSig := func() string {
		st.Revision.Get()
		srv := sess.Server
		online := srv.VisibleClientCount
		if srv.OnlineClients != nil && int(*srv.OnlineClients) > online {
			online = int(*srv.OnlineClients)
		}
		ping := srv.PingMs
		if sess.LatestStats != nil && sess.LatestStats.Local.PingMs > 0 {
			ping = sess.LatestStats.Local.PingMs
		}
		var up int64
		if srv.UptimeMs != nil {
			up = *srv.UptimeMs
		}
		secLvl := -1
		if srv.NeededSecurityLevel != nil {
			secLvl = int(*srv.NeededSecurityLevel)
		}
		pw := -1
		if srv.HasPassword != nil {
			if *srv.HasPassword {
				pw = 1
			} else {
				pw = 0
			}
		}
		return fmt.Sprintf("%d/%d|%d|%d|%d|%d|%.1f", online, srv.MaxClients, srv.ChannelCount, up, secLvl, pw, ping)
	}
	ui.DynamicOn(serverStatsSig, func(_ string) {
		srv := sess.Server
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
	})

	if sess.State == service.ConnectionStateConnected {
		ui.Show(func() bool {
			st.Revision.Get()
			return sess.Server.AskForPrivilegekey
		}, func() {
			inspectorCard(p, "权限提示", func() {
				ui.Text("服务器提示尚未完成初始化授权，如有管理员提供的权限密钥可在此兑换。").Style(s.FontSize(theme.SizeBody), s.TextColor(p.TextSecondary))
				ui.PrimaryButton("兑换权限密钥").Style(s.Width(s.Percent(100)), s.Height(32)).OnClick(func() {
					st.OpenPrivilegeKeyModal(sess.SessionID, true)
					st.Bump()
				})
			})
		})
		inspectorCard(p, "服务器管理", func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				inspectorAction(p, theme.IconPlus, "新建频道", func() {
					st.OpenCreateChannelModal(nil)
					st.Bump()
				})
				inspectorAction(p, theme.IconEdit, "编辑服务器", func() {
					st.OpenServerEditModal()
					st.Bump()
				})
				inspectorAction(p, theme.IconKey, "管理密钥", func() {
					st.OpenPrivilegeKeysModal()
					st.Bump()
				})
				inspectorAction(p, theme.IconShield, "封禁管理", func() {
					st.OpenBansModal()
					st.Bump()
				})
				inspectorAction(p, theme.IconUsers, "成员数据库与检索", func() {
					st.OpenClientDBModal()
					st.Bump()
				})
				ui.Show(func() bool {
					st.Revision.Get()
					return !sess.Server.AskForPrivilegekey
				}, func() {
					inspectorAction(p, theme.IconIdentity, "兑换权限密钥", func() {
						st.OpenPrivilegeKeyModal(sess.SessionID, false)
						st.Bump()
					})
				})
			})
		})
	}

	ui.DynamicOn(func() string {
		st.Revision.Get()
		return sess.Server.WelcomeMessage
	}, func(msg string) {
		if strings.TrimSpace(msg) == "" {
			return
		}
		inspectorCard(p, "欢迎消息", func() {
			BBCodeText(st, p, msg, BBCodeOptions{
				FontSize:  theme.SizeBody,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	})
	ui.DynamicOn(func() string {
		st.Revision.Get()
		return sess.Server.HostMessage
	}, func(msg string) {
		if strings.TrimSpace(msg) == "" {
			return
		}
		inspectorCard(p, "服务器公告", func() {
			BBCodeText(st, p, msg, BBCodeOptions{
				FontSize:  theme.SizeBody,
				TextColor: p.TextSecondary,
				MaxImgW:   240,
				MaxImgH:   180,
			})
		})
	})
	hostButtonInspectorCard(st, p, sess)
}

func inspectorAction(p *theme.Palette, icon *ui.SVG, label string, onClick func()) {
	ui.ButtonBase().Label(label).Style(
		s.Height(34), s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
		s.Radius(6), s.Padding(0, 6), s.Cursor(s.CursorPointer), s.Hover(s.Background(p.Hover)),
	).OnClick(onClick).Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(p.TextSecondary), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(theme.SizeBody), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
		ui.Icon(theme.IconChevronR).Style(s.Width(14), s.Height(14), s.TextColor(p.TextMuted), s.NoShrink(true))
	})
}

func inspectorCard(p *theme.Palette, title string, body func()) {
	ui.Column().Style(s.Padding(14, 0, 0, 0), s.Gap(10), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.TextColor(p.Text))
		body()
	})
}

func kvRow(p *theme.Palette, key, value string) {
	kvRowBound(p, key, func() string { return value })
}

func kvRowBound(p *theme.Palette, key string, value func() string) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(key).Style(s.FontSize(theme.SizeMeta), s.TextColor(p.TextMuted), s.NoShrink(true))
		ui.Text(value).Style(s.FontSize(theme.SizeBody), s.TextColor(p.Text), s.FontFeatures("tnum"), s.Grow(1), s.MinWidth(0), s.TextAlign(s.End), s.SingleLine(true)).TooltipTruncated()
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
