package components

import (
	"fmt"
	"math"
	"runtime"
	"strings"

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
func ChannelTreePane(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	root := ui.Column(c).Fill().MinHeight(0).Background(p.Surface)
	if !st.PhoneMode {
		root.BorderWidth(0, 1, 0, 0).BorderColor(p.BorderSubtle)
	}
	root.Children(func() {
		// Server summary header
		serverHeader(c, st, p, sess)

		// Channel & member filter input
		ui.Box(c).Padding(8, 10, 6, 10).Children(func() {
			ui.SearchField(c, &sess.ChannelFilter).Placeholder("筛选频道或成员…").WidthPercent(100)
		})

		if st.PhoneMode {
			renderMobileMoveBanner(c, st, p, sess)
		}

		// Virtualized Channel & Member Tree (ui.Outline)
		ui.Box(c).Grow(1).MinHeight(0).Padding(0, 6, 6, 6).Children(func() {
			renderChannelOutline(c, st, p, sess)
		})

		// Sticky 72px Personal Voice Control Dock
		VoiceDock(c, st)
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

func renderMobileMoveBanner(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	if sess.MobileMoveClientID == 0 {
		return
	}
	cl, ok := sess.ClientsByID[sess.MobileMoveClientID]
	if !ok || !st.IsConnected() || !sess.CanMoveClient(cl) {
		sess.MobileMoveClientID = 0
		return
	}
	ui.Row(c).Margin(0, 10, 6, 10).Padding(6, 10).Gap(8).Radius(8).AlignItems(ui.Center).
		Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.45)).Children(func() {
		ui.Textf(c, "移动 %s：请选择目标频道", cl.Name).FontSize(12).FontWeight(500).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
		cancelBtn := ui.ButtonBase(c.Key("cancel-mobile-move")).Height(24).Padding(0, 8).Radius(6).Center().
			Cursor(ui.CursorPointer).Background(p.Surface).Label("取消移动")
		cancelBtn.Children(func() {
			ui.Text(c, "取消").FontSize(11.5).TextColor(p.TextSecondary).SingleLine()
		})
		if cancelBtn.Clicked() {
			sess.MobileMoveClientID = 0
		}
	})
}

func serverHeader(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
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

	hdr := ui.Row(c).Padding(10, 10, 10, 12).Gap(6).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Cursor(ui.CursorPointer)
	if hdr.Hovered() {
		hdr.Background(p.Hover.Alpha(0.6))
	}
	hdr.Children(func() {
		titleCol := ui.Column(c).Gap(2).Grow(1).MinWidth(0)
		titleCol.Children(func() {
			ui.Row(c).Gap(5).AlignItems(ui.Center).MinWidth(0).Children(func() {
				if bmp := st.IconBitmap(srv.IconID); bmp != nil {
					ui.Image(c, bmp).Size(16, 16).Radius(3).Shrink(0).Label("服务器图标")
				}
				ui.Text(c, name).FontSize(14).Bold().TextColor(p.Text).SingleLine().MinWidth(0)
				if srv.VoiceEncryptionMode != service.VoiceEncryptionForcedOff {
					ui.Icon(c, theme.IconShield).Size(13, 13).TextColor(p.Encrypted).Tooltip("支持语音加密").Shrink(0)
				}
			})
			ui.Text(c, countText).FontSize(11.5).TextColor(p.TextMuted).FontFeatures("tnum").SingleLine()
		})
		if titleCol.Clicked() {
			st.InspectServer()
		}

		btnSize := float32(26)
		if st.PhoneMode {
			btnSize = 32
		}
		ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			HostButtonBadge(c, st, p, sess, btnSize)
			subBtn := ui.ButtonBase(c).Size(btnSize, btnSize).Radius(6).Center().
				Disabled(!isConnected).Tooltip("显示全部频道成员").Label("显示全部频道成员")
			subIconColor := p.TextMuted.Alpha(0.45)
			if isConnected {
				subBtn.Cursor(ui.CursorPointer)
				subIconColor = p.TextSecondary
				if subBtn.Hovered() {
					subBtn.Background(p.Hover)
				}
			}
			subBtn.Children(func() {
				ui.Icon(c, theme.IconEye).Size(14, 14).TextColor(subIconColor)
			})
			if isConnected && subBtn.Clicked() {
				st.SubscribeAllChannels()
			}

			isBookmarked := isConnected && st.IsCurrentServerBookmarked()
			starTip := "收藏当前服务器"
			if isBookmarked {
				starTip = "取消收藏"
			}
			starBtn := ui.ButtonBase(c).Size(btnSize, btnSize).Radius(6).Center().
				Disabled(!isConnected).Tooltip(starTip).Label(starTip)
			starIcon := theme.IconStar
			starIconColor := p.TextMuted.Alpha(0.45)
			if isConnected {
				starBtn.Cursor(ui.CursorPointer)
				if isBookmarked {
					starIcon = theme.IconStarFilled
					starIconColor = p.Away
				} else {
					starIconColor = p.TextSecondary
				}
				if starBtn.Hovered() {
					starBtn.Background(p.Hover)
				}
			}
			starBtn.Children(func() {
				ui.Icon(c, starIcon).Size(14, 14).TextColor(starIconColor)
			})
			if isConnected && starBtn.Clicked() {
				st.ToggleCurrentServerBookmark()
			}

			switch {
			case canReconnect:
				recBtn := ui.ButtonBase(c.Key("hdr-reconnect")).Size(btnSize, btnSize).Radius(6).Center().
					Cursor(ui.CursorPointer).Background(p.AccentSoft).Tooltip("重新连接").Label("重新连接")
				if recBtn.Hovered() {
					recBtn.Border(1, p.Accent.Alpha(0.4))
				}
				recBtn.Children(func() {
					ui.Icon(c, theme.IconRefresh).Size(14, 14).TextColor(p.Accent)
				})
				if recBtn.Clicked() {
					st.ReconnectSessionTab(sess.SessionID)
				}
			case mobileReconnectToggle && isConnecting:
				connBtn := ui.ButtonBase(c.Key("hdr-reconnect")).Size(btnSize, btnSize).Radius(6).Center().
					Disabled(true).Tooltip("正在连接…").Label("正在连接…")
				connBtn.Children(func() {
					ui.Icon(c, theme.IconRefresh).Size(14, 14).TextColor(p.TextMuted.Alpha(0.45))
				})
			default:
				discTip := "断开当前连接"
				if !canDisconnect {
					discTip = "当前已断开"
				}
				discBtn := ui.ButtonBase(c.Key("hdr-disconnect")).Size(btnSize, btnSize).Radius(6).Center().
					Disabled(!canDisconnect).Tooltip(discTip).Label("断开当前连接")
				discIconColor := p.TextMuted.Alpha(0.45)
				if canDisconnect {
					discBtn.Cursor(ui.CursorPointer)
					discIconColor = p.TextSecondary
					if discBtn.Hovered() {
						discBtn.Background(p.DangerSoft)
						discIconColor = p.Danger
					}
				}
				discBtn.Children(func() {
					ui.Icon(c, theme.IconDisconnect).Size(14, 14).TextColor(discIconColor)
				})
				if canDisconnect && discBtn.Clicked() {
					st.DisconnectSessionTab(sess.SessionID)
				}
			}
		})
	})
}

func renderChannelOutline(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	filter := strings.ToLower(strings.TrimSpace(sess.ChannelFilter))
	roots, childrenMap, chLookup, clLookup := sess.OutlineIndex(filter)

	if len(roots) == 0 {
		ui.Column(c).Fill().Center().Gap(6).Children(func() {
			if filter != "" {
				ui.Text(c, "没有找到匹配的频道或成员").FontSize(12.5).TextColor(p.TextMuted)
			} else {
				ui.Text(c, "正在加载频道列表…").FontSize(12.5).TextColor(p.TextMuted)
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

	out := ui.Outline(c.Key(outlineKey), outline, roots, func(key string) []string {
		return childrenMap[key]
	}, func(key string) {
		if strings.HasPrefix(key, "ch:") {
			if ch, ok := chLookup[key]; ok {
				renderChannelRow(c, st, p, sess, ch)
			}
			return
		}
		if strings.HasPrefix(key, "cl:") {
			if cl, ok := clLookup[key]; ok {
				// Outline rows cache the tree structure, not live member state.
				if live, present := sess.ClientsByID[cl.ID]; present {
					renderClientRow(c, st, p, sess, live)
				}
			}
		}
	}).Fill()

	if !st.PhoneMode && out.Changed() && *selectedRow >= 0 && *selectedRow < outline.Rows() {
		key := outline.Item(*selectedRow)
		if ch, ok := chLookup[key]; ok {
			st.InspectChannel(ch.ID)
		} else if cl, ok := clLookup[key]; ok {
			st.InspectClient(cl.ID)
		}
	}
	if out.Submitted() && *selectedRow >= 0 && *selectedRow < outline.Rows() {
		key := outline.Item(*selectedRow)
		if ch, ok := chLookup[key]; ok {
			st.RequestJoinChannel(ch)
		} else if cl, ok := clLookup[key]; ok && cl.ID != sess.OwnClientID {
			st.OpenPrivateChat(cl)
		}
	}
}

func renderChannelRow(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, ch service.ChannelDTO) {
	isCurrent := ch.ID == sess.OwnChannelID
	members := len(sess.ClientsByCh[ch.ID])

	rowH := float32(30)
	fontSize := float32(13)
	if st.PhoneMode {
		rowH = 42
		fontSize = 14
	}
	row := ui.Row(c).Height(rowH).Grow(1).MinWidth(0).Padding(0, 6).Gap(6).Radius(6).AlignItems(ui.Center)
	if isCurrent {
		row.Background(p.AccentSoft.Alpha(0.75))
	}
	var movingCl service.ClientDTO
	isMoveTarget := false
	if !st.PhoneMode {
		if drag, over := ui.DragOver[clientDragPayload](row); over && drag.SourceChannelID != ch.ID {
			row.Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.75))
		}
		if drag, dropped := ui.Drop[clientDragPayload](row); dropped && drag.ClientID != 0 && drag.SourceChannelID != ch.ID {
			st.MoveClientToChannel(drag.ClientID, drag.ClientName, ch.ID, ch.Name)
		}
		if drag, over := ui.DragOver[channelDragPayload](row); over {
			if drag.ChannelID != 0 && drag.ChannelID != ch.ID && !sess.IsChannelDescendant(ch.ID, drag.ChannelID) {
				// Only query PointerPosition while dragging over this row so idle rows never set flagTrackPointer.
				zone := 0
				bounds := row.Bounds()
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
					row.BorderWidth(2, 0, 0, 0).BorderColor(p.Accent)
				case 1:
					row.BorderWidth(0, 0, 2, 0).BorderColor(p.Accent)
				default:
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
			row.Border(1, p.Accent.Alpha(0.45))
		}
	}
	if st.PhoneMode {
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
		if bmp := st.IconBitmap(ch.IconID); bmp != nil {
			ui.Image(c, bmp).Size(14, 14).Radius(3).Shrink(0).Label(ch.Name + "图标")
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
			ui.Icon(c, icon).Size(14, 14).TextColor(iconColor).Shrink(0)
		}

		nameEl := ui.Text(c, ch.Name).FontSize(fontSize).Grow(1).MinWidth(0).SingleLine()
		if isCurrent {
			nameEl.Bold().TextColor(p.Text)
		} else {
			nameEl.TextColor(p.TextSecondary)
		}

		if hasCustomIcon && ch.HasPassword {
			ui.Icon(c, theme.IconLock).Size(11, 11).TextColor(p.Away).Tooltip("需要密码").Shrink(0)
		}

		if st.VLAN.Status.Supported && isVLANChannelName(ch.Name) {
			vlanCol := p.TextMuted
			vlanBG := p.Elevated
			vlanTip := "虚拟局域网频道（名称以 _vlan 结尾）"
			if isCurrent && st.VLAN.Status.Enabled {
				_, vlanCol, vlanBG = vlanQualityMeta(p, st.VLAN.Status)
				vlanTip = "当前频道已启用虚拟局域网"
			}
			ui.Text(c, "VLAN").FontSize(9.5).FontWeight(600).TextColor(vlanCol).
				Padding(1, 5).Radius(999).Background(vlanBG).Tooltip(vlanTip).Shrink(0)
		}

		if members > 0 {
			ui.Textf(c, "%d", members).FontSize(11).FontFeatures("tnum").TextColor(p.TextMuted).
				Padding(1, 5).Radius(999).Background(p.Elevated).Shrink(0)
		}
		if st.PhoneMode && isMoveTarget {
			moveBtn := ui.ButtonBase(c.Key(fmt.Sprintf("mob-move-%d", ch.ID))).Height(28).Padding(0, 10).
				Radius(7).Center().Background(p.Accent).Shrink(0).Cursor(ui.CursorPointer).Label("移到这里")
			moveBtn.Children(func() {
				ui.Text(c, "移到这里").FontSize(12).FontWeight(600).TextColor(p.AccentText).SingleLine()
			})
			if moveBtn.Clicked() {
				st.MoveClientToChannel(movingCl.ID, movingCl.Name, ch.ID, ch.Name)
				sess.MobileMoveClientID = 0
			}
		} else if st.PhoneMode && !isCurrent && sess.State == service.ConnectionStateConnected {
			joinBtn := ui.ButtonBase(c.Key(fmt.Sprintf("mob-join-%d", ch.ID))).Height(28).Padding(0, 10).
				Radius(7).Center().Background(p.AccentSoft).Shrink(0).Cursor(ui.CursorPointer).Label("加入频道")
			joinBtn.Children(func() {
				ui.Text(c, "加入").FontSize(12).FontWeight(600).TextColor(p.Accent).SingleLine()
			})
			if joinBtn.Clicked() {
				st.RequestJoinChannel(ch)
			}
		}
	})
}

func renderClientRow(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, cl service.ClientDTO) {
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
	row := ui.Row(c).Height(rowH).Grow(1).MinWidth(0).Padding(0, 6).Gap(7).Radius(6).AlignItems(ui.Center)
	dropTarget := false
	if !st.PhoneMode {
		if drag, over := ui.DragOver[clientDragPayload](row); over && drag.ClientID != cl.ID && drag.SourceChannelID != cl.ChannelID {
			dropTarget = true
		}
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
		row.Background(p.AccentSoft.Alpha(0.6)).Border(1, p.Accent.Alpha(0.6))
	case st.PhoneMode && sess.MobileMoveClientID == cl.ID:
		row.Background(p.AccentSoft.Alpha(0.8)).Border(1, p.Accent.Alpha(0.75))
	case whispering:
		row.Background(p.WhisperSoft)
	case talking:
		row.Background(p.TalkingSoft)
	}
	if st.PhoneMode {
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
		AvatarBadge(c, p, cl.UID, st.ClientAvatar(cl.ID, cl.UID), cl.Name, avatarSize, talking, whispering)

		nameText := cl.Name
		if isSelf {
			nameText += "（我）"
		}
		nameEl := ui.Text(c, nameText).FontSize(fontSize).Grow(1).MinWidth(0).SingleLine()
		if talking || whispering || isSelf {
			nameEl.FontWeight(600).TextColor(p.Text)
		} else if cl.IsAway {
			nameEl.TextColor(p.TextMuted)
		} else {
			nameEl.TextColor(p.TextSecondary)
		}

		// Keep recording and commander distinct from the acoustic activity dot.
		clientFlags(c, p, cl, false)
		// Right concise status icons & role badge
		if cl.IsAway {
			ui.Icon(c, theme.IconAway).Size(12, 12).TextColor(p.Away).Tooltip("离开")
		}
		if cl.OutputMuted {
			ui.Icon(c, theme.IconDeafen).Size(12, 12).TextColor(p.Danger).Tooltip("已全静音")
		} else if cl.InputMuted {
			ui.Icon(c, theme.IconMicOff).Size(12, 12).TextColor(p.Danger).Tooltip("已闭麦")
		}
		if cl.TalkPowerRequesting {
			ui.Icon(c, theme.IconHand).Size(12, 12).TextColor(p.Away).Tooltip("申请发言中")
		}
		if st.HasCustomUserVolume(cl.UID) {
			ui.Icon(c, theme.IconVolume).Size(11, 11).TextColor(p.Accent).Tooltip("已自定义音量")
		}
		if bmp := st.IconBitmap(cl.IconID); bmp != nil {
			ui.Image(c, bmp).Size(14, 14).Radius(3).Shrink(0).Tooltip("成员图标").Label(cl.Name + "图标")
		}
		type groupIconItem struct {
			name  string
			bmp   *ui.Bitmap
			svg   *ui.SVG
			color ui.Color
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
		if len(groupIcons) > 0 {
			for _, gi := range groupIcons {
				if gi.bmp != nil {
					ui.Image(c, gi.bmp).Size(14, 14).Radius(3).Shrink(0).Tooltip(gi.name).Label(gi.name + "图标")
				} else {
					ui.Icon(c, gi.svg).Size(12, 12).TextColor(gi.color).Shrink(0).Tooltip(gi.name).Label(gi.name + "图标")
				}
			}
		} else if groups := sess.ClientServerGroupNames(cl); len(groups) > 0 {
			badge := shortGroupTag(groups[0])
			if badge != "" {
				ui.Text(c, badge).FontSize(10).FontWeight(600).TextColor(p.TextMuted).
					Padding(1, 5).Radius(4).Background(p.Elevated).SingleLine().Shrink(0)
			}
		}
	})

	// Custom right-click context menu with embedded per-user volume control (desktop/tablet).
	if !st.PhoneMode {
		renderClientContextMenu(c, st, p, sess, row, cl)
	}
}

func renderClientContextMenu(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, target ui.Element, cl service.ClientDTO) {
	menuOpen := sess.ClientContextMenuID == cl.ID
	cm := ui.ContextMenuBase(c, target, &menuOpen)
	if menuOpen {
		sess.ClientContextMenuID = cl.ID
	}

	isSelf := cl.ID == sess.OwnClientID
	cm.Popup(func(panel ui.Element) {
		panel.Width(232).Padding(6).Gap(2).Radius(10).
			Background(p.Elevated).Border(1, p.Border).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.35))

		if isSelf {
			renderContextMenuItems(c, p, cm, []MenuAction{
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

		renderContextMenuItems(c, p, cm, []MenuAction{
			{Label: "发送私聊消息", OnSelect: func() { st.OpenPrivateChat(cl) }},
			{Label: "戳一戳", OnSelect: func() { st.OpenPokeModal(cl) }},
			{Label: "设为悄悄话对象", OnSelect: func() { st.QuickSetWhisperClient(cl) }},
		})

		ui.Divider(c)

		// Inline per-user playback volume slider (0% ~ 400% + Reset) right inside the context menu.
		vol := st.UserVolumeFor(cl.UID)
		pct := math.Round(vol * 100)
		ui.Column(c).Padding(6, 8).Gap(6).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, theme.IconVolume).Size(13, 13).TextColor(p.TextSecondary).Shrink(0)
				ui.Text(c, "通话音量").FontSize(12).FontWeight(500).TextColor(p.TextSecondary).Grow(1)
				ui.Textf(c, "%.0f%%", pct).FontSize(12).Bold().FontFeatures("tnum").TextColor(p.Text)
				if ui.Button(c, "复位").Disabled(!st.HasCustomUserVolume(cl.UID)).Height(22).Clicked() {
					st.ResetUserVolume(cl)
				}
			})
			if ui.Slider(c, &vol, 0, 4.0).WidthPercent(100).Changed() {
				st.SetUserVolume(cl, vol)
			}
			ui.Row(c).Children(func() {
				ui.Text(c, "0%").FontSize(10.5).TextColor(p.TextMuted)
				ui.Spacer(c)
				ui.Text(c, "200%").FontSize(10.5).TextColor(p.TextMuted)
				ui.Spacer(c)
				ui.Text(c, "400%").FontSize(10.5).TextColor(p.TextMuted)
			})
		})

		ui.Divider(c)

		renderContextMenuItems(c, p, cm, []MenuAction{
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

		ui.Divider(c)

		talkLbl := "授予发言权"
		if cl.TalkPowerGranted {
			talkLbl = "撤销发言权"
		}
		renderContextMenuItems(c, p, cm, []MenuAction{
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

func renderContextMenuItems(c *ui.Context, p *theme.Palette, cm ui.MenuParts, actions []MenuAction) {
	for _, a := range actions {
		if a.Separator {
			ui.Divider(c)
			continue
		}
		item := cm.Item().Height(30).Padding(0, 10).Radius(6).AlignItems(ui.Center).Disabled(a.Disabled)
		txtColor := p.Text
		if a.Disabled {
			txtColor = p.TextMuted
		} else if item.Highlighted() {
			item.Background(p.Hover)
		}
		item.Children(func() {
			ui.Text(c, a.Label).FontSize(12.5).TextColor(txtColor).SingleLine()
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
func builtinGroupIcon(iconID uint32, p *theme.Palette) (*ui.SVG, ui.Color, bool) {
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
		return nil, ui.Color{}, false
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
