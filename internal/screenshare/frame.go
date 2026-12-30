//go:build !android && !ios

package screenshare

import (
	"errors"
	"fmt"
	"time"
)

const (
	// MaxFrameTotalBytes caps a single reassembled H.264 access unit at 512 KiB.
	MaxFrameTotalBytes = 512 * 1024
	// MaxReassemblyBytes caps total in-flight reassembly buffer memory per stream at 2 MiB.
	MaxReassemblyBytes = 2 * 1024 * 1024
	// MaxInFlightFrames caps concurrent incomplete frames held per stream.
	MaxInFlightFrames = 4

	// Reassembly timeouts by path kind.
	WhisperReassemblyTimeout = 250 * time.Millisecond
	P2PReassemblyTimeout     = 120 * time.Millisecond
)

var (
	// ErrFrameTooLarge indicates a frame exceeds MaxFrameTotalBytes or WVS1MaxFragCount.
	ErrFrameTooLarge = errors.New("screenshare: frame exceeds fragment or size limit")
)

// FrameFragment holds one unencrypted WVS1 fragment header and chunk slice.
type FrameFragment struct {
	Header WVS1Header
	Chunk  []byte
}

// FragmentFrame slices an encoded H.264 access unit into <=255 chunks of at most maxChunkBytes.
func FragmentFrame(streamID, frameSeq, timestampMs uint32, isKey, hasParams bool, mediaType uint8, data []byte, maxChunkBytes int) ([]FrameFragment, error) {
	if maxChunkBytes <= 0 {
		return nil, fmt.Errorf("%w: invalid chunk budget %d", ErrFrameTooLarge, maxChunkBytes)
	}
	if len(data) > MaxFrameTotalBytes {
		return nil, fmt.Errorf("%w: %dB > %dB", ErrFrameTooLarge, len(data), MaxFrameTotalBytes)
	}
	cnt := 1
	if len(data) > 0 {
		cnt = (len(data) + maxChunkBytes - 1) / maxChunkBytes
	}
	if cnt > WVS1MaxFragCount {
		return nil, fmt.Errorf("%w: %d fragments > %d", ErrFrameTooLarge, cnt, WVS1MaxFragCount)
	}
	out := make([]FrameFragment, cnt)
	for i := 0; i < cnt; i++ {
		start := i * maxChunkBytes
		end := start + maxChunkBytes
		if end > len(data) {
			end = len(data)
		}
		var chunk []byte
		if start < len(data) {
			chunk = data[start:end]
		}
		out[i] = FrameFragment{
			Header: WVS1Header{
				StreamID:     streamID,
				FrameSeq:     frameSeq,
				TimestampMs:  timestampMs,
				FragIdx:      uint8(i),
				FragCnt:      uint8(cnt),
				IsKeyFrame:   isKey,
				HasParamSets: hasParams,
				MediaType:    mediaType,
			},
			Chunk: chunk,
		}
	}
	return out, nil
}

// ReassembledFrame is a complete verified access unit ready for H.264 decoding.
type ReassembledFrame struct {
	StreamID     uint32
	FrameSeq     uint32
	TimestampMs  uint32
	IsKeyFrame   bool
	HasParamSets bool
	Data         []byte
}

// LossStats summarizes frame-level loss and clustering (Phase 0 Risk #6).
type LossStats struct {
	FramesCompleted    uint64
	FramesDropped      uint64
	IsolatedLossEvents uint64
	BurstLossEvents    uint64
	LastFrameSeq       uint32
	AwaitingIDR        bool
}

type pendingFrame struct {
	frameSeq     uint32
	timestampMs  uint32
	isKey        bool
	hasParams    bool
	fragCnt      uint8
	receivedCnt  int
	totalBytes   int
	createdAt    time.Time
	frags        [][]byte
	receivedMask []bool
}

// FrameReassembler reassembles WVS1 fragments with strict memory bounds,
// IDR eviction of older incomplete frames, and zero dirty-stream forwarding.
type FrameReassembler struct {
	streamID    uint32
	timeout     time.Duration
	frames      map[uint32]*pendingFrame
	totalBytes  int
	hasLastDone bool
	lastDoneSeq uint32
	awaitingIDR bool
	inLossBurst bool
	stats       LossStats
}

// NewFrameReassembler creates a reassembler bound to streamID.
func NewFrameReassembler(streamID uint32, timeout time.Duration) *FrameReassembler {
	if timeout <= 0 {
		timeout = WhisperReassemblyTimeout
	}
	return &FrameReassembler{
		streamID: streamID,
		timeout:  timeout,
		frames:   make(map[uint32]*pendingFrame, MaxInFlightFrames),
	}
}

// Reset switches the reassembler to a new streamID and wipes all buffered fragments.
func (r *FrameReassembler) Reset(streamID uint32) {
	for k, pf := range r.frames {
		for i := range pf.frags {
			clear(pf.frags[i])
		}
		delete(r.frames, k)
	}
	r.streamID = streamID
	r.totalBytes = 0
	r.hasLastDone = false
	r.lastDoneSeq = 0
	r.awaitingIDR = true
	r.inLossBurst = false
	r.stats = LossStats{AwaitingIDR: true}
}

// SetTimeout adjusts the incomplete-frame timeout on transport path transitions.
func (r *FrameReassembler) SetTimeout(timeout time.Duration) {
	if timeout > 0 {
		r.timeout = timeout
	}
}

// ForceAwaitIDR marks the stream as requiring a clean IDR before delivering further P frames.
func (r *FrameReassembler) ForceAwaitIDR() {
	r.clearAllPending()
	r.awaitingIDR = true
	r.stats.AwaitingIDR = true
}

func (r *FrameReassembler) clearAllPending() {
	for k, pf := range r.frames {
		for i := range pf.frags {
			clear(pf.frags[i])
		}
		delete(r.frames, k)
	}
	r.totalBytes = 0
}

func (r *FrameReassembler) deletePending(seq uint32) {
	if pf, ok := r.frames[seq]; ok {
		r.totalBytes -= pf.totalBytes
		if r.totalBytes < 0 {
			r.totalBytes = 0
		}
		for i := range pf.frags {
			clear(pf.frags[i])
		}
		delete(r.frames, seq)
	}
}

func (r *FrameReassembler) dropOlderThan(seq uint32) int {
	dropped := 0
	for k := range r.frames {
		if k < seq {
			r.deletePending(k)
			dropped++
		}
	}
	return dropped
}

func (r *FrameReassembler) recordLoss(framesLost uint64) {
	if framesLost == 0 {
		return
	}
	r.stats.FramesDropped += framesLost
	if r.inLossBurst || framesLost > 1 {
		r.stats.BurstLossEvents++
	} else {
		r.stats.IsolatedLossEvents++
	}
	r.inLossBurst = true
	r.awaitingIDR = true
	r.stats.AwaitingIDR = true
}

// Stats returns a snapshot of frame-level delivery and loss clustering counters.
func (r *FrameReassembler) Stats() LossStats {
	st := r.stats
	st.AwaitingIDR = r.awaitingIDR
	st.LastFrameSeq = r.lastDoneSeq
	return st
}

// GC expires stale incomplete frames. Returns needIDR=true if a loss forced awaitingIDR.
func (r *FrameReassembler) GC(now time.Time) (needIDR bool) {
	var expired uint64
	for k, pf := range r.frames {
		if now.Sub(pf.createdAt) >= r.timeout {
			r.deletePending(k)
			expired++
		}
	}
	if expired > 0 {
		r.recordLoss(expired)
		return true
	}
	return false
}

// Add inserts one decrypted WVS1 video fragment.
// Returns (frame, true, false) when a clean decodable frame completes,
// or (nil, false, true) when a loss/gap requires requesting a fresh IDR.
func (r *FrameReassembler) Add(h WVS1Header, chunk []byte, now time.Time) (frame *ReassembledFrame, complete bool, needIDR bool) {
	if r.streamID != 0 && h.StreamID != r.streamID {
		return nil, false, false
	}
	if h.FragCnt == 0 || h.FragIdx >= h.FragCnt || len(chunk) > MaxFrameTotalBytes {
		return nil, false, false
	}
	needIDR = r.GC(now)

	// Reject frames older than or equal to the last completed frame.
	if r.hasLastDone && h.FrameSeq <= r.lastDoneSeq {
		return nil, false, needIDR
	}
	// While awaiting IDR, ignore all non-keyframe fragments to keep decoder clean.
	if r.awaitingIDR && !h.IsKeyFrame {
		return nil, false, needIDR
	}

	pf := r.frames[h.FrameSeq]
	if pf == nil {
		// Enforce MaxInFlightFrames by evicting the oldest incomplete frame.
		for len(r.frames) >= MaxInFlightFrames {
			var oldestSeq uint32
			first := true
			for seq := range r.frames {
				if first || seq < oldestSeq {
					oldestSeq = seq
					first = false
				}
			}
			r.deletePending(oldestSeq)
			if !h.IsKeyFrame {
				r.recordLoss(1)
				needIDR = true
			}
		}
		pf = &pendingFrame{
			frameSeq:     h.FrameSeq,
			timestampMs:  h.TimestampMs,
			isKey:        h.IsKeyFrame,
			hasParams:    h.HasParamSets,
			fragCnt:      h.FragCnt,
			createdAt:    now,
			frags:        make([][]byte, h.FragCnt),
			receivedMask: make([]bool, h.FragCnt),
		}
		r.frames[h.FrameSeq] = pf
	} else if pf.fragCnt != h.FragCnt {
		r.deletePending(h.FrameSeq)
		r.recordLoss(1)
		return nil, false, true
	}

	if pf.receivedMask[h.FragIdx] {
		return nil, false, needIDR
	}
	if pf.totalBytes+len(chunk) > MaxFrameTotalBytes {
		r.deletePending(h.FrameSeq)
		r.recordLoss(1)
		return nil, false, true
	}
	if r.totalBytes+len(chunk) > MaxReassemblyBytes {
		r.clearAllPending()
		r.recordLoss(1)
		return nil, false, true
	}

	buf := make([]byte, len(chunk))
	copy(buf, chunk)
	pf.frags[h.FragIdx] = buf
	pf.receivedMask[h.FragIdx] = true
	pf.receivedCnt++
	pf.totalBytes += len(chunk)
	r.totalBytes += len(chunk)

	if pf.receivedCnt < int(pf.fragCnt) {
		return nil, false, needIDR
	}

	// Frame is complete. Concatenate and remove from pending table.
	data := make([]byte, 0, pf.totalBytes)
	for _, f := range pf.frags {
		data = append(data, f...)
	}
	isKey := pf.isKey
	hasParams := pf.hasParams
	tsMs := pf.timestampMs
	seq := pf.frameSeq
	r.deletePending(seq)

	if isKey {
		// New complete IDR evicts all older incomplete frames and restores clean decoding.
		r.dropOlderThan(seq)
		r.awaitingIDR = false
		r.inLossBurst = false
		r.hasLastDone = true
		r.lastDoneSeq = seq
		r.stats.FramesCompleted++
		r.stats.AwaitingIDR = false
		r.stats.LastFrameSeq = seq
		return &ReassembledFrame{
			StreamID:     h.StreamID,
			FrameSeq:     seq,
			TimestampMs:  tsMs,
			IsKeyFrame:   true,
			HasParamSets: hasParams,
			Data:         data,
		}, true, false
	}

	// Non-keyframe: reject if frame sequence skipped ahead (lost P frame).
	if r.hasLastDone && seq > r.lastDoneSeq+1 {
		gap := uint64(seq - r.lastDoneSeq - 1)
		r.recordLoss(gap)
		return nil, false, true
	}

	r.hasLastDone = true
	r.lastDoneSeq = seq
	r.inLossBurst = false
	r.stats.FramesCompleted++
	r.stats.LastFrameSeq = seq
	return &ReassembledFrame{
		StreamID:     h.StreamID,
		FrameSeq:     seq,
		TimestampMs:  tsMs,
		IsKeyFrame:   false,
		HasParamSets: hasParams,
		Data:         data,
	}, true, false
}
