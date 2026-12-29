package transport

import (
	"crypto/ecdsa"
	"errors"
	"log"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/internal/packet"
)

// ErrCustomLicenseRootRejected is returned when an initivexpand2 message specifies a
// non-official license root key and Config.AllowCustomLicenseRoot is false.
var ErrCustomLicenseRootRejected = errors.New("ts3: server requested untrusted custom license root")

// IncomingVoicePacket holds a decrypted (or SharedMac-verified unencrypted) S2C Voice or VoiceWhisper payload.
type IncomingVoicePacket struct {
	Type       packet.PacketType // packet.TypeVoice or packet.TypeVoiceWhisper
	PacketID   uint16            // Outer UDP header PId
	Flags      uint8             // Outer UDP header flags
	Payload    []byte            // S2C payload (VId + CId + Codec + Data)
	Encrypted  bool              // True if the UDP datagram was AES-128-EAX encrypted
	ReceivedAt time.Time
}

// ConnectionStats is a thread-safe snapshot of UDP transport counters and sliding-window rates.
type ConnectionStats struct {
	ConnectedAt              time.Time
	PingRTT                  time.Duration
	PingDeviation            time.Duration
	PingsSent                uint64
	PongsReceived            uint64
	PingsLost                uint64
	PingLossRate             float32
	PacketsRetransmittedCtrl uint64

	PacketsSentSpeech uint64
	BytesSentSpeech   uint64
	PacketsRecvSpeech uint64
	BytesRecvSpeech   uint64
	PacketsSentData   uint64
	BytesSentData     uint64
	PacketsRecvData   uint64
	BytesRecvData     uint64
	PacketsSentCtrl   uint64
	BytesSentCtrl     uint64
	PacketsRecvCtrl   uint64
	BytesRecvCtrl     uint64
	PacketsSentKeep   uint64
	BytesSentKeep     uint64
	PacketsRecvKeep   uint64
	BytesRecvKeep     uint64

	BandwidthSentLastSecondSpeech uint64
	BandwidthSentLastSecondCtrl   uint64
	BandwidthSentLastSecondKeep   uint64
	BandwidthSentLastSecondTotal  uint64
	BandwidthSentLastMinuteSpeech uint64
	BandwidthSentLastMinuteCtrl   uint64
	BandwidthSentLastMinuteKeep   uint64
	BandwidthSentLastMinuteTotal  uint64

	BandwidthRecvLastSecondSpeech uint64
	BandwidthRecvLastSecondCtrl   uint64
	BandwidthRecvLastSecondKeep   uint64
	BandwidthRecvLastSecondTotal  uint64
	BandwidthRecvLastMinuteSpeech uint64
	BandwidthRecvLastMinuteCtrl   uint64
	BandwidthRecvLastMinuteKeep   uint64
	BandwidthRecvLastMinuteTotal  uint64
}

// ClientVersion holds a signed official TS3 version triple from tsdeclarations/Versions.csv.
type ClientVersion struct {
	Version        string
	Platform       string
	Sign           string
	BuildTimestamp int64
}

// DefaultClientVersion is TeamSpeak 3.6.3 Windows from tsdeclarations/Versions.csv (line 1516).
var DefaultClientVersion = ClientVersion{
	Version:        "3.6.3 [Build: 1701166057]",
	Platform:       "Windows",
	Sign:           "ML3yE6pV0QGyhc8o7k1bgqDSj+5gZIQFMjBNhWJ6L0FtJwniBq8l1wivx3DzgVVCvyRbzfg8MsdV/rjl5sHNCw==",
	BuildTimestamp: 1701166057,
}

// Config configures a TS3 UDP client connection.
type Config struct {
	Address         string // host[:port]; without port, resolves _ts3._udp.<host> SRV first then falls back to :9987
	Nickname        string
	ServerPassword  string
	DefaultChannel  string // e.g. "" or "/1" or channel path
	ChannelPassword string
	DefaultToken    string
	HWID            string

	Identity         *crypto.Identity
	MinSecurityLevel int // Used when Identity is nil (default 8)
	Version          ClientVersion

	SharedSecretMode       crypto.SharedSecretMode
	DisableOutCompress     bool
	AllowCustomLicenseRoot bool // Default false trusts only crypto.TS3RootLicenseKey; true permits test/unofficial roots with a warning.
	ConnectTimeout         time.Duration
	PingInterval       time.Duration // Keepalive Ping interval after login (default 1s)
	KeepaliveTimeout   time.Duration // Idle timeout with no valid S2C packet before disconnect (default 15s; <0 disables)
	Logger             *log.Logger
	DebugPackets       bool

	// InitialInputHardware and InitialOutputHardware set client_input_hardware /
	// client_output_hardware in the initial clientinit command (nil defaults to true).
	InitialInputHardware  *bool
	InitialOutputHardware *bool

	// OnCommand is called for every incoming S2C command/notification after login starts.
	OnCommand func(cmd *command.Command)
	// OnVoice is called for every valid incoming S2C Voice or VoiceWhisper packet.
	// pkt.Payload is only valid for the duration of the callback; callers retaining it must copy.
	OnVoice func(pkt IncomingVoicePacket)
	// IsNonVoiceWhisper optionally classifies a decrypted S2C VoiceWhisper payload as non-voice
	// data (e.g. experimental VLAN WVL1). Matching packets increment PacketsRecvData/BytesRecvData
	// instead of speech counters reported via setconnectioninfo.
	IsNonVoiceWhisper func(s2cPayload []byte) bool
	// OnDisconnect is called if the connection closes due to timeout or server kick/error.
	OnDisconnect func(err error)
	// OnNetworkError is optionally called on fatal post-handshake UDP route/interface
	// write errors so higher layers can attempt seamless socket migration before disconnecting.
	// When nil, fatal write errors call OnDisconnect directly.
	OnNetworkError func(err error)
}

// ServerInfo contains metadata received during handshake and initserver upon successful login.
type ServerInfo struct {
	ClientID           uint16
	AcceptedNickname   string
	ServerName         string
	WelcomeMessage     string
	Platform           string
	Version            string
	MaxClients         int
	VirtualServerID    uint64
	ProtocolVersion    int
	NeededSecurityHint string
	ServerPublicKey    *ecdsa.PublicKey
	ServerOmega        string
	ServerUID          string
}

func (c *Config) applyDefaults() {
	if c.Nickname == "" {
		c.Nickname = "GoTS3Client"
	}
	if c.MinSecurityLevel <= 0 {
		c.MinSecurityLevel = 8
	}
	if c.Version.Version == "" {
		c.Version = DefaultClientVersion
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = 20 * time.Second
	}
	if c.PingInterval <= 0 {
		c.PingInterval = 1 * time.Second
	}
	if c.KeepaliveTimeout == 0 {
		c.KeepaliveTimeout = 15 * time.Second
	}
	if c.HWID == "" {
		c.HWID = "87056c6e1268aaf5055abf8256415e0e,408978b6d98810cc03f0aa16a4c75600"
	}
	if c.Logger == nil {
		c.Logger = log.Default()
	}
}
