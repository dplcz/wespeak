// Package btaudio provides a pure-Go, zero-CGO abstraction for hosting a
// Bluetooth A2DP Sink audio playback receiver on the local machine.
//
// On Windows 10 (2004 / Build 19041) and Windows 11, it uses WinRT
// Windows.Media.Audio.AudioPlaybackConnection on a dedicated MTA COM worker
// thread, plus an optional non-fatal per-session Core Audio route wake-up
// workaround for Windows 11 A2DP Sink routing quirks. Linux controls BlueZ's
// A2DP profile and leaves media playback to the desktop audio server.
package btaudio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors returned by Backend and Session implementations.
var (
	// ErrUnsupported indicates the current OS or runtime does not support A2DP Sink hosting.
	ErrUnsupported = errors.New("btaudio: Bluetooth A2DP Sink is not supported on this platform")
	// ErrClosed indicates the backend or session has already been closed.
	ErrClosed = errors.New("btaudio: connection or backend is closed")
	// ErrDeviceNotFound indicates the requested paired Bluetooth device ID could not be found.
	ErrDeviceNotFound = errors.New("btaudio: Bluetooth device not found")
	// ErrOpenTimedOut indicates the remote Bluetooth device did not respond in time.
	ErrOpenTimedOut = errors.New("btaudio: Bluetooth audio connection open timed out")
	// ErrOpenDenied indicates the operating system denied opening the audio playback connection.
	ErrOpenDenied = errors.New("btaudio: Bluetooth audio connection denied by system")
	// ErrOpenFailed indicates opening the audio playback connection failed for another reason.
	ErrOpenFailed = errors.New("btaudio: Bluetooth audio connection open failed")
	// ErrRouteBounceSkipped indicates the non-fatal audio route wake-up could not run
	// (e.g. only 1 active playback endpoint exists or the internal policy API is unavailable).
	ErrRouteBounceSkipped = errors.New("btaudio: audio route wake-up skipped")
	// ErrSessionNotFound indicates the A2DP Sink WASAPI render session could not be located.
	ErrSessionNotFound = errors.New("btaudio: A2DP Sink audio session not found")
)

// DefaultRouteBounceDelay is the default settle duration used when waking the
// Windows 11 A2DP Sink audio rendering route.
const DefaultRouteBounceDelay = 250 * time.Millisecond

// DefaultOpTimeout is the default timeout for StartAsync / OpenAsync calls when
// ConnectOptions.OpTimeout is not set.
const DefaultOpTimeout = 15 * time.Second

// ConnectionState mirrors Windows.Media.Audio.AudioPlaybackConnectionState.
type ConnectionState int32

const (
	StateClosed ConnectionState = 0
	StateOpened ConnectionState = 1
)

func (s ConnectionState) String() string {
	switch s {
	case StateClosed:
		return "Closed"
	case StateOpened:
		return "Opened"
	default:
		return fmt.Sprintf("Unknown(%d)", int32(s))
	}
}

// OpenResultStatus mirrors Windows.Media.Audio.AudioPlaybackConnectionOpenResultStatus.
type OpenResultStatus int32

const (
	OpenStatusSuccess         OpenResultStatus = 0
	OpenStatusRequestTimedOut OpenResultStatus = 1
	OpenStatusDeniedBySystem  OpenResultStatus = 2
	OpenStatusUnknownFailure  OpenResultStatus = 3
)

func (s OpenResultStatus) String() string {
	switch s {
	case OpenStatusSuccess:
		return "Success"
	case OpenStatusRequestTimedOut:
		return "RequestTimedOut"
	case OpenStatusDeniedBySystem:
		return "DeniedBySystem"
	case OpenStatusUnknownFailure:
		return "UnknownFailure"
	default:
		return fmt.Sprintf("Unknown(%d)", int32(s))
	}
}

// OpenError reports a non-Success AudioPlaybackConnectionOpenResult while
// unwrapping to ErrOpenTimedOut, ErrOpenDenied, or ErrOpenFailed.
type OpenError struct {
	Status        OpenResultStatus
	ExtendedError int32
}

func (e *OpenError) Error() string {
	return fmt.Sprintf("btaudio: OpenAsync failed (status=%s, extendedError=%s)", e.Status, formatHRESULT(e.ExtendedError))
}

func (e *OpenError) Unwrap() error {
	switch e.Status {
	case OpenStatusRequestTimedOut:
		return ErrOpenTimedOut
	case OpenStatusDeniedBySystem:
		return ErrOpenDenied
	default:
		return ErrOpenFailed
	}
}

// RouteBounceMode controls how WakeAudioRoute refreshes the Windows 11 A2DP Sink
// rendering pipeline after connecting.
type RouteBounceMode string

const (
	// RouteBounceSession switches only the A2DP Sink session's output endpoint via
	// Windows.Media.Internal.AudioPolicyConfig and resets it to Default.
	RouteBounceSession RouteBounceMode = "session"
	// RouteBounceGlobal briefly switches the system-wide default render endpoint
	// via IPolicyConfig and restores it.
	RouteBounceGlobal RouteBounceMode = "global"
	// RouteBounceNone disables audio route wake-up.
	RouteBounceNone RouteBounceMode = "none"
)

// ParseRouteBounceMode normalizes a string into a RouteBounceMode.
// An empty string defaults to RouteBounceSession.
func ParseRouteBounceMode(s string) (RouteBounceMode, error) {
	switch RouteBounceMode(strings.ToLower(strings.TrimSpace(s))) {
	case "", RouteBounceSession:
		return RouteBounceSession, nil
	case RouteBounceGlobal:
		return RouteBounceGlobal, nil
	case RouteBounceNone:
		return RouteBounceNone, nil
	default:
		return "", fmt.Errorf("btaudio: invalid route bounce mode %q (want session, global, or none)", s)
	}
}

// Device represents a paired Bluetooth device capable of streaming audio to this PC.
type Device struct {
	ID        string
	Name      string
	IsEnabled bool
}

// AudioSessionInfo describes an active WASAPI render session on the default playback device.
type AudioSessionInfo struct {
	PID         uint32
	DisplayName string
	Identifier  string
	IsSystem    bool
}

// ConnectOptions configures how Backend.Connect establishes an A2DP Sink session.
type ConnectOptions struct {
	// DeviceName is an optional friendly name (e.g. "Mate 90 Pro Max") used to match
	// the corresponding WASAPI render session during per-session route wake-up.
	DeviceName string
	// Passive only registers the A2DP Sink endpoint (StartAsync) without actively
	// calling OpenAsync, allowing the phone to initiate playback from its Bluetooth menu.
	Passive bool
	// OpTimeout bounds StartAsync and OpenAsync individually when > 0.
	// Defaults to DefaultOpTimeout if <= 0.
	OpTimeout time.Duration
}

// RouteBounceResult captures diagnostic details of a WakeAudioRoute call.
type RouteBounceResult struct {
	Mode                RouteBounceMode
	MatchedSession      AudioSessionInfo
	OriginalEndpointID  string
	AlternateEndpointID string
}

// Backend enumerates paired A2DP Sink sources and establishes playback sessions.
type Backend interface {
	// Supported returns the cached capability without probing devices. On Linux
	// ListDevices refreshes it when the Bluetooth adapter or its services change.
	Supported() bool
	// ListDevices enumerates paired Bluetooth devices supporting A2DP Sink.
	ListDevices(ctx context.Context) ([]Device, error)
	// Connect creates, starts, and (unless opts.Passive) opens an A2DP Sink session.
	Connect(ctx context.Context, deviceID string, opts ConnectOptions) (Session, error)
	// Close releases all active sessions and stops any underlying COM worker thread.
	Close() error
}

// Session represents an active Bluetooth A2DP Sink connection to a paired device.
type Session interface {
	// DeviceID returns the platform device identifier bound to this session.
	DeviceID() string
	// DeviceName returns the friendly device name provided at Connect time (if any).
	DeviceName() string
	// State queries the current connection state (Closed / Opened).
	State(ctx context.Context) (ConnectionState, error)
	// WakeAudioRoute attempts to wake the OS audio rendering route for this session.
	// Callers should treat ErrRouteBounceSkipped / ErrSessionNotFound as non-fatal.
	WakeAudioRoute(ctx context.Context, mode RouteBounceMode, delay time.Duration) (RouteBounceResult, error)
	// Close tears down the A2DP Sink session (idempotent).
	Close() error
}

// formatHRESULT formats a 32-bit Windows HRESULT in canonical hex form.
func formatHRESULT(hr int32) string {
	return fmt.Sprintf("0x%08X", uint32(hr))
}

// matchA2DPSession locates the WASAPI render session belonging to the Bluetooth
// A2DP Sink stream using a 3-tier priority:
//  1. DisplayName contains the paired device's friendly name (excluding raw \\?\ IDs).
//  2. DisplayName or SessionIdentifier contains A2DP / SNK / BTHENUM markers.
//  3. Fallback to selfPID if our own process registered a render session.
func matchA2DPSession(sessions []AudioSessionInfo, targetName string, selfPID uint32) (AudioSessionInfo, bool) {
	lowerName := strings.ToLower(strings.TrimSpace(targetName))
	if strings.HasPrefix(lowerName, `\\?\`) {
		lowerName = ""
	}

	if lowerName != "" {
		for _, s := range sessions {
			if s.PID != 0 && strings.Contains(strings.ToLower(s.DisplayName), lowerName) {
				return s, true
			}
		}
	}

	for _, s := range sessions {
		if s.PID == 0 {
			continue
		}
		dn := strings.ToLower(s.DisplayName)
		id := strings.ToLower(s.Identifier)
		if strings.Contains(dn, "a2dp") || strings.Contains(dn, "snk") ||
			strings.Contains(id, "a2dp") || strings.Contains(id, "bthenum") {
			return s, true
		}
	}

	if selfPID != 0 {
		for _, s := range sessions {
			if s.PID == selfPID {
				return s, true
			}
		}
	}

	return AudioSessionInfo{}, false
}
