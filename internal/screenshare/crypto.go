//go:build !android && !ios

package screenshare

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"ts3client/protocol"
)

const (
	// GroupKeyInfoPrefix domain-separates HKDF screen keys from FEAT-029 VLAN keys.
	GroupKeyInfoPrefix = "wespeak-screen-v1|group"
	// RekeySeqThreshold mirrors vlan.RekeySeqThreshold to avoid uint32 nonce exhaustion.
	RekeySeqThreshold uint32 = 1 << 31
)

var (
	// ErrCryptoUnavailable is returned when FEAT-029 group key material is not ready.
	ErrCryptoUnavailable = errors.New("screenshare: group encryption key unavailable")
	// ErrDecryptFailed indicates AES-256-GCM authentication failure.
	ErrDecryptFailed = errors.New("screenshare: WVS1 decryption failed")
)

// GroupKeyMaterial carries an HKDF-derived 32-byte subkey (never raw VLAN group key bytes).
type GroupKeyMaterial struct {
	ChannelID protocol.ChannelId
	SenderUID protocol.Uid
	Epoch     uint32
	Key       [32]byte
}

// GroupCryptoProvider is the narrow read-only interface implemented over vlan.Manager.
type GroupCryptoProvider interface {
	SessionContext() (cid protocol.ChannelId, sid string, ok bool)
	IsPeerEstablished(peerID protocol.ClientId) (protocol.Uid, bool)
	EstablishedPeers() []protocol.ClientId
	DeriveOwnGroupSubkey(infoPrefix string) (GroupKeyMaterial, bool)
	DerivePeerGroupSubkey(from protocol.ClientId, keyID uint8, infoPrefix string) (GroupKeyMaterial, bool)
}

type rxEpochState struct {
	epoch  uint32
	raw    [32]byte
	aead   cipher.AEAD
	replay ReplayWindow256
}

func (s *rxEpochState) zero() {
	if s == nil {
		return
	}
	clear(s.raw[:])
	s.aead = nil
}

type peerRXState struct {
	epochs map[uint8]*rxEpochState
}

func (p *peerRXState) zero() {
	for id, st := range p.epochs {
		st.zero()
		delete(p.epochs, id)
	}
}

type txEpochState struct {
	epoch uint32
	raw   [32]byte
	aead  cipher.AEAD
	seq   uint32
}

func (s *txEpochState) zero() {
	if s == nil {
		return
	}
	clear(s.raw[:])
	s.aead = nil
	s.seq = 0
}

// GroupSessionCipher manages HKDF-derived WVS1 AES-256-GCM TX/RX state with 256-bit replay windows.
// All derived key bytes are wiped via clear() on peer leave, rekey rollover, or session reset.
type GroupSessionCipher struct {
	provider GroupCryptoProvider

	mu      sync.Mutex
	tx      *txEpochState
	rxPeers map[protocol.ClientId]*peerRXState
}

// NewGroupSessionCipher creates a cipher backed by provider.
func NewGroupSessionCipher(provider GroupCryptoProvider) *GroupSessionCipher {
	return &GroupSessionCipher{
		provider: provider,
		rxPeers:  make(map[protocol.ClientId]*peerRXState),
	}
}

func buildWVS1Nonce(dst *[12]byte, epoch, seq uint32) {
	dst[0] = noncePurposeScreenGroup
	dst[1] = 0
	dst[2] = 0
	dst[3] = 0
	binary.BigEndian.PutUint32(dst[4:8], epoch)
	binary.BigEndian.PutUint32(dst[8:12], seq)
}

func newScreenAEAD(key [32]byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealFragment encrypts one WVS1 fragment with the current HKDF-derived own screenGroupKey.
func (c *GroupSessionCipher) SealFragment(dst []byte, h WVS1Header, chunk []byte) ([]byte, uint32, error) {
	if c == nil || c.provider == nil {
		return nil, 0, ErrCryptoUnavailable
	}
	if h.FragCnt == 0 || h.FragIdx >= h.FragCnt {
		return nil, 0, fmt.Errorf("%w: bad frag %d/%d", ErrInvalidWVS1, h.FragIdx, h.FragCnt)
	}
	mat, ok := c.provider.DeriveOwnGroupSubkey(GroupKeyInfoPrefix)
	if !ok {
		return nil, 0, ErrCryptoUnavailable
	}
	defer clear(mat.Key[:])

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tx == nil || c.tx.epoch != mat.Epoch {
		aead, err := newScreenAEAD(mat.Key)
		if err != nil {
			return nil, 0, err
		}
		if c.tx != nil {
			c.tx.zero()
		}
		c.tx = &txEpochState{
			epoch: mat.Epoch,
			raw:   mat.Key,
			aead:  aead,
		}
	}
	if c.tx.seq >= RekeySeqThreshold {
		return nil, 0, errors.New("screenshare: TX sequence exhausted, rekey required")
	}
	c.tx.seq++
	seq := c.tx.seq
	epoch := c.tx.epoch
	aead := c.tx.aead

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
	dst[5] = byte(epoch & 0xFF)
	binary.BigEndian.PutUint32(dst[6:10], h.StreamID)
	binary.BigEndian.PutUint32(dst[10:14], seq)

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

	var nonce [12]byte
	buildWVS1Nonce(&nonce, epoch, seq)
	aead.Seal(dst[WVS1AADSize:WVS1AADSize], nonce[:], plain, dst[:WVS1AADSize])
	return dst, seq, nil
}

// OpenFragment validates header, checks 256-bit replay window before AEAD, decrypts,
// and commits sequence number only after AES-256-GCM authentication succeeds.
func (c *GroupSessionCipher) OpenFragment(from protocol.ClientId, pkt []byte) (WVS1Header, []byte, error) {
	if c == nil || c.provider == nil {
		return WVS1Header{}, nil, ErrCryptoUnavailable
	}
	if len(pkt) < WVS1MinFrameSize {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	if pkt[0] != 'W' || pkt[1] != 'V' || pkt[2] != 'S' || pkt[3] != '1' {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	flg := pkt[4]
	if flg&wvs1FlagVersionMask != WVS1Version || flg&wvs1FlagReserved != 0 || flg&wvs1FlagIsGroup == 0 {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	keyID := pkt[5]
	streamID := binary.BigEndian.Uint32(pkt[6:10])
	seq := binary.BigEndian.Uint32(pkt[10:14])
	if seq == 0 {
		return WVS1Header{}, nil, ErrReplay
	}

	mat, ok := c.provider.DerivePeerGroupSubkey(from, keyID, GroupKeyInfoPrefix)
	if !ok {
		return WVS1Header{}, nil, ErrDecryptFailed
	}
	defer clear(mat.Key[:])

	c.mu.Lock()
	defer c.mu.Unlock()
	ps := c.rxPeers[from]
	if ps == nil {
		ps = &peerRXState{epochs: make(map[uint8]*rxEpochState, 2)}
		c.rxPeers[from] = ps
	}
	st := ps.epochs[keyID]
	if st == nil || st.epoch != mat.Epoch {
		aead, err := newScreenAEAD(mat.Key)
		if err != nil {
			return WVS1Header{}, nil, err
		}
		if st != nil {
			st.zero()
		}
		// Keep at most 2 epochs per peer (current + grace period).
		if len(ps.epochs) >= 2 {
			for k, old := range ps.epochs {
				if k != keyID {
					old.zero()
					delete(ps.epochs, k)
				}
			}
		}
		st = &rxEpochState{epoch: mat.Epoch, raw: mat.Key, aead: aead}
		ps.epochs[keyID] = st
	}

	if !st.replay.Check(seq) {
		return WVS1Header{}, nil, ErrReplay
	}

	var nonce [12]byte
	buildWVS1Nonce(&nonce, st.epoch, seq)
	plain, err := st.aead.Open(nil, nonce[:], pkt[WVS1AADSize:], pkt[:WVS1AADSize])
	if err != nil {
		return WVS1Header{}, nil, ErrDecryptFailed
	}
	if len(plain) < WVS1InnerSize {
		return WVS1Header{}, nil, ErrInvalidWVS1
	}
	st.replay.Commit(seq)

	h := WVS1Header{
		KeyID:        keyID,
		StreamID:     streamID,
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

// DropPeer immediately zeroes and removes all cached RX keys and replay state for peerID.
func (c *GroupSessionCipher) DropPeer(peerID protocol.ClientId) {
	c.mu.Lock()
	if ps, ok := c.rxPeers[peerID]; ok {
		ps.zero()
		delete(c.rxPeers, peerID)
	}
	c.mu.Unlock()
}

// OnRekey drops the previous TX epoch key so the next SealFragment derives the fresh epoch key.
func (c *GroupSessionCipher) OnRekey(newEpoch uint32) {
	c.mu.Lock()
	if c.tx != nil && c.tx.epoch != newEpoch {
		c.tx.zero()
		c.tx = nil
	}
	c.mu.Unlock()
}

// Reset zeroes all derived TX/RX key bytes and clears replay state.
func (c *GroupSessionCipher) Reset() {
	c.mu.Lock()
	if c.tx != nil {
		c.tx.zero()
		c.tx = nil
	}
	for id, ps := range c.rxPeers {
		ps.zero()
		delete(c.rxPeers, id)
	}
	c.mu.Unlock()
}
