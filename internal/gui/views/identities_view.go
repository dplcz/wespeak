package views

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// IdentitiesView renders the L2 Identity Manager page: multi-identity list, native .ini
// import/export, profile editing, and async cancelable security level upgrade.
func IdentitiesView(st *store.AppStore) {
	p := st.PaletteTokens()
	if st.PhoneMode {
		mobileIdentitiesView(st, p)
		return
	}

	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(22, 28), s.Gap(16), s.Background(p.Base)).Children(func() {
		// Page header & top actions
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("身份管理").Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("管理本地语音身份、导入导出备份文件或提升身份安全等级").Style(s.FontSize(13), s.TextColor(p.TextMuted))
			})
			ui.Button("导入 .ini").OnClick(func() {
				st.ImportIdentityINIFromDialog()
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if sel, ok := selectedIdentity(st); ok && (st.SaveFileDialog != nil || st.SaveDataDialog != nil) {
				ui.Button("导出 .ini").OnClick(func() {
					st.ExportIdentityINIToDialog(sel)
				})
			}
			// TODO(mygo 1.0): this handler changes st.IdentityCreateModal, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton("新建身份").OnClick(func() {
				st.IdentityCreateModal = store.IdentityCreateModalState{
					Open:       true,
					MinLevel:   10,
					SetDefault: len(st.Identities) == 0,
				}
			})
		})

		if len(st.Identities) == 0 {
			renderEmptyIdentities(st, p)
			return
		}

		// Two-column split: left identity list, right property editor & security level upgrade
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Gap(18), s.Align(s.Stretch)).Children(func() {
			// Left list
			ui.ScrollView().Style(s.Width(300), s.NoShrink(true), s.MinHeight(0), s.Gap(8)).Children(func() {
				for _, id := range st.Identities {
					renderIdentityListCard(st, p, id, false)
				}
			})

			// Right detail & upgrade panel
			sel, ok := selectedIdentity(st)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !ok {
				ui.Box().Style(s.Grow(1))
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(16)).Children(func() {
				renderIdentityDetailCards(st, p, sel, false)
			})
		})
	})
}

func mobileIdentitiesView(st *store.AppStore, p *theme.Palette) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(st.Identities) == 0 {
		st.MobileIdentityEditing = false
		// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(14), s.Gap(12), s.Background(p.Base)).Children(func() {
			renderEmptyIdentities(st, p)
		})
		return
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if st.MobileIdentityEditing {
		sel, ok := selectedIdentity(st)
		if !ok {
			st.MobileIdentityEditing = false
		} else {
			// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(14, 14, 18, 14), s.Gap(12), s.Background(p.Base)).Children(func() {
				renderIdentityDetailCards(st, p, sel, true)
			})
			return
		}
	}

	// Phone master list screen
	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(14), s.Gap(12), s.Background(p.Base)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this handler changes st.IdentityCreateModal, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton("新建身份").Style(s.Grow(1), s.Height(36)).OnClick(func() {
				st.IdentityCreateModal = store.IdentityCreateModalState{
					Open:       true,
					MinLevel:   10,
					SetDefault: len(st.Identities) == 0,
				}
			})
			ui.Button("导入 .ini").Style(s.Grow(1), s.Height(36)).OnClick(func() {
				st.ImportIdentityINIFromDialog()
			})
		})
		scanIdentityButton(st)

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(10)).Children(func() {
			for _, id := range st.Identities {
				renderIdentityListCard(st, p, id, true)
			}
		})
	})
}

func renderEmptyIdentities(st *store.AppStore, p *theme.Palette) {
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Grow(1), s.Padding(20, 16), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(theme.IconIdentity).Style(s.Width(34), s.Height(34), s.TextColor(p.TextMuted))
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("还没有本地身份").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text))
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("新建一个身份，或导入已有的 .ini 身份文件").Style(s.FontSize(13), s.TextColor(p.TextMuted), s.TextAlign(s.Center))
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Justify(s.Center)).Children(func() {
			// TODO(mygo 1.0): this handler changes st.IdentityCreateModal, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton("新建身份").OnClick(func() {
				st.IdentityCreateModal = store.IdentityCreateModalState{Open: true, MinLevel: 10, SetDefault: true}
			})
			ui.Button("导入 .ini").OnClick(func() {
				st.ImportIdentityINIFromDialog()
			})
		})
		scanIdentityButton(st)
	})
}

func scanIdentityButton(st *store.AppStore) {
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if st.ScanIdentityQR != nil && ui.Button("扫码导入身份").Style(s.Height(36)).Disabled(st.IdentityQR != nil).Clicked() {
		st.StartIdentityScan()
	}
}

func renderIdentityListCard(st *store.AppStore, p *theme.Palette, id service.IdentityDTO, phone bool) {
	active := id.ID == st.SelectedIdentityID
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.Row().Key("id-"+id.ID).Style(s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Align(s.Center), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Cursor(s.CursorPointer))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active && !phone {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.Elevated).Border(1.5, p.Accent)
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.Hover)
	}
	// TODO(mygo 1.0): this handler changes st.MobileIdentityEditing, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	row.OnClick(func() {
		st.SelectIdentity(id.ID)
		if phone {
			st.MobileIdentityEditing = true
		}
	})
	row.Children(func() {
		ui.Column().Style(s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if id.IsDefault {
					// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconStarFilled).Style(s.Width(14), s.Height(14), s.TextColor(p.Away), s.NoShrink(true)).Tooltip("默认身份")
				}
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(id.Name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				// TODO(mygo 1.0): .TextColor(p.Encrypted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.EncryptedSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("等级 %d", id.SecurityLevel).Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(p.Encrypted), s.Padding(2, 7), s.Radius(999), s.Background(p.EncryptedSoft), s.NoShrink(true))
			})
			if id.DefaultNickname != "" {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("默认昵称："+id.DefaultNickname).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.SingleLine(true))
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(theme.ShortUID(id.UID)).Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.SingleLine(true))
		})
		if phone {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconChevronR).Style(s.Width(16), s.Height(16), s.TextColor(p.TextMuted), s.NoShrink(true))
		}
	})
}

func renderIdentityDetailCards(st *store.AppStore, p *theme.Palette, sel service.IdentityDTO, phone bool) {
	// Basic attributes card with unsaved-modification feedback
	c := ui.Current()
	dirty := strings.TrimSpace(st.IdentityEditName) != strings.TrimSpace(sel.Name) ||
		strings.TrimSpace(st.IdentityEditNick) != strings.TrimSpace(sel.DefaultNickname)
	formKey := store.IdentityFormKey(sel.ID)
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := components.ApplyUnsavedBorder(
		ui.Column().Style(s.Padding(18, 20), s.Gap(12), s.Radius(12), s.Background(p.Surface)),
		p, dirty, c.Now(),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("身份属性").Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
			components.UnsavedStatusPill(st, formKey, dirty)
		})
		components.UnsavedAccentBar(st, formKey, dirty)
		cols := 2
		if phone {
			cols = 1
		}
		ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("身份名称").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.IdentityEditName in a *ui.Signal and pass it
				ui.TextInput(&st.IdentityEditName).Style(s.Width(s.Percent(100)))
			})
			ui.Column().Style(s.Gap(4)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("默认昵称").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.IdentityEditNick in a *ui.Signal and pass it
				ui.TextInput(&st.IdentityEditNick).Placeholder("可选").Style(s.Width(s.Percent(100)))
			})
		})

		// UID copy bar
		ui.Column().Style(s.Gap(4)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("身份唯一标识").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(8, 10), s.Radius(8), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(sel.UID).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Selectable()
				ui.Button("复制").Style(s.Height(26)).OnClick(func() {
					c.WriteClipboard(sel.UID)
					st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
				})
			})
		})

		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if runtime.GOOS != "android" && ui.Button("身份二维码").Style(s.Height(32)).Clicked() {
				st.IdentityQR = &store.IdentityQRState{Open: true, Account: sel}
			}
			ui.PrimaryButton("保存修改").Style(s.Height(32)).OnClick(func() {
				st.SaveSelectedIdentity()
			})
			if !sel.IsDefault {
				ui.Button("设为默认身份").Style(s.Height(32)).OnClick(func() {
					st.SetDefaultIdentity(sel.ID)
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if phone && (st.SaveFileDialog != nil || st.SaveDataDialog != nil) {
				ui.Button("导出 .ini").Style(s.Height(32)).OnClick(func() {
					st.ExportIdentityINIToDialog(sel)
				})
			}
			if !phone {
				ui.Spacer()
			}
			// TODO(mygo 1.0): this handler changes st.DeleteConfirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("删除身份").Disabled(len(st.Identities) <= 1).Style(s.Height(32)).OnClick(func() {
				id := sel.ID
				name := sel.Name
				st.DeleteConfirm = store.DeleteConfirmState{
					Open:    true,
					Title:   "删除身份「" + name + "」？",
					Message: "删除前建议先导出 .ini 文件备份，删除后该身份在服务器上的权限将无法找回。",
					Confirm: "确认删除",
					OnOK: func() {
						st.DeleteIdentity(id)
						st.MobileIdentityEditing = false
					},
				}
			})
		})
	})

	// Security level upgrade card (async cancelable)
	settingsCard(p, "提升安全等级", func() {
		miningThis := st.Mining.Active && st.Mining.IdentityID == sel.ID
		curLevel := sel.SecurityLevel
		if miningThis && st.Mining.CurrentLevel > curLevel {
			curLevel = st.Mining.CurrentLevel
		}

		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("当前安全等级：%d", curLevel).Style(s.FontSize(15), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("部分服务器要求更高的安全等级才允许进入。可随时停止，已提升的等级会自动保留。").
					Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
			})
		})

		minTarget := float64(curLevel + 1)
		if minTarget > 32 {
			minTarget = 32
		}
		if st.IdentityTargetLvl < minTarget {
			st.IdentityTargetLvl = minTarget
		}
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("目标等级").Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.Grow(1))
				ui.Textf("%.0f", math.Round(st.IdentityTargetLvl)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep st.IdentityTargetLvl in a *ui.Signal and pass it
			ui.Slider(&st.IdentityTargetLvl, minTarget, 32).Disabled(st.Mining.Active).Style(s.Width(s.Percent(100)))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if runtime.GOOS == "android" && st.IdentityTargetLvl >= 25 {
			// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(p.AwaySoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("提示：在手机端提升至 25 级以上耗时较长且较耗电，建议从电脑端导出 .ini 身份文件直接导入。").
				Style(s.FontSize(12), s.TextColor(p.Away), s.Padding(8, 10), s.Radius(8), s.Background(p.AwaySoft))
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if miningThis {
			startLvl := sel.SecurityLevel
			span := max(1, st.Mining.TargetLevel-startLvl)
			prog := float64(st.Mining.CurrentLevel-startLvl) / float64(span)
			if prog <= 0 {
				prog = -1 // indeterminate animated progress bar until first level gained
			}
			ui.ProgressBar(prog).Style(s.Width(s.Percent(100)))
			ui.Row().Style(s.Wrap(true), s.Gap(10), s.Padding(4, 0, 0, 0), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("正在提升至等级 %d（当前已达到 %d，已耗时 %s）",
					st.Mining.TargetLevel, st.Mining.CurrentLevel, theme.FormatDurationShort(st.Mining.ElapsedMs)).
					Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0))
				ui.Button("停止提升").Style(s.Height(30)).OnClick(func() {
					st.CancelIdentityUpgrade()
				})
			})
		} else {
			ui.Row().Style(s.Wrap(true), s.Gap(10), s.Padding(6, 0, 0, 0), s.Align(s.Center)).Children(func() {
				target := int(math.Round(st.IdentityTargetLvl))
				disabled := st.Mining.Active || target <= curLevel
				ui.PrimaryButton(fmt.Sprintf("开始提升至等级 %d", target)).Disabled(disabled).Style(s.Height(34)).OnClick(func() {
					st.StartIdentityUpgrade(sel, target)
				})
				if st.Mining.Active && !miningThis {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("正在为另一个身份提升安全等级…").Style(s.FontSize(12), s.TextColor(p.TextMuted))
				}
			})
		}
	})
}

func selectedIdentity(st *store.AppStore) (service.IdentityDTO, bool) {
	for _, id := range st.Identities {
		if id.ID == st.SelectedIdentityID {
			return id, true
		}
	}
	if len(st.Identities) > 0 {
		return st.Identities[0], true
	}
	return service.IdentityDTO{}, false
}
