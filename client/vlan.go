//go:build !android && !ios

package client

import (
	"context"
	"net/netip"
	"time"

	"ts3client/internal/vlan"
	"ts3client/protocol"
)

// VLANConfig configures the experimental FEAT-029 channel VLAN overlay (default disabled).
type VLANConfig struct {
	// Enabled activates the experimental VLAN manager when Connect succeeds (or via EnableVLAN).
	// Default false preserves zero hot-path overhead and zero behavior change.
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
	LastSeen    time.Time         `json:"lastSeen"`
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
	CtrlFlood524        uint64         `json:"ctrlFlood524"`
	CtrlRateDrops       uint64         `json:"ctrlRateDrops"`
	RekeyCount          uint64         `json:"rekeyCount"`
}

type vlanState struct {
	mgr *vlan.Manager
}

type clientVLANHost struct {
	c *Client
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
	return h.c.SendMessageAndWait(ctx, &protocol.PluginCommandRequest{
		Name:           name,
		Data:           data,
		Target:         target,
		TargetClientId: targetClientID,
	})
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
		mgr.HandlePluginCommand(ctx, in)
	})
}

func (c *Client) notifyVLANPeerLeft(clientID protocol.ClientId) {
	if mgr := c.getVLANManager(); mgr != nil {
		mgr.OnPeerLeft(clientID)
	}
}

func (c *Client) notifyVLANChannelChanged(newCID protocol.ChannelId) {
	c.dispatchVLANAsync(func(ctx context.Context, mgr *vlan.Manager) {
		_ = mgr.OnOwnChannelChanged(ctx, newCID)
	})
}

func (c *Client) notifyVLANDisconnected() {
	if mgr := c.getVLANManager(); mgr != nil {
		mgr.OnDisconnected()
	}
}

func (c *Client) ensureVLANManager() *vlan.Manager {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vlan.mgr != nil {
		return c.vlan.mgr
	}
	host := clientVLANHost{c: c}
	dp := vlan.NewWhisperDataPlane(
		func(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
			tr, err := c.activeTransport()
			if err != nil {
				return 0, err
			}
			return tr.SendDataWhisper(payload, newProtocol, encrypted)
		},
		host.CurrentChannelCodec,
		host.IsCurrentChannelVoiceEncrypted,
	)
	vcfg := c.cfg.VLAN
	onPayload := vcfg.OnPayload
	mgrCfg := vlan.Config{
		Enabled:            vcfg.Enabled,
		MaxNodes:           vcfg.MaxNodes,
		MTU:                vcfg.MTU,
		AllowFrag:          vcfg.AllowFrag,
		GlobalPPS:          vcfg.GlobalPPS,
		GlobalBytesPerSec:  vcfg.GlobalBytesPerSec,
		PerPeerPPS:         vcfg.PerPeerPPS,
		PerPeerBytesPerSec: vcfg.PerPeerBytesPerSec,
		ControlRate:        vcfg.ControlRate,
		ControlBurst:       vcfg.ControlBurst,
		YieldToVoice:       vcfg.YieldToVoice,
		EpochGrace:         vcfg.EpochGrace,
		ReassemblyTimeout:  vcfg.ReassemblyTimeout,
		RekeyInterval:      vcfg.RekeyInterval,
		OnDataPong:         vcfg.OnDataPong,
		OnLog: func(format string, args ...any) {
			c.cfg.Logger.Printf(format, args...)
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
	c.vlan.mgr = vlan.NewManager(mgrCfg, host, dp)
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

// EnableVLAN enables the experimental channel VLAN overlay in the current channel and broadcasts hello.
func (c *Client) EnableVLAN(ctx context.Context) error {
	mgr := c.ensureVLANManager()
	return mgr.Enable(ctx)
}

// DisableVLAN broadcasts leave (best-effort) and immediately wipes all VLAN keys and whitelist state.
func (c *Client) DisableVLAN(ctx context.Context) error {
	mgr := c.getVLANManager()
	if mgr == nil {
		return nil
	}
	return mgr.Disable(ctx)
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

// VLANStatus returns a snapshot of experimental VLAN state, peer list, and security counters.
func (c *Client) VLANStatus() VLANStatus {
	mgr := c.getVLANManager()
	if mgr == nil {
		return VLANStatus{}
	}
	st := mgr.Stats()
	peers := make([]VLANPeerInfo, len(st.Peers))
	for i, p := range st.Peers {
		peers[i] = VLANPeerInfo{
			ClientID:    p.ClientID,
			UID:         p.UID,
			VIP:         p.VIP,
			Established: p.Established,
			Epoch:       p.Epoch,
			HasGroupKey: p.HasGroupKey,
			MTU:         p.MTU,
			Frag:        p.Frag,
			LastSeen:    p.LastSeen,
		}
	}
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
		CtrlFlood524:        st.CtrlFlood524,
		CtrlRateDrops:       st.CtrlRateDrops,
		RekeyCount:          st.RekeyCount,
	}
}
