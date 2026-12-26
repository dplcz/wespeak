package components

import (
	"fmt"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

const mobileKeyboardInsetThreshold = 120

// MobileTopBar renders a compact touch-friendly header for narrow phone viewports
// (< 640dp), replacing the desktop TitleBar without window-drag chrome or Ctrl+K badges.
func MobileTopBar(st *store.AppStore) {
	ui.Column().Style(s.NoShrink(true), s.Width(s.Fill)).Children(func() {
		ui.Dynamic(func() {
			if st.Revision != nil {
				st.Revision.Get()
			}
			renderMobileTopBarRow(st, st.PaletteTokens())
		})
		ui.Show(func() bool {
			if st.Revision != nil {
				st.Revision.Get()
			}
			return st.ActivePage == store.PageWorkspace && st.IsSessionActive() && st.HasAudioRoutes()
		}, func() {
			MobileAudioRouteBar(st)
		})
	})
}

func renderMobileTopBarRow(st *store.AppStore, p *theme.Palette) {
	bar := ui.Row().Style(
		s.Height(48),
		s.NoShrink(true),
		s.Padding(0, 10, 0, 12),
		s.Gap(8),
		s.Align(s.Center),
		s.Background(p.Rail),
		s.BorderColor(p.BorderSubtle),
		s.BorderWidth(0, 0, 1, 0),
	)

	bar.Children(func() {
		// Subpage: Audio settings (with back button to caller page)
		if st.ActivePage == store.PageAudio {
			mobileBackButton(p, "返回", func() {
				ret := st.MobileAudioReturnPage
				if ret == "" || ret == store.PageAudio {
					ret = store.PageSettings
				}
				st.Navigate(ret)
			})
			ui.Text("音频设置").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true))
			if runtime.GOOS != "android" {
				mobileIconButton(p, "mob-audio-refresh", theme.IconRefresh, "刷新设备", false, func() {
					st.RefreshDevices()
					st.RefreshBluetoothAudio()
					st.Bump()
				})
			}
			return
		}

		// Subpage: Identity detail editing on phone
		if st.ActivePage == store.PageIdentities && st.MobileIdentityEditing {
			mobileBackButton(p, "返回身份列表", func() {
				st.MobileIdentityEditing = false
				st.Bump()
			})
			title := "身份详情"
			for _, id := range st.Identities {
				if id.ID == st.SelectedIdentityID {
					title = id.Name
					break
				}
			}
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true))
			return
		}

		// Connected (or retained session) Workspace header
		if st.ActivePage == store.PageWorkspace && (st.IsSessionActive() || st.HasSelectedSession()) {
			sess := st.Session()
			tabs := st.SessionTabs()
			isConnected := sess.State == service.ConnectionStateConnected
			dotColor := p.IdleDot
			switch {
			case isConnected:
				dotColor = p.Talking
			case sess.Connecting || sess.State == service.ConnectionStateConnecting || sess.State == service.ConnectionStateReconnecting:
				dotColor = p.Away
			}

			ui.ButtonBase().Key("mob-srv-switch").Style(
				s.Height(34),
				s.Grow(1),
				s.MinWidth(0),
				s.Padding(0, 10),
				s.Gap(6),
				s.Radius(8),
				s.Align(s.Center),
				s.Background(p.Surface),
				s.BorderWidth(1),
				s.BorderColor(p.BorderSubtle),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(p.Hover)),
			).Label("切换服务器").Children(func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
				ui.Text(sess.DisplayTitle()).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				if len(tabs) > 1 {
					ui.Textf("%d", len(tabs)).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(p.Accent), s.Padding(1, 5), s.Radius(999), s.Background(p.AccentSoft), s.NoShrink(true))
				}
				ui.Icon(theme.IconChevronD).Style(s.Width(13), s.Height(13), s.TextColor(p.TextMuted), s.NoShrink(true))
			}).OnClick(func() {
				st.MobileSessionSheetOpen = true
				st.Bump()
			})

			// Compact live latency pill -> Network Sheet
			pingMs := sess.Server.PingMs
			if sess.LatestStats != nil && sess.LatestStats.Local.PingMs > 0 {
				pingMs = sess.LatestStats.Local.PingMs
			}
			loss := 0.0
			if sess.LatestStats != nil {
				loss = max(sess.LatestStats.Local.PingLossRate, sess.LatestStats.VoiceRX.PacketLossRate)
			}
			netDot := p.Talking
			if !st.IsConnected() {
				netDot = p.IdleDot
			} else if pingMs >= 180 || loss >= 0.05 {
				netDot = p.Danger
			} else if pingMs >= 90 || loss >= 0.015 {
				netDot = p.Away
			}
			ui.ButtonBase().Key("mob-net-pill").Style(
				s.Height(32),
				s.Padding(0, 8),
				s.Gap(5),
				s.Radius(999),
				s.Background(p.Surface),
				s.BorderWidth(1),
				s.BorderColor(p.Border),
				s.Align(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(p.Hover)),
			).Label("连接状态").Children(func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(netDot), s.NoShrink(true))
				ui.Text(theme.FormatLatency(pingMs)).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
			}).OnClick(func() {
				st.NetPopoverOpen = !st.NetPopoverOpen
				if st.NetPopoverOpen && st.IsConnected() {
					st.RefreshConnectionStats()
				}
				st.Bump()
			})

			OfflineInboxButton(st)
			mobileIconButton(p, "mob-search", theme.IconSearch, "快捷搜索", false, func() {
				st.Palette.Open.Set(true)
			})
			mobileIconButton(p, "mob-inspector", theme.IconPanel, "查看详情", st.MobileInspectorOpen, func() {
				st.MobileInspectorOpen = !st.MobileInspectorOpen
				st.Bump()
			})
			return
		}

		// Top-level disconnected / primary pages
		title := "WeSpeak"
		switch st.ActivePage {
		case store.PageBookmarks:
			title = "服务器书签"
		case store.PageIdentities:
			title = "身份管理"
		case store.PageSettings:
			title = "通用设置"
		}

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			if st.ActivePage == store.PageWorkspace {
				ui.Box().Style(s.Width(26), s.Height(26), s.Radius(7), s.Background(p.AccentSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Icon(theme.IconBrand).Style(s.Width(15), s.Height(15), s.TextColor(p.Accent))
				})
			}
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
		})

		if st.ActivePage == store.PageBookmarks {
			mobileIconButton(p, "mob-add-bm", theme.IconPlus, "新建书签", false, func() {
				st.OpenNewBookmarkModal()
				st.Bump()
			})
		} else if st.ActivePage == store.PageWorkspace {
			mobileIconButton(p, "mob-quick-conn", theme.IconPlus, "快速连接", false, func() {
				st.QuickConnectModalOpen = true
				st.Bump()
			})
		}
		mobileIconButton(p, "mob-search-top", theme.IconSearch, "快捷搜索", false, func() {
			st.Palette.Open.Set(true)
		})
	})
}

type mobileTabItem struct {
	page  store.Page
	label string
	icon  *ui.SVG
}

var mobileBottomTabs = []mobileTabItem{
	{page: store.PageWorkspace, label: "通话", icon: theme.IconVoice},
	{page: store.PageBookmarks, label: "书签", icon: theme.IconBookmark},
	{page: store.PageIdentities, label: "身份", icon: theme.IconIdentity},
	{page: store.PageSettings, label: "设置", icon: theme.IconSettings},
}

// MobileBottomNav renders the 4-tab bottom navigation bar on phone viewports.
// It automatically hides while the soft keyboard is visible so inputs sit directly above it.
func MobileBottomNav(st *store.AppStore) {
	c := ui.Current()
	safeArea := c.SafeArea()
	ui.Show(func() bool {
		return safeArea.Get().Bottom <= mobileKeyboardInsetThreshold
	}, func() {
		ui.Row().Style(
			s.Height(58),
			s.NoShrink(true),
			s.Width(s.Fill),
			s.Padding(4, 6),
			s.Gap(2),
			s.Align(s.Center),
			s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Rail }),
			s.BorderColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().BorderSubtle }),
			s.BorderWidth(1, 0, 0, 0),
		).Role(ui.RoleTabList).Children(func() {
			for _, tab := range mobileBottomTabs {
				isActive := func() bool {
					if st.Revision != nil {
						st.Revision.Get()
					}
					return st.ActivePage == tab.page || (tab.page == store.PageSettings && st.ActivePage == store.PageAudio)
				}
				fgColor := func() s.Color {
					if st.Revision != nil {
						st.Revision.Get()
					}
					p := st.PaletteTokens()
					if isActive() {
						return p.Accent
					}
					return p.TextMuted
				}
				btn := ui.Column().Key("mob-tab-"+string(tab.page)).Style(
					s.Grow(1),
					s.Basis(0),
					s.Height(50),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(2),
					s.Radius(10),
					s.Cursor(s.CursorPointer),
				).Role(ui.RoleTab).Label(tab.label).Checked(isActive)
				btn.Children(func() {
					ui.Box().Style(
						s.Width(48),
						s.Height(26),
						s.Radius(13),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(func() s.Color {
							if st.Revision != nil {
								st.Revision.Get()
							}
							if isActive() {
								return st.PaletteTokens().AccentSoft
							}
							return s.Transparent
						}),
					).Children(func() {
						ui.Icon(tab.icon).Style(s.Width(19), s.Height(19), s.TextColor(fgColor))
						if tab.page == store.PageWorkspace {
							ui.Show(func() bool {
								if st.Revision != nil {
									st.Revision.Get()
								}
								return st.IsConnected()
							}, func() {
								ui.Box().Style(
									s.Position(s.Absolute),
									s.Right(8),
									s.Bottom(2),
									s.Width(8),
									s.Height(8),
									s.Radius(4),
									s.Background(func() s.Color {
										if st.Revision != nil {
											st.Revision.Get()
										}
										p := st.PaletteTokens()
										if st.Voice.OutputMuted || st.Voice.InputMuted {
											return p.Danger
										}
										return p.Talking
									}),
									s.BorderWidth(1.5),
									s.BorderColor(func() s.Color {
										if st.Revision != nil {
											st.Revision.Get()
										}
										return st.PaletteTokens().Rail
									}),
								)
							})
							ui.Show(func() bool {
								if st.Revision != nil {
									st.Revision.Get()
								}
								return st.TotalUnreadMessages() > 0 && (!isActive() || st.MobileWorkspaceTab != store.MobileTabChat)
							}, func() {
								ui.Text(func() string {
									if st.Revision != nil {
										st.Revision.Get()
									}
									unread := st.TotalUnreadMessages()
									if unread > 99 {
										return "99+"
									}
									return fmt.Sprintf("%d", unread)
								}).Style(
									s.Position(s.Absolute),
									s.Right(2),
									s.Top(-2),
									s.FontSize(9.5),
									s.FontWeight(s.Bold),
									s.TextColor(s.RGB(255, 255, 255)),
									s.Padding(0, 4),
									s.Radius(999),
									s.Background(func() s.Color {
										if st.Revision != nil {
											st.Revision.Get()
										}
										return st.PaletteTokens().Danger
									}),
									s.SingleLine(true),
								)
							})
						}
					})
					ui.Text(tab.label).Style(
						s.FontSize(11),
						s.Dynamic(func() s.Attr {
							if st.Revision != nil {
								st.Revision.Get()
							}
							return s.FontWeight(s.Weight(chooseWeight(isActive(), 600, 500)))
						}),
						s.TextColor(fgColor),
						s.SingleLine(true),
					)
				})
				btn.OnClick(func() {
					if tab.page == store.PageIdentities {
						st.MobileIdentityEditing = false
					}
					st.Navigate(tab.page)
				})
			}
		})
	})
}

// MobileOverlays renders bottom sheets used exclusively in PhoneMode (server switcher,
// network diagnostics, quick audio controls, and contextual inspector).
func MobileOverlays(st *store.AppStore) {
	ui.Show(func() bool {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.PhoneMode
	}, func() {
		sheetBG := s.LightDark(theme.ForDark(false).Surface, theme.ForDark(true).Surface)

		// 1. Server session tabs switcher sheet
		mobileSheet(st,
			func() bool { return st.MobileSessionSheetOpen },
			func(on bool) { st.MobileSessionSheetOpen = on },
			mobile.SheetOptions{
				Detents:    []float32{0.5, 0.78},
				Background: sheetBG,
				Label:      "服务器会话",
			},
			func() {
				renderMobileSessionSheetBody(st)
			},
		)

		// 2. Network diagnostics sheet (replaces desktop anchored popover)
		mobileSheet(st,
			func() bool { return st.NetPopoverOpen },
			func(on bool) { st.NetPopoverOpen = on },
			mobile.SheetOptions{
				Detents:    []float32{0.6, 0.88},
				Background: sheetBG,
				Label:      "连接状态",
			},
			func() {
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16)).Children(func() {
					NetworkStatusContent(st)
				})
			},
		)

		// 3. Quick audio controls sheet (replaces desktop anchored popover)
		mobileSheet(st,
			func() bool { return st.QuickAudioPopoverOpen },
			func(on bool) { st.QuickAudioPopoverOpen = on },
			mobile.SheetOptions{
				Detents:    []float32{0.58, 0.82},
				Background: sheetBG,
				Label:      "快捷音频控制",
			},
			func() {
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16)).Children(func() {
					QuickAudioContent(st, st.PaletteTokens())
				})
			},
		)

		// 4. Mobile call audio output route picker sheet
		MobileAudioRouteSheet(st)

		// 5. Contextual Inspector bottom sheet (only when viewing a session in workspace)
		ui.Show(func() bool {
			if st.Revision != nil {
				st.Revision.Get()
			}
			return st.ActivePage == store.PageWorkspace && (st.IsSessionActive() || st.HasSelectedSession())
		}, func() {
			mobileSheet(st,
				func() bool { return st.MobileInspectorOpen },
				func(on bool) { st.MobileInspectorOpen = on },
				mobile.SheetOptions{
					Detents:    []float32{0.68, 0.92},
					Background: sheetBG,
					Label:      "详情",
				},
				func() {
					InspectorPane(st)
				},
			)
		})
	})
}

// mobileSheet bridges AppStore's boolean sheet flags to mobile.Sheet's *ui.Signal[bool].
func mobileSheet(st *store.AppStore, getOpen func() bool, setOpen func(bool), opts mobile.SheetOptions, content func()) {
	openSig := ui.NewSignal(getOpen())
	ui.Watch(func() bool {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return getOpen()
	}, func(want, _ bool) {
		if openSig.Peek() != want {
			openSig.Set(want)
		}
	})
	ui.Watch(openSig.Get, func(on, _ bool) {
		if getOpen() != on {
			setOpen(on)
			st.Bump()
		}
	})
	mobile.Sheet(openSig, opts, content)
}

func renderMobileSessionSheetBody(st *store.AppStore) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("服务器会话").Style(
				s.FontSize(16),
				s.FontWeight(s.Bold),
				s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Text }),
				s.Grow(1),
			)
			ui.Button("关闭").Style(s.Height(28)).OnClick(func() {
				st.MobileSessionSheetOpen = false
				st.Bump()
			})
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				if st.Revision != nil {
					st.Revision.Get()
				}
				p := st.PaletteTokens()
				tabs := st.SessionTabs()
				if len(tabs) == 0 {
					ui.Text("当前没有活跃或保留的服务器会话").Style(s.FontSize(13), s.TextColor(p.TextMuted))
					return
				}
				for _, tab := range tabs {
					isSelected := st.ActiveSessionID == tab.SessionID
					isConnected := tab.State == service.ConnectionStateConnected
					isConnecting := tab.Connecting || tab.State == service.ConnectionStateConnecting
					isReconnecting := tab.State == service.ConnectionStateReconnecting

					dotColor := p.IdleDot
					statusText := "已断开"
					switch {
					case isConnected:
						dotColor = p.Talking
						statusText = "已连接"
					case isReconnecting:
						dotColor = p.Away
						statusText = "重连中"
					case isConnecting:
						dotColor = p.Away
						statusText = "连接中"
					}

					borderW := float32(1)
					borderCol := p.BorderSubtle
					if isSelected {
						borderW = 1.5
						borderCol = p.Accent
					}
					ui.Row().Key("mob-sess-"+tab.SessionID).Style(
						s.Padding(12),
						s.Gap(10),
						s.Radius(10),
						s.Align(s.Center),
						s.Background(p.Elevated),
						s.BorderWidth(borderW),
						s.BorderColor(borderCol),
					).Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).Children(func() {
							ui.Box().Style(s.Width(9), s.Height(9), s.Radius(5), s.Background(dotColor), s.NoShrink(true))
							ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Text(tab.DisplayTitle()).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
								ui.Text(statusText).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
							})
						}).OnClick(func() {
							st.SelectSessionTab(tab.SessionID)
							st.MobileSessionSheetOpen = false
							st.Bump()
						})

						if !isConnected && !isConnecting && !isReconnecting {
							ui.Button("重连").Style(s.Height(30)).OnClick(func() {
								st.ReconnectSessionTab(tab.SessionID)
								st.MobileSessionSheetOpen = false
								st.Bump()
							})
						}
						closeLbl := "关闭"
						if isConnected || isConnecting || isReconnecting {
							closeLbl = "断开"
						}
						ui.Button(closeLbl).Style(s.Height(30)).OnClick(func() {
							st.CloseSessionTab(tab.SessionID)
							if len(st.SessionTabs()) == 0 {
								st.MobileSessionSheetOpen = false
							}
							st.Bump()
						})
					})
				}
			})
		})

		ui.PrimaryButton("快速连接新服务器").Style(s.Width(s.Percent(100)), s.Height(38)).OnClick(func() {
			st.MobileSessionSheetOpen = false
			st.QuickConnectModalOpen = true
			st.Bump()
		})
	})
}

func mobileBackButton(p *theme.Palette, label string, onClick func()) {
	btn := ui.ButtonBase().Key("mob-back").Style(
		s.Width(36),
		s.Height(36),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.Hover)),
	).Label(label).Children(func() {
		ui.Icon(theme.IconChevronL).Style(s.Width(18), s.Height(18), s.TextColor(p.Text))
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func mobileIconButton(p *theme.Palette, key string, icon *ui.SVG, label string, active bool, onClick func()) {
	attrs := []s.Attr{
		s.Width(34),
		s.Height(34),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
	}
	fg := p.TextSecondary
	if active {
		attrs = append(attrs, s.Background(p.AccentSoft))
		fg = p.Accent
	} else {
		attrs = append(attrs, s.Hover(s.Background(p.Hover)))
	}
	btn := ui.ButtonBase().Key(key).Style(attrs...).Label(label).Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(fg))
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}
