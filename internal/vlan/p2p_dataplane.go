//go:build !android && !ios

package vlan

import (
	"errors"
	"sync"

	"ts3client/protocol"
)

// HybridDataPlane wraps WhisperDataPlane and an optional P2PManager to satisfy DataPlane
// and PathAwareDataPlane. Established peers receive direct UDP datagrams; all other peers
// are batched into a single WhisperDataPlane send call.
type HybridDataPlane struct {
	mu      sync.RWMutex
	whisper *WhisperDataPlane
	p2p     *P2PManager
}

// NewHybridDataPlane creates a HybridDataPlane combining whisper fallback and optional P2P direct transport.
func NewHybridDataPlane(whisper *WhisperDataPlane, p2p *P2PManager) *HybridDataPlane {
	return &HybridDataPlane{
		whisper: whisper,
		p2p:     p2p,
	}
}

// SetP2P attaches or detaches the P2PManager dynamically.
func (h *HybridDataPlane) SetP2P(p2p *P2PManager) {
	h.mu.Lock()
	h.p2p = p2p
	h.mu.Unlock()
}

func (h *HybridDataPlane) deps() (*WhisperDataPlane, *P2PManager) {
	h.mu.RLock()
	w, p := h.whisper, h.p2p
	h.mu.RUnlock()
	return w, p
}

// IsDirect reports whether every target in targets currently routes over direct P2P UDP.
func (h *HybridDataPlane) IsDirect(targets []protocol.ClientId) bool {
	if len(targets) == 0 {
		return false
	}
	_, p := h.deps()
	if p == nil {
		return false
	}
	for _, id := range targets {
		if _, _, ok := p.PeerDirectReady(id); !ok {
			return false
		}
	}
	return true
}

// MaxPayload returns the minimum per-target payload ceiling across targets so a single
// encrypted frame is valid for every recipient (P2P direct or Whisper fallback).
func (h *HybridDataPlane) MaxPayload(targets []protocol.ClientId) int {
	if len(targets) == 0 {
		return 0
	}
	w, p := h.deps()
	if p == nil {
		if w == nil {
			return 0
		}
		return w.MaxPayload(targets)
	}

	minMax := 0
	var whisperTargets []protocol.ClientId
	for _, id := range targets {
		if maxP, _, ok := p.PeerDirectReady(id); ok {
			if minMax == 0 || maxP < minMax {
				minMax = maxP
			}
			continue
		}
		whisperTargets = append(whisperTargets, id)
	}
	if len(whisperTargets) > 0 {
		if w == nil {
			return 0
		}
		wMax := w.MaxPayload(whisperTargets)
		if wMax == 0 {
			return 0
		}
		if minMax == 0 || wMax < minMax {
			minMax = wMax
		}
	}
	return minMax
}

// Send dispatches frame directly to established P2P targets and batches remaining targets
// into a single WhisperDataPlane send call. Hard P2P send errors fall back to Whisper when
// the frame fits; otherwise the peer is demoted to PathWhisper immediately.
func (h *HybridDataPlane) Send(targets []protocol.ClientId, frame []byte) error {
	if len(targets) == 0 {
		return errors.New("vlan: target list is empty")
	}
	w, p := h.deps()
	if p == nil {
		if w == nil {
			return errors.New("vlan: no dataplane available")
		}
		return w.Send(targets, frame)
	}

	var whisperTargets []protocol.ClientId
	var firstErr error
	for _, id := range targets {
		if err, direct := p.sendWVL1ToPeer(id, frame); direct {
			if err != nil {
				p.notifySendError(id, err)
				if w != nil && len(frame) <= w.MaxPayload([]protocol.ClientId{id}) {
					whisperTargets = append(whisperTargets, id)
				} else {
					p.demotePeerToFallback(id, "hard_send_error")
					if firstErr == nil {
						firstErr = err
					}
				}
			}
			continue
		}
		whisperTargets = append(whisperTargets, id)
	}

	if len(whisperTargets) > 0 {
		if w == nil {
			return errors.New("vlan: whisper fallback unavailable")
		}
		if err := w.Send(whisperTargets, frame); err != nil {
			return err
		}
	}
	return firstErr
}

// Close closes the P2P manager and whisper dataplane.
func (h *HybridDataPlane) Close() error {
	w, p := h.deps()
	var err error
	if p != nil {
		err = p.Close()
	}
	if w != nil {
		if werr := w.Close(); werr != nil && err == nil {
			err = werr
		}
	}
	return err
}

// IsJumbo reports whether the underlying Whisper fallback has experimental jumbo frames enabled.
func (h *HybridDataPlane) IsJumbo() bool {
	w, _ := h.deps()
	return w != nil && w.IsJumbo()
}

// WhisperDataPlane returns the underlying WhisperDataPlane for raw non-WVL1 frames (e.g. WVS1).
func (h *HybridDataPlane) WhisperDataPlane() DataPlane {
	w, _ := h.deps()
	if w == nil {
		return nil
	}
	return w
}
