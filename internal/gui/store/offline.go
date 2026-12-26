package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// Each opening has a distinct state pointer. Closing or replacing the inbox
// detaches late completions and drops the draft and the open message body.
type OfflineInbox struct {
	Open, Busy, Compose, ConfirmDelete bool
	Error                              string
	Messages                           []service.OfflineMessageHeader
	List                               ui.ListState
	Item                               service.OfflineMessageDTO
	Draft                              service.SendOfflineMessageReq
}

// Servers need not echo a read flag change through notifyclientupdated. Use
// the latest successful list/edit until the server reports a different count.
type offlineCount struct {
	known         bool
	server, local uint32
}

func (sess *SessionState) OfflineUnread() uint32 {
	server := sess.ClientsByID[sess.OwnClientID].UnreadMessages
	if c := sess.offlineCount; c.known && c.server == server {
		return c.local
	}
	sess.offlineCount = offlineCount{}
	return server
}

func (sess *SessionState) countOffline() {
	c := offlineCount{known: true, server: sess.ClientsByID[sess.OwnClientID].UnreadMessages}
	for _, row := range sess.Inbox.Messages {
		if !row.Read {
			c.local++
		}
	}
	sess.offlineCount = c
}

func (s *AppStore) OpenOfflineInbox() {
	if !s.IsConnected() {
		return
	}
	s.Session().Inbox = &OfflineInbox{Open: true}
	s.RefreshOfflineInbox()
}

func (s *AppStore) ComposeOfflineMessage(uid string) {
	if !s.IsConnected() {
		return
	}
	m := s.Session().Inbox
	if m == nil || !m.Open {
		m = &OfflineInbox{Open: true}
		s.Session().Inbox = m
	}
	if m.Busy {
		return
	}
	m.Compose = true
	m.Error = ""
	m.Draft = service.SendOfflineMessageReq{TargetUID: uid}
}

func (s *AppStore) BackOfflineInbox() {
	sess := s.Session()
	m := sess.Inbox
	if m == nil {
		return
	}
	m.Error = ""
	switch {
	case m.Busy:
		sess.Inbox = nil
	case m.ConfirmDelete:
		m.ConfirmDelete = false
	case m.Compose && m.Messages != nil:
		m.Draft = service.SendOfflineMessageReq{}
		m.Compose = false
	case m.Item.ID != 0:
		m.Item = service.OfflineMessageDTO{}
	default:
		sess.Inbox = nil
	}
}

func inboxRequest[T any](s *AppStore, work func(context.Context, string) (T, error), done func(*OfflineInbox, T)) {
	sess := s.Session()
	id, m := sess.SessionID, sess.Inbox
	if id == "" || !s.IsConnected() || m == nil || !m.Open || m.Busy {
		return
	}
	m.Busy, m.Error = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result, err := work(ctx, id)
		s.DispatchUI(func() {
			if s.Sessions[id] != sess || sess.Inbox != m || !m.Open || sess.SessionID != id || sess.State != service.ConnectionStateConnected {
				return
			}
			m.Busy = false
			if err != nil {
				m.Error = theme.FriendlyError(err)
				return
			}
			done(m, result)
		})
	}()
}

func (s *AppStore) RefreshOfflineInbox() {
	sess := s.Session()
	inboxRequest(s, func(ctx context.Context, sid string) (service.ListOfflineMessagesResp, error) {
		return s.App.Chat.ListOfflineMessages(ctx, service.ListOfflineMessagesReq{SessionID: sid})
	}, func(m *OfflineInbox, resp service.ListOfflineMessagesResp) {
		m.Messages = resp.Messages
		slices.SortStableFunc(m.Messages, func(a, b service.OfflineMessageHeader) int { return b.SentAt.Compare(a.SentAt) })
		sess.countOffline()
	})
}

func (s *AppStore) ReadOfflineMessage(id uint32) {
	inboxRequest(s, func(ctx context.Context, sid string) (service.OfflineMessageDTO, error) {
		return s.App.Chat.GetOfflineMessage(ctx, service.OfflineMessageReq{SessionID: sid, ID: id})
	}, func(m *OfflineInbox, msg service.OfflineMessageDTO) {
		m.Item = msg
	})
}

func (s *AppStore) SendOfflineMessage() {
	m := s.Session().Inbox
	if m == nil || !m.Compose {
		return
	}
	draft := m.Draft
	draft.TargetUID = strings.TrimSpace(draft.TargetUID)
	if draft.TargetUID == "" || strings.TrimSpace(draft.Subject) == "" || strings.TrimSpace(draft.Message) == "" {
		m.Error = "请填写收件人 UID、主题和正文"
		return
	}
	sess := s.Session()
	inboxRequest(s, func(ctx context.Context, sid string) (service.AckResp, error) {
		draft.SessionID = sid
		return s.App.Chat.SendOfflineMessage(ctx, draft)
	}, func(m *OfflineInbox, _ service.AckResp) {
		m.Draft = service.SendOfflineMessageReq{}
		m.Compose = false
		if m.Messages == nil {
			sess.Inbox = nil
		}
		s.PushToast(ToastNotice{Title: "离线消息已发送", Type: "success"})
	})
}

func (m *OfflineInbox) CurrentHeader() (service.OfflineMessageHeader, bool) {
	for _, row := range m.Messages {
		if row.ID == m.Item.ID {
			return row, true
		}
	}
	return service.OfflineMessageHeader{}, false
}

func (s *AppStore) ToggleOfflineRead() {
	sess := s.Session()
	if sess.Inbox == nil {
		return
	}
	row, ok := sess.Inbox.CurrentHeader()
	if !ok {
		return
	}
	inboxRequest(s, func(ctx context.Context, sid string) (service.AckResp, error) {
		return s.App.Chat.SetOfflineMessageRead(ctx, service.SetOfflineMessageReadReq{SessionID: sid, ID: row.ID, Read: !row.Read})
	}, func(m *OfflineInbox, _ service.AckResp) {
		for i := range m.Messages {
			if m.Messages[i].ID == row.ID {
				m.Messages[i].Read = !row.Read
			}
		}
		sess.countOffline()
	})
}

func (s *AppStore) DeleteOfflineMessage() {
	sess := s.Session()
	if sess.Inbox == nil || !sess.Inbox.ConfirmDelete {
		return
	}
	row, ok := sess.Inbox.CurrentHeader()
	if !ok {
		return
	}
	inboxRequest(s, func(ctx context.Context, sid string) (service.AckResp, error) {
		return s.App.Chat.DeleteOfflineMessage(ctx, service.OfflineMessageReq{SessionID: sid, ID: row.ID})
	}, func(m *OfflineInbox, _ service.AckResp) {
		m.Messages = slices.DeleteFunc(m.Messages, func(h service.OfflineMessageHeader) bool { return h.ID == row.ID })
		m.Item = service.OfflineMessageDTO{}
		m.ConfirmDelete = false
		sess.countOffline()
	})
}
