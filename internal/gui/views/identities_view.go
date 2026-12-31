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
	hasIDs := func() bool { return len(ids.Get()) > 0 }
	libraryPage(st, "身份管理", func() {
		ui.Show(hasIDs, func() {
			ui.Button("导入 .ini").OnClick(st.ImportIdentityINIFromDialog)
			ui.Show(revBool(st, func() bool { return st.SaveFileDialog != nil || st.SaveDataDialog != nil }), func() {
				ui.Button("导出 .ini").OnClick(func() {
					if sel, ok := selectedIdentity(st); ok {
						st.ExportIdentityINIToDialog(sel)
					}
				})
			})
			ui.Button("新建身份").OnClick(func() {
				st.IdentityCreateModal = store.IdentityCreateModalState{Open: true, MinLevel: 10}
				st.Bump()
			})
		})
	}, func() {
		ui.Show(hasIDs, func() {
			choice := ui.NewSignal(st.SelectedIdentityID)
			syncSignal(st, choice, func() string { return st.SelectedIdentityID })
			ui.Watch(choice.Get, func(id, _ string) {
				if id != "" && id != st.SelectedIdentityID {
					st.SelectIdentity(id)
					st.Bump()
				}
			})
			librarySplit(st, func() {
				ui.Text(func() string { return fmt.Sprintf("本地身份 (%d)", len(ids.Get())) }).Style(s.FontSize(theme.SizeMeta), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
				libraryList(ids, choice, func(id service.IdentityDTO) string { return id.ID }, func(id service.IdentityDTO) string { return id.Name }, func(id service.IdentityDTO, row ui.ListRow) {
					ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Padding(11, 10)).Children(func() {
						ui.Icon(theme.IconIdentity).Style(s.Width(18), s.Height(18), s.NoShrink(true), s.TextColor(s.Palette.TextMuted), s.When(row.Selected, s.TextColor(s.Palette.Accent)))
						ui.Column().Style(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(revStr(st, func() string { return liveIdentity(st, id).Name })).Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.SingleLine(true)).TooltipTruncated()
							ui.Text(revStr(st, func() string {
								item := liveIdentity(st, id)
								if item.DefaultNickname != "" {
									return item.DefaultNickname
								}
								return theme.ShortUID(item.UID)
							})).Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).TooltipTruncated()
						})
						ui.Show(revBool(st, func() bool { return liveIdentity(st, id).IsDefault }), func() {
							ui.Icon(theme.IconStarFilled).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.Accent)).Tooltip("默认身份")
						})
					})
				})
			}, func() { renderIdentityDetail(st, false) })
		}, func() { renderEmptyIdentities(st) })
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
				renderIdentityDetail(st, true)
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
						mobileIdentityRow(st, id)
					})
				})
			})
		})
	})
}

func renderEmptyIdentities(st *store.AppStore) {
	ui.Column().Style(
		s.Grow(1), s.Padding(20, 16), s.Align(s.Center), s.Justify(s.Center), s.Gap(10),
	).Children(func() {
		ui.Icon(theme.IconIdentity).Style(s.Width(34), s.Height(34), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		ui.Text("还没有本地身份").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
		ui.Text("新建一个身份，或导入已有的 .ini 身份文件").Style(s.FontSize(theme.SizeBody), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.TextAlign(s.Center))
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

func mobileIdentityRow(st *store.AppStore, id service.IdentityDTO) {
	row := ui.Row().Key("id-"+id.ID).Style(
		s.Padding(12, 14), s.Gap(8), s.Radius(8), s.Align(s.Center),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	row.OnClick(func() {
		st.SelectIdentity(id.ID)
		st.MobileIdentityEditing = true
		st.Bump()
	})
	row.Children(func() {
		ui.Column().Style(s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(revBool(st, func() bool { return liveIdentity(st, id).IsDefault }), func() {
					ui.Icon(theme.IconStarFilled).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent), s.NoShrink(true)).Tooltip("默认身份")
				})
				ui.Text(revStr(st, func() string { return liveIdentity(st, id).Name })).Style(
					s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				).TooltipTruncated()
				ui.Text(revStr(st, func() string { return fmt.Sprintf("等级 %d", liveIdentity(st, id).SecurityLevel) })).Style(
					s.FontSize(theme.SizeMeta), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Encrypted }),
					s.NoShrink(true),
				)
			})
			ui.Show(revBool(st, func() bool { return liveIdentity(st, id).DefaultNickname != "" }), func() {
				ui.Text(revStr(st, func() string { return "默认昵称：" + liveIdentity(st, id).DefaultNickname })).Style(
					s.FontSize(theme.SizeMeta),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
					s.SingleLine(true),
				).TooltipTruncated()
			})
			ui.Text(revStr(st, func() string { return theme.ShortUID(liveIdentity(st, id).UID) })).Style(
				s.FontSize(theme.SizeMeta),
				fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
				s.SingleLine(true),
			)
		})
		ui.Icon(theme.IconChevronR).Style(s.Width(16), s.Height(16), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.NoShrink(true))
	})
}

func renderIdentityDetail(st *store.AppStore, phone bool) {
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

	// Keep the editor mounted while the active selection and save indicators change.
	ui.Column().Style(s.Gap(14)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("身份属性").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.Grow(1), s.MinWidth(0))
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
				ui.Text("身份名称").Style(s.FontSize(theme.SizeMeta), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
				ui.TextInput(editNameSig).OnChange(func() {
					st.IdentityEditName = editNameSig.Peek()
					st.Bump()
				}).Style(s.Width(s.Percent(100)))
			})
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text("默认昵称").Style(s.FontSize(theme.SizeMeta), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
				ui.TextInput(editNickSig).Placeholder("可选").OnChange(func() {
					st.IdentityEditNick = editNickSig.Peek()
					st.Bump()
				}).Style(s.Width(s.Percent(100)))
			})
		})

		// UID copy bar
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text("身份唯一标识").Style(s.FontSize(theme.SizeMeta), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
			ui.Row().Style(
				s.Gap(8), s.Align(s.Center),
			).Children(func() {
				ui.Text(revStr(st, func() string {
					sel, _ := selectedIdentity(st)
					return sel.UID
				})).Style(
					s.FontSize(theme.SizeMeta),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				).Selectable().TooltipTruncated()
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
			})).Style(s.Height(32), s.TextColor(s.Palette.Danger)).OnClick(func() {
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

	ui.Divider()
	ui.Column().Style(s.Gap(12)).Children(func() {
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
			ui.Text("提升安全等级").Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold))
			ui.Text(func() string {
				return fmt.Sprintf("当前安全等级 %d", curLevel())
			}).Style(s.FontSize(theme.SizeMeta), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
		})
		ui.Text("部分服务器要求更高的安全等级。可随时停止，已提升的等级会自动保留。").
			Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted))

		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Row().Children(func() {
				ui.Text("目标等级").Style(s.FontSize(theme.SizeBody), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%.0f", math.Round(targetSig.Get()))
				}).Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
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
						s.FontSize(theme.SizeMeta),
						s.TextColor(s.Palette.Accent),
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
					s.FontSize(theme.SizeMeta),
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
				ui.Button(func() string {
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
					ui.Text("正在为另一个身份提升安全等级…").Style(s.FontSize(theme.SizeMeta), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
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
