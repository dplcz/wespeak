package components

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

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

type treeIconKey struct {
	bmp   *ui.Bitmap
	label string
	dark  bool
}

type treeAvatarKey struct {
	uid        string
	bmp        *ui.Bitmap
	name       string
	talking    bool
	whispering bool
	dark       bool
}

type treeModeKey struct {
	sessionID string
	empty     bool
	filtered  bool
	phone     bool
	dark      bool
}

// ChannelTreePane renders the left sidebar column: server summary header, live filter box,
// virtualized ui.Tree channel/member tree, and the sticky bottom VoiceDock.
func ChannelTreePane(st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()

	filterSig := ui.NewSignal(sess.ChannelFilter)
	ui.Watch(func() string {
		st.Revision.Get()
		return st.Session().ChannelFilter
	}, func(v, _ string) {
		if filterSig.Peek() != v {
			filterSig.Set(v)
		}
	})
	ui.Watch(filterSig.Get, func(v, prev string) {
		cur := st.Session()
		if v != prev && cur.ChannelFilter != v {
			cur.ChannelFilter = v
			st.Bump()
		}
	})

	ui.Column().Style(
		style.Width(style.Fill),
		style.Height(style.Fill),
		style.MinHeight(0),
		style.Background(func() style.Color {
			st.Revision.Get()
			return st.PaletteTokens().Surface
		}),
		style.Dynamic(func() style.Attr {
			st.Revision.Get()
			if st.PhoneMode {
				return style.Attr{}
			}
			return style.Of(style.BorderWidth(0, 1, 0, 0), style.BorderColor(st.PaletteTokens().BorderSubtle))
		}),
	).Children(func() {
		// Server summary header
		serverHeader(st, p, sess)

		// Channel & member filter input (mounted once outside ui.Dynamic to preserve focus & IME)
		ui.Box().Style(style.Padding(12, 12, 8, 12)).Children(func() {
			ui.SearchField(filterSig).Placeholder("筛选频道或成员").Style(style.Width(style.Percent(100)), style.Height(32))
		})

		renderMobileMoveBanner(st, p, sess)

		// Virtualized Channel & Member Tree (ui.Tree)
		ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 6, 6, 6)).Children(func() {
			renderChannelOutline(st, p, sess)
		})

		// Sticky personal voice controls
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
	type bannerState struct {
		show bool
		name string
		dark bool
	}
	ui.DynamicOn(func() bannerState {
		st.Revision.Get()
		cur := st.Session()
		if !st.PhoneMode || cur.MobileMoveClientID == 0 {
			return bannerState{}
		}
		cl, ok := cur.ClientsByID[cur.MobileMoveClientID]
		if !ok || !st.IsConnected() || !cur.CanMoveClient(cl) {
			return bannerState{}
		}
		return bannerState{show: true, name: cl.Name, dark: st.PaletteTokens().Dark}
	}, func(bs bannerState) {
		if !bs.show {
			return
		}
		curP := st.PaletteTokens()
		ui.Row().Style(
			style.Margin(0, 10, 6, 10),
			style.Padding(6, 10),
			style.Gap(8),
			style.Radius(8),
			style.Align(style.Center),
			style.Background(curP.AccentSoft),
			style.BorderWidth(1),
			style.BorderColor(curP.Accent.Alpha(0.45)),
		).Children(func() {
			ui.Text("移动 "+bs.name+"：请选择目标频道").Style(style.FontSize(theme.SizeMeta), style.FontWeight(500), style.TextColor(curP.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			cancelBtn := ui.ButtonBase().Key("cancel-mobile-move").Style(
				style.Height(24),
				style.Padding(0, 8),
				style.Radius(6),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
				style.Background(curP.Surface),
			).Label("取消移动").OnClick(func() {
				st.Session().MobileMoveClientID = 0
				st.Bump()
			})
			cancelBtn.Children(func() {
				ui.Text("取消").Style(style.FontSize(theme.SizeMeta), style.TextColor(curP.TextSecondary), style.SingleLine(true))
			})
		})
	})
	_ = p
	_ = sess
}

func serverHeader(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	hdrHover := ui.NewSignal(false)
	ui.Row().Style(
		style.Height(52), style.NoShrink(true), style.Padding(0, 10, 0, 16),
		style.Gap(6),
		style.Align(style.Center),
		style.BorderColor(func() style.Color {
			st.Revision.Get()
			return st.PaletteTokens().BorderSubtle
		}),
		style.Cursor(style.CursorPointer),
		style.BorderWidth(0, 0, 1, 0),
		style.Dynamic(func() style.Attr {
			st.Revision.Get()
			if hdrHover.Get() {
				return style.Background(st.PaletteTokens().Hover.Alpha(0.6))
			}
			return style.Attr{}
		}),
	).OnHover(hdrHover.Set).Children(func() {
		titleCol := ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).OnClick(func() {
			st.InspectServer()
			st.Bump()
		})
		titleCol.Children(func() {
			ui.Row().Style(style.Gap(5), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.DynamicOn(func() treeIconKey {
					st.Revision.Get()
					return treeIconKey{bmp: st.IconBitmap(st.Session().Server.IconID), label: "服务器图标", dark: st.PaletteTokens().Dark}
				}, func(k treeIconKey) {
					if k.bmp != nil {
						ui.Image(k.bmp).Style(style.Width(16), style.Height(16), style.Radius(3), style.NoShrink(true)).Label(k.label)
					}
				})
				ui.Text(func() string {
					st.Revision.Get()
					if name := st.Session().Server.Name; name != "" {
						return name
					}
					return "语音服务器"
				}).Style(
					style.FontSize(theme.SizeBody),
					style.FontWeight(style.Semibold),
					style.TextColor(func() style.Color {
						st.Revision.Get()
						return st.PaletteTokens().Text
					}),
					style.SingleLine(true),
					style.MinWidth(0),
				).TooltipTruncated()
				ui.Show(func() bool {
					st.Revision.Get()
					return st.Session().Server.VoiceEncryptionMode != service.VoiceEncryptionForcedOff
				}, func() {
					ui.Icon(theme.IconShield).Style(style.Width(13), style.Height(13), style.TextColor(func() style.Color {
						st.Revision.Get()
						return st.PaletteTokens().Encrypted
					}), style.NoShrink(true)).Tooltip("支持语音加密")
				})
			})
			ui.Text(func() string {
				st.Revision.Get()
				srv := st.Session().Server
				online := srv.VisibleClientCount
				if srv.OnlineClients != nil && int(*srv.OnlineClients) > online {
					online = int(*srv.OnlineClients)
				}
				if srv.MaxClients > 0 {
					return fmt.Sprintf("%d / %d 人在线", online, srv.MaxClients)
				}
				return fmt.Sprintf("%d 人在线", online)
			}).Style(
				style.FontSize(theme.SizeMeta),
				style.TextColor(func() style.Color {
					st.Revision.Get()
					return st.PaletteTokens().TextMuted
				}),
				style.FontFeatures("tnum"),
				style.SingleLine(true),
			)
		})

		btnSize := float32(28)
		if st.PhoneMode {
			btnSize = 32
		}
		ui.Row().Style(style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			type hostKey struct {
				connected bool
				url       string
				gfx       string
				tip       string
				status    store.RemoteImageStatus
				bmp       *ui.Bitmap
				dark      bool
				size      float32
			}
			ui.DynamicOn(func() hostKey {
				st.Revision.Get()
				cur := st.Session()
				res := st.HostButtonMedia(cur)
				return hostKey{
					connected: cur.State == service.ConnectionStateConnected,
					url:       cur.Server.HostButtonURL,
					gfx:       cur.Server.HostButtonGfxURL,
					tip:       cur.Server.HostButtonTooltip,
					status:    res.Status,
					bmp:       res.Bitmap,
					dark:      st.PaletteTokens().Dark,
					size:      btnSize,
				}
			}, func(k hostKey) {
				HostButtonBadge(st, st.PaletteTokens(), st.Session(), k.size)
			})

			isConnected := func() bool {
				st.Revision.Get()
				return st.Session().State == service.ConnectionStateConnected
			}

			subHover := ui.NewSignal(false)
			subBtn := ui.ButtonBase().Style(
				style.Width(btnSize),
				style.Height(btnSize),
				style.Radius(6),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Dynamic(func() style.Attr {
					st.Revision.Get()
					if !isConnected() {
						return style.Attr{}
					}
					if subHover.Get() {
						return style.Of(style.Cursor(style.CursorPointer), style.Background(st.PaletteTokens().Hover))
					}
					return style.Cursor(style.CursorPointer)
				}),
			).Disabled(func() bool { return !isConnected() }).Tooltip("显示全部频道成员").Label("显示全部频道成员").OnHover(subHover.Set).OnClick(func() {
				if isConnected() {
					st.SubscribeAllChannels()
					st.Bump()
				}
			})
			subBtn.Children(func() {
				ui.Icon(theme.IconEye).Style(style.Width(16), style.Height(16), style.TextColor(func() style.Color {
					st.Revision.Get()
					curP := st.PaletteTokens()
					if isConnected() {
						return curP.TextSecondary
					}
					return curP.TextMuted.Alpha(0.45)
				}))
			})

			starTip := func() string {
				st.Revision.Get()
				if isConnected() && st.IsCurrentServerBookmarked() {
					return "取消收藏"
				}
				return "收藏当前服务器"
			}
			starHover := ui.NewSignal(false)
			starBtn := ui.ButtonBase().Style(
				style.Width(btnSize),
				style.Height(btnSize),
				style.Radius(6),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Dynamic(func() style.Attr {
					st.Revision.Get()
					if !isConnected() {
						return style.Attr{}
					}
					if starHover.Get() {
						return style.Of(style.Cursor(style.CursorPointer), style.Background(st.PaletteTokens().Hover))
					}
					return style.Cursor(style.CursorPointer)
				}),
			).Disabled(func() bool { return !isConnected() }).Tooltip(starTip).Label(starTip).OnHover(starHover.Set).OnClick(func() {
				if isConnected() {
					st.ToggleCurrentServerBookmark()
					st.Bump()
				}
			})
			starBtn.Children(func() {
				ui.Icon(func() *ui.SVG {
					st.Revision.Get()
					if isConnected() && st.IsCurrentServerBookmarked() {
						return theme.IconStarFilled
					}
					return theme.IconStar
				}).Style(style.Width(16), style.Height(16), style.TextColor(func() style.Color {
					st.Revision.Get()
					curP := st.PaletteTokens()
					if !isConnected() {
						return curP.TextMuted.Alpha(0.45)
					}
					if st.IsCurrentServerBookmarked() {
						return curP.Away
					}
					return curP.TextSecondary
				}))
			})

			ui.DynamicOn(func() int {
				st.Revision.Get()
				cur := st.Session()
				connected := cur.State == service.ConnectionStateConnected
				isConnecting := cur.Connecting || cur.State == service.ConnectionStateConnecting
				canDisconnect := connected || cur.State == service.ConnectionStateReconnecting
				mobileReconnectToggle := st.PhoneMode || runtime.GOOS == "android"
				if mobileReconnectToggle && !canDisconnect && !isConnecting && cur.SessionID != "" {
					return 1
				}
				if mobileReconnectToggle && isConnecting {
					return 2
				}
				return 0
			}, func(mode int) {
				curP := st.PaletteTokens()
				switch mode {
				case 1:
					recHover := ui.NewSignal(false)
					recBtn := ui.ButtonBase().Key("hdr-reconnect").Style(
						style.Width(btnSize),
						style.Height(btnSize),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Background(curP.AccentSoft),
						style.Dynamic(func() style.Attr {
							st.Revision.Get()
							if recHover.Get() {
								return style.Of(style.BorderWidth(1), style.BorderColor(st.PaletteTokens().Accent.Alpha(0.4)))
							}
							return style.Attr{}
						}),
					).Tooltip("重新连接").Label("重新连接").OnHover(recHover.Set).OnClick(func() {
						st.ReconnectSessionTab(st.Session().SessionID)
						st.Bump()
					})
					recBtn.Children(func() {
						ui.Icon(theme.IconRefresh).Style(style.Width(16), style.Height(16), style.TextColor(func() style.Color {
							st.Revision.Get()
							return st.PaletteTokens().Accent
						}))
					})
				case 2:
					connBtn := ui.ButtonBase().Key("hdr-reconnect").Style(
						style.Width(btnSize),
						style.Height(btnSize),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
					).Disabled(true).Tooltip("正在连接…").Label("正在连接…")
					connBtn.Children(func() {
						ui.Icon(theme.IconRefresh).Style(style.Width(16), style.Height(16), style.TextColor(func() style.Color {
							st.Revision.Get()
							return st.PaletteTokens().TextMuted.Alpha(0.45)
						}))
					})
				default:
					canDisc := func() bool {
						st.Revision.Get()
						cur := st.Session()
						return cur.State == service.ConnectionStateConnected || cur.State == service.ConnectionStateReconnecting
					}
					discTip := func() string {
						if canDisc() {
							return "断开当前连接"
						}
						return "当前已断开"
					}
					discHover := ui.NewSignal(false)
					discBtn := ui.ButtonBase().Key("hdr-disconnect").Style(
						style.Width(btnSize),
						style.Height(btnSize),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Dynamic(func() style.Attr {
							st.Revision.Get()
							if !canDisc() {
								return style.Attr{}
							}
							if discHover.Get() {
								return style.Of(style.Cursor(style.CursorPointer), style.Background(st.PaletteTokens().DangerSoft))
							}
							return style.Cursor(style.CursorPointer)
						}),
					).Disabled(func() bool { return !canDisc() }).Tooltip(discTip).Label("断开当前连接").OnHover(discHover.Set).OnClick(func() {
						if canDisc() {
							st.DisconnectSessionTab(st.Session().SessionID)
							st.Bump()
						}
					})
					discBtn.Children(func() {
						ui.Icon(theme.IconDisconnect).Style(style.Width(16), style.Height(16), style.TextColor(func() style.Color {
							st.Revision.Get()
							curP := st.PaletteTokens()
							if !canDisc() {
								return curP.TextMuted.Alpha(0.45)
							}
							if discHover.Get() {
								return curP.Danger
							}
							return curP.TextSecondary
						}))
					})
				}
			})
		})
	})
	_ = p
	_ = sess
}

func renderChannelOutline(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	normFilter := func() string {
		return strings.ToLower(strings.TrimSpace(st.Session().ChannelFilter))
	}

	// Keep FilterOutline auto-expanded whenever the filter query or tree generation changes.
	type filterSyncKey struct {
		sessionID string
		filter    string
		treeGen   uint64
	}
	ui.Watch(func() filterSyncKey {
		st.Revision.Get()
		cur := st.Session()
		return filterSyncKey{
			sessionID: cur.SessionID,
			filter:    normFilter(),
			treeGen:   cur.TreeGen,
		}
	}, func(k filterSyncKey, _ filterSyncKey) {
		cur := st.Session()
		syncClientDragState(st, cur)
		if k.filter == "" {
			return
		}
		if k.filter == cur.LastFilterQuery && k.treeGen == cur.LastFilterTreeGen {
			return
		}
		cur.LastFilterQuery = k.filter
		cur.LastFilterTreeGen = k.treeGen
		cur.FilterGen++
		_, childrenMap, _, _ := cur.OutlineIndex(k.filter)
		keys := make([]string, 0, len(childrenMap))
		for key := range childrenMap {
			keys = append(keys, key)
		}
		if cur.FilterOutline == nil {
			cur.FilterOutline = ui.NewSet[string]()
		}
		cur.FilterOutline.Replace(keys...)
	})

	selectedKey := ui.NewSignal("")
	ui.Watch(selectedKey.Get, func(k, prev string) {
		if st.PhoneMode || k == "" || k == prev {
			return
		}
		cur := st.Session()
		_, _, chLookup, clLookup := cur.OutlineIndex(normFilter())
		if ch, ok := chLookup[k]; ok {
			st.InspectChannel(ch.ID)
			st.Bump()
		} else if cl, ok := clLookup[k]; ok {
			st.InspectClient(cl.ID)
			st.Bump()
		}
	})

	ui.DynamicOn(func() treeModeKey {
		st.Revision.Get()
		cur := st.Session()
		f := normFilter()
		roots, _, _, _ := cur.OutlineIndex(f)
		return treeModeKey{
			sessionID: cur.SessionID,
			empty:     len(roots) == 0,
			filtered:  f != "",
			phone:     st.PhoneMode,
			dark:      st.PaletteTokens().Dark,
		}
	}, func(mode treeModeKey) {
		cur := st.Session()
		curP := st.PaletteTokens()
		if mode.empty {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
				ui.Text(func() string {
					st.Revision.Get()
					if normFilter() != "" {
						return "没有找到匹配的频道或成员"
					}
					return "正在加载频道列表…"
				}).Style(style.FontSize(theme.SizeMeta), style.TextColor(curP.TextMuted))
			})
			return
		}

		activeSet := cur.TreeOutline
		treeKey := "channel-tree"
		if mode.filtered {
			if cur.FilterOutline == nil {
				cur.FilterOutline = ui.NewSet[string]()
			}
			activeSet = cur.FilterOutline
			treeKey = "channel-tree-filtered"
		} else if activeSet == nil {
			activeSet = ui.NewSet[string]()
			cur.TreeOutline = activeSet
		}

		rootsFn := func() []string {
			st.Revision.Get()
			roots, _, _, _ := st.Session().OutlineIndex(normFilter())
			return roots
		}
		childrenFn := func(key string) []string {
			_, childrenMap, _, _ := st.Session().OutlineIndex(normFilter())
			return childrenMap[key]
		}
		onActivate := func(key string) {
			s2 := st.Session()
			_, _, chLookup, clLookup := s2.OutlineIndex(normFilter())
			if ch, ok := chLookup[key]; ok {
				if latest, exists := s2.ChannelsByID[ch.ID]; exists {
					ch = latest
				}
				st.RequestJoinChannel(ch)
				st.Bump()
			} else if cl, ok := clLookup[key]; ok && cl.ID != s2.OwnClientID {
				if latest, exists := s2.ClientsByID[cl.ID]; exists {
					cl = latest
				}
				st.OpenPrivateChat(cl)
				st.Bump()
			}
		}

		tree := ui.Tree(rootsFn, func(k string) string { return k }, childrenFn, func(key string, _ ui.TreeRow) {
			s2 := st.Session()
			_, _, chLookup, clLookup := s2.OutlineIndex(normFilter())
			if strings.HasPrefix(key, "ch:") {
				if ch, ok := chLookup[key]; ok {
					renderChannelRow(st, curP, s2, ch, selectedKey)
				}
				return
			}
			if strings.HasPrefix(key, "cl:") {
				if cl, ok := clLookup[key]; ok {
					if live, present := s2.ClientsByID[cl.ID]; present {
						renderClientRow(st, curP, s2, live, selectedKey)
					} else {
						renderClientRow(st, curP, s2, cl, selectedKey)
					}
				}
			}
		}).Expanded(activeSet).Indent(14).RowStyle(style.Of(style.Padding(1, 4), style.Gap(2))).OnActivate(onActivate)
		if !mode.phone {
			tree.Select(selectedKey)
		}
		tree.Style(style.Width(style.Fill), style.Height(style.Fill))
		tree.SelectionColor(curP.Selected).SelectionTextColor(curP.Text)
		_ = treeKey
	})
	_ = p
	_ = sess
}

func renderChannelRow(st *store.AppStore, p *theme.Palette, sess *store.SessionState, initial service.ChannelDTO, selectedKey *ui.Signal[string]) {
	chID := initial.ID
	liveCh := func() service.ChannelDTO {
		if ch, ok := sess.ChannelsByID[chID]; ok {
			return ch
		}
		return initial
	}
	rowH := float32(32)
	if st.PhoneMode {
		rowH = 42
	}

	// dragState: 0=none, 1=client drop, -10=channel above, -11=channel inside, -12=channel below
	dragState := ui.NewSignal(0)
	computeZone := func(bounds ui.Rect, atY float32) int {
		if bounds.H <= 0 {
			return 0
		}
		py := atY - bounds.Y
		switch {
		case py < bounds.H*0.28:
			return -1
		case py > bounds.H*0.72:
			return 1
		default:
			return 0
		}
	}
	zoneToDragState := func(zone int) int {
		switch zone {
		case -1:
			return -10
		case 1:
			return -12
		default:
			return -11
		}
	}

	isMoveTarget := func() (service.ClientDTO, bool) {
		if !st.PhoneMode || sess.MobileMoveClientID == 0 || !st.IsConnected() {
			return service.ClientDTO{}, false
		}
		cl, ok := sess.ClientsByID[sess.MobileMoveClientID]
		if !ok || !sess.CanMoveClient(cl) || cl.ChannelID == chID {
			return service.ClientDTO{}, false
		}
		return cl, true
	}

	var row ui.Element
	row = ui.Row().Style(
		style.Height(rowH),
		style.Grow(1),
		style.MinWidth(0),
		style.Padding(0, 6),
		style.Gap(6),
		style.Radius(6),
		style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			st.Revision.Get()
			curP := st.PaletteTokens()
			ds := dragState.Get()
			switch ds {
			case 1, -11:
				return style.Of(style.Background(curP.AccentSoft), style.BorderWidth(1), style.BorderColor(curP.Accent.Alpha(0.75)))
			case -10:
				return style.Of(style.BorderWidth(2, 0, 0, 0), style.BorderColor(curP.Accent))
			case -12:
				return style.Of(style.BorderWidth(0, 0, 2, 0), style.BorderColor(curP.Accent))
			}
			if _, ok := isMoveTarget(); ok {
				return style.Of(style.BorderWidth(1), style.BorderColor(curP.Accent.Alpha(0.45)))
			}
			if chID == sess.OwnChannelID {
				return style.Background(curP.AccentSoft)
			}
			return style.Attr{}
		}),
	)

	var lastClickAt time.Time
	handleActivateOrClick := func(allowDouble bool) {
		if st.PhoneMode {
			if movingCl, ok := isMoveTarget(); ok {
				st.MoveClientToChannel(movingCl.ID, movingCl.Name, chID, liveCh().Name)
				sess.MobileMoveClientID = 0
				st.Bump()
				return
			}
			st.InspectChannel(chID)
			st.Bump()
			return
		}
		now := ui.Current().Now()
		dbl := allowDouble && !lastClickAt.IsZero() && now.Sub(lastClickAt) >= 0 && now.Sub(lastClickAt) <= 450*time.Millisecond
		lastClickAt = now
		ch := liveCh()
		if dbl {
			lastClickAt = time.Time{}
			st.RequestJoinChannel(ch)
			st.Bump()
			return
		}
		selectedKey.Set(fmt.Sprintf("ch:%d", chID))
		st.InspectChannel(chID)
		st.Bump()
	}

	if !st.PhoneMode {
		row.DragFrom(func() any {
			if !st.IsConnected() || chID == 0 {
				return nil
			}
			latest := liveCh()
			return channelDragPayload{
				ChannelID:   latest.ID,
				ChannelName: latest.Name,
				ParentID:    latest.ParentID,
			}
		}).DragStartDistance(4)
		row.OnDragOver(func(drag clientDragPayload, over bool) {
			if over && drag.SourceChannelID != chID {
				dragState.Set(1)
			} else if !over && dragState.Peek() == 1 {
				dragState.Set(0)
			}
		})
		row.OnDrop(func(drag clientDragPayload, _ ui.Point) {
			dragState.Set(0)
			if drag.ClientID != 0 && drag.SourceChannelID != chID {
				st.MoveClientToChannel(drag.ClientID, drag.ClientName, chID, liveCh().Name)
				st.Bump()
			}
		})
		row.OnDragOver(func(drag channelDragPayload, over bool) {
			if !over {
				if dragState.Peek() <= -10 {
					dragState.Set(0)
				}
				if sess.ChannelDragTargetID == chID {
					sess.ClearChannelDrag()
				}
				return
			}
			if drag.ChannelID == 0 || drag.ChannelID == chID || sess.IsChannelDescendant(chID, drag.ChannelID) {
				return
			}
			dragState.Set(-11)
		})
		row.OnDragMove(func(drag channelDragPayload, at ui.Point) {
			if drag.ChannelID == 0 || drag.ChannelID == chID || sess.IsChannelDescendant(chID, drag.ChannelID) {
				return
			}
			zone := computeZone(row.Bounds(), at.Y)
			sess.ChannelDragTargetID = chID
			sess.ChannelDragZone = zone
			dragState.Set(zoneToDragState(zone))
		})
		row.OnDrop(func(drag channelDragPayload, at ui.Point) {
			zone := computeZone(row.Bounds(), at.Y)
			if row.Bounds().H <= 0 && sess.ChannelDragTargetID == chID {
				zone = sess.ChannelDragZone
			}
			dragState.Set(0)
			sess.ClearChannelDrag()
			if drag.ChannelID != 0 && drag.ChannelID != chID && !sess.IsChannelDescendant(chID, drag.ChannelID) {
				targetParentID, targetOrderID := channelDropTarget(sess, liveCh(), zone)
				if !isNoopChannelMove(sess, drag.ChannelID, targetParentID, targetOrderID) {
					st.MoveChannel(drag.ChannelID, drag.ChannelName, targetParentID, targetOrderID)
					st.Bump()
				}
			}
		})
		row.PopoverMenu(func(m *ui.Menu) {
			renderMenuActions(m, buildChannelMenuActions(st, liveCh()))
		})
		row.OnClick(func() { handleActivateOrClick(true) })
	} else {
		row.OnClick(func() { handleActivateOrClick(false) })
		row.OnLongPress(func() { handleActivateOrClick(false) })
	}

	row.Children(func() {
		// Custom channel icon (FEAT-011) with semantic fallback.
		type chIconKey struct {
			bmp      *ui.Bitmap
			name     string
			password bool
			music    bool
			talkReq  bool
			defCh    bool
			enc      bool
			dark     bool
		}
		ui.DynamicOn(func() chIconKey {
			st.Revision.Get()
			ch := liveCh()
			return chIconKey{
				bmp:      st.IconBitmap(ch.IconID),
				name:     ch.Name,
				password: ch.HasPassword,
				music:    theme.IsMusicChannel(ch.Codec),
				talkReq:  ch.NeededTalkPower > 0,
				defCh:    ch.IsDefault,
				enc:      ch.VoiceEncrypted,
				dark:     st.PaletteTokens().Dark,
			}
		}, func(k chIconKey) {
			curP := st.PaletteTokens()
			if k.bmp != nil {
				ui.Image(k.bmp).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true)).Label(k.name + "图标")
				return
			}
			icon := theme.IconChannel
			iconColor := curP.TextMuted
			switch {
			case k.password:
				icon = theme.IconLock
				iconColor = curP.Away
			case k.music:
				icon = theme.IconMusic
				iconColor = curP.Accent
			case k.talkReq:
				icon = theme.IconHand
				iconColor = curP.Away
			case k.defCh:
				icon = theme.IconCheck
				iconColor = curP.Talking
			case k.enc:
				icon = theme.IconShield
				iconColor = curP.Encrypted
			}
			ui.Icon(icon).Style(style.Width(16), style.Height(16), style.TextColor(iconColor), style.NoShrink(true))
		})

		ui.Text(func() string {
			st.Revision.Get()
			return liveCh().Name
		}).Style(
			style.FontSize(theme.SizeBody),
			style.Grow(1),
			style.MinWidth(0),
			style.SingleLine(true),
			style.FontWeight(func() style.Weight {
				st.Revision.Get()
				if chID == sess.OwnChannelID {
					return style.Semibold
				}
				return style.Medium
			}),
			style.TextColor(func() style.Color {
				st.Revision.Get()
				curP := st.PaletteTokens()
				if chID == sess.OwnChannelID {
					return curP.Accent
				}
				return curP.TextSecondary
			}),
		).TooltipTruncated()

		ui.Show(func() bool {
			st.Revision.Get()
			ch := liveCh()
			return st.IconBitmap(ch.IconID) != nil && ch.HasPassword
		}, func() {
			ui.Icon(theme.IconLock).Style(style.Width(11), style.Height(11), style.TextColor(func() style.Color {
				st.Revision.Get()
				return st.PaletteTokens().Away
			}), style.NoShrink(true)).Tooltip("需要密码")
		})

		ui.DynamicOn(func() struct {
			show     bool
			active   bool
			labelTip string
			dark     bool
		} {
			st.Revision.Get()
			ch := liveCh()
			show := st.VLAN.Status.Supported && isVLANChannelName(ch.Name)
			active := show && chID == sess.OwnChannelID && st.VLAN.Status.Enabled
			tip := "虚拟局域网频道（名称以 _vlan 结尾）"
			if active {
				tip = "当前频道已启用虚拟局域网"
			}
			return struct {
				show     bool
				active   bool
				labelTip string
				dark     bool
			}{show: show, active: active, labelTip: tip, dark: st.PaletteTokens().Dark}
		}, func(v struct {
			show     bool
			active   bool
			labelTip string
			dark     bool
		}) {
			if !v.show {
				return
			}
			curP := st.PaletteTokens()
			vlanCol := curP.TextMuted

			if v.active {
				_, vlanCol, _ = vlanQualityMeta(curP, st.VLAN.Status)
			}
			ui.Text("VLAN").Style(style.FontSize(theme.SizeMeta), style.FontWeight(style.Medium), style.TextColor(vlanCol), style.NoShrink(true)).Tooltip(v.labelTip)
		})

		ui.Show(func() bool {
			st.Revision.Get()
			return len(sess.ClientsByCh[chID]) > 0
		}, func() {
			ui.Text(func() string {
				st.Revision.Get()
				return fmt.Sprintf("%d", len(sess.ClientsByCh[chID]))
			}).Style(
				style.FontSize(theme.SizeMeta),
				style.FontFeatures("tnum"),
				style.TextColor(func() style.Color {
					st.Revision.Get()
					return st.PaletteTokens().TextMuted
				}),
				style.MinWidth(14), style.TextAlign(style.End),
				style.NoShrink(true),
			)
		})

		if st.PhoneMode {
			ui.DynamicOn(func() int {
				st.Revision.Get()
				if _, ok := isMoveTarget(); ok {
					return 1
				}
				if chID != sess.OwnChannelID && sess.State == service.ConnectionStateConnected {
					return 2
				}
				return 0
			}, func(mode int) {
				curP := st.PaletteTokens()
				switch mode {
				case 1:
					moveBtn := ui.ButtonBase().Key(fmt.Sprintf("mob-move-%d", chID)).Style(
						style.Height(28),
						style.Padding(0, 10),
						style.Radius(7),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Background(curP.Accent),
						style.NoShrink(true),
						style.Cursor(style.CursorPointer),
					).Label("移到这里").OnClick(func() {
						if movingCl, ok := isMoveTarget(); ok {
							st.MoveClientToChannel(movingCl.ID, movingCl.Name, chID, liveCh().Name)
							sess.MobileMoveClientID = 0
							st.Bump()
						}
					})
					moveBtn.Children(func() {
						ui.Text("移到这里").Style(style.FontSize(theme.SizeMeta), style.FontWeight(600), style.TextColor(curP.AccentText), style.SingleLine(true))
					})
				case 2:
					joinBtn := ui.ButtonBase().Key(fmt.Sprintf("mob-join-%d", chID)).Style(
						style.Height(28),
						style.Padding(0, 10),
						style.Radius(7),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Background(curP.AccentSoft),
						style.NoShrink(true),
						style.Cursor(style.CursorPointer),
					).Label("加入频道").OnClick(func() {
						st.RequestJoinChannel(liveCh())
						st.Bump()
					})
					joinBtn.Children(func() {
						ui.Text("加入").Style(style.FontSize(theme.SizeMeta), style.FontWeight(600), style.TextColor(curP.Accent), style.SingleLine(true))
					})
				}
			})
		}
	})
	_ = p
}

func renderClientRow(st *store.AppStore, p *theme.Palette, sess *store.SessionState, initial service.ClientDTO, selectedKey *ui.Signal[string]) {
	clID := initial.ID
	liveCl := func() service.ClientDTO {
		if cl, ok := sess.ClientsByID[clID]; ok {
			return cl
		}
		return initial
	}
	isSelf := clID == sess.OwnClientID

	rowH := float32(32)
	avatarSize := float32(24)
	if st.PhoneMode {
		rowH = 42
		avatarSize = 26
	}

	dropTarget := ui.NewSignal(false)
	row := ui.Row().Style(
		style.Height(rowH),
		style.Grow(1),
		style.MinWidth(0),
		style.Padding(0, 6),
		style.Gap(7),
		style.Radius(6),
		style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			st.Revision.Get()
			curP := st.PaletteTokens()
			if dropTarget.Get() {
				return style.Of(style.Background(curP.AccentSoft.Alpha(0.6)), style.BorderWidth(1), style.BorderColor(curP.Accent.Alpha(0.6)))
			}
			if st.PhoneMode && sess.MobileMoveClientID == clID {
				return style.Of(style.Background(curP.AccentSoft.Alpha(0.8)), style.BorderWidth(1), style.BorderColor(curP.Accent.Alpha(0.75)))
			}
			talk := sess.Talkers[clID]
			if talk.Whispering {
				return style.Background(curP.WhisperSoft)
			}
			if talk.Talking {
				return style.Background(curP.TalkingSoft)
			}
			return style.Attr{}
		}),
	)

	var lastClickAt time.Time
	if !st.PhoneMode {
		row.DragFrom(func() any {
			if !st.IsConnected() || clID == 0 {
				return nil
			}
			latest := liveCl()
			if !sess.CanMoveClient(latest) {
				return nil
			}
			return clientDragPayload{
				ClientID:        latest.ID,
				ClientName:      latest.Name,
				SourceChannelID: latest.ChannelID,
			}
		}).DragStartDistance(4)
		row.OnDragOver(func(drag clientDragPayload, over bool) {
			cl := liveCl()
			if over && drag.ClientID != cl.ID && drag.SourceChannelID != cl.ChannelID {
				dropTarget.Set(true)
			} else if !over {
				dropTarget.Set(false)
			}
		})
		row.OnDrop(func(drag clientDragPayload, _ ui.Point) {
			dropTarget.Set(false)
			cl := liveCl()
			if drag.ClientID != 0 && drag.ClientID != cl.ID && drag.SourceChannelID != cl.ChannelID {
				targetName := ""
				if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
					targetName = ch.Name
				}
				st.MoveClientToChannel(drag.ClientID, drag.ClientName, cl.ChannelID, targetName)
				st.Bump()
			}
		})
		row.OnClick(func() {
			now := ui.Current().Now()
			dbl := !lastClickAt.IsZero() && now.Sub(lastClickAt) >= 0 && now.Sub(lastClickAt) <= 450*time.Millisecond
			lastClickAt = now
			cl := liveCl()
			if dbl && !isSelf {
				lastClickAt = time.Time{}
				st.OpenPrivateChat(cl)
				st.Bump()
				return
			}
			selectedKey.Set(fmt.Sprintf("cl:%d", clID))
			st.InspectClient(clID)
			st.Bump()
		})
	} else {
		row.OnLongPress(func() {
			cl := liveCl()
			if sess.CanMoveClient(cl) {
				sess.MobileMoveClientID = cl.ID
			} else {
				st.InspectClient(cl.ID)
			}
			st.Bump()
		})
		row.OnClick(func() {
			st.InspectClient(clID)
			st.Bump()
		})
	}

	row.Children(func() {
		// Compact member avatar with speaking/whispering ring and initial fallback (UI-003).
		ui.DynamicOn(func() treeAvatarKey {
			st.Revision.Get()
			cl := liveCl()
			talk := sess.Talkers[clID]
			return treeAvatarKey{
				uid:        cl.UID,
				bmp:        st.ClientAvatar(cl.ID, cl.UID),
				name:       cl.Name,
				talking:    talk.Talking,
				whispering: talk.Whispering,
				dark:       st.PaletteTokens().Dark,
			}
		}, func(k treeAvatarKey) {
			AvatarBadge(st.PaletteTokens(), k.uid, k.bmp, k.name, avatarSize, k.talking, k.whispering)
		})

		ui.Text(func() string {
			st.Revision.Get()
			name := liveCl().Name
			if isSelf {
				return name + "（我）"
			}
			return name
		}).Style(
			style.FontSize(theme.SizeBody),
			style.Grow(1),
			style.MinWidth(0),
			style.SingleLine(true),
			style.FontWeight(func() style.Weight {
				st.Revision.Get()
				talk := sess.Talkers[clID]
				if talk.Talking || talk.Whispering || isSelf {
					return 600
				}
				return style.Regular
			}),
			style.TextColor(func() style.Color {
				st.Revision.Get()
				curP := st.PaletteTokens()
				cl := liveCl()
				talk := sess.Talkers[clID]
				if talk.Talking || talk.Whispering || isSelf {
					return curP.Text
				}
				if cl.IsAway {
					return curP.TextMuted
				}
				return curP.TextSecondary
			}),
		).TooltipTruncated()

		// The icon distinguishes live speech from row selection without relying on color.
		ui.DynamicOn(func() store.TalkerState {
			st.Revision.Get()
			return sess.Talkers[clID]
		}, func(talk store.TalkerState) {
			if !talk.Talking && !talk.Whispering {
				return
			}
			icon, label := theme.IconMic, "正在说话"
			if talk.Whispering {
				icon, label = theme.IconWhisper, "正在发送悄悄话"
			}
			ui.Icon(icon).Label(label).Tooltip(label).Style(
				style.Width(15), style.Height(15), style.NoShrink(true),
				style.TextColor(func() style.Color {
					st.Revision.Get()
					if talk.Whispering {
						return st.PaletteTokens().Whisper
					}
					return st.PaletteTokens().Talking
				}),
			)
		})

		// Status flags, away/mute/talk-power, volume badge, custom icon, and group badges.
		clientStatusSig := func() string {
			st.Revision.Get()
			cl := liveCl()
			var b strings.Builder
			fmt.Fprintf(&b, "f:%v%v%v%v%v%v%v|sh:%v|ic:%d:%v|d:%v|",
				cl.IsRecording, cl.IsChannelCommander, cl.IsAway, cl.OutputMuted, cl.InputMuted,
				cl.TalkPowerRequesting, st.HasCustomUserVolume(cl.UID), st.IsClientSharing(cl.ID),
				cl.IconID, st.IconBitmap(cl.IconID) != nil, st.PaletteTokens().Dark)
			for _, g := range sess.ClientServerGroups(cl) {
				fmt.Fprintf(&b, "s:%d:%s:%d:%v;", g.ID, g.Name, g.IconID, st.IconBitmap(g.IconID) != nil)
			}
			if cg, ok := sess.ClientChannelGroup(cl); ok {
				fmt.Fprintf(&b, "c:%d:%s:%d:%v;", cg.ID, cg.Name, cg.IconID, st.IconBitmap(cg.IconID) != nil)
			}
			return b.String()
		}
		ui.DynamicOn(clientStatusSig, func(_ string) {
			cl := liveCl()
			curP := st.PaletteTokens()
			clientFlags(curP, cl, false)
			if st.IsClientSharing(cl.ID) {
				ui.Text("共享中").Style(style.FontSize(theme.SizeMeta), style.FontWeight(style.Medium), style.TextColor(curP.Accent), style.SingleLine(true), style.NoShrink(true))
			}
			if cl.IsAway {
				ui.Icon(theme.IconAway).Style(style.Width(12), style.Height(12), style.TextColor(curP.Away)).Tooltip("离开")
			}
			if cl.OutputMuted {
				ui.Icon(theme.IconDeafen).Style(style.Width(12), style.Height(12), style.TextColor(curP.Danger)).Tooltip("已全静音")
			} else if cl.InputMuted {
				ui.Icon(theme.IconMicOff).Style(style.Width(12), style.Height(12), style.TextColor(curP.Danger)).Tooltip("已闭麦")
			}
			if cl.TalkPowerRequesting {
				ui.Icon(theme.IconHand).Style(style.Width(12), style.Height(12), style.TextColor(curP.Away)).Tooltip("申请发言中")
			}
			if st.HasCustomUserVolume(cl.UID) {
				ui.Icon(theme.IconVolume).Style(style.Width(11), style.Height(11), style.TextColor(curP.Accent)).Tooltip("已自定义音量")
			}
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
				if svg, col, ok := builtinGroupIcon(iconID, curP); ok {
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
						ui.Image(gi.bmp).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true)).Tooltip(gi.name).Label(gi.name + "图标")
					} else {
						ui.Icon(gi.svg).Style(style.Width(12), style.Height(12), style.TextColor(gi.color), style.NoShrink(true)).Tooltip(gi.name).Label(gi.name + "图标")
					}
				}
			} else if groups := sess.ClientServerGroupNames(cl); len(groups) > 0 {
				badge := shortGroupTag(groups[0])
				if badge != "" {
					ui.Text(badge).Style(style.FontSize(theme.SizeMeta), style.TextColor(curP.TextMuted), style.SingleLine(true), style.NoShrink(true)).Tooltip(groups[0])
				}
			}
		})
	})

	// Custom right-click context menu with embedded per-user volume control (desktop/tablet).
	if !st.PhoneMode {
		renderClientContextMenu(st, p, sess, row, clID, liveCl)
	}
}

func renderClientContextMenu(st *store.AppStore, p *theme.Palette, sess *store.SessionState, target ui.Element, clID uint16, liveCl func() service.ClientDTO) {
	c := ui.Current()
	menuOpen := ui.NewSignal(sess.ClientContextMenuID == clID)
	ui.Watch(func() bool {
		st.Revision.Get()
		return sess.ClientContextMenuID == clID
	}, func(v, _ bool) {
		if menuOpen.Peek() != v {
			menuOpen.Set(v)
		}
	})
	ui.Watch(menuOpen.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		if v {
			if sess.ClientContextMenuID != clID {
				sess.ClientContextMenuID = clID
				st.Bump()
			}
		} else if sess.ClientContextMenuID == clID {
			sess.ClientContextMenuID = 0
			st.Bump()
		}
	})

	cm := ui.ContextMenuBase(target, menuOpen)
	isSelf := clID == sess.OwnClientID
	cm.Popup(func(panel ui.Element) {
		curP := st.PaletteTokens()
		cl := liveCl()
		panel.Style(
			style.Width(232),
			style.Padding(6),
			style.Gap(2),
			style.Radius(10),
			style.Background(curP.Elevated),
			style.BorderWidth(1),
			style.BorderColor(curP.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: style.RGBA(0, 0, 0, 0.35)}),
		)

		if isSelf {
			renderContextMenuItems(st, curP, cm, []MenuAction{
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

		actions := []MenuAction{
			{Label: "发送私聊消息", OnSelect: func() { st.OpenPrivateChat(cl) }},
			{Label: "戳一戳", OnSelect: func() { st.OpenPokeModal(cl) }},
			{Label: "设为悄悄话对象", OnSelect: func() { st.QuickSetWhisperClient(cl) }},
		}
		if st.IsClientSharing(cl.ID) {
			targetID := cl.ID
			actions = append(actions, MenuAction{
				Label:    "观看屏幕",
				OnSelect: func() { st.StartScreenWatch(targetID) },
			})
		}
		renderContextMenuItems(st, curP, cm, actions)

		ui.Divider()

		// Inline per-user playback volume slider (0% ~ 400% + Reset) right inside the context menu.
		vol := ui.NewSignal(st.UserVolumeFor(cl.UID))
		ui.Column().Style(style.Padding(6, 8), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(theme.IconVolume).Style(style.Width(13), style.Height(13), style.TextColor(curP.TextSecondary), style.NoShrink(true))
				ui.Text("通话音量").Style(style.FontSize(theme.SizeMeta), style.FontWeight(500), style.TextColor(curP.TextSecondary), style.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%.0f%%", math.Round(vol.Get()*100))
				}).Style(style.FontSize(theme.SizeMeta), style.FontWeight(style.Bold), sFeaturesTnum(), style.TextColor(curP.Text))
				ui.Button("复位").Disabled(func() bool {
					st.Revision.Get()
					return !st.HasCustomUserVolume(liveCl().UID)
				}).Style(style.Height(22)).OnClick(func() {
					st.ResetUserVolume(liveCl())
					vol.Set(1.0)
					st.Bump()
				})
			})
			ui.Slider(vol, 0, 4.0).Style(style.Width(style.Percent(100))).OnChange(func() {
				st.SetUserVolume(liveCl(), vol.Peek())
				st.Bump()
			})
			ui.Row().Children(func() {
				ui.Text("0%").Style(style.FontSize(theme.SizeMeta), style.TextColor(curP.TextMuted))
				ui.Spacer()
				ui.Text("200%").Style(style.FontSize(theme.SizeMeta), style.TextColor(curP.TextMuted))
				ui.Spacer()
				ui.Text("400%").Style(style.FontSize(theme.SizeMeta), style.TextColor(curP.TextMuted))
			})
		})

		ui.Divider()

		renderContextMenuItems(st, curP, cm, []MenuAction{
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
		renderContextMenuItems(st, curP, cm, []MenuAction{
			{Label: talkLbl, OnSelect: func() { st.ToggleClientTalkPower(cl) }},
			{Label: "管理分组…", OnSelect: func() { st.OpenClientGroupsModal(cl) }},
			{Separator: true},
			{Label: "踢出频道…", OnSelect: func() { st.OpenKickModal(cl, "channel") }},
			{Label: "踢出服务器…", OnSelect: func() { st.OpenKickModal(cl, "server") }},
			{Label: "封禁成员…", OnSelect: func() { st.OpenBanModal(cl) }},
		})
	})
	_ = p
}

func sFeaturesTnum() style.Attr {
	return style.FontFeatures("tnum")
}

func renderContextMenuItems(st *store.AppStore, p *theme.Palette, cm *ui.MenuParts, actions []MenuAction) {
	for _, a := range actions {
		act := a
		if act.Separator {
			ui.Divider()
			continue
		}
		item := cm.Item().Style(
			style.Height(30),
			style.Padding(0, 10),
			style.Radius(6),
			style.Align(style.Center),
			style.Hover(style.Background(p.Hover)),
			style.Focused(style.Background(p.Hover)),
		).Disabled(act.Disabled)
		txtColor := p.Text
		if act.Disabled {
			txtColor = p.TextMuted
		}
		item.Children(func() {
			ui.Text(act.Label).Style(style.FontSize(theme.SizeMeta), style.TextColor(txtColor), style.SingleLine(true))
		})
		item.OnClick(func() {
			if !act.Disabled && act.OnSelect != nil {
				act.OnSelect()
				st.Bump()
			}
		})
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
			OnSelect: func() { st.RequestJoinChannel(ch); st.Bump() },
		},
		{
			Label:    subLabel,
			OnSelect: func() { st.ToggleChannelSubscription(ch); st.Bump() },
		},
		{
			Label:    "设为悄悄话频道",
			OnSelect: func() { st.QuickSetWhisperChannel(ch); st.Bump() },
		},
		{Separator: true},
		{
			Label:    "查看频道详情",
			OnSelect: func() { st.InspectChannel(ch.ID); st.Bump() },
		},
		{Separator: true},
		{
			Label:    "新建子频道…",
			OnSelect: func() { cp := ch; st.OpenCreateChannelModal(&cp); st.Bump() },
		},
		{
			Label:    "编辑频道…",
			OnSelect: func() { st.OpenEditChannelModal(ch); st.Bump() },
		},
		{
			Label:    "上移频道",
			Disabled: !canUp,
			OnSelect: func() { st.MoveChannelStep(ch, -1); st.Bump() },
		},
		{
			Label:    "下移频道",
			Disabled: !canDown,
			OnSelect: func() { st.MoveChannelStep(ch, 1); st.Bump() },
		},
		{
			Label:    "移动/排序频道…",
			OnSelect: func() { st.OpenMoveChannelModal(ch); st.Bump() },
		},
		{
			Label:    "删除频道…",
			Disabled: ch.IsDefault,
			OnSelect: func() { st.OpenDeleteChannelModal(ch); st.Bump() },
		},
	}
}

func renderMenuActions(m *ui.Menu, actions []MenuAction) {
	for _, a := range actions {
		act := a
		if act.Separator {
			m.Separator()
			continue
		}
		m.Item(act.Label).Disabled(act.Disabled).OnClick(func() {
			if act.OnSelect != nil {
				act.OnSelect()
			}
		})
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
