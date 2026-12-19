package audio

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// DefaultSampleRate is TS3's native Opus sample rate (48 kHz).
	DefaultSampleRate = 48000
	// DefaultFrameSize is 20 ms @ 48 kHz = 960 samples per channel.
	DefaultFrameSize = 960
	// DefaultBufferDuration is the target OS audio buffer length (20 ms, aligned with Opus frame size).
	DefaultBufferDuration = 20 * time.Millisecond
)

var (
	// ErrUnsupportedPlatform is returned by audio backends on platforms not yet implemented.
	ErrUnsupportedPlatform = errors.New("voice/audio: audio backend not implemented on this platform")
	// ErrDeviceNotFound is returned when the requested audio device ID or name is not active.
	ErrDeviceNotFound = errors.New("voice/audio: audio device not found")
	// ErrNoDefaultDevice is returned when the OS has no active default capture or playback device.
	ErrNoDefaultDevice = errors.New("voice/audio: no default audio device available")
	// ErrMicrophonePermission indicates that the OS has not granted microphone access.
	ErrMicrophonePermission = errors.New("voice/audio: microphone permission required")
	// ErrDeviceInvalidated is returned when an open audio device is unplugged, disabled, or changed format.
	ErrDeviceInvalidated = errors.New("voice/audio: audio device invalidated")
	// ErrStreamClosed is returned when reading from or writing to a closed audio stream.
	ErrStreamClosed = errors.New("voice/audio: audio stream closed")
)

// DeviceKind distinguishes microphone (capture) and speaker/headphone (playback) devices.
type DeviceKind uint8

const (
	DeviceKindCapture DeviceKind = iota
	DeviceKindPlayback
)

func (k DeviceKind) String() string {
	switch k {
	case DeviceKindCapture:
		return "capture"
	case DeviceKindPlayback:
		return "playback"
	default:
		return fmt.Sprintf("DeviceKind(%d)", uint8(k))
	}
}

// DeviceInfo describes an active OS audio endpoint.
type DeviceInfo struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Kind      DeviceKind `json:"kind"`
	IsDefault bool       `json:"isDefault"`
}

// StreamConfig configures an audio capture or playback stream.
type StreamConfig struct {
	// DeviceID selects a specific endpoint by ID or friendly name. Empty or "default" uses the OS default.
	DeviceID string
	// SampleRate in Hz (defaults to 48000).
	SampleRate int
	// Channels is 1 (Mono) or 2 (Stereo).
	Channels int
	// FrameSize is samples per channel per frame (defaults to 960 = 20ms @ 48kHz).
	FrameSize int
	// BufferDuration is the preferred shared-mode hardware buffer size (defaults to 20ms).
	BufferDuration time.Duration
	// OnDeviceLost is invoked asynchronously if the underlying OS audio device is invalidated/unplugged.
	OnDeviceLost func(err error)
}

// Normalize applies defaults and validates StreamConfig.
func (c *StreamConfig) Normalize(defaultChannels int) error {
	if c.SampleRate <= 0 {
		c.SampleRate = DefaultSampleRate
	}
	if c.Channels <= 0 {
		c.Channels = defaultChannels
	}
	if c.Channels != 1 && c.Channels != 2 {
		return fmt.Errorf("voice/audio: invalid channels %d (want 1 or 2)", c.Channels)
	}
	if c.FrameSize <= 0 {
		c.FrameSize = DefaultFrameSize
	}
	if c.BufferDuration <= 0 {
		c.BufferDuration = DefaultBufferDuration
	}
	return nil
}

// DeviceManager enumerates OS audio endpoints and opens capture/playback streams.
type DeviceManager interface {
	ListCaptureDevices() ([]DeviceInfo, error)
	ListPlaybackDevices() ([]DeviceInfo, error)
	DefaultCaptureDevice() (DeviceInfo, error)
	DefaultPlaybackDevice() (DeviceInfo, error)
	OpenCapture(cfg StreamConfig) (CaptureStream, error)
	OpenPlayback(cfg StreamConfig) (PlaybackStream, error)
	Close() error
}

// CaptureStream reads fixed-size interleaved float32 PCM frames from an audio input device.
type CaptureStream interface {
	Device() DeviceInfo
	SampleRate() int
	Channels() int
	FrameSize() int
	// ReadFrame fills dst (length FrameSize * Channels) with the next captured frame.
	ReadFrame(ctx context.Context, dst []float32) error
	// Overruns returns the number of samples dropped when the consumer could not keep up.
	Overruns() uint64
	Close() error
}

// PlaybackStream writes fixed-size interleaved float32 PCM frames to an audio output device.
type PlaybackStream interface {
	Device() DeviceInfo
	SampleRate() int
	Channels() int
	FrameSize() int
	// WriteFrame enqueues one frame (length FrameSize * Channels) without blocking on hardware I/O.
	WriteFrame(pcm []float32) error
	// Underflows returns the number of hardware callbacks that had to pad silence due to empty buffer.
	Underflows() uint64
	Close() error
}

// NewDeviceManager constructs the default platform audio DeviceManager.
func NewDeviceManager() (DeviceManager, error) {
	return newPlatformDeviceManager()
}
