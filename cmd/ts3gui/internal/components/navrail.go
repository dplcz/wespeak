package components

import (
	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/cmd/ts3gui/internal/theme"
)

type navItem struct {
	page  store.Page
	label string
	icon  *ui.SVG
}

var topNavItems = []navItem{
	{page: store.PageWorkspace, label: "通话", icon: theme.IconVoice},
	{page: store.PageBookmarks, label: "书签", icon: theme.IconBookmark},
	{page: store.PageIdentities, label: "身份", icon: theme.IconIdentity},
	{page: store.PageAudio, label: "音频设置", icon: theme.IconSliders},
}

// NavRail renders the 56px L1 primary icon navigation rail.
func NavRail(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	unread := st.TotalUnreadMessages()

	ui.Column(c).Width(56).Shrink(0).PaddingY(10).Gap(6).AlignItems(ui.Center).
		Background(p.Rail).BorderWidth(0, 1, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
		for _, item := range topNavItems {
			renderNavButton(c, st, p, item, item.page == store.PageWorkspace && st.IsConnected(), item.page == store.PageWorkspace && unread > 0)
		}
		ui.Spacer(c)
		renderNavButton(c, st, p, navItem{
			page:  store.PageSettings,
			label: "设置",
			icon:  theme.IconSettings,
		}, false, false)
	})
}

func renderNavButton(c *ui.Context, st *store.AppStore, p *theme.Palette, item navItem, showOnlineDot, showUnreadDot bool) {
	active := st.ActivePage == item.page
	wrap := ui.Box(c.Key(string(item.page))).Size(42, 42).Center()
	wrap.Children(func() {
		btn := ui.ButtonBase(c).Size(40, 40).Radius(10).Center().Cursor(ui.CursorPointer).
			Tooltip(item.label).Label(item.label)
		iconColor := p.TextMuted
		if active {
			btn.Background(p.AccentSoft)
			iconColor = p.Accent
		} else if btn.Hovered() {
			btn.Background(p.Hover)
			iconColor = p.Text
		}
		btn.Children(func() {
			ui.Icon(c, item.icon).Size(19, 19).TextColor(iconColor)
		})
		if btn.Clicked() {
			st.Navigate(item.page)
		}

		// Active left indicator pill
		if active {
			ui.Box(c).Absolute().Left(-7).Top(10).Size(3, 20).Radius(2).Background(p.Accent)
		}
		if showOnlineDot {
			dotColor := p.Talking
			if st.Voice.OutputMuted || st.Voice.InputMuted {
				dotColor = p.Danger
			}
			ui.Box(c).Absolute().Right(3).Bottom(3).Size(8, 8).Radius(4).Background(dotColor).Border(1.5, p.Rail)
		}
		if showUnreadDot && !active {
			ui.Box(c).Absolute().Right(3).Top(3).Size(8, 8).Radius(4).Background(p.Danger).Border(1.5, p.Rail)
		}
	})
}
