package main

import "fmt"

// ConnectionState mirrors Windows.Media.Audio.AudioPlaybackConnectionState.
type ConnectionState int32

const (
	ConnectionStateClosed ConnectionState = 0
	ConnectionStateOpened ConnectionState = 1
)

func (s ConnectionState) String() string {
	switch s {
	case ConnectionStateClosed:
		return "Closed"
	case ConnectionStateOpened:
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

// Device represents a paired Bluetooth device that supports Windows A2DP Sink playback.
type Device struct {
	ID        string
	Name      string
	IsEnabled bool
}

// OpenResult holds the status returned by AudioPlaybackConnection.Open().
type OpenResult struct {
	Status        OpenResultStatus
	ExtendedError int32
}

// formatHRESULT formats a 32-bit Windows HRESULT in canonical hex form.
func formatHRESULT(hr int32) string {
	return fmt.Sprintf("0x%08X", uint32(hr))
}
