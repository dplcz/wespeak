//go:build !android && !ios

package vlan

import (
	"context"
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
)

// P2PState represents the per-peer NAT traversal state machine.
type P2PState uint8

const (
	P2PStateIdle        P2PState = 0
	P2PStateGathering   P2PState = 1
	P2PStateSignaling   P2PState = 2
	P2PStateReadyWait   P2PState = 3
	P2PStatePunching    P2PState = 4
	P2PStateVerifying   P2PState = 5
	P2PStateEstablished P2PState = 6
	P2PStateRebinding   P2PState = 7
	P2PStateFallback    P2PState = 8
	P2PStateClosed      P2PState = 9
)

func (s P2PState) String() string {
	switch s {
	case P2PStateIdle:
		return "idle"
	case P2PStateGathering:
		return "gathering"
	case P2PStateSignaling:
		return "signaling"
	case P2PStateReadyWait:
		return "ready_wait"
	case P2PStatePunching:
		return "punching"
	case P2PStateVerifying:
		return "verifying"
	case P2PStateEstablished:
		return "established"
	case P2PStateRebinding:
		return "rebinding"
	case P2PStateFallback:
		return "fallback"
	case P2PStateClosed:
		return "closed"
	default:
		return fmt.Sprintf("state(%d)", uint8(s))
	}
}

const (
	p2pHardMaxPredictPorts   = 32
	p2pHardMaxPredictPackets = 64
	p2pHardMaxPredictPPS     = 50.0
	p2pDefaultProbeRespPPS   = 10.0
	p2pMaxBackoffFailures    = 4
	p2pMaxPRFLXCandidates    = 4
)

// P2PConfig configures P2PManager behavior.
type P2PConfig struct {
	Enabled            bool
	AllowHostV4        *bool // nil defaults to true; set false to force WAN NAT paths in tests/debug
	AllowSTUN          bool
	AllowUPnP          bool
	STUNServers        []string
	GatherTimeout      time.Duration
	TrickleGrace       time.Duration
	PunchWindow        time.Duration
	SignalingTimeout   time.Duration
	DualSymTimeout     time.Duration
	KeepaliveInterval  time.Duration
	FastProbeInterval  time.Duration
	FastProbeCount     int
	HysteresisCooldown time.Duration
	BackoffSchedule    []time.Duration
	MaxPredictPorts    int
	MaxPredictPackets  int
	MaxPredictPPS      float64
	MaxProbeRespPPS    float64
	PMTUDFloor         int
	PMTUDProbeSize     int
	PMTUDPromoted      int
	PMTUDAttempts      int
	RequireIdentitySig *bool

	SnapshotFn func() (LocalNetworkSnapshot, error)
	STUNHook   func(ctx context.Context, sock *P2PSocket) (ext []Candidate, nat NATMappingType, delta int, err error)
	UPnPHook   func(ctx context.Context, localPort uint16) ([]Candidate, error)
	NowFn      func() time.Time
	OnLog      func(format string, args ...any)
}

func (c *P2PConfig) allowHostV4() bool {
	if c.AllowHostV4 == nil {
		return true
	}
	return *c.AllowHostV4
}

func (c *P2PConfig) applyDefaults() {
	if c.GatherTimeout <= 0 {
		if c.AllowSTUN {
			c.GatherTimeout = 2800 * time.Millisecond
		} else {
			c.GatherTimeout = 1200 * time.Millisecond
		}
	}
	if c.TrickleGrace <= 0 {
		c.TrickleGrace = defaultLiveTrickleGrace
	}
	if c.PunchWindow <= 0 {
		c.PunchWindow = 3000 * time.Millisecond
	}
	if c.SignalingTimeout <= 0 {
		c.SignalingTimeout = 8 * time.Second
	}
	if c.DualSymTimeout <= 0 {
		c.DualSymTimeout = 900 * time.Millisecond
	}
	if c.KeepaliveInterval <= 0 {
		c.KeepaliveInterval = 15 * time.Second
	}
	if c.FastProbeInterval <= 0 {
		c.FastProbeInterval = 1 * time.Second
	}
	if c.FastProbeCount <= 0 {
		c.FastProbeCount = 3
	}
	if c.HysteresisCooldown <= 0 {
		c.HysteresisCooldown = 15 * time.Second
	}
	if len(c.BackoffSchedule) == 0 {
		c.BackoffSchedule = []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second, 300 * time.Second}
	}
	if c.MaxPredictPorts <= 0 || c.MaxPredictPorts > p2pHardMaxPredictPorts {
		c.MaxPredictPorts = p2pHardMaxPredictPorts
	}
	if c.MaxPredictPackets <= 0 || c.MaxPredictPackets > p2pHardMaxPredictPackets {
		c.MaxPredictPackets = p2pHardMaxPredictPackets
	}
	if c.MaxPredictPPS <= 0 || c.MaxPredictPPS > p2pHardMaxPredictPPS {
		c.MaxPredictPPS = p2pHardMaxPredictPPS
	}
	if c.MaxProbeRespPPS <= 0 {
		c.MaxProbeRespPPS = p2pDefaultProbeRespPPS
	}
	if c.PMTUDFloor <= 0 {
		c.PMTUDFloor = WVP1FloorMTU
	}
	if c.PMTUDProbeSize <= 0 {
		c.PMTUDProbeSize = WVP1ProbeMTU
	}
	if c.PMTUDPromoted <= 0 {
		c.PMTUDPromoted = WVP1PromotedMaxPayload
	}
	if c.PMTUDAttempts <= 0 {
		c.PMTUDAttempts = 3
	}
	if c.SnapshotFn == nil {
		c.SnapshotFn = CollectLocalNetworkSnapshot
	}
	if c.NowFn == nil {
		c.NowFn = time.Now
	}
}

// P2PPeerSnapshot captures one peer's diagnostics without exposing raw public IPs unnecessarily.
type P2PPeerSnapshot struct {
	ClientID            protocol.ClientId `json:"clientId"`
	State               string            `json:"state"`
	PathMode            string            `json:"pathMode"`
	MaxPayload          int               `json:"maxPayload"`
	DirectRTTMs         int64             `json:"directRttMs"`
	LocalNAT            string            `json:"localNat,omitempty"`
	LocalDelta          int               `json:"localDelta,omitempty"`
	RemoteNAT           string            `json:"remoteNat,omitempty"`
	RemoteDelta         int               `json:"remoteDelta,omitempty"`
	LocalCandSummary    string            `json:"localCandSummary,omitempty"`
	RemoteCandSummary   string            `json:"remoteCandSummary,omitempty"`
	BackoffFailures     int               `json:"backoffFailures"`
	BackoffLocked       bool              `json:"backoffLocked"`
	NextRetryAt         time.Time         `json:"nextRetryAt,omitempty"`
	ProbesSent          uint64            `json:"probesSent"`
	ProbesRecv          uint64            `json:"probesRecv"`
	ProbeAcksRecv       uint64            `json:"probeAcksRecv"`
	PredictPortsTried   int               `json:"predictPortsTried"`
	PredictPacketsSent  int               `json:"predictPacketsSent"`
	TrickleCandSent     bool              `json:"trickleCandSent,omitempty"`
	AuthDrops           uint64            `json:"authDrops"`
	RebindRejects       uint64            `json:"rebindRejects"`
	RebindSuccesses     uint64            `json:"rebindSuccesses"`
	PMTUDSucceeded      bool              `json:"pmtudSucceeded"`
	FallbackReason      string            `json:"fallbackReason,omitempty"`
	ActiveAddr          string            `json:"-"` // kept internal to avoid accidental UI leaks
}

// P2PStats holds aggregate P2P diagnostics.
type P2PStats struct {
	Enabled        bool              `json:"enabled"`
	LocalPort      uint16            `json:"localPort"`
	AuthDrops      uint64            `json:"authDrops"`
	UnknownConnID  uint64            `json:"unknownConnId"`
	SigErrors      uint64            `json:"sigErrors"`
	CtrlDropped    uint64            `json:"ctrlDropped"`
	CtrlSent       uint64            `json:"ctrlSent"`
	CtrlErrors     uint64            `json:"ctrlErrors"`
	CtrlFlood524   uint64            `json:"ctrlFlood524"`
	LastSTUNError  string            `json:"lastStunError,omitempty"`
	Peers          []P2PPeerSnapshot `json:"peers,omitempty"`
}

type p2pRoute struct {
	clientID   protocol.ClientId
	mode       PathMode
	activeAddr netip.AddrPort
	maxPayload int
	directRTT  time.Duration
}

type pendingProbe struct {
	target    netip.AddrPort
	sentAt    time.Time
	cand      Candidate
	sameLAN   bool
	isRebind  bool
}

type verifiedCandidate struct {
	addr    netip.AddrPort
	mode    PathMode
	prio    int
	rtt     time.Duration
	sameLAN bool
}

type p2pPeerSession struct {
	clientID  protocol.ClientId
	uid       protocol.Uid
	initiator bool

	state    P2PState
	pathMode PathMode
	pathGen  uint32

	psid      string
	localCID  uint32
	remoteCID uint32
	txMACKey  [GroupKeySize]byte
	rxMACKey  [GroupKeySize]byte
	keysReady bool

	txSeq    uint64
	rxSeqWin ReplayWindow64

	localNAT     NATMappingType
	localDelta   int
	remoteNAT    NATMappingType
	remoteDelta  int
	localCands   []Candidate
	remoteCands  []Candidate
	prflxLearned int
	trickleSent  bool
	candsDirty   bool

	pendingProbes map[uint64]pendingProbe
	bestVerified  *verifiedCandidate
	nominateTimer *time.Timer
	punchStop     chan struct{}
	punchRunning  bool

	activeAddr   netip.AddrPort
	maxPayload   int
	directRTT    time.Duration
	lastRecv     time.Time
	fastProbes   int
	lastFallback time.Time

	rebindCandidate netip.AddrPort
	rebindNonce     uint64
	rebindInFlight  bool

	pmtudRunning bool
	pmtudOK      bool

	backoffFailures int
	backoffLocked   bool
	nextRetryAt     time.Time
	fallbackReason  string

	predictPortsTried  int
	predictPacketsSent int
	probesSent         uint64
	probesRecv         uint64
	probeAcksRecv      uint64
	stateSince         time.Time
	authDrops          uint64
	rebindRejects      uint64
	rebindSuccesses    uint64

	probeRespBuckets map[netip.Addr]*TokenBucket
}

func (p *p2pPeerSession) nextSeq() uint64 {
	p.txSeq++
	return p.txSeq
}

func (p *p2pPeerSession) stopPunchLocked() {
	if p.nominateTimer != nil {
		p.nominateTimer.Stop()
		p.nominateTimer = nil
	}
	if p.punchStop != nil {
		close(p.punchStop)
		p.punchStop = nil
	}
	p.punchRunning = false
}

func (p *p2pPeerSession) zeroKeys() {
	clear(p.txMACKey[:])
	clear(p.rxMACKey[:])
	p.keysReady = false
	p.rxSeqWin.Reset()
}

// P2PManager coordinates wespeak.p2p.v1 signaling, WVP1 probing/keepalive/PLPMTUD,
// backoff, path switching, and DirectTransport multiplexing over a single P2PSocket.
type P2PManager struct {
	cfg     P2PConfig
	host    Host
	vlanMgr *Manager
	sock     *P2PSocket
	liveSTUN *liveSTUNProber
	liveUPnP *liveUPnPManager
	nowFn    func() time.Time

	enabled atomic.Bool
	closed  atomic.Bool
	closeCh chan struct{}

	routes atomic.Pointer[map[protocol.ClientId]p2pRoute]
	byAddr atomic.Pointer[map[netip.AddrPort]protocol.ClientId]

	mu            sync.Mutex
	peers         map[protocol.ClientId]*p2pPeerSession
	peersByConnID map[uint32]protocol.ClientId

	authDrops     atomic.Uint64
	unknownConnID atomic.Uint64
	sigErrors     atomic.Uint64
	ctrlDropped   atomic.Uint64
	ctrlSent      atomic.Uint64
	ctrlErrors    atomic.Uint64
	ctrlFlood524  atomic.Uint64

	magicMu       sync.RWMutex
	magicHandlers map[[4]byte]map[uint64]func(from protocol.ClientId, frame []byte, receivedAt time.Time)
	pathMu        sync.RWMutex
	pathListeners map[uint64]func(info PeerPathInfo)
	nextSubID     uint64

	wg sync.WaitGroup
}

// NewP2PManager constructs a P2PManager bound to host, vlanMgr, and an optional pre-built P2PSocket
// (pass nil to open a real OS dual-stack UDP socket on Start).
func NewP2PManager(cfg P2PConfig, host Host, vlanMgr *Manager, sock *P2PSocket) *P2PManager {
	cfg.applyDefaults()
	pm := &P2PManager{
		cfg:           cfg,
		host:          host,
		vlanMgr:       vlanMgr,
		sock:          sock,
		nowFn:         cfg.NowFn,
		closeCh:       make(chan struct{}),
		peers:         make(map[protocol.ClientId]*p2pPeerSession),
		peersByConnID: make(map[uint32]protocol.ClientId),
		magicHandlers: make(map[[4]byte]map[uint64]func(from protocol.ClientId, frame []byte, receivedAt time.Time)),
		pathListeners: make(map[uint64]func(info PeerPathInfo)),
	}
	emptyR := make(map[protocol.ClientId]p2pRoute)
	pm.routes.Store(&emptyR)
	emptyA := make(map[netip.AddrPort]protocol.ClientId)
	pm.byAddr.Store(&emptyA)
	return pm
}

func (pm *P2PManager) logf(format string, args ...any) {
	if pm.cfg.OnLog != nil {
		pm.cfg.OnLog(format, args...)
	}
}

func (pm *P2PManager) requireSig() bool {
	if pm.cfg.RequireIdentitySig != nil {
		return *pm.cfg.RequireIdentitySig
	}
	if ih, ok := pm.host.(IdentityHost); ok {
		return ih.Identity() != nil
	}
	return false
}

// Start opens the P2P socket (if not injected), installs demux handlers, and activates P2P.
func (pm *P2PManager) Start() error {
	if pm.closed.Load() {
		return errors.New("p2p: manager closed")
	}
	pm.mu.Lock()
	if pm.sock == nil {
		s, err := OpenP2PSocket()
		if err != nil {
			pm.mu.Unlock()
			return err
		}
		pm.sock = s
	}
	sock := pm.sock
	if pm.cfg.AllowSTUN && pm.cfg.STUNHook == nil && pm.liveSTUN == nil {
		pm.liveSTUN = newLiveSTUNProber(stunLiveOptions{
			Servers: append([]string(nil), pm.cfg.STUNServers...),
			NowFn:   pm.nowFn,
			OnLog:   pm.logf,
		})
	}
	if pm.cfg.AllowUPnP && pm.cfg.UPnPHook == nil && pm.liveUPnP == nil {
		pm.liveUPnP = newLiveUPnPManager(upnpLiveOptions{
			SnapshotFn: pm.cfg.SnapshotFn,
			NowFn:      pm.nowFn,
			OnLog:      pm.logf,
		})
	}
	pm.mu.Unlock()

	sock.SetHandlers(
		pm.handleInboundSTUN,
		pm.handleInboundWVP1,
		pm.handleInboundWVL1,
		pm.handleInboundWVS1,
	)
	sock.Start()
	pm.enabled.Store(true)
	return nil
}

func (pm *P2PManager) handleInboundSTUN(pkt []byte, from netip.AddrPort) {
	pm.mu.Lock()
	sp := pm.liveSTUN
	pm.mu.Unlock()
	if sp != nil {
		sp.handlePacket(pkt, from)
	}
}

// Close sends best-effort p2p_close / WVP1 CLOSE notices, wipes all keys, and closes the socket.
func (pm *P2PManager) Close() error {
	if pm.closed.Swap(true) {
		return nil
	}
	pm.enabled.Store(false)
	close(pm.closeCh)

	pm.mu.Lock()
	type closeJob struct {
		peerID protocol.ClientId
		addr   netip.AddrPort
		pkt    []byte
	}
	var jobs []closeJob
	for id, p := range pm.peers {
		p.stopPunchLocked()
		if p.keysReady && p.state == P2PStateEstablished && p.activeAddr.IsValid() && p.remoteCID != 0 {
			pkt := EncodeWVP1Close(nil, p.txMACKey, p.remoteCID, p.nextSeq(), 1)
			jobs = append(jobs, closeJob{peerID: id, addr: p.activeAddr, pkt: pkt})
		}
		p.zeroKeys()
		p.state = P2PStateClosed
		delete(pm.peers, id)
	}
	clear(pm.peersByConnID)
	sock := pm.sock
	upnp := pm.liveUPnP
	pm.publishRoutesLocked()
	pm.mu.Unlock()

	if upnp != nil {
		upnp.Close()
	}
	if sock != nil {
		for _, j := range jobs {
			_ = sock.WriteTo(j.pkt, j.addr)
		}
		_ = sock.Close()
	}
	pm.wg.Wait()
	return nil
}

// LocalPort returns the bound P2PSocket UDP port (0 if not started).
func (pm *P2PManager) LocalPort() uint16 {
	pm.mu.Lock()
	s := pm.sock
	pm.mu.Unlock()
	if s == nil {
		return 0
	}
	return s.LocalPort()
}

// Stats returns a thread-safe diagnostics snapshot.
func (pm *P2PManager) Stats() P2PStats {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	var port uint16
	if pm.sock != nil {
		port = pm.sock.LocalPort()
	}
	lastSTUNErr := ""
	if pm.liveSTUN != nil {
		lastSTUNErr = pm.liveSTUN.LastError()
	}
	st := P2PStats{
		Enabled:       pm.enabled.Load(),
		LocalPort:     port,
		AuthDrops:     pm.authDrops.Load(),
		UnknownConnID: pm.unknownConnID.Load(),
		SigErrors:     pm.sigErrors.Load(),
		CtrlDropped:   pm.ctrlDropped.Load(),
		CtrlSent:      pm.ctrlSent.Load(),
		CtrlErrors:    pm.ctrlErrors.Load(),
		CtrlFlood524:  pm.ctrlFlood524.Load(),
		LastSTUNError: lastSTUNErr,
		Peers:         make([]P2PPeerSnapshot, 0, len(pm.peers)),
	}
	for _, p := range pm.peers {
		snap := P2PPeerSnapshot{
			ClientID:           p.clientID,
			State:              p.state.String(),
			PathMode:           p.pathMode.String(),
			MaxPayload:         p.maxPayload,
			DirectRTTMs:        p.directRTT.Milliseconds(),
			LocalNAT:           string(p.localNAT),
			LocalDelta:         p.localDelta,
			RemoteNAT:          string(p.remoteNAT),
			RemoteDelta:        p.remoteDelta,
			LocalCandSummary:   summarizeCandidates(p.localCands),
			RemoteCandSummary:  summarizeCandidates(p.remoteCands),
			BackoffFailures:    p.backoffFailures,
			BackoffLocked:      p.backoffLocked,
			NextRetryAt:        p.nextRetryAt,
			ProbesSent:         p.probesSent,
			ProbesRecv:         p.probesRecv,
			ProbeAcksRecv:      p.probeAcksRecv,
			PredictPortsTried:  p.predictPortsTried,
			PredictPacketsSent: p.predictPacketsSent,
			TrickleCandSent:    p.trickleSent,
			AuthDrops:          p.authDrops,
			RebindRejects:      p.rebindRejects,
			RebindSuccesses:    p.rebindSuccesses,
			PMTUDSucceeded:     p.pmtudOK,
			FallbackReason:     p.fallbackReason,
		}
		if p.activeAddr.IsValid() {
			snap.ActiveAddr = p.activeAddr.String()
		}
		st.Peers = append(st.Peers, snap)
	}
	return st
}

// TouchPeer refreshes an established peer's P2P liveness timestamp and resets fast probe
// retries after authenticated media (e.g. decrypted WVS1) is received.
func (pm *P2PManager) TouchPeer(peerID protocol.ClientId, at time.Time) {
	if !pm.enabled.Load() || pm.closed.Load() || peerID == 0 {
		return
	}
	if at.IsZero() {
		at = pm.nowFn()
	}
	pm.mu.Lock()
	if p, ok := pm.peers[peerID]; ok && p.state == P2PStateEstablished && at.After(p.lastRecv) {
		p.lastRecv = at
		p.fastProbes = 0
	}
	pm.mu.Unlock()
}

// PeerDirectReady implements DirectTransport.
func (pm *P2PManager) PeerDirectReady(target protocol.ClientId) (int, PathMode, bool) {
	if !pm.enabled.Load() {
		return 0, PathWhisper, false
	}
	rmap := *pm.routes.Load()
	r, ok := rmap[target]
	if !ok || !r.mode.IsP2P() || r.maxPayload <= 0 {
		return 0, PathWhisper, false
	}
	return r.maxPayload, r.mode, true
}

// SendDirect implements DirectTransport.
func (pm *P2PManager) SendDirect(targets []protocol.ClientId, magic [4]byte, frame []byte) ([]protocol.ClientId, []protocol.ClientId, error) {
	if len(frame) < 4 || frame[0] != magic[0] || frame[1] != magic[1] || frame[2] != magic[2] || frame[3] != magic[3] {
		return nil, append([]protocol.ClientId(nil), targets...), errors.New("p2p: frame magic mismatch")
	}
	if !pm.enabled.Load() {
		return nil, append([]protocol.ClientId(nil), targets...), nil
	}
	rmap := *pm.routes.Load()
	pm.mu.Lock()
	sock := pm.sock
	pm.mu.Unlock()
	if sock == nil {
		return nil, append([]protocol.ClientId(nil), targets...), nil
	}

	var sent, fallback []protocol.ClientId
	var firstErr error
	for _, id := range targets {
		r, ok := rmap[id]
		if !ok || !r.mode.IsP2P() || !r.activeAddr.IsValid() {
			fallback = append(fallback, id)
			continue
		}
		if err := sock.WriteTo(frame, r.activeAddr); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			fallback = append(fallback, id)
			pm.notifySendError(id, err)
			continue
		}
		sent = append(sent, id)
	}
	return sent, fallback, firstErr
}

// RegisterMagicHandler implements DirectTransport.
func (pm *P2PManager) RegisterMagicHandler(magic [4]byte, fn func(from protocol.ClientId, frame []byte, receivedAt time.Time)) func() {
	if fn == nil {
		return func() {}
	}
	pm.magicMu.Lock()
	pm.nextSubID++
	id := pm.nextSubID
	m := pm.magicHandlers[magic]
	if m == nil {
		m = make(map[uint64]func(from protocol.ClientId, frame []byte, receivedAt time.Time))
		pm.magicHandlers[magic] = m
	}
	m[id] = fn
	pm.magicMu.Unlock()
	return func() {
		pm.magicMu.Lock()
		if m := pm.magicHandlers[magic]; m != nil {
			delete(m, id)
		}
		pm.magicMu.Unlock()
	}
}

// OnPeerPathChanged implements DirectTransport.
func (pm *P2PManager) OnPeerPathChanged(fn func(info PeerPathInfo)) func() {
	if fn == nil {
		return func() {}
	}
	pm.pathMu.Lock()
	pm.nextSubID++
	id := pm.nextSubID
	pm.pathListeners[id] = fn
	pm.pathMu.Unlock()
	return func() {
		pm.pathMu.Lock()
		delete(pm.pathListeners, id)
		pm.pathMu.Unlock()
	}
}

func (pm *P2PManager) emitPathChanged(info PeerPathInfo) {
	pm.pathMu.RLock()
	if len(pm.pathListeners) == 0 {
		pm.pathMu.RUnlock()
		return
	}
	fns := make([]func(PeerPathInfo), 0, len(pm.pathListeners))
	for _, fn := range pm.pathListeners {
		fns = append(fns, fn)
	}
	pm.pathMu.RUnlock()
	for _, fn := range fns {
		fn(info)
	}
}

func (pm *P2PManager) publishRoutesLocked() {
	newRoutes := make(map[protocol.ClientId]p2pRoute, len(pm.peers))
	newByAddr := make(map[netip.AddrPort]protocol.ClientId, len(pm.peers))
	for id, p := range pm.peers {
		if p.state == P2PStateEstablished && p.pathMode.IsP2P() && p.activeAddr.IsValid() && p.maxPayload > 0 {
			newRoutes[id] = p2pRoute{
				clientID:   id,
				mode:       p.pathMode,
				activeAddr: p.activeAddr,
				maxPayload: p.maxPayload,
				directRTT:  p.directRTT,
			}
			newByAddr[p.activeAddr] = id
		}
	}
	pm.routes.Store(&newRoutes)
	pm.byAddr.Store(&newByAddr)
}

func (pm *P2PManager) sendWVL1ToPeer(target protocol.ClientId, frame []byte) (err error, wasDirect bool) {
	if !pm.enabled.Load() {
		return nil, false
	}
	rmap := *pm.routes.Load()
	r, ok := rmap[target]
	if !ok || !r.mode.IsP2P() || !r.activeAddr.IsValid() {
		return nil, false
	}
	pm.mu.Lock()
	sock := pm.sock
	pm.mu.Unlock()
	if sock == nil {
		return nil, false
	}
	return sock.WriteTo(frame, r.activeAddr), true
}

// OnPeerReady initiates P2P negotiation once FEAT-029 has completed X25519 handshake with peerID.
func (pm *P2PManager) OnPeerReady(ctx context.Context, peerID protocol.ClientId) {
	if !pm.enabled.Load() || pm.closed.Load() {
		return
	}
	uid, _, _, ok := pm.vlanMgr.PeerP2PContext(peerID)
	if !ok {
		return
	}
	myUID := pm.host.OwnUID()
	if myUID == "" || myUID == uid {
		return
	}
	initiator := CompareUIDPriority(myUID, uid) < 0

	pm.mu.Lock()
	p := pm.getOrCreatePeerLocked(peerID, uid, initiator)
	if p.state == P2PStateEstablished || p.state == P2PStateGathering || p.state == P2PStateSignaling || p.state == P2PStatePunching || p.state == P2PStateReadyWait {
		pm.mu.Unlock()
		return
	}
	now := pm.nowFn()
	if p.state == P2PStateFallback {
		if p.backoffLocked || now.Before(p.nextRetryAt) {
			pm.mu.Unlock()
			return
		}
	}
	if !initiator {
		pm.mu.Unlock()
		return
	}
	p.state = P2PStateGathering
	p.stateSince = now
	pm.mu.Unlock()

	pm.wg.Add(1)
	go func() {
		defer pm.wg.Done()
		// Never inherit a short-lived caller context (e.g. Maintain tick or HTTP retry handler)
		// because the caller returns immediately and cancels ctx while startOffer is still gathering/sending.
		offerCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		stopWatch := make(chan struct{})
		go func() {
			select {
			case <-pm.closeCh:
				cancel()
			case <-stopWatch:
			}
		}()
		pm.startOffer(offerCtx, peerID)
		close(stopWatch)
		cancel()
	}()
}

// OnPeerRemoved clears all P2P state and keys for peerID immediately.
func (pm *P2PManager) OnPeerRemoved(peerID protocol.ClientId) {
	var changed *PeerPathInfo
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if ok {
		wasDirect := p.state == P2PStateEstablished && p.pathMode.IsP2P()
		p.stopPunchLocked()
		if p.localCID != 0 {
			delete(pm.peersByConnID, p.localCID)
		}
		p.zeroKeys()
		p.state = P2PStateClosed
		delete(pm.peers, peerID)
		pm.publishRoutesLocked()
		if wasDirect {
			info := PeerPathInfo{ClientID: peerID, Mode: PathWhisper}
			changed = &info
		}
	}
	pm.mu.Unlock()
	if changed != nil {
		pm.emitPathChanged(*changed)
	}
}

// OnSessionReset wipes all P2P peers (called on channel switch, disconnect, or VLAN disable).
func (pm *P2PManager) OnSessionReset() {
	var events []PeerPathInfo
	pm.mu.Lock()
	for id, p := range pm.peers {
		if p.state == P2PStateEstablished && p.pathMode.IsP2P() {
			events = append(events, PeerPathInfo{ClientID: id, Mode: PathWhisper})
		}
		p.stopPunchLocked()
		p.zeroKeys()
		p.state = P2PStateClosed
		delete(pm.peers, id)
	}
	clear(pm.peersByConnID)
	upnp := pm.liveUPnP
	pm.publishRoutesLocked()
	pm.mu.Unlock()
	if upnp != nil {
		upnp.Cleanup()
	}
	for _, ev := range events {
		pm.emitPathChanged(ev)
	}
}

// RetryP2P resets backoff lock for peerID (or all peers if peerID == 0) and retries negotiation.
func (pm *P2PManager) RetryP2P(ctx context.Context, peerID protocol.ClientId) {
	if !pm.enabled.Load() {
		return
	}
	var targets []protocol.ClientId
	pm.mu.Lock()
	for id, p := range pm.peers {
		if peerID != 0 && id != peerID {
			continue
		}
		p.backoffFailures = 0
		p.backoffLocked = false
		p.nextRetryAt = time.Time{}
		p.lastFallback = time.Time{}
		if p.state == P2PStateFallback || p.state == P2PStateIdle {
			p.state = P2PStateIdle
			targets = append(targets, id)
		}
	}
	pm.mu.Unlock()
	for _, id := range targets {
		pm.OnPeerReady(ctx, id)
	}
}

// OnInterfaceChanged clears backoff locks across all fallback peers (e.g. network switch / VPN toggle).
func (pm *P2PManager) OnInterfaceChanged(ctx context.Context) {
	pm.mu.Lock()
	sp := pm.liveSTUN
	upnp := pm.liveUPnP
	pm.mu.Unlock()
	if sp != nil {
		sp.Invalidate()
	}
	if upnp != nil {
		upnp.Cleanup()
	}
	pm.RetryP2P(ctx, 0)
}

func (pm *P2PManager) getOrCreatePeerLocked(peerID protocol.ClientId, uid protocol.Uid, initiator bool) *p2pPeerSession {
	if p, ok := pm.peers[peerID]; ok {
		return p
	}
	p := &p2pPeerSession{
		clientID:         peerID,
		uid:              uid,
		initiator:        initiator,
		state:            P2PStateIdle,
		pathMode:         PathWhisper,
		pendingProbes:    make(map[uint64]pendingProbe),
		probeRespBuckets: make(map[netip.Addr]*TokenBucket),
	}
	pm.peers[peerID] = p
	return p
}

func (pm *P2PManager) allocConnIDLocked(peerID protocol.ClientId) uint32 {
	for {
		var b [4]byte
		_, _ = rand.Read(b[:])
		cid := binary.BigEndian.Uint32(b[:])
		if cid == 0 {
			continue
		}
		if _, exists := pm.peersByConnID[cid]; exists {
			continue
		}
		pm.peersByConnID[cid] = peerID
		return cid
	}
}

func randomPSID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func randomNonce64() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	v := binary.BigEndian.Uint64(b[:])
	if v == 0 {
		v = 1
	}
	return v
}

func (pm *P2PManager) gatherCandidatesWithTrickle(ctx context.Context, peerID protocol.ClientId, psid string) ([]Candidate, NATMappingType, int) {
	gCtx, cancel := context.WithTimeout(ctx, pm.cfg.GatherTimeout)
	defer cancel()

	port := pm.LocalPort()
	snap, err := pm.cfg.SnapshotFn()
	if err != nil {
		pm.logf("[p2p] local snapshot failed: %v", err)
	}
	var extra []Candidate
	natType := NATTypeUnknown
	delta := 0

	pm.mu.Lock()
	sock := pm.sock
	liveSTUN := pm.liveSTUN
	liveUPnP := pm.liveUPnP
	pm.mu.Unlock()

	type stunOut struct {
		cands []Candidate
		nat   NATMappingType
		delta int
		err   error
	}
	var stunCh chan stunOut
	if pm.cfg.AllowSTUN && sock != nil && (pm.cfg.STUNHook != nil || liveSTUN != nil) {
		stunCh = make(chan stunOut, 1)
		hook := pm.cfg.STUNHook
		go func() {
			var res stunOut
			if hook != nil {
				res.cands, res.nat, res.delta, res.err = hook(gCtx, sock)
			} else {
				res.cands, res.nat, res.delta, res.err = liveSTUN.Probe(gCtx, sock, snap)
			}
			stunCh <- res
		}()
	}

	type upnpOut struct {
		cands []Candidate
		err   error
	}
	var upnpCh chan upnpOut
	if pm.cfg.AllowUPnP && port != 0 && (pm.cfg.UPnPHook != nil || liveUPnP != nil) {
		upnpCh = make(chan upnpOut, 1)
		hook := pm.cfg.UPnPHook
		pm.wg.Add(1)
		go func() {
			defer pm.wg.Done()
			// Use an independent bounded context so a slow UPnP router can still deliver
			// one optional p2p_cand trickle after the initial gather window returns.
			uBudget := pm.cfg.GatherTimeout
			if uBudget < 2500*time.Millisecond {
				uBudget = 2500 * time.Millisecond
			}
			uCtx, uCancel := context.WithTimeout(context.Background(), uBudget)
			stopWatch := make(chan struct{})
			go func() {
				select {
				case <-pm.closeCh:
					uCancel()
				case <-stopWatch:
				}
			}()
			var res upnpOut
			if hook != nil {
				res.cands, res.err = hook(uCtx, port)
			} else {
				res.cands, res.err = liveUPnP.EnsureMapping(uCtx, port)
			}
			close(stopWatch)
			uCancel()
			select {
			case upnpCh <- res:
			default:
			}
		}()
	}

	upnpGrace := pm.cfg.TrickleGrace
	if upnpGrace > pm.cfg.GatherTimeout {
		upnpGrace = pm.cfg.GatherTimeout
	}
	graceTimer := time.NewTimer(upnpGrace)
	defer graceTimer.Stop()
	upnpDone := upnpCh == nil
	upnpGraceExpired := false

	if stunCh != nil {
		select {
		case sr := <-stunCh:
			if sr.err == nil {
				extra = append(extra, sr.cands...)
				if sr.nat != "" {
					natType = sr.nat
				}
				delta = sr.delta
			}
		case <-gCtx.Done():
		}
	}

	if !upnpDone {
		select {
		case ur := <-upnpCh:
			upnpDone = true
			if ur.err == nil {
				extra = append(extra, ur.cands...)
			}
		case <-graceTimer.C:
			upnpGraceExpired = true
		case <-gCtx.Done():
			upnpGraceExpired = true
		}
	}

	if !upnpDone && upnpGraceExpired && psid != "" {
		pm.wg.Add(1)
		go func() {
			defer pm.wg.Done()
			select {
			case ur := <-upnpCh:
				if ur.err == nil && len(ur.cands) > 0 {
					pm.emitTrickleCandidates(peerID, psid, ur.cands)
				}
			case <-pm.closeCh:
			}
		}()
	}

	cands := GatherLocalCandidates(snap, port, pm.cfg.allowHostV4(), extra...)
	return cands, natType, delta
}

func (pm *P2PManager) emitTrickleCandidates(peerID protocol.ClientId, psid string, cands []Candidate) {
	if !pm.enabled.Load() || pm.closed.Load() || len(cands) == 0 {
		return
	}
	var msg P2PControlMessage
	var send bool
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if ok && p.psid == psid && !p.trickleSent && p.keysReady &&
		(p.state == P2PStateSignaling || p.state == P2PStateReadyWait || p.state == P2PStatePunching || p.state == P2PStateVerifying) {
		seen := make(map[netip.AddrPort]bool, len(p.localCands))
		for _, c := range p.localCands {
			seen[c.Addr] = true
		}
		var encoded []string
		for _, c := range cands {
			if !c.Addr.IsValid() || c.Addr.Port() == 0 || seen[c.Addr] {
				continue
			}
			if c.Type == CandHostV4 && !pm.cfg.allowHostV4() {
				continue
			}
			seen[c.Addr] = true
			p.localCands = append(p.localCands, c)
			encoded = append(encoded, c.Encode())
			if len(encoded) >= MaxP2PTrickleCandidates {
				break
			}
		}
		if len(encoded) > 0 {
			p.trickleSent = true
			p.candsDirty = true
			send = true
			msg = P2PControlMessage{
				Op:   P2POpCand,
				V:    P2PProtocolVersion,
				PSID: psid,
				C:    encoded,
				TS:   pm.nowFn().UnixMilli(),
			}
		}
	}
	pm.mu.Unlock()
	if send {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pm.sendP2PControl(ctx, peerID, msg)
	}
}

func (pm *P2PManager) startOffer(ctx context.Context, peerID protocol.ClientId) {
	psid := randomPSID()
	cands, natType, delta := pm.gatherCandidatesWithTrickle(ctx, peerID, psid)
	if !pm.enabled.Load() || pm.closed.Load() {
		return
	}
	uid, vsid, epkFP, ok := pm.vlanMgr.PeerP2PContext(peerID)
	if !ok {
		return
	}
	txKey, rxKey, ok := pm.vlanMgr.DeriveP2PProbeKeys(peerID, psid)
	if !ok {
		return
	}

	var msg P2PControlMessage
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.uid != uid || p.state == P2PStateClosed || p.state == P2PStateEstablished {
		pm.mu.Unlock()
		return
	}
	if p.localCID != 0 {
		delete(pm.peersByConnID, p.localCID)
	}
	p.stopPunchLocked()
	p.zeroKeys()
	p.psid = psid
	p.localCID = pm.allocConnIDLocked(peerID)
	p.txMACKey = txKey
	p.rxMACKey = rxKey
	p.keysReady = true
	p.localCands = cands
	p.localNAT = natType
	p.localDelta = delta
	p.trickleSent = false
	p.bestVerified = nil
	p.state = P2PStateSignaling
	p.stateSince = pm.nowFn()
	p.predictPortsTried = 0
	p.predictPacketsSent = 0
	p.probesSent = 0
	p.probesRecv = 0
	p.probeAcksRecv = 0
	encoded := make([]string, 0, len(cands))
	for _, c := range cands {
		encoded = append(encoded, c.Encode())
	}
	msg = P2PControlMessage{
		Op:    P2POpOffer,
		V:     P2PProtocolVersion,
		PSID:  psid,
		VSID:  vsid,
		EPKFP: epkFP,
		CID32: p.localCID,
		NAT:   string(natType),
		Delta: delta,
		C:     encoded,
		TS:    pm.nowFn().UnixMilli(),
	}
	pm.mu.Unlock()

	if err := pm.sendP2PControl(ctx, peerID, msg); err != nil {
		pm.logf("[p2p] send p2p_offer failed (peer=%d): %v", peerID, err)
		pm.demotePeerToFallback(peerID, "offer_send_failed")
	}
}

func (pm *P2PManager) sendP2PControl(ctx context.Context, target protocol.ClientId, msg P2PControlMessage) error {
	cid := pm.host.CurrentChannelID()
	if ih, ok := pm.host.(IdentityHost); ok && ih.Identity() != nil {
		if err := SignP2PMessage(ih.Identity(), cid, pm.host.OwnUID(), &msg); err != nil {
			return err
		}
	}
	raw, err := MarshalP2PMessage(msg)
	if err != nil {
		pm.ctrlDropped.Add(1)
		return err
	}
	t := target
	err = pm.host.SendPluginCmd(ctx, P2PPluginName, raw, protocol.PluginTargetModeClient, &t)
	if err != nil {
		pm.ctrlErrors.Add(1)
		var tsErr *protocol.TS3Error
		if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrClientIsFlooding {
			pm.ctrlFlood524.Add(1)
			pm.logf("[p2p] plugincmd %s hit 524 flooding (peer=%d)", msg.Op, target)
		}
		return err
	}
	pm.ctrlSent.Add(1)
	return nil
}

// HandlePluginCommand processes inbound wespeak.p2p.v1 signaling messages.
func (pm *P2PManager) HandlePluginCommand(ctx context.Context, in PluginCommandInput) {
	if !pm.enabled.Load() || in.Name != P2PPluginName {
		return
	}
	if in.InvokerID == nil || in.InvokerUID == nil {
		pm.ctrlDropped.Add(1)
		return
	}
	invID := *in.InvokerID
	invUID := *in.InvokerUID
	// 1. Self-echo filter.
	if invID == pm.host.OwnClientID() || invUID == pm.host.OwnUID() {
		return
	}
	// 2. Book same-channel verification.
	bookUID, ok := pm.host.PeerInCurrentChannel(invID)
	if !ok || bookUID != invUID {
		pm.ctrlDropped.Add(1)
		return
	}
	// 3. Parse + structural checks.
	msg, err := ParseP2PMessage(in.Data)
	if err != nil {
		pm.ctrlDropped.Add(1)
		return
	}
	// 4. Timestamp skew check.
	now := pm.nowFn()
	if !in.ReceivedAt.IsZero() {
		now = in.ReceivedAt
	}
	diff := now.Sub(time.UnixMilli(msg.TS))
	if diff < -P2PTimestampSkew || diff > P2PTimestampSkew {
		pm.ctrlDropped.Add(1)
		return
	}
	// 5. ECDSA prime256v1 signature check covering candidates & cid32.
	if msg.Omega != "" || msg.Sig != "" || pm.requireSig() {
		if err := VerifyP2PSignature(pm.host.CurrentChannelID(), invUID, msg); err != nil {
			pm.sigErrors.Add(1)
			pm.ctrlDropped.Add(1)
			return
		}
	}
	// 6. Verify FEAT-029 whitelist handshake exists.
	vlanUID, _, _, ok := pm.vlanMgr.PeerP2PContext(invID)
	if !ok || vlanUID != invUID {
		pm.ctrlDropped.Add(1)
		return
	}

	switch msg.Op {
	case P2POpOffer:
		pm.handleOffer(ctx, invID, invUID, msg)
	case P2POpAnswer:
		pm.handleAnswer(ctx, invID, invUID, msg)
	case P2POpCand:
		pm.handleTrickleCand(invID, invUID, msg)
	case P2POpGo:
		pm.handleGo(invID, invUID, msg)
	case P2POpClose:
		pm.demotePeerToFallback(invID, "remote_close:"+msg.Reason)
	}
}

func decodeCandidateList(raw []string) []Candidate {
	out := make([]Candidate, 0, len(raw))
	for _, s := range raw {
		c, err := DecodeCandidate(s)
		if err != nil {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (pm *P2PManager) handleOffer(ctx context.Context, invID protocol.ClientId, invUID protocol.Uid, msg P2PControlMessage) {
	// No-glare: only the higher-UID responder accepts offers.
	if CompareUIDPriority(pm.host.OwnUID(), invUID) < 0 {
		pm.ctrlDropped.Add(1)
		return
	}
	remoteCands := decodeCandidateList(msg.C)
	localCands, natType, delta := pm.gatherCandidatesWithTrickle(ctx, invID, msg.PSID)
	txKey, rxKey, ok := pm.vlanMgr.DeriveP2PProbeKeys(invID, msg.PSID)
	if !ok {
		return
	}
	_, vsid, epkFP, ok := pm.vlanMgr.PeerP2PContext(invID)
	if !ok {
		return
	}

	var answer P2PControlMessage
	pm.mu.Lock()
	p := pm.getOrCreatePeerLocked(invID, invUID, false)
	// Initiator owns the automatic backoff schedule, so an explicit inbound offer is safe to answer.
	if p.localCID != 0 {
		delete(pm.peersByConnID, p.localCID)
	}
	p.stopPunchLocked()
	p.zeroKeys()
	p.psid = msg.PSID
	p.localCID = pm.allocConnIDLocked(invID)
	p.remoteCID = msg.CID32
	p.txMACKey = txKey
	p.rxMACKey = rxKey
	p.keysReady = true
	p.localCands = localCands
	p.remoteCands = remoteCands
	p.localNAT = natType
	p.localDelta = delta
	p.remoteNAT = NATMappingType(msg.NAT)
	p.remoteDelta = msg.Delta
	p.trickleSent = false
	p.candsDirty = false
	p.bestVerified = nil
	p.predictPortsTried = 0
	p.predictPacketsSent = 0
	p.probesSent = 0
	p.probesRecv = 0
	p.probeAcksRecv = 0
	p.state = P2PStateReadyWait
	p.stateSince = pm.nowFn()
	encoded := make([]string, 0, len(localCands))
	for _, c := range localCands {
		encoded = append(encoded, c.Encode())
	}
	answer = P2PControlMessage{
		Op:    P2POpAnswer,
		V:     P2PProtocolVersion,
		PSID:  msg.PSID,
		VSID:  vsid,
		EPKFP: epkFP,
		CID32: p.localCID,
		NAT:   string(natType),
		Delta: delta,
		C:     encoded,
		TS:    pm.nowFn().UnixMilli(),
	}
	pm.mu.Unlock()

	if err := pm.sendP2PControl(ctx, invID, answer); err != nil {
		pm.logf("[p2p] send p2p_answer failed (peer=%d): %v", invID, err)
		pm.demotePeerToFallback(invID, "answer_send_failed")
	}
}

func (pm *P2PManager) handleAnswer(ctx context.Context, invID protocol.ClientId, invUID protocol.Uid, msg P2PControlMessage) {
	remoteCands := decodeCandidateList(msg.C)

	var goMsg P2PControlMessage
	var owd time.Duration
	pm.mu.Lock()
	p, ok := pm.peers[invID]
	if !ok || p.uid != invUID || !p.initiator || p.psid != msg.PSID || p.state != P2PStateSignaling {
		pm.mu.Unlock()
		pm.ctrlDropped.Add(1)
		return
	}
	p.remoteCID = msg.CID32
	p.remoteCands = remoteCands
	p.remoteNAT = NATMappingType(msg.NAT)
	p.remoteDelta = msg.Delta
	p.state = P2PStateReadyWait
	p.stateSince = pm.nowFn()

	owd = 60 * time.Millisecond
	goMsg = P2PControlMessage{
		Op:   P2POpGo,
		V:    P2PProtocolVersion,
		PSID: p.psid,
		GoMs: int(owd.Milliseconds()),
		TS:   pm.nowFn().UnixMilli(),
	}
	pm.mu.Unlock()

	if err := pm.sendP2PControl(ctx, invID, goMsg); err != nil {
		pm.logf("[p2p] send p2p_go failed (peer=%d): %v", invID, err)
		pm.demotePeerToFallback(invID, "go_send_failed")
		return
	}
	pm.schedulePunchStart(invID, owd)
}

func (pm *P2PManager) handleTrickleCand(invID protocol.ClientId, invUID protocol.Uid, msg P2PControlMessage) {
	extra := decodeCandidateList(msg.C)
	if len(extra) == 0 {
		return
	}
	type immediateProbe struct {
		addr netip.AddrPort
		pkt  []byte
	}
	var probes []immediateProbe
	var sock *P2PSocket

	pm.mu.Lock()
	p, ok := pm.peers[invID]
	if !ok || p.uid != invUID || p.psid != msg.PSID {
		pm.mu.Unlock()
		return
	}
	seen := make(map[netip.AddrPort]bool, len(p.remoteCands))
	for _, c := range p.remoteCands {
		seen[c.Addr] = true
	}
	now := pm.nowFn()
	txMs := uint32(now.UnixMilli() & 0xFFFFFFFF)
	added := 0
	for _, c := range extra {
		if seen[c.Addr] || len(p.remoteCands) >= MaxP2PCandidates+MaxP2PTrickleCandidates {
			continue
		}
		seen[c.Addr] = true
		p.remoteCands = append(p.remoteCands, c)
		added++
		if p.punchRunning && p.keysReady && p.remoteCID != 0 {
			nonce := randomNonce64()
			p.pendingProbes[nonce] = pendingProbe{
				target: c.Addr,
				sentAt: now,
				cand:   c,
			}
			probes = append(probes, immediateProbe{
				addr: c.Addr,
				pkt:  EncodeWVP1Probe(nil, p.txMACKey, p.remoteCID, nonce, uint32(c.Priority), txMs, p.initiator),
			})
		}
	}
	if added > 0 {
		p.candsDirty = true
	}
	sock = pm.sock
	pm.mu.Unlock()

	if sock != nil {
		for _, pr := range probes {
			_ = sock.WriteTo(pr.pkt, pr.addr)
		}
	}
}

func (pm *P2PManager) handleGo(invID protocol.ClientId, invUID protocol.Uid, msg P2PControlMessage) {
	pm.mu.Lock()
	p, ok := pm.peers[invID]
	if !ok || p.uid != invUID || p.initiator || p.psid != msg.PSID {
		pm.mu.Unlock()
		return
	}
	if p.state != P2PStateReadyWait {
		pm.mu.Unlock()
		return
	}
	pm.mu.Unlock()
	pm.schedulePunchStart(invID, 0)
}

func (pm *P2PManager) schedulePunchStart(peerID protocol.ClientId, delay time.Duration) {
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.punchRunning || !p.keysReady {
		pm.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	p.punchStop = stopCh
	p.punchRunning = true
	p.state = P2PStatePunching
	pm.mu.Unlock()

	pm.wg.Add(1)
	go func() {
		defer pm.wg.Done()
		if delay > 0 {
			t := time.NewTimer(delay)
			select {
			case <-t.C:
			case <-stopCh:
				t.Stop()
				return
			}
		}
		pm.runPunchLoop(peerID, stopCh)
	}()
}

func (pm *P2PManager) buildProbePlanLocked(p *p2pPeerSession) (pairs []CandidatePair, predictTargets []Candidate, window time.Duration, fastFail bool) {
	allPairs := PairCandidates(p.localCands, p.remoteCands, pm.cfg.allowHostV4())
	dualSym := p.localNAT == NATTypeSym && p.remoteNAT == NATTypeSym
	if dualSym {
		// Skip WAN IPv4 blind guessing; only attempt LAN / IPv6 / UPnP.
		for _, pair := range allPairs {
			if pair.SameLAN || pair.Remote.Type == CandHostV6 || pair.Remote.Type == CandUPnP || pair.Local.Type == CandUPnP {
				pairs = append(pairs, pair)
			}
		}
		if len(pairs) == 0 {
			return nil, nil, 0, true
		}
		return pairs, nil, pm.cfg.DualSymTimeout, false
	}

	// Bounded cone/open <-> sym port prediction (hard-capped at <=32 ports, <=64 packets, <=50 pps).
	// Anchor at the highest observed STUN port (when delta > 0) or lowest (when delta < 0) so all
	// 32 prediction slots cover fresh future ports rather than re-probing already-included STUN ports.
	if (p.localNAT == NATTypeCone || p.localNAT == NATTypeOpen) && p.remoteNAT == NATTypeSym && p.remoteDelta != 0 && absInt(p.remoteDelta) <= 16 {
		var baseSRFLX *Candidate
		for i := range p.remoteCands {
			if p.remoteCands[i].Type != CandSRFLX || !p.remoteCands[i].Addr.Addr().Unmap().Is4() {
				continue
			}
			if baseSRFLX == nil ||
				(p.remoteDelta > 0 && p.remoteCands[i].Addr.Port() > baseSRFLX.Addr.Port()) ||
				(p.remoteDelta < 0 && p.remoteCands[i].Addr.Port() < baseSRFLX.Addr.Port()) {
				baseSRFLX = &p.remoteCands[i]
			}
		}
		if baseSRFLX != nil {
			ip := baseSRFLX.Addr.Addr().Unmap()
			basePort := int(baseSRFLX.Addr.Port())
			for k := 1; k <= pm.cfg.MaxPredictPorts; k++ {
				port := basePort + k*p.remoteDelta
				if port <= 0 || port > 65535 {
					break
				}
				predictTargets = append(predictTargets, Candidate{
					Type:     CandSRFLX,
					Addr:     netip.AddrPortFrom(ip, uint16(port)),
					Priority: PrioSRFLX - 1,
				})
			}
		}
	}
	return allPairs, predictTargets, pm.cfg.PunchWindow, false
}

func (pm *P2PManager) runPunchLoop(peerID protocol.ClientId, stopCh chan struct{}) {
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || !p.keysReady {
		pm.mu.Unlock()
		return
	}
	pairs, predictTargets, window, fastFail := pm.buildProbePlanLocked(p)
	remoteCID := p.remoteCID
	txKey := p.txMACKey
	initiator := p.initiator
	sock := pm.sock
	pm.mu.Unlock()

	if fastFail {
		pm.demotePeerToFallback(peerID, "dual_sym_no_bypass")
		return
	}
	if sock == nil || (len(pairs) == 0 && len(predictTargets) == 0) {
		pm.demotePeerToFallback(peerID, "no_candidate_pairs")
		return
	}

	start := pm.nowFn()
	deadline := start.Add(window)
	predictGap := time.Duration(float64(time.Second) / pm.cfg.MaxPredictPPS)
	if predictGap < 20*time.Millisecond {
		predictGap = 20 * time.Millisecond
	}

	predictRound := 0
	sendRound := func() {
		now := pm.nowFn()
		txMs := uint32(now.UnixMilli() & 0xFFFFFFFF)
		var buf [64]byte

		pm.mu.Lock()
		if p, ok := pm.peers[peerID]; ok && p.candsDirty {
			p.candsDirty = false
			updatedPairs, updatedPredict, _, _ := pm.buildProbePlanLocked(p)
			pairs = updatedPairs
			if len(predictTargets) == 0 && len(updatedPredict) > 0 {
				predictTargets = updatedPredict
			}
		}
		pm.mu.Unlock()

		for _, pair := range pairs {
			nonce := randomNonce64()
			pm.mu.Lock()
			p, ok := pm.peers[peerID]
			if !ok || p.state == P2PStateEstablished || p.state == P2PStateClosed {
				pm.mu.Unlock()
				return
			}
			p.probesSent++
			p.pendingProbes[nonce] = pendingProbe{
				target:  pair.Remote.Addr,
				sentAt:  now,
				cand:    pair.Remote,
				sameLAN: pair.SameLAN,
			}
			pm.mu.Unlock()
			pkt := EncodeWVP1Probe(buf[:], txKey, remoteCID, nonce, uint32(pair.Priority), txMs, initiator)
			_ = sock.WriteTo(pkt, pair.Remote.Addr)
		}

		// Send bounded prediction wave (strictly capped at <=32 ports, <=64 total packets, <=50 pps).
		if len(predictTargets) > 0 && predictRound < 2 {
			predictRound++
			for _, cand := range predictTargets {
				select {
				case <-stopCh:
					return
				default:
				}
				nonce := randomNonce64()
				pm.mu.Lock()
				p, ok := pm.peers[peerID]
				if !ok || p.state == P2PStateEstablished || p.state == P2PStateClosed {
					pm.mu.Unlock()
					return
				}
				if p.predictPacketsSent >= pm.cfg.MaxPredictPackets {
					pm.mu.Unlock()
					break
				}
				if predictRound == 1 {
					p.predictPortsTried++
				}
				p.predictPacketsSent++
				p.probesSent++
				p.pendingProbes[nonce] = pendingProbe{
					target: cand.Addr,
					sentAt: pm.nowFn(),
					cand:   cand,
				}
				pm.mu.Unlock()
				pkt := EncodeWVP1Probe(buf[:], txKey, remoteCID, nonce, uint32(cand.Priority), txMs, initiator)
				_ = sock.WriteTo(pkt, cand.Addr)

				t := time.NewTimer(predictGap)
				select {
				case <-t.C:
				case <-stopCh:
					t.Stop()
					return
				}
			}
		}
	}

	// Immediate first round, then 50ms for first 500ms, then 200ms until deadline.
	sendRound()
	for {
		now := pm.nowFn()
		if !now.Before(deadline) {
			break
		}
		pm.mu.Lock()
		p, ok := pm.peers[peerID]
		done := !ok || p.state == P2PStateEstablished || p.state == P2PStateClosed || p.state == P2PStateFallback
		pm.mu.Unlock()
		if done {
			return
		}
		interval := 200 * time.Millisecond
		if now.Sub(start) < 500*time.Millisecond {
			interval = 50 * time.Millisecond
		}
		t := time.NewTimer(interval)
		select {
		case <-t.C:
		case <-stopCh:
			t.Stop()
			return
		}
		sendRound()
	}

	pm.mu.Lock()
	p, ok = pm.peers[peerID]
	stillTrying := ok && (p.state == P2PStatePunching || p.state == P2PStateVerifying || p.state == P2PStateReadyWait)
	pm.mu.Unlock()
	if stillTrying {
		pm.demotePeerToFallback(peerID, "punch_timeout")
	}
}

func (pm *P2PManager) handleInboundWVP1(pkt []byte, from netip.AddrPort) {
	connID, ok := ParseWVP1ConnID(pkt)
	if !ok {
		return
	}
	now := pm.nowFn()

	pm.mu.Lock()
	peerID, ok := pm.peersByConnID[connID]
	if !ok {
		pm.mu.Unlock()
		pm.unknownConnID.Add(1)
		return
	}
	p, ok := pm.peers[peerID]
	if !ok || !p.keysReady {
		pm.mu.Unlock()
		pm.unknownConnID.Add(1)
		return
	}
	rxKey := p.rxMACKey
	txKey := p.txMACKey
	remoteCID := p.remoteCID
	sock := pm.sock
	pm.mu.Unlock()

	hdr, body, err := DecodeAndVerifyWVP1(pkt, rxKey)
	if err != nil {
		pm.authDrops.Add(1)
		pm.mu.Lock()
		if p, ok := pm.peers[peerID]; ok {
			p.authDrops++
		}
		pm.mu.Unlock()
		return
	}

	switch hdr.Type {
	case WVP1TypeProbe:
		pm.handleWVP1Probe(peerID, hdr, body, from, txKey, remoteCID, sock, now)
	case WVP1TypeProbeAck:
		pm.handleWVP1ProbeAck(peerID, hdr, body, from, now)
	case WVP1TypeNominate:
		pm.handleWVP1Nominate(peerID, hdr, from, txKey, remoteCID, sock, now)
	case WVP1TypeKeepalive:
		pm.handleWVP1Keepalive(peerID, hdr, body, from, txKey, remoteCID, sock, now)
	case WVP1TypeKeepaliveAck:
		pm.handleWVP1KeepaliveAck(peerID, hdr, body, from, now)
	case WVP1TypePMTUDProbe:
		pm.handleWVP1PMTUDProbe(peerID, hdr, body, from, txKey, remoteCID, sock)
	case WVP1TypePMTUDAck:
		pm.handleWVP1PMTUDAck(peerID, hdr, body)
	case WVP1TypeClose:
		pm.mu.Lock()
		p, ok := pm.peers[peerID]
		if !ok || !p.rxSeqWin.CheckAndCommit(hdr.Seq) {
			pm.mu.Unlock()
			return
		}
		pm.mu.Unlock()
		pm.demotePeerToFallback(peerID, "wvp1_close")
	}
}

func (pm *P2PManager) handleWVP1Probe(peerID protocol.ClientId, hdr WVP1Header, body []byte, from netip.AddrPort, txKey [GroupKeySize]byte, remoteCID uint32, sock *P2PSocket, now time.Time) {
	if len(body) < 8 || sock == nil {
		return
	}
	txMs := binary.BigEndian.Uint32(body[4:8])

	var reverseProbe []byte
	var startRebind bool
	var rebindPkt []byte
	var needPunchStart bool
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || remoteCID == 0 {
		pm.mu.Unlock()
		return
	}
	// Per-source rate limit (<=10 pps) against probe amplification/flood.
	srcIP := from.Addr().Unmap()
	bucket := p.probeRespBuckets[srcIP]
	if bucket == nil {
		bucket = NewTokenBucket(pm.cfg.MaxProbeRespPPS, pm.cfg.MaxProbeRespPPS, now)
		p.probeRespBuckets[srcIP] = bucket
	}
	if !bucket.Allow(1, now) {
		pm.mu.Unlock()
		return
	}
	p.probesRecv++

	// Peer-reflexive address learning during punching.
	if p.state == P2PStatePunching || p.state == P2PStateVerifying || p.state == P2PStateReadyWait {
		if !hasCandidateAddr(p.remoteCands, from) && p.prflxLearned < p2pMaxPRFLXCandidates {
			p.prflxLearned++
			p.remoteCands = append(p.remoteCands, Candidate{Type: CandPRFLX, Addr: from, Priority: PrioPRFLX})
			nonce := randomNonce64()
			p.pendingProbes[nonce] = pendingProbe{
				target: from,
				sentAt: now,
				cand:   Candidate{Type: CandPRFLX, Addr: from, Priority: PrioPRFLX},
			}
			reverseProbe = EncodeWVP1Probe(nil, txKey, remoteCID, nonce, PrioPRFLX, uint32(now.UnixMilli()&0xFFFFFFFF), p.initiator)
		}
		if p.state == P2PStateReadyWait && !p.punchRunning {
			// Ensure responder starts replying probes even if p2p_go lagged behind.
			needPunchStart = true
		}
	} else if p.state == P2PStateEstablished && from != p.activeAddr && !p.rebindInFlight {
		startRebind = true
		p.rebindInFlight = true
		p.rebindCandidate = from
		p.rebindNonce = randomNonce64()
		p.pendingProbes[p.rebindNonce] = pendingProbe{target: from, sentAt: now, isRebind: true}
		rebindPkt = EncodeWVP1Probe(nil, txKey, remoteCID, p.rebindNonce, PrioPRFLX, uint32(now.UnixMilli()&0xFFFFFFFF), p.initiator)
	}
	pm.mu.Unlock()

	var ackBuf [64]byte
	ack := EncodeWVP1ProbeAck(ackBuf[:], txKey, remoteCID, hdr.Seq, txMs, from)
	_ = sock.WriteTo(ack, from)
	if len(reverseProbe) > 0 {
		_ = sock.WriteTo(reverseProbe, from)
	}
	if startRebind && len(rebindPkt) > 0 {
		_ = sock.WriteTo(rebindPkt, from)
	}
	if needPunchStart {
		pm.schedulePunchStart(peerID, 0)
	}
}

func (pm *P2PManager) handleWVP1ProbeAck(peerID protocol.ClientId, hdr WVP1Header, body []byte, from netip.AddrPort, now time.Time) {
	_, _, ok := ParseWVP1ProbeAck(body)
	if !ok {
		return
	}

	var changed *PeerPathInfo
	var startNominate bool
	pm.mu.Lock()
	p, exists := pm.peers[peerID]
	if !exists {
		pm.mu.Unlock()
		return
	}
	pp, found := p.pendingProbes[hdr.Seq]
	if !found {
		pm.mu.Unlock()
		return
	}
	delete(p.pendingProbes, hdr.Seq)
	p.probeAcksRecv++
	rtt := now.Sub(pp.sentAt)
	if rtt < 0 {
		rtt = 0
	}

	if pp.isRebind {
		// Rebind succeeds ONLY if the response came back from the exact challenged newAddr.
		if from == pp.target && p.rebindInFlight && hdr.Seq == p.rebindNonce {
			p.activeAddr = from
			p.directRTT = rtt
			p.lastRecv = now
			p.rebindInFlight = false
			p.rebindSuccesses++
			p.pathGen++
			p.state = P2PStateEstablished
			pm.publishRoutesLocked()
			info := PeerPathInfo{ClientID: peerID, Mode: p.pathMode, MaxPayload: p.maxPayload, DirectRTT: rtt}
			changed = &info
		} else {
			p.rebindRejects++
		}
		pm.mu.Unlock()
		if changed != nil {
			pm.emitPathChanged(*changed)
		}
		return
	}

	if p.state == P2PStateEstablished || p.state == P2PStateClosed || p.state == P2PStateFallback {
		pm.mu.Unlock()
		return
	}

	p.lastRecv = now
	mode := pathModeForCandidate(pp.cand, pp.sameLAN)
	vc := &verifiedCandidate{
		addr:    from,
		mode:    mode,
		prio:    pp.cand.Priority,
		rtt:     rtt,
		sameLAN: pp.sameLAN,
	}
	if p.bestVerified == nil || vc.sameLAN && !p.bestVerified.sameLAN || (vc.sameLAN == p.bestVerified.sameLAN && vc.rtt < p.bestVerified.rtt) {
		p.bestVerified = vc
	}
	p.state = P2PStateVerifying
	if p.initiator {
		if p.bestVerified.sameLAN {
			startNominate = true
		} else if p.nominateTimer == nil {
			p.nominateTimer = time.AfterFunc(150*time.Millisecond, func() {
				pm.nominatePeer(peerID)
			})
		}
	}
	pm.mu.Unlock()

	if startNominate {
		pm.nominatePeer(peerID)
	}
}

func (pm *P2PManager) nominatePeer(peerID protocol.ClientId) {
	var info PeerPathInfo
	var nomPkt []byte
	var addr netip.AddrPort
	var sock *P2PSocket
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || !p.initiator || p.bestVerified == nil || p.state == P2PStateEstablished || p.state == P2PStateClosed {
		pm.mu.Unlock()
		return
	}
	if !p.lastFallback.IsZero() && pm.nowFn().Sub(p.lastFallback) < pm.cfg.HysteresisCooldown {
		pm.mu.Unlock()
		return
	}
	p.stopPunchLocked()
	p.pathGen++
	p.activeAddr = p.bestVerified.addr
	p.pathMode = p.bestVerified.mode
	p.directRTT = p.bestVerified.rtt
	p.maxPayload = pm.cfg.PMTUDFloor
	p.lastRecv = pm.nowFn()
	p.fastProbes = 0
	p.backoffFailures = 0
	p.backoffLocked = false
	p.nextRetryAt = time.Time{}
	p.fallbackReason = ""
	p.state = P2PStateEstablished
	p.pmtudOK = false
	addr = p.activeAddr
	sock = pm.sock
	nomPkt = EncodeWVP1Nominate(nil, p.txMACKey, p.remoteCID, p.nextSeq(), p.pathGen, uint16(p.maxPayload))
	pm.publishRoutesLocked()
	info = PeerPathInfo{ClientID: peerID, Mode: p.pathMode, MaxPayload: p.maxPayload, DirectRTT: p.directRTT}
	pm.mu.Unlock()

	if sock != nil {
		_ = sock.WriteTo(nomPkt, addr)
	}
	pm.emitPathChanged(info)
	pm.startPMTUD(peerID)
}

func (pm *P2PManager) handleWVP1Nominate(peerID protocol.ClientId, hdr WVP1Header, from netip.AddrPort, txKey [GroupKeySize]byte, remoteCID uint32, sock *P2PSocket, now time.Time) {
	var changed *PeerPathInfo
	var ack []byte
	var runPMTUD bool
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.initiator || !p.rxSeqWin.CheckAndCommit(hdr.Seq) {
		pm.mu.Unlock()
		return
	}
	if p.state != P2PStateEstablished {
		if !p.lastFallback.IsZero() && now.Sub(p.lastFallback) < pm.cfg.HysteresisCooldown {
			pm.mu.Unlock()
			return
		}
		p.stopPunchLocked()
		p.activeAddr = from
		if p.bestVerified != nil {
			p.pathMode = p.bestVerified.mode
			p.directRTT = p.bestVerified.rtt
		} else if from.Addr().Unmap().Is6() {
			p.pathMode = PathP2PV6
		} else if IsPrivateIPv4(from.Addr().Unmap()) {
			p.pathMode = PathP2PLAN
		} else {
			p.pathMode = PathP2PUDP
		}
		p.maxPayload = pm.cfg.PMTUDFloor
		p.lastRecv = now
		p.fastProbes = 0
		p.backoffFailures = 0
		p.backoffLocked = false
		p.nextRetryAt = time.Time{}
		p.fallbackReason = ""
		p.state = P2PStateEstablished
		p.pmtudOK = false
		pm.publishRoutesLocked()
		info := PeerPathInfo{ClientID: peerID, Mode: p.pathMode, MaxPayload: p.maxPayload, DirectRTT: p.directRTT}
		changed = &info
		runPMTUD = true
	}
	ack = EncodeWVP1Keepalive(nil, txKey, remoteCID, p.nextSeq(), uint32(now.UnixMilli()&0xFFFFFFFF), true)
	pm.mu.Unlock()

	if sock != nil && len(ack) > 0 {
		_ = sock.WriteTo(ack, from)
	}
	if changed != nil {
		pm.emitPathChanged(*changed)
	}
	if runPMTUD {
		pm.startPMTUD(peerID)
	}
}

func (pm *P2PManager) handleWVP1Keepalive(peerID protocol.ClientId, hdr WVP1Header, body []byte, from netip.AddrPort, txKey [GroupKeySize]byte, remoteCID uint32, sock *P2PSocket, now time.Time) {
	if len(body) < 4 || sock == nil {
		return
	}
	txMs := binary.BigEndian.Uint32(body[0:4])
	var ack []byte
	var rebindPkt []byte
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || !p.rxSeqWin.CheckAndCommit(hdr.Seq) {
		pm.mu.Unlock()
		return
	}
	if p.state == P2PStateEstablished && from != p.activeAddr {
		if !p.rebindInFlight {
			p.rebindInFlight = true
			p.rebindCandidate = from
			p.rebindNonce = randomNonce64()
			p.pendingProbes[p.rebindNonce] = pendingProbe{target: from, sentAt: now, isRebind: true}
			rebindPkt = EncodeWVP1Probe(nil, txKey, remoteCID, p.rebindNonce, PrioPRFLX, uint32(now.UnixMilli()&0xFFFFFFFF), p.initiator)
		}
		pm.mu.Unlock()
		if len(rebindPkt) > 0 {
			_ = sock.WriteTo(rebindPkt, from)
		}
		return
	}
	p.lastRecv = now
	p.fastProbes = 0
	ack = EncodeWVP1Keepalive(nil, txKey, remoteCID, p.nextSeq(), txMs, true)
	pm.mu.Unlock()
	_ = sock.WriteTo(ack, from)
}

func (pm *P2PManager) handleWVP1KeepaliveAck(peerID protocol.ClientId, hdr WVP1Header, body []byte, from netip.AddrPort, now time.Time) {
	if len(body) < 4 {
		return
	}
	echoMs := binary.BigEndian.Uint32(body[0:4])
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || !p.rxSeqWin.CheckAndCommit(hdr.Seq) {
		pm.mu.Unlock()
		return
	}
	if p.state == P2PStateEstablished && from != p.activeAddr {
		pm.mu.Unlock()
		return
	}
	p.lastRecv = now
	p.fastProbes = 0
	nowMs := uint32(now.UnixMilli() & 0xFFFFFFFF)
	if nowMs >= echoMs && nowMs-echoMs < 30000 {
		p.directRTT = time.Duration(nowMs-echoMs) * time.Millisecond
		pm.publishRoutesLocked()
	}
	pm.mu.Unlock()
}

func (pm *P2PManager) handleWVP1PMTUDProbe(peerID protocol.ClientId, hdr WVP1Header, body []byte, from netip.AddrPort, txKey [GroupKeySize]byte, remoteCID uint32, sock *P2PSocket) {
	if len(body) < 2 || sock == nil {
		return
	}
	acked := binary.BigEndian.Uint16(body[0:2])
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.state != P2PStateEstablished || !p.rxSeqWin.CheckAndCommit(hdr.Seq) {
		pm.mu.Unlock()
		return
	}
	seq := p.nextSeq()
	pm.mu.Unlock()
	// Always respond with strictly 36 B PMTUD_ACK (anti-amplification <0.03x).
	var buf [WVP1PMTUDAckSize]byte
	ack := EncodeWVP1PMTUDAck(buf[:], txKey, remoteCID, seq, acked)
	_ = sock.WriteTo(ack, from)
}

func (pm *P2PManager) handleWVP1PMTUDAck(peerID protocol.ClientId, hdr WVP1Header, body []byte) {
	if len(body) < 2 {
		return
	}
	acked := int(binary.BigEndian.Uint16(body[0:2]))
	var changed *PeerPathInfo
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.state != P2PStateEstablished || !p.rxSeqWin.CheckAndCommit(hdr.Seq) {
		pm.mu.Unlock()
		return
	}
	if acked >= pm.cfg.PMTUDProbeSize && p.maxPayload < pm.cfg.PMTUDPromoted {
		p.maxPayload = pm.cfg.PMTUDPromoted
		p.pmtudOK = true
		pm.publishRoutesLocked()
		info := PeerPathInfo{ClientID: peerID, Mode: p.pathMode, MaxPayload: p.maxPayload, DirectRTT: p.directRTT}
		changed = &info
	}
	pm.mu.Unlock()
	if changed != nil {
		pm.emitPathChanged(*changed)
	}
}

func (pm *P2PManager) startPMTUD(peerID protocol.ClientId) {
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.state != P2PStateEstablished || p.pmtudRunning || pm.sock == nil {
		pm.mu.Unlock()
		return
	}
	p.pmtudRunning = true
	addr := p.activeAddr
	txKey := p.txMACKey
	remoteCID := p.remoteCID
	sock := pm.sock
	pm.mu.Unlock()

	pm.wg.Add(1)
	go func() {
		defer pm.wg.Done()
		defer func() {
			pm.mu.Lock()
			if p, ok := pm.peers[peerID]; ok {
				p.pmtudRunning = false
			}
			pm.mu.Unlock()
		}()
		_ = sock.SetDF(true)
		defer func() { _ = sock.SetDF(false) }()

		for i := 0; i < pm.cfg.PMTUDAttempts; i++ {
			pm.mu.Lock()
			p, ok := pm.peers[peerID]
			if !ok || p.state != P2PStateEstablished || p.pmtudOK {
				pm.mu.Unlock()
				return
			}
			seq := p.nextSeq()
			pm.mu.Unlock()

			pkt, err := EncodeWVP1PMTUDProbe(txKey, remoteCID, seq, pm.cfg.PMTUDProbeSize)
			if err != nil {
				return
			}
			_ = sock.WriteTo(pkt, addr)
			t := time.NewTimer(150 * time.Millisecond)
			select {
			case <-t.C:
			case <-pm.closeCh:
				t.Stop()
				return
			}
		}
	}()
}

// DemotePMTU degrades a peer from promoted 1306 B back to the 1200 B floor upon blackhole detection.
func (pm *P2PManager) DemotePMTU(peerID protocol.ClientId) {
	var changed *PeerPathInfo
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if ok && p.state == P2PStateEstablished && p.maxPayload > pm.cfg.PMTUDFloor {
		p.maxPayload = pm.cfg.PMTUDFloor
		p.pmtudOK = false
		pm.publishRoutesLocked()
		info := PeerPathInfo{ClientID: peerID, Mode: p.pathMode, MaxPayload: p.maxPayload, DirectRTT: p.directRTT}
		changed = &info
	}
	pm.mu.Unlock()
	if changed != nil {
		pm.emitPathChanged(*changed)
	}
}

func (pm *P2PManager) handleInboundWVL1(pkt []byte, from netip.AddrPort) {
	amap := *pm.byAddr.Load()
	fromID, ok := amap[from]
	if !ok {
		return
	}
	now := pm.nowFn()
	if pm.vlanMgr != nil && pm.vlanMgr.ConsumeFrame(fromID, pkt, now) {
		pm.mu.Lock()
		if p, exists := pm.peers[fromID]; exists && p.state == P2PStateEstablished && p.activeAddr == from {
			p.lastRecv = now
			p.fastProbes = 0
		}
		pm.mu.Unlock()
	}
}

func (pm *P2PManager) handleInboundWVS1(pkt []byte, from netip.AddrPort) {
	amap := *pm.byAddr.Load()
	fromID, ok := amap[from]
	if !ok {
		return
	}
	pm.magicMu.RLock()
	handlers := pm.magicHandlers[WVS1Magic]
	if len(handlers) == 0 {
		pm.magicMu.RUnlock()
		return
	}
	fns := make([]func(protocol.ClientId, []byte, time.Time), 0, len(handlers))
	for _, fn := range handlers {
		fns = append(fns, fn)
	}
	pm.magicMu.RUnlock()

	cp := append([]byte(nil), pkt...)
	now := pm.nowFn()
	for _, fn := range fns {
		fn(fromID, cp, now)
	}
}

func (pm *P2PManager) notifySendError(peerID protocol.ClientId, _ error) {
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.state != P2PStateEstablished {
		pm.mu.Unlock()
		return
	}
	// Trigger fast probe sequence on next Maintain tick.
	p.lastRecv = pm.nowFn().Add(-pm.cfg.KeepaliveInterval - time.Millisecond)
	pm.mu.Unlock()
}

func (pm *P2PManager) demotePeerToFallback(peerID protocol.ClientId, reason string) {
	var changed *PeerPathInfo
	now := pm.nowFn()
	pm.mu.Lock()
	p, ok := pm.peers[peerID]
	if !ok || p.state == P2PStateClosed {
		pm.mu.Unlock()
		return
	}
	wasDirect := p.state == P2PStateEstablished && p.pathMode.IsP2P()
	p.stopPunchLocked()
	p.activeAddr = netip.AddrPort{}
	p.pathMode = PathWhisper
	p.maxPayload = 0
	p.directRTT = 0
	p.rebindInFlight = false
	p.pmtudOK = false
	p.state = P2PStateFallback
	p.lastFallback = now
	p.fallbackReason = reason

	p.backoffFailures++
	if p.backoffFailures >= p2pMaxBackoffFailures {
		p.backoffLocked = true
		p.nextRetryAt = time.Time{}
	} else {
		idx := p.backoffFailures - 1
		if idx >= len(pm.cfg.BackoffSchedule) {
			idx = len(pm.cfg.BackoffSchedule) - 1
		}
		base := pm.cfg.BackoffSchedule[idx]
		p.nextRetryAt = now.Add(jitter20(base))
	}
	pm.publishRoutesLocked()
	if wasDirect {
		info := PeerPathInfo{ClientID: peerID, Mode: PathWhisper}
		changed = &info
	}
	pm.mu.Unlock()

	if changed != nil {
		pm.emitPathChanged(*changed)
	}
}

func jitter20(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	var b [1]byte
	_, _ = rand.Read(b[:])
	// Map 0..255 to [0.8, 1.2].
	factor := 0.8 + 0.4*(float64(b[0])/255.0)
	return time.Duration(float64(d) * factor)
}

// Maintain runs keepalives (15s), fast disconnect probes (1s x 3), and backoff retries.
func (pm *P2PManager) Maintain(ctx context.Context) {
	if !pm.enabled.Load() || pm.closed.Load() {
		return
	}
	now := pm.nowFn()
	type probeSend struct {
		addr netip.AddrPort
		pkt  []byte
	}
	var sends []probeSend
	var demote []protocol.ClientId
	var retries []protocol.ClientId

	pm.mu.Lock()
	sock := pm.sock
	upnp := pm.liveUPnP
	for id, p := range pm.peers {
		switch p.state {
		case P2PStateGathering, P2PStateSignaling, P2PStateReadyWait:
			if !p.stateSince.IsZero() && now.Sub(p.stateSince) >= pm.cfg.SignalingTimeout {
				demote = append(demote, id)
			}
		case P2PStateEstablished:
			silence := now.Sub(p.lastRecv)
			if silence < pm.cfg.KeepaliveInterval {
				continue
			}
			if p.fastProbes >= pm.cfg.FastProbeCount {
				demote = append(demote, id)
				continue
			}
			p.fastProbes++
			if sock != nil && p.activeAddr.IsValid() && p.remoteCID != 0 {
				pkt := EncodeWVP1Keepalive(nil, p.txMACKey, p.remoteCID, p.nextSeq(), uint32(now.UnixMilli()&0xFFFFFFFF), false)
				sends = append(sends, probeSend{addr: p.activeAddr, pkt: pkt})
			}
		case P2PStateFallback:
			if !p.backoffLocked && !p.nextRetryAt.IsZero() && !now.Before(p.nextRetryAt) && p.initiator {
				retries = append(retries, id)
			}
		}
	}
	pm.mu.Unlock()

	if upnp != nil {
		upnp.MaybeRenew(ctx)
	}
	if sock != nil {
		for _, s := range sends {
			_ = sock.WriteTo(s.pkt, s.addr)
		}
	}
	for _, id := range demote {
		reason := "keepalive_timeout"
		pm.mu.Lock()
		if p, ok := pm.peers[id]; ok && (p.state == P2PStateGathering || p.state == P2PStateSignaling || p.state == P2PStateReadyWait) {
			reason = "signaling_timeout"
		}
		pm.mu.Unlock()
		pm.demotePeerToFallback(id, reason)
	}
	for _, id := range retries {
		pm.OnPeerReady(ctx, id)
	}
}

func summarizeCandidates(list []Candidate) string {
	if len(list) == 0 {
		return "none"
	}
	var n6, nh, nu, ns, nv, np int
	for _, c := range list {
		switch c.Type {
		case CandHostV6:
			n6++
		case CandHostV4:
			nh++
		case CandUPnP:
			nu++
		case CandSRFLX:
			ns++
		case CandVPNV4:
			nv++
		case CandPRFLX:
			np++
		}
	}
	return fmt.Sprintf("6:%d,h:%d,u:%d,s:%d,v:%d,p:%d", n6, nh, nu, ns, nv, np)
}

func hasCandidateAddr(list []Candidate, ap netip.AddrPort) bool {
	for _, c := range list {
		if c.Addr == ap {
			return true
		}
	}
	return false
}

// Verify identity helper compile-time check.
var _ = (*ts3crypto.Identity)(nil)
