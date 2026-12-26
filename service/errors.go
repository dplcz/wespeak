package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/transport"
	"ts3client/voice/audio"
	"ts3client/voice/btaudio"
	vproto "ts3client/voice/protocol"
)

// ErrorCode classifies all errors returned by service methods into stable, frontend-friendly codes.
type ErrorCode string

const (
	ErrCodeInvalidArgument      ErrorCode = "INVALID_ARGUMENT"
	ErrCodeNotFound             ErrorCode = "NOT_FOUND"
	ErrCodeAlreadyExists        ErrorCode = "ALREADY_EXISTS"
	ErrCodeNotConnected         ErrorCode = "NOT_CONNECTED"
	ErrCodeAlreadyConnected     ErrorCode = "ALREADY_CONNECTED"
	ErrCodeSessionMismatch      ErrorCode = "SESSION_MISMATCH"
	ErrCodeTS3PermissionDenied  ErrorCode = "TS3_PERMISSION_DENIED"
	ErrCodeTS3Flooding          ErrorCode = "TS3_FLOODING"
	ErrCodeTS3InvalidPassword     ErrorCode = "TS3_INVALID_PASSWORD"
	ErrCodeTS3InvalidPrivilegeKey ErrorCode = "TS3_INVALID_PRIVILEGE_KEY"
	ErrCodeHostMessageQuit        ErrorCode = "HOST_MESSAGE_QUIT"
	ErrCodeTS3Error               ErrorCode = "TS3_ERROR"
	ErrCodeAudioUnavailable     ErrorCode = "AUDIO_UNAVAILABLE"
	ErrCodeMicrophonePermission ErrorCode = "MICROPHONE_PERMISSION"
	ErrCodeBluetoothUnavailable ErrorCode = "BLUETOOTH_UNAVAILABLE"
	ErrCodeVLANUnsupported      ErrorCode = "VLAN_UNSUPPORTED"
	ErrCodeVLANRequiresAdmin    ErrorCode = "VLAN_REQUIRES_ADMIN"
	ErrCodeVLANWintunVerify     ErrorCode = "VLAN_WINTUN_VERIFICATION_FAILED"
	ErrCodeVLANDisabled         ErrorCode = "VLAN_DISABLED"
	ErrCodeCanceled             ErrorCode = "CANCELED"
	ErrCodeTimeout              ErrorCode = "TIMEOUT"
	ErrCodeUpdateCheckFailed    ErrorCode = "UPDATE_CHECK_FAILED"
	ErrCodeUpdateVerifyFailed   ErrorCode = "UPDATE_VERIFY_FAILED"
	ErrCodeUpdateDownloadFailed ErrorCode = "UPDATE_DOWNLOAD_FAILED"
	ErrCodeUpdateDirReadOnly    ErrorCode = "UPDATE_DIR_READONLY"
	ErrCodeUpdateApplyFailed    ErrorCode = "UPDATE_APPLY_FAILED"
	ErrCodeInternal             ErrorCode = "INTERNAL"
)

// Error is the unified structured error returned by every service method.
// Its Error() string uses a deterministic "[CODE] message" format so frameworks such as
// egoist/mygo (which surface Go error.Error() via JS CallError.message) preserve machine-readable codes.
type Error struct {
	Code         ErrorCode `json:"code"`
	Message      string    `json:"message"`
	TS3Code      uint16    `json:"ts3Code,omitempty"`
	RetryAfterMs int64     `json:"retryAfterMs,omitempty"`
	ServerName   string    `json:"serverName,omitempty"`
	HostMessage  string    `json:"hostMessage,omitempty"`
	Cause        error     `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s", e.Code, e.Message)
	if e.TS3Code != 0 || e.RetryAfterMs > 0 {
		var parts []string
		if e.TS3Code != 0 {
			parts = append(parts, fmt.Sprintf("ts3_code=%d", e.TS3Code))
		}
		if e.RetryAfterMs > 0 {
			parts = append(parts, fmt.Sprintf("retry_after_ms=%d", e.RetryAfterMs))
		}
		fmt.Fprintf(&b, " (%s)", strings.Join(parts, ", "))
	}
	return b.String()
}

// Unwrap exposes the underlying error for Go callers using errors.Is / errors.As.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is allows matching against a sentinel *service.Error by Code.
func (e *Error) Is(target error) bool {
	if e == nil {
		return false
	}
	t, ok := target.(*Error)
	if !ok || t == nil {
		return false
	}
	return t.Code != "" && e.Code == t.Code
}

// CodeOf extracts the ErrorCode from err, or ErrCodeInternal if err is not a *service.Error.
func CodeOf(err error) ErrorCode {
	if err == nil {
		return ""
	}
	var se *Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ErrCodeInternal
}

func newError(code ErrorCode, msg string, cause error) *Error {
	return &Error{
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}

func invalidArg(format string, args ...any) *Error {
	return &Error{
		Code:    ErrCodeInvalidArgument,
		Message: fmt.Sprintf(format, args...),
	}
}

// mapError converts internal core/protocol/storage/voice errors into a structured *service.Error.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	var existing *Error
	if errors.As(err, &existing) {
		return existing
	}

	var tsErr *protocol.TS3Error
	if errors.As(err, &tsErr) {
		se := &Error{
			Code:    classifyTS3ErrorCode(tsErr.Code),
			Message: tsErr.Error(),
			TS3Code: uint16(tsErr.Code),
			Cause:   err,
		}
		if retry, ok := tsErr.FloodRetryAfter(); ok {
			se.RetryAfterMs = retry.Milliseconds()
		}
		return se
	}

	var quitErr *client.HostMessageQuitError
	if errors.As(err, &quitErr) {
		msg := quitErr.HostMessage
		if msg == "" {
			msg = "server requested disconnect"
		}
		return &Error{
			Code:        ErrCodeHostMessageQuit,
			Message:     msg,
			ServerName:  quitErr.ServerName,
			HostMessage: quitErr.HostMessage,
			Cause:       err,
		}
	}

	switch {
	case errors.Is(err, context.Canceled):
		return newError(ErrCodeCanceled, "operation canceled", err)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, btaudio.ErrOpenTimedOut):
		return newError(ErrCodeTimeout, err.Error(), err)
	case errors.Is(err, client.ErrNotConnected), errors.Is(err, client.ErrClientClosed), errors.Is(err, transport.ErrConnectionClosed):
		return newError(ErrCodeNotConnected, err.Error(), err)
	case errors.Is(err, client.ErrAlreadyConnected):
		return newError(ErrCodeAlreadyConnected, err.Error(), err)
	case errors.Is(err, client.ErrChannelNotFound), errors.Is(err, storage.ErrNotFound), errors.Is(err, audio.ErrDeviceNotFound), errors.Is(err, btaudio.ErrDeviceNotFound):
		return newError(ErrCodeNotFound, err.Error(), err)
	case errors.Is(err, storage.ErrAlreadyExists):
		return newError(ErrCodeAlreadyExists, err.Error(), err)
	case errors.Is(err, storage.ErrInvalidArgument), errors.Is(err, vproto.ErrInvalidWhisperTarget):
		return newError(ErrCodeInvalidArgument, err.Error(), err)
	case errors.Is(err, audio.ErrMicrophonePermission):
		return newError(ErrCodeMicrophonePermission, err.Error(), err)
	case errors.Is(err, audio.ErrUnsupportedPlatform), errors.Is(err, audio.ErrNoDefaultDevice), errors.Is(err, audio.ErrDeviceInvalidated):
		return newError(ErrCodeAudioUnavailable, err.Error(), err)
	case errors.Is(err, btaudio.ErrUnsupported), errors.Is(err, btaudio.ErrOpenDenied), errors.Is(err, btaudio.ErrOpenFailed), errors.Is(err, btaudio.ErrClosed):
		return newError(ErrCodeBluetoothUnavailable, err.Error(), err)
	case errors.Is(err, client.ErrVLANUnsupported), errors.Is(err, client.ErrVLANTUNUnsupported):
		return newError(ErrCodeVLANUnsupported, err.Error(), err)
	case errors.Is(err, client.ErrVLANTUNRequiresAdmin):
		return newError(ErrCodeVLANRequiresAdmin, err.Error(), err)
	case errors.Is(err, client.ErrVLANWintunVerification):
		return newError(ErrCodeVLANWintunVerify, err.Error(), err)
	case errors.Is(err, client.ErrVLANDisabled):
		return newError(ErrCodeVLANDisabled, err.Error(), err)
	case errors.Is(err, transport.ErrKeepaliveTimeout):
		return newError(ErrCodeTimeout, err.Error(), err)
	default:
		return newError(ErrCodeInternal, err.Error(), err)
	}
}

func classifyTS3ErrorCode(code protocol.ErrorCode) ErrorCode {
	switch code {
	case protocol.ErrClientIsFlooding:
		return ErrCodeTS3Flooding
	case protocol.ErrServerInvalidPassword, protocol.ErrChannelInvalidPassword, protocol.ErrClientInvalidPassword:
		return ErrCodeTS3InvalidPassword
	case protocol.ErrPrivilegeKeyInvalid:
		return ErrCodeTS3InvalidPrivilegeKey
	case protocol.ErrChannelInvalidId, protocol.ErrClientInvalidId, protocol.ErrDatabaseEmptyResult, protocol.ErrBanInvalidId, protocol.ErrMessageInvalidId:
		return ErrCodeNotFound
	case protocol.ErrChannelNameInuse, protocol.ErrClientNicknameInuse, protocol.ErrDatabaseDuplicateEntry:
		return ErrCodeAlreadyExists
	case protocol.ErrParameterInvalid, protocol.ErrParameterInvalidCount, protocol.ErrParameterInvalidSize,
		protocol.ErrParameterMissing, protocol.ErrParameterNotFound, protocol.ErrParameterConvert,
		protocol.ErrParameterQuote, protocol.ErrParameterChecksum:
		return ErrCodeInvalidArgument
	default:
		// TS3 permission error range: 0x0a00..0x0aff (2560..2815)
		if uint16(code) >= 0x0a00 && uint16(code) <= 0x0aff {
			return ErrCodeTS3PermissionDenied
		}
		return ErrCodeTS3Error
	}
}
