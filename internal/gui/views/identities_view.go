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

type unsavedIndicatorKey struct {
	formKey  string
	dirty    bool
	savedSeq uint64
	resetGen uint64
}

func liveIdentity(st *store.AppStore, fallback service.IdentityDTO) service.IdentityDTO {
	if st.Revision != nil {
		st.Revision.Get()
	}
	for _, id := range st.Identities {
		if id.ID == fallback.ID {
			return id
		}
	}
	return fallback
}

// IdentitiesView renders the L2 Identity Manager page: multi-identity list, native .ini
// import/export, profile editing, and async cancelable security level upgrade.
func IdentitiesView(st *store.AppStore) {
	ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
		mobileIdentitiesView(st)
	}, func() {
		desktopIdentitiesView(st)
	})
}

func desktopIdentitiesView(st *store.AppStore) {
	ids := ui.NewMemoFunc(func() []service.IdentityDTO {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.Identities
	}, nil)

	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(22, 28), s.Gap(16),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
	).Children(func() {
		// Page header & top actions
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
				ui.Text("身份管理").Style(s.FontSize(22), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				ui.Text("管理本地语音身份、导入导出备份文件或提升身份安全等级").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			})
			ui.Button("导入 .ini").OnClick(func() {
				st.ImportIdentityINIFromDialog()
			})
			ui.Show(revBool(st, func() bool {
				_, ok := selectedIdentity(st)
				return ok && (st.SaveFileDialog != nil || st.SaveDataDialog != nil)
			}), func() {
				ui.Button("导出 .ini").OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						st.ExportIdentityINIToDialog(sel)
					}
				})
			})
			ui.PrimaryButton("新建身份").OnClick(func() {
				st.IdentityCreateModal = store.IdentityCreateModalState{
					Open:       true,
					MinLevel:   10,
					SetDefault: len(st.Identities) == 0,
				}
				st.Bump()
			})
		})

		ui.Show(func() bool { return len(ids.Get()) == 0 }, func() {
			renderEmptyIdentities(st)
		}, func() {
			// Two-column split: left identity list, right property editor & security level upgrade
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Gap(18), s.Align(s.Stretch)).Children(func() {
				// Left list
				ui.ScrollView().Style(s.Width(300), s.NoShrink(true), s.MinHeight(0), s.Gap(8)).Children(func() {
					ui.For(ids, func(id service.IdentityDTO) string { return id.ID }, func(id service.IdentityDTO) {
						renderIdentityListCard(st, id, false)
					})
				})

				// Right detail & upgrade panel (mounted once while an identity exists so TextInputs keep focus)
				ui.Show(revBool(st, func() bool {
					_, ok := selectedIdentity(st)
					return ok
				}), func() {
					ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(16)).Children(func() {
						renderIdentityDetailCards(st, false)
					})
				}, func() {
					ui.Box().Style(s.Grow(1))
				})
			})
		})
	})
}

func mobileIdentitiesView(st *store.AppStore) {
	ids := ui.NewMemoFunc(func() []service.IdentityDTO {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.Identities
	}, nil)

	ui.Show(func() bool { return len(ids.Get()) == 0 }, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(14), s.Gap(12),
			bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
		).Children(func() {
			renderEmptyIdentities(st)
		})
	}, func() {
		ui.Show(revBool(st, func() bool {
			if !st.MobileIdentityEditing {
				return false
			}
			_, ok := selectedIdentity(st)
			return ok
		}), func() {
			ui.ScrollView().Style(
				s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(14, 14, 18, 14), s.Gap(12),
				bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
			).Children(func() {
				renderIdentityDetailCards(st, true)
			})
		}, func() {
			// Phone master list screen
			ui.Column().Style(
				s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(14), s.Gap(12),
				bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
			).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.PrimaryButton("新建身份").Style(s.Grow(1), s.Height(36)).OnClick(func() {
						st.IdentityCreateModal = store.IdentityCreateModalState{
							Open:       true,
							MinLevel:   10,
							SetDefault: len(st.Identities) == 0,
						}
						st.Bump()
					})
					ui.Button("导入 .ini").Style(s.Grow(1), s.Height(36)).OnClick(func() {
						st.ImportIdentityINIFromDialog()
					})
				})
				scanIdentityButton(st)

				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(10)).Children(func() {
					ui.For(ids, func(id service.IdentityDTO) string { return id.ID }, func(id service.IdentityDTO) {
						renderIdentityListCard(st, id, true)
					})
				})
			})
		})
	})
}

func renderEmptyIdentities(st *store.AppStore) {
	ui.Column().Style(
		s.Grow(1), s.Padding(20, 16), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Radius(12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
	).Children(func() {
		ui.Icon(theme.IconIdentity).Style(s.Width(34), s.Height(34), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		ui.Text("还没有本地身份").Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
		ui.Text("新建一个身份，或导入已有的 .ini 身份文件").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.TextAlign(s.Center))
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Justify(s.Center)).Children(func() {
			ui.PrimaryButton("新建身份").OnClick(func() {
				st.IdentityCreateModal = store.IdentityCreateModalState{Open: true, MinLevel: 10, SetDefault: true}
				st.Bump()
			})
			ui.Button("导入 .ini").OnClick(func() {
				st.ImportIdentityINIFromDialog()
			})
		})
		scanIdentityButton(st)
	})
}

func scanIdentityButton(st *store.AppStore) {
	ui.Show(revBool(st, func() bool { return st.ScanIdentityQR != nil }), func() {
		ui.Button("扫码导入身份").Style(s.Height(36)).Disabled(revBool(st, func() bool {
			return st.IdentityQR != nil
		})).OnClick(func() {
			st.StartIdentityScan()
			st.Bump()
		})
	})
}

func renderIdentityListCard(st *store.AppStore, id service.IdentityDTO, phone bool) {
	active := revBool(st, func() bool {
		return !phone && id.ID == st.SelectedIdentityID
	})
	row := ui.Row().Key("id-"+id.ID).Style(
		s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Align(s.Center),
		s.Background(func() s.Color {
			p := pal(st)
			if active() {
				return p.Elevated
			}
			return p.Surface
		}),
		s.BorderWidth(func() float32 {
			if active() {
				return 1.5
			}
			return 1
		}),
		s.BorderColor(func() s.Color {
			p := pal(st)
			if active() {
				return p.Accent
			}
			return p.Border
		}),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	row.OnClick(func() {
		st.SelectIdentity(id.ID)
		if phone {
			st.MobileIdentityEditing = true
		}
		st.Bump()
	})
	row.Children(func() {
		ui.Column().Style(s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(revBool(st, func() bool { return liveIdentity(st, id).IsDefault }), func() {
					ui.Icon(theme.IconStarFilled).Style(s.Width(14), s.Height(14), fgColor(st, func(p *theme.Palette) s.Color { return p.Away }), s.NoShrink(true)).Tooltip("默认身份")
				})
				ui.Text(revStr(st, func() string { return liveIdentity(st, id).Name })).Style(
					s.FontSize(14), s.FontWeight(s.Bold),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				)
				ui.Text(revStr(st, func() string { return fmt.Sprintf("等级 %d", liveIdentity(st, id).SecurityLevel) })).Style(
					s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Encrypted }),
					s.Padding(2, 7), s.Radius(999),
					bgColor(st, func(p *theme.Palette) s.Color { return p.EncryptedSoft }),
					s.NoShrink(true),
				)
			})
			ui.Show(revBool(st, func() bool { return liveIdentity(st, id).DefaultNickname != "" }), func() {
				ui.Text(revStr(st, func() string { return "默认昵称：" + liveIdentity(st, id).DefaultNickname })).Style(
					s.FontSize(12),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
					s.SingleLine(true),
				)
			})
			ui.Text(revStr(st, func() string { return theme.ShortUID(liveIdentity(st, id).UID) })).Style(
				s.FontSize(11.5),
				fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
				s.SingleLine(true),
			)
		})
		if phone {
			ui.Icon(theme.IconChevronR).Style(s.Width(16), s.Height(16), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.NoShrink(true))
		}
	})
}

func renderIdentityDetailCards(st *store.AppStore, phone bool) {
	c := ui.Current()
	editNameSig := ui.NewSignal(st.IdentityEditName)
	editNickSig := ui.NewSignal(st.IdentityEditNick)
	syncSignal(st, editNameSig, func() string { return st.IdentityEditName })
	syncSignal(st, editNickSig, func() string { return st.IdentityEditNick })

	isDirty := func() bool {
		if st.Revision != nil {
			st.Revision.Get()
		}
		sel, ok := selectedIdentity(st)
		if !ok {
			return false
		}
		return strings.TrimSpace(editNameSig.Get()) != strings.TrimSpace(sel.Name) ||
			strings.TrimSpace(editNickSig.Get()) != strings.TrimSpace(sel.DefaultNickname)
	}

	// Basic attributes card with unsaved-modification feedback
	card := ui.Column().Style(
		s.Padding(18, 20), s.Gap(12), s.Radius(12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			return components.UnsavedBorderColor(pal(st), isDirty(), c.Now())
		}),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("身份属性").Style(s.FontSize(14.5), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.Grow(1), s.MinWidth(0))
			ui.DynamicOn(func() unsavedIndicatorKey {
				if st.Revision != nil {
					st.Revision.Get()
				}
				sel, _ := selectedIdentity(st)
				fk := store.IdentityFormKey(sel.ID)
				seq, _, resetGen, _ := st.FormSavedState(fk)
				return unsavedIndicatorKey{formKey: fk, dirty: isDirty(), savedSeq: seq, resetGen: resetGen}
			}, func(k unsavedIndicatorKey) {
				components.UnsavedStatusPill(st, k.formKey, k.dirty)
			})
		})
		ui.DynamicOn(func() unsavedIndicatorKey {
			if st.Revision != nil {
				st.Revision.Get()
			}
			sel, _ := selectedIdentity(st)
			fk := store.IdentityFormKey(sel.ID)
			seq, _, resetGen, _ := st.FormSavedState(fk)
			return unsavedIndicatorKey{formKey: fk, dirty: isDirty(), savedSeq: seq, resetGen: resetGen}
		}, func(k unsavedIndicatorKey) {
			components.UnsavedAccentBar(st, k.formKey, k.dirty)
		})

		cols := 2
		if phone {
			cols = 1
		}
		ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text("身份名称").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
				ui.TextInput(editNameSig).OnChange(func() {
					st.IdentityEditName = editNameSig.Peek()
					st.Bump()
				}).Style(s.Width(s.Percent(100)))
			})
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text("默认昵称").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
				ui.TextInput(editNickSig).Placeholder("可选").OnChange(func() {
					st.IdentityEditNick = editNickSig.Peek()
					st.Bump()
				}).Style(s.Width(s.Percent(100)))
			})
		})

		// UID copy bar
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text("身份唯一标识").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
			ui.Row().Style(
				s.Gap(8), s.Align(s.Center), s.Padding(8, 10), s.Radius(8),
				bgColor(st, func(p *theme.Palette) s.Color { return p.Elevated }),
				s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
			).Children(func() {
				ui.Text(revStr(st, func() string {
					sel, _ := selectedIdentity(st)
					return sel.UID
				})).Style(
					s.FontSize(12),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				).Selectable()
				ui.Button("复制").Style(s.Height(26)).OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						c.WriteClipboard(sel.UID)
						st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
					}
				})
			})
		})

		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			if runtime.GOOS != "android" {
				ui.Button("身份二维码").Style(s.Height(32)).OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						st.IdentityQR = &store.IdentityQRState{Open: true, Account: sel}
						st.Bump()
					}
				})
			}
			ui.PrimaryButton("保存修改").Style(s.Height(32)).OnClick(func() {
				st.IdentityEditName = editNameSig.Peek()
				st.IdentityEditNick = editNickSig.Peek()
				st.SaveSelectedIdentity()
				st.Bump()
			})
			ui.Show(revBool(st, func() bool {
				sel, ok := selectedIdentity(st)
				return ok && !sel.IsDefault
			}), func() {
				ui.Button("设为默认身份").Style(s.Height(32)).OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						st.SetDefaultIdentity(sel.ID)
					}
				})
			})
			ui.Show(revBool(st, func() bool {
				return phone && (st.SaveFileDialog != nil || st.SaveDataDialog != nil)
			}), func() {
				ui.Button("导出 .ini").Style(s.Height(32)).OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						st.ExportIdentityINIToDialog(sel)
					}
				})
			})
			if !phone {
				ui.Spacer()
			}
			ui.Button("删除身份").Disabled(revBool(st, func() bool {
				return len(st.Identities) <= 1
			})).Style(s.Height(32)).OnClick(func() {
				sel, ok := selectedIdentity(st)
				if !ok {
					return
				}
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
						st.Bump()
					},
				}
				st.Bump()
			})
		})
	})

	// Security level upgrade card (async cancelable)
	settingsCard(st, "提升安全等级", func() {
		miningThis := func() bool {
			if st.Revision != nil {
				st.Revision.Get()
			}
			sel, ok := selectedIdentity(st)
			return ok && st.Mining.Active && st.Mining.IdentityID == sel.ID
		}
		curLevel := func() int {
			if st.Revision != nil {
				st.Revision.Get()
			}
			sel, _ := selectedIdentity(st)
			lvl := sel.SecurityLevel
			if st.Mining.Active && st.Mining.IdentityID == sel.ID && st.Mining.CurrentLevel > lvl {
				lvl = st.Mining.CurrentLevel
			}
			return lvl
		}
		minTargetFn := func() float64 {
			m := float64(curLevel() + 1)
			if m > 32 {
				return 32
			}
			return m
		}

		initTarget := st.IdentityTargetLvl
		if initMin := ui.Untrack(minTargetFn); initTarget < initMin {
			initTarget = initMin
		}
		targetSig := ui.NewSignal(initTarget)
		syncSignal(st, targetSig, func() float64 {
			t := st.IdentityTargetLvl
			m := minTargetFn()
			if t < m {
				return m
			}
			return t
		})

		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("当前安全等级：%d", curLevel())
				}).Style(s.FontSize(15), s.FontWeight(s.Bold), s.FontFeatures("tnum"), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				ui.Text("部分服务器要求更高的安全等级才允许进入。可随时停止，已提升的等级会自动保留。").
					Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			})
		})

		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Row().Children(func() {
				ui.Text("目标等级").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%.0f", math.Round(targetSig.Get()))
				}).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			ui.DynamicOn(minTargetFn, func(minT float64) {
				ui.Slider(targetSig, minT, 32).Disabled(revBool(st, func() bool {
					return st.Mining.Active
				})).OnChange(func() {
					st.IdentityTargetLvl = targetSig.Peek()
					st.Bump()
				}).Style(s.Width(s.Percent(100)))
			})
		})

		if runtime.GOOS == "android" {
			ui.Show(func() bool { return targetSig.Get() >= 25 }, func() {
				ui.Text("提示：在手机端提升至 25 级以上耗时较长且较耗电，建议从电脑端导出 .ini 身份文件直接导入。").
					Style(
						s.FontSize(12),
						fgColor(st, func(p *theme.Palette) s.Color { return p.Away }),
						s.Padding(8, 10), s.Radius(8),
						bgColor(st, func(p *theme.Palette) s.Color { return p.AwaySoft }),
					)
			})
		}

		ui.Show(miningThis, func() {
			ui.ProgressBar(func() float64 {
				if st.Revision != nil {
					st.Revision.Get()
				}
				sel, _ := selectedIdentity(st)
				startLvl := sel.SecurityLevel
				span := max(1, st.Mining.TargetLevel-startLvl)
				prog := float64(st.Mining.CurrentLevel-startLvl) / float64(span)
				if prog <= 0 {
					return -1 // indeterminate animated progress bar until first level gained
				}
				return prog
			}).Style(s.Width(s.Percent(100)))
			ui.Row().Style(s.Wrap(true), s.Gap(10), s.Padding(4, 0, 0, 0), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text(revStr(st, func() string {
					return fmt.Sprintf("正在提升至等级 %d（当前已达到 %d，已耗时 %s）",
						st.Mining.TargetLevel, st.Mining.CurrentLevel, theme.FormatDurationShort(st.Mining.ElapsedMs))
				})).Style(
					s.FontSize(12.5),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
					s.Grow(1), s.MinWidth(0),
				)
				ui.Button("停止提升").Style(s.Height(30)).OnClick(func() {
					st.CancelIdentityUpgrade()
					st.Bump()
				})
			})
		}, func() {
			ui.Row().Style(s.Wrap(true), s.Gap(10), s.Padding(6, 0, 0, 0), s.Align(s.Center)).Children(func() {
				ui.PrimaryButton(func() string {
					return fmt.Sprintf("开始提升至等级 %d", int(math.Round(targetSig.Get())))
				}).Disabled(func() bool {
					if st.Revision != nil {
						st.Revision.Get()
					}
					target := int(math.Round(targetSig.Get()))
					return st.Mining.Active || target <= curLevel()
				}).Style(s.Height(34)).OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						st.IdentityTargetLvl = targetSig.Peek()
						st.StartIdentityUpgrade(sel, int(math.Round(targetSig.Peek())))
						st.Bump()
					}
				})
				ui.Show(func() bool {
					if st.Revision != nil {
						st.Revision.Get()
					}
					return st.Mining.Active && !miningThis()
				}, func() {
					ui.Text("正在为另一个身份提升安全等级…").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
				})
			})
		})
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
