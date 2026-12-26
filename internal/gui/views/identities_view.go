package views

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// IdentitiesView renders the L2 Identity Manager page: multi-identity list, native .ini
// import/export, profile editing, and async cancelable security level upgrade.
func IdentitiesView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	if st.PhoneMode {
		mobileIdentitiesView(c, st, p)
		return
	}

	ui.Column(c).Fill().MinHeight(0).Padding(22, 28).Gap(16).Background(p.Base).Children(func() {
		// Page header & top actions
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, "身份管理").FontSize(22).Bold().TextColor(p.Text)
				ui.Text(c, "管理本地语音身份、导入导出备份文件或提升身份安全等级").FontSize(13).TextColor(p.TextMuted)
			})
			if ui.Button(c, "导入 .ini").Clicked() {
				st.ImportIdentityINIFromDialog()
			}
			if sel, ok := selectedIdentity(st); ok && (st.SaveFileDialog != nil || st.SaveDataDialog != nil) {
				if ui.Button(c, "导出 .ini").Clicked() {
					st.ExportIdentityINIToDialog(sel)
				}
			}
			if ui.PrimaryButton(c, "新建身份").Clicked() {
				st.IdentityCreateModal = store.IdentityCreateModalState{
					Open:       true,
					MinLevel:   10,
					SetDefault: len(st.Identities) == 0,
				}
			}
		})

		if len(st.Identities) == 0 {
			renderEmptyIdentities(c, st, p)
			return
		}

		// Two-column split: left identity list, right property editor & security level upgrade
		ui.Row(c).Grow(1).MinHeight(0).Gap(18).AlignItems(ui.Stretch).Children(func() {
			// Left list
			ui.Scroll(c).Width(300).Shrink(0).MinHeight(0).Gap(8).Children(func() {
				for _, id := range st.Identities {
					renderIdentityListCard(c, st, p, id, false)
				}
			})

			// Right detail & upgrade panel
			sel, ok := selectedIdentity(st)
			if !ok {
				ui.Box(c).Grow(1)
				return
			}
			ui.Scroll(c).Grow(1).MinWidth(0).MinHeight(0).Gap(16).Children(func() {
				renderIdentityDetailCards(c, st, p, sel, false)
			})
		})
	})
}

func mobileIdentitiesView(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	if len(st.Identities) == 0 {
		st.MobileIdentityEditing = false
		ui.Column(c).Fill().MinHeight(0).Padding(14).Gap(12).Background(p.Base).Children(func() {
			renderEmptyIdentities(c, st, p)
		})
		return
	}

	if st.MobileIdentityEditing {
		sel, ok := selectedIdentity(st)
		if !ok {
			st.MobileIdentityEditing = false
		} else {
			ui.Scroll(c).Fill().MinHeight(0).Padding(14, 14, 18, 14).Gap(12).Background(p.Base).Children(func() {
				renderIdentityDetailCards(c, st, p, sel, true)
			})
			return
		}
	}

	// Phone master list screen
	ui.Column(c).Fill().MinHeight(0).Padding(14).Gap(12).Background(p.Base).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c, "新建身份").Grow(1).Height(36).Clicked() {
				st.IdentityCreateModal = store.IdentityCreateModalState{
					Open:       true,
					MinLevel:   10,
					SetDefault: len(st.Identities) == 0,
				}
			}
			if ui.Button(c, "导入 .ini").Grow(1).Height(36).Clicked() {
				st.ImportIdentityINIFromDialog()
			}
		})
		scanIdentityButton(c, st)

		ui.Scroll(c).Grow(1).MinHeight(0).Gap(10).Children(func() {
			for _, id := range st.Identities {
				renderIdentityListCard(c, st, p, id, true)
			}
		})
	})
}

func renderEmptyIdentities(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	ui.Column(c).Grow(1).Padding(20, 16).Center().Gap(10).Radius(12).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
		ui.Icon(c, theme.IconIdentity).Size(34, 34).TextColor(p.TextMuted)
		ui.Text(c, "还没有本地身份").FontSize(15).Bold().TextColor(p.Text)
		ui.Text(c, "新建一个身份，或导入已有的 .ini 身份文件").FontSize(13).TextColor(p.TextMuted).TextAlign(ui.Center)
		ui.Row(c).Wrap().Gap(10).Justify(ui.Center).Children(func() {
			if ui.PrimaryButton(c, "新建身份").Clicked() {
				st.IdentityCreateModal = store.IdentityCreateModalState{Open: true, MinLevel: 10, SetDefault: true}
			}
			if ui.Button(c, "导入 .ini").Clicked() {
				st.ImportIdentityINIFromDialog()
			}
		})
		scanIdentityButton(c, st)
	})
}

func scanIdentityButton(c *ui.Context, st *store.AppStore) {
	if st.ScanIdentityQR != nil && ui.Button(c, "扫码导入身份").Height(36).Disabled(st.IdentityQR != nil).Clicked() {
		st.StartIdentityScan()
	}
}

func renderIdentityListCard(c *ui.Context, st *store.AppStore, p *theme.Palette, id service.IdentityDTO, phone bool) {
	active := id.ID == st.SelectedIdentityID
	row := ui.Row(c.Key("id-"+id.ID)).Padding(12, 14).Gap(8).Radius(10).
		AlignItems(ui.Center).Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer)
	if active && !phone {
		row.Background(p.Elevated).Border(1.5, p.Accent)
	} else if row.Hovered() {
		row.Background(p.Hover)
	}
	if row.Clicked() {
		st.SelectIdentity(id.ID)
		if phone {
			st.MobileIdentityEditing = true
		}
	}
	row.Children(func() {
		ui.Column(c).Gap(6).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if id.IsDefault {
					ui.Icon(c, theme.IconStarFilled).Size(14, 14).TextColor(p.Away).Tooltip("默认身份").Shrink(0)
				}
				ui.Text(c, id.Name).FontSize(14).Bold().TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
				ui.Textf(c, "等级 %d", id.SecurityLevel).FontSize(11).FontWeight(600).FontFeatures("tnum").
					TextColor(p.Encrypted).Padding(2, 7).Radius(999).Background(p.EncryptedSoft).Shrink(0)
			})
			if id.DefaultNickname != "" {
				ui.Text(c, "默认昵称："+id.DefaultNickname).FontSize(12).TextColor(p.TextSecondary).SingleLine()
			}
			ui.Text(c, theme.ShortUID(id.UID)).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
		})
		if phone {
			ui.Icon(c, theme.IconChevronR).Size(16, 16).TextColor(p.TextMuted).Shrink(0)
		}
	})
}

func renderIdentityDetailCards(c *ui.Context, st *store.AppStore, p *theme.Palette, sel service.IdentityDTO, phone bool) {
	// Basic attributes card with unsaved-modification feedback
	dirty := strings.TrimSpace(st.IdentityEditName) != strings.TrimSpace(sel.Name) ||
		strings.TrimSpace(st.IdentityEditNick) != strings.TrimSpace(sel.DefaultNickname)
	formKey := store.IdentityFormKey(sel.ID)
	card := components.ApplyUnsavedBorder(
		ui.Column(c).Padding(18, 20).Gap(12).Radius(12).Background(p.Surface),
		p, dirty, c.Now(),
	)
	card.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "身份属性").FontSize(14.5).Bold().TextColor(p.Text).Grow(1).MinWidth(0)
			components.UnsavedStatusPill(c, st, formKey, dirty)
		})
		components.UnsavedAccentBar(c, st, formKey, dirty)
		cols := 2
		if phone {
			cols = 1
		}
		ui.Grid(c).Columns(cols).Gap(12).Children(func() {
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "身份名称").FontSize(12.5).TextColor(p.TextSecondary)
				ui.TextInput(c, &st.IdentityEditName).WidthPercent(100)
			})
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "默认昵称").FontSize(12.5).TextColor(p.TextSecondary)
				ui.TextInput(c, &st.IdentityEditNick).Placeholder("可选").WidthPercent(100)
			})
		})

		// UID copy bar
		ui.Column(c).Gap(4).Children(func() {
			ui.Text(c, "身份唯一标识").FontSize(12.5).TextColor(p.TextSecondary)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 10).Radius(8).Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
				ui.Text(c, sel.UID).FontSize(12).TextColor(p.TextSecondary).Grow(1).MinWidth(0).SingleLine().Selectable()
				if ui.Button(c, "复制").Height(26).Clicked() {
					c.WriteClipboard(sel.UID)
					st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
				}
			})
		})

		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if runtime.GOOS != "android" && ui.Button(c, "身份二维码").Height(32).Clicked() {
				st.IdentityQR = &store.IdentityQRState{Open: true, Account: sel}
			}
			if ui.PrimaryButton(c, "保存修改").Height(32).Clicked() {
				st.SaveSelectedIdentity()
			}
			if !sel.IsDefault {
				if ui.Button(c, "设为默认身份").Height(32).Clicked() {
					st.SetDefaultIdentity(sel.ID)
				}
			}
			if phone && (st.SaveFileDialog != nil || st.SaveDataDialog != nil) {
				if ui.Button(c, "导出 .ini").Height(32).Clicked() {
					st.ExportIdentityINIToDialog(sel)
				}
			}
			if !phone {
				ui.Spacer(c)
			}
			if ui.Button(c, "删除身份").Disabled(len(st.Identities) <= 1).Height(32).Clicked() {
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
			}
		})
	})

	// Security level upgrade card (async cancelable)
	settingsCard(c, p, "提升安全等级", func() {
		miningThis := st.Mining.Active && st.Mining.IdentityID == sel.ID
		curLevel := sel.SecurityLevel
		if miningThis && st.Mining.CurrentLevel > curLevel {
			curLevel = st.Mining.CurrentLevel
		}

		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Textf(c, "当前安全等级：%d", curLevel).FontSize(15).Bold().FontFeatures("tnum").TextColor(p.Text)
				ui.Text(c, "部分服务器要求更高的安全等级才允许进入。可随时停止，已提升的等级会自动保留。").
					FontSize(12.5).TextColor(p.TextMuted)
			})
		})

		minTarget := float64(curLevel + 1)
		if minTarget > 32 {
			minTarget = 32
		}
		if st.IdentityTargetLvl < minTarget {
			st.IdentityTargetLvl = minTarget
		}
		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).Children(func() {
				ui.Text(c, "目标等级").FontSize(13).TextColor(p.TextSecondary).Grow(1)
				ui.Textf(c, "%.0f", math.Round(st.IdentityTargetLvl)).FontSize(13.5).Bold().FontFeatures("tnum")
			})
			ui.Slider(c, &st.IdentityTargetLvl, minTarget, 32).Disabled(st.Mining.Active).WidthPercent(100)
		})
		if runtime.GOOS == "android" && st.IdentityTargetLvl >= 25 {
			ui.Text(c, "提示：在手机端提升至 25 级以上耗时较长且较耗电，建议从电脑端导出 .ini 身份文件直接导入。").
				FontSize(12).TextColor(p.Away).Padding(8, 10).Radius(8).Background(p.AwaySoft)
		}

		if miningThis {
			startLvl := sel.SecurityLevel
			span := max(1, st.Mining.TargetLevel-startLvl)
			prog := float64(st.Mining.CurrentLevel-startLvl) / float64(span)
			if prog <= 0 {
				prog = -1 // indeterminate animated progress bar until first level gained
			}
			ui.Progress(c, prog).WidthPercent(100)
			ui.Row(c).Wrap().Gap(10).Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Textf(c, "正在提升至等级 %d（当前已达到 %d，已耗时 %s）",
					st.Mining.TargetLevel, st.Mining.CurrentLevel, theme.FormatDurationShort(st.Mining.ElapsedMs)).
					FontSize(12.5).TextColor(p.TextSecondary).Grow(1).MinWidth(0)
				if ui.Button(c, "停止提升").Height(30).Clicked() {
					st.CancelIdentityUpgrade()
				}
			})
		} else {
			ui.Row(c).Wrap().Gap(10).Padding(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				target := int(math.Round(st.IdentityTargetLvl))
				disabled := st.Mining.Active || target <= curLevel
				if ui.PrimaryButton(c, fmt.Sprintf("开始提升至等级 %d", target)).Disabled(disabled).Height(34).Clicked() {
					st.StartIdentityUpgrade(sel, target)
				}
				if st.Mining.Active && !miningThis {
					ui.Text(c, "正在为另一个身份提升安全等级…").FontSize(12).TextColor(p.TextMuted)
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
