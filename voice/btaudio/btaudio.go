package btaudio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DefaultWakeDelay is the default settle time used when bouncing the audio
// output route on Windows 11 to wake the A2DP Sink rendering pipeline.
const DefaultWakeDelay = 250 * time.Millisecond

var (
	// ErrUnsupported indicates the current platform or OS build does not support
	// Bluetooth A2DP Sink playback connections.
	ErrUnsupported = errors.New("btaudio: not supported on this platform")

	// ErrClosed indicates the backend or session has already been closed.
	ErrClosed = errors.New("btaudio: closed")

	// ErrDeviceNotFound indicates the requested paired Bluetooth device ID could not be found.
	ErrDeviceNotFound = errors.New("btaudio: device not found")

	// ErrOpenTimedOut indicates the remote Bluetooth device did not respond in time.
	ErrOpenTimedOut = errors.New("btaudio: open request timed out")

	// ErrOpenDenied indicates the operating system denied opening the A2DP Sink channel.
	ErrOpenDenied = errors.New("btaudio: open request denied by system")

	// ErrOpenFailed indicates an unspecified failure when opening the A2DP Sink channel.
	ErrOpenFailed = errors.New("btaudio: open request failed")

	// ErrRouteBounceSkipped indicates the optional Windows audio route wake-up
	// could not be executed (for example, only 1 active playback device exists).
	// Callers should treat this as a non-fatal warning rather than a connection error.
	ErrRouteBounceSkipped = errors.New("btaudio: audio route wake-up skipped")
)

// ConnectionState represents the current state of an A2DP Sink playback session.
type ConnectionState int32

const (
	StateDisconnected ConnectionState = 0
	StateConnected    ConnectionState = 1
)

func (s ConnectionState) String() string {
	switch s {
	case StateDisconnected:
		return "disconnected"
	case StateConnected:
		return "connected"
	default:
		return fmt.Sprintf("unknown(%d)", int32(s))
	}
}

// OpenStatus mirrors Windows.Media.Audio.AudioPlaybackConnectionOpenResultStatus.
type OpenStatus int32

const (
	OpenStatusSuccess         OpenStatus = 0
	OpenStatusRequestTimedOut OpenStatus = 1
	OpenStatusDeniedBySystem  OpenStatus = 2
	OpenStatusUnknownFailure  OpenStatus = 3
)

func (s OpenStatus) String() string {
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

// RouteBounceMode controls how Windows audio output route wake-up is performed
// after establishing an A2DP Sink session.
type RouteBounceMode string

const (
	// RouteBounceSession switches only the A2DP Sink audio session's output device
	// via AudioPolicyConfig and resets it back to Default (zero impact on other apps).
	RouteBounceSession RouteBounceMode = "session"

	// RouteBounceGlobal briefly switches the global Windows default playback device
	// and restores it (fallback when per-session routing is unavailable).
	RouteBounceGlobal RouteBounceMode = "global"

	// RouteBounceNone disables automatic audio route wake-up.
	RouteBounceNone RouteBounceMode = "none"
)

// ParseRouteBounceMode normalizes a string configuration value into a RouteBounceMode,
// defaulting to RouteBounceSession for empty or unrecognized inputs.
func ParseRouteBounceMode(s string) RouteBounceMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(RouteBounceSession):
		return RouteBounceSession
	case string(RouteBounceGlobal):
		return RouteBounceGlobal
	case string(RouteBounceNone):
		return RouteBounceNone
	default:
		return RouteBounceSession
	}
}

// Device describes a paired Bluetooth device capable of streaming A2DP audio to this PC.
type Device struct {
	ID        string
	Name      string
	IsEnabled bool
}

// ConnectOptions configures how a Bluetooth A2DP Sink session is established.
type ConnectOptions struct {
	// DeviceName is an optional friendly name hint (e.g. "Mate 90 Pro Max")
	// used to match the A2DP Sink WASAPI audio session during per-session route wake-up.
	DeviceName string

	// Passive registers the A2DP Sink endpoint (StartAsync) without actively
	// initiating OpenAsync, letting the phone initiate playback from its Bluetooth menu.
	Passive bool

	// AutoWakeRoute automatically invokes WakeAudioRoute after OpenAsync succeeds.
	// Any non-fatal failure is recorded on Session.WakeWarning() without failing Connect.
	AutoWakeRoute bool

	// WakeRouteMode selects the route wake-up strategy (defaults to RouteBounceSession).
	WakeRouteMode RouteBounceMode

	// WakeDelay specifies how long to hold the alternate endpoint before restoring
	// (defaults to DefaultWakeDelay when <= 0).
	WakeDelay time.Duration
}

// Backend abstracts platform-specific Bluetooth A2DP Sink device discovery and connection.
type Backend interface {
	// Supported reports whether the current OS supports Bluetooth A2DP Sink reception.
	Supported() bool

	// ListDevices enumerates paired Bluetooth devices that support A2DP Sink playback.
	ListDevices(ctx context.Context) ([]Device, error)

	// Connect creates and activates a Bluetooth A2DP Sink session for the given device ID.
	Connect(ctx context.Context, deviceID string, opts ConnectOptions) (Session, error)

	// Close releases all active sessions and any underlying platform worker threads.
	Close() error
}

// Session represents an active Bluetooth A2DP Sink playback connection.
type Session interface {
	// DeviceID returns the platform device identifier bound to this session.
	DeviceID() string

	// DeviceName returns the friendly device name provided when opening this session.
	DeviceName() string

	// State queries the current connection state (disconnected / connected).
	State(ctx context.Context) (ConnectionState, error)

	// WakeAudioRoute triggers a Windows Core Audio route bounce to recover from
	// "connected but silent" states. Returns ErrRouteBounceSkipped if unavailable.
	WakeAudioRoute(ctx context.Context, mode RouteBounceMode, delay time.Duration) error

	// WakeWarning returns any non-fatal warning captured during Connect's AutoWakeRoute.
	WakeWarning() error

	// Close tears down the A2DP Sink session and releases platform resources. Idempotent.
	Close() error
}

// NewBackend creates the platform-native Bluetooth A2DP Sink backend.
func NewBackend() Backend {
	return newPlatformBackend()
}

// formatHRESULT formats a 32-bit Windows HRESULT in canonical uppercase hex form.
func formatHRESULT(hr int32) string {
	return fmt.Sprintf("0x%08X", uint32(hr))
}
