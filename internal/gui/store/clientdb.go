package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

const ClientDBPageSize = 8

// ClientDBModalState belongs to one connection. It is never persisted.
type ClientDBModalState struct {
	Open, Busy, Searched bool
	SessionID            string
	Mode, Pattern        string
	Query                service.ListClientDBReq
	Members              []service.ClientRecordDTO
	Channels             []service.ChannelMatchDTO
	VisibleOnly, HasMore bool
	Selected             *service.ClientRecordDTO
	Verified             bool
	Description          string
	GroupID              uint64
	ConfirmDelete        bool
	ConfirmID            string
	Error, Notice        string
	cancel               context.CancelFunc
}

func (s *AppStore) OpenClientDBModal() {
	if !s.IsConnected() || s.ActiveSessionID == "" {
		return
	}
	s.CloseClientDBModal()
	s.ClientDBModal = &ClientDBModalState{Open: true, SessionID: s.ActiveSessionID, Mode: "nickname"}
}

func (s *AppStore) CloseClientDBModal() {
	s.ClearFormSaved(FormKeyClientDBDesc)
	if m := s.ClientDBModal; m != nil {
		m.Open = false
		if m.cancel != nil {
			m.cancel()
		}
		s.ClientDBModal = nil
	}
}

func (s *AppStore) BackClientDBModal() {
	s.ClearFormSaved(FormKeyClientDBDesc)
	m := s.ClientDBModal
	switch {
	case m == nil:
		return
	case m.Busy || m.Selected == nil:
		s.CloseClientDBModal()
	case m.ConfirmDelete:
		m.ConfirmDelete = false
		m.ConfirmID = ""
	default:
		m.Selected = nil
		m.GroupID = 0
		m.Description = ""
	}
	m.Notice, m.Error = "", ""
}

func (s *AppStore) clientDBActive(m *ClientDBModalState) bool {
	return m != nil && m == s.ClientDBModal && m.Open && s.ActiveSessionID == m.SessionID && s.IsConnected()
}

// The worker receives value snapshots. Only its completion runs on the UI
// thread; closing, reconnecting or opening another dialog invalidates it.
func (s *AppStore) runClientDB(m *ClientDBModalState, work func(context.Context) (func(), error)) {
	if !s.clientDBActive(m) || m.Busy {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	m.cancel, m.Busy, m.Notice, m.Error = cancel, true, "", ""
	go func() {
		defer cancel()
		apply, err := work(ctx)
		s.DispatchUI(func() {
			if !s.clientDBActive(m) {
				return
			}
			m.Busy, m.cancel = false, nil
			if err != nil {
				var se *service.Error
				switch {
				case service.CodeOf(err) == service.ErrCodeTS3PermissionDenied:
					m.Error = "服务器拒绝了该操作，当前身份权限不足。"
					if m.Selected == nil && m.Mode != "uid" && m.Mode != "online_uid" {
						m.Error += "可尝试按 UID 检索。"
					}
				case errors.As(err, &se) && se.Code == service.ErrCodeInvalidArgument:
					m.Error = se.Message
				default:
					m.Error = theme.FriendlyError(err)
				}
				return
			}
			apply()
		})
	}()
}

func (s *AppStore) SearchClientDB(offset uint32) {
	m := s.ClientDBModal
	if !s.clientDBActive(m) || m.Busy {
		return
	}
	pattern := strings.TrimSpace(m.Pattern)
	if m.Mode != "nickname" && pattern == "" {
		m.Error = "请输入查询内容"
		return
	}
	q := service.ListClientDBReq{SessionID: m.SessionID, Mode: m.Mode, Pattern: pattern, Offset: offset, Limit: ClientDBPageSize}
	s.ClearFormSaved(FormKeyClientDBDesc)
	m.Selected, m.Members, m.Channels = nil, nil, nil
	m.Searched, m.ConfirmDelete, m.HasMore, m.VisibleOnly = false, false, false, false
	m.GroupID, m.Description, m.ConfirmID = 0, "", ""
	m.Query = q
	s.runClientDB(m, func(ctx context.Context) (func(), error) {
		if q.Mode == "channel" {
			res, err := s.App.Connection.FindChannels(ctx, service.FindChannelsReq{SessionID: q.SessionID, Pattern: q.Pattern})
			return func() { m.Channels, m.VisibleOnly, m.Searched = res.Channels, res.VisibleOnly, true }, err
		}
		res, err := s.App.Connection.ListClientDB(ctx, q)
		return func() {
			m.Members, m.HasMore, m.VisibleOnly, m.Searched = res.Clients, res.HasMore, res.VisibleOnly, true
		}, err
	})
}

func (s *AppStore) SelectClientDBMember(member service.ClientRecordDTO) {
	m := s.ClientDBModal
	if !s.clientDBActive(m) || m.Busy {
		return
	}
	s.ClearFormSaved(FormKeyClientDBDesc)
	m.Selected, m.Verified = &member, false
	m.Description = member.Description
	m.GroupID, m.ConfirmID, m.ConfirmDelete = 0, "", false
	req := service.LookupClientReq{SessionID: m.SessionID, DatabaseID: member.DatabaseID, ClientID: member.ClientID, UID: member.UID}
	s.runClientDB(m, func(ctx context.Context) (func(), error) {
		row, err := s.App.Connection.LookupClient(ctx, req)
		return func() {
			// Database list rows may carry more information than the server's
			// fallback clientgetnamefromdbid response.
			if member.UID != "" && row.UID == member.UID && row.DatabaseID == member.DatabaseID {
				if !row.HasDescription && member.HasDescription {
					row.Description, row.HasDescription = member.Description, true
				}
				if row.Created == 0 {
					row.Created = member.Created
				}
				if row.LastConnected == 0 {
					row.LastConnected = member.LastConnected
				}
				if row.Connections == 0 {
					row.Connections = member.Connections
				}
			}
			m.Selected, m.Description, m.Verified = &row, row.Description, true
		}, err
	})
}

// Presence is derived from the current view; a member hidden by permissions
// must not be labelled offline.
func (sess *SessionState) ClientDBPresence(row service.ClientRecordDTO) (visible, self bool) {
	for _, cl := range sess.ClientsByID {
		if (row.DatabaseID != 0 && row.DatabaseID == cl.DatabaseID) || (row.UID != "" && row.UID == cl.UID) {
			visible = true
			if cl.ID == sess.OwnClientID {
				return true, true
			}
		}
	}
	return visible, false
}

func (s *AppStore) SaveClientDBDescription() {
	m := s.ClientDBModal
	if !s.clientDBActive(m) || !m.Verified || m.Selected == nil || !m.Selected.HasDescription || m.Description == m.Selected.Description {
		return
	}
	req := service.EditClientDBReq{SessionID: m.SessionID, DatabaseID: m.Selected.DatabaseID, UID: m.Selected.UID, Description: m.Description}
	s.runClientDB(m, func(ctx context.Context) (func(), error) {
		_, err := s.App.Connection.EditClientDB(ctx, req)
		return func() {
			m.Selected.Description = req.Description
			for i, row := range m.Members {
				if row.DatabaseID == req.DatabaseID && row.UID == req.UID {
					m.Members[i].Description = req.Description
				}
			}
			m.Notice = "描述已保存"
			s.MarkFormSaved(FormKeyClientDBDesc)
		}, err
	})
}

func (s *AppStore) SetClientDBGroup(add bool) {
	m := s.ClientDBModal
	if !s.clientDBActive(m) || !m.Verified || m.Selected == nil || m.GroupID == 0 || m.Selected.UID == "" || m.Selected.DatabaseID == 0 {
		return
	}
	group, ok := s.Session().ServerGroups[m.GroupID]
	if !ok || group.GroupType != "" && group.GroupType != "regular" {
		m.Error = "请选择有效的服务器组"
		return
	}
	check := service.LookupClientReq{SessionID: m.SessionID, DatabaseID: m.Selected.DatabaseID, UID: m.Selected.UID}
	req := service.SetClientServerGroupReq{SessionID: m.SessionID, ClientDatabaseID: m.Selected.DatabaseID, ServerGroupID: m.GroupID}
	change := s.App.Channel.RemoveClientFromServerGroup
	message := fmt.Sprintf("已移出「%s」", group.Name)
	if add {
		change = s.App.Channel.AddClientToServerGroup
		message = fmt.Sprintf("已加入「%s」", group.Name)
	}
	s.runClientDB(m, func(ctx context.Context) (func(), error) {
		if _, err := s.App.Connection.LookupClient(ctx, check); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, err := change(ctx, req)
		return func() { m.Notice = message }, err
	})
}

func (s *AppStore) DeleteClientDBMember() {
	m := s.ClientDBModal
	if !s.clientDBActive(m) || !m.Verified || m.Selected == nil || !m.ConfirmDelete || m.Busy {
		return
	}
	req := service.DeleteClientDBReq{SessionID: m.SessionID, DatabaseID: m.Selected.DatabaseID, UID: m.Selected.UID}
	if req.DatabaseID == 0 || req.UID == "" || m.ConfirmID != strconv.FormatUint(req.DatabaseID, 10) {
		m.Error = "请输入完整的数据库 ID"
		return
	}
	s.runClientDB(m, func(ctx context.Context) (func(), error) {
		_, err := s.App.Connection.DeleteClientDB(ctx, req)
		return func() {
			offset := m.Query.Offset
			if len(m.Members) == 1 && offset >= ClientDBPageSize {
				offset -= ClientDBPageSize
			}
			s.SearchClientDB(offset)
			m.Notice = "已删除成员记录"
		}, err
	})
}
