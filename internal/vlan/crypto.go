//go:build !android && !ios

package vlan

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	ts3crypto "ts3client/internal/crypto"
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
	// DefaultKeepaliveInterval controls OpPing frequency to detect ghost peers promptly.
	DefaultKeepaliveInterval = 20 * time.Second
	// DefaultPeerTimeout evicts inactive peers if notifyclientleftview is delayed or missed.
	DefaultPeerTimeout = 75 * time.Second
	// controlSigSize is raw P-256 ECDSA signature size (r[32] || s[32]).
	controlSigSize = 64
)

var (
	// ErrInvalidPublicKey indicates an X25519 key with invalid length or point.
	ErrInvalidPublicKey = errors.New("vlan: invalid X25519 public key")
	// ErrDecryptFailed indicates AES-GCM authentication failure.
	ErrDecryptFailed = errors.New("vlan: AEAD decryption failed")
	// ErrSeqExhausted indicates the sender sequence exceeded RekeySeqThreshold and must rekey.
	ErrSeqExhausted = errors.New("vlan: sequence exhausted, rekey required")
	// ErrInvalidControlSig indicates missing, malformed, UID-mismatched, or invalid prime256v1 control signature.
	ErrInvalidControlSig = errors.New("vlan: invalid control-plane identity signature")
)

// ControlSignDigest computes the canonical SHA-256 digest binding a control message
// to the channel ID, sender TS3 UID, ephemeral X25519 key, capabilities, epoch, and sealed group key.
func ControlSignDigest(cid protocol.ChannelId, uid protocol.Uid, msg ControlMessage) [32]byte {
	h := sha256.New()
	writeField := func(s string) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}
	writeField("wespeak-vlan-v1|ctrl-sig")
	writeField(fmt.Sprintf("%d", cid))
	writeField(string(uid))
	writeField(msg.Op)
	writeField(msg.SID)
	writeField(msg.EPK)
	writeField(msg.VIP)
	if msg.Cap != nil {
		writeField(fmt.Sprintf("%d:%t:%t", msg.Cap.MTU, msg.Cap.Frag, msg.Cap.Jumbo))
	} else {
		writeField("")
	}
	writeField(fmt.Sprintf("%d", msg.Codec))
	writeField(fmt.Sprintf("%d", msg.Epoch))
	writeField(msg.GKEnv)
	writeField(fmt.Sprintf("%d", msg.TS))
	var out [32]byte
	h.Sum(out[:0])
	return out
}

// SignControlMessage signs msg using the sender's TS3 prime256v1 identity private key.
func SignControlMessage(id *ts3crypto.Identity, cid protocol.ChannelId, uid protocol.Uid, msg ControlMessage) (omega string, sig string, err error) {
	if id == nil || id.PrivateKey == nil {
		return "", "", errors.New("vlan: nil TS3 identity")
	}
	omega, err = id.Omega()
	if err != nil {
		return "", "", err
	}
	digest := ControlSignDigest(cid, uid, msg)
	r, s, err := ecdsa.Sign(rand.Reader, id.PrivateKey, digest[:])
	if err != nil {
		return "", "", err
	}
	var rawSig [controlSigSize]byte
	r.FillBytes(rawSig[0:32])
	s.FillBytes(rawSig[32:64])
	return omega, EncodeKeyB64(rawSig[:]), nil
}

// VerifyControlSignature verifies that msg.Omega hashes to expectedUID and msg.Sig is a valid
// prime256v1 ECDSA signature over ControlSignDigest(cid, expectedUID, msg).
func VerifyControlSignature(cid protocol.ChannelId, expectedUID protocol.Uid, msg ControlMessage) error {
	if msg.Omega == "" || msg.Sig == "" {
		return fmt.Errorf("%w: missing omega or sig", ErrInvalidControlSig)
	}
	gotUID := ts3crypto.UIDFromOmega(msg.Omega)
	if len(gotUID) != len(expectedUID) || subtle.ConstantTimeCompare([]byte(gotUID), []byte(expectedUID)) != 1 {
		return fmt.Errorf("%w: omega UID mismatch", ErrInvalidControlSig)
	}
	pub, err := ts3crypto.DecodePublicKeyOmega(msg.Omega)
	if err != nil {
		return fmt.Errorf("%w: decode omega: %v", ErrInvalidControlSig, err)
	}
	rawSig, err := DecodeKeyB64(msg.Sig)
	if err != nil || len(rawSig) != controlSigSize {
		return fmt.Errorf("%w: invalid signature encoding", ErrInvalidControlSig)
	}
	r := new(big.Int).SetBytes(rawSig[0:32])
	s := new(big.Int).SetBytes(rawSig[32:64])
	digest := ControlSignDigest(cid, expectedUID, msg)
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return fmt.Errorf("%w: ECDSA verification failed", ErrInvalidControlSig)
	}
	return nil
}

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
	Epoch     uint32
	TXPurpose byte
	RXPurpose byte
	shared    [GroupKeySize]byte
	txRaw     [GroupKeySize]byte
	rxRaw     [GroupKeySize]byte
	TX        cipher.AEAD
	RX        cipher.AEAD
	txReplay  uint32
	RXReplay  ReplayWindow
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
	copy(pk.shared[:], shared)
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
	clear(p.shared[:])
	clear(p.txRaw[:])
	clear(p.rxRaw[:])
	p.TX = nil
	p.RX = nil
}

// DeriveP2PProbeKeys derives directional HMAC-SHA256 keys for WVP1 packets from this pair's X25519 shared secret.
func (p *PairKeys) DeriveP2PProbeKeys(cid protocol.ChannelId, myUID, peerUID protocol.Uid, psid string) (txKey, rxKey [GroupKeySize]byte, err error) {
	if p == nil || p.TX == nil || myUID == "" || peerUID == "" || myUID == peerUID || psid == "" {
		return txKey, rxKey, errors.New("vlan: invalid inputs for P2P probe key derivation")
	}
	var loUID, hiUID protocol.Uid
	iAmLo := CompareUIDPriority(myUID, peerUID) < 0
	if iAmLo {
		loUID, hiUID = myUID, peerUID
	} else {
		loUID, hiUID = peerUID, myUID
	}
	var salt [12]byte
	binary.BigEndian.PutUint64(salt[0:8], uint64(cid))
	binary.BigEndian.PutUint32(salt[8:12], p.Epoch)

	base := "wespeak-p2p-v1|probe-mac|" + fmt.Sprintf("%d", cid) + "|" + string(loUID) + "|" + string(hiUID) + "|" + psid + "|"
	loToHi, err := hkdf.Key(sha256.New, p.shared[:], salt[:], base+"lo2hi", GroupKeySize)
	if err != nil {
		return txKey, rxKey, err
	}
	defer zeroBytes(loToHi)
	hiToLo, err := hkdf.Key(sha256.New, p.shared[:], salt[:], base+"hi2lo", GroupKeySize)
	if err != nil {
		return txKey, rxKey, err
	}
	defer zeroBytes(hiToLo)

	if iAmLo {
		copy(txKey[:], loToHi)
		copy(rxKey[:], hiToLo)
	} else {
		copy(txKey[:], hiToLo)
		copy(rxKey[:], loToHi)
	}
	return txKey, rxKey, nil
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

// DeriveGroupSubkey derives a 32-byte domain-separated subkey from a 32-byte group key using HKDF-SHA256.
// salt = uint64_be(channelID) || uint32_be(epoch), info = infoPrefix + "|" + string(senderUID).
func DeriveGroupSubkey(ikm [GroupKeySize]byte, cid protocol.ChannelId, epoch uint32, senderUID protocol.Uid, infoPrefix string) ([GroupKeySize]byte, error) {
	var out [GroupKeySize]byte
	if senderUID == "" || infoPrefix == "" {
		return out, errors.New("vlan: invalid inputs for group subkey derivation")
	}
	var salt [12]byte
	binary.BigEndian.PutUint64(salt[0:8], uint64(cid))
	binary.BigEndian.PutUint32(salt[8:12], epoch)
	info := infoPrefix + "|" + string(senderUID)
	derived, err := hkdf.Key(sha256.New, ikm[:], salt[:], info, GroupKeySize)
	if err != nil {
		return out, err
	}
	copy(out[:], derived)
	clear(derived)
	return out, nil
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

// ReplayWindow implements a 256-bit sliding anti-replay window with separate Check and Commit phases
// so unauthenticated packets can never advance window state before AES-GCM verification succeeds.
// The 256-bit span absorbs out-of-order bursts when switching between Whisper and P2P paths.
type ReplayWindow struct {
	mu          sync.Mutex
	initialized bool
	maxSeq      uint32
	bitmap      [4]uint64
}

func (w *ReplayWindow) shiftLeftLocked(shift uint32) {
	if shift >= 256 {
		w.bitmap = [4]uint64{}
		return
	}
	wordShift := int(shift / 64)
	bitShift := shift % 64
	for i := 3; i >= 0; i-- {
		var v uint64
		src := i - wordShift
		if src >= 0 {
			v = w.bitmap[src] << bitShift
			if bitShift > 0 && src-1 >= 0 {
				v |= w.bitmap[src-1] >> (64 - bitShift)
			}
		}
		w.bitmap[i] = v
	}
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
	if diff >= 256 {
		return false
	}
	return (w.bitmap[diff/64] & (uint64(1) << (diff % 64))) == 0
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
		w.bitmap = [4]uint64{1, 0, 0, 0}
		return true
	}
	if seq > w.maxSeq {
		w.shiftLeftLocked(seq - w.maxSeq)
		w.bitmap[0] |= 1
		w.maxSeq = seq
		return true
	}
	diff := w.maxSeq - seq
	if diff >= 256 {
		return false
	}
	word := diff / 64
	bit := uint64(1) << (diff % 64)
	if (w.bitmap[word] & bit) != 0 {
		return false
	}
	w.bitmap[word] |= bit
	return true
}

// Reset clears replay window state.
func (w *ReplayWindow) Reset() {
	w.mu.Lock()
	w.initialized = false
	w.maxSeq = 0
	w.bitmap = [4]uint64{}
	w.mu.Unlock()
}
