package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

type ListOfflineMessagesReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type OfflineMessageHeader struct {
	ID        uint32    `json:"id"`
	SenderUID string    `json:"senderUid"`
	Subject   string    `json:"subject"`
	SentAt    time.Time `json:"sentAt"`
	Read      bool      `json:"read"`
}

type ListOfflineMessagesResp struct {
	Messages []OfflineMessageHeader `json:"messages"`
}

type OfflineMessageReq struct {
	SessionID string `json:"sessionId,omitempty"`
	ID        uint32 `json:"id"`
}

type OfflineMessageDTO struct {
	ID        uint32    `json:"id"`
	SenderUID string    `json:"senderUid"`
	Subject   string    `json:"subject"`
	SentAt    time.Time `json:"sentAt"`
	Message   string    `json:"message"`
}

type SendOfflineMessageReq struct {
	SessionID string `json:"sessionId,omitempty"`
	TargetUID string `json:"targetUid"`
	Subject   string `json:"subject"`
	Message   string `json:"message"`
}

type SetOfflineMessageReadReq struct {
	SessionID string `json:"sessionId,omitempty"`
	ID        uint32 `json:"id"`
	Read      bool   `json:"read"`
}

func (s *ChatService) ListOfflineMessages(ctx context.Context, req ListOfflineMessagesReq) (ListOfflineMessagesResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ListOfflineMessagesResp{}, err
	}
	rows, err := sess.cli.ListOfflineMessages(ctx)
	if err != nil {
		return ListOfflineMessagesResp{}, mapError(err)
	}
	out := ListOfflineMessagesResp{Messages: make([]OfflineMessageHeader, len(rows))}
	for i, m := range rows {
		out.Messages[i] = OfflineMessageHeader{ID: m.MessageId, SenderUID: string(m.ClientUid), Subject: m.Subject, SentAt: m.Timestamp.Time(), Read: m.IsRead}
	}
	return out, nil
}

func (s *ChatService) GetOfflineMessage(ctx context.Context, req OfflineMessageReq) (OfflineMessageDTO, error) {
	if req.ID == 0 {
		return OfflineMessageDTO{}, invalidArg("message id is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return OfflineMessageDTO{}, err
	}
	m, err := sess.cli.GetOfflineMessage(ctx, req.ID)
	if err != nil {
		return OfflineMessageDTO{}, mapError(err)
	}
	return OfflineMessageDTO{ID: m.MessageId, SenderUID: string(m.ClientUid), Subject: m.Subject, SentAt: m.Timestamp.Time(), Message: m.Message}, nil
}

func (s *ChatService) SendOfflineMessage(ctx context.Context, req SendOfflineMessageReq) (AckResp, error) {
	uid := strings.TrimSpace(req.TargetUID)
	if uid == "" || len(uid) > 128 || strings.IndexFunc(uid, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '/' || r == '+' || r == '=')
	}) >= 0 {
		return AckResp{}, invalidArg("invalid recipient UID")
	}
	if strings.TrimSpace(req.Subject) == "" || strings.TrimSpace(req.Message) == "" ||
		strings.ContainsAny(req.Subject, "\r\n\x00") || strings.ContainsRune(req.Message, 0) ||
		!utf8.ValidString(req.Subject) || !utf8.ValidString(req.Message) {
		return AckResp{}, invalidArg("subject and message are required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SendOfflineMessage(ctx, uid, req.Subject, req.Message); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

func (s *ChatService) SetOfflineMessageRead(ctx context.Context, req SetOfflineMessageReadReq) (AckResp, error) {
	if req.ID == 0 {
		return AckResp{}, invalidArg("message id is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SetOfflineMessageRead(ctx, req.ID, req.Read); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

func (s *ChatService) DeleteOfflineMessage(ctx context.Context, req OfflineMessageReq) (AckResp, error) {
	if req.ID == 0 {
		return AckResp{}, invalidArg("message id is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteOfflineMessage(ctx, req.ID); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}
