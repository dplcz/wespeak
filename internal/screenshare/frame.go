//go:build !android && !ios

package screenshare

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

const (
	// MaxFrameTotalBytes caps a single reassembled H.264 access unit at 512 KiB.
	MaxFrameTotalBytes = 512 * 1024
	// MaxReassemblyBytes caps total in-flight reassembly buffer memory per stream at 2 MiB.
	MaxReassemblyBytes = 2 * 1024 * 1024
	// MaxInFlightFrames caps concurrent incomplete frames held per stream.
	MaxInFlightFrames = 6

	// Reassembly timeouts by path kind.
	WhisperReassemblyTimeout = 350 * time.Millisecond
	P2PReassemblyTimeout     = 220 * time.Millisecond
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
	lastFragAt   time.Time
	maxRecvIdx   int
	frags        [][]byte
	receivedMask []bool
	holeSince    []time.Time
	lastNackAt   []time.Time
	nackCount    []uint8
}

type readyFrame struct {
	frame     *ReassembledFrame
	createdAt time.Time
}

// FrameReassembler reassembles WVS1 fragments with strict memory bounds,
// selective NACK tracking, bounded out-of-order completion buffering,
// IDR eviction of older incomplete frames, and zero dirty-stream forwarding.
type FrameReassembler struct {
	streamID        uint32
	timeout         time.Duration
	frames          map[uint32]*pendingFrame
	ready           map[uint32]readyFrame
	totalBytes      int
	hasLastDone     bool
	lastDoneSeq     uint32
	maxSeenFrameSeq uint32
	awaitingIDR     bool
	inLossBurst     bool
	stats           LossStats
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
		ready:    make(map[uint32]readyFrame, MaxInFlightFrames),
	}
}

// Reset switches the reassembler to a new streamID and wipes all buffered fragments.
func (r *FrameReassembler) Reset(streamID uint32) {
	r.clearAllPending()
	r.streamID = streamID
	r.hasLastDone = false
	r.lastDoneSeq = 0
	r.maxSeenFrameSeq = 0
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
	r.maxSeenFrameSeq = 0
	r.awaitingIDR = true
	r.stats.AwaitingIDR = true
}

func (r *FrameReassembler) clearAllReady() {
	for k, rf := range r.ready {
		if rf.frame != nil {
			r.totalBytes -= len(rf.frame.Data)
			clear(rf.frame.Data)
		}
		delete(r.ready, k)
	}
	if r.totalBytes < 0 {
		r.totalBytes = 0
	}
}

func (r *FrameReassembler) clearAllPending() {
	for k, pf := range r.frames {
		for i := range pf.frags {
			clear(pf.frags[i])
		}
		delete(r.frames, k)
	}
	r.clearAllReady()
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

func (r *FrameReassembler) deleteReady(seq uint32) {
	if rf, ok := r.ready[seq]; ok {
		if rf.frame != nil {
			r.totalBytes -= len(rf.frame.Data)
			if r.totalBytes < 0 {
				r.totalBytes = 0
			}
			clear(rf.frame.Data)
		}
		delete(r.ready, seq)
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
	for k := range r.ready {
		if k < seq {
			r.deleteReady(k)
			dropped++
		}
	}
	return dropped
}

func (r *FrameReassembler) recordLoss(framesLost uint64) {
	if framesLost == 0 {
		return
	}
	r.clearAllReady()
	// Drop orphaned non-keyframe pending entries so they stop generating NACKs while awaiting IDR.
	for k, pf := range r.frames {
		if !pf.isKey {
			r.deletePending(k)
		}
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

func (r *FrameReassembler) hasPendingIDRLessThan(seq uint32) bool {
	for k, pf := range r.frames {
		if pf.isKey && k < seq {
			return true
		}
	}
	return false
}

// Stats returns a snapshot of frame-level delivery and loss clustering counters.
func (r *FrameReassembler) Stats() LossStats {
	st := r.stats
	st.AwaitingIDR = r.awaitingIDR
	st.LastFrameSeq = r.lastDoneSeq
	return st
}

// HasActiveGap reports whether any buffered frame currently exhibits a packet gap or out-of-order hold.
func (r *FrameReassembler) HasActiveGap() bool {
	if len(r.ready) > 0 {
		return true
	}
	for _, pf := range r.frames {
		if r.maxSeenFrameSeq > pf.frameSeq {
			return true
		}
		for i := 0; i < pf.maxRecvIdx && i < int(pf.fragCnt); i++ {
			if !pf.receivedMask[i] {
				return true
			}
		}
	}
	return false
}

func (r *FrameReassembler) isFragDue(pf *pendingFrame, idx int, crossFrame bool, now time.Time, retryInterval time.Duration, maxRetries int) bool {
	if pf.receivedMask[idx] {
		return false
	}
	if maxRetries > 0 && int(pf.nackCount[idx]) >= maxRetries {
		return false
	}
	if pf.nackCount[idx] > 0 {
		return now.Sub(pf.lastNackAt[idx]) >= retryInterval
	}
	// On the same frame (no later frame yet), allow a brief grace window for minor UDP jitter/reordering
	// so 0% loss with small packet jitter emits 0 spurious NACKs.
	if !crossFrame && idx < pf.maxRecvIdx && !pf.holeSince[idx].IsZero() && now.Sub(pf.holeSince[idx]) < nackHoleReorderGrace {
		return false
	}
	return true
}

// HasDueNACK reports without mutating state whether at least one missing fragment is ready for NACK.
func (r *FrameReassembler) HasDueNACK(now time.Time, retryInterval time.Duration, maxRetries int) bool {
	if len(r.frames) == 0 || maxRetries <= 0 {
		return false
	}
	tailWait := max(minNACKTailWait, retryInterval)
	for _, pf := range r.frames {
		crossFrame := r.maxSeenFrameSeq > pf.frameSeq
		includeTail := crossFrame || now.Sub(pf.lastFragAt) >= tailWait
		limit := pf.maxRecvIdx
		if includeTail {
			limit = int(pf.fragCnt)
		}
		for i := 0; i < limit; i++ {
			if r.isFragDue(pf, i, crossFrame, now, retryInterval, maxRetries) {
				return true
			}
		}
	}
	return false
}

// CollectNACKs gathers up to maxEntries compact NACK records for missing fragments whose retry
// interval has elapsed and whose retry count is below maxRetries.
// Same-frame holes wait a brief reordering grace period; trailing fragments (after maxRecvIdx)
// are only requested after a later frame arrives or tailWait elapses, ensuring 0% packet loss
// produces 0 NACK packets even under frame pacing and mild UDP jitter.
func (r *FrameReassembler) CollectNACKs(now time.Time, retryInterval time.Duration, maxRetries int, maxEntries int) []NACKEntry {
	if len(r.frames) == 0 || maxRetries <= 0 || maxEntries <= 0 {
		return nil
	}
	if retryInterval <= 0 {
		retryInterval = minNACKRetryInterval
	}
	tailWait := max(minNACKTailWait, retryInterval)

	seqs := make([]uint32, 0, len(r.frames))
	for seq := range r.frames {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })

	var entries []NACKEntry
	for _, seq := range seqs {
		pf := r.frames[seq]
		if pf == nil || pf.frameSeq == 0 {
			continue
		}
		crossFrame := r.maxSeenFrameSeq > pf.frameSeq
		includeTail := crossFrame || now.Sub(pf.lastFragAt) >= tailWait
		limit := pf.maxRecvIdx
		if includeTail {
			limit = int(pf.fragCnt)
		}
		for i := 0; i < limit; {
			if !r.isFragDue(pf, i, crossFrame, now, retryInterval, maxRetries) {
				i++
				continue
			}
			base := i
			var mask uint16
			for bit := 0; bit < 16 && base+bit < limit; bit++ {
				idx := base + bit
				if r.isFragDue(pf, idx, crossFrame, now, retryInterval, maxRetries) {
					mask |= uint16(1) << bit
					pf.lastNackAt[idx] = now
					pf.nackCount[idx]++
				}
			}
			if mask != 0 {
				entries = append(entries, NACKEntry{
					FrameSeq: pf.frameSeq,
					BaseFrag: uint8(base),
					Mask:     mask,
				})
				if len(entries) >= maxEntries {
					return entries
				}
			}
			i = base + 16
		}
	}
	return entries
}

// GC expires stale incomplete frames (and stale unrecoverable gaps holding ready frames).
// Returns needIDR=true if a loss forced awaitingIDR.
func (r *FrameReassembler) GC(now time.Time) (needIDR bool) {
	return r.gcExcept(now, 0, false)
}

func (r *FrameReassembler) gcExcept(now time.Time, keepSeq uint32, hasKeep bool) (needIDR bool) {
	var expired uint64
	for k, pf := range r.frames {
		if hasKeep && k == keepSeq {
			continue
		}
		if now.Sub(pf.createdAt) >= r.timeout {
			r.deletePending(k)
			expired++
		}
	}
	if expired > 0 {
		r.recordLoss(expired)
		return true
	}
	// Expire ready-queue holds when the immediately missing frame has 0 fragments buffered.
	if r.hasLastDone && len(r.ready) > 0 {
		missingSeq := r.lastDoneSeq + 1
		if _, inPending := r.frames[missingSeq]; !inPending {
			var earliest time.Time
			minReady := uint32(0)
			first := true
			for seq, rf := range r.ready {
				if first || seq < minReady {
					minReady = seq
					first = false
				}
				if earliest.IsZero() || rf.createdAt.Before(earliest) {
					earliest = rf.createdAt
				}
			}
			if !earliest.IsZero() && now.Sub(earliest) >= r.timeout {
				gap := uint64(1)
				if minReady > r.lastDoneSeq+1 {
					gap = uint64(minReady - r.lastDoneSeq - 1)
				}
				r.recordLoss(gap)
				return true
			}
		}
	}
	return false
}

// DrainReady pops and returns any contiguous ready frames starting at lastDoneSeq+1.
func (r *FrameReassembler) DrainReady() []*ReassembledFrame {
	if !r.hasLastDone || len(r.ready) == 0 {
		return nil
	}
	var out []*ReassembledFrame
	for {
		nextSeq := r.lastDoneSeq + 1
		rf, ok := r.ready[nextSeq]
		if !ok {
			break
		}
		delete(r.ready, nextSeq)
		if rf.frame != nil {
			r.totalBytes -= len(rf.frame.Data)
			if r.totalBytes < 0 {
				r.totalBytes = 0
			}
		}
		r.lastDoneSeq = nextSeq
		r.inLossBurst = false
		r.stats.FramesCompleted++
		r.stats.LastFrameSeq = nextSeq
		out = append(out, rf.frame)
	}
	return out
}

// Add inserts one decrypted WVS1 video fragment.
// Returns (frame, true, false) when a clean decodable frame completes,
// or (nil, false, true) when a loss/gap requires requesting a fresh IDR.
func (r *FrameReassembler) Add(h WVS1Header, chunk []byte, now time.Time) (frame *ReassembledFrame, complete bool, needIDR bool) {
	f, _, need := r.addInternal(h, chunk, now, false)
	if len(f) > 0 {
		return f[0], true, need
	}
	return nil, false, need
}

// AddBatch inserts one decrypted WVS1 video fragment and returns all newly deliverable
// frames in strict frame-sequence order (flushing any ready frames unblocked by completion).
func (r *FrameReassembler) AddBatch(h WVS1Header, chunk []byte, now time.Time) (frames []*ReassembledFrame, needIDR bool) {
	frames, _, needIDR = r.addInternal(h, chunk, now, true)
	return frames, needIDR
}

func (r *FrameReassembler) evictOldestInFlight() (evicted bool) {
	var oldestSeq uint32
	inPending := false
	first := true
	for seq := range r.frames {
		if first || seq < oldestSeq {
			oldestSeq = seq
			inPending = true
			first = false
		}
	}
	for seq := range r.ready {
		if first || seq < oldestSeq {
			oldestSeq = seq
			inPending = false
			first = false
		}
	}
	if first {
		return false
	}
	if inPending {
		r.deletePending(oldestSeq)
	} else {
		r.deleteReady(oldestSeq)
	}
	return true
}

func (r *FrameReassembler) addInternal(h WVS1Header, chunk []byte, now time.Time, drainAll bool) (frames []*ReassembledFrame, complete bool, needIDR bool) {
	if r.streamID != 0 && h.StreamID != r.streamID {
		return nil, false, false
	}
	if h.FragCnt == 0 || h.FragIdx >= h.FragCnt || len(chunk) > MaxFrameTotalBytes {
		return nil, false, false
	}
	// Expire stale other frames while letting an arriving fragment finish its own frame right near the deadline.
	needIDR = r.gcExcept(now, h.FrameSeq, true)

	// Reject frames older than or equal to the last completed frame or already buffered as ready.
	if r.hasLastDone && h.FrameSeq <= r.lastDoneSeq {
		return nil, false, needIDR
	}
	if h.FrameSeq > r.maxSeenFrameSeq {
		r.maxSeenFrameSeq = h.FrameSeq
	}
	if _, exists := r.ready[h.FrameSeq]; exists {
		return nil, false, needIDR
	}
	// While awaiting IDR, ignore non-keyframe fragments unless they follow an active in-flight IDR
	// currently being recovered via NACK (otherwise discarding them poisons the recovered GOP).
	if r.awaitingIDR && !h.IsKeyFrame && !r.hasPendingIDRLessThan(h.FrameSeq) {
		return nil, false, needIDR
	}

	pf := r.frames[h.FrameSeq]
	if pf == nil {
		// Enforce MaxInFlightFrames across both incomplete and ready frames.
		for len(r.frames)+len(r.ready) >= MaxInFlightFrames {
			if !r.evictOldestInFlight() {
				break
			}
			if !h.IsKeyFrame {
				r.recordLoss(1)
				return nil, false, true
			}
		}
		pf = &pendingFrame{
			frameSeq:     h.FrameSeq,
			timestampMs:  h.TimestampMs,
			isKey:        h.IsKeyFrame,
			hasParams:    h.HasParamSets,
			fragCnt:      h.FragCnt,
			createdAt:    now,
			lastFragAt:   now,
			maxRecvIdx:   -1,
			frags:        make([][]byte, h.FragCnt),
			receivedMask: make([]bool, h.FragCnt),
			holeSince:    make([]time.Time, h.FragCnt),
			lastNackAt:   make([]time.Time, h.FragCnt),
			nackCount:    make([]uint8, h.FragCnt),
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
	pf.lastFragAt = now
	if int(h.FragIdx) > pf.maxRecvIdx {
		pf.maxRecvIdx = int(h.FragIdx)
		for i := 0; i < pf.maxRecvIdx; i++ {
			if !pf.receivedMask[i] && pf.holeSince[i].IsZero() {
				pf.holeSince[i] = now
			}
		}
	}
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

	rf := &ReassembledFrame{
		StreamID:     h.StreamID,
		FrameSeq:     seq,
		TimestampMs:  tsMs,
		IsKeyFrame:   isKey,
		HasParamSets: hasParams,
		Data:         data,
	}

	if isKey {
		// New complete IDR evicts all older incomplete/ready frames and restores clean decoding.
		r.dropOlderThan(seq)
		r.awaitingIDR = false
		r.inLossBurst = false
		r.hasLastDone = true
		r.lastDoneSeq = seq
		r.stats.FramesCompleted++
		r.stats.AwaitingIDR = false
		r.stats.LastFrameSeq = seq
		out := []*ReassembledFrame{rf}
		if drainAll {
			out = append(out, r.DrainReady()...)
		}
		return out, true, false
	}

	// Non-keyframe completed while still awaiting an in-flight IDR or ahead of a missing frame:
	// hold in bounded ordered ready queue (never emit ahead of its IDR or missing predecessor).
	if r.awaitingIDR || (r.hasLastDone && seq > r.lastDoneSeq+1) {
		if r.totalBytes+len(data) > MaxReassemblyBytes || len(r.frames)+len(r.ready) >= MaxInFlightFrames {
			clear(data)
			r.clearAllPending()
			gap := uint64(1)
			if r.hasLastDone && seq > r.lastDoneSeq+1 {
				gap = uint64(seq - r.lastDoneSeq - 1)
			}
			r.recordLoss(gap)
			return nil, false, true
		}
		r.ready[seq] = readyFrame{frame: rf, createdAt: now}
		r.totalBytes += len(data)
		return nil, false, needIDR
	}

	r.hasLastDone = true
	r.lastDoneSeq = seq
	r.inLossBurst = false
	r.stats.FramesCompleted++
	r.stats.LastFrameSeq = seq
	out := []*ReassembledFrame{rf}
	if drainAll {
		out = append(out, r.DrainReady()...)
	}
	return out, true, false
}
