package components

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"ts3client/internal/gui/store"
	"ts3client/service"
)

func clientDBModal(st *store.AppStore) {
	c := ui.Current()
	m := st.ClientDBModal
	if m == nil {
		return
	}
	if !st.IsConnected() || m.SessionID != st.ActiveSessionID || !m.Open {
		st.CloseClientDBModal()
		return
	}
	p := st.PaletteTokens()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	winW, _ := c.Size()
	width := min(float32(510), max(float32(240), winW-80))
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, width, 10, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				title := "成员数据库与检索"
				if m.Selected != nil {
					title = "成员详情"
				}
				ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.Busy {
					ui.Spinner()
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.Selected != nil && !m.Busy && ui.Button("返回").Clicked() {
					st.BackClientDBModal()
				}
				ui.Button("关闭").OnClick(func() {
					st.CloseClientDBModal()
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Notice != "" {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Notice).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
			}
			if m.Selected == nil {
				clientDBSearch(st, m)
			} else {
				clientDBDetail(st, m, *m.Selected)
			}
		})
	}).Key("client-db")

	if !m.Open && st.ClientDBModal == m {
		st.CloseClientDBModal()
	}
}

func clientDBSearch(st *store.AppStore, m *store.ClientDBModalState) {
	c := ui.Current()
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
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep label in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if ui.Select(&label, labels).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34)).Disabled(m.Busy).Changed() {
		for i, v := range labels {
			if label == v {
				idx = i
				m.Mode = modes[i]
			}
		}
		m.Searched, m.Error, m.Notice = false, "", ""
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Pattern in a *ui.Signal and pass it
		input := ui.TextInput(&m.Pattern).Placeholder(hints[idx]).Key("client-db-pattern").Style(s.MinWidth(0), s.Grow(1)).Disabled(m.Busy)
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.PrimaryButton("查询").Disabled(m.Busy).Clicked() || input.Submitted() {
			st.SearchClientDB(0)
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !m.Searched || m.Query.Pattern != strings.TrimSpace(m.Pattern) || m.Query.Mode != m.Mode {
		if !m.Busy {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("数据库包含离线成员。可用的查询和操作由服务器权限决定。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
		}
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m.VisibleOnly {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("服务器不支持该命令，仅显示当前可见的匹配项。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(m.Members) == 0 && len(m.Channels) == 0 && m.Query.Offset == 0 {
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("未找到匹配项").Style(s.FontSize(13), s.TextColor(p.TextSecondary))
		return
	}
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	_, height := c.Size()
	// TODO(mygo 1.0): .MaxHeight(min(float32(315), max(float32(120), height-305))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Style(s.MaxHeight(min(float32(315), max(float32(120), height-305))), s.Padding(7), s.Gap(5), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, row := range m.Members {
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key(fmt.Sprintf("db-member-%d-%d-%d", row.DatabaseID, row.ClientID, i)).Style(s.Padding(6, 8), s.Gap(6), s.Align(s.Center), s.Radius(7), s.Background(p.Elevated)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					name := row.Name
					if name == "" {
						name = "未提供昵称"
					}
					ui.Text(name).Style(s.FontWeight(s.Bold), s.FontSize(13), s.SingleLine(true))
					meta := fmt.Sprintf("在线 ID %d", row.ClientID)
					if row.DatabaseID != 0 {
						meta = fmt.Sprintf("数据库 ID %d", row.DatabaseID)
					}
					if row.UID != "" {
						meta += " · " + row.UID
					}
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(meta).Style(s.TextColor(p.TextMuted), s.FontSize(11.5), s.SingleLine(true))
				})
				ui.Button("查看").Style(s.Height(30)).Disabled(m.Busy).OnClick(func() {
					st.SelectClientDBMember(row)
				})
			})
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, ch := range m.Channels {
			ui.Row().Key(fmt.Sprintf("db-channel-%d", ch.ID)).Style(s.Padding(6), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Textf("%s · #%d", ch.Name, ch.ID).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				_, visible := st.Session().ChannelsByID[ch.ID]
				ui.Button("查看").Disabled(!visible).OnClick(func() {
					st.CloseClientDBModal()
					st.InspectChannel(ch.ID)
				})
			})
		}
	})
	offset := m.Query.Offset
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if offset > 0 || m.HasMore {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Button("上一页").Disabled(offset < store.ClientDBPageSize || m.Busy).OnClick(func() {
				st.SearchClientDB(offset - store.ClientDBPageSize)
			})
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("第 %d 页", offset/store.ClientDBPageSize+1).Style(s.Grow(1), s.TextColor(p.TextSecondary), s.FontSize(12))
			ui.Button("下一页").Disabled(!m.HasMore || m.Busy).OnClick(func() {
				st.SearchClientDB(offset + store.ClientDBPageSize)
			})
		})
	}
}

func clientDBDetail(st *store.AppStore, m *store.ClientDBModalState, row service.ClientRecordDTO) {
	p := st.PaletteTokens()
	sess := st.Session()
	visible, self := sess.ClientDBPresence(row)
	id := strconv.FormatUint(row.DatabaseID, 10)
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Gap(5), s.Padding(10), s.Radius(8), s.Background(p.Surface)).Children(func() {
		label := row.Name
		if row.DatabaseID != 0 {
			label += " · #" + id
		}
		if visible {
			label += " · 在线"
		}
		ui.Text(label).Style(s.FontWeight(s.Bold), s.FontSize(14), s.SingleLine(true))
		if row.UID != "" {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(row.UID).Selectable().Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
		}
		if row.LastConnected > 0 {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("上次连接  "+time.Unix(row.LastConnected, 0).Local().Format("2006-01-02 15:04")).Style(s.TextColor(p.TextMuted), s.FontSize(12))
		}
		if row.Created > 0 {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("首次连接  %s · 共 %d 次", time.Unix(row.Created, 0).Local().Format("2006-01-02"), row.Connections).Style(s.TextColor(p.TextMuted), s.FontSize(12))
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m.ConfirmDelete {
		// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("此操作会删除服务器中的成员记录，无法撤销。请输入数据库 ID "+id+" 确认。").Style(s.TextColor(p.Danger), s.FontSize(13))
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.ConfirmID in a *ui.Signal and pass it
		ui.TextInput(&m.ConfirmID).Placeholder("数据库 ID").Key("client-db-confirm").Style(s.Width(s.Percent(100))).Disabled(m.Busy)
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("取消").Disabled(m.Busy).OnClick(func() {
				st.BackClientDBModal()
			})
			// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Button("确认删除").Style(s.TextColor(p.Danger)).Disabled(m.Busy || visible || m.ConfirmID != id).OnClick(func() {
				st.DeleteClientDBMember()
			})
		})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if row.UID != "" && !self {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("离线消息").Style(s.Grow(1)).Disabled(m.Busy).OnClick(func() {
				st.CloseClientDBModal()
				st.ComposeOfflineMessage(row.UID)
			})
			// TODO(mygo 1.0): this handler changes st.BansModal.UID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("封禁设置").Style(s.Grow(1)).Disabled(m.Busy || !m.Verified).OnClick(func() {
				st.CloseClientDBModal()
				st.OpenBansModal()
				st.BansModal.UID = row.UID
			})
		})
	}
	if !m.Verified || row.DatabaseID == 0 || row.UID == "" {
		return
	}
	if row.HasDescription {
		descDirty := m.Description != row.Description
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("成员描述").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0))
				UnsavedStatusPill(st, store.FormKeyClientDBDesc, descDirty)
			})
			UnsavedAccentBar(st, store.FormKeyClientDBDesc, descDirty)
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Description in a *ui.Signal and pass it
				ui.TextInput(&m.Description).Placeholder("描述").Key("client-db-description").Style(s.MinWidth(0), s.Grow(1)).Disabled(m.Busy)
				ui.Button("保存").Disabled(m.Busy || !descDirty).OnClick(func() {
					st.SaveClientDBDescription()
				})
			})
		})
	}
	opts, ids := uniqueServerGroupOptions(sess.OrderedAssignableServerGroups())
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(ids) > 0 {
		label := "请选择服务器组"
		groupSelected := false
		for i, gid := range ids {
			if gid == m.GroupID {
				label = opts[i]
				groupSelected = true
			}
		}
		labeledField(p, "服务器组", func() {
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep label in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Select(&label, opts).Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Height(34)).Disabled(m.Busy).Changed() {
				for i, v := range opts {
					if label == v {
						m.GroupID = ids[i]
					}
				}
			}
		})
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("加入组").Disabled(m.Busy || !groupSelected).Style(s.Grow(1)).OnClick(func() {
				st.SetClientDBGroup(true)
			})
			ui.Button("移出组").Disabled(m.Busy || !groupSelected).Style(s.Grow(1)).OnClick(func() {
				st.SetClientDBGroup(false)
			})
		})
	}
	// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !visible && ui.Button("删除成员记录…").Style(s.TextColor(p.Danger), s.Width(s.Percent(100))).Disabled(m.Busy).Clicked() {
		m.ConfirmDelete = true
		m.Error, m.Notice, m.ConfirmID = "", "", ""
	}
}
