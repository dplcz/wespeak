package views

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// The two libraries share a stable toolbar and independently scrolling panes.
// Changing the window width must not remount a search field or an active editor.
func libraryPage(st *store.AppStore, title string, actions, body func()) {
	compact := revBool(st, func() bool { return st.CompactMode })
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Align(s.Center),
		s.Padding(24, 28), s.When(compact, s.Padding(16)),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
	).Children(func() {
		ui.Column().Style(s.Width(s.Percent(100)), s.MaxWidth(960), s.Height(s.Fill), s.MinHeight(0), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.MinHeight(36), s.Gap(8)).Children(func() {
				ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold))
				actions()
			})
			ui.Divider()
			body()
		})
	})
}

func librarySplit(st *store.AppStore, master, detail func()) {
	compact := revBool(st, func() bool { return st.CompactMode })
	ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(
			s.Width(300), s.MinHeight(0), s.Gap(12), s.NoShrink(true),
			s.Padding(4, 20, 0, 0), s.When(compact, s.Width(224), s.Padding(4, 12, 0, 0)),
			s.BorderWidth(s.Pad(0, 1, 0, 0)), s.BorderColor(s.Palette.Border),
		).Children(master)
		ui.ScrollView().Style(
			s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(20),
			s.Padding(4, 12, 16, 28), s.When(compact, s.Padding(4, 8, 12, 16)),
		).Children(detail)
	})
}

func libraryList[T any](items *ui.Memo[[]T], sel *ui.Signal[string], key, label func(T) string, row func(T, ui.ListRow)) *ui.ListElement[T, string] {
	list := ui.List(items, key, row).Select(sel).RowLabel(label).
		SelectionColor(s.Palette.Accent.Alpha(0.12)).
		RowStyle(s.Of(s.Radius(6), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)))).
		EstimatedRowHeight(60).Style(s.Grow(1), s.MinHeight(0))
	// Filtering can move the selected item outside the previous scroll window.
	ui.Watch(sel.Get, func(id, _ string) {
		for i, item := range ui.Untrack(items.Get) {
			if key(item) == id {
				list.ScrollTo(i, 0)
				return
			}
		}
	})
	return list
}

func newBookmark(st *store.AppStore) {
	st.OpenNewBookmarkModal()
	st.Bump()
}

func BookmarksView(st *store.AppStore) {
	query := ui.NewSignal(st.BookmarkFilter)
	syncSignal(st, query, func() string { return st.BookmarkFilter })
	filtered := ui.NewMemoFunc(func() []service.BookmarkDTO {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return filterBookmarks(st.Bookmarks, query.Get())
	}, nil)
	search := func() {
		ui.SearchField(query).Placeholder("筛选书签…").OnChange(func() {
			st.BookmarkFilter = query.Peek()
			st.Bump()
		}).Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Height(34)).Tooltip("按名称、地址、昵称或备注筛选")
	}
	saveCurrent := func() {
		ui.Show(revBool(st, st.IsConnected), func() {
			ui.Button("收藏当前服务器").OnClick(st.SaveCurrentServerAsBookmark)
		})
	}
	empty := func() {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Gap(10)).Children(func() {
			ui.Show(revBool(st, func() bool { return len(st.Bookmarks) == 0 }), func() {
				ui.Icon(theme.IconBookmark).Style(s.Width(32), s.Height(32), s.TextColor(s.Palette.TextMuted))
				ui.Text("还没有保存的服务器书签").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold))
				ui.Text("保存服务器地址、昵称和默认频道，下次直接连接。").Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
				ui.PrimaryButton("新建第一个书签").OnClick(func() { newBookmark(st) })
			}, func() {
				ui.Text("没有找到匹配的书签").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold))
				ui.Button("清除筛选").OnClick(func() {
					query.Set("")
					st.BookmarkFilter = ""
					st.Bump()
				})
			})
		})
	}
	noMatch := func() bool { return len(filtered.Get()) == 0 }
	ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(14), s.Gap(12), s.MinHeight(0),
			bgColor(st, func(p *theme.Palette) s.Color { return p.Base })).Children(func() {
			saveCurrent()
			search()
			ui.Show(noMatch, empty, func() {
				ui.List(filtered, func(b service.BookmarkDTO) string { return b.ID }, func(b service.BookmarkDTO, _ ui.ListRow) {
					bookmarkCard(st, b)
				}).RowStyle(s.Of(s.Padding(0, 0, 10, 0))).EstimatedRowHeight(152).Style(s.Grow(1), s.MinHeight(0))
			})
		})
	}, func() {
		libraryPage(st, "服务器书签", func() {
			saveCurrent()
			ui.Show(revBool(st, func() bool { return len(st.Bookmarks) > 0 }), func() {
				ui.Button("新建书签").OnClick(func() { newBookmark(st) })
			})
		}, func() {
			ui.Show(revBool(st, func() bool { return len(st.Bookmarks) == 0 }), empty, func() {
				selected := ui.NewSignal("")
				current := ui.NewMemo(func() service.BookmarkDTO {
					key, items := selected.Get(), filtered.Get()
					for _, bm := range items {
						if bm.ID == key {
							return bm
						}
					}
					if len(items) > 0 {
						return items[0]
					}
					return service.BookmarkDTO{}
				})
				ui.Watch(func() string { return current.Get().ID }, func(id, _ string) { selected.Set(id) })
				librarySplit(st, func() {
					search()
					ui.Text(func() string {
						n := len(filtered.Get())
						if query.Get() != "" {
							return fmt.Sprintf("匹配 %d 个书签", n)
						}
						return fmt.Sprintf("共 %d 个书签", n)
					}).Style(s.FontSize(theme.SizeMeta), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
					libraryList(filtered, selected, func(b service.BookmarkDTO) string { return b.ID }, func(b service.BookmarkDTO) string { return b.Name }, func(b service.BookmarkDTO, row ui.ListRow) {
						bookmarkListRow(st, b, row)
					}).OnActivate(func(b service.BookmarkDTO) { connectSavedServer(st, b) })
				}, func() {
					ui.Show(noMatch, empty, func() {
						ui.DynamicOn(current.Get, func(b service.BookmarkDTO) {
							if b.ID != "" {
								bookmarkDetail(st, b)
							}
						})
					})
				})
			})
		})
	})
}

func connectSavedServer(st *store.AppStore, b service.BookmarkDTO) {
	if st.IsBookmarkCurrent(b) {
		st.Navigate(store.PageWorkspace)
		return
	}
	st.ConnectBookmark(b.ID)
}

func bookmarkListRow(st *store.AppStore, b service.BookmarkDTO, row ui.ListRow) {
	isCurrent := revBool(st, func() bool { return st.IsBookmarkCurrent(liveBookmark(st, b)) })
	ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Padding(11, 10)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(revStr(st, func() string { return liveBookmark(st, b).Name })).Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.SingleLine(true), s.When(row.Selected, s.TextColor(s.Palette.Accent))).TooltipTruncated()
			ui.Text(revStr(st, func() string { return liveBookmark(st, b).Address })).Style(s.FontSize(theme.SizeMeta), s.SingleLine(true), s.TextColor(s.Palette.TextMuted)).TooltipTruncated()
		})
		label := func() string {
			if isCurrent() {
				return "进入通话"
			}
			return "连接服务器"
		}
		ui.ButtonBase().Label(label).Tooltip(label).Style(
			s.Width(30), s.Height(30), s.NoShrink(true), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.Accent.Alpha(0.12))),
		).OnClick(func() { connectSavedServer(st, liveBookmark(st, b)) }).Children(func() {
			ui.Icon(theme.IconVoice).Style(s.Width(17), s.Height(17), s.TextColor(s.Palette.TextMuted), s.When(isCurrent, s.TextColor(s.Palette.Success)))
		})
	})
}

func bookmarkDetail(st *store.AppStore, b service.BookmarkDTO) {
	isCurrent := revBool(st, func() bool { return st.IsBookmarkCurrent(b) })
	ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(b.Name).Style(s.FontSize(theme.SizeTitle), s.FontWeight(s.Semibold), s.SingleLine(true)).TooltipTruncated()
			ui.Text(b.Address).Style(s.FontSize(theme.SizeBody), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Selectable().TooltipTruncated()
		})
		ui.Show(isCurrent, func() {
			ui.Text("已连接").Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.Success))
		})
		ui.PrimaryButton(func() string {
			if isCurrent() {
				return "进入通话"
			}
			return "连接"
		}).OnClick(func() { connectSavedServer(st, b) }).Style(s.MinWidth(96), s.Height(36), s.NoShrink(true))
	})
	ui.Divider()
	field := func(label string, value func() string) {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(theme.SizeBody), s.Width(90), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			ui.Text(value).Style(s.FontSize(theme.SizeBody), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Selectable().TooltipTruncated()
		})
	}
	ui.Column().Style(s.Gap(15)).Children(func() {
		field("本地身份", revStr(st, func() string {
			if b.IdentityID == "" {
				return "默认身份"
			}
			for _, item := range st.Identities {
				if item.ID == b.IdentityID {
					return item.Name
				}
			}
			return "身份不可用"
		}))
		field("昵称", func() string {
			if b.Nickname == "" {
				return "使用身份昵称"
			}
			return b.Nickname
		})
		field("默认频道", func() string {
			if b.DefaultChannel == "" {
				return "服务器默认频道"
			}
			return b.DefaultChannel
		})
		if b.HasServerPassword {
			field("服务器密码", func() string { return "已保存" })
		}
		if b.LastConnectedAt != nil && !b.LastConnectedAt.IsZero() {
			field("上次连接", func() string { return b.LastConnectedAt.Local().Format("2006-01-02 15:04") })
		}
	})
	if b.Notes != "" {
		ui.Divider()
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Text("备注").Style(s.FontSize(theme.SizeMeta), s.TextColor(s.Palette.TextMuted))
			ui.Text(b.Notes).Style(s.FontSize(theme.SizeBody), s.MaxWidth(560)).Selectable()
		})
	}
	ui.Divider()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Button("编辑书签").OnClick(func() { st.OpenEditBookmarkModal(b); st.Bump() })
		ui.Spacer()
		ui.Button("删除书签").OnClick(func() { confirmBookmarkDelete(st, b) }).Style(s.TextColor(s.Palette.Danger))
	})
}

func confirmBookmarkDelete(st *store.AppStore, b service.BookmarkDTO) {
	st.DeleteConfirm = store.DeleteConfirmState{
		Open: true, Title: "删除书签「" + b.Name + "」？", Message: "删除后将无法恢复，你可以随时重新添加该服务器。", Confirm: "确认删除",
		OnOK: func() { st.DeleteBookmark(b.ID) },
	}
	st.Bump()
}

func bookmarkCard(st *store.AppStore, bm service.BookmarkDTO) {
	isCurrent := revBool(st, func() bool {
		return st.IsBookmarkCurrent(liveBookmark(st, bm))
	})
	metaText := revStr(st, func() string {
		cur := liveBookmark(st, bm)
		meta := make([]string, 0, 3)
		if cur.Nickname != "" {
			meta = append(meta, "昵称："+cur.Nickname)
		}
		if cur.DefaultChannel != "" {
			meta = append(meta, "默认频道："+cur.DefaultChannel)
		}
		if cur.HasServerPassword {
			meta = append(meta, "含服务器密码")
		}
		return strings.Join(meta, " · ")
	})

	card := ui.Column().Key("bm-"+bm.ID).Style(
		s.Padding(14), s.Gap(10), s.Radius(8),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.When(isCurrent, s.Background(s.Palette.Accent.Alpha(0.10))),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(
				s.Width(32), s.Height(32), s.Radius(8),
				bgColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft }),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Icon(theme.IconServer).Style(s.Width(16), s.Height(16), fgColor(st, func(p *theme.Palette) s.Color { return p.Accent }))
			})
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Name })).Style(
					s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
					s.SingleLine(true),
				).TooltipTruncated()
				ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Address })).Style(
					s.FontSize(theme.SizeMeta),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					s.SingleLine(true),
				).TooltipTruncated()
			})
			ui.Show(isCurrent, func() {
				ui.Text("已连接").Style(
					s.FontSize(theme.SizeMeta), s.FontWeight(s.Semibold),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Talking }),
				)
			})
		})

		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Show(func() bool { return metaText() != "" }, func() {
				ui.Text(metaText).Style(s.FontSize(theme.SizeMeta), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.SingleLine(true))
			})
			ui.Show(revBool(st, func() bool { return liveBookmark(st, bm).Notes != "" }), func() {
				ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Notes })).Style(
					s.FontSize(theme.SizeMeta),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					s.MaxLines(2),
				)
			})
		})

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
			ui.PrimaryButton(func() string {
				if isCurrent() {
					return "进入通话"
				}
				return "连接"
			}).Style(s.Height(30)).OnClick(func() {
				connectSavedServer(st, liveBookmark(st, bm))
			})
			ui.Spacer()
			editBtn := ui.ButtonBase().Style(
				s.Width(30), s.Height(30), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
			).Tooltip("编辑书签").Label("编辑书签")
			editBtn.Children(func() {
				ui.Icon(theme.IconEdit).Style(s.Width(14), s.Height(14), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
			})
			editBtn.OnClick(func() {
				st.OpenEditBookmarkModal(liveBookmark(st, bm))
				st.Bump()
			})

			delBtn := ui.ButtonBase().Style(
				s.Width(30), s.Height(30), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.Danger.Alpha(0.16))),
			).Tooltip("删除书签").Label("删除书签")
			delBtn.Children(func() {
				ui.Icon(theme.IconTrash).Style(s.Width(14), s.Height(14), fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }))
			})
			delBtn.OnClick(func() { confirmBookmarkDelete(st, liveBookmark(st, bm)) })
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
