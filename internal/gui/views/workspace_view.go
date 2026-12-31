package views

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

type workspaceModeKey struct {
	connected bool
	phone     bool
}

// WorkspaceView renders either the Disconnected Welcome / Quick-Start Hub or the Connected
// workspace (3-column adaptive desktop/tablet split or full-screen Channel/Chat tabs on phone).
func WorkspaceView(st *store.AppStore) {
	ui.DynamicOn(func() workspaceModeKey {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return workspaceModeKey{
			connected: st.IsSessionActive() || st.HasSelectedSession(),
			phone:     st.PhoneMode,
		}
	}, func(k workspaceModeKey) {
		if !k.connected {
			if k.phone {
				mobileWelcomeHubView(st)
				return
			}
			welcomeHubView(st)
			return
		}
		if k.phone {
			mobileConnectedWorkspaceView(st)
			return
		}
		connectedWorkspaceView(st)
	})
}

func topBookmarks(st *store.AppStore, limit int) []service.BookmarkDTO {
	if st.Revision != nil {
		st.Revision.Get()
	}
	n := min(limit, len(st.Bookmarks))
	return st.Bookmarks[:n]
}

func liveBookmark(st *store.AppStore, fallback service.BookmarkDTO) service.BookmarkDTO {
	if st.Revision != nil {
		st.Revision.Get()
	}
	for _, b := range st.Bookmarks {
		if b.ID == fallback.ID {
			return b
		}
	}
	return fallback
}

func mobileWelcomeHubView(st *store.AppStore) {
	favs := ui.NewMemoFunc(func() []service.BookmarkDTO {
		return topBookmarks(st, 4)
	}, nil)

	ui.ScrollView().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
		s.Padding(14, 14, 18, 14), s.Gap(14),
	).Children(func() {
		// Compact hero intro
		ui.Column().Style(s.Gap(3)).Children(func() {
			ui.Text("开始语音频道通话").Style(s.FontSize(19), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
			ui.Text("输入服务器地址快速进入，或从常用书签一键连接").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		})

		// Full-width Quick Connect card
		ui.Column().Style(
			s.Width(s.Percent(100)), s.Padding(14), s.Gap(12), s.Radius(12),
			bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
			s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
		).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconBrand).Style(s.Width(17), s.Height(17), fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }))
				ui.Text("快速直连").Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
			})
			components.QuickConnectFormBody(st)
		})

		// Favorite Bookmarks section (single-column cards)
		ui.Column().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Text("常用书签").Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.Grow(1))
				ui.Button("管理书签").Style(s.Height(30)).OnClick(func() {
					st.Navigate(store.PageBookmarks)
				})
			})

			ui.Show(func() bool { return len(favs.Get()) == 0 }, func() {
				ui.Column().Style(
					s.Width(s.Percent(100)), s.Padding(20, 14), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Radius(12),
					bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
					s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
				).Children(func() {
					ui.Icon(theme.IconBookmark).Style(s.Width(26), s.Height(26), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
					ui.Text("暂无常用书签").Style(s.FontSize(14), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
					ui.Text("添加常去的语音服务器，下次一步直达").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.TextAlign(s.Center))
					ui.Button("新建书签").Style(s.Height(34)).OnClick(func() {
						st.OpenNewBookmarkModal()
						st.Bump()
					})
				})
			}, func() {
				ui.For(favs, func(bm service.BookmarkDTO) string { return bm.ID }, func(bm service.BookmarkDTO) {
					card := ui.Row().Key("mob-fav-"+bm.ID).Style(
						s.Width(s.Percent(100)), s.Padding(12, 14), s.Gap(10), s.Radius(12), s.Align(s.Center),
						bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
						s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.Accent.Alpha(0.6))),
					)
					card.OnClick(func() {
						st.ConnectBookmark(bm.ID)
					})
					card.Children(func() {
						ui.Box().Style(
							s.Width(34), s.Height(34), s.Radius(8),
							bgColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft }),
							s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						).Children(func() {
							ui.Icon(theme.IconServer).Style(s.Width(16), s.Height(16), fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }))
						})
						ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Name })).Style(
								s.FontSize(14), s.FontWeight(s.Bold),
								fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
								s.SingleLine(true),
							)
							ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Address })).Style(
								s.FontSize(12),
								fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
								s.SingleLine(true),
							)
						})
						ui.Text("连接 →").Style(
							s.FontSize(12.5), s.FontWeight(600),
							fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }),
							s.NoShrink(true), s.SingleLine(true),
						)
					})
				})
			})
		})

		// Compact Audio Ready card (no single-row truncation on narrow screens)
		audioCard := ui.Row().Style(
			s.Width(s.Percent(100)), s.Padding(12, 14), s.Gap(10), s.Radius(12), s.Align(s.Center),
			bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
			s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
		)
		audioCard.OnClick(func() {
			st.Navigate(store.PageAudio)
		})
		audioCard.Children(func() {
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), bgColor(st, func(p *theme.Palette) s.Color { return p.Talking }), s.NoShrink(true))
			ui.Icon(theme.IconMic).Style(s.Width(16), s.Height(16), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.NoShrink(true))
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text("音频与试麦设置").Style(s.FontSize(13.5), s.FontWeight(600), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.SingleLine(true))
				ui.Text(revStr(st, func() string { return theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode) })).Style(
					s.FontSize(11.5),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					s.SingleLine(true),
				)
			})
			ui.Icon(theme.IconChevronR).Style(s.Width(16), s.Height(16), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.NoShrink(true))
		})
	})
}

func mobileConnectedWorkspaceView(st *store.AppStore) {
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
	).Children(func() {
		// Full-width Channel / Chat mode switcher bar
		ui.Row().Style(
			s.Height(42), s.NoShrink(true), s.Padding(5, 12), s.Gap(8), s.Align(s.Center),
			bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
			bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
			s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			renderMobileWorkspacePill(st, "mob-ws-ch", theme.IconChannel, "频道",
				func() int { return 0 },
				revBool(st, func() bool { return st.MobileWorkspaceTab == store.MobileTabChannels }),
				func() {
					st.MobileWorkspaceTab = store.MobileTabChannels
					st.Bump()
				})
			renderMobileWorkspacePill(st, "mob-ws-chat", theme.IconChat, "聊天",
				func() int {
					if st.Revision != nil {
						st.Revision.Get()
					}
					return st.TotalUnreadMessages()
				},
				revBool(st, func() bool { return st.MobileWorkspaceTab == store.MobileTabChat }),
				func() {
					st.MobileWorkspaceTab = store.MobileTabChat
					st.Bump()
				})
		})

		// Active full-width pane
		ui.Box().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(revBool(st, func() bool { return st.MobileWorkspaceTab == store.MobileTabChat }), func() {
				components.ChatStage(st)
			}, func() {
				components.ChannelTreePane(st)
			})
		})
	})
}

func renderMobileWorkspacePill(st *store.AppStore, key string, icon *ui.SVG, label string, badgeCount func() int, active func() bool, onClick func()) {
	fg := func() s.Color {
		p := pal(st)
		if active() {
			return p.Accent
		}
		return p.TextSecondary
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Grow(1), s.Basis(0), s.Height(32), s.Radius(8), s.Gap(6), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.BorderWidth(1),
		s.Background(func() s.Color {
			p := pal(st)
			if active() {
				return p.AccentSoft
			}
			return p.Elevated
		}),
		s.BorderColor(func() s.Color {
			p := pal(st)
			if active() {
				return p.Accent.Alpha(0.45)
			}
			return p.BorderSubtle
		}),
	).Label(label)
	btn.Children(func() {
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(fg), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true))
		ui.Show(func() bool { return badgeCount() > 0 }, func() {
			ui.Text(func() string {
				n := badgeCount()
				if n > 99 {
					return "99+"
				}
				return fmt.Sprintf("%d", n)
			}).Style(
				s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)),
				s.Padding(1, 5), s.Radius(999),
				bgColor(st, func(p *theme.Palette) s.Color { return p.Danger }),
				s.SingleLine(true),
			)
		})
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

// Keep the saved servers in the same column as the channel tree that
// replaces them. The form has independent scrolling for advanced options.
func welcomeHubView(st *store.AppStore) {
	size := ui.Current().Size()
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		connectionLibrary(st)
		ui.ScrollView().Style(
			s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				sz := size.Get()
				top := min(float32(172), max(float32(24), (sz.Height-540)*0.4))
				side := min(float32(48), max(float32(18), (sz.Width-660)*0.12))
				return s.Padding(top, side, 28, side)
			}),
		).Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.MaxWidth(472), s.Gap(22)).Children(func() {
				ui.Text("连接服务器").Style(s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold))
				components.QuickConnectFormBody(st)
				ui.Divider()
				connectionAudio(st)
			})
		})
	})
}

func connectionLibrary(st *store.AppStore) {
	query := ui.NewSignal("")
	items := ui.NewMemoFunc(func() []service.BookmarkDTO {
		st.Revision.Get()
		return filterBookmarks(st.Bookmarks, query.Get())
	}, nil)
	empty := revBool(st, func() bool { return len(st.Bookmarks) == 0 })
	size := ui.Current().Size()
	ui.Column().Style(
		s.Width(func() s.Length { return s.Px(min(float32(320), max(float32(212), size.Get().Width*0.25))) }),
		s.NoShrink(true), s.MinHeight(0), s.Padding(0, 12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }), s.BorderWidth(0, 1, 0, 0),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Height(56), s.Padding(0, 2, 0, 8), s.NoShrink(true)).Children(func() {
			ui.Text("常用书签").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.Grow(1))
			ui.Show(func() bool { return !empty() }, func() {
				ui.ButtonBase().Label("新建书签").Tooltip("新建书签").Style(
					s.Width(30), s.Height(30), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), theme.ControlFeedback,
				).OnClick(func() { newBookmark(st) }).Children(func() {
					ui.Icon(theme.IconPlus).Style(s.Width(18), s.Height(18), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
		ui.Show(empty, func() {
			ui.Column().Style(s.Padding(12, 8), s.Gap(12), s.Align(s.Start)).Children(func() {
				ui.Text("将常用服务器存为书签，下次点击即可连接。").Style(
					s.FontSize(theme.SizeBody), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(240),
				)
				ui.Button("新建书签").OnClick(func() { newBookmark(st) })
			})
		}, func() {
			ui.SearchField(query).Placeholder("查找书签").Style(s.Width(s.Fill), s.Height(34), s.Margin(0, 0, 10, 0))
			ui.Show(func() bool { return len(items.Get()) == 0 }, func() {
				ui.Text("没有匹配的书签").Style(s.TextColor(s.Palette.TextMuted), s.Padding(12, 8))
			})
			ui.List(items, func(b service.BookmarkDTO) string { return b.ID }, func(b service.BookmarkDTO, _ ui.ListRow) {
				ui.ButtonBase().Label("连接 "+b.Name).Style(
					s.Width(s.Fill), s.Height(60), s.Align(s.Center), s.Padding(0, 10), s.Gap(12),
					s.Radius(7), theme.ControlFeedback,
				).OnClick(func() { st.ConnectBookmark(b.ID); st.Bump() }).Children(func() {
					ui.Icon(theme.IconServer).Style(s.Width(19), s.Height(19), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(b.Name).Style(s.SingleLine(true), s.FontWeight(s.Semibold), s.FontSize(theme.SizeBody)).TooltipTruncated()
						ui.Text(b.Address).Style(s.SingleLine(true), s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted)).TooltipTruncated()
					})
					ui.Icon(theme.IconChevronR).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
				})
			}).RowStyle(s.Of(s.Padding(0))).RowHeight(60).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			ui.Divider()
			ui.ButtonBase().Style(
				s.Height(40), s.Margin(8, 0), s.Padding(0, 10), s.Gap(10), s.Radius(6),
				s.NoShrink(true), s.Align(s.Center), theme.ControlFeedback,
			).OnClick(func() { st.Navigate(store.PageBookmarks) }).Children(func() {
				ui.Icon(theme.IconBookmark).Style(s.Width(17), s.Height(17))
				ui.Text("管理书签").Style(s.FontSize(theme.SizeBody))
			})
		})
	})
}

// Device names describe the selected routing, not whether a microphone is open.
func connectionAudio(st *store.AppStore) {
	micName := revStr(st, func() string {
		id := st.Settings.Audio.InputDevice
		for _, d := range st.CaptureDevices {
			if id == d.ID || (id == "" && d.IsDefault) {
				return theme.DeviceDisplayName(d.Name, d.IsDefault)
			}
		}
		if id != "" {
			return "找不到所选麦克风"
		}
		return "系统默认麦克风"
	})
	ui.ButtonBase().Label("试麦与音频设置").Style(
		s.Align(s.Center), s.Gap(12), s.Padding(10, 8), s.Radius(7), theme.ControlFeedback,
	).OnClick(func() { st.Navigate(store.PageAudio) }).Children(func() {
		ui.Icon(theme.IconMic).Style(s.Width(20), s.Height(20), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(micName).Style(s.FontSize(theme.SizeBody), s.SingleLine(true)).TooltipTruncated()
			ui.Text(revStr(st, func() string { return theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode) })).Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).TooltipTruncated()
		})
		ui.Text("试麦与音频设置").Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.Accent), s.SingleLine(true))
		ui.Icon(theme.IconChevronR).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(s.Palette.Accent))
	})
}

func connectedWorkspaceView(st *store.AppStore) {
	leftW := st.Prefs.LeftSplitWidth
	if leftW < 230 {
		leftW = 284
	}
	leftSig := ui.NewSignal(leftW)
	ui.Watch(leftSig.Get, func(w, prev float32) {
		if prev == 0 || w == st.Prefs.LeftSplitWidth {
			return
		}
		st.Prefs.LeftSplitWidth = w
		st.SavePrefs()
	})

	rightW := st.Prefs.RightInspectorWidth
	if rightW < 250 {
		rightW = 296
	}
	rightSig := ui.NewSignal(rightW)
	ui.Watch(rightSig.Get, func(w, prev float32) {
		if prev == 0 || w == st.Prefs.RightInspectorWidth {
			return
		}
		st.Prefs.RightInspectorWidth = w
		st.SavePrefs()
	})

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Primary horizontal split: Left Channel Tree + (Center Chat + collapsible Right Inspector).
		// Using .Collapsed keeps ChatStage mounted when Inspector toggles or window resizes across compactBreakpoint.
		ui.Split(leftSig, func() {
			components.ChannelTreePane(st)
		}, func() {
			ui.Split(rightSig, func() {
				components.ChatStage(st)
			}, func() {
				components.InspectorPane(st)
			}).Second().Reset(296).Collapsed(revBool(st, func() bool {
				return !(st.Prefs.InspectorOpen && !st.CompactMode)
			})).Style(s.Width(s.Fill), s.Height(s.Fill))
		}).Reset(284).Style(s.Width(s.Fill), s.Height(s.Fill))

		// Compact window (< 1120px): slide-over inspector drawer when opened
		ui.Show(revBool(st, func() bool { return st.CompactMode && st.Prefs.InspectorOpen }), func() {
			backdrop := ui.Box().Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(0, 0, 0, 0.35)))
			backdrop.OnClick(func() {
				st.Prefs.InspectorOpen = false
				st.SavePrefs()
				st.Bump()
			})
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Width(300),
				s.Shadow(s.BoxShadow{X: -4, Y: 0, Blur: 20, Spread: 0, Color: s.RGBA(0, 0, 0, 0.3)}),
				bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
			).Children(func() {
				components.InspectorPane(st)
			})
		})
	})
}
