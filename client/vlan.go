//go:build !android && !ios

package client

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/internal/vlan"
	"ts3client/protocol"
)

var (
	// ErrVLANDisabled is returned when a VLAN operation is invoked while VLAN is disabled.
	ErrVLANDisabled = vlan.ErrDisabled
	// ErrVLANTUNUnsupported is returned when L3 TUN is requested without Windows Wintun support.
	ErrVLANTUNUnsupported = vlan.ErrTUNUnsupported
	// ErrVLANTUNRequiresAdmin is returned when opening Wintun without Administrator privileges.
	ErrVLANTUNRequiresAdmin = vlan.ErrTUNRequiresAdmin
	// ErrVLANWintunVerification is returned when wintun.dll fails SHA-256 or Authenticode verification.
	ErrVLANWintunVerification = vlan.ErrWintunVerification
)

const (
	// VLANOptimalMTU is the empirically verified Windows L3 TUN MTU (1280 B).
	VLANOptimalMTU = vlan.FragMTU
	// VLANOptimalPPS is the empirically verified packet rate limit for lightweight gaming (250 pps).
	VLANOptimalPPS = 250
	// VLANOptimalFragBPS is the empirically verified byte rate limit for compliant fragmented mode (200 KB/s).
	VLANOptimalFragBPS = 204800
	// VLANOptimalJumboBPS is the empirically verified byte rate limit for experimental jumbo mode (320 KB/s).
	VLANOptimalJumboBPS = 327680
	// VLANDefaultBroadcastPPS bounds controlled UDP LAN-discovery broadcast replication.
	VLANDefaultBroadcastPPS = vlan.DefaultTUNBroadcastPPS
	// VLANMaxNodes is the default soft limit for Route A small-server peer meshes.
	VLANMaxNodes = vlan.DefaultMaxNodes
	// vlanWarningLimit caps the retained recent WARNING lines exposed in VLANStatus.
	vlanWarningLimit = 8
)

// VLANConfig configures the experimental FEAT-029 channel VLAN overlay (default disabled).
type VLANConfig struct {
	// Enabled activates the experimental VLAN manager when Connect succeeds (or via EnableVLAN).
	// Default false preserves zero hot-path overhead and zero behavior change.
	Enabled   bool
	MaxNodes  int
	MTU       int
	AllowFrag bool
	// AllowJumbo opts into experimental >500B single-packet VoiceWhisper(NP=0) frames (<=1400B UDP).
	// Non-official; keep false outside self-hosted test servers.
	AllowJumbo bool
	// P2P enables experimental FEAT-031 single-socket UDP direct paths (LAN/IPv6 + STUN/UPnP).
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
	// RequireIdentitySig enforces TS3 prime256v1 signatures on hello/hello_ack/rekey (defaults to true when an identity is present).
	RequireIdentitySig *bool
	EpochGrace         time.Duration
	ReassemblyTimeout  time.Duration
	RekeyInterval      time.Duration
	KeepaliveInterval  time.Duration
	PeerTimeout        time.Duration
	// OnPayload receives decrypted application-layer payloads (IPv4 or AppRelay) from verified peers.
	OnPayload func(from protocol.ClientId, fromVIP string, pType uint8, payload []byte)
	// OnDataPong receives RTT measurements for SendVLANDataPing probes.
	OnDataPong func(from protocol.ClientId, seq uint32, rtt time.Duration)
}

// VLANPeerInfo is a public snapshot of one whitelisted VLAN peer in the current channel.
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

// VLANStatus summarizes experimental VLAN state and security/traffic counters.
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

// VLANBenchConfig configures a WVL1 DataPing benchmark comparing payload sizes (default 440B vs 1280B).
type VLANBenchConfig struct {
	Sizes      []int
	Count      int
	Interval   time.Duration
	SettleWait time.Duration
}

// VLANBenchTierResult captures RTT percentiles, loss, throughput, and counter deltas for one payload size.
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

// VLANBenchReport summarizes a full DataPing benchmark across all requested sizes.
type VLANBenchReport struct {
	StartedAt time.Time             `json:"startedAt"`
	TargetID  protocol.ClientId     `json:"targetId"`
	TargetVIP string                `json:"targetVip,omitempty"`
	MTU       int                   `json:"mtu"`
	AllowFrag bool                  `json:"allowFrag"`
	Tiers     []VLANBenchTierResult `json:"tiers"`
}

// VLANForwardInfo describes an active local TCP/UDP port forward rule.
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

// VLANExposeInfo describes a port exposed to authenticated same-channel VLAN peers.
type VLANExposeInfo struct {
	Proto  string `json:"proto"`
	Port   uint16 `json:"port"`
	Target string `json:"target"`
}

// VLANRelayStats summarizes Phase 2 application-layer port forwarding state.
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

// VLANTUNConfig configures the optional Phase 3 Windows L3 TUN adapter.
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

// VLANWintunInfo summarizes pre-flight Wintun DLL verification and elevation state.
type VLANWintunInfo struct {
	Supported         bool   `json:"supported"`
	Embedded          bool   `json:"embedded"`
	Elevated          bool   `json:"elevated"`
	Path              string `json:"path,omitempty"`
	SHA256            string `json:"sha256,omitempty"`
	AuthenticodeValid bool   `json:"authenticodeValid"`
	Error             string `json:"error,omitempty"`
}

// VLANTUNStatus captures Phase 3 L3 TUN runtime state and security/drop counters.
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

const (
	vlanProbeTimeout     = 3 * time.Second
	vlanProbeWindow      = 10
	vlanProbePayloadSize = 32
)

type vlanPeerProbeState struct {
	pending   map[uint32]time.Time
	outcomes  [vlanProbeWindow]bool
	count     int
	next      int
	lastRTTMs float64
}

func (ps *vlanPeerProbeState) record(ok bool) {
	ps.outcomes[ps.next] = ok
	ps.next = (ps.next + 1) % vlanProbeWindow
	if ps.count < vlanProbeWindow {
		ps.count++
	}
}

func (ps *vlanPeerProbeState) prune(now time.Time) {
	for seq, sentAt := range ps.pending {
		if now.Sub(sentAt) > vlanProbeTimeout {
			delete(ps.pending, seq)
			ps.record(false)
		}
	}
}

func (ps *vlanPeerProbeState) lossPct() float64 {
	if ps.count == 0 {
		return 0
	}
	lost := 0
	for i := 0; i < ps.count; i++ {
		if !ps.outcomes[i] {
			lost++
		}
	}
	return float64(lost) * 100.0 / float64(ps.count)
}

type vlanState struct {
	mgr                      *vlan.Manager
	relay                    *vlan.AppRelay
	tun                      *vlan.TUNBridge
	maintStop                chan struct{}
	maintDone                chan struct{}
	warnings                 []string
	peerRTT                  map[protocol.ClientId]*vlanPeerProbeState
	serverMuteDeferred       bool
	serverOutputMuteDeferred bool
	serverInputHWDeferred    bool
	serverOutputHWDeferred   bool
	p2p                      *vlan.P2PManager
	hdp                      *vlan.HybridDataPlane
}

func (c *Client) isVLANEnabled() bool {
	mgr := c.getVLANManager()
	return mgr != nil && mgr.Enabled()
}

// VLANInputMuteKeptLocal reports whether local microphone mute is currently kept client-side
// instead of sending client_input_muted=1 to ts3server (which drops VoiceWhisper VLAN traffic).
func (c *Client) VLANInputMuteKeptLocal() bool {
	c.mu.Lock()
	v := c.vlan.serverMuteDeferred
	c.mu.Unlock()
	return v
}

// VLANOutputMuteKeptLocal reports whether local speaker mute (deafen) is currently kept client-side
// instead of sending client_output_muted=1 to ts3server (which drops VoiceWhisper VLAN traffic).
func (c *Client) VLANOutputMuteKeptLocal() bool {
	c.mu.Lock()
	v := c.vlan.serverOutputMuteDeferred
	c.mu.Unlock()
	return v
}

// VLANInputHWKeptActive reports whether client_input_hardware is held at 1 on ts3server while VLAN is active
// (Phase 0 hw-probe proved tx client_input_hardware=0 drops 100% of outgoing VoiceWhisper frames).
func (c *Client) VLANInputHWKeptActive() bool {
	c.mu.Lock()
	v := c.vlan.serverInputHWDeferred
	c.mu.Unlock()
	return v
}

// VLANOutputHWKeptActive reports whether client_output_hardware is held at 1 on ts3server while VLAN is active
// (Phase 0 hw-probe proved rx client_output_hardware=0 drops 100% of incoming VoiceWhisper frames).
func (c *Client) VLANOutputHWKeptActive() bool {
	c.mu.Lock()
	v := c.vlan.serverOutputHWDeferred
	c.mu.Unlock()
	return v
}

func (c *Client) setVLANServerMuteDeferred(v bool) {
	c.mu.Lock()
	c.vlan.serverMuteDeferred = v
	c.mu.Unlock()
}

func (c *Client) setVLANServerOutputMuteDeferred(v bool) {
	c.mu.Lock()
	c.vlan.serverOutputMuteDeferred = v
	c.mu.Unlock()
}

func (c *Client) setVLANServerHWDeferred(inHW, outHW bool) {
	c.mu.Lock()
	c.vlan.serverInputHWDeferred = inHW
	c.vlan.serverOutputHWDeferred = outHW
	c.mu.Unlock()
}

func (c *Client) takeVLANServerMutesDeferred() (input, output, inHW, outHW bool) {
	c.mu.Lock()
	input = c.vlan.serverMuteDeferred
	output = c.vlan.serverOutputMuteDeferred
	inHW = c.vlan.serverInputHWDeferred
	outHW = c.vlan.serverOutputHWDeferred
	c.vlan.serverMuteDeferred = false
	c.vlan.serverOutputMuteDeferred = false
	c.vlan.serverInputHWDeferred = false
	c.vlan.serverOutputHWDeferred = false
	c.mu.Unlock()
	return input, output, inHW, outHW
}

func (c *Client) keepServerMutesClearedForVLAN(ctx context.Context) {
	if c.book == nil {
		return
	}
	me, ok := c.Book().OwnClient()
	if !ok {
		return
	}
	update := &protocol.ClientUpdate{}
	needSend := false
	if me.InputMuted {
		if c.voice != nil && !c.voice.Status().InputMuted {
			c.voice.SetInputMuted(true)
		}
		c.setVLANServerMuteDeferred(true)
		update.InputMuted = protocol.Ptr(false)
		needSend = true
	}
	if me.OutputMuted {
		if c.voice != nil && !c.voice.Status().OutputMuted {
			c.voice.SetOutputMuted(true)
		}
		c.setVLANServerOutputMuteDeferred(true)
		update.OutputMuted = protocol.Ptr(false)
		needSend = true
	}
	if !me.InputHardwareEnabled {
		c.mu.Lock()
		c.vlan.serverInputHWDeferred = true
		c.mu.Unlock()
		update.InputHardwareEnabled = protocol.Ptr(true)
		needSend = true
	}
	if !me.OutputHardwareEnabled {
		c.mu.Lock()
		c.vlan.serverOutputHWDeferred = true
		c.mu.Unlock()
		update.OutputHardwareEnabled = protocol.Ptr(true)
		needSend = true
	}
	if needSend {
		_ = c.SendMessageAndWait(ctx, update)
	}
}

func (c *Client) restoreServerMutesAfterVLAN(ctx context.Context) {
	inDeferred, outDeferred, inHWDeferred, outHWDeferred := c.takeVLANServerMutesDeferred()
	update := &protocol.ClientUpdate{}
	needSend := false
	if inDeferred && (c.voice == nil || c.voice.Status().InputMuted) {
		update.InputMuted = protocol.Ptr(true)
		needSend = true
	}
	if outDeferred && (c.voice == nil || c.voice.Status().OutputMuted) {
		update.OutputMuted = protocol.Ptr(true)
		needSend = true
	}
	if inHWDeferred && (c.voice == nil || !c.voice.Status().InputHardware) {
		update.InputHardwareEnabled = protocol.Ptr(false)
		needSend = true
	}
	if outHWDeferred && (c.voice == nil || !c.voice.Status().OutputHardware) {
		update.OutputHardwareEnabled = protocol.Ptr(false)
		needSend = true
	}
	if needSend {
		_ = c.SendMessageAndWait(ctx, update)
	}
}

func (c *Client) recordVLANProbeSent(target protocol.ClientId, seq uint32, now time.Time) {
	c.mu.Lock()
	if c.vlan.peerRTT == nil {
		c.vlan.peerRTT = make(map[protocol.ClientId]*vlanPeerProbeState)
	}
	ps := c.vlan.peerRTT[target]
	if ps == nil {
		ps = &vlanPeerProbeState{pending: make(map[uint32]time.Time)}
		c.vlan.peerRTT[target] = ps
	}
	ps.prune(now)
	if ps.pending == nil {
		ps.pending = make(map[uint32]time.Time)
	}
	ps.pending[seq] = now
	c.mu.Unlock()
}

func (c *Client) recordVLANProbePong(from protocol.ClientId, seq uint32, rtt time.Duration) {
	c.mu.Lock()
	ps := c.vlan.peerRTT[from]
	if ps == nil {
		c.mu.Unlock()
		return
	}
	if _, ok := ps.pending[seq]; !ok {
		// Ignore DataPong belonging to external probes such as RunVLANBench.
		c.mu.Unlock()
		return
	}
	delete(ps.pending, seq)
	ps.record(true)
	if rtt > 0 {
		ps.lastRTTMs = float64(rtt) / float64(time.Millisecond)
	}
	c.mu.Unlock()
}

func (c *Client) clearVLANProbeStats() {
	c.mu.Lock()
	c.vlan.peerRTT = nil
	c.mu.Unlock()
}

func (c *Client) recordVLANLog(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if strings.Contains(msg, "WARNING:") {
		trimmed := strings.TrimSpace(msg)
		c.mu.Lock()
		next := make([]string, 0, len(c.vlan.warnings)+1)
		for _, w := range c.vlan.warnings {
			if w != trimmed {
				next = append(next, w)
			}
		}
		next = append(next, trimmed)
		if len(next) > vlanWarningLimit {
			next = next[len(next)-vlanWarningLimit:]
		}
		c.vlan.warnings = next
		c.mu.Unlock()
	}
	c.cfg.Logger.Printf("%s", msg)
}

func (c *Client) clearVLANWarnings() {
	c.mu.Lock()
	c.vlan.warnings = nil
	c.mu.Unlock()
}

func (c *Client) snapshotVLANWarnings() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.vlan.warnings) == 0 {
		return nil
	}
	out := make([]string, len(c.vlan.warnings))
	copy(out, c.vlan.warnings)
	return out
}

type clientVLANHost struct {
	c *Client
}

func (h clientVLANHost) Identity() *crypto.Identity {
	return h.c.Identity()
}

func (h clientVLANHost) OwnClientID() protocol.ClientId {
	return h.c.OwnClientID()
}

func (h clientVLANHost) OwnUID() protocol.Uid {
	if me, ok := h.c.Book().OwnClient(); ok && me.Uid != nil {
		return *me.Uid
	}
	return ""
}

func (h clientVLANHost) CurrentChannelID() protocol.ChannelId {
	if me, ok := h.c.Book().OwnClient(); ok {
		return me.Channel
	}
	return 0
}

func (h clientVLANHost) CurrentChannelCodec() protocol.Codec {
	me, ok := h.c.Book().OwnClient()
	if !ok {
		return protocol.CodecOpusVoice
	}
	ch, ok := h.c.Book().Channel(me.Channel)
	if !ok {
		return protocol.CodecOpusVoice
	}
	return ch.Codec
}

func (h clientVLANHost) IsCurrentChannelVoiceEncrypted() bool {
	return h.c.IsCurrentChannelVoiceEncrypted()
}

func (h clientVLANHost) PeerInCurrentChannel(clientID protocol.ClientId) (protocol.Uid, bool) {
	me, ok := h.c.Book().OwnClient()
	if !ok || me.Channel == 0 {
		return "", false
	}
	peer, ok := h.c.Book().Client(clientID)
	if !ok || peer.Channel != me.Channel || peer.Uid == nil || *peer.Uid == "" {
		return "", false
	}
	return *peer.Uid, true
}

func (h clientVLANHost) IsLocalSpeaking() bool {
	if h.c.voice == nil {
		return false
	}
	st := h.c.voice.Status()
	return st.Talking || st.Whispering
}

func (h clientVLANHost) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	prio := PluginCmdPrioScreen
	switch name {
	case vlan.PluginName:
		prio = PluginCmdPrioVLAN
	case vlan.P2PPluginName:
		prio = PluginCmdPrioP2P
	}
	if err := h.c.pluginGate.Acquire(ctx, prio); err != nil {
		return err
	}
	err := h.c.SendMessageAndWait(ctx, &protocol.PluginCommandRequest{
		Name:           name,
		Data:           data,
		Target:         target,
		TargetClientId: targetClientID,
	})
	if err != nil {
		var tsErr *protocol.TS3Error
		if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrClientIsFlooding {
			retry := 1500 * time.Millisecond
			if d, ok := tsErr.FloodRetryAfter(); ok && d > 0 {
				retry = d
			}
			h.c.pluginGate.RecordFlood(retry)
		}
	}
	return err
}

func (c *Client) getVLANManager() *vlan.Manager {
	c.mu.Lock()
	mgr := c.vlan.mgr
	c.mu.Unlock()
	return mgr
}

func (c *Client) isVLANWhisper(s2cPayload []byte) bool {
	mgr := c.getVLANManager()
	return mgr != nil && mgr.IsWhitelistedWhisper(s2cPayload)
}

func (c *Client) tryConsumeVLANWhisper(s2cPayload []byte, receivedAt time.Time) bool {
	mgr := c.getVLANManager()
	return mgr != nil && mgr.TryConsumeWhisper(s2cPayload, receivedAt)
}

func (c *Client) getVLANP2P() *vlan.P2PManager {
	c.mu.Lock()
	pm := c.vlan.p2p
	c.mu.Unlock()
	return pm
}

// VLANDirectTransport returns the active FEAT-031 DirectTransport (nil if P2P is disabled).
func (c *Client) VLANDirectTransport() vlan.DirectTransport {
	pm := c.getVLANP2P()
	if pm == nil {
		return nil
	}
	return pm
}

// RetryVLANP2P clears backoff lock and retries direct connection to peerID (or all peers if 0).
func (c *Client) RetryVLANP2P(ctx context.Context, peerID protocol.ClientId) {
	if pm := c.getVLANP2P(); pm != nil {
		pm.RetryP2P(ctx, peerID)
	}
}

// VLANP2PPeerStatus holds per-peer P2P diagnostics for CLI/tooling output.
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

// VLANP2PStatus holds aggregate FEAT-031 P2P diagnostics (no raw public IPs).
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

// VLANP2PStatus returns aggregate FEAT-031 diagnostics (zero value when P2P is disabled).
func (c *Client) VLANP2PStatus() VLANP2PStatus {
	pm := c.getVLANP2P()
	if pm == nil {
		return VLANP2PStatus{}
	}
	st := pm.Stats()
	peers := make([]VLANP2PPeerStatus, len(st.Peers))
	for i, p := range st.Peers {
		peers[i] = VLANP2PPeerStatus{
			ClientID:           p.ClientID,
			State:              p.State,
			PathMode:           p.PathMode,
			MaxPayload:         p.MaxPayload,
			DirectRTTMs:        p.DirectRTTMs,
			LocalNAT:           p.LocalNAT,
			LocalDelta:         p.LocalDelta,
			RemoteNAT:          p.RemoteNAT,
			RemoteDelta:        p.RemoteDelta,
			LocalCandSummary:   p.LocalCandSummary,
			RemoteCandSummary:  p.RemoteCandSummary,
			BackoffFailures:    p.BackoffFailures,
			BackoffLocked:      p.BackoffLocked,
			ProbesSent:         p.ProbesSent,
			ProbesRecv:         p.ProbesRecv,
			ProbeAcksRecv:      p.ProbeAcksRecv,
			PredictPortsTried:  p.PredictPortsTried,
			PredictPacketsSent: p.PredictPacketsSent,
			TrickleCandSent:    p.TrickleCandSent,
			AuthDrops:          p.AuthDrops,
			RebindRejects:      p.RebindRejects,
			RebindSuccesses:    p.RebindSuccesses,
			PMTUDSucceeded:     p.PMTUDSucceeded,
			FallbackReason:     p.FallbackReason,
		}
	}
	return VLANP2PStatus{
		Enabled:       st.Enabled,
		LocalPort:     st.LocalPort,
		AuthDrops:     st.AuthDrops,
		UnknownConnID: st.UnknownConnID,
		SigErrors:     st.SigErrors,
		CtrlDropped:   st.CtrlDropped,
		CtrlSent:      st.CtrlSent,
		CtrlErrors:    st.CtrlErrors,
		CtrlFlood524:  st.CtrlFlood524,
		LastSTUNError: st.LastSTUNError,
		Peers:         peers,
	}
}

func (c *Client) handleVLANPluginCommand(m *protocol.PluginCommand, at time.Time) {
	in := vlan.PluginCommandInput{
		Name:        m.Name,
		Data:        m.Data,
		InvokerID:   m.InvokerId,
		InvokerName: m.InvokerName,
		InvokerUID:  m.InvokerUid,
		ReceivedAt:  at,
	}
	c.dispatchVLANAsync(func(ctx context.Context, mgr *vlan.Manager) {
		if in.Name == vlan.P2PPluginName {
			if pm := c.getVLANP2P(); pm != nil {
				pm.HandlePluginCommand(ctx, in)
			}
			return
		}
		mgr.HandlePluginCommand(ctx, in)
	})
}

func (c *Client) notifyVLANPeerLeft(clientID protocol.ClientId) {
	c.mu.Lock()
	mgr := c.vlan.mgr
	relay := c.vlan.relay
	c.mu.Unlock()
	if relay != nil {
		relay.ClosePeer(clientID)
	}
	if mgr != nil {
		mgr.OnPeerLeft(clientID)
	}
}

func (c *Client) notifyVLANChannelChanged(newCID protocol.ChannelId) {
	c.dispatchVLANAsync(func(ctx context.Context, mgr *vlan.Manager) {
		prevCID := mgr.Stats().ChannelID
		_ = mgr.OnOwnChannelChanged(ctx, newCID)
		if prevCID != uint64(newCID) {
			if relay := c.getVLANRelay(); relay != nil {
				relay.ResetActiveSessions()
			}
			if newCID == 0 {
				_ = c.StopVLANTUN()
			} else if tun := c.getVLANTUN(); tun != nil {
				if err := tun.SyncInterface(); err != nil {
					c.cfg.Logger.Printf("[vlan-tun] sync after channel change failed: %v", err)
				}
			}
		}
	})
}

func (c *Client) notifyVLANDisconnected() {
	c.stopVLANMaintenance()
	c.mu.Lock()
	mgr := c.vlan.mgr
	relay := c.vlan.relay
	tun := c.vlan.tun
	pm := c.vlan.p2p
	c.vlan.relay = nil
	c.vlan.tun = nil
	c.vlan.p2p = nil
	c.vlan.hdp = nil
	c.mu.Unlock()
	if tun != nil {
		_ = tun.Close()
	}
	if relay != nil {
		_ = relay.Close()
	}
	if pm != nil {
		_ = pm.Close()
	}
	if mgr != nil {
		mgr.OnDisconnected()
	}
	c.clearVLANWarnings()
	c.clearVLANProbeStats()
	c.setVLANServerMuteDeferred(false)
	c.setVLANServerOutputMuteDeferred(false)
	c.setVLANServerHWDeferred(false, false)
}

func (c *Client) startVLANMaintenance(mgr *vlan.Manager) {
	c.mu.Lock()
	if c.vlan.maintStop != nil || c.closed {
		c.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	c.vlan.maintStop = stopCh
	c.vlan.maintDone = doneCh
	c.mu.Unlock()

	mcfg := mgr.Config()
	tick := 10 * time.Second
	if mcfg.KeepaliveInterval > 0 && mcfg.KeepaliveInterval/2 < tick {
		tick = mcfg.KeepaliveInterval / 2
	}
	if mcfg.RekeyInterval > 0 && mcfg.RekeyInterval/2 < tick {
		tick = mcfg.RekeyInterval / 2
	}
	if c.getVLANP2P() != nil && tick > time.Second {
		tick = time.Second
	}
	if tick < 50*time.Millisecond {
		tick = 50 * time.Millisecond
	}

	go func() {
		defer close(doneCh)
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-t.C:
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				stopWatch := make(chan struct{})
				go func() {
					select {
					case <-stopCh:
						cancel()
					case <-stopWatch:
					}
				}()
				_ = mgr.Maintain(ctx)
				if pm := c.getVLANP2P(); pm != nil {
					pm.Maintain(ctx)
				}
				close(stopWatch)
				cancel()
			}
		}
	}()
}

func (c *Client) stopVLANMaintenance() {
	c.mu.Lock()
	stopCh := c.vlan.maintStop
	doneCh := c.vlan.maintDone
	c.vlan.maintStop = nil
	c.vlan.maintDone = nil
	c.mu.Unlock()
	if stopCh == nil {
		return
	}
	close(stopCh)
	<-doneCh
}

func (c *Client) getVLANRelay() *vlan.AppRelay {
	c.mu.Lock()
	relay := c.vlan.relay
	c.mu.Unlock()
	return relay
}

func (c *Client) getVLANTUN() *vlan.TUNBridge {
	c.mu.Lock()
	tun := c.vlan.tun
	c.mu.Unlock()
	return tun
}

func (c *Client) installVLANPayloadMuxLocked(mgr *vlan.Manager) {
	userOnPayload := c.cfg.VLAN.OnPayload
	mgr.SetPayloadHandler(func(from protocol.ClientId, fromVIP netip.Addr, pType vlan.PayloadType, payload []byte) {
		c.mu.Lock()
		relay := c.vlan.relay
		tun := c.vlan.tun
		c.mu.Unlock()
		if pType == vlan.PayloadAppRelay && len(payload) >= vlan.RelayBaseHeaderSize && payload[0] == vlan.RelayVersion {
			if relay != nil {
				relay.HandlePayload(from, payload)
			}
			return
		}
		if pType == vlan.PayloadIPv4 && tun != nil {
			tun.HandleRemoteIPv4(from, fromVIP, payload)
			return
		}
		if userOnPayload != nil {
			vipStr := ""
			if fromVIP.IsValid() {
				vipStr = fromVIP.String()
			}
			userOnPayload(from, vipStr, uint8(pType), payload)
		}
	})
}

func (c *Client) ensureVLANRelay() (*vlan.AppRelay, error) {
	mgr := c.ensureVLANManager()
	c.mu.Lock()
	if c.vlan.relay != nil {
		relay := c.vlan.relay
		c.mu.Unlock()
		return relay, nil
	}
	rcfg := vlan.RelayConfig{
		OnLog: func(format string, args ...any) {
			c.cfg.Logger.Printf(format, args...)
		},
	}
	if mcfg := mgr.Config(); mcfg.AllowFrag && mcfg.MTU > vlan.DefaultMTU {
		rcfg.MaxTCPChunk = mcfg.MTU - vlan.RelayTCPHeaderSize
		rcfg.MaxUDPSize = mcfg.MTU - vlan.RelayBaseHeaderSize
	}
	relay := vlan.NewAppRelay(
		rcfg,
		func(target protocol.ClientId, pType vlan.PayloadType, payload []byte) error {
			return mgr.SendUnicast(target, pType, payload)
		},
		func(target string) (protocol.ClientId, string, error) {
			target = strings.TrimSpace(target)
			st := mgr.Stats()
			for _, p := range st.Peers {
				if p.Established && p.VIP != "" && p.VIP == target {
					return p.ClientID, p.VIP, nil
				}
			}
			if id, err := strconv.ParseUint(target, 10, 16); err == nil && id > 0 {
				want := protocol.ClientId(id)
				for _, p := range st.Peers {
					if p.Established && p.ClientID == want {
						return p.ClientID, p.VIP, nil
					}
				}
			}
			return 0, "", fmt.Errorf("%w: %q", vlan.ErrPeerNotFound, target)
		},
	)
	c.vlan.relay = relay
	c.installVLANPayloadMuxLocked(mgr)
	c.mu.Unlock()
	return relay, nil
}

func (c *Client) ensureVLANManager() *vlan.Manager {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vlan.mgr != nil {
		return c.vlan.mgr
	}
	host := clientVLANHost{c: c}
	vcfg := c.cfg.VLAN
	whisperDP := vlan.NewWhisperDataPlane(
		func(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
			tr, err := c.activeTransport()
			if err != nil {
				return 0, err
			}
			if vcfg.AllowJumbo && len(payload) > packet.MaxC2SPayload {
				return tr.SendDataWhisperJumbo(payload, newProtocol, encrypted)
			}
			return tr.SendDataWhisper(payload, newProtocol, encrypted)
		},
		host.CurrentChannelCodec,
		host.IsCurrentChannelVoiceEncrypted,
	)
	whisperDP.SetJumbo(vcfg.AllowJumbo)
	onPayload := vcfg.OnPayload
	requireSig := c.identity != nil
	if vcfg.RequireIdentitySig != nil {
		requireSig = *vcfg.RequireIdentitySig
	}
	mgrCfg := vlan.Config{
		Enabled:            vcfg.Enabled,
		MaxNodes:           vcfg.MaxNodes,
		MTU:                vcfg.MTU,
		AllowFrag:          vcfg.AllowFrag,
		AllowJumbo:         vcfg.AllowJumbo,
		GlobalPPS:          vcfg.GlobalPPS,
		GlobalBytesPerSec:  vcfg.GlobalBytesPerSec,
		PerPeerPPS:         vcfg.PerPeerPPS,
		PerPeerBytesPerSec: vcfg.PerPeerBytesPerSec,
		ControlRate:        vcfg.ControlRate,
		ControlBurst:       vcfg.ControlBurst,
		YieldToVoice:       vcfg.YieldToVoice,
		RequireIdentitySig: requireSig,
		EpochGrace:         vcfg.EpochGrace,
		ReassemblyTimeout:  vcfg.ReassemblyTimeout,
		RekeyInterval:      vcfg.RekeyInterval,
		KeepaliveInterval:  vcfg.KeepaliveInterval,
		PeerTimeout:        vcfg.PeerTimeout,
		OnDataPong:         vcfg.OnDataPong,
		OnPeerExpired: func(clientID protocol.ClientId) {
			if relay := c.getVLANRelay(); relay != nil {
				relay.ClosePeer(clientID)
			}
		},
		OnOwnVIPChanged: func(_ netip.Addr) {
			if tun := c.getVLANTUN(); tun != nil {
				if err := tun.SyncInterface(); err != nil {
					c.recordVLANLog("[vlan-tun] sync after IP conflict failed: %v", err)
				}
			}
		},
		OnLog: func(format string, args ...any) {
			c.recordVLANLog(format, args...)
		},
	}
	if onPayload != nil {
		mgrCfg.OnPayload = func(from protocol.ClientId, fromVIP netip.Addr, pType vlan.PayloadType, payload []byte) {
			vipStr := ""
			if fromVIP.IsValid() {
				vipStr = fromVIP.String()
			}
			onPayload(from, vipStr, uint8(pType), payload)
		}
	}
	var dp vlan.DataPlane = whisperDP
	var hdp *vlan.HybridDataPlane
	if vcfg.P2P {
		hdp = vlan.NewHybridDataPlane(whisperDP, nil)
		dp = hdp
		c.vlan.hdp = hdp
	}
	mgr := vlan.NewManager(mgrCfg, host, dp)
	if vcfg.P2P {
		allowSTUN := vcfg.P2PEnableSTUN == nil || *vcfg.P2PEnableSTUN
		allowUPnP := vcfg.P2PEnableUPnP == nil || *vcfg.P2PEnableUPnP
		pm := vlan.NewP2PManager(vlan.P2PConfig{
			Enabled:            true,
			AllowHostV4:        vcfg.P2PAllowHostV4,
			AllowSTUN:          allowSTUN,
			AllowUPnP:          allowUPnP,
			STUNServers:        append([]string(nil), vcfg.P2PCustomSTUNServers...),
			RequireIdentitySig: vcfg.RequireIdentitySig,
			OnLog: func(format string, args ...any) {
				c.recordVLANLog(format, args...)
			},
		}, host, mgr, nil)
		hdp.SetP2P(pm)
		mgr.SetPeerLifecycleHooks(vlan.PeerLifecycleHooks{
			OnPeerReady: func(peerID protocol.ClientId) {
				pm.OnPeerReady(context.Background(), peerID)
			},
			OnPeerRemoved:  pm.OnPeerRemoved,
			OnSessionReset: pm.OnSessionReset,
		})
		c.vlan.p2p = pm
	}
	mgr.AddDataPongListener(func(from protocol.ClientId, seq uint32, rtt time.Duration) {
		c.recordVLANProbePong(from, seq, rtt)
	})
	c.vlan.mgr = mgr
	return c.vlan.mgr
}

func (c *Client) dispatchVLANAsync(fn func(ctx context.Context, mgr *vlan.Manager)) {
	c.mu.Lock()
	mgr := c.vlan.mgr
	closed := c.closed
	if mgr == nil || !mgr.Enabled() || closed {
		c.mu.Unlock()
		return
	}
	c.wg.Add(1)
	stopCh := c.stopCh
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done := make(chan struct{})
		go func() {
			select {
			case <-stopCh:
				cancel()
			case <-done:
			}
		}()
		fn(ctx, mgr)
		close(done)
	}()
}

// ConfigureVLAN updates VLANConfig while VLAN is disabled and resets the cached manager
// so updated parameters take effect on the next EnableVLAN without reconnecting to TS3.
func (c *Client) ConfigureVLAN(cfg VLANConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if (c.vlan.mgr != nil && c.vlan.mgr.Enabled()) || c.vlan.tun != nil || c.vlan.relay != nil {
		return errors.New("vlan: cannot reconfigure while VLAN is enabled")
	}
	c.cfg.VLAN = cfg
	c.vlan.mgr = nil
	c.vlan.p2p = nil
	c.vlan.hdp = nil
	c.vlan.warnings = nil
	c.vlan.peerRTT = nil
	oldScreen := c.screen.mgr
	oldScreenUnsub := c.screen.unsubVLAN
	oldScreenMagic := c.screen.unsubMagic
	c.screen.mgr = nil
	c.screen.vlanMgr = nil
	c.screen.directDT = nil
	c.screen.unsubVLAN = nil
	c.screen.unsubMagic = nil
	if oldScreenMagic != nil {
		oldScreenMagic()
	}
	if oldScreenUnsub != nil {
		oldScreenUnsub()
	}
	if oldScreen != nil {
		go oldScreen.Close()
	}
	return nil
}

// EnableVLAN enables the experimental channel VLAN overlay in the current channel,
// broadcasts a signed hello, and starts background keepalive / stale-peer eviction / auto-rekey.
func (c *Client) EnableVLAN(ctx context.Context) error {
	mgr := c.ensureVLANManager()
	if pm := c.getVLANP2P(); pm != nil {
		if err := pm.Start(); err != nil {
			c.recordVLANLog("[p2p] start failed (continuing on Whisper fallback): %v", err)
		}
	}
	if err := mgr.Enable(ctx); err != nil {
		return err
	}
	c.startVLANMaintenance(mgr)
	// ts3server silently drops VoiceWhisper packets while client_input_muted=1, client_output_muted=1,
	// client_input_hardware=0 (TX), or client_output_hardware=0 (RX). Preserve local state and hold
	// server flags active while VLAN is running so Whisper fallback never goes silent.
	c.keepServerMutesClearedForVLAN(ctx)
	return nil
}

// DisableVLAN stops background maintenance, broadcasts leave (best-effort), and immediately
// wipes all VLAN keys, whitelist, relay sessions, and TUN adapter.
func (c *Client) DisableVLAN(ctx context.Context) error {
	c.stopVLANMaintenance()
	c.mu.Lock()
	mgr := c.vlan.mgr
	relay := c.vlan.relay
	tun := c.vlan.tun
	pm := c.vlan.p2p
	c.vlan.relay = nil
	c.vlan.tun = nil
	c.vlan.p2p = nil
	c.vlan.hdp = nil
	c.mu.Unlock()
	if tun != nil {
		_ = tun.Close()
	}
	if relay != nil {
		_ = relay.Close()
	}
	if pm != nil {
		_ = pm.Close()
	}
	c.clearVLANWarnings()
	c.clearVLANProbeStats()
	var err error
	if mgr != nil {
		err = mgr.Disable(ctx)
	}
	c.restoreServerMutesAfterVLAN(ctx)
	return err
}

// VLANTUNSupported reports whether this binary was built with Windows Wintun L3 TUN support.
func VLANTUNSupported() bool { return vlan.TUNSupported() }

// VLANTUNIsElevated reports whether the current process holds Administrator privileges for Wintun.
func VLANTUNIsElevated() bool { return vlan.TUNIsElevated() }

// VLANTUNEmbedded reports whether this binary bundles an embedded wintun.dll payload.
func VLANTUNEmbedded() bool { return vlan.WintunEmbedded() }

// InspectWintunDLL performs a pre-flight check of elevation, wintun.dll location/extraction,
// SHA-256 digest, and Authenticode signature status without loading the DLL.
func InspectWintunDLL(cfg VLANTUNConfig) VLANWintunInfo {
	info := vlan.InspectWintun(vlan.TUNConfig{
		AdapterName:         cfg.AdapterName,
		WintunPath:          cfg.WintunPath,
		WintunSHA256:        cfg.WintunSHA256,
		ExtractDir:          cfg.ExtractDir,
		AllowUnsignedWintun: cfg.AllowUnsignedWintun,
	})
	return VLANWintunInfo{
		Supported:         vlan.TUNSupported(),
		Embedded:          info.Embedded,
		Elevated:          info.Elevated,
		Path:              info.Path,
		SHA256:            info.SHA256,
		AuthenticodeValid: info.AuthenticodeValid,
		Error:             info.Error,
	}
}

// StartVLANTUN opens the platform L3 TUN device (Wintun on Windows with -tags experimental_vlan)
// and bridges IPv4 traffic into the active VLAN session.
func (c *Client) StartVLANTUN(cfg VLANTUNConfig) error {
	mgr := c.getVLANManager()
	if mgr == nil || !mgr.Enabled() {
		return vlan.ErrDisabled
	}
	tcfg := vlan.TUNConfig{
		AdapterName:         cfg.AdapterName,
		WintunPath:          cfg.WintunPath,
		WintunSHA256:        cfg.WintunSHA256,
		ExtractDir:          cfg.ExtractDir,
		AllowUnsignedWintun: cfg.AllowUnsignedWintun,
		MTU:                 cfg.MTU,
		TCPMSS:              cfg.TCPMSS,
		BroadcastPorts:      append([]uint16(nil), cfg.BroadcastPorts...),
		BroadcastPPS:        cfg.BroadcastPPS,
		OnLog: func(format string, args ...any) {
			c.recordVLANLog(format, args...)
		},
	}
	dev, err := vlan.OpenTUN(tcfg)
	if err != nil {
		return err
	}
	if err := c.startVLANTUNWithDevice(dev, tcfg); err != nil {
		_ = dev.Close()
		return err
	}
	return nil
}

func (c *Client) startVLANTUNWithDevice(dev vlan.TUNDevice, tcfg vlan.TUNConfig) error {
	mgr := c.getVLANManager()
	if mgr == nil || !mgr.Enabled() {
		return vlan.ErrDisabled
	}
	c.mu.Lock()
	if c.vlan.tun != nil {
		c.mu.Unlock()
		return fmt.Errorf("vlan: TUN adapter already running")
	}
	bridge, err := vlan.NewTUNBridge(dev, mgr, tcfg)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if err := bridge.Start(); err != nil {
		c.mu.Unlock()
		return err
	}
	c.vlan.tun = bridge
	c.installVLANPayloadMuxLocked(mgr)
	c.mu.Unlock()
	return nil
}

// StopVLANTUN stops and tears down any active L3 TUN adapter and its configured IP/routes.
func (c *Client) StopVLANTUN() error {
	c.mu.Lock()
	tun := c.vlan.tun
	c.vlan.tun = nil
	c.mu.Unlock()
	if tun == nil {
		return nil
	}
	return tun.Close()
}

// VLANTUNStatus returns a snapshot of Phase 3 L3 TUN state and drop/clamp counters.
func (c *Client) VLANTUNStatus() VLANTUNStatus {
	tun := c.getVLANTUN()
	if tun == nil {
		return VLANTUNStatus{}
	}
	return VLANTUNStatus(tun.Stats())
}

// RekeyVLAN rotates the active VLAN session epoch while keeping previous RX keys valid during EpochGrace.
func (c *Client) RekeyVLAN(ctx context.Context) error {
	mgr := c.getVLANManager()
	if mgr == nil {
		return vlan.ErrDisabled
	}
	return mgr.RekeyAll(ctx)
}

// SendVLANUnicast encrypts and sends an application-layer VLAN payload to target.
func (c *Client) SendVLANUnicast(target protocol.ClientId, pType uint8, payload []byte) error {
	mgr := c.getVLANManager()
	if mgr == nil {
		return vlan.ErrDisabled
	}
	return mgr.SendUnicast(target, vlan.PayloadType(pType), payload)
}

// SendVLANBroadcast encrypts payload once with the sender group key and sends to all established peers.
func (c *Client) SendVLANBroadcast(pType uint8, payload []byte) error {
	mgr := c.getVLANManager()
	if mgr == nil {
		return vlan.ErrDisabled
	}
	return mgr.SendBroadcast(vlan.PayloadType(pType), payload)
}

// SendVLANDataPing sends a WVL1 DataPing frame (total plaintext >= 12 B) to measure data-plane RTT.
func (c *Client) SendVLANDataPing(target protocol.ClientId, payloadSize int) (uint32, error) {
	mgr := c.getVLANManager()
	if mgr == nil {
		return 0, vlan.ErrDisabled
	}
	return mgr.SendDataPing(target, payloadSize)
}

// ProbeVLANPeers sends one lightweight 32 B DataPing to each established peer
// so VLANStatus can report per-peer RTT and sliding-window probe loss.
func (c *Client) ProbeVLANPeers() error {
	mgr := c.getVLANManager()
	if mgr == nil || !mgr.Enabled() {
		return vlan.ErrDisabled
	}
	now := time.Now()
	st := mgr.Stats()
	var firstErr error
	for _, p := range st.Peers {
		if !p.Established {
			continue
		}
		seq, err := mgr.SendDataPing(p.ClientID, vlanProbePayloadSize)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		c.recordVLANProbeSent(p.ClientID, seq, now)
	}
	return firstErr
}

// RunVLANBench runs a sequential DataPing benchmark (default 440B vs 1280B) against target.
func (c *Client) RunVLANBench(ctx context.Context, target protocol.ClientId, cfg VLANBenchConfig) (*VLANBenchReport, error) {
	mgr := c.getVLANManager()
	if mgr == nil {
		return nil, vlan.ErrDisabled
	}
	bcfg := vlan.DefaultBenchConfig()
	if len(cfg.Sizes) > 0 {
		bcfg.Sizes = cfg.Sizes
	}
	if cfg.Count > 0 {
		bcfg.Count = cfg.Count
	}
	if cfg.Interval > 0 {
		bcfg.Interval = cfg.Interval
	}
	if cfg.SettleWait > 0 {
		bcfg.SettleWait = cfg.SettleWait
	}
	rep, err := vlan.RunDataPingBench(ctx, mgr, target, bcfg, c.PingRTT)
	if rep == nil {
		return nil, err
	}
	out := &VLANBenchReport{
		StartedAt: rep.StartedAt,
		TargetID:  rep.TargetID,
		TargetVIP: rep.TargetVIP,
		MTU:       rep.MTU,
		AllowFrag: rep.AllowFrag,
		Tiers:     make([]VLANBenchTierResult, len(rep.Tiers)),
	}
	for i, t := range rep.Tiers {
		out.Tiers[i] = VLANBenchTierResult(t)
	}
	return out, err
}

// ExposeVLANPort allows authenticated same-channel VLAN peers to reach target via proto/port ("echo" or host:port).
func (c *Client) ExposeVLANPort(proto string, port uint16, target string) error {
	relay, err := c.ensureVLANRelay()
	if err != nil {
		return err
	}
	return relay.Expose(proto, port, target)
}

// UnexposeVLANPort revokes an exposed proto/port rule.
func (c *Client) UnexposeVLANPort(proto string, port uint16) {
	if relay := c.getVLANRelay(); relay != nil {
		relay.Unexpose(proto, port)
	}
}

// AddVLANForward listens on listenAddr and forwards tcp/udp traffic to peerTarget (VIP or ClientId) remotePort.
func (c *Client) AddVLANForward(proto, listenAddr, peerTarget string, remotePort uint16) (VLANForwardInfo, error) {
	relay, err := c.ensureVLANRelay()
	if err != nil {
		return VLANForwardInfo{}, err
	}
	fw, err := relay.AddForward(proto, listenAddr, peerTarget, remotePort)
	if err != nil {
		return VLANForwardInfo{}, err
	}
	return VLANForwardInfo(fw), nil
}

// RemoveVLANForward stops and removes an active forward rule by ID.
func (c *Client) RemoveVLANForward(id string) error {
	relay := c.getVLANRelay()
	if relay == nil {
		return vlan.ErrRelayClosed
	}
	return relay.RemoveForward(id)
}

// VLANRelayStats returns a snapshot of Phase 2 port forwarding state and counters.
func (c *Client) VLANRelayStats() VLANRelayStats {
	relay := c.getVLANRelay()
	if relay == nil {
		return VLANRelayStats{}
	}
	st := relay.Stats()
	fws := make([]VLANForwardInfo, len(st.Forwards))
	for i, f := range st.Forwards {
		fws[i] = VLANForwardInfo(f)
	}
	exps := make([]VLANExposeInfo, len(st.Exposes))
	for i, e := range st.Exposes {
		exps[i] = VLANExposeInfo(e)
	}
	return VLANRelayStats{
		Forwards:     fws,
		Exposes:      exps,
		StreamsOpen:  st.StreamsOpen,
		TCPTXBytes:   st.TCPTXBytes,
		TCPRXBytes:   st.TCPRXBytes,
		TCPRetrans:   st.TCPRetrans,
		UDPTXPackets: st.UDPTXPackets,
		UDPRXPackets: st.UDPRXPackets,
		UDPDrops:     st.UDPDrops,
		DeniedCount:  st.DeniedCount,
	}
}

// VLANStatus returns a snapshot of experimental VLAN state, peer list, and security counters.
func (c *Client) VLANStatus() VLANStatus {
	mgr := c.getVLANManager()
	if mgr == nil {
		return VLANStatus{}
	}
	st := mgr.Stats()
	var p2pByID map[protocol.ClientId]vlan.P2PPeerSnapshot
	if pm := c.getVLANP2P(); pm != nil {
		pst := pm.Stats()
		p2pByID = make(map[protocol.ClientId]vlan.P2PPeerSnapshot, len(pst.Peers))
		for _, pp := range pst.Peers {
			p2pByID[pp.ClientID] = pp
		}
	}
	now := time.Now()
	peers := make([]VLANPeerInfo, len(st.Peers))
	activeSet := make(map[protocol.ClientId]bool, len(st.Peers))
	c.mu.Lock()
	for i, p := range st.Peers {
		activeSet[p.ClientID] = true
		var rttMs, lossPct float64
		if ps := c.vlan.peerRTT[p.ClientID]; ps != nil {
			ps.prune(now)
			rttMs = ps.lastRTTMs
			lossPct = ps.lossPct()
		}
		var pathMode, p2pState string
		var p2pMTU int
		var directRTT int64
		if pp, ok := p2pByID[p.ClientID]; ok {
			pathMode = pp.PathMode
			p2pState = pp.State
			p2pMTU = pp.MaxPayload
			directRTT = pp.DirectRTTMs
		}
		peers[i] = VLANPeerInfo{
			ClientID:     p.ClientID,
			UID:          p.UID,
			VIP:          p.VIP,
			Established:  p.Established,
			Epoch:        p.Epoch,
			HasGroupKey:  p.HasGroupKey,
			MTU:          p.MTU,
			Frag:         p.Frag,
			Jumbo:        p.Jumbo,
			PathMode:     pathMode,
			P2PState:     p2pState,
			P2PMTU:       p2pMTU,
			DirectRTTMs:  directRTT,
			LastSeen:     p.LastSeen,
			RTTMs:        rttMs,
			ProbeLossPct: lossPct,
		}
	}
	for id := range c.vlan.peerRTT {
		if !activeSet[id] {
			delete(c.vlan.peerRTT, id)
		}
	}
	c.mu.Unlock()
	return VLANStatus{
		Enabled:             st.Enabled,
		ChannelID:           st.ChannelID,
		OwnVIP:              st.OwnVIP,
		OwnEpoch:            st.OwnEpoch,
		MTU:                 st.MTU,
		Peers:               peers,
		TXPackets:           st.TXPackets,
		TXBytes:             st.TXBytes,
		RXPackets:           st.RXPackets,
		RXBytes:             st.RXBytes,
		DecryptErrors:       st.DecryptErrors,
		ReplayDrops:         st.ReplayDrops,
		MalformedFrames:     st.MalformedFrames,
		FragTimeouts:        st.FragTimeouts,
		FragErrors:          st.FragErrors,
		DroppedRateLimit:    st.DroppedRateLimit,
		DroppedVoiceYield:   st.DroppedVoiceYield,
		DroppedInvalidCtrl:  st.DroppedInvalidCtrl,
		DroppedSelfLoop:     st.DroppedSelfLoop,
		DroppedCrossChannel: st.DroppedCrossChannel,
		DroppedNodeLimit:    st.DroppedNodeLimit,
		SigErrors:           st.SigErrors,
		CtrlFlood524:        st.CtrlFlood524,
		CtrlRateDrops:       st.CtrlRateDrops,
		KeepalivesSent:      st.KeepalivesSent,
		ExpiredPeers:        st.ExpiredPeers,
		RekeyCount:          st.RekeyCount,
		Warnings:            c.snapshotVLANWarnings(),
	}
}
