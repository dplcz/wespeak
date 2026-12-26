package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"ts3client/protocol"
)

const (
	// MaxTempPasswordDurationSec caps temporary server passwords at 365 days.
	MaxTempPasswordDurationSec int64 = 365 * 24 * 60 * 60
	// DefaultServerLogLines matches the TS3 server default/maximum page size for logview.
	DefaultServerLogLines uint32 = 100
	// MaxServerLogLines is the maximum number of lines requested per logview call.
	MaxServerLogLines uint32 = 100
	// maxServerLogBytes guards against unbounded notifyserverlog payloads.
	maxServerLogBytes = 4 << 20
	// maxComplainMessageRunes bounds complaint messages sent via complainadd.
	maxComplainMessageRunes = 512
)

var (
	// ErrChatTargetNotFound is returned when SendChatClosed cannot find the target client's UID in Book.
	ErrChatTargetNotFound = errors.New("client: chat target client not found or missing UID")
	// ErrServerLogTooLarge is returned when a logview response exceeds maxServerLogBytes.
	ErrServerLogTooLarge = errors.New("client: server log response exceeds maximum size")
)

type opsReadKind uint8

const (
	opsReadComplains opsReadKind = iota + 1
	opsReadTempPasswords
	opsReadLog
)

// Complain, temporary password, and server log responses are unnumbered S2C
// notifications preceding the numbered error acknowledgement. Keep at most one
// read in flight per connection until its acknowledgement completes.
type opsCollector struct {
	pending *opsRead
}

type opsRead struct {
	gen           uint64
	kind          opsReadKind
	done          chan struct{}
	finished      bool
	err           error
	complains     []protocol.ComplainList
	tempPasswords []protocol.ServerTempPasswordList
	logs          []protocol.ServerLog
	logBytes      int
}

func (c *Client) finishOpsReadLocked(r *opsRead, err error) {
	if r == nil || r.finished {
		return
	}
	r.finished = true
	if r.err == nil || errors.Is(err, ErrNotConnected) {
		r.err = err
	}
	if c.ops.pending == r {
		c.ops.pending = nil
	}
	close(r.done)
}

func (c *Client) failPendingOps() {
	c.mu.Lock()
	if c.ops.pending != nil {
		c.finishOpsReadLocked(c.ops.pending, ErrNotConnected)
	}
	c.mu.Unlock()
}

func (c *Client) collectOps(gen uint64, msgs []protocol.S2CMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.ops.pending
	if r == nil || r.gen != gen || c.sessionGen != gen || c.closed {
		return
	}
	for _, msg := range msgs {
		switch m := msg.(type) {
		case *protocol.ComplainList:
			if r.kind == opsReadComplains {
				r.complains = append(r.complains, *m)
			}
		case *protocol.ServerTempPasswordList:
			if r.kind == opsReadTempPasswords {
				r.tempPasswords = append(r.tempPasswords, *m)
			}
		case *protocol.ServerLog:
			if r.kind != opsReadLog || r.err != nil {
				continue
			}
			if r.logBytes+len(m.Log) > maxServerLogBytes {
				r.err = ErrServerLogTooLarge
				r.logs = nil
				continue
			}
			r.logBytes += len(m.Log)
			r.logs = append(r.logs, *m)
		}
	}
}

func (c *Client) readOps(ctx context.Context, kind opsReadKind, msg protocol.C2SMessage) (*opsRead, error) {
	c.mu.Lock()
	gen := c.sessionGen
	for c.ops.pending != nil && c.ops.pending.gen == gen {
		done := c.ops.pending.done
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
		}
		c.mu.Lock()
		gen = c.sessionGen
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if c.closed {
		c.mu.Unlock()
		return nil, ErrClientClosed
	}
	tr := c.tr
	if tr == nil {
		c.mu.Unlock()
		return nil, ErrNotConnected
	}
	r := &opsRead{gen: gen, kind: kind, done: make(chan struct{})}
	c.ops.pending = r
	c.mu.Unlock()

	// Drain unnumbered responses on this transport before permitting another ops
	// read on the same session, even if the caller's context is canceled early.
	go func() {
		readCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := tr.SendMessageAndWait(readCtx, msg)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed || gen != c.sessionGen || c.tr != tr {
			err = ErrNotConnected
		}
		c.finishOpsReadLocked(r, err)
	}()

	select {
	case <-r.done:
		return r, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// --- Chat Lifecycle ---

// SendChatClosed notifies targetClientID that we closed their private chat tab
// using the generated clientchatclosed command (clid + cluid resolved from Book).
//
// Note on clientchatcomposing: protocol/messages_gen.go defines S2C
// ClientChatComposing (notifyclientchatcomposing, already forwarded as
// ChatComposingEvent) and S2C ClientChatClosed (notifyclientchatclosed,
// already forwarded as ChatClosedEvent), plus C2S ClientChatClose
// (clientchatclosed). No generated C2S clientchatcomposing command struct
// exists in this repository, so no composing sender is synthesized here.
func (c *Client) SendChatClosed(ctx context.Context, targetClientID protocol.ClientId) error {
	if targetClientID == 0 {
		return errors.New("client: target client ID is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tr, err := c.activeTransport()
	if err != nil {
		return err
	}
	cl, ok := c.book.Client(targetClientID)
	if !ok || cl.Uid == nil || *cl.Uid == "" {
		return fmt.Errorf("%w: client %d", ErrChatTargetNotFound, targetClientID)
	}
	return tr.SendMessageAndWait(ctx, &protocol.ClientChatClose{
		ClientId:  targetClientID,
		ClientUid: *cl.Uid,
	})
}

// --- Complaints ---

// ListComplains lists complaints on the virtual server. A zero targetClientDBID
// lists all complaints; a positive ID filters to complaints targeting that client.
// ErrDatabaseEmptyResult is normalized to an empty slice with nil error.
func (c *Client) ListComplains(ctx context.Context, targetClientDBID protocol.ClientDbId) ([]protocol.ComplainList, error) {
	req := &protocol.ComplainListRequest{}
	if targetClientDBID != 0 {
		req.TargetClientDbId = protocol.Ptr(targetClientDBID)
	}
	r, err := c.readOps(ctx, opsReadComplains, req)
	if isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.complains, nil
}

// AddComplain submits a complaint against targetClientDBID.
func (c *Client) AddComplain(ctx context.Context, targetClientDBID protocol.ClientDbId, message string) error {
	if targetClientDBID == 0 {
		return errors.New("client: target client database ID is required")
	}
	msg := strings.TrimSpace(message)
	if msg == "" || !utf8.ValidString(msg) || strings.ContainsRune(msg, 0) || utf8.RuneCountInString(msg) > maxComplainMessageRunes {
		return fmt.Errorf("client: complaint message must be 1..%d valid UTF-8 characters without NUL bytes", maxComplainMessageRunes)
	}
	return c.SendMessageAndWait(ctx, &protocol.ComplainAdd{
		TargetClientDbId: targetClientDBID,
		Message:          msg,
	})
}

// DeleteComplain removes the complaint filed by fromClientDBID against targetClientDBID.
func (c *Client) DeleteComplain(ctx context.Context, targetClientDBID, fromClientDBID protocol.ClientDbId) error {
	if targetClientDBID == 0 {
		return errors.New("client: target client database ID is required")
	}
	if fromClientDBID == 0 {
		return errors.New("client: invoker client database ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.ComplainDel{
		TargetClientDbId: targetClientDBID,
		FromClientDbId:   fromClientDBID,
	})
}

// DeleteAllComplains removes all complaints targeting targetClientDBID.
func (c *Client) DeleteAllComplains(ctx context.Context, targetClientDBID protocol.ClientDbId) error {
	if targetClientDBID == 0 {
		return errors.New("client: target client database ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.ComplainDelAll{
		TargetClientDbId: targetClientDBID,
	})
}

// --- Temporary Server Passwords ---

// TempPasswordAddParams configures servertemppasswordadd.
// Passwords must never be logged; TS3 errors are sanitized via privilegeKeyError.
type TempPasswordAddParams struct {
	Password              string
	Description           string
	DurationSec           int64
	TargetChannelID       protocol.ChannelId
	TargetChannelPassword string
}

func validateTempSecret(value, field string) error {
	if strings.TrimSpace(value) == "" || !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n\x00") {
		return fmt.Errorf("client: invalid %s", field)
	}
	return nil
}

// ListTempPasswords lists active temporary server passwords.
// ErrDatabaseEmptyResult is normalized to an empty slice with nil error.
// Returned entries include pw_clear as supplied by TS3 for admin management and
// deletion; callers must not log raw password values.
func (c *Client) ListTempPasswords(ctx context.Context) ([]protocol.ServerTempPasswordList, error) {
	r, err := c.readOps(ctx, opsReadTempPasswords, &protocol.ServerTempPasswordListRequest{})
	if isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult) {
		return nil, nil
	}
	if err != nil {
		return nil, privilegeKeyError(err)
	}
	return r.tempPasswords, nil
}

// AddTempPassword creates a temporary server password with a bounded positive duration.
func (c *Client) AddTempPassword(ctx context.Context, params TempPasswordAddParams) error {
	if err := validateTempSecret(params.Password, "temporary password"); err != nil {
		return err
	}
	if params.DurationSec <= 0 || params.DurationSec > MaxTempPasswordDurationSec {
		return fmt.Errorf("client: temporary password duration must be between 1 and %d seconds", MaxTempPasswordDurationSec)
	}
	if !utf8.ValidString(params.Description) || strings.ContainsAny(params.Description, "\r\n\x00") {
		return errors.New("client: invalid temporary password description")
	}
	if params.TargetChannelPassword != "" {
		if params.TargetChannelID == 0 {
			return errors.New("client: target channel ID is required when target channel password is set")
		}
		if !utf8.ValidString(params.TargetChannelPassword) || strings.ContainsAny(params.TargetChannelPassword, "\r\n\x00") {
			return errors.New("client: invalid target channel password")
		}
	}
	if err := c.SendMessageAndWait(ctx, &protocol.ServerTempPasswordAdd{
		Password:              params.Password,
		Description:           params.Description,
		Duration:              protocol.DurationSeconds(params.DurationSec),
		TargetChannelId:       params.TargetChannelID,
		TargetChannelPassword: params.TargetChannelPassword,
	}); err != nil {
		return privilegeKeyError(err)
	}
	return nil
}

// DeleteTempPassword deletes the temporary server password matching password.
func (c *Client) DeleteTempPassword(ctx context.Context, password string) error {
	if err := validateTempSecret(password, "temporary password"); err != nil {
		return err
	}
	if err := c.SendMessageAndWait(ctx, &protocol.ServerTempPasswordDel{
		Password: password,
	}); err != nil {
		return privilegeKeyError(err)
	}
	return nil
}

// --- Server Log Viewer ---

// ServerLogQuery specifies bounded parameters for ViewServerLog.
// A zero Lines value defaults to DefaultServerLogLines (100).
type ServerLogQuery struct {
	Lines       uint32
	Reverse     bool
	InstanceLog bool
	BeginPos    *uint64
}

// ServerLogResult holds notifyserverlog rows and pagination cursors.
type ServerLogResult struct {
	Entries  []protocol.ServerLog
	LastPos  uint64
	FileSize uint64
}

// ViewServerLog fetches up to MaxServerLogLines server log entries via logview.
// ErrDatabaseEmptyResult is normalized to an empty result with nil error.
func (c *Client) ViewServerLog(ctx context.Context, q ServerLogQuery) (ServerLogResult, error) {
	lines := q.Lines
	if lines == 0 {
		lines = DefaultServerLogLines
	}
	if lines > MaxServerLogLines {
		return ServerLogResult{}, fmt.Errorf("client: log lines must be between 1 and %d", MaxServerLogLines)
	}
	req := &protocol.LogView{
		Lines:       protocol.Ptr(lines),
		Reverse:     protocol.Ptr(q.Reverse),
		InstanceLog: protocol.Ptr(q.InstanceLog),
		Offset:      q.BeginPos,
	}
	r, err := c.readOps(ctx, opsReadLog, req)
	if isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult) {
		return ServerLogResult{}, nil
	}
	if err != nil {
		return ServerLogResult{}, err
	}
	out := ServerLogResult{Entries: r.logs}
	for _, entry := range r.logs {
		if entry.LastOffset != 0 {
			out.LastPos = entry.LastOffset
		}
		if entry.FileSize != 0 {
			out.FileSize = entry.FileSize
		}
	}
	return out, nil
}

// --- Bulk Ban Management ---

// DeleteAllBans removes all active ban rules from the virtual server via bandelall.
func (c *Client) DeleteAllBans(ctx context.Context) error {
	return c.SendMessageAndWait(ctx, &protocol.BanDelAll{})
}
