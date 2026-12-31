//go:build android || ios

package client

import (
	"context"
	"errors"
	"time"

	"ts3client/protocol"
)

// ErrScreenShareUnsupported is returned on Android and iOS builds.
var ErrScreenShareUnsupported = errors.New("screenshare: unsupported on mobile platforms")

// ScreenCaptureSource describes a selectable monitor or window (unused on mobile).
type ScreenCaptureSource struct {
	ID       uint64 `json:"id"`
	IsWindow bool   `json:"isWindow"`
	Title    string `json:"title"`
	App      string `json:"app,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
}

// ScreenRemoteShareInfo describes a remote share announcement (unused on mobile).
type ScreenRemoteShareInfo struct {
	ClientID protocol.ClientId `json:"clientId"`
	StreamID uint32            `json:"streamId"`
	Preset   string            `json:"preset"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	FPS      int               `json:"fps"`
	SrcKind  string            `json:"srcKind"`
	Path     string            `json:"path"`
	Clamped  bool              `json:"clamped"`
}

// ScreenYUVFrame carries one decoded NV12 frame (unused on mobile).
type ScreenYUVFrame struct {
	OwnerClientID protocol.ClientId
	StreamID      uint32
	Width         int
	Height        int
	YStride       int
	UVStride      int
	Y             []byte
	UV            []byte
}

// ScreenShareStatus summarizes screen-share state (unused on mobile).
type ScreenShareStatus struct {
	Available       bool                    `json:"available"`
	Sharing         bool                    `json:"sharing"`
	ShareStreamID   uint32                  `json:"shareStreamId,omitempty"`
	SharePreset     string                  `json:"sharePreset,omitempty"`
	ShareSrcKind    string                  `json:"shareSrcKind,omitempty"`
	ShareWidth      int                     `json:"shareWidth,omitempty"`
	ShareHeight     int                     `json:"shareHeight,omitempty"`
	ShareFPS        int                     `json:"shareFps,omitempty"`
	ShareClamped    bool                    `json:"shareClamped,omitempty"`
	SharePath       string                  `json:"sharePath,omitempty"`
	ShareMinimized  bool                    `json:"shareMinimized,omitempty"`
	ShareEncoderHW  bool                    `json:"shareEncoderHw,omitempty"`
	ViewerCount     int                     `json:"viewerCount,omitempty"`
	SharePausedIdle bool                    `json:"sharePausedIdle,omitempty"`
	ShareError      string                  `json:"shareError,omitempty"`
	Watching        bool                    `json:"watching"`
	WatchOwnerID    protocol.ClientId       `json:"watchOwnerId,omitempty"`
	WatchStreamID   uint32                  `json:"watchStreamId,omitempty"`
	WatchWidth      int                     `json:"watchWidth,omitempty"`
	WatchHeight     int                     `json:"watchHeight,omitempty"`
	WatchFPS        int                     `json:"watchFps,omitempty"`
	WatchPath       string                  `json:"watchPath,omitempty"`
	WatchClamped    bool                    `json:"watchClamped,omitempty"`
	WatchAwaiting   bool                    `json:"watchAwaiting,omitempty"`
	DecodeMode      string                  `json:"decodeMode"`
	DecodeActive    string                  `json:"decodeActive,omitempty"`
	DecodeFallback  bool                    `json:"decodeFallback,omitempty"`
	DecodeError     string                  `json:"decodeError,omitempty"`
	RemoteShares    []ScreenRemoteShareInfo `json:"remoteShares,omitempty"`
	CtrlFlood524    uint64                  `json:"ctrlFlood524,omitempty"`
	DecryptErrors   uint64                  `json:"decryptErrors,omitempty"`
	ReplayDrops     uint64                  `json:"replayDrops,omitempty"`
	DroppedAuth     uint64                  `json:"droppedAuth,omitempty"`
	TXPackets       uint64                  `json:"txPackets,omitempty"`
	TXBytes         uint64                  `json:"txBytes,omitempty"`
	RXPackets       uint64                  `json:"rxPackets,omitempty"`
	RXBytes         uint64                  `json:"rxBytes,omitempty"`
}

// ScreenShareConfig configures screen sharing (no-op on mobile).
type ScreenShareConfig struct {
	DefaultPreset string
	DecodeMode    string
	HideCursor    bool
	OnState       func(ScreenShareStatus)
	OnFrame       func(ScreenYUVFrame)
}

type screenState struct{}

func (*Client) isScreenWhisper([]byte) bool                                  { return false }
func (*Client) tryConsumeScreenWhisper([]byte, time.Time) bool               { return false }
func (*Client) handleScreenPluginCommand(*protocol.PluginCommand, time.Time) {}
func (*Client) ConfigureScreenShare(ScreenShareConfig)                       {}
func (*Client) ListScreenSources(context.Context) ([]ScreenCaptureSource, error) {
	return nil, ErrScreenShareUnsupported
}
func (*Client) StartScreenShare(context.Context, uint64, bool, string, bool) error {
	return ErrScreenShareUnsupported
}
func (*Client) StopScreenShare(context.Context) error          { return nil }
func (*Client) SetScreenPreset(context.Context, string) error  { return ErrScreenShareUnsupported }
func (*Client) StartScreenWatch(context.Context, protocol.ClientId) error {
	return ErrScreenShareUnsupported
}
func (*Client) StopScreenWatch(context.Context) error { return nil }
func (*Client) SetScreenDecodeMode(string) error      { return ErrScreenShareUnsupported }
func (*Client) ScreenShareStatus() ScreenShareStatus  { return ScreenShareStatus{DecodeMode: "auto"} }
