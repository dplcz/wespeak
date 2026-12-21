package views

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// BookmarksView renders the L2 server bookmarks page with search, card grid, one-click connect,
// create/edit/delete, and quick bookmarking of the currently connected server.
func BookmarksView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	padY, padX, gap := float32(22), float32(28), float32(16)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	ui.Column(c).Fill().MinHeight(0).Padding(padY, padX).Gap(gap).Background(p.Base).Children(func() {
		// Page header & toolbar (MobileTopBar already shows title and '+' on phone)
		if !st.PhoneMode {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, "服务器书签").FontSize(22).Bold().TextColor(p.Text)
					ui.Text(c, "保存常用服务器，点击卡片即可快速连接").FontSize(13).TextColor(p.TextMuted)
				})
				if st.IsConnected() {
					if ui.Button(c, "收藏当前服务器").Clicked() {
						st.SaveCurrentServerAsBookmark()
					}
				}
				if ui.PrimaryButton(c, "新建书签").Clicked() {
					st.OpenNewBookmarkModal()
				}
			})
		} else if st.IsConnected() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Button(c, "收藏当前服务器").Grow(1).Height(34).Clicked() {
					st.SaveCurrentServerAsBookmark()
				}
			})
		}

		// Filter bar
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if st.PhoneMode {
				ui.SearchField(c, &st.BookmarkFilter).Placeholder("筛选书签…").Grow(1).MinWidth(0)
				ui.Textf(c, "%d 个", len(st.Bookmarks)).FontSize(12).TextColor(p.TextMuted).Shrink(0)
			} else {
				ui.SearchField(c, &st.BookmarkFilter).Placeholder("按名称、地址或备注筛选书签…").Width(320)
				ui.Spacer(c)
				ui.Textf(c, "共 %d 个书签", len(st.Bookmarks)).FontSize(12.5).TextColor(p.TextMuted)
			}
		})

		// Card grid
		filtered := filterBookmarks(st.Bookmarks, st.BookmarkFilter)
		if len(filtered) == 0 {
			ui.Column(c).Grow(1).Padding(20, 16).Center().Gap(10).Radius(12).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
				ui.Icon(c, theme.IconBookmark).Size(34, 34).TextColor(p.TextMuted)
				if len(st.Bookmarks) == 0 {
					ui.Text(c, "还没有保存的服务器书签").FontSize(15).Bold().TextColor(p.Text)
					ui.Text(c, "新建一个常用服务器书签，下次一键进入语音频道").FontSize(13).TextColor(p.TextMuted).TextAlign(ui.Center)
					if ui.PrimaryButton(c, "新建第一个书签").Clicked() {
						st.OpenNewBookmarkModal()
					}
				} else {
					ui.Text(c, "没有找到匹配的书签").FontSize(15).Bold().TextColor(p.Text)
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
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Grid(c).Columns(cols).Gap(12).Children(func() {
				for _, bm := range filtered {
					bookmarkCard(c, st, p, bm)
				}
			})
		})
	})
}

func bookmarkCard(c *ui.Context, st *store.AppStore, p *theme.Palette, bm service.BookmarkDTO) {
	isCurrent := st.IsConnected() && st.Session().BookmarkID == bm.ID
	card := ui.Column(c.Key("bm-"+bm.ID)).Padding(16).Gap(10).Radius(12).Background(p.Surface).Border(1, p.Border)
	if isCurrent {
		card.Border(1.5, p.Accent)
	} else if card.Hovered() {
		card.Background(p.Elevated)
	}
	card.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(32, 32).Radius(8).Background(p.AccentSoft).Center().Shrink(0).Children(func() {
				ui.Icon(c, theme.IconServer).Size(16, 16).TextColor(p.Accent)
			})
			ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, bm.Name).FontSize(14.5).Bold().TextColor(p.Text).SingleLine()
				ui.Text(c, bm.Address).FontSize(12).TextColor(p.TextMuted).SingleLine()
			})
			if isCurrent {
				ui.Text(c, "已连接").FontSize(11).Bold().TextColor(p.Talking).Padding(2, 8).Radius(999).Background(p.TalkingSoft)
			}
		})

		ui.Column(c).Gap(4).Children(func() {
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
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(12).TextColor(p.TextSecondary).SingleLine()
			}
			if bm.Notes != "" {
				ui.Text(c, bm.Notes).FontSize(12).TextColor(p.TextMuted).MaxLines(2)
			}
		})

		ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
			connectLabel := "连接"
			if isCurrent {
				connectLabel = "进入通话"
			}
			if ui.PrimaryButton(c, connectLabel).Height(30).Clicked() {
				if isCurrent {
					st.Navigate(store.PageWorkspace)
				} else {
					st.ConnectBookmark(bm.ID)
				}
			}
			ui.Spacer(c)
			editBtn := ui.ButtonBase(c).Size(30, 30).Radius(7).Center().Cursor(ui.CursorPointer).Tooltip("编辑书签").Label("编辑书签")
			if editBtn.Hovered() {
				editBtn.Background(p.Hover)
			}
			editBtn.Children(func() { ui.Icon(c, theme.IconEdit).Size(14, 14).TextColor(p.TextSecondary) })
			if editBtn.Clicked() {
				st.OpenEditBookmarkModal(bm)
			}

			delBtn := ui.ButtonBase(c).Size(30, 30).Radius(7).Center().Cursor(ui.CursorPointer).Tooltip("删除书签").Label("删除书签")
			if delBtn.Hovered() {
				delBtn.Background(p.DangerSoft)
			}
			delBtn.Children(func() { ui.Icon(c, theme.IconTrash).Size(14, 14).TextColor(p.Danger) })
			if delBtn.Clicked() {
				id := bm.ID
				name := bm.Name
				st.DeleteConfirm = store.DeleteConfirmState{
					Open:    true,
					Title:   "删除书签「" + name + "」？",
					Message: "删除后将无法恢复，你可以随时重新添加该服务器。",
					Confirm: "确认删除",
					OnOK:    func() { st.DeleteBookmark(id) },
				}
			}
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
