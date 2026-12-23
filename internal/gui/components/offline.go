package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

var mailIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="3"/><path d="m3 6 9 7 9-7"/></svg>`))

// OfflineInboxButton uses the count already supplied by the server. Rendering
// the toolbar never requests headers, bodies, or changes read flags.
func OfflineInboxButton(c *ui.Context, st *store.AppStore) {
	if !st.IsConnected() {
		return
	}
	p := st.PaletteTokens()
	count := st.Session().OfflineUnread()
	tip := "离线消息"
	if count > 0 {
		tip = fmt.Sprintf("离线消息 · %d 条未读", count)
	}
	b := ui.ButtonBase(c.Key("offline-inbox")).Size(34, 32).Shrink(0).Radius(8).Center().Cursor(ui.CursorPointer).Label("离线消息").Tooltip(tip)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, mailIcon).Size(18, 18).TextColor(p.TextSecondary)
		if count > 0 {
			badge := fmt.Sprint(count)
			if count > 99 {
				badge = "99+"
			}
			ui.Text(c, badge).Absolute().Top(0).Right(0).Padding(0, 3).FontSize(10).Bold().Background(p.Danger).TextColor(ui.RGB(255, 255, 255)).Radius(8).SingleLine()
		}
	})
	if b.Clicked() {
		st.OpenOfflineInbox()
	}
}

func offlineModal(c *ui.Context, st *store.AppStore) {
	sess := st.Session()
	m := sess.Inbox
	if m == nil {
		return
	}
	if !st.IsConnected() {
		sess.Inbox = nil
		return
	}
	p := st.PaletteTokens()
	_, height := c.Size()
	panelHeight := min(float32(320), max(float32(120), height-280))
	ui.Modal(c.Key("offline-dialog"), &m.Open, func() {
		modalBody(c, st, 490, 12, func() {
			title := "离线消息"
			if m.Compose {
				title = "写离线消息"
			}
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, mailIcon).Size(18, 18).TextColor(p.Accent)
				ui.Text(c, title).FontSize(16).Bold().Grow(1).MinWidth(0).SingleLine()
				if m.Busy {
					ui.Spinner(c)
				}
				closeBtn := ui.ButtonBase(c).Size(30, 30).Radius(6).Center().Label("关闭信箱").Cursor(ui.CursorPointer)
				closeBtn.Children(func() { ui.Icon(c, theme.IconClose).Size(15, 15).TextColor(p.TextMuted) })
				if closeBtn.Clicked() {
					m.Open = false
				}
			})
			if m.Error != "" {
				ui.Text(c, m.Error).FontSize(12.5).TextColor(p.Danger)
			}
			switch {
			case m.Compose:
				offlineCompose(c, st, m, p)
			case m.Item.ID != 0:
				offlineDetail(c, st, m, p, panelHeight)
			default:
				offlineList(c, st, m, p, panelHeight)
			}
		})
	})
	if !m.Open {
		sess.Inbox = nil
	}
}

func offlineList(c *ui.Context, st *store.AppStore, m *store.OfflineInbox, p *theme.Palette, h float32) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Textf(c, "%d 条未读", st.Session().OfflineUnread()).TextColor(p.TextSecondary).FontSize(12.5).Grow(1).MinWidth(0).SingleLine()
		if ui.Button(c, "刷新").Disabled(m.Busy).Clicked() {
			st.RefreshOfflineInbox()
		}
		if ui.PrimaryButton(c, "写消息").Disabled(m.Busy).Clicked() {
			st.ComposeOfflineMessage("")
		}
	})
	if len(m.Messages) == 0 {
		ui.Column(c).Height(h).Center().Children(func() {
			switch {
			case m.Busy:
				ui.Text(c, "正在加载收件箱…").TextColor(p.TextMuted)
			case m.Error == "":
				ui.Text(c, "暂无离线消息").TextColor(p.TextMuted)
			}
		})
		return
	}
	m.List.Key = func(i int) any { return m.Messages[i].ID }
	ui.List(c, &m.List, len(m.Messages), func(i int) {
		row := m.Messages[i]
		title := offlineSubject(row.Subject)
		b := ui.ButtonBase(c).Padding(10, 8).Gap(8).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(title).Disabled(m.Busy)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() {
			if row.Read {
				ui.Box(c).Size(7, 7).Shrink(0)
			} else {
				ui.Box(c).Size(7, 7).Radius(4).Background(p.Accent).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, title).SingleLine().FontSize(14).FontWeight(chooseWeight(!row.Read, 600, 400)).TextColor(p.Text)
				ui.Text(c, row.SenderUID).SingleLine().TextColor(p.TextMuted).FontSize(11.5)
			})
			if !row.SentAt.IsZero() {
				ui.Text(c, row.SentAt.Local().Format("01-02 15:04")).FontFeatures("tnum").FontSize(11).TextColor(p.TextMuted).Shrink(0)
			}
		})
		if b.Clicked() {
			st.ReadOfflineMessage(row.ID)
		}
	}).Height(h).Gap(3)
}

func offlineSubject(subject string) string {
	if strings.TrimSpace(subject) == "" {
		return "（无主题）"
	}
	return subject
}

func offlineDetail(c *ui.Context, st *store.AppStore, m *store.OfflineInbox, p *theme.Palette, h float32) {
	row, ok := m.CurrentHeader()
	if !ok {
		return
	}
	ui.Scroll(c).Height(h).Gap(7).Children(func() {
		ui.Text(c, offlineSubject(row.Subject)).Bold().FontSize(15).TextColor(p.Text).Selectable()
		ui.Text(c, "来自 "+row.SenderUID).FontSize(12).TextColor(p.TextSecondary).Selectable()
		if !row.SentAt.IsZero() {
			ui.Text(c, row.SentAt.Local().Format("2006-01-02 15:04")).FontSize(12).TextColor(p.TextMuted)
		}
		ui.Text(c, m.Item.Message).FontSize(14).TextColor(p.Text).Selectable()
	})
	if m.ConfirmDelete {
		ui.Text(c, "删除这条离线消息后将无法恢复。").TextColor(p.Danger).FontSize(13)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, "取消").Disabled(m.Busy).Clicked() {
				st.BackOfflineInbox()
			}
			if ui.PrimaryButton(c, "确认删除").Disabled(m.Busy).Clicked() {
				st.DeleteOfflineMessage()
			}
		})
		return
	}
	ui.Row(c).Gap(6).Children(func() {
		if ui.Button(c, "返回").Disabled(m.Busy).Clicked() {
			st.BackOfflineInbox()
		}
		ui.Spacer(c)
		label := "标为已读"
		if row.Read {
			label = "标为未读"
		}
		if ui.Button(c, label).Disabled(m.Busy).Clicked() {
			st.ToggleOfflineRead()
		}
		if ui.Button(c, "删除").Disabled(m.Busy).Clicked() {
			m.ConfirmDelete = true
			m.Error = ""
		}
		if ui.PrimaryButton(c, "回复").Disabled(m.Busy || row.SenderUID == "").Clicked() {
			st.ComposeOfflineMessage(row.SenderUID)
			m.Draft.Subject = row.Subject
			if !strings.HasPrefix(strings.ToLower(row.Subject), "re:") {
				m.Draft.Subject = "Re: " + row.Subject
			}
		}
	})
}

func offlineCompose(c *ui.Context, st *store.AppStore, m *store.OfflineInbox, p *theme.Palette) {
	d := &m.Draft
	labeledField(c, p, "收件人 UID", func() {
		ui.TextInput(c.Key("offline-to"), &d.TargetUID).Label("收件人身份").WidthPercent(100).Placeholder("粘贴对方的身份 UID").Disabled(m.Busy)
	})
	labeledField(c, p, "主题", func() {
		ui.TextInput(c.Key("offline-subject"), &d.Subject).Label("消息主题").WidthPercent(100).Disabled(m.Busy)
	})
	labeledField(c, p, "正文", func() {
		ui.TextArea(c.Key("offline-message"), &d.Message).Label("消息正文").WidthPercent(100).Height(120).Disabled(m.Busy)
	})
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if ui.Button(c, "取消").Disabled(m.Busy).Clicked() {
			st.BackOfflineInbox()
		}
		if ui.PrimaryButton(c, "发送").Disabled(m.Busy).Clicked() {
			st.SendOfflineMessage()
		}
	})
}
