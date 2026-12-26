package views

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// BookmarksView renders the L2 server bookmarks page with search, card grid, one-click connect,
// create/edit/delete, and quick bookmarking of the currently connected server.
func BookmarksView(st *store.AppStore) {
	p := st.PaletteTokens()
	padY, padX, gap := float32(22), float32(28), float32(16)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(padY, padX), s.Gap(gap), s.Background(p.Base)).Children(func() {
		// Page header & toolbar (MobileTopBar already shows title and '+' on phone)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !st.PhoneMode {
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("服务器书签").Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(p.Text))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("保存常用服务器，点击卡片即可快速连接").Style(s.FontSize(13), s.TextColor(p.TextMuted))
				})
				if st.IsConnected() {
					ui.Button("收藏当前服务器").OnClick(func() {
						st.SaveCurrentServerAsBookmark()
					})
				}
				ui.PrimaryButton("新建书签").OnClick(func() {
					st.OpenNewBookmarkModal()
				})
			})
		} else if st.IsConnected() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button("收藏当前服务器").Style(s.Grow(1), s.Height(34)).OnClick(func() {
					st.SaveCurrentServerAsBookmark()
				})
			})
		}

		// Filter bar
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.PhoneMode {
				// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep st.BookmarkFilter in a *ui.Signal and pass it
				ui.SearchField(&st.BookmarkFilter).Placeholder("筛选书签…").Style(s.Grow(1), s.MinWidth(0))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d 个", len(st.Bookmarks)).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.NoShrink(true))
			} else {
				// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep st.BookmarkFilter in a *ui.Signal and pass it
				ui.SearchField(&st.BookmarkFilter).Placeholder("按名称、地址或备注筛选书签…").Style(s.Width(320))
				ui.Spacer()
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("共 %d 个书签", len(st.Bookmarks)).Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
			}
		})

		// Card grid
		filtered := filterBookmarks(st.Bookmarks, st.BookmarkFilter)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(filtered) == 0 {
			// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Grow(1), s.Padding(20, 16), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconBookmark).Style(s.Width(34), s.Height(34), s.TextColor(p.TextMuted))
				if len(st.Bookmarks) == 0 {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("还没有保存的服务器书签").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("新建一个常用服务器书签，下次一键进入语音频道").Style(s.FontSize(13), s.TextColor(p.TextMuted), s.TextAlign(s.Center))
					ui.PrimaryButton("新建第一个书签").OnClick(func() {
						st.OpenNewBookmarkModal()
					})
				} else {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("没有找到匹配的书签").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text))
				}
			})
			return
		}

		cols := 3
		if st.PhoneMode {
			cols = 1
		} else if st.CompactMode {
			cols = 2
		}
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(12)).Children(func() {
				for _, bm := range filtered {
					bookmarkCard(st, p, bm)
				}
			})
		})
	})
}

func bookmarkCard(st *store.AppStore, p *theme.Palette, bm service.BookmarkDTO) {
	isCurrent := st.IsBookmarkCurrent(bm)
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := ui.Column().Key("bm-"+bm.ID).Style(s.Padding(16), s.Gap(10), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if isCurrent {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		card.Border(1.5, p.Accent)
	} else if card.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		card.Background(p.Elevated)
	}
	card.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(32), s.Height(32), s.Radius(8), s.Background(p.AccentSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconServer).Style(s.Width(16), s.Height(16), s.TextColor(p.Accent))
			})
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(bm.Name).Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(bm.Address).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if isCurrent {
				// TODO(mygo 1.0): .TextColor(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.TalkingSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("已连接").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(p.Talking), s.Padding(2, 8), s.Radius(999), s.Background(p.TalkingSoft))
			}
		})

		ui.Column().Style(s.Gap(4)).Children(func() {
			meta := make([]string, 0, 3)
			if bm.Nickname != "" {
				meta = append(meta, "昵称："+bm.Nickname)
			}
			if bm.DefaultChannel != "" {
				meta = append(meta, "默认频道："+bm.DefaultChannel)
			}
			if bm.HasServerPassword {
				meta = append(meta, "含服务器密码")
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(meta) > 0 {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.SingleLine(true))
			}
			if bm.Notes != "" {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(bm.Notes).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.MaxLines(2))
			}
		})

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
			connectLabel := "连接"
			if isCurrent {
				connectLabel = "进入通话"
			}
			ui.PrimaryButton(connectLabel).Style(s.Height(30)).OnClick(func() {
				if isCurrent {
					st.Navigate(store.PageWorkspace)
				} else {
					st.ConnectBookmark(bm.ID)
				}
			})
			ui.Spacer()
			editBtn := ui.ButtonBase().Style(s.Width(30), s.Height(30), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("编辑书签").Label("编辑书签")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if editBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				editBtn.Background(p.Hover)
			}
			editBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconEdit).Style(s.Width(14), s.Height(14), s.TextColor(p.TextSecondary))
			})
			editBtn.OnClick(func() {
				st.OpenEditBookmarkModal(bm)
			})

			delBtn := ui.ButtonBase().Style(s.Width(30), s.Height(30), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("删除书签").Label("删除书签")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if delBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				delBtn.Background(p.DangerSoft)
			}
			delBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconTrash).Style(s.Width(14), s.Height(14), s.TextColor(p.Danger))
			})
			// TODO(mygo 1.0): this handler changes st.DeleteConfirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			delBtn.OnClick(func() {
				id := bm.ID
				name := bm.Name
				st.DeleteConfirm = store.DeleteConfirmState{
					Open:    true,
					Title:   "删除书签「" + name + "」？",
					Message: "删除后将无法恢复，你可以随时重新添加该服务器。",
					Confirm: "确认删除",
					OnOK:    func() { st.DeleteBookmark(id) },
				}
			})
		})
	})
}

func filterBookmarks(list []service.BookmarkDTO, query string) []service.BookmarkDTO {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return list
	}
	out := make([]service.BookmarkDTO, 0, len(list))
	for _, bm := range list {
		if strings.Contains(strings.ToLower(bm.Name), q) ||
			strings.Contains(strings.ToLower(bm.Address), q) ||
			strings.Contains(strings.ToLower(bm.Notes), q) ||
			strings.Contains(strings.ToLower(bm.Nickname), q) {
			out = append(out, bm)
		}
	}
	return out
}
