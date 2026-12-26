package components

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func identityQRModal(st *store.AppStore) {
	c := ui.Current()
	m := st.IdentityQR
	if m == nil || !m.Open {
		return
	}
	if m.Account.ID != "" && (!st.WindowActive || !st.WindowVisible) {
		st.IdentityQR = nil
		return
	}
	if m.Bitmap != nil || m.Preview != nil {
		if m.HideAt.IsZero() {
			m.HideAt = c.Now().Add(time.Minute)
		}
		if !c.Now().Before(m.HideAt) {
			st.IdentityQR = nil
			return
		}
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(time.Second)
	}
	p := st.PaletteTokens()
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 410, 10, func() {
			name, uid, title := m.Account.Name, m.Account.UID, "将身份导入手机"
			if m.Preview != nil {
				name, uid, title = m.Preview.Name, m.Preview.UID, "确认导入身份"
			}
			ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
			ui.Text(name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(uid).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case m.Preview != nil:
				ui.Text("请核对电脑上显示的身份标识。仅导入自己的身份，原有身份会保留。").Style(s.FontSize(13))
			case m.Bitmap != nil:
				// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
				_, h := c.Size()
				modules, _ := ui.ImageSize(m.Bitmap)
				side := modules * max(1, float32(int(min(400, h-245)/modules)))
				ui.Row().Style(s.Justify(s.Center)).Children(func() {
					// TODO(mygo 1.0): .Size(side) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Image(m.Bitmap).Style(s.Width(side), s.Height(side))
				})
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("在手机的「身份」页选择「扫码导入身份」。请勿截图或分享。").Style(s.FontSize(13), s.TextColor(p.TextSecondary))
			default:
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.DangerSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("二维码包含身份私钥，任何获得它的人都能使用你的身份。请先关闭屏幕共享，在无人旁观时展示。").Style(s.FontSize(13), s.TextColor(p.Danger), s.Padding(10), s.Radius(8), s.Background(p.DangerSoft))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("展示 60 秒后自动隐藏，截图仍可用于导入。").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Justify(s.End)).Children(func() {
				label := "取消"
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.Bitmap != nil {
					label = "隐藏二维码"
					seconds := (m.HideAt.Sub(c.Now()) + time.Second - 1) / time.Second
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%d 秒后隐藏", seconds).Style(s.FontSize(12.5), s.TextColor(p.TextMuted), s.Grow(1))
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Button(label).Clicked() {
					m.Open = false
					return
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.Preview != nil {
					ui.PrimaryButton("确认导入").OnClick(func() {
						st.ConfirmIdentityImport()
					})
				} else if m.Bitmap == nil && ui.PrimaryButton("确认展示").Disabled(m.Busy).Clicked() {
					st.RevealIdentityQR()
				}
			})
		})
	})
	if !m.Open {
		st.IdentityQR = nil
	}
}
