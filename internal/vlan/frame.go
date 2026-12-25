//go:build !android && !ios

package vlan

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"ts3client/protocol"
)

const (
	// FrameMagic identifies WVL1 encrypted VLAN frames inside VoiceWhisper(NP=0).
	FrameMagic = "WVL1"

	// FrameVersion is the current WVL1 wire version (bits 0..1 of FLG).
	FrameVersion uint8 = 0x01

	// FrameHeaderSize is the plaintext AAD header length: Magic(4) + FLG(1) + KID(1) + Seq(4).
	FrameHeaderSize = 10

	// MinFrameSize is the smallest valid WVL1 packet (10B AAD + 16B GCM tag = 26B).
	MinFrameSize = FrameHeaderSize + GCMTagSize

	// FragHeaderSize is the encrypted inner fragmentation subheader: MsgID(2) + FragIdx(1) + FragCnt(1).
	FragHeaderSize = 4

	// MaxBroadcast3WhisperData is max VoiceWhisper(NP=0) Data bytes for M=3 peers (487 - 11).
	MaxBroadcast3WhisperData = 476

	// DefaultMTU is the low zero-fragmentation MTU safe for both unicast (M=1) and 4-node broadcast (M=3).
	DefaultMTU = 440

	// FragMTU fits cleanly inside 3 fragments at M=3 (446 * 3 = 1338 >= 1280).
	FragMTU = 1280

	// MaxFragCount bounds fragments per message.
	MaxFragCount = 8

	// MaxInFlightPerPeer bounds concurrent partially-reassembled messages per peer.
	MaxInFlightPerPeer = 16

	// DefaultReassemblyTimeout comfortably exceeds the ~91ms max jitter observed in Phase 0.
	DefaultReassemblyTimeout = 250 * time.Millisecond

	// FLG bit layout.
	flagVersionMask  uint8 = 0x03
	flagTypeShift          = 2
	flagTypeMask     uint8 = 0x0C
	FlagIsFrag       uint8 = 0x10
	FlagIsGroup      uint8 = 0x20
	flagReservedMask uint8 = 0xC0
)

// PayloadType occupies bits 2..3 of WVL1 FLG.
type PayloadType uint8

const (
	PayloadIPv4     PayloadType = 0
	PayloadAppRelay PayloadType = 1
	PayloadDataPing PayloadType = 2
	PayloadDataPong PayloadType = 3
)

var (
	// ErrInvalidFrame indicates a malformed WVL1 header or reserved flag bits set.
	ErrInvalidFrame = errors.New("vlan: invalid WVL1 frame")
	// ErrPayloadTooLarge indicates payload exceeds single-packet or fragmentation limits.
	ErrPayloadTooLarge = errors.New("vlan: payload too large")
)

// FrameHeader represents the 10-byte Big-Endian WVL1 plaintext AAD header.
type FrameHeader struct {
	Version uint8
	Type    PayloadType
	IsFrag  bool
	IsGroup bool
	KeyID   uint8
	Seq     uint32
}

// Flags encodes Version, Type, IsFrag, and IsGroup into the wire FLG byte.
func (h FrameHeader) Flags() uint8 {
	f := (h.Version & flagVersionMask) | ((uint8(h.Type) << flagTypeShift) & flagTypeMask)
	if h.IsFrag {
		f |= FlagIsFrag
	}
	if h.IsGroup {
		f |= FlagIsGroup
	}
	return f
}

// MarshalTo writes the 10-byte header into dst[0:10] and returns dst[:10].
func (h FrameHeader) MarshalTo(dst []byte) []byte {
	out := dst[:FrameHeaderSize]
	out[0] = 'W'
	out[1] = 'V'
	out[2] = 'L'
	out[3] = '1'
	out[4] = h.Flags()
	out[5] = h.KeyID
	binary.BigEndian.PutUint32(out[6:10], h.Seq)
	return out
}

// IsWVL1Data checks whether a raw VoiceWhisper payload starts with "WVL1" and meets MinFrameSize.
func IsWVL1Data(raw []byte) bool {
	return len(raw) >= MinFrameSize && raw[0] == 'W' && raw[1] == 'V' && raw[2] == 'L' && raw[3] == '1'
}

// ParseFrameHeader parses a 10-byte WVL1 header without allocating.
func ParseFrameHeader(raw []byte) (FrameHeader, bool) {
	if !IsWVL1Data(raw) {
		return FrameHeader{}, false
	}
	flg := raw[4]
	if flg&flagReservedMask != 0 {
		return FrameHeader{}, false
	}
	ver := flg & flagVersionMask
	if ver != FrameVersion {
		return FrameHeader{}, false
	}
	return FrameHeader{
		Version: ver,
		Type:    PayloadType((flg & flagTypeMask) >> flagTypeShift),
		IsFrag:  flg&FlagIsFrag != 0,
		IsGroup: flg&FlagIsGroup != 0,
		KeyID:   raw[5],
		Seq:     binary.BigEndian.Uint32(raw[6:10]),
	}, true
}

// FragHeader is the 4-byte encrypted fragmentation subheader prepended when FlagIsFrag is set.
type FragHeader struct {
	MsgID   uint16
	FragIdx uint8
	FragCnt uint8
}

// FragmentPayload splits payload into fragments prefixed with the 4-byte FragHeader.
// Each returned slice has length <= FragHeaderSize + maxChunk.
func FragmentPayload(msgID uint16, payload []byte, maxChunk int) ([][]byte, error) {
	if maxChunk <= 0 {
		return nil, fmt.Errorf("%w: invalid maxChunk %d", ErrPayloadTooLarge, maxChunk)
	}
	if len(payload) == 0 {
		out := make([]byte, FragHeaderSize)
		binary.BigEndian.PutUint16(out[0:2], msgID)
		out[2] = 0
		out[3] = 1
		return [][]byte{out}, nil
	}
	cnt := (len(payload) + maxChunk - 1) / maxChunk
	if cnt > MaxFragCount {
		return nil, fmt.Errorf("%w: %d fragments > max %d", ErrPayloadTooLarge, cnt, MaxFragCount)
	}
	frags := make([][]byte, cnt)
	for i := 0; i < cnt; i++ {
		start := i * maxChunk
		end := start + maxChunk
		if end > len(payload) {
			end = len(payload)
		}
		buf := make([]byte, FragHeaderSize+(end-start))
		binary.BigEndian.PutUint16(buf[0:2], msgID)
		buf[2] = uint8(i)
		buf[3] = uint8(cnt)
		copy(buf[FragHeaderSize:], payload[start:end])
		frags[i] = buf
	}
	return frags, nil
}

type fragEntry struct {
	msgID     uint16
	pType     PayloadType
	cnt       uint8
	got       uint8
	createdAt time.Time
	parts     [][]byte
}

// Reassembler reassembles fragmented WVL1 payloads per peer with bounded memory and timeout eviction.
type Reassembler struct {
	mu          sync.Mutex
	timeout     time.Duration
	maxInFlight int
	entries     map[uint16]*fragEntry
	Timeouts    uint64
	Errors      uint64
}

// NewReassembler creates a bounded fragment reassembler.
func NewReassembler(timeout time.Duration, maxInFlight int) *Reassembler {
	if timeout <= 0 {
		timeout = DefaultReassemblyTimeout
	}
	if maxInFlight <= 0 {
		maxInFlight = MaxInFlightPerPeer
	}
	return &Reassembler{
		timeout:     timeout,
		maxInFlight: maxInFlight,
		entries:     make(map[uint16]*fragEntry),
	}
}

// Add inserts a decrypted fragmented inner payload (starting with the 4-byte FragHeader).
// When the message is complete, it returns (reassembledPayload, payloadType, true).
func (r *Reassembler) Add(pType PayloadType, inner []byte, now time.Time) ([]byte, PayloadType, bool) {
	if len(inner) < FragHeaderSize {
		r.mu.Lock()
		r.Errors++
		r.mu.Unlock()
		return nil, 0, false
	}
	msgID := binary.BigEndian.Uint16(inner[0:2])
	idx := inner[2]
	cnt := inner[3]
	if cnt == 0 || cnt > MaxFragCount || idx >= cnt {
		r.mu.Lock()
		r.Errors++
		r.mu.Unlock()
		return nil, 0, false
	}
	chunk := inner[FragHeaderSize:]

	r.mu.Lock()
	defer r.mu.Unlock()

	r.gcLocked(now)

	ent, exists := r.entries[msgID]
	if !exists {
		if len(r.entries) >= r.maxInFlight {
			// Evict oldest entry to enforce strict memory ceiling.
			var oldestID uint16
			var oldestAt time.Time
			first := true
			for id, e := range r.entries {
				if first || e.createdAt.Before(oldestAt) {
					first = false
					oldestID = id
					oldestAt = e.createdAt
				}
			}
			delete(r.entries, oldestID)
			r.Timeouts++
		}
		ent = &fragEntry{
			msgID:     msgID,
			pType:     pType,
			cnt:       cnt,
			createdAt: now,
			parts:     make([][]byte, cnt),
		}
		r.entries[msgID] = ent
	} else if ent.cnt != cnt || ent.pType != pType {
		delete(r.entries, msgID)
		r.Errors++
		return nil, 0, false
	}

	if ent.parts[idx] != nil {
		// Duplicate fragment: ignore idempotently.
		return nil, 0, false
	}
	cp := make([]byte, len(chunk))
	copy(cp, chunk)
	ent.parts[idx] = cp
	ent.got++

	if ent.got < ent.cnt {
		return nil, 0, false
	}

	total := 0
	for _, p := range ent.parts {
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range ent.parts {
		out = append(out, p...)
	}
	delete(r.entries, msgID)
	return out, ent.pType, true
}

// GC removes expired incomplete fragment entries.
func (r *Reassembler) GC(now time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gcLocked(now)
}

func (r *Reassembler) gcLocked(now time.Time) int {
	removed := 0
	for id, e := range r.entries {
		if now.Sub(e.createdAt) >= r.timeout {
			delete(r.entries, id)
			r.Timeouts++
			removed++
		}
	}
	return removed
}

// Reset discards all in-flight fragment buffers.
func (r *Reassembler) Reset() {
	r.mu.Lock()
	clear(r.entries)
	r.mu.Unlock()
}

// Snapshot returns current pending message count, timeouts, and format errors.
func (r *Reassembler) Snapshot() (pending int, timeouts, errs uint64) {
	r.mu.Lock()
	pending = len(r.entries)
	timeouts = r.Timeouts
	errs = r.Errors
	r.mu.Unlock()
	return
}

// MaxUnfragPlaintext returns the maximum plaintext bytes fitting inside one encrypted WVL1 frame
// for the given VoiceWhisper(NP=0) target list.
func MaxUnfragPlaintext(targets []protocol.ClientId) int {
	if len(targets) == 0 || len(targets) > HardMaxNodes-1 {
		return 0
	}
	whisperDataMax := 487 - (5 + 2*len(targets))
	rem := whisperDataMax - FrameHeaderSize - GCMTagSize
	if rem < 0 {
		return 0
	}
	return rem
}
