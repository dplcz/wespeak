package service

import "time"

// String enum constants used in JSON DTOs (aligned with camelCase TypeScript bindings).
const (
	ConnectionStateDisconnected = "disconnected"
	ConnectionStateConnecting   = "connecting"
	ConnectionStateConnected    = "connected"
	ConnectionStateReconnecting = "reconnecting"

	VoiceEncryptionPerChannel = "per_channel"
	VoiceEncryptionForcedOff  = "forced_off"
	VoiceEncryptionForcedOn   = "forced_on"

	// HostBannerMode constants mirror TS3 virtualserver_hostbanner_mode values for GUI consumers.
	HostBannerModeNoAdjust           uint8 = 0
	HostBannerModeAdjustIgnoreAspect uint8 = 1
	HostBannerModeAdjustKeepAspect   uint8 = 2

	CaptureModeVAD        = "vad"
	CaptureModePTT        = "ptt"
	CaptureModeContinuous = "continuous"

	VADModeAuto   = "auto"
	VADModeManual = "manual"

	NoiseSuppressionOff    = "off"
	NoiseSuppressionLow    = "low"
	NoiseSuppressionMedium = "medium"
	NoiseSuppressionHigh   = "high"

	ChatTargetClient  = "client"
	ChatTargetChannel = "channel"
	ChatTargetServer  = "server"

	AudioDeviceKindCapture  = "capture"
	AudioDeviceKindPlayback = "playback"

	WhisperGroupServerGroup      = "server_group"
	WhisperGroupChannelGroup     = "channel_group"
	WhisperGroupChannelCommander = "channel_commander"
	WhisperGroupAllClients       = "all_clients"

	WhisperTargetAllChannels           = "all_channels"
	WhisperTargetCurrentChannel        = "current_channel"
	WhisperTargetParentChannel         = "parent_channel"
	WhisperTargetAllParentChannel      = "all_parent_channel"
	WhisperTargetChannelFamily         = "channel_family"
	WhisperTargetCompleteChannelFamily = "complete_channel_family"
	WhisperTargetSubchannels           = "subchannels"
)

// AckResp is a standard JSON acknowledgement response for mutating operations.
type AckResp struct {
	OK bool `json:"ok"`
}

// --- Connection & Session DTOs ---

// ConnectReq configures establishing a TS3 connection via bookmark or direct parameters.
type ConnectReq struct {
	// BookmarkIDOrName optionally loads connection defaults from a saved bookmark.
	BookmarkIDOrName string `json:"bookmarkIdOrName,omitempty"`
	// Address overrides host:port (default port 9987 if omitted).
	Address string `json:"address,omitempty"`
	// Nickname overrides the nickname used on the server.
	Nickname string `json:"nickname,omitempty"`
	// ServerPassword overrides the server password (when non-nil).
	ServerPassword *string `json:"serverPassword,omitempty"`
	// DefaultChannel overrides the initial channel path or "/<id>" (when non-nil).
	DefaultChannel *string `json:"defaultChannel,omitempty"`
	// ChannelPassword overrides the initial channel password (when non-nil).
	ChannelPassword *string `json:"channelPassword,omitempty"`
	// DefaultToken overrides the initial privilege key / token (when non-nil).
	DefaultToken *string `json:"defaultToken,omitempty"`

	// Identity selection (mutually exclusive explicit sources):
	// IdentityIDOrName selects a stored local identity by ID or name.
	IdentityIDOrName string `json:"identityIdOrName,omitempty"`
	// IdentityString uses a one-off TS3 exported identity string ("<offset>V<base64>").
	IdentityString string `json:"identityString,omitempty"`
	// IdentityFilePath reads a one-off TS3 exported identity .ini file from disk.
	IdentityFilePath string `json:"identityFilePath,omitempty"`
	// Ephemeral generates a temporary in-memory identity without touching local storage.
	Ephemeral bool `json:"ephemeral,omitempty"`
	// MinSecurityLevel overrides Hashcash target level when generating an identity (0 uses settings default).
	MinSecurityLevel int `json:"minSecurityLevel,omitempty"`

	// Connection behavior overrides (nil uses bookmark/settings/defaults).
	AutoSubscribeAll *bool `json:"autoSubscribeAll,omitempty"`
	AutoReconnect    *bool `json:"autoReconnect,omitempty"`
	TimeoutMs        int64 `json:"timeoutMs,omitempty"`
	DebugPackets     *bool `json:"debugPackets,omitempty"`

	// Audio session overrides.
	NoAudio      bool    `json:"noAudio,omitempty"`
	InputDevice  *string `json:"inputDevice,omitempty"`
	OutputDevice *string `json:"outputDevice,omitempty"`
}

// SessionIdentityDTO describes the resolved identity backing an active session (never exposes private keys).
type SessionIdentityDTO struct {
	Source         string       `json:"source"`
	Profile        *IdentityDTO `json:"profile,omitempty"`
	UID            string       `json:"uid"`
	SecurityLevel  int          `json:"securityLevel"`
	CreatedDefault bool         `json:"createdDefault"`
	ConfigDir      string       `json:"configDir"`
}

// ConnectResp summarizes a newly established session.
type ConnectResp struct {
	SessionID    string             `json:"sessionId"`
	State        string             `json:"state"`
	Address      string             `json:"address,omitempty"`
	BookmarkID   string             `json:"bookmarkId,omitempty"`
	BookmarkName string             `json:"bookmarkName,omitempty"`
	OwnClientID  uint16             `json:"ownClientId"`
	Nickname     string             `json:"nickname"`
	Identity     SessionIdentityDTO `json:"identity"`
	Server       ServerSummaryDTO   `json:"server"`
}

// DisconnectReq disconnects the active session.
type DisconnectReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// DisconnectResp acknowledges disconnection.
type DisconnectResp struct {
	SessionID    string `json:"sessionId,omitempty"`
	Disconnected bool   `json:"disconnected"`
}

// GetStateReq queries the current session connection state.
type GetStateReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ConnectionStateDTO describes the active session's lifecycle state and metadata.
type ConnectionStateDTO struct {
	SessionID         string              `json:"sessionId,omitempty"`
	State             string              `json:"state"`
	Connected         bool                `json:"connected"`
	Address           string              `json:"address,omitempty"`
	BookmarkID        string              `json:"bookmarkId,omitempty"`
	BookmarkName      string              `json:"bookmarkName,omitempty"`
	OwnClientID       uint16              `json:"ownClientId,omitempty"`
	OwnChannelID      uint64              `json:"ownChannelId,omitempty"`
	OwnNickname       string              `json:"ownNickname,omitempty"`
	ChannelEncrypted  bool                `json:"channelEncrypted"`
	PingMs            float64             `json:"pingMs"`
	Revision          uint64              `json:"revision"`
	Identity          *SessionIdentityDTO `json:"identity,omitempty"`
	ConfigDir         string              `json:"configDir"`
}

// GetServerInfoReq queries current server metadata.
type GetServerInfoReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Refresh   bool   `json:"refresh,omitempty"`
}

// ServerSummaryDTO is a JSON-safe snapshot of virtual server properties.
type ServerSummaryDTO struct {
	ID                            uint64  `json:"id"`
	UID                           string  `json:"uid"`
	Name                          string  `json:"name"`
	WelcomeMessage                string  `json:"welcomeMessage,omitempty"`
	HostMessage                   string  `json:"hostMessage,omitempty"`
	HostMessageMode               string  `json:"hostMessageMode,omitempty"`
	Platform                      string  `json:"platform"`
	Version                       string  `json:"version"`
	MaxClients                    uint16  `json:"maxClients"`
	VoiceEncryptionMode           string  `json:"voiceEncryptionMode"`
	ChannelCount                  int     `json:"channelCount"`
	VisibleClientCount            int     `json:"visibleClientCount"`
	PingMs                        float64 `json:"pingMs"`
	UptimeMs                      *int64  `json:"uptimeMs,omitempty"`
	OnlineClients                 *uint16 `json:"onlineClients,omitempty"`
	NeededSecurityLevel           *uint8  `json:"neededSecurityLevel,omitempty"`
	HasPassword                   *bool   `json:"hasPassword,omitempty"`
	AskForPrivilegekey            bool    `json:"askForPrivilegekey,omitempty"`
	HostBannerURL                 string  `json:"hostBannerUrl,omitempty"`
	HostBannerGfxURL              string  `json:"hostBannerGfxUrl,omitempty"`
	HostBannerGfxIntervalSec      uint32  `json:"hostBannerGfxIntervalSec,omitempty"`
	HostBannerMode                uint8   `json:"hostBannerMode,omitempty"`
	HostButtonTooltip             string  `json:"hostButtonTooltip,omitempty"`
	HostButtonURL                 string  `json:"hostButtonUrl,omitempty"`
	HostButtonGfxURL              string  `json:"hostButtonGfxUrl,omitempty"`
	IconID                        uint32  `json:"iconId"`
	DefaultServerGroupID          uint64  `json:"defaultServerGroupId,omitempty"`
	DefaultChannelGroupID         uint64  `json:"defaultChannelGroupId,omitempty"`
	DefaultChannelAdminGroupID    *uint64 `json:"defaultChannelAdminGroupId,omitempty"`
	MinClientVersion              *uint32 `json:"minClientVersion,omitempty"`
	MinAndroidVersion             *uint32 `json:"minAndroidVersion,omitempty"`
	MinIOSVersion                 *uint32 `json:"minIosVersion,omitempty"`
	AntifloodPointsTickReduce     *uint32 `json:"antifloodPointsTickReduce,omitempty"`
	AntifloodPointsToCommandBlock *uint32 `json:"antifloodPointsToCommandBlock,omitempty"`
	AntifloodPointsToIPBlock      *uint32 `json:"antifloodPointsToIpBlock,omitempty"`
	AntifloodPointsToPluginBlock  *uint32 `json:"antifloodPointsToPluginBlock,omitempty"`
	ComplainAutobanCount          *uint32 `json:"complainAutobanCount,omitempty"`
	ComplainAutobanTimeSec        *uint32 `json:"complainAutobanTimeSec,omitempty"`
	ComplainRemoveTimeSec         *uint32 `json:"complainRemoveTimeSec,omitempty"`
}

// UsePrivilegeKeyReq redeems a privilege key (token) on an active server session.
type UsePrivilegeKeyReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Token     string `json:"token"`
}

// PrivilegeKeyDTO describes an unused privilege key (token) on the virtual server.
type PrivilegeKeyDTO struct {
	Token       string `json:"token"`
	Type        string `json:"type"` // "server_group" | "channel_group"
	GroupID     uint64 `json:"groupId"`
	GroupName   string `json:"groupName,omitempty"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
	CreatedUnix int64  `json:"createdUnix"`
	Description string `json:"description,omitempty"`
}

// ListPrivilegeKeysReq lists unused privilege keys on the active virtual server.
type ListPrivilegeKeysReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ListPrivilegeKeysResp returns all unused privilege keys on the active virtual server.
type ListPrivilegeKeysResp struct {
	SessionID string            `json:"sessionId"`
	Keys      []PrivilegeKeyDTO `json:"keys"`
}

// CreatePrivilegeKeyReq creates a new server-group or channel-group privilege key.
type CreatePrivilegeKeyReq struct {
	SessionID   string `json:"sessionId,omitempty"`
	Type        string `json:"type"` // "server_group" | "channel_group"
	GroupID     uint64 `json:"groupId"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	Description string `json:"description,omitempty"`
}

// CreatePrivilegeKeyResp returns the newly generated privilege key and its metadata.
type CreatePrivilegeKeyResp struct {
	SessionID string          `json:"sessionId"`
	Token     string          `json:"token"`
	Key       PrivilegeKeyDTO `json:"key"`
}

// DeletePrivilegeKeyReq deletes an unused privilege key from the server.
type DeletePrivilegeKeyReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Token     string `json:"token"`
}

// EditServerReq edits specified virtual server properties. Nil pointers remain unchanged.
// Setting Password to an empty string clears the server password.
type EditServerReq struct {
	SessionID                     string  `json:"sessionId,omitempty"`
	Name                          *string `json:"name,omitempty"`
	WelcomeMessage                *string `json:"welcomeMessage,omitempty"`
	HostMessage                   *string `json:"hostMessage,omitempty"`
	HostMessageMode               *string `json:"hostMessageMode,omitempty"` // "none" | "log" | "modal" | "modalquit"
	Password                      *string `json:"password,omitempty"`
	MaxClients                    *uint16 `json:"maxClients,omitempty"`
	NeededIdentitySecurityLevel   *uint8  `json:"neededIdentitySecurityLevel,omitempty"`
	HostBannerURL                 *string `json:"hostBannerUrl,omitempty"`
	HostBannerGfxURL              *string `json:"hostBannerGfxUrl,omitempty"`
	HostBannerGfxIntervalSec      *uint32 `json:"hostBannerGfxIntervalSec,omitempty"`
	HostBannerMode                *uint8  `json:"hostBannerMode,omitempty"`
	HostButtonTooltip             *string `json:"hostButtonTooltip,omitempty"`
	HostButtonURL                 *string `json:"hostButtonUrl,omitempty"`
	HostButtonGfxURL              *string `json:"hostButtonGfxUrl,omitempty"`
	IconID                        *uint32 `json:"iconId,omitempty"`
	VoiceEncryptionMode           *string `json:"voiceEncryptionMode,omitempty"`
	DefaultServerGroupID          *uint64 `json:"defaultServerGroupId,omitempty"`
	DefaultChannelGroupID         *uint64 `json:"defaultChannelGroupId,omitempty"`
	DefaultChannelAdminGroupID    *uint64 `json:"defaultChannelAdminGroupId,omitempty"`
	MinClientVersion              *uint32 `json:"minClientVersion,omitempty"`
	MinAndroidVersion             *uint32 `json:"minAndroidVersion,omitempty"`
	MinIOSVersion                 *uint32 `json:"minIosVersion,omitempty"`
	AntifloodPointsTickReduce     *uint32 `json:"antifloodPointsTickReduce,omitempty"`
	AntifloodPointsToCommandBlock *uint32 `json:"antifloodPointsToCommandBlock,omitempty"`
	AntifloodPointsToIPBlock      *uint32 `json:"antifloodPointsToIpBlock,omitempty"`
	AntifloodPointsToPluginBlock  *uint32 `json:"antifloodPointsToPluginBlock,omitempty"`
	ComplainAutobanCount          *uint32 `json:"complainAutobanCount,omitempty"`
	ComplainAutobanTimeSec        *uint32 `json:"complainAutobanTimeSec,omitempty"`
	ComplainRemoveTimeSec         *uint32 `json:"complainRemoveTimeSec,omitempty"`
}

// BanEntryDTO describes an active ban rule on the virtual server.
type BanEntryDTO struct {
	BanID             uint32 `json:"banId"`
	IP                string `json:"ip,omitempty"`
	Name              string `json:"name,omitempty"`
	UID               string `json:"uid,omitempty"`
	LastNickname      string `json:"lastNickname,omitempty"`
	CreatedUnix       int64  `json:"createdUnix"`
	DurationSec       int64  `json:"durationSec"` // 0 = permanent
	InvokerDatabaseID uint64 `json:"invokerDatabaseId,omitempty"`
	InvokerName       string `json:"invokerName,omitempty"`
	Reason            string `json:"reason,omitempty"`
	Enforcements      uint32 `json:"enforcements"`
}

// ListBansReq fetches all active ban rules on the virtual server.
type ListBansReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ListBansResp returns all active ban rules on the virtual server.
type ListBansResp struct {
	SessionID string        `json:"sessionId"`
	Bans      []BanEntryDTO `json:"bans"`
}

// AddBanReq adds a manual ban rule matching IP, Name, and/or UID. DurationSec <= 0 means permanent.
type AddBanReq struct {
	SessionID   string `json:"sessionId,omitempty"`
	IP          string `json:"ip,omitempty"`
	Name        string `json:"name,omitempty"`
	UID         string `json:"uid,omitempty"`
	DurationSec int64  `json:"durationSec,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// DeleteBanReq removes an active ban rule by BanID.
type DeleteBanReq struct {
	SessionID string `json:"sessionId,omitempty"`
	BanID     uint32 `json:"banId"`
}

// ServerInfoDTO wraps ServerSummaryDTO with session context.
type ServerInfoDTO struct {
	SessionID string           `json:"sessionId"`
	Server    ServerSummaryDTO `json:"server"`
}

// GetConnectionStatsReq queries local transport, voice RX, and optional server-reported connection metrics.
type GetConnectionStatsReq struct {
	SessionID string `json:"sessionId,omitempty"`
	// TargetClientID optionally requests server-side ConnectionClientData for another visible client.
	// Zero defaults to our own client.
	TargetClientID uint16 `json:"targetClientId,omitempty"`
	// TargetClientName optionally resolves a visible client by nickname when TargetClientID == 0.
	TargetClientName string `json:"targetClientName,omitempty"`
	// RefreshServerStats triggers on-demand getconnectioninfo / serverrequestconnectioninfo (guarded by TTL).
	RefreshServerStats bool `json:"refreshServerStats,omitempty"`
	// IncludeServer includes server-wide ConnectionServerData when available.
	IncludeServer bool `json:"includeServer,omitempty"`
}

// LocalTransportStatsDTO holds zero-overhead local UDP transport telemetry.
type LocalTransportStatsDTO struct {
	PingMs                   float64 `json:"pingMs"`
	PingDeviationMs          float64 `json:"pingDeviationMs"`
	PingsSent                uint64  `json:"pingsSent"`
	PongsReceived            uint64  `json:"pongsReceived"`
	PingsLost                uint64  `json:"pingsLost"`
	PingLossRate             float64 `json:"pingLossRate"`
	PacketsRetransmittedCtrl uint64  `json:"packetsRetransmittedCtrl"`

	PacketsSentSpeech uint64 `json:"packetsSentSpeech"`
	BytesSentSpeech   uint64 `json:"bytesSentSpeech"`
	PacketsRecvSpeech uint64 `json:"packetsRecvSpeech"`
	BytesRecvSpeech   uint64 `json:"bytesRecvSpeech"`
	PacketsSentCtrl   uint64 `json:"packetsSentCtrl"`
	BytesSentCtrl     uint64 `json:"bytesSentCtrl"`
	PacketsRecvCtrl   uint64 `json:"packetsRecvCtrl"`
	BytesRecvCtrl     uint64 `json:"bytesRecvCtrl"`
	PacketsSentKeep   uint64 `json:"packetsSentKeep"`
	BytesSentKeep     uint64 `json:"bytesSentKeep"`
	PacketsRecvKeep   uint64 `json:"packetsRecvKeep"`
	BytesRecvKeep     uint64 `json:"bytesRecvKeep"`

	BandwidthSent1sSpeech uint64 `json:"bandwidthSent1sSpeech"`
	BandwidthSent1sCtrl   uint64 `json:"bandwidthSent1sCtrl"`
	BandwidthSent1sKeep   uint64 `json:"bandwidthSent1sKeep"`
	BandwidthSent1sTotal  uint64 `json:"bandwidthSent1sTotal"`
	BandwidthSent1mSpeech uint64 `json:"bandwidthSent1mSpeech"`
	BandwidthSent1mCtrl   uint64 `json:"bandwidthSent1mCtrl"`
	BandwidthSent1mKeep   uint64 `json:"bandwidthSent1mKeep"`
	BandwidthSent1mTotal  uint64 `json:"bandwidthSent1mTotal"`

	BandwidthRecv1sSpeech uint64 `json:"bandwidthRecv1sSpeech"`
	BandwidthRecv1sCtrl   uint64 `json:"bandwidthRecv1sCtrl"`
	BandwidthRecv1sKeep   uint64 `json:"bandwidthRecv1sKeep"`
	BandwidthRecv1sTotal  uint64 `json:"bandwidthRecv1sTotal"`
	BandwidthRecv1mSpeech uint64 `json:"bandwidthRecv1mSpeech"`
	BandwidthRecv1mCtrl   uint64 `json:"bandwidthRecv1mCtrl"`
	BandwidthRecv1mKeep   uint64 `json:"bandwidthRecv1mKeep"`
	BandwidthRecv1mTotal  uint64 `json:"bandwidthRecv1mTotal"`
}

// VoiceRXStatsDTO holds local RX JitterBuffer, FEC/PLC, and hardware buffer health counters.
type VoiceRXStatsDTO struct {
	ActiveDecoders     int     `json:"activeDecoders"`
	ActiveTalkers      int     `json:"activeTalkers"`
	PacketsReceived    uint64  `json:"packetsReceived"`
	PacketsPlayed      uint64  `json:"packetsPlayed"`
	PacketsLost        uint64  `json:"packetsLost"`
	PacketLossRate     float64 `json:"packetLossRate"`
	FECRecovered       uint64  `json:"fecRecovered"`
	PLCCount           uint64  `json:"plcCount"`
	DecodeErrors       uint64  `json:"decodeErrors"`
	CaptureOverruns    uint64  `json:"captureOverruns"`
	PlaybackUnderflows uint64  `json:"playbackUnderflows"`
}

// ServerClientStatsDTO holds server-reported metrics from notifyconnectioninfo.
type ServerClientStatsDTO struct {
	PingMs          *float64 `json:"pingMs,omitempty"`
	PingDeviationMs *float64 `json:"pingDeviationMs,omitempty"`
	ConnectedMs     *int64   `json:"connectedMs,omitempty"`
	IdleMs          int64    `json:"idleMs"`
	ClientAddress   string   `json:"clientAddress,omitempty"`

	C2SPacketlossSpeech    float64  `json:"c2sPacketlossSpeech"`
	C2SPacketlossKeepalive float64  `json:"c2sPacketlossKeepalive"`
	C2SPacketlossControl   float64  `json:"c2sPacketlossControl"`
	C2SPacketlossTotal     float64  `json:"c2sPacketlossTotal"`
	S2CPacketlossSpeech    *float64 `json:"s2cPacketlossSpeech,omitempty"`
	S2CPacketlossKeepalive *float64 `json:"s2cPacketlossKeepalive,omitempty"`
	S2CPacketlossControl   *float64 `json:"s2cPacketlossControl,omitempty"`
	S2CPacketlossTotal     *float64 `json:"s2cPacketlossTotal,omitempty"`

	PacketsSentSpeech        *uint64 `json:"packetsSentSpeech,omitempty"`
	PacketsSentKeepalive     *uint64 `json:"packetsSentKeepalive,omitempty"`
	PacketsSentControl       *uint64 `json:"packetsSentControl,omitempty"`
	BytesSentSpeech          *uint64 `json:"bytesSentSpeech,omitempty"`
	BytesSentKeepalive       *uint64 `json:"bytesSentKeepalive,omitempty"`
	BytesSentControl         *uint64 `json:"bytesSentControl,omitempty"`
	PacketsReceivedSpeech    *uint64 `json:"packetsReceivedSpeech,omitempty"`
	PacketsReceivedKeepalive *uint64 `json:"packetsReceivedKeepalive,omitempty"`
	PacketsReceivedControl   *uint64 `json:"packetsReceivedControl,omitempty"`
	BytesReceivedSpeech      *uint64 `json:"bytesReceivedSpeech,omitempty"`
	BytesReceivedKeepalive   *uint64 `json:"bytesReceivedKeepalive,omitempty"`
	BytesReceivedControl     *uint64 `json:"bytesReceivedControl,omitempty"`

	BandwidthSent1sSpeech    *uint64 `json:"bandwidthSent1sSpeech,omitempty"`
	BandwidthSent1sKeepalive *uint64 `json:"bandwidthSent1sKeepalive,omitempty"`
	BandwidthSent1sControl   *uint64 `json:"bandwidthSent1sControl,omitempty"`
	BandwidthSent1mSpeech    *uint64 `json:"bandwidthSent1mSpeech,omitempty"`
	BandwidthSent1mKeepalive *uint64 `json:"bandwidthSent1mKeepalive,omitempty"`
	BandwidthSent1mControl   *uint64 `json:"bandwidthSent1mControl,omitempty"`
	BandwidthRecv1sSpeech    *uint64 `json:"bandwidthRecv1sSpeech,omitempty"`
	BandwidthRecv1sKeepalive *uint64 `json:"bandwidthRecv1sKeepalive,omitempty"`
	BandwidthRecv1sControl   *uint64 `json:"bandwidthRecv1sControl,omitempty"`
	BandwidthRecv1mSpeech    *uint64 `json:"bandwidthRecv1mSpeech,omitempty"`
	BandwidthRecv1mKeepalive *uint64 `json:"bandwidthRecv1mKeepalive,omitempty"`
	BandwidthRecv1mControl   *uint64 `json:"bandwidthRecv1mControl,omitempty"`
}

// ServerConnectionStatsDTO holds server-wide metrics from notifyserverconnectioninfo.
type ServerConnectionStatsDTO struct {
	PingMs               float64 `json:"pingMs"`
	PacketlossTotal      float64 `json:"packetlossTotal"`
	ConnectedTimeMs      int64   `json:"connectedTimeMs"`
	PacketsSentTotal     uint64  `json:"packetsSentTotal"`
	BytesSentTotal       uint64  `json:"bytesSentTotal"`
	PacketsReceivedTotal uint64  `json:"packetsReceivedTotal"`
	BytesReceivedTotal   uint64  `json:"bytesReceivedTotal"`
	BandwidthSent1sTotal uint64  `json:"bandwidthSent1sTotal"`
	BandwidthSent1mTotal uint64  `json:"bandwidthSent1mTotal"`
	BandwidthRecv1sTotal uint64  `json:"bandwidthRecv1sTotal"`
	BandwidthRecv1mTotal uint64  `json:"bandwidthRecv1mTotal"`
}

// ConnectionStatsDTO combines local real-time transport/voice stats with optional server-side stats.
type ConnectionStatsDTO struct {
	SessionID                  string                    `json:"sessionId"`
	ClientID                   uint16                    `json:"clientId"`
	ClientName                 string                    `json:"clientName,omitempty"`
	IsSelf                     bool                      `json:"isSelf"`
	Connected                  bool                      `json:"connected"`
	ConnectedAt                *time.Time                `json:"connectedAt,omitempty"`
	ConnectedMs                int64                     `json:"connectedMs"`
	Local                      LocalTransportStatsDTO    `json:"local"`
	VoiceRX                    VoiceRXStatsDTO           `json:"voiceRx"`
	ServerClientStatsAvailable bool                      `json:"serverClientStatsAvailable"`
	ServerClientStats          *ServerClientStatsDTO     `json:"serverClientStats,omitempty"`
	ServerStatsAvailable       bool                      `json:"serverStatsAvailable"`
	ServerStats                *ServerConnectionStatsDTO `json:"serverStats,omitempty"`
	CollectedAt                time.Time                 `json:"collectedAt"`
}

// UpdateProfileReq updates our own nickname and/or description on the server.
type UpdateProfileReq struct {
	SessionID   string  `json:"sessionId,omitempty"`
	Nickname    *string `json:"nickname,omitempty"`
	Description *string `json:"description,omitempty"`
}

// SetAwayReq updates our own away flag and away message.
type SetAwayReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Away      bool   `json:"away"`
	Message   string `json:"message,omitempty"`
}

// RequestTalkPowerReq requests or cancels talk power in a moderated channel.
type RequestTalkPowerReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Request   bool   `json:"request"`
	Message   string `json:"message,omitempty"`
}

// --- Channel & Client Tree DTOs ---

// ServerGroupDTO describes a TS3 server group.
type ServerGroupDTO struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	GroupType   string `json:"groupType,omitempty"` // "template" | "regular" | "query"
	IconID      uint32 `json:"iconId"`
	SortID      int32  `json:"sortId"`
	IsPermanent bool   `json:"isPermanent"`
}

// ChannelGroupDTO describes a TS3 channel group.
type ChannelGroupDTO struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	GroupType   string `json:"groupType,omitempty"` // "template" | "regular" | "query"
	IconID      uint32 `json:"iconId"`
	SortID      int32  `json:"sortId"`
	IsPermanent bool   `json:"isPermanent"`
}

// ChannelDTO is a JSON-safe snapshot of a TS3 channel.
type ChannelDTO struct {
	ID               uint64  `json:"id"`
	ParentID         uint64  `json:"parentId"`
	Order            uint64  `json:"order"`
	Name             string  `json:"name"`
	Topic            string  `json:"topic,omitempty"`
	Description      string  `json:"description,omitempty"`
	ChannelType      string  `json:"channelType"`
	Codec            string  `json:"codec"`
	CodecQuality     uint8   `json:"codecQuality"`
	IsDefault        bool    `json:"isDefault"`
	HasPassword      bool    `json:"hasPassword"`
	IsUnencrypted    *bool   `json:"isUnencrypted,omitempty"`
	VoiceEncrypted   bool    `json:"voiceEncrypted"`
	Subscribed       bool    `json:"subscribed"`
	NeededTalkPower  int32   `json:"neededTalkPower"`
	ForcedSilence    bool    `json:"forcedSilence"`
	MaxClients       string  `json:"maxClients,omitempty"`
	MaxFamilyClients string  `json:"maxFamilyClients,omitempty"`
	PhoneticName     string  `json:"phoneticName,omitempty"`
	IconID           uint32  `json:"iconId"`
	DeleteDelaySec   *uint32 `json:"deleteDelaySec,omitempty"`
}

// ClientDTO is a JSON-safe snapshot of a visible TS3 client.
type ClientDTO struct {
	ID                    uint16   `json:"id"`
	DatabaseID            uint64   `json:"databaseId"`
	ChannelID             uint64   `json:"channelId"`
	UID                   string   `json:"uid,omitempty"`
	Name                  string   `json:"name"`
	PhoneticName          string   `json:"phoneticName,omitempty"`
	Description           string   `json:"description,omitempty"`
	ClientType            string   `json:"clientType"`
	InputMuted            bool     `json:"inputMuted"`
	OutputMuted           bool     `json:"outputMuted"`
	OutputOnlyMuted       bool     `json:"outputOnlyMuted"`
	InputHardwareEnabled  bool     `json:"inputHardwareEnabled"`
	OutputHardwareEnabled bool     `json:"outputHardwareEnabled"`
	TalkPower             int32    `json:"talkPower"`
	TalkPowerGranted      bool     `json:"talkPowerGranted"`
	CanMove               *bool    `json:"canMove,omitempty"`
	TalkPowerRequesting   bool     `json:"talkPowerRequesting"`
	TalkPowerRequestMsg   string   `json:"talkPowerRequestMsg,omitempty"`
	IsAway                bool     `json:"isAway"`
	AwayMessage           string   `json:"awayMessage,omitempty"`
	IsPrioritySpeaker     bool     `json:"isPrioritySpeaker"`
	IsChannelCommander    bool     `json:"isChannelCommander"`
	UnreadMessages        uint32   `json:"unreadMessages"`
	IsRecording           bool     `json:"isRecording"`
	IsTalking             bool     `json:"isTalking"`
	IsWhispering          bool     `json:"isWhispering"`
	CountryCode           string   `json:"countryCode,omitempty"`
	ServerGroups          []uint64 `json:"serverGroups,omitempty"`
	ChannelGroupID        uint64   `json:"channelGroupId"`
	IconID                uint32   `json:"iconId"`
	AvatarHash            string   `json:"avatarHash,omitempty"`
	Version               string   `json:"version,omitempty"`
	Platform              string   `json:"platform,omitempty"`
	ConnectionsTotal      uint32   `json:"connectionsTotal,omitempty"`
}

// ChannelTreeNodeDTO represents one channel node with sorted clients and subchannels.
type ChannelTreeNodeDTO struct {
	Channel  ChannelDTO           `json:"channel"`
	Clients  []ClientDTO          `json:"clients,omitempty"`
	Children []ChannelTreeNodeDTO `json:"children,omitempty"`
	Depth    int                  `json:"depth"`
}

// GetChannelTreeReq requests a complete ordered channel tree snapshot.
type GetChannelTreeReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ChannelTreeSnapshotDTO is a complete ordered snapshot of the server world view.
type ChannelTreeSnapshotDTO struct {
	SessionID     string               `json:"sessionId"`
	Revision      uint64               `json:"revision"`
	OwnClientID   uint16               `json:"ownClientId"`
	Server        ServerSummaryDTO     `json:"server"`
	Tree          []ChannelTreeNodeDTO `json:"tree"`
	ServerGroups  []ServerGroupDTO     `json:"serverGroups,omitempty"`
	ChannelGroups []ChannelGroupDTO    `json:"channelGroups,omitempty"`
}

// GetChannelReq queries one channel by ID, name, or current channel (when both empty/0).
type GetChannelReq struct {
	SessionID          string `json:"sessionId,omitempty"`
	ChannelID          uint64 `json:"channelId,omitempty"`
	ChannelName        string `json:"channelName,omitempty"`
	RefreshDescription bool   `json:"refreshDescription,omitempty"`
}

// ChannelDetailDTO returns channel details along with its visible clients.
type ChannelDetailDTO struct {
	SessionID string      `json:"sessionId"`
	Channel   ChannelDTO  `json:"channel"`
	Clients   []ClientDTO `json:"clients,omitempty"`
}

// GetClientReq queries one visible client by ID, nickname, or self (when both empty/0).
type GetClientReq struct {
	SessionID             string `json:"sessionId,omitempty"`
	ClientID              uint16 `json:"clientId,omitempty"`
	ClientName            string `json:"clientName,omitempty"`
	RefreshVariables      bool   `json:"refreshVariables,omitempty"`
	RefreshConnectionInfo bool   `json:"refreshConnectionInfo,omitempty"`
}

// ClientDetailDTO returns client details along with resolved channel name and optional stats.
type ClientDetailDTO struct {
	SessionID       string                `json:"sessionId"`
	Client          ClientDTO             `json:"client"`
	ChannelName     string                `json:"channelName,omitempty"`
	ConnectionStats *ServerClientStatsDTO `json:"connectionStats,omitempty"`
}

// JoinChannelReq moves our client into a channel by ID or name.
type JoinChannelReq struct {
	SessionID   string `json:"sessionId,omitempty"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
	Password    string `json:"password,omitempty"`
}

// JoinChannelResp confirms the target channel after joining.
type JoinChannelResp struct {
	SessionID string     `json:"sessionId"`
	Channel   ChannelDTO `json:"channel"`
}

// SubscribeChannelReq subscribes to one channel (by ID/name) or all channels (All=true).
type SubscribeChannelReq struct {
	SessionID   string `json:"sessionId,omitempty"`
	All         bool   `json:"all,omitempty"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
}

// SubscribeChannelResp reports which channel (or all) was subscribed.
type SubscribeChannelResp struct {
	OK          bool   `json:"ok"`
	All         bool   `json:"all"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
}

// UnsubscribeChannelReq unsubscribes from one channel (by ID/name) or all channels (All=true).
type UnsubscribeChannelReq struct {
	SessionID   string `json:"sessionId,omitempty"`
	All         bool   `json:"all,omitempty"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
}

// KickClientReq kicks a visible client from their channel ("channel") or the server ("server").
type KickClientReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	Scope            string `json:"scope"` // "channel" | "server"
	Reason           string `json:"reason,omitempty"`
}

// BanClientReq bans a visible client. DurationSec <= 0 creates a permanent ban.
type BanClientReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	DurationSec      int64  `json:"durationSec,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// MoveClientReq moves a visible client to the target channel.
type MoveClientReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	ChannelID        uint64 `json:"channelId,omitempty"`
	ChannelName      string `json:"channelName,omitempty"`
	Password         string `json:"password,omitempty"`
}

// SetClientTalkPowerReq grants or revokes talk power for a visible client.
type SetClientTalkPowerReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	Granted          bool   `json:"granted"`
}

// SetClientServerGroupReq adds or removes a client from a server group.
// Accepts either ClientDatabaseID or a visible TargetClientID / TargetClientName.
type SetClientServerGroupReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	ClientDatabaseID uint64 `json:"clientDatabaseId,omitempty"`
	ServerGroupID    uint64 `json:"serverGroupId"`
}

// SetClientChannelGroupReq assigns a client's channel group inside ChannelID
// (or the target visible client's current channel when ChannelID == 0).
type SetClientChannelGroupReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	ClientDatabaseID uint64 `json:"clientDatabaseId,omitempty"`
	ChannelID        uint64 `json:"channelId,omitempty"`
	ChannelGroupID   uint64 `json:"channelGroupId"`
}

// CreateChannelReq creates a top-level channel or sub-channel (when ParentID != 0).
type CreateChannelReq struct {
	SessionID            string  `json:"sessionId,omitempty"`
	ParentID             uint64  `json:"parentId,omitempty"`
	Name                 string  `json:"name"`
	Topic                string  `json:"topic,omitempty"`
	Description          string  `json:"description,omitempty"`
	Password             string  `json:"password,omitempty"`
	ChannelType          string  `json:"channelType,omitempty"` // "permanent" | "semipermanent" | "temporary"
	Codec                string  `json:"codec,omitempty"`       // "opus_voice" | "opus_music"
	CodecQuality         *uint8  `json:"codecQuality,omitempty"`
	MaxClients           *int32  `json:"maxClients,omitempty"` // < 0 means unlimited
	IconID               *uint32 `json:"iconId,omitempty"`
	NeededTalkPower      *int32  `json:"neededTalkPower,omitempty"`
	NeededSubscribePower *int32  `json:"neededSubscribePower,omitempty"`
	IsDefault            *bool   `json:"isDefault,omitempty"`
	PhoneticName         *string `json:"phoneticName,omitempty"`
	MaxFamilyClients     *int32  `json:"maxFamilyClients,omitempty"`
	IsUnencrypted        *bool   `json:"isUnencrypted,omitempty"`
	DeleteDelaySec       *uint32 `json:"deleteDelaySec,omitempty"`
}

// EditChannelReq edits specified fields of an existing channel. Nil pointers remain unchanged.
// Setting Password to an empty string clears the channel password.
type EditChannelReq struct {
	SessionID            string  `json:"sessionId,omitempty"`
	ChannelID            uint64  `json:"channelId"`
	Name                 *string `json:"name,omitempty"`
	Topic                *string `json:"topic,omitempty"`
	Description          *string `json:"description,omitempty"`
	Password             *string `json:"password,omitempty"`
	ChannelType          *string `json:"channelType,omitempty"`
	Codec                *string `json:"codec,omitempty"`
	CodecQuality         *uint8  `json:"codecQuality,omitempty"`
	MaxClients           *int32  `json:"maxClients,omitempty"` // < 0 means unlimited
	IconID               *uint32 `json:"iconId,omitempty"`
	NeededTalkPower      *int32  `json:"neededTalkPower,omitempty"`
	NeededSubscribePower *int32  `json:"neededSubscribePower,omitempty"`
	IsDefault            *bool   `json:"isDefault,omitempty"`
	PhoneticName         *string `json:"phoneticName,omitempty"`
	MaxFamilyClients     *int32  `json:"maxFamilyClients,omitempty"`
	IsUnencrypted        *bool   `json:"isUnencrypted,omitempty"`
	DeleteDelaySec       *uint32 `json:"deleteDelaySec,omitempty"`
}

// DeleteChannelReq deletes an existing channel.
type DeleteChannelReq struct {
	SessionID   string `json:"sessionId,omitempty"`
	ChannelID   uint64 `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

// MoveChannelReq reparents and/or reorders an existing channel.
// OrderID is the preceding sibling channel ID under ParentID (0 moves it to the top).
type MoveChannelReq struct {
	SessionID string `json:"sessionId,omitempty"`
	ChannelID uint64 `json:"channelId"`
	ParentID  uint64 `json:"parentId"`
	OrderID   uint64 `json:"orderId"`
}

// --- Chat DTOs ---

// SendServerMessageReq sends a broadcast message to server chat.
type SendServerMessageReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Message   string `json:"message"`
}

// SendChannelMessageReq sends a text message to the current channel chat.
type SendChannelMessageReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Message   string `json:"message"`
}

// SendPrivateMessageReq sends a direct text message to a client by ID or nickname.
type SendPrivateMessageReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	Message          string `json:"message"`
}

// PokeClientReq sends a poke alert to a client by ID or nickname.
type PokeClientReq struct {
	SessionID        string `json:"sessionId,omitempty"`
	TargetClientID   uint16 `json:"targetClientId,omitempty"`
	TargetClientName string `json:"targetClientName,omitempty"`
	Message          string `json:"message,omitempty"`
}

// --- Voice & Audio Device DTOs ---

// AudioDeviceDTO describes an active OS audio capture or playback endpoint.
type AudioDeviceDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	IsDefault bool   `json:"isDefault"`
}

// AudioLevelDTO carries throttled TX microphone energy, dynamic VAD marker, and speaking flags.
type AudioLevelDTO struct {
	RMSDB              float64 `json:"rmsDb"`
	PeakDB             float64 `json:"peakDb"`
	NoiseFloorDB       float64 `json:"noiseFloorDb"`
	DynamicThresholdDB float64 `json:"dynamicThresholdDb"`
	SpeechProb         float64 `json:"speechProb"`
	Active             bool    `json:"active"`
	Whispering         bool    `json:"whispering"`
}

// WhisperTargetDTO configures NP=0 direct or NP=1 group voice whisper targets.
type WhisperTargetDTO struct {
	GroupMode   bool     `json:"groupMode"`
	ChannelIDs  []uint64 `json:"channelIds,omitempty"`
	ClientIDs   []uint16 `json:"clientIds,omitempty"`
	GroupType   string   `json:"groupType,omitempty"`
	GroupTarget string   `json:"groupTarget,omitempty"`
	TargetID    uint64   `json:"targetId,omitempty"`
}

// VoiceStatusDTO is a full JSON-safe snapshot of the voice engine state.
type VoiceStatusDTO struct {
	SessionID          string            `json:"sessionId,omitempty"`
	Running            bool              `json:"running"`
	InputHardware      bool              `json:"inputHardware"`
	OutputHardware     bool              `json:"outputHardware"`
	InputDevice        AudioDeviceDTO    `json:"inputDevice"`
	OutputDevice       AudioDeviceDTO    `json:"outputDevice"`
	CaptureMode        string            `json:"captureMode"`
	VADMode            string            `json:"vadMode"`
	VADSensitivity     float64           `json:"vadSensitivity"`
	VADThresholdDB     float64           `json:"vadThresholdDb"`
	VADHangoverMs      int               `json:"vadHangoverMs"`
	NoiseFloorDB       float64           `json:"noiseFloorDb"`
	DynamicThresholdDB float64           `json:"dynamicThresholdDb"`
	NoiseSuppression   string            `json:"noiseSuppression"`
	InputGainDB        float64           `json:"inputGainDb"`
	SpeechDSPEnabled   bool              `json:"speechDspEnabled"`
	InputMuted         bool              `json:"inputMuted"`
	OutputMuted        bool              `json:"outputMuted"`
	MasterVolume       float64           `json:"masterVolume"`
	ChannelCodec       string            `json:"channelCodec"`
	ChannelQuality     uint8             `json:"channelQuality"`
	ChannelEncrypted   bool              `json:"channelEncrypted"`
	Talking            bool              `json:"talking"`
	Whispering         bool              `json:"whispering"`
	WhisperActive      bool              `json:"whisperActive"`
	WhisperTarget      *WhisperTargetDTO `json:"whisperTarget,omitempty"`
	LastLevel          AudioLevelDTO     `json:"lastLevel"`
	VoiceRX            VoiceRXStatsDTO   `json:"voiceRx"`

	EchoCancellation          bool `json:"echoCancellation"`
	EchoCancellationSupported bool `json:"echoCancellationSupported"`
}

// GetVoiceStatusReq queries current voice engine status.
type GetVoiceStatusReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// StartVoiceReq starts audio hardware capture/playback for the active session.
type StartVoiceReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// StopVoiceReq stops audio hardware capture/playback for the active session.
type StopVoiceReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// SetMuteReq toggles (Muted == nil) or sets microphone/speaker mute state.
type SetMuteReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Muted     *bool  `json:"muted,omitempty"`
}

// SetCaptureModeReq switches microphone capture mode ("vad" | "ptt" | "continuous").
type SetCaptureModeReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Mode      string `json:"mode"`
	Persist   *bool  `json:"persist,omitempty"`
}

// SetVADReq configures Automatic or Manual VAD parameters.
type SetVADReq struct {
	SessionID   string   `json:"sessionId,omitempty"`
	Mode        string   `json:"mode,omitempty"`
	Sensitivity *float64 `json:"sensitivity,omitempty"`
	ThresholdDB *float64 `json:"thresholdDb,omitempty"`
	HangoverMs  *int     `json:"hangoverMs,omitempty"`
	Persist     *bool    `json:"persist,omitempty"`
}

// SetNoiseSuppressionReq updates the RNNoise preset ("off" | "low" | "medium" | "high").
type SetNoiseSuppressionReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Level     string `json:"level"`
	Persist   *bool  `json:"persist,omitempty"`
}

// SetInputGainReq updates the TX microphone gain in dB [-24, +24].
type SetInputGainReq struct {
	SessionID string  `json:"sessionId,omitempty"`
	GainDB    float64 `json:"gainDb"`
	Persist   *bool   `json:"persist,omitempty"`
}

// SetSpeechDSPReq enables or disables TX upward/downward AGC (toggles when Enabled == nil).
type SetSpeechDSPReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
	Persist   *bool  `json:"persist,omitempty"`
}

// SetEchoCancellationReq controls desktop software echo cancellation.
// A nil Enabled toggles the current value. Persist defaults to true.
type SetEchoCancellationReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
	Persist   *bool  `json:"persist,omitempty"`
}

// SetPTTReq activates or releases Push-To-Talk.
type SetPTTReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Active    bool   `json:"active"`
}

// SetMasterVolumeReq sets playback master volume multiplier [0.0, 4.0].
type SetMasterVolumeReq struct {
	SessionID string  `json:"sessionId,omitempty"`
	Volume    float64 `json:"volume"`
	Persist   *bool   `json:"persist,omitempty"`
}

// SetUserVolumeReq sets an individual volume multiplier [0.0, 4.0] by client ID, nickname, or UID.
type SetUserVolumeReq struct {
	SessionID  string  `json:"sessionId,omitempty"`
	ClientID   uint16  `json:"clientId,omitempty"`
	ClientName string  `json:"clientName,omitempty"`
	UID        string  `json:"uid,omitempty"`
	Volume     float64 `json:"volume"`
	Persist    *bool   `json:"persist,omitempty"`
}

// DeleteUserVolumeReq removes an individual volume override by client ID, nickname, or UID.
type DeleteUserVolumeReq struct {
	SessionID  string `json:"sessionId,omitempty"`
	ClientID   uint16 `json:"clientId,omitempty"`
	ClientName string `json:"clientName,omitempty"`
	UID        string `json:"uid,omitempty"`
	Persist    *bool  `json:"persist,omitempty"`
}

// UserVolumeResp returns the resolved client label, UID, and effective volume.
type UserVolumeResp struct {
	UID    string  `json:"uid"`
	Label  string  `json:"label"`
	Volume float64 `json:"volume"`
}

// SetWhisperTargetReq configures whisper recipients. Direct references can also be resolved by name.
type SetWhisperTargetReq struct {
	SessionID    string           `json:"sessionId,omitempty"`
	Target       WhisperTargetDTO `json:"target"`
	ClientNames  []string         `json:"clientNames,omitempty"`
	ChannelNames []string         `json:"channelNames,omitempty"`
}

// SetWhisperActiveReq starts or stops active whisper transmission.
type SetWhisperActiveReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Active    bool   `json:"active"`
}

// ClearWhisperReq clears configured whisper targets and flushes active whisper TX.
type ClearWhisperReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ListAudioDevicesReq enumerates OS audio capture & playback devices.
type ListAudioDevicesReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// ListAudioDevicesResp returns enumerated devices and currently active IDs.
type ListAudioDevicesResp struct {
	CaptureDevices   []AudioDeviceDTO `json:"captureDevices"`
	PlaybackDevices  []AudioDeviceDTO `json:"playbackDevices"`
	ActiveInputID    string           `json:"activeInputId,omitempty"`
	ActiveOutputID   string           `json:"activeOutputId,omitempty"`
	CaptureError     string           `json:"captureError,omitempty"`
	PlaybackError    string           `json:"playbackError,omitempty"`
}

// SetAudioDeviceReq hot-switches the active input or output device ("default" or "" selects OS default).
type SetAudioDeviceReq struct {
	SessionID string `json:"sessionId,omitempty"`
	DeviceID  string `json:"deviceId"`
	Persist   *bool  `json:"persist,omitempty"`
}

// SetAudioDeviceResp reports the active device and hardware state after switching.
type SetAudioDeviceResp struct {
	Device   AudioDeviceDTO `json:"device"`
	Hardware bool           `json:"hardware"`
	Persisted bool          `json:"persisted"`
}

// StartMicTestReq starts an offline local microphone test (optionally with self-monitoring loopback).
type StartMicTestReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Loopback  bool   `json:"loopback,omitempty"`
}

// StopMicTestReq stops an active local microphone test and releases audio hardware.
type StopMicTestReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

// MicTestStatusDTO reports the state of local microphone testing.
type MicTestStatusDTO struct {
	Running            bool           `json:"running"`
	Loopback           bool           `json:"loopback"`
	UsingActiveSession bool           `json:"usingActiveSession"`
	InputDevice        AudioDeviceDTO `json:"inputDevice"`
	OutputDevice       AudioDeviceDTO `json:"outputDevice"`
}

// --- Identity DTOs ---

// IdentityDTO is the public metadata of a stored identity (private key material is never returned).
type IdentityDTO struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	DefaultNickname  string    `json:"defaultNickname,omitempty"`
	PhoneticNickname string    `json:"phoneticNickname,omitempty"`
	UID              string    `json:"uid"`
	SecurityLevel    int       `json:"securityLevel"`
	KeyOffset        uint64    `json:"keyOffset"`
	IsDefault        bool      `json:"isDefault"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

type ListIdentitiesReq struct{}

type ListIdentitiesResp struct {
	ConfigDir  string        `json:"configDir"`
	Identities []IdentityDTO `json:"identities"`
}

type GetIdentityReq struct {
	IDOrName string `json:"idOrName"`
}

type GetDefaultIdentityReq struct{}

type CreateIdentityReq struct {
	Name             string `json:"name,omitempty"`
	DefaultNickname  string `json:"defaultNickname,omitempty"`
	PhoneticNickname string `json:"phoneticNickname,omitempty"`
	MinSecurityLevel int    `json:"minSecurityLevel,omitempty"`
	SetDefault       bool   `json:"setDefault,omitempty"`
}

type UpdateIdentityReq struct {
	IDOrName         string  `json:"idOrName"`
	Name             *string `json:"name,omitempty"`
	DefaultNickname  *string `json:"defaultNickname,omitempty"`
	PhoneticNickname *string `json:"phoneticNickname,omitempty"`
}

type SetDefaultIdentityReq struct {
	IDOrName string `json:"idOrName"`
}

type DeleteIdentityReq struct {
	IDOrName string `json:"idOrName"`
}

type ImportIdentityINIReq struct {
	FilePath         string `json:"filePath,omitempty"`
	Content          string `json:"content,omitempty"`
	Name             string `json:"name,omitempty"`
	DefaultNickname  string `json:"defaultNickname,omitempty"`
	PhoneticNickname string `json:"phoneticNickname,omitempty"`
	SetDefault       bool   `json:"setDefault,omitempty"`
}

type ExportIdentityINIReq struct {
	IDOrName string `json:"idOrName"`
	FilePath string `json:"filePath,omitempty"`
}

type ExportIdentityINIResp struct {
	Identity IdentityDTO `json:"identity"`
	FilePath string      `json:"filePath,omitempty"`
	Content  string      `json:"content,omitempty"`
}

type ImproveSecurityLevelReq struct {
	IDOrName    string `json:"idOrName"`
	TargetLevel int    `json:"targetLevel"`
}

type ImproveSecurityLevelResp struct {
	Identity  IdentityDTO `json:"identity"`
	Completed bool        `json:"completed"`
	Canceled  bool        `json:"canceled"`
}

// --- Bookmark DTOs ---

// BookmarkDTO is a JSON-safe bookmark view with all passwords/tokens masked as boolean indicators.
type BookmarkDTO struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Host               string     `json:"host"`
	Port               uint16     `json:"port"`
	Address            string     `json:"address"`
	ServerUID          string     `json:"serverUid,omitempty"`
	HasServerPassword  bool       `json:"hasServerPassword"`
	DefaultChannel     string     `json:"defaultChannel,omitempty"`
	HasChannelPassword bool       `json:"hasChannelPassword"`
	IdentityID         string     `json:"identityId,omitempty"`
	Nickname           string     `json:"nickname,omitempty"`
	HasDefaultToken    bool       `json:"hasDefaultToken"`
	AutoSubscribeAll   bool       `json:"autoSubscribeAll"`
	Notes              string     `json:"notes,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	LastConnectedAt    *time.Time `json:"lastConnectedAt,omitempty"`
}

type ListBookmarksReq struct{}

type ListBookmarksResp struct {
	ConfigDir string        `json:"configDir"`
	Bookmarks []BookmarkDTO `json:"bookmarks"`
}

type GetBookmarkReq struct {
	IDOrName string `json:"idOrName"`
}

type CreateBookmarkReq struct {
	Name             string `json:"name"`
	Host             string `json:"host"`
	Port             uint16 `json:"port,omitempty"`
	ServerPassword   string `json:"serverPassword,omitempty"`
	DefaultChannel   string `json:"defaultChannel,omitempty"`
	ChannelPassword  string `json:"channelPassword,omitempty"`
	IdentityIDOrName string `json:"identityIdOrName,omitempty"`
	Nickname         string `json:"nickname,omitempty"`
	DefaultToken     string `json:"defaultToken,omitempty"`
	AutoSubscribeAll *bool  `json:"autoSubscribeAll,omitempty"`
	Notes            string `json:"notes,omitempty"`
}

type UpdateBookmarkReq struct {
	IDOrName         string  `json:"idOrName"`
	Name             *string `json:"name,omitempty"`
	Host             *string `json:"host,omitempty"`
	Port             *uint16 `json:"port,omitempty"`
	ServerPassword   *string `json:"serverPassword,omitempty"`
	DefaultChannel   *string `json:"defaultChannel,omitempty"`
	ChannelPassword  *string `json:"channelPassword,omitempty"`
	IdentityIDOrName *string `json:"identityIdOrName,omitempty"`
	Nickname         *string `json:"nickname,omitempty"`
	DefaultToken     *string `json:"defaultToken,omitempty"`
	AutoSubscribeAll *bool   `json:"autoSubscribeAll,omitempty"`
	Notes            *string `json:"notes,omitempty"`
}

type DeleteBookmarkReq struct {
	IDOrName string `json:"idOrName"`
	ExactID  bool   `json:"exactId,omitempty"` // Never fall back to a name for a stale ID.
}

type SaveCurrentSessionBookmarkReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Name      string `json:"name"`
	Notes     string `json:"notes,omitempty"`
}

// --- Settings DTOs ---

type AudioSettingsDTO struct {
	InputDevice      string             `json:"inputDevice,omitempty"`
	OutputDevice     string             `json:"outputDevice,omitempty"`
	CaptureMode      string             `json:"captureMode"`
	VADMode          string             `json:"vadMode"`
	VADSensitivity   float64            `json:"vadSensitivity"`
	VADThresholdDB   float64            `json:"vadThresholdDb"`
	VADHangoverMs    int                `json:"vadHangoverMs"`
	NoiseSuppression string             `json:"noiseSuppression"`
	InputGainDB      float64            `json:"inputGainDb"`
	SpeechDSPEnabled bool               `json:"speechDspEnabled"`
	EchoCancellation bool               `json:"echoCancellation"`
	MasterVolume     float64            `json:"masterVolume"`
	UserVolumes      map[string]float64 `json:"userVolumes"`
}

type HotkeySettingsDTO struct {
	PushToTalk       string            `json:"pushToTalk,omitempty"`
	ToggleInputMute  string            `json:"toggleInputMute,omitempty"`
	ToggleOutputMute string            `json:"toggleOutputMute,omitempty"`
	Whisper          string            `json:"whisper,omitempty"`
	Custom           map[string]string `json:"custom"`
}

type LoggingSettingsDTO struct {
	Level        string `json:"level"`
	DebugPackets bool   `json:"debugPackets"`
	FilePath     string `json:"filePath,omitempty"`
}

type SettingsDTO struct {
	SchemaVersion           int                `json:"schemaVersion"`
	Audio                   AudioSettingsDTO   `json:"audio"`
	Hotkeys                 HotkeySettingsDTO  `json:"hotkeys"`
	Logging                 LoggingSettingsDTO `json:"logging"`
	DefaultMinSecurityLevel int                `json:"defaultMinSecurityLevel"`
}

type GetSettingsReq struct{}

type UpdateSettingsReq struct {
	Settings SettingsDTO `json:"settings"`
}

type SetSettingReq struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type ResetSettingsReq struct{}

type SettingsResp struct {
	ConfigDir string      `json:"configDir"`
	Settings  SettingsDTO `json:"settings"`
}

// --- Sound Cue Playback DTOs ---

// PlaySoundReq plays either an inline PCM WAV or a cue from AppOptions.LoadSound.
type PlaySoundReq struct {
	WAVData          []byte  `json:"wavData"`
	CueName          string  `json:"cueName,omitempty"`
	Volume           float64 `json:"volume,omitempty"`
	IgnoreOutputMute bool    `json:"ignoreOutputMute,omitempty"`
	Wait             bool    `json:"wait,omitempty"`
}

// PlaySoundResp reports whether the sound cue was accepted for playback.
type PlaySoundResp struct {
	Played bool `json:"played"`
}
