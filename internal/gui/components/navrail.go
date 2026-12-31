package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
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
	{page: store.PageAudio, label: "音频", icon: theme.IconSliders},
}

// NavRail keeps destinations legible even without hover or a mouse.
func NavRail(st *store.AppStore) {
	ui.Column().Style(
		s.Width(76), s.NoShrink(true), s.Padding(12, 8), s.Gap(6),
		s.Align(s.Center),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Rail })),
	).Children(func() {
		for _, item := range topNavItems {
			renderNavButton(st, item)
		}
		ui.Spacer()
		renderNavButton(st, navItem{store.PageSettings, "设置", theme.IconSettings})
	})
}

func renderNavButton(st *store.AppStore, item navItem) {
	active := func() bool {
		st.Revision.Get()
		return st.ActivePage == item.page
	}
	ui.ButtonBase().Key("nav-"+string(item.page)).Label(item.label).Style(
		s.Direction(s.Vertical), s.Width(58), s.Height(58), s.Radius(10), s.Gap(4),
		s.Align(s.Center), s.Justify(s.Center),
		s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
		theme.ControlFeedback,
		s.When(active, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)),
	).OnClick(func() { st.Navigate(item.page) }).Children(func() {
		ui.Icon(item.icon).Style(s.Width(21), s.Height(21))
		ui.Text(item.label).Style(s.FontSize(theme.SizeMeta), s.FontWeight(s.Medium), s.SingleLine(true))
		if item.page != store.PageWorkspace {
			return
		}
		// The dock reports voice status in the workspace. Elsewhere, keep
		// connection status separate from the unread indicator.
		ui.Show(func() bool { return !active() && st.IsConnected() }, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Right(6), s.Bottom(7), s.Width(8), s.Height(8), s.Radius(4),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color {
					if st.Voice.InputMuted || st.Voice.OutputMuted {
						return p.Danger
					}
					return p.Talking
				})),
			)
		})
		ui.Show(func() bool { return !active() && st.TotalUnreadMessages() > 0 }, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Right(6), s.Top(7), s.Width(8), s.Height(8), s.Radius(4),
				s.Background(s.Palette.Danger),
			)
		})
	})
}
