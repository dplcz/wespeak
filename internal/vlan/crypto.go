//go:build !android && !ios

package vlan

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"ts3client/protocol"
)

const (
	// PublicKeySize is the X25519 public key length in bytes.
	PublicKeySize = 32
	// GroupKeySize is the AES-256 group key length in bytes.
	GroupKeySize = 32
	// GCMNonceSize is the standard 96-bit AES-GCM nonce size.
	GCMNonceSize = 12
	// GCMTagSize is the 128-bit AES-GCM authentication tag size.
	GCMTagSize = 16
	// GroupKeyEnvelopeSize is the sealed gk_env wire size: nonce(12) + key(32) + tag(16).
	GroupKeyEnvelopeSize = GCMNonceSize + GroupKeySize + GCMTagSize

	// Nonce purpose bytes ensure domain separation across directions and key-wrap operations.
	noncePurposeUnicastLoToHi byte = 0x01
	noncePurposeUnicastHiToLo byte = 0x02
	noncePurposeGroup         byte = 0x03
	noncePurposeGroupKeyWrap  byte = 0x04

	// RekeySeqThreshold forces key rotation before approaching uint32 exhaustion.
	RekeySeqThreshold uint32 = 1 << 31
	// DefaultRekeyInterval forces periodic key rotation.
	DefaultRekeyInterval = 1 * time.Hour
	// DefaultEpochGrace keeps previous-epoch RX keys active during rotation handoff.
	DefaultEpochGrace = 10 * time.Second
)

var (
	// ErrInvalidPublicKey indicates an X25519 key with invalid length or point.
	ErrInvalidPublicKey = errors.New("vlan: invalid X25519 public key")
	// ErrDecryptFailed indicates AES-GCM authentication failure.
	ErrDecryptFailed = errors.New("vlan: AEAD decryption failed")
	// ErrSeqExhausted indicates the sender sequence exceeded RekeySeqThreshold and must rekey.
	ErrSeqExhausted = errors.New("vlan: sequence exhausted, rekey required")
)

func zeroBytes(b []byte) {
	clear(b)
}

// EphemeralKeyPair holds an in-memory X25519 key pair (never persisted to disk).
type EphemeralKeyPair struct {
	priv *ecdh.PrivateKey
	pub  [PublicKeySize]byte
}

// GenerateKeyPair generates a fresh ephemeral X25519 key pair.
func GenerateKeyPair() (*EphemeralKeyPair, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	kp := &EphemeralKeyPair{priv: priv}
	copy(kp.pub[:], priv.PublicKey().Bytes())
	return kp, nil
}

// PublicBytes returns a copy of the 32-byte X25519 public key.
func (k *EphemeralKeyPair) PublicBytes() [PublicKeySize]byte {
	return k.pub
}

// SharedSecret computes the X25519 shared secret with peerPubBytes.
func (k *EphemeralKeyPair) SharedSecret(peerPubBytes []byte) ([]byte, error) {
	if k == nil || k.priv == nil {
		return nil, ErrInvalidPublicKey
	}
	if len(peerPubBytes) != PublicKeySize {
		return nil, fmt.Errorf("%w: len=%d", ErrInvalidPublicKey, len(peerPubBytes))
	}
	peerPub, err := ecdh.X25519().NewPublicKey(peerPubBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPublicKey, err)
	}
	return k.priv.ECDH(peerPub)
}

// Zero clears key material references.
func (k *EphemeralKeyPair) Zero() {
	if k == nil {
		return
	}
	k.priv = nil
	clear(k.pub[:])
}

// RandomGroupKey generates a random 32-byte AES-256 group key.
func RandomGroupKey() ([GroupKeySize]byte, error) {
	var k [GroupKeySize]byte
	_, err := rand.Read(k[:])
	return k, err
}

func newAEAD(raw [GroupKeySize]byte) (cipher.AEAD, error) {
	blk, err := aes.NewCipher(raw[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

func buildGCMNonce(dst *[GCMNonceSize]byte, purpose byte, epoch, seq uint32) {
	dst[0] = purpose
	dst[1] = 0
	dst[2] = 0
	dst[3] = 0
	binary.BigEndian.PutUint32(dst[4:8], epoch)
	binary.BigEndian.PutUint32(dst[8:12], seq)
}

// PairKeys holds directional AES-256-GCM keys derived from X25519 + HKDF-SHA256 for one epoch.
type PairKeys struct {
	Epoch      uint32
	TXPurpose  byte
	RXPurpose  byte
	txRaw      [GroupKeySize]byte
	rxRaw      [GroupKeySize]byte
	TX         cipher.AEAD
	RX         cipher.AEAD
	txReplay   uint32
	RXReplay   ReplayWindow
}

// DerivePairKeys derives independent TX/RX AES-256-GCM keys bound to channelID, epoch, and ordered UIDs.
func DerivePairKeys(kp *EphemeralKeyPair, peerPub []byte, cid protocol.ChannelId, epoch uint32, myUID, peerUID protocol.Uid) (*PairKeys, error) {
	if myUID == "" || peerUID == "" || myUID == peerUID {
		return nil, errors.New("vlan: invalid peer UID pair")
	}
	shared, err := kp.SharedSecret(peerPub)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(shared)

	var loUID, hiUID protocol.Uid
	iAmLo := CompareUIDPriority(myUID, peerUID) < 0
	if iAmLo {
		loUID, hiUID = myUID, peerUID
	} else {
		loUID, hiUID = peerUID, myUID
	}

	var salt [12]byte
	binary.BigEndian.PutUint64(salt[0:8], uint64(cid))
	binary.BigEndian.PutUint32(salt[8:12], epoch)

	infoLoToHi := "wespeak-vlan-v1|unicast|" + string(loUID) + "|" + string(hiUID) + "|lo2hi"
	infoHiToLo := "wespeak-vlan-v1|unicast|" + string(loUID) + "|" + string(hiUID) + "|hi2lo"

	loToHi, err := hkdf.Key(sha256.New, shared, salt[:], infoLoToHi, GroupKeySize)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(loToHi)

	hiToLo, err := hkdf.Key(sha256.New, shared, salt[:], infoHiToLo, GroupKeySize)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(hiToLo)

	pk := &PairKeys{Epoch: epoch}
	if iAmLo {
		copy(pk.txRaw[:], loToHi)
		copy(pk.rxRaw[:], hiToLo)
		pk.TXPurpose = noncePurposeUnicastLoToHi
		pk.RXPurpose = noncePurposeUnicastHiToLo
	} else {
		copy(pk.txRaw[:], hiToLo)
		copy(pk.rxRaw[:], loToHi)
		pk.TXPurpose = noncePurposeUnicastHiToLo
		pk.RXPurpose = noncePurposeUnicastLoToHi
	}

	if pk.TX, err = newAEAD(pk.txRaw); err != nil {
		pk.Zero()
		return nil, err
	}
	if pk.RX, err = newAEAD(pk.rxRaw); err != nil {
		pk.Zero()
		return nil, err
	}
	return pk, nil
}

// NextTXSeq increments and returns the next strict monotonic unicast sequence number (starting at 1).
func (p *PairKeys) NextTXSeq() (uint32, error) {
	if p.txReplay >= RekeySeqThreshold {
		return 0, ErrSeqExhausted
	}
	p.txReplay++
	return p.txReplay, nil
}

// Zero clears raw key material and drops AEAD references.
func (p *PairKeys) Zero() {
	if p == nil {
		return
	}
	clear(p.txRaw[:])
	clear(p.rxRaw[:])
	p.TX = nil
	p.RX = nil
}

func groupWrapAAD(cid protocol.ChannelId, epoch uint32, senderUID, receiverUID protocol.Uid) []byte {
	var buf [8 + 4]byte
	binary.BigEndian.PutUint64(buf[0:8], uint64(cid))
	binary.BigEndian.PutUint32(buf[8:12], epoch)
	out := make([]byte, 0, 19+len(buf)+len(senderUID)+1+len(receiverUID))
	out = append(out, "wespeak-vlan-v1|gk|"...)
	out = append(out, buf[:]...)
	out = append(out, senderUID...)
	out = append(out, '|')
	out = append(out, receiverUID...)
	return out
}

// SealGroupKey encrypts a sender's 32-byte group key using pairwise TX key with domain-separated nonce purpose 0x04.
func SealGroupKey(pk *PairKeys, groupKey [GroupKeySize]byte, cid protocol.ChannelId, senderUID, receiverUID protocol.Uid, wrapSeq uint32) ([]byte, error) {
	if pk == nil || pk.TX == nil {
		return nil, errors.New("vlan: pairwise TX key unavailable")
	}
	var nonce [GCMNonceSize]byte
	buildGCMNonce(&nonce, noncePurposeGroupKeyWrap, pk.Epoch, wrapSeq)
	aad := groupWrapAAD(cid, pk.Epoch, senderUID, receiverUID)
	out := make([]byte, GCMNonceSize, GroupKeyEnvelopeSize)
	copy(out, nonce[:])
	return pk.TX.Seal(out, nonce[:], groupKey[:], aad), nil
}

// OpenGroupKey decrypts a sealed group key envelope from peerUID.
func OpenGroupKey(pk *PairKeys, envelope []byte, cid protocol.ChannelId, senderUID, receiverUID protocol.Uid) ([GroupKeySize]byte, error) {
	var zero [GroupKeySize]byte
	if pk == nil || pk.RX == nil {
		return zero, ErrDecryptFailed
	}
	if len(envelope) != GroupKeyEnvelopeSize {
		return zero, ErrDecryptFailed
	}
	nonce := envelope[:GCMNonceSize]
	if nonce[0] != noncePurposeGroupKeyWrap || nonce[1] != 0 || nonce[2] != 0 || nonce[3] != 0 {
		return zero, ErrDecryptFailed
	}
	envEpoch := binary.BigEndian.Uint32(nonce[4:8])
	if envEpoch != pk.Epoch {
		return zero, ErrDecryptFailed
	}
	aad := groupWrapAAD(cid, pk.Epoch, senderUID, receiverUID)
	var ptBuf [GroupKeySize]byte
	pt, err := pk.RX.Open(ptBuf[:0], nonce, envelope[GCMNonceSize:], aad)
	if err != nil || len(pt) != GroupKeySize {
		return zero, ErrDecryptFailed
	}
	var out [GroupKeySize]byte
	copy(out[:], pt)
	clear(ptBuf[:])
	return out, nil
}

// GroupKeyState holds an AES-256-GCM key and sequence/replay state for a single sender's epoch.
type GroupKeyState struct {
	Epoch  uint32
	raw    [GroupKeySize]byte
	AEAD   cipher.AEAD
	txSeq  uint32
	Replay ReplayWindow
}

// NewGroupKeyState initializes a GroupKeyState from a 32-byte key.
func NewGroupKeyState(epoch uint32, raw [GroupKeySize]byte) (*GroupKeyState, error) {
	aead, err := newAEAD(raw)
	if err != nil {
		return nil, err
	}
	return &GroupKeyState{
		Epoch: epoch,
		raw:   raw,
		AEAD:  aead,
	}, nil
}

// NextTXSeq increments and returns the next group sequence number (starting at 1).
func (g *GroupKeyState) NextTXSeq() (uint32, error) {
	if g.txSeq >= RekeySeqThreshold {
		return 0, ErrSeqExhausted
	}
	g.txSeq++
	return g.txSeq, nil
}

// Zero clears raw key material and drops AEAD references.
func (g *GroupKeyState) Zero() {
	if g == nil {
		return
	}
	clear(g.raw[:])
	g.AEAD = nil
}

// ReplayWindow implements a 64-bit sliding anti-replay window with separate Check and Commit phases
// so unauthenticated packets can never advance window state before AES-GCM verification succeeds.
type ReplayWindow struct {
	mu          sync.Mutex
	initialized bool
	maxSeq      uint32
	bitmap      uint64
}

// Check reports whether seq would be accepted without mutating the window.
func (w *ReplayWindow) Check(seq uint32) bool {
	if seq == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.initialized {
		return true
	}
	if seq > w.maxSeq {
		return true
	}
	diff := w.maxSeq - seq
	if diff >= 64 {
		return false
	}
	return (w.bitmap & (uint64(1) << diff)) == 0
}

// Commit marks seq as seen (call only after AEAD verification succeeds).
// Returns false if seq became a duplicate or too old concurrently.
func (w *ReplayWindow) Commit(seq uint32) bool {
	if seq == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.initialized {
		w.initialized = true
		w.maxSeq = seq
		w.bitmap = 1
		return true
	}
	if seq > w.maxSeq {
		shift := seq - w.maxSeq
		if shift >= 64 {
			w.bitmap = 1
		} else {
			w.bitmap = (w.bitmap << shift) | 1
		}
		w.maxSeq = seq
		return true
	}
	diff := w.maxSeq - seq
	if diff >= 64 {
		return false
	}
	bit := uint64(1) << diff
	if (w.bitmap & bit) != 0 {
		return false
	}
	w.bitmap |= bit
	return true
}

// Reset clears replay window state.
func (w *ReplayWindow) Reset() {
	w.mu.Lock()
	w.initialized = false
	w.maxSeq = 0
	w.bitmap = 0
	w.mu.Unlock()
}
