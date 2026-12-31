package components

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// Modals renders all active L3 modal dialogs and alert confirmations for the window.
func Modals(st *store.AppStore) {
	quickConnectModal(st)
	bookmarkModal(st)
	channelPasswordModal(st)
	privilegeKeyModal(st)
	hostMessageModal(st)
	clientModerationModal(st)
	moveClientModal(st)
	channelEditorModal(st)
	channelDeleteModal(st)
	moveChannelModal(st)
	clientGroupsModal(st)
	privilegeKeysModal(st)
	serverEditModal(st)
	bansModal(st)
	clientDBModal(st)
	profileModal(st)
	pokeModal(st)
	offlineModal(st)
	whisperModal(st)
	identityCreateModal(st)
	identityQRModal(st)
	screenShareModal(st)
	deleteConfirmAlert(st)
}

func quickConnectModal(st *store.AppStore) {
	open := overlaySyncBool(st, func() bool { return st.QuickConnectModalOpen }, func(v bool) {
		st.QuickConnectModalOpen = v
		st.Bump()
	})
	ui.Dialog(open, func(panel ui.Element) {
		modalBody(st, 420, 14, func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Text("快速连接服务器").Style(s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold), s.Grow(1))
				ui.ButtonBase().Label("关闭快速连接").Style(
					s.Width(28),
					s.Height(28),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
				).Children(func() {
					ui.Icon(theme.IconClose).Style(
						s.Width(15),
						s.Height(15),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				}).OnClick(func() {
					st.QuickConnectModalOpen = false
					open.Set(false)
					st.Bump()
				})
			})

			QuickConnectFormBody(st)
		})
	})
}

// QuickConnectFormBody renders the shared quick-connect form used both on Welcome page and QuickConnect modal.
func QuickConnectFormBody(st *store.AppStore) {
	f := &st.QuickConnect
	address := overlaySync(st, func() string { return f.Address }, func(v string) { f.Address = v })
	nickname := overlaySync(st, func() string { return f.Nickname }, func(v string) { f.Nickname = v })
	advOpen := overlaySyncBool(st, func() bool { return f.AdvancedOpen }, func(v bool) { f.AdvancedOpen = v })
	srvPass := overlaySync(st, func() string { return f.ServerPassword }, func(v string) { f.ServerPassword = v })
	defCh := overlaySync(st, func() string { return f.DefaultChannel }, func(v string) { f.DefaultChannel = v })
	chPass := overlaySync(st, func() string { return f.ChannelPassword }, func(v string) { f.ChannelPassword = v })
	defTok := overlaySync(st, func() string { return f.DefaultToken }, func(v string) { f.DefaultToken = v })
	autoSub := overlaySyncBool(st, func() bool { return f.AutoSubscribeAll }, func(v bool) { f.AutoSubscribeAll = v })
	autoRec := overlaySyncBool(st, func() bool { return f.AutoReconnect }, func(v bool) { f.AutoReconnect = v })

	submit := func() {
		st.ConnectQuick()
		st.Bump()
	}

	ui.Column().Style(s.Gap(16)).Children(func() {
		overlayLabeledField(st, "服务器地址", func() {
			ui.TextInput(address).Placeholder("域名或 IP 地址，可包含端口").OnSubmit(submit).Style(s.Width(s.Percent(100)), s.Height(40))
		})
		overlayLabeledField(st, "显示昵称", func() {
			ui.TextInput(nickname).Placeholder("输入你在频道中的昵称").OnSubmit(submit).Style(s.Width(s.Percent(100)), s.Height(40))
		})

		ui.Show(func() bool {
			st.Revision.Get()
			return len(st.Identities) > 0
		}, func() {
			identityLabel := func(id service.IdentityDTO) string {
				return fmt.Sprintf("%s（安全等级 %d）", id.Name, id.SecurityLevel)
			}
			selected := overlaySync(st, func() string {
				for _, id := range st.Identities {
					if id.ID == f.IdentityID {
						return identityLabel(id)
					}
				}
				return "默认身份"
			}, func(sel string) {
				if sel == "默认身份" {
					f.IdentityID = ""
					return
				}
				for _, id := range st.Identities {
					if identityLabel(id) == sel {
						f.IdentityID = id.ID
						break
					}
				}
			})
			overlayLabeledField(st, "使用身份", func() {
				ui.Select(selected, func() []string {
					st.Revision.Get()
					names := make([]string, 0, len(st.Identities)+1)
					names = append(names, "默认身份")
					for _, id := range st.Identities {
						names = append(names, identityLabel(id))
					}
					return names
				}).Style(s.Width(s.Percent(100)), s.Height(40))
			})
		})

		ui.Collapsible("更多连接选项", advOpen, func() {
			ui.Column().Style(s.Gap(8), s.Padding(6, 0, 0, 0)).Children(func() {
				overlayLabeledField(st, "服务器密码", func() {
					ui.TextInput(srvPass).Password(true).Placeholder("无密码请留空").Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "默认进入频道", func() {
					ui.TextInput(defCh).Placeholder("例如 大厅 或 /1").Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "频道密码", func() {
					ui.TextInput(chPass).Password(true).Placeholder("无密码请留空").Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "权限密钥", func() {
					ui.TextInput(defTok).Password(true).Placeholder("可选").Style(s.Width(s.Percent(100)))
				})
				ui.Checkbox(autoSub, "连接后显示全部频道成员")
				ui.Checkbox(autoRec, "断线后自动重连")
			})
		})

		ui.Show(func() bool {
			st.Revision.Get()
			return f.Error != ""
		}, func() {
			ui.Row().Style(
				s.Padding(8, 10),
				s.Radius(8),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.DangerSoft })),
			).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					return f.Error
				}).Style(
					s.FontSize(theme.SizeBody),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
		})

		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Padding(0)).Children(func() {
			ui.PrimaryButton(func() string {
				st.Revision.Get()
				if st.Session().Connecting {
					return "正在连接…"
				}
				return "立即连接"
			}).Disabled(func() bool {
				st.Revision.Get()
				return st.Session().Connecting || strings.TrimSpace(address.Get()) == ""
			}).Style(
				s.Grow(1), s.Height(42),
				s.Disabled(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text)),
			).OnClick(submit)
		})
	})
}

func bookmarkModal(st *store.AppStore) {
	m := &st.BookmarkModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			st.ClearFormSaved(store.FormKeyBookmark)
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		seqInit, _, resetInit, _ := st.FormSavedState(store.FormKeyBookmark)
		editingID := m.EditingID
		lastSeq := seqInit
		lastResetGen := resetInit
		baseline := m.Snapshot()
		dirtyRev := ui.NewSignal[uint64](0)
		bumpDirty := func() { dirtyRev.Set(dirtyRev.Peek() + 1) }

		syncBaseline := func() {
			seq, active, resetGen, rawSnap := st.FormSavedState(store.FormKeyBookmark)
			if resetGen != lastResetGen {
				editingID = m.EditingID
				lastSeq = seq
				lastResetGen = resetGen
				baseline = m.Snapshot()
			}
			if active && seq != lastSeq {
				lastSeq = seq
				editingID = m.EditingID
				if savedSnap, ok := rawSnap.(store.BookmarkFormSnapshot); ok {
					baseline = savedSnap
				} else {
					baseline = m.Snapshot()
				}
			} else if m.EditingID != editingID {
				editingID = m.EditingID
				baseline = m.Snapshot()
			}
		}

		ui.Watch(func() uint64 {
			return st.Revision.Get()
		}, func(_, _ uint64) {
			syncBaseline()
			bumpDirty()
		})

		dirty := func() bool {
			st.Revision.Get()
			dirtyRev.Get()
			return m.DirtyComparedTo(baseline)
		}
		submitting := func() bool {
			st.Revision.Get()
			return st.IsFormSubmitting(store.FormKeyBookmark)
		}

		nameSig := overlaySync(st, func() string { return m.Name }, func(v string) { m.Name = v; bumpDirty() })
		addrSig := overlaySync(st, func() string { return m.Address }, func(v string) { m.Address = v; bumpDirty() })
		nickSig := overlaySync(st, func() string { return m.Nickname }, func(v string) { m.Nickname = v; bumpDirty() })
		defChSig := overlaySync(st, func() string { return m.DefaultChannel }, func(v string) { m.DefaultChannel = v; bumpDirty() })
		srvPWSig := overlaySync(st, func() string { return m.ServerPassword }, func(v string) { m.ServerPassword = v; bumpDirty() })
		chPWSig := overlaySync(st, func() string { return m.ChannelPassword }, func(v string) { m.ChannelPassword = v; bumpDirty() })
		tokSig := overlaySync(st, func() string { return m.DefaultToken }, func(v string) { m.DefaultToken = v; bumpDirty() })
		notesSig := overlaySync(st, func() string { return m.Notes }, func(v string) { m.Notes = v; bumpDirty() })
		autoSubSig := overlaySyncBool(st, func() bool { return m.AutoSubscribeAll }, func(v bool) { m.AutoSubscribeAll = v; bumpDirty() })

		cols := 2
		if st.PhoneMode {
			cols = 1
		}
		modalBody(st, 450, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					if m.EditingID != "" {
						return "编辑书签"
					}
					return "新建书签"
				}).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Dynamic(func() {
					UnsavedStatusPill(st, store.FormKeyBookmark, dirty())
				})
			})
			ui.Dynamic(func() {
				UnsavedAccentBar(st, store.FormKeyBookmark, dirty())
			})

			ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(10)).Children(func() {
				overlayLabeledField(st, "书签名称", func() {
					ui.TextInput(nameSig).Placeholder("例如 好友开黑房").Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "服务器地址", func() {
					ui.TextInput(addrSig).Placeholder("地址或 地址:端口").Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "昵称", func() {
					ui.TextInput(nickSig).Placeholder("留空使用默认昵称").Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "默认进入频道", func() {
					ui.TextInput(defChSig).Placeholder("可选").Style(s.Width(s.Percent(100)))
				})
			})

			ui.Show(func() bool {
				st.Revision.Get()
				return len(st.Identities) > 0
			}, func() {
				selected := overlaySync(st, func() string {
					for _, id := range st.Identities {
						if id.ID == m.IdentityID {
							return id.Name
						}
					}
					return "使用默认身份"
				}, func(sel string) {
					if sel == "使用默认身份" {
						m.IdentityID = ""
					} else {
						for _, id := range st.Identities {
							if id.Name == sel {
								m.IdentityID = id.ID
								break
							}
						}
					}
					bumpDirty()
				})
				overlayLabeledField(st, "绑定身份", func() {
					ui.Select(selected, func() []string {
						st.Revision.Get()
						names := make([]string, 0, len(st.Identities)+1)
						names = append(names, "使用默认身份")
						for _, id := range st.Identities {
							names = append(names, id.Name)
						}
						return names
					}).Style(s.Width(s.Percent(100)))
				})
			})

			ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(10)).Children(func() {
				overlayLabeledField(st, "服务器密码", func() {
					ui.TextInput(srvPWSig).Password(true).Placeholder(func() string {
						st.Revision.Get()
						if m.HasServerPassword {
							return "已设置密码，留空保持不变"
						}
						return "无密码请留空"
					}).Style(s.Width(s.Percent(100)))
				})
				overlayLabeledField(st, "频道密码", func() {
					ui.TextInput(chPWSig).Password(true).Placeholder(func() string {
						st.Revision.Get()
						if m.HasChannelPassword {
							return "已设置密码，留空保持不变"
						}
						return "无密码请留空"
					}).Style(s.Width(s.Percent(100)))
				})
			})
			overlayLabeledField(st, "权限密钥", func() {
				ui.TextInput(tokSig).Password(true).Placeholder(func() string {
					st.Revision.Get()
					if m.HasDefaultToken {
						return "已设置密钥，留空保持不变"
					}
					return "可选"
				}).Style(s.Width(s.Percent(100)))
			})
			overlayLabeledField(st, "备注", func() {
				ui.TextInput(notesSig).Placeholder("可选说明").Style(s.Width(s.Percent(100)))
			})
			ui.Checkbox(autoSubSig, "连接后显示全部频道成员")

			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(submitting).OnClick(func() {
					m.Open = false
					st.ClearFormSaved(store.FormKeyBookmark)
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					if submitting() {
						return "正在保存…"
					}
					return "保存书签"
				}).Disabled(submitting).OnClick(func() {
					st.SubmitBookmarkModal()
					st.Bump()
				})
			})
		})
	})
}

func channelPasswordModal(st *store.AppStore) {
	m := &st.ChannelPasswordModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		pwSig := overlaySync(st, func() string { return m.Password }, func(v string) { m.Password = v })
		submit := func() {
			if !m.Submitting {
				st.JoinChannel(m.ChannelID, m.Password)
				st.Bump()
			}
		}
		modalBody(st, 360, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconLock).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Away })),
				)
				ui.Text("输入频道密码").Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			ui.Text(func() string {
				st.Revision.Get()
				return "加入「" + m.ChannelName + "」需要输入频道密码"
			}).Style(
				s.FontSize(13),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
			ui.TextInput(pwSig).Password(true).Placeholder("请输入密码").OnSubmit(submit).AutoFocus().Style(s.Width(s.Percent(100)))
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").OnClick(func() {
					m.Open = false
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在验证…"
					}
					return "进入频道"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(submit)
			})
		})
	})
}

func privilegeKeyModal(st *store.AppStore) {
	m := &st.PrivilegeKeyModal
	open := ui.NewSignal(false)

	ui.Watch(func() bool {
		st.Revision.Get()
		return m.Open && m.SessionID == st.ActiveSessionID && st.IsConnected()
	}, func(v, _ bool) {
		if m.Open && !v {
			st.ClosePrivilegeKeyModal()
			if open.Peek() {
				open.Set(false)
			}
			st.Bump()
			return
		}
		if open.Peek() != v {
			open.Set(v)
		}
	})

	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v && m.Open {
			st.ClosePrivilegeKeyModal()
			st.Bump()
		}
	})

	ui.Dialog(open, func(panel ui.Element) {
		if st.PhoneMode {
			panel.OverlayShortcut(0, ui.KeyBack, func() {
				st.ClosePrivilegeKeyModal()
				open.Set(false)
				st.Bump()
			})
		}
		tokSig := overlaySync(st, func() string { return m.Token }, func(v string) { m.Token = v })
		pending := func() bool {
			st.Revision.Get()
			return st.PrivilegeKeyPending()
		}
		submit := func() {
			if !st.PrivilegeKeyPending() {
				st.SubmitPrivilegeKeyModal()
				st.Bump()
			}
		}

		modalBody(st, 380, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconKey).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
				)
				ui.Text("兑换权限密钥").Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			ui.Text(func() string {
				st.Revision.Get()
				if m.FromServerHint {
					return "当前服务器提示需要输入权限密钥以完成权限授予"
				}
				return "请输入服务器管理员提供的权限密钥以获取对应权限"
			}).Style(
				s.FontSize(13),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
			ui.TextInput(tokSig).Password(true).ReadOnly(func() bool {
				st.Revision.Get()
				return m.Submitting
			}).Placeholder("请输入权限密钥").OnSubmit(submit).AutoFocus().OnChange(func() {
				if m.Error != "" {
					m.Error = ""
					st.Bump()
				}
			}).Style(s.Width(s.Percent(100)))
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "关闭"
					}
					return "取消"
				}).OnClick(func() {
					m.Open = false
					st.ClosePrivilegeKeyModal()
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					if pending() {
						return "正在兑换…"
					}
					return "兑换"
				}).Disabled(pending).OnClick(submit)
			})
		})
	})
}

func hostMessageModal(st *store.AppStore) {
	m := &st.HostMessageModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		if !v {
			st.CloseHostMessageModal()
		} else {
			m.Open = true
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		if st.PhoneMode {
			panel.OverlayShortcut(0, ui.KeyBack, func() {
				st.CloseHostMessageModal()
				open.Set(false)
				st.Bump()
			})
		}
		maxImgW := float32(390)
		if st.PhoneMode {
			maxImgW = 260
		}

		modalBody(st, 440, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					st.Revision.Get()
					p := st.PaletteTokens()
					icon := theme.IconServer
					iconColor := p.Accent
					if m.IsQuit {
						icon = theme.IconDisconnect
						iconColor = p.Danger
					}
					ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(iconColor), s.NoShrink(true))
				})
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(func() string {
						st.Revision.Get()
						if m.IsQuit {
							return "服务器已断开连接"
						}
						return "服务器公告"
					}).Style(
						s.FontSize(16),
						s.FontWeight(s.Bold),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
						s.SingleLine(true),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						return m.ServerName != ""
					}, func() {
						ui.Text(func() string {
							st.Revision.Get()
							return m.ServerName
						}).Style(
							s.FontSize(12),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
							s.SingleLine(true),
						)
					})
				})
			})
			ui.Box().Style(
				s.Padding(10, 12),
				s.Radius(8),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
				s.BorderWidth(1),
				s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
				s.Width(s.Fill),
			).Children(func() {
				ui.Show(func() bool {
					st.Revision.Get()
					return strings.TrimSpace(m.Message) == ""
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						if m.IsQuit {
							return "服务器要求断开连接"
						}
						return "服务器没有提供公告内容"
					}).Style(
						s.FontSize(13.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
					)
				}, func() {
					ui.DynamicOn(func() struct {
						msg  string
						dark bool
					} {
						st.Revision.Get()
						return struct {
							msg  string
							dark bool
						}{msg: m.Message, dark: st.PaletteTokens().Dark}
					}, func(k struct {
						msg  string
						dark bool
					}) {
						p := st.PaletteTokens()
						BBCodeText(st, p, k.msg, BBCodeOptions{
							FontSize:                 13.5,
							TextColor:                p.Text,
							MaxImgW:                  maxImgW,
							MaxImgH:                  260,
							UseHostMessageImageCache: true,
						})
					})
				})
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.PrimaryButton("我知道了").AutoFocus().OnClick(func() {
					m.Open = false
					st.CloseHostMessageModal()
					open.Set(false)
					st.Bump()
				})
			})
		})
	})
}

func clientModerationModal(st *store.AppStore) {
	m := &st.ClientModerationModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		reasonSig := overlaySync(st, func() string { return m.Reason }, func(v string) { m.Reason = v })
		durLabels := []string{"10 分钟", "1 小时", "1 天", "7 天", "永久"}
		durValues := []int64{600, 3600, 86400, 604800, 0}
		durSig := overlaySync(st, func() string {
			for i, v := range durValues {
				if v == m.BanDurationSec {
					return durLabels[i]
				}
			}
			return durLabels[1]
		}, func(label string) {
			for i, l := range durLabels {
				if l == label {
					m.BanDurationSec = durValues[i]
					break
				}
			}
		})

		modalBody(st, 380, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconShield).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
				ui.Text(func() string {
					st.Revision.Get()
					switch m.Mode {
					case "kick_server":
						return "踢出服务器"
					case "ban":
						return "封禁成员"
					default:
						return "踢出频道"
					}
				}).Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			ui.Text(func() string {
				st.Revision.Get()
				switch m.Mode {
				case "kick_server":
					return "将「" + m.ClientName + "」踢出当前服务器"
				case "ban":
					return "限制「" + m.ClientName + "」再次加入当前服务器"
				default:
					return "将「" + m.ClientName + "」移回默认频道"
				}
			}).Style(
				s.FontSize(13),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Mode == "ban"
			}, func() {
				overlayLabeledField(st, "封禁时长", func() {
					ui.Select(durSig, durLabels).Style(s.Width(s.Percent(100)))
				})
			})
			overlayLabeledField(st, "原因（可选）", func() {
				ui.TextInput(reasonSig).Placeholder("填写说明（可留空）").AutoFocus().Style(s.Width(s.Percent(100)))
			})
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在提交…"
					}
					if m.Mode == "ban" {
						return "确认封禁"
					}
					return "确认踢出"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.SubmitModerationModal()
					st.Bump()
				})
			})
		})
	})
}

func moveClientModal(st *store.AppStore) {
	m := &st.MoveClientModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		getOpts := func() ([]string, []uint64) {
			sess := st.Session()
			channels := sess.OrderedChannels()
			opts := make([]string, 0, len(channels))
			ids := make([]uint64, 0, len(channels))
			for _, ch := range channels {
				label := ch.Name
				if ch.ID == sess.OwnChannelID {
					label += "（当前频道）"
				}
				opts = append(opts, label)
				ids = append(ids, ch.ID)
			}
			return opts, ids
		}
		sel := overlaySync(st, func() string {
			opts, ids := getOpts()
			if len(opts) == 0 {
				return ""
			}
			for i, id := range ids {
				if id == m.TargetChannelID {
					return opts[i]
				}
			}
			return opts[0]
		}, func(label string) {
			opts, ids := getOpts()
			for i, opt := range opts {
				if opt == label {
					m.TargetChannelID = ids[i]
					break
				}
			}
		})
		if m.TargetChannelID == 0 {
			if _, ids := getOpts(); len(ids) > 0 {
				m.TargetChannelID = ids[0]
			}
		}
		pwSig := overlaySync(st, func() string { return m.Password }, func(v string) { m.Password = v })

		modalBody(st, 380, 12, func() {
			ui.Text(func() string {
				st.Revision.Get()
				return "移动成员 · " + m.ClientName
			}).Style(s.FontSize(16), s.FontWeight(s.Bold))
			overlayLabeledField(st, "目标频道", func() {
				ui.Show(func() bool {
					st.Revision.Get()
					opts, _ := getOpts()
					return len(opts) == 0
				}, func() {
					ui.Text("暂无可用频道").Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				}, func() {
					ui.Select(sel, func() []string {
						st.Revision.Get()
						opts, _ := getOpts()
						return opts
					}).Style(s.Width(s.Percent(100)))
				})
			})
			overlayLabeledField(st, "频道密码（若目标频道加密，可选）", func() {
				ui.TextInput(pwSig).Password(true).Placeholder("留空或填写频道密码").Style(s.Width(s.Percent(100)))
			})
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在移动…"
					}
					return "移动"
				}).Disabled(func() bool {
					st.Revision.Get()
					opts, _ := getOpts()
					return m.Submitting || len(opts) == 0
				}).OnClick(func() {
					st.SubmitMoveClientModal()
					st.Bump()
				})
			})
		})
	})
}

func channelEditorModal(st *store.AppStore) {
	m := &st.ChannelEditorModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			st.ClearFormSaved(store.FormKeyChannelEditor)
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		dirtyRev := ui.NewSignal[uint64](0)
		bumpDirty := func() { dirtyRev.Set(dirtyRev.Peek() + 1) }
		pageSig := overlaySync(st, func() int { return m.Page }, func(v int) { m.Page = v })
		dirty := func() bool {
			st.Revision.Get()
			dirtyRev.Get()
			return m.HasUnsavedChanges()
		}

		advancedModalBody(430, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					if m.Editing {
						return "编辑频道"
					}
					if m.ParentID != 0 {
						return "新建子频道"
					}
					return "新建频道"
				}).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Dynamic(func() {
					UnsavedStatusPill(st, store.FormKeyChannelEditor, dirty())
				})
			})
			ui.Dynamic(func() {
				UnsavedAccentBar(st, store.FormKeyChannelEditor, dirty())
			})
			ui.Show(func() bool {
				st.Revision.Get()
				return !m.Editing && m.ParentName != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return "所属上级频道：" + m.ParentName
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)
			})

			ui.Segmented(pageSig, "常规", "语音", "高级").FillEqually()
			ui.DynamicOn(pageSig.Get, func(page int) {
				adminPage(page, func() {
					switch page {
					case 0:
						p := st.PaletteTokens()
						nameSig := overlaySync(st, func() string { return m.Name }, func(v string) { m.Name = v; bumpDirty() })
						topicSig := overlaySync(st, func() string { return m.Topic }, func(v string) { m.Topic = v; bumpDirty() })
						pwSig := overlaySync(st, func() string { return m.Password }, func(v string) { m.Password = v; bumpDirty() })
						clearPWSig := overlaySyncBool(st, func() bool { return m.ClearPassword }, func(v bool) { m.ClearPassword = v; bumpDirty() })
						maxClientsSig := overlaySync(st, func() string { return m.MaxClientsStr }, func(v string) { m.MaxClientsStr = v; bumpDirty() })
						typeIdx := overlaySync(st, func() int {
							switch m.ChannelType {
							case "semipermanent":
								return 1
							case "temporary":
								return 2
							default:
								return 0
							}
						}, func(idx int) {
							switch idx {
							case 1:
								m.ChannelType = "semipermanent"
							case 2:
								m.ChannelType = "temporary"
							default:
								m.ChannelType = "permanent"
							}
							bumpDirty()
						})

						overlayLabeledField(st, "频道名称", func() {
							ui.TextInput(nameSig).Placeholder("例如 开黑大厅").AutoFocus().Style(s.Width(s.Percent(100)))
						})
						overlayLabeledField(st, "频道话题", func() {
							ui.TextInput(topicSig).Placeholder("可选简短说明").Style(s.Width(s.Percent(100)))
						})
						overlayLabeledField(st, "频道说明", func() {
							bbcodeTextInput("channel-desc", &m.Description, p, bbcodeInputOptions{
								label:       "频道说明输入框",
								placeholder: "可选详细说明",
								widthPct:    100,
								phoneMode:   st.PhoneMode,
								syncRev:     st.Revision,
							}).OnChange(bumpDirty)
						})
						overlayLabeledField(st, "频道密码", func() {
							ui.TextInput(pwSig).Password(true).Placeholder(func() string {
								st.Revision.Get()
								if m.Editing && m.HasPassword {
									return "留空保持原密码"
								}
								return "可选，留空表示不设密码"
							}).Disabled(clearPWSig).Style(s.Width(s.Percent(100)))
						})
						ui.Show(func() bool {
							st.Revision.Get()
							return m.Editing && m.HasPassword
						}, func() {
							ui.Checkbox(clearPWSig, "清除现有频道密码")
						})
						overlayLabeledField(st, "频道类型", func() {
							ui.Segmented(typeIdx, "永久", "半永久", "临时").FillEqually()
						})
						overlayLabeledField(st, "人数上限", func() {
							ui.TextInput(maxClientsSig).Placeholder("留空或 -1 表示不限人数").Style(s.Width(s.Percent(100)))
						})
					case 1:
						codecIdx := overlaySync(st, func() int {
							if m.Codec == "opus_music" {
								return 1
							}
							return 0
						}, func(idx int) {
							if idx == 1 {
								m.Codec = "opus_music"
							} else {
								m.Codec = "opus_voice"
							}
							bumpDirty()
						})
						qualitySig := overlaySync(st, func() float64 { return m.Quality }, func(v float64) { m.Quality = v; bumpDirty() })

						overlayLabeledField(st, "声音模式", func() {
							ui.Segmented(codecIdx, "语音通话", "音乐播放").FillEqually()
						})
						ui.Column().Style(s.Gap(4)).Children(func() {
							ui.Row().Children(func() {
								ui.Text("音质等级").Style(
									s.FontSize(12.5),
									s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
									s.Grow(1),
								)
								ui.Text(func() string {
									return fmt.Sprintf("%.0f / 10", qualitySig.Get())
								}).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
							})
							ui.Slider(qualitySig, 0, 10).Style(s.Width(s.Percent(100)))
						})
						channelVoiceSettings(st, dirtyRev)
					case 2:
						channelAdvancedSettings(st, dirtyRev)
					}
				})
			})

			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.ClearFormSaved(store.FormKeyChannelEditor)
					*m = store.ChannelEditorModalState{}
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在提交…"
					}
					if m.Editing {
						return "保存修改"
					}
					return "创建频道"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.SubmitChannelEditorModal()
					st.Bump()
				})
			})
		})
	})
}

func channelDeleteModal(st *store.AppStore) {
	m := &st.ChannelDeleteModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		forceSig := overlaySyncBool(st, func() bool { return m.Force }, func(v bool) { m.Force = v })
		modalBody(st, 370, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconShield).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
				ui.Text("删除频道").Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			ui.Text(func() string {
				st.Revision.Get()
				return "确定删除频道「" + m.ChannelName + "」吗？此操作无法撤销。"
			}).Style(
				s.FontSize(13),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
			ui.Checkbox(forceSig, "强制删除（将频道内成员移回默认频道）")
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在删除…"
					}
					return "确认删除"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.SubmitDeleteChannelModal()
					st.Bump()
				})
			})
		})
	})
}

func moveChannelModal(st *store.AppStore) {
	m := &st.MoveChannelModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		parentRev := ui.NewSignal[uint64](0)
		bumpParent := func() { parentRev.Set(parentRev.Peek() + 1) }

		getParents := func() ([]string, []uint64) {
			parents := st.Session().ChannelParentChoices(m.ChannelID)
			labels := make([]string, len(parents))
			ids := make([]uint64, len(parents))
			for i, ch := range parents {
				labels[i] = ch.Label
				ids[i] = ch.ID
			}
			return labels, ids
		}
		parentSel := overlaySync(st, func() string {
			labels, ids := getParents()
			if len(labels) == 0 {
				return ""
			}
			for i, id := range ids {
				if id == m.ParentID {
					return labels[i]
				}
			}
			return labels[0]
		}, func(label string) {
			labels, ids := getParents()
			for i, l := range labels {
				if l == label {
					if m.ParentID != ids[i] {
						m.ParentID = ids[i]
						m.OrderID = 0
						for _, sib := range st.Session().ChannelSiblings(m.ParentID) {
							if sib.ID != m.ChannelID {
								m.OrderID = sib.ID
							}
						}
						bumpParent()
					}
					break
				}
			}
		})
		if _, ids := getParents(); len(ids) > 0 {
			found := false
			for _, id := range ids {
				if id == m.ParentID {
					found = true
					break
				}
			}
			if !found {
				m.ParentID = ids[0]
			}
		}

		getOrders := func() ([]string, []uint64) {
			siblings := st.Session().ChannelSiblings(m.ParentID)
			orderIDs := []uint64{0}
			orderLabels := []string{"排在最前"}
			for _, sib := range siblings {
				if sib.ID == m.ChannelID {
					continue
				}
				orderIDs = append(orderIDs, sib.ID)
				orderLabels = append(orderLabels, "排在「"+sib.Name+"」之后")
			}
			return orderLabels, orderIDs
		}
		orderSel := overlaySync(st, func() string {
			parentRev.Get()
			labels, ids := getOrders()
			for i, id := range ids {
				if id == m.OrderID {
					return labels[i]
				}
			}
			return labels[0]
		}, func(label string) {
			labels, ids := getOrders()
			for i, l := range labels {
				if l == label {
					m.OrderID = ids[i]
					break
				}
			}
		})
		ui.Watch(parentRev.Get, func(_, _ uint64) {
			labels, ids := getOrders()
			for i, id := range ids {
				if id == m.OrderID {
					orderSel.Set(labels[i])
					return
				}
			}
			orderSel.Set(labels[0])
		})

		modalBody(st, 400, 12, func() {
			ui.Text(func() string {
				st.Revision.Get()
				return "移动与排序频道 · " + m.ChannelName
			}).Style(s.FontSize(16), s.FontWeight(s.Bold))
			overlayLabeledField(st, "目标上级频道", func() {
				ui.Select(parentSel, func() []string {
					st.Revision.Get()
					labels, _ := getParents()
					return labels
				}).Style(s.Width(s.Percent(100)))
			})
			overlayLabeledField(st, "同级排序位置", func() {
				ui.Select(orderSel, func() []string {
					st.Revision.Get()
					parentRev.Get()
					labels, _ := getOrders()
					return labels
				}).Style(s.Width(s.Percent(100)))
			})
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在移动…"
					}
					return "确认移动"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.SubmitMoveChannelModal()
					st.Bump()
				})
			})
		})
	})
}

func profileModal(st *store.AppStore) {
	m := &st.ProfileModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			st.ClearFormSaved(store.FormKeyProfile)
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		avatarPtr := m.Avatar
		baseline := m.Snapshot()
		seqInit, _, resetInit, _ := st.FormSavedState(store.FormKeyProfile)
		lastSeq := seqInit
		lastResetGen := resetInit
		dirtyRev := ui.NewSignal[uint64](0)
		bumpDirty := func() { dirtyRev.Set(dirtyRev.Peek() + 1) }

		syncBaseline := func() {
			seq, active, resetGen, rawSnap := st.FormSavedState(store.FormKeyProfile)
			if avatarPtr != m.Avatar || resetGen != lastResetGen {
				reopened := avatarPtr != m.Avatar
				avatarPtr = m.Avatar
				baseline = m.Snapshot()
				if reopened {
					st.ClearFormSaved(store.FormKeyProfile)
					seq, active, resetGen, rawSnap = st.FormSavedState(store.FormKeyProfile)
				}
				lastSeq = seq
				lastResetGen = resetGen
			}
			if active && seq != lastSeq {
				lastSeq = seq
				if savedSnap, ok := rawSnap.(store.ProfileFormSnapshot); ok {
					baseline = savedSnap
				} else {
					baseline = m.Snapshot()
				}
			}
		}

		ui.Watch(func() uint64 {
			return st.Revision.Get()
		}, func(_, _ uint64) {
			syncBaseline()
			bumpDirty()
		})

		dirty := func() bool {
			st.Revision.Get()
			dirtyRev.Get()
			return m.DirtyComparedTo(baseline)
		}
		submitting := func() bool {
			st.Revision.Get()
			return st.IsFormSubmitting(store.FormKeyProfile)
		}

		nickSig := overlaySync(st, func() string { return m.Nickname }, func(v string) { m.Nickname = v; bumpDirty() })
		descSig := overlaySync(st, func() string { return m.Description }, func(v string) { m.Description = v; bumpDirty() })
		cmdSig := overlaySyncBool(st, func() bool { return m.ChannelCommander }, func(v bool) { m.ChannelCommander = v; bumpDirty() })
		awaySig := overlaySyncBool(st, func() bool { return m.Away }, func(v bool) { m.Away = v; bumpDirty() })
		awayMsgSig := overlaySync(st, func() string { return m.AwayMessage }, func(v string) { m.AwayMessage = v; bumpDirty() })

		modalBody(st, 400, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("个人资料与状态").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Dynamic(func() {
					UnsavedStatusPill(st, store.FormKeyProfile, dirty())
				})
			})
			ui.Dynamic(func() {
				UnsavedAccentBar(st, store.FormKeyProfile, dirty())
			})
			ui.Dynamic(func() {
				st.Revision.Get()
				profileAvatar(st, st.PaletteTokens())
			})
			overlayLabeledField(st, "昵称", func() {
				ui.TextInput(nickSig).Placeholder("输入显示昵称").Style(s.Width(s.Percent(100)))
			})
			overlayLabeledField(st, "个人简介", func() {
				ui.TextInput(descSig).Placeholder("向大家介绍一下自己").Style(s.Width(s.Percent(100)))
			})
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Switch(cmdSig, "频道指挥官")
			})
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Switch(awaySig, "设为离开状态")
			})
			ui.Show(awaySig, func() {
				overlayLabeledField(st, "离开说明", func() {
					ui.TextInput(awayMsgSig).Placeholder("例如 吃饭中、稍后回来").Style(s.Width(s.Percent(100)))
				})
			})
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(submitting).OnClick(func() {
					m.Open = false
					st.ClearFormSaved(store.FormKeyProfile)
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					if submitting() {
						return "正在保存…"
					}
					return "保存"
				}).Disabled(func() bool {
					st.Revision.Get()
					return submitting() || m.Avatar.Pending()
				}).OnClick(func() {
					st.SubmitProfileModal()
					st.Bump()
				})
			})
		})
	})
}

func pokeModal(st *store.AppStore) {
	m := &st.PokeModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		p := st.PaletteTokens()
		send := func() {
			cid, name, msg := m.ClientID, m.ClientName, m.Message
			m.Open = false
			open.Set(false)
			st.SendPoke(cid, name, msg)
			st.Bump()
		}
		modalBody(st, 360, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconPoke).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(pal *theme.Palette) s.Color { return pal.Whisper })),
				)
				ui.Text(func() string {
					st.Revision.Get()
					return "戳一戳 " + m.ClientName
				}).Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			bbcodeTextInput("poke-message", &m.Message, p, bbcodeInputOptions{
				label:       "戳一戳内容输入框",
				placeholder: "输入提醒内容（可留空）",
				autoFocus:   true,
				widthPct:    100,
				phoneMode:   st.PhoneMode,
				syncRev:     st.Revision,
			}).OnSubmit(send)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").OnClick(func() {
					m.Open = false
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton("发送").OnClick(send)
			})
		})
	})
}

func whisperModal(st *store.AppStore) {
	m := &st.WhisperModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		modeRev := ui.NewSignal[uint64](0)
		bumpMode := func() { modeRev.Set(modeRev.Peek() + 1) }

		modeIdx := overlaySync(st, func() int {
			if m.GroupMode {
				return 1
			}
			return 0
		}, func(idx int) {
			m.GroupMode = idx == 1
			bumpMode()
		})

		modalBody(st, 460, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconWhisper).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Whisper })),
				)
				ui.Text("选择悄悄话对象").Style(s.FontSize(17), s.FontWeight(s.Bold))
			})

			ui.Segmented(modeIdx, "指定成员与频道", "按分组发送").FillEqually()

			ui.Show(func() bool {
				st.Revision.Get()
				modeRev.Get()
				return !m.GroupMode
			}, func() {
				ui.ScrollView().Style(
					s.Height(230),
					s.Padding(8),
					s.Radius(8),
					s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
					s.BorderWidth(1),
					s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Border })),
					s.Gap(10),
				).Children(func() {
					ui.Text("在线成员").Style(
						s.FontSize(12),
						s.FontWeight(s.Bold),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						return len(st.Session().OrderedClients()) == 0
					}, func() {
						ui.Text("暂无可选成员，请先连接服务器").Style(
							s.FontSize(12.5),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						)
					})
					ui.For(func() []service.ClientDTO {
						st.Revision.Get()
						sess := st.Session()
						all := sess.OrderedClients()
						out := make([]service.ClientDTO, 0, len(all))
						for _, cl := range all {
							if cl.ID != sess.OwnClientID {
								out = append(out, cl)
							}
						}
						return out
					}, func(cl service.ClientDTO) uint16 {
						return cl.ID
					}, func(cl service.ClientDTO) {
						cid := cl.ID
						checked := overlaySyncBool(st, func() bool {
							return m.SelectedClients[cid]
						}, func(next bool) {
							m.SelectedClients[cid] = next
						})
						ui.Checkbox(checked, cl.Name).Key(fmt.Sprintf("wc-%d", cid))
					})
					ui.Divider()
					ui.Text("频道").Style(
						s.FontSize(12),
						s.FontWeight(s.Bold),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
					ui.For(func() []service.ChannelDTO {
						st.Revision.Get()
						return st.Session().OrderedChannels()
					}, func(ch service.ChannelDTO) uint64 {
						return ch.ID
					}, func(ch service.ChannelDTO) {
						chid := ch.ID
						checked := overlaySyncBool(st, func() bool {
							return m.SelectedChans[chid]
						}, func(next bool) {
							m.SelectedChans[chid] = next
						})
						ui.Checkbox(checked, ch.Name).Key(fmt.Sprintf("wch-%d", chid))
					})
				})
			}, func() {
				groupTypeRev := ui.NewSignal[uint64](0)
				bumpGT := func() { groupTypeRev.Set(groupTypeRev.Peek() + 1) }

				ui.Column().Style(
					s.Gap(10),
					s.Padding(10),
					s.Radius(8),
					s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
					s.BorderWidth(1),
					s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Border })),
				).Children(func() {
					groupTypes := []struct {
						val, label string
					}{
						{service.WhisperGroupServerGroup, "服务器分组"},
						{service.WhisperGroupChannelGroup, "频道分组"},
						{service.WhisperGroupChannelCommander, "频道指挥官"},
						{service.WhisperGroupAllClients, "范围内全部成员"},
					}
					typeLabels := make([]string, len(groupTypes))
					for i, gt := range groupTypes {
						typeLabels[i] = gt.label
					}
					selType := overlaySync(st, func() string {
						for _, gt := range groupTypes {
							if gt.val == m.GroupType {
								return gt.label
							}
						}
						return groupTypes[0].label
					}, func(label string) {
						for _, gt := range groupTypes {
							if gt.label == label {
								m.GroupType = gt.val
								bumpGT()
								break
							}
						}
					})
					overlayLabeledField(st, "对象类型", func() {
						ui.Select(selType, typeLabels).Style(s.Width(s.Percent(100)))
					})

					scopes := []struct {
						val, label string
					}{
						{service.WhisperTargetAllChannels, "全部频道"},
						{service.WhisperTargetCurrentChannel, "当前频道"},
						{service.WhisperTargetParentChannel, "上级频道"},
						{service.WhisperTargetSubchannels, "子频道"},
						{service.WhisperTargetChannelFamily, "同族频道"},
					}
					scopeLabels := make([]string, len(scopes))
					for i, sc := range scopes {
						scopeLabels[i] = sc.label
					}
					selScope := overlaySync(st, func() string {
						for _, sc := range scopes {
							if sc.val == m.GroupTarget {
								return sc.label
							}
						}
						return scopes[0].label
					}, func(label string) {
						for _, sc := range scopes {
							if sc.label == label {
								m.GroupTarget = sc.val
								break
							}
						}
					})
					overlayLabeledField(st, "频道范围", func() {
						ui.Select(selScope, scopeLabels).Style(s.Width(s.Percent(100)))
					})

					ui.Show(func() bool {
						st.Revision.Get()
						groupTypeRev.Get()
						return m.GroupType == service.WhisperGroupServerGroup && len(st.Session().ServerGroups) > 0
					}, func() {
						sel := overlaySync(st, func() string {
							groups := st.Session().OrderedServerGroups()
							if len(groups) == 0 {
								return ""
							}
							for _, g := range groups {
								if g.ID == m.TargetGroupID {
									return g.Name
								}
							}
							return groups[0].Name
						}, func(name string) {
							for _, g := range st.Session().OrderedServerGroups() {
								if g.Name == name {
									m.TargetGroupID = g.ID
									break
								}
							}
						})
						if groups := st.Session().OrderedServerGroups(); len(groups) > 0 {
							found := false
							for _, g := range groups {
								if g.ID == m.TargetGroupID {
									found = true
									break
								}
							}
							if !found {
								m.TargetGroupID = groups[0].ID
							}
						}
						overlayLabeledField(st, "目标服务器分组", func() {
							ui.Select(sel, func() []string {
								st.Revision.Get()
								groups := st.Session().OrderedServerGroups()
								opts := make([]string, 0, len(groups))
								for _, g := range groups {
									opts = append(opts, g.Name)
								}
								return opts
							}).Style(s.Width(s.Percent(100)))
						})
					})

					ui.Show(func() bool {
						st.Revision.Get()
						groupTypeRev.Get()
						return m.GroupType == service.WhisperGroupChannelGroup && len(st.Session().ChannelGroups) > 0
					}, func() {
						sel := overlaySync(st, func() string {
							groups := st.Session().OrderedChannelGroups()
							if len(groups) == 0 {
								return ""
							}
							for _, g := range groups {
								if g.ID == m.TargetGroupID {
									return g.Name
								}
							}
							return groups[0].Name
						}, func(name string) {
							for _, g := range st.Session().OrderedChannelGroups() {
								if g.Name == name {
									m.TargetGroupID = g.ID
									break
								}
							}
						})
						if groups := st.Session().OrderedChannelGroups(); len(groups) > 0 {
							found := false
							for _, g := range groups {
								if g.ID == m.TargetGroupID {
									found = true
									break
								}
							}
							if !found {
								m.TargetGroupID = groups[0].ID
							}
						}
						overlayLabeledField(st, "目标频道分组", func() {
							ui.Select(sel, func() []string {
								st.Revision.Get()
								groups := st.Session().OrderedChannelGroups()
								opts := make([]string, 0, len(groups))
								for _, g := range groups {
									opts = append(opts, g.Name)
								}
								return opts
							}).Style(s.Width(s.Percent(100)))
						})
					})
				})
			})

			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("清除设置").OnClick(func() {
					st.ClearWhisper()
					m.Open = false
					open.Set(false)
					st.Bump()
				})
				ui.Show(func() bool {
					st.Revision.Get()
					return !st.PhoneMode
				}, func() {
					ui.Spacer()
				})
				ui.Button("取消").OnClick(func() {
					m.Open = false
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton("确认设置").OnClick(func() {
					st.SubmitWhisperModal()
					st.Bump()
				})
			})
		})
	})
}

func identityCreateModal(st *store.AppStore) {
	m := &st.IdentityCreateModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		nameSig := overlaySync(st, func() string { return m.Name }, func(v string) { m.Name = v })
		nickSig := overlaySync(st, func() string { return m.DefaultNickname }, func(v string) { m.DefaultNickname = v })
		levelSig := overlaySync(st, func() float64 { return m.MinLevel }, func(v float64) { m.MinLevel = v })
		defSig := overlaySyncBool(st, func() bool { return m.SetDefault }, func(v bool) { m.SetDefault = v })

		modalBody(st, 390, 12, func() {
			ui.Text("新建身份").Style(s.FontSize(17), s.FontWeight(s.Bold))
			overlayLabeledField(st, "身份名称", func() {
				ui.TextInput(nameSig).Placeholder("例如 常用账号").Style(s.Width(s.Percent(100)))
			})
			overlayLabeledField(st, "默认昵称", func() {
				ui.TextInput(nickSig).Placeholder("连接时默认使用的昵称").Style(s.Width(s.Percent(100)))
			})
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Row().Children(func() {
					ui.Text("初始安全等级").Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.Grow(1),
					)
					ui.Text(func() string {
						return fmt.Sprintf("%.0f", levelSig.Get())
					}).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
				})
				ui.Slider(levelSig, 8, 22).Style(s.Width(s.Percent(100)))
			})
			ui.Checkbox(defSig, "设为默认身份")
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return m.Error
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Creating
				}).OnClick(func() {
					m.Open = false
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Creating {
						return "正在生成…"
					}
					return "创建身份"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Creating
				}).OnClick(func() {
					st.SubmitCreateIdentity()
					st.Bump()
				})
			})
		})
	})
}

func deleteConfirmAlert(st *store.AppStore) {
	d := &st.DeleteConfirm
	open := overlaySyncBool(st, func() bool { return d.Open }, func(v bool) {
		d.Open = v
		if !v {
			d.OnOK = nil
		}
		st.Bump()
	})
	ui.DynamicOn(func() string {
		st.Revision.Get()
		if d.Confirm == "" {
			return "删除"
		}
		return d.Confirm
	}, func(confirmLabel string) {
		ui.AlertDialog(
			open,
			func() string {
				st.Revision.Get()
				return d.Title
			},
			func() string {
				st.Revision.Get()
				return d.Message
			},
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{
				Label:       confirmLabel,
				Destructive: true,
				OnClick: func() {
					fn := d.OnOK
					d.OnOK = nil
					d.Open = false
					st.Bump()
					if fn != nil {
						fn()
					}
				},
			},
		)
	})
}

func modalBody(st *store.AppStore, desktopWidth, gap float32, body func()) {
	size := ui.Current().Size()
	ui.Show(func() bool {
		st.Revision.Get()
		return !st.PhoneMode
	}, func() {
		ui.Column().Style(s.Width(desktopWidth), s.Gap(gap)).Children(body)
	}, func() {
		ui.ScrollView().Style(
			s.Width(func() float32 {
				if winW := size.Get().Width; winW > 0 {
					return min(desktopWidth, max(float32(240), winW-64))
				}
				return desktopWidth
			}),
			s.MaxHeight(func() float32 {
				if winH := size.Get().Height; winH > 0 {
					return max(float32(220), winH-96)
				}
				return 520
			}),
			s.MinHeight(0),
			s.Gap(gap),
		).Children(body)
	})
}

func labeledField(p *theme.Palette, label string, field func()) {
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
		field()
	})
}

func overlayLabeledField(st *store.AppStore, label string, field func()) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(label).Style(
			s.FontSize(theme.SizeBody), s.FontWeight(s.Medium),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
		)
		field()
	})
}

func overlayColor(st *store.AppStore, pick func(*theme.Palette) s.Color) func() s.Color {
	return func() s.Color {
		st.Revision.Get()
		return pick(st.PaletteTokens())
	}
}

func overlaySync[T comparable](st *store.AppStore, read func() T, write func(T)) *ui.Signal[T] {
	sig := ui.NewSignal(ui.Untrack(read))
	ui.Watch(func() T {
		st.Revision.Get()
		return read()
	}, func(v, _ T) {
		if sig.Peek() != v {
			sig.Set(v)
		}
	})
	ui.Watch(sig.Get, func(v, _ T) {
		if read() != v {
			write(v)
		}
	})
	return sig
}

func overlaySyncBool(st *store.AppStore, read func() bool, write func(bool)) *ui.Signal[bool] {
	return overlaySync(st, read, write)
}
