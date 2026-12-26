package components

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

type clientDragPayload struct {
	ClientID        uint16
	ClientName      string
	SourceChannelID uint64
}

type channelDragPayload struct {
	ChannelID   uint64
	ChannelName string
	ParentID    uint64
}

// MenuAction defines a declarative entry in the M7-extensible context menu registry.
type MenuAction struct {
	Label     string
	Disabled  bool
	Separator bool
	OnSelect  func()
}

// ChannelTreePane renders the left sidebar column: server summary header, live filter box,
// virtualized ui.Outline channel/member tree, and the sticky bottom VoiceDock.
func ChannelTreePane(st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	root := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Background(p.Surface))
	if !st.PhoneMode {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		root.BorderWidth(0, 1, 0, 0).BorderColor(p.BorderSubtle)
	}
	root.Children(func() {
		// Server summary header
		serverHeader(st, p, sess)

		// Channel & member filter input
		ui.Box().Style(style.Padding(8, 10, 6, 10)).Children(func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep sess.ChannelFilter in a *ui.Signal and pass it
			ui.SearchField(&sess.ChannelFilter).Placeholder("筛选频道或成员…").Style(style.Width(style.Percent(100)))
		})

		if st.PhoneMode {
			renderMobileMoveBanner(st, p, sess)
		}

		// Virtualized Channel & Member Tree (ui.Outline)
		ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 6, 6, 6)).Children(func() {
			renderChannelOutline(st, p, sess)
		})

		// Sticky 72px Personal Voice Control Dock
		VoiceDock(st)
	})
}

func syncClientDragState(st *store.AppStore, sess *store.SessionState) {
	if !st.IsConnected() {
		sess.ClearClientDrag()
		sess.ClearChannelDrag()
		return
	}
	if sess.MobileMoveClientID != 0 {
		if cl, ok := sess.ClientsByID[sess.MobileMoveClientID]; !ok || !sess.CanMoveClient(cl) {
			sess.MobileMoveClientID = 0
		}
	}
}

func renderMobileMoveBanner(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	if sess.MobileMoveClientID == 0 {
		return
	}
	cl, ok := sess.ClientsByID[sess.MobileMoveClientID]
	if !ok || !st.IsConnected() || !sess.CanMoveClient(cl) {
		sess.MobileMoveClientID = 0
		return
	}
	// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Accent.Alpha(0.45)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Margin(0, 10, 6, 10), style.Padding(6, 10), style.Gap(8), style.Radius(8), style.Align(style.Center), style.Background(p.AccentSoft), style.BorderWidth(1), style.BorderColor(p.Accent.Alpha(0.45))).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("移动 %s：请选择目标频道", cl.Name).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(p.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		cancelBtn := ui.ButtonBase().Key("cancel-mobile-move").Style(style.Height(24), style.Padding(0, 8), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Background(p.Surface)).Label("取消移动")
		cancelBtn.Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("取消").Style(style.FontSize(11.5), style.TextColor(p.TextSecondary), style.SingleLine(true))
		})
		// TODO(mygo 1.0): this handler changes sess.MobileMoveClientID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		cancelBtn.OnClick(func() {
			sess.MobileMoveClientID = 0
		})
	})
}

func serverHeader(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	srv := sess.Server
	name := srv.Name
	if name == "" {
		name = "语音服务器"
	}
	online := srv.VisibleClientCount
	if srv.OnlineClients != nil && int(*srv.OnlineClients) > online {
		online = int(*srv.OnlineClients)
	}
	countText := fmt.Sprintf("%d 人在线", online)
	if srv.MaxClients > 0 {
		countText = fmt.Sprintf("%d / %d", online, srv.MaxClients)
	}

	isConnected := sess.State == service.ConnectionStateConnected
	isConnecting := sess.Connecting || sess.State == service.ConnectionStateConnecting
	canDisconnect := isConnected || sess.State == service.ConnectionStateReconnecting
	mobileReconnectToggle := st.PhoneMode || runtime.GOOS == "android"
	canReconnect := mobileReconnectToggle && !canDisconnect && !isConnecting && sess.SessionID != ""

	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	hdr := ui.Row().Style(style.Padding(10, 10, 10, 12), style.Gap(6), style.Align(style.Center), style.BorderColor(p.BorderSubtle), style.Cursor(style.CursorPointer), style.BorderWidth(0, 0, 1, 0))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if hdr.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		hdr.Background(p.Hover.Alpha(0.6))
	}
	hdr.Children(func() {
		titleCol := ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0))
		titleCol.Children(func() {
			ui.Row().Style(style.Gap(5), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if bmp := st.IconBitmap(srv.IconID); bmp != nil {
					ui.Image(bmp).Style(style.Width(16), style.Height(16), style.Radius(3), style.NoShrink(true)).Label("服务器图标")
				}
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(name).Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(p.Text), style.SingleLine(true), style.MinWidth(0))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if srv.VoiceEncryptionMode != service.VoiceEncryptionForcedOff {
					// TODO(mygo 1.0): .TextColor(p.Encrypted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconShield).Style(style.Width(13), style.Height(13), style.TextColor(p.Encrypted), style.NoShrink(true)).Tooltip("支持语音加密")
				}
			})
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(countText).Style(style.FontSize(11.5), style.TextColor(p.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
		titleCol.OnClick(func() {
			st.InspectServer()
		})

		btnSize := float32(26)
		if st.PhoneMode {
			btnSize = 32
		}
		ui.Row().Style(style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			HostButtonBadge(st, p, sess, btnSize)
			subBtn := ui.ButtonBase().Style(style.Width(btnSize), style.Height(btnSize), style.Radius(6), style.Align(style.Center), style.Justify(style.Center)).
				Disabled(!isConnected).Tooltip("显示全部频道成员").Label("显示全部频道成员")
			subIconColor := p.TextMuted.Alpha(0.45)
			if isConnected {
				// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
				subBtn.Cursor(style.CursorPointer)
				subIconColor = p.TextSecondary
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if subBtn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					subBtn.Background(p.Hover)
				}
			}
			subBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(subIconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconEye).Style(style.Width(14), style.Height(14), style.TextColor(subIconColor))
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if isConnected && subBtn.Clicked() {
				st.SubscribeAllChannels()
			}

			isBookmarked := isConnected && st.IsCurrentServerBookmarked()
			starTip := "收藏当前服务器"
			if isBookmarked {
				starTip = "取消收藏"
			}
			starBtn := ui.ButtonBase().Style(style.Width(btnSize), style.Height(btnSize), style.Radius(6), style.Align(style.Center), style.Justify(style.Center)).
				Disabled(!isConnected).Tooltip(starTip).Label(starTip)
			starIcon := theme.IconStar
			starIconColor := p.TextMuted.Alpha(0.45)
			if isConnected {
				// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
				starBtn.Cursor(style.CursorPointer)
				if isBookmarked {
					starIcon = theme.IconStarFilled
					starIconColor = p.Away
				} else {
					starIconColor = p.TextSecondary
				}
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if starBtn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					starBtn.Background(p.Hover)
				}
			}
			starBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(starIconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(starIcon).Style(style.Width(14), style.Height(14), style.TextColor(starIconColor))
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if isConnected && starBtn.Clicked() {
				st.ToggleCurrentServerBookmark()
			}

			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case canReconnect:
				// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				recBtn := ui.ButtonBase().Key("hdr-reconnect").Style(style.Width(btnSize), style.Height(btnSize), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Background(p.AccentSoft)).Tooltip("重新连接").Label("重新连接")
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if recBtn.Hovered() {
					// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
					recBtn.Border(1, p.Accent.Alpha(0.4))
				}
				recBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconRefresh).Style(style.Width(14), style.Height(14), style.TextColor(p.Accent))
				})
				recBtn.OnClick(func() {
					st.ReconnectSessionTab(sess.SessionID)
				})
			case mobileReconnectToggle && isConnecting:
				connBtn := ui.ButtonBase().Key("hdr-reconnect").Style(style.Width(btnSize), style.Height(btnSize), style.Radius(6), style.Align(style.Center), style.Justify(style.Center)).
					Disabled(true).Tooltip("正在连接…").Label("正在连接…")
				connBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted.Alpha(0.45)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconRefresh).Style(style.Width(14), style.Height(14), style.TextColor(p.TextMuted.Alpha(0.45)))
				})
			default:
				discTip := "断开当前连接"
				if !canDisconnect {
					discTip = "当前已断开"
				}
				discBtn := ui.ButtonBase().Key("hdr-disconnect").Style(style.Width(btnSize), style.Height(btnSize), style.Radius(6), style.Align(style.Center), style.Justify(style.Center)).
					Disabled(!canDisconnect).Tooltip(discTip).Label("断开当前连接")
				discIconColor := p.TextMuted.Alpha(0.45)
				if canDisconnect {
					// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
					discBtn.Cursor(style.CursorPointer)
					discIconColor = p.TextSecondary
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if discBtn.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						discBtn.Background(p.DangerSoft)
						discIconColor = p.Danger
					}
				}
				discBtn.Children(func() {
					// TODO(mygo 1.0): .TextColor(discIconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(theme.IconDisconnect).Style(style.Width(14), style.Height(14), style.TextColor(discIconColor))
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if canDisconnect && discBtn.Clicked() {
					st.DisconnectSessionTab(sess.SessionID)
				}
			}
		})
	})
}

func renderChannelOutline(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	filter := strings.ToLower(strings.TrimSpace(sess.ChannelFilter))
	roots, childrenMap, chLookup, clLookup := sess.OutlineIndex(filter)

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(roots) == 0 {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			if filter != "" {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("没有找到匹配的频道或成员").Style(style.FontSize(12.5), style.TextColor(p.TextMuted))
			} else {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("正在加载频道列表…").Style(style.FontSize(12.5), style.TextColor(p.TextMuted))
			}
		})
		return
	}

	outline := &sess.TreeOutline
	selectedRow := &sess.TreeSelectedRow
	outlineKey := "channel-tree"
	if filter == "" {
		outline.Generation = sess.TreeGen
	} else {
		outline = &sess.FilterOutline
		selectedRow = &sess.FilterSelectedRow
		outlineKey = "channel-tree-filtered"
		if filter != sess.LastFilterQuery || sess.TreeGen != sess.LastFilterTreeGen {
			sess.LastFilterQuery = filter
			sess.LastFilterTreeGen = sess.TreeGen
			sess.FilterGen++
			outline.Open.Clear()
			for key := range childrenMap {
				outline.Open.Add(key)
			}
		}
		outline.Generation = sess.FilterGen
	}

	outline.Indent = 14
	outline.List.Selected = selectedRow
	outline.List.SelectionColor = p.Selected
	outline.List.SelectionTextColor = p.Text

	syncClientDragState(st, sess)
	if !st.PhoneMode {
		outline.List.DragRows = func(rows []int) any {
			if !st.IsConnected() || len(rows) != 1 || rows[0] < 0 || rows[0] >= outline.Rows() {
				return nil
			}
			key := outline.Item(rows[0])
			if strings.HasPrefix(key, "ch:") {
				ch, ok := chLookup[key]
				if !ok || ch.ID == 0 {
					return nil
				}
				if latest, exists := sess.ChannelsByID[ch.ID]; exists {
					ch = latest
				}
				return channelDragPayload{
					ChannelID:   ch.ID,
					ChannelName: ch.Name,
					ParentID:    ch.ParentID,
				}
			}
			if !strings.HasPrefix(key, "cl:") {
				return nil
			}
			cl, ok := clLookup[key]
			if !ok {
				return nil
			}
			if latest, exists := sess.ClientsByID[cl.ID]; exists {
				cl = latest
			}
			if !sess.CanMoveClient(cl) {
				return nil
			}
			return clientDragPayload{
				ClientID:        cl.ID,
				ClientName:      cl.Name,
				SourceChannelID: cl.ChannelID,
			}
		}
		outline.List.DragLabel = func(rows []int) string {
			if len(rows) != 1 || rows[0] < 0 || rows[0] >= outline.Rows() {
				return ""
			}
			key := outline.Item(rows[0])
			if strings.HasPrefix(key, "ch:") {
				ch, ok := chLookup[key]
				if !ok {
					return ""
				}
				if latest, exists := sess.ChannelsByID[ch.ID]; exists {
					ch = latest
				}
				return fmt.Sprintf("移动频道 %s", ch.Name)
			}
			cl, ok := clLookup[key]
			if !ok {
				return ""
			}
			if latest, exists := sess.ClientsByID[cl.ID]; exists {
				cl = latest
			}
			return fmt.Sprintf("移动 %s", cl.Name)
		}
	} else {
		// Keep outline rows non-draggable on touch so vertical scrolling is never hijacked.
		outline.List.DragRows = nil
		outline.List.DragLabel = nil
	}

	// TODO(mygo 1.0): ui.Outline is ui.Tree in 1.0: ui.Tree(roots, key, children, func(it T, r ui.TreeRow) { … }); what is open is .Expanded(set), a *ui.Set of keys
	out := ui.Outline(outline, roots, func(key string) []string {
		return childrenMap[key]
	}, func(key string) {
		if strings.HasPrefix(key, "ch:") {
			if ch, ok := chLookup[key]; ok {
				renderChannelRow(st, p, sess, ch)
			}
			return
		}
		if strings.HasPrefix(key, "cl:") {
			if cl, ok := clLookup[key]; ok {
				// Outline rows cache the tree structure, not live member state.
				if live, present := sess.ClientsByID[cl.ID]; present {
					renderClientRow(st, p, sess, live)
				}
			}
		}
	}).Key(outlineKey).
		Style(style.Width(style.Fill), style.Height(style.Fill))

	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if !st.PhoneMode && out.Changed() && *selectedRow >= 0 && *selectedRow < outline.Rows() {
		key := outline.Item(*selectedRow)
		if ch, ok := chLookup[key]; ok {
			st.InspectChannel(ch.ID)
		} else if cl, ok := clLookup[key]; ok {
			st.InspectClient(cl.ID)
		}
	}
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	if out.Submitted() && *selectedRow >= 0 && *selectedRow < outline.Rows() {
		key := outline.Item(*selectedRow)
		if ch, ok := chLookup[key]; ok {
			st.RequestJoinChannel(ch)
		} else if cl, ok := clLookup[key]; ok && cl.ID != sess.OwnClientID {
			st.OpenPrivateChat(cl)
		}
	}
}

func renderChannelRow(st *store.AppStore, p *theme.Palette, sess *store.SessionState, ch service.ChannelDTO) {
	isCurrent := ch.ID == sess.OwnChannelID
	members := len(sess.ClientsByCh[ch.ID])

	rowH := float32(30)
	fontSize := float32(13)
	if st.PhoneMode {
		rowH = 42
		fontSize = 14
	}
	row := ui.Row().Style(style.Height(rowH), style.Grow(1), style.MinWidth(0), style.Padding(0, 6), style.Gap(6), style.Radius(6), style.Align(style.Center))
	if isCurrent {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.AccentSoft.Alpha(0.75))
	}
	var movingCl service.ClientDTO
	isMoveTarget := false
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !st.PhoneMode {
		// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
		if drag, over := ui.DragOver[clientDragPayload](row); over && drag.SourceChannelID != ch.ID {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.75))
		}
		// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
		if drag, dropped := ui.Drop[clientDragPayload](row); dropped && drag.ClientID != 0 && drag.SourceChannelID != ch.ID {
			st.MoveClientToChannel(drag.ClientID, drag.ClientName, ch.ID, ch.Name)
		}
		if drag, over := ui.DragOver[channelDragPayload](row); over {
			if drag.ChannelID != 0 && drag.ChannelID != ch.ID && !sess.IsChannelDescendant(ch.ID, drag.ChannelID) {
				// Only query PointerPosition while dragging over this row so idle rows never set flagTrackPointer.
				zone := 0
				bounds := row.Bounds()
				// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
				if _, py, hasPos := row.PointerPosition(); hasPos && bounds.H > 0 {
					switch {
					case py < bounds.H*0.28:
						zone = -1
					case py > bounds.H*0.72:
						zone = 1
					default:
						zone = 0
					}
				}
				sess.ChannelDragTargetID = ch.ID
				sess.ChannelDragZone = zone
				switch zone {
				case -1:
					// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
					row.BorderWidth(2, 0, 0, 0).BorderColor(p.Accent)
				case 1:
					// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
					row.BorderWidth(0, 0, 2, 0).BorderColor(p.Accent)
				default:
					// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.75))
				}
			}
		}
		if drag, dropped := ui.Drop[channelDragPayload](row); dropped {
			zone := 0
			if sess.ChannelDragTargetID == ch.ID {
				zone = sess.ChannelDragZone
			}
			sess.ClearChannelDrag()
			if drag.ChannelID != 0 && drag.ChannelID != ch.ID && !sess.IsChannelDescendant(ch.ID, drag.ChannelID) {
				targetParentID, targetOrderID := channelDropTarget(sess, ch, zone)
				if !isNoopChannelMove(sess, drag.ChannelID, targetParentID, targetOrderID) {
					st.MoveChannel(drag.ChannelID, drag.ChannelName, targetParentID, targetOrderID)
				}
			}
		}
		row.PopoverMenu(func(m *ui.Menu) {
			renderMenuActions(m, buildChannelMenuActions(st, ch))
		})
	} else if sess.MobileMoveClientID != 0 && st.IsConnected() {
		if cl, ok := sess.ClientsByID[sess.MobileMoveClientID]; ok && sess.CanMoveClient(cl) && cl.ChannelID != ch.ID {
			movingCl = cl
			isMoveTarget = true
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			row.Border(1, p.Accent.Alpha(0.45))
		}
	}
	// TODO(mygo 1.0): RowClicked() is gone: use the collection's OnActivate or a row's OnClick
	if st.PhoneMode {
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): LongPressed() is gone: use .OnLongPress(func() { … })
		if row.Clicked() || row.LongPressed() {
			if isMoveTarget {
				st.MoveClientToChannel(movingCl.ID, movingCl.Name, ch.ID, ch.Name)
				sess.MobileMoveClientID = 0
			} else {
				st.InspectChannel(ch.ID)
			}
		}
	} else if row.RowClicked() {
		st.InspectChannel(ch.ID)
	}
	row.Children(func() {
		// Custom channel icon (FEAT-011) with semantic fallback.
		hasCustomIcon := false
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if bmp := st.IconBitmap(ch.IconID); bmp != nil {
			ui.Image(bmp).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true)).Label(ch.Name + "图标")
			hasCustomIcon = true
		} else {
			icon := theme.IconChannel
			iconColor := p.TextMuted
			switch {
			case ch.HasPassword:
				icon = theme.IconLock
				iconColor = p.Away
			case theme.IsMusicChannel(ch.Codec):
				icon = theme.IconMusic
				iconColor = p.Accent
			case ch.NeededTalkPower > 0:
				icon = theme.IconHand
				iconColor = p.Away
			case ch.IsDefault:
				icon = theme.IconCheck
				iconColor = p.Talking
			case ch.VoiceEncrypted:
				icon = theme.IconShield
				iconColor = p.Encrypted
			}
			// TODO(mygo 1.0): .TextColor(iconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(iconColor), style.NoShrink(true))
		}

		nameEl := ui.Text(ch.Name).Style(style.FontSize(fontSize), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if isCurrent {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			nameEl.Bold().TextColor(p.Text)
		} else {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			nameEl.TextColor(p.TextSecondary)
		}

		if hasCustomIcon && ch.HasPassword {
			// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconLock).Style(style.Width(11), style.Height(11), style.TextColor(p.Away), style.NoShrink(true)).Tooltip("需要密码")
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.VLAN.Status.Supported && isVLANChannelName(ch.Name) {
			vlanCol := p.TextMuted
			vlanBG := p.Elevated
			vlanTip := "虚拟局域网频道（名称以 _vlan 结尾）"
			if isCurrent && st.VLAN.Status.Enabled {
				_, vlanCol, vlanBG = vlanQualityMeta(p, st.VLAN.Status)
				vlanTip = "当前频道已启用虚拟局域网"
			}
			// TODO(mygo 1.0): .TextColor(vlanCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(vlanBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("VLAN").Style(style.FontSize(9.5), style.FontWeight(600), style.TextColor(vlanCol), style.Padding(1, 5), style.Radius(999), style.Background(vlanBG), style.NoShrink(true)).Tooltip(vlanTip)
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if members > 0 {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%d", members).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(p.TextMuted), style.Padding(1, 5), style.Radius(999), style.Background(p.Elevated), style.NoShrink(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.PhoneMode && isMoveTarget {
			// TODO(mygo 1.0): .Background(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			moveBtn := ui.ButtonBase().Key(fmt.Sprintf("mob-move-%d", ch.ID)).Style(style.Height(28), style.Padding(0, 10), style.Radius(7), style.Align(style.Center), style.Justify(style.Center), style.Background(p.Accent), style.NoShrink(true), style.Cursor(style.CursorPointer)).Label("移到这里")
			moveBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("移到这里").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.AccentText), style.SingleLine(true))
			})
			// TODO(mygo 1.0): this handler changes sess.MobileMoveClientID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			moveBtn.OnClick(func() {
				st.MoveClientToChannel(movingCl.ID, movingCl.Name, ch.ID, ch.Name)
				sess.MobileMoveClientID = 0
			})
		} else if st.PhoneMode && !isCurrent && sess.State == service.ConnectionStateConnected {
			// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			joinBtn := ui.ButtonBase().Key(fmt.Sprintf("mob-join-%d", ch.ID)).Style(style.Height(28), style.Padding(0, 10), style.Radius(7), style.Align(style.Center), style.Justify(style.Center), style.Background(p.AccentSoft), style.NoShrink(true), style.Cursor(style.CursorPointer)).Label("加入频道")
			joinBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("加入").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Accent), style.SingleLine(true))
			})
			joinBtn.OnClick(func() {
				st.RequestJoinChannel(ch)
			})
		}
	})
}

func renderClientRow(st *store.AppStore, p *theme.Palette, sess *store.SessionState, cl service.ClientDTO) {
	isSelf := cl.ID == sess.OwnClientID
	talk := sess.Talkers[cl.ID]
	talking, whispering := talk.Talking, talk.Whispering

	rowH := float32(29)
	fontSize := float32(13)
	avatarSize := float32(22)
	if st.PhoneMode {
		rowH = 42
		fontSize = 14
		avatarSize = 26
	}
	row := ui.Row().Style(style.Height(rowH), style.Grow(1), style.MinWidth(0), style.Padding(0, 6), style.Gap(7), style.Radius(6), style.Align(style.Center))
	dropTarget := false
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !st.PhoneMode {
		// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
		if drag, over := ui.DragOver[clientDragPayload](row); over && drag.ClientID != cl.ID && drag.SourceChannelID != cl.ChannelID {
			dropTarget = true
		}
		// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
		if drag, dropped := ui.Drop[clientDragPayload](row); dropped && drag.ClientID != 0 && drag.ClientID != cl.ID && drag.SourceChannelID != cl.ChannelID {
			targetName := ""
			if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
				targetName = ch.Name
			}
			st.MoveClientToChannel(drag.ClientID, drag.ClientName, cl.ChannelID, targetName)
		}
	}
	switch {
	case dropTarget:
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.AccentSoft.Alpha(0.6)).Border(1, p.Accent.Alpha(0.6))
	case st.PhoneMode && sess.MobileMoveClientID == cl.ID:
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.AccentSoft.Alpha(0.8)).Border(1, p.Accent.Alpha(0.75))
	case whispering:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.WhisperSoft)
	case talking:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.TalkingSoft)
	}
	// TODO(mygo 1.0): RowClicked() is gone: use the collection's OnActivate or a row's OnClick
	if st.PhoneMode {
		// TODO(mygo 1.0): LongPressed() is gone: use .OnLongPress(func() { … })
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if row.LongPressed() {
			if sess.CanMoveClient(cl) {
				sess.MobileMoveClientID = cl.ID
			} else {
				st.InspectClient(cl.ID)
			}
		} else if row.Clicked() {
			st.InspectClient(cl.ID)
		}
	} else if row.RowClicked() {
		st.InspectClient(cl.ID)
	}
	row.Children(func() {
		// Compact member avatar with speaking/whispering ring and initial fallback (UI-003).
		AvatarBadge(p, cl.UID, st.ClientAvatar(cl.ID, cl.UID), cl.Name, avatarSize, talking, whispering)

		nameText := cl.Name
		if isSelf {
			nameText += "（我）"
		}
		nameEl := ui.Text(nameText).Style(style.FontSize(fontSize), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if talking || whispering || isSelf {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
			nameEl.FontWeight(600).TextColor(p.Text)
		} else if cl.IsAway {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			nameEl.TextColor(p.TextMuted)
		} else {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			nameEl.TextColor(p.TextSecondary)
		}

		// Keep recording and commander distinct from the acoustic activity dot.
		clientFlags(p, cl, false)
		// Right concise status icons & role badge
		if cl.IsAway {
			// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconAway).Style(style.Width(12), style.Height(12), style.TextColor(p.Away)).Tooltip("离开")
		}
		if cl.OutputMuted {
			// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconDeafen).Style(style.Width(12), style.Height(12), style.TextColor(p.Danger)).Tooltip("已全静音")
		} else if cl.InputMuted {
			// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconMicOff).Style(style.Width(12), style.Height(12), style.TextColor(p.Danger)).Tooltip("已闭麦")
		}
		if cl.TalkPowerRequesting {
			// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconHand).Style(style.Width(12), style.Height(12), style.TextColor(p.Away)).Tooltip("申请发言中")
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.HasCustomUserVolume(cl.UID) {
			// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconVolume).Style(style.Width(11), style.Height(11), style.TextColor(p.Accent)).Tooltip("已自定义音量")
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if bmp := st.IconBitmap(cl.IconID); bmp != nil {
			ui.Image(bmp).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true)).Tooltip("成员图标").Label(cl.Name + "图标")
		}
		type groupIconItem struct {
			name  string
			bmp   *ui.Bitmap
			svg   *ui.SVG
			color style.Color
		}
		var groupIcons []groupIconItem
		appendGroupIcon := func(name string, iconID uint32) {
			if len(groupIcons) >= 3 || iconID == 0 {
				return
			}
			if bmp := st.IconBitmap(iconID); bmp != nil {
				groupIcons = append(groupIcons, groupIconItem{name: name, bmp: bmp})
				return
			}
			if svg, col, ok := builtinGroupIcon(iconID, p); ok {
				groupIcons = append(groupIcons, groupIconItem{name: name, svg: svg, color: col})
			}
		}
		for _, g := range sess.ClientServerGroups(cl) {
			appendGroupIcon(g.Name, g.IconID)
		}
		if cg, ok := sess.ClientChannelGroup(cl); ok {
			appendGroupIcon(cg.Name, cg.IconID)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(groupIcons) > 0 {
			for _, gi := range groupIcons {
				if gi.bmp != nil {
					ui.Image(gi.bmp).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true)).Tooltip(gi.name).Label(gi.name + "图标")
				} else {
					// TODO(mygo 1.0): .TextColor(gi.color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(gi.svg).Style(style.Width(12), style.Height(12), style.TextColor(gi.color), style.NoShrink(true)).Tooltip(gi.name).Label(gi.name + "图标")
				}
			}
		} else if groups := sess.ClientServerGroupNames(cl); len(groups) > 0 {
			badge := shortGroupTag(groups[0])
			if badge != "" {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(badge).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(p.TextMuted), style.Padding(1, 5), style.Radius(4), style.Background(p.Elevated), style.SingleLine(true), style.NoShrink(true))
			}
		}
	})

	// Custom right-click context menu with embedded per-user volume control (desktop/tablet).
	if !st.PhoneMode {
		renderClientContextMenu(st, p, sess, row, cl)
	}
}

func renderClientContextMenu(st *store.AppStore, p *theme.Palette, sess *store.SessionState, target ui.Element, cl service.ClientDTO) {
	c := ui.Current()
	menuOpen := sess.ClientContextMenuID == cl.ID
	// TODO(mygo 1.0): ui.ContextMenuBase takes a signal in 1.0, not a pointer: keep menuOpen in a *ui.Signal and pass it
	cm := ui.ContextMenuBase(target, &menuOpen)
	if menuOpen {
		sess.ClientContextMenuID = cl.ID
	}

	isSelf := cl.ID == sess.OwnClientID
	cm.Popup(func(panel ui.Element) {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		panel.Width(232).Padding(6).Gap(2).Radius(10).
			Background(p.Elevated).Border(1, p.Border).
			Shadow(0, 8, 24, 0, style.RGBA(0, 0, 0, 0.35))

		if isSelf {
			renderContextMenuItems(p, cm, []MenuAction{
				{Label: "编辑个人资料与离开状态", OnSelect: func() { st.OpenProfileModal() }},
				{Label: "查看我的详情", OnSelect: func() { st.InspectClient(cl.ID) }},
				{Label: "管理分组…", Disabled: sess.State != service.ConnectionStateConnected, OnSelect: func() { st.OpenClientGroupsModal(cl) }},
				{
					Label:    "复制身份标识",
					Disabled: cl.UID == "",
					OnSelect: func() {
						c.WriteClipboard(cl.UID)
						st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
					},
				},
			})
			return
		}

		renderContextMenuItems(p, cm, []MenuAction{
			{Label: "发送私聊消息", OnSelect: func() { st.OpenPrivateChat(cl) }},
			{Label: "戳一戳", OnSelect: func() { st.OpenPokeModal(cl) }},
			{Label: "设为悄悄话对象", OnSelect: func() { st.QuickSetWhisperClient(cl) }},
		})

		ui.Divider()

		// Inline per-user playback volume slider (0% ~ 400% + Reset) right inside the context menu.
		vol := st.UserVolumeFor(cl.UID)
		pct := math.Round(vol * 100)
		ui.Column().Style(style.Padding(6, 8), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconVolume).Style(style.Width(13), style.Height(13), style.TextColor(p.TextSecondary), style.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("通话音量").Style(style.FontSize(12), style.FontWeight(500), style.TextColor(p.TextSecondary), style.Grow(1))
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%.0f%%", pct).Style(style.FontSize(12), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(p.Text))
				ui.Button("复位").Disabled(!st.HasCustomUserVolume(cl.UID)).Style(style.Height(22)).OnClick(func() {
					st.ResetUserVolume(cl)
				})
			})
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep vol in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Slider(&vol, 0, 4.0).Style(style.Width(style.Percent(100))).Changed() {
				st.SetUserVolume(cl, vol)
			}
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("0%").Style(style.FontSize(10.5), style.TextColor(p.TextMuted))
				ui.Spacer()
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("200%").Style(style.FontSize(10.5), style.TextColor(p.TextMuted))
				ui.Spacer()
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("400%").Style(style.FontSize(10.5), style.TextColor(p.TextMuted))
			})
		})

		ui.Divider()

		renderContextMenuItems(p, cm, []MenuAction{
			{Label: "查看成员详情", OnSelect: func() { st.InspectClient(cl.ID) }},
			{
				Label:    "复制身份标识",
				Disabled: cl.UID == "",
				OnSelect: func() {
					c.WriteClipboard(cl.UID)
					st.PushToast(store.ToastNotice{Title: "已复制身份标识", Type: "info"})
				},
			},
		})

		ui.Divider()

		talkLbl := "授予发言权"
		if cl.TalkPowerGranted {
			talkLbl = "撤销发言权"
		}
		renderContextMenuItems(p, cm, []MenuAction{
			{Label: talkLbl, OnSelect: func() { st.ToggleClientTalkPower(cl) }},
			{Label: "管理分组…", OnSelect: func() { st.OpenClientGroupsModal(cl) }},
			{Separator: true},
			{Label: "踢出频道…", OnSelect: func() { st.OpenKickModal(cl, "channel") }},
			{Label: "踢出服务器…", OnSelect: func() { st.OpenKickModal(cl, "server") }},
			{Label: "封禁成员…", OnSelect: func() { st.OpenBanModal(cl) }},
		})
	})

	if !menuOpen && sess.ClientContextMenuID == cl.ID {
		sess.ClientContextMenuID = 0
	}
}

func renderContextMenuItems(p *theme.Palette, cm ui.MenuParts, actions []MenuAction) {
	for _, a := range actions {
		if a.Separator {
			ui.Divider()
			continue
		}
		item := cm.Item().Height(30).Padding(0, 10).Radius(6).AlignItems(style.Center).Disabled(a.Disabled)
		txtColor := p.Text
		if a.Disabled {
			txtColor = p.TextMuted
		} else if item.Highlighted() {
			item.Background(p.Hover)
		}
		item.Children(func() {
			// TODO(mygo 1.0): .TextColor(txtColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(a.Label).Style(style.FontSize(12.5), style.TextColor(txtColor), style.SingleLine(true))
		})
		if item.Clicked() && !a.Disabled && a.OnSelect != nil {
			a.OnSelect()
		}
	}
}

func buildChannelMenuActions(st *store.AppStore, ch service.ChannelDTO) []MenuAction {
	sess := st.Session()
	subLabel := "显示该频道成员"
	if ch.Subscribed {
		subLabel = "收起该频道成员"
	}
	_, _, _, canUp, canDown := sess.ChannelMoveNeighbors(ch.ID)
	return []MenuAction{
		{
			Label:    "加入频道",
			Disabled: ch.ID == sess.OwnChannelID,
			OnSelect: func() { st.RequestJoinChannel(ch) },
		},
		{
			Label:    subLabel,
			OnSelect: func() { st.ToggleChannelSubscription(ch) },
		},
		{
			Label:    "设为悄悄话频道",
			OnSelect: func() { st.QuickSetWhisperChannel(ch) },
		},
		{Separator: true},
		{
			Label:    "查看频道详情",
			OnSelect: func() { st.InspectChannel(ch.ID) },
		},
		{Separator: true},
		{
			Label:    "新建子频道…",
			OnSelect: func() { cp := ch; st.OpenCreateChannelModal(&cp) },
		},
		{
			Label:    "编辑频道…",
			OnSelect: func() { st.OpenEditChannelModal(ch) },
		},
		{
			Label:    "上移频道",
			Disabled: !canUp,
			OnSelect: func() { st.MoveChannelStep(ch, -1) },
		},
		{
			Label:    "下移频道",
			Disabled: !canDown,
			OnSelect: func() { st.MoveChannelStep(ch, 1) },
		},
		{
			Label:    "移动/排序频道…",
			OnSelect: func() { st.OpenMoveChannelModal(ch) },
		},
		{
			Label:    "删除频道…",
			Disabled: ch.IsDefault,
			OnSelect: func() { st.OpenDeleteChannelModal(ch) },
		},
	}
}

func renderMenuActions(m *ui.Menu, actions []MenuAction) {
	for _, a := range actions {
		if a.Separator {
			m.Separator()
			continue
		}
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if m.Item(a.Label).Disabled(a.Disabled).Chosen() && a.OnSelect != nil {
			a.OnSelect()
		}
	}
}

func channelDropTarget(sess *store.SessionState, target service.ChannelDTO, zone int) (parentID, orderID uint64) {
	if zone == 0 {
		return target.ID, 0
	}
	parentID = target.ParentID
	if zone > 0 {
		return parentID, target.ID
	}
	siblings := sess.ChannelSiblings(parentID)
	for i, s := range siblings {
		if s.ID == target.ID {
			if i > 0 {
				return parentID, siblings[i-1].ID
			}
			return parentID, 0
		}
	}
	return parentID, 0
}

func isNoopChannelMove(sess *store.SessionState, channelID, targetParentID, targetOrderID uint64) bool {
	if targetOrderID == channelID {
		return true
	}
	ch, ok := sess.ChannelsByID[channelID]
	if !ok || ch.ParentID != targetParentID {
		return false
	}
	var curPrev uint64
	for i, sib := range sess.ChannelSiblings(ch.ParentID) {
		if sib.ID == channelID {
			if i > 0 {
				curPrev = sess.ChannelSiblings(ch.ParentID)[i-1].ID
			}
			break
		}
	}
	return curPrev == targetOrderID
}

// builtinGroupIcon provides crisp vector fallbacks for standard TS3 reserved group icon IDs (100..600).
func builtinGroupIcon(iconID uint32, p *theme.Palette) (*ui.SVG, style.Color, bool) {
	switch iconID {
	case 100: // Channel Admin
		return theme.IconShield, p.Accent, true
	case 200: // Operator
		return theme.IconStarFilled, p.Away, true
	case 300: // Server Admin
		return theme.IconShield, p.Danger, true
	case 500, 600: // Voice / Channel Voice
		return theme.IconMic, p.Talking, true
	default:
		return nil, style.Color{}, false
	}
}

func shortGroupTag(name string) string {
	n := strings.TrimSpace(name)
	if n == "" || strings.EqualFold(n, "Guest") {
		return ""
	}
	if strings.Contains(strings.ToLower(n), "admin") {
		return "Admin"
	}
	runes := []rune(n)
	if len(runes) > 8 {
		return string(runes[:8])
	}
	return n
}
