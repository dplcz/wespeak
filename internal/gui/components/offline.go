package components

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

var mailIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="3"/><path d="m3 6 9 7 9-7"/></svg>`))

// OfflineInboxButton uses the count already supplied by the server. Rendering
// the toolbar never requests headers, bodies, or changes read flags.
func OfflineInboxButton(st *store.AppStore) {
	ui.Show(func() bool {
		st.Revision.Get()
		return st.IsConnected()
	}, func() {
		b := ui.ButtonBase().Key("offline-inbox").Style(
			s.Width(34),
			s.Height(32),
			s.NoShrink(true),
			s.Radius(8),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				st.Revision.Get()
				return s.Hover(s.Background(st.PaletteTokens().Hover))
			}),
		).Label("离线消息").Tooltip(func() string {
			st.Revision.Get()
			if count := st.Session().OfflineUnread(); count > 0 {
				return fmt.Sprintf("离线消息 · %d 条未读", count)
			}
			return "离线消息"
		})
		b.Children(func() {
			ui.Icon(mailIcon).Style(
				s.Width(18),
				s.Height(18),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
			ui.Show(func() bool {
				st.Revision.Get()
				return st.Session().OfflineUnread() > 0
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					count := st.Session().OfflineUnread()
					if count > 99 {
						return "99+"
					}
					return fmt.Sprint(count)
				}).Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Padding(0, 3),
					s.FontSize(10),
					s.FontWeight(s.Bold),
					s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
					s.TextColor(s.RGB(255, 255, 255)),
					s.Radius(8),
					s.SingleLine(true),
				)
			})
		})
		b.OnClick(func() {
			st.OpenOfflineInbox()
		})
	})
}

type offlineModalKey struct {
	inbox   *store.OfflineInbox
	compose bool
	itemID  uint32
}

func offlineModal(st *store.AppStore) {
	c := ui.Current()
	open := ui.NewSignal(false)

	ui.Watch(func() bool {
		st.Revision.Get()
		sess := st.Session()
		return st.IsConnected() && sess.Inbox != nil && sess.Inbox.Open
	}, func(v, _ bool) {
		sess := st.Session()
		if !st.IsConnected() && sess.Inbox != nil {
			sess.Inbox = nil
			if open.Peek() {
				open.Set(false)
			}
			st.Bump()
			return
		}
		if open.Peek() != v {
			open.Set(v)
		}
	})

	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v {
			sess := st.Session()
			if sess.Inbox != nil {
				sess.Inbox = nil
				st.Bump()
			}
		}
	})

	ui.Dialog(open, func(panel ui.Element) {
		size := c.Size()
		panelHeight := func() float32 {
			return min(float32(320), max(float32(120), size.Get().Height-280))
		}
		modalBody(st, 490, 12, func() {
			ui.Row().Style(s.Gap(7), s.Align(s.Center)).Children(func() {
				ui.Icon(mailIcon).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
				)
				ui.Text(func() string {
					st.Revision.Get()
					if m := st.Session().Inbox; m != nil && m.Compose {
						return "写离线消息"
					}
					return "离线消息"
				}).Style(s.FontSize(16), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Show(func() bool {
					st.Revision.Get()
					m := st.Session().Inbox
					return m != nil && m.Busy
				}, func() {
					ui.Spinner()
				})
				closeBtn := ui.ButtonBase().Style(
					s.Width(30),
					s.Height(30),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
				).Label("关闭信箱")
				closeBtn.Children(func() {
					ui.Icon(theme.IconClose).Style(
						s.Width(15),
						s.Height(15),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				})
				closeBtn.OnClick(func() {
					if m := st.Session().Inbox; m != nil {
						m.Open = false
					}
					open.Set(false)
					st.Session().Inbox = nil
					st.Bump()
				})
			})
			ui.Show(func() bool {
				st.Revision.Get()
				m := st.Session().Inbox
				return m != nil && m.Error != ""
			}, func() {
				ui.Text(func() string {
					st.Revision.Get()
					if m := st.Session().Inbox; m != nil {
						return m.Error
					}
					return ""
				}).Style(
					s.FontSize(12.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
			})
			ui.DynamicOn(func() offlineModalKey {
				st.Revision.Get()
				m := st.Session().Inbox
				if m == nil {
					return offlineModalKey{}
				}
				return offlineModalKey{
					inbox:   m,
					compose: m.Compose,
					itemID:  m.Item.ID,
				}
			}, func(k offlineModalKey) {
				if k.inbox == nil {
					return
				}
				switch {
				case k.compose:
					offlineCompose(st, k.inbox)
				case k.itemID != 0:
					offlineDetail(st, k.inbox, panelHeight)
				default:
					offlineList(st, k.inbox, panelHeight)
				}
			})
		})
	})
}

func offlineHeaderByID(m *store.OfflineInbox, id uint32) (service.OfflineMessageHeader, bool) {
	for _, row := range m.Messages {
		if row.ID == id {
			return row, true
		}
	}
	return service.OfflineMessageHeader{}, false
}

func offlineList(st *store.AppStore, m *store.OfflineInbox, h func() float32) {
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(func() string {
			st.Revision.Get()
			return fmt.Sprintf("%d 条未读", st.Session().OfflineUnread())
		}).Style(
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			s.FontSize(12.5),
			s.Grow(1),
			s.MinWidth(0),
			s.SingleLine(true),
		)
		ui.Button("刷新").Disabled(func() bool {
			st.Revision.Get()
			return m.Busy
		}).OnClick(func() {
			st.RefreshOfflineInbox()
		})
		ui.PrimaryButton("写消息").Disabled(func() bool {
			st.Revision.Get()
			return m.Busy
		}).OnClick(func() {
			st.ComposeOfflineMessage("")
		})
	})
	ui.Show(func() bool {
		st.Revision.Get()
		return len(m.Messages) == 0
	}, func() {
		ui.Column().Style(s.Height(h), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(func() string {
				st.Revision.Get()
				if m.Busy {
					return "正在加载收件箱…"
				}
				if m.Error == "" {
					return "暂无离线消息"
				}
				return ""
			}).Style(s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })))
		})
	}, func() {
		ui.List(func() []service.OfflineMessageHeader {
			st.Revision.Get()
			return m.Messages
		}, func(row service.OfflineMessageHeader) uint32 {
			return row.ID
		}, func(row service.OfflineMessageHeader, r ui.ListRow) {
			rowID := row.ID
			cur := func() service.OfflineMessageHeader {
				if h, ok := offlineHeaderByID(m, rowID); ok {
					return h
				}
				return row
			}
			b := ui.ButtonBase().Style(
				s.Padding(10, 8),
				s.Gap(8),
				s.Radius(8),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					st.Revision.Get()
					return s.Hover(s.Background(st.PaletteTokens().Hover))
				}),
			).Label(func() string {
				st.Revision.Get()
				return offlineSubject(cur().Subject)
			}).Disabled(func() bool {
				st.Revision.Get()
				return m.Busy
			})
			b.Children(func() {
				ui.Box().Style(
					s.Width(7),
					s.Height(7),
					s.Radius(4),
					s.NoShrink(true),
					s.Background(func() s.Color {
						st.Revision.Get()
						if cur().Read {
							return s.Transparent
						}
						return st.PaletteTokens().Accent
					}),
				)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(func() string {
						st.Revision.Get()
						return offlineSubject(cur().Subject)
					}).Style(
						s.SingleLine(true),
						s.FontSize(14),
						s.FontWeight(func() s.Weight {
							st.Revision.Get()
							return s.Weight(chooseWeight(!cur().Read, 600, 400))
						}),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
					)
					ui.Text(func() string {
						st.Revision.Get()
						return cur().SenderUID
					}).Style(
						s.SingleLine(true),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						s.FontSize(11.5),
					)
				})
				ui.Show(func() bool {
					st.Revision.Get()
					return !cur().SentAt.IsZero()
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						return cur().SentAt.Local().Format("01-02 15:04")
					}).Style(
						s.FontFeatures("tnum"),
						s.FontSize(11),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						s.NoShrink(true),
					)
				})
			})
			b.OnClick(func() {
				st.ReadOfflineMessage(rowID)
			})
		}).Style(s.Height(h), s.Gap(3))
	})
}

func offlineSubject(subject string) string {
	if strings.TrimSpace(subject) == "" {
		return "（无主题）"
	}
	return subject
}

func offlineDetail(st *store.AppStore, m *store.OfflineInbox, h func() float32) {
	row, ok := m.CurrentHeader()
	if !ok {
		return
	}
	cur := func() service.OfflineMessageHeader {
		if hdr, found := m.CurrentHeader(); found {
			return hdr
		}
		return row
	}
	ui.ScrollView().Style(s.Height(h), s.Gap(7)).Children(func() {
		ui.Text(func() string {
			st.Revision.Get()
			return offlineSubject(cur().Subject)
		}).Style(
			s.FontWeight(s.Bold),
			s.FontSize(15),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
		).Selectable()
		ui.Text(func() string {
			st.Revision.Get()
			return "来自 " + cur().SenderUID
		}).Style(
			s.FontSize(12),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
		).Selectable()
		ui.Show(func() bool {
			st.Revision.Get()
			return !cur().SentAt.IsZero()
		}, func() {
			ui.Text(func() string {
				st.Revision.Get()
				return cur().SentAt.Local().Format("2006-01-02 15:04")
			}).Style(
				s.FontSize(12),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
			)
		})
		ui.Text(func() string {
			st.Revision.Get()
			return m.Item.Message
		}).Style(
			s.FontSize(14),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
		).Selectable()
	})
	ui.Show(func() bool {
		st.Revision.Get()
		return m.ConfirmDelete
	}, func() {
		ui.Text("删除这条离线消息后将无法恢复。").Style(
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
			s.FontSize(13),
		)
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("取消").Disabled(func() bool {
				st.Revision.Get()
				return m.Busy
			}).OnClick(func() {
				st.BackOfflineInbox()
			})
			ui.PrimaryButton("确认删除").Disabled(func() bool {
				st.Revision.Get()
				return m.Busy
			}).OnClick(func() {
				st.DeleteOfflineMessage()
			})
		})
	}, func() {
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Button("返回").Disabled(func() bool {
				st.Revision.Get()
				return m.Busy
			}).OnClick(func() {
				st.BackOfflineInbox()
			})
			ui.Spacer()
			ui.Button(func() string {
				st.Revision.Get()
				if cur().Read {
					return "标为未读"
				}
				return "标为已读"
			}).Disabled(func() bool {
				st.Revision.Get()
				return m.Busy
			}).OnClick(func() {
				st.ToggleOfflineRead()
			})
			ui.Button("删除").Disabled(func() bool {
				st.Revision.Get()
				return m.Busy
			}).OnClick(func() {
				m.ConfirmDelete = true
				m.Error = ""
				st.Bump()
			})
			ui.PrimaryButton("回复").Disabled(func() bool {
				st.Revision.Get()
				return m.Busy || cur().SenderUID == ""
			}).OnClick(func() {
				hdr := cur()
				st.ComposeOfflineMessage(hdr.SenderUID)
				m.Draft.Subject = hdr.Subject
				if !strings.HasPrefix(strings.ToLower(hdr.Subject), "re:") {
					m.Draft.Subject = "Re: " + hdr.Subject
				}
				st.Bump()
			})
		})
	})
}

func offlineCompose(st *store.AppStore, m *store.OfflineInbox) {
	d := &m.Draft
	targetUID := overlaySync(st, func() string { return d.TargetUID }, func(v string) { d.TargetUID = v })
	subject := overlaySync(st, func() string { return d.Subject }, func(v string) { d.Subject = v })
	message := overlaySync(st, func() string { return d.Message }, func(v string) { d.Message = v })
	busy := func() bool {
		st.Revision.Get()
		return m.Busy
	}

	overlayLabeledField(st, "收件人 UID", func() {
		ui.TextInput(targetUID).Placeholder("粘贴对方的身份 UID").Key("offline-to").Label("收件人身份").Style(s.Width(s.Percent(100))).Disabled(busy)
	})
	overlayLabeledField(st, "主题", func() {
		ui.TextInput(subject).Key("offline-subject").Label("消息主题").Style(s.Width(s.Percent(100))).Disabled(busy)
	})
	overlayLabeledField(st, "正文", func() {
		ui.TextArea(message).Key("offline-message").Label("消息正文").Style(s.Width(s.Percent(100)), s.Height(120)).Disabled(busy)
	})
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		ui.Button("取消").Disabled(busy).OnClick(func() {
			st.BackOfflineInbox()
		})
		ui.PrimaryButton("发送").Disabled(busy).OnClick(func() {
			st.SendOfflineMessage()
		})
	})
}
