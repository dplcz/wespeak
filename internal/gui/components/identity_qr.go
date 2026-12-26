package components

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

type identityQRPhase struct {
	state   *store.IdentityQRState
	preview bool
	bitmap  *ui.Bitmap
	busy    bool
}

func identityQRModal(st *store.AppStore) {
	c := ui.Current()
	open := ui.NewSignal(false)

	shouldShow := func() bool {
		m := st.IdentityQR
		if m == nil || !m.Open {
			return false
		}
		if m.Account.ID != "" && (!st.WindowActive || !st.WindowVisible) {
			return false
		}
		if (m.Bitmap != nil || m.Preview != nil) && !m.HideAt.IsZero() && !c.Now().Before(m.HideAt) {
			return false
		}
		return true
	}

	ui.Watch(func() bool {
		st.Revision.Get()
		return shouldShow()
	}, func(v, _ bool) {
		m := st.IdentityQR
		if m != nil && m.Open && !v {
			st.IdentityQR = nil
			if open.Peek() {
				open.Set(false)
			}
			st.Bump()
			return
		}
		if m != nil && v && (m.Bitmap != nil || m.Preview != nil) && m.HideAt.IsZero() {
			m.HideAt = c.Now().Add(time.Minute)
		}
		if open.Peek() != v {
			open.Set(v)
		}
	})

	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v && st.IdentityQR != nil {
			st.IdentityQR = nil
			st.Bump()
		}
	})

	ui.Dialog(open, func(panel ui.Element) {
		nowSig := ui.NewSignal(c.Now())
		var cancel func()
		var schedule func()
		schedule = func() {
			m := st.IdentityQR
			if m == nil || !m.Open || (m.Bitmap == nil && m.Preview == nil) {
				return
			}
			cancel = c.After(time.Second, func() {
				curNow := c.Now()
				nowSig.Set(curNow)
				curM := st.IdentityQR
				if curM == nil || !curM.Open {
					return
				}
				if (curM.Bitmap != nil || curM.Preview != nil) && !curM.HideAt.IsZero() && !curNow.Before(curM.HideAt) {
					st.IdentityQR = nil
					open.Set(false)
					st.Bump()
					return
				}
				schedule()
			})
		}
		ui.Watch(func() bool {
			st.Revision.Get()
			m := st.IdentityQR
			return m != nil && m.Open && (m.Bitmap != nil || m.Preview != nil)
		}, func(active, prev bool) {
			if cancel != nil {
				cancel()
				cancel = nil
			}
			if active {
				if m := st.IdentityQR; m != nil && m.HideAt.IsZero() {
					m.HideAt = c.Now().Add(time.Minute)
				}
				nowSig.Set(c.Now())
				schedule()
			}
		})
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})

		ui.DynamicOn(func() identityQRPhase {
			st.Revision.Get()
			m := st.IdentityQR
			if m == nil || !m.Open {
				return identityQRPhase{}
			}
			return identityQRPhase{
				state:   m,
				preview: m.Preview != nil,
				bitmap:  m.Bitmap,
				busy:    m.Busy,
			}
		}, func(ph identityQRPhase) {
			m := ph.state
			if m == nil {
				return
			}
			modalBody(st, 410, 10, func() {
				name, uid, title := m.Account.Name, m.Account.UID, "将身份导入手机"
				if m.Preview != nil {
					name, uid, title = m.Preview.Name, m.Preview.UID, "确认导入身份"
				}
				ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
				ui.Text(name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
				ui.Text(uid).Style(s.FontSize(12), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })))
				switch {
				case m.Preview != nil:
					ui.Text("请核对电脑上显示的身份标识。仅导入自己的身份，原有身份会保留。").Style(s.FontSize(13))
				case m.Bitmap != nil:
					winSize := c.Size()
					modules, _ := ui.ImageSize(m.Bitmap)
					calcSide := func() float32 {
						h := winSize.Get().Height
						if modules <= 0 {
							return 180
						}
						return modules * max(1, float32(int(min(400, h-245)/modules)))
					}
					ui.Row().Style(s.Justify(s.Center)).Children(func() {
						ui.Image(m.Bitmap).Style(s.Width(calcSide), s.Height(calcSide))
					})
					ui.Text("在手机的「身份」页选择「扫码导入身份」。请勿截图或分享。").Style(
						s.FontSize(13),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
					)
				default:
					ui.Text("二维码包含身份私钥，任何获得它的人都能使用你的身份。请先关闭屏幕共享，在无人旁观时展示。").Style(
						s.FontSize(13),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
						s.Padding(10),
						s.Radius(8),
						s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.DangerSoft })),
					)
					ui.Text("展示 60 秒后自动隐藏，截图仍可用于导入。").Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				}
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Justify(s.End)).Children(func() {
					label := "取消"
					if m.Bitmap != nil {
						label = "隐藏二维码"
						ui.Text(func() string {
							seconds := max(0, int64((m.HideAt.Sub(nowSig.Get())+time.Second-1)/time.Second))
							return fmt.Sprintf("%d 秒后隐藏", seconds)
						}).Style(
							s.FontSize(12.5),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
							s.Grow(1),
						)
					}
					ui.Button(label).OnClick(func() {
						m.Open = false
						st.IdentityQR = nil
						open.Set(false)
						st.Bump()
					})
					if m.Preview != nil {
						ui.PrimaryButton("确认导入").OnClick(func() {
							st.ConfirmIdentityImport()
							st.Bump()
						})
					} else if m.Bitmap == nil {
						ui.PrimaryButton("确认展示").Disabled(func() bool {
							st.Revision.Get()
							return m.Busy
						}).OnClick(func() {
							st.RevealIdentityQR()
							st.Bump()
						})
					}
				})
			})
		})
	})
}
