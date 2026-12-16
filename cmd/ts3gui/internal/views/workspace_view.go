package views

import (
	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/components"
	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/cmd/ts3gui/internal/theme"
)

// WorkspaceView renders either the Disconnected Welcome / Quick-Start Hub or the Connected
// 3-column adaptive workspace (Channel Tree + Chat Stage + Collapsible Inspector).
func WorkspaceView(c *ui.Context, st *store.AppStore) {
	if !st.IsSessionActive() && !st.HasSelectedSession() {
		welcomeHubView(c, st)
		return
	}
	connectedWorkspaceView(c, st)
}

func welcomeHubView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()

	ui.Column(c).Fill().Background(p.Base).Children(func() {
		ui.Scroll(c).Grow(1).Padding(28, 36).Gap(22).Children(func() {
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
