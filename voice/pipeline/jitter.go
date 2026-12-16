package pipeline

import (
	"time"

	"ts3client/protocol"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

// JitterConfig configures adaptive jitter buffering for one remote speaker.
type JitterConfig struct {
	MinDepth        int // Minimum buffered frames before playout (default 1 = 20ms)
	InitialDepth    int // Starting target depth in frames (default 2 = 40ms)
	MaxDepth        int // Maximum adaptive target depth in frames (default 3 = 60ms)
	MaxBufferFrames int // Hard cap on queued frames to bound latency (default 16 = 320ms)
	MaxPLCFrames    int // Consecutive missing frames concealed before returning to idle (default 5 = 100ms)
	MaxForwardJump  int // Forward VId jump threshold that triggers stream resync (default 25 = 500ms)
}

func (c *JitterConfig) applyDefaults() {
	if c.MinDepth <= 0 {
		c.MinDepth = 1
	}
	if c.InitialDepth <= 0 {
		c.InitialDepth = 2
	}
	if c.MaxDepth <= 0 {
		c.MaxDepth = 3
	}
	if c.InitialDepth < c.MinDepth {
		c.InitialDepth = c.MinDepth
	}
	if c.MaxDepth < c.InitialDepth {
		c.MaxDepth = c.InitialDepth
	}
	if c.MaxBufferFrames <= 0 {
		c.MaxBufferFrames = 16
	}
	if c.MaxBufferFrames < c.MaxDepth+2 {
		c.MaxBufferFrames = c.MaxDepth + 2
	}
	if c.MaxPLCFrames <= 0 {
		c.MaxPLCFrames = 5
	}
	if c.MaxForwardJump <= 0 {
		c.MaxForwardJump = 25
	}
}

// JitterPacket is a single remote voice frame queued in a JitterBuffer.
type JitterPacket struct {
	VoiceID     uint16
	Codec       protocol.Codec
	Data        []byte
	Whisper     bool
	EndOfStream bool
	ReceivedAt  time.Time
}

// PopKind classifies the action returned by JitterBuffer.Pop for a 20ms playout tick.
type PopKind uint8

const (
	PopSilence PopKind = iota
	PopPacket
	PopFEC
	PopPLC
	PopEndOfStream
)

// PopResult is returned by JitterBuffer.Pop on each 20ms playout tick.
type PopResult struct {
	Kind       PopKind
	Packet     JitterPacket // Valid for PopPacket and PopEndOfStream
	NextPacket JitterPacket // Valid for PopFEC (next frame carrying LBRR for missing frame)
}

// JitterStats exposes per-speaker jitter buffer counters.
type JitterStats struct {
	PacketsReceived uint64
	PacketsPlayed   uint64
	PacketsLost     uint64
	FECRecovered    uint64
	PLCCount        uint64
	OutOfOrder      uint64
	LateDropped     uint64
	TargetDepth     int
	BufferedFrames  int
}

// JitterBuffer reorders incoming 16-bit VId packets for a single remote speaker,
// adapts depth within [MinDepth, MaxDepth] (typically 20..60ms), and coordinates FEC/PLC recovery.
// It is NOT safe for concurrent use; callers (e.g. Mixer) synchronize access externally.
type JitterBuffer struct {
	cfg JitterConfig

	active          bool
	priming         bool
	primeTicks      int
	targetDepth     int
	cleanStreak     int
	nextSeq         uint16
	lastReceivedSeq uint16
	hasReceivedSeq  bool
	consecutiveLoss int
	pendingLoss     uint64

	buf   map[uint16]JitterPacket
	stats JitterStats
}

// NewJitterBuffer creates a new per-client adaptive JitterBuffer.
func NewJitterBuffer(cfg JitterConfig) *JitterBuffer {
	cfg.applyDefaults()
	return &JitterBuffer{
		cfg:         cfg,
		targetDepth: cfg.InitialDepth,
		buf:         make(map[uint16]JitterPacket, cfg.MaxBufferFrames),
	}
}

// Reset clears queued packets and resets playback state while preserving cumulative stats.
func (jb *JitterBuffer) Reset() {
	clear(jb.buf)
	jb.active = false
	jb.priming = false
	jb.primeTicks = 0
	jb.consecutiveLoss = 0
	jb.pendingLoss = 0
	jb.hasReceivedSeq = false
}

// Push inserts an incoming voice packet into the jitter buffer.
func (jb *JitterBuffer) Push(pkt JitterPacket) {
	jb.stats.PacketsReceived++

	if jb.hasReceivedSeq && vproto.SeqDiff16(pkt.VoiceID, jb.lastReceivedSeq) < 0 {
		jb.stats.OutOfOrder++
		jb.bumpTargetDepth()
	}
	if !jb.hasReceivedSeq || vproto.SeqDiff16(pkt.VoiceID, jb.lastReceivedSeq) > 0 {
		jb.lastReceivedSeq = pkt.VoiceID
		jb.hasReceivedSeq = true
	}

	if !jb.active {
		if pkt.EndOfStream {
			return
		}
		clear(jb.buf)
		jb.active = true
		jb.priming = true
		jb.primeTicks = 0
		jb.consecutiveLoss = 0
		jb.pendingLoss = 0
		jb.nextSeq = pkt.VoiceID
		jb.buf[pkt.VoiceID] = pkt
		return
	}

	diff := vproto.SeqDiff16(pkt.VoiceID, jb.nextSeq)
	if diff < 0 {
		if jb.priming {
			// While still priming, a slightly earlier packet arrived out-of-order: shift playout start earlier.
			if -diff <= int32(jb.cfg.MaxBufferFrames) {
				jb.nextSeq = pkt.VoiceID
				jb.buf[pkt.VoiceID] = pkt
				return
			}
		}
		jb.stats.LateDropped++
		return
	}

	// Large forward jump (e.g. burst boundary after lost EOS) -> resync cleanly to new sequence.
	if diff > int32(jb.cfg.MaxForwardJump) {
		if pkt.EndOfStream {
			jb.Reset()
			return
		}
		clear(jb.buf)
		jb.priming = true
		jb.primeTicks = 0
		jb.consecutiveLoss = 0
		jb.pendingLoss = 0
		jb.nextSeq = pkt.VoiceID
		jb.buf[pkt.VoiceID] = pkt
		return
	}

	jb.buf[pkt.VoiceID] = pkt

	// Cap maximum buffered frames to prevent unbounded latency buildup.
	for len(jb.buf) > jb.cfg.MaxBufferFrames {
		delete(jb.buf, jb.nextSeq)
		jb.nextSeq++
		jb.advanceNextToPresentIfNeeded()
	}
}

// Pop retrieves the next 20ms frame action (packet, FEC recovery, PLC, EOS, or silence).
func (jb *JitterBuffer) Pop() PopResult {
	if !jb.active {
		return PopResult{Kind: PopSilence}
	}

	if jb.priming {
		hasEOS := jb.hasEndOfStreamQueued()
		if len(jb.buf) < jb.targetDepth && !hasEOS && jb.primeTicks < jb.targetDepth {
			jb.primeTicks++
			return PopResult{Kind: PopSilence}
		}
		jb.priming = false
		jb.primeTicks = 0
	}

	if pkt, ok := jb.buf[jb.nextSeq]; ok {
		delete(jb.buf, jb.nextSeq)
		jb.nextSeq++
		jb.consecutiveLoss = 0
		if pkt.EndOfStream {
			jb.Reset()
			return PopResult{Kind: PopEndOfStream, Packet: pkt}
		}
		if jb.pendingLoss > 0 {
			jb.stats.PacketsLost += jb.pendingLoss
			jb.pendingLoss = 0
		}
		jb.stats.PacketsPlayed++
		jb.cleanStreak++
		// Gradually tighten adaptive buffer depth after sustained clean delivery (~2s = 100 frames).
		if jb.cleanStreak >= 100 && jb.targetDepth > jb.cfg.MinDepth {
			jb.targetDepth--
			jb.cleanStreak = 0
		}
		return PopResult{Kind: PopPacket, Packet: pkt}
	}

	// Current expected frame is missing. Hold tentative loss in pendingLoss until a later real
	// packet arrives so end-of-speech silence tailing off without EOS is never miscounted as loss.
	jb.cleanStreak = 0
	jb.bumpTargetDepth()

	// Check if the immediate next packet is already buffered and carries Opus in-band FEC (LBRR).
	nextID := jb.nextSeq + 1
	if nextPkt, ok := jb.buf[nextID]; ok && !nextPkt.EndOfStream && codec.PacketHasFEC(nextPkt.Data) {
		jb.stats.PacketsLost += jb.pendingLoss + 1
		jb.pendingLoss = 0
		jb.nextSeq++
		jb.consecutiveLoss++
		jb.stats.FECRecovered++
		return PopResult{
			Kind:       PopFEC,
			NextPacket: nextPkt,
		}
	}

	// If next packet is an EOS marker, end immediately rather than concealing past end of speech.
	if nextPkt, ok := jb.buf[nextID]; ok && nextPkt.EndOfStream {
		delete(jb.buf, nextID)
		jb.Reset()
		return PopResult{Kind: PopEndOfStream, Packet: nextPkt}
	}

	jb.consecutiveLoss++
	if jb.consecutiveLoss > jb.cfg.MaxPLCFrames {
		if len(jb.buf) == 0 {
			// Speech burst ended cleanly without an EOS packet; discard trailing fadeout ticks.
			jb.Reset()
			return PopResult{Kind: PopSilence}
		}
		// Jump forward to the earliest buffered packet so we don't stall behind a long burst loss.
		if earliest, ok := jb.earliestSeq(); ok {
			jb.stats.PacketsLost += jb.pendingLoss + 1
			jb.pendingLoss = 0
			jb.nextSeq = earliest
			jb.consecutiveLoss = 0
			pkt := jb.buf[earliest]
			delete(jb.buf, earliest)
			jb.nextSeq++
			if pkt.EndOfStream {
				jb.Reset()
				return PopResult{Kind: PopEndOfStream, Packet: pkt}
			}
			jb.stats.PacketsPlayed++
			return PopResult{Kind: PopPacket, Packet: pkt}
		}
	}

	jb.pendingLoss++
	jb.nextSeq++
	jb.stats.PLCCount++
	return PopResult{Kind: PopPLC}
}

// Active reports whether this jitter buffer is currently playing or priming a speech burst.
func (jb *JitterBuffer) Active() bool {
	return jb.active
}

// Stats returns a snapshot of jitter buffer counters.
func (jb *JitterBuffer) Stats() JitterStats {
	s := jb.stats
	s.TargetDepth = jb.targetDepth
	s.BufferedFrames = len(jb.buf)
	return s
}

func (jb *JitterBuffer) bumpTargetDepth() {
	if jb.targetDepth < jb.cfg.MaxDepth {
		jb.targetDepth++
	}
}

func (jb *JitterBuffer) hasEndOfStreamQueued() bool {
	for _, p := range jb.buf {
		if p.EndOfStream {
			return true
		}
	}
	return false
}

func (jb *JitterBuffer) earliestSeq() (uint16, bool) {
	var (
		found bool
		best  uint16
	)
	for seq := range jb.buf {
		if !found || vproto.SeqDiff16(seq, best) < 0 {
			best = seq
			found = true
		}
	}
	return best, found
}

func (jb *JitterBuffer) advanceNextToPresentIfNeeded() {
	if len(jb.buf) == 0 {
		return
	}
	if _, ok := jb.buf[jb.nextSeq]; ok {
		return
	}
	if earliest, ok := jb.earliestSeq(); ok && vproto.SeqDiff16(earliest, jb.nextSeq) > 0 {
		jb.nextSeq = earliest
	}
}
