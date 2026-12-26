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

// Modals renders all active L3 modal dialogs and alert confirmations for the window.
func Modals(st *store.AppStore) {
	quickConnectModal(st)
	bookmarkModal(st)
	channelPasswordModal(st)
	privilegeKeyModal(st)
	hostMessageModal(st)
	clientModerationModal(st)
	moveClientModal(st)
	channelEditorModal(st)
	channelDeleteModal(st)
	moveChannelModal(st)
	clientGroupsModal(st)
	privilegeKeysModal(st)
	serverEditModal(st)
	bansModal(st)
	clientDBModal(st)
	profileModal(st)
	pokeModal(st)
	offlineModal(st)
	whisperModal(st)
	identityCreateModal(st)
	identityQRModal(st)
	deleteConfirmAlert(st)
}

func quickConnectModal(st *store.AppStore) {
	p := st.PaletteTokens()
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep st.QuickConnectModalOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&st.QuickConnectModalOpen, func() {
		modalBody(st, 420, 14, func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Text("快速连接服务器").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				// TODO(mygo 1.0): this handler changes st.QuickConnectModalOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.ButtonBase().Style(s.Width(28), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
					Children(func() {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Icon(theme.IconClose).Style(s.Width(15), s.Height(15), s.TextColor(p.TextMuted))
					}).OnClick(func() {
					st.QuickConnectModalOpen = false
				})
			})

			QuickConnectFormBody(st)
		})
	})
}

// QuickConnectFormBody renders the shared quick-connect form used both on Welcome page and QuickConnect modal.
func QuickConnectFormBody(st *store.AppStore) {
	p := st.PaletteTokens()
	f := &st.QuickConnect
	sess := st.Session()

	ui.Column().Style(s.Gap(10)).Children(func() {
		labeledField(p, "服务器地址", func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.Address in a *ui.Signal and pass it
			in := ui.TextInput(&f.Address).Placeholder("例如 voice.example.com 或 地址:端口").Style(s.Width(s.Percent(100)))
			in.OnSubmit(func() {
				st.ConnectQuick()
			})
		})
		labeledField(p, "显示昵称", func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.Nickname in a *ui.Signal and pass it
			in := ui.TextInput(&f.Nickname).Placeholder("输入你在频道中的昵称").Style(s.Width(s.Percent(100)))
			in.OnSubmit(func() {
				st.ConnectQuick()
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(st.Identities) > 0 {
			labeledField(p, "使用身份", func() {
				names := make([]string, 0, len(st.Identities)+1)
				names = append(names, "默认身份")
				selected := "默认身份"
				for _, id := range st.Identities {
					label := fmt.Sprintf("%s（安全等级 %d）", id.Name, id.SecurityLevel)
					names = append(names, label)
					if id.ID == f.IdentityID {
						selected = label
					}
				}
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Select(&selected, names).Style(s.Width(s.Percent(100))).Changed() {
					if selected == "默认身份" {
						f.IdentityID = ""
					} else {
						for _, id := range st.Identities {
							label := fmt.Sprintf("%s（安全等级 %d）", id.Name, id.SecurityLevel)
							if label == selected {
								f.IdentityID = id.ID
								break
							}
						}
					}
				}
			})
		}

		// TODO(mygo 1.0): ui.Collapsible takes a signal in 1.0, not a pointer: keep f.AdvancedOpen in a *ui.Signal and pass it
		ui.Collapsible("更多连接选项", &f.AdvancedOpen, func() {
			ui.Column().Style(s.Gap(8), s.Padding(6, 0, 0, 0)).Children(func() {
				labeledField(p, "服务器密码", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.ServerPassword in a *ui.Signal and pass it
					ui.TextInput(&f.ServerPassword).Password(true).Placeholder("无密码请留空").Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "默认进入频道", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.DefaultChannel in a *ui.Signal and pass it
					ui.TextInput(&f.DefaultChannel).Placeholder("例如 大厅 或 /1").Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "频道密码", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.ChannelPassword in a *ui.Signal and pass it
					ui.TextInput(&f.ChannelPassword).Password(true).Placeholder("无密码请留空").Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "权限密钥", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.DefaultToken in a *ui.Signal and pass it
					ui.TextInput(&f.DefaultToken).Password(true).Placeholder("可选").Style(s.Width(s.Percent(100)))
				})
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep f.AutoSubscribeAll in a *ui.Signal and pass it
				ui.Checkbox(&f.AutoSubscribeAll, "连接后显示全部频道成员")
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep f.AutoReconnect in a *ui.Signal and pass it
				ui.Checkbox(&f.AutoReconnect, "断线后自动重连")
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if f.Error != "" {
			// TODO(mygo 1.0): .Background(p.DangerSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Padding(8, 10), s.Radius(8), s.Background(p.DangerSoft)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(f.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			})
		}

		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
			btnLabel := "立即连接"
			if sess.Connecting {
				btnLabel = "正在连接…"
			}
			ui.PrimaryButton(btnLabel).Disabled(sess.Connecting || strings.TrimSpace(f.Address) == "").Style(s.Grow(1), s.Height(38)).OnClick(func() {
				st.ConnectQuick()
			})
		})
	})
}

type bookmarkLocalKey struct{}

type bookmarkModalLocal struct {
	wasOpen      bool
	editingID    string
	lastSeq      uint64
	lastResetGen uint64
	baseline     store.BookmarkFormSnapshot
}

func bookmarkModal(st *store.AppStore) {
	c := ui.Current()
	p := st.PaletteTokens()
	m := &st.BookmarkModal
	wasOpen := m.Open
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	local := ui.Local(c.Root(), bookmarkLocalKey{}, func() bookmarkModalLocal {
		return bookmarkModalLocal{}
	})
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		seq, active, resetGen, rawSnap := st.FormSavedState(store.FormKeyBookmark)
		if !local.wasOpen || resetGen != local.lastResetGen {
			local.wasOpen = true
			local.editingID = m.EditingID
			local.lastSeq = seq
			local.lastResetGen = resetGen
			local.baseline = m.Snapshot()
		}
		if active && seq != local.lastSeq {
			local.lastSeq = seq
			local.editingID = m.EditingID
			if savedSnap, ok := rawSnap.(store.BookmarkFormSnapshot); ok {
				local.baseline = savedSnap
			} else {
				local.baseline = m.Snapshot()
			}
		} else if m.EditingID != local.editingID {
			local.editingID = m.EditingID
			local.baseline = m.Snapshot()
		}
		dirty := m.DirtyComparedTo(local.baseline)
		submitting := st.IsFormSubmitting(store.FormKeyBookmark)

		cols := 2
		if st.PhoneMode {
			cols = 1
		}
		modalBody(st, 450, 12, func() {
			title := "新建书签"
			if m.EditingID != "" {
				title = "编辑书签"
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				UnsavedStatusPill(st, store.FormKeyBookmark, dirty)
			})
			UnsavedAccentBar(st, store.FormKeyBookmark, dirty)

			ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledField(p, "书签名称", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Name in a *ui.Signal and pass it
					ui.TextInput(&m.Name).Placeholder("例如 好友开黑房").Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "服务器地址", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Address in a *ui.Signal and pass it
					ui.TextInput(&m.Address).Placeholder("地址或 地址:端口").Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "昵称", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Nickname in a *ui.Signal and pass it
					ui.TextInput(&m.Nickname).Placeholder("留空使用默认昵称").Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "默认进入频道", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.DefaultChannel in a *ui.Signal and pass it
					ui.TextInput(&m.DefaultChannel).Placeholder("可选").Style(s.Width(s.Percent(100)))
				})
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(st.Identities) > 0 {
				labeledField(p, "绑定身份", func() {
					names := make([]string, 0, len(st.Identities)+1)
					names = append(names, "使用默认身份")
					selected := "使用默认身份"
					for _, id := range st.Identities {
						names = append(names, id.Name)
						if id.ID == m.IdentityID {
							selected = id.Name
						}
					}
					// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if ui.Select(&selected, names).Style(s.Width(s.Percent(100))).Changed() {
						if selected == "使用默认身份" {
							m.IdentityID = ""
						} else {
							for _, id := range st.Identities {
								if id.Name == selected {
									m.IdentityID = id.ID
									break
								}
							}
						}
					}
				})
			}

			srvPwHint := "无密码请留空"
			if m.HasServerPassword {
				srvPwHint = "已设置密码，留空保持不变"
			}
			chPwHint := "无密码请留空"
			if m.HasChannelPassword {
				chPwHint = "已设置密码，留空保持不变"
			}
			tokHint := "可选"
			if m.HasDefaultToken {
				tokHint = "已设置密钥，留空保持不变"
			}
			ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledField(p, "服务器密码", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.ServerPassword in a *ui.Signal and pass it
					ui.TextInput(&m.ServerPassword).Password(true).Placeholder(srvPwHint).Style(s.Width(s.Percent(100)))
				})
				labeledField(p, "频道密码", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.ChannelPassword in a *ui.Signal and pass it
					ui.TextInput(&m.ChannelPassword).Password(true).Placeholder(chPwHint).Style(s.Width(s.Percent(100)))
				})
			})
			labeledField(p, "权限密钥", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.DefaultToken in a *ui.Signal and pass it
				ui.TextInput(&m.DefaultToken).Password(true).Placeholder(tokHint).Style(s.Width(s.Percent(100)))
			})
			labeledField(p, "备注", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Notes in a *ui.Signal and pass it
				ui.TextInput(&m.Notes).Placeholder("可选说明").Style(s.Width(s.Percent(100)))
			})
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep m.AutoSubscribeAll in a *ui.Signal and pass it
			ui.Checkbox(&m.AutoSubscribeAll, "连接后显示全部频道成员")

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, local.wasOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(submitting).OnClick(func() {
					m.Open = false
					local.wasOpen = false
					st.ClearFormSaved(store.FormKeyBookmark)
				})
				saveLbl := "保存书签"
				if submitting {
					saveLbl = "正在保存…"
				}
				ui.PrimaryButton(saveLbl).Disabled(submitting).OnClick(func() {
					st.SubmitBookmarkModal()
				})
			})
		})
	})
	if wasOpen && !m.Open {
		local.wasOpen = false
		st.ClearFormSaved(store.FormKeyBookmark)
	}
}

func channelPasswordModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ChannelPasswordModal
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 360, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconLock).Style(s.Width(18), s.Height(18), s.TextColor(p.Away))
				ui.Text("输入频道密码").Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("加入「"+m.ChannelName+"」需要输入频道密码").Style(s.FontSize(13), s.TextColor(p.TextSecondary))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Password in a *ui.Signal and pass it
			in := ui.TextInput(&m.Password).Password(true).Placeholder("请输入密码").AutoFocus().Style(s.Width(s.Percent(100)))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").OnClick(func() {
					m.Open = false
				})
				label := "进入频道"
				if m.Submitting {
					label = "正在验证…"
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if (ui.PrimaryButton(label).Disabled(m.Submitting).Clicked() || in.Submitted()) && !m.Submitting {
					st.JoinChannel(m.ChannelID, m.Password)
				}
			})
		})
	})
}

func privilegeKeyModal(st *store.AppStore) {
	m := &st.PrivilegeKeyModal
	if !m.Open {
		return
	}
	if m.SessionID != st.ActiveSessionID || !st.IsConnected() {
		st.ClosePrivilegeKeyModal()
		return
	}
	p := st.PaletteTokens()
	pending := st.PrivilegeKeyPending()
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	panel := ui.Modal(&m.Open, func() {
		modalBody(st, 380, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconKey).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
				ui.Text("兑换权限密钥").Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			hint := "请输入服务器管理员提供的权限密钥以获取对应权限"
			if m.FromServerHint {
				hint = "当前服务器提示需要输入权限密钥以完成权限授予"
			}
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hint).Style(s.FontSize(13), s.TextColor(p.TextSecondary))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Token in a *ui.Signal and pass it
			in := ui.TextInput(&m.Token).Password(true).ReadOnly(m.Submitting).Placeholder("请输入权限密钥").AutoFocus().Style(s.Width(s.Percent(100)))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if in.Changed() {
				m.Error = ""
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				closeLabel := "取消"
				if m.Submitting {
					closeLabel = "关闭"
				}
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(closeLabel).OnClick(func() {
					m.Open = false
				})
				label := "兑换"
				if pending {
					label = "正在兑换…"
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if (ui.PrimaryButton(label).Disabled(pending).Clicked() || in.Submitted()) && !pending {
					st.SubmitPrivilegeKeyModal()
				}
			})
		})
	})
	if !m.Open || (st.PhoneMode && panel.OverlayShortcut(0, ui.KeyBack)) {
		st.ClosePrivilegeKeyModal()
	}
}

func hostMessageModal(st *store.AppStore) {
	m := &st.HostMessageModal
	if !m.Open {
		return
	}
	p := st.PaletteTokens()
	title := "服务器公告"
	icon := theme.IconServer
	iconColor := p.Accent
	fallbackMsg := "服务器没有提供公告内容"
	if m.IsQuit {
		title = "服务器已断开连接"
		icon = theme.IconDisconnect
		iconColor = p.Danger
		fallbackMsg = "服务器要求断开连接"
	}
	maxImgW := float32(390)
	if st.PhoneMode {
		maxImgW = 260
	}
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	panel := ui.Modal(&m.Open, func() {
		modalBody(st, 440, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(iconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(iconColor), s.NoShrink(true))
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if m.ServerName != "" {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.ServerName).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.SingleLine(true))
					}
				})
			})
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Padding(10, 12), s.Radius(8), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Width(s.Fill)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if strings.TrimSpace(m.Message) == "" {
					// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(fallbackMsg).Style(s.FontSize(13.5), s.TextColor(p.TextSecondary))
				} else {
					BBCodeText(st, p, m.Message, BBCodeOptions{
						FontSize:                 13.5,
						TextColor:                p.Text,
						MaxImgW:                  maxImgW,
						MaxImgH:                  260,
						UseHostMessageImageCache: true,
					})
				}
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.PrimaryButton("我知道了").AutoFocus().OnClick(func() {
					m.Open = false
				})
			})
		})
	})
	if !m.Open || (st.PhoneMode && panel.OverlayShortcut(0, ui.KeyBack)) {
		st.CloseHostMessageModal()
	}
}

func clientModerationModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ClientModerationModal
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 380, 12, func() {
			title := "踢出频道"
			actionLbl := "确认踢出"
			desc := "将「" + m.ClientName + "」移回默认频道"
			switch m.Mode {
			case "kick_server":
				title = "踢出服务器"
				desc = "将「" + m.ClientName + "」踢出当前服务器"
			case "ban":
				title = "封禁成员"
				actionLbl = "确认封禁"
				desc = "限制「" + m.ClientName + "」再次加入当前服务器"
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconShield).Style(s.Width(18), s.Height(18), s.TextColor(p.Danger))
				ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(desc).Style(s.FontSize(13), s.TextColor(p.TextSecondary))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Mode == "ban" {
				labeledField(p, "封禁时长", func() {
					labels := []string{"10 分钟", "1 小时", "1 天", "7 天", "永久"}
					values := []int64{600, 3600, 86400, 604800, 0}
					sel := labels[1]
					for i, v := range values {
						if v == m.BanDurationSec {
							sel = labels[i]
							break
						}
					}
					// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if ui.Select(&sel, labels).Style(s.Width(s.Percent(100))).Changed() {
						for i, l := range labels {
							if l == sel {
								m.BanDurationSec = values[i]
								break
							}
						}
					}
				})
			}
			labeledField(p, "原因（可选）", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Reason in a *ui.Signal and pass it
				ui.TextInput(&m.Reason).Placeholder("填写说明（可留空）").AutoFocus().Style(s.Width(s.Percent(100)))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Submitting).OnClick(func() {
					m.Open = false
					m.Error = ""
				})
				if m.Submitting {
					actionLbl = "正在提交…"
				}
				ui.PrimaryButton(actionLbl).Disabled(m.Submitting).OnClick(func() {
					st.SubmitModerationModal()
				})
			})
		})
	})
}

func moveClientModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.MoveClientModal
	sess := st.Session()
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 380, 12, func() {
			ui.Text("移动成员 · "+m.ClientName).Style(s.FontSize(16), s.FontWeight(s.Bold))
			channels := sess.OrderedChannels()
			opts := make([]string, 0, len(channels))
			ids := make([]uint64, 0, len(channels))
			sel := ""
			for _, ch := range channels {
				label := ch.Name
				if ch.ID == sess.OwnChannelID {
					label += "（当前频道）"
				}
				opts = append(opts, label)
				ids = append(ids, ch.ID)
				if ch.ID == m.TargetChannelID {
					sel = label
				}
			}
			if sel == "" && len(opts) > 0 {
				sel = opts[0]
				m.TargetChannelID = ids[0]
			}
			labeledField(p, "目标频道", func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(opts) == 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("暂无可用频道").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
					return
				}
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Select(&sel, opts).Style(s.Width(s.Percent(100))).Changed() {
					for i, label := range opts {
						if label == sel {
							m.TargetChannelID = ids[i]
							break
						}
					}
				}
			})
			labeledField(p, "频道密码（若目标频道加密，可选）", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Password in a *ui.Signal and pass it
				ui.TextInput(&m.Password).Password(true).Placeholder("留空或填写频道密码").Style(s.Width(s.Percent(100)))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Submitting).OnClick(func() {
					m.Open = false
					m.Error = ""
				})
				label := "移动"
				if m.Submitting {
					label = "正在移动…"
				}
				ui.PrimaryButton(label).Disabled(m.Submitting || len(opts) == 0).OnClick(func() {
					st.SubmitMoveClientModal()
				})
			})
		})
	})
}

func channelEditorModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ChannelEditorModal
	wasOpen := m.Open
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		dirty := m.HasUnsavedChanges()
		advancedModalBody(430, func() {
			title := "新建频道"
			submitLbl := "创建频道"
			if m.Editing {
				title = "编辑频道"
				submitLbl = "保存修改"
			} else if m.ParentID != 0 {
				title = "新建子频道"
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				UnsavedStatusPill(st, store.FormKeyChannelEditor, dirty)
			})
			UnsavedAccentBar(st, store.FormKeyChannelEditor, dirty)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !m.Editing && m.ParentName != "" {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("所属上级频道："+m.ParentName).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
			}
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep m.Page in a *ui.Signal and pass it
			ui.Segmented(&m.Page, "常规", "语音", "高级").FillEqually()
			adminPage(m.Page, func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch m.Page {
				case 0:
					labeledField(p, "频道名称", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Name in a *ui.Signal and pass it
						ui.TextInput(&m.Name).Placeholder("例如 开黑大厅").AutoFocus().Style(s.Width(s.Percent(100)))
					})
					labeledField(p, "频道话题", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Topic in a *ui.Signal and pass it
						ui.TextInput(&m.Topic).Placeholder("可选简短说明").Style(s.Width(s.Percent(100)))
					})
					labeledField(p, "频道说明", func() {
						bbcodeTextInput("channel-desc", &m.Description, p, bbcodeInputOptions{
							label:       "频道说明输入框",
							placeholder: "可选详细说明",
							widthPct:    100,
							phoneMode:   st.PhoneMode,
						})
					})
					pwHint := "可选，留空表示不设密码"
					if m.Editing && m.HasPassword {
						pwHint = "留空保持原密码"
					}
					labeledField(p, "频道密码", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Password in a *ui.Signal and pass it
						ui.TextInput(&m.Password).Password(true).Placeholder(pwHint).Disabled(m.ClearPassword).Style(s.Width(s.Percent(100)))
					})
					if m.Editing && m.HasPassword {
						// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep m.ClearPassword in a *ui.Signal and pass it
						ui.Checkbox(&m.ClearPassword, "清除现有频道密码")
					}
					labeledField(p, "频道类型", func() {
						typeIdx := 0
						switch m.ChannelType {
						case "semipermanent":
							typeIdx = 1
						case "temporary":
							typeIdx = 2
						}
						// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep typeIdx in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Segmented(&typeIdx, "永久", "半永久", "临时").FillEqually().Changed() {
							switch typeIdx {
							case 1:
								m.ChannelType = "semipermanent"
							case 2:
								m.ChannelType = "temporary"
							default:
								m.ChannelType = "permanent"
							}
						}
					})
					labeledField(p, "人数上限", func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.MaxClientsStr in a *ui.Signal and pass it
						ui.TextInput(&m.MaxClientsStr).Placeholder("留空或 -1 表示不限人数").Style(s.Width(s.Percent(100)))
					})

				case 1:
					labeledField(p, "声音模式", func() {
						codecIdx := 0
						if m.Codec == "opus_music" {
							codecIdx = 1
						}
						// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep codecIdx in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Segmented(&codecIdx, "语音通话", "音乐播放").FillEqually().Changed() {
							if codecIdx == 1 {
								m.Codec = "opus_music"
							} else {
								m.Codec = "opus_voice"
							}
						}
					})
					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Row().Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("音质等级").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1))
							ui.Textf("%.0f / 10", m.Quality).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
						})
						// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep m.Quality in a *ui.Signal and pass it
						ui.Slider(&m.Quality, 0, 10).Style(s.Width(s.Percent(100)))
					})

					channelVoiceSettings(st)
				case 2:
					channelAdvancedSettings(st)
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes *m, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Submitting).OnClick(func() {
					st.ClearFormSaved(store.FormKeyChannelEditor)
					*m = store.ChannelEditorModalState{}
				})
				if m.Submitting {
					submitLbl = "正在提交…"
				}
				ui.PrimaryButton(submitLbl).Disabled(m.Submitting).OnClick(func() {
					st.SubmitChannelEditorModal()
				})
			})
		})
	})
	if wasOpen && !m.Open {
		st.ClearFormSaved(store.FormKeyChannelEditor)
	}
}

func channelDeleteModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.ChannelDeleteModal
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 370, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconShield).Style(s.Width(18), s.Height(18), s.TextColor(p.Danger))
				ui.Text("删除频道").Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("确定删除频道「"+m.ChannelName+"」吗？此操作无法撤销。").Style(s.FontSize(13), s.TextColor(p.TextSecondary))
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep m.Force in a *ui.Signal and pass it
			ui.Checkbox(&m.Force, "强制删除（将频道内成员移回默认频道）")
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Submitting).OnClick(func() {
					m.Open = false
					m.Error = ""
				})
				label := "确认删除"
				if m.Submitting {
					label = "正在删除…"
				}
				ui.PrimaryButton(label).Disabled(m.Submitting).OnClick(func() {
					st.SubmitDeleteChannelModal()
				})
			})
		})
	})
}

func moveChannelModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.MoveChannelModal
	sess := st.Session()
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 400, 12, func() {
			ui.Text("移动与排序频道 · "+m.ChannelName).Style(s.FontSize(16), s.FontWeight(s.Bold))

			parents := sess.ChannelParentChoices(m.ChannelID)
			parentLabels := make([]string, len(parents))
			parentSel := ""
			for i, ch := range parents {
				parentLabels[i] = ch.Label
				if ch.ID == m.ParentID {
					parentSel = ch.Label
				}
			}
			if parentSel == "" && len(parents) > 0 {
				parentSel = parents[0].Label
				m.ParentID = parents[0].ID
			}
			labeledField(p, "目标上级频道", func() {
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep parentSel in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Select(&parentSel, parentLabels).Style(s.Width(s.Percent(100))).Changed() {
					for i, label := range parentLabels {
						if label == parentSel {
							if m.ParentID != parents[i].ID {
								m.ParentID = parents[i].ID
								// Default new position to the end of the chosen parent's children.
								m.OrderID = 0
								for _, sib := range sess.ChannelSiblings(m.ParentID) {
									if sib.ID != m.ChannelID {
										m.OrderID = sib.ID
									}
								}
							}
							break
						}
					}
				}
			})

			siblings := sess.ChannelSiblings(m.ParentID)
			orderIDs := []uint64{0}
			orderLabels := []string{"排在最前"}
			for _, sib := range siblings {
				if sib.ID == m.ChannelID {
					continue
				}
				orderIDs = append(orderIDs, sib.ID)
				orderLabels = append(orderLabels, "排在「"+sib.Name+"」之后")
			}
			orderSel := orderLabels[0]
			foundOrder := false
			for i, id := range orderIDs {
				if id == m.OrderID {
					orderSel = orderLabels[i]
					foundOrder = true
					break
				}
			}
			if !foundOrder {
				m.OrderID = 0
			}
			labeledField(p, "同级排序位置", func() {
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep orderSel in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Select(&orderSel, orderLabels).Style(s.Width(s.Percent(100))).Changed() {
					for i, label := range orderLabels {
						if label == orderSel {
							m.OrderID = orderIDs[i]
							break
						}
					}
				}
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, m.Error, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Submitting).OnClick(func() {
					m.Open = false
					m.Error = ""
				})
				label := "确认移动"
				if m.Submitting {
					label = "正在移动…"
				}
				ui.PrimaryButton(label).Disabled(m.Submitting).OnClick(func() {
					st.SubmitMoveChannelModal()
				})
			})
		})
	})
}

type profileLocalKey struct{}

type profileModalLocal struct {
	wasOpen      bool
	avatarPtr    *store.AvatarDraft
	lastSeq      uint64
	lastResetGen uint64
	baseline     store.ProfileFormSnapshot
}

func profileModal(st *store.AppStore) {
	c := ui.Current()
	p := st.PaletteTokens()
	m := &st.ProfileModal
	wasOpen := m.Open
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	local := ui.Local(c.Root(), profileLocalKey{}, func() profileModalLocal {
		return profileModalLocal{}
	})
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		seq, active, resetGen, rawSnap := st.FormSavedState(store.FormKeyProfile)
		if !local.wasOpen || local.avatarPtr != m.Avatar || resetGen != local.lastResetGen {
			reopened := local.wasOpen && local.avatarPtr != m.Avatar
			local.wasOpen = true
			local.avatarPtr = m.Avatar
			local.baseline = m.Snapshot()
			if reopened {
				st.ClearFormSaved(store.FormKeyProfile)
				seq, active, resetGen, rawSnap = st.FormSavedState(store.FormKeyProfile)
			}
			local.lastSeq = seq
			local.lastResetGen = resetGen
		}
		if active && seq != local.lastSeq {
			local.lastSeq = seq
			if savedSnap, ok := rawSnap.(store.ProfileFormSnapshot); ok {
				local.baseline = savedSnap
			} else {
				local.baseline = m.Snapshot()
			}
		}
		dirty := m.DirtyComparedTo(local.baseline)
		submitting := st.IsFormSubmitting(store.FormKeyProfile)

		modalBody(st, 400, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("个人资料与状态").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				UnsavedStatusPill(st, store.FormKeyProfile, dirty)
			})
			UnsavedAccentBar(st, store.FormKeyProfile, dirty)
			profileAvatar(st, p)
			labeledField(p, "昵称", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Nickname in a *ui.Signal and pass it
				ui.TextInput(&m.Nickname).Placeholder("输入显示昵称").Style(s.Width(s.Percent(100)))
			})
			labeledField(p, "个人简介", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Description in a *ui.Signal and pass it
				ui.TextInput(&m.Description).Placeholder("向大家介绍一下自己").Style(s.Width(s.Percent(100)))
			})
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep m.ChannelCommander in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				ui.Switch(&m.ChannelCommander).Label("频道指挥官")
				ui.Text("频道指挥官").Style(s.FontSize(13.5))
			})
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep m.Away in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				ui.Switch(&m.Away).Label("离开状态")
				ui.Text("设为离开状态").Style(s.FontSize(13.5))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Away {
				labeledField(p, "离开说明", func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.AwayMessage in a *ui.Signal and pass it
					ui.TextInput(&m.AwayMessage).Placeholder("例如 吃饭中、稍后回来").Style(s.Width(s.Percent(100)))
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, local.wasOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(submitting).OnClick(func() {
					m.Open = false
					local.wasOpen = false
					st.ClearFormSaved(store.FormKeyProfile)
				})
				saveLbl := "保存"
				if submitting {
					saveLbl = "正在保存…"
				}
				ui.PrimaryButton(saveLbl).Disabled(submitting || m.Avatar.Pending()).OnClick(func() {
					st.SubmitProfileModal()
				})
			})
		})
	})
	if wasOpen && !m.Open {
		local.wasOpen = false
		st.ClearFormSaved(store.FormKeyProfile)
	}
}

func pokeModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.PokeModal
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 360, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Whisper) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconPoke).Style(s.Width(18), s.Height(18), s.TextColor(p.Whisper))
				ui.Text("戳一戳 "+m.ClientName).Style(s.FontSize(16), s.FontWeight(s.Bold))
			})
			in := bbcodeTextInput("poke-message", &m.Message, p, bbcodeInputOptions{
				label:       "戳一戳内容输入框",
				placeholder: "输入提醒内容（可留空）",
				autoFocus:   true,
				widthPct:    100,
				phoneMode:   st.PhoneMode,
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").OnClick(func() {
					m.Open = false
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.PrimaryButton("发送").Clicked() || in.Submitted() {
					cid, name, msg := m.ClientID, m.ClientName, m.Message
					m.Open = false
					st.SendPoke(cid, name, msg)
				}
			})
		})
	})
}

func whisperModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.WhisperModal
	sess := st.Session()

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 460, 12, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Whisper) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconWhisper).Style(s.Width(18), s.Height(18), s.TextColor(p.Whisper))
				ui.Text("选择悄悄话对象").Style(s.FontSize(17), s.FontWeight(s.Bold))
			})

			modeIdx := 0
			if m.GroupMode {
				modeIdx = 1
			}
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep modeIdx in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&modeIdx, "指定成员与频道", "按分组发送").FillEqually().Changed() {
				m.GroupMode = modeIdx == 1
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !m.GroupMode {
				clients := sess.OrderedClients()
				channels := sess.OrderedChannels()
				// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.ScrollView().Style(s.Height(230), s.Padding(8), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Gap(10)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("在线成员").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(p.TextMuted))
					if len(clients) == 0 {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("暂无可选成员，请先连接服务器").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
					}
					for _, cl := range clients {
						if cl.ID == sess.OwnClientID {
							continue
						}
						checked := m.SelectedClients[cl.ID]
						// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep checked in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Checkbox(&checked, cl.Name).Key(fmt.Sprintf("wc-%d", cl.ID)).Changed() {
							m.SelectedClients[cl.ID] = checked
						}
					}
					ui.Divider()
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("频道").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(p.TextMuted))
					for _, ch := range channels {
						checked := m.SelectedChans[ch.ID]
						// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep checked in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Checkbox(&checked, ch.Name).Key(fmt.Sprintf("wch-%d", ch.ID)).Changed() {
							m.SelectedChans[ch.ID] = checked
						}
					}
				})
			} else {
				// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(s.Gap(10), s.Padding(10), s.Radius(8), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
					groupTypes := []struct {
						val, label string
					}{
						{service.WhisperGroupServerGroup, "服务器分组"},
						{service.WhisperGroupChannelGroup, "频道分组"},
						{service.WhisperGroupChannelCommander, "频道指挥官"},
						{service.WhisperGroupAllClients, "范围内全部成员"},
					}
					typeLabels := make([]string, len(groupTypes))
					selType := groupTypes[0].label
					for i, gt := range groupTypes {
						typeLabels[i] = gt.label
						if gt.val == m.GroupType {
							selType = gt.label
						}
					}
					labeledField(p, "对象类型", func() {
						// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selType in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Select(&selType, typeLabels).Style(s.Width(s.Percent(100))).Changed() {
							for _, gt := range groupTypes {
								if gt.label == selType {
									m.GroupType = gt.val
								}
							}
						}
					})

					scopes := []struct {
						val, label string
					}{
						{service.WhisperTargetAllChannels, "全部频道"},
						{service.WhisperTargetCurrentChannel, "当前频道"},
						{service.WhisperTargetParentChannel, "上级频道"},
						{service.WhisperTargetSubchannels, "子频道"},
						{service.WhisperTargetChannelFamily, "同族频道"},
					}
					scopeLabels := make([]string, len(scopes))
					selScope := scopes[0].label
					for i, sc := range scopes {
						scopeLabels[i] = sc.label
						if sc.val == m.GroupTarget {
							selScope = sc.label
						}
					}
					labeledField(p, "频道范围", func() {
						// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selScope in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Select(&selScope, scopeLabels).Style(s.Width(s.Percent(100))).Changed() {
							for _, sc := range scopes {
								if sc.label == selScope {
									m.GroupTarget = sc.val
								}
							}
						}
					})

					if m.GroupType == service.WhisperGroupServerGroup && len(sess.ServerGroups) > 0 {
						labeledField(p, "目标服务器分组", func() {
							groups := sess.OrderedServerGroups()
							opts := make([]string, 0, len(groups))
							sel := ""
							for _, g := range groups {
								opts = append(opts, g.Name)
								if g.ID == m.TargetGroupID {
									sel = g.Name
								}
							}
							if sel == "" && len(groups) > 0 {
								sel = groups[0].Name
								m.TargetGroupID = groups[0].ID
							}
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							if ui.Select(&sel, opts).Style(s.Width(s.Percent(100))).Changed() {
								for _, g := range groups {
									if g.Name == sel {
										m.TargetGroupID = g.ID
										break
									}
								}
							}
						})
					}
					if m.GroupType == service.WhisperGroupChannelGroup && len(sess.ChannelGroups) > 0 {
						labeledField(p, "目标频道分组", func() {
							groups := sess.OrderedChannelGroups()
							opts := make([]string, 0, len(groups))
							sel := ""
							for _, g := range groups {
								opts = append(opts, g.Name)
								if g.ID == m.TargetGroupID {
									sel = g.Name
								}
							}
							if sel == "" && len(groups) > 0 {
								sel = groups[0].Name
								m.TargetGroupID = groups[0].ID
							}
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							if ui.Select(&sel, opts).Style(s.Width(s.Percent(100))).Changed() {
								for _, g := range groups {
									if g.Name == sel {
										m.TargetGroupID = g.ID
										break
									}
								}
							}
						})
					}
				})
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("清除设置").OnClick(func() {
					st.ClearWhisper()
					m.Open = false
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !st.PhoneMode {
					ui.Spacer()
				}
				ui.Button("取消").OnClick(func() {
					m.Open = false
				})
				ui.PrimaryButton("确认设置").OnClick(func() {
					st.SubmitWhisperModal()
				})
			})
		})
	})
}

func identityCreateModal(st *store.AppStore) {
	p := st.PaletteTokens()
	m := &st.IdentityCreateModal
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&m.Open, func() {
		modalBody(st, 390, 12, func() {
			ui.Text("新建身份").Style(s.FontSize(17), s.FontWeight(s.Bold))
			labeledField(p, "身份名称", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Name in a *ui.Signal and pass it
				ui.TextInput(&m.Name).Placeholder("例如 常用账号").Style(s.Width(s.Percent(100)))
			})
			labeledField(p, "默认昵称", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.DefaultNickname in a *ui.Signal and pass it
				ui.TextInput(&m.DefaultNickname).Placeholder("连接时默认使用的昵称").Style(s.Width(s.Percent(100)))
			})
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Row().Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("初始安全等级").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1))
					ui.Textf("%.0f", m.MinLevel).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
				})
				// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep m.MinLevel in a *ui.Signal and pass it
				ui.Slider(&m.MinLevel, 8, 22).Style(s.Width(s.Percent(100)))
			})
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep m.SetDefault in a *ui.Signal and pass it
			ui.Checkbox(&m.SetDefault, "设为默认身份")
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("取消").Disabled(m.Creating).OnClick(func() {
					m.Open = false
				})
				label := "创建身份"
				if m.Creating {
					label = "正在生成…"
				}
				ui.PrimaryButton(label).Disabled(m.Creating).OnClick(func() {
					st.SubmitCreateIdentity()
				})
			})
		})
	})
}

func deleteConfirmAlert(st *store.AppStore) {
	d := &st.DeleteConfirm
	if !d.Open {
		return
	}
	confirmLabel := d.Confirm
	if confirmLabel == "" {
		confirmLabel = "删除"
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep d.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	choice := ui.AlertDialogWith(&d.Open, d.Title, d.Message,
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: confirmLabel, Destructive: true},
	)
	if choice == 1 && d.OnOK != nil {
		fn := d.OnOK
		d.OnOK = nil
		fn()
	}
}

func modalBody(st *store.AppStore, desktopWidth, gap float32, body func()) {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !st.PhoneMode {
		ui.Column().Style(s.Width(desktopWidth), s.Gap(gap)).Children(body)
		return
	}
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	winW, winH := c.Size()
	w := desktopWidth
	if winW > 0 {
		w = min(desktopWidth, max(float32(240), winW-64))
	}
	maxH := float32(520)
	if winH > 0 {
		maxH = max(float32(220), winH-96)
	}
	ui.ScrollView().Style(s.Width(w), s.MaxHeight(maxH), s.MinHeight(0), s.Gap(gap)).Children(body)
}

func labeledField(p *theme.Palette, label string, field func()) {
	ui.Column().Style(s.Gap(4)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
		field()
	})
}
