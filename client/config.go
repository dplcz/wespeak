package client

import (
	"fmt"
	"io"
	"log"
	"time"

	"ts3client/internal/crypto"
	"ts3client/storage"
	"ts3client/transport"
	"ts3client/voice/audio"
)

// VoiceConfig configures the client's real-time voice subsystem.
type VoiceConfig struct {
	// Enabled activates audio hardware capture/playback and automatic hardware status reporting.
	// When false (default), the client stays signaling-only and never touches OS audio devices,
	// while still tracking remote talking/whispering states from incoming voice packets.
	Enabled bool
	// DisableCapture disables opening a microphone capture stream even when Enabled is true.
	DisableCapture bool
	// DisablePlayback disables opening a speaker playback stream even when Enabled is true.
	DisablePlayback bool
	// DisableNoiseSuppression disables the pure-Go RNNoise neural noise suppressor regardless of AudioSettings.
	DisableNoiseSuppression bool
	// DisableSpeechDSP disables the built-in TX AGC and downward speech leveling preprocessor.
	DisableSpeechDSP bool
	// AudioSettings supplies initial device preferences, VAD/PTT mode, and volume overrides.
	AudioSettings *storage.AudioSettings
	// DeviceManager optionally overrides the platform audio backend (useful for offline tests).
	DeviceManager audio.DeviceManager
	// TalkTimeout overrides the remote speaking inactivity timeout (default 300ms).
	TalkTimeout time.Duration
	// LevelInterval throttles AudioLevelEvent emission (default 50ms = 20Hz).
	LevelInterval time.Duration
}

// Bool returns a pointer to v for optional boolean config fields.
func Bool(v bool) *bool { return &v }

// ConnectionState describes the high-level lifecycle state of a Client.
type ConnectionState uint8

const (
	StateDisconnected ConnectionState = iota
	StateConnecting
	StateConnected
	StateReconnecting
)

func (s ConnectionState) String() string {
	switch s {
	case StateDisconnected:
		return "Disconnected"
	case StateConnecting:
		return "Connecting"
	case StateConnected:
		return "Connected"
	case StateReconnecting:
		return "Reconnecting"
	default:
		return fmt.Sprintf("ConnectionState(%d)", uint8(s))
	}
}

// ReconnectConfig controls automatic reconnection with exponential backoff.
type ReconnectConfig struct {
	// Enabled enables auto-reconnect on unexpected disconnects/timeouts/server stop.
	// Nil defaults to true.
	Enabled *bool
	// ReconnectOnKick allows auto-reconnect even after being kicked from the server (ReasonKickServer).
	// Default false. Bans (ReasonKickServerBan) and voluntary Disconnect() never auto-reconnect.
	ReconnectOnKick bool
	// InitialBackoff is the delay before the first reconnect attempt (default 1s).
	InitialBackoff time.Duration
	// MaxBackoff caps the exponential backoff delay (default 30s).
	MaxBackoff time.Duration
	// MaxRetries limits reconnect attempts (0 = unlimited).
	MaxRetries int
}

func (r ReconnectConfig) isEnabled() bool {
	if r.Enabled == nil {
		return true
	}
	return *r.Enabled
}

// Config configures a high-level TeamSpeak 3 Client.
type Config struct {
	Address         string // host:port (defaults to :9987 if port omitted)
	Nickname        string
	ServerPassword  string
	DefaultChannel  string // e.g. "" or "/1" or channel path
	ChannelPassword string
	DefaultToken    string
	HWID            string

	Identity         *crypto.Identity
	MinSecurityLevel int // Used when Identity is nil (default 8)
	Version          transport.ClientVersion

	SharedSecretMode       crypto.SharedSecretMode
	DisableOutCompress     bool
	AllowCustomLicenseRoot bool // Default false trusts only crypto.TS3RootLicenseKey; true permits test/unofficial roots.
	ConnectTimeout         time.Duration
	PingInterval       time.Duration
	KeepaliveTimeout   time.Duration
	Logger             *log.Logger
	DebugPackets       bool

	// AutoSubscribeAll automatically executes channelsubscribeall after channellistfinished.
	// Nil defaults to true.
	AutoSubscribeAll *bool
	// ChannelListTimeout bounds how long Connect waits for channellistfinished after initserver (default 5s).
	ChannelListTimeout time.Duration
	// Reconnect configures automatic reconnect behavior after unexpected disconnections.
	Reconnect ReconnectConfig
	// Voice configures real-time audio capture, playback, Opus codec, and Whisper handling.
	Voice VoiceConfig
	// VLAN configures the experimental FEAT-029 channel VLAN overlay (default disabled).
	VLAN VLANConfig
}

func (c *Config) applyDefaults() {
	if c.Nickname == "" {
		c.Nickname = "GoTS3Client"
	}
	if c.MinSecurityLevel <= 0 {
		c.MinSecurityLevel = 8
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = 20 * time.Second
	}
	if c.ChannelListTimeout <= 0 {
		c.ChannelListTimeout = 5 * time.Second
	}
	if c.Reconnect.InitialBackoff <= 0 {
		c.Reconnect.InitialBackoff = 1 * time.Second
	}
	if c.Reconnect.MaxBackoff <= 0 {
		c.Reconnect.MaxBackoff = 30 * time.Second
	}
	if c.Reconnect.MaxBackoff < c.Reconnect.InitialBackoff {
		c.Reconnect.MaxBackoff = c.Reconnect.InitialBackoff
	}
	if c.Logger == nil {
		c.Logger = log.New(io.Discard, "", 0)
	}
}

func (c *Config) autoSubscribeAll() bool {
	if c.AutoSubscribeAll == nil {
		return true
	}
	return *c.AutoSubscribeAll
}
