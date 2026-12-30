//go:build !android && !ios

package vlan

import (
	"time"

	"ts3client/protocol"
)

// PathMode identifies the active transport path to a single whitelisted peer.
type PathMode uint8

const (
	PathWhisper PathMode = 0 // Default or fallback: TS3 VoiceWhisper(NP=0)
	PathP2PLAN  PathMode = 1 // LAN IPv4 direct
	PathP2PV6   PathMode = 2 // Global IPv6 direct
	PathP2PUDP  PathMode = 3 // Cross-NAT hole punch / UPnP UDP direct
)

func (p PathMode) String() string {
	switch p {
	case PathP2PLAN:
		return "p2p_lan"
	case PathP2PV6:
		return "p2p_v6"
	case PathP2PUDP:
		return "p2p_udp"
	default:
		return "whisper"
	}
}

// IsP2P reports whether p is a direct UDP P2P path.
func (p PathMode) IsP2P() bool {
	return p != PathWhisper
}

// PeerPathInfo describes one peer's active transport mode, safe payload limit, and direct RTT.
type PeerPathInfo struct {
	ClientID   protocol.ClientId
	Mode       PathMode
	MaxPayload int           // usable single UDP datagram payload ceiling (1200 or 1306; 0 for Whisper)
	DirectRTT  time.Duration // latest WVP1 probe/keepalive RTT
}

// DirectTransport exposes the shared P2P UDP socket for FEAT-030 ("WVS1") multiplexing.
type DirectTransport interface {
	// PeerDirectReady reports whether target currently has an established P2P direct path.
	PeerDirectReady(target protocol.ClientId) (maxPayload int, mode PathMode, ok bool)

	// SendDirect transmits frame (prefixed with magic, e.g. "WVS1") directly to established targets.
	// Targets without an active P2P path are returned in fallback for WhisperDataPlane delivery.
	SendDirect(targets []protocol.ClientId, magic [4]byte, frame []byte) (sent []protocol.ClientId, fallback []protocol.ClientId, err error)

	// RegisterMagicHandler subscribes to inbound frames carrying magic from verified P2P peers.
	RegisterMagicHandler(magic [4]byte, fn func(from protocol.ClientId, frame []byte, receivedAt time.Time)) (unregister func())

	// OnPeerPathChanged subscribes to transitions between Whisper and P2P paths.
	OnPeerPathChanged(fn func(info PeerPathInfo)) (unregister func())
}
