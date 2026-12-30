//go:build !android && !ios

package screenshare

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

const (
	minViewerIDRCoolDown = 1000 * time.Millisecond
	minSharerIDRCoolDown = 800 * time.Millisecond
	viewerStatsInterval  = 2 * time.Second
	staticIdleRefeed     = 150 * time.Millisecond
	resizeDebounceDur    = 300 * time.Millisecond
)

var (
	// ErrNotInVLAN indicates screen sharing was attempted without an active _vlan session.
	ErrNotInVLAN = errors.New("screenshare: VLAN session is not active")
	// ErrAlreadySharing indicates another peer is already sharing under the Whisper soft limit.
	ErrAlreadySharing = errors.New("screenshare: another member is already sharing in compatible channel")
	// ErrNoActiveSharer indicates watch was requested for a peer with no active share announcement.
	ErrNoActiveSharer = errors.New("screenshare: peer is not sharing")
)

// Host connects Manager to the TS3 client control plane and VLAN status.
type Host interface {
	CurrentChannelID() protocol.ChannelId
	OwnClientID() protocol.ClientId
	OwnUID() protocol.Uid
	Identity() *ts3crypto.Identity
	PeerInCurrentChannel(clientID protocol.ClientId) (protocol.Uid, bool)
	SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error
	VLANActiveBPS() uint64
	PingRTTMs() int
}

// CodecFactory abstracts capture, encoder, and decoder creation for unit/mock testing.
type CodecFactory struct {
	ListSources func(ctx context.Context) ([]CaptureSource, error)
	StartCap    func(ctx context.Context, isWindow bool, sourceID uint64, fps int, hideCursor bool) (Capturer, error)
	NewEncoder  func(cfg EncoderConfig) (Encoder, error)
	NewDecoder  func(mode DecodeMode, width, height int) (Decoder, error)
}

func defaultCodecFactory() CodecFactory {
	return CodecFactory{
		ListSources: ListCaptureSources,
		StartCap:    StartLiveCapture,
		NewEncoder: func(cfg EncoderConfig) (Encoder, error) {
			return NewMFEncoder(cfg)
		},
		NewDecoder: func(mode DecodeMode, width, height int) (Decoder, error) {
			return NewMFDecoder(mode, width, height)
		},
	}
}

// RemoteShareInfo describes an active remote share discovered via share_start.
type RemoteShareInfo struct {
	ClientID protocol.ClientId `json:"clientId"`
	StreamID uint32            `json:"streamId"`
	Preset   string            `json:"preset"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	FPS      int               `json:"fps"`
	SrcKind  string            `json:"srcKind"`
	Path     string            `json:"path"`
	Clamped  bool              `json:"clamped"`
}

// YUVFrameEvent is pushed on decoded frames; Release MUST be invoked or TripleBuffer handles reuse.
type YUVFrameEvent struct {
	OwnerClientID protocol.ClientId
	StreamID      uint32
	Width         int
	Height        int
	YStride       int
	UVStride      int
	Y             []byte
	UV            []byte
	Release       func()
}

// StatusSnapshot is a thread-safe UI-friendly summary of screen-share state.
type StatusSnapshot struct {
	Available       bool              `json:"available"`
	Sharing         bool              `json:"sharing"`
	ShareStreamID   uint32            `json:"shareStreamId,omitempty"`
	SharePreset     string            `json:"sharePreset,omitempty"`
	ShareSrcKind    string            `json:"shareSrcKind,omitempty"`
	ShareWidth      int               `json:"shareWidth,omitempty"`
	ShareHeight     int               `json:"shareHeight,omitempty"`
	ShareFPS        int               `json:"shareFps,omitempty"`
	ShareClamped    bool              `json:"shareClamped,omitempty"`
	SharePath       string            `json:"sharePath,omitempty"`
	ShareMinimized  bool              `json:"shareMinimized,omitempty"`
	ShareEncoderHW  bool              `json:"shareEncoderHw,omitempty"`
	ViewerCount     int               `json:"viewerCount,omitempty"`
	SharePausedIdle bool              `json:"sharePausedIdle,omitempty"`
	ShareError      string            `json:"shareError,omitempty"`
	Watching        bool              `json:"watching"`
	WatchOwnerID    protocol.ClientId `json:"watchOwnerId,omitempty"`
	WatchStreamID   uint32            `json:"watchStreamId,omitempty"`
	WatchWidth      int               `json:"watchWidth,omitempty"`
	WatchHeight     int               `json:"watchHeight,omitempty"`
	WatchFPS        int               `json:"watchFps,omitempty"`
	WatchPath       string            `json:"watchPath,omitempty"`
	WatchClamped    bool              `json:"watchClamped,omitempty"`
	WatchAwaiting   bool              `json:"watchAwaiting,omitempty"`
	DecodeMode      string            `json:"decodeMode"`
	DecodeActive    string            `json:"decodeActive,omitempty"`
	DecodeFallback  bool              `json:"decodeFallback,omitempty"`
	DecodeError     string            `json:"decodeError,omitempty"`
	RemoteShares    []RemoteShareInfo `json:"remoteShares,omitempty"`
	LossStats       LossStats         `json:"-"`
	CtrlFlood524    uint64            `json:"ctrlFlood524,omitempty"`
	DecryptErrors   uint64            `json:"decryptErrors,omitempty"`
	ReplayDrops     uint64            `json:"replayDrops,omitempty"`
	DroppedAuth     uint64            `json:"droppedAuth,omitempty"`
}

// Config configures a FEAT-030 Manager.
type Config struct {
	Host             Host
	Crypto           GroupCryptoProvider
	Transport        ScreenTransport
	Factory          CodecFactory
	DefaultPreset    string
	DefaultDecMode   DecodeMode
	HideCursor       bool
	OnStateChanged   func(StatusSnapshot)
	OnFrame          func(YUVFrameEvent)
	OnLog            func(format string, args ...any)
	Now              func() time.Time
}

type viewerStatsEntry struct {
	lossPct    float64
	dropFrames int
	updatedAt  time.Time
}

type shareSession struct {
	streamID       uint32
	preset         string
	srcID          uint64
	isWindow       bool
	srcKind        string
	hideCursor     bool
	effParams      PresetParams
	curBitrate     int
	curFPS         int
	aimd           *AIMDController
	viewers        map[protocol.ClientId]struct{}
	viewerStats    map[protocol.ClientId]viewerStatsEntry
	startedAt      time.Time
	lastFrameAt    time.Time
	lastCaptureAt  time.Time
	lastResizeAt   time.Time
	pendingSrcW    int
	pendingSrcH    int
	lastIDRSent    time.Time
	forceIDRNext   atomic.Bool
	frameSeq       uint32
	lastNV12       *NV12Frame
	cap            Capturer
	enc            Encoder
	encHW          bool
	pausedIdle     bool
	minimized      bool
	stopCh         chan struct{}
	doneCh         chan struct{}
	wakeCh         chan struct{}
	cancelCap      context.CancelFunc
	paceCancelMu   sync.Mutex
	paceCancel     context.CancelFunc
}

type watchSession struct {
	ownerID        protocol.ClientId
	streamID       uint32
	width          int
	height         int
	fps            int
	path           string
	clamped        bool
	reasm          *FrameReassembler
	dec            Decoder
	decSM          DecodeStateMachine
	triple         *TripleBuffer
	lastIDRSent    time.Time
	lastStatsSent  time.Time
	framesInWindow int
	droppedWindow  int
	windowStart    time.Time
	rxFPS          float64
	frameCh        chan *ReassembledFrame
	switchCh       chan DecodeMode
	stopCh         chan struct{}
	doneCh         chan struct{}
}

// Manager coordinates FEAT-030 screen sharing signaling, media framing, codec lifecycle,
// 0-viewer zero-send gating, and viewer rendering delivery.
type Manager struct {
	host       Host
	crypto     GroupCryptoProvider
	transport  ScreenTransport
	factory    CodecFactory
	nowFn      func() time.Time
	ctrlLimit  *SimpleRateLimiter
	cipher     *GroupSessionCipher
	onState    func(StatusSnapshot)
	onFrame    func(YUVFrameEvent)
	onLog      func(format string, args ...any)
	activeFlag atomic.Bool // fast path flag for voice.go TryConsumeWhisper

	mu            sync.Mutex
	defaultPreset string
	defaultDec    DecodeMode
	hideCursor    bool
	share         *shareSession
	watch         *watchSession
	remotes       map[protocol.ClientId]RemoteShareInfo
	shareErr      string
	ctrlFlood524  uint64
	decryptErrs   uint64
	replayDrops   uint64
	droppedAuth   uint64
	unsubPath     func()
}

// NewManager creates a screen-share Manager bound to host, crypto, and transport.
func NewManager(cfg Config) *Manager {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	fac := cfg.Factory
	def := defaultCodecFactory()
	if fac.ListSources == nil {
		fac.ListSources = def.ListSources
	}
	if fac.StartCap == nil {
		fac.StartCap = def.StartCap
	}
	if fac.NewEncoder == nil {
		fac.NewEncoder = def.NewEncoder
	}
	if fac.NewDecoder == nil {
		fac.NewDecoder = def.NewDecoder
	}
	m := &Manager{
		host:          cfg.Host,
		crypto:        cfg.Crypto,
		transport:     cfg.Transport,
		factory:       fac,
		nowFn:         nowFn,
		ctrlLimit:     NewSimpleRateLimiter(ControlRatePerSec, ControlBurst, nowFn()),
		cipher:        NewGroupSessionCipher(cfg.Crypto),
		onState:       cfg.OnStateChanged,
		onFrame:       cfg.OnFrame,
		onLog:         cfg.OnLog,
		defaultPreset: NormalizePreset(cfg.DefaultPreset),
		defaultDec:    cfg.DefaultDecMode,
		hideCursor:    cfg.HideCursor,
		remotes:       make(map[protocol.ClientId]RemoteShareInfo),
	}
	if m.transport != nil {
		m.unsubPath = m.transport.OnPathChanged(m.handlePeerPathChanged)
	}
	return m
}

func (m *Manager) logf(format string, args ...any) {
	if m.onLog != nil {
		m.onLog(format, args...)
	}
}

func (m *Manager) emitState() {
	if m.onState != nil {
		m.onState(m.Status())
	}
}

func (m *Manager) updateActiveFlagLocked() {
	m.activeFlag.Store(m.watch != nil)
}

func randomStreamID() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	v := binary.BigEndian.Uint32(b[:])
	if v == 0 {
		v = 1
	}
	return v
}

// ListSources enumerates selectable monitors and windows.
func (m *Manager) ListSources(ctx context.Context) ([]CaptureSource, error) {
	return m.factory.ListSources(ctx)
}

// StartShare begins announcing a screen share in the current _vlan channel.
// Capture starts cleanly, but encoder/network output stays gated at 0 B/s until a viewer sends watch_start.
func (m *Manager) StartShare(ctx context.Context, sourceID uint64, isWindow bool, preset string, hideCursor bool) error {
	if m.crypto == nil || m.host == nil || m.transport == nil {
		return ErrNotInVLAN
	}
	cid, sid, ok := m.crypto.SessionContext()
	if !ok || cid == 0 {
		return ErrNotInVLAN
	}

	m.mu.Lock()
	// Under Whisper, enforce soft limit of 1 concurrent sharer in the channel.
	if m.share == nil && len(m.remotes) > 0 && m.currentSharePathLocked() != PathP2PDirect {
		m.mu.Unlock()
		return ErrAlreadySharing
	}
	prev := m.share
	m.mu.Unlock()
	if prev != nil {
		_ = m.StopShare(ctx, StopReasonUser)
	}

	pName := NormalizePreset(preset)
	if preset == "" {
		m.mu.Lock()
		pName = m.defaultPreset
		m.mu.Unlock()
	}
	path := m.currentSharePath()
	params := ResolvePreset(pName, path)
	srcKind := SrcKindDisplay
	if isWindow {
		srcKind = SrcKindWindow
	}

	capCtx, cancelCap := context.WithCancel(context.Background())
	capturer, err := m.factory.StartCap(capCtx, isWindow, sourceID, params.FPS, hideCursor)
	if err != nil {
		cancelCap()
		m.mu.Lock()
		m.shareErr = err.Error()
		m.mu.Unlock()
		m.emitState()
		return err
	}

	ss := &shareSession{
		streamID:    randomStreamID(),
		preset:      pName,
		srcID:       sourceID,
		isWindow:    isWindow,
		srcKind:     srcKind,
		hideCursor:  hideCursor,
		effParams:   params,
		curBitrate:  params.BitrateBps,
		curFPS:      params.FPS,
		aimd:        NewAIMDController(params),
		viewers:     make(map[protocol.ClientId]struct{}),
		viewerStats: make(map[protocol.ClientId]viewerStatsEntry),
		startedAt:   m.nowFn(),
		cap:         capturer,
		pausedIdle:  true,
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
		wakeCh:      make(chan struct{}, 1),
		cancelCap:   cancelCap,
	}

	m.mu.Lock()
	m.defaultPreset = pName
	m.hideCursor = hideCursor
	m.shareErr = ""
	m.share = ss
	m.mu.Unlock()

	go m.runShareLoop(ss, cid, sid)
	_ = m.sendShareStart(ctx, ss, cid, sid, nil)
	m.emitState()
	return nil
}

// StopShare tears down capture/encoding and broadcasts share_stop.
func (m *Manager) StopShare(ctx context.Context, reason string) error {
	if reason == "" {
		reason = StopReasonUser
	}
	m.mu.Lock()
	ss := m.share
	m.share = nil
	m.mu.Unlock()
	if ss == nil {
		return nil
	}

	close(ss.stopCh)
	ss.cancelPace()
	ss.cancelCap()
	_ = ss.cap.Stop()
	<-ss.doneCh

	if _, sid, ok := m.crypto.SessionContext(); ok {
		msg := ControlMessage{
			Op:       OpShareStop,
			SID:      sid,
			StreamID: ss.streamID,
			Reason:   reason,
			TS:       m.nowFn().UnixMilli(),
		}
		cid, _, _ := m.crypto.SessionContext()
		_ = m.sendSignedControl(ctx, cid, msg, protocol.PluginTargetModeCurrentChannel, nil)
	}
	m.emitState()
	return nil
}

// SetPreset hot-switches the sharing quality preset ("low"/"medium"/"high").
func (m *Manager) SetPreset(ctx context.Context, preset string) error {
	pName := NormalizePreset(preset)
	m.mu.Lock()
	m.defaultPreset = pName
	ss := m.share
	if ss == nil {
		m.mu.Unlock()
		m.emitState()
		return nil
	}
	path := m.effectivePathForViewersLocked(ss)
	params := ResolvePreset(pName, path)
	ss.preset = pName
	ss.effParams = params
	ss.curBitrate = params.BitrateBps
	ss.curFPS = params.FPS
	ss.aimd.Reset(params)
	ss.forceIDRNext.Store(true)
	streamID := ss.streamID
	w, h, fps := params.Width, params.Height, params.FPS
	clamped := params.Clamped
	m.mu.Unlock()

	select {
	case ss.wakeCh <- struct{}{}:
	default:
	}

	if _, sid, ok := m.crypto.SessionContext(); ok {
		msg := ControlMessage{
			Op:       OpQualityHint,
			SID:      sid,
			StreamID: streamID,
			Preset:   pName,
			EffW:     w,
			EffH:     h,
			EffFPS:   fps,
			Clamped:  clamped,
			Path:     path.String(),
			TS:       m.nowFn().UnixMilli(),
		}
		_ = m.sendUnsignedControl(ctx, msg, protocol.PluginTargetModeCurrentChannel, nil)
	}
	m.emitState()
	return nil
}

// StartWatch subscribes to ownerID's active screen share.
func (m *Manager) StartWatch(ctx context.Context, ownerID protocol.ClientId) error {
	cid, sid, ok := m.crypto.SessionContext()
	if !ok {
		return ErrNotInVLAN
	}
	if _, est := m.crypto.IsPeerEstablished(ownerID); !est {
		return ErrNoActiveSharer
	}

	m.mu.Lock()
	rem, hasRem := m.remotes[ownerID]
	if !hasRem {
		m.mu.Unlock()
		return ErrNoActiveSharer
	}
	prev := m.watch
	decMode := m.defaultDec
	m.mu.Unlock()
	if prev != nil {
		_ = m.StopWatch(ctx)
	}

	timeout := WhisperReassemblyTimeout
	if rem.Path == PathP2PDirect.String() {
		timeout = P2PReassemblyTimeout
	}
	ws := &watchSession{
		ownerID:     ownerID,
		streamID:    rem.StreamID,
		width:       rem.Width,
		height:      rem.Height,
		fps:         rem.FPS,
		path:        rem.Path,
		clamped:     rem.Clamped,
		reasm:       NewFrameReassembler(rem.StreamID, timeout),
		triple:      NewTripleBuffer(),
		windowStart: m.nowFn(),
		frameCh:     make(chan *ReassembledFrame, 4),
		switchCh:    make(chan DecodeMode, 2),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	ws.decSM.ResetForMode(decMode)
	ws.reasm.ForceAwaitIDR()

	m.mu.Lock()
	m.watch = ws
	m.updateActiveFlagLocked()
	m.mu.Unlock()

	go m.runWatchLoop(ws)

	msg := ControlMessage{
		Op:       OpWatchStart,
		SID:      sid,
		StreamID: ws.streamID,
		TS:       m.nowFn().UnixMilli(),
	}
	target := ownerID
	_ = m.sendSignedControl(ctx, cid, msg, protocol.PluginTargetModeClient, &target)
	m.emitState()
	return nil
}

// StopWatch unsubscribes from the active screen share and releases decoder resources.
func (m *Manager) StopWatch(ctx context.Context) error {
	m.mu.Lock()
	ws := m.watch
	m.watch = nil
	m.updateActiveFlagLocked()
	m.mu.Unlock()
	if ws == nil {
		return nil
	}

	close(ws.stopCh)
	<-ws.doneCh

	if cid, sid, ok := m.crypto.SessionContext(); ok {
		msg := ControlMessage{
			Op:       OpWatchStop,
			SID:      sid,
			StreamID: ws.streamID,
			TS:       m.nowFn().UnixMilli(),
		}
		target := ws.ownerID
		_ = m.sendSignedControl(ctx, cid, msg, protocol.PluginTargetModeClient, &target)
	}
	m.emitState()
	return nil
}

// SetDecodeMode switches watching decode mode ("auto", "hw", "sw"), preserving last displayed frame.
func (m *Manager) SetDecodeMode(mode DecodeMode) error {
	m.mu.Lock()
	m.defaultDec = mode
	ws := m.watch
	m.mu.Unlock()
	if ws != nil {
		select {
		case ws.switchCh <- mode:
		default:
			select {
			case <-ws.switchCh:
			default:
			}
			ws.switchCh <- mode
		}
	}
	m.emitState()
	return nil
}

// IsWhitelistedWhisper reports whether an S2C VoiceWhisper frame is a WVS1 packet from an active peer.
func (m *Manager) IsWhitelistedWhisper(s2cPayload []byte) bool {
	if !m.activeFlag.Load() && m.crypto == nil {
		return false
	}
	// S2C header is 5 bytes: VId(2) + ClientId(2) + Codec(1).
	if len(s2cPayload) < 5+WVS1MinFrameSize {
		return false
	}
	data := s2cPayload[5:]
	if data[0] != 'W' || data[1] != 'V' || data[2] != 'S' || data[3] != '1' {
		return false
	}
	if m.crypto == nil {
		return false
	}
	fromID := protocol.ClientId(binary.BigEndian.Uint16(s2cPayload[2:4]))
	_, ok := m.crypto.IsPeerEstablished(fromID)
	return ok
}

// TryConsumeWhisper inspects an S2C VoiceWhisper payload before voice.Engine handles it.
func (m *Manager) TryConsumeWhisper(s2cPayload []byte, receivedAt time.Time) bool {
	if len(s2cPayload) < 5+WVS1MinFrameSize {
		return false
	}
	data := s2cPayload[5:]
	if data[0] != 'W' || data[1] != 'V' || data[2] != 'S' || data[3] != '1' {
		return false
	}
	if m.crypto == nil {
		return false
	}
	fromID := protocol.ClientId(binary.BigEndian.Uint16(s2cPayload[2:4]))
	if _, ok := m.crypto.IsPeerEstablished(fromID); !ok {
		return false
	}
	m.ConsumeWVS1Frame(fromID, data, receivedAt)
	return true
}

// ConsumeWVS1Frame decrypts and feeds a raw WVS1 packet from an established peer (shared by Whisper & P2P).
func (m *Manager) ConsumeWVS1Frame(fromID protocol.ClientId, data []byte, receivedAt time.Time) {
	if receivedAt.IsZero() {
		receivedAt = m.nowFn()
	}
	hdr, chunk, err := m.cipher.OpenFragment(fromID, data)
	if err != nil {
		m.mu.Lock()
		if errors.Is(err, ErrReplay) {
			m.replayDrops++
		} else {
			m.decryptErrs++
		}
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	ws := m.watch
	if ws == nil || ws.ownerID != fromID || ws.streamID != hdr.StreamID {
		m.mu.Unlock()
		return
	}
	frame, complete, needIDR := ws.reasm.Add(hdr, chunk, receivedAt)
	m.mu.Unlock()

	if needIDR {
		m.requestIDR(ws, IDRReasonLoss, false)
	}
	if complete && frame != nil {
		select {
		case ws.frameCh <- frame:
		default:
			// Backpressure: drop stale waiting frame and wait for next IDR.
			select {
			case <-ws.frameCh:
			default:
			}
			m.mu.Lock()
			if m.watch == ws {
				ws.reasm.ForceAwaitIDR()
				ws.droppedWindow++
			}
			m.mu.Unlock()
			m.requestIDR(ws, IDRReasonLoss, false)
		}
	}
}

// HandlePluginCommand processes incoming wespeak.screen.v1 control messages.
func (m *Manager) HandlePluginCommand(ctx context.Context, name, data string, invID *protocol.ClientId, invUID *protocol.Uid) {
	if name != PluginName || m.crypto == nil || m.host == nil {
		return
	}
	cid, sid, ok := m.crypto.SessionContext()
	if !ok {
		return
	}
	if invID == nil || invUID == nil || *invID == 0 || *invUID == "" {
		m.incDroppedAuth()
		return
	}
	senderID := *invID
	senderUID := *invUID
	// Filter self-echo (CurrentChannel broadcasts echo back to sender).
	if senderID == m.host.OwnClientID() || senderUID == m.host.OwnUID() {
		return
	}
	bookUID, inChan := m.host.PeerInCurrentChannel(senderID)
	if !inChan || bookUID != senderUID {
		m.incDroppedAuth()
		return
	}
	estUID, est := m.crypto.IsPeerEstablished(senderID)
	if !est || estUID != senderUID {
		m.incDroppedAuth()
		return
	}

	msg, err := DecodeControlMessage(data)
	if err != nil {
		m.incDroppedAuth()
		return
	}
	if msg.SID != "" && msg.SID != sid {
		// Peer may be using its own VLAN SID; only verify signature binding to cid + uid + metadata.
	}
	if RequiresSignature(msg.Op) {
		if err := VerifyControlSignature(cid, senderUID, msg); err != nil {
			m.logf("[screen] rejected op=%s from %d: %v", msg.Op, senderID, err)
			m.incDroppedAuth()
			return
		}
	}

	switch msg.Op {
	case OpShareStart:
		m.handleShareStart(senderID, msg)
	case OpShareStop:
		m.handleShareStop(senderID, msg)
	case OpWatchStart:
		m.handleWatchStart(senderID, msg)
	case OpWatchStop:
		m.handleWatchStop(senderID, msg)
	case OpReqIDR:
		m.handleReqIDR(msg)
	case OpViewerStats:
		m.handleViewerStats(senderID, msg)
	case OpQualityHint:
		m.handleQualityHint(senderID, msg)
	}
}

func (m *Manager) incDroppedAuth() {
	m.mu.Lock()
	m.droppedAuth++
	m.mu.Unlock()
}

func (m *Manager) handleShareStart(senderID protocol.ClientId, msg ControlMessage) {
	if msg.StreamID == 0 || msg.Codec != CodecH264 {
		return
	}
	m.mu.Lock()
	m.remotes[senderID] = RemoteShareInfo{
		ClientID: senderID,
		StreamID: msg.StreamID,
		Preset:   NormalizePreset(msg.Preset),
		Width:    msg.W,
		Height:   msg.H,
		FPS:      msg.FPS,
		SrcKind:  msg.SrcKind,
		Path:     m.peerPathLocked(senderID).String(),
	}
	// If already watching this peer on an older stream ID, reset reassembler.
	if m.watch != nil && m.watch.ownerID == senderID && m.watch.streamID != msg.StreamID {
		m.watch.streamID = msg.StreamID
		m.watch.width = msg.W
		m.watch.height = msg.H
		m.watch.fps = msg.FPS
		m.watch.reasm.Reset(msg.StreamID)
	}
	m.mu.Unlock()
	m.emitState()
}

func (m *Manager) handleShareStop(senderID protocol.ClientId, msg ControlMessage) {
	m.mu.Lock()
	rem, exists := m.remotes[senderID]
	if exists && (msg.StreamID == 0 || msg.StreamID == rem.StreamID) {
		delete(m.remotes, senderID)
	}
	ws := m.watch
	if ws != nil && ws.ownerID == senderID && (msg.StreamID == 0 || msg.StreamID == ws.streamID) {
		m.watch = nil
		m.updateActiveFlagLocked()
	} else {
		ws = nil
	}
	m.mu.Unlock()
	if ws != nil {
		close(ws.stopCh)
		<-ws.doneCh
	}
	m.emitState()
}

func (m *Manager) handleWatchStart(senderID protocol.ClientId, msg ControlMessage) {
	m.mu.Lock()
	ss := m.share
	if ss == nil || ss.streamID != msg.StreamID {
		m.mu.Unlock()
		return
	}
	ss.viewers[senderID] = struct{}{}
	ss.pausedIdle = false
	ss.forceIDRNext.Store(true)
	hint := m.refreshSharePathLocked(ss)
	m.mu.Unlock()

	select {
	case ss.wakeCh <- struct{}{}:
	default:
	}
	if hint != nil {
		_ = m.sendUnsignedControl(context.Background(), *hint, protocol.PluginTargetModeCurrentChannel, nil)
	}
	m.emitState()
}

func (m *Manager) handleWatchStop(senderID protocol.ClientId, msg ControlMessage) {
	m.mu.Lock()
	ss := m.share
	if ss == nil || (msg.StreamID != 0 && ss.streamID != msg.StreamID) {
		m.mu.Unlock()
		return
	}
	delete(ss.viewers, senderID)
	delete(ss.viewerStats, senderID)
	var hint *ControlMessage
	if len(ss.viewers) == 0 {
		ss.pausedIdle = true
		ss.cancelPace()
	} else {
		hint = m.refreshSharePathLocked(ss)
	}
	m.mu.Unlock()
	if hint != nil {
		_ = m.sendUnsignedControl(context.Background(), *hint, protocol.PluginTargetModeCurrentChannel, nil)
	}
	m.emitState()
}

func (m *Manager) handleReqIDR(msg ControlMessage) {
	now := m.nowFn()
	m.mu.Lock()
	ss := m.share
	if ss == nil || ss.streamID != msg.StreamID || len(ss.viewers) == 0 {
		m.mu.Unlock()
		return
	}
	if !ss.lastIDRSent.IsZero() && now.Sub(ss.lastIDRSent) < minSharerIDRCoolDown {
		m.mu.Unlock()
		return
	}
	ss.lastIDRSent = now
	ss.forceIDRNext.Store(true)
	m.mu.Unlock()

	select {
	case ss.wakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) handleViewerStats(senderID protocol.ClientId, msg ControlMessage) {
	now := m.nowFn()
	m.mu.Lock()
	ss := m.share
	if ss == nil || ss.streamID != msg.StreamID {
		m.mu.Unlock()
		return
	}
	if _, ok := ss.viewers[senderID]; !ok {
		m.mu.Unlock()
		return
	}
	ss.viewerStats[senderID] = viewerStatsEntry{
		lossPct:    msg.LossPct,
		dropFrames: msg.DropFrames,
		updatedAt:  now,
	}
	var maxLoss float64
	var maxDrop int
	for id, st := range ss.viewerStats {
		if now.Sub(st.updatedAt) > 6*time.Second {
			delete(ss.viewerStats, id)
			continue
		}
		if st.lossPct > maxLoss {
			maxLoss = st.lossPct
		}
		if st.dropFrames > maxDrop {
			maxDrop = st.dropFrames
		}
	}
	newB, newF, changed := ss.aimd.Update(maxLoss, maxDrop)
	if changed {
		ss.curBitrate = newB
		ss.curFPS = newF
	}
	enc := ss.enc
	m.mu.Unlock()

	if changed && enc != nil {
		budget := ComputeWhisperBudget(m.currentSharePath(), newB, m.host.VLANActiveBPS())
		_ = enc.SetBitrate(budget)
	}
}

func (m *Manager) handleQualityHint(senderID protocol.ClientId, msg ControlMessage) {
	m.mu.Lock()
	if rem, ok := m.remotes[senderID]; ok && rem.StreamID == msg.StreamID {
		if msg.EffW > 0 {
			rem.Width = msg.EffW
		}
		if msg.EffH > 0 {
			rem.Height = msg.EffH
		}
		if msg.EffFPS > 0 {
			rem.FPS = msg.EffFPS
		}
		rem.Preset = NormalizePreset(msg.Preset)
		rem.Clamped = msg.Clamped
		if msg.Path != "" {
			rem.Path = msg.Path
		}
		m.remotes[senderID] = rem
	}
	if m.watch != nil && m.watch.ownerID == senderID && m.watch.streamID == msg.StreamID {
		if msg.EffW > 0 {
			m.watch.width = msg.EffW
		}
		if msg.EffH > 0 {
			m.watch.height = msg.EffH
		}
		if msg.EffFPS > 0 {
			m.watch.fps = msg.EffFPS
		}
		m.watch.clamped = msg.Clamped
		if msg.Path != "" {
			m.watch.path = msg.Path
		}
	}
	m.mu.Unlock()
	m.emitState()
}

// OnPeerReady re-announces an active share directly to a newly established VLAN peer.
func (m *Manager) OnPeerReady(peerID protocol.ClientId) {
	m.mu.Lock()
	ss := m.share
	m.mu.Unlock()
	if ss == nil || m.crypto == nil {
		return
	}
	if cid, sid, ok := m.crypto.SessionContext(); ok {
		tgt := peerID
		_ = m.sendShareStart(context.Background(), ss, cid, sid, &tgt)
	}
}

// OnPeerLeft immediately removes peer keys, viewer subscriptions, and remote shares.
func (m *Manager) OnPeerLeft(peerID protocol.ClientId) {
	m.cipher.DropPeer(peerID)

	m.mu.Lock()
	delete(m.remotes, peerID)
	var hint *ControlMessage
	if m.share != nil {
		delete(m.share.viewers, peerID)
		delete(m.share.viewerStats, peerID)
		if len(m.share.viewers) == 0 {
			m.share.pausedIdle = true
			m.share.cancelPace()
		} else {
			hint = m.refreshSharePathLocked(m.share)
		}
	}
	ws := m.watch
	if ws != nil && ws.ownerID == peerID {
		m.watch = nil
		m.updateActiveFlagLocked()
	} else {
		ws = nil
	}
	m.mu.Unlock()

	if ws != nil {
		close(ws.stopCh)
		<-ws.doneCh
	}
	if hint != nil {
		_ = m.sendUnsignedControl(context.Background(), *hint, protocol.PluginTargetModeCurrentChannel, nil)
	}
	m.emitState()
}

// OnRekey rotates the cached TX screen subkey epoch.
func (m *Manager) OnRekey(epoch uint32) {
	m.cipher.OnRekey(epoch)
}

// OnSessionReset wipes all keys, stops active share/watch, and clears remote announcements.
func (m *Manager) OnSessionReset() {
	m.mu.Lock()
	ss := m.share
	ws := m.watch
	m.share = nil
	m.watch = nil
	clear(m.remotes)
	m.updateActiveFlagLocked()
	m.mu.Unlock()

	if ss != nil {
		close(ss.stopCh)
		ss.cancelPace()
		ss.cancelCap()
		_ = ss.cap.Stop()
		<-ss.doneCh
	}
	if ws != nil {
		close(ws.stopCh)
		<-ws.doneCh
	}
	m.cipher.Reset()
	m.emitState()
}

// Close releases listeners and wipes all active screen-share state.
func (m *Manager) Close() {
	if m.unsubPath != nil {
		m.unsubPath()
		m.unsubPath = nil
	}
	m.OnSessionReset()
}

func (m *Manager) refreshSharePathLocked(ss *shareSession) *ControlMessage {
	if ss == nil || len(ss.viewers) == 0 {
		return nil
	}
	newPath := m.effectivePathForViewersLocked(ss)
	next := ResolvePreset(ss.preset, newPath)
	if next == ss.effParams {
		return nil
	}
	ss.effParams = next
	ss.curBitrate = next.BitrateBps
	ss.curFPS = next.FPS
	ss.aimd.Reset(next)
	ss.forceIDRNext.Store(true)
	_, sid, ok := m.crypto.SessionContext()
	if !ok {
		return nil
	}
	return &ControlMessage{
		Op:       OpQualityHint,
		SID:      sid,
		StreamID: ss.streamID,
		Preset:   ss.preset,
		EffW:     next.Width,
		EffH:     next.Height,
		EffFPS:   next.FPS,
		Clamped:  next.Clamped,
		Path:     newPath.String(),
		TS:       m.nowFn().UnixMilli(),
	}
}

func (m *Manager) handlePeerPathChanged(peer protocol.ClientId, path TransportPathKind) {
	m.mu.Lock()
	if rem, ok := m.remotes[peer]; ok {
		rem.Path = path.String()
		m.remotes[peer] = rem
	}
	if m.watch != nil && m.watch.ownerID == peer {
		m.watch.path = path.String()
		if path == PathP2PDirect {
			m.watch.reasm.SetTimeout(P2PReassemblyTimeout)
		} else {
			m.watch.reasm.SetTimeout(WhisperReassemblyTimeout)
		}
	}
	var hint *ControlMessage
	var wake chan struct{}
	if m.share != nil {
		if _, isViewer := m.share.viewers[peer]; isViewer {
			hint = m.refreshSharePathLocked(m.share)
			if hint != nil {
				wake = m.share.wakeCh
			}
		}
	}
	m.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	if hint != nil {
		_ = m.sendUnsignedControl(context.Background(), *hint, protocol.PluginTargetModeCurrentChannel, nil)
	}
	m.emitState()
}

func (m *Manager) peerPathLocked(peerID protocol.ClientId) TransportPathKind {
	if m.transport != nil {
		if info, ok := m.transport.PeerInfo(peerID); ok {
			return info.Path
		}
	}
	return PathWhisperStandard
}

func (m *Manager) currentSharePath() TransportPathKind {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentSharePathLocked()
}

func (m *Manager) currentSharePathLocked() TransportPathKind {
	if m.share != nil && len(m.share.viewers) > 0 {
		return m.effectivePathForViewersLocked(m.share)
	}
	if m.crypto != nil {
		peers := m.crypto.EstablishedPeers()
		if len(peers) > 0 {
			allP2P := true
			for _, id := range peers {
				if m.peerPathLocked(id) != PathP2PDirect {
					allP2P = false
					break
				}
			}
			if allP2P {
				return PathP2PDirect
			}
		}
	}
	if m.transport != nil {
		switch tr := m.transport.(type) {
		case *HybridScreenTransport:
			if tr.whisper != nil && tr.whisper.sender != nil && tr.whisper.sender.IsJumboEnabled() {
				return PathWhisperJumbo
			}
		case *WhisperScreenTransport:
			if tr.sender != nil && tr.sender.IsJumboEnabled() {
				return PathWhisperJumbo
			}
		}
	}
	return PathWhisperStandard
}

func (m *Manager) effectivePathForViewersLocked(ss *shareSession) TransportPathKind {
	if len(ss.viewers) == 0 {
		return PathWhisperStandard
	}
	hasStd := false
	hasJumbo := false
	for id := range ss.viewers {
		switch m.peerPathLocked(id) {
		case PathWhisperStandard:
			hasStd = true
		case PathWhisperJumbo:
			hasJumbo = true
		}
	}
	if hasStd {
		return PathWhisperStandard
	}
	if hasJumbo {
		return PathWhisperJumbo
	}
	return PathP2PDirect
}

func (m *Manager) sendShareStart(ctx context.Context, ss *shareSession, cid protocol.ChannelId, sid string, target *protocol.ClientId) error {
	m.mu.Lock()
	msg := ControlMessage{
		Op:       OpShareStart,
		SID:      sid,
		StreamID: ss.streamID,
		Codec:    CodecH264,
		Preset:   ss.preset,
		W:        ss.effParams.Width,
		H:        ss.effParams.Height,
		FPS:      ss.effParams.FPS,
		SrcKind:  ss.srcKind,
		TS:       m.nowFn().UnixMilli(),
	}
	m.mu.Unlock()
	tm := protocol.PluginTargetModeCurrentChannel
	if target != nil {
		tm = protocol.PluginTargetModeClient
	}
	return m.sendSignedControl(ctx, cid, msg, tm, target)
}

func (m *Manager) sendSignedControl(ctx context.Context, cid protocol.ChannelId, msg ControlMessage, tm protocol.PluginTargetMode, target *protocol.ClientId) error {
	if id := m.host.Identity(); id != nil {
		omega, sig, err := SignControlMessage(id, cid, m.host.OwnUID(), msg)
		if err != nil {
			return err
		}
		msg.Omega = omega
		msg.Sig = sig
	}
	return m.sendUnsignedControl(ctx, msg, tm, target)
}

func (m *Manager) sendUnsignedControl(ctx context.Context, msg ControlMessage, tm protocol.PluginTargetMode, target *protocol.ClientId) error {
	if !m.ctrlLimit.Allow(m.nowFn()) {
		return nil
	}
	raw, err := EncodeControlMessage(msg)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 3; attempt++ {
		err = m.host.SendPluginCmd(ctx, PluginName, raw, tm, target)
		if err == nil {
			return nil
		}
		var tsErr *protocol.TS3Error
		if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrClientIsFlooding {
			m.mu.Lock()
			m.ctrlFlood524++
			m.mu.Unlock()
			retry := 1500 * time.Millisecond
			if d, ok := tsErr.FloodRetryAfter(); ok && d > 0 {
				retry = d
			}
			if retry < 500*time.Millisecond {
				retry = 500 * time.Millisecond
			}
			if retry > 3*time.Second {
				retry = 3 * time.Second
			}
			t := time.NewTimer(retry)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			}
			continue
		}
		return err
	}
	return err
}

func (m *Manager) requestIDR(ws *watchSession, reason string, exemptCooldown bool) {
	now := m.nowFn()
	m.mu.Lock()
	if m.watch != ws {
		m.mu.Unlock()
		return
	}
	if !exemptCooldown && !ws.lastIDRSent.IsZero() && now.Sub(ws.lastIDRSent) < minViewerIDRCoolDown {
		m.mu.Unlock()
		return
	}
	ws.lastIDRSent = now
	lastSeq := ws.reasm.Stats().LastFrameSeq
	owner := ws.ownerID
	streamID := ws.streamID
	m.mu.Unlock()

	if _, sid, ok := m.crypto.SessionContext(); ok {
		msg := ControlMessage{
			Op:        OpReqIDR,
			SID:       sid,
			StreamID:  streamID,
			LastFrame: lastSeq,
			Reason:    reason,
			TS:        now.UnixMilli(),
		}
		go func() {
			_ = m.sendUnsignedControl(context.Background(), msg, protocol.PluginTargetModeClient, &owner)
		}()
	}
}

func (s *shareSession) cancelPace() {
	s.paceCancelMu.Lock()
	if s.paceCancel != nil {
		s.paceCancel()
		s.paceCancel = nil
	}
	s.paceCancelMu.Unlock()
}

func (m *Manager) runShareLoop(ss *shareSession, cid protocol.ChannelId, sid string) {
	defer close(ss.doneCh)
	defer func() {
		ss.cancelPace()
		m.mu.Lock()
		enc := ss.enc
		ss.enc = nil
		m.mu.Unlock()
		if enc != nil {
			_ = enc.Close()
		}
	}()

	var nv12Buf NV12Frame
	var curW, curH, curGOP int
	var curPath TransportPathKind
	var windowClosed bool
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	ensureEncoder := func(dstW, dstH int) Encoder {
		m.mu.Lock()
		params := ss.effParams
		br := ss.curBitrate
		fps := ss.curFPS
		activePath := m.currentSharePathLocked()
		m.mu.Unlock()

		if ss.enc != nil && curW == dstW && curH == dstH && curGOP == params.GOPFrames && curPath == activePath {
			return ss.enc
		}
		if ss.enc != nil {
			_ = ss.enc.Close()
			ss.enc = nil
		}

		budget := ComputeWhisperBudget(activePath, br, m.host.VLANActiveBPS())
		ecfg := EncoderConfig{
			Width:         dstW,
			Height:        dstH,
			FPS:           fps,
			BitrateBps:    budget,
			MaxBitrateBps: max(params.MaxBitrateBps, budget),
			GOPFrames:     params.GOPFrames,
			UsePeakVBR:    true,
			BufferMs:      500,
			PreferHW:      true,
			HardwareIndex: -1,
		}
		enc, err := m.factory.NewEncoder(ecfg)
		if err != nil {
			// Silent fallback to software encoder if HW failed.
			ecfg.PreferHW = false
			ecfg.ForceSoftware = true
			enc, err = m.factory.NewEncoder(ecfg)
		}
		if err != nil {
			m.mu.Lock()
			m.shareErr = err.Error()
			m.mu.Unlock()
			m.emitState()
			return nil
		}
		curW, curH, curGOP, curPath = dstW, dstH, params.GOPFrames, activePath
		m.mu.Lock()
		ss.enc = enc
		ss.encHW = enc.Info().Hardware
		m.shareErr = ""
		m.mu.Unlock()
		m.emitState()
		return enc
	}

	encodeAndSend := func(frame *NV12Frame, forceIDR bool) {
		m.mu.Lock()
		targets := make([]protocol.ClientId, 0, len(ss.viewers))
		for id := range ss.viewers {
			targets = append(targets, id)
		}
		fps := ss.curFPS
		streamID := ss.streamID
		startedAt := ss.startedAt
		m.mu.Unlock()
		if len(targets) == 0 {
			return // 0-viewer zero-send gate
		}

		enc := ensureEncoder(frame.Width, frame.Height)
		if enc == nil {
			return
		}
		pkt, err := enc.Encode(frame, forceIDR)
		if err != nil && enc.Info().Hardware {
			// Silent fallback to software MFT if hardware encoder hangs/fails (e.g. headless iGPU).
			_ = enc.Close()
			m.mu.Lock()
			ss.enc = nil
			br := ss.curBitrate
			params := ss.effParams
			activePath := m.currentSharePathLocked()
			m.mu.Unlock()
			swEnc, swErr := m.factory.NewEncoder(EncoderConfig{
				Width:         frame.Width,
				Height:        frame.Height,
				FPS:           fps,
				BitrateBps:    ComputeWhisperBudget(activePath, br, m.host.VLANActiveBPS()),
				MaxBitrateBps: params.MaxBitrateBps,
				GOPFrames:     params.GOPFrames,
				UsePeakVBR:    true,
				BufferMs:      500,
				ForceSoftware: true,
				HardwareIndex: -1,
			})
			if swErr != nil {
				m.mu.Lock()
				m.shareErr = swErr.Error()
				m.mu.Unlock()
				m.emitState()
				return
			}
			m.mu.Lock()
			ss.enc = swEnc
			ss.encHW = false
			m.mu.Unlock()
			enc = swEnc
			pkt, err = enc.Encode(frame, true)
		}
		if err != nil || pkt == nil || len(pkt.Data) == 0 {
			return
		}

		// Partition viewers by path kind (P2P direct vs Whisper fallback) for mixed-topology efficiency.
		type sendGroup struct {
			path        TransportPathKind
			targets     []protocol.ClientId
			chunkBudget int
		}
		var p2pTargets, whisperTargets []protocol.ClientId
		minP2PMax := 0
		for _, id := range targets {
			if info, ok := m.transport.PeerInfo(id); ok && info.Path == PathP2PDirect && info.MaxPayload > WVS1MinFrameSize {
				p2pTargets = append(p2pTargets, id)
				if minP2PMax == 0 || info.MaxPayload < minP2PMax {
					minP2PMax = info.MaxPayload
				}
			} else {
				whisperTargets = append(whisperTargets, id)
			}
		}
		var groups []sendGroup
		if len(p2pTargets) > 0 {
			groups = append(groups, sendGroup{
				path:        PathP2PDirect,
				targets:     p2pTargets,
				chunkBudget: minP2PMax - WVS1MinFrameSize,
			})
		}
		if len(whisperTargets) > 0 {
			chunkBudget := 436
			switch tr := m.transport.(type) {
			case *HybridScreenTransport:
				if tr.whisper != nil {
					if c := tr.whisper.MaxChunkForTargets(whisperTargets); c > 0 {
						chunkBudget = c
					}
				}
			case *WhisperScreenTransport:
				if c := tr.MaxChunkForTargets(whisperTargets); c > 0 {
					chunkBudget = c
				}
			}
			wPath := PathWhisperStandard
			if chunkBudget > 1000 {
				wPath = PathWhisperJumbo
			}
			groups = append(groups, sendGroup{
				path:        wPath,
				targets:     whisperTargets,
				chunkBudget: chunkBudget,
			})
		}

		ss.frameSeq++
		fSeq := ss.frameSeq
		tsMs := uint32(m.nowFn().Sub(startedAt).Milliseconds())

		if pkt.IsKeyFrame {
			m.mu.Lock()
			ss.lastIDRSent = m.nowFn()
			m.mu.Unlock()
			ss.cancelPace()
		}
		pCtx, pCancel := context.WithCancel(context.Background())
		ss.paceCancelMu.Lock()
		ss.paceCancel = pCancel
		ss.paceCancelMu.Unlock()

		frameInterval := time.Second / time.Duration(max(fps, 1))
		var sealedBuf [1400]byte
		for _, grp := range groups {
			frags, err := FragmentFrame(streamID, fSeq, tsMs, pkt.IsKeyFrame, pkt.HasParamSets, 0, pkt.Data, grp.chunkBudget)
			if err != nil {
				m.logf("[screen] drop frame %d (%s): %v", fSeq, grp.path, err)
				continue
			}
			tickDur, batch := FramePaceWindowForPath(grp.path, frameInterval, pkt.IsKeyFrame, len(frags))
			for i := 0; i < len(frags); i += batch {
				if pCtx.Err() != nil {
					pCancel()
					return
				}
				end := min(i+batch, len(frags))
				for j := i; j < end; j++ {
					sealed, _, err := m.cipher.SealFragment(sealedBuf[:0], frags[j].Header, frags[j].Chunk)
					if err != nil {
						pCancel()
						return
					}
					_ = m.transport.SendToTargets(grp.targets, sealed)
				}
				if end < len(frags) && tickDur > 0 {
					t := time.NewTimer(tickDur)
					select {
					case <-t.C:
					case <-pCtx.Done():
						t.Stop()
						pCancel()
						return
					case <-ss.stopCh:
						t.Stop()
						pCancel()
						return
					}
				}
			}
		}
		pCancel()
	}

	framesCh := ss.cap.Frames()
	for {
		select {
		case <-ss.stopCh:
			return
		case f, ok := <-framesCh:
			if !ok {
				windowClosed = ss.isWindow && ss.cap.Err() == nil
				if windowClosed {
					go func() {
						_ = m.StopShare(context.Background(), StopReasonWindowClosed)
					}()
				} else if err := ss.cap.Err(); err != nil {
					m.mu.Lock()
					m.shareErr = err.Error()
					m.mu.Unlock()
					go func() {
						_ = m.StopShare(context.Background(), StopReasonError)
					}()
				}
				return
			}
			if f.Image == nil {
				continue
			}
			b := f.Image.Bounds()
			srcW, srcH := b.Dx(), b.Dy()
			m.mu.Lock()
			params := ss.effParams
			ss.lastCaptureAt = m.nowFn()
			hasViewers := len(ss.viewers) > 0
			forceIDR := ss.forceIDRNext.Swap(false)
			if srcW != ss.pendingSrcW || srcH != ss.pendingSrcH {
				ss.pendingSrcW, ss.pendingSrcH = srcW, srcH
				ss.lastResizeAt = m.nowFn()
			}
			resizeSettled := curW == 0 || m.nowFn().Sub(ss.lastResizeAt) >= resizeDebounceDur
			m.mu.Unlock()

			dstW, dstH := curW, curH
			if resizeSettled || dstW == 0 || dstH == 0 {
				dstW, dstH = FitEvenSize(srcW, srcH, params.Width, params.Height)
			}
			ConvertRGBAToNV12Fused(f.Image, dstW, dstH, &nv12Buf)
			if ss.lastNV12 == nil {
				ss.lastNV12 = nv12Buf.Clone()
			} else {
				ss.lastNV12.CopyFrom(&nv12Buf)
			}
			if !hasViewers {
				continue // 0-viewer zero-send gate (still keeps cached lastNV12 for instant join)
			}
			m.mu.Lock()
			ss.lastFrameAt = m.nowFn()
			m.mu.Unlock()
			encodeAndSend(ss.lastNV12, forceIDR)

		case <-ss.wakeCh:
			// New viewer joined, preset changed, or req_idr arrived.
			m.mu.Lock()
			hasViewers := len(ss.viewers) > 0
			idleLong := ss.lastCaptureAt.IsZero() || m.nowFn().Sub(ss.lastCaptureAt) >= staticIdleRefeed
			forceIDR := ss.forceIDRNext.Swap(false)
			m.mu.Unlock()
			if hasViewers && ss.lastNV12 != nil && (idleLong || forceIDR) {
				encodeAndSend(ss.lastNV12, true)
			}

		case <-ticker.C:
			if ss.isWindow {
				minNow := ss.cap.IsMinimized()
				m.mu.Lock()
				changed := minNow != ss.minimized
				ss.minimized = minNow
				m.mu.Unlock()
				if changed {
					m.emitState()
				}
			}
		}
	}
}

func (m *Manager) runWatchLoop(ws *watchSession) {
	defer close(ws.doneCh)
	defer func() {
		if ws.dec != nil {
			_ = ws.dec.Close()
			ws.dec = nil
		}
	}()

	initDecoder := func(mode DecodeMode) {
		if ws.dec != nil {
			_ = ws.dec.Close()
			ws.dec = nil
		}
		m.mu.Lock()
		ws.decSM.ResetForMode(mode)
		w, h := max(ws.width, 2), max(ws.height, 2)
		m.mu.Unlock()

		dec, err := m.factory.NewDecoder(mode, w, h)
		if err != nil {
			m.mu.Lock()
			fallback := ws.decSM.RecordInitFailure(err)
			m.mu.Unlock()
			if fallback {
				dec, err = m.factory.NewDecoder(DecodeModeSoftware, w, h)
				if err != nil {
					m.mu.Lock()
					_ = ws.decSM.RecordInitFailure(err)
					m.mu.Unlock()
				} else {
					m.mu.Lock()
					ws.decSM.RecordInitSuccess(dec.Info().ActiveBackend)
					ws.dec = dec
					m.mu.Unlock()
				}
			}
		} else {
			m.mu.Lock()
			ws.decSM.RecordInitSuccess(dec.Info().ActiveBackend)
			ws.dec = dec
			m.mu.Unlock()
		}
		m.emitState()
	}

	m.mu.Lock()
	startMode := ws.decSM.Requested
	m.mu.Unlock()
	initDecoder(startMode)

	statsTicker := time.NewTicker(viewerStatsInterval)
	defer statsTicker.Stop()

	for {
		select {
		case <-ws.stopCh:
			return

		case newMode := <-ws.switchCh:
			// Hot-switch decoder while preserving last displayed frame (no black flash).
			initDecoder(newMode)
			m.mu.Lock()
			ws.reasm.ForceAwaitIDR()
			m.mu.Unlock()
			m.requestIDR(ws, IDRReasonDecodeSwitch, true)

		case rf := <-ws.frameCh:
			m.mu.Lock()
			dec := ws.dec
			m.mu.Unlock()
			if dec == nil {
				continue
			}
			outs, err := dec.Decode(rf.Data, int64(rf.TimestampMs)*10_000)
			if err != nil {
				m.mu.Lock()
				fallback, fatalHW := ws.decSM.RecordDecodeError(err)
				if fallback || fatalHW {
					ws.reasm.ForceAwaitIDR()
				}
				m.mu.Unlock()
				if fallback {
					initDecoder(DecodeModeSoftware)
					m.requestIDR(ws, IDRReasonDecodeSwitch, true)
				} else if fatalHW {
					_ = dec.Close()
					m.mu.Lock()
					ws.dec = nil
					m.mu.Unlock()
					m.emitState()
				} else {
					m.requestIDR(ws, IDRReasonLoss, false)
				}
				continue
			}
			m.mu.Lock()
			ws.decSM.RecordDecodeSuccess()
			m.mu.Unlock()
			for _, df := range outs {
				if df == nil || df.Frame == nil || df.Frame.Width <= 0 || df.Frame.Height <= 0 {
					continue
				}
				if df.Frame.Width > MaxAllowedWidth || df.Frame.Height > MaxAllowedHeight {
					continue
				}
				wDst := ws.triple.AcquireWrite(df.Frame.Width, df.Frame.Height)
				wDst.CopyFrom(df.Frame)
				ws.triple.Publish()

				m.mu.Lock()
				ws.framesInWindow++
				ws.width = df.Frame.Width
				ws.height = df.Frame.Height
				m.mu.Unlock()

				if m.onFrame != nil {
					if disp, ok := ws.triple.AcquireDisplay(); ok && disp != nil {
						m.onFrame(YUVFrameEvent{
							OwnerClientID: ws.ownerID,
							StreamID:      ws.streamID,
							Width:         disp.Width,
							Height:        disp.Height,
							YStride:       disp.YStride,
							UVStride:      disp.UVStride,
							Y:             disp.Y,
							UV:            disp.UV,
						})
					}
				}
			}

		case now := <-statsTicker.C:
			m.mu.Lock()
			ws.reasm.GC(now)
			elapsed := now.Sub(ws.windowStart).Seconds()
			if elapsed <= 0 {
				elapsed = viewerStatsInterval.Seconds()
			}
			rxFPS := float64(ws.framesInWindow) / elapsed
			ws.rxFPS = rxFPS
			drops := ws.droppedWindow
			ls := ws.reasm.Stats()
			ws.framesInWindow = 0
			ws.droppedWindow = 0
			ws.windowStart = now
			decActive := ws.decSM.Active
			owner := ws.ownerID
			streamID := ws.streamID
			m.mu.Unlock()

			total := ls.FramesCompleted + ls.FramesDropped
			var lossPct float64
			if total > 0 {
				lossPct = float64(ls.FramesDropped) * 100.0 / float64(total)
			}
			if _, sid, ok := m.crypto.SessionContext(); ok {
				msg := ControlMessage{
					Op:         OpViewerStats,
					SID:        sid,
					StreamID:   streamID,
					RxFPS:      rxFPS,
					LossPct:    lossPct,
					DropFrames: drops,
					RTTMs:      m.host.PingRTTMs(),
					DecMode:    decActive,
					TS:         now.UnixMilli(),
				}
				_ = m.sendUnsignedControl(context.Background(), msg, protocol.PluginTargetModeClient, &owner)
			}
		}
	}
}

// Status returns a snapshot safe for service DTO serialization and UI rendering.
func (m *Manager) Status() StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	avail := false
	if m.crypto != nil {
		_, _, avail = m.crypto.SessionContext()
	}
	snap := StatusSnapshot{
		Available:     avail,
		DecodeMode:    m.defaultDec.String(),
		SharePreset:   m.defaultPreset,
		ShareError:    m.shareErr,
		CtrlFlood524:  m.ctrlFlood524,
		DecryptErrors: m.decryptErrs,
		ReplayDrops:   m.replayDrops,
		DroppedAuth:   m.droppedAuth,
	}
	if m.share != nil {
		snap.Sharing = true
		snap.ShareStreamID = m.share.streamID
		snap.SharePreset = m.share.preset
		snap.ShareSrcKind = m.share.srcKind
		snap.ShareWidth = m.share.effParams.Width
		snap.ShareHeight = m.share.effParams.Height
		snap.ShareFPS = m.share.curFPS
		snap.ShareClamped = m.share.effParams.Clamped
		snap.SharePath = m.currentSharePathLocked().String()
		snap.ShareMinimized = m.share.minimized
		snap.ShareEncoderHW = m.share.encHW
		snap.ViewerCount = len(m.share.viewers)
		snap.SharePausedIdle = m.share.pausedIdle
	}
	if m.watch != nil {
		snap.Watching = true
		snap.WatchOwnerID = m.watch.ownerID
		snap.WatchStreamID = m.watch.streamID
		snap.WatchWidth = m.watch.width
		snap.WatchHeight = m.watch.height
		snap.WatchFPS = m.watch.fps
		snap.WatchPath = m.watch.path
		snap.WatchClamped = m.watch.clamped
		ls := m.watch.reasm.Stats()
		snap.WatchAwaiting = ls.AwaitingIDR
		snap.LossStats = ls
		snap.DecodeMode = m.watch.decSM.Requested.String()
		snap.DecodeActive = m.watch.decSM.Active
		snap.DecodeFallback = m.watch.decSM.FallbackHit
		snap.DecodeError = m.watch.decSM.LastError
	}
	if len(m.remotes) > 0 {
		snap.RemoteShares = make([]RemoteShareInfo, 0, len(m.remotes))
		for _, r := range m.remotes {
			snap.RemoteShares = append(snap.RemoteShares, r)
		}
	}
	return snap
}
