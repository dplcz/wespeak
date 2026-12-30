//go:build !android && !ios

package screenshare

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	// WVS1MagicBytes identifies FEAT-030 encrypted screen-share media frames.
	WVS1MagicBytes = "WVS1"
	WVS1Version    = 0x01
	WVS1AADSize    = 14
	WVS1InnerSize  = 10
	WVS1TagSize    = 16
	// WVS1MinFrameSize is 14B AAD + 10B inner header + 16B GCM tag = 40B (>= vlan.MinFrameSize 26B).
	WVS1MinFrameSize = WVS1AADSize + WVS1InnerSize + WVS1TagSize
	// WVS1MaxFragCount is the 1-byte fragment count ceiling.
	WVS1MaxFragCount = 255

	wvs1FlagVersionMask = 0x03
	wvs1FlagMediaShift  = 2
	wvs1FlagKeyFrame    = 1 << 4
	wvs1FlagHasParams   = 1 << 5
	wvs1FlagIsGroup     = 1 << 6
	wvs1FlagReserved    = 1 << 7

	noncePurposeScreenGroup = 0x05
)

var (
	// WVS1Magic is the 4-byte wire magic prefix.
	WVS1Magic = [4]byte{'W', 'V', 'S', '1'}
	// ErrInvalidWVS1 indicates malformed header or magic.
	ErrInvalidWVS1 = errors.New("screenshare: invalid WVS1 frame")
	// ErrReplay indicates duplicate or stale sequence number outside 256-bit window.
	ErrReplay = errors.New("screenshare: replayed WVS1 sequence")
)

// WVS1Header describes the authenticated header and inner video subheader.
type WVS1Header struct {
	KeyID        uint8
	StreamID     uint32
	Seq          uint32
	FrameSeq     uint32
	TimestampMs  uint32
	FragIdx      uint8
	FragCnt      uint8
	IsKeyFrame   bool
	HasParamSets bool
	MediaType    uint8
}

// ReplayWindow256 is a 256-bit sliding replay window (pre-check before AEAD, commit after).
type ReplayWindow256 struct {
	initialized bool
	maxSeq      uint32
	bits        [4]uint64
}

// Check reports whether seq is potentially fresh (does not mutate window state).
func (w *ReplayWindow256) Check(seq uint32) bool {
	if seq == 0 {
		return false
	}
	if !w.initialized {
		return true
	}
	if seq > w.maxSeq {
		return true
	}
	diff := w.maxSeq - seq
	if diff >= 256 {
		return false
	}
	return (w.bits[diff>>6] & (uint64(1) << (diff & 63))) == 0
}

// Commit marks seq as seen after authentication succeeds.
func (w *ReplayWindow256) Commit(seq uint32) {
	if seq == 0 {
		return
	}
	if !w.initialized {
		w.initialized = true
		w.maxSeq = seq
		w.bits = [4]uint64{1, 0, 0, 0}
		return
	}
	if seq > w.maxSeq {
		shift := seq - w.maxSeq
		if shift >= 256 {
			w.bits = [4]uint64{1, 0, 0, 0}
		} else {
			w.shiftLeft(shift)
			w.bits[0] |= 1
		}
		w.maxSeq = seq
		return
	}
	diff := w.maxSeq - seq
	if diff < 256 {
		w.bits[diff>>6] |= uint64(1) << (diff & 63)
	}
}

func (w *ReplayWindow256) shiftLeft(n uint32) {
	words := int(n >> 6)
	bits := n & 63
	var next [4]uint64
	for i := 3; i >= words; i-- {
		v := w.bits[i-words] << bits
		if bits > 0 && i-words-1 >= 0 {
			v |= w.bits[i-words-1] >> (64 - bits)
		}
		next[i] = v
	}
	w.bits = next
}

// WVS1Codec encrypts and decrypts WVS1 frames for the Phase 0 probe.
type WVS1Codec struct {
	aead  cipher.AEAD
	epoch uint32
}

// NewWVS1ProbeCodec derives an AES-256-GCM codec from a session token (Phase 0 coexistence probe).
func NewWVS1ProbeCodec(seed []byte, epoch uint32) (*WVS1Codec, error) {
	sum := sha256.Sum256(seed)
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &WVS1Codec{aead: aead, epoch: epoch}, nil
}

func (c *WVS1Codec) makeNonce(seq uint32) [12]byte {
	var n [12]byte
	n[0] = noncePurposeScreenGroup
	binary.BigEndian.PutUint32(n[4:8], c.epoch)
	binary.BigEndian.PutUint32(n[8:12], seq)
	return n
}

// Seal encodes and AES-256-GCM encrypts one WVS1 fragment into dst (reusing dst if large enough).
func (c *WVS1Codec) Seal(dst []byte, h WVS1Header, chunk []byte) ([]byte, error) {
	if h.FragCnt == 0 || h.FragIdx >= h.FragCnt {
		return nil, fmt.Errorf("%w: bad frag %d/%d", ErrInvalidWVS1, h.FragIdx, h.FragCnt)
	}
	total := WVS1AADSize + WVS1InnerSize + len(chunk) + WVS1TagSize
	if cap(dst) < total {
		dst = make([]byte, total)
	} else {
		dst = dst[:total]
	}
	copy(dst[0:4], WVS1Magic[:])
	flg := byte(WVS1Version) | ((h.MediaType & 0x03) << wvs1FlagMediaShift) | wvs1FlagIsGroup
	if h.IsKeyFrame {
		flg |= wvs1FlagKeyFrame
	}
	if h.HasParamSets {
		flg |= wvs1FlagHasParams
	}
	dst[4] = flg
	dst[5] = byte(c.epoch & 0xFF)
	binary.BigEndian.PutUint32(dst[6:10], h.StreamID)
	binary.BigEndian.PutUint32(dst[10:14], h.Seq)

	var plainBuf [WVS1InnerSize + 1400]byte
	plainLen := WVS1InnerSize + len(chunk)
	var plain []byte
	if plainLen <= len(plainBuf) {
		plain = plainBuf[:plainLen]
	} else {
		plain = make([]byte, plainLen)
	}
	binary.BigEndian.PutUint32(plain[0:4], h.FrameSeq)
	binary.BigEndian.PutUint32(plain[4:8], h.TimestampMs)
	plain[8] = h.FragIdx
	plain[9] = h.FragCnt
	copy(plain[WVS1InnerSize:], chunk)

	nonce := c.makeNonce(h.Seq)
	c.aead.Seal(dst[WVS1AADSize:WVS1AADSize], nonce[:], plain, dst[:WVS1AADSize])
	return dst, nil
}

// Open validates header, checks replay window, decrypts, and commits seq on success.
func (c *WVS1Codec) Open(pkt []byte, rw *ReplayWindow256) (WVS1Header, []byte, error) {
	if len(pkt) < WVS1MinFrameSize {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	if pkt[0] != 'W' || pkt[1] != 'V' || pkt[2] != 'S' || pkt[3] != '1' {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	flg := pkt[4]
	if flg&wvs1FlagVersionMask != WVS1Version || flg&wvs1FlagReserved != 0 {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	seq := binary.BigEndian.Uint32(pkt[10:14])
	if rw != nil && !rw.Check(seq) {
		return WVS1Header{}, nil, ErrReplay
	}
	nonce := c.makeNonce(seq)
	plain, err := c.aead.Open(nil, nonce[:], pkt[WVS1AADSize:], pkt[:WVS1AADSize])
	if err != nil {
		return WVS1Header{}, nil, err
	}
	if rw != nil {
		rw.Commit(seq)
	}
	h := WVS1Header{
		KeyID:        pkt[5],
		StreamID:     binary.BigEndian.Uint32(pkt[6:10]),
		Seq:          seq,
		FrameSeq:     binary.BigEndian.Uint32(plain[0:4]),
		TimestampMs:  binary.BigEndian.Uint32(plain[4:8]),
		FragIdx:      plain[8],
		FragCnt:      plain[9],
		IsKeyFrame:   flg&wvs1FlagKeyFrame != 0,
		HasParamSets: flg&wvs1FlagHasParams != 0,
		MediaType:    (flg >> wvs1FlagMediaShift) & 0x03,
	}
	if h.FragCnt == 0 || h.FragIdx >= h.FragCnt {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	return h, plain[WVS1InnerSize:], nil
}

// ComputeFramePace computes tick interval and packets per tick so nPackets spreads smoothly
// across min(frameInterval*3/4, 40ms) in 2..6 packet bursts per tick.
func ComputeFramePace(frameInterval time.Duration, nPackets int) (tick time.Duration, batch int) {
	if nPackets <= 0 {
		return 0, 0
	}
	win := (frameInterval * 3) / 4
	if win > 40*time.Millisecond {
		win = 40 * time.Millisecond
	}
	if win < 2*time.Millisecond {
		return 0, nPackets
	}
	// Aim for 2..5 ms ticks emitting 2..6 packets per tick.
	tick = 3 * time.Millisecond
	ticks := int(win / tick)
	if ticks < 1 {
		ticks = 1
	}
	batch = (nPackets + ticks - 1) / ticks
	if batch < 2 {
		batch = 2
	}
	if batch > 6 {
		batch = 6
		// Tighten tick slightly so we still finish within win when possible.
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
