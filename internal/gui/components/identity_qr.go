package components

import (
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func identityQRModal(c *ui.Context, st *store.AppStore) {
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
		c.After(time.Second)
	}
	p := st.PaletteTokens()
	ui.Modal(c, &m.Open, func() {
		modalBody(c, st, 410, 10, func() {
			name, uid, title := m.Account.Name, m.Account.UID, "将身份导入手机"
			if m.Preview != nil {
				name, uid, title = m.Preview.Name, m.Preview.UID, "确认导入身份"
			}
			ui.Text(c, title).FontSize(17).Bold()
			ui.Text(c, name).FontSize(14).Bold().SingleLine()
			ui.Text(c, uid).FontSize(12).TextColor(p.TextSecondary)
			switch {
			case m.Preview != nil:
				ui.Text(c, "请核对电脑上显示的身份标识。仅导入自己的身份，原有身份会保留。").FontSize(13)
			case m.Bitmap != nil:
				_, h := c.Size()
				modules, _ := ui.ImageSize(m.Bitmap)
				side := modules * max(1, float32(int(min(400, h-245)/modules)))
				ui.Row(c).Justify(ui.Center).Children(func() {
					ui.Image(c, m.Bitmap).Size(side, side)
				})
				ui.Text(c, "在手机的「身份」页选择「扫码导入身份」。请勿截图或分享。").FontSize(13).TextColor(p.TextSecondary)
			default:
				ui.Text(c, "二维码包含身份私钥，任何获得它的人都能使用你的身份。请先关闭屏幕共享，在无人旁观时展示。").FontSize(13).TextColor(p.Danger).Padding(10).Radius(8).Background(p.DangerSoft)
				ui.Text(c, "展示 60 秒后自动隐藏，截图仍可用于导入。").FontSize(12.5).TextColor(p.TextMuted)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				label := "取消"
				if m.Bitmap != nil {
					label = "隐藏二维码"
					seconds := (m.HideAt.Sub(c.Now()) + time.Second - 1) / time.Second
					ui.Textf(c, "%d 秒后隐藏", seconds).FontSize(12.5).TextColor(p.TextMuted).Grow(1)
				}
				if ui.Button(c, label).Clicked() {
					m.Open = false
					return
				}
				if m.Preview != nil {
					if ui.PrimaryButton(c, "确认导入").Clicked() {
						st.ConfirmIdentityImport()
					}
				} else if m.Bitmap == nil && ui.PrimaryButton(c, "确认展示").Disabled(m.Busy).Clicked() {
					st.RevealIdentityQR()
				}
			})
		})
	})
	if !m.Open {
		st.IdentityQR = nil
	}
}
