//go:build !android && !ios

package vlan

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

var (
	// ErrDisabled is returned when attempting VLAN TX while disabled.
	ErrDisabled = errors.New("vlan: disabled")
	// ErrPeerNotFound is returned when targeting a client not in the current-channel VLAN whitelist.
	ErrPeerNotFound = errors.New("vlan: peer not found or not established")
	// ErrNodeLimitReached is returned when MaxNodes prevents admitting another peer.
	ErrNodeLimitReached = errors.New("vlan: node limit reached")
	// ErrRateLimited is returned when global/per-peer token bucket or voice yield drops a packet.
	ErrRateLimited = errors.New("vlan: dropped by rate limiter")
	// ErrVoiceYield is returned when outgoing VLAN traffic yields to active local speech.
	ErrVoiceYield = errors.New("vlan: yielded to local voice")
	// ErrControlRateLimited is returned when the plugincmd control bucket is exhausted.
	ErrControlRateLimited = errors.New("vlan: control message rate limited")
)

// Config configures the experimental VLAN Manager.
type Config struct {
	Enabled            bool
	MaxNodes           int
	MTU                int
	AllowFrag          bool
	AllowJumbo         bool
	GlobalPPS          float64
	GlobalBytesPerSec  float64
	PerPeerPPS         float64
	PerPeerBytesPerSec float64
	ControlRate        float64
	ControlBurst       int
	YieldToVoice       bool
	RequireIdentitySig bool
	EpochGrace         time.Duration
	ReassemblyTimeout  time.Duration
	RekeyInterval      time.Duration
	KeepaliveInterval  time.Duration
	PeerTimeout        time.Duration
	OnPayload          func(from protocol.ClientId, fromVIP netip.Addr, pType PayloadType, payload []byte)
	OnDataPong         func(from protocol.ClientId, seq uint32, rtt time.Duration)
	OnPeerExpired      func(clientID protocol.ClientId)
	OnOwnVIPChanged    func(vip netip.Addr)
	OnLog              func(format string, args ...any)
}

func (c *Config) applyDefaults() {
	if c.MaxNodes <= 0 {
		c.MaxNodes = DefaultMaxNodes
	}
	if c.MaxNodes > HardMaxNodes {
		c.MaxNodes = HardMaxNodes
	}
	if c.MTU <= 0 {
		c.MTU = DefaultMTU
	}
	if c.GlobalPPS <= 0 {
		c.GlobalPPS = 60
	}
	if c.GlobalBytesPerSec <= 0 {
		c.GlobalBytesPerSec = 32 * 1024
	}
	if c.PerPeerPPS <= 0 {
		c.PerPeerPPS = c.GlobalPPS
	}
	if c.PerPeerBytesPerSec <= 0 {
		c.PerPeerBytesPerSec = c.GlobalBytesPerSec
	}
	if c.ControlRate <= 0 {
		c.ControlRate = 4
	}
	if c.ControlBurst <= 0 {
		c.ControlBurst = 8
	}
	if c.EpochGrace <= 0 {
		c.EpochGrace = DefaultEpochGrace
	}
	if c.ReassemblyTimeout <= 0 {
		c.ReassemblyTimeout = DefaultReassemblyTimeout
	}
	if c.RekeyInterval <= 0 {
		c.RekeyInterval = DefaultRekeyInterval
	}
	if c.KeepaliveInterval == 0 {
		c.KeepaliveInterval = DefaultKeepaliveInterval
	}
	if c.PeerTimeout == 0 {
		c.PeerTimeout = DefaultPeerTimeout
	}
}

// IdentityHost optionally supplies the client's TS3 prime256v1 identity for signing control messages.
type IdentityHost interface {
	Identity() *ts3crypto.Identity
}

// Host supplies the minimal TS3 session hooks required by Manager (decoupled from ts3client/client).
type Host interface {
	OwnClientID() protocol.ClientId
	OwnUID() protocol.Uid
	CurrentChannelID() protocol.ChannelId
	CurrentChannelCodec() protocol.Codec
	IsCurrentChannelVoiceEncrypted() bool
	PeerInCurrentChannel(clientID protocol.ClientId) (protocol.Uid, bool)
	IsLocalSpeaking() bool
	SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error
}

// PluginCommandInput carries an incoming notifyplugincmd event into Manager.
type PluginCommandInput struct {
	Name        string
	Data        string
	InvokerID   *protocol.ClientId
	InvokerName *string
	InvokerUID  *protocol.Uid
	ReceivedAt  time.Time
}

// PeerSnapshot is an immutable view of a whitelisted peer.
type PeerSnapshot struct {
	ClientID    protocol.ClientId `json:"clientId"`
	UID         protocol.Uid      `json:"uid"`
	VIP         string            `json:"vip"`
	Established bool              `json:"established"`
	Epoch       uint32            `json:"epoch"`
	HasGroupKey bool              `json:"hasGroupKey"`
	MTU         int               `json:"mtu"`
	Frag        bool              `json:"frag"`
	Jumbo       bool              `json:"jumbo,omitempty"`
	LastSeen    time.Time         `json:"lastSeen"`
}

// Stats holds VLAN runtime diagnostics and security counters.
type Stats struct {
	Enabled             bool           `json:"enabled"`
	ChannelID           uint64         `json:"channelId"`
	OwnVIP              string         `json:"ownVip,omitempty"`
	OwnEpoch            uint32         `json:"ownEpoch"`
	MTU                 int            `json:"mtu"`
	Peers               []PeerSnapshot `json:"peers,omitempty"`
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
}

type peerState struct {
	clientID     protocol.ClientId
	uid          protocol.Uid
	sid          string
	pubKey       [PublicKeySize]byte
	vip          netip.Addr
	mtu          int
	frag         bool
	jumbo        bool
	jumboWarned  bool
	lastSeen     time.Time
	lastPingSent time.Time
	nextPingAt   time.Time

	curPair       *PairKeys
	prevPair      *PairKeys
	prevPairUntil time.Time

	curGroupRX       *GroupKeyState
	prevGroupRX      *GroupKeyState
	prevGroupRXUntil time.Time

	sentGroupEpoch uint32
	wrapSeq        uint32
	reassembler    *Reassembler
}

func (p *peerState) zero() {
	if p == nil {
		return
	}
	clear(p.pubKey[:])
	if p.curPair != nil {
		p.curPair.Zero()
		p.curPair = nil
	}
	if p.prevPair != nil {
		p.prevPair.Zero()
		p.prevPair = nil
	}
	if p.curGroupRX != nil {
		p.curGroupRX.Zero()
		p.curGroupRX = nil
	}
	if p.prevGroupRX != nil {
		p.prevGroupRX.Zero()
		p.prevGroupRX = nil
	}
	if p.reassembler != nil {
		p.reassembler.Reset()
	}
}

// PeerLifecycleHooks notifies an attached P2PManager of peer establishment, removal, and session reset.
type PeerLifecycleHooks struct {
	OnPeerReady    func(peerID protocol.ClientId)
	OnPeerRemoved  func(peerID protocol.ClientId)
	OnSessionReset func()
}

// GroupKeyHandle carries an HKDF-derived subkey (never the raw ownGroupTX key)
// bound to a specific channel, epoch, and sender UID.
type GroupKeyHandle struct {
	ChannelID protocol.ChannelId
	SenderUID protocol.Uid
	Epoch     uint32
	Key       [GroupKeySize]byte
}

// GroupCryptoHooks notifies an attached consumer (e.g. FEAT-030 screen sharing) of
// peer admission, peer removal, key rotation, and session resets.
type GroupCryptoHooks struct {
	OnPeerReady    func(peerID protocol.ClientId, uid protocol.Uid)
	OnPeerLeft     func(peerID protocol.ClientId)
	OnRekey        func(epoch uint32)
	OnSessionReset func()
}

// Manager implements the FEAT-029 control plane, E2EE session state, replay protection,
// fragmentation, rate limiting, and VoiceWhisper(NP=0) pre-dispatch.
type Manager struct {
	cfg        Config
	host       Host
	dp         DataPlane
	limiter    *TrafficLimiter
	p2pLimiter *TrafficLimiter
	nowFn      func() time.Time

	enabled atomic.Bool

	mu              sync.Mutex
	channelID       protocol.ChannelId
	sid             string
	ownKP           *EphemeralKeyPair
	ownVIP          netip.Addr
	ownEpoch        uint32
	ownGroupTX      *GroupKeyState
	epochStartedAt  time.Time
	msgIDSeq        uint16
	pingSeq         uint32
	onPayload       func(from protocol.ClientId, fromVIP netip.Addr, pType PayloadType, payload []byte)
	onDataPong      func(from protocol.ClientId, seq uint32, rtt time.Duration)
	pongHooks       map[uint64]func(from protocol.ClientId, seq uint32, rtt time.Duration)
	nextHookID      uint64
	groupHooks      map[uint64]GroupCryptoHooks
	nextGroupHookID uint64
	lifecycle       PeerLifecycleHooks
	peers           map[protocol.ClientId]*peerState
	lastRehello     map[protocol.ClientId]time.Time
	stats           Stats
}

// NewManager creates a disabled VLAN Manager ready to be enabled via Enable(ctx).
func NewManager(cfg Config, host Host, dp DataPlane) *Manager {
	cfg.applyDefaults()
	now := time.Now()
	return &Manager{
		cfg:  cfg,
		host: host,
		dp:   dp,
		limiter: NewTrafficLimiter(LimiterConfig{
			ControlRate:        cfg.ControlRate,
			ControlBurst:       cfg.ControlBurst,
			GlobalPPS:          cfg.GlobalPPS,
			GlobalBytesPerSec:  cfg.GlobalBytesPerSec,
			PerPeerPPS:         cfg.PerPeerPPS,
			PerPeerBytesPerSec: cfg.PerPeerBytesPerSec,
		}, now),
		p2pLimiter: NewTrafficLimiter(LimiterConfig{
			ControlRate:        cfg.ControlRate,
			ControlBurst:       cfg.ControlBurst,
			GlobalPPS:          3000,
			GlobalBytesPerSec:  8 * 1024 * 1024,
			PerPeerPPS:         3000,
			PerPeerBytesPerSec: 8 * 1024 * 1024,
		}, now),
		nowFn:      time.Now,
		onPayload:  cfg.OnPayload,
		onDataPong: cfg.OnDataPong,
		pongHooks:   make(map[uint64]func(from protocol.ClientId, seq uint32, rtt time.Duration)),
		groupHooks:  make(map[uint64]GroupCryptoHooks),
		peers:       make(map[protocol.ClientId]*peerState),
		lastRehello: make(map[protocol.ClientId]time.Time),
	}
}

// AddGroupCryptoListener registers read-only lifecycle callbacks for consumers deriving
// domain-separated group subkeys (e.g. screenshare). Call the returned func to unregister.
func (m *Manager) AddGroupCryptoListener(hooks GroupCryptoHooks) func() {
	m.mu.Lock()
	m.nextGroupHookID++
	id := m.nextGroupHookID
	m.groupHooks[id] = hooks
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.groupHooks, id)
		m.mu.Unlock()
	}
}

func (m *Manager) snapshotGroupHooksLocked() []GroupCryptoHooks {
	if len(m.groupHooks) == 0 {
		return nil
	}
	out := make([]GroupCryptoHooks, 0, len(m.groupHooks))
	for _, h := range m.groupHooks {
		out = append(out, h)
	}
	return out
}

// SessionContext returns the active channel ID and VLAN session ID when enabled.
func (m *Manager) SessionContext() (cid protocol.ChannelId, sid string, ok bool) {
	if !m.enabled.Load() {
		return 0, "", false
	}
	m.mu.Lock()
	cid, sid = m.channelID, m.sid
	ok = m.enabled.Load() && cid != 0 && sid != ""
	m.mu.Unlock()
	return cid, sid, ok
}

// IsPeerEstablished reports whether peerID is in the active channel whitelist with an established pair session.
func (m *Manager) IsPeerEstablished(peerID protocol.ClientId) (protocol.Uid, bool) {
	if !m.enabled.Load() {
		return "", false
	}
	m.mu.Lock()
	p, ok := m.peers[peerID]
	var uid protocol.Uid
	if ok && p.curPair != nil {
		uid = p.uid
	} else {
		ok = false
	}
	m.mu.Unlock()
	return uid, ok
}

// TouchPeer refreshes peerID's liveness timestamp after authenticated traffic (e.g. WVS1
// or verified screen-share control) without modifying VLAN TX/RX traffic counters.
func (m *Manager) TouchPeer(peerID protocol.ClientId, at time.Time) {
	if !m.enabled.Load() || peerID == 0 {
		return
	}
	if at.IsZero() {
		at = m.nowFn()
	}
	m.mu.Lock()
	if p, ok := m.peers[peerID]; ok && p.curPair != nil && at.After(p.lastSeen) {
		p.lastSeen = at
	}
	m.mu.Unlock()
}

const (
	defaultPingRetryBackoff = 5 * time.Second
	rehelloCooldown         = 8 * time.Second
)

func (m *Manager) pingRetryBackoff() time.Duration {
	d := defaultPingRetryBackoff
	if m.cfg.KeepaliveInterval > 0 && d > m.cfg.KeepaliveInterval/2 {
		d = m.cfg.KeepaliveInterval / 2
		if d < time.Millisecond {
			d = time.Millisecond
		}
	}
	return d
}

func (m *Manager) prepareRehelloLocked(peerID protocol.ClientId, now time.Time) (ControlMessage, bool) {
	if !m.enabled.Load() || m.ownKP == nil || m.host == nil || peerID == 0 || peerID == m.host.OwnClientID() {
		return ControlMessage{}, false
	}
	if p, exists := m.peers[peerID]; exists && p.curPair != nil {
		return ControlMessage{}, false
	}
	if m.lastRehello == nil {
		m.lastRehello = make(map[protocol.ClientId]time.Time)
	}
	if last, ok := m.lastRehello[peerID]; ok && now.Sub(last) < rehelloCooldown {
		return ControlMessage{}, false
	}
	m.lastRehello[peerID] = now
	return m.makeHelloLocked(), true
}

// MaybeRehandshakePeer sends a rate-limited unicast OpHello to an in-channel peer
// that is missing or not yet established in the local VLAN peer table.
func (m *Manager) MaybeRehandshakePeer(ctx context.Context, peerID protocol.ClientId) {
	if !m.enabled.Load() || m.host == nil || peerID == 0 || peerID == m.host.OwnClientID() {
		return
	}
	bookUID, inChan := m.host.PeerInCurrentChannel(peerID)
	if !inChan || bookUID == "" || bookUID == m.host.OwnUID() {
		return
	}
	m.mu.Lock()
	hello, ok := m.prepareRehelloLocked(peerID, m.nowFn())
	m.mu.Unlock()
	if !ok {
		return
	}
	target := peerID
	if err := m.sendControl(ctx, hello, protocol.PluginTargetModeClient, &target); err != nil {
		m.logf("[vlan] re-handshake OpHello to peer %d failed: %v", peerID, err)
	}
}

// EstablishedPeers returns a snapshot of currently established peer client IDs.
func (m *Manager) EstablishedPeers() []protocol.ClientId {
	if !m.enabled.Load() {
		return nil
	}
	m.mu.Lock()
	out := make([]protocol.ClientId, 0, len(m.peers))
	for id, p := range m.peers {
		if p.curPair != nil {
			out = append(out, id)
		}
	}
	m.mu.Unlock()
	return out
}

// IsJumboEnabled reports whether the active Whisper transport has experimental jumbo (>500B) enabled.
func (m *Manager) IsJumboEnabled() bool {
	if ja, ok := m.getDataPlane().(JumboAwareDataPlane); ok {
		return ja.IsJumbo()
	}
	return false
}

// DeriveOwnGroupSubkey derives a read-only HKDF-SHA256 subkey from ownGroupTX without exposing raw key bytes.
func (m *Manager) DeriveOwnGroupSubkey(infoPrefix string) (GroupKeyHandle, bool) {
	if !m.enabled.Load() || m.host == nil {
		return GroupKeyHandle{}, false
	}
	m.mu.Lock()
	if !m.enabled.Load() || m.ownGroupTX == nil || m.channelID == 0 {
		m.mu.Unlock()
		return GroupKeyHandle{}, false
	}
	raw := m.ownGroupTX.raw
	epoch := m.ownGroupTX.Epoch
	cid := m.channelID
	uid := m.host.OwnUID()
	m.mu.Unlock()

	sub, err := DeriveGroupSubkey(raw, cid, epoch, uid, infoPrefix)
	clear(raw[:])
	if err != nil {
		return GroupKeyHandle{}, false
	}
	return GroupKeyHandle{
		ChannelID: cid,
		SenderUID: uid,
		Epoch:     epoch,
		Key:       sub,
	}, true
}

// DerivePeerGroupSubkey derives a read-only HKDF-SHA256 subkey for peer from's active or grace-period group RX key.
func (m *Manager) DerivePeerGroupSubkey(from protocol.ClientId, keyID uint8, infoPrefix string) (GroupKeyHandle, bool) {
	if !m.enabled.Load() {
		return GroupKeyHandle{}, false
	}
	now := m.nowFn()
	m.mu.Lock()
	p, ok := m.peers[from]
	if !ok {
		m.mu.Unlock()
		return GroupKeyHandle{}, false
	}
	m.pruneExpiredGraceLocked(p, now)
	var raw [GroupKeySize]byte
	var epoch uint32
	found := false
	if p.curGroupRX != nil && uint8(p.curGroupRX.Epoch&0xFF) == keyID {
		raw, epoch, found = p.curGroupRX.raw, p.curGroupRX.Epoch, true
	} else if p.prevGroupRX != nil && !now.After(p.prevGroupRXUntil) && uint8(p.prevGroupRX.Epoch&0xFF) == keyID {
		raw, epoch, found = p.prevGroupRX.raw, p.prevGroupRX.Epoch, true
	}
	cid := m.channelID
	uid := p.uid
	m.mu.Unlock()
	if !found {
		return GroupKeyHandle{}, false
	}

	sub, err := DeriveGroupSubkey(raw, cid, epoch, uid, infoPrefix)
	clear(raw[:])
	if err != nil {
		return GroupKeyHandle{}, false
	}
	return GroupKeyHandle{
		ChannelID: cid,
		SenderUID: uid,
		Epoch:     epoch,
		Key:       sub,
	}, true
}

func (m *Manager) whisperDataPlane() DataPlane {
	dp := m.getDataPlane()
	if dp == nil {
		return nil
	}
	if h, ok := dp.(*HybridDataPlane); ok {
		return h.WhisperDataPlane()
	}
	return dp
}

// MaxWhisperRawPayload returns the active WhisperDataPlane single-frame payload limit for targets
// (filtering targets down to currently established whitelist members). Returns 0 when empty.
func (m *Manager) MaxWhisperRawPayload(targets []protocol.ClientId) int {
	if !m.enabled.Load() || len(targets) == 0 {
		return 0
	}
	valid := m.filterEstablishedTargets(targets)
	if len(valid) == 0 {
		return 0
	}
	dp := m.whisperDataPlane()
	if dp == nil {
		return 0
	}
	return dp.MaxPayload(valid)
}

func (m *Manager) filterEstablishedTargets(targets []protocol.ClientId) []protocol.ClientId {
	if len(targets) == 0 {
		return nil
	}
	seen := make(map[protocol.ClientId]struct{}, len(targets))
	m.mu.Lock()
	out := make([]protocol.ClientId, 0, len(targets))
	for _, id := range targets {
		if _, dup := seen[id]; dup {
			continue
		}
		if p, ok := m.peers[id]; ok && p.curPair != nil {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	m.mu.Unlock()
	return out
}

// SendRawToTargets transmits an already-encrypted non-WVL1 frame (e.g. WVS1) strictly over
// WhisperDataPlane to the subset of targets in the current-channel established whitelist.
// Returns nil without sending any packet when no valid targets remain.
func (m *Manager) SendRawToTargets(targets []protocol.ClientId, frame []byte) error {
	if !m.enabled.Load() {
		return ErrDisabled
	}
	valid := m.filterEstablishedTargets(targets)
	if len(valid) == 0 {
		return nil
	}
	dp := m.whisperDataPlane()
	if dp == nil {
		return ErrDisabled
	}
	if len(frame) < MinFrameSize {
		return fmt.Errorf("%w: frame %dB < min %dB", ErrInvalidFrame, len(frame), MinFrameSize)
	}
	maxData := dp.MaxPayload(valid)
	if maxData == 0 || len(frame) > maxData {
		return fmt.Errorf("%w: frame %dB > max %dB for %d targets", ErrPayloadTooLarge, len(frame), maxData, len(valid))
	}
	return dp.Send(valid, frame)
}

// SetPeerLifecycleHooks attaches optional callbacks for P2PManager integration.
func (m *Manager) SetPeerLifecycleHooks(hooks PeerLifecycleHooks) {
	m.mu.Lock()
	m.lifecycle = hooks
	m.mu.Unlock()
}

// SetDataPlane swaps the underlying DataPlane (e.g. attaching HybridDataPlane).
func (m *Manager) SetDataPlane(dp DataPlane) {
	m.mu.Lock()
	m.dp = dp
	m.mu.Unlock()
}

func (m *Manager) getDataPlane() DataPlane {
	m.mu.Lock()
	dp := m.dp
	m.mu.Unlock()
	return dp
}

func (m *Manager) isDirectTargets(targets []protocol.ClientId) bool {
	if pa, ok := m.getDataPlane().(PathAwareDataPlane); ok {
		return pa.IsDirect(targets)
	}
	return false
}

// MaxPayloadForTarget returns the active single-frame WVL1 wire ceiling for target
// (e.g. 480 B Whisper, 1380 B jumbo, 1200 B P2P floor, or 1306 B promoted P2P PLPMTUD).
func (m *Manager) MaxPayloadForTarget(target protocol.ClientId) int {
	dp := m.getDataPlane()
	if dp == nil {
		return 0
	}
	return dp.MaxPayload([]protocol.ClientId{target})
}

// PeerP2PContext returns metadata required for wespeak.p2p.v1 signaling for an established peer.
func (m *Manager) PeerP2PContext(peerID protocol.ClientId) (uid protocol.Uid, vsid string, epkFP string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, exists := m.peers[peerID]
	if !exists || p.curPair == nil {
		return "", "", "", false
	}
	return p.uid, m.sid, hex.EncodeToString(p.pubKey[:8]), true
}

// DeriveP2PProbeKeys derives directional WVP1 HMAC-SHA256 keys from peerID's active X25519 PairKeys.
func (m *Manager) DeriveP2PProbeKeys(peerID protocol.ClientId, psid string) (txKey, rxKey [GroupKeySize]byte, ok bool) {
	m.mu.Lock()
	p, exists := m.peers[peerID]
	if !exists || p.curPair == nil {
		m.mu.Unlock()
		return txKey, rxKey, false
	}
	var err error
	txKey, rxKey, err = p.curPair.DeriveP2PProbeKeys(m.channelID, m.host.OwnUID(), p.uid, psid)
	m.mu.Unlock()
	return txKey, rxKey, err == nil
}

// SetPayloadHandler replaces the callback invoked for decrypted non-ping WVL1 payloads.
func (m *Manager) SetPayloadHandler(fn func(from protocol.ClientId, fromVIP netip.Addr, pType PayloadType, payload []byte)) {
	m.mu.Lock()
	m.onPayload = fn
	m.mu.Unlock()
}

// SetDataPongHandler replaces the primary callback invoked for WVL1 DataPong RTT results.
func (m *Manager) SetDataPongHandler(fn func(from protocol.ClientId, seq uint32, rtt time.Duration)) {
	m.mu.Lock()
	m.onDataPong = fn
	m.mu.Unlock()
}

// AddDataPongListener registers an additional DataPong observer (used by benchmarks)
// without replacing OnDataPong. Call the returned function to unregister.
func (m *Manager) AddDataPongListener(fn func(from protocol.ClientId, seq uint32, rtt time.Duration)) func() {
	if fn == nil {
		return func() {}
	}
	m.mu.Lock()
	m.nextHookID++
	id := m.nextHookID
	m.pongHooks[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.pongHooks, id)
		m.mu.Unlock()
	}
}

// Config returns a copy of the manager's effective configuration.
func (m *Manager) Config() Config {
	return m.cfg
}

func (m *Manager) logf(format string, args ...any) {
	if m.cfg.OnLog != nil {
		m.cfg.OnLog(format, args...)
	}
}

func randomSID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m *Manager) resetSessionLocked(cid protocol.ChannelId) error {
	for id, p := range m.peers {
		p.zero()
		delete(m.peers, id)
	}
	clear(m.lastRehello)
	m.limiter.ResetPeers()
	m.p2pLimiter.ResetPeers()
	if m.ownKP != nil {
		m.ownKP.Zero()
		m.ownKP = nil
	}
	if m.ownGroupTX != nil {
		m.ownGroupTX.Zero()
		m.ownGroupTX = nil
	}

	kp, err := GenerateKeyPair()
	if err != nil {
		return err
	}
	gkRaw, err := RandomGroupKey()
	if err != nil {
		kp.Zero()
		return err
	}
	gk, err := NewGroupKeyState(1, gkRaw)
	clear(gkRaw[:])
	if err != nil {
		kp.Zero()
		return err
	}

	m.channelID = cid
	m.sid = randomSID()
	m.ownKP = kp
	m.ownEpoch = 1
	m.ownGroupTX = gk
	m.epochStartedAt = m.nowFn()
	m.ownVIP = DeriveInitialVIP(cid, m.host.OwnUID())
	return nil
}

func (m *Manager) clearAllLocked() {
	for id, p := range m.peers {
		p.zero()
		delete(m.peers, id)
	}
	clear(m.lastRehello)
	m.limiter.ResetPeers()
	m.p2pLimiter.ResetPeers()
	if m.ownKP != nil {
		m.ownKP.Zero()
		m.ownKP = nil
	}
	if m.ownGroupTX != nil {
		m.ownGroupTX.Zero()
		m.ownGroupTX = nil
	}
	m.channelID = 0
	m.sid = ""
	m.ownVIP = netip.Addr{}
	m.ownEpoch = 0
}

// Enable starts a new ephemeral VLAN session in the current channel and broadcasts hello.
func (m *Manager) Enable(ctx context.Context) error {
	if m.host == nil || m.dp == nil {
		return errors.New("vlan: host and dataplane are required")
	}
	cid := m.host.CurrentChannelID()
	if m.host.OwnClientID() == 0 || m.host.OwnUID() == "" || cid == 0 {
		return errors.New("vlan: client not connected or missing channel/UID")
	}

	m.mu.Lock()
	if err := m.resetSessionLocked(cid); err != nil {
		m.mu.Unlock()
		return err
	}
	hello := m.makeHelloLocked()
	m.enabled.Store(true)
	m.mu.Unlock()

	return m.sendControl(ctx, hello, protocol.PluginTargetModeCurrentChannel, nil)
}

// Disable broadcasts leave (best-effort) and immediately wipes all keys, whitelist, and buffers.
func (m *Manager) Disable(ctx context.Context) error {
	m.mu.Lock()
	wasEnabled := m.enabled.Swap(false)
	sid := m.sid
	onReset := m.lifecycle.OnSessionReset
	gh := m.snapshotGroupHooksLocked()
	m.clearAllLocked()
	m.mu.Unlock()
	if onReset != nil {
		onReset()
	}
	for _, h := range gh {
		if h.OnSessionReset != nil {
			h.OnSessionReset()
		}
	}

	if !wasEnabled || m.host == nil || sid == "" {
		return nil
	}
	leaveMsg := ControlMessage{Op: OpLeave, SID: sid, TS: m.nowFn().UnixMilli()}
	return m.sendControl(ctx, leaveMsg, protocol.PluginTargetModeCurrentChannel, nil)
}

// Enabled reports whether VLAN is currently active.
func (m *Manager) Enabled() bool {
	return m.enabled.Load()
}

// OnPeerLeft immediately wipes the peer's whitelist entry, keys, replay state, and fragment buffer.
func (m *Manager) OnPeerLeft(clientID protocol.ClientId) {
	var (
		onRemoved func(protocol.ClientId)
		gh        []GroupCryptoHooks
	)
	m.mu.Lock()
	delete(m.lastRehello, clientID)
	if p, ok := m.peers[clientID]; ok {
		p.zero()
		delete(m.peers, clientID)
		m.limiter.RemovePeer(clientID)
		m.p2pLimiter.RemovePeer(clientID)
		onRemoved = m.lifecycle.OnPeerRemoved
		gh = m.snapshotGroupHooksLocked()
	}
	m.mu.Unlock()
	if onRemoved != nil {
		onRemoved(clientID)
	}
	for _, h := range gh {
		if h.OnPeerLeft != nil {
			h.OnPeerLeft(clientID)
		}
	}
}

// OnOwnChannelChanged wipes all peer keys and re-initializes ephemeral session state for newCID.
// When still enabled and newCID != 0, it broadcasts a fresh hello on the new channel.
func (m *Manager) OnOwnChannelChanged(ctx context.Context, newCID protocol.ChannelId) error {
	m.mu.Lock()
	if !m.enabled.Load() {
		m.mu.Unlock()
		return nil
	}
	if newCID == 0 {
		onReset := m.lifecycle.OnSessionReset
		gh := m.snapshotGroupHooksLocked()
		m.clearAllLocked()
		m.mu.Unlock()
		if onReset != nil {
			onReset()
		}
		for _, h := range gh {
			if h.OnSessionReset != nil {
				h.OnSessionReset()
			}
		}
		return nil
	}
	if newCID == m.channelID {
		m.mu.Unlock()
		return nil
	}
	onReset := m.lifecycle.OnSessionReset
	gh := m.snapshotGroupHooksLocked()
	if err := m.resetSessionLocked(newCID); err != nil {
		m.enabled.Store(false)
		m.clearAllLocked()
		m.mu.Unlock()
		if onReset != nil {
			onReset()
		}
		for _, h := range gh {
			if h.OnSessionReset != nil {
				h.OnSessionReset()
			}
		}
		return err
	}
	hello := m.makeHelloLocked()
	m.mu.Unlock()
	if onReset != nil {
		onReset()
	}
	for _, h := range gh {
		if h.OnSessionReset != nil {
			h.OnSessionReset()
		}
	}

	return m.sendControl(ctx, hello, protocol.PluginTargetModeCurrentChannel, nil)
}

// OnDisconnected wipes all ephemeral state and disables active VLAN relay.
func (m *Manager) OnDisconnected() {
	m.mu.Lock()
	m.enabled.Store(false)
	onReset := m.lifecycle.OnSessionReset
	gh := m.snapshotGroupHooksLocked()
	m.clearAllLocked()
	m.mu.Unlock()
	if onReset != nil {
		onReset()
	}
	for _, h := range gh {
		if h.OnSessionReset != nil {
			h.OnSessionReset()
		}
	}
}

func (m *Manager) signControlLocked(msg *ControlMessage) {
	if msg == nil || m.host == nil {
		return
	}
	ih, ok := m.host.(IdentityHost)
	if !ok || ih.Identity() == nil {
		return
	}
	omega, sig, err := SignControlMessage(ih.Identity(), m.channelID, m.host.OwnUID(), *msg)
	if err != nil {
		m.logf("[vlan] control sign failed for op=%s: %v", msg.Op, err)
		return
	}
	msg.Omega = omega
	msg.Sig = sig
}

func (m *Manager) verifyControlLocked(invUID protocol.Uid, msg ControlMessage) bool {
	if msg.Omega == "" && msg.Sig == "" && !m.cfg.RequireIdentitySig {
		return true
	}
	if err := VerifyControlSignature(m.channelID, invUID, msg); err != nil {
		m.stats.SigErrors++
		m.stats.DroppedInvalidCtrl++
		m.logf("[vlan] rejected op=%s from uid=%s: %v", msg.Op, invUID, err)
		return false
	}
	return true
}

func (m *Manager) recordPeerCapLocked(p *peerState, cap *Capabilities) {
	if cap == nil {
		return
	}
	p.mtu = cap.MTU
	p.frag = cap.Frag
	p.jumbo = cap.Jumbo
	if p.jumbo != m.cfg.AllowJumbo && !p.jumboWarned {
		p.jumboWarned = true
		m.logf("[vlan] WARNING: peer %d jumbo mismatch (local=%v peer=%v); align -jumbo on both nodes", p.clientID, m.cfg.AllowJumbo, p.jumbo)
	}
}

func (m *Manager) makeHelloLocked() ControlMessage {
	pub := m.ownKP.PublicBytes()
	msg := ControlMessage{
		Op:    OpHello,
		SID:   m.sid,
		EPK:   EncodeKeyB64(pub[:]),
		VIP:   m.ownVIP.String(),
		Cap:   &Capabilities{MTU: m.cfg.MTU, Frag: m.cfg.AllowFrag, Jumbo: m.cfg.AllowJumbo},
		Codec: uint8(legalWhisperCodec(m.host.CurrentChannelCodec())),
		Epoch: m.ownEpoch,
		TS:    m.nowFn().UnixMilli(),
	}
	m.signControlLocked(&msg)
	return msg
}

func (m *Manager) sendControl(ctx context.Context, msg ControlMessage, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	if m.host == nil {
		return ErrDisabled
	}
	raw, err := EncodeControlMessage(msg)
	if err != nil {
		return err
	}
	if !m.limiter.AllowControl(m.nowFn()) {
		m.mu.Lock()
		m.stats.CtrlRateDrops++
		m.mu.Unlock()
		return ErrControlRateLimited
	}
	for attempt := 0; attempt < 3; attempt++ {
		err = m.host.SendPluginCmd(ctx, PluginName, raw, target, targetClientID)
		if err == nil {
			return nil
		}
		var tsErr *protocol.TS3Error
		if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrClientIsFlooding {
			m.mu.Lock()
			m.stats.CtrlFlood524++
			m.mu.Unlock()
			retry := 1500 * time.Millisecond
			if d, ok := tsErr.FloodRetryAfter(); ok && d > 0 {
				retry = d
			}
			if retry > 3*time.Second {
				retry = 3 * time.Second
			}
			if attempt < 2 {
				t := time.NewTimer(retry)
				select {
				case <-t.C:
				case <-ctx.Done():
					t.Stop()
					return ctx.Err()
				}
				continue
			}
		}
		return err
	}
	return err
}

// HandlePluginCommand processes an incoming notifyplugincmd with strict identity, self-loop, and channel checks.
func (m *Manager) HandlePluginCommand(ctx context.Context, in PluginCommandInput) {
	if !m.enabled.Load() || in.Name != PluginName {
		return
	}
	if in.InvokerID == nil || in.InvokerUID == nil || *in.InvokerID == 0 || *in.InvokerUID == "" {
		m.mu.Lock()
		m.stats.DroppedInvalidCtrl++
		m.mu.Unlock()
		return
	}
	invID := *in.InvokerID
	invUID := *in.InvokerUID

	// Mandatory self-loop guard (verified by Phase 0: CurrentChannel(0) always echoes to sender).
	if invID == m.host.OwnClientID() || invUID == m.host.OwnUID() {
		m.mu.Lock()
		m.stats.DroppedSelfLoop++
		m.mu.Unlock()
		return
	}

	// Cross-channel & UID spoofing guard against synchronized Book membership.
	bookUID, inChan := m.host.PeerInCurrentChannel(invID)
	if !inChan || bookUID != invUID {
		m.mu.Lock()
		m.stats.DroppedCrossChannel++
		m.mu.Unlock()
		return
	}

	msg, err := DecodeControlMessage(in.Data)
	if err != nil {
		m.mu.Lock()
		m.stats.DroppedInvalidCtrl++
		m.mu.Unlock()
		return
	}

	now := in.ReceivedAt
	if now.IsZero() {
		now = m.nowFn()
	}

	var (
		replies    []func()
		vipChanged bool
		newOwnVIP  netip.Addr
		leftID     protocol.ClientId
		ghLeft     []GroupCryptoHooks
	)
	m.mu.Lock()
	if !m.enabled.Load() || m.ownKP == nil || m.ownGroupTX == nil {
		m.mu.Unlock()
		return
	}
	prevVIP := m.ownVIP
	switch msg.Op {
	case OpHello:
		replies = m.handleHelloLocked(ctx, invID, invUID, msg, now)
	case OpHelloAck:
		replies = m.handleHelloAckLocked(ctx, invID, invUID, msg, now)
	case OpIPConflict:
		m.handleIPConflictLocked(invID, invUID, msg)
	case OpRekey:
		replies = m.handleRekeyLocked(ctx, invID, invUID, msg, now)
	case OpLeave:
		if p, ok := m.peers[invID]; ok && (msg.SID == "" || msg.SID == p.sid) {
			p.zero()
			delete(m.peers, invID)
			m.limiter.RemovePeer(invID)
			m.p2pLimiter.RemovePeer(invID)
			leftID = invID
			ghLeft = m.snapshotGroupHooksLocked()
		}
	case OpPing:
		// Control-plane keepalive; refresh lastSeen if established, otherwise trigger
		// a rate-limited unicast OpHello to recover from one-sided eviction.
		if p, ok := m.peers[invID]; ok && p.curPair != nil {
			if now.After(p.lastSeen) {
				p.lastSeen = now
			}
		} else {
			if p != nil && now.After(p.lastSeen) {
				p.lastSeen = now
			}
			if hello, ok := m.prepareRehelloLocked(invID, now); ok {
				targetID := invID
				replies = append(replies, func() {
					_ = m.sendControl(ctx, hello, protocol.PluginTargetModeClient, &targetID)
				})
			}
		}
	default:
		m.stats.DroppedInvalidCtrl++
	}
	if m.ownVIP != prevVIP && m.ownVIP.IsValid() {
		vipChanged = true
		newOwnVIP = m.ownVIP
	}
	onVIPChanged := m.cfg.OnOwnVIPChanged
	m.mu.Unlock()

	if leftID != 0 {
		for _, h := range ghLeft {
			if h.OnPeerLeft != nil {
				h.OnPeerLeft(leftID)
			}
		}
	}
	if vipChanged && onVIPChanged != nil {
		onVIPChanged(newOwnVIP)
	}
	for _, fn := range replies {
		fn()
	}
}

func (m *Manager) getOrCreatePeerLocked(invID protocol.ClientId, invUID protocol.Uid, now time.Time) (*peerState, bool) {
	if p, ok := m.peers[invID]; ok {
		if p.uid != invUID {
			p.zero()
			delete(m.peers, invID)
			m.limiter.RemovePeer(invID)
		} else {
			p.lastSeen = now
			return p, true
		}
	}
	if len(m.peers) >= m.cfg.MaxNodes-1 {
		m.stats.DroppedNodeLimit++
		m.logf("[vlan] rejected peer %d: maxNodes=%d reached", invID, m.cfg.MaxNodes)
		return nil, false
	}
	p := &peerState{
		clientID:    invID,
		uid:         invUID,
		lastSeen:    now,
		reassembler: NewReassembler(m.cfg.ReassemblyTimeout, MaxInFlightPerPeer),
	}
	m.peers[invID] = p
	return p, true
}

func (m *Manager) installPairEpochLocked(p *peerState, pub []byte, epoch uint32, now time.Time) error {
	if epoch == 0 {
		epoch = 1
	}
	if p.curPair != nil && p.curPair.Epoch == epoch && pubMatches(p.pubKey, pub) {
		return nil
	}
	pk, err := DerivePairKeys(m.ownKP, pub, m.channelID, epoch, m.host.OwnUID(), p.uid)
	if err != nil {
		return err
	}
	if p.curPair != nil {
		if p.prevPair != nil {
			p.prevPair.Zero()
		}
		p.prevPair = p.curPair
		p.prevPairUntil = now.Add(m.cfg.EpochGrace)
	}
	p.curPair = pk
	copy(p.pubKey[:], pub)
	return nil
}

func pubMatches(a [PublicKeySize]byte, b []byte) bool {
	if len(b) != PublicKeySize {
		return false
	}
	for i := 0; i < PublicKeySize; i++ {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (m *Manager) installGroupRXLocked(p *peerState, envB64 string, epoch uint32, now time.Time) error {
	if envB64 == "" || p.curPair == nil {
		return nil
	}
	envBytes, err := DecodeKeyB64(envB64)
	if err != nil {
		return err
	}
	// Try current pair key first, then previous pair within grace window if needed.
	pairForEnv := p.curPair
	if pairForEnv.Epoch != epoch {
		if p.prevPair != nil && !now.After(p.prevPairUntil) && p.prevPair.Epoch == epoch {
			pairForEnv = p.prevPair
		} else {
			return ErrDecryptFailed
		}
	}
	rawGK, err := OpenGroupKey(pairForEnv, envBytes, m.channelID, p.uid, m.host.OwnUID())
	if err != nil {
		return err
	}
	defer clear(rawGK[:])
	gs, err := NewGroupKeyState(epoch, rawGK)
	if err != nil {
		return err
	}
	if p.curGroupRX != nil && p.curGroupRX.Epoch != epoch {
		if p.prevGroupRX != nil {
			p.prevGroupRX.Zero()
		}
		p.prevGroupRX = p.curGroupRX
		p.prevGroupRXUntil = now.Add(m.cfg.EpochGrace)
	} else if p.curGroupRX != nil {
		p.curGroupRX.Zero()
	}
	p.curGroupRX = gs
	return nil
}

func (m *Manager) arbitrateVIPLocked(peer *peerState, peerVIP netip.Addr) *ControlMessage {
	if !peerVIP.IsValid() || !peerVIP.Is4() {
		return nil
	}
	peer.vip = peerVIP
	if m.ownVIP != peerVIP {
		return nil
	}
	// Lexicographically lower UID keeps the disputed IP; loser picks the next free host.
	if CompareUIDPriority(m.host.OwnUID(), peer.uid) < 0 {
		return nil
	}
	oldVIP := m.ownVIP
	m.ownVIP = m.pickFreeVIPLocked(oldVIP)
	conflict := ControlMessage{
		Op:     OpIPConflict,
		SID:    m.sid,
		VIP:    oldVIP.String(),
		Prio:   string(peer.uid),
		NewVIP: m.ownVIP.String(),
		TS:     m.nowFn().UnixMilli(),
	}
	return &conflict
}

func (m *Manager) pickFreeVIPLocked(start netip.Addr) netip.Addr {
	used := make(map[netip.Addr]struct{}, len(m.peers))
	for _, p := range m.peers {
		if p.vip.IsValid() {
			used[p.vip] = struct{}{}
		}
	}
	cand := NextVIP(start)
	for i := 0; i < 253; i++ {
		if _, taken := used[cand]; !taken {
			return cand
		}
		cand = NextVIP(cand)
	}
	return cand
}

func (m *Manager) buildSealedGroupEnvLocked(p *peerState) (string, error) {
	if p.curPair == nil || m.ownGroupTX == nil {
		return "", errors.New("vlan: keys not initialized")
	}
	p.wrapSeq++
	env, err := SealGroupKey(p.curPair, m.ownGroupTX.raw, m.channelID, m.host.OwnUID(), p.uid, p.wrapSeq)
	if err != nil {
		return "", err
	}
	return EncodeKeyB64(env), nil
}

func (m *Manager) handleHelloLocked(ctx context.Context, invID protocol.ClientId, invUID protocol.Uid, msg ControlMessage, now time.Time) []func() {
	if !m.verifyControlLocked(invUID, msg) {
		return nil
	}
	pub, err := DecodeKeyB64(msg.EPK)
	if err != nil || len(pub) != PublicKeySize {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	peerVIP, err := netip.ParseAddr(msg.VIP)
	if err != nil || !peerVIP.Is4() {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	p, ok := m.getOrCreatePeerLocked(invID, invUID, now)
	if !ok {
		return nil
	}
	p.sid = msg.SID
	m.recordPeerCapLocked(p, msg.Cap)
	epoch := msg.Epoch
	if epoch == 0 {
		epoch = 1
	}
	if err := m.installPairEpochLocked(p, pub, epoch, now); err != nil {
		m.stats.DroppedInvalidCtrl++
		return nil
	}

	var replies []func()
	if conflict := m.arbitrateVIPLocked(p, peerVIP); conflict != nil {
		cMsg := *conflict
		replies = append(replies, func() {
			_ = m.sendControl(ctx, cMsg, protocol.PluginTargetModeCurrentChannel, nil)
		})
	}

	// Seal own group key for peer under the derived pairwise key.
	// When m.ownEpoch != p.curPair.Epoch, send using p.curPair.Epoch so the envelope epoch matches PairKeys.
	gkEnv, err := m.buildSealedGroupEnvLocked(p)
	if err != nil {
		return replies
	}
	p.sentGroupEpoch = p.curPair.Epoch
	delete(m.lastRehello, invID)
	ownPub := m.ownKP.PublicBytes()
	ack := ControlMessage{
		Op:    OpHelloAck,
		SID:   m.sid,
		EPK:   EncodeKeyB64(ownPub[:]),
		VIP:   m.ownVIP.String(),
		Cap:   &Capabilities{MTU: m.cfg.MTU, Frag: m.cfg.AllowFrag, Jumbo: m.cfg.AllowJumbo},
		Codec: uint8(legalWhisperCodec(m.host.CurrentChannelCodec())),
		Epoch: p.curPair.Epoch,
		GKEnv: gkEnv,
		TS:    now.UnixMilli(),
	}
	m.signControlLocked(&ack)
	targetID := invID
	targetUID := invUID
	onReady := m.lifecycle.OnPeerReady
	ghReady := m.snapshotGroupHooksLocked()
	replies = append(replies, func() {
		_ = m.sendControl(ctx, ack, protocol.PluginTargetModeClient, &targetID)
		if onReady != nil {
			onReady(targetID)
		}
		for _, h := range ghReady {
			if h.OnPeerReady != nil {
				h.OnPeerReady(targetID, targetUID)
			}
		}
	})
	return replies
}

func (m *Manager) handleHelloAckLocked(ctx context.Context, invID protocol.ClientId, invUID protocol.Uid, msg ControlMessage, now time.Time) []func() {
	if !m.verifyControlLocked(invUID, msg) {
		return nil
	}
	pub, err := DecodeKeyB64(msg.EPK)
	if err != nil || len(pub) != PublicKeySize {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	peerVIP, err := netip.ParseAddr(msg.VIP)
	if err != nil || !peerVIP.Is4() {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	p, ok := m.getOrCreatePeerLocked(invID, invUID, now)
	if !ok {
		return nil
	}
	if msg.SID != "" {
		p.sid = msg.SID
	}
	m.recordPeerCapLocked(p, msg.Cap)
	epoch := msg.Epoch
	if epoch == 0 {
		epoch = 1
	}
	// Reject stale epochs below current established epoch.
	if p.curPair != nil && epoch < p.curPair.Epoch {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	if err := m.installPairEpochLocked(p, pub, epoch, now); err != nil {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	if err := m.installGroupRXLocked(p, msg.GKEnv, epoch, now); err != nil {
		m.stats.DecryptErrors++
		if p.curGroupRX == nil && p.prevPair == nil {
			p.zero()
			delete(m.peers, invID)
		}
		return nil
	}
	delete(m.lastRehello, invID)

	var replies []func()
	if conflict := m.arbitrateVIPLocked(p, peerVIP); conflict != nil {
		cMsg := *conflict
		replies = append(replies, func() {
			_ = m.sendControl(ctx, cMsg, protocol.PluginTargetModeCurrentChannel, nil)
		})
	}
	// Reply with our own sealed group key once if not yet sent for this epoch (no ping-pong loop).
	if p.sentGroupEpoch < p.curPair.Epoch {
		if gkEnv, err := m.buildSealedGroupEnvLocked(p); err == nil {
			p.sentGroupEpoch = p.curPair.Epoch
			ownPub := m.ownKP.PublicBytes()
			ack := ControlMessage{
				Op:    OpHelloAck,
				SID:   m.sid,
				EPK:   EncodeKeyB64(ownPub[:]),
				VIP:   m.ownVIP.String(),
				Cap:   &Capabilities{MTU: m.cfg.MTU, Frag: m.cfg.AllowFrag, Jumbo: m.cfg.AllowJumbo},
				Codec: uint8(legalWhisperCodec(m.host.CurrentChannelCodec())),
				Epoch: p.curPair.Epoch,
				GKEnv: gkEnv,
				TS:    now.UnixMilli(),
			}
			m.signControlLocked(&ack)
			targetID := invID
			targetUID := invUID
			onReady := m.lifecycle.OnPeerReady
			ghReady := m.snapshotGroupHooksLocked()
			replies = append(replies, func() {
				_ = m.sendControl(ctx, ack, protocol.PluginTargetModeClient, &targetID)
				if onReady != nil {
					onReady(targetID)
				}
				for _, h := range ghReady {
					if h.OnPeerReady != nil {
						h.OnPeerReady(targetID, targetUID)
					}
				}
			})
		}
	} else {
		targetID := invID
		targetUID := invUID
		onReady := m.lifecycle.OnPeerReady
		ghReady := m.snapshotGroupHooksLocked()
		if onReady != nil || len(ghReady) > 0 {
			replies = append(replies, func() {
				if onReady != nil {
					onReady(targetID)
				}
				for _, h := range ghReady {
					if h.OnPeerReady != nil {
						h.OnPeerReady(targetID, targetUID)
					}
				}
			})
		}
	}
	return replies
}

func (m *Manager) handleIPConflictLocked(invID protocol.ClientId, invUID protocol.Uid, msg ControlMessage) {
	p, ok := m.peers[invID]
	if !ok || p.uid != invUID {
		return
	}
	if newVIP, err := netip.ParseAddr(msg.NewVIP); err == nil && newVIP.Is4() {
		p.vip = newVIP
	}
	if disputed, err := netip.ParseAddr(msg.VIP); err == nil && disputed == m.ownVIP {
		if CompareUIDPriority(m.host.OwnUID(), invUID) > 0 {
			m.ownVIP = m.pickFreeVIPLocked(m.ownVIP)
		}
	}
}

func (m *Manager) handleRekeyLocked(ctx context.Context, invID protocol.ClientId, invUID protocol.Uid, msg ControlMessage, now time.Time) []func() {
	if !m.verifyControlLocked(invUID, msg) {
		return nil
	}
	p, ok := m.peers[invID]
	if !ok || p.uid != invUID || p.curPair == nil {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	if msg.Epoch == 0 || msg.Epoch < p.curPair.Epoch || (msg.Epoch == p.curPair.Epoch && p.curGroupRX != nil && p.curGroupRX.Epoch == msg.Epoch) {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	pub, err := DecodeKeyB64(msg.EPK)
	if err != nil || len(pub) != PublicKeySize {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	if err := m.installPairEpochLocked(p, pub, msg.Epoch, now); err != nil {
		m.stats.DroppedInvalidCtrl++
		return nil
	}
	if err := m.installGroupRXLocked(p, msg.GKEnv, msg.Epoch, now); err != nil {
		m.stats.DecryptErrors++
		return nil
	}

	// Keep our own group key synced to the new epoch once if we haven't sent it yet.
	if p.sentGroupEpoch >= msg.Epoch {
		return nil
	}
	gkEnv, err := m.buildSealedGroupEnvLocked(p)
	if err != nil {
		return nil
	}
	p.sentGroupEpoch = msg.Epoch
	ownPub := m.ownKP.PublicBytes()
	reply := ControlMessage{
		Op:    OpRekey,
		SID:   m.sid,
		EPK:   EncodeKeyB64(ownPub[:]),
		Epoch: msg.Epoch,
		GKEnv: gkEnv,
		TS:    now.UnixMilli(),
	}
	m.signControlLocked(&reply)
	targetID := invID
	return []func(){
		func() {
			_ = m.sendControl(ctx, reply, protocol.PluginTargetModeClient, &targetID)
		},
	}
}

// RekeyAll rotates to the next epoch, preserves previous RX keys for EpochGrace, and notifies all peers.
func (m *Manager) RekeyAll(ctx context.Context) error {
	type sendJob struct {
		target protocol.ClientId
		msg    ControlMessage
	}

	m.mu.Lock()
	if !m.enabled.Load() || m.ownKP == nil {
		m.mu.Unlock()
		return ErrDisabled
	}
	now := m.nowFn()
	nextEpoch := m.ownEpoch + 1
	gkRaw, err := RandomGroupKey()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	newGK, err := NewGroupKeyState(nextEpoch, gkRaw)
	clear(gkRaw[:])
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if m.ownGroupTX != nil {
		m.ownGroupTX.Zero()
	}
	m.ownEpoch = nextEpoch
	m.ownGroupTX = newGK
	m.epochStartedAt = now
	m.stats.RekeyCount++

	ownPub := m.ownKP.PublicBytes()
	ownPubB64 := EncodeKeyB64(ownPub[:])

	var jobs []sendJob
	for id, p := range m.peers {
		if p.curPair == nil {
			continue
		}
		if err := m.installPairEpochLocked(p, p.pubKey[:], nextEpoch, now); err != nil {
			continue
		}
		gkEnv, err := m.buildSealedGroupEnvLocked(p)
		if err != nil {
			continue
		}
		p.sentGroupEpoch = nextEpoch
		msg := ControlMessage{
			Op:    OpRekey,
			SID:   m.sid,
			EPK:   ownPubB64,
			Epoch: nextEpoch,
			GKEnv: gkEnv,
			TS:    now.UnixMilli(),
		}
		m.signControlLocked(&msg)
		jobs = append(jobs, sendJob{
			target: id,
			msg:    msg,
		})
	}
	ghRekey := m.snapshotGroupHooksLocked()
	m.mu.Unlock()

	for _, h := range ghRekey {
		if h.OnRekey != nil {
			h.OnRekey(nextEpoch)
		}
	}

	var firstErr error
	for _, j := range jobs {
		tgt := j.target
		if err := m.sendControl(ctx, j.msg, protocol.PluginTargetModeClient, &tgt); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// NeedsRekey reports whether time-based or sequence-based rotation threshold has been reached.
func (m *Manager) NeedsRekey() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.needsRekeyLocked(m.nowFn())
}

func (m *Manager) needsRekeyLocked(now time.Time) bool {
	if !m.enabled.Load() {
		return false
	}
	if !m.epochStartedAt.IsZero() && now.Sub(m.epochStartedAt) >= m.cfg.RekeyInterval {
		return true
	}
	if m.ownGroupTX != nil && m.ownGroupTX.txSeq >= RekeySeqThreshold {
		return true
	}
	for _, p := range m.peers {
		if p.curPair != nil && p.curPair.txReplay >= RekeySeqThreshold {
			return true
		}
	}
	return false
}

// Maintain performs periodic housekeeping: evicts stale/ghost peers past PeerTimeout,
// sends low-frequency OpPing keepalives every KeepaliveInterval, and rotates keys via
// RekeyAll when NeedsRekey triggers.
func (m *Manager) Maintain(ctx context.Context) error {
	if !m.enabled.Load() {
		return nil
	}
	type pingJob struct {
		target protocol.ClientId
		sentAt time.Time
		msg    ControlMessage
	}

	var (
		expired   []protocol.ClientId
		pings     []pingJob
		needRekey bool
		onExpired func(protocol.ClientId)
	)
	retryBackoff := m.pingRetryBackoff()
	m.mu.Lock()
	if !m.enabled.Load() {
		m.mu.Unlock()
		return nil
	}
	now := m.nowFn()
	onExpired = m.cfg.OnPeerExpired
	for id, p := range m.peers {
		m.pruneExpiredGraceLocked(p, now)
		if m.cfg.PeerTimeout > 0 && !p.lastSeen.IsZero() && now.Sub(p.lastSeen) >= m.cfg.PeerTimeout {
			p.zero()
			delete(m.peers, id)
			m.limiter.RemovePeer(id)
			m.p2pLimiter.RemovePeer(id)
			m.stats.ExpiredPeers++
			expired = append(expired, id)
			m.logf("[vlan] evicted stale peer %d (lastSeen=%s)", id, now.Sub(p.lastSeen).Round(time.Second))
			continue
		}
		if p.curPair != nil && m.cfg.KeepaliveInterval > 0 && (p.nextPingAt.IsZero() || !now.Before(p.nextPingAt)) {
			// Reserve a short retry window while in flight; only advance lastPingSent on success.
			p.nextPingAt = now.Add(retryBackoff)
			m.pingSeq++
			pings = append(pings, pingJob{
				target: id,
				sentAt: now,
				msg: ControlMessage{
					Op:  OpPing,
					SID: m.sid,
					Seq: uint64(m.pingSeq),
					T0:  now.UnixMilli(),
					TS:  now.UnixMilli(),
				},
			})
		}
	}
	needRekey = m.needsRekeyLocked(now)
	onRemoved := m.lifecycle.OnPeerRemoved
	ghExp := m.snapshotGroupHooksLocked()
	m.mu.Unlock()

	if onRemoved != nil {
		for _, id := range expired {
			onRemoved(id)
		}
	}
	if len(ghExp) > 0 {
		for _, id := range expired {
			for _, h := range ghExp {
				if h.OnPeerLeft != nil {
					h.OnPeerLeft(id)
				}
			}
		}
	}
	if onExpired != nil {
		for _, id := range expired {
			onExpired(id)
		}
	}

	var firstErr error
	for _, j := range pings {
		tgt := j.target
		if err := m.sendControl(ctx, j.msg, protocol.PluginTargetModeClient, &tgt); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		m.mu.Lock()
		m.stats.KeepalivesSent++
		if p, ok := m.peers[tgt]; ok && p.curPair != nil && !j.sentAt.Before(p.lastPingSent) {
			p.lastPingSent = j.sentAt
			next := j.sentAt.Add(m.cfg.KeepaliveInterval)
			if next.After(p.nextPingAt) {
				p.nextPingAt = next
			}
		}
		m.mu.Unlock()
	}
	if needRekey {
		if err := m.RekeyAll(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// IsWhitelistedWhisper reports whether an S2C VoiceWhisper payload belongs to an active whitelisted VLAN peer.
// Safe for transport stats classification (zero allocation).
func (m *Manager) IsWhitelistedWhisper(s2cPayload []byte) bool {
	if !m.enabled.Load() {
		return false
	}
	if len(s2cPayload) < vproto.S2CVoiceHeaderSize+MinFrameSize {
		return false
	}
	data := s2cPayload[vproto.S2CVoiceHeaderSize:]
	if !IsWVL1Data(data) {
		return false
	}
	fromID := protocol.ClientId(binary.BigEndian.Uint16(s2cPayload[2:4]))
	m.mu.Lock()
	_, ok := m.peers[fromID]
	m.mu.Unlock()
	return ok
}

// TryConsumeWhisper inspects an S2C VoiceWhisper payload before voice.Engine touches it.
// Returns true when the packet is consumed (valid WVL1 or malformed/spoofed WVL1 from a whitelisted peer).
// Non-WVL1 or non-whitelisted packets return false untouched.
func (m *Manager) TryConsumeWhisper(s2cPayload []byte, receivedAt time.Time) bool {
	if !m.enabled.Load() {
		return false
	}
	if len(s2cPayload) < vproto.S2CVoiceHeaderSize+MinFrameSize {
		return false
	}
	data := s2cPayload[vproto.S2CVoiceHeaderSize:]
	if !IsWVL1Data(data) {
		return false
	}
	fromID := protocol.ClientId(binary.BigEndian.Uint16(s2cPayload[2:4]))
	return m.ConsumeFrame(fromID, data, receivedAt)
}

// ConsumeFrame decrypts and dispatches a raw WVL1 frame from an authenticated whitelisted peer.
// Shared between VoiceWhisper(NP=0) and direct P2P UDP sockets.
func (m *Manager) ConsumeFrame(fromID protocol.ClientId, data []byte, receivedAt time.Time) bool {
	if !m.enabled.Load() || len(data) < MinFrameSize || !IsWVL1Data(data) {
		return false
	}
	if receivedAt.IsZero() {
		receivedAt = m.nowFn()
	}

	var (
		delivered      bool
		deliverType    PayloadType
		deliverPayload []byte
		deliverVIP     netip.Addr
		replyPing      bool
		pingCopy       []byte
		gotPong        bool
		pongSeq        uint32
		pongRTT        time.Duration
	)

	m.mu.Lock()
	p, ok := m.peers[fromID]
	if !ok {
		m.mu.Unlock()
		return false
	}
	m.pruneExpiredGraceLocked(p, receivedAt)

	hdr, ok := ParseFrameHeader(data)
	if !ok {
		m.stats.MalformedFrames++
		m.mu.Unlock()
		return true
	}

	var (
		aead    cipher.AEAD
		purpose byte
		epoch   uint32
		replay  *ReplayWindow
	)
	if hdr.IsGroup {
		if p.curGroupRX != nil && uint8(p.curGroupRX.Epoch&0xFF) == hdr.KeyID {
			aead, purpose, epoch, replay = p.curGroupRX.AEAD, noncePurposeGroup, p.curGroupRX.Epoch, &p.curGroupRX.Replay
		} else if p.prevGroupRX != nil && !receivedAt.After(p.prevGroupRXUntil) && uint8(p.prevGroupRX.Epoch&0xFF) == hdr.KeyID {
			aead, purpose, epoch, replay = p.prevGroupRX.AEAD, noncePurposeGroup, p.prevGroupRX.Epoch, &p.prevGroupRX.Replay
		}
	} else {
		if p.curPair != nil && uint8(p.curPair.Epoch&0xFF) == hdr.KeyID {
			aead, purpose, epoch, replay = p.curPair.RX, p.curPair.RXPurpose, p.curPair.Epoch, &p.curPair.RXReplay
		} else if p.prevPair != nil && !receivedAt.After(p.prevPairUntil) && uint8(p.prevPair.Epoch&0xFF) == hdr.KeyID {
			aead, purpose, epoch, replay = p.prevPair.RX, p.prevPair.RXPurpose, p.prevPair.Epoch, &p.prevPair.RXReplay
		}
	}
	if aead == nil {
		m.stats.DecryptErrors++
		m.mu.Unlock()
		return true
	}

	// Fast replay pre-check before spending AES-GCM cycles.
	if !replay.Check(hdr.Seq) {
		m.stats.ReplayDrops++
		m.mu.Unlock()
		return true
	}

	var nonce [GCMNonceSize]byte
	buildGCMNonce(&nonce, purpose, epoch, hdr.Seq)
	var ptBuf [MaxDirectWhisperDataM1]byte
	ptDst := ptBuf[:0]
	if len(data)-FrameHeaderSize > len(ptBuf) {
		ptDst = nil
	}
	pt, err := aead.Open(ptDst, nonce[:], data[FrameHeaderSize:], data[:FrameHeaderSize])
	if err != nil {
		m.stats.DecryptErrors++
		m.mu.Unlock()
		return true
	}

	// Commit replay state only AFTER AEAD authentication succeeds.
	if !replay.Commit(hdr.Seq) {
		m.stats.ReplayDrops++
		m.mu.Unlock()
		return true
	}

	p.lastSeen = receivedAt
	m.stats.RXPackets++
	m.stats.RXBytes += uint64(len(data))

	var finalPayload []byte
	finalType := hdr.Type
	if hdr.IsFrag {
		reasm, rt, done := p.reassembler.Add(hdr.Type, pt, receivedAt)
		if !done {
			m.mu.Unlock()
			return true
		}
		finalPayload = reasm
		finalType = rt
	} else {
		finalPayload = append([]byte(nil), pt...)
	}

	deliverVIP = p.vip
	switch finalType {
	case PayloadDataPing:
		replyPing = true
		pingCopy = finalPayload
	case PayloadDataPong:
		if len(finalPayload) >= 12 {
			pongSeq = binary.BigEndian.Uint32(finalPayload[0:4])
			sentNano := int64(binary.BigEndian.Uint64(finalPayload[4:12]))
			if sentNano > 0 {
				pongRTT = receivedAt.Sub(time.Unix(0, sentNano))
				if pongRTT < 0 {
					pongRTT = 0
				}
			}
			gotPong = true
		}
	default:
		delivered = true
		deliverType = finalType
		deliverPayload = finalPayload
	}
	onPayload := m.onPayload
	onPong := m.onDataPong
	var extraPongs []func(from protocol.ClientId, seq uint32, rtt time.Duration)
	if gotPong && len(m.pongHooks) > 0 {
		extraPongs = make([]func(from protocol.ClientId, seq uint32, rtt time.Duration), 0, len(m.pongHooks))
		for _, fn := range m.pongHooks {
			extraPongs = append(extraPongs, fn)
		}
	}
	m.mu.Unlock()

	if replyPing {
		_ = m.SendUnicast(fromID, PayloadDataPong, pingCopy)
	}
	if gotPong {
		if onPong != nil {
			onPong(fromID, pongSeq, pongRTT)
		}
		for _, fn := range extraPongs {
			fn(fromID, pongSeq, pongRTT)
		}
	}
	if delivered && onPayload != nil {
		onPayload(fromID, deliverVIP, deliverType, deliverPayload)
	}
	return true
}

func (m *Manager) pruneExpiredGraceLocked(p *peerState, now time.Time) {
	if p.prevPair != nil && now.After(p.prevPairUntil) {
		p.prevPair.Zero()
		p.prevPair = nil
	}
	if p.prevGroupRX != nil && now.After(p.prevGroupRXUntil) {
		p.prevGroupRX.Zero()
		p.prevGroupRX = nil
	}
}

// SendUnicast encrypts and sends payload to a single whitelisted peer, fragmenting if needed.
func (m *Manager) SendUnicast(target protocol.ClientId, pType PayloadType, payload []byte) error {
	if !m.enabled.Load() {
		return ErrDisabled
	}
	targets := []protocol.ClientId{target}
	direct := m.isDirectTargets(targets)
	if !direct && m.cfg.YieldToVoice && m.host != nil && m.host.IsLocalSpeaking() && pType != PayloadDataPong {
		m.mu.Lock()
		m.stats.DroppedVoiceYield++
		m.mu.Unlock()
		return ErrVoiceYield
	}

	dp := m.getDataPlane()
	maxData := dp.MaxPayload(targets)
	maxUnfrag := maxData - FrameHeaderSize - GCMTagSize
	if maxUnfrag <= 0 {
		return ErrPayloadTooLarge
	}

	var chunks [][]byte
	isFrag := len(payload) > maxUnfrag
	if isFrag {
		if !m.cfg.AllowFrag {
			return fmt.Errorf("%w: %dB > max unfragmented %dB", ErrPayloadTooLarge, len(payload), maxUnfrag)
		}
		m.mu.Lock()
		m.msgIDSeq++
		msgID := m.msgIDSeq
		m.mu.Unlock()
		var err error
		chunks, err = FragmentPayload(msgID, payload, maxUnfrag-FragHeaderSize)
		if err != nil {
			return err
		}
	} else {
		chunks = [][]byte{payload}
	}

	now := m.nowFn()
	totalWireBytes := 0
	for _, chunk := range chunks {
		totalWireBytes += len(chunk) + FrameHeaderSize + GCMTagSize
	}
	lim := m.limiter
	if direct {
		lim = m.p2pLimiter
	}
	if !lim.AllowDataBatch(targets, len(chunks), totalWireBytes, now) {
		m.mu.Lock()
		m.stats.DroppedRateLimit++
		m.mu.Unlock()
		return ErrRateLimited
	}

	var frameBuf [MaxDirectWhisperDataM1]byte
	for _, chunk := range chunks {
		m.mu.Lock()
		p, ok := m.peers[target]
		if !ok || p.curPair == nil {
			m.mu.Unlock()
			return ErrPeerNotFound
		}
		seq, err := p.curPair.NextTXSeq()
		if err != nil {
			m.mu.Unlock()
			return err
		}
		hdr := FrameHeader{
			Version: FrameVersion,
			Type:    pType,
			IsFrag:  isFrag,
			IsGroup: false,
			KeyID:   uint8(p.curPair.Epoch & 0xFF),
			Seq:     seq,
		}
		var nonce [GCMNonceSize]byte
		buildGCMNonce(&nonce, p.curPair.TXPurpose, p.curPair.Epoch, seq)
		hdrBytes := hdr.MarshalTo(frameBuf[:FrameHeaderSize])
		dst := hdrBytes
		if FrameHeaderSize+len(chunk)+GCMTagSize > cap(frameBuf) {
			dst = make([]byte, FrameHeaderSize, FrameHeaderSize+len(chunk)+GCMTagSize)
			copy(dst, hdrBytes)
		}
		sealed := p.curPair.TX.Seal(dst, nonce[:], chunk, hdrBytes)
		m.mu.Unlock()

		if err := dp.Send(targets, sealed); err != nil {
			return err
		}
		m.mu.Lock()
		m.stats.TXPackets++
		m.stats.TXBytes += uint64(len(sealed))
		m.mu.Unlock()
	}
	return nil
}

// SendBroadcast encrypts payload once using ownGroupTX and transmits to all established peers in one Whisper(NP=0).
func (m *Manager) SendBroadcast(pType PayloadType, payload []byte) error {
	if !m.enabled.Load() {
		return ErrDisabled
	}

	m.mu.Lock()
	targets := make([]protocol.ClientId, 0, len(m.peers))
	for id, p := range m.peers {
		if p.curPair != nil {
			targets = append(targets, id)
		}
	}
	m.mu.Unlock()
	if len(targets) == 0 {
		return nil
	}
	return m.sendGroupToTargets(targets, pType, payload)
}

// SendToTargets encrypts payload once using ownGroupTX and transmits strictly to the subset of
// targets present in the current-channel established whitelist. Returns nil when no valid targets remain.
func (m *Manager) SendToTargets(targets []protocol.ClientId, pType PayloadType, payload []byte) error {
	if !m.enabled.Load() {
		return ErrDisabled
	}
	valid := m.filterEstablishedTargets(targets)
	if len(valid) == 0 {
		return nil
	}
	return m.sendGroupToTargets(valid, pType, payload)
}

func (m *Manager) sendGroupToTargets(targets []protocol.ClientId, pType PayloadType, payload []byte) error {
	direct := m.isDirectTargets(targets)
	if !direct && m.cfg.YieldToVoice && m.host != nil && m.host.IsLocalSpeaking() {
		m.mu.Lock()
		m.stats.DroppedVoiceYield++
		m.mu.Unlock()
		return ErrVoiceYield
	}

	dp := m.getDataPlane()
	maxData := dp.MaxPayload(targets)
	maxUnfrag := maxData - FrameHeaderSize - GCMTagSize
	if maxUnfrag <= 0 {
		return ErrPayloadTooLarge
	}

	var chunks [][]byte
	isFrag := len(payload) > maxUnfrag
	if isFrag {
		if !m.cfg.AllowFrag {
			return fmt.Errorf("%w: %dB > max unfragmented %dB", ErrPayloadTooLarge, len(payload), maxUnfrag)
		}
		m.mu.Lock()
		m.msgIDSeq++
		msgID := m.msgIDSeq
		m.mu.Unlock()
		var err error
		chunks, err = FragmentPayload(msgID, payload, maxUnfrag-FragHeaderSize)
		if err != nil {
			return err
		}
	} else {
		chunks = [][]byte{payload}
	}

	now := m.nowFn()
	totalWireBytes := 0
	for _, chunk := range chunks {
		totalWireBytes += len(chunk) + FrameHeaderSize + GCMTagSize
	}
	lim := m.limiter
	if direct {
		lim = m.p2pLimiter
	}
	if !lim.AllowDataBatch(targets, len(chunks), totalWireBytes, now) {
		m.mu.Lock()
		m.stats.DroppedRateLimit++
		m.mu.Unlock()
		return ErrRateLimited
	}

	var frameBuf [MaxDirectWhisperDataM1]byte
	for _, chunk := range chunks {
		m.mu.Lock()
		if m.ownGroupTX == nil {
			m.mu.Unlock()
			return ErrDisabled
		}
		seq, err := m.ownGroupTX.NextTXSeq()
		if err != nil {
			m.mu.Unlock()
			return err
		}
		hdr := FrameHeader{
			Version: FrameVersion,
			Type:    pType,
			IsFrag:  isFrag,
			IsGroup: true,
			KeyID:   uint8(m.ownGroupTX.Epoch & 0xFF),
			Seq:     seq,
		}
		var nonce [GCMNonceSize]byte
		buildGCMNonce(&nonce, noncePurposeGroup, m.ownGroupTX.Epoch, seq)
		hdrBytes := hdr.MarshalTo(frameBuf[:FrameHeaderSize])
		dst := hdrBytes
		if FrameHeaderSize+len(chunk)+GCMTagSize > cap(frameBuf) {
			dst = make([]byte, FrameHeaderSize, FrameHeaderSize+len(chunk)+GCMTagSize)
			copy(dst, hdrBytes)
		}
		sealed := m.ownGroupTX.AEAD.Seal(dst, nonce[:], chunk, hdrBytes)
		m.mu.Unlock()

		if err := dp.Send(targets, sealed); err != nil {
			return err
		}
		m.mu.Lock()
		m.stats.TXPackets++
		m.stats.TXBytes += uint64(len(sealed))
		m.mu.Unlock()
	}
	return nil
}

// SendDataPing transmits a WVL1 DataPing frame of total plaintext payload size >= 12 B (wire >= 38 B).
// Padding can be added to benchmark 440B vs 1280B fragmentation paths.
func (m *Manager) SendDataPing(target protocol.ClientId, payloadSize int) (uint32, error) {
	if payloadSize < 12 {
		payloadSize = 12
	}
	m.mu.Lock()
	m.pingSeq++
	seq := m.pingSeq
	m.mu.Unlock()

	buf := make([]byte, payloadSize)
	binary.BigEndian.PutUint32(buf[0:4], seq)
	binary.BigEndian.PutUint64(buf[4:12], uint64(m.nowFn().UnixNano()))
	if err := m.SendUnicast(target, PayloadDataPing, buf); err != nil {
		return 0, err
	}
	return seq, nil
}

// OwnVIP returns the node's currently assigned virtual IPv4 address, or invalid if disabled.
func (m *Manager) OwnVIP() netip.Addr {
	m.mu.Lock()
	vip := m.ownVIP
	m.mu.Unlock()
	return vip
}

// Subnet returns the active channel's virtual /24 subnet prefix, or zero if disabled.
func (m *Manager) Subnet() netip.Prefix {
	m.mu.Lock()
	cid := m.channelID
	m.mu.Unlock()
	if cid == 0 {
		return netip.Prefix{}
	}
	return SubnetForChannel(cid)
}

// LookupPeerByVIP resolves an established whitelisted peer's ClientId from its virtual IPv4 address.
func (m *Manager) LookupPeerByVIP(vip netip.Addr) (protocol.ClientId, bool) {
	if !vip.IsValid() || !vip.Is4() {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, p := range m.peers {
		if p.curPair != nil && p.vip == vip {
			return id, true
		}
	}
	return 0, false
}

// HasEstablishedPeers reports whether at least one peer has completed the X25519 handshake.
func (m *Manager) HasEstablishedPeers() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.peers {
		if p.curPair != nil {
			return true
		}
	}
	return false
}

// Stats returns a thread-safe snapshot of VLAN state, peers, and security/traffic counters.
func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.nowFn()
	st := m.stats
	st.Enabled = m.enabled.Load()
	st.ChannelID = uint64(m.channelID)
	st.OwnEpoch = m.ownEpoch
	st.MTU = m.cfg.MTU
	if m.ownVIP.IsValid() {
		st.OwnVIP = m.ownVIP.String()
	}
	var fragTO, fragErr uint64
	st.Peers = make([]PeerSnapshot, 0, len(m.peers))
	for _, p := range m.peers {
		p.reassembler.GC(now)
		_, to, er := p.reassembler.Snapshot()
		fragTO += to
		fragErr += er
		snap := PeerSnapshot{
			ClientID:    p.clientID,
			UID:         p.uid,
			Established: p.curPair != nil,
			HasGroupKey: p.curGroupRX != nil,
			MTU:         p.mtu,
			Frag:        p.frag,
			Jumbo:       p.jumbo,
			LastSeen:    p.lastSeen,
		}
		if p.vip.IsValid() {
			snap.VIP = p.vip.String()
		}
		if p.curPair != nil {
			snap.Epoch = p.curPair.Epoch
		}
		st.Peers = append(st.Peers, snap)
	}
	st.FragTimeouts = fragTO
	st.FragErrors = fragErr
	return st
}
