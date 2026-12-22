package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// --- Group Assignment Actions (FEAT-009) ---

// OpenClientGroupsModal opens the group assignment modal for cl.
func (s *AppStore) OpenClientGroupsModal(cl service.ClientDTO) {
	sess := s.Session()
	chName := ""
	if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
		chName = ch.Name
	}
	s.ClientGroupsModal = ClientGroupsModalState{
		Open:             true,
		ClientID:         cl.ID,
		ClientName:       cl.Name,
		ClientDatabaseID: cl.DatabaseID,
		ChannelID:        cl.ChannelID,
		ChannelName:      chName,
		SelectedCGID:     cl.ChannelGroupID,
	}
}

// SetClientServerGroup adds (add=true) or removes (add=false) serverGroupID on the active modal's member.
func (s *AppStore) SetClientServerGroup(serverGroupID uint64, add bool) {
	m := &s.ClientGroupsModal
	if m.Busy || !s.IsConnected() || serverGroupID == 0 {
		return
	}
	sessID := s.ActiveSessionID
	clientID := m.ClientID
	clientName := m.ClientName
	dbID := m.ClientDatabaseID
	m.Busy = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req := service.SetClientServerGroupReq{
			SessionID:        sessID,
			TargetClientID:   clientID,
			TargetClientName: clientName,
			ClientDatabaseID: dbID,
			ServerGroupID:    serverGroupID,
		}
		var err error
		if add {
			_, err = s.App.Channel.AddClientToServerGroup(ctx, req)
		} else {
			_, err = s.App.Channel.RemoveClientFromServerGroup(ctx, req)
		}
		s.DispatchUI(func() {
			sameModal := s.ClientGroupsModal.Open && s.ClientGroupsModal.ClientID == clientID
			if sameModal {
				s.ClientGroupsModal.Busy = false
			}
			if err != nil {
				if sameModal {
					s.ClientGroupsModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			action := "已添加到服务器组"
			if !add {
				action = "已移出服务器组"
			}
			if sess := s.Sessions[sessID]; sess != nil {
				if g, ok := sess.ServerGroups[serverGroupID]; ok && g.Name != "" {
					action = fmt.Sprintf("已将 %s %s「%s」", clientName, map[bool]string{true: "加入", false: "移出"}[add], g.Name)
				}
				s.AppendActivity(sess, "server", action)
			}
			s.PushToast(ToastNotice{Title: action, Type: "success"})
			s.RefreshChannelTree()
		})
	}()
}

// SetClientChannelGroup assigns channelGroupID to the active modal's member in their channel.
func (s *AppStore) SetClientChannelGroup(channelGroupID uint64) {
	m := &s.ClientGroupsModal
	if m.Busy || !s.IsConnected() || channelGroupID == 0 {
		return
	}
	sessID := s.ActiveSessionID
	clientID := m.ClientID
	clientName := m.ClientName
	dbID := m.ClientDatabaseID
	chID := m.ChannelID
	if sess := s.Session(); sess != nil {
		if cl, ok := sess.ClientsByID[clientID]; ok && cl.ChannelID != 0 {
			chID = cl.ChannelID
		}
	}
	m.Busy = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Channel.SetClientChannelGroup(ctx, service.SetClientChannelGroupReq{
			SessionID:        sessID,
			TargetClientID:   clientID,
			TargetClientName: clientName,
			ClientDatabaseID: dbID,
			ChannelID:        chID,
			ChannelGroupID:   channelGroupID,
		})
		s.DispatchUI(func() {
			sameModal := s.ClientGroupsModal.Open && s.ClientGroupsModal.ClientID == clientID
			if sameModal {
				s.ClientGroupsModal.Busy = false
			}
			if err != nil {
				if sameModal {
					s.ClientGroupsModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.ClientGroupsModal.SelectedCGID = channelGroupID
			}
			msg := fmt.Sprintf("已更新 %s 的频道组", clientName)
			if sess := s.Sessions[sessID]; sess != nil {
				if g, ok := sess.ChannelGroups[channelGroupID]; ok && g.Name != "" {
					msg = fmt.Sprintf("已将 %s 的频道组设为「%s」", clientName, g.Name)
				}
				s.AppendActivity(sess, "server", msg)
			}
			s.PushToast(ToastNotice{Title: msg, Type: "success"})
			s.RefreshChannelTree()
		})
	}()
}

// --- Privilege Key Management Actions (FEAT-010) ---

// OpenPrivilegeKeysModal opens the admin privilege key manager and loads unused keys.
func (s *AppStore) OpenPrivilegeKeysModal() {
	if !s.IsConnected() {
		return
	}
	sess := s.Session()
	defaultGroupID := uint64(0)
	if sgs := sess.OrderedAssignableServerGroups(); len(sgs) > 0 {
		defaultGroupID = sgs[0].ID
		for _, g := range sgs {
			if g.IsPermanent {
				defaultGroupID = g.ID
				break
			}
		}
	}
	defaultChID := sess.OwnChannelID
	if defaultChID == 0 {
		if chs := sess.OrderedChannels(); len(chs) > 0 {
			defaultChID = chs[0].ID
		}
	}
	s.PrivilegeKeysModal = PrivilegeKeysModalState{
		Open:      true,
		TokenType: "server_group",
		GroupID:   defaultGroupID,
		ChannelID: defaultChID,
	}
	s.RefreshPrivilegeKeys()
}

// RefreshPrivilegeKeys fetches the unused privilege key list from the server.
func (s *AppStore) RefreshPrivilegeKeys() {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	s.PrivilegeKeysModal.Loading = true
	s.PrivilegeKeysModal.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		resp, err := s.App.Connection.ListPrivilegeKeys(ctx, service.ListPrivilegeKeysReq{SessionID: sessID})
		s.DispatchUI(func() {
			if !s.PrivilegeKeysModal.Open || s.ActiveSessionID != sessID {
				return
			}
			s.PrivilegeKeysModal.Loading = false
			if err != nil {
				s.PrivilegeKeysModal.Error = theme.FriendlyError(err)
				return
			}
			s.PrivilegeKeysModal.Keys = resp.Keys
		})
	}()
}

// CreatePrivilegeKey generates a new server-group or channel-group privilege key.
func (s *AppStore) CreatePrivilegeKey() {
	m := &s.PrivilegeKeysModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	tokType := m.TokenType
	if tokType != "channel_group" {
		tokType = "server_group"
	}
	if m.GroupID == 0 {
		m.Error = "请选择目标分组"
		return
	}
	chID := uint64(0)
	if tokType == "channel_group" {
		if m.ChannelID == 0 {
			m.Error = "请选择目标频道"
			return
		}
		chID = m.ChannelID
	}
	sessID := s.ActiveSessionID
	groupID := m.GroupID
	desc := strings.TrimSpace(m.Description)
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		resp, err := s.App.Connection.CreatePrivilegeKey(ctx, service.CreatePrivilegeKeyReq{
			SessionID:   sessID,
			Type:        tokType,
			GroupID:     groupID,
			ChannelID:   chID,
			Description: desc,
		})
		s.DispatchUI(func() {
			sameModal := s.PrivilegeKeysModal.Open && s.ActiveSessionID == sessID
			if sameModal {
				s.PrivilegeKeysModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.PrivilegeKeysModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.PrivilegeKeysModal.LastGeneratedToken = resp.Token
				s.PrivilegeKeysModal.Description = ""
				s.RefreshPrivilegeKeys()
			}
			if sess := s.Sessions[sessID]; sess != nil {
				s.AppendActivity(sess, "server", "已生成新的权限密钥")
			}
			s.PushToast(ToastNotice{Title: "已生成权限密钥", Description: "可一键复制发送给成员", Type: "success"})
		})
	}()
}

// DeletePrivilegeKey deletes an unused privilege key from the server.
func (s *AppStore) DeletePrivilegeKey(token string) {
	m := &s.PrivilegeKeysModal
	token = strings.TrimSpace(token)
	if token == "" || m.DeletingToken != "" || !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	m.DeletingToken = token
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Connection.DeletePrivilegeKey(ctx, service.DeletePrivilegeKeyReq{
			SessionID: sessID,
			Token:     token,
		})
		s.DispatchUI(func() {
			sameModal := s.PrivilegeKeysModal.Open && s.ActiveSessionID == sessID
			if sameModal && s.PrivilegeKeysModal.DeletingToken == token {
				s.PrivilegeKeysModal.DeletingToken = ""
			}
			if err != nil {
				if sameModal {
					s.PrivilegeKeysModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				if s.PrivilegeKeysModal.LastGeneratedToken == token {
					s.PrivilegeKeysModal.LastGeneratedToken = ""
				}
				s.RefreshPrivilegeKeys()
			}
			s.PushToast(ToastNotice{Title: "已删除权限密钥", Type: "success"})
		})
	}()
}

// --- Server Settings Actions (FEAT-011) ---

// OpenServerEditModal opens the server settings editor and refreshes latest server variables.
func (s *AppStore) OpenServerEditModal() {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	srv := s.Session().Server
	nextSeq := s.ServerEditModal.LoadSeq + 1
	mode := srv.HostMessageMode
	if mode == "" {
		mode = "none"
	}
	maxStr := ""
	if srv.MaxClients > 0 {
		maxStr = strconv.FormatUint(uint64(srv.MaxClients), 10)
	}
	secStr := ""
	if srv.NeededSecurityLevel != nil {
		secStr = strconv.FormatUint(uint64(*srv.NeededSecurityLevel), 10)
	}
	hasPw := srv.HasPassword != nil && *srv.HasPassword

	s.ServerEditModal = ServerEditModalState{
		Open:             true,
		Name:             srv.Name,
		WelcomeMessage:   srv.WelcomeMessage,
		HostMessage:      srv.HostMessage,
		HostMessageMode:  mode,
		HasPassword:      hasPw,
		MaxClientsStr:    maxStr,
		SecurityLevelStr: secStr,
		Loading:          true,
		LoadSeq:          nextSeq,
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		info, err := s.App.Connection.GetServerInfo(ctx, service.GetServerInfoReq{
			SessionID: sessID,
			Refresh:   true,
		})
		s.DispatchUI(func() {
			if !s.ServerEditModal.Open || s.ServerEditModal.LoadSeq != nextSeq || s.ActiveSessionID != sessID {
				return
			}
			s.ServerEditModal.Loading = false
			if err != nil {
				return
			}
			if sess := s.Sessions[sessID]; sess != nil {
				sess.Server = info.Server
			}
			if s.ServerEditModal.Dirty {
				return
			}
			fresh := info.Server
			s.ServerEditModal.Name = fresh.Name
			s.ServerEditModal.WelcomeMessage = fresh.WelcomeMessage
			s.ServerEditModal.HostMessage = fresh.HostMessage
			if fresh.HostMessageMode != "" {
				s.ServerEditModal.HostMessageMode = fresh.HostMessageMode
			}
			if fresh.MaxClients > 0 {
				s.ServerEditModal.MaxClientsStr = strconv.FormatUint(uint64(fresh.MaxClients), 10)
			}
			if fresh.NeededSecurityLevel != nil {
				s.ServerEditModal.SecurityLevelStr = strconv.FormatUint(uint64(*fresh.NeededSecurityLevel), 10)
			}
			if fresh.HasPassword != nil {
				s.ServerEditModal.HasPassword = *fresh.HasPassword
			}
		})
	}()
}

// SubmitServerEditModal validates and applies virtual server edits.
func (s *AppStore) SubmitServerEditModal() {
	m := &s.ServerEditModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		m.Error = "服务器名称不能为空"
		return
	}
	req := service.EditServerReq{
		SessionID:       s.ActiveSessionID,
		Name:            &name,
		WelcomeMessage:  &m.WelcomeMessage,
		HostMessage:     &m.HostMessage,
		HostMessageMode: &m.HostMessageMode,
	}
	if m.ClearPassword {
		empty := ""
		req.Password = &empty
	} else if m.Password != "" {
		pw := m.Password
		req.Password = &pw
	}
	if rawMax := strings.TrimSpace(m.MaxClientsStr); rawMax != "" {
		parsed, err := strconv.ParseUint(rawMax, 10, 16)
		if err != nil || parsed == 0 {
			m.Error = "最大人数请填写大于 0 的整数"
			return
		}
		v := uint16(parsed)
		req.MaxClients = &v
	}
	if rawSec := strings.TrimSpace(m.SecurityLevelStr); rawSec != "" {
		parsed, err := strconv.ParseUint(rawSec, 10, 8)
		if err != nil || parsed > 64 {
			m.Error = "最低安全等级请填写 0 到 64 之间的整数"
			return
		}
		v := uint8(parsed)
		req.NeededIdentitySecurityLevel = &v
	}

	sessID := s.ActiveSessionID
	seq := m.LoadSeq
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		info, err := s.App.Connection.EditServer(ctx, req)
		s.DispatchUI(func() {
			sameModal := s.ServerEditModal.LoadSeq == seq
			if sameModal {
				s.ServerEditModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.ServerEditModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sess := s.Sessions[sessID]; sess != nil {
				sess.Server = info.Server
				s.AppendActivity(sess, "server", fmt.Sprintf("已更新服务器设置「%s」", info.Server.Name))
			}
			if sameModal {
				s.ServerEditModal = ServerEditModalState{}
			}
			s.PushToast(ToastNotice{Title: "服务器设置已保存", Type: "success"})
			s.notifyTrayDirty()
		})
	}()
}

// --- Ban Management Actions (FEAT-011) ---

// OpenBansModal opens the ban management dialog and loads current bans.
func (s *AppStore) OpenBansModal() {
	if !s.IsConnected() {
		return
	}
	s.BansModal = BansModalState{
		Open:        true,
		DurationSec: 3600,
	}
	s.RefreshBans()
}

// RefreshBans fetches the active ban list from the server.
func (s *AppStore) RefreshBans() {
	if !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	s.BansModal.Loading = true
	s.BansModal.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		resp, err := s.App.Connection.ListBans(ctx, service.ListBansReq{SessionID: sessID})
		s.DispatchUI(func() {
			if !s.BansModal.Open || s.ActiveSessionID != sessID {
				return
			}
			s.BansModal.Loading = false
			if err != nil {
				s.BansModal.Error = theme.FriendlyError(err)
				return
			}
			s.BansModal.Bans = resp.Bans
		})
	}()
}

// AddBanFromModal validates and submits a new ban rule from BansModal.
func (s *AppStore) AddBanFromModal() {
	m := &s.BansModal
	if m.Submitting || !s.IsConnected() {
		return
	}
	ip := strings.TrimSpace(m.IP)
	name := strings.TrimSpace(m.Name)
	uid := strings.TrimSpace(m.UID)
	if ip == "" && name == "" && uid == "" {
		m.Error = "请至少填写 IP、昵称或身份标识中的一项"
		return
	}
	sessID := s.ActiveSessionID
	dur := m.DurationSec
	reason := strings.TrimSpace(m.Reason)
	m.Submitting = true
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Connection.AddBan(ctx, service.AddBanReq{
			SessionID:   sessID,
			IP:          ip,
			Name:        name,
			UID:         uid,
			DurationSec: dur,
			Reason:      reason,
		})
		s.DispatchUI(func() {
			sameModal := s.BansModal.Open && s.ActiveSessionID == sessID
			if sameModal {
				s.BansModal.Submitting = false
			}
			if err != nil {
				if sameModal {
					s.BansModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.BansModal.IP = ""
				s.BansModal.Name = ""
				s.BansModal.UID = ""
				s.BansModal.Reason = ""
				s.RefreshBans()
			}
			if sess := s.Sessions[sessID]; sess != nil {
				s.AppendActivity(sess, "server", "已添加封禁记录")
			}
			s.PushToast(ToastNotice{Title: "已添加封禁记录", Type: "success"})
		})
	}()
}

// DeleteBan removes an active ban record by banID.
func (s *AppStore) DeleteBan(banID uint32) {
	m := &s.BansModal
	if banID == 0 || m.DeletingBanID != 0 || !s.IsConnected() {
		return
	}
	sessID := s.ActiveSessionID
	m.DeletingBanID = banID
	m.Error = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.App.Connection.DeleteBan(ctx, service.DeleteBanReq{
			SessionID: sessID,
			BanID:     banID,
		})
		s.DispatchUI(func() {
			sameModal := s.BansModal.Open && s.ActiveSessionID == sessID
			if sameModal && s.BansModal.DeletingBanID == banID {
				s.BansModal.DeletingBanID = 0
			}
			if err != nil {
				if sameModal {
					s.BansModal.Error = theme.FriendlyError(err)
				} else {
					s.PushErrorToast(err)
				}
				return
			}
			if sameModal {
				s.RefreshBans()
			}
			if sess := s.Sessions[sessID]; sess != nil {
				s.AppendActivity(sess, "server", fmt.Sprintf("已解除封禁 #%d", banID))
			}
			s.PushToast(ToastNotice{Title: "已解除封禁", Type: "success"})
		})
	}()
}
