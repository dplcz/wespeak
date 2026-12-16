package protocol

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ts3client/internal/command"
)

// Domain identifier and value types referenced by tsdeclarations/Messages.toml and Book.toml.
type (
	ClientId       uint16
	ClientDbId     uint64
	ChannelId      uint64
	ServerGroupId  uint64
	ChannelGroupId uint64
	IconId         uint32
	PermissionId   uint32
	Uid            string
	IpAddr         string
	Ts3ErrorCode   = ErrorCode
)

// ClientType distinguishes regular voice clients from ServerQuery clients.
type ClientType uint8

const (
	ClientTypeNormal ClientType = 0
	ClientTypeQuery  ClientType = 1
)

func (t ClientType) String() string {
	switch t {
	case ClientTypeNormal:
		return "Normal"
	case ClientTypeQuery:
		return "Query"
	default:
		return fmt.Sprintf("ClientType(%d)", uint8(t))
	}
}

// DateTime is a Unix timestamp in seconds (0 indicates unset/none).
type DateTime int64

func (d DateTime) Time() time.Time {
	if d == 0 {
		return time.Time{}
	}
	return time.Unix(int64(d), 0).UTC()
}

// DurationSeconds is a signed duration in seconds (TS3 uses -1 for sentinel values like seconds_empty).
type DurationSeconds int64

func (d DurationSeconds) Duration() time.Duration {
	return time.Duration(d) * time.Second
}

// DurationMilliseconds is a duration in integer milliseconds.
type DurationMilliseconds int64

func (d DurationMilliseconds) Duration() time.Duration {
	return time.Duration(d) * time.Millisecond
}

// DurationMillisecondsFloat is a duration in fractional milliseconds (e.g. ping RTT).
type DurationMillisecondsFloat float64

func (d DurationMillisecondsFloat) Duration() time.Duration {
	return time.Duration(float64(d) * float64(time.Millisecond))
}

// S2CMessage is implemented by all generated server-to-client message structs.
type S2CMessage interface {
	CommandName() string
}

// C2SMessage is implemented by all generated client-to-server command structs.
type C2SMessage interface {
	CommandName() string
	IsLow() bool
	Encode() *command.Command
	EncodeString() string
}

// TS3Error is a rich protocol error returned by the TS3 server in an `error` response.
// It unwraps to Code (ErrorCode), enabling `errors.Is(err, protocol.ErrChannelInvalidPassword)`.
type TS3Error struct {
	Code               ErrorCode     `json:"code"`
	Message            string        `json:"message"`
	ExtraMessage       string        `json:"extraMessage,omitempty"`
	FailedPermissionID *PermissionId `json:"failedPermissionId,omitempty"`
	ReturnCode         string        `json:"returnCode,omitempty"`
}

func (e *TS3Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ts3 error %d (%s)", uint16(e.Code), e.Code.Name())
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if e.ExtraMessage != "" {
		fmt.Fprintf(&b, " [%s]", e.ExtraMessage)
	}
	if e.FailedPermissionID != nil {
		fmt.Fprintf(&b, " (failed_permid=%d)", *e.FailedPermissionID)
	}
	return b.String()
}

// Unwrap returns the underlying ErrorCode so errors.Is(err, protocol.ErrXxx) works directly.
func (e *TS3Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Code
}

// FloodRetryAfter extracts a suggested retry backoff from ErrClientIsFlooding (524) extra_msg
// payloads such as "you may retry in 2 seconds" or "retry in 500 ms".
func (e *TS3Error) FloodRetryAfter() (time.Duration, bool) {
	if e == nil || e.Code != ErrClientIsFlooding {
		return 0, false
	}
	return parseFloodRetryHint(e.ExtraMessage + " " + e.Message)
}

func parseFloodRetryHint(text string) (time.Duration, bool) {
	lower := strings.ToLower(text)
	idx := strings.Index(lower, "retry in ")
	if idx < 0 {
		return 0, false
	}
	rest := strings.TrimSpace(lower[idx+len("retry in "):])
	if rest == "" {
		return 0, false
	}
	// Parse leading integer or decimal number.
	end := 0
	for end < len(rest) && ((rest[end] >= '0' && rest[end] <= '9') || rest[end] == '.') {
		end++
	}
	if end == 0 {
		return 0, false
	}
	val, err := strconv.ParseFloat(rest[:end], 64)
	if err != nil || val <= 0 {
		return 0, false
	}
	unit := strings.TrimSpace(rest[end:])
	switch {
	case strings.HasPrefix(unit, "ms"), strings.HasPrefix(unit, "millisecond"):
		return time.Duration(val * float64(time.Millisecond)), true
	case strings.HasPrefix(unit, "s"), strings.HasPrefix(unit, "sec"), unit == "":
		return time.Duration(val * float64(time.Second)), true
	default:
		return time.Duration(val * float64(time.Second)), true
	}
}

// ToError converts a CommandError message into a *TS3Error, returning nil when Id == ErrOk.
func (m *CommandError) ToError() *TS3Error {
	if m == nil || m.Id == ErrOk {
		return nil
	}
	err := &TS3Error{
		Code:    m.Id,
		Message: m.Message,
	}
	if m.ExtraMessage != nil {
		err.ExtraMessage = *m.ExtraMessage
	}
	if m.MissingPermissionId != nil {
		pid := *m.MissingPermissionId
		err.FailedPermissionID = &pid
	}
	if m.ReturnCode != nil {
		err.ReturnCode = *m.ReturnCode
	}
	return err
}

// Ptr returns a pointer to v, useful for populating optional fields on C2S messages.
func Ptr[T any](v T) *T {
	return &v
}

// --- Internal helpers used by generated parsers/encoders ---

func lookupField(row, inherited command.Row, key string) (string, bool) {
	if v, ok := row.Get(key); ok {
		return v, true
	}
	if inherited != nil {
		return inherited.Get(key)
	}
	return "", false
}

func parseBool(s string) (bool, error) {
	s = strings.TrimSpace(s)
	switch s {
	case "", "0", "false", "False", "FALSE":
		return false, nil
	case "1", "true", "True", "TRUE":
		return true, nil
	default:
		return false, fmt.Errorf("invalid bool %q", s)
	}
}

func parseSigned[T ~int8 | ~int16 | ~int32 | ~int64](s string, bitSize int) (T, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(s, 10, bitSize)
	if err != nil {
		return 0, fmt.Errorf("invalid int%d %q: %w", bitSize, s, err)
	}
	return T(v), nil
}

func parseUnsigned[T ~uint8 | ~uint16 | ~uint32 | ~uint64](s string, bitSize int) (T, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(s, 10, bitSize)
	if err == nil {
		return T(v), nil
	}
	// TS3 servers occasionally send -1 for unsigned quota/limit fields (e.g. channel_storage_quota=-1).
	if strings.HasPrefix(s, "-") {
		if sv, serr := strconv.ParseInt(s, 10, 64); serr == nil {
			return T(sv), nil
		}
	}
	return 0, fmt.Errorf("invalid uint%d %q: %w", bitSize, s, err)
}

func parseIconId(s string) (IconId, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if u, err := strconv.ParseUint(s, 10, 32); err == nil {
		return IconId(u), nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid IconId %q: %w", s, err)
	}
	return IconId(uint32(int32(v))), nil
}

func parseFloat[T ~float32 | ~float64](s string, bitSize int) (T, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, bitSize)
	if err != nil {
		return 0, fmt.Errorf("invalid float%d %q: %w", bitSize, s, err)
	}
	return T(v), nil
}

func parseArray[T any](raw string, elemFn func(string) (T, error)) ([]T, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]T, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := elemFn(part)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func formatArray[T any](items []T, elemFn func(T) string) string {
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = elemFn(it)
	}
	return strings.Join(parts, ",")
}

func formatInt(v int64) string {
	return strconv.FormatInt(v, 10)
}

func formatUint(v uint64) string {
	return strconv.FormatUint(v, 10)
}

func appendFieldString(row command.Row, key, val string) command.Row {
	return append(row, command.Field{
		Key:      key,
		Value:    val,
		HasValue: val != "",
	})
}

func appendFieldBool(row command.Row, key string, val bool) command.Row {
	s := "0"
	if val {
		s = "1"
	}
	return append(row, command.Field{Key: key, Value: s, HasValue: true})
}

func appendFieldInt(row command.Row, key string, val int64) command.Row {
	return append(row, command.Field{Key: key, Value: strconv.FormatInt(val, 10), HasValue: true})
}

func appendFieldUint(row command.Row, key string, val uint64) command.Row {
	return append(row, command.Field{Key: key, Value: strconv.FormatUint(val, 10), HasValue: true})
}

func appendFieldFloat(row command.Row, key string, val float64) command.Row {
	return append(row, command.Field{Key: key, Value: strconv.FormatFloat(val, 'f', 4, 64), HasValue: true})
}
