package components

import (
	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/cmd/ts3gui/internal/theme"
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
	sess := st.Session()

	bar := ui.Row(c).Height(barHeight).Shrink(0).Padding(0, rightPad, 0, leftPad).Gap(10).
		AlignItems(ui.Center).Background(p.Rail).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).DragWindow()

	bar.Children(func() {
		// Left: App emblem + active server tab pill + '+' quick connect slot
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Size(24, 24).Radius(6).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, theme.IconBrand).Size(14, 14).TextColor(p.Accent)
			})
			ui.Text(c, "TS3 语音").FontSize(13).Bold().TextColor(p.Text).SingleLine()

			if st.IsSessionActive() || sess.Connecting {
				serverTitle := sess.Server.Name
				if serverTitle == "" {
					if sess.BookmarkName != "" {
						serverTitle = sess.BookmarkName
					} else if sess.Address != "" {
						serverTitle = sess.Address
					} else {
						serverTitle = "连接中…"
					}
				}
				dotColor := p.Talking
				if sess.Connecting || st.IsReconnecting() {
					dotColor = p.Away
				}
				pill := ui.Row(c).Height(26).Padding(0, 8, 0, 10).Gap(7).Radius(7).AlignItems(ui.Center).
					Background(p.Surface).Border(1, p.Border)
				if pill.Clicked() {
					st.Navigate(store.PageWorkspace)
				}
				pill.Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Background(dotColor).Shrink(0)
					ui.Text(c, serverTitle).FontSize(12.5).FontWeight(600).TextColor(p.Text).MaxWidth(180).SingleLine()
					discBtn := ui.ButtonBase(c).Size(18, 18).Radius(4).Center().Cursor(ui.CursorPointer).
						Tooltip("断开连接").Label("断开连接")
					if discBtn.Hovered() {
						discBtn.Background(p.DangerSoft)
					}
					discBtn.Children(func() {
						ui.Icon(c, theme.IconClose).Size(12, 12).TextColor(p.TextMuted)
					})
					if discBtn.Clicked() {
						st.Disconnect()
					}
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

		ui.Box(c).Grow(1).Height(barHeight).DragWindow()
	})
}
