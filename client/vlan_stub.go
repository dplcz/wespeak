//go:build android || ios

package client

import (
	"context"
	"errors"
	"time"

	"ts3client/protocol"
)

var (
	// ErrVLANDisabled is retained as a stub sentinel on mobile platforms.
	ErrVLANDisabled = errors.New("vlan: disabled")
	// ErrVLANTUNUnsupported is retained as a stub sentinel on mobile platforms.
	ErrVLANTUNUnsupported = ErrVLANUnsupported
	// ErrVLANTUNRequiresAdmin is retained as a stub sentinel on mobile platforms.
	ErrVLANTUNRequiresAdmin = errors.New("vlan: Windows L3 TUN requires Administrator privileges")
	// ErrVLANWintunVerification is retained as a stub sentinel on mobile platforms.
	ErrVLANWintunVerification = errors.New("vlan: wintun.dll verification failed")
)

const (
	// VLANOptimalMTU is retained as a shared preset constant on mobile platforms.
	VLANOptimalMTU = 1280
	// VLANOptimalPPS is retained as a shared preset constant on mobile platforms.
	VLANOptimalPPS = 250
	// VLANOptimalFragBPS is retained as a shared preset constant on mobile platforms.
	VLANOptimalFragBPS = 204800
	// VLANOptimalJumboBPS is retained as a shared preset constant on mobile platforms.
	VLANOptimalJumboBPS = 327680
	// VLANDefaultBroadcastPPS is retained as a shared preset constant on mobile platforms.
	VLANDefaultBroadcastPPS = 5
	// VLANMaxNodes is retained as a shared preset constant on mobile platforms.
	VLANMaxNodes = 4
)

// VLANConfig is retained as a stub type on mobile platforms where experimental VLAN is excluded.
type VLANConfig struct {
	Enabled            bool
	MaxNodes           int
	MTU                int
	AllowFrag          bool
	AllowJumbo         bool
	P2P                  bool
	P2PAllowHostV4       *bool
	P2PEnableSTUN        *bool
	P2PEnableUPnP        *bool
	P2PCustomSTUNServers []string
	GlobalPPS          float64
	GlobalBytesPerSec  float64
	PerPeerPPS         float64
	PerPeerBytesPerSec float64
	ControlRate        float64
	ControlBurst       int
	YieldToVoice       bool
	RequireIdentitySig *bool
	EpochGrace         time.Duration
	ReassemblyTimeout  time.Duration
	RekeyInterval      time.Duration
	KeepaliveInterval  time.Duration
	PeerTimeout        time.Duration
	OnPayload          func(from protocol.ClientId, fromVIP string, pType uint8, payload []byte)
	OnDataPong         func(from protocol.ClientId, seq uint32, rtt time.Duration)
}

// VLANPeerInfo is retained as a stub snapshot type on mobile platforms.
type VLANPeerInfo struct {
	ClientID    protocol.ClientId `json:"clientId"`
	UID         protocol.Uid      `json:"uid"`
	VIP         string            `json:"vip"`
	Established bool              `json:"established"`
	Epoch       uint32            `json:"epoch"`
	HasGroupKey bool              `json:"hasGroupKey"`
	MTU         int               `json:"mtu"`
	Frag        bool              `json:"frag"`
	Jumbo        bool              `json:"jumbo,omitempty"`
	PathMode     string            `json:"pathMode,omitempty"`
	P2PState     string            `json:"p2pState,omitempty"`
	P2PMTU       int               `json:"p2pMtu,omitempty"`
	DirectRTTMs  int64             `json:"directRttMs,omitempty"`
	LastSeen     time.Time         `json:"lastSeen"`
	RTTMs        float64           `json:"rttMs,omitempty"`
	ProbeLossPct float64           `json:"probeLossPct,omitempty"`
}

// VLANStatus is retained as a stub status snapshot on mobile platforms.
type VLANStatus struct {
	Enabled             bool           `json:"enabled"`
	ChannelID           uint64         `json:"channelId"`
	OwnVIP              string         `json:"ownVip,omitempty"`
	OwnEpoch            uint32         `json:"ownEpoch"`
	MTU                 int            `json:"mtu"`
	Peers               []VLANPeerInfo `json:"peers,omitempty"`
	TXPackets           uint64         `json:"txPackets"`
	TXBytes             uint64         `json:"txBytes"`
	RXPackets           uint64         `json:"rxPackets"`
	RXBytes             uint64         `json:"rxBytes"`
	DecryptErrors       uint64         `json:"decryptErrors"`
	ReplayDrops         uint64         `json:"replayDrops"`
	MalformedFrames     uint64         `json:"malformedFrames"`
	FragTimeouts        uint64         `json:"fragTimeouts"`
	FragErrors          uint64         `json:"fragErrors"`
	DroppedRateLimit    uint64         `json:"droppedRateLimit"`
	DroppedVoiceYield   uint64         `json:"droppedVoiceYield"`
	DroppedInvalidCtrl  uint64         `json:"droppedInvalidCtrl"`
	DroppedSelfLoop     uint64         `json:"droppedSelfLoop"`
	DroppedCrossChannel uint64         `json:"droppedCrossChannel"`
	DroppedNodeLimit    uint64         `json:"droppedNodeLimit"`
	SigErrors           uint64         `json:"sigErrors"`
	CtrlFlood524        uint64         `json:"ctrlFlood524"`
	CtrlRateDrops       uint64         `json:"ctrlRateDrops"`
	KeepalivesSent      uint64         `json:"keepalivesSent"`
	ExpiredPeers        uint64         `json:"expiredPeers"`
	RekeyCount          uint64         `json:"rekeyCount"`
	Warnings            []string       `json:"warnings,omitempty"`
}

// VLANBenchConfig is retained as a stub type on mobile platforms.
type VLANBenchConfig struct {
	Sizes      []int
	Count      int
	Interval   time.Duration
	SettleWait time.Duration
}

// VLANBenchTierResult is retained as a stub benchmark tier type on mobile platforms.
type VLANBenchTierResult struct {
	Size              int           `json:"size"`
	FragsPerPing      int           `json:"fragsPerPing"`
	Sent              int           `json:"sent"`
	SendErrors        int           `json:"sendErrors"`
	Received          int           `json:"received"`
	Lost              int           `json:"lost"`
	LossPct           float64       `json:"lossPct"`
	OutOfOrder        int           `json:"outOfOrder"`
	Duplicates        int           `json:"duplicates"`
	MinRTT            time.Duration `json:"minRtt"`
	AvgRTT            time.Duration `json:"avgRtt"`
	P50RTT            time.Duration `json:"p50Rtt"`
	P95RTT            time.Duration `json:"p95Rtt"`
	P99RTT            time.Duration `json:"p99Rtt"`
	MaxRTT            time.Duration `json:"maxRtt"`
	Duration          time.Duration `json:"duration"`
	GoodputKBps       float64       `json:"goodputKBps"`
	TXWireKBps        float64       `json:"txWireKBps"`
	CtrlPingBefore    time.Duration `json:"ctrlPingBefore"`
	CtrlPingAfter     time.Duration `json:"ctrlPingAfter"`
	TXPacketsDelta    uint64        `json:"txPacketsDelta"`
	RXPacketsDelta    uint64        `json:"rxPacketsDelta"`
	TXBytesDelta      uint64        `json:"txBytesDelta"`
	RXBytesDelta      uint64        `json:"rxBytesDelta"`
	FragTimeoutsDelta uint64        `json:"fragTimeoutsDelta"`
	FragErrorsDelta   uint64        `json:"fragErrorsDelta"`
	DecryptErrDelta   uint64        `json:"decryptErrorsDelta"`
	ReplayDropDelta   uint64        `json:"replayDropsDelta"`
	RateDropDelta     uint64        `json:"droppedRateLimitDelta"`
	VoiceYieldDelta   uint64        `json:"droppedVoiceYieldDelta"`
	Flood524Delta     uint64        `json:"ctrlFlood524Delta"`
}

// VLANBenchReport is retained as a stub benchmark report type on mobile platforms.
type VLANBenchReport struct {
	StartedAt time.Time             `json:"startedAt"`
	TargetID  protocol.ClientId     `json:"targetId"`
	TargetVIP string                `json:"targetVip,omitempty"`
	MTU       int                   `json:"mtu"`
	AllowFrag bool                  `json:"allowFrag"`
	Tiers     []VLANBenchTierResult `json:"tiers"`
}

// VLANForwardInfo is retained as a stub forward rule descriptor on mobile platforms.
type VLANForwardInfo struct {
	ID         string            `json:"id"`
	Proto      string            `json:"proto"`
	ListenAddr string            `json:"listenAddr"`
	PeerID     protocol.ClientId `json:"peerId"`
	PeerVIP    string            `json:"peerVip,omitempty"`
	RemotePort uint16            `json:"remotePort"`
	Active     int               `json:"active"`
	TXBytes    uint64            `json:"txBytes"`
	RXBytes    uint64            `json:"rxBytes"`
}

// VLANExposeInfo is retained as a stub expose rule descriptor on mobile platforms.
type VLANExposeInfo struct {
	Proto  string `json:"proto"`
	Port   uint16 `json:"port"`
	Target string `json:"target"`
}

// VLANRelayStats is retained as a stub relay stats snapshot on mobile platforms.
type VLANRelayStats struct {
	Forwards     []VLANForwardInfo `json:"forwards,omitempty"`
	Exposes      []VLANExposeInfo  `json:"exposes,omitempty"`
	StreamsOpen  int               `json:"streamsOpen"`
	TCPTXBytes   uint64            `json:"tcpTxBytes"`
	TCPRXBytes   uint64            `json:"tcpRxBytes"`
	TCPRetrans   uint64            `json:"tcpRetransmits"`
	UDPTXPackets uint64            `json:"udpTxPackets"`
	UDPRXPackets uint64            `json:"udpRxPackets"`
	UDPDrops     uint64            `json:"udpDrops"`
	DeniedCount  uint64            `json:"deniedCount"`
}

// VLANTUNConfig is retained as a stub type on mobile platforms.
type VLANTUNConfig struct {
	AdapterName         string
	WintunPath          string
	WintunSHA256        string
	ExtractDir          string
	AllowUnsignedWintun bool
	MTU                 int
	TCPMSS              int
	BroadcastPorts      []uint16
	BroadcastPPS        float64
}

// VLANWintunInfo is retained as a stub pre-flight summary on mobile platforms.
type VLANWintunInfo struct {
	Supported         bool   `json:"supported"`
	Embedded          bool   `json:"embedded"`
	Elevated          bool   `json:"elevated"`
	Path              string `json:"path,omitempty"`
	SHA256            string `json:"sha256,omitempty"`
	AuthenticodeValid bool   `json:"authenticodeValid"`
	Error             string `json:"error,omitempty"`
}

// VLANTUNStatus is retained as a stub status snapshot on mobile platforms.
type VLANTUNStatus struct {
	Running                bool     `json:"running"`
	AdapterName            string   `json:"adapterName,omitempty"`
	VIP                    string   `json:"vip,omitempty"`
	Subnet                 string   `json:"subnet,omitempty"`
	MTU                    int      `json:"mtu"`
	TCPMSS                 int      `json:"tcpMss"`
	BroadcastPorts         []uint16 `json:"broadcastPorts,omitempty"`
	TXPackets              uint64   `json:"txPackets"`
	TXBytes                uint64   `json:"txBytes"`
	RXPackets              uint64   `json:"rxPackets"`
	RXBytes                uint64   `json:"rxBytes"`
	TXBroadcastPackets     uint64   `json:"txBroadcastPackets"`
	RXBroadcastPackets     uint64   `json:"rxBroadcastPackets"`
	TXMSSClamped           uint64   `json:"txMssClamped"`
	RXMSSClamped           uint64   `json:"rxMssClamped"`
	DroppedNonIPv4         uint64   `json:"droppedNonIpv4"`
	DroppedMalformed       uint64   `json:"droppedMalformed"`
	DroppedSpoofedTX       uint64   `json:"droppedSpoofedTx"`
	DroppedSpoofedRX       uint64   `json:"droppedSpoofedRx"`
	DroppedNoRoute         uint64   `json:"droppedNoRoute"`
	DroppedOversized       uint64   `json:"droppedOversized"`
	DroppedBroadcastDenied uint64   `json:"droppedBroadcastDenied"`
	DroppedBroadcastRate   uint64   `json:"droppedBroadcastRate"`
	TXErrors               uint64   `json:"txErrors"`
	RXErrors               uint64   `json:"rxErrors"`
}

type vlanState struct{}

func (*Client) isVLANWhisper([]byte) bool                                  { return false }
func (*Client) tryConsumeVLANWhisper([]byte, time.Time) bool               { return false }
func (*Client) isVLANEnabled() bool                                       { return false }
func (*Client) VLANInputMuteKeptLocal() bool                              { return false }
func (*Client) VLANOutputMuteKeptLocal() bool                             { return false }
func (*Client) VLANInputHWKeptActive() bool                               { return false }
func (*Client) VLANOutputHWKeptActive() bool                              { return false }
func (*Client) setVLANServerMuteDeferred(bool)                            {}
func (*Client) setVLANServerOutputMuteDeferred(bool)                      {}
func (*Client) setVLANServerHWDeferred(bool, bool)                        {}
func (*Client) handleVLANPluginCommand(*protocol.PluginCommand, time.Time) {}
func (*Client) notifyVLANPeerLeft(protocol.ClientId)                       {}
func (*Client) notifyVLANChannelChanged(protocol.ChannelId)                {}
func (*Client) notifyVLANDisconnected()                                    {}

// EnableVLAN returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) EnableVLAN(context.Context) error { return ErrVLANUnsupported }

// DisableVLAN is a no-op on mobile platforms (Android/iOS).
func (*Client) DisableVLAN(context.Context) error { return nil }

// RekeyVLAN returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) RekeyVLAN(context.Context) error { return ErrVLANUnsupported }

// SendVLANUnicast returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) SendVLANUnicast(protocol.ClientId, uint8, []byte) error { return ErrVLANUnsupported }

// SendVLANBroadcast returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) SendVLANBroadcast(uint8, []byte) error { return ErrVLANUnsupported }

// SendVLANDataPing returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) SendVLANDataPing(protocol.ClientId, int) (uint32, error) {
	return 0, ErrVLANUnsupported
}

// RunVLANBench returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) RunVLANBench(context.Context, protocol.ClientId, VLANBenchConfig) (*VLANBenchReport, error) {
	return nil, ErrVLANUnsupported
}

// ExposeVLANPort returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) ExposeVLANPort(string, uint16, string) error { return ErrVLANUnsupported }

// UnexposeVLANPort is a no-op on mobile platforms (Android/iOS).
func (*Client) UnexposeVLANPort(string, uint16) {}

// AddVLANForward returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) AddVLANForward(string, string, string, uint16) (VLANForwardInfo, error) {
	return VLANForwardInfo{}, ErrVLANUnsupported
}

// RemoveVLANForward returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) RemoveVLANForward(string) error { return ErrVLANUnsupported }

// VLANRelayStats returns an empty snapshot on mobile platforms (Android/iOS).
func (*Client) VLANRelayStats() VLANRelayStats { return VLANRelayStats{} }

// ConfigureVLAN returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) ConfigureVLAN(VLANConfig) error { return ErrVLANUnsupported }

// ProbeVLANPeers returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) ProbeVLANPeers() error { return ErrVLANUnsupported }

// VLANTUNSupported returns false on mobile platforms (Android/iOS).
func VLANTUNSupported() bool { return false }

// VLANTUNIsElevated returns false on mobile platforms (Android/iOS).
func VLANTUNIsElevated() bool { return false }

// VLANTUNEmbedded returns false on mobile platforms (Android/iOS).
func VLANTUNEmbedded() bool { return false }

// InspectWintunDLL returns an unsupported report on mobile platforms (Android/iOS).
func InspectWintunDLL(VLANTUNConfig) VLANWintunInfo {
	return VLANWintunInfo{
		Supported: false,
		Embedded:  false,
		Elevated:  false,
		Error:     ErrVLANUnsupported.Error(),
	}
}

// StartVLANTUN returns ErrVLANUnsupported on mobile platforms (Android/iOS).
func (*Client) StartVLANTUN(VLANTUNConfig) error { return ErrVLANUnsupported }

// StopVLANTUN is a no-op on mobile platforms (Android/iOS).
func (*Client) StopVLANTUN() error { return nil }

// VLANTUNStatus returns an empty snapshot on mobile platforms (Android/iOS).
func (*Client) VLANTUNStatus() VLANTUNStatus { return VLANTUNStatus{} }

// VLANP2PPeerStatus is retained as a stub diagnostics type on mobile platforms.
type VLANP2PPeerStatus struct {
	ClientID           protocol.ClientId `json:"clientId"`
	State              string            `json:"state"`
	PathMode           string            `json:"pathMode"`
	MaxPayload         int               `json:"maxPayload"`
	DirectRTTMs        int64             `json:"directRttMs"`
	LocalNAT           string            `json:"localNat,omitempty"`
	LocalDelta         int               `json:"localDelta,omitempty"`
	RemoteNAT          string            `json:"remoteNat,omitempty"`
	RemoteDelta        int               `json:"remoteDelta,omitempty"`
	LocalCandSummary   string            `json:"localCandSummary,omitempty"`
	RemoteCandSummary  string            `json:"remoteCandSummary,omitempty"`
	BackoffFailures    int               `json:"backoffFailures"`
	BackoffLocked      bool              `json:"backoffLocked"`
	ProbesSent         uint64            `json:"probesSent"`
	ProbesRecv         uint64            `json:"probesRecv"`
	ProbeAcksRecv      uint64            `json:"probeAcksRecv"`
	PredictPortsTried  int               `json:"predictPortsTried"`
	PredictPacketsSent int               `json:"predictPacketsSent"`
	TrickleCandSent    bool              `json:"trickleCandSent,omitempty"`
	AuthDrops          uint64            `json:"authDrops"`
	RebindRejects      uint64            `json:"rebindRejects"`
	RebindSuccesses    uint64            `json:"rebindSuccesses"`
	PMTUDSucceeded     bool              `json:"pmtudSucceeded"`
	FallbackReason     string            `json:"fallbackReason,omitempty"`
}

// VLANP2PStatus is retained as a stub diagnostics type on mobile platforms.
type VLANP2PStatus struct {
	Enabled       bool                `json:"enabled"`
	LocalPort     uint16              `json:"localPort"`
	AuthDrops     uint64              `json:"authDrops"`
	UnknownConnID uint64              `json:"unknownConnId"`
	SigErrors     uint64              `json:"sigErrors"`
	CtrlDropped   uint64              `json:"ctrlDropped"`
	CtrlSent      uint64              `json:"ctrlSent"`
	CtrlErrors    uint64              `json:"ctrlErrors"`
	CtrlFlood524  uint64              `json:"ctrlFlood524"`
	LastSTUNError string              `json:"lastStunError,omitempty"`
	Peers         []VLANP2PPeerStatus `json:"peers,omitempty"`
}

// RetryVLANP2P is a no-op on mobile platforms (Android/iOS).
func (*Client) RetryVLANP2P(context.Context, protocol.ClientId) {}

// VLANP2PStatus returns an empty disabled snapshot on mobile platforms (Android/iOS).
func (*Client) VLANP2PStatus() VLANP2PStatus { return VLANP2PStatus{} }

// VLANStatus returns an empty disabled snapshot on mobile platforms (Android/iOS).
func (*Client) VLANStatus() VLANStatus { return VLANStatus{} }
