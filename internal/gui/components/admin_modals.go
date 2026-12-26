package components

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

func clientGroupsModal(st *store.AppStore) {
	m := &st.ClientGroupsModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		modalBody(st, 420, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconUsers).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
				)
				ui.Text(func() string {
					st.Revision.Get()
					return "管理分组 · " + m.ClientName
				}).Style(s.FontSize(16), s.FontWeight(s.Bold), s.Grow(1), s.SingleLine(true))
			})

			// Server groups section
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text("服务器组").Style(
					s.FontSize(12.5),
					s.FontWeight(s.Bold),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)
				ui.Show(func() bool {
					st.Revision.Get()
					return len(st.Session().OrderedAssignableServerGroups()) == 0
				}, func() {
					ui.Text("暂无可分配的服务器组").Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				}, func() {
					ui.ScrollView().Style(
						s.MaxHeight(190),
						s.Padding(8),
						s.Gap(6),
						s.Radius(8),
						s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
						s.BorderWidth(1),
						s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
					).Children(func() {
						ui.For(func() []service.ServerGroupDTO {
							st.Revision.Get()
							return st.Session().OrderedAssignableServerGroups()
						}, func(g service.ServerGroupDTO) uint64 {
							return g.ID
						}, func(g service.ServerGroupDTO) {
							gid := g.ID
							label := g.Name
							if !g.IsPermanent {
								label += "（临时）"
							}
							has := overlaySync(st, func() bool {
								cl, ok := st.Session().ClientsByID[m.ClientID]
								return ok && slices.Contains(cl.ServerGroups, gid)
							}, func(next bool) {
								st.SetClientServerGroup(gid, next)
								st.Bump()
							})
							ui.Row().Key(fmt.Sprintf("sg-%d", gid)).Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Dynamic(func() {
									st.Revision.Get()
									p := st.PaletteTokens()
									if bmp := st.IconBitmap(g.IconID); bmp != nil {
										ui.Image(bmp).Style(s.Width(14), s.Height(14), s.Radius(2), s.NoShrink(true)).Label(g.Name + "图标")
									} else if svg, col, ok := builtinGroupIcon(g.IconID, p); ok {
										ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true)).Label(g.Name + "图标")
									}
								})
								ui.Checkbox(has, label).Disabled(func() bool {
									st.Revision.Get()
									_, ok := st.Session().ClientsByID[m.ClientID]
									return m.Busy || !ok
								})
							})
						})
					})
				})
			})

			// Channel group section (for member's current channel)
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					sess := st.Session()
					chName := m.ChannelName
					if cl, ok := sess.ClientsByID[m.ClientID]; ok && cl.ChannelID != 0 {
						if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
							chName = ch.Name
						}
					}
					if chName != "" {
						return "频道组（" + chName + "）"
					}
					return "频道组"
				}).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Bold),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)
				ui.Show(func() bool {
					st.Revision.Get()
					return len(st.Session().OrderedAssignableChannelGroups()) == 0
				}, func() {
					ui.Text("暂无可分配的频道组").Style(
						s.FontSize(12.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				}, func() {
					getCGOpts := func() ([]string, []uint64) {
						return uniqueChannelGroupOptions(st.Session().OrderedAssignableChannelGroups())
					}
					sel := overlaySync(st, func() string {
						opts, ids := getCGOpts()
						if len(ids) == 0 {
							return ""
						}
						targetCGID := m.SelectedCGID
						if targetCGID == 0 {
							if cl, ok := st.Session().ClientsByID[m.ClientID]; ok {
								targetCGID = cl.ChannelGroupID
							}
						}
						for i, id := range ids {
							if id == targetCGID {
								return opts[i]
							}
						}
						return opts[0]
					}, func(label string) {
						opts, ids := getCGOpts()
						for i, l := range opts {
							if l == label {
								m.SelectedCGID = ids[i]
								break
							}
						}
					})
					if m.SelectedCGID == 0 {
						if _, ids := getCGOpts(); len(ids) > 0 {
							targetCGID := uint64(0)
							if cl, ok := st.Session().ClientsByID[m.ClientID]; ok {
								targetCGID = cl.ChannelGroupID
							}
							m.SelectedCGID = ids[0]
							for _, id := range ids {
								if id == targetCGID {
									m.SelectedCGID = id
									break
								}
							}
						}
					}
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Select(sel, func() []string {
							st.Revision.Get()
							opts, _ := getCGOpts()
							return opts
						}).Disabled(func() bool {
							st.Revision.Get()
							return m.Busy
						}).Style(s.MinWidth(0), s.Grow(1), s.Height(34))
						ui.PrimaryButton("设置").Disabled(func() bool {
							st.Revision.Get()
							return m.Busy || m.SelectedCGID == 0
						}).Style(s.Height(34)).OnClick(func() {
							st.SetClientChannelGroup(m.SelectedCGID)
							st.Bump()
						})
					})
				})
			})

			ui.Show(func() bool {
				st.Revision.Get()
				return m.Busy
			}, func() {
				ui.Text("正在同步分组变更…").Style(
					s.FontSize(12),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
				)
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

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("完成").OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
			})
		})
	})
}

func privilegeKeysModal(st *store.AppStore) {
	c := ui.Current()
	m := &st.PrivilegeKeysModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		typeRev := ui.NewSignal[uint64](0)
		bumpType := func() { typeRev.Set(typeRev.Peek() + 1) }

		typeIdx := overlaySync(st, func() int {
			if m.TokenType == "channel_group" {
				return 1
			}
			return 0
		}, func(idx int) {
			sess := st.Session()
			if idx == 1 {
				m.TokenType = "channel_group"
				cgs := sess.OrderedAssignableChannelGroups()
				if len(cgs) > 0 {
					m.GroupID = cgs[0].ID
				} else {
					m.GroupID = 0
				}
				if m.ChannelID == 0 {
					if chs := sess.OrderedChannels(); len(chs) > 0 {
						m.ChannelID = chs[0].ID
					}
				}
			} else {
				m.TokenType = "server_group"
				sgs := sess.OrderedAssignableServerGroups()
				if len(sgs) > 0 {
					m.GroupID = sgs[0].ID
					for _, g := range sgs {
						if g.IsPermanent {
							m.GroupID = g.ID
							break
						}
					}
				} else {
					m.GroupID = 0
				}
			}
			bumpType()
			st.Bump()
		})
		descSig := overlaySync(st, func() string { return m.Description }, func(v string) { m.Description = v })

		modalBody(st, 520, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconKey).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
				)
				ui.Text("权限密钥管理").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				refreshBtn := ui.ButtonBase().Key("pk-refresh").Style(
					s.Width(28),
					s.Height(28),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						st.Revision.Get()
						return s.Hover(s.Background(st.PaletteTokens().Hover))
					}),
				).Tooltip("刷新密钥列表").Label("刷新").Disabled(func() bool {
					st.Revision.Get()
					return m.Loading
				})
				refreshBtn.Children(func() {
					ui.Icon(theme.IconRefresh).Style(
						s.Width(14),
						s.Height(14),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				})
				refreshBtn.OnClick(func() {
					st.RefreshPrivilegeKeys()
					st.Bump()
				})
			})

			// Create new key panel
			ui.Column().Style(
				s.Padding(12),
				s.Gap(10),
				s.Radius(10),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
				s.BorderWidth(1),
				s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
			).Children(func() {
				ui.Text("生成新密钥").Style(
					s.FontSize(12.5),
					s.FontWeight(s.Bold),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)
				ui.Segmented(typeIdx, "服务器组密钥", "频道组密钥").FillEqually()

				ui.DynamicOn(func() struct {
					isCG  bool
					phone bool
				} {
					st.Revision.Get()
					typeRev.Get()
					return struct {
						isCG  bool
						phone bool
					}{isCG: m.TokenType == "channel_group", phone: st.PhoneMode}
				}, func(k struct {
					isCG  bool
					phone bool
				}) {
					if k.isCG {
						cols := 2
						if k.phone {
							cols = 1
						}
						getCGOpts := func() ([]string, []uint64) {
							return uniqueChannelGroupOptions(st.Session().OrderedAssignableChannelGroups())
						}
						getChOpts := func() ([]string, []uint64) {
							return uniqueChannelOptions(st.Session().OrderedChannels())
						}
						ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(8)).Children(func() {
							overlayLabeledField(st, "目标频道组", func() {
								ui.Show(func() bool {
									st.Revision.Get()
									_, ids := getCGOpts()
									return len(ids) == 0
								}, func() {
									ui.Text("暂无频道组").Style(
										s.FontSize(12.5),
										s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
									)
								}, func() {
									sel := overlaySync(st, func() string {
										opts, ids := getCGOpts()
										if len(ids) == 0 {
											return ""
										}
										for i, id := range ids {
											if id == m.GroupID {
												return opts[i]
											}
										}
										return opts[0]
									}, func(l string) {
										opts, ids := getCGOpts()
										for i, opt := range opts {
											if opt == l {
												m.GroupID = ids[i]
												break
											}
										}
									})
									if _, ids := getCGOpts(); len(ids) > 0 && !slices.Contains(ids, m.GroupID) {
										m.GroupID = ids[0]
									}
									ui.Select(sel, func() []string {
										st.Revision.Get()
										opts, _ := getCGOpts()
										return opts
									}).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34))
								})
							})
							overlayLabeledField(st, "目标频道", func() {
								ui.Show(func() bool {
									st.Revision.Get()
									_, ids := getChOpts()
									return len(ids) == 0
								}, func() {
									ui.Text("暂无频道").Style(
										s.FontSize(12.5),
										s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
									)
								}, func() {
									sel := overlaySync(st, func() string {
										opts, ids := getChOpts()
										if len(ids) == 0 {
											return ""
										}
										for i, id := range ids {
											if id == m.ChannelID {
												return opts[i]
											}
										}
										return opts[0]
									}, func(l string) {
										opts, ids := getChOpts()
										for i, opt := range opts {
											if opt == l {
												m.ChannelID = ids[i]
												break
											}
										}
									})
									if _, ids := getChOpts(); len(ids) > 0 && !slices.Contains(ids, m.ChannelID) {
										m.ChannelID = ids[0]
									}
									ui.Select(sel, func() []string {
										st.Revision.Get()
										opts, _ := getChOpts()
										return opts
									}).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34))
								})
							})
						})
					} else {
						getSGOpts := func() ([]string, []uint64) {
							return uniqueServerGroupOptions(st.Session().OrderedAssignableServerGroups())
						}
						overlayLabeledField(st, "目标服务器组", func() {
							ui.Show(func() bool {
								st.Revision.Get()
								_, ids := getSGOpts()
								return len(ids) == 0
							}, func() {
								ui.Text("暂无服务器组").Style(
									s.FontSize(12.5),
									s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
								)
							}, func() {
								sel := overlaySync(st, func() string {
									opts, ids := getSGOpts()
									if len(ids) == 0 {
										return ""
									}
									for i, id := range ids {
										if id == m.GroupID {
											return opts[i]
										}
									}
									return opts[0]
								}, func(l string) {
									opts, ids := getSGOpts()
									for i, opt := range opts {
										if opt == l {
											m.GroupID = ids[i]
											break
										}
									}
								})
								if _, ids := getSGOpts(); len(ids) > 0 && !slices.Contains(ids, m.GroupID) {
									m.GroupID = ids[0]
								}
								ui.Select(sel, func() []string {
									st.Revision.Get()
									opts, _ := getSGOpts()
									return opts
								}).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34))
							})
						})
					}
				})

				ui.Row().Style(s.Gap(8), s.Align(s.End)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						overlayLabeledField(st, "备注说明（可选）", func() {
							ui.TextInput(descSig).Placeholder("例如 新成员邀请").Style(s.Width(s.Percent(100)), s.Height(34))
						})
					})
					ui.PrimaryButton(func() string {
						st.Revision.Get()
						if m.Submitting {
							return "生成中…"
						}
						return "生成密钥"
					}).Disabled(func() bool {
						st.Revision.Get()
						typeRev.Get()
						return m.Submitting || m.GroupID == 0
					}).Style(s.Height(34), s.NoShrink(true)).OnClick(func() {
						st.CreatePrivilegeKey()
						st.Bump()
					})
				})
			})

			// Newly generated token banner with one-click copy
			ui.Show(func() bool {
				st.Revision.Get()
				return m.LastGeneratedToken != ""
			}, func() {
				ui.Row().Style(
					s.Padding(10, 12),
					s.Gap(8),
					s.Radius(8),
					s.Align(s.Center),
					s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft })),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						st.Revision.Get()
						return st.PaletteTokens().Accent.Alpha(0.4)
					}),
				).Children(func() {
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text("已生成密钥（点击复制发送给成员）").Style(
							s.FontSize(11.5),
							s.FontWeight(600),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
						)
						ui.Text(func() string {
							st.Revision.Get()
							return m.LastGeneratedToken
						}).Style(
							s.FontSize(12.5),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
							s.SingleLine(true),
						).Selectable()
					})
					ui.PrimaryButton("复制").Style(s.Height(30)).OnClick(func() {
						c.WriteClipboard(m.LastGeneratedToken)
						st.PushToast(store.ToastNotice{Title: "已复制权限密钥", Type: "success"})
					})
				})
			})

			// Unused keys list
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					if m.Loading {
						return "未使用密钥（加载中…）"
					}
					return fmt.Sprintf("未使用密钥（%d）", len(m.Keys))
				}).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Bold),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)

				ui.Show(func() bool {
					st.Revision.Get()
					return len(m.Keys) == 0 && !m.Loading
				}, func() {
					ui.Row().Style(
						s.Padding(16),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Radius(8),
						s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
						s.BorderWidth(1),
						s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
					).Children(func() {
						ui.Text("暂无未使用的权限密钥").Style(
							s.FontSize(12.5),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						)
					})
				}, func() {
					ui.Show(func() bool {
						st.Revision.Get()
						return len(m.Keys) > 0
					}, func() {
						ui.ScrollView().Style(
							s.MaxHeight(200),
							s.Padding(8),
							s.Gap(6),
							s.Radius(8),
							s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
							s.BorderWidth(1),
							s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
						).Children(func() {
							ui.For(func() []service.PrivilegeKeyDTO {
								st.Revision.Get()
								return m.Keys
							}, func(k service.PrivilegeKeyDTO) string {
								return k.Token
							}, func(k service.PrivilegeKeyDTO) {
								keyItem := k
								ui.Row().Key("pk-"+keyItem.Token).Style(
									s.Padding(8, 10),
									s.Gap(8),
									s.Radius(8),
									s.Align(s.Center),
									s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
									s.BorderWidth(1),
									s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
								).Children(func() {
									ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
										ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
											typeLbl := "服务器组"
											if keyItem.Type == "channel_group" {
												typeLbl = "频道组"
											}
											ui.Text(typeLbl).Style(
												s.FontSize(10.5),
												s.FontWeight(s.Bold),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
												s.Padding(1, 6),
												s.Radius(4),
												s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.AccentSoft })),
												s.NoShrink(true),
											)
											target := keyItem.GroupName
											if target == "" {
												target = fmt.Sprintf("分组 #%d", keyItem.GroupID)
											}
											if keyItem.Type == "channel_group" {
												chLbl := keyItem.ChannelName
												if chLbl == "" {
													chLbl = fmt.Sprintf("频道 #%d", keyItem.ChannelID)
												}
												target += " · " + chLbl
											}
											ui.Text(target).Style(
												s.FontSize(12.5),
												s.FontWeight(600),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
												s.SingleLine(true),
											)
										})
										ui.Text(keyItem.Token).Style(
											s.FontSize(11.5),
											s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
											s.SingleLine(true),
										).Selectable()
										metaParts := make([]string, 0, 2)
										if keyItem.Description != "" {
											metaParts = append(metaParts, keyItem.Description)
										}
										if keyItem.CreatedUnix > 0 {
											metaParts = append(metaParts, time.Unix(keyItem.CreatedUnix, 0).Local().Format("2006-01-02 15:04"))
										}
										if len(metaParts) > 0 {
											ui.Text(strings.Join(metaParts, " · ")).Style(
												s.FontSize(11),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
												s.SingleLine(true),
											)
										}
									})
									copyBtn := ui.ButtonBase().Key("pk-cp-"+keyItem.Token).Style(
										s.Width(28),
										s.Height(28),
										s.Radius(6),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Dynamic(func() s.Attr {
											st.Revision.Get()
											return s.Hover(s.Background(st.PaletteTokens().Hover))
										}),
									).Tooltip("复制密钥").Label("复制")
									copyBtn.Children(func() {
										ui.Icon(theme.IconCopy).Style(
											s.Width(13),
											s.Height(13),
											s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
										)
									})
									copyBtn.OnClick(func() {
										c.WriteClipboard(keyItem.Token)
										st.PushToast(store.ToastNotice{Title: "已复制权限密钥", Type: "info"})
									})

									delBtn := ui.ButtonBase().Key("pk-del-"+keyItem.Token).Style(
										s.Width(28),
										s.Height(28),
										s.Radius(6),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Dynamic(func() s.Attr {
											st.Revision.Get()
											return s.Hover(s.Background(st.PaletteTokens().DangerSoft))
										}),
									).Tooltip("删除密钥").Label("删除").Disabled(func() bool {
										st.Revision.Get()
										return m.DeletingToken != ""
									})
									delBtn.Children(func() {
										ui.Icon(theme.IconTrash).Style(
											s.Width(13),
											s.Height(13),
											s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
										)
									})
									delBtn.OnClick(func() {
										st.DeletePrivilegeKey(keyItem.Token)
										st.Bump()
									})
								})
							})
						})
					})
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

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("关闭").OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
			})
		})
	})
}

func serverEditModal(st *store.AppStore) {
	m := &st.ServerEditModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			st.ClearFormSaved(store.FormKeyServerEdit)
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		dirtyRev := ui.NewSignal[uint64](0)
		markDirty := func() {
			m.Dirty = true
			m.SyncDirty()
			dirtyRev.Set(dirtyRev.Peek() + 1)
		}
		pageSig := overlaySync(st, func() int { return m.Page }, func(v int) { m.Page = v })
		dirty := func() bool {
			st.Revision.Get()
			dirtyRev.Get()
			return m.HasUnsavedChanges()
		}
		ui.Watch(func() uint64 {
			st.Revision.Get()
			dirtyRev.Get()
			return st.Revision.Peek() + dirtyRev.Peek()
		}, func(_, _ uint64) {
			if m.Open {
				m.SyncDirty()
			}
		})

		advancedModalBody(450, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconServer).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Accent })),
				)
				ui.Text("编辑服务器设置").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Dynamic(func() {
					UnsavedStatusPill(st, store.FormKeyServerEdit, dirty())
				})
				ui.Show(func() bool {
					st.Revision.Get()
					return m.Loading
				}, func() {
					ui.Text("同步中…").Style(
						s.FontSize(12),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						s.NoShrink(true),
					)
				})
			})
			ui.Dynamic(func() {
				UnsavedAccentBar(st, store.FormKeyServerEdit, dirty())
			})

			ui.Segmented(pageSig, "常规", "外观", "分组", "版本", "防刷屏").FillEqually()
			ui.DynamicOn(pageSig.Get, func(page int) {
				adminPage(page, func() {
					if page != 0 {
						serverAdvancedSettings(st, page, dirtyRev)
						return
					}
					p := st.PaletteTokens()
					nameSig := overlaySync(st, func() string { return m.Name }, func(v string) { m.Name = v; markDirty() })
					pwSig := overlaySync(st, func() string { return m.Password }, func(v string) { m.Password = v; markDirty() })
					clearPWSig := overlaySync(st, func() bool { return m.ClearPassword }, func(v bool) { m.ClearPassword = v; markDirty() })
					maxClientsSig := overlaySync(st, func() string { return m.MaxClientsStr }, func(v string) { m.MaxClientsStr = v; markDirty() })
					secLevelSig := overlaySync(st, func() string { return m.SecurityLevelStr }, func(v string) { m.SecurityLevelStr = v; markDirty() })

					overlayLabeledField(st, "服务器名称", func() {
						ui.TextInput(nameSig).Placeholder("输入服务器显示名称").Style(s.Width(s.Percent(100)))
					})
					overlayLabeledField(st, "欢迎消息", func() {
						bbcodeTextInput("server-welcome", &m.WelcomeMessage, p, bbcodeInputOptions{
							label:       "欢迎消息输入框",
							placeholder: "成员连接时显示的欢迎语",
							widthPct:    100,
							phoneMode:   st.PhoneMode,
							syncRev:     st.Revision,
						}).OnChange(func() {
							markDirty()
						})
					})
					overlayLabeledField(st, "服务器公告", func() {
						bbcodeTextInput("server-hostmsg", &m.HostMessage, p, bbcodeInputOptions{
							label:       "服务器公告输入框",
							placeholder: "可选公告内容",
							widthPct:    100,
							phoneMode:   st.PhoneMode,
							syncRev:     st.Revision,
						}).OnChange(func() {
							markDirty()
						})
					})
					overlayLabeledField(st, "公告显示方式", func() {
						modes := []struct {
							val, label string
						}{
							{"none", "不显示"},
							{"log", "仅在日志显示"},
							{"modal", "弹窗提示"},
							{"modalquit", "弹窗提示并断开"},
						}
						labels := make([]string, len(modes))
						for i, item := range modes {
							labels[i] = item.label
						}
						sel := overlaySync(st, func() string {
							for _, item := range modes {
								if item.val == m.HostMessageMode {
									return item.label
								}
							}
							return modes[0].label
						}, func(label string) {
							for _, item := range modes {
								if item.label == label {
									m.HostMessageMode = item.val
									markDirty()
									break
								}
							}
						})
						ui.Select(sel, labels).Style(s.Width(s.Percent(100)))
					})

					overlayLabeledField(st, "服务器密码", func() {
						ui.TextInput(pwSig).Password(true).Placeholder(func() string {
							st.Revision.Get()
							if m.HasPassword {
								return "留空保持原密码"
							}
							return "可选，留空表示不修改或无密码"
						}).Disabled(clearPWSig).Style(s.Width(s.Percent(100)))
					})
					ui.Show(func() bool {
						st.Revision.Get()
						return m.HasPassword
					}, func() {
						ui.Checkbox(clearPWSig, "清除现有服务器密码")
					})

					cols := 2
					if st.PhoneMode {
						cols = 1
					}
					ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(10)).Children(func() {
						overlayLabeledField(st, "最大人数", func() {
							ui.TextInput(maxClientsSig).Placeholder("例如 32").Style(s.Width(s.Percent(100)))
						})
						overlayLabeledField(st, "最低安全等级", func() {
							ui.TextInput(secLevelSig).Placeholder("0 到 64，例如 8").Style(s.Width(s.Percent(100)))
						})
					})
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

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("取消").Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.ClearFormSaved(store.FormKeyServerEdit)
					*m = store.ServerEditModalState{}
					open.Set(false)
					st.Bump()
				})
				ui.PrimaryButton(func() string {
					st.Revision.Get()
					if m.Submitting {
						return "正在保存…"
					}
					return "保存设置"
				}).Disabled(func() bool {
					st.Revision.Get()
					return m.Submitting
				}).OnClick(func() {
					st.SubmitServerEditModal()
					st.Bump()
				})
			})
		})
	})
}

func bansModal(st *store.AppStore) {
	m := &st.BansModal
	open := overlaySyncBool(st, func() bool { return m.Open }, func(v bool) {
		m.Open = v
		if !v {
			m.Error = ""
		}
		st.Bump()
	})

	ui.Dialog(open, func(panel ui.Element) {
		ipSig := overlaySync(st, func() string { return m.IP }, func(v string) { m.IP = v })
		nameSig := overlaySync(st, func() string { return m.Name }, func(v string) { m.Name = v })
		uidSig := overlaySync(st, func() string { return m.UID }, func(v string) { m.UID = v })
		reasonSig := overlaySync(st, func() string { return m.Reason }, func(v string) { m.Reason = v })
		durLabels := []string{"10 分钟", "1 小时", "1 天", "7 天", "永久"}
		durValues := []int64{600, 3600, 86400, 604800, 0}
		durSig := overlaySync(st, func() string {
			for i, v := range durValues {
				if v == m.DurationSec {
					return durLabels[i]
				}
			}
			return durLabels[1]
		}, func(label string) {
			for i, l := range durLabels {
				if l == label {
					m.DurationSec = durValues[i]
					break
				}
			}
		})

		modalBody(st, 540, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(theme.IconShield).Style(
					s.Width(18),
					s.Height(18),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
				)
				ui.Text("封禁记录管理").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				refreshBtn := ui.ButtonBase().Key("ban-refresh").Style(
					s.Width(28),
					s.Height(28),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						st.Revision.Get()
						return s.Hover(s.Background(st.PaletteTokens().Hover))
					}),
				).Tooltip("刷新封禁列表").Label("刷新").Disabled(func() bool {
					st.Revision.Get()
					return m.Loading
				})
				refreshBtn.Children(func() {
					ui.Icon(theme.IconRefresh).Style(
						s.Width(14),
						s.Height(14),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				})
				refreshBtn.OnClick(func() {
					st.RefreshBans()
					st.Bump()
				})
			})

			// Add ban form
			ui.Column().Style(
				s.Padding(12),
				s.Gap(8),
				s.Radius(10),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
				s.BorderWidth(1),
				s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
			).Children(func() {
				ui.Text("添加封禁规则（至少填写 IP、昵称或身份标识中的一项）").Style(
					s.FontSize(12),
					s.FontWeight(s.Bold),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)
				cols := 3
				if st.PhoneMode {
					cols = 1
				}
				ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(8)).Children(func() {
					overlayLabeledField(st, "IP 地址", func() {
						ui.TextInput(ipSig).Placeholder("可选").Style(s.Width(s.Percent(100)))
					})
					overlayLabeledField(st, "昵称匹配", func() {
						ui.TextInput(nameSig).Placeholder("可选").Style(s.Width(s.Percent(100)))
					})
					overlayLabeledField(st, "身份标识", func() {
						ui.TextInput(uidSig).Placeholder("可选").Style(s.Width(s.Percent(100)))
					})
				})

				renderDurationField := func() {
					overlayLabeledField(st, "封禁时长", func() {
						ui.Select(durSig, durLabels).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34))
					})
				}
				renderReasonField := func() {
					overlayLabeledField(st, "原因（可选）", func() {
						ui.TextInput(reasonSig).Placeholder("填写封禁原因").Style(s.Width(s.Percent(100)), s.Height(34))
					})
				}
				addBtn := func(fullWidth bool) {
					attrs := s.Of(s.Height(34), s.NoShrink(true))
					if fullWidth {
						attrs = s.Of(s.Width(s.Percent(100)), s.Height(34))
					}
					ui.PrimaryButton(func() string {
						st.Revision.Get()
						if m.Submitting {
							return "提交中…"
						}
						return "添加封禁"
					}).Disabled(func() bool {
						st.Revision.Get()
						return m.Submitting
					}).Style(attrs).OnClick(func() {
						st.AddBanFromModal()
						st.Bump()
					})
				}
				if st.PhoneMode {
					ui.Column().Style(s.Gap(8)).Children(func() {
						renderDurationField()
						renderReasonField()
						addBtn(true)
					})
				} else {
					ui.Row().Style(s.Gap(8), s.Align(s.End)).Children(func() {
						ui.Column().Style(s.Width(128), s.NoShrink(true)).Children(renderDurationField)
						ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(renderReasonField)
						addBtn(false)
					})
				}
			})

			// Active ban list
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					if m.Loading {
						return "当前封禁记录（加载中…）"
					}
					return fmt.Sprintf("当前封禁记录（%d）", len(m.Bans))
				}).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Bold),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
				)

				ui.Show(func() bool {
					st.Revision.Get()
					return len(m.Bans) == 0 && !m.Loading
				}, func() {
					ui.Row().Style(
						s.Padding(16),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Radius(8),
						s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
						s.BorderWidth(1),
						s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
					).Children(func() {
						ui.Text("暂无封禁记录").Style(
							s.FontSize(12.5),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						)
					})
				}, func() {
					ui.Show(func() bool {
						st.Revision.Get()
						return len(m.Bans) > 0
					}, func() {
						ui.ScrollView().Style(
							s.MaxHeight(220),
							s.Padding(8),
							s.Gap(6),
							s.Radius(8),
							s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Surface })),
							s.BorderWidth(1),
							s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
						).Children(func() {
							ui.For(func() []service.BanEntryDTO {
								st.Revision.Get()
								return m.Bans
							}, func(b service.BanEntryDTO) uint32 {
								return b.BanID
							}, func(b service.BanEntryDTO) {
								entry := b
								ui.Row().Key(fmt.Sprintf("ban-%d", entry.BanID)).Style(
									s.Padding(8, 10),
									s.Gap(8),
									s.Radius(8),
									s.Align(s.Center),
									s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
									s.BorderWidth(1),
									s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
								).Children(func() {
									ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
										target := formatBanTarget(entry)
										ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
											ui.Text(target).Style(
												s.FontSize(12.5),
												s.FontWeight(600),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
												s.Grow(1),
												s.MinWidth(0),
												s.SingleLine(true),
											)
											durLbl := "永久"
											if entry.DurationSec > 0 {
												durLbl = theme.FormatDurationShort(entry.DurationSec * 1000)
											}
											ui.Text(durLbl).Style(
												s.FontSize(10.5),
												s.FontWeight(s.Bold),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
												s.Padding(1, 6),
												s.Radius(4),
												s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.DangerSoft })),
												s.NoShrink(true),
											)
										})
										if entry.Reason != "" {
											ui.Text("原因："+entry.Reason).Style(
												s.FontSize(11.5),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
												s.SingleLine(true),
											)
										}
										meta := make([]string, 0, 3)
										if entry.InvokerName != "" {
											meta = append(meta, "操作人 "+entry.InvokerName)
										}
										if entry.CreatedUnix > 0 {
											meta = append(meta, time.Unix(entry.CreatedUnix, 0).Local().Format("2006-01-02 15:04"))
										}
										if entry.Enforcements > 0 {
											meta = append(meta, fmt.Sprintf("拦截 %d 次", entry.Enforcements))
										}
										if len(meta) > 0 {
											ui.Text(strings.Join(meta, " · ")).Style(
												s.FontSize(11),
												s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
												s.SingleLine(true),
											)
										}
									})
									ui.Button("解除").Key(fmt.Sprintf("ban-del-%d", entry.BanID)).Disabled(func() bool {
										st.Revision.Get()
										return m.DeletingBanID != 0
									}).Style(s.Height(28)).OnClick(func() {
										st.DeleteBan(entry.BanID)
										st.Bump()
									})
								})
							})
						})
					})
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

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("关闭").OnClick(func() {
					m.Open = false
					m.Error = ""
					open.Set(false)
					st.Bump()
				})
			})
		})
	})
}

func formatBanTarget(b service.BanEntryDTO) string {
	parts := make([]string, 0, 3)
	if b.UID != "" {
		parts = append(parts, "标识 "+theme.ShortUID(b.UID))
	}
	if b.IP != "" {
		parts = append(parts, "IP "+b.IP)
	}
	if b.Name != "" {
		parts = append(parts, "昵称 "+b.Name)
	} else if b.LastNickname != "" && len(parts) == 0 {
		parts = append(parts, b.LastNickname)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("封禁 #%d", b.BanID)
	}
	return strings.Join(parts, " · ")
}

func uniqueServerGroupOptions(groups []service.ServerGroupDTO) ([]string, []uint64) {
	counts := make(map[string]int, len(groups))
	for _, g := range groups {
		counts[g.Name]++
	}
	opts := make([]string, len(groups))
	ids := make([]uint64, len(groups))
	for i, g := range groups {
		label := g.Name
		if counts[g.Name] > 1 {
			label = fmt.Sprintf("%s（#%d）", g.Name, g.ID)
		}
		opts[i] = label
		ids[i] = g.ID
	}
	return opts, ids
}

func uniqueChannelGroupOptions(groups []service.ChannelGroupDTO) ([]string, []uint64) {
	counts := make(map[string]int, len(groups))
	for _, g := range groups {
		counts[g.Name]++
	}
	opts := make([]string, len(groups))
	ids := make([]uint64, len(groups))
	for i, g := range groups {
		label := g.Name
		if counts[g.Name] > 1 {
			label = fmt.Sprintf("%s（#%d）", g.Name, g.ID)
		}
		opts[i] = label
		ids[i] = g.ID
	}
	return opts, ids
}

func uniqueChannelOptions(channels []service.ChannelDTO) ([]string, []uint64) {
	counts := make(map[string]int, len(channels))
	for _, ch := range channels {
		counts[ch.Name]++
	}
	opts := make([]string, len(channels))
	ids := make([]uint64, len(channels))
	for i, ch := range channels {
		label := ch.Name
		if counts[ch.Name] > 1 {
			label = fmt.Sprintf("%s（#%d）", ch.Name, ch.ID)
		}
		opts[i] = label
		ids[i] = ch.ID
	}
	return opts, ids
}
