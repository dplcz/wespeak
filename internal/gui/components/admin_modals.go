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
	p := st.PaletteTokens()
	m := &st.ClientGroupsModal
	sess := st.Session()

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 420, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconUsers).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				ui.Text("管理分组 · "+m.ClientName).Style(s.FontSize(16), s.FontWeight(s.Bold), s.Grow(1), s.SingleLine(true))
			})

			cl, hasClient := sess.ClientsByID[m.ClientID]
			chName := m.ChannelName
			if hasClient && cl.ChannelID != 0 {
				if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
					chName = ch.Name
				}
			}

			// Server groups section
			sgs := sess.OrderedAssignableServerGroups()
			ui.Column().Style(s.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("服务器组").Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(p.TextSecondary))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(sgs) == 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("暂无可分配的服务器组").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
				} else {
					// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.ScrollView().Style(s.MaxHeight(190), s.Padding(8), s.Gap(6), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
						for _, g := range sgs {
							has := hasClient && slices.Contains(cl.ServerGroups, g.ID)
							label := g.Name
							if !g.IsPermanent {
								label += "（临时）"
							}
							row := ui.Row().Key(fmt.Sprintf("sg-%d", g.ID)).Style(s.Align(s.Center), s.Gap(8))
							row.Children(func() {
								if bmp := st.IconBitmap(g.IconID); bmp != nil {
									ui.Image(bmp).Style(s.Width(14), s.Height(14), s.Radius(2), s.NoShrink(true)).Label(g.Name + "图标")
								} else if svg, col, ok := builtinGroupIcon(g.IconID, p); ok {
									// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true)).Label(g.Name + "图标")
								}
								// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep has in a *ui.Signal and pass it
								cb := ui.Checkbox(&has, label).Disabled(m.Busy || !hasClient)
								// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
								if cb.Changed() {
									st.SetClientServerGroup(g.ID, has)
								}
							})
						}
					})
				}
			})

			// Channel group section (for member's current channel)
			cgs := sess.OrderedAssignableChannelGroups()
			ui.Column().Style(s.Gap(6)).Children(func() {
				title := "频道组"
				if chName != "" {
					title = "频道组（" + chName + "）"
				}
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(p.TextSecondary))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(cgs) == 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("暂无可分配的频道组").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
					return
				}
				opts, ids := uniqueChannelGroupOptions(cgs)
				selIdx := 0
				targetCGID := m.SelectedCGID
				if targetCGID == 0 && hasClient {
					targetCGID = cl.ChannelGroupID
				}
				for i, id := range ids {
					if id == targetCGID {
						selIdx = i
						break
					}
				}
				sel := opts[selIdx]
				m.SelectedCGID = ids[selIdx]
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Select(&sel, opts).Disabled(m.Busy).Style(s.MinWidth(0), s.Grow(1), s.Height(34)).Changed() {
						for i, label := range opts {
							if label == sel {
								m.SelectedCGID = ids[i]
								break
							}
						}
					}
					ui.PrimaryButton("设置").Disabled(m.Busy || m.SelectedCGID == 0).Style(s.Height(34)).OnClick(func() {
						st.SetClientChannelGroup(m.SelectedCGID)
					})
				})
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Busy {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("正在同步分组变更…").Style(s.FontSize(12), s.TextColor(p.TextMuted))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("完成").OnClick(func() {
					m.Open = false
					m.Error = ""
				})
			})
		})
	})
}

func privilegeKeysModal(st *store.AppStore) {
	c := ui.Current()
	p := st.PaletteTokens()
	m := &st.PrivilegeKeysModal
	sess := st.Session()

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 520, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconKey).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				ui.Text("权限密钥管理").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				refreshBtn := ui.ButtonBase().Key("pk-refresh").Style(s.Width(28), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("刷新密钥列表").Label("刷新").Disabled(m.Loading)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if refreshBtn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					refreshBtn.Background(p.Hover)
				}
				refreshBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconRefresh).Style(s.Width(14), s.Height(14), s.TextColor(p.TextMuted))
				})
				refreshBtn.OnClick(func() {
					st.RefreshPrivilegeKeys()
				})
			})

			// Create new key panel
			// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Padding(12), s.Gap(10), s.Radius(10), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("生成新密钥").Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(p.TextSecondary))

				typeIdx := 0
				if m.TokenType == "channel_group" {
					typeIdx = 1
				}
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep typeIdx in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Segmented(&typeIdx, "服务器组密钥", "频道组密钥").FillEqually().Changed() {
					if typeIdx == 1 {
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
				}

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.TokenType == "channel_group" {
					cgs := sess.OrderedAssignableChannelGroups()
					chs := sess.OrderedChannels()
					cols := 2
					if st.PhoneMode {
						cols = 1
					}
					ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(8)).Children(func() {
						labeledField(p, "目标频道组", func() {
							if len(cgs) == 0 {
								// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("暂无频道组").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
								return
							}
							opts, ids := uniqueChannelGroupOptions(cgs)
							selIdx := 0
							for i, id := range ids {
								if id == m.GroupID {
									selIdx = i
									break
								}
							}
							sel := opts[selIdx]
							m.GroupID = ids[selIdx]
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							if ui.Select(&sel, opts).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34)).Changed() {
								for i, l := range opts {
									if l == sel {
										m.GroupID = ids[i]
										break
									}
								}
							}
						})
						labeledField(p, "目标频道", func() {
							if len(chs) == 0 {
								// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("暂无频道").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
								return
							}
							opts, ids := uniqueChannelOptions(chs)
							selIdx := 0
							for i, id := range ids {
								if id == m.ChannelID {
									selIdx = i
									break
								}
							}
							sel := opts[selIdx]
							m.ChannelID = ids[selIdx]
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							if ui.Select(&sel, opts).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34)).Changed() {
								for i, l := range opts {
									if l == sel {
										m.ChannelID = ids[i]
										break
									}
								}
							}
						})
					})
				} else {
					sgs := sess.OrderedAssignableServerGroups()
					labeledField(p, "目标服务器组", func() {
						if len(sgs) == 0 {
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("暂无服务器组").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
							return
						}
						opts, ids := uniqueServerGroupOptions(sgs)
						selIdx := 0
						for i, id := range ids {
							if id == m.GroupID {
								selIdx = i
								break
							}
						}
						sel := opts[selIdx]
						m.GroupID = ids[selIdx]
						// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Select(&sel, opts).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34)).Changed() {
							for i, l := range opts {
								if l == sel {
									m.GroupID = ids[i]
									break
								}
							}
						}
					})
				}

				ui.Row().Style(s.Gap(8), s.Align(s.End)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						labeledField(p, "备注说明（可选）", func() {
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Description in a *ui.Signal and pass it
							ui.TextInput(&m.Description).Placeholder("例如 新成员邀请").Style(s.Width(s.Percent(100)), s.Height(34))
						})
					})
					genLbl := "生成密钥"
					if m.Submitting {
						genLbl = "生成中…"
					}
					ui.PrimaryButton(genLbl).Disabled(m.Submitting || m.GroupID == 0).Style(s.Height(34), s.NoShrink(true)).OnClick(func() {
						st.CreatePrivilegeKey()
					})
				})
			})

			// Newly generated token banner with one-click copy
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.LastGeneratedToken != "" {
				// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Accent.Alpha(0.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(s.Padding(10, 12), s.Gap(8), s.Radius(8), s.Align(s.Center), s.Background(p.AccentSoft), s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.4))).Children(func() {
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("已生成密钥（点击复制发送给成员）").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(p.Accent))
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.LastGeneratedToken).Style(s.FontSize(12.5), s.TextColor(p.Text), s.SingleLine(true)).Selectable()
					})
					ui.PrimaryButton("复制").Style(s.Height(30)).OnClick(func() {
						c.WriteClipboard(m.LastGeneratedToken)
						st.PushToast(store.ToastNotice{Title: "已复制权限密钥", Type: "success"})
					})
				})
			}

			// Unused keys list
			ui.Column().Style(s.Gap(6)).Children(func() {
				header := fmt.Sprintf("未使用密钥（%d）", len(m.Keys))
				if m.Loading {
					header = "未使用密钥（加载中…）"
				}
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(header).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(p.TextSecondary))

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(m.Keys) == 0 && !m.Loading {
					// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(s.Padding(16), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("暂无未使用的权限密钥").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
					})
				} else if len(m.Keys) > 0 {
					// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.ScrollView().Style(s.MaxHeight(200), s.Padding(8), s.Gap(6), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
						for _, k := range m.Keys {
							keyItem := k
							// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Row().Key("pk-"+keyItem.Token).Style(s.Padding(8, 10), s.Gap(8), s.Radius(8), s.Align(s.Center), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
								ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
									ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										typeLbl := "服务器组"
										if keyItem.Type == "channel_group" {
											typeLbl = "频道组"
										}
										// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(typeLbl).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(p.Accent), s.Padding(1, 6), s.Radius(4), s.Background(p.AccentSoft), s.NoShrink(true))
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
										// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(target).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true))
									})
									// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(keyItem.Token).Style(s.FontSize(11.5), s.TextColor(p.TextSecondary), s.SingleLine(true)).Selectable()
									metaParts := make([]string, 0, 2)
									if keyItem.Description != "" {
										metaParts = append(metaParts, keyItem.Description)
									}
									if keyItem.CreatedUnix > 0 {
										metaParts = append(metaParts, time.Unix(keyItem.CreatedUnix, 0).Local().Format("2006-01-02 15:04"))
									}
									if len(metaParts) > 0 {
										// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(strings.Join(metaParts, " · ")).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
									}
								})
								copyBtn := ui.ButtonBase().Key("pk-cp-"+keyItem.Token).Style(s.Width(28), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("复制密钥").Label("复制")
								// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
								if copyBtn.Hovered() {
									// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
									copyBtn.Background(p.Hover)
								}
								copyBtn.Children(func() {
									// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Icon(theme.IconCopy).Style(s.Width(13), s.Height(13), s.TextColor(p.TextSecondary))
								})
								copyBtn.OnClick(func() {
									c.WriteClipboard(keyItem.Token)
									st.PushToast(store.ToastNotice{Title: "已复制权限密钥", Type: "info"})
								})

								delBtn := ui.ButtonBase().Key("pk-del-"+keyItem.Token).Style(s.Width(28), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("删除密钥").Label("删除").Disabled(m.DeletingToken != "")
								// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
								if delBtn.Hovered() {
									// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
									delBtn.Background(p.DangerSoft)
								}
								delBtn.Children(func() {
									// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Icon(theme.IconTrash).Style(s.Width(13), s.Height(13), s.TextColor(p.Danger))
								})
								delBtn.OnClick(func() {
									st.DeletePrivilegeKey(keyItem.Token)
								})
							})
						}
					})
				}
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("关闭").OnClick(func() {
					m.Open = false
					m.Error = ""
				})
			})
		})
	})
}

func serverEditModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ServerEditModal
	wasOpen := m.Open

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		dirty := m.SyncDirty()
		advancedModalBody(450, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconServer).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				ui.Text("编辑服务器设置").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				UnsavedStatusPill(st, store.FormKeyServerEdit, dirty)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.Loading {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("同步中…").Style(s.FontSize(12), s.TextColor(p.TextMuted), s.NoShrink(true))
				}
			})
			UnsavedAccentBar(st, store.FormKeyServerEdit, dirty)

			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep m.Page in a *ui.Signal and pass it
			ui.Segmented(&m.Page, "常规", "外观", "分组", "版本", "防刷屏").FillEqually()
			adminPage(m.Page, func() {
				if m.Page != 0 {
					serverAdvancedSettings(st)
					return
				}
				labeledField(p, "服务器名称", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Name in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.TextInput(&m.Name).Placeholder("输入服务器显示名称").Style(s.Width(s.Percent(100))).Changed() {
						m.Dirty = true
					}
				})
				labeledField(p, "欢迎消息", func() {
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if bbcodeTextInput("server-welcome", &m.WelcomeMessage, p, bbcodeInputOptions{
						label:       "欢迎消息输入框",
						placeholder: "成员连接时显示的欢迎语",
						widthPct:    100,
						phoneMode:   st.PhoneMode,
					}).Changed() {
						m.Dirty = true
					}
				})
				labeledField(p, "服务器公告", func() {
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if bbcodeTextInput("server-hostmsg", &m.HostMessage, p, bbcodeInputOptions{
						label:       "服务器公告输入框",
						placeholder: "可选公告内容",
						widthPct:    100,
						phoneMode:   st.PhoneMode,
					}).Changed() {
						m.Dirty = true
					}
				})
				labeledField(p, "公告显示方式", func() {
					modes := []struct {
						val, label string
					}{
						{"none", "不显示"},
						{"log", "仅在日志显示"},
						{"modal", "弹窗提示"},
						{"modalquit", "弹窗提示并断开"},
					}
					labels := make([]string, len(modes))
					sel := modes[0].label
					for i, item := range modes {
						labels[i] = item.label
						if item.val == m.HostMessageMode {
							sel = item.label
						}
					}
					// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Select(&sel, labels).Style(s.Width(s.Percent(100))).Changed() {
						m.Dirty = true
						for _, item := range modes {
							if item.label == sel {
								m.HostMessageMode = item.val
								break
							}
						}
					}
				})

				pwHint := "可选，留空表示不修改或无密码"
				if m.HasPassword {
					pwHint = "留空保持原密码"
				}
				labeledField(p, "服务器密码", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Password in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.TextInput(&m.Password).Password(true).Placeholder(pwHint).Disabled(m.ClearPassword).Style(s.Width(s.Percent(100))).Changed() {
						m.Dirty = true
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.HasPassword {
					// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep m.ClearPassword in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if ui.Checkbox(&m.ClearPassword, "清除现有服务器密码").Changed() {
						m.Dirty = true
					}
				}

				cols := 2
				if st.PhoneMode {
					cols = 1
				}
				ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledField(p, "最大人数", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.MaxClientsStr in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if ui.TextInput(&m.MaxClientsStr).Placeholder("例如 32").Style(s.Width(s.Percent(100))).Changed() {
							m.Dirty = true
						}
					})
					labeledField(p, "最低安全等级", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.SecurityLevelStr in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if ui.TextInput(&m.SecurityLevelStr).Placeholder("0 到 64，例如 8").Style(s.Width(s.Percent(100))).Changed() {
							m.Dirty = true
						}
					})
				})

			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes *m, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Submitting).OnClick(func() {
					st.ClearFormSaved(store.FormKeyServerEdit)
					*m = store.ServerEditModalState{}
				})
				submitLbl := "保存设置"
				if m.Submitting {
					submitLbl = "正在保存…"
				}
				ui.PrimaryButton(submitLbl).Disabled(m.Submitting).OnClick(func() {
					st.SubmitServerEditModal()
				})
			})
		})
	})
	if wasOpen && !m.Open {
		st.ClearFormSaved(store.FormKeyServerEdit)
	}
}

func bansModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.BansModal

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 540, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconShield).Style(s.Width(18), s.Height(18), s.TextColor(p.Danger))
				ui.Text("封禁记录管理").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				refreshBtn := ui.ButtonBase().Key("ban-refresh").Style(s.Width(28), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("刷新封禁列表").Label("刷新").Disabled(m.Loading)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if refreshBtn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					refreshBtn.Background(p.Hover)
				}
				refreshBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconRefresh).Style(s.Width(14), s.Height(14), s.TextColor(p.TextMuted))
				})
				refreshBtn.OnClick(func() {
					st.RefreshBans()
				})
			})

			// Add ban form
			// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Padding(12), s.Gap(8), s.Radius(10), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("添加封禁规则（至少填写 IP、昵称或身份标识中的一项）").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(p.TextSecondary))
				cols := 3
				if st.PhoneMode {
					cols = 1
				}
				ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(8)).Children(func() {
					labeledField(p, "IP 地址", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.IP in a *ui.Signal and pass it
						ui.TextInput(&m.IP).Placeholder("可选").Style(s.Width(s.Percent(100)))
					})
					labeledField(p, "昵称匹配", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Name in a *ui.Signal and pass it
						ui.TextInput(&m.Name).Placeholder("可选").Style(s.Width(s.Percent(100)))
					})
					labeledField(p, "身份标识", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.UID in a *ui.Signal and pass it
						ui.TextInput(&m.UID).Placeholder("可选").Style(s.Width(s.Percent(100)))
					})
				})

				renderDurationField := func() {
					labeledField(p, "封禁时长", func() {
						labels := []string{"10 分钟", "1 小时", "1 天", "7 天", "永久"}
						values := []int64{600, 3600, 86400, 604800, 0}
						sel := labels[1]
						for i, v := range values {
							if v == m.DurationSec {
								sel = labels[i]
								break
							}
						}
						// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Select(&sel, labels).Style(s.MinWidth(0), s.Width(s.Percent(100)), s.Height(34)).Changed() {
							for i, l := range labels {
								if l == sel {
									m.DurationSec = values[i]
									break
								}
							}
						}
					})
				}
				renderReasonField := func() {
					labeledField(p, "原因（可选）", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Reason in a *ui.Signal and pass it
						ui.TextInput(&m.Reason).Placeholder("填写封禁原因").Style(s.Width(s.Percent(100)), s.Height(34))
					})
				}
				addLbl := "添加封禁"
				if m.Submitting {
					addLbl = "提交中…"
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if st.PhoneMode {
					ui.Column().Style(s.Gap(8)).Children(func() {
						renderDurationField()
						renderReasonField()
						ui.PrimaryButton(addLbl).Disabled(m.Submitting).Style(s.Width(s.Percent(100)), s.Height(34)).OnClick(func() {
							st.AddBanFromModal()
						})
					})
				} else {
					ui.Row().Style(s.Gap(8), s.Align(s.End)).Children(func() {
						ui.Column().Style(s.Width(128), s.NoShrink(true)).Children(renderDurationField)
						ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(renderReasonField)
						ui.PrimaryButton(addLbl).Disabled(m.Submitting).Style(s.Height(34), s.NoShrink(true)).OnClick(func() {
							st.AddBanFromModal()
						})
					})
				}
			})

			// Active ban list
			ui.Column().Style(s.Gap(6)).Children(func() {
				header := fmt.Sprintf("当前封禁记录（%d）", len(m.Bans))
				if m.Loading {
					header = "当前封禁记录（加载中…）"
				}
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(header).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(p.TextSecondary))

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(m.Bans) == 0 && !m.Loading {
					// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(s.Padding(16), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("暂无封禁记录").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
					})
				} else if len(m.Bans) > 0 {
					// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.ScrollView().Style(s.MaxHeight(220), s.Padding(8), s.Gap(6), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
						for _, b := range m.Bans {
							entry := b
							// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Row().Key(fmt.Sprintf("ban-%d", entry.BanID)).Style(s.Padding(8, 10), s.Gap(8), s.Radius(8), s.Align(s.Center), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
								ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
									target := formatBanTarget(entry)
									ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(target).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
										durLbl := "永久"
										if entry.DurationSec > 0 {
											durLbl = theme.FormatDurationShort(entry.DurationSec * 1000)
										}
										// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										// TODO(mygo 1.0): .Background(p.DangerSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(durLbl).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(p.Danger), s.Padding(1, 6), s.Radius(4), s.Background(p.DangerSoft), s.NoShrink(true))
									})
									if entry.Reason != "" {
										// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text("原因："+entry.Reason).Style(s.FontSize(11.5), s.TextColor(p.TextSecondary), s.SingleLine(true))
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
										// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
									}
								})
								ui.Button("解除").Key(fmt.Sprintf("ban-del-%d", entry.BanID)).
									Disabled(m.DeletingBanID != 0).Style(s.Height(28)).OnClick(func() {
									st.DeleteBan(entry.BanID)
								})
							})
						}
					})
				}
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("关闭").OnClick(func() {
					m.Open = false
					m.Error = ""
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
