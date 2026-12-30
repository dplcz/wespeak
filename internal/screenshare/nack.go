//go:build !android && !ios

package screenshare

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// WVS1MediaVideo identifies encrypted H.264 video fragments in WVS1 headers.
	WVS1MediaVideo uint8 = 0
	// WVS1MediaNACK identifies selective NACK control packets riding on the WVS1 data plane.
	WVS1MediaNACK uint8 = 3

	// WVS1NACKVersion is the wire version byte inside a WVS1MediaNACK plaintext payload.
	WVS1NACKVersion uint8 = 1
	// WVS1NACKHeaderSize is version(1B) + count(1B).
	WVS1NACKHeaderSize = 2
	// WVS1NACKEntrySize is frameSeq(4B BE) + baseFrag(1B) + mask(2B BE).
	WVS1NACKEntrySize = 7
	// WVS1NACKMaxEntries caps entries per NACK packet (114B plaintext, 154B wire frame).
	WVS1NACKMaxEntries = 16

	defaultRTXMaxEntries   = 512
	defaultRTXMaxBytes     = 2 * 1024 * 1024
	defaultRTXTTL          = 900 * time.Millisecond
	defaultRTXWhisperPPS   = 120.0
	defaultRTXWhisperBurst = 24.0
	defaultRTXP2PPPS       = 400.0
	defaultRTXP2PBurst     = 60.0

	defaultMaxNACKRetries  = 6
	nackTickInterval       = 20 * time.Millisecond
	minNACKRetryInterval   = 45 * time.Millisecond
	maxNACKRetryInterval   = 200 * time.Millisecond
	nackHoleReorderGrace   = 10 * time.Millisecond
	minNACKTailWait        = 45 * time.Millisecond
	maxAdaptiveReasmWait   = 900 * time.Millisecond
	lossAdaptiveMemorySpan = 2 * time.Second
)

var (
	// ErrInvalidNACK indicates a malformed or out-of-range NACK payload.
	ErrInvalidNACK = errors.New("screenshare: invalid WVS1 NACK payload")
)

// NACKEntry describes up to 16 contiguous missing fragments of one frame.
// Bit i of Mask corresponds to fragment BaseFrag + i.
type NACKEntry struct {
	FrameSeq uint32
	BaseFrag uint8
	Mask     uint16
}

// NACKStats reports internal WVS1 NACK/retransmission counters for diagnostics and testing.
type NACKStats struct {
	NACKSent       uint64
	NACKRecv       uint64
	NACKDropped    uint64
	NACKMalformed  uint64
	RTXSentPackets uint64
	RTXRateDropped uint64
}

// EncodeNACKPayload serializes 1..WVS1NACKMaxEntries NACK records into compact binary form.
func EncodeNACKPayload(entries []NACKEntry) ([]byte, error) {
	if len(entries) == 0 || len(entries) > WVS1NACKMaxEntries {
		return nil, fmt.Errorf("%w: entry count %d", ErrInvalidNACK, len(entries))
	}
	out := make([]byte, WVS1NACKHeaderSize+len(entries)*WVS1NACKEntrySize)
	out[0] = WVS1NACKVersion
	out[1] = uint8(len(entries))
	off := WVS1NACKHeaderSize
	for _, e := range entries {
		if err := validateNACKEntry(e); err != nil {
			return nil, err
		}
		binary.BigEndian.PutUint32(out[off:off+4], e.FrameSeq)
		out[off+4] = e.BaseFrag
		binary.BigEndian.PutUint16(out[off+5:off+7], e.Mask)
		off += WVS1NACKEntrySize
	}
	return out, nil
}

// DecodeNACKPayload parses and strictly validates a compact WVS1MediaNACK payload.
func DecodeNACKPayload(data []byte) ([]NACKEntry, error) {
	if len(data) < WVS1NACKHeaderSize {
		return nil, ErrInvalidNACK
	}
	if data[0] != WVS1NACKVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrInvalidNACK, data[0])
	}
	count := int(data[1])
	if count < 1 || count > WVS1NACKMaxEntries {
		return nil, fmt.Errorf("%w: invalid count %d", ErrInvalidNACK, count)
	}
	if len(data) != WVS1NACKHeaderSize+count*WVS1NACKEntrySize {
		return nil, fmt.Errorf("%w: length %d != %d", ErrInvalidNACK, len(data), WVS1NACKHeaderSize+count*WVS1NACKEntrySize)
	}
	out := make([]NACKEntry, count)
	off := WVS1NACKHeaderSize
	for i := 0; i < count; i++ {
		e := NACKEntry{
			FrameSeq: binary.BigEndian.Uint32(data[off : off+4]),
			BaseFrag: data[off+4],
			Mask:     binary.BigEndian.Uint16(data[off+5 : off+7]),
		}
		if err := validateNACKEntry(e); err != nil {
			return nil, err
		}
		out[i] = e
		off += WVS1NACKEntrySize
	}
	return out, nil
}

func validateNACKEntry(e NACKEntry) error {
	if e.FrameSeq == 0 || e.Mask == 0 || int(e.BaseFrag) >= WVS1MaxFragCount {
		return ErrInvalidNACK
	}
	for bit := 0; bit < 16; bit++ {
		if e.Mask&(uint16(1)<<bit) != 0 && int(e.BaseFrag)+bit >= WVS1MaxFragCount {
			return ErrInvalidNACK
		}
	}
	return nil
}

// AdaptiveReassemblyTimeout widens the incomplete-frame timeout under packet loss based on RTT,
// clamped to [base, 900ms], while preserving base during clean conditions.
func AdaptiveReassemblyTimeout(base time.Duration, rttMs int, hasLoss bool) time.Duration {
	if base <= 0 {
		base = WhisperReassemblyTimeout
	}
	if !hasLoss || rttMs <= 0 {
		return base
	}
	target := time.Duration(rttMs)*3*time.Millisecond + 150*time.Millisecond
	if target < base {
		return base
	}
	if target > maxAdaptiveReasmWait {
		return maxAdaptiveReasmWait
	}
	return target
}

func nackRetryInterval(rttMs int) time.Duration {
	if rttMs <= 0 {
		return 50 * time.Millisecond
	}
	d := time.Duration(rttMs+20) * time.Millisecond
	if d < minNACKRetryInterval {
		return minNACKRetryInterval
	}
	if d > maxNACKRetryInterval {
		return maxNACKRetryInterval
	}
	return d
}

type rtxKey struct {
	streamID uint32
	frameSeq uint32
	fragIdx  uint8
	isP2P    bool
}

type rtxSlot struct {
	key      rtxKey
	hdr      WVS1Header
	chunk    []byte
	sentAt   time.Time
	occupied bool
}

// rtxCache is a bounded FIFO ring cache of recently transmitted unencrypted fragments.
// Every lookup returns a fresh chunk copy so re-sealing always runs lock-free with a new seq/nonce.
type rtxCache struct {
	mu         sync.Mutex
	maxBytes   int
	ttl        time.Duration
	ring       []rtxSlot
	head       int
	tail       int
	count      int
	totalBytes int
	index      map[rtxKey]int
}

func newRTXCache(maxEntries, maxBytes int, ttl time.Duration) *rtxCache {
	if maxEntries <= 0 {
		maxEntries = defaultRTXMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = defaultRTXMaxBytes
	}
	if ttl <= 0 {
		ttl = defaultRTXTTL
	}
	return &rtxCache{
		maxBytes: maxBytes,
		ttl:      ttl,
		ring:     make([]rtxSlot, maxEntries),
		index:    make(map[rtxKey]int, maxEntries),
	}
}

func (c *rtxCache) popOldestLocked() {
	if c.count == 0 {
		return
	}
	s := &c.ring[c.tail]
	if s.occupied {
		delete(c.index, s.key)
		c.totalBytes -= len(s.chunk)
		if c.totalBytes < 0 {
			c.totalBytes = 0
		}
		clear(s.chunk)
		s.chunk = nil
		s.occupied = false
	}
	c.tail = (c.tail + 1) % len(c.ring)
	c.count--
}

func (c *rtxCache) pruneExpiredLocked(now time.Time) {
	for c.count > 0 && now.Sub(c.ring[c.tail].sentAt) >= c.ttl {
		c.popOldestLocked()
	}
}

// Put stores an unencrypted copy of a sent video fragment indexed by (streamID, frameSeq, fragIdx, isP2P).
func (c *rtxCache) Put(hdr WVS1Header, chunk []byte, isP2P bool, now time.Time) {
	if c == nil || hdr.MediaType != WVS1MediaVideo || hdr.StreamID == 0 || hdr.FrameSeq == 0 {
		return
	}
	if hdr.FragCnt == 0 || hdr.FragIdx >= hdr.FragCnt || len(chunk) > c.maxBytes {
		return
	}
	key := rtxKey{
		streamID: hdr.StreamID,
		frameSeq: hdr.FrameSeq,
		fragIdx:  hdr.FragIdx,
		isP2P:    isP2P,
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.index[key]; exists {
		return
	}
	c.pruneExpiredLocked(now)
	for c.count > 0 && (c.count >= len(c.ring) || c.totalBytes+len(chunk) > c.maxBytes) {
		c.popOldestLocked()
	}
	cp := make([]byte, len(chunk))
	copy(cp, chunk)
	c.ring[c.head] = rtxSlot{
		key:      key,
		hdr:      hdr,
		chunk:    cp,
		sentAt:   now,
		occupied: true,
	}
	c.index[key] = c.head
	c.totalBytes += len(cp)
	c.head = (c.head + 1) % len(c.ring)
	c.count++
}

type lookupFragKey struct {
	frameSeq uint32
	fragIdx  uint8
}

// Lookup returns deduplicated, copied fragments matching entries that are still within TTL.
func (c *rtxCache) Lookup(streamID uint32, isP2P bool, entries []NACKEntry, now time.Time) []FrameFragment {
	if c == nil || streamID == 0 || len(entries) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)
	if c.count == 0 {
		return nil
	}

	var seen map[lookupFragKey]struct{}
	var out []FrameFragment
	for _, e := range entries {
		for bit := 0; bit < 16; bit++ {
			if e.Mask&(uint16(1)<<bit) == 0 {
				continue
			}
			idx := int(e.BaseFrag) + bit
			if idx >= WVS1MaxFragCount {
				continue
			}
			fragIdx := uint8(idx)
			lk := lookupFragKey{frameSeq: e.FrameSeq, fragIdx: fragIdx}
			if seen == nil {
				seen = make(map[lookupFragKey]struct{}, 16)
			}
			if _, dup := seen[lk]; dup {
				continue
			}
			seen[lk] = struct{}{}

			slotIdx, ok := c.index[rtxKey{
				streamID: streamID,
				frameSeq: e.FrameSeq,
				fragIdx:  fragIdx,
				isP2P:    isP2P,
			}]
			if !ok {
				continue
			}
			s := &c.ring[slotIdx]
			if !s.occupied || now.Sub(s.sentAt) >= c.ttl {
				continue
			}
			if s.hdr.StreamID != streamID || s.hdr.FragIdx != fragIdx || s.hdr.FragIdx >= s.hdr.FragCnt {
				continue
			}
			cp := make([]byte, len(s.chunk))
			copy(cp, s.chunk)
			out = append(out, FrameFragment{
				Header: s.hdr,
				Chunk:  cp,
			})
		}
	}
	return out
}

// Clear wipes every buffered fragment payload using clear() and empties the cache.
func (c *rtxCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	for i := range c.ring {
		if c.ring[i].occupied {
			clear(c.ring[i].chunk)
			c.ring[i].chunk = nil
			c.ring[i].occupied = false
		}
	}
	clear(c.index)
	c.head = 0
	c.tail = 0
	c.count = 0
	c.totalBytes = 0
	c.mu.Unlock()
}
