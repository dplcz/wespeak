package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// Modals renders all active L3 modal dialogs and alert confirmations for the window.
func Modals(c *ui.Context, st *store.AppStore) {
	quickConnectModal(c, st)
	bookmarkModal(c, st)
	channelPasswordModal(c, st)
	privilegeKeyModal(c, st)
	hostMessageModal(c, st)
	clientModerationModal(c, st)
	moveClientModal(c, st)
	channelEditorModal(c, st)
	channelDeleteModal(c, st)
	moveChannelModal(c, st)
	clientGroupsModal(c, st)
	privilegeKeysModal(c, st)
	serverEditModal(c, st)
	bansModal(c, st)
	clientDBModal(c, st)
	profileModal(c, st)
	pokeModal(c, st)
	offlineModal(c, st)
	whisperModal(c, st)
	identityCreateModal(c, st)
	identityQRModal(c, st)
	deleteConfirmAlert(c, st)
}

func quickConnectModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	ui.Modal(c, &st.QuickConnectModalOpen, func() {
		modalBody(c, st, 420, 14, func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "快速连接服务器").FontSize(17).Bold().Grow(1)
				if ui.ButtonBase(c).Size(28, 28).Radius(6).Center().Cursor(ui.CursorPointer).
					Children(func() { ui.Icon(c, theme.IconClose).Size(15, 15).TextColor(p.TextMuted) }).Clicked() {
					st.QuickConnectModalOpen = false
				}
			})

			QuickConnectFormBody(c, st)
		})
	})
}

// QuickConnectFormBody renders the shared quick-connect form used both on Welcome page and QuickConnect modal.
func QuickConnectFormBody(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	f := &st.QuickConnect
	sess := st.Session()

	ui.Column(c).Gap(10).Children(func() {
		labeledField(c, p, "服务器地址", func() {
			in := ui.TextInput(c, &f.Address).Placeholder("例如 voice.example.com 或 地址:端口").WidthPercent(100)
			if in.Submitted() {
				st.ConnectQuick()
			}
		})
		labeledField(c, p, "显示昵称", func() {
			in := ui.TextInput(c, &f.Nickname).Placeholder("输入你在频道中的昵称").WidthPercent(100)
			if in.Submitted() {
				st.ConnectQuick()
			}
		})

		if len(st.Identities) > 0 {
			labeledField(c, p, "使用身份", func() {
				names := make([]string, 0, len(st.Identities)+1)
				names = append(names, "默认身份")
				selected := "默认身份"
				for _, id := range st.Identities {
					label := fmt.Sprintf("%s（安全等级 %d）", id.Name, id.SecurityLevel)
					names = append(names, label)
					if id.ID == f.IdentityID {
						selected = label
					}
				}
				if ui.Select(c, &selected, names).WidthPercent(100).Changed() {
					if selected == "默认身份" {
						f.IdentityID = ""
					} else {
						for _, id := range st.Identities {
							label := fmt.Sprintf("%s（安全等级 %d）", id.Name, id.SecurityLevel)
							if label == selected {
								f.IdentityID = id.ID
								break
							}
						}
					}
				}
			})
		}

		ui.Collapsible(c, "更多连接选项", &f.AdvancedOpen, func() {
			ui.Column(c).Gap(8).Padding(6, 0, 0, 0).Children(func() {
				labeledField(c, p, "服务器密码", func() {
					ui.TextInput(c, &f.ServerPassword).Password().Placeholder("无密码请留空").WidthPercent(100)
				})
				labeledField(c, p, "默认进入频道", func() {
					ui.TextInput(c, &f.DefaultChannel).Placeholder("例如 大厅 或 /1").WidthPercent(100)
				})
				labeledField(c, p, "频道密码", func() {
					ui.TextInput(c, &f.ChannelPassword).Password().Placeholder("无密码请留空").WidthPercent(100)
				})
				labeledField(c, p, "权限密钥", func() {
					ui.TextInput(c, &f.DefaultToken).Password().Placeholder("可选").WidthPercent(100)
				})
				ui.Checkbox(c, &f.AutoSubscribeAll, "连接后显示全部频道成员")
				ui.Checkbox(c, &f.AutoReconnect, "断线后自动重连")
			})
		})

		if f.Error != "" {
			ui.Row(c).Padding(8, 10).Radius(8).Background(p.DangerSoft).Children(func() {
				ui.Text(c, f.Error).FontSize(12.5).TextColor(p.Danger)
			})
		}

		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
			btnLabel := "立即连接"
			if sess.Connecting {
				btnLabel = "正在连接…"
			}
			if ui.PrimaryButton(c, btnLabel).Disabled(sess.Connecting || strings.TrimSpace(f.Address) == "").Grow(1).Height(38).Clicked() {
				st.ConnectQuick()
			}
		})
	})
}

type bookmarkLocalKey struct{}

type bookmarkModalLocal struct {
	wasOpen      bool
	editingID    string
	lastSeq      uint64
	lastResetGen uint64
	baseline     store.BookmarkFormSnapshot
}

func bookmarkModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.BookmarkModal
	wasOpen := m.Open
	local := ui.Local(c.Root(), bookmarkLocalKey{}, func() bookmarkModalLocal {
		return bookmarkModalLocal{}
	})
	ui.Modal(c, &m.Open, func() {
		seq, active, resetGen, rawSnap := st.FormSavedState(store.FormKeyBookmark)
		if !local.wasOpen || resetGen != local.lastResetGen {
			local.wasOpen = true
			local.editingID = m.EditingID
			local.lastSeq = seq
			local.lastResetGen = resetGen
			local.baseline = m.Snapshot()
		}
		if active && seq != local.lastSeq {
			local.lastSeq = seq
			local.editingID = m.EditingID
			if savedSnap, ok := rawSnap.(store.BookmarkFormSnapshot); ok {
				local.baseline = savedSnap
			} else {
				local.baseline = m.Snapshot()
			}
		} else if m.EditingID != local.editingID {
			local.editingID = m.EditingID
			local.baseline = m.Snapshot()
		}
		dirty := m.DirtyComparedTo(local.baseline)
		submitting := st.IsFormSubmitting(store.FormKeyBookmark)

		cols := 2
		if st.PhoneMode {
			cols = 1
		}
		modalBody(c, st, 450, 12, func() {
			title := "新建书签"
			if m.EditingID != "" {
				title = "编辑书签"
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(17).Bold().Grow(1).MinWidth(0).SingleLine()
				UnsavedStatusPill(c, st, store.FormKeyBookmark, dirty)
			})
			UnsavedAccentBar(c, st, store.FormKeyBookmark, dirty)

			ui.Grid(c).Columns(cols).Gap(10).Children(func() {
				labeledField(c, p, "书签名称", func() {
					ui.TextInput(c, &m.Name).Placeholder("例如 好友开黑房").WidthPercent(100)
				})
				labeledField(c, p, "服务器地址", func() {
					ui.TextInput(c, &m.Address).Placeholder("地址或 地址:端口").WidthPercent(100)
				})
				labeledField(c, p, "昵称", func() {
					ui.TextInput(c, &m.Nickname).Placeholder("留空使用默认昵称").WidthPercent(100)
				})
				labeledField(c, p, "默认进入频道", func() {
					ui.TextInput(c, &m.DefaultChannel).Placeholder("可选").WidthPercent(100)
				})
			})

			if len(st.Identities) > 0 {
				labeledField(c, p, "绑定身份", func() {
					names := make([]string, 0, len(st.Identities)+1)
					names = append(names, "使用默认身份")
					selected := "使用默认身份"
					for _, id := range st.Identities {
						names = append(names, id.Name)
						if id.ID == m.IdentityID {
							selected = id.Name
						}
					}
					if ui.Select(c, &selected, names).WidthPercent(100).Changed() {
						if selected == "使用默认身份" {
							m.IdentityID = ""
						} else {
							for _, id := range st.Identities {
								if id.Name == selected {
									m.IdentityID = id.ID
									break
								}
							}
						}
					}
				})
			}

			srvPwHint := "无密码请留空"
			if m.HasServerPassword {
				srvPwHint = "已设置密码，留空保持不变"
			}
			chPwHint := "无密码请留空"
			if m.HasChannelPassword {
				chPwHint = "已设置密码，留空保持不变"
			}
			tokHint := "可选"
			if m.HasDefaultToken {
				tokHint = "已设置密钥，留空保持不变"
			}
			ui.Grid(c).Columns(cols).Gap(10).Children(func() {
				labeledField(c, p, "服务器密码", func() {
					ui.TextInput(c, &m.ServerPassword).Password().Placeholder(srvPwHint).WidthPercent(100)
				})
				labeledField(c, p, "频道密码", func() {
					ui.TextInput(c, &m.ChannelPassword).Password().Placeholder(chPwHint).WidthPercent(100)
				})
			})
			labeledField(c, p, "权限密钥", func() {
				ui.TextInput(c, &m.DefaultToken).Password().Placeholder(tokHint).WidthPercent(100)
			})
			labeledField(c, p, "备注", func() {
				ui.TextInput(c, &m.Notes).Placeholder("可选说明").WidthPercent(100)
			})
			ui.Checkbox(c, &m.AutoSubscribeAll, "连接后显示全部频道成员")

			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(submitting).Clicked() {
					m.Open = false
					local.wasOpen = false
					st.ClearFormSaved(store.FormKeyBookmark)
				}
				saveLbl := "保存书签"
				if submitting {
					saveLbl = "正在保存…"
				}
				if ui.PrimaryButton(c, saveLbl).Disabled(submitting).Clicked() {
					st.SubmitBookmarkModal()
				}
			})
		})
	})
	if wasOpen && !m.Open {
		local.wasOpen = false
		st.ClearFormSaved(store.FormKeyBookmark)
	}
}

func channelPasswordModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ChannelPasswordModal
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 360, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconLock).Size(18, 18).TextColor(p.Away)
				ui.Text(c, "输入频道密码").FontSize(16).Bold()
			})
			ui.Text(c, "加入「"+m.ChannelName+"」需要输入频道密码").FontSize(13).TextColor(p.TextSecondary)
			in := ui.TextInput(c, &m.Password).Password().Placeholder("请输入密码").AutoFocus().WidthPercent(100)
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Clicked() {
					m.Open = false
				}
				label := "进入频道"
				if m.Submitting {
					label = "正在验证…"
				}
				if (ui.PrimaryButton(c, label).Disabled(m.Submitting).Clicked() || in.Submitted()) && !m.Submitting {
					st.JoinChannel(m.ChannelID, m.Password)
				}
			})
		})
	})
}

func privilegeKeyModal(c *ui.Context, st *store.AppStore) {
	m := &st.PrivilegeKeyModal
	if !m.Open {
		return
	}
	if m.SessionID != st.ActiveSessionID || !st.IsConnected() {
		st.ClosePrivilegeKeyModal()
		return
	}
	p := st.PaletteTokens()
	pending := st.PrivilegeKeyPending()
	panel := ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 380, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconKey).Size(18, 18).TextColor(p.Accent)
				ui.Text(c, "兑换权限密钥").FontSize(16).Bold()
			})
			hint := "请输入服务器管理员提供的权限密钥以获取对应权限"
			if m.FromServerHint {
				hint = "当前服务器提示需要输入权限密钥以完成权限授予"
			}
			ui.Text(c, hint).FontSize(13).TextColor(p.TextSecondary)
			in := ui.TextInput(c, &m.Token).Password().ReadOnly(m.Submitting).Placeholder("请输入权限密钥").AutoFocus().WidthPercent(100)
			if in.Changed() {
				m.Error = ""
			}
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				closeLabel := "取消"
				if m.Submitting {
					closeLabel = "关闭"
				}
				if ui.Button(c, closeLabel).Clicked() {
					m.Open = false
				}
				label := "兑换"
				if pending {
					label = "正在兑换…"
				}
				if (ui.PrimaryButton(c, label).Disabled(pending).Clicked() || in.Submitted()) && !pending {
					st.SubmitPrivilegeKeyModal()
				}
			})
		})
	})
	if !m.Open || (st.PhoneMode && panel.OverlayShortcut(0, ui.KeyBack)) {
		st.ClosePrivilegeKeyModal()
	}
}

func hostMessageModal(c *ui.Context, st *store.AppStore) {
	m := &st.HostMessageModal
	if !m.Open {
		return
	}
	p := st.PaletteTokens()
	title := "服务器公告"
	icon := theme.IconServer
	iconColor := p.Accent
	fallbackMsg := "服务器没有提供公告内容"
	if m.IsQuit {
		title = "服务器已断开连接"
		icon = theme.IconDisconnect
		iconColor = p.Danger
		fallbackMsg = "服务器要求断开连接"
	}
	maxImgW := float32(390)
	if st.PhoneMode {
		maxImgW = 260
	}
	panel := ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 440, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).Size(18, 18).TextColor(iconColor).Shrink(0)
				ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, title).FontSize(16).Bold().TextColor(p.Text).SingleLine()
					if m.ServerName != "" {
						ui.Text(c, m.ServerName).FontSize(12).TextColor(p.TextMuted).SingleLine()
					}
				})
			})
			ui.Box(c).Padding(10, 12).Radius(8).Background(p.Elevated).Border(1, p.BorderSubtle).FillWidth().Children(func() {
				if strings.TrimSpace(m.Message) == "" {
					ui.Text(c, fallbackMsg).FontSize(13.5).TextColor(p.TextSecondary)
				} else {
					BBCodeText(c, st, p, m.Message, BBCodeOptions{
						FontSize:                 13.5,
						TextColor:                p.Text,
						MaxImgW:                  maxImgW,
						MaxImgH:                  260,
						UseHostMessageImageCache: true,
					})
				}
			})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.PrimaryButton(c, "我知道了").AutoFocus().Clicked() {
					m.Open = false
				}
			})
		})
	})
	if !m.Open || (st.PhoneMode && panel.OverlayShortcut(0, ui.KeyBack)) {
		st.CloseHostMessageModal()
	}
}

func clientModerationModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ClientModerationModal
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 380, 12, func() {
			title := "踢出频道"
			actionLbl := "确认踢出"
			desc := "将「" + m.ClientName + "」移回默认频道"
			switch m.Mode {
			case "kick_server":
				title = "踢出服务器"
				desc = "将「" + m.ClientName + "」踢出当前服务器"
			case "ban":
				title = "封禁成员"
				actionLbl = "确认封禁"
				desc = "限制「" + m.ClientName + "」再次加入当前服务器"
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconShield).Size(18, 18).TextColor(p.Danger)
				ui.Text(c, title).FontSize(16).Bold()
			})
			ui.Text(c, desc).FontSize(13).TextColor(p.TextSecondary)
			if m.Mode == "ban" {
				labeledField(c, p, "封禁时长", func() {
					labels := []string{"10 分钟", "1 小时", "1 天", "7 天", "永久"}
					values := []int64{600, 3600, 86400, 604800, 0}
					sel := labels[1]
					for i, v := range values {
						if v == m.BanDurationSec {
							sel = labels[i]
							break
						}
					}
					if ui.Select(c, &sel, labels).WidthPercent(100).Changed() {
						for i, l := range labels {
							if l == sel {
								m.BanDurationSec = values[i]
								break
							}
						}
					}
				})
			}
			labeledField(c, p, "原因（可选）", func() {
				ui.TextInput(c, &m.Reason).Placeholder("填写说明（可留空）").AutoFocus().WidthPercent(100)
			})
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Submitting).Clicked() {
					m.Open = false
					m.Error = ""
				}
				if m.Submitting {
					actionLbl = "正在提交…"
				}
				if ui.PrimaryButton(c, actionLbl).Disabled(m.Submitting).Clicked() {
					st.SubmitModerationModal()
				}
			})
		})
	})
}

func moveClientModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.MoveClientModal
	sess := st.Session()
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 380, 12, func() {
			ui.Text(c, "移动成员 · "+m.ClientName).FontSize(16).Bold()
			channels := sess.OrderedChannels()
			opts := make([]string, 0, len(channels))
			ids := make([]uint64, 0, len(channels))
			sel := ""
			for _, ch := range channels {
				label := ch.Name
				if ch.ID == sess.OwnChannelID {
					label += "（当前频道）"
				}
				opts = append(opts, label)
				ids = append(ids, ch.ID)
				if ch.ID == m.TargetChannelID {
					sel = label
				}
			}
			if sel == "" && len(opts) > 0 {
				sel = opts[0]
				m.TargetChannelID = ids[0]
			}
			labeledField(c, p, "目标频道", func() {
				if len(opts) == 0 {
					ui.Text(c, "暂无可用频道").FontSize(12.5).TextColor(p.TextMuted)
					return
				}
				if ui.Select(c, &sel, opts).WidthPercent(100).Changed() {
					for i, label := range opts {
						if label == sel {
							m.TargetChannelID = ids[i]
							break
						}
					}
				}
			})
			labeledField(c, p, "频道密码（若目标频道加密，可选）", func() {
				ui.TextInput(c, &m.Password).Password().Placeholder("留空或填写频道密码").WidthPercent(100)
			})
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Submitting).Clicked() {
					m.Open = false
					m.Error = ""
				}
				label := "移动"
				if m.Submitting {
					label = "正在移动…"
				}
				if ui.PrimaryButton(c, label).Disabled(m.Submitting || len(opts) == 0).Clicked() {
					st.SubmitMoveClientModal()
				}
			})
		})
	})
}

func channelEditorModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ChannelEditorModal
	wasOpen := m.Open
	ui.Modal(c, &m.Open, func() {
		dirty := m.HasUnsavedChanges()
		advancedModalBody(c, 430, func() {
			title := "新建频道"
			submitLbl := "创建频道"
			if m.Editing {
				title = "编辑频道"
				submitLbl = "保存修改"
			} else if m.ParentID != 0 {
				title = "新建子频道"
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(17).Bold().Grow(1).MinWidth(0).SingleLine()
				UnsavedStatusPill(c, st, store.FormKeyChannelEditor, dirty)
			})
			UnsavedAccentBar(c, st, store.FormKeyChannelEditor, dirty)
			if !m.Editing && m.ParentName != "" {
				ui.Text(c, "所属上级频道："+m.ParentName).FontSize(12.5).TextColor(p.TextSecondary)
			}
			ui.Segmented(c, &m.Page, "常规", "语音", "高级").FillEqually()
			adminPage(c, m.Page, func() {
				switch m.Page {
				case 0:
					labeledField(c, p, "频道名称", func() {
						ui.TextInput(c, &m.Name).Placeholder("例如 开黑大厅").AutoFocus().WidthPercent(100)
					})
					labeledField(c, p, "频道话题", func() {
						ui.TextInput(c, &m.Topic).Placeholder("可选简短说明").WidthPercent(100)
					})
					labeledField(c, p, "频道说明", func() {
						bbcodeTextInput(c, "channel-desc", &m.Description, p, bbcodeInputOptions{
							label:       "频道说明输入框",
							placeholder: "可选详细说明",
							widthPct:    100,
							phoneMode:   st.PhoneMode,
						})
					})
					pwHint := "可选，留空表示不设密码"
					if m.Editing && m.HasPassword {
						pwHint = "留空保持原密码"
					}
					labeledField(c, p, "频道密码", func() {
						ui.TextInput(c, &m.Password).Password().Placeholder(pwHint).Disabled(m.ClearPassword).WidthPercent(100)
					})
					if m.Editing && m.HasPassword {
						ui.Checkbox(c, &m.ClearPassword, "清除现有频道密码")
					}
					labeledField(c, p, "频道类型", func() {
						typeIdx := 0
						switch m.ChannelType {
						case "semipermanent":
							typeIdx = 1
						case "temporary":
							typeIdx = 2
						}
						if ui.Segmented(c, &typeIdx, "永久", "半永久", "临时").FillEqually().Changed() {
							switch typeIdx {
							case 1:
								m.ChannelType = "semipermanent"
							case 2:
								m.ChannelType = "temporary"
							default:
								m.ChannelType = "permanent"
							}
						}
					})
					labeledField(c, p, "人数上限", func() {
						ui.TextInput(c, &m.MaxClientsStr).Placeholder("留空或 -1 表示不限人数").WidthPercent(100)
					})

				case 1:
					labeledField(c, p, "声音模式", func() {
						codecIdx := 0
						if m.Codec == "opus_music" {
							codecIdx = 1
						}
						if ui.Segmented(c, &codecIdx, "语音通话", "音乐播放").FillEqually().Changed() {
							if codecIdx == 1 {
								m.Codec = "opus_music"
							} else {
								m.Codec = "opus_voice"
							}
						}
					})
					ui.Column(c).Gap(4).Children(func() {
						ui.Row(c).Children(func() {
							ui.Text(c, "音质等级").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
							ui.Textf(c, "%.0f / 10", m.Quality).FontSize(12.5).Bold().FontFeatures("tnum")
						})
						ui.Slider(c, &m.Quality, 0, 10).WidthPercent(100)
					})

					channelVoiceSettings(c, st)
				case 2:
					channelAdvancedSettings(c, st)
				}
			})
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger).Wrap()
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Submitting).Clicked() {
					st.ClearFormSaved(store.FormKeyChannelEditor)
					*m = store.ChannelEditorModalState{}
				}
				if m.Submitting {
					submitLbl = "正在提交…"
				}
				if ui.PrimaryButton(c, submitLbl).Disabled(m.Submitting).Clicked() {
					st.SubmitChannelEditorModal()
				}
			})
		})
	})
	if wasOpen && !m.Open {
		st.ClearFormSaved(store.FormKeyChannelEditor)
	}
}

func channelDeleteModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ChannelDeleteModal
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 370, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconShield).Size(18, 18).TextColor(p.Danger)
				ui.Text(c, "删除频道").FontSize(16).Bold()
			})
			ui.Text(c, "确定删除频道「"+m.ChannelName+"」吗？此操作无法撤销。").FontSize(13).TextColor(p.TextSecondary)
			ui.Checkbox(c, &m.Force, "强制删除（将频道内成员移回默认频道）")
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Submitting).Clicked() {
					m.Open = false
					m.Error = ""
				}
				label := "确认删除"
				if m.Submitting {
					label = "正在删除…"
				}
				if ui.PrimaryButton(c, label).Disabled(m.Submitting).Clicked() {
					st.SubmitDeleteChannelModal()
				}
			})
		})
	})
}

func moveChannelModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.MoveChannelModal
	sess := st.Session()
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 400, 12, func() {
			ui.Text(c, "移动与排序频道 · "+m.ChannelName).FontSize(16).Bold()

			parents := sess.ChannelParentChoices(m.ChannelID)
			parentLabels := make([]string, len(parents))
			parentSel := ""
			for i, ch := range parents {
				parentLabels[i] = ch.Label
				if ch.ID == m.ParentID {
					parentSel = ch.Label
				}
			}
			if parentSel == "" && len(parents) > 0 {
				parentSel = parents[0].Label
				m.ParentID = parents[0].ID
			}
			labeledField(c, p, "目标上级频道", func() {
				if ui.Select(c, &parentSel, parentLabels).WidthPercent(100).Changed() {
					for i, label := range parentLabels {
						if label == parentSel {
							if m.ParentID != parents[i].ID {
								m.ParentID = parents[i].ID
								// Default new position to the end of the chosen parent's children.
								m.OrderID = 0
								for _, sib := range sess.ChannelSiblings(m.ParentID) {
									if sib.ID != m.ChannelID {
										m.OrderID = sib.ID
									}
								}
							}
							break
						}
					}
				}
			})

			siblings := sess.ChannelSiblings(m.ParentID)
			orderIDs := []uint64{0}
			orderLabels := []string{"排在最前"}
			for _, sib := range siblings {
				if sib.ID == m.ChannelID {
					continue
				}
				orderIDs = append(orderIDs, sib.ID)
				orderLabels = append(orderLabels, "排在「"+sib.Name+"」之后")
			}
			orderSel := orderLabels[0]
			foundOrder := false
			for i, id := range orderIDs {
				if id == m.OrderID {
					orderSel = orderLabels[i]
					foundOrder = true
					break
				}
			}
			if !foundOrder {
				m.OrderID = 0
			}
			labeledField(c, p, "同级排序位置", func() {
				if ui.Select(c, &orderSel, orderLabels).WidthPercent(100).Changed() {
					for i, label := range orderLabels {
						if label == orderSel {
							m.OrderID = orderIDs[i]
							break
						}
					}
				}
			})

			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Submitting).Clicked() {
					m.Open = false
					m.Error = ""
				}
				label := "确认移动"
				if m.Submitting {
					label = "正在移动…"
				}
				if ui.PrimaryButton(c, label).Disabled(m.Submitting).Clicked() {
					st.SubmitMoveChannelModal()
				}
			})
		})
	})
}

type profileLocalKey struct{}

type profileModalLocal struct {
	wasOpen      bool
	avatarPtr    *store.AvatarDraft
	lastSeq      uint64
	lastResetGen uint64
	baseline     store.ProfileFormSnapshot
}

func profileModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ProfileModal
	wasOpen := m.Open
	local := ui.Local(c.Root(), profileLocalKey{}, func() profileModalLocal {
		return profileModalLocal{}
	})
	ui.Modal(c, &m.Open, func() {
		seq, active, resetGen, rawSnap := st.FormSavedState(store.FormKeyProfile)
		if !local.wasOpen || local.avatarPtr != m.Avatar || resetGen != local.lastResetGen {
			reopened := local.wasOpen && local.avatarPtr != m.Avatar
			local.wasOpen = true
			local.avatarPtr = m.Avatar
			local.baseline = m.Snapshot()
			if reopened {
				st.ClearFormSaved(store.FormKeyProfile)
				seq, active, resetGen, rawSnap = st.FormSavedState(store.FormKeyProfile)
			}
			local.lastSeq = seq
			local.lastResetGen = resetGen
		}
		if active && seq != local.lastSeq {
			local.lastSeq = seq
			if savedSnap, ok := rawSnap.(store.ProfileFormSnapshot); ok {
				local.baseline = savedSnap
			} else {
				local.baseline = m.Snapshot()
			}
		}
		dirty := m.DirtyComparedTo(local.baseline)
		submitting := st.IsFormSubmitting(store.FormKeyProfile)

		modalBody(c, st, 400, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "个人资料与状态").FontSize(17).Bold().Grow(1).MinWidth(0).SingleLine()
				UnsavedStatusPill(c, st, store.FormKeyProfile, dirty)
			})
			UnsavedAccentBar(c, st, store.FormKeyProfile, dirty)
			profileAvatar(c, st, p)
			labeledField(c, p, "昵称", func() {
				ui.TextInput(c, &m.Nickname).Placeholder("输入显示昵称").WidthPercent(100)
			})
			labeledField(c, p, "个人简介", func() {
				ui.TextInput(c, &m.Description).Placeholder("向大家介绍一下自己").WidthPercent(100)
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Switch(c, &m.ChannelCommander).Label("频道指挥官")
				ui.Text(c, "频道指挥官").FontSize(13.5)
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Switch(c, &m.Away).Label("离开状态")
				ui.Text(c, "设为离开状态").FontSize(13.5)
			})
			if m.Away {
				labeledField(c, p, "离开说明", func() {
					ui.TextInput(c, &m.AwayMessage).Placeholder("例如 吃饭中、稍后回来").WidthPercent(100)
				})
			}
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(submitting).Clicked() {
					m.Open = false
					local.wasOpen = false
					st.ClearFormSaved(store.FormKeyProfile)
				}
				saveLbl := "保存"
				if submitting {
					saveLbl = "正在保存…"
				}
				if ui.PrimaryButton(c, saveLbl).Disabled(submitting || m.Avatar.Pending()).Clicked() {
					st.SubmitProfileModal()
				}
			})
		})
	})
	if wasOpen && !m.Open {
		local.wasOpen = false
		st.ClearFormSaved(store.FormKeyProfile)
	}
}

func pokeModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.PokeModal
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 360, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconPoke).Size(18, 18).TextColor(p.Whisper)
				ui.Text(c, "戳一戳 "+m.ClientName).FontSize(16).Bold()
			})
			in := bbcodeTextInput(c, "poke-message", &m.Message, p, bbcodeInputOptions{
				label:       "戳一戳内容输入框",
				placeholder: "输入提醒内容（可留空）",
				autoFocus:   true,
				widthPct:    100,
				phoneMode:   st.PhoneMode,
			})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Clicked() {
					m.Open = false
				}
				if ui.PrimaryButton(c, "发送").Clicked() || in.Submitted() {
					cid, name, msg := m.ClientID, m.ClientName, m.Message
					m.Open = false
					st.SendPoke(cid, name, msg)
				}
			})
		})
	})
}

func whisperModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.WhisperModal
	sess := st.Session()

	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 460, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconWhisper).Size(18, 18).TextColor(p.Whisper)
				ui.Text(c, "选择悄悄话对象").FontSize(17).Bold()
			})

			modeIdx := 0
			if m.GroupMode {
				modeIdx = 1
			}
			if ui.Segmented(c, &modeIdx, "指定成员与频道", "按分组发送").FillEqually().Changed() {
				m.GroupMode = modeIdx == 1
			}

			if !m.GroupMode {
				clients := sess.OrderedClients()
				channels := sess.OrderedChannels()
				ui.Scroll(c).Height(230).Padding(8).Radius(8).Background(p.Surface).Border(1, p.Border).Gap(10).Children(func() {
					ui.Text(c, "在线成员").FontSize(12).Bold().TextColor(p.TextMuted)
					if len(clients) == 0 {
						ui.Text(c, "暂无可选成员，请先连接服务器").FontSize(12.5).TextColor(p.TextMuted)
					}
					for _, cl := range clients {
						if cl.ID == sess.OwnClientID {
							continue
						}
						checked := m.SelectedClients[cl.ID]
						if ui.Checkbox(c.Key(fmt.Sprintf("wc-%d", cl.ID)), &checked, cl.Name).Changed() {
							m.SelectedClients[cl.ID] = checked
						}
					}
					ui.Divider(c)
					ui.Text(c, "频道").FontSize(12).Bold().TextColor(p.TextMuted)
					for _, ch := range channels {
						checked := m.SelectedChans[ch.ID]
						if ui.Checkbox(c.Key(fmt.Sprintf("wch-%d", ch.ID)), &checked, ch.Name).Changed() {
							m.SelectedChans[ch.ID] = checked
						}
					}
				})
			} else {
				ui.Column(c).Gap(10).Padding(10).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
					groupTypes := []struct {
						val, label string
					}{
						{service.WhisperGroupServerGroup, "服务器分组"},
						{service.WhisperGroupChannelGroup, "频道分组"},
						{service.WhisperGroupChannelCommander, "频道指挥官"},
						{service.WhisperGroupAllClients, "范围内全部成员"},
					}
					typeLabels := make([]string, len(groupTypes))
					selType := groupTypes[0].label
					for i, gt := range groupTypes {
						typeLabels[i] = gt.label
						if gt.val == m.GroupType {
							selType = gt.label
						}
					}
					labeledField(c, p, "对象类型", func() {
						if ui.Select(c, &selType, typeLabels).WidthPercent(100).Changed() {
							for _, gt := range groupTypes {
								if gt.label == selType {
									m.GroupType = gt.val
								}
							}
						}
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
					selScope := scopes[0].label
					for i, sc := range scopes {
						scopeLabels[i] = sc.label
						if sc.val == m.GroupTarget {
							selScope = sc.label
						}
					}
					labeledField(c, p, "频道范围", func() {
						if ui.Select(c, &selScope, scopeLabels).WidthPercent(100).Changed() {
							for _, sc := range scopes {
								if sc.label == selScope {
									m.GroupTarget = sc.val
								}
							}
						}
					})

					if m.GroupType == service.WhisperGroupServerGroup && len(sess.ServerGroups) > 0 {
						labeledField(c, p, "目标服务器分组", func() {
							groups := sess.OrderedServerGroups()
							opts := make([]string, 0, len(groups))
							sel := ""
							for _, g := range groups {
								opts = append(opts, g.Name)
								if g.ID == m.TargetGroupID {
									sel = g.Name
								}
							}
							if sel == "" && len(groups) > 0 {
								sel = groups[0].Name
								m.TargetGroupID = groups[0].ID
							}
							if ui.Select(c, &sel, opts).WidthPercent(100).Changed() {
								for _, g := range groups {
									if g.Name == sel {
										m.TargetGroupID = g.ID
										break
									}
								}
							}
						})
					}
					if m.GroupType == service.WhisperGroupChannelGroup && len(sess.ChannelGroups) > 0 {
						labeledField(c, p, "目标频道分组", func() {
							groups := sess.OrderedChannelGroups()
							opts := make([]string, 0, len(groups))
							sel := ""
							for _, g := range groups {
								opts = append(opts, g.Name)
								if g.ID == m.TargetGroupID {
									sel = g.Name
								}
							}
							if sel == "" && len(groups) > 0 {
								sel = groups[0].Name
								m.TargetGroupID = groups[0].ID
							}
							if ui.Select(c, &sel, opts).WidthPercent(100).Changed() {
								for _, g := range groups {
									if g.Name == sel {
										m.TargetGroupID = g.ID
										break
									}
								}
							}
						})
					}
				})
			}

			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Wrap().Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "清除设置").Clicked() {
					st.ClearWhisper()
					m.Open = false
				}
				if !st.PhoneMode {
					ui.Spacer(c)
				}
				if ui.Button(c, "取消").Clicked() {
					m.Open = false
				}
				if ui.PrimaryButton(c, "确认设置").Clicked() {
					st.SubmitWhisperModal()
				}
			})
		})
	})
}

func identityCreateModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.IdentityCreateModal
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 390, 12, func() {
			ui.Text(c, "新建身份").FontSize(17).Bold()
			labeledField(c, p, "身份名称", func() {
				ui.TextInput(c, &m.Name).Placeholder("例如 常用账号").WidthPercent(100)
			})
			labeledField(c, p, "默认昵称", func() {
				ui.TextInput(c, &m.DefaultNickname).Placeholder("连接时默认使用的昵称").WidthPercent(100)
			})
			ui.Column(c).Gap(4).Children(func() {
				ui.Row(c).Children(func() {
					ui.Text(c, "初始安全等级").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
					ui.Textf(c, "%.0f", m.MinLevel).FontSize(12.5).Bold().FontFeatures("tnum")
				})
				ui.Slider(c, &m.MinLevel, 8, 22).WidthPercent(100)
			})
			ui.Checkbox(c, &m.SetDefault, "设为默认身份")
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Creating).Clicked() {
					m.Open = false
				}
				label := "创建身份"
				if m.Creating {
					label = "正在生成…"
				}
				if ui.PrimaryButton(c, label).Disabled(m.Creating).Clicked() {
					st.SubmitCreateIdentity()
				}
			})
		})
	})
}

func deleteConfirmAlert(c *ui.Context, st *store.AppStore) {
	d := &st.DeleteConfirm
	if !d.Open {
		return
	}
	confirmLabel := d.Confirm
	if confirmLabel == "" {
		confirmLabel = "删除"
	}
	choice := ui.AlertDialogWith(c, &d.Open, d.Title, d.Message,
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: confirmLabel, Destructive: true},
	)
	if choice == 1 && d.OnOK != nil {
		fn := d.OnOK
		d.OnOK = nil
		fn()
	}
}

func modalBody(c *ui.Context, st *store.AppStore, desktopWidth, gap float32, body func()) {
	if !st.PhoneMode {
		ui.Column(c).Width(desktopWidth).Gap(gap).Children(body)
		return
	}
	winW, winH := c.Size()
	w := desktopWidth
	if winW > 0 {
		w = min(desktopWidth, max(float32(240), winW-64))
	}
	maxH := float32(520)
	if winH > 0 {
		maxH = max(float32(220), winH-96)
	}
	ui.Scroll(c).Width(w).MaxHeight(maxH).MinHeight(0).Gap(gap).Children(body)
}

func labeledField(c *ui.Context, p *theme.Palette, label string, field func()) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(12.5).TextColor(p.TextSecondary)
		field()
	})
}
