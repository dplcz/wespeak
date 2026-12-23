package components

import (
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// TitleBar renders the 40px custom frameless header (TitleBarHidden), keeping clear of native OS
// window controls via c.TitleBar(), while hosting the brand mark, active server tab (with M7
// multi-server '+' slot), and the Ctrl+K quick search bar.
func TitleBar(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	tb := c.TitleBar()
	barHeight := max(float32(40), tb.Height)
	leftPad := max(float32(12), tb.Left+10)
	rightPad := max(float32(12), tb.Right+8)
	tabs := st.SessionTabs()

	bar := ui.Row(c).Height(barHeight).Shrink(0).Padding(0, rightPad, 0, leftPad).Gap(10).
		AlignItems(ui.Center).Background(p.Rail).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).DragWindow()

	bar.Children(func() {
		// Left: App emblem + retained server tab pills + '+' quick connect slot
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Size(24, 24).Radius(6).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, theme.IconBrand).Size(14, 14).TextColor(p.Accent)
			})
			ui.Text(c, "WeSpeak").FontSize(13).Bold().TextColor(p.Text).SingleLine()

			hasConnectingTab := false
			for _, tab := range tabs {
				if tab.Connecting || tab.State == service.ConnectionStateConnecting {
					hasConnectingTab = true
				}
				renderServerTab(c, st, p, tab)
			}

			if st.DefaultSession.Connecting && !hasConnectingTab {
				ui.Row(c.Key("tab-connecting")).Height(26).Padding(0, 10, 0, 10).Gap(6).Radius(7).AlignItems(ui.Center).
					Background(p.Surface).Border(1, p.Away.Alpha(0.5)).Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Background(p.Away).Shrink(0)
					ui.Text(c, "连接中…").FontSize(12).FontWeight(500).TextColor(p.Away).SingleLine()
				})
			}

			addBtn := ui.ButtonBase(c).Size(26, 26).Radius(7).Center().Cursor(ui.CursorPointer).
				Tooltip("快速连接服务器").Label("快速连接")
			if addBtn.Hovered() {
				addBtn.Background(p.Hover)
			}
			addBtn.Children(func() {
				ui.Icon(c, theme.IconPlus).Size(14, 14).TextColor(p.TextSecondary)
			})
			if addBtn.Clicked() {
				st.QuickConnectModalOpen = true
			}
		})

		// Center drag spacer + Ctrl+K command trigger
		ui.Box(c).Grow(1).Height(barHeight).DragWindow()

		searchW := float32(280)
		if st.CompactMode {
			searchW = 190
		}
		searchBtn := ui.ButtonBase(c).Width(searchW).Height(28).Padding(0, 10).Gap(8).Radius(8).
			Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer).Label("打开快捷命令")
		if searchBtn.Hovered() {
			searchBtn.Background(p.Hover).Border(1, p.Accent.Alpha(0.5))
		}
		searchBtn.Children(func() {
			ui.Icon(c, theme.IconSearch).Size(13, 13).TextColor(p.TextMuted).Shrink(0)
			placeholder := "搜索频道、成员或命令…"
			if st.CompactMode {
				placeholder = "快捷搜索…"
			}
			ui.Text(c, placeholder).FontSize(12).TextColor(p.TextMuted).Grow(1).SingleLine()
			ui.Text(c, "Ctrl+K").FontSize(10.5).TextColor(p.TextMuted).Padding(1, 5).Radius(4).
				Background(p.Elevated).Border(1, p.BorderSubtle).SingleLine()
		})
		if searchBtn.Clicked() {
			st.Palette.Open = true
		}
		OfflineInboxButton(c, st)

		ui.Box(c).Grow(1).Height(barHeight).DragWindow()
	})
}

func renderServerTab(c *ui.Context, st *store.AppStore, p *theme.Palette, tab *store.SessionState) {
	isSelected := st.ActivePage == store.PageWorkspace && st.ActiveSessionID == tab.SessionID
	isConnected := tab.State == service.ConnectionStateConnected
	isConnecting := tab.Connecting || tab.State == service.ConnectionStateConnecting
	isReconnecting := tab.State == service.ConnectionStateReconnecting

	dotColor := p.IdleDot
	statusLabel := "已断开"
	statusColor := p.TextMuted
	closeTip := "关闭标签页"
	switch {
	case isConnected:
		dotColor = p.Talking
		statusLabel = ""
		closeTip = "断开并关闭标签"
	case isReconnecting:
		dotColor = p.Away
		statusLabel = "重连中"
		statusColor = p.Away
		closeTip = "取消并关闭标签"
	case isConnecting:
		dotColor = p.Away
		statusLabel = "连接中"
		statusColor = p.Away
		closeTip = "取消并关闭标签"
	}

	bg := p.Elevated.Alpha(0.6)
	border := p.BorderSubtle
	titleColor := p.TextSecondary
	if !isConnected && !isConnecting && !isReconnecting {
		titleColor = p.TextMuted
	}
	if isSelected {
		bg = p.Surface
		border = p.Border
		if isConnected {
			border = p.Accent.Alpha(0.55)
		}
		titleColor = p.Text
	}

	pill := ui.Row(c.Key("srv-tab-"+tab.SessionID)).Height(26).Padding(0, 6, 0, 8).Gap(4).Radius(7).
		AlignItems(ui.Center).Background(bg).Border(1, border)
	pill.Children(func() {
		selectBtn := ui.ButtonBase(c.Key("srv-tab-sel-"+tab.SessionID)).Height(24).Padding(0, 4, 0, 2).Gap(6).
			Radius(5).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(tab.DisplayTitle())
		if selectBtn.Hovered() && !isSelected {
			selectBtn.Background(p.Hover)
		}
		selectBtn.Children(func() {
			ui.Box(c).Size(7, 7).Radius(4).Background(dotColor).Shrink(0)
			ui.Text(c, tab.DisplayTitle()).FontSize(12.5).FontWeight(600).TextColor(titleColor).MaxWidth(150).SingleLine()
			if statusLabel != "" {
				ui.Text(c, statusLabel).FontSize(10.5).TextColor(statusColor).SingleLine()
			}
		})
		if selectBtn.Clicked() {
			st.SelectSessionTab(tab.SessionID)
		}

		closeBtn := ui.ButtonBase(c.Key("srv-tab-close-"+tab.SessionID)).Size(18, 18).Radius(4).Center().
			Cursor(ui.CursorPointer).Tooltip(closeTip).Label(closeTip)
		if closeBtn.Hovered() {
			closeBtn.Background(p.DangerSoft)
		}
		closeBtn.Children(func() {
			ui.Icon(c, theme.IconClose).Size(12, 12).TextColor(p.TextMuted)
		})
		if closeBtn.Clicked() {
			st.CloseSessionTab(tab.SessionID)
		}
	})
}
