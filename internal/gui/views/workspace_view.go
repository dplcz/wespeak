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

func welcomeHubView(st *store.AppStore) {
	favs := ui.NewMemoFunc(func() []service.BookmarkDTO {
		return topBookmarks(st, 4)
	}, nil)

	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
	).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(28, 36), s.Gap(22)).Children(func() {
			// Hero intro
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text("开始语音频道通话").Style(s.FontSize(24), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				ui.Text("输入服务器地址快速进入，或从常用书签一键连接").Style(s.FontSize(13.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			})

			// 2-column responsive layout: Quick Connect card + Favorite Bookmarks 2x2 grid
			ui.Row().Style(s.Gap(20), s.Align(s.Start), s.Wrap(true)).Children(func() {
				// Left: Quick Connect card
				ui.Column().Style(
					s.Basis(380), s.Grow(1), s.MaxWidth(460), s.Padding(20), s.Gap(14), s.Radius(14),
					bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
					s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
				).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Icon(theme.IconBrand).Style(s.Width(18), s.Height(18), fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }))
						ui.Text("快速直连").Style(s.FontSize(16), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
					})
					components.QuickConnectFormBody(st)
				})

				// Right: Favorite Bookmarks 2x2 grid
				ui.Column().Style(s.Basis(380), s.Grow(1), s.Gap(12)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						ui.Text("常用书签").Style(s.FontSize(16), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.Grow(1))
						ui.Button("管理书签").Style(s.Height(28)).OnClick(func() {
							st.Navigate(store.PageBookmarks)
						})
					})

					ui.Show(func() bool { return len(favs.Get()) == 0 }, func() {
						ui.Column().Style(
							s.Height(220), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Radius(14),
							bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
							s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
						).Children(func() {
							ui.Icon(theme.IconBookmark).Style(s.Width(30), s.Height(30), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
							ui.Text("暂无常用书签").Style(s.FontSize(14), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
							ui.Text("添加常去的语音服务器，下次一步直达").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
							ui.Button("新建书签").OnClick(func() {
								st.OpenNewBookmarkModal()
								st.Bump()
							})
						})
					}, func() {
						ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(12)).Children(func() {
							ui.For(favs, func(bm service.BookmarkDTO) string { return bm.ID }, func(bm service.BookmarkDTO) {
								card := ui.Column().Key("fav-"+bm.ID).Style(
									s.Padding(14), s.Gap(8), s.Radius(12),
									bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
									s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.Accent.Alpha(0.6))),
								)
								card.OnClick(func() {
									st.ConnectBookmark(bm.ID)
								})
								card.Children(func() {
									ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
										ui.Box().Style(
											s.Width(28), s.Height(28), s.Radius(7),
											bgColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft }),
											s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
										).Children(func() {
											ui.Icon(theme.IconServer).Style(s.Width(14), s.Height(14), fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }))
										})
										ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Name })).Style(
											s.FontSize(14), s.FontWeight(s.Bold),
											fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
											s.Grow(1), s.SingleLine(true),
										)
									})
									ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Address })).Style(
										s.FontSize(12),
										fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
										s.SingleLine(true),
									)
									ui.Show(revBool(st, func() bool { return liveBookmark(st, bm).Nickname != "" }), func() {
										ui.Text(revStr(st, func() string { return "昵称：" + liveBookmark(st, bm).Nickname })).Style(
											s.FontSize(11.5),
											fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
											s.SingleLine(true),
										)
									})
									ui.Row().Style(s.Justify(s.End)).Children(func() {
										ui.Text("一键连接 →").Style(s.FontSize(12), s.FontWeight(600), fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }))
									})
								})
							})
						})
					})
				})
			})
		})

		// Bottom Microphone Ready Status Bar
		micLabel := revStr(st, func() string {
			micName := "系统默认麦克风"
			for _, d := range st.CaptureDevices {
				if (st.Settings.Audio.InputDevice == "" && d.IsDefault) || d.ID == st.Settings.Audio.InputDevice {
					micName = theme.DeviceDisplayName(d.Name, d.IsDefault)
					break
				}
			}
			return "麦克风就绪：" + micName
		})
		ui.Row().Style(
			s.Height(44), s.NoShrink(true), s.Padding(0, 24), s.Gap(10), s.Align(s.Center),
			bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
			bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
			s.BorderWidth(1, 0, 0, 0),
		).Children(func() {
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), bgColor(st, func(p *theme.Palette) s.Color { return p.Talking }), s.NoShrink(true))
			ui.Icon(theme.IconMic).Style(s.Width(14), s.Height(14), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.NoShrink(true))
			ui.Text(micLabel).Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.SingleLine(true))
			ui.Text("·").Style(fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			ui.Text(revStr(st, func() string { return theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode) })).Style(
				s.FontSize(12.5),
				fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
				s.SingleLine(true),
			)
			ui.Spacer()
			ui.Button("试麦与音频设置 →").Style(s.Height(28)).OnClick(func() {
				st.Navigate(store.PageAudio)
			})
		})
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
