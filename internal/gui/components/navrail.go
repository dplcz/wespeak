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
	{page: store.PageAudio, label: "音频设置", icon: theme.IconSliders},
}

// NavRail renders the 56px L1 primary icon navigation rail.
func NavRail(st *store.AppStore) {
	p := st.PaletteTokens()
	unread := st.TotalUnreadMessages()

	// TODO(mygo 1.0): .Background(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(56), s.NoShrink(true), s.Padding(10, 0, 10, 0), s.Gap(6), s.Align(s.Center), s.Background(p.Rail), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 1, 0, 0)).Children(func() {
		for _, item := range topNavItems {
			renderNavButton(st, p, item, item.page == store.PageWorkspace && st.IsConnected(), item.page == store.PageWorkspace && unread > 0)
		}
		ui.Spacer()
		renderNavButton(st, p, navItem{
			page:  store.PageSettings,
			label: "设置",
			icon:  theme.IconSettings,
		}, false, false)
	})
}

func renderNavButton(st *store.AppStore, p *theme.Palette, item navItem, showOnlineDot, showUnreadDot bool) {
	active := st.ActivePage == item.page
	wrap := ui.Box().Key(string(item.page)).Style(s.Width(42), s.Height(42), s.Align(s.Center), s.Justify(s.Center))
	wrap.Children(func() {
		btn := ui.ButtonBase().Style(s.Width(40), s.Height(40), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
			Tooltip(item.label).Label(item.label)
		iconColor := p.TextMuted
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if active {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			btn.Background(p.AccentSoft)
			iconColor = p.Accent
		} else if btn.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			btn.Background(p.Hover)
			iconColor = p.Text
		}
		btn.Children(func() {
			// TODO(mygo 1.0): .TextColor(iconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(item.icon).Style(s.Width(19), s.Height(19), s.TextColor(iconColor))
		})
		btn.OnClick(func() {
			st.Navigate(item.page)
		})

		// Active left indicator pill
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if active {
			// TODO(mygo 1.0): .Background(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Position(s.Absolute), s.Left(-7), s.Top(10), s.Width(3), s.Height(20), s.Radius(2), s.Background(p.Accent))
		}
		if showOnlineDot {
			dotColor := p.Talking
			if st.Voice.OutputMuted || st.Voice.InputMuted {
				dotColor = p.Danger
			}
			// TODO(mygo 1.0): .Background(dotColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Position(s.Absolute), s.Right(3), s.Bottom(3), s.Width(8), s.Height(8), s.Radius(4), s.Background(dotColor), s.BorderWidth(1.5), s.BorderColor(p.Rail))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if showUnreadDot && !active {
			// TODO(mygo 1.0): .Background(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Rail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Position(s.Absolute), s.Right(3), s.Top(3), s.Width(8), s.Height(8), s.Radius(4), s.Background(p.Danger), s.BorderWidth(1.5), s.BorderColor(p.Rail))
		}
	})
}
