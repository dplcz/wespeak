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
	ui.Column().Style(
		s.Width(56),
		s.NoShrink(true),
		s.Padding(10, 0, 10, 0),
		s.Gap(6),
		s.Align(s.Center),
		s.Background(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Rail }),
		s.BorderColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().BorderSubtle }),
		s.BorderWidth(0, 1, 0, 0),
	).Children(func() {
		for _, item := range topNavItems {
			renderNavButton(st, item, item.page == store.PageWorkspace)
		}
		ui.Spacer()
		renderNavButton(st, navItem{
			page:  store.PageSettings,
			label: "设置",
			icon:  theme.IconSettings,
		}, false)
	})
}

func renderNavButton(st *store.AppStore, item navItem, isWorkspace bool) {
	isActive := func() bool {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.ActivePage == item.page
	}
	hoverBG := s.LightDark(theme.ForDark(false).Hover, theme.ForDark(true).Hover)
	hoverFG := s.LightDark(theme.ForDark(false).Text, theme.ForDark(true).Text)

	ui.Box().Key(string(item.page)).Style(s.Width(42), s.Height(42), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.ButtonBase().Style(
			s.Width(40),
			s.Height(40),
			s.Radius(10),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBG), s.TextColor(hoverFG)),
			s.Dynamic(func() s.Attr {
				if st.Revision != nil {
					st.Revision.Get()
				}
				p := st.PaletteTokens()
				if isActive() {
					return s.Background(p.AccentSoft)
				}
				return s.Background(s.Transparent)
			}),
		).Tooltip(item.label).Label(item.label).Children(func() {
			ui.Icon(item.icon).Style(s.Width(19), s.Height(19), s.TextColor(func() s.Color {
				if st.Revision != nil {
					st.Revision.Get()
				}
				p := st.PaletteTokens()
				if isActive() {
					return p.Accent
				}
				return p.TextMuted
			}))
		}).OnClick(func() {
			st.Navigate(item.page)
		})

		// Active left indicator pill
		ui.Show(isActive, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Left(-7),
				s.Top(10),
				s.Width(3),
				s.Height(20),
				s.Radius(2),
				s.Background(func() s.Color {
					if st.Revision != nil {
						st.Revision.Get()
					}
					return st.PaletteTokens().Accent
				}),
			)
		})

		if isWorkspace {
			ui.Show(func() bool {
				if st.Revision != nil {
					st.Revision.Get()
				}
				return st.IsConnected()
			}, func() {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Right(3),
					s.Bottom(3),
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
				return st.TotalUnreadMessages() > 0 && !isActive()
			}, func() {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Right(3),
					s.Top(3),
					s.Width(8),
					s.Height(8),
					s.Radius(4),
					s.Background(func() s.Color {
						if st.Revision != nil {
							st.Revision.Get()
						}
						return st.PaletteTokens().Danger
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
		}
	})
}
