package components

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

type clientDBViewKey struct {
	modal         *store.ClientDBModalState
	hasSelected   bool
	selectedDBID  uint64
	selectedCID   uint16
	confirmDelete bool
}

func clientDBModal(st *store.AppStore) {
	open := ui.NewSignal(false)

	ui.Watch(func() bool {
		st.Revision.Get()
		m := st.ClientDBModal
		return m != nil && m.Open && st.IsConnected() && m.SessionID == st.ActiveSessionID
	}, func(v, _ bool) {
		if !v && st.ClientDBModal != nil {
			st.CloseClientDBModal()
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
		if prev && !v && st.ClientDBModal != nil {
			st.CloseClientDBModal()
			st.Bump()
		}
	})

	ui.Dialog(open, func(panel ui.Element) {
		size := ui.Current().Size()
		width := func() float32 {
			return min(float32(510), max(float32(240), size.Get().Width-80))
		}
		ui.DynamicOn(func() clientDBViewKey {
			st.Revision.Get()
			m := st.ClientDBModal
			if m == nil || !m.Open {
				return clientDBViewKey{}
			}
			k := clientDBViewKey{modal: m, confirmDelete: m.ConfirmDelete}
			if m.Selected != nil {
				k.hasSelected = true
				k.selectedDBID = m.Selected.DatabaseID
				k.selectedCID = m.Selected.ClientID
			}
			return k
		}, func(k clientDBViewKey) {
			m := k.modal
			if m == nil {
				return
			}
			clientDBModalBody(st, width, 10, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					title := "成员数据库与检索"
					if k.hasSelected {
						title = "成员详情"
					}
					ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0))
					ui.Show(func() bool {
						st.Revision.Get()
						return m.Busy
					}, func() {
						ui.Spinner()
					})
					if k.hasSelected {
						ui.Show(func() bool {
							st.Revision.Get()
							return !m.Busy
						}, func() {
							ui.Button("返回").OnClick(func() {
								st.BackClientDBModal()
								st.Bump()
							})
						})
					}
					ui.Button("关闭").OnClick(func() {
						st.CloseClientDBModal()
						open.Set(false)
						st.Bump()
					})
				})
				ui.Show(func() bool {
					st.Revision.Get()
					return m.Error != ""
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						return m.Error
					}).Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
					)
				})
				ui.Show(func() bool {
					st.Revision.Get()
					return m.Notice != ""
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						return m.Notice
					}).Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
					)
				})
				if !k.hasSelected {
					clientDBSearch(st, m)
				} else if m.Selected != nil {
					clientDBDetail(st, m, *m.Selected)
				}
			})
		})
	})
}

func clientDBSearch(st *store.AppStore, m *store.ClientDBModalState) {
	c := ui.Current()
	modes := []string{"nickname", "uid", "online", "online_uid", "channel"}
	labels := []string{"数据库 · 昵称", "数据库 · UID", "在线成员 · 昵称", "在线成员 · UID", "频道名称"}
	hints := []string{"输入昵称，留空可浏览数据库", "输入完整 UID", "输入在线昵称", "输入完整 UID", "输入频道名称"}

	localRev := ui.NewSignal[uint64](0)
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }

	modeIdx := func() int {
		for i, v := range modes {
			if m.Mode == v {
				return i
			}
		}
		return 0
	}

	labelSig := overlaySync(st, func() string {
		return labels[modeIdx()]
	}, func(sel string) {
		for i, v := range labels {
			if sel == v {
				if m.Mode != modes[i] {
					m.Mode = modes[i]
					m.Searched, m.Error, m.Notice = false, "", ""
					bumpLocal()
				}
				break
			}
		}
	})
	patternSig := overlaySync(st, func() string {
		return m.Pattern
	}, func(v string) {
		m.Pattern = v
		bumpLocal()
	})
	busy := func() bool {
		st.Revision.Get()
		return m.Busy
	}

	ui.Select(labelSig, labels).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34)).Disabled(busy)
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.TextInput(patternSig).Placeholder(func() string {
			st.Revision.Get()
			localRev.Get()
			return hints[modeIdx()]
		}).OnSubmit(func() {
			if !m.Busy {
				st.SearchClientDB(0)
				st.Bump()
			}
		}).Key("client-db-pattern").Style(s.MinWidth(0), s.Grow(1)).Disabled(busy)
		ui.PrimaryButton("查询").Disabled(busy).OnClick(func() {
			st.SearchClientDB(0)
			st.Bump()
		})
	})

	searchReady := func() bool {
		st.Revision.Get()
		localRev.Get()
		return m.Searched && m.Query.Pattern == strings.TrimSpace(m.Pattern) && m.Query.Mode == m.Mode
	}

	ui.Show(func() bool { return !searchReady() }, func() {
		ui.Show(func() bool {
			st.Revision.Get()
			return !m.Busy
		}, func() {
			ui.Text("数据库包含离线成员。可用的查询和操作由服务器权限决定。").Style(
				s.FontSize(12),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
			)
		})
	}, func() {
		ui.Show(func() bool {
			st.Revision.Get()
			return m.VisibleOnly
		}, func() {
			ui.Text("服务器不支持该命令，仅显示当前可见的匹配项。").Style(
				s.FontSize(12),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
			)
		})
		ui.Show(func() bool {
			st.Revision.Get()
			return len(m.Members) == 0 && len(m.Channels) == 0 && m.Query.Offset == 0
		}, func() {
			ui.Text("未找到匹配项").Style(
				s.FontSize(13),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
		}, func() {
			size := c.Size()
			ui.ScrollView().Style(
				s.MaxHeight(func() float32 {
					return min(float32(315), max(float32(120), size.Get().Height-305))
				}),
				s.Padding(7),
				s.Gap(5),
				s.Radius(8),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
				s.BorderWidth(1),
				s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
			).Children(func() {
				ui.Dynamic(func() {
					st.Revision.Get()
					for i, row := range m.Members {
						member := row
						ui.Row().Key(fmt.Sprintf("db-member-%d-%d-%d", member.DatabaseID, member.ClientID, i)).Style(
							s.Padding(6, 8),
							s.Gap(6),
							s.Align(s.Center),
							s.Radius(7),
							s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
						).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								name := member.Name
								if name == "" {
									name = "未提供昵称"
								}
								ui.Text(name).Style(s.FontWeight(s.Bold), s.FontSize(13), s.SingleLine(true))
								meta := fmt.Sprintf("在线 ID %d", member.ClientID)
								if member.DatabaseID != 0 {
									meta = fmt.Sprintf("数据库 ID %d", member.DatabaseID)
								}
								if member.UID != "" {
									meta += " · " + member.UID
								}
								ui.Text(meta).Style(
									s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
									s.FontSize(11.5),
									s.SingleLine(true),
								)
							})
							ui.Button("查看").Style(s.Height(30)).Disabled(busy).OnClick(func() {
								st.SelectClientDBMember(member)
								st.Bump()
							})
						})
					}
					for _, ch := range m.Channels {
						channel := ch
						ui.Row().Key(fmt.Sprintf("db-channel-%d", channel.ID)).Style(s.Padding(6), s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Textf("%s · #%d", channel.Name, channel.ID).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
							_, visible := st.Session().ChannelsByID[channel.ID]
							ui.Button("查看").Disabled(!visible).OnClick(func() {
								st.CloseClientDBModal()
								st.InspectChannel(channel.ID)
								st.Bump()
							})
						})
					}
				})
			})
			ui.Show(func() bool {
				st.Revision.Get()
				return m.Query.Offset > 0 || m.HasMore
			}, func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Button("上一页").Disabled(func() bool {
						st.Revision.Get()
						return m.Query.Offset < store.ClientDBPageSize || m.Busy
					}).OnClick(func() {
						st.SearchClientDB(m.Query.Offset - store.ClientDBPageSize)
						st.Bump()
					})
					ui.Text(func() string {
						st.Revision.Get()
						return fmt.Sprintf("第 %d 页", m.Query.Offset/store.ClientDBPageSize+1)
					}).Style(
						s.Grow(1),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.FontSize(12),
					)
					ui.Button("下一页").Disabled(func() bool {
						st.Revision.Get()
						return !m.HasMore || m.Busy
					}).OnClick(func() {
						st.SearchClientDB(m.Query.Offset + store.ClientDBPageSize)
						st.Bump()
					})
				})
			})
		})
	})
}

func clientDBModalBody(st *store.AppStore, widthFn func() float32, gap float32, body func()) {
	size := ui.Current().Size()
	if !st.PhoneMode {
		ui.Column().Style(s.Width(widthFn), s.Gap(gap)).Children(body)
		return
	}
	ui.ScrollView().Style(
		s.Width(widthFn),
		s.MaxHeight(func() float32 {
			if winH := size.Get().Height; winH > 0 {
				return max(float32(220), winH-96)
			}
			return 520
		}),
		s.MinHeight(0),
		s.Gap(gap),
	).Children(body)
}

func clientDBDetail(st *store.AppStore, m *store.ClientDBModalState, row service.ClientRecordDTO) {
	sess := st.Session()
	_, self := sess.ClientDBPresence(row)
	id := strconv.FormatUint(row.DatabaseID, 10)
	busy := func() bool {
		st.Revision.Get()
		return m.Busy
	}
	curRow := func() service.ClientRecordDTO {
		if m.Selected != nil {
			return *m.Selected
		}
		return row
	}

	ui.Column().Style(
		s.Gap(5),
		s.Padding(10),
		s.Radius(8),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
	).Children(func() {
		ui.Text(func() string {
			st.Revision.Get()
			r := curRow()
			vis, _ := st.Session().ClientDBPresence(r)
			label := r.Name
			if r.DatabaseID != 0 {
				label += " · #" + strconv.FormatUint(r.DatabaseID, 10)
			}
			if vis {
				label += " · 在线"
			}
			return label
		}).Style(s.FontWeight(s.Bold), s.FontSize(14), s.SingleLine(true))
		if row.UID != "" {
			ui.Text(row.UID).Selectable().Style(
				s.FontSize(12.5),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
			)
		}
		if row.LastConnected > 0 {
			ui.Text("上次连接  "+time.Unix(row.LastConnected, 0).Local().Format("2006-01-02 15:04")).Style(
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
				s.FontSize(12),
			)
		}
		if row.Created > 0 {
			ui.Textf("首次连接  %s · 共 %d 次", time.Unix(row.Created, 0).Local().Format("2006-01-02"), row.Connections).Style(
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
				s.FontSize(12),
			)
		}
	})

	if m.ConfirmDelete {
		confirmID := overlaySync(st, func() string { return m.ConfirmID }, func(v string) { m.ConfirmID = v })
		ui.Text("此操作会删除服务器中的成员记录，无法撤销。请输入数据库 ID "+id+" 确认。").Style(
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
			s.FontSize(13),
		)
		ui.TextInput(confirmID).Placeholder("数据库 ID").Key("client-db-confirm").Style(s.Width(s.Percent(100))).Disabled(busy)
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("取消").Disabled(busy).OnClick(func() {
				st.BackClientDBModal()
				st.Bump()
			})
			ui.Button("确认删除").Style(
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
			).Disabled(func() bool {
				st.Revision.Get()
				vis, _ := st.Session().ClientDBPresence(curRow())
				return m.Busy || vis || confirmID.Get() != id
			}).OnClick(func() {
				st.DeleteClientDBMember()
				st.Bump()
			})
		})
		return
	}

	if row.UID != "" && !self {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("离线消息").Style(s.Grow(1)).Disabled(busy).OnClick(func() {
				st.CloseClientDBModal()
				st.ComposeOfflineMessage(row.UID)
			})
			ui.Button("封禁设置").Style(s.Grow(1)).Disabled(func() bool {
				st.Revision.Get()
				return m.Busy || !m.Verified
			}).OnClick(func() {
				st.CloseClientDBModal()
				st.OpenBansModal()
				st.BansModal.UID = row.UID
				st.Bump()
			})
		})
	}

	ui.Show(func() bool {
		st.Revision.Get()
		r := curRow()
		return m.Verified && r.DatabaseID != 0 && r.UID != ""
	}, func() {
		dirtyRev := ui.NewSignal[uint64](0)
		descSig := overlaySync(st, func() string { return m.Description }, func(v string) {
			m.Description = v
			dirtyRev.Set(dirtyRev.Peek() + 1)
		})
		descDirty := func() bool {
			st.Revision.Get()
			dirtyRev.Get()
			return descSig.Get() != curRow().Description
		}
		ui.Show(func() bool {
			st.Revision.Get()
			return curRow().HasDescription
		}, func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("成员描述").Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.Grow(1),
						s.MinWidth(0),
					)
					ui.Dynamic(func() {
						st.Revision.Get()
						UnsavedStatusPill(st, store.FormKeyClientDBDesc, descDirty())
					})
				})
				ui.Dynamic(func() {
					st.Revision.Get()
					UnsavedAccentBar(st, store.FormKeyClientDBDesc, descDirty())
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.TextInput(descSig).Placeholder("描述").Key("client-db-description").Style(s.MinWidth(0), s.Grow(1)).Disabled(busy)
					ui.Button("保存").Disabled(func() bool {
						return busy() || !descDirty()
					}).OnClick(func() {
						st.SaveClientDBDescription()
						st.Bump()
					})
				})
			})
		})

		groupOptions := func() ([]string, []uint64) {
			return uniqueServerGroupOptions(st.Session().OrderedAssignableServerGroups())
		}
		ui.Show(func() bool {
			st.Revision.Get()
			_, ids := groupOptions()
			return len(ids) > 0
		}, func() {
			labelSig := overlaySync(st, func() string {
				opts, ids := groupOptions()
				for i, gid := range ids {
					if gid == m.GroupID {
						return opts[i]
					}
				}
				return "请选择服务器组"
			}, func(sel string) {
				opts, ids := groupOptions()
				for i, v := range opts {
					if sel == v {
						m.GroupID = ids[i]
						break
					}
				}
			})
			groupSelected := func() bool {
				st.Revision.Get()
				_, ids := groupOptions()
				for _, gid := range ids {
					if gid == m.GroupID {
						return true
					}
				}
				return false
			}
			overlayLabeledField(st, "服务器组", func() {
				ui.Select(labelSig, func() []string {
					st.Revision.Get()
					opts, _ := groupOptions()
					return opts
				}).Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Height(34)).Disabled(busy)
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("加入组").Disabled(func() bool {
					return busy() || !groupSelected()
				}).Style(s.Grow(1)).OnClick(func() {
					st.SetClientDBGroup(true)
					st.Bump()
				})
				ui.Button("移出组").Disabled(func() bool {
					return busy() || !groupSelected()
				}).Style(s.Grow(1)).OnClick(func() {
					st.SetClientDBGroup(false)
					st.Bump()
				})
			})
		})

		ui.Show(func() bool {
			st.Revision.Get()
			vis, _ := st.Session().ClientDBPresence(curRow())
			return !vis
		}, func() {
			ui.Button("删除成员记录…").Style(
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				s.Width(s.Percent(100)),
			).Disabled(busy).OnClick(func() {
				m.ConfirmDelete = true
				m.Error, m.Notice, m.ConfirmID = "", "", ""
				st.Bump()
			})
		})
	})
}
