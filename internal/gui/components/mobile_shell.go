package components

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

const mobileKeyboardInsetThreshold = 120

// MobileTopBar renders a compact touch-friendly header for narrow phone viewports
// (< 640dp), replacing the desktop TitleBar without window-drag chrome or Ctrl+K badges.
func MobileTopBar(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	showAudioRoutes := st.ActivePage == store.PageWorkspace && st.IsSessionActive() && st.HasAudioRoutes()

	if showAudioRoutes {
		ui.Column(c).Shrink(0).FillWidth().Children(func() {
			renderMobileTopBarRow(c, st, p)
			MobileAudioRouteBar(c, st)
		})
		return
	}
	renderMobileTopBarRow(c, st, p)
}

func renderMobileTopBarRow(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	bar := ui.Row(c).Height(48).Shrink(0).Padding(0, 10, 0, 12).Gap(8).
		AlignItems(ui.Center).Background(p.Rail).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle)

	bar.Children(func() {
		// Subpage: Audio settings (with back button to caller page)
		if st.ActivePage == store.PageAudio {
			mobileBackButton(c, p, "返回", func() {
				ret := st.MobileAudioReturnPage
				if ret == "" || ret == store.PageAudio {
					ret = store.PageSettings
				}
				st.Navigate(ret)
			})
			ui.Text(c, "音频设置").FontSize(16).Bold().TextColor(p.Text).Grow(1).SingleLine()
			if runtime.GOOS != "android" {
				mobileIconButton(c, p, "mob-audio-refresh", theme.IconRefresh, "刷新设备", false, func() {
					st.RefreshDevices()
					st.RefreshBluetoothAudio()
				})
			}
			return
		}

		// Subpage: Identity detail editing on phone
		if st.ActivePage == store.PageIdentities && st.MobileIdentityEditing {
			mobileBackButton(c, p, "返回身份列表", func() {
				st.MobileIdentityEditing = false
			})
			title := "身份详情"
			for _, id := range st.Identities {
				if id.ID == st.SelectedIdentityID {
					title = id.Name
					break
				}
			}
			ui.Text(c, title).FontSize(16).Bold().TextColor(p.Text).Grow(1).SingleLine()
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

			srvBtn := ui.ButtonBase(c.Key("mob-srv-switch")).Height(34).Grow(1).MinWidth(0).
				Padding(0, 10).Gap(6).Radius(8).AlignItems(ui.Center).Background(p.Surface).
				Border(1, p.BorderSubtle).Cursor(ui.CursorPointer).Label("切换服务器")
			if srvBtn.Hovered() {
				srvBtn.Background(p.Hover)
			}
			srvBtn.Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(dotColor).Shrink(0)
				ui.Text(c, sess.DisplayTitle()).FontSize(13.5).Bold().TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
				if len(tabs) > 1 {
					ui.Textf(c, "%d", len(tabs)).FontSize(10.5).Bold().TextColor(p.Accent).
						Padding(1, 5).Radius(999).Background(p.AccentSoft).Shrink(0)
				}
				ui.Icon(c, theme.IconChevronD).Size(13, 13).TextColor(p.TextMuted).Shrink(0)
			})
			if srvBtn.Clicked() {
				st.MobileSessionSheetOpen = true
			}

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
			netBtn := ui.ButtonBase(c.Key("mob-net-pill")).Height(32).Padding(0, 8).Gap(5).Radius(999).
				Background(p.Surface).Border(1, p.Border).AlignItems(ui.Center).Shrink(0).
				Cursor(ui.CursorPointer).Label("连接状态")
			netBtn.Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(netDot).Shrink(0)
				ui.Text(c, theme.FormatLatency(pingMs)).FontSize(11.5).FontWeight(500).FontFeatures("tnum").
					TextColor(p.Text).SingleLine()
			})
			if netBtn.Clicked() {
				st.NetPopoverOpen = !st.NetPopoverOpen
				if st.NetPopoverOpen && st.IsConnected() {
					st.RefreshConnectionStats()
				}
			}

			OfflineInboxButton(c, st)
			mobileIconButton(c, p, "mob-search", theme.IconSearch, "快捷搜索", false, func() {
				st.Palette.Open = true
			})
			mobileIconButton(c, p, "mob-inspector", theme.IconPanel, "查看详情", st.MobileInspectorOpen, func() {
				st.MobileInspectorOpen = !st.MobileInspectorOpen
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

		ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			if st.ActivePage == store.PageWorkspace {
				ui.Box(c).Size(26, 26).Radius(7).Background(p.AccentSoft).Center().Shrink(0).Children(func() {
					ui.Icon(c, theme.IconBrand).Size(15, 15).TextColor(p.Accent)
				})
			}
			ui.Text(c, title).FontSize(16).Bold().TextColor(p.Text).SingleLine()
		})

		if st.ActivePage == store.PageBookmarks {
			mobileIconButton(c, p, "mob-add-bm", theme.IconPlus, "新建书签", false, func() {
				st.OpenNewBookmarkModal()
			})
		} else if st.ActivePage == store.PageWorkspace {
			mobileIconButton(c, p, "mob-quick-conn", theme.IconPlus, "快速连接", false, func() {
				st.QuickConnectModalOpen = true
			})
		}
		mobileIconButton(c, p, "mob-search-top", theme.IconSearch, "快捷搜索", false, func() {
			st.Palette.Open = true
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
func MobileBottomNav(c *ui.Context, st *store.AppStore) {
	_, _, bottom, _ := c.SafeArea()
	if bottom > mobileKeyboardInsetThreshold {
		return
	}

	p := st.PaletteTokens()
	unread := st.TotalUnreadMessages()

	ui.Row(c).Height(58).Shrink(0).FillWidth().Padding(4, 6).Gap(2).
		AlignItems(ui.Center).Background(p.Rail).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).
		Role(ui.RoleTabList).Children(func() {
		for _, tab := range mobileBottomTabs {
			active := st.ActivePage == tab.page || (tab.page == store.PageSettings && st.ActivePage == store.PageAudio)
			fg := p.TextMuted
			if active {
				fg = p.Accent
			}
			btn := ui.Column(c.Key("mob-tab-" + string(tab.page))).Grow(1).Basis(0).Height(50).
				AlignItems(ui.Center).Justify(ui.Center).Gap(2).Radius(10).Cursor(ui.CursorPointer).
				Role(ui.RoleTab).Label(tab.label).Checked(active)
			btn.Children(func() {
				pill := ui.Box(c).Size(48, 26).Radius(13).Center()
				if active {
					pill.Background(p.AccentSoft)
				}
				pill.Children(func() {
					ui.Icon(c, tab.icon).Size(19, 19).TextColor(fg)
					if tab.page == store.PageWorkspace && st.IsConnected() {
						dotColor := p.Talking
						if st.Voice.OutputMuted || st.Voice.InputMuted {
							dotColor = p.Danger
						}
						ui.Box(c).Absolute().Right(8).Bottom(2).Size(8, 8).Radius(4).
							Background(dotColor).Border(1.5, p.Rail)
					}
					if tab.page == store.PageWorkspace && unread > 0 && (!active || st.MobileWorkspaceTab != store.MobileTabChat) {
						badge := fmt.Sprintf("%d", unread)
						if unread > 99 {
							badge = "99+"
						}
						ui.Text(c, badge).Absolute().Right(2).Top(-2).FontSize(9.5).Bold().
							TextColor(ui.RGB(255, 255, 255)).Padding(0, 4).Radius(999).Background(p.Danger).SingleLine()
					}
				})
				ui.Text(c, tab.label).FontSize(11).FontWeight(chooseWeight(active, 600, 500)).
					TextColor(fg).SingleLine()
			})
			if btn.Clicked() {
				if tab.page == store.PageIdentities {
					st.MobileIdentityEditing = false
				}
				st.Navigate(tab.page)
			}
		}
	})
}

// MobileOverlays renders bottom sheets used exclusively in PhoneMode (server switcher,
// network diagnostics, quick audio controls, and contextual inspector).
func MobileOverlays(c *ui.Context, st *store.AppStore) {
	if !st.PhoneMode {
		return
	}
	p := st.PaletteTokens()
	bg := p.Surface

	// 1. Server session tabs switcher sheet
	mobileSheet(c, &st.MobileSessionSheetOpen, mobile.SheetOptions{
		Detents:    []float32{0.5, 0.78},
		Background: &bg,
		Label:      "服务器会话",
	}, func() {
		renderMobileSessionSheetBody(c, st, p)
	})

	// 2. Network diagnostics sheet (replaces desktop anchored popover)
	mobileSheet(c, &st.NetPopoverOpen, mobile.SheetOptions{
		Detents:    []float32{0.6, 0.88},
		Background: &bg,
		Label:      "连接状态",
	}, func() {
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(8, 16, 16, 16).Children(func() {
			NetworkStatusContent(c, st)
		})
	})

	// 3. Quick audio controls sheet (replaces desktop anchored popover)
	mobileSheet(c, &st.QuickAudioPopoverOpen, mobile.SheetOptions{
		Detents:    []float32{0.58, 0.82},
		Background: &bg,
		Label:      "快捷音频控制",
	}, func() {
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(8, 16, 16, 16).Children(func() {
			QuickAudioContent(c, st, p)
		})
	})

	// 4. Mobile call audio output route picker sheet
	MobileAudioRouteSheet(c, st)

	// 5. Contextual Inspector bottom sheet (only when viewing a session in workspace)
	if st.ActivePage == store.PageWorkspace && (st.IsSessionActive() || st.HasSelectedSession()) {
		mobileSheet(c, &st.MobileInspectorOpen, mobile.SheetOptions{
			Detents:    []float32{0.68, 0.92},
			Background: &bg,
			Label:      "详情",
		}, func() {
			InspectorPane(c, st)
		})
	}
}

type mobileSheetPulseKey struct{ open *bool }

type mobileSheetPulseState struct {
	lastOpen bool
	pulses   int
}

// mobileSheet wraps mobile.Sheet and schedules the follow-up animation frames
// needed in mygo v0.11.1 after open/close transitions so the sheet spring starts
// immediately even when the rest of the view is idle.
func mobileSheet(c *ui.Context, open *bool, opts mobile.SheetOptions, content func()) {
	ps := ui.Local(c.Root(), mobileSheetPulseKey{open}, func() mobileSheetPulseState {
		return mobileSheetPulseState{}
	})
	if *open != ps.lastOpen {
		ps.lastOpen = *open
		ps.pulses = 2
	}
	mobile.Sheet(c, open, opts, content)
	if ps.pulses > 0 {
		ps.pulses--
		c.AnimationFrame()
	}
}

func renderMobileSessionSheetBody(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	tabs := st.SessionTabs()
	ui.Column(c).Grow(1).MinHeight(0).Padding(8, 16, 16, 16).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "服务器会话").FontSize(16).Bold().TextColor(p.Text).Grow(1)
			if ui.Button(c, "关闭").Height(28).Clicked() {
				st.MobileSessionSheetOpen = false
			}
		})

		ui.Scroll(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
			if len(tabs) == 0 {
				ui.Text(c, "当前没有活跃或保留的服务器会话").FontSize(13).TextColor(p.TextMuted)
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

				card := ui.Row(c.Key("mob-sess-"+tab.SessionID)).Padding(12).Gap(10).Radius(10).
					AlignItems(ui.Center).Background(p.Elevated).Border(1, p.BorderSubtle)
				if isSelected {
					card.Border(1.5, p.Accent)
				}
				card.Children(func() {
					selArea := ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					selArea.Children(func() {
						ui.Box(c).Size(9, 9).Radius(5).Background(dotColor).Shrink(0)
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, tab.DisplayTitle()).FontSize(14).Bold().TextColor(p.Text).SingleLine()
							ui.Text(c, statusText).FontSize(12).TextColor(p.TextMuted).SingleLine()
						})
					})
					if selArea.Clicked() {
						st.SelectSessionTab(tab.SessionID)
						st.MobileSessionSheetOpen = false
					}

					if !isConnected && !isConnecting && !isReconnecting {
						if ui.Button(c, "重连").Height(30).Clicked() {
							st.ReconnectSessionTab(tab.SessionID)
							st.MobileSessionSheetOpen = false
						}
					}
					closeLbl := "关闭"
					if isConnected || isConnecting || isReconnecting {
						closeLbl = "断开"
					}
					if ui.Button(c, closeLbl).Height(30).Clicked() {
						st.CloseSessionTab(tab.SessionID)
						if len(st.SessionTabs()) == 0 {
							st.MobileSessionSheetOpen = false
						}
					}
				})
			}
		})

		if ui.PrimaryButton(c, "快速连接新服务器").WidthPercent(100).Height(38).Clicked() {
			st.MobileSessionSheetOpen = false
			st.QuickConnectModalOpen = true
		}
	})
}

func mobileBackButton(c *ui.Context, p *theme.Palette, label string, onClick func()) {
	btn := ui.ButtonBase(c.Key("mob-back")).Size(36, 36).Radius(8).Center().
		Cursor(ui.CursorPointer).Label(label)
	if btn.Hovered() {
		btn.Background(p.Hover)
	}
	btn.Children(func() {
		ui.Icon(c, theme.IconChevronL).Size(18, 18).TextColor(p.Text)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func mobileIconButton(c *ui.Context, p *theme.Palette, key string, icon *ui.SVG, label string, active bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(34, 34).Radius(8).Center().Shrink(0).
		Cursor(ui.CursorPointer).Label(label)
	fg := p.TextSecondary
	if active {
		btn.Background(p.AccentSoft)
		fg = p.Accent
	} else if btn.Hovered() {
		btn.Background(p.Hover)
		fg = p.Text
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(fg)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}
