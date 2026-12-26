package components

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"ts3client/internal/gui/store"
	"ts3client/service"
)

func clientDBModal(c *ui.Context, st *store.AppStore) {
	m := st.ClientDBModal
	if m == nil {
		return
	}
	if !st.IsConnected() || m.SessionID != st.ActiveSessionID || !m.Open {
		st.CloseClientDBModal()
		return
	}
	p := st.PaletteTokens()
	winW, _ := c.Size()
	width := min(float32(510), max(float32(240), winW-80))
	ui.Modal(c.Key("client-db"), &m.Open, func() {
		modalBody(c, st, width, 10, func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				title := "成员数据库与检索"
				if m.Selected != nil {
					title = "成员详情"
				}
				ui.Text(c, title).FontSize(17).Bold().Grow(1).MinWidth(0)
				if m.Busy {
					ui.Spinner(c)
				}
				if m.Selected != nil && !m.Busy && ui.Button(c, "返回").Clicked() {
					st.BackClientDBModal()
				}
				if ui.Button(c, "关闭").Clicked() {
					st.CloseClientDBModal()
				}
			})
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			if m.Notice != "" {
				ui.Text(c, m.Notice).FontSize(12.5).TextColor(p.TextSecondary)
			}
			if m.Selected == nil {
				clientDBSearch(c, st, m)
			} else {
				clientDBDetail(c, st, m, *m.Selected)
			}
		})
	})
	if !m.Open && st.ClientDBModal == m {
		st.CloseClientDBModal()
	}
}

func clientDBSearch(c *ui.Context, st *store.AppStore, m *store.ClientDBModalState) {
	p := st.PaletteTokens()
	modes := []string{"nickname", "uid", "online", "online_uid", "channel"}
	labels := []string{"数据库 · 昵称", "数据库 · UID", "在线成员 · 昵称", "在线成员 · UID", "频道名称"}
	hints := []string{"输入昵称，留空可浏览数据库", "输入完整 UID", "输入在线昵称", "输入完整 UID", "输入频道名称"}
	idx := 0
	for i, v := range modes {
		if m.Mode == v {
			idx = i
		}
	}
	label := labels[idx]
	if ui.Select(c, &label, labels).MinWidth(0).WidthPercent(100).Height(34).Disabled(m.Busy).Changed() {
		for i, v := range labels {
			if label == v {
				idx = i
				m.Mode = modes[i]
			}
		}
		m.Searched, m.Error, m.Notice = false, "", ""
	}
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		input := ui.TextInput(c.Key("client-db-pattern"), &m.Pattern).Placeholder(hints[idx]).MinWidth(0).Grow(1).Disabled(m.Busy)
		if ui.PrimaryButton(c, "查询").Disabled(m.Busy).Clicked() || input.Submitted() {
			st.SearchClientDB(0)
		}
	})
	if !m.Searched || m.Query.Pattern != strings.TrimSpace(m.Pattern) || m.Query.Mode != m.Mode {
		if !m.Busy {
			ui.Text(c, "数据库包含离线成员。可用的查询和操作由服务器权限决定。").FontSize(12).TextColor(p.TextMuted)
		}
		return
	}
	if m.VisibleOnly {
		ui.Text(c, "服务器不支持该命令，仅显示当前可见的匹配项。").FontSize(12).TextColor(p.TextMuted)
	}
	if len(m.Members) == 0 && len(m.Channels) == 0 && m.Query.Offset == 0 {
		ui.Text(c, "未找到匹配项").FontSize(13).TextColor(p.TextSecondary)
		return
	}
	_, height := c.Size()
	ui.Scroll(c).MaxHeight(min(float32(315), max(float32(120), height-305))).Padding(7).Gap(5).Radius(8).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
		for i, row := range m.Members {
			ui.Row(c.Key(fmt.Sprintf("db-member-%d-%d-%d", row.DatabaseID, row.ClientID, i))).Padding(6, 8).Gap(6).AlignItems(ui.Center).Radius(7).Background(p.Elevated).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					name := row.Name
					if name == "" {
						name = "未提供昵称"
					}
					ui.Text(c, name).Bold().FontSize(13).SingleLine()
					meta := fmt.Sprintf("在线 ID %d", row.ClientID)
					if row.DatabaseID != 0 {
						meta = fmt.Sprintf("数据库 ID %d", row.DatabaseID)
					}
					if row.UID != "" {
						meta += " · " + row.UID
					}
					ui.Text(c, meta).TextColor(p.TextMuted).FontSize(11.5).SingleLine()
				})
				if ui.Button(c, "查看").Height(30).Disabled(m.Busy).Clicked() {
					st.SelectClientDBMember(row)
				}
			})
		}
		for _, ch := range m.Channels {
			ui.Row(c.Key(fmt.Sprintf("db-channel-%d", ch.ID))).Padding(6).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("%s · #%d", ch.Name, ch.ID)).Grow(1).MinWidth(0).SingleLine()
				_, visible := st.Session().ChannelsByID[ch.ID]
				if ui.Button(c, "查看").Disabled(!visible).Clicked() {
					st.CloseClientDBModal()
					st.InspectChannel(ch.ID)
				}
			})
		}
	})
	offset := m.Query.Offset
	if offset > 0 || m.HasMore {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "上一页").Disabled(offset < store.ClientDBPageSize || m.Busy).Clicked() {
				st.SearchClientDB(offset - store.ClientDBPageSize)
			}
			ui.Text(c, fmt.Sprintf("第 %d 页", offset/store.ClientDBPageSize+1)).Grow(1).TextColor(p.TextSecondary).FontSize(12)
			if ui.Button(c, "下一页").Disabled(!m.HasMore || m.Busy).Clicked() {
				st.SearchClientDB(offset + store.ClientDBPageSize)
			}
		})
	}
}

func clientDBDetail(c *ui.Context, st *store.AppStore, m *store.ClientDBModalState, row service.ClientRecordDTO) {
	p := st.PaletteTokens()
	sess := st.Session()
	visible, self := sess.ClientDBPresence(row)
	id := strconv.FormatUint(row.DatabaseID, 10)
	ui.Column(c).Gap(5).Padding(10).Radius(8).Background(p.Surface).Children(func() {
		label := row.Name
		if row.DatabaseID != 0 {
			label += " · #" + id
		}
		if visible {
			label += " · 在线"
		}
		ui.Text(c, label).Bold().FontSize(14).SingleLine()
		if row.UID != "" {
			ui.Text(c, row.UID).Selectable().FontSize(12.5).TextColor(p.TextSecondary)
		}
		if row.LastConnected > 0 {
			ui.Text(c, "上次连接  "+time.Unix(row.LastConnected, 0).Local().Format("2006-01-02 15:04")).TextColor(p.TextMuted).FontSize(12)
		}
		if row.Created > 0 {
			ui.Text(c, fmt.Sprintf("首次连接  %s · 共 %d 次", time.Unix(row.Created, 0).Local().Format("2006-01-02"), row.Connections)).TextColor(p.TextMuted).FontSize(12)
		}
	})
	if m.ConfirmDelete {
		ui.Text(c, "此操作会删除服务器中的成员记录，无法撤销。请输入数据库 ID "+id+" 确认。").TextColor(p.Danger).FontSize(13)
		ui.TextInput(c.Key("client-db-confirm"), &m.ConfirmID).Placeholder("数据库 ID").WidthPercent(100).Disabled(m.Busy)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, "取消").Disabled(m.Busy).Clicked() {
				st.BackClientDBModal()
			}
			if ui.Button(c, "确认删除").TextColor(p.Danger).Disabled(m.Busy || visible || m.ConfirmID != id).Clicked() {
				st.DeleteClientDBMember()
			}
		})
		return
	}
	if row.UID != "" && !self {
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "离线消息").Grow(1).Disabled(m.Busy).Clicked() {
				st.CloseClientDBModal()
				st.ComposeOfflineMessage(row.UID)
			}
			if ui.Button(c, "封禁设置").Grow(1).Disabled(m.Busy || !m.Verified).Clicked() {
				st.CloseClientDBModal()
				st.OpenBansModal()
				st.BansModal.UID = row.UID
			}
		})
	}
	if !m.Verified || row.DatabaseID == 0 || row.UID == "" {
		return
	}
	if row.HasDescription {
		descDirty := m.Description != row.Description
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "成员描述").FontSize(12.5).TextColor(p.TextSecondary).Grow(1).MinWidth(0)
				UnsavedStatusPill(c, st, store.FormKeyClientDBDesc, descDirty)
			})
			UnsavedAccentBar(c, st, store.FormKeyClientDBDesc, descDirty)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("client-db-description"), &m.Description).MinWidth(0).Grow(1).Placeholder("描述").Disabled(m.Busy)
				if ui.Button(c, "保存").Disabled(m.Busy || !descDirty).Clicked() {
					st.SaveClientDBDescription()
				}
			})
		})
	}
	opts, ids := uniqueServerGroupOptions(sess.OrderedAssignableServerGroups())
	if len(ids) > 0 {
		label := "请选择服务器组"
		groupSelected := false
		for i, gid := range ids {
			if gid == m.GroupID {
				label = opts[i]
				groupSelected = true
			}
		}
		labeledField(c, p, "服务器组", func() {
			if ui.Select(c, &label, opts).WidthPercent(100).MinWidth(0).Height(34).Disabled(m.Busy).Changed() {
				for i, v := range opts {
					if label == v {
						m.GroupID = ids[i]
					}
				}
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "加入组").Disabled(m.Busy || !groupSelected).Grow(1).Clicked() {
				st.SetClientDBGroup(true)
			}
			if ui.Button(c, "移出组").Disabled(m.Busy || !groupSelected).Grow(1).Clicked() {
				st.SetClientDBGroup(false)
			}
		})
	}
	if !visible && ui.Button(c, "删除成员记录…").TextColor(p.Danger).WidthPercent(100).Disabled(m.Busy).Clicked() {
		m.ConfirmDelete = true
		m.Error, m.Notice, m.ConfirmID = "", "", ""
	}
}
