package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"ts3client/client"
)

// ClientRecordDTO never carries a last IP or connection credentials.
type ClientRecordDTO struct {
	DatabaseID     uint64 `json:"databaseId"`
	ClientID       uint16 `json:"clientId,omitempty"`
	UID            string `json:"uid,omitempty"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	HasDescription bool   `json:"hasDescription"`
	Created        int64  `json:"created,omitempty"`
	LastConnected  int64  `json:"lastConnected,omitempty"`
	Connections    uint32 `json:"connections,omitempty"`
}

type ListClientDBReq struct {
	SessionID string `json:"sessionId"`
	Mode      string `json:"mode,omitempty"`    // nickname (default), uid, online, online_uid
	Pattern   string `json:"pattern,omitempty"` // empty nickname lists the database
	Offset    uint32 `json:"offset,omitempty"`
	Limit     uint32 `json:"limit,omitempty"`
}

type ListClientDBResp struct {
	Clients     []ClientRecordDTO `json:"clients"`
	HasMore     bool              `json:"hasMore"`
	VisibleOnly bool              `json:"visibleOnly"`
}

type LookupClientReq struct {
	SessionID  string `json:"sessionId"`
	DatabaseID uint64 `json:"databaseId,omitempty"`
	ClientID   uint16 `json:"clientId,omitempty"`
	UID        string `json:"uid,omitempty"`
}

type FindChannelsReq struct {
	SessionID string `json:"sessionId"`
	Pattern   string `json:"pattern"`
}

type ChannelMatchDTO struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
}

type FindChannelsResp struct {
	Channels    []ChannelMatchDTO `json:"channels"`
	VisibleOnly bool              `json:"visibleOnly"`
}

type EditClientDBReq struct {
	SessionID   string `json:"sessionId"`
	DatabaseID  uint64 `json:"databaseId"`
	UID         string `json:"uid"`
	Description string `json:"description"`
}

type DeleteClientDBReq struct {
	SessionID  string `json:"sessionId"`
	DatabaseID uint64 `json:"databaseId"`
	UID        string `json:"uid"`
}

func directoryError(err error) error {
	switch {
	case errors.Is(err, client.ErrDirectoryNotFound):
		return newError(ErrCodeNotFound, "未找到该成员", err)
	case errors.Is(err, client.ErrDirectoryRecord):
		return newError(ErrCodeInvalidArgument, "成员信息不完整或已变化，请重新查询", err)
	case errors.Is(err, client.ErrDirectoryOnline):
		return newError(ErrCodeInvalidArgument, "无法删除在线成员", err)
	case errors.Is(err, client.ErrDirectoryLimit):
		return newError(ErrCodeInvalidArgument, "匹配结果过多，请缩小检索范围", err)
	}
	return mapError(err)
}

func memberDTO(m client.DirectoryMember) ClientRecordDTO {
	return ClientRecordDTO{DatabaseID: m.DatabaseID, ClientID: m.ClientID, UID: m.UID, Name: m.Name, Description: m.Description, HasDescription: m.HasDescription, Created: m.Created, LastConnected: m.LastConnected, Connections: m.Connections}
}

func validDirectoryText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= 255
}

func (s *ConnectionService) ListClientDB(ctx context.Context, req ListClientDBReq) (ListClientDBResp, error) {
	req.Pattern = strings.TrimSpace(req.Pattern)
	if req.Mode == "" {
		req.Mode = "nickname"
	}
	switch req.Mode {
	case "nickname", "uid", "online", "online_uid":
	default:
		return ListClientDBResp{}, invalidArg("unknown client search mode")
	}
	if !validDirectoryText(req.Pattern) || req.Mode != "nickname" && req.Pattern == "" {
		return ListClientDBResp{}, invalidArg("请输入不超过 255 个字符的昵称或 UID")
	}
	if req.Limit == 0 {
		req.Limit = 25
	}
	if req.Limit > 99 || uint64(req.Offset)+uint64(req.Limit) >= 1<<32 {
		return ListClientDBResp{}, invalidArg("invalid page size or offset")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ListClientDBResp{}, err
	}
	// Ask for one extra row to distinguish a full final page without another round trip.
	rows, visible, err := sess.cli.ListClientDB(ctx, req.Mode, req.Pattern, req.Offset, req.Limit+1)
	if err != nil {
		return ListClientDBResp{}, directoryError(err)
	}
	if req.Pattern != "" {
		// Only clientdblist supports server-side start/duration.
		rows = rows[min(uint64(req.Offset), uint64(len(rows))):]
	}
	size := min(len(rows), int(req.Limit))
	out := ListClientDBResp{VisibleOnly: visible, HasMore: len(rows) > size, Clients: make([]ClientRecordDTO, size)}
	for i, row := range rows[:size] {
		out.Clients[i] = memberDTO(row)
	}
	return out, nil
}

func (s *ConnectionService) LookupClient(ctx context.Context, req LookupClientReq) (ClientRecordDTO, error) {
	req.UID = strings.TrimSpace(req.UID)
	if !validDirectoryText(req.UID) || req.DatabaseID == 0 && req.ClientID == 0 && req.UID == "" {
		return ClientRecordDTO{}, invalidArg("缺少有效的数据库 ID、在线 ID 或 UID")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ClientRecordDTO{}, err
	}
	row, err := sess.cli.LookupClient(ctx, req.DatabaseID, req.UID, req.ClientID)
	if err != nil {
		return ClientRecordDTO{}, directoryError(err)
	}
	return memberDTO(row), nil
}

func (s *ConnectionService) FindChannels(ctx context.Context, req FindChannelsReq) (FindChannelsResp, error) {
	req.Pattern = strings.TrimSpace(req.Pattern)
	if req.Pattern == "" || !validDirectoryText(req.Pattern) {
		return FindChannelsResp{}, invalidArg("请输入不超过 255 个字符的频道名称")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return FindChannelsResp{}, err
	}
	rows, visible, err := sess.cli.FindChannels(ctx, req.Pattern)
	if err != nil {
		return FindChannelsResp{}, directoryError(err)
	}
	out := FindChannelsResp{Channels: make([]ChannelMatchDTO, 0, len(rows)), VisibleOnly: visible}
	for _, ch := range rows {
		out.Channels = append(out.Channels, ChannelMatchDTO{ID: uint64(ch.ChannelId), Name: ch.Name})
	}
	return out, nil
}

func (s *ConnectionService) EditClientDB(ctx context.Context, req EditClientDBReq) (AckResp, error) {
	if !validDirectoryText(req.Description) {
		return AckResp{}, invalidArg("描述不能超过 255 个字符")
	}
	return s.updateClientDB(ctx, req.SessionID, req.DatabaseID, req.UID, &req.Description)
}

func (s *ConnectionService) DeleteClientDB(ctx context.Context, req DeleteClientDBReq) (AckResp, error) {
	return s.updateClientDB(ctx, req.SessionID, req.DatabaseID, req.UID, nil)
}

func (s *ConnectionService) updateClientDB(ctx context.Context, sessionID string, id uint64, uid string, description *string) (AckResp, error) {
	if sessionID == "" || id == 0 || strings.TrimSpace(uid) == "" || !validDirectoryText(uid) {
		return AckResp{}, invalidArg("session ID, database ID and UID are required")
	}
	sess, err := s.app.requireSession(sessionID)
	if err != nil {
		return AckResp{}, err
	}
	if description == nil {
		err = sess.cli.DeleteClientDB(ctx, id, uid)
	} else {
		err = sess.cli.EditClientDB(ctx, id, uid, *description)
	}
	if err != nil {
		return AckResp{}, directoryError(err)
	}
	return AckResp{OK: true}, nil
}
