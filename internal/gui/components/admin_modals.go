package components

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

func clientGroupsModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ClientGroupsModal
	sess := st.Session()

	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 420, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconUsers).Size(18, 18).TextColor(p.Accent)
				ui.Text(c, "管理分组 · "+m.ClientName).FontSize(16).Bold().Grow(1).SingleLine()
			})

			cl, hasClient := sess.ClientsByID[m.ClientID]
			chName := m.ChannelName
			if hasClient && cl.ChannelID != 0 {
				if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
					chName = ch.Name
				}
			}

			// Server groups section
			sgs := sess.OrderedAssignableServerGroups()
			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "服务器组").FontSize(12.5).Bold().TextColor(p.TextSecondary)
				if len(sgs) == 0 {
					ui.Text(c, "暂无可分配的服务器组").FontSize(12.5).TextColor(p.TextMuted)
				} else {
					ui.Scroll(c).MaxHeight(190).Padding(8).Gap(6).Radius(8).
						Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
						for _, g := range sgs {
							has := hasClient && slices.Contains(cl.ServerGroups, g.ID)
							label := g.Name
							if !g.IsPermanent {
								label += "（临时）"
							}
							row := ui.Row(c.Key(fmt.Sprintf("sg-%d", g.ID))).AlignItems(ui.Center).Gap(8)
							row.Children(func() {
								if bmp := st.IconBitmap(g.IconID); bmp != nil {
									ui.Image(c, bmp).Size(14, 14).Radius(2).Shrink(0).Label(g.Name + "图标")
								} else if svg, col, ok := builtinGroupIcon(g.IconID, p); ok {
									ui.Icon(c, svg).Size(12, 12).TextColor(col).Shrink(0).Label(g.Name + "图标")
								}
								cb := ui.Checkbox(c, &has, label).Disabled(m.Busy || !hasClient)
								if cb.Changed() {
									st.SetClientServerGroup(g.ID, has)
								}
							})
						}
					})
				}
			})

			// Channel group section (for member's current channel)
			cgs := sess.OrderedAssignableChannelGroups()
			ui.Column(c).Gap(6).Children(func() {
				title := "频道组"
				if chName != "" {
					title = "频道组（" + chName + "）"
				}
				ui.Text(c, title).FontSize(12.5).Bold().TextColor(p.TextSecondary)
				if len(cgs) == 0 {
					ui.Text(c, "暂无可分配的频道组").FontSize(12.5).TextColor(p.TextMuted)
					return
				}
				opts, ids := uniqueChannelGroupOptions(cgs)
				selIdx := 0
				targetCGID := m.SelectedCGID
				if targetCGID == 0 && hasClient {
					targetCGID = cl.ChannelGroupID
				}
				for i, id := range ids {
					if id == targetCGID {
						selIdx = i
						break
					}
				}
				sel := opts[selIdx]
				m.SelectedCGID = ids[selIdx]
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if ui.Select(c, &sel, opts).Disabled(m.Busy).MinWidth(0).Grow(1).Height(34).Changed() {
						for i, label := range opts {
							if label == sel {
								m.SelectedCGID = ids[i]
								break
							}
						}
					}
					if ui.PrimaryButton(c, "设置").Disabled(m.Busy || m.SelectedCGID == 0).Height(34).Clicked() {
						st.SetClientChannelGroup(m.SelectedCGID)
					}
				})
			})

			if m.Busy {
				ui.Text(c, "正在同步分组变更…").FontSize(12).TextColor(p.TextMuted)
			}
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "完成").Clicked() {
					m.Open = false
					m.Error = ""
				}
			})
		})
	})
}

func privilegeKeysModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.PrivilegeKeysModal
	sess := st.Session()

	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 520, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconKey).Size(18, 18).TextColor(p.Accent)
				ui.Text(c, "权限密钥管理").FontSize(17).Bold().Grow(1)
				refreshBtn := ui.ButtonBase(c.Key("pk-refresh")).Size(28, 28).Radius(6).Center().
					Cursor(ui.CursorPointer).Tooltip("刷新密钥列表").Label("刷新").Disabled(m.Loading)
				if refreshBtn.Hovered() {
					refreshBtn.Background(p.Hover)
				}
				refreshBtn.Children(func() {
					ui.Icon(c, theme.IconRefresh).Size(14, 14).TextColor(p.TextMuted)
				})
				if refreshBtn.Clicked() {
					st.RefreshPrivilegeKeys()
				}
			})

			// Create new key panel
			ui.Column(c).Padding(12).Gap(10).Radius(10).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
				ui.Text(c, "生成新密钥").FontSize(12.5).Bold().TextColor(p.TextSecondary)

				typeIdx := 0
				if m.TokenType == "channel_group" {
					typeIdx = 1
				}
				if ui.Segmented(c, &typeIdx, "服务器组密钥", "频道组密钥").FillEqually().Changed() {
					if typeIdx == 1 {
						m.TokenType = "channel_group"
						cgs := sess.OrderedAssignableChannelGroups()
						if len(cgs) > 0 {
							m.GroupID = cgs[0].ID
						} else {
							m.GroupID = 0
						}
						if m.ChannelID == 0 {
							if chs := sess.OrderedChannels(); len(chs) > 0 {
								m.ChannelID = chs[0].ID
							}
						}
					} else {
						m.TokenType = "server_group"
						sgs := sess.OrderedAssignableServerGroups()
						if len(sgs) > 0 {
							m.GroupID = sgs[0].ID
							for _, g := range sgs {
								if g.IsPermanent {
									m.GroupID = g.ID
									break
								}
							}
						} else {
							m.GroupID = 0
						}
					}
				}

				if m.TokenType == "channel_group" {
					cgs := sess.OrderedAssignableChannelGroups()
					chs := sess.OrderedChannels()
					cols := 2
					if st.PhoneMode {
						cols = 1
					}
					ui.Grid(c).Columns(cols).Gap(8).Children(func() {
						labeledField(c, p, "目标频道组", func() {
							if len(cgs) == 0 {
								ui.Text(c, "暂无频道组").FontSize(12.5).TextColor(p.TextMuted)
								return
							}
							opts, ids := uniqueChannelGroupOptions(cgs)
							selIdx := 0
							for i, id := range ids {
								if id == m.GroupID {
									selIdx = i
									break
								}
							}
							sel := opts[selIdx]
							m.GroupID = ids[selIdx]
							if ui.Select(c, &sel, opts).MinWidth(0).WidthPercent(100).Height(34).Changed() {
								for i, l := range opts {
									if l == sel {
										m.GroupID = ids[i]
										break
									}
								}
							}
						})
						labeledField(c, p, "目标频道", func() {
							if len(chs) == 0 {
								ui.Text(c, "暂无频道").FontSize(12.5).TextColor(p.TextMuted)
								return
							}
							opts, ids := uniqueChannelOptions(chs)
							selIdx := 0
							for i, id := range ids {
								if id == m.ChannelID {
									selIdx = i
									break
								}
							}
							sel := opts[selIdx]
							m.ChannelID = ids[selIdx]
							if ui.Select(c, &sel, opts).MinWidth(0).WidthPercent(100).Height(34).Changed() {
								for i, l := range opts {
									if l == sel {
										m.ChannelID = ids[i]
										break
									}
								}
							}
						})
					})
				} else {
					sgs := sess.OrderedAssignableServerGroups()
					labeledField(c, p, "目标服务器组", func() {
						if len(sgs) == 0 {
							ui.Text(c, "暂无服务器组").FontSize(12.5).TextColor(p.TextMuted)
							return
						}
						opts, ids := uniqueServerGroupOptions(sgs)
						selIdx := 0
						for i, id := range ids {
							if id == m.GroupID {
								selIdx = i
								break
							}
						}
						sel := opts[selIdx]
						m.GroupID = ids[selIdx]
						if ui.Select(c, &sel, opts).MinWidth(0).WidthPercent(100).Height(34).Changed() {
							for i, l := range opts {
								if l == sel {
									m.GroupID = ids[i]
									break
								}
							}
						}
					})
				}

				ui.Row(c).Gap(8).AlignItems(ui.End).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						labeledField(c, p, "备注说明（可选）", func() {
							ui.TextInput(c, &m.Description).Placeholder("例如 新成员邀请").WidthPercent(100).Height(34)
						})
					})
					genLbl := "生成密钥"
					if m.Submitting {
						genLbl = "生成中…"
					}
					if ui.PrimaryButton(c, genLbl).Disabled(m.Submitting || m.GroupID == 0).Height(34).Shrink(0).Clicked() {
						st.CreatePrivilegeKey()
					}
				})
			})

			// Newly generated token banner with one-click copy
			if m.LastGeneratedToken != "" {
				ui.Row(c).Padding(10, 12).Gap(8).Radius(8).AlignItems(ui.Center).
					Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.4)).Children(func() {
					ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, "已生成密钥（点击复制发送给成员）").FontSize(11.5).FontWeight(600).TextColor(p.Accent)
						ui.Text(c, m.LastGeneratedToken).FontSize(12.5).TextColor(p.Text).Selectable().SingleLine()
					})
					if ui.PrimaryButton(c, "复制").Height(30).Clicked() {
						c.WriteClipboard(m.LastGeneratedToken)
						st.PushToast(store.ToastNotice{Title: "已复制权限密钥", Type: "success"})
					}
				})
			}

			// Unused keys list
			ui.Column(c).Gap(6).Children(func() {
				header := fmt.Sprintf("未使用密钥（%d）", len(m.Keys))
				if m.Loading {
					header = "未使用密钥（加载中…）"
				}
				ui.Text(c, header).FontSize(12.5).Bold().TextColor(p.TextSecondary)

				if len(m.Keys) == 0 && !m.Loading {
					ui.Row(c).Padding(16).Center().Radius(8).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
						ui.Text(c, "暂无未使用的权限密钥").FontSize(12.5).TextColor(p.TextMuted)
					})
				} else if len(m.Keys) > 0 {
					ui.Scroll(c).MaxHeight(200).Padding(8).Gap(6).Radius(8).
						Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
						for _, k := range m.Keys {
							keyItem := k
							ui.Row(c.Key("pk-"+keyItem.Token)).Padding(8, 10).Gap(8).Radius(8).
								AlignItems(ui.Center).Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
								ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										typeLbl := "服务器组"
										if keyItem.Type == "channel_group" {
											typeLbl = "频道组"
										}
										ui.Text(c, typeLbl).FontSize(10.5).Bold().TextColor(p.Accent).
											Padding(1, 6).Radius(4).Background(p.AccentSoft).Shrink(0)
										target := keyItem.GroupName
										if target == "" {
											target = fmt.Sprintf("分组 #%d", keyItem.GroupID)
										}
										if keyItem.Type == "channel_group" {
											chLbl := keyItem.ChannelName
											if chLbl == "" {
												chLbl = fmt.Sprintf("频道 #%d", keyItem.ChannelID)
											}
											target += " · " + chLbl
										}
										ui.Text(c, target).FontSize(12.5).FontWeight(600).TextColor(p.Text).SingleLine()
									})
									ui.Text(c, keyItem.Token).FontSize(11.5).TextColor(p.TextSecondary).Selectable().SingleLine()
									metaParts := make([]string, 0, 2)
									if keyItem.Description != "" {
										metaParts = append(metaParts, keyItem.Description)
									}
									if keyItem.CreatedUnix > 0 {
										metaParts = append(metaParts, time.Unix(keyItem.CreatedUnix, 0).Local().Format("2006-01-02 15:04"))
									}
									if len(metaParts) > 0 {
										ui.Text(c, strings.Join(metaParts, " · ")).FontSize(11).TextColor(p.TextMuted).SingleLine()
									}
								})
								copyBtn := ui.ButtonBase(c.Key("pk-cp-"+keyItem.Token)).Size(28, 28).Radius(6).Center().
									Cursor(ui.CursorPointer).Tooltip("复制密钥").Label("复制")
								if copyBtn.Hovered() {
									copyBtn.Background(p.Hover)
								}
								copyBtn.Children(func() {
									ui.Icon(c, theme.IconCopy).Size(13, 13).TextColor(p.TextSecondary)
								})
								if copyBtn.Clicked() {
									c.WriteClipboard(keyItem.Token)
									st.PushToast(store.ToastNotice{Title: "已复制权限密钥", Type: "info"})
								}

								delBtn := ui.ButtonBase(c.Key("pk-del-"+keyItem.Token)).Size(28, 28).Radius(6).Center().
									Cursor(ui.CursorPointer).Tooltip("删除密钥").Label("删除").Disabled(m.DeletingToken != "")
								if delBtn.Hovered() {
									delBtn.Background(p.DangerSoft)
								}
								delBtn.Children(func() {
									ui.Icon(c, theme.IconTrash).Size(13, 13).TextColor(p.Danger)
								})
								if delBtn.Clicked() {
									st.DeletePrivilegeKey(keyItem.Token)
								}
							})
						}
					})
				}
			})

			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "关闭").Clicked() {
					m.Open = false
					m.Error = ""
				}
			})
		})
	})
}

func serverEditModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ServerEditModal
	wasOpen := m.Open

	ui.Modal(c, &m.Open, func() {
		dirty := m.SyncDirty()
		advancedModalBody(c, 450, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconServer).Size(18, 18).TextColor(p.Accent)
				ui.Text(c, "编辑服务器设置").FontSize(17).Bold().Grow(1).MinWidth(0).SingleLine()
				UnsavedStatusPill(c, st, store.FormKeyServerEdit, dirty)
				if m.Loading {
					ui.Text(c, "同步中…").FontSize(12).TextColor(p.TextMuted).Shrink(0)
				}
			})
			UnsavedAccentBar(c, st, store.FormKeyServerEdit, dirty)

			ui.Segmented(c, &m.Page, "常规", "外观", "分组", "版本", "防刷屏").FillEqually()
			adminPage(c, m.Page, func() {
				if m.Page != 0 {
					serverAdvancedSettings(c, st)
					return
				}
				labeledField(c, p, "服务器名称", func() {
					if ui.TextInput(c, &m.Name).Placeholder("输入服务器显示名称").WidthPercent(100).Changed() {
						m.Dirty = true
					}
				})
				labeledField(c, p, "欢迎消息", func() {
					if bbcodeTextInput(c, "server-welcome", &m.WelcomeMessage, p, bbcodeInputOptions{
						label:       "欢迎消息输入框",
						placeholder: "成员连接时显示的欢迎语",
						widthPct:    100,
						phoneMode:   st.PhoneMode,
					}).Changed() {
						m.Dirty = true
					}
				})
				labeledField(c, p, "服务器公告", func() {
					if bbcodeTextInput(c, "server-hostmsg", &m.HostMessage, p, bbcodeInputOptions{
						label:       "服务器公告输入框",
						placeholder: "可选公告内容",
						widthPct:    100,
						phoneMode:   st.PhoneMode,
					}).Changed() {
						m.Dirty = true
					}
				})
				labeledField(c, p, "公告显示方式", func() {
					modes := []struct {
						val, label string
					}{
						{"none", "不显示"},
						{"log", "仅在日志显示"},
						{"modal", "弹窗提示"},
						{"modalquit", "弹窗提示并断开"},
					}
					labels := make([]string, len(modes))
					sel := modes[0].label
					for i, item := range modes {
						labels[i] = item.label
						if item.val == m.HostMessageMode {
							sel = item.label
						}
					}
					if ui.Select(c, &sel, labels).WidthPercent(100).Changed() {
						m.Dirty = true
						for _, item := range modes {
							if item.label == sel {
								m.HostMessageMode = item.val
								break
							}
						}
					}
				})

				pwHint := "可选，留空表示不修改或无密码"
				if m.HasPassword {
					pwHint = "留空保持原密码"
				}
				labeledField(c, p, "服务器密码", func() {
					if ui.TextInput(c, &m.Password).Password().Placeholder(pwHint).Disabled(m.ClearPassword).WidthPercent(100).Changed() {
						m.Dirty = true
					}
				})
				if m.HasPassword {
					if ui.Checkbox(c, &m.ClearPassword, "清除现有服务器密码").Changed() {
						m.Dirty = true
					}
				}

				cols := 2
				if st.PhoneMode {
					cols = 1
				}
				ui.Grid(c).Columns(cols).Gap(10).Children(func() {
					labeledField(c, p, "最大人数", func() {
						if ui.TextInput(c, &m.MaxClientsStr).Placeholder("例如 32").WidthPercent(100).Changed() {
							m.Dirty = true
						}
					})
					labeledField(c, p, "最低安全等级", func() {
						if ui.TextInput(c, &m.SecurityLevelStr).Placeholder("0 到 64，例如 8").WidthPercent(100).Changed() {
							m.Dirty = true
						}
					})
				})

			})
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger).Wrap()
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Disabled(m.Submitting).Clicked() {
					st.ClearFormSaved(store.FormKeyServerEdit)
					*m = store.ServerEditModalState{}
				}
				submitLbl := "保存设置"
				if m.Submitting {
					submitLbl = "正在保存…"
				}
				if ui.PrimaryButton(c, submitLbl).Disabled(m.Submitting).Clicked() {
					st.SubmitServerEditModal()
				}
			})
		})
	})
	if wasOpen && !m.Open {
		st.ClearFormSaved(store.FormKeyServerEdit)
	}
}

func bansModal(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.BansModal

	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 540, 12, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconShield).Size(18, 18).TextColor(p.Danger)
				ui.Text(c, "封禁记录管理").FontSize(17).Bold().Grow(1)
				refreshBtn := ui.ButtonBase(c.Key("ban-refresh")).Size(28, 28).Radius(6).Center().
					Cursor(ui.CursorPointer).Tooltip("刷新封禁列表").Label("刷新").Disabled(m.Loading)
				if refreshBtn.Hovered() {
					refreshBtn.Background(p.Hover)
				}
				refreshBtn.Children(func() {
					ui.Icon(c, theme.IconRefresh).Size(14, 14).TextColor(p.TextMuted)
				})
				if refreshBtn.Clicked() {
					st.RefreshBans()
				}
			})

			// Add ban form
			ui.Column(c).Padding(12).Gap(8).Radius(10).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
				ui.Text(c, "添加封禁规则（至少填写 IP、昵称或身份标识中的一项）").FontSize(12).Bold().TextColor(p.TextSecondary)
				cols := 3
				if st.PhoneMode {
					cols = 1
				}
				ui.Grid(c).Columns(cols).Gap(8).Children(func() {
					labeledField(c, p, "IP 地址", func() {
						ui.TextInput(c, &m.IP).Placeholder("可选").WidthPercent(100)
					})
					labeledField(c, p, "昵称匹配", func() {
						ui.TextInput(c, &m.Name).Placeholder("可选").WidthPercent(100)
					})
					labeledField(c, p, "身份标识", func() {
						ui.TextInput(c, &m.UID).Placeholder("可选").WidthPercent(100)
					})
				})

				renderDurationField := func() {
					labeledField(c, p, "封禁时长", func() {
						labels := []string{"10 分钟", "1 小时", "1 天", "7 天", "永久"}
						values := []int64{600, 3600, 86400, 604800, 0}
						sel := labels[1]
						for i, v := range values {
							if v == m.DurationSec {
								sel = labels[i]
								break
							}
						}
						if ui.Select(c, &sel, labels).MinWidth(0).WidthPercent(100).Height(34).Changed() {
							for i, l := range labels {
								if l == sel {
									m.DurationSec = values[i]
									break
								}
							}
						}
					})
				}
				renderReasonField := func() {
					labeledField(c, p, "原因（可选）", func() {
						ui.TextInput(c, &m.Reason).Placeholder("填写封禁原因").WidthPercent(100).Height(34)
					})
				}
				addLbl := "添加封禁"
				if m.Submitting {
					addLbl = "提交中…"
				}
				if st.PhoneMode {
					ui.Column(c).Gap(8).Children(func() {
						renderDurationField()
						renderReasonField()
						if ui.PrimaryButton(c, addLbl).Disabled(m.Submitting).WidthPercent(100).Height(34).Clicked() {
							st.AddBanFromModal()
						}
					})
				} else {
					ui.Row(c).Gap(8).AlignItems(ui.End).Children(func() {
						ui.Column(c).Width(128).Shrink(0).Children(renderDurationField)
						ui.Column(c).Grow(1).MinWidth(0).Children(renderReasonField)
						if ui.PrimaryButton(c, addLbl).Disabled(m.Submitting).Height(34).Shrink(0).Clicked() {
							st.AddBanFromModal()
						}
					})
				}
			})

			// Active ban list
			ui.Column(c).Gap(6).Children(func() {
				header := fmt.Sprintf("当前封禁记录（%d）", len(m.Bans))
				if m.Loading {
					header = "当前封禁记录（加载中…）"
				}
				ui.Text(c, header).FontSize(12.5).Bold().TextColor(p.TextSecondary)

				if len(m.Bans) == 0 && !m.Loading {
					ui.Row(c).Padding(16).Center().Radius(8).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
						ui.Text(c, "暂无封禁记录").FontSize(12.5).TextColor(p.TextMuted)
					})
				} else if len(m.Bans) > 0 {
					ui.Scroll(c).MaxHeight(220).Padding(8).Gap(6).Radius(8).
						Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
						for _, b := range m.Bans {
							entry := b
							ui.Row(c.Key(fmt.Sprintf("ban-%d", entry.BanID))).Padding(8, 10).Gap(8).Radius(8).
								AlignItems(ui.Center).Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
								ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
									target := formatBanTarget(entry)
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, target).FontSize(12.5).FontWeight(600).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
										durLbl := "永久"
										if entry.DurationSec > 0 {
											durLbl = theme.FormatDurationShort(entry.DurationSec * 1000)
										}
										ui.Text(c, durLbl).FontSize(10.5).Bold().TextColor(p.Danger).
											Padding(1, 6).Radius(4).Background(p.DangerSoft).Shrink(0)
									})
									if entry.Reason != "" {
										ui.Text(c, "原因："+entry.Reason).FontSize(11.5).TextColor(p.TextSecondary).SingleLine()
									}
									meta := make([]string, 0, 3)
									if entry.InvokerName != "" {
										meta = append(meta, "操作人 "+entry.InvokerName)
									}
									if entry.CreatedUnix > 0 {
										meta = append(meta, time.Unix(entry.CreatedUnix, 0).Local().Format("2006-01-02 15:04"))
									}
									if entry.Enforcements > 0 {
										meta = append(meta, fmt.Sprintf("拦截 %d 次", entry.Enforcements))
									}
									if len(meta) > 0 {
										ui.Text(c, strings.Join(meta, " · ")).FontSize(11).TextColor(p.TextMuted).SingleLine()
									}
								})
								if ui.Button(c.Key(fmt.Sprintf("ban-del-%d", entry.BanID)), "解除").
									Disabled(m.DeletingBanID != 0).Height(28).Clicked() {
									st.DeleteBan(entry.BanID)
								}
							})
						}
					})
				}
			})

			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "关闭").Clicked() {
					m.Open = false
					m.Error = ""
				}
			})
		})
	})
}

func formatBanTarget(b service.BanEntryDTO) string {
	parts := make([]string, 0, 3)
	if b.UID != "" {
		parts = append(parts, "标识 "+theme.ShortUID(b.UID))
	}
	if b.IP != "" {
		parts = append(parts, "IP "+b.IP)
	}
	if b.Name != "" {
		parts = append(parts, "昵称 "+b.Name)
	} else if b.LastNickname != "" && len(parts) == 0 {
		parts = append(parts, b.LastNickname)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("封禁 #%d", b.BanID)
	}
	return strings.Join(parts, " · ")
}

func uniqueServerGroupOptions(groups []service.ServerGroupDTO) ([]string, []uint64) {
	counts := make(map[string]int, len(groups))
	for _, g := range groups {
		counts[g.Name]++
	}
	opts := make([]string, len(groups))
	ids := make([]uint64, len(groups))
	for i, g := range groups {
		label := g.Name
		if counts[g.Name] > 1 {
			label = fmt.Sprintf("%s（#%d）", g.Name, g.ID)
		}
		opts[i] = label
		ids[i] = g.ID
	}
	return opts, ids
}

func uniqueChannelGroupOptions(groups []service.ChannelGroupDTO) ([]string, []uint64) {
	counts := make(map[string]int, len(groups))
	for _, g := range groups {
		counts[g.Name]++
	}
	opts := make([]string, len(groups))
	ids := make([]uint64, len(groups))
	for i, g := range groups {
		label := g.Name
		if counts[g.Name] > 1 {
			label = fmt.Sprintf("%s（#%d）", g.Name, g.ID)
		}
		opts[i] = label
		ids[i] = g.ID
	}
	return opts, ids
}

func uniqueChannelOptions(channels []service.ChannelDTO) ([]string, []uint64) {
	counts := make(map[string]int, len(channels))
	for _, ch := range channels {
		counts[ch.Name]++
	}
	opts := make([]string, len(channels))
	ids := make([]uint64, len(channels))
	for i, ch := range channels {
		label := ch.Name
		if counts[ch.Name] > 1 {
			label = fmt.Sprintf("%s（#%d）", ch.Name, ch.ID)
		}
		opts[i] = label
		ids[i] = ch.ID
	}
	return opts, ids
}
