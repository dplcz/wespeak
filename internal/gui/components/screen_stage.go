package components

import (
	"fmt"
	"image"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

func screenShareStripButton(st *store.AppStore) {
	ui.Show(func() bool {
		st.Revision.Get()
		return !st.PhoneMode && st.VLAN.Status.Enabled
	}, func() {
		ui.DynamicOn(func() bool {
			st.Revision.Get()
			return st.Screen.Status.Sharing
		}, func(sharing bool) {
			if sharing {
				ui.Button("停止共享").Style(s.Height(24)).OnClick(func() {
					st.StopScreenShare()
					st.Bump()
				})
				return
			}
			ui.Button("共享屏幕").Style(s.Height(24)).OnClick(func() {
				st.OpenScreenShareModal()
				st.Bump()
			})
		})
	})
}

func screenPathLabel(path string) string {
	if path == "p2p" {
		return "直连"
	}
	return "兼容通道"
}

func screenDecodeLabel(mode string) string {
	switch mode {
	case "hw":
		return "硬解"
	case "sw":
		return "软解"
	default:
		return "自动"
	}
}

func screenPresetLabel(p string) string {
	switch p {
	case "low":
		return "低"
	case "high":
		return "高"
	default:
		return "中"
	}
}

type screenStageMode struct {
	kind      int // 0=hidden, 1=remote banner, 2=local sharing bar, 3=watching stage
	ownerID   uint16
	collapsed bool
	popout    bool
	fitMode   string
	dark      bool
}

// ScreenShareStage renders the collapsible embedded screen-share stage or slim notification bars
// inside ChatStage (between VLANChannelStrip and chatTabBar).
func ScreenShareStage(st *store.AppStore) {
	ui.DynamicOn(func() screenStageMode {
		st.Revision.Get()
		if st.PhoneMode {
			return screenStageMode{}
		}
		sc := st.Screen.Status
		dark := st.PaletteTokens().Dark
		if sc.Watching {
			return screenStageMode{
				kind:      3,
				ownerID:   sc.WatchOwnerID,
				collapsed: st.Screen.StageCollapsed,
				popout:    st.Screen.PopoutOpen,
				fitMode:   st.Screen.FitMode,
				dark:      dark,
			}
		}
		if sc.Sharing {
			return screenStageMode{kind: 2, dark: dark}
		}
		if len(sc.RemoteShares) > 0 && st.VLAN.Status.Enabled {
			return screenStageMode{kind: 1, ownerID: sc.RemoteShares[0].ClientID, dark: dark}
		}
		return screenStageMode{}
	}, func(m screenStageMode) {
		switch m.kind {
		case 1:
			renderRemoteShareBanner(st, m.ownerID)
		case 2:
			renderLocalSharingBar(st)
		case 3:
			renderWatchingStage(st, m)
		}
	})
}

func renderRemoteShareBanner(st *store.AppStore, ownerID uint16) {
	ui.Row().Style(
		s.Padding(6, 14),
		s.Gap(8),
		s.Align(s.Center),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft })),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Text(func() string {
			st.Revision.Get()
			return st.RemoteShareOwnerName(ownerID) + " 正在共享屏幕"
		}).Style(
			s.FontSize(12),
			s.FontWeight(500),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
			s.Grow(1),
			s.SingleLine(true),
		)
		ui.PrimaryButton("观看").Style(s.Height(24)).OnClick(func() {
			st.StartScreenWatch(ownerID)
			st.Bump()
		})
	})
}

func renderLocalSharingBar(st *store.AppStore) {
	ui.Row().Style(
		s.Padding(6, 14),
		s.Gap(8),
		s.Align(s.Center),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })), s.NoShrink(true))
		ui.Text(func() string {
			st.Revision.Get()
			sc := st.Screen.Status
			if sc.ShareMinimized {
				return "共享窗口已最小化，恢复窗口后继续"
			}
			if sc.ViewerCount == 0 {
				return "正在共享屏幕 · 当前暂无观看者，已暂停发送"
			}
			return fmt.Sprintf("正在共享屏幕 · %d 人观看 · %s · %dp %d 帧", sc.ViewerCount, screenPathLabel(sc.SharePath), sc.ShareHeight, sc.ShareFPS)
		}).Style(
			s.FontSize(12),
			s.FontWeight(500),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
			s.Grow(1),
			s.MinWidth(0),
			s.SingleLine(true),
		)
		ui.DynamicOn(func() string {
			st.Revision.Get()
			return fmt.Sprintf("%s|%v", st.Screen.Status.SharePreset, st.PaletteTokens().Dark)
		}, func(_ string) {
			active := st.Screen.Status.SharePreset
			for _, preset := range []string{"low", "medium", "high"} {
				pKey := preset
				lbl := screenPresetLabel(pKey)
				if active == pKey {
					ui.PrimaryButton(lbl).Style(s.Height(22)).OnClick(func() {
						st.SetScreenPreset(pKey)
						st.Bump()
					})
				} else {
					ui.Button(lbl).Style(s.Height(22)).OnClick(func() {
						st.SetScreenPreset(pKey)
						st.Bump()
					})
				}
			}
		})
		ui.Button("停止共享").Style(s.Height(24)).OnClick(func() {
			st.StopScreenShare()
			st.Bump()
		})
	})
}

func renderWatchingStage(st *store.AppStore, m screenStageMode) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		renderWatchToolbar(st, m.ownerID, m.collapsed, m.popout, false)
		if m.collapsed {
			return
		}
		if m.popout {
			ui.Row().Style(s.Padding(10, 14), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Text("画面已在独立窗口中显示").Style(s.FontSize(12), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })))
				ui.Button("回到主窗口").Style(s.Height(24)).OnClick(func() {
					if st.CloseScreenPopout != nil {
						st.CloseScreenPopout()
					}
					st.Screen.PopoutOpen = false
					st.Bump()
				})
			})
			return
		}
		renderScreenCanvas(st, m.fitMode, 360)
	})
}

func renderWatchToolbar(st *store.AppStore, ownerID uint16, collapsed, popout, inPopoutWindow bool) {
	ui.Row().Style(
		s.Padding(6, 12),
		s.Gap(8),
		s.Align(s.Center),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Text(func() string {
			st.Revision.Get()
			return st.RemoteShareOwnerName(ownerID)
		}).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })), s.SingleLine(true))

		ui.Text(func() string {
			st.Revision.Get()
			return screenPathLabel(st.Screen.Status.WatchPath)
		}).Style(
			s.FontSize(11),
			s.FontWeight(500),
			s.Padding(1, 6),
			s.Radius(999),
			s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft })),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
			s.SingleLine(true),
		)

		ui.Text(func() string {
			st.Revision.Get()
			sc := st.Screen.Status
			res := ""
			if sc.WatchHeight > 0 {
				res = fmt.Sprintf("%dp · %d 帧", sc.WatchHeight, sc.WatchFPS)
			}
			active := ""
			if sc.DecodeActive != "" {
				active = "当前：" + screenDecodeLabel(sc.DecodeActive)
			}
			if res != "" && active != "" {
				return res + " · " + active
			}
			return res + active
		}).Style(s.FontSize(11.5), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })), s.Grow(1), s.MinWidth(0), s.SingleLine(true))

		// Decode mode selector: 自动 / 硬解 / 软解
		ui.DynamicOn(func() string {
			st.Revision.Get()
			return fmt.Sprintf("%s|%v", st.Screen.Status.DecodeMode, st.PaletteTokens().Dark)
		}, func(_ string) {
			active := st.Screen.Status.DecodeMode
			if active == "" {
				active = "auto"
			}
			for _, mode := range []string{"auto", "hw", "sw"} {
				mKey := mode
				lbl := screenDecodeLabel(mKey)
				if active == mKey {
					ui.PrimaryButton(lbl).Style(s.Height(22)).OnClick(func() {
						st.SetScreenDecodeMode(mKey)
						st.Bump()
					})
				} else {
					ui.Button(lbl).Style(s.Height(22)).OnClick(func() {
						st.SetScreenDecodeMode(mKey)
						st.Bump()
					})
				}
			}
		})

		fitLbl := "原始比例"
		if st.Screen.FitMode == "original" {
			fitLbl = "适应窗口"
		}
		ui.Button(fitLbl).Style(s.Height(22)).OnClick(func() {
			if st.Screen.FitMode == "original" {
				st.Screen.FitMode = "fit"
			} else {
				st.Screen.FitMode = "original"
			}
			st.Bump()
		})

		if !inPopoutWindow {
			if !popout && st.OpenScreenPopout != nil {
				ui.Button("独立窗口").Style(s.Height(22)).OnClick(func() {
					st.Screen.PopoutOpen = true
					st.OpenScreenPopout()
					st.Bump()
				})
			}
			colLbl := "收起"
			if collapsed {
				colLbl = "展开"
			}
			ui.Button(colLbl).Style(s.Height(22)).OnClick(func() {
				st.Screen.StageCollapsed = !st.Screen.StageCollapsed
				st.Bump()
			})
		}
		ui.Button("退出观看").Style(s.Height(22)).OnClick(func() {
			st.StopScreenWatch()
			st.Bump()
		})
	})
}

func renderScreenCanvas(st *store.AppStore, fitMode string, heightPx float32) {
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	hasFrame := ui.NewSignal(false)
	aspectSig := ui.NewSignal(float32(16.0 / 9.0))

	applyLatestFrame := func() {
		w, h, yStride, uvStride, yPlane, uvPlane, ok := st.AcquireScreenDisplayFrame()
		if !ok || w <= 0 || h <= 0 || uvStride <= 0 || uvStride%2 != 0 {
			return
		}
		if len(yPlane) < yStride*h || len(uvPlane) < uvStride*(h/2) {
			return
		}
		bmp.UpdateYUV(&ui.YUVImage{
			Format:    ui.NV12,
			Width:     w,
			Height:    h,
			Planes:    [3][]byte{yPlane, uvPlane, nil},
			Strides:   [3]int{yStride, uvStride, 0},
			Matrix:    ui.BT709,
			FullRange: false,
		})
		a := float32(w) / float32(h)
		if a != aspectSig.Peek() {
			aspectSig.Set(a)
		}
		if !hasFrame.Peek() {
			hasFrame.Set(true)
		}
	}
	applyLatestFrame()

	ui.Watch(func() uint64 {
		if st.Screen.FrameSeq == nil {
			return 0
		}
		return st.Screen.FrameSeq.Get()
	}, func(_, _ uint64) {
		applyLatestFrame()
	})

	box := ui.Box().Style(
		s.Width(s.Fill),
		s.Background(s.RGBA(12, 13, 16, 1)),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	if heightPx > 0 {
		box.Style(s.Height(heightPx))
	} else {
		box.Style(s.Grow(1), s.MinHeight(0))
	}

	box.Children(func() {
		ui.DynamicOn(func() string {
			st.Revision.Get()
			sc := st.Screen.Status
			if sc.DecodeMode == "hw" && sc.DecodeError != "" {
				return "err_hw"
			}
			if !hasFrame.Get() {
				return "waiting"
			}
			return "video"
		}, func(state string) {
			switch state {
			case "err_hw":
				ui.Column().Style(s.Gap(10), s.Align(s.Center), s.Padding(16)).Children(func() {
					ui.Text("当前设备无法使用硬解，可切换为软解继续观看").Style(s.FontSize(13), s.TextColor(s.RGBA(235, 238, 244, 1)))
					ui.PrimaryButton("切换为软解").Style(s.Height(28)).OnClick(func() {
						st.SetScreenDecodeMode("sw")
						st.Bump()
					})
				})
			case "waiting":
				ui.Text("等待画面中…").Style(s.FontSize(12.5), s.TextColor(s.RGBA(180, 186, 198, 1)))
			default:
				img := ui.Image(bmp)
				if fitMode == "original" {
					img.Style(s.MaxWidth(s.Percent(100)), s.MaxHeight(s.Percent(100)))
				} else {
					img.Style(
						s.MaxWidth(s.Percent(100)),
						s.MaxHeight(s.Percent(100)),
						s.Width(s.Fill),
						s.AspectRatio(func() float32 { return aspectSig.Get() }),
					)
				}
			}
		})
	})
}

// ScreenPopoutView renders the standalone watching window backed by mygo.NewWindow.
func ScreenPopoutView(st *store.AppStore) {
	c := ui.Current()
	c.SetTheme(st.PaletteTokens().UI)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(12, 13, 16, 1))).Children(func() {
		ui.DynamicOn(func() screenStageMode {
			st.Revision.Get()
			return screenStageMode{
				ownerID: st.Screen.Status.WatchOwnerID,
				fitMode: st.Screen.FitMode,
				dark:    st.PaletteTokens().Dark,
			}
		}, func(m screenStageMode) {
			renderWatchToolbar(st, m.ownerID, false, true, true)
			renderScreenCanvas(st, m.fitMode, 0)
		})
	})
}

func screenShareModal(st *store.AppStore) {
	open := overlaySyncBool(st, func() bool { return st.Screen.ModalOpen }, func(v bool) {
		st.Screen.ModalOpen = v
		st.Bump()
	})
	ui.Dialog(open, func(panel ui.Element) {
		modalBody(st, 480, 14, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("共享屏幕").Style(s.FontSize(16), s.FontWeight(s.Bold), s.Grow(1))
				ui.Button("刷新列表").Style(s.Height(24)).OnClick(func() {
					st.RefreshScreenSources()
					st.Bump()
				})
			})

			// Source tabs: 整个屏幕 / 应用窗口
			ui.DynamicOn(func() string {
				st.Revision.Get()
				return fmt.Sprintf("%s|%v", st.Screen.SourceTab, st.PaletteTokens().Dark)
			}, func(_ string) {
				activeTab := st.Screen.SourceTab
				if activeTab == "" {
					activeTab = "display"
				}
				ui.Row().Style(s.Gap(6)).Children(func() {
					for _, tab := range []struct {
						key   string
						label string
					}{
						{"display", "整个屏幕"},
						{"window", "应用窗口"},
					} {
						tKey := tab.key
						if activeTab == tKey {
							ui.PrimaryButton(tab.label).Style(s.Height(26)).OnClick(func() {
								st.Screen.SourceTab = tKey
								st.Bump()
							})
						} else {
							ui.Button(tab.label).Style(s.Height(26)).OnClick(func() {
								st.Screen.SourceTab = tKey
								st.Bump()
							})
						}
					}
				})
			})

			// Source list (scrollable so many open windows never overflow the dialog)
			ui.DynamicOn(func() string {
				st.Revision.Get()
				var b strings.Builder
				fmt.Fprintf(&b, "tab:%s|load:%v|sel:%d:%v|n:%d", st.Screen.SourceTab, st.Screen.LoadingSources, st.Screen.SelectedSourceID, st.Screen.SelectedIsWindow, len(st.Screen.Sources))
				return b.String()
			}, func(_ string) {
				isWinTab := st.Screen.SourceTab == "window"
				ui.ScrollView().Style(
					s.Width(s.Fill),
					s.Height(220),
					s.Padding(2),
					s.Radius(8),
					s.BorderWidth(1),
					s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(4)).Children(func() {
						if st.Screen.LoadingSources && len(st.Screen.Sources) == 0 {
							ui.Text("正在读取可共享列表…").Style(s.FontSize(12), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })))
							return
						}
						count := 0
						for _, src := range st.Screen.Sources {
							if src.IsWindow != isWinTab {
								continue
							}
							count++
							item := src
							selected := st.Screen.SelectedSourceID == item.ID && st.Screen.SelectedIsWindow == item.IsWindow
							label := item.Title
							if item.IsWindow && item.App != "" && !strings.Contains(label, item.App) {
								label = item.App + " — " + label
							} else if !item.IsWindow && item.Width > 0 && item.Height > 0 {
								label = fmt.Sprintf("%s（%d×%d）", label, item.Width, item.Height)
							}
							row := ui.ButtonBase().Style(
								s.Width(s.Fill),
								s.Padding(8, 10),
								s.Radius(6),
								s.Align(s.Center),
								s.BorderWidth(1),
								s.Cursor(s.CursorPointer),
							)
							if selected {
								row.Style(
									s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft })),
									s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
								)
							} else {
								row.Style(
									s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
									s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
								)
							}
							row.Children(func() {
								ui.Text(label).Style(s.FontSize(12.5), s.SingleLine(true), s.Grow(1))
							}).OnClick(func() {
								st.Screen.SelectedSourceID = item.ID
								st.Screen.SelectedIsWindow = item.IsWindow
								st.Bump()
							})
						}
						if count == 0 {
							ui.Text("未找到可选项，可点击「刷新列表」重试").Style(s.FontSize(12), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })))
						}
					})
				})
			})

			// Quality preset: 低 / 中 / 高
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text("画质预设").Style(s.FontSize(12), s.FontWeight(500), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })))
				ui.DynamicOn(func() string {
					st.Revision.Get()
					return fmt.Sprintf("%s|%v", st.Screen.Preset, st.PaletteTokens().Dark)
				}, func(_ string) {
					activePreset := st.Screen.Preset
					if activePreset == "" {
						activePreset = "medium"
					}
					ui.Row().Style(s.Gap(6)).Children(func() {
						for _, pKey := range []string{"low", "medium", "high"} {
							pk := pKey
							lbl := screenPresetLabel(pk)
							if activePreset == pk {
								ui.PrimaryButton(lbl).Style(s.Height(28), s.Grow(1)).OnClick(func() {
									st.Screen.Preset = pk
									st.Bump()
								})
							} else {
								ui.Button(lbl).Style(s.Height(28), s.Grow(1)).OnClick(func() {
									st.Screen.Preset = pk
									st.Bump()
								})
							}
						}
					})
				})
				ui.Show(func() bool {
					st.Revision.Get()
					if st.Screen.Preset != "high" {
						return false
					}
					if len(st.VLAN.Status.Peers) > 0 {
						allDirect := true
						for _, p := range st.VLAN.Status.Peers {
							if !isDirectPathMode(p.PathMode) {
								allDirect = false
								break
							}
						}
						if allDirect {
							return false
						}
					}
					return true
				}, func() {
					ui.Text("直连后解锁高画质").Style(s.FontSize(11.5), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })))
				})
			})

			hideCur := overlaySyncBool(st, func() bool { return st.Screen.HideCursor }, func(v bool) {
				st.Screen.HideCursor = v
				st.Bump()
			})
			ui.Checkbox(hideCur, "隐藏鼠标指针")

			ui.Show(func() bool {
				st.Revision.Get()
				return st.Screen.LastError != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					return st.Screen.LastError
				}).Style(s.FontSize(12), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })))
			})

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Style(s.Height(30)).OnClick(func() {
					st.Screen.ModalOpen = false
					st.Bump()
				})
				ui.PrimaryButton("开始共享").Style(s.Height(30)).Disabled(func() bool {
					st.Revision.Get()
					return st.Screen.Busy || len(st.Screen.Sources) == 0
				}).OnClick(func() {
					st.StartScreenShare()
					st.Bump()
				})
			})
		})
	})
}
