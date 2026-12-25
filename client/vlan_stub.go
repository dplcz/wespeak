//go:build android || ios

package client

import (
	"context"
	"time"

	"ts3client/protocol"
)

// VLANConfig is retained as a stub type on mobile platforms where experimental VLAN is excluded.
type VLANConfig struct {
	Enabled            bool
	MaxNodes           int
	MTU                int
	AllowFrag          bool
	GlobalPPS          float64
	GlobalBytesPerSec  float64
	PerPeerPPS         float64
	PerPeerBytesPerSec float64
	ControlRate        float64
	ControlBurst       int
	YieldToVoice       bool
	EpochGrace         time.Duration
	ReassemblyTimeout  time.Duration
	RekeyInterval      time.Duration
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
	LastSeen    time.Time         `json:"lastSeen"`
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
	CtrlFlood524        uint64         `json:"ctrlFlood524"`
	CtrlRateDrops       uint64         `json:"ctrlRateDrops"`
	RekeyCount          uint64         `json:"rekeyCount"`
}

type vlanState struct{}

func (*Client) isVLANWhisper([]byte) bool                              { return false }
func (*Client) tryConsumeVLANWhisper([]byte, time.Time) bool           { return false }
func (*Client) handleVLANPluginCommand(*protocol.PluginCommand, time.Time) {}
func (*Client) notifyVLANPeerLeft(protocol.ClientId)                   {}
func (*Client) notifyVLANChannelChanged(protocol.ChannelId)            {}
func (*Client) notifyVLANDisconnected()                                {}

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

// VLANStatus returns an empty disabled snapshot on mobile platforms (Android/iOS).
func (*Client) VLANStatus() VLANStatus { return VLANStatus{} }
