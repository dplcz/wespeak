//go:build !android && !ios

package screenshare

import (
	"sync"
	"time"

	"ts3client/protocol"
)

// TransportPathKind describes the active underlying media path to a viewer.
type TransportPathKind uint8

const (
	PathWhisperStandard TransportPathKind = iota // TS3 VoiceWhisper(NP=0) <= 500 B
	PathWhisperJumbo                             // Self-hosted experimental VoiceWhisper(NP=0) <= 1400 B
	PathP2PDirect                                // FEAT-031 single UDP socket <= 1200 B
)

func (k TransportPathKind) String() string {
	switch k {
	case PathWhisperJumbo:
		return "jumbo"
	case PathP2PDirect:
		return "p2p"
	default:
		return "whisper"
	}
}

// PeerTransportInfo describes one peer's active path and single-packet WVS1 ceiling.
type PeerTransportInfo struct {
	ClientID   protocol.ClientId
	Path       TransportPathKind
	MaxPayload int // complete WVS1 wire frame limit (including 14B AAD + 10B inner + 16B tag)
}

// ScreenTransport decouples H.264/WVS1 media framing from the underlying network transport.
type ScreenTransport interface {
	PeerInfo(target protocol.ClientId) (PeerTransportInfo, bool)
	// SendToTargets sends an already-encrypted WVS1 frame to whitelisted viewers in the same path group.
	// When len(targets) == 0 it MUST return nil without sending any packets.
	SendToTargets(targets []protocol.ClientId, wvs1Frame []byte) error
	OnPathChanged(fn func(peer protocol.ClientId, path TransportPathKind)) (unsubscribe func())
	Close() error
}

// RawWhisperSender is the narrow subset of vlan.Manager required by WhisperScreenTransport.
type RawWhisperSender interface {
	IsPeerEstablished(peerID protocol.ClientId) (protocol.Uid, bool)
	IsJumboEnabled() bool
	MaxWhisperRawPayload(targets []protocol.ClientId) int
	SendRawToTargets(targets []protocol.ClientId, frame []byte) error
}

// WhisperScreenTransport implements ScreenTransport over FEAT-029 WhisperDataPlane directed multicast.
type WhisperScreenTransport struct {
	sender RawWhisperSender

	mu        sync.Mutex
	listeners map[uint64]func(protocol.ClientId, TransportPathKind)
	nextID    uint64
}

// NewWhisperScreenTransport creates a Phase 1 Whisper-backed ScreenTransport.
func NewWhisperScreenTransport(sender RawWhisperSender) *WhisperScreenTransport {
	return &WhisperScreenTransport{
		sender:    sender,
		listeners: make(map[uint64]func(protocol.ClientId, TransportPathKind)),
	}
}

// PeerInfo returns the peer's Whisper path and single-packet WVS1 wire limit.
func (t *WhisperScreenTransport) PeerInfo(target protocol.ClientId) (PeerTransportInfo, bool) {
	if t == nil || t.sender == nil {
		return PeerTransportInfo{}, false
	}
	if _, ok := t.sender.IsPeerEstablished(target); !ok {
		return PeerTransportInfo{}, false
	}
	path := PathWhisperStandard
	if t.sender.IsJumboEnabled() {
		path = PathWhisperJumbo
	}
	maxP := t.sender.MaxWhisperRawPayload([]protocol.ClientId{target})
	if maxP <= WVS1MinFrameSize {
		return PeerTransportInfo{}, false
	}
	return PeerTransportInfo{
		ClientID:   target,
		Path:       path,
		MaxPayload: maxP,
	}, true
}

// MaxChunkForTargets returns the max unencrypted video bytes per WVS1 fragment for targets.
func (t *WhisperScreenTransport) MaxChunkForTargets(targets []protocol.ClientId) int {
	if t == nil || t.sender == nil || len(targets) == 0 {
		return 0
	}
	maxP := t.sender.MaxWhisperRawPayload(targets)
	chunk := maxP - WVS1MinFrameSize
	if chunk < 0 {
		return 0
	}
	return chunk
}

// SendToTargets sends wvs1Frame once via VoiceWhisper(NP=0) only to whitelisted viewers in targets.
func (t *WhisperScreenTransport) SendToTargets(targets []protocol.ClientId, wvs1Frame []byte) error {
	if len(targets) == 0 {
		return nil
	}
	if t == nil || t.sender == nil {
		return ErrCryptoUnavailable
	}
	return t.sender.SendRawToTargets(targets, wvs1Frame)
}

// OnPathChanged registers a listener for path transitions (noop changes in Phase 1 Whisper-only mode).
func (t *WhisperScreenTransport) OnPathChanged(fn func(peer protocol.ClientId, path TransportPathKind)) func() {
	if fn == nil {
		return func() {}
	}
	t.mu.Lock()
	t.nextID++
	id := t.nextID
	t.listeners[id] = fn
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		delete(t.listeners, id)
		t.mu.Unlock()
	}
}

// Close releases references (transport ownership remains with vlan.Manager).
func (t *WhisperScreenTransport) Close() error { return nil }

// DirectPeerTransport is a narrow adapter over vlan.DirectTransport (FEAT-031).
type DirectPeerTransport interface {
	PeerDirectReady(target protocol.ClientId) (maxPayload int, isDirect bool)
	SendDirect(targets []protocol.ClientId, magic [4]byte, frame []byte) (sent []protocol.ClientId, fallback []protocol.ClientId, err error)
	RegisterMagicHandler(magic [4]byte, fn func(from protocol.ClientId, frame []byte, receivedAt time.Time)) (unregister func())
	OnPeerPathChanged(fn func(peer protocol.ClientId, maxPayload int, isDirect bool)) (unregister func())
}

// HybridScreenTransport routes WVS1 frames over FEAT-031 direct UDP whenever a viewer
// has an established P2P path, falling back transparently to WhisperScreenTransport.
type HybridScreenTransport struct {
	whisper *WhisperScreenTransport
	direct  DirectPeerTransport

	mu        sync.Mutex
	listeners map[uint64]func(protocol.ClientId, TransportPathKind)
	nextID    uint64
	unsubPath func()
}

// NewHybridScreenTransport constructs a ScreenTransport combining P2P direct and Whisper fallback.
func NewHybridScreenTransport(whisper *WhisperScreenTransport, direct DirectPeerTransport) *HybridScreenTransport {
	h := &HybridScreenTransport{
		whisper:   whisper,
		direct:    direct,
		listeners: make(map[uint64]func(protocol.ClientId, TransportPathKind)),
	}
	if direct != nil {
		h.unsubPath = direct.OnPeerPathChanged(func(peer protocol.ClientId, maxPayload int, isDirect bool) {
			path := PathWhisperStandard
			if isDirect && maxPayload > WVS1MinFrameSize {
				path = PathP2PDirect
			} else if whisper != nil && whisper.sender != nil && whisper.sender.IsJumboEnabled() {
				path = PathWhisperJumbo
			}
			h.mu.Lock()
			fns := make([]func(protocol.ClientId, TransportPathKind), 0, len(h.listeners))
			for _, fn := range h.listeners {
				fns = append(fns, fn)
			}
			h.mu.Unlock()
			for _, fn := range fns {
				fn(peer, path)
			}
		})
	}
	return h
}

// PeerInfo prefers active P2P direct UDP and otherwise falls back to Whisper.
func (h *HybridScreenTransport) PeerInfo(target protocol.ClientId) (PeerTransportInfo, bool) {
	if h == nil {
		return PeerTransportInfo{}, false
	}
	if h.direct != nil {
		if maxP, ok := h.direct.PeerDirectReady(target); ok && maxP > WVS1MinFrameSize {
			return PeerTransportInfo{
				ClientID:   target,
				Path:       PathP2PDirect,
				MaxPayload: maxP,
			}, true
		}
	}
	if h.whisper != nil {
		return h.whisper.PeerInfo(target)
	}
	return PeerTransportInfo{}, false
}

// SendToTargets sends directly to P2P peers and forwards any fallback targets to Whisper
// only when the packet fits inside the Whisper payload ceiling.
func (h *HybridScreenTransport) SendToTargets(targets []protocol.ClientId, wvs1Frame []byte) error {
	if len(targets) == 0 {
		return nil
	}
	if h == nil {
		return ErrCryptoUnavailable
	}
	if h.direct == nil {
		if h.whisper == nil {
			return ErrCryptoUnavailable
		}
		return h.whisper.SendToTargets(targets, wvs1Frame)
	}
	_, fallback, err := h.direct.SendDirect(targets, WVS1Magic, wvs1Frame)
	if len(fallback) > 0 && h.whisper != nil {
		if maxW := h.whisper.sender.MaxWhisperRawPayload(fallback); maxW > 0 && len(wvs1Frame) <= maxW {
			if wErr := h.whisper.SendToTargets(fallback, wvs1Frame); wErr != nil && err == nil {
				err = wErr
			}
		}
	}
	return err
}

// OnPathChanged registers a listener for P2P <-> Whisper transitions.
func (h *HybridScreenTransport) OnPathChanged(fn func(peer protocol.ClientId, path TransportPathKind)) func() {
	if fn == nil {
		return func() {}
	}
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.listeners[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

// Close releases the path-change listener.
func (h *HybridScreenTransport) Close() error {
	if h.unsubPath != nil {
		h.unsubPath()
		h.unsubPath = nil
	}
	return nil
}

// AIMDController adapts target bitrate and frame rate based on 2-second viewer_stats feedback.
type AIMDController struct {
	preset          PresetParams
	curBitrate      int
	curFPS          int
	congestedStreak int
	cleanStreak     int
}

// NewAIMDController initializes an AIMD loop bounded by preset.
func NewAIMDController(preset PresetParams) *AIMDController {
	return &AIMDController{
		preset:     preset,
		curBitrate: preset.BitrateBps,
		curFPS:     preset.FPS,
	}
}

// Reset updates the upper bound preset and resets current targets.
func (a *AIMDController) Reset(preset PresetParams) {
	a.preset = preset
	a.curBitrate = preset.BitrateBps
	a.curFPS = preset.FPS
	a.congestedStreak = 0
	a.cleanStreak = 0
}

// Current returns the active target bitrate and FPS.
func (a *AIMDController) Current() (bitrateBps, fps int) {
	return a.curBitrate, a.curFPS
}

// Update applies one 2-second aggregated viewer feedback sample and reports whether target changed.
func (a *AIMDController) Update(maxLossPct float64, maxDropFrames int) (bitrateBps, fps int, changed bool) {
	oldB, oldF := a.curBitrate, a.curFPS
	if maxLossPct >= 5.0 || maxDropFrames >= 2 {
		a.cleanStreak = 0
		a.congestedStreak++
		nextB := int(float64(a.curBitrate) * 0.75)
		if nextB < MinBitrateBps {
			nextB = MinBitrateBps
		}
		a.curBitrate = nextB
		if a.congestedStreak >= 2 {
			a.curFPS = stepDownFPS(a.curFPS)
			a.congestedStreak = 0
		}
	} else if maxLossPct < 1.0 && maxDropFrames == 0 {
		a.congestedStreak = 0
		a.cleanStreak++
		if a.cleanStreak >= 3 {
			a.cleanStreak = 0
			nextB := int(float64(a.curBitrate) * 1.10)
			if nextB > a.preset.BitrateBps {
				nextB = a.preset.BitrateBps
			}
			a.curBitrate = nextB
			if a.curBitrate >= int(float64(a.preset.BitrateBps)*0.8) && a.curFPS < a.preset.FPS {
				a.curFPS = stepUpFPS(a.curFPS, a.preset.FPS)
			}
		}
	} else {
		a.congestedStreak = 0
		a.cleanStreak = 0
	}
	return a.curBitrate, a.curFPS, a.curBitrate != oldB || a.curFPS != oldF
}

func stepDownFPS(cur int) int {
	switch {
	case cur > 20:
		return 20
	case cur > 15:
		return 15
	case cur > 10:
		return 10
	default:
		return cur
	}
}

func stepUpFPS(cur, maxFPS int) int {
	next := maxFPS
	switch {
	case cur < 15:
		next = 15
	case cur < 20:
		next = 20
	case cur < 30:
		next = 30
	}
	if next > maxFPS {
		next = maxFPS
	}
	return next
}

// ComputeWhisperBudget returns the maximum allowed screen bitrate when sharing Whisper bandwidth
// with active FEAT-029 VLAN traffic (per docs §5.2 coexistence arbitration).
func ComputeWhisperBudget(path TransportPathKind, desiredBitrate int, vlanActiveBPS uint64) int {
	if path == PathP2PDirect {
		return desiredBitrate
	}
	if vlanActiveBPS > 100*1024 && desiredBitrate > 450_000 {
		return 450_000
	}
	if path == PathWhisperStandard && desiredBitrate > 1_000_000 {
		return 1_000_000
	}
	if path == PathWhisperJumbo && desiredBitrate > 1_600_000 {
		return 1_600_000
	}
	return desiredBitrate
}

// FramePaceWindow returns the pacing window and tick/batch schedule.
// IDR frames can spread slightly wider (up to 60ms) to mitigate UDP burst loss (Phase 0 Risk #6).
func FramePaceWindow(frameInterval time.Duration, isKey bool, nPackets int) (tick time.Duration, batch int) {
	return FramePaceWindowForPath(PathWhisperStandard, frameInterval, isKey, nPackets)
}

// FramePaceWindowForPath tunes burst batching separately for P2P direct vs Whisper.
func FramePaceWindowForPath(path TransportPathKind, frameInterval time.Duration, isKey bool, nPackets int) (tick time.Duration, batch int) {
	if nPackets <= 0 {
		return 0, 0
	}
	capWin := 40 * time.Millisecond
	if isKey {
		capWin = 60 * time.Millisecond
	}
	win := (frameInterval * 3) / 4
	if isKey && win < 40*time.Millisecond {
		win = frameInterval
	}
	if win > capWin {
		win = capWin
	}
	if win < 2*time.Millisecond {
		return 0, nPackets
	}
	maxBatch := 6
	tick = 3 * time.Millisecond
	if path == PathP2PDirect {
		maxBatch = 10
		tick = 2 * time.Millisecond
	}
	ticks := int(win / tick)
	if ticks < 1 {
		ticks = 1
	}
	batch = (nPackets + ticks - 1) / ticks
	if batch < 2 {
		batch = 2
	}
	if batch > maxBatch {
		batch = maxBatch
		needTicks := (nPackets + batch - 1) / batch
		if needTicks > 0 {
			adj := win / time.Duration(needTicks)
			if adj >= time.Millisecond && adj < tick {
				tick = adj
			}
		}
	}
	return tick, batch
}

// SimpleRateLimiter enforces a non-blocking token bucket for control messages.
type SimpleRateLimiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

// NewSimpleRateLimiter creates a token bucket with rate tokens/sec and burst capacity.
func NewSimpleRateLimiter(rate, burst float64, now time.Time) *SimpleRateLimiter {
	return &SimpleRateLimiter{rate: rate, burst: burst, tokens: burst, last: now}
}

// Allow consumes one token if available at now.
func (l *SimpleRateLimiter) Allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last.IsZero() {
		l.last = now
	}
	if dt := now.Sub(l.last).Seconds(); dt > 0 {
		l.tokens += dt * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
	}
	if l.tokens < 1.0 {
		return false
	}
	l.tokens -= 1.0
	return true
}
