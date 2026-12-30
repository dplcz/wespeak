package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"ts3client/internal/gui/sounds"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// Bootstrap loads initial persisted settings, bookmarks, identities, and audio devices.
func (s *AppStore) Bootstrap() {
	ctx := context.Background()
	if cfg, err := s.App.Connection.GetSettings(ctx, service.GetSettingsReq{}); err == nil {
		s.Settings = cfg.Settings
	}
	if vs, err := s.App.Voice.GetStatus(ctx, service.GetVoiceStatusReq{}); err == nil {
		s.Voice = vs
	}
	if bms, err := s.App.Bookmark.List(ctx, service.ListBookmarksReq{}); err == nil {
		s.Bookmarks = bms.Bookmarks
	}
	if ids, err := s.App.Identity.List(ctx, service.ListIdentitiesReq{}); err == nil {
		s.Identities = ids.Identities
		if len(s.Identities) > 0 && s.SelectedIdentityID == "" {
			for _, id := range s.Identities {
				if id.IsDefault {
					s.SelectIdentity(id.ID)
					break
				}
			}
			if s.SelectedIdentityID == "" {
				s.SelectIdentity(s.Identities[0].ID)
			}
		}
		if s.QuickConnect.IdentityID == "" {
			for _, id := range s.Identities {
				if id.IsDefault {
					s.QuickConnect.IdentityID = id.ID
					break
				}
			}
		}
		if s.QuickConnect.Nickname == "" {
			for _, id := range s.Identities {
				if id.IsDefault && id.DefaultNickname != "" {
					s.QuickConnect.Nickname = id.DefaultNickname
					break
				}
			}
		}
	}
	s.RefreshDevices()
}

// SelectIdentity selects an identity in the Identity view and loads its editable fields.
func (s *AppStore) SelectIdentity(id string) {
	s.SelectedIdentityID = id
	for _, item := range s.Identities {
		if item.ID == id {
			s.IdentityEditName = item.Name
			s.IdentityEditNick = item.DefaultNickname
			target := item.SecurityLevel + 4
			if target < 18 {
				target = 18
			}
			if target > 32 {
				target = 32
			}
			s.IdentityTargetLvl = float64(target)
			return
		}
	}
}

func (s *AppStore) notifyTrayDirty() {
	if s.OnTrayDirty != nil {
		s.OnTrayDirty()
	}
}

func (s *AppStore) notifyHotkeysDirty() {
	if s.OnHotkeysDirty != nil {
		s.OnHotkeysDirty()
	}
}

// --- Connection Actions ---

// ConnectQuick starts an async connection from the QuickConnect form.
func (s *AppStore) ConnectQuick() {
	addr := strings.TrimSpace(s.QuickConnect.Address)
	if addr == "" {
		s.QuickConnect.Error = "请输入服务器地址"
		return
	}
	s.QuickConnect.Error = ""
	s.Prefs.LastQuickAddress = addr
	s.Prefs.LastQuickNickname = strings.TrimSpace(s.QuickConnect.Nickname)
	s.Prefs.LastQuickIdentityID = s.QuickConnect.IdentityID
	s.Prefs.AutoSubscribeOnQuick = s.QuickConnect.AutoSubscribeAll
	s.Prefs.AutoReconnectOnQuick = s.QuickConnect.AutoReconnect
	s.SavePrefs()

	autoSub := s.QuickConnect.AutoSubscribeAll
	autoRec := s.QuickConnect.AutoReconnect
	req := service.ConnectReq{
		Address:          addr,
		Nickname:         strings.TrimSpace(s.QuickConnect.Nickname),
		IdentityIDOrName: s.QuickConnect.IdentityID,
		AutoSubscribeAll: &autoSub,
		AutoReconnect:    &autoRec,
	}
	if s.QuickConnect.ServerPassword != "" {
		pw := s.QuickConnect.ServerPassword
		req.ServerPassword = &pw
	}
	if strings.TrimSpace(s.QuickConnect.DefaultChannel) != "" {
		ch := strings.TrimSpace(s.QuickConnect.DefaultChannel)
		req.DefaultChannel = &ch
	}
	if s.QuickConnect.ChannelPassword != "" {
		cpw := s.QuickConnect.ChannelPassword
		req.ChannelPassword = &cpw
	}
	if strings.TrimSpace(s.QuickConnect.DefaultToken) != "" {
		tok := strings.TrimSpace(s.QuickConnect.DefaultToken)
		req.DefaultToken = &tok
	}
	s.connectAsync(req, true, "")
}

// ConnectBookmark starts an async connection using a saved bookmark ID or name.
func (s *AppStore) ConnectBookmark(idOrName string) {
	autoRec := true
	req := service.ConnectReq{
		BookmarkIDOrName: idOrName,
		AutoReconnect:    &autoRec,
	}
	s.ActivePage = PageWorkspace
	s.connectAsync(req, false, "")
}

// SelectSessionTab focuses an existing server tab (connected or retained disconnected).
func (s *AppStore) SelectSessionTab(sessionID string) {
	if sessionID == "" {
		return
	}
	if _, ok := s.Sessions[sessionID]; !ok {
		return
	}
	if s.PrivilegeKeyModal.SessionID != sessionID {
		s.ClosePrivilegeKeyModal()
	}
	if s.ActiveSessionID != sessionID {
		s.ProfileModal = ProfileModalState{}
	}
	s.ActiveSessionID = sessionID
	s.ActivePage = PageWorkspace
	s.notifyTrayDirty()
}

// ReconnectSessionTab reconnects a retained disconnected server tab in place.
func (s *AppStore) ReconnectSessionTab(sessionID string) {
	sess, ok := s.Sessions[sessionID]
	if !ok || sess == nil {
		return
	}
	if sess.State == service.ConnectionStateConnected || sess.Connecting {
		s.SelectSessionTab(sessionID)
		return
	}
	var req service.ConnectReq
	if sess.ConnectReq != nil {
		req = *sess.ConnectReq
	} else if sess.BookmarkID != "" {
		autoRec := true
		req = service.ConnectReq{
			BookmarkIDOrName: sess.BookmarkID,
			AutoReconnect:    &autoRec,
		}
	} else if sess.Address != "" {
		autoRec := s.Prefs.AutoReconnectOnQuick
		autoSub := s.Prefs.AutoSubscribeOnQuick
		req = service.ConnectReq{
			Address:          sess.Address,
			Nickname:         s.QuickConnect.Nickname,
			IdentityIDOrName: s.QuickConnect.IdentityID,
			AutoSubscribeAll: &autoSub,
			AutoReconnect:    &autoRec,
		}
	} else {
		s.QuickConnectModalOpen = true
		return
	}
	restoreChannelID := sess.OwnChannelID
	restoreChannelPw := ""
	if restoreChannelID != 0 && sess.ChannelPasswords != nil {
		restoreChannelPw = sess.ChannelPasswords[restoreChannelID]
	}
	s.ActivePage = PageWorkspace
	s.connectAsyncWithRestore(req, false, sessionID, restoreChannelID, restoreChannelPw)
}

// DisconnectSessionTab disconnects the specified server tab manually without closing or removing
// the tab, keeping the user on that tab in disconnected state with its history and traffic stats.
func (s *AppStore) DisconnectSessionTab(sessionID string) {
	if sessionID == "" {
		return
	}
	sess, ok := s.Sessions[sessionID]
	if !ok || sess == nil {
		return
	}
	isLive := sess.State == service.ConnectionStateConnected || sess.State == service.ConnectionStateReconnecting
	if !isLive {
		return
	}
	s.retainActiveOnDisconnectID = sessionID

	go func() {
		// Snapshot final connection stats (including sent/received bytes) before closing the transport.
		var finalStats *service.ConnectionStatsDTO
		statsCtx, statsCancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		if st, serr := s.App.Connection.GetStats(statsCtx, service.GetConnectionStatsReq{
			SessionID:          sessionID,
			RefreshServerStats: false,
		}); serr == nil {
			finalStats = &st
		}
		statsCancel()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := s.App.Connection.Disconnect(ctx, service.DisconnectReq{
			SessionID: sessionID,
			Reason:    "leaving",
		})
		s.DispatchUI(func() {
			if s.IsSessionClosed(sessionID) {
				return
			}
			if finalStats != nil {
				if cur, exists := s.Sessions[sessionID]; exists && cur != nil {
					cur.RecordStats(*finalStats)
				}
			}
			if err != nil {
				if s.retainActiveOnDisconnectID == sessionID {
					s.retainActiveOnDisconnectID = ""
				}
				code := service.CodeOf(err)
				if code != service.ErrCodeNotConnected && code != service.ErrCodeSessionMismatch {
					s.PushErrorToast(err)
					return
				}
			}
			s.markSessionDisconnected(sessionID)
			s.DefaultSession.State = service.ConnectionStateDisconnected
			s.DefaultSession.Connecting = false
			s.stopStatsPolling()
			s.notifyTrayDirty()
		})
	}()
}

// CloseSessionTab closes and deletes a server tab; if the tab is currently live, disconnects it
// cleanly while preventing late async disconnect events from resurrecting the removed tab.
func (s *AppStore) CloseSessionTab(sessionID string) {
	if sessionID == "" {
		return
	}
	sess, ok := s.Sessions[sessionID]
	if !ok || sess == nil {
		return
	}
	isLive := sess.State == service.ConnectionStateConnected ||
		sess.State == service.ConnectionStateReconnecting ||
		sess.Connecting

	s.markSessionClosed(sessionID)
	if s.retainActiveOnDisconnectID == sessionID {
		s.retainActiveOnDisconnectID = ""
	}
	if s.PendingReplaceTabID == sessionID {
		s.PendingReplaceTabID = ""
	}
	s.removeSessionTab(sessionID)
	if s.ActiveSessionID == sessionID {
		if live := s.LiveSession(); live != nil {
			s.ActiveSessionID = live.SessionID
		} else {
			s.ActiveSessionID = ""
		}
	}
	if !isLive {
		s.notifyTrayDirty()
		return
	}

	s.DefaultSession.State = service.ConnectionStateDisconnected
	s.DefaultSession.Connecting = false
	s.stopStatsPolling()
	s.notifyTrayDirty()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := s.App.Connection.Disconnect(ctx, service.DisconnectReq{
			SessionID: sessionID,
			Reason:    "leaving",
		})
		if err != nil {
			s.DispatchUI(func() {
				code := service.CodeOf(err)
				if code != service.ErrCodeNotConnected && code != service.ErrCodeSessionMismatch {
					s.PushErrorToast(err)
				}
			})
		}
	}()
}

func (s *AppStore) findMatchingDisconnectedTab(req service.ConnectReq) string {
	for _, id := range s.SessionOrder {
		old := s.Sessions[id]
		if old == nil || old.State != service.ConnectionStateDisconnected {
			continue
		}
		if req.BookmarkIDOrName != "" &&
			(old.BookmarkID == req.BookmarkIDOrName || old.BookmarkName == req.BookmarkIDOrName) {
			return id
		}
		if req.BookmarkIDOrName == "" && req.Address != "" &&
			old.BookmarkID == "" && old.Address == req.Address {
			return id
		}
	}
	return ""
}

func (s *AppStore) connectAsync(req service.ConnectReq, fromQuick bool, replaceTabID string) {
	s.connectAsyncWithRestore(req, fromQuick, replaceTabID, 0, "")
}

func (s *AppStore) connectAsyncWithRestore(req service.ConnectReq, fromQuick bool, replaceTabID string, restoreChannelID uint64, restoreChannelPw string) {
	if s.DefaultSession.Connecting || s.Session().Connecting {
		return
	}
	if s.MicTest.Running {
		s.MicTest.Running = false
	}
	prevSessID := s.ActiveSessionID
	if replaceTabID == "" {
		replaceTabID = s.findMatchingDisconnectedTab(req)
	}
	s.PendingReplaceTabID = replaceTabID
	s.DefaultSession.Connecting = true
	s.DefaultSession.State = service.ConnectionStateConnecting
	if replaceTabID != "" {
		if target, ok := s.Sessions[replaceTabID]; ok && target != nil {
			target.Connecting = true
			target.State = service.ConnectionStateConnecting
			target.StatusBanner = ""
			s.ActiveSessionID = replaceTabID
		}
	}
	s.notifyTrayDirty()

	go func() {
		// Check backend session state directly (avoiding UI-thread state mutation/races)
		// and disconnect any existing session cleanly before connecting to the new server.
		// Previous server tabs are retained in disconnected state rather than closed.
		stateCtx, stateCancel := context.WithTimeout(context.Background(), 2*time.Second)
		stResp, stErr := s.App.Connection.GetState(stateCtx, service.GetStateReq{})
		stateCancel()
		if stErr == nil && stResp.State != service.ConnectionStateDisconnected {
			// Preserve final connection stats on the previous tab before disconnecting.
			var prevStats *service.ConnectionStatsDTO
			if stResp.SessionID != "" {
				psCtx, psCancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
				if st, serr := s.App.Connection.GetStats(psCtx, service.GetConnectionStatsReq{
					SessionID:          stResp.SessionID,
					RefreshServerStats: false,
				}); serr == nil {
					prevStats = &st
				}
				psCancel()
			}
			discCtx, discCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, discErr := s.App.Connection.Disconnect(discCtx, service.DisconnectReq{
				SessionID: stResp.SessionID,
				Reason:    "switching server",
			})
			discCancel()
			if discErr != nil {
				s.DispatchUI(func() {
					s.DefaultSession.Connecting = false
					s.DefaultSession.State = service.ConnectionStateDisconnected
					if s.PendingReplaceTabID != "" {
						s.markSessionDisconnected(s.PendingReplaceTabID)
						s.PendingReplaceTabID = ""
					}
					msg := theme.FriendlyError(discErr)
					if fromQuick {
						s.QuickConnect.Error = msg
					}
					s.PushToast(ToastNotice{Title: "断开当前服务器失败", Description: msg, Type: "error"})
					s.notifyTrayDirty()
				})
				return
			}
			s.DispatchUI(func() {
				if prevStats != nil && !s.IsSessionClosed(stResp.SessionID) {
					if cur, exists := s.Sessions[stResp.SessionID]; exists && cur != nil {
						cur.RecordStats(*prevStats)
					}
				}
				if prevSessID != "" && prevSessID != replaceTabID {
					s.markSessionDisconnected(prevSessID)
					if s.ActiveSessionID == prevSessID {
						s.ActiveSessionID = ""
					}
				}
				if stResp.SessionID != "" && stResp.SessionID != prevSessID && stResp.SessionID != replaceTabID {
					s.markSessionDisconnected(stResp.SessionID)
					if s.ActiveSessionID == stResp.SessionID {
						s.ActiveSessionID = ""
					}
				}
				s.stopStatsPolling()
				s.notifyTrayDirty()
			})
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := s.App.Connection.Connect(ctx, req)
		var (
			restoreAttempted bool
			restoreJoinErr   error
		)
		if err == nil && restoreChannelID != 0 {
			joinCtx, joinCancel := context.WithTimeout(context.Background(), 5*time.Second)
			var curChID uint64
			if tree, treeErr := s.App.Channel.GetTree(joinCtx, service.GetChannelTreeReq{SessionID: resp.SessionID}); treeErr == nil {
				curChID = findClientChannelInTree(tree.Tree, resp.OwnClientID)
			}
			if curChID != restoreChannelID {
				restoreAttempted = true
				_, restoreJoinErr = s.App.Channel.Join(joinCtx, service.JoinChannelReq{
					SessionID: resp.SessionID,
					ChannelID: restoreChannelID,
					Password:  restoreChannelPw,
				})
			}
			joinCancel()
		}
		s.DispatchUI(func() {
			s.DefaultSession.Connecting = false
			s.DefaultSession.State = service.ConnectionStateDisconnected
			if err != nil {
				if s.PendingReplaceTabID != "" {
					s.markSessionDisconnected(s.PendingReplaceTabID)
					s.PendingReplaceTabID = ""
				}
				if s.ActiveSessionID != "" {
					if cur := s.Session(); cur != nil && cur.Connecting {
						cur.Connecting = false
						cur.State = service.ConnectionStateDisconnected
					}
					if replaceTabID == "" {
						s.ActiveSessionID = ""
					}
				}
				var se *service.Error
				if errors.As(err, &se) && se.Code == service.ErrCodeHostMessageQuit {
					s.QuickConnectModalOpen = false
					s.QuickConnect.Error = ""
					s.PlayCue(sounds.CueDisconnected)
					s.OpenHostMessageModal("", se.ServerName, se.HostMessage, true, false)
					s.notifyTrayDirty()
					return
				}
				msg := theme.FriendlyError(err)
				if fromQuick {
					s.QuickConnect.Error = msg
				}
				s.PushToast(ToastNotice{Title: "连接失败", Description: msg, Type: "error"})
				s.notifyTrayDirty()
				return
			}
			s.QuickConnectModalOpen = false
			s.QuickConnect.Error = ""
			// Ensure any previously active session tab stays retained in disconnected state.
			if prevSessID != "" && prevSessID != resp.SessionID && prevSessID != replaceTabID {
				s.markSessionDisconnected(prevSessID)
			}
			sess := s.SessionByID(resp.SessionID)
			s.PendingReplaceTabID = ""
			// If reconnecting to a server that already has a retained disconnected tab, reuse its tab slot.
			if replaceTabID != "" && replaceTabID != resp.SessionID {
				if _, stillOld := s.Sessions[replaceTabID]; stillOld {
					s.replaceSessionTabID(replaceTabID, resp.SessionID)
				}
			}
			reqCopy := req
			sess.ConnectReq = &reqCopy
			if resp.Address != "" {
				sess.Address = resp.Address
			} else if req.Address != "" {
				sess.Address = req.Address
			}
			s.ActiveSessionID = resp.SessionID
			sess.State = service.ConnectionStateConnected
			sess.Connecting = false
			sess.BookmarkID = resp.BookmarkID
			sess.BookmarkName = resp.BookmarkName
			sess.OwnClientID = resp.OwnClientID
			if restoreChannelID != 0 && restoreJoinErr == nil {
				sess.OwnChannelID = restoreChannelID
			}
			sess.Server = resp.Server
			s.SyncHostMedia(sess)
			s.ActivePage = PageWorkspace
			if restoreAttempted && restoreJoinErr != nil {
				s.PushToast(ToastNotice{
					Title:       "未能回到原频道",
					Description: theme.FriendlyError(restoreJoinErr),
					Type:        "warning",
				})
			}
			s.RefreshBookmarks()
			s.RefreshIdentities()
			s.RefreshVoiceStatus()
			s.RefreshDevices()
			s.RefreshChannelTree()
			s.startStatsPolling(resp.SessionID)
			s.notifyTrayDirty()
		})
	}()
}

// Disconnect closes the active TS3 session gracefully while retaining its tab in disconnected state.
func (s *AppStore) Disconnect() {
	sessID := s.ActiveSessionID
	if !s.IsSessionActive() {
		if live := s.LiveSession(); live != nil {
			sessID = live.SessionID
		}
	}
	go func() {
		var finalStats *service.ConnectionStatsDTO
		if sessID != "" {
			statsCtx, statsCancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			if st, serr := s.App.Connection.GetStats(statsCtx, service.GetConnectionStatsReq{
				SessionID:          sessID,
				RefreshServerStats: false,
			}); serr == nil {
				finalStats = &st
			}
			statsCancel()
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := s.App.Connection.Disconnect(ctx, service.DisconnectReq{
			SessionID: sessID,
			Reason:    "leaving",
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			if sessID != "" && !s.IsSessionClosed(sessID) {
				if finalStats != nil {
					if cur, exists := s.Sessions[sessID]; exists && cur != nil {
						cur.RecordStats(*finalStats)
					}
				}
				s.markSessionDisconnected(sessID)
			}
			s.ActiveSessionID = ""
			s.DefaultSession.State = service.ConnectionStateDisconnected
			s.DefaultSession.Connecting = false
			s.stopStatsPolling()
			s.notifyTrayDirty()
		})
	}()
}

// --- Channel & Profile Actions ---

// RefreshChannelTree fetches a fresh channel tree snapshot.
func (s *AppStore) RefreshChannelTree() {
	sessID := s.ActiveSessionID
	go func() {
		snap, err := s.App.Channel.GetTree(context.Background(), service.GetChannelTreeReq{SessionID: sessID})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			if s.IsSessionClosed(snap.SessionID) {
				return
			}
			if cur, ok := s.Sessions[snap.SessionID]; ok && cur != nil {
				s.applySessionSnapshot(cur, snap)
			}
		})
	}()
}

// RequestJoinChannel joins ch immediately, or opens the channel password modal if locked.
func (s *AppStore) RequestJoinChannel(ch service.ChannelDTO) {
	if !s.IsConnected() {
		return
	}
	sess := s.Session()
	if ch.ID == sess.OwnChannelID || ch.ID == sess.JoiningChannelID {
		return
	}
	if ch.HasPassword {
		s.ChannelPasswordModal = ChannelPasswordModalState{
			Open:        true,
			ChannelID:   ch.ID,
			ChannelName: ch.Name,
		}
		return
	}
	s.JoinChannel(ch.ID, "")
}

// JoinChannel moves the user into channelID with optional password.
func (s *AppStore) JoinChannel(channelID uint64, password string) {
	sess := s.Session()
	if channelID == sess.OwnChannelID || channelID == sess.JoiningChannelID {
		return
	}
	sess.JoiningChannelID = channelID
	sessID := s.ActiveSessionID
	fromModal := s.ChannelPasswordModal.Open && s.ChannelPasswordModal.ChannelID == channelID
	if fromModal {
		s.ChannelPasswordModal.Submitting = true
		s.ChannelPasswordModal.Error = ""
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Channel.Join(ctx, service.JoinChannelReq{
			SessionID: sessID,
			ChannelID: channelID,
			Password:  password,
		})
		s.DispatchUI(func() {
			if fromModal {
				s.ChannelPasswordModal.Submitting = false
			}
			if s.IsSessionClosed(sessID) {
				return
			}
			cur, ok := s.Sessions[sessID]
			if !ok || cur == nil {
				return
			}
			if cur.JoiningChannelID == channelID {
				cur.JoiningChannelID = 0
			}
			if err != nil {
				if fromModal {
					s.ChannelPasswordModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if fromModal {
				s.ChannelPasswordModal.Open = false
				s.ChannelPasswordModal.Password = ""
				s.ChannelPasswordModal.Error = ""
			}
			cur.OwnChannelID = channelID
			if password != "" {
				if cur.ChannelPasswords == nil {
					cur.ChannelPasswords = make(map[uint64]string)
				}
				cur.ChannelPasswords[channelID] = password
			}
			s.RefreshVoiceStatus()
			s.RefreshChannelTree()
		})
	}()
}

func findClientChannelInTree(nodes []service.ChannelTreeNodeDTO, clientID uint16) uint64 {
	for _, n := range nodes {
		for _, cl := range n.Clients {
			if cl.ID == clientID {
				return cl.ChannelID
			}
		}
		if cid := findClientChannelInTree(n.Children, clientID); cid != 0 {
			return cid
		}
	}
	return 0
}

// SubscribeAllChannels subscribes to every channel so all members are visible.
func (s *AppStore) SubscribeAllChannels() {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Channel.Subscribe(ctx, service.SubscribeChannelReq{SessionID: sessID, All: true})
		s.DispatchUI(func() {
			if s.IsSessionClosed(sessID) {
				return
			}
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.PushToast(ToastNotice{Title: "已显示全部频道成员", Type: "info"})
			s.RefreshChannelTree()
		})
	}()
}

// ToggleChannelSubscription subscribes or unsubscribes one channel.
func (s *AppStore) ToggleChannelSubscription(ch service.ChannelDTO) {
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var err error
		if ch.Subscribed {
			_, err = s.App.Channel.Unsubscribe(ctx, service.UnsubscribeChannelReq{SessionID: sessID, ChannelID: ch.ID})
		} else {
			_, err = s.App.Channel.Subscribe(ctx, service.SubscribeChannelReq{SessionID: sessID, ChannelID: ch.ID})
		}
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.RefreshChannelTree()
		})
	}()
}

// InspectClient selects a client in the right contextual inspector and fetches live details.
func (s *AppStore) InspectClient(clientID uint16) {
	sess := s.Session()
	sess.InspectorKind = InspectClient
	sess.InspectClientID = clientID
	if s.PhoneMode {
		s.MobileInspectorOpen = true
	} else {
		s.Prefs.InspectorOpen = true
	}
	if cached, ok := sess.ClientDetailsCache[clientID]; ok {
		cp := cached
		sess.ClientDetail = &cp
	} else {
		sess.ClientDetail = nil
	}

	s.inspectMu.Lock()
	if s.inspectCancel != nil {
		s.inspectCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	s.inspectCancel = cancel
	s.inspectMu.Unlock()

	sessID := s.ActiveSessionID
	go func() {
		defer cancel()
		detail, err := s.App.Channel.GetClient(ctx, service.GetClientReq{
			SessionID:             sessID,
			ClientID:              clientID,
			RefreshVariables:      true,
			RefreshConnectionInfo: true,
		})
		if err != nil || ctx.Err() != nil {
			return
		}
		s.DispatchUI(func() {
			if s.IsSessionClosed(sessID) {
				return
			}
			cur, ok := s.Sessions[sessID]
			if !ok || cur == nil {
				return
			}
			cp := detail
			cur.PutClientDetail(clientID, cp)
			if s.Session() == cur && cur.InspectorKind == InspectClient && cur.InspectClientID == clientID {
				cur.ClientDetail = &cp
			}
		})
	}()
}

// InspectChannel selects a channel in the right inspector and loads its full description.
func (s *AppStore) InspectChannel(channelID uint64) {
	sess := s.Session()
	sess.InspectorKind = InspectChannel
	sess.InspectChannelID = channelID
	if s.PhoneMode {
		s.MobileInspectorOpen = true
	} else {
		s.Prefs.InspectorOpen = true
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		detail, err := s.App.Channel.GetChannel(ctx, service.GetChannelReq{
			SessionID:          sessID,
			ChannelID:          channelID,
			RefreshDescription: true,
		})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			cur := s.Session()
			if cur.InspectorKind == InspectChannel && cur.InspectChannelID == channelID {
				cp := detail
				cur.ChannelDetail = &cp
			}
		})
	}()
}

// InspectServer switches the right inspector to Server overview.
func (s *AppStore) InspectServer() {
	sess := s.Session()
	sess.InspectorKind = InspectServer
	if s.PhoneMode {
		s.MobileInspectorOpen = true
	} else {
		s.Prefs.InspectorOpen = true
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		info, err := s.App.Connection.GetServerInfo(ctx, service.GetServerInfoReq{
			SessionID: sessID,
			Refresh:   true,
		})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			if s.IsSessionClosed(info.SessionID) {
				return
			}
			if cur, ok := s.Sessions[info.SessionID]; ok && cur != nil {
				cur.Server = info.Server
			}
		})
	}()
}

// OpenProfileModal opens the nickname / description / away editor pre-filled with own client info.
func (s *AppStore) OpenProfileModal() {
	me, _ := s.OwnClient()
	s.ProfileModal = ProfileModalState{
		ChannelCommander:  me.IsChannelCommander,
		originalCommander: me.IsChannelCommander,
		Avatar:            &AvatarDraft{sessionID: s.ActiveSessionID, uid: me.UID},
		Open:              true,
		Nickname:          me.Name,
		Description:       me.Description,
		Away:              me.IsAway,
		AwayMessage:       me.AwayMessage,
	}
}

// SubmitProfileModal sends only changed profile, away and commander fields.
func (s *AppStore) SubmitProfileModal() {
	if draft := s.ProfileModal.Avatar; draft != nil && (!s.currentDraft(draft) || draft.Pending()) {
		return
	}
	nick := strings.TrimSpace(s.ProfileModal.Nickname)
	if nick == "" {
		s.ProfileModal.Error = "昵称不能为空"
		return
	}
	desc := s.ProfileModal.Description
	away := s.ProfileModal.Away
	awayMsg := s.ProfileModal.AwayMessage
	prevMe, ok := s.OwnClient()
	if !ok || !s.IsConnected() {
		return
	}
	prevAway := prevMe.IsAway
	sessID := s.ActiveSessionID
	session := s.Session()
	commander := s.ProfileModal.ChannelCommander
	changeCommander := commander != s.ProfileModal.originalCommander && commander != prevMe.IsChannelCommander
	// In particular, toggling commander must not require permission to edit
	// the client description, or rewrite the user's nickname or away status.
	profile := service.UpdateProfileReq{SessionID: sessID}
	if nick != prevMe.Name {
		profile.Nickname = &nick
	}
	if desc != prevMe.Description {
		profile.Description = &desc
	}
	origAvatar := s.ProfileModal.Avatar
	token, started := s.BeginFormSubmit(FormKeyProfile)
	if !started {
		return
	}
	s.ProfileModal.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var err error
		if profile.Nickname != nil || profile.Description != nil {
			_, err = s.App.Connection.UpdateProfile(ctx, profile)
		}
		if err == nil && (away != prevAway || (away && awayMsg != prevMe.AwayMessage)) {
			_, err = s.App.Connection.SetAway(ctx, service.SetAwayReq{SessionID: sessID, Away: away, Message: awayMsg})
		}
		if err == nil && changeCommander {
			_, err = s.App.Connection.SetChannelCommander(ctx, service.SetChannelCommanderReq{SessionID: sessID, Enabled: commander})
		}
		s.DispatchUI(func() {
			matched := s.FinishFormSubmit(FormKeyProfile, token)
			if s.ActiveSessionID != sessID || s.Session() != session || !s.IsConnected() {
				return
			}
			sameModal := matched && s.ProfileModal.Open && s.ProfileModal.Avatar == origAvatar
			if err != nil {
				if sameModal {
					s.ProfileModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if cl, exists := session.ClientsByID[prevMe.ID]; exists {
				cl.Name = nick
				cl.Description = desc
				cl.IsAway = away
				cl.AwayMessage = awayMsg
				cl.IsChannelCommander = commander
				session.ClientsByID[prevMe.ID] = cl
			}
			if sameModal {
				s.ProfileModal.Error = ""
				s.ProfileModal.originalCommander = commander
				if strings.TrimSpace(s.ProfileModal.Nickname) == nick {
					s.ProfileModal.Nickname = nick
				}
				s.MarkFormSavedWithSnapshot(FormKeyProfile, ProfileFormSnapshot{
					Nickname:         nick,
					Description:      desc,
					ChannelCommander: commander,
					Away:             away,
					AwayMessage:      awayMsg,
				})
			}
			if away != prevAway {
				if away {
					s.PlayCue(sounds.CueAwayActivated)
				} else {
					s.PlayCue(sounds.CueAwayDeactivated)
				}
			}
			s.PushToast(ToastNotice{Title: "个人信息已更新", Type: "success"})
			s.notifyTrayDirty()
		})
	}()
}

// ToggleAway toggles own away status cleanly.
func (s *AppStore) ToggleAway() {
	if !s.IsConnected() {
		return
	}
	me, ok := s.OwnClient()
	nextAway := true
	if ok {
		nextAway = !me.IsAway
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := s.App.Connection.SetAway(ctx, service.SetAwayReq{
			SessionID: sessID,
			Away:      nextAway,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			if nextAway {
				s.PlayCue(sounds.CueAwayActivated)
			} else {
				s.PlayCue(sounds.CueAwayDeactivated)
			}
			s.notifyTrayDirty()
		})
	}()
}

// ToggleTalkPower requests or cancels talk power in moderated channels.
func (s *AppStore) ToggleTalkPower() {
	if !s.IsConnected() {
		return
	}
	me, ok := s.OwnClient()
	reqTalk := true
	if ok && me.TalkPowerRequesting {
		reqTalk = false
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := s.App.Connection.RequestTalkPower(ctx, service.RequestTalkPowerReq{
			SessionID: sessID,
			Request:   reqTalk,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			if reqTalk {
				s.PushToast(ToastNotice{Title: "已发送发言申请", Type: "info"})
			} else {
				s.PushToast(ToastNotice{Title: "已取消发言申请", Type: "info"})
			}
		})
	}()
}

// --- Chat & Poke Actions ---

// OpenPrivateChat switches to (or creates) a PM tab with clientID.
func (s *AppStore) OpenPrivateChat(cl service.ClientDTO) {
	sess := s.Session()
	tab := sess.EnsurePMTab(cl.ID, cl.UID, cl.Name)
	sess.SelectChatTab(tab.ID)
	s.ActivePage = PageWorkspace
	s.MobileWorkspaceTab = MobileTabChat
	if s.PhoneMode {
		s.MobileInspectorOpen = false
	}
}

// SendActiveChatMessage sends the active tab's draft to channel, server, or PM peer.
func (s *AppStore) SendActiveChatMessage() {
	if !s.IsConnected() {
		return
	}
	sess := s.Session()
	tab := sess.ActiveChatTab()
	if tab == nil {
		return
	}
	msg := strings.TrimSpace(tab.Draft)
	if msg == "" {
		return
	}
	tab.Draft = ""
	tab.RecordSentMessage(msg, s.Prefs.ChatHistoryLimit)
	sessID := s.ActiveSessionID
	kind := tab.Kind
	peerID := tab.PeerClientID
	peerName := tab.PeerName

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		var err error
		switch kind {
		case service.ChatTargetServer:
			_, err = s.App.Chat.SendServerMessage(ctx, service.SendServerMessageReq{
				SessionID: sessID,
				Message:   msg,
			})
		case service.ChatTargetClient:
			_, err = s.App.Chat.SendPrivateMessage(ctx, service.SendPrivateMessageReq{
				SessionID:        sessID,
				TargetClientID:   peerID,
				TargetClientName: peerName,
				Message:          msg,
			})
		default:
			_, err = s.App.Chat.SendChannelMessage(ctx, service.SendChannelMessageReq{
				SessionID: sessID,
				Message:   msg,
			})
		}
		if err != nil {
			s.DispatchUI(func() {
				s.PushErrorToast(err)
			})
		}
	}()
}

// OpenPokeModal opens the poke input modal for a target user.
func (s *AppStore) OpenPokeModal(cl service.ClientDTO) {
	s.PokeModal = PokeModalState{
		Open:       true,
		ClientID:   cl.ID,
		ClientName: cl.Name,
	}
}

// OpenPrivilegeKeyModal opens the privilege key redemption modal for sessionID (or the active session).
func (s *AppStore) OpenPrivilegeKeyModal(sessionID string, fromServerHint bool) {
	targetID := strings.TrimSpace(sessionID)
	if targetID == "" {
		targetID = s.ActiveSessionID
	}
	if targetID == "" || targetID != s.ActiveSessionID || !s.IsConnected() {
		return
	}
	if s.PrivilegeKeyModal.Open && s.PrivilegeKeyModal.SessionID == targetID {
		return
	}
	s.PrivilegeKeyModal = PrivilegeKeyModalState{
		Open:           true,
		SessionID:      targetID,
		FromServerHint: fromServerHint,
	}
}

// ClosePrivilegeKeyModal forgets the entered key, even when dismissed by Escape or Back.
func (s *AppStore) ClosePrivilegeKeyModal() {
	s.PrivilegeKeyModal = PrivilegeKeyModalState{}
}

// PrivilegeKeyPending also covers a previous dialog awaiting a server response.
func (s *AppStore) PrivilegeKeyPending() bool {
	return s.privilegeRedemption != nil && s.privilegeRedemption.sessionID == s.PrivilegeKeyModal.SessionID
}

func (s *AppStore) resetPrivilegeKeySession(sessionID string) {
	if s.PrivilegeKeyModal.SessionID == sessionID {
		s.ClosePrivilegeKeyModal()
	}
	if req := s.privilegeRedemption; req != nil && req.sessionID == sessionID {
		req.cancel()
		s.privilegeRedemption = nil
	}
}

// SubmitPrivilegeKeyModal redeems the entered privilege key on the target session.
func (s *AppStore) SubmitPrivilegeKeyModal() {
	m := &s.PrivilegeKeyModal
	if !m.Open || s.PrivilegeKeyPending() {
		return
	}
	sessID := m.SessionID
	sess := s.Sessions[sessID]
	if sessID == "" || sessID != s.ActiveSessionID || sess == nil || sess.State != service.ConnectionStateConnected {
		s.ClosePrivilegeKeyModal()
		return
	}
	token := strings.TrimSpace(m.Token)
	if token == "" {
		m.Error = "请输入权限密钥"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	req := &privilegeKeyRedemption{sessionID: sessID, cancel: cancel}
	s.privilegeRedemption = req
	m.Submitting = true
	m.Error = ""

	go func() {
		defer cancel()
		_, err := s.App.Connection.UsePrivilegeKey(ctx, service.UsePrivilegeKeyReq{
			SessionID: sessID,
			Token:     token,
		})
		s.DispatchUI(func() {
			if s.privilegeRedemption != req {
				return
			}
			s.privilegeRedemption = nil
			if s.IsSessionClosed(sessID) || s.Sessions[sessID] != sess || sess.State != service.ConnectionStateConnected {
				s.resetPrivilegeKeySession(sessID)
				return
			}
			// A reopened dialog cannot submit until this request completes.
			sameModal := m.Open && m.SessionID == sessID && m.Submitting && s.ActiveSessionID == sessID
			if err != nil {
				if sameModal {
					m.Submitting = false
					m.Error = theme.FriendlyError(err)
					if service.CodeOf(err) == service.ErrCodeTimeout {
						m.Error = "未收到兑换结果，请先检查当前权限再重试"
					}
				}
				return
			}
			sess.Server.AskForPrivilegekey = false
			sess.PrivilegeKeyPrompted = true
			s.AppendActivity(sess, "server", "已兑换权限密钥")
			if sameModal {
				s.ClosePrivilegeKeyModal()
				s.PushToast(ToastNotice{Title: "权限密钥兑换成功", Type: "success"})
			}
		})
	}()
}

// --- Moderation & Channel Administration Actions (FEAT-007 / FEAT-008) ---

// OpenKickModal opens the moderation modal for kicking a client from their channel or the server.
func (s *AppStore) OpenKickModal(cl service.ClientDTO, scope string) {
	mode := "kick_channel"
	if scope == "server" {
		mode = "kick_server"
	}
	s.ClientModerationModal = ClientModerationModalState{
		Open:       true,
		Mode:       mode,
		ClientID:   cl.ID,
		ClientName: cl.Name,
	}
}

// OpenBanModal opens the moderation modal for banning a client from the server.
func (s *AppStore) OpenBanModal(cl service.ClientDTO) {
	s.ClientModerationModal = ClientModerationModalState{
		Open:           true,
		Mode:           "ban",
		ClientID:       cl.ID,
		ClientName:     cl.Name,
		BanDurationSec: 3600,
	}
}

// SubmitModerationModal executes kick-from-channel, kick-from-server, or ban.
func (s *AppStore) SubmitModerationModal() {
	m := &s.ClientModerationModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	mode := m.Mode
	cid := m.ClientID
	name := m.ClientName
	reason := strings.TrimSpace(m.Reason)
	dur := m.BanDurationSec
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var err error
		var successMsg string
		switch mode {
		case "kick_channel":
			_, err = s.App.Channel.KickClient(ctx, service.KickClientReq{
				SessionID:        sessID,
				TargetClientID:   cid,
				TargetClientName: name,
				Scope:            "channel",
				Reason:           reason,
			})
			successMsg = fmt.Sprintf("已将 %s 踢出频道", name)
		case "kick_server":
			_, err = s.App.Channel.KickClient(ctx, service.KickClientReq{
				SessionID:        sessID,
				TargetClientID:   cid,
				TargetClientName: name,
				Scope:            "server",
				Reason:           reason,
			})
			successMsg = fmt.Sprintf("已将 %s 踢出服务器", name)
		case "ban":
			_, err = s.App.Channel.BanClient(ctx, service.BanClientReq{
				SessionID:        sessID,
				TargetClientID:   cid,
				TargetClientName: name,
				DurationSec:      dur,
				Reason:           reason,
			})
			successMsg = fmt.Sprintf("已封禁 %s", name)
		default:
			err = fmt.Errorf("unsupported moderation mode: %s", mode)
		}
		s.DispatchUI(func() {
			sameModal := s.ClientModerationModal.Mode == mode && s.ClientModerationModal.ClientID == cid
			if sameModal {
				s.ClientModerationModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.ClientModerationModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.ClientModerationModal = ClientModerationModalState{}
			}
			if !s.IsSessionClosed(sessID) {
				if cur, exists := s.Sessions[sessID]; exists && cur != nil {
					s.AppendActivity(cur, "server", successMsg)
				}
			}
			s.PushToast(ToastNotice{Title: successMsg, Type: "success"})
			s.RefreshChannelTree()
		})
	}()
}

// MoveClientToChannel moves target client into the specified channel.
func (s *AppStore) MoveClientToChannel(clientID uint16, clientName string, targetChannelID uint64, targetChannelName string) {
	if !s.IsConnected() || clientID == 0 || targetChannelID == 0 {
		return
	}
	sess := s.Session()
	if cl, ok := sess.ClientsByID[clientID]; ok {
		if cl.ChannelID == targetChannelID {
			return
		}
		if clientName == "" {
			clientName = cl.Name
		}
	}
	if targetChannelName == "" {
		if ch, ok := sess.ChannelsByID[targetChannelID]; ok {
			targetChannelName = ch.Name
		}
	}
	isOwnChannel := targetChannelID == sess.OwnChannelID
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := s.App.Channel.MoveClient(ctx, service.MoveClientReq{
			SessionID:        sessID,
			TargetClientID:   clientID,
			TargetClientName: clientName,
			ChannelID:        targetChannelID,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			msg := fmt.Sprintf("已将 %s 移动到当前频道", clientName)
			if !isOwnChannel && targetChannelName != "" {
				msg = fmt.Sprintf("已将 %s 移动到「%s」", clientName, targetChannelName)
			} else if !isOwnChannel {
				msg = fmt.Sprintf("已将 %s 移动到目标频道", clientName)
			}
			s.PushToast(ToastNotice{Title: msg, Type: "success"})
			s.RefreshChannelTree()
		})
	}()
}

// MoveClientToOwnChannel moves target client cl directly into our current channel.
func (s *AppStore) MoveClientToOwnChannel(cl service.ClientDTO) {
	if !s.IsConnected() {
		return
	}
	sess := s.Session()
	if sess.OwnChannelID == 0 || cl.ChannelID == sess.OwnChannelID {
		return
	}
	s.MoveClientToChannel(cl.ID, cl.Name, sess.OwnChannelID, "")
}

// OpenMoveClientModal opens the channel selector modal to move cl to another channel.
func (s *AppStore) OpenMoveClientModal(cl service.ClientDTO) {
	sess := s.Session()
	defaultCh := sess.OwnChannelID
	if defaultCh == cl.ChannelID {
		defaultCh = 0
		for _, ch := range sess.OrderedChannels() {
			if ch.ID != cl.ChannelID {
				defaultCh = ch.ID
				break
			}
		}
	}
	s.MoveClientModal = MoveClientModalState{
		Open:            true,
		ClientID:        cl.ID,
		ClientName:      cl.Name,
		TargetChannelID: defaultCh,
	}
}

// SubmitMoveClientModal moves the selected client to the target channel.
func (s *AppStore) SubmitMoveClientModal() {
	m := &s.MoveClientModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	if m.TargetChannelID == 0 {
		m.Error = "请选择目标频道"
		return
	}
	sessID := s.ActiveSessionID
	cid := m.ClientID
	name := m.ClientName
	chID := m.TargetChannelID
	pw := m.Password
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := s.App.Channel.MoveClient(ctx, service.MoveClientReq{
			SessionID:        sessID,
			TargetClientID:   cid,
			TargetClientName: name,
			ChannelID:        chID,
			Password:         pw,
		})
		s.DispatchUI(func() {
			sameModal := s.MoveClientModal.ClientID == cid
			if sameModal {
				s.MoveClientModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.MoveClientModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.MoveClientModal = MoveClientModalState{}
			}
			s.PushToast(ToastNotice{Title: fmt.Sprintf("已移动 %s", name), Type: "success"})
			s.RefreshChannelTree()
		})
	}()
}

// ToggleClientTalkPower grants or revokes channel talk power for cl.
func (s *AppStore) ToggleClientTalkPower(cl service.ClientDTO) {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	grant := !cl.TalkPowerGranted
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := s.App.Channel.SetClientTalkPower(ctx, service.SetClientTalkPowerReq{
			SessionID:        sessID,
			TargetClientID:   cl.ID,
			TargetClientName: cl.Name,
			Granted:          grant,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			msg := fmt.Sprintf("已授予 %s 发言权", cl.Name)
			if !grant {
				msg = fmt.Sprintf("已撤销 %s 的发言权", cl.Name)
			}
			s.PushToast(ToastNotice{Title: msg, Type: "success"})
		})
	}()
}

// OpenCreateChannelModal opens the channel editor modal in create mode (top-level when parent is nil).
func (s *AppStore) OpenCreateChannelModal(parent *service.ChannelDTO) {
	st := ChannelEditorModalState{
		Open:        true,
		ChannelType: "permanent",
		Codec:       "opus_voice",
		Quality:     6,
	}
	if parent != nil {
		st.ParentID = parent.ID
		st.ParentName = parent.Name
	}
	st.SessionID = s.ActiveSessionID
	st.initial = new(st)
	s.ChannelEditorModal = st
}

// OpenEditChannelModal opens the channel editor modal pre-filled with ch properties.
func (s *AppStore) OpenEditChannelModal(ch service.ChannelDTO) {
	chType := ch.ChannelType
	if chType != "permanent" && chType != "semipermanent" && chType != "temporary" {
		chType = "permanent"
	}
	codec := "opus_voice"
	if ch.Codec == "opus_music" {
		codec = "opus_music"
	}
	maxStr := ""
	if ch.MaxClients != "" && ch.MaxClients != "-1" && !strings.EqualFold(ch.MaxClients, "unlimited") {
		maxStr = ch.MaxClients
	}
	desc := ch.Description
	sess := s.Session()
	if sess.ChannelDetail != nil && sess.ChannelDetail.Channel.ID == ch.ID && sess.ChannelDetail.Channel.Description != "" {
		desc = sess.ChannelDetail.Channel.Description
	}
	st := ChannelEditorModalState{
		SessionID:           s.ActiveSessionID,
		ChannelAdvancedForm: channelAdvancedForm(ch),
		Open:                true,
		Editing:             true,
		ChannelID:           ch.ID,
		Name:                ch.Name,
		Topic:               ch.Topic,
		Description:         desc,
		HasPassword:         ch.HasPassword,
		ChannelType:         chType,
		Codec:               codec,
		Quality:             float64(ch.CodecQuality),
		MaxClientsStr:       maxStr,
	}
	st.initial = new(st)
	s.ChannelEditorModal = st
}

// SubmitChannelEditorModal validates and executes channel create or edit.
func (s *AppStore) SubmitChannelEditorModal() {
	m := &s.ChannelEditorModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	if m.SessionID != s.ActiveSessionID {
		m.Error = "服务器已切换，请重新打开频道编辑器"
		return
	}
	req, err := m.channelChanges()
	if err != nil {
		m.Error = err.Error()
		return
	}
	sessID, initial := m.SessionID, m.initial
	editing, name := m.Editing, strings.TrimSpace(m.Name)
	submitted := *m
	submitted.initial = nil
	submitted.Submitting = false
	submitted.Error = ""
	create := m.createRequest(req)
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var err error
		var successMsg string
		if editing {
			_, err = s.App.Channel.EditChannel(ctx, req)
			successMsg = fmt.Sprintf("已更新频道「%s」", name)
		} else {
			_, err = s.App.Channel.CreateChannel(ctx, create)
			successMsg = fmt.Sprintf("已创建频道「%s」", name)
		}
		s.DispatchUI(func() {
			sameModal := s.ChannelEditorModal.initial == initial && s.ChannelEditorModal.Open
			if sameModal {
				s.ChannelEditorModal.Submitting = false
			}
			if err != nil && !errors.Is(err, service.ErrChannelPartiallyUpdated) {
				if sameModal {
					s.ChannelEditorModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				if editing && err == nil {
					s.ChannelEditorModal.Error = ""
					submitted.Name = name
					if strings.TrimSpace(s.ChannelEditorModal.Name) == name {
						s.ChannelEditorModal.Name = name
					}
					if req.Password != nil {
						hasPW := *req.Password != ""
						submitted.HasPassword = hasPW
						submitted.Password = ""
						submitted.ClearPassword = false
						s.ChannelEditorModal.HasPassword = hasPW
						if s.ChannelEditorModal.Password == *req.Password {
							s.ChannelEditorModal.Password = ""
						}
						if !hasPW && s.ChannelEditorModal.ClearPassword {
							s.ChannelEditorModal.ClearPassword = false
						}
					}
					s.ChannelEditorModal.initial = &submitted
					if !s.ChannelEditorModal.HasUnsavedChanges() {
						s.MarkFormSaved(FormKeyChannelEditor)
					}
				} else if editing {
					// Partial update: keep modal open and preserve dirty state so user can review/retry.
					s.ChannelEditorModal.Error = "部分设置已保存，图标或订阅权限未全部保存：" + theme.FriendlyError(err)
				} else {
					// CreateChannel does not return the new channel ID; close after creation.
					s.ChannelEditorModal = ChannelEditorModalState{}
					s.ClearFormSaved(FormKeyChannelEditor)
				}
			}
			if !s.IsSessionClosed(sessID) {
				if cur, exists := s.Sessions[sessID]; exists && cur != nil {
					s.AppendActivity(cur, "channel", successMsg)
				}
			}
			if err != nil {
				s.PushToast(ToastNotice{Title: successMsg, Description: "图标或订阅权限未全部保存。" + theme.FriendlyError(err), Type: "warning"})
			} else {
				s.PushToast(ToastNotice{Title: successMsg, Type: "success"})
			}
			if s.ActiveSessionID == sessID {
				s.RefreshChannelTree()
			}
		})
	}()
}

// OpenDeleteChannelModal opens the delete confirmation modal for ch.
func (s *AppStore) OpenDeleteChannelModal(ch service.ChannelDTO) {
	s.ChannelDeleteModal = ChannelDeleteModalState{
		Open:        true,
		ChannelID:   ch.ID,
		ChannelName: ch.Name,
	}
}

// SubmitDeleteChannelModal deletes the selected channel.
func (s *AppStore) SubmitDeleteChannelModal() {
	m := &s.ChannelDeleteModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	chID := m.ChannelID
	chName := m.ChannelName
	force := m.Force
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Channel.DeleteChannel(ctx, service.DeleteChannelReq{
			SessionID:   sessID,
			ChannelID:   chID,
			ChannelName: chName,
			Force:       force,
		})
		s.DispatchUI(func() {
			sameModal := s.ChannelDeleteModal.ChannelID == chID
			if sameModal {
				s.ChannelDeleteModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.ChannelDeleteModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.ChannelDeleteModal = ChannelDeleteModalState{}
			}
			msg := fmt.Sprintf("已删除频道「%s」", chName)
			if !s.IsSessionClosed(sessID) {
				if cur, exists := s.Sessions[sessID]; exists && cur != nil {
					s.AppendActivity(cur, "channel", msg)
				}
			}
			s.PushToast(ToastNotice{Title: msg, Type: "success"})
			s.RefreshChannelTree()
		})
	}()
}

// MoveChannel moves channelID under parentID immediately after orderID (0 places it first).
func (s *AppStore) MoveChannel(channelID uint64, channelName string, parentID, orderID uint64) {
	if !s.IsConnected() || channelID == 0 {
		return
	}
	sessID := s.ActiveSessionID
	if channelName == "" {
		if ch, ok := s.Session().ChannelsByID[channelID]; ok {
			channelName = ch.Name
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Channel.MoveChannel(ctx, service.MoveChannelReq{
			SessionID: sessID,
			ChannelID: channelID,
			ParentID:  parentID,
			OrderID:   orderID,
		})
		s.DispatchUI(func() {
			if err != nil {
				if s.ActiveSessionID == sessID {
					s.PushErrorToast(err)
				}
				return
			}
			msg := fmt.Sprintf("已移动频道「%s」", channelName)
			if s.ActiveSessionID == sessID {
				s.PushToast(ToastNotice{Title: msg, Type: "success"})
				s.RefreshChannelTree()
			}
		})
	}()
}

// MoveChannelStep nudges ch up (delta < 0) or down (delta > 0) among its current siblings.
func (s *AppStore) MoveChannelStep(ch service.ChannelDTO, delta int) {
	if !s.IsConnected() || delta == 0 {
		return
	}
	sess := s.Session()
	parentID, upOrderID, downOrderID, canUp, canDown := sess.ChannelMoveNeighbors(ch.ID)
	switch {
	case delta < 0 && canUp:
		s.MoveChannel(ch.ID, ch.Name, parentID, upOrderID)
	case delta > 0 && canDown:
		s.MoveChannel(ch.ID, ch.Name, parentID, downOrderID)
	}
}

// OpenMoveChannelModal opens the reparent/reorder dialog for ch.
func (s *AppStore) OpenMoveChannelModal(ch service.ChannelDTO) {
	sess := s.Session()
	siblings := sess.ChannelSiblings(ch.ParentID)
	var curOrder uint64
	for i, sib := range siblings {
		if sib.ID == ch.ID {
			if i > 0 {
				curOrder = siblings[i-1].ID
			}
			break
		}
	}
	s.MoveChannelModal = MoveChannelModalState{
		Open:        true,
		ChannelID:   ch.ID,
		ChannelName: ch.Name,
		ParentID:    ch.ParentID,
		OrderID:     curOrder,
	}
}

// SubmitMoveChannelModal submits the selected parent and sibling order via channelmove.
func (s *AppStore) SubmitMoveChannelModal() {
	m := &s.MoveChannelModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	chID := m.ChannelID
	chName := m.ChannelName
	parentID := m.ParentID
	orderID := m.OrderID
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Channel.MoveChannel(ctx, service.MoveChannelReq{
			SessionID: sessID,
			ChannelID: chID,
			ParentID:  parentID,
			OrderID:   orderID,
		})
		s.DispatchUI(func() {
			sameModal := s.MoveChannelModal.ChannelID == chID
			if sameModal {
				s.MoveChannelModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.MoveChannelModal.Error = theme.FriendlyError(err)
				} else if s.ActiveSessionID == sessID {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.MoveChannelModal = MoveChannelModalState{}
			}
			msg := fmt.Sprintf("已移动频道「%s」", chName)
			if s.ActiveSessionID == sessID {
				s.PushToast(ToastNotice{Title: msg, Type: "success"})
				s.RefreshChannelTree()
			}
		})
	}()
}

// SendPoke sends a poke alert to clientID.
func (s *AppStore) SendPoke(clientID uint16, clientName, message string) {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := s.App.Chat.PokeClient(ctx, service.PokeClientReq{
			SessionID:        sessID,
			TargetClientID:   clientID,
			TargetClientName: clientName,
			Message:          strings.TrimSpace(message),
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.PushToast(ToastNotice{Title: fmt.Sprintf("已戳一下 %s", clientName), Type: "success"})
		})
	}()
}

// --- Voice, Audio Device & Mic Test Actions ---

// RefreshVoiceStatus refreshes voice status snapshot.
func (s *AppStore) RefreshVoiceStatus() {
	sessID := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.GetStatus(context.Background(), service.GetVoiceStatusReq{SessionID: sessID})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			s.Voice = vs
			s.notifyTrayDirty()
		})
	}()
}

// RefreshDevices enumerates capture & playback audio devices.
func (s *AppStore) RefreshDevices() {
	sessID := s.ActiveSessionID
	go func() {
		resp, err := s.App.AudioDevice.ListDevices(context.Background(), service.ListAudioDevicesReq{SessionID: sessID})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			s.CaptureDevices = resp.CaptureDevices
			s.PlaybackDevices = resp.PlaybackDevices
		})
	}()
}

// ToggleInputMute toggles microphone mute.
func (s *AppStore) ToggleInputMute() {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		vs, err := s.App.Voice.SetInputMuted(ctx, service.SetMuteReq{SessionID: sessID})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			if vs.InputMuted {
				s.PlayCue(sounds.CueMicMuted)
			} else {
				s.PlayCue(sounds.CueMicActivated)
			}
			s.notifyTrayDirty()
		})
	}()
}

// ToggleOutputMute toggles headphone/speaker deafen.
func (s *AppStore) ToggleOutputMute() {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		vs, err := s.App.Voice.SetOutputMuted(ctx, service.SetMuteReq{SessionID: sessID})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			if vs.OutputMuted {
				s.PlayCueAlways(sounds.CueSoundMuted)
			} else {
				s.PlayCueAlways(sounds.CueSoundResumed)
			}
			s.notifyTrayDirty()
		})
	}()
}

// SetInputDevice selects the active microphone (works offline and online).
func (s *AppStore) SetInputDevice(deviceID string) {
	sessID := s.ActiveSessionID
	s.Settings.Audio.InputDevice = deviceID
	go func() {
		_, err := s.App.AudioDevice.SetInputDevice(context.Background(), service.SetAudioDeviceReq{
			SessionID: sessID,
			DeviceID:  deviceID,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.RefreshVoiceStatus()
		})
	}()
}

// SetOutputDevice selects the active speaker/headphone (works offline and online).
func (s *AppStore) SetOutputDevice(deviceID string) {
	sessID := s.ActiveSessionID
	s.Settings.Audio.OutputDevice = deviceID
	go func() {
		_, err := s.App.AudioDevice.SetOutputDevice(context.Background(), service.SetAudioDeviceReq{
			SessionID: sessID,
			DeviceID:  deviceID,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.RefreshVoiceStatus()
		})
	}()
}

// SetCaptureAndVADMode switches among the 4 user-facing microphone activation modes.
func (s *AppStore) SetCaptureAndVADMode(captureMode, vadMode string) {
	s.Voice.CaptureMode = captureMode
	s.Settings.Audio.CaptureMode = captureMode
	if vadMode != "" {
		s.Voice.VADMode = vadMode
		s.Settings.Audio.VADMode = vadMode
	}
	sessID := s.ActiveSessionID
	go func() {
		ctx := context.Background()
		vs, err := s.App.Voice.SetCaptureMode(ctx, service.SetCaptureModeReq{
			SessionID: sessID,
			Mode:      captureMode,
		})
		if err == nil && vadMode != "" {
			vs, err = s.App.Voice.SetVAD(ctx, service.SetVADReq{
				SessionID: sessID,
				Mode:      vadMode,
			})
		}
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			s.notifyHotkeysDirty()
		})
	}()
}

// SetVADParams updates auto sensitivity, manual threshold, or hangover ms with debouncing.
func (s *AppStore) SetVADParams(sensitivity *float64, thresholdDB *float64, hangoverMs *int) {
	if sensitivity != nil {
		s.Voice.VADSensitivity = *sensitivity
		s.Settings.Audio.VADSensitivity = *sensitivity
	}
	if thresholdDB != nil {
		s.Voice.VADThresholdDB = *thresholdDB
		s.Settings.Audio.VADThresholdDB = *thresholdDB
	}
	if hangoverMs != nil {
		s.Voice.VADHangoverMs = *hangoverMs
		s.Settings.Audio.VADHangoverMs = *hangoverMs
	}
	sessID := s.ActiveSessionID
	req := service.SetVADReq{
		SessionID:   sessID,
		Mode:        s.Voice.VADMode,
		Sensitivity: sensitivity,
		ThresholdDB: thresholdDB,
		HangoverMs:  hangoverMs,
	}
	s.debounce("vad", 60*time.Millisecond, func() {
		vs, err := s.App.Voice.SetVAD(context.Background(), req)
		if err == nil {
			s.DispatchUI(func() { s.Voice = vs })
		}
	})
}

// SetNoiseSuppression updates the smart noise suppression tier.
func (s *AppStore) SetNoiseSuppression(level string) {
	s.Voice.NoiseSuppression = level
	s.Settings.Audio.NoiseSuppression = level
	sessID := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.SetNoiseSuppression(context.Background(), service.SetNoiseSuppressionReq{
			SessionID: sessID,
			Level:     level,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
		})
	}()
}

// SetInputGain updates microphone input gain [-24, +24] dB with debouncing.
func (s *AppStore) SetInputGain(gainDB float64) {
	gainDB = math.Round(gainDB*2) / 2
	s.Voice.InputGainDB = gainDB
	s.Settings.Audio.InputGainDB = gainDB
	sessID := s.ActiveSessionID
	s.debounce("input_gain", 60*time.Millisecond, func() {
		vs, err := s.App.Voice.SetInputGain(context.Background(), service.SetInputGainReq{
			SessionID: sessID,
			GainDB:    gainDB,
		})
		if err == nil {
			s.DispatchUI(func() { s.Voice = vs })
		}
	})
}

// SetEchoCancellation waits for the settings write before updating the switch.
// Keep concurrent device, mute and volume updates intact.
func (s *AppStore) SetEchoCancellation(enabled bool) {
	if !s.Voice.EchoCancellationSupported || s.EchoCancellationSaving {
		return
	}
	s.EchoCancellationSaving = true
	id := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.SetEchoCancellation(context.Background(), service.SetEchoCancellationReq{
			SessionID: id,
			Enabled:   &enabled,
		})
		s.DispatchUI(func() {
			s.EchoCancellationSaving = false
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Settings.Audio.EchoCancellation = vs.EchoCancellation
			if id == s.ActiveSessionID {
				s.Voice.EchoCancellation = vs.EchoCancellation
			} else {
				s.RefreshVoiceStatus()
			}
		})
	}()
}

// SetSpeechDSP toggles automatic volume leveling.
func (s *AppStore) SetSpeechDSP(enabled bool) {
	s.Voice.SpeechDSPEnabled = enabled
	s.Settings.Audio.SpeechDSPEnabled = enabled
	sessID := s.ActiveSessionID
	go func() {
		e := enabled
		vs, err := s.App.Voice.SetSpeechDSP(context.Background(), service.SetSpeechDSPReq{
			SessionID: sessID,
			Enabled:   &e,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
		})
	}()
}

// SetMasterVolume updates overall playback volume [0.0, 4.0] with debouncing.
func (s *AppStore) SetMasterVolume(vol float64) {
	if vol < 0 {
		vol = 0
	}
	if vol > 4 {
		vol = 4
	}
	s.Voice.MasterVolume = vol
	s.Settings.Audio.MasterVolume = vol
	sessID := s.ActiveSessionID
	s.debounce("master_vol", 60*time.Millisecond, func() {
		vs, err := s.App.Voice.SetMasterVolume(context.Background(), service.SetMasterVolumeReq{
			SessionID: sessID,
			Volume:    vol,
		})
		if err == nil {
			s.DispatchUI(func() { s.Voice = vs })
		}
	})
}

// SetUserVolume updates per-user volume [0.0, 4.0] with 80ms debounce.
func (s *AppStore) SetUserVolume(cl service.ClientDTO, vol float64) {
	if vol < 0 {
		vol = 0
	}
	if vol > 4 {
		vol = 4
	}
	if s.Settings.Audio.UserVolumes == nil {
		s.Settings.Audio.UserVolumes = make(map[string]float64)
	}
	if cl.UID != "" {
		s.Settings.Audio.UserVolumes[cl.UID] = vol
	}
	sessID := s.ActiveSessionID
	s.debounce("uvol:"+cl.UID, 80*time.Millisecond, func() {
		_, _ = s.App.Voice.SetUserVolume(context.Background(), service.SetUserVolumeReq{
			SessionID:  sessID,
			ClientID:   cl.ID,
			ClientName: cl.Name,
			UID:        cl.UID,
			Volume:     vol,
		})
	})
}

// ResetUserVolume restores a user's playback volume to 100%.
func (s *AppStore) ResetUserVolume(cl service.ClientDTO) {
	if cl.UID != "" && s.Settings.Audio.UserVolumes != nil {
		delete(s.Settings.Audio.UserVolumes, cl.UID)
	}
	sessID := s.ActiveSessionID
	go func() {
		_, _ = s.App.Voice.DeleteUserVolume(context.Background(), service.DeleteUserVolumeReq{
			SessionID:  sessID,
			ClientID:   cl.ID,
			ClientName: cl.Name,
			UID:        cl.UID,
		})
	}()
}

// Queue transitions in UI order without waiting for the network on the UI thread.
// A delayed press must never overtake a quick release and leave the mic open.
func (s *AppStore) queueHoldChange(apply func()) {
	previous := s.holdDone
	done := make(chan struct{})
	s.holdDone = done
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		apply()
	}()
}

// SetPTT forwards push-to-talk key state immediately.
func (s *AppStore) SetPTT(active bool) {
	s.FocusedPTT = false
	changed := s.PTTPressed != active
	s.PTTPressed = active
	if !s.IsConnected() {
		return
	}
	if changed && s.Voice.CaptureMode == service.CaptureModePTT && !s.Voice.InputMuted {
		if active {
			s.PlayCue(sounds.CueMicClickOn)
		} else {
			s.PlayCue(sounds.CueMicClickOff)
		}
	}
	sessID := s.ActiveSessionID
	s.queueHoldChange(func() {
		_, _ = s.App.Voice.SetPTT(context.Background(), service.SetPTTReq{
			SessionID: sessID,
			Active:    active,
		})
	})
}

// SetWhisperActive forwards whisper hold key state immediately.
func (s *AppStore) SetWhisperActive(active bool) {
	s.FocusedWhisper = false
	changed := s.WhisperPressed != active
	s.WhisperPressed = active
	if !s.IsConnected() {
		return
	}
	if changed && !s.Voice.InputMuted {
		if active {
			s.PlayCue(sounds.CueMicClickOn)
		} else {
			s.PlayCue(sounds.CueMicClickOff)
		}
	}
	sessID := s.ActiveSessionID
	s.queueHoldChange(func() {
		_, _ = s.App.Voice.SetWhisperActive(context.Background(), service.SetWhisperActiveReq{
			SessionID: sessID,
			Active:    active,
		})
	})
}

// QuickSetWhisperClient sets a single client as direct whisper target.
func (s *AppStore) QuickSetWhisperClient(cl service.ClientDTO) {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.SetWhisperTarget(context.Background(), service.SetWhisperTargetReq{
			SessionID: sessID,
			Target: service.WhisperTargetDTO{
				GroupMode: false,
				ClientIDs: []uint16{cl.ID},
			},
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			s.PushToast(ToastNotice{Title: "已将 " + cl.Name + " 设为悄悄话对象", Type: "info"})
		})
	}()
}

// QuickSetWhisperChannel sets a single channel as direct whisper target.
func (s *AppStore) QuickSetWhisperChannel(ch service.ChannelDTO) {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.SetWhisperTarget(context.Background(), service.SetWhisperTargetReq{
			SessionID: sessID,
			Target: service.WhisperTargetDTO{
				GroupMode:  false,
				ChannelIDs: []uint64{ch.ID},
			},
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			s.PushToast(ToastNotice{Title: "已将频道「" + ch.Name + "」设为悄悄话对象", Type: "info"})
		})
	}()
}

// SubmitWhisperModal applies the configured direct or group whisper target.
func (s *AppStore) SubmitWhisperModal() {
	if !s.IsConnected() {
		s.WhisperModal.Error = "请先连接到服务器后再设置悄悄话对象"
		return
	}
	var target service.WhisperTargetDTO
	if s.WhisperModal.GroupMode {
		target = service.WhisperTargetDTO{
			GroupMode:   true,
			GroupType:   s.WhisperModal.GroupType,
			GroupTarget: s.WhisperModal.GroupTarget,
			TargetID:    s.WhisperModal.TargetGroupID,
		}
	} else {
		var cids []uint16
		for cid, on := range s.WhisperModal.SelectedClients {
			if on {
				cids = append(cids, cid)
			}
		}
		var chids []uint64
		for chid, on := range s.WhisperModal.SelectedChans {
			if on {
				chids = append(chids, chid)
			}
		}
		if len(cids) == 0 && len(chids) == 0 {
			s.WhisperModal.Error = "请至少选择一个成员或频道"
			return
		}
		slices.Sort(cids)
		slices.Sort(chids)
		target = service.WhisperTargetDTO{
			GroupMode:  false,
			ClientIDs:  cids,
			ChannelIDs: chids,
		}
	}
	s.WhisperModal.Error = ""
	s.WhisperModal.Open = false
	sessID := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.SetWhisperTarget(context.Background(), service.SetWhisperTargetReq{
			SessionID: sessID,
			Target:    target,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			s.PushToast(ToastNotice{Title: "已更新悄悄话对象", Type: "success"})
		})
	}()
}

// ClearWhisper clears active whisper target configuration.
func (s *AppStore) ClearWhisper() {
	if !s.IsConnected() {
		s.Voice.WhisperTarget = nil
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		vs, err := s.App.Voice.ClearWhisper(context.Background(), service.ClearWhisperReq{SessionID: sessID})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Voice = vs
			s.PushToast(ToastNotice{Title: "已清除悄悄话对象", Type: "info"})
		})
	}()
}

// StartMicTest starts the offline microphone test (or informs user if active call is already metering).
func (s *AppStore) StartMicTest() {
	loopback := s.MicTestLoopback
	sessID := s.ActiveSessionID
	go func() {
		st, err := s.App.AudioDevice.StartMicTest(context.Background(), service.StartMicTestReq{
			SessionID: sessID,
			Loopback:  loopback,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.MicTest = st
			if st.UsingActiveSession {
				s.PushToast(ToastNotice{Title: "当前正在通话中，音量条已实时显示", Type: "info"})
			}
		})
	}()
}

// StopMicTest stops the offline microphone test and releases the audio device.
func (s *AppStore) StopMicTest() {
	go func() {
		st, _ := s.App.AudioDevice.StopMicTest(context.Background(), service.StopMicTestReq{})
		s.DispatchUI(func() {
			s.MicTest = st
			zero := service.AudioLevelDTO{RMSDB: -120, PeakDB: -120, NoiseFloorDB: s.Voice.NoiseFloorDB, DynamicThresholdDB: s.Voice.DynamicThresholdDB}
			if !s.IsConnected() {
				s.SetAudioLevel(zero)
			}
		})
	}()
}

// ToggleMicTestLoopback switches self-monitoring on/off (restarting offline mic test if active).
func (s *AppStore) ToggleMicTestLoopback(enabled bool) {
	s.MicTestLoopback = enabled
	if s.MicTest.Running {
		s.StartMicTest()
	}
}

// --- Bookmark Actions ---

// RefreshBookmarks reloads saved bookmarks from storage.
func (s *AppStore) RefreshBookmarks() {
	s.bookmarkRefreshID++
	refreshID := s.bookmarkRefreshID
	go func() {
		resp, err := s.App.Bookmark.List(context.Background(), service.ListBookmarksReq{})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			if refreshID != s.bookmarkRefreshID {
				return
			}
			s.Bookmarks = resp.Bookmarks
			s.notifyTrayDirty()
		})
	}()
}

// OpenNewBookmarkModal opens the modal for creating a new bookmark.
func (s *AppStore) OpenNewBookmarkModal() {
	defaultID := ""
	for _, id := range s.Identities {
		if id.IsDefault {
			defaultID = id.ID
			break
		}
	}
	s.BookmarkModal = BookmarkModalState{
		Open:             true,
		IdentityID:       defaultID,
		AutoSubscribeAll: true,
	}
}

// OpenEditBookmarkModal opens the modal prefilled with bookmark bm (passwords stay empty unless replaced).
func (s *AppStore) OpenEditBookmarkModal(bm service.BookmarkDTO) {
	s.BookmarkModal = BookmarkModalState{
		Open:               true,
		EditingID:          bm.ID,
		Name:               bm.Name,
		Address:            bm.Address,
		Nickname:           bm.Nickname,
		IdentityID:         bm.IdentityID,
		HasServerPassword:  bm.HasServerPassword,
		DefaultChannel:     bm.DefaultChannel,
		HasChannelPassword: bm.HasChannelPassword,
		HasDefaultToken:    bm.HasDefaultToken,
		AutoSubscribeAll:   bm.AutoSubscribeAll,
		Notes:              bm.Notes,
	}
}

// SubmitBookmarkModal saves a created or updated bookmark.
func (s *AppStore) SubmitBookmarkModal() {
	name := strings.TrimSpace(s.BookmarkModal.Name)
	addr := strings.TrimSpace(s.BookmarkModal.Address)
	if name == "" || addr == "" {
		s.BookmarkModal.Error = "请填写名称与服务器地址"
		return
	}
	host, port := splitHostPort(addr)
	autoSub := s.BookmarkModal.AutoSubscribeAll
	editingID := s.BookmarkModal.EditingID
	m := s.BookmarkModal
	nick := strings.TrimSpace(m.Nickname)
	ch := strings.TrimSpace(m.DefaultChannel)
	notes := strings.TrimSpace(m.Notes)
	idRef := m.IdentityID
	tokTrim := strings.TrimSpace(m.DefaultToken)
	token, started := s.BeginFormSubmit(FormKeyBookmark)
	if !started {
		return
	}
	s.BookmarkModal.Error = ""

	go func() {
		ctx := context.Background()
		var saved service.BookmarkDTO
		var err error
		if editingID == "" {
			saved, err = s.App.Bookmark.Create(ctx, service.CreateBookmarkReq{
				Name:             name,
				Host:             host,
				Port:             port,
				ServerPassword:   m.ServerPassword,
				DefaultChannel:   ch,
				ChannelPassword:  m.ChannelPassword,
				IdentityIDOrName: idRef,
				Nickname:         nick,
				DefaultToken:     tokTrim,
				AutoSubscribeAll: &autoSub,
				Notes:            notes,
			})
		} else {
			req := service.UpdateBookmarkReq{
				IDOrName:         editingID,
				Name:             &name,
				Host:             &host,
				Port:             &port,
				DefaultChannel:   &ch,
				IdentityIDOrName: &idRef,
				Nickname:         &nick,
				AutoSubscribeAll: &autoSub,
				Notes:            &notes,
			}
			// Blank secret inputs keep existing encrypted secrets unchanged.
			if m.ServerPassword != "" {
				pw := m.ServerPassword
				req.ServerPassword = &pw
			}
			if m.ChannelPassword != "" {
				cpw := m.ChannelPassword
				req.ChannelPassword = &cpw
			}
			if tokTrim != "" {
				tok := tokTrim
				req.DefaultToken = &tok
			}
			saved, err = s.App.Bookmark.Update(ctx, req)
		}
		s.DispatchUI(func() {
			matched := s.FinishFormSubmit(FormKeyBookmark, token)
			sameModal := matched && s.BookmarkModal.Open && s.BookmarkModal.EditingID == editingID
			if err != nil {
				if sameModal {
					s.BookmarkModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.BookmarkModal.Error = ""
				s.BookmarkModal.EditingID = saved.ID
				s.BookmarkModal.HasServerPassword = saved.HasServerPassword
				s.BookmarkModal.HasChannelPassword = saved.HasChannelPassword
				s.BookmarkModal.HasDefaultToken = saved.HasDefaultToken
				if strings.TrimSpace(s.BookmarkModal.Name) == name {
					s.BookmarkModal.Name = name
				}
				if strings.TrimSpace(s.BookmarkModal.Address) == addr {
					s.BookmarkModal.Address = addr
				}
				if strings.TrimSpace(s.BookmarkModal.Nickname) == nick {
					s.BookmarkModal.Nickname = nick
				}
				if strings.TrimSpace(s.BookmarkModal.DefaultChannel) == ch {
					s.BookmarkModal.DefaultChannel = ch
				}
				if strings.TrimSpace(s.BookmarkModal.Notes) == notes {
					s.BookmarkModal.Notes = notes
				}
				if s.BookmarkModal.ServerPassword == m.ServerPassword {
					s.BookmarkModal.ServerPassword = ""
				}
				if s.BookmarkModal.ChannelPassword == m.ChannelPassword {
					s.BookmarkModal.ChannelPassword = ""
				}
				if strings.TrimSpace(s.BookmarkModal.DefaultToken) == tokTrim {
					s.BookmarkModal.DefaultToken = ""
				}
				s.MarkFormSavedWithSnapshot(FormKeyBookmark, BookmarkFormSnapshot{
					EditingID:        saved.ID,
					Name:             name,
					Address:          addr,
					Nickname:         nick,
					IdentityID:       idRef,
					DefaultChannel:   ch,
					AutoSubscribeAll: autoSub,
					Notes:            notes,
				})
			}
			s.PushToast(ToastNotice{Title: "书签已保存", Type: "success"})
			s.RefreshBookmarks()
		})
	}()
}

// DeleteBookmark removes a bookmark by ID.
func (s *AppStore) DeleteBookmark(id string) {
	go func() {
		_, err := s.App.Bookmark.Delete(context.Background(), service.DeleteBookmarkReq{IDOrName: id, ExactID: true})
		s.DispatchUI(func() {
			if err != nil && service.CodeOf(err) != service.ErrCodeNotFound {
				s.PushErrorToast(err)
				return
			}
			s.Bookmarks = slices.DeleteFunc(s.Bookmarks, func(bm service.BookmarkDTO) bool {
				return bm.ID == id
			})
			for _, sess := range s.Sessions {
				if sess == nil || sess.BookmarkID != id {
					continue
				}
				sess.BookmarkID, sess.BookmarkName = "", ""
				if sess.ConnectReq != nil && sess.ConnectReq.BookmarkIDOrName != "" {
					req := *sess.ConnectReq
					req.BookmarkIDOrName = ""
					if req.Address == "" {
						req.Address = sess.Address
					}
					sess.ConnectReq = &req
				}
			}
			s.PushToast(ToastNotice{Title: "书签已删除", Type: "info"})
			s.RefreshBookmarks()
		})
	}()
}

func normalizeHostPort(raw string, defaultPort uint16) (string, uint16) {
	if defaultPort == 0 {
		defaultPort = 9987
	}
	s := strings.TrimSpace(raw)
	host, port := s, defaultPort
	if h, p, err := net.SplitHostPort(s); err == nil {
		host = h
		if portNum, perr := strconv.ParseUint(p, 10, 16); perr == nil && portNum > 0 {
			port = uint16(portNum)
		}
	}
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	host = strings.TrimSuffix(host, ".")
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	return host, port
}

func (s *AppStore) bookmarkMatchesSession(sess *SessionState, bm service.BookmarkDTO) bool {
	if sess == nil {
		return false
	}
	if sess.Server.UID != "" && bm.ServerUID != "" {
		return sess.Server.UID == bm.ServerUID
	}
	sessHost, sessPort := normalizeHostPort(sess.Address, 9987)
	if sessHost == "" {
		return sess.BookmarkID != "" && bm.ID == sess.BookmarkID
	}
	bmHost, bmPort := normalizeHostPort(bm.Host, bm.Port)
	return strings.EqualFold(bmHost, sessHost) && bmPort == sessPort
}

// A filled star means at least one matching server. Only an explicit
// matching ID or an unambiguous quick connection selects a profile.
func (s *AppStore) currentServerBookmark() (id string, found bool) {
	if !s.IsConnected() {
		return "", false
	}
	sess := s.Session()
	for _, bm := range s.Bookmarks {
		if !s.bookmarkMatchesSession(sess, bm) {
			continue
		}
		if sess.BookmarkID != "" {
			if bm.ID == sess.BookmarkID {
				return bm.ID, true
			}
			found = true
			continue
		}
		if found {
			return "", true
		}
		id, found = bm.ID, true
	}
	return id, found
}

// IsBookmarkCurrent marks only the selected profile, keeping the other
// channels and identities on this server available to connect.
func (s *AppStore) IsBookmarkCurrent(bm service.BookmarkDTO) bool {
	if !s.IsConnected() || !s.bookmarkMatchesSession(s.Session(), bm) {
		return false
	}
	if id := s.Session().BookmarkID; id != "" {
		return bm.ID == id
	}
	id, _ := s.currentServerBookmark()
	return id != "" && bm.ID == id
}

// IsCurrentServerBookmarked reports whether the active connected server matches a saved bookmark.
func (s *AppStore) IsCurrentServerBookmarked() bool {
	_, found := s.currentServerBookmark()
	return found
}

// ToggleCurrentServerBookmark adds the active server or removes at most one profile.
func (s *AppStore) ToggleCurrentServerBookmark() {
	if !s.IsConnected() {
		return
	}
	id, found := s.currentServerBookmark()
	switch {
	case !found:
		s.SaveCurrentServerAsBookmark()
	case id == "":
		s.PushToast(ToastNotice{Title: "请在「服务器书签」中选择要删除的书签", Type: "info"})
	default:
		s.DeleteBookmark(id)
	}
}

// SaveCurrentServerAsBookmark saves the active connected server into bookmarks.
func (s *AppStore) SaveCurrentServerAsBookmark() {
	if !s.IsConnected() || s.bookmarkSaving {
		return
	}
	sess := s.Session()
	if s.IsCurrentServerBookmarked() {
		s.PushToast(ToastNotice{Title: "当前服务器已在书签中", Type: "info"})
		return
	}
	baseName := strings.TrimSpace(sess.Server.Name)
	if baseName == "" {
		baseName = "收藏服务器"
	}
	address := sess.Address
	name := s.uniqueBookmarkName(baseName, address)
	sessID := s.ActiveSessionID
	s.bookmarkSaving = true
	go func() {
		saved, err := s.App.Bookmark.SaveCurrentSession(context.Background(), service.SaveCurrentSessionBookmarkReq{
			SessionID: sessID,
			Name:      name,
		})
		if service.CodeOf(err) == service.ErrCodeAlreadyExists {
			// Retry once with an explicit host/port suffix if a concurrent/stale list caused a name collision.
			host, port := normalizeHostPort(address, 9987)
			if host != "" {
				alt := fmt.Sprintf("%s (%s)", baseName, net.JoinHostPort(host, strconv.Itoa(int(port))))
				if !strings.EqualFold(alt, name) {
					saved, err = s.App.Bookmark.SaveCurrentSession(context.Background(), service.SaveCurrentSessionBookmarkReq{
						SessionID: sessID,
						Name:      alt,
					})
				}
			}
		}
		s.DispatchUI(func() {
			s.bookmarkSaving = false
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			if !slices.ContainsFunc(s.Bookmarks, func(bm service.BookmarkDTO) bool { return bm.ID == saved.ID }) {
				s.Bookmarks = append(s.Bookmarks, saved)
			}
			if cur := s.Sessions[sessID]; cur != nil && s.bookmarkMatchesSession(cur, saved) {
				cur.BookmarkID = saved.ID
				cur.BookmarkName = saved.Name
			}
			s.PushToast(ToastNotice{Title: "已收藏当前服务器", Type: "success"})
			s.RefreshBookmarks()
		})
	}()
}

func (s *AppStore) uniqueBookmarkName(baseName, addr string) string {
	exists := func(candidate string) bool {
		for _, bm := range s.Bookmarks {
			if strings.EqualFold(strings.TrimSpace(bm.Name), candidate) {
				return true
			}
		}
		return false
	}
	if !exists(baseName) {
		return baseName
	}
	host, port := normalizeHostPort(addr, 9987)
	if host != "" {
		withAddr := fmt.Sprintf("%s (%s)", baseName, net.JoinHostPort(host, strconv.Itoa(int(port))))
		if !exists(withAddr) {
			return withAddr
		}
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s (%d)", baseName, i)
		if !exists(candidate) {
			return candidate
		}
	}
}

// --- Identity Actions ---

// RefreshIdentities reloads stored identities from local storage.
func (s *AppStore) RefreshIdentities() {
	go func() {
		resp, err := s.App.Identity.List(context.Background(), service.ListIdentitiesReq{})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			s.Identities = resp.Identities
			if len(s.Identities) == 0 {
				s.SelectedIdentityID = ""
				return
			}
			found := false
			for _, id := range s.Identities {
				if id.ID == s.SelectedIdentityID {
					found = true
					break
				}
			}
			if !found {
				s.SelectIdentity(s.Identities[0].ID)
			}
		})
	}()
}

// SubmitCreateIdentity creates a new local identity asynchronously.
func (s *AppStore) SubmitCreateIdentity() {
	if s.IdentityCreateModal.Creating {
		return
	}
	name := strings.TrimSpace(s.IdentityCreateModal.Name)
	nick := strings.TrimSpace(s.IdentityCreateModal.DefaultNickname)
	lvl := int(math.Round(s.IdentityCreateModal.MinLevel))
	if lvl < 8 {
		lvl = 8
	}
	setDef := s.IdentityCreateModal.SetDefault
	s.IdentityCreateModal.Creating = true
	s.IdentityCreateModal.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		created, err := s.App.Identity.Create(ctx, service.CreateIdentityReq{
			Name:             name,
			DefaultNickname:  nick,
			MinSecurityLevel: lvl,
			SetDefault:       setDef,
		})
		s.DispatchUI(func() {
			s.IdentityCreateModal.Creating = false
			if err != nil {
				s.IdentityCreateModal.Error = theme.FriendlyError(err)
				return
			}
			s.IdentityCreateModal.Open = false
			s.PushToast(ToastNotice{Title: "已新建身份「" + created.Name + "」", Type: "success"})
			s.SelectedIdentityID = created.ID
			s.RefreshIdentities()
		})
	}()
}

// SaveSelectedIdentity persists edits to the selected identity's name and default nickname.
func (s *AppStore) SaveSelectedIdentity() {
	if s.SelectedIdentityID == "" {
		return
	}
	name := strings.TrimSpace(s.IdentityEditName)
	nick := strings.TrimSpace(s.IdentityEditNick)
	if name == "" {
		s.PushToast(ToastNotice{Title: "身份名称不能为空", Type: "error"})
		return
	}
	id := s.SelectedIdentityID
	go func() {
		_, err := s.App.Identity.Update(context.Background(), service.UpdateIdentityReq{
			IDOrName:        id,
			Name:            &name,
			DefaultNickname: &nick,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			for i := range s.Identities {
				if s.Identities[i].ID == id {
					s.Identities[i].Name = name
					s.Identities[i].DefaultNickname = nick
					break
				}
			}
			if s.SelectedIdentityID == id {
				if strings.TrimSpace(s.IdentityEditName) == name {
					s.IdentityEditName = name
				}
				if strings.TrimSpace(s.IdentityEditNick) == nick {
					s.IdentityEditNick = nick
				}
			}
			s.MarkFormSaved(IdentityFormKey(id))
			s.PushToast(ToastNotice{Title: "身份信息已保存", Type: "success"})
			s.RefreshIdentities()
		})
	}()
}

// SetDefaultIdentity marks id as default identity.
func (s *AppStore) SetDefaultIdentity(id string) {
	go func() {
		_, err := s.App.Identity.SetDefault(context.Background(), service.SetDefaultIdentityReq{IDOrName: id})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.PushToast(ToastNotice{Title: "已设为默认身份", Type: "success"})
			s.RefreshIdentities()
		})
	}()
}

// DeleteIdentity removes an identity profile.
func (s *AppStore) DeleteIdentity(id string) {
	if s.Mining.Active && s.Mining.IdentityID == id {
		s.CancelIdentityUpgrade()
	}
	go func() {
		_, err := s.App.Identity.Delete(context.Background(), service.DeleteIdentityReq{IDOrName: id})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.PushToast(ToastNotice{Title: "身份已删除", Type: "info"})
			s.RefreshIdentities()
		})
	}()
}

// ImportIdentityINIFromDialog opens a native .ini file picker and imports the identity.
func (s *AppStore) ImportIdentityINIFromDialog() {
	if s.OpenFileDialog == nil {
		return
	}
	go func() {
		path, err := s.OpenFileDialog("选择要导入的身份文件", []string{"ini"})
		if err != nil || path == "" {
			return
		}
		imp, err := s.App.Identity.ImportINI(context.Background(), service.ImportIdentityINIReq{
			FilePath: path,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.SelectedIdentityID = imp.ID
			s.PushToast(ToastNotice{Title: "已导入身份「" + imp.Name + "」", Type: "success"})
			s.RefreshIdentities()
		})
	}()
}

// ExportIdentityINIToDialog exports the selected identity to a .ini file via native save dialog
// (or SaveDataDialog / SAF copy on mobile platforms without direct filesystem write paths).
func (s *AppStore) ExportIdentityINIToDialog(id service.IdentityDTO) {
	if s.SaveDataDialog == nil && s.SaveFileDialog == nil {
		return
	}
	go func() {
		defaultName := strings.TrimSpace(id.Name)
		if defaultName == "" {
			defaultName = "identity"
		}
		fileName := defaultName + ".ini"
		var err error
		if s.SaveDataDialog != nil {
			var exp service.ExportIdentityINIResp
			exp, err = s.App.Identity.ExportINI(context.Background(), service.ExportIdentityINIReq{
				IDOrName: id.ID,
			})
			if err == nil {
				var saved string
				saved, err = s.SaveDataDialog("导出身份文件", fileName, []byte(exp.Content), []string{"ini"})
				if err == nil && saved == "" {
					return
				}
			}
		} else {
			var path string
			path, err = s.SaveFileDialog("导出身份文件", fileName, []string{"ini"})
			if err != nil || path == "" {
				return
			}
			_, err = s.App.Identity.ExportINI(context.Background(), service.ExportIdentityINIReq{
				IDOrName: id.ID,
				FilePath: path,
			})
		}
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.PushToast(ToastNotice{Title: "身份文件已导出", Type: "success"})
		})
	}()
}

// StartIdentityUpgrade launches a cancelable background security level upgrade.
func (s *AppStore) StartIdentityUpgrade(id service.IdentityDTO, targetLevel int) {
	if s.Mining.Active {
		return
	}
	if targetLevel <= id.SecurityLevel {
		s.PushToast(ToastNotice{Title: "当前安全等级已达到目标值", Type: "info"})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.Mining = MiningState{
		Active:       true,
		IdentityID:   id.ID,
		IdentityName: id.Name,
		CurrentLevel: id.SecurityLevel,
		TargetLevel:  targetLevel,
		Cancel:       cancel,
	}
	go func() {
		defer cancel()
		resp, err := s.App.Identity.ImproveSecurityLevel(ctx, service.ImproveSecurityLevelReq{
			IDOrName:    id.ID,
			TargetLevel: targetLevel,
		})
		s.DispatchUI(func() {
			s.Mining.Active = false
			s.Mining.Cancel = nil
			if err != nil {
				s.PushErrorToast(err)
			} else if resp.Completed {
				s.PushToast(ToastNotice{
					Title: fmt.Sprintf("安全等级已提升至 %d", resp.Identity.SecurityLevel),
					Type:  "success",
				})
			} else if resp.Canceled {
				s.PushToast(ToastNotice{
					Title: fmt.Sprintf("已停止提升，当前保留等级 %d", resp.Identity.SecurityLevel),
					Type:  "info",
				})
			}
			s.RefreshIdentities()
		})
	}()
}

// CancelIdentityUpgrade stops an ongoing security level upgrade while preserving achieved progress.
func (s *AppStore) CancelIdentityUpgrade() {
	if s.Mining.Cancel != nil {
		s.Mining.Cancel()
	}
}

// --- Settings & Hotkey Actions ---

// Multiple edits may be in flight for a single action. Keep the last value
// actually written, not an intermediate key that may also fail to save.
type pendingHotkey struct {
	saved  string
	writes int
}

// SetHotkey asks the desktop to claim toggle keys before saving them. A rejected
// shortcut must leave both the active binding and the saved one untouched.
func (s *AppStore) SetHotkey(kind, value string) {
	value = strings.TrimSpace(value)
	var dst *string
	var key string
	switch kind {
	case "show":
		dst = &s.Prefs.ShowWindowHotkey
	case "away":
		dst = &s.Prefs.ToggleAwayHotkey
	case "ptt":
		dst, key = &s.Settings.Hotkeys.PushToTalk, "hotkeys.push_to_talk"
	case "whisper":
		dst, key = &s.Settings.Hotkeys.Whisper, "hotkeys.whisper"
	case "mute":
		dst, key = &s.Settings.Hotkeys.ToggleInputMute, "hotkeys.toggle_input_mute"
	case "deafen":
		dst, key = &s.Settings.Hotkeys.ToggleOutputMute, "hotkeys.toggle_output_mute"
	default:
		return
	}
	hold := kind == "ptt" || kind == "whisper"
	if !hold && s.BindGlobalHotkey != nil && !s.BindGlobalHotkey(kind, value) {
		return
	}
	if s.pendingHotkeys == nil {
		s.pendingHotkeys = make(map[string]*pendingHotkey)
	}
	pending := s.pendingHotkeys[kind]
	if pending == nil {
		pending = &pendingHotkey{saved: *dst}
		s.pendingHotkeys[kind] = pending
	}
	pending.writes++
	*dst = value
	if hold {
		s.notifyHotkeysDirty()
	}
	complete := func(err error) {
		// Never replay a full Settings snapshot over newer edits.
		if err == nil {
			pending.saved = value
		}
		pending.writes--
		if pending.writes != 0 {
			return
		}
		delete(s.pendingHotkeys, kind)
		if *dst != value {
			return
		}
		if err != nil {
			*dst = pending.saved
			if hold {
				s.notifyHotkeysDirty()
			} else if s.BindGlobalHotkey != nil && !s.BindGlobalHotkey(kind, pending.saved) {
				// The old shortcut may already have been claimed elsewhere.
				s.BindGlobalHotkey(kind, "")
			}
			s.PushToast(ToastNotice{Title: "快捷键保存失败，请检查配置目录", Type: "error"})
			return
		}
		title := "快捷键已保存为 " + value
		if value == "" {
			title = "快捷键已清除"
		}
		s.PushToast(ToastNotice{Title: title, Type: "success"})
	}
	if key == "" {
		s.savePrefs(complete)
		return
	}
	s.queuePrefsWrite(func() error {
		_, err := s.App.Connection.SetSetting(context.Background(), service.SetSettingReq{Key: key, Value: value})
		return err
	}, complete)
}

// ResetAllSettings resets both core storage.Settings and GUIPrefs back to defaults.
func (s *AppStore) ResetAllSettings() {
	s.Prefs = DefaultGUIPrefs()
	s.SavePrefs()
	if s.OnThemeDirty != nil {
		s.OnThemeDirty(s.Prefs.ThemeMode)
	}
	go func() {
		resp, err := s.App.Connection.ResetSettings(context.Background(), service.ResetSettingsReq{})
		s.DispatchUI(func() {
			if err != nil {
				s.PushErrorToast(err)
				return
			}
			s.Settings = resp.Settings
			s.RefreshVoiceStatus()
			s.notifyHotkeysDirty()
			s.PushToast(ToastNotice{Title: "已恢复默认设置", Type: "success"})
		})
	}()
}

// --- Stats Polling ---

// RefreshConnectionStats fetches an immediate connection statistics snapshot for the active session
// (used when opening the network status popover so live speed and cumulative bytes appear right away).
func (s *AppStore) RefreshConnectionStats() {
	if !s.IsConnected() {
		return
	}
	sessionID := s.ActiveSessionID
	if sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		stats, err := s.App.Connection.GetStats(ctx, service.GetConnectionStatsReq{
			SessionID:          sessionID,
			RefreshServerStats: true,
			IncludeServer:      true,
		})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			if s.IsSessionClosed(sessionID) {
				return
			}
			if sess, ok := s.Sessions[sessionID]; ok && sess != nil {
				sess.RecordStats(stats)
			}
		})
	}()
}

func (s *AppStore) startStatsPolling(sessionID string) {
	s.statsMu.Lock()
	if s.statsCancel != nil {
		s.statsCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.statsCancel = cancel
	s.statsMu.Unlock()

	pollOnce := func(refreshSrv bool) {
		stats, err := s.App.Connection.GetStats(ctx, service.GetConnectionStatsReq{
			SessionID:          sessionID,
			RefreshServerStats: refreshSrv,
			IncludeServer:      refreshSrv,
		})
		if err != nil {
			return
		}
		s.DispatchUI(func() {
			if s.IsSessionClosed(sessionID) {
				return
			}
			sess, ok := s.Sessions[sessionID]
			if !ok || sess == nil {
				return
			}
			sess.RecordStats(stats)
		})
	}

	go func() {
		// Poll immediately once on connect so cumulative byte counts and latency are populated right away.
		pollOnce(false)

		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		tickCount := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.IsWindowVisible() {
					continue
				}
				tickCount++
				if !s.NetPopoverOpen && tickCount%2 != 0 {
					continue
				}
				refreshSrv := s.NetPopoverOpen && tickCount%4 == 0
				pollOnce(refreshSrv)
			}
		}
	}()
}

func (s *AppStore) stopStatsPolling() {
	s.statsMu.Lock()
	cancel := s.statsCancel
	s.statsCancel = nil
	s.statsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Shutdown cancels background polling, mining, debouncers, and mic test cleanly.
func (s *AppStore) Shutdown() {
	s.stopStatsPolling()
	s.stopVLANPolling()
	s.StopScreenFrameSub()
	s.clearHostMessageModalImages()
	for _, sess := range s.Sessions {
		sess.clearHostMedia()
	}
	s.inspectMu.Lock()
	if s.inspectCancel != nil {
		s.inspectCancel()
		s.inspectCancel = nil
	}
	s.inspectMu.Unlock()
	s.CancelIdentityUpgrade()
	s.CancelDebouncers()
	s.WaitPrefs()
	if s.holdDone != nil {
		<-s.holdDone
	}
	_, _ = s.App.AudioDevice.StopMicTest(context.Background(), service.StopMicTestReq{})
	_ = SaveGUIPrefs(s.App.ConfigDir(), s.Prefs)
}

func splitHostPort(addr string) (string, uint16) {
	addr = strings.TrimSpace(addr)
	if h, p, err := net.SplitHostPort(addr); err == nil {
		if portNum, perr := strconv.ParseUint(p, 10, 16); perr == nil {
			return h, uint16(portNum)
		}
		return h, 9987
	}
	return addr, 9987
}
