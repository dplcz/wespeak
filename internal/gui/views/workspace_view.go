package views

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// WorkspaceView renders either the Disconnected Welcome / Quick-Start Hub or the Connected
// workspace (3-column adaptive desktop/tablet split or full-screen Channel/Chat tabs on phone).
func WorkspaceView(c *ui.Context, st *store.AppStore) {
	if !st.IsSessionActive() && !st.HasSelectedSession() {
		if st.PhoneMode {
			mobileWelcomeHubView(c, st)
			return
		}
		welcomeHubView(c, st)
		return
	}
	if st.PhoneMode {
		mobileConnectedWorkspaceView(c, st)
		return
	}
	connectedWorkspaceView(c, st)
}

func mobileWelcomeHubView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()

	ui.Scroll(c).Fill().MinHeight(0).Background(p.Base).Padding(14, 14, 18, 14).Gap(14).Children(func() {
		// Compact hero intro
		ui.Column(c).Gap(3).Children(func() {
			ui.Text(c, "开始语音频道通话").FontSize(19).Bold().TextColor(p.Text)
			ui.Text(c, "输入服务器地址快速进入，或从常用书签一键连接").FontSize(12.5).TextColor(p.TextMuted)
		})

		// Full-width Quick Connect card
		ui.Column(c).WidthPercent(100).Padding(14).Gap(12).Radius(12).
			Background(p.Surface).Border(1, p.Border).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconBrand).Size(17, 17).TextColor(p.Accent)
				ui.Text(c, "快速直连").FontSize(15).Bold().TextColor(p.Text)
			})
			components.QuickConnectFormBody(c, st)
		})

		// Favorite Bookmarks section (single-column cards)
		ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "常用书签").FontSize(15).Bold().TextColor(p.Text).Grow(1)
				if ui.Button(c, "管理书签").Height(30).Clicked() {
					st.Navigate(store.PageBookmarks)
				}
			})

			if len(st.Bookmarks) == 0 {
				ui.Column(c).WidthPercent(100).Padding(20, 14).Center().Gap(8).Radius(12).
					Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
					ui.Icon(c, theme.IconBookmark).Size(26, 26).TextColor(p.TextMuted)
					ui.Text(c, "暂无常用书签").FontSize(14).Bold().TextColor(p.Text)
					ui.Text(c, "添加常去的语音服务器，下次一步直达").FontSize(12).TextColor(p.TextMuted).TextAlign(ui.Center)
					if ui.Button(c, "新建书签").Height(34).Clicked() {
						st.OpenNewBookmarkModal()
					}
				})
			} else {
				limit := min(4, len(st.Bookmarks))
				for i := 0; i < limit; i++ {
					bm := st.Bookmarks[i]
					card := ui.Row(c.Key("mob-fav-"+bm.ID)).WidthPercent(100).Padding(12, 14).Gap(10).
						Radius(12).AlignItems(ui.Center).Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer)
					if card.Hovered() {
						card.Background(p.Elevated).Border(1, p.Accent.Alpha(0.6))
					}
					if card.Clicked() {
						st.ConnectBookmark(bm.ID)
					}
					card.Children(func() {
						ui.Box(c).Size(34, 34).Radius(8).Background(p.AccentSoft).Center().Shrink(0).Children(func() {
							ui.Icon(c, theme.IconServer).Size(16, 16).TextColor(p.Accent)
						})
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, bm.Name).FontSize(14).Bold().TextColor(p.Text).SingleLine()
							ui.Text(c, bm.Address).FontSize(12).TextColor(p.TextMuted).SingleLine()
						})
						ui.Text(c, "连接 →").FontSize(12.5).FontWeight(600).TextColor(p.Accent).Shrink(0).SingleLine()
					})
				}
			}
		})

		// Compact Audio Ready card (no single-row truncation on narrow screens)
		audioCard := ui.Row(c).WidthPercent(100).Padding(12, 14).Gap(10).Radius(12).
			AlignItems(ui.Center).Background(p.Surface).Border(1, p.BorderSubtle).Cursor(ui.CursorPointer)
		if audioCard.Hovered() {
			audioCard.Background(p.Elevated)
		}
		if audioCard.Clicked() {
			st.Navigate(store.PageAudio)
		}
		audioCard.Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Background(p.Talking).Shrink(0)
			ui.Icon(c, theme.IconMic).Size(16, 16).TextColor(p.TextSecondary).Shrink(0)
			ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "音频与试麦设置").FontSize(13.5).FontWeight(600).TextColor(p.Text).SingleLine()
				ui.Text(c, theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode)).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
			})
			ui.Icon(c, theme.IconChevronR).Size(16, 16).TextColor(p.TextMuted).Shrink(0)
		})
	})
}

func mobileConnectedWorkspaceView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	unread := st.TotalUnreadMessages()

	ui.Column(c).Fill().MinHeight(0).Background(p.Base).Children(func() {
		// Full-width Channel / Chat mode switcher bar
		ui.Row(c).Height(42).Shrink(0).Padding(5, 12).Gap(8).AlignItems(ui.Center).
			Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			renderMobileWorkspacePill(c, p, "mob-ws-ch", theme.IconChannel, "频道", 0,
				st.MobileWorkspaceTab == store.MobileTabChannels,
				func() { st.MobileWorkspaceTab = store.MobileTabChannels })
			renderMobileWorkspacePill(c, p, "mob-ws-chat", theme.IconChat, "聊天", unread,
				st.MobileWorkspaceTab == store.MobileTabChat,
				func() { st.MobileWorkspaceTab = store.MobileTabChat })
		})

		// Active full-width pane
		ui.Box(c).Grow(1).MinHeight(0).MinWidth(0).Fill().Children(func() {
			if st.MobileWorkspaceTab == store.MobileTabChat {
				components.ChatStage(c, st)
			} else {
				components.ChannelTreePane(c, st)
			}
		})
	})
}

func renderMobileWorkspacePill(c *ui.Context, p *theme.Palette, key string, icon *ui.SVG, label string, badgeCount int, active bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Grow(1).Basis(0).Height(32).Radius(8).Gap(6).
		Center().Cursor(ui.CursorPointer).Label(label)
	fg := p.TextSecondary
	if active {
		btn.Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.45))
		fg = p.Accent
	} else {
		btn.Background(p.Elevated).Border(1, p.BorderSubtle)
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(14, 14).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(fg).SingleLine()
		if badgeCount > 0 {
			badge := fmt.Sprintf("%d", badgeCount)
			if badgeCount > 99 {
				badge = "99+"
			}
			ui.Text(c, badge).FontSize(10).Bold().TextColor(ui.RGB(255, 255, 255)).
				Padding(1, 5).Radius(999).Background(p.Danger).SingleLine()
		}
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func welcomeHubView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()

	ui.Column(c).Fill().Background(p.Base).Children(func() {
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(28, 36).Gap(22).Children(func() {
			// Hero intro
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "开始语音频道通话").FontSize(24).Bold().TextColor(p.Text)
				ui.Text(c, "输入服务器地址快速进入，或从常用书签一键连接").FontSize(13.5).TextColor(p.TextMuted)
			})

			// 2-column responsive layout: Quick Connect card + Favorite Bookmarks 2x2 grid
			ui.Row(c).Gap(20).AlignItems(ui.Start).Wrap().Children(func() {
				// Left: Quick Connect card
				ui.Column(c).Basis(380).Grow(1).MaxWidth(460).Padding(20).Gap(14).Radius(14).
					Background(p.Surface).Border(1, p.Border).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, theme.IconBrand).Size(18, 18).TextColor(p.Accent)
						ui.Text(c, "快速直连").FontSize(16).Bold().TextColor(p.Text)
					})
					components.QuickConnectFormBody(c, st)
				})

				// Right: Favorite Bookmarks 2x2 grid
				ui.Column(c).Basis(380).Grow(1).Gap(12).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "常用书签").FontSize(16).Bold().TextColor(p.Text).Grow(1)
						if ui.Button(c, "管理书签").Height(28).Clicked() {
							st.Navigate(store.PageBookmarks)
						}
					})

					if len(st.Bookmarks) == 0 {
						ui.Column(c).Height(220).Center().Gap(10).Radius(14).
							Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
							ui.Icon(c, theme.IconBookmark).Size(30, 30).TextColor(p.TextMuted)
							ui.Text(c, "暂无常用书签").FontSize(14).Bold().TextColor(p.Text)
							ui.Text(c, "添加常去的语音服务器，下次一步直达").FontSize(12.5).TextColor(p.TextMuted)
							if ui.Button(c, "新建书签").Clicked() {
								st.OpenNewBookmarkModal()
							}
						})
					} else {
						limit := min(4, len(st.Bookmarks))
						ui.Grid(c).Columns(2).Gap(12).Children(func() {
							for i := 0; i < limit; i++ {
								bm := st.Bookmarks[i]
								card := ui.Column(c.Key("fav-"+bm.ID)).Padding(14).Gap(8).Radius(12).
									Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer)
								if card.Hovered() {
									card.Background(p.Elevated).Border(1, p.Accent.Alpha(0.6))
								}
								if card.Clicked() {
									st.ConnectBookmark(bm.ID)
								}
								card.Children(func() {
									ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Size(28, 28).Radius(7).Background(p.AccentSoft).Center().Shrink(0).Children(func() {
											ui.Icon(c, theme.IconServer).Size(14, 14).TextColor(p.Accent)
										})
										ui.Text(c, bm.Name).FontSize(14).Bold().TextColor(p.Text).Grow(1).SingleLine()
									})
									ui.Text(c, bm.Address).FontSize(12).TextColor(p.TextMuted).SingleLine()
									if bm.Nickname != "" {
										ui.Text(c, "昵称："+bm.Nickname).FontSize(11.5).TextColor(p.TextSecondary).SingleLine()
									}
									ui.Row(c).Justify(ui.End).Children(func() {
										ui.Text(c, "一键连接 →").FontSize(12).FontWeight(600).TextColor(p.Accent)
									})
								})
							}
						})
					}
				})
			})
		})

		// Bottom Microphone Ready Status Bar
		micName := "系统默认麦克风"
		for _, d := range st.CaptureDevices {
			if (st.Settings.Audio.InputDevice == "" && d.IsDefault) || d.ID == st.Settings.Audio.InputDevice {
				micName = theme.DeviceDisplayName(d.Name, d.IsDefault)
				break
			}
		}
		ui.Row(c).Height(44).Shrink(0).Padding(0, 24).Gap(10).AlignItems(ui.Center).
			Background(p.Surface).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Background(p.Talking).Shrink(0)
			ui.Icon(c, theme.IconMic).Size(14, 14).TextColor(p.TextSecondary).Shrink(0)
			ui.Text(c, "麦克风就绪："+micName).FontSize(12.5).TextColor(p.TextSecondary).SingleLine()
			ui.Text(c, "·").TextColor(p.TextMuted)
			ui.Text(c, theme.CaptureModeLabel(st.Voice.CaptureMode, st.Voice.VADMode)).FontSize(12.5).TextColor(p.TextMuted).SingleLine()
			ui.Spacer(c)
			if ui.Button(c, "试麦与音频设置 →").Height(28).Clicked() {
				st.Navigate(store.PageAudio)
			}
		})
	})
}

func connectedWorkspaceView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	leftW := st.Prefs.LeftSplitWidth
	if leftW < 230 {
		leftW = 284
	}

	ui.Box(c).Fill().Children(func() {
		// Primary horizontal split: Left Channel Tree + (Center Chat + optional Right Inspector)
		split := ui.Split(c, &leftW, func() {
			components.ChannelTreePane(c, st)
		}, func() {
			if st.Prefs.InspectorOpen && !st.CompactMode {
				rightW := st.Prefs.RightInspectorWidth
				if rightW < 250 {
					rightW = 296
				}
				inner := ui.Split(c, &rightW, func() {
					components.ChatStage(c, st)
				}, func() {
					components.InspectorPane(c, st)
				}).SplitSecond().SplitReset(296).Fill()
				if inner.Changed() {
					st.Prefs.RightInspectorWidth = rightW
					st.SavePrefs()
				}
			} else {
				components.ChatStage(c, st)
			}
		}).SplitReset(284).Fill()
		if split.Changed() {
			st.Prefs.LeftSplitWidth = leftW
			st.SavePrefs()
		}

		// Compact window (< 1120px): slide-over inspector drawer when opened
		if st.CompactMode && st.Prefs.InspectorOpen {
			backdrop := ui.Box(c).Absolute().Fill().Background(ui.RGBA(0, 0, 0, 0.35))
			if backdrop.Clicked() {
				st.Prefs.InspectorOpen = false
				st.SavePrefs()
			}
			ui.Box(c).Absolute().Top(0).Right(0).Bottom(0).Width(300).
				Shadow(-4, 0, 20, 0, ui.RGBA(0, 0, 0, 0.3)).Background(p.Surface).Children(func() {
				components.InspectorPane(c, st)
			})
		}
	})
}
