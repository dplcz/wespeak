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

// BookmarksView renders the L2 server bookmarks page with search, card grid, one-click connect,
// create/edit/delete, and quick bookmarking of the currently connected server.
func BookmarksView(st *store.AppStore) {
	filterSig := ui.NewSignal(st.BookmarkFilter)
	syncSignal(st, filterSig, func() string { return st.BookmarkFilter })

	filtered := ui.NewMemoFunc(func() []service.BookmarkDTO {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return filterBookmarks(st.Bookmarks, filterSig.Get())
	}, nil)

	pad := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 14
		}
		return 22
	}
	padX := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 14
		}
		return 28
	}
	gap := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 12
		}
		return 16
	}

	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0),
		s.PaddingY(pad), s.PaddingX(padX), s.Gap(gap),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
	).Children(func() {
		// Page header & toolbar (MobileTopBar already shows title and '+' on phone)
		ui.Show(revBool(st, func() bool { return !st.PhoneMode }), func() {
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text("服务器书签").Style(s.FontSize(22), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
					ui.Text("保存常用服务器，点击卡片即可快速连接").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
				})
				ui.Show(revBool(st, st.IsConnected), func() {
					ui.Button("收藏当前服务器").OnClick(func() {
						st.SaveCurrentServerAsBookmark()
					})
				})
				ui.PrimaryButton("新建书签").OnClick(func() {
					st.OpenNewBookmarkModal()
					st.Bump()
				})
			})
		}, func() {
			ui.Show(revBool(st, st.IsConnected), func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Button("收藏当前服务器").Style(s.Grow(1), s.Height(34)).OnClick(func() {
						st.SaveCurrentServerAsBookmark()
					})
				})
			})
		})

		// Filter bar (mounted once per phone/desktop mode so SearchField keeps focus on Revision ticks)
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
				ui.SearchField(filterSig).Placeholder("筛选书签…").OnChange(func() {
					st.BookmarkFilter = filterSig.Peek()
					st.Bump()
				}).Style(s.Grow(1), s.MinWidth(0))
				ui.Text(revStr(st, func() string { return fmt.Sprintf("%d 个", len(st.Bookmarks)) })).Style(
					s.FontSize(12),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					s.NoShrink(true),
				)
			}, func() {
				ui.SearchField(filterSig).Placeholder("按名称、地址或备注筛选书签…").OnChange(func() {
					st.BookmarkFilter = filterSig.Peek()
					st.Bump()
				}).Style(s.Width(320))
				ui.Spacer()
				ui.Text(revStr(st, func() string { return fmt.Sprintf("共 %d 个书签", len(st.Bookmarks)) })).Style(
					s.FontSize(12.5),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
				)
			})
		})

		// Card grid or empty state
		ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
			ui.Column().Style(
				s.Grow(1), s.Padding(20, 16), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Radius(12),
				bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
				s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
			).Children(func() {
				ui.Icon(theme.IconBookmark).Style(s.Width(34), s.Height(34), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
				ui.Show(revBool(st, func() bool { return len(st.Bookmarks) == 0 }), func() {
					ui.Text("还没有保存的服务器书签").Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
					ui.Text("新建一个常用服务器书签，下次一键进入语音频道").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.TextAlign(s.Center))
					ui.PrimaryButton("新建第一个书签").OnClick(func() {
						st.OpenNewBookmarkModal()
						st.Bump()
					})
				}, func() {
					ui.Text("没有找到匹配的书签").Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				})
			})
		}, func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Box().Style(
					s.Columns(func() s.TrackList {
						if st.Revision != nil {
							st.Revision.Get()
						}
						cols := 3
						if st.PhoneMode {
							cols = 1
						} else if st.CompactMode {
							cols = 2
						}
						return s.Repeat(cols, s.Fr(1))
					}),
					s.Gap(12),
				).Children(func() {
					ui.For(filtered, func(bm service.BookmarkDTO) string { return bm.ID }, func(bm service.BookmarkDTO) {
						bookmarkCard(st, bm)
					})
				})
			})
		})
	})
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
		s.Padding(16), s.Gap(10), s.Radius(12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.BorderWidth(func() float32 {
			if isCurrent() {
				return 1.5
			}
			return 1
		}),
		s.BorderColor(func() s.Color {
			p := pal(st)
			if isCurrent() {
				return p.Accent
			}
			return p.Border
		}),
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
					s.FontSize(14.5), s.FontWeight(s.Bold),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
					s.SingleLine(true),
				)
				ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Address })).Style(
					s.FontSize(12),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					s.SingleLine(true),
				)
			})
			ui.Show(isCurrent, func() {
				ui.Text("已连接").Style(
					s.FontSize(11), s.FontWeight(s.Bold),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Talking }),
					s.Padding(2, 8), s.Radius(999),
					bgColor(st, func(p *theme.Palette) s.Color { return p.TalkingSoft }),
				)
			})
		})

		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Show(func() bool { return metaText() != "" }, func() {
				ui.Text(metaText).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.SingleLine(true))
			})
			ui.Show(revBool(st, func() bool { return liveBookmark(st, bm).Notes != "" }), func() {
				ui.Text(revStr(st, func() string { return liveBookmark(st, bm).Notes })).Style(
					s.FontSize(12),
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
				cur := liveBookmark(st, bm)
				if st.IsBookmarkCurrent(cur) {
					st.Navigate(store.PageWorkspace)
				} else {
					st.ConnectBookmark(cur.ID)
				}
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
			delBtn.OnClick(func() {
				cur := liveBookmark(st, bm)
				id := cur.ID
				name := cur.Name
				st.DeleteConfirm = store.DeleteConfirmState{
					Open:    true,
					Title:   "删除书签「" + name + "」？",
					Message: "删除后将无法恢复，你可以随时重新添加该服务器。",
					Confirm: "确认删除",
					OnOK:    func() { st.DeleteBookmark(id) },
				}
				st.Bump()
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
