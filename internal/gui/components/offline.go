package components

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

var mailIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="3"/><path d="m3 6 9 7 9-7"/></svg>`))

// OfflineInboxButton uses the count already supplied by the server. Rendering
// the toolbar never requests headers, bodies, or changes read flags.
func OfflineInboxButton(st *store.AppStore) {
	if !st.IsConnected() {
		return
	}
	p := st.PaletteTokens()
	count := st.Session().OfflineUnread()
	tip := "离线消息"
	if count > 0 {
		tip = fmt.Sprintf("离线消息 · %d 条未读", count)
	}
	b := ui.ButtonBase().Key("offline-inbox").Style(s.Width(34), s.Height(32), s.NoShrink(true), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label("离线消息").Tooltip(tip)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(p.Hover)
	}
	b.Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(mailIcon).Style(s.Width(18), s.Height(18), s.TextColor(p.TextSecondary))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if count > 0 {
			badge := fmt.Sprint(count)
			if count > 99 {
				badge = "99+"
			}
			// TODO(mygo 1.0): .Background(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(badge).Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Padding(0, 3), s.FontSize(10), s.FontWeight(s.Bold), s.Background(p.Danger), s.TextColor(s.RGB(255, 255, 255)), s.Radius(8), s.SingleLine(true))
		}
	})
	b.OnClick(func() {
		st.OpenOfflineInbox()
	})
}

func offlineModal(st *store.AppStore) {
	c := ui.Current()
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
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	_, height := c.Size()
	panelHeight := min(float32(320), max(float32(120), height-280))
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 490, 12, func() {
			title := "离线消息"
			if m.Compose {
				title = "写离线消息"
			}
			ui.Row().Style(s.Gap(7), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(mailIcon).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.Busy {
					ui.Spinner()
				}
				closeBtn := ui.ButtonBase().Style(s.Width(30), s.Height(30), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label("关闭信箱")
				closeBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconClose).Style(s.Width(15), s.Height(15), s.TextColor(p.TextMuted))
				})
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				closeBtn.OnClick(func() {
					m.Open = false
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			switch {
			case m.Compose:
				offlineCompose(st, m, p)
			case m.Item.ID != 0:
				offlineDetail(st, m, p, panelHeight)
			default:
				offlineList(st, m, p, panelHeight)
			}
		})
	}).Key("offline-dialog")

	if !m.Open {
		sess.Inbox = nil
	}
}

func offlineList(st *store.AppStore, m *store.OfflineInbox, p *theme.Palette, h float32) {
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("%d 条未读", st.Session().OfflineUnread()).Style(s.TextColor(p.TextSecondary), s.FontSize(12.5), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		ui.Button("刷新").Disabled(m.Busy).OnClick(func() {
			st.RefreshOfflineInbox()
		})
		ui.PrimaryButton("写消息").Disabled(m.Busy).OnClick(func() {
			st.ComposeOfflineMessage("")
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(m.Messages) == 0 {
		ui.Column().Style(s.Height(h), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			switch {
			case m.Busy:
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("正在加载收件箱…").Style(s.TextColor(p.TextMuted))
			case m.Error == "":
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("暂无离线消息").Style(s.TextColor(p.TextMuted))
			}
		})
		return
	}
	m.List.Key = func(i int) any { return m.Messages[i].ID }
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&m.List, len(m.Messages), func(i int) {
		row := m.Messages[i]
		title := offlineSubject(row.Subject)
		b := ui.ButtonBase().Style(s.Padding(10, 8), s.Gap(8), s.Radius(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(title).Disabled(m.Busy)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if b.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			b.Background(p.Hover)
		}
		b.Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if row.Read {
				ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true))
			} else {
				// TODO(mygo 1.0): .Background(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(p.Accent), s.NoShrink(true))
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				// TODO(mygo 1.0): .FontWeight(chooseWeight(!row.Read, 600, 400)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontWeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(title).Style(s.SingleLine(true), s.FontSize(14), s.FontWeight(s.Weight(chooseWeight(!row.Read, 600, 400))), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(row.SenderUID).Style(s.SingleLine(true), s.TextColor(p.TextMuted), s.FontSize(11.5))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !row.SentAt.IsZero() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(row.SentAt.Local().Format("01-02 15:04")).Style(s.FontFeatures("tnum"), s.FontSize(11), s.TextColor(p.TextMuted), s.NoShrink(true))
			}
		})
		b.OnClick(func() {
			st.ReadOfflineMessage(row.ID)
		})
	}).Style(s.Height(h), s.Gap(3))
}

func offlineSubject(subject string) string {
	if strings.TrimSpace(subject) == "" {
		return "（无主题）"
	}
	return subject
}

func offlineDetail(st *store.AppStore, m *store.OfflineInbox, p *theme.Palette, h float32) {
	row, ok := m.CurrentHeader()
	if !ok {
		return
	}
	ui.ScrollView().Style(s.Height(h), s.Gap(7)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(offlineSubject(row.Subject)).Style(s.FontWeight(s.Bold), s.FontSize(15), s.TextColor(p.Text)).Selectable()
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("来自 "+row.SenderUID).Style(s.FontSize(12), s.TextColor(p.TextSecondary)).Selectable()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !row.SentAt.IsZero() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(row.SentAt.Local().Format("2006-01-02 15:04")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		}
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.Item.Message).Style(s.FontSize(14), s.TextColor(p.Text)).Selectable()
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m.ConfirmDelete {
		// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("删除这条离线消息后将无法恢复。").Style(s.TextColor(p.Danger), s.FontSize(13))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("取消").Disabled(m.Busy).OnClick(func() {
				st.BackOfflineInbox()
			})
			ui.PrimaryButton("确认删除").Disabled(m.Busy).OnClick(func() {
				st.DeleteOfflineMessage()
			})
		})
		return
	}
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.Button("返回").Disabled(m.Busy).OnClick(func() {
			st.BackOfflineInbox()
		})
		ui.Spacer()
		label := "标为已读"
		if row.Read {
			label = "标为未读"
		}
		ui.Button(label).Disabled(m.Busy).OnClick(func() {
			st.ToggleOfflineRead()
		})
		// TODO(mygo 1.0): this handler changes m.ConfirmDelete, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button("删除").Disabled(m.Busy).OnClick(func() {
			m.ConfirmDelete = true
			m.Error = ""
		})
		// TODO(mygo 1.0): this handler changes m.Draft.Subject, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.PrimaryButton("回复").Disabled(m.Busy || row.SenderUID == "").OnClick(func() {
			st.ComposeOfflineMessage(row.SenderUID)
			m.Draft.Subject = row.Subject
			if !strings.HasPrefix(strings.ToLower(row.Subject), "re:") {
				m.Draft.Subject = "Re: " + row.Subject
			}
		})
	})
}

func offlineCompose(st *store.AppStore, m *store.OfflineInbox, p *theme.Palette) {
	d := &m.Draft
	labeledField(p, "收件人 UID", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.TargetUID in a *ui.Signal and pass it
		ui.TextInput(&d.TargetUID).Placeholder("粘贴对方的身份 UID").Key("offline-to").Label("收件人身份").Style(s.Width(s.Percent(100))).Disabled(m.Busy)
	})
	labeledField(p, "主题", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.Subject in a *ui.Signal and pass it
		ui.TextInput(&d.Subject).Key("offline-subject").Label("消息主题").Style(s.Width(s.Percent(100))).Disabled(m.Busy)
	})
	labeledField(p, "正文", func() {
		// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep d.Message in a *ui.Signal and pass it
		ui.TextArea(&d.Message).Key("offline-message").Label("消息正文").Style(s.Width(s.Percent(100)), s.Height(120)).Disabled(m.Busy)
	})
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		ui.Button("取消").Disabled(m.Busy).OnClick(func() {
			st.BackOfflineInbox()
		})
		ui.PrimaryButton("发送").Disabled(m.Busy).OnClick(func() {
			st.SendOfflineMessage()
		})
	})
}
