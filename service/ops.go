package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"ts3client/client"
	"ts3client/protocol"
)

// --- Chat Lifecycle DTOs ---

// SendChatClosedReq notifies a visible peer that their private chat tab was closed.
type SendChatClosedReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
}

// SendChatClosed sends clientchatclosed for a visible client identified by ID or nickname.
func (s *ChatService) SendChatClosed(ctx context.Context, req SendChatClosedReq) (AckResp, error) {
	if req.TargetClientID == 0 && strings.TrimSpace(req.TargetClientName) == "" {
		return AckResp{}, invalidArg("targetClientId or targetClientName is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	targetID, err := resolveTargetClientID(sess, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SendChatClosed(ctx, targetID); err != nil {
		if errors.Is(err, client.ErrChatTargetNotFound) {
			return AckResp{}, newError(ErrCodeNotFound, err.Error(), err)
		}
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// --- Complaints DTOs ---

// ComplainEntryDTO represents one complaint returned by complainlist.
type ComplainEntryDTO struct {
	TargetClientDBID uint64    `json:"targetClientDbId"`
	TargetName       string    `json:"targetName"`
	FromClientDBID   uint64    `json:"fromClientDbId"`
	FromName         string    `json:"fromName"`
	Message          string    `json:"message"`
	CreatedAt        time.Time `json:"createdAt"`
}

// ListComplainsReq fetches complaints (all when TargetClientDBID == 0).
type ListComplainsReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientDBID uint64 `json:"targetClientDbId,omitempty"`
}

// ListComplainsResp returns complaints matching the query.
type ListComplainsResp struct {
	SessionID string             `json:"sessionId"`
	Complains []ComplainEntryDTO `json:"complains"`
}

// AddComplainReq submits a complaint against TargetClientDBID.
type AddComplainReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientDBID uint64 `json:"targetClientDbId"`
	Message          string `json:"message"`
}

// DeleteComplainReq deletes a single complaint by target and author database IDs.
type DeleteComplainReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientDBID uint64 `json:"targetClientDbId"`
	FromClientDBID   uint64 `json:"fromClientDbId"`
}

// DeleteAllComplainsReq deletes all complaints targeting TargetClientDBID.
type DeleteAllComplainsReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientDBID uint64 `json:"targetClientDbId"`
}

// --- Temporary Server Password DTOs ---

// TempPasswordEntryDTO describes one active temporary server password.
// Password is returned for admin sharing/deletion (required by servertemppassworddel)
// and must never be logged; TargetChannelPassword is masked as HasTargetChannelPassword.
type TempPasswordEntryDTO struct {
	Nickname                 string    `json:"nickname,omitempty"`
	UID                      string    `json:"uid,omitempty"`
	Description              string    `json:"description,omitempty"`
	Password                 string    `json:"password,omitempty"`
	StartAt                  time.Time `json:"startAt"`
	EndAt                    time.Time `json:"endAt"`
	TargetChannelID          uint64    `json:"targetChannelId,omitempty"`
	HasTargetChannelPassword bool      `json:"hasTargetChannelPassword"`
}

// ListTempPasswordsReq fetches active temporary server passwords.
type ListTempPasswordsReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ListTempPasswordsResp returns active temporary server passwords.
type ListTempPasswordsResp struct {
	SessionID string                 `json:"sessionId"`
	Passwords []TempPasswordEntryDTO `json:"passwords"`
}

// AddTempPasswordReq creates a temporary server password.
type AddTempPasswordReq struct {
	SessionID             string `json:"sessionId,omitempty"`
	Password              string `json:"password"`
	Description           string `json:"description,omitempty"`
	DurationSec           int64  `json:"durationSec"`
	TargetChannelID       uint64 `json:"targetChannelId,omitempty"`
	TargetChannelPassword string `json:"targetChannelPassword,omitempty"`
}

// DeleteTempPasswordReq removes a temporary server password.
type DeleteTempPasswordReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Password  string `json:"password"`
}

// --- Server Log Viewer DTOs ---

// ServerLogEntryDTO wraps a single line from notifyserverlog.
type ServerLogEntryDTO struct {
	Line string `json:"line"`
}

// ViewServerLogReq queries a bounded page of virtual server or instance logs.
type ViewServerLogReq struct {
	SessionID   string  `json:"sessionId,omitempty"`
	Lines       uint32  `json:"lines,omitempty"`
	Reverse     bool    `json:"reverse,omitempty"`
	InstanceLog bool    `json:"instanceLog,omitempty"`
	BeginPos    *uint64 `json:"beginPos,omitempty"`
}

// ViewServerLogResp returns server log lines and pagination offsets.
type ViewServerLogResp struct {
	SessionID string              `json:"sessionId"`
	Entries   []ServerLogEntryDTO `json:"entries"`
	LastPos   uint64              `json:"lastPos"`
	FileSize  uint64              `json:"fileSize"`
}

// --- Bulk Ban Management DTOs ---

// DeleteAllBansReq removes all active ban rules on the virtual server.
type DeleteAllBansReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// --- ConnectionService Ops Methods ---

// ListComplains lists complaints on the virtual server (optionally filtered by TargetClientDBID).
func (s *ConnectionService) ListComplains(ctx context.Context, req ListComplainsReq) (ListComplainsResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ListComplainsResp{}, err
	}
	rows, err := sess.cli.ListComplains(ctx, protocol.ClientDbId(req.TargetClientDBID))
	if err != nil {
		return ListComplainsResp{}, mapError(err)
	}
	out := make([]ComplainEntryDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, ComplainEntryDTO{
			TargetClientDBID: uint64(r.TargetClientDbId),
			TargetName:       r.TargetName,
			FromClientDBID:   uint64(r.FromClientDbId),
			FromName:         r.FromName,
			Message:          r.Message,
			CreatedAt:        r.Timestamp.Time(),
		})
	}
	return ListComplainsResp{SessionID: sess.id, Complains: out}, nil
}

// AddComplain files a complaint against TargetClientDBID.
func (s *ConnectionService) AddComplain(ctx context.Context, req AddComplainReq) (AckResp, error) {
	msg := strings.TrimSpace(req.Message)
	if req.TargetClientDBID == 0 {
		return AckResp{}, invalidArg("targetClientDbId is required")
	}
	if msg == "" || !utf8.ValidString(msg) || strings.ContainsRune(msg, 0) || utf8.RuneCountInString(msg) > 512 {
		return AckResp{}, invalidArg("message must be 1..512 valid UTF-8 characters")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.AddComplain(ctx, protocol.ClientDbId(req.TargetClientDBID), msg); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// DeleteComplain deletes a single complaint by target and author database IDs.
func (s *ConnectionService) DeleteComplain(ctx context.Context, req DeleteComplainReq) (AckResp, error) {
	if req.TargetClientDBID == 0 || req.FromClientDBID == 0 {
		return AckResp{}, invalidArg("targetClientDbId and fromClientDbId are required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteComplain(ctx, protocol.ClientDbId(req.TargetClientDBID), protocol.ClientDbId(req.FromClientDBID)); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// DeleteAllComplains deletes all complaints targeting TargetClientDBID.
func (s *ConnectionService) DeleteAllComplains(ctx context.Context, req DeleteAllComplainsReq) (AckResp, error) {
	if req.TargetClientDBID == 0 {
		return AckResp{}, invalidArg("targetClientDbId is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteAllComplains(ctx, protocol.ClientDbId(req.TargetClientDBID)); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// ListTempPasswords lists active temporary server passwords.
// Callers must not log raw password values returned for admin management/deletion.
func (s *ConnectionService) ListTempPasswords(ctx context.Context, req ListTempPasswordsReq) (ListTempPasswordsResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ListTempPasswordsResp{}, err
	}
	rows, err := sess.cli.ListTempPasswords(ctx)
	if err != nil {
		return ListTempPasswordsResp{}, mapError(err)
	}
	out := make([]TempPasswordEntryDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, TempPasswordEntryDTO{
			Nickname:                 r.Nickname,
			UID:                      string(r.Uid),
			Description:              r.Description,
			Password:                 r.PasswordClear,
			StartAt:                  r.Start.Time(),
			EndAt:                    r.End.Time(),
			TargetChannelID:          uint64(r.TargetChannelId),
			HasTargetChannelPassword: r.TargetChannelPassword != "",
		})
	}
	return ListTempPasswordsResp{SessionID: sess.id, Passwords: out}, nil
}

// AddTempPassword creates a temporary server password with bounded duration.
func (s *ConnectionService) AddTempPassword(ctx context.Context, req AddTempPasswordReq) (AckResp, error) {
	if strings.TrimSpace(req.Password) == "" || !utf8.ValidString(req.Password) || strings.ContainsAny(req.Password, "\r\n\x00") {
		return AckResp{}, invalidArg("password is required and must not contain control characters")
	}
	if req.DurationSec <= 0 || req.DurationSec > client.MaxTempPasswordDurationSec {
		return AckResp{}, invalidArg("durationSec must be between 1 and %d", client.MaxTempPasswordDurationSec)
	}
	if !utf8.ValidString(req.Description) || strings.ContainsAny(req.Description, "\r\n\x00") {
		return AckResp{}, invalidArg("description must be valid UTF-8 without newlines or NUL bytes")
	}
	if req.TargetChannelPassword != "" {
		if req.TargetChannelID == 0 {
			return AckResp{}, invalidArg("targetChannelId is required when targetChannelPassword is set")
		}
		if !utf8.ValidString(req.TargetChannelPassword) || strings.ContainsAny(req.TargetChannelPassword, "\r\n\x00") {
			return AckResp{}, invalidArg("targetChannelPassword must be valid UTF-8 without newlines or NUL bytes")
		}
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.AddTempPassword(ctx, client.TempPasswordAddParams{
		Password:              req.Password,
		Description:           req.Description,
		DurationSec:           req.DurationSec,
		TargetChannelID:       protocol.ChannelId(req.TargetChannelID),
		TargetChannelPassword: req.TargetChannelPassword,
	}); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// DeleteTempPassword removes a temporary server password.
func (s *ConnectionService) DeleteTempPassword(ctx context.Context, req DeleteTempPasswordReq) (AckResp, error) {
	if strings.TrimSpace(req.Password) == "" || !utf8.ValidString(req.Password) || strings.ContainsAny(req.Password, "\r\n\x00") {
		return AckResp{}, invalidArg("password is required and must not contain control characters")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteTempPassword(ctx, req.Password); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// ViewServerLog fetches a bounded page of server or instance log entries.
func (s *ConnectionService) ViewServerLog(ctx context.Context, req ViewServerLogReq) (ViewServerLogResp, error) {
	if req.Lines > client.MaxServerLogLines {
		return ViewServerLogResp{}, invalidArg("lines must be between 0 and %d", client.MaxServerLogLines)
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ViewServerLogResp{}, err
	}
	res, err := sess.cli.ViewServerLog(ctx, client.ServerLogQuery{
		Lines:       req.Lines,
		Reverse:     req.Reverse,
		InstanceLog: req.InstanceLog,
		BeginPos:    req.BeginPos,
	})
	if err != nil {
		if errors.Is(err, client.ErrServerLogTooLarge) {
			return ViewServerLogResp{}, newError(ErrCodeInternal, err.Error(), err)
		}
		return ViewServerLogResp{}, mapError(err)
	}
	entries := make([]ServerLogEntryDTO, 0, len(res.Entries))
	for _, e := range res.Entries {
		entries = append(entries, ServerLogEntryDTO{Line: e.Log})
	}
	return ViewServerLogResp{
		SessionID: sess.id,
		Entries:   entries,
		LastPos:   res.LastPos,
		FileSize:  res.FileSize,
	}, nil
}

// DeleteAllBans removes all active ban rules on the virtual server.
func (s *ConnectionService) DeleteAllBans(ctx context.Context, req DeleteAllBansReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteAllBans(ctx); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}
