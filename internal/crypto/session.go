package crypto

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync"
)

// FakeKey and FakeNonce are the static initial AES-128-EAX parameters used for
// handshake commands before SharedIV takes effect (ts3protocol.md §3).
var (
	FakeKey   = [16]byte{0x63, 0x3A, 0x5C, 0x77, 0x69, 0x6E, 0x64, 0x6F, 0x77, 0x73, 0x5C, 0x73, 0x79, 0x73, 0x74, 0x65} // c:\windows\syste
	FakeNonce = [16]byte{0x6D, 0x5C, 0x66, 0x69, 0x72, 0x65, 0x77, 0x61, 0x6C, 0x6C, 0x33, 0x32, 0x2E, 0x63, 0x70, 0x6C} // m\firewall32.cpl
)

// Direction identifies packet flow direction for TS3 key derivation.
type Direction byte

const (
	DirS2C Direction = 0x30 // Client <- Server
	DirC2S Direction = 0x31 // Client -> Server
)

type cacheKey struct {
	dir   Direction
	pType byte
	genID uint32
}

const (
	// maxCachedGenRetain retains the latest generation plus two preceding generations
	// per (dir, pType) stream so adjacent out-of-order wraparound packets stay hot
	// while older genIDs are reclaimed immediately.
	maxCachedGenRetain uint32 = 2
	maxTrackedPType           = 9
)

// Session manages TS3 symmetric packet encryption/decryption keys and cache.
type Session struct {
	mu          sync.RWMutex
	sharedIV    []byte // 20 bytes (v1) or 64 bytes (v2)
	sharedMac   [8]byte
	initialized bool
	cache       map[cacheKey][32]byte
	maxGen      [2][maxTrackedPType]uint32
	hasMaxGen   [2][maxTrackedPType]bool
}

// NewSession returns an uninitialized crypto session (only FakeKey works until SetSharedSecret is called).
func NewSession() *Session {
	return &Session{
		cache: make(map[cacheKey][32]byte, 16),
	}
}

// SetSharedSecret installs SharedIV (20B or 64B) and SharedMac (8B).
func (s *Session) SetSharedSecret(sharedIV []byte, sharedMac [8]byte) error {
	if len(sharedIV) != 20 && len(sharedIV) != 64 {
		return errors.New("crypto: SharedIV must be 20 or 64 bytes")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sharedIV = append([]byte(nil), sharedIV...)
	s.sharedMac = sharedMac
	s.initialized = true
	clear(s.cache)
	s.maxGen = [2][maxTrackedPType]uint32{}
	s.hasMaxGen = [2][maxTrackedPType]bool{}
	return nil
}

// IsInitialized reports whether SharedIV has been installed.
func (s *Session) IsInitialized() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.initialized
}

// SharedMac returns the 8-byte MAC placed in unencrypted packets (Ping/Pong/unencrypted Voice).
func (s *Session) SharedMac() [8]byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sharedMac
}

func (s *Session) deriveKeyNonce(dir Direction, pType byte, genID uint32, pID uint16) (key, nonce [16]byte, err error) {
	ck := cacheKey{dir: dir, pType: pType & 0x0F, genID: genID}

	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return key, nonce, errors.New("crypto: session not initialized")
	}
	base, ok := s.cache[ck]
	siv := s.sharedIV
	s.mu.RUnlock()

	if !ok {
		var tmp [70]byte
		tmp[0] = byte(dir)
		tmp[1] = pType & 0x0F
		binary.BigEndian.PutUint32(tmp[2:6], genID)
		copy(tmp[6:], siv)
		base = sha256.Sum256(tmp[:6+len(siv)])

		s.mu.Lock()
		if s.initialized {
			di := int(ck.dir & 1)
			pt := int(ck.pType)
			if pt < maxTrackedPType {
				if !s.hasMaxGen[di][pt] || ck.genID > s.maxGen[di][pt] {
					s.hasMaxGen[di][pt] = true
					s.maxGen[di][pt] = ck.genID
					s.cache[ck] = base
					if ck.genID > maxCachedGenRetain {
						cutoff := ck.genID - maxCachedGenRetain
						for k := range s.cache {
							if k.dir == ck.dir && k.pType == ck.pType && k.genID < cutoff {
								delete(s.cache, k)
							}
						}
					}
				} else if s.maxGen[di][pt] <= maxCachedGenRetain || ck.genID >= s.maxGen[di][pt]-maxCachedGenRetain {
					s.cache[ck] = base
				}
			} else {
				s.cache[ck] = base
			}
		}
		s.mu.Unlock()
	}

	copy(key[:], base[:16])
	copy(nonce[:], base[16:32])
	key[0] ^= byte(pID >> 8)
	key[1] ^= byte(pID & 0xFF)
	return key, nonce, nil
}

// EncryptC2S encrypts an outgoing Client->Server packet payload using SharedIV (or FakeKey if useFake is true).
func (s *Session) EncryptC2S(pType byte, pID uint16, genID uint32, meta, payload []byte, useFake bool) ([]byte, [8]byte, error) {
	return s.EncryptC2STo(nil, pType, pID, genID, meta, payload, useFake)
}

// EncryptC2STo encrypts an outgoing Client->Server packet payload into dst using SharedIV
// (or FakeKey if useFake is true), reusing dst when cap(dst) >= len(payload).
func (s *Session) EncryptC2STo(dst []byte, pType byte, pID uint16, genID uint32, meta, payload []byte, useFake bool) ([]byte, [8]byte, error) {
	if useFake {
		return EAXEncryptTo(dst, FakeKey[:], FakeNonce[:], meta, payload)
	}
	key, nonce, err := s.deriveKeyNonce(DirC2S, pType, genID, pID)
	if err != nil {
		return nil, [8]byte{}, err
	}
	return EAXEncryptTo(dst, key[:], nonce[:], meta, payload)
}

// DecryptS2C decrypts an incoming Server->Client packet payload using SharedIV (or FakeKey if useFake is true).
func (s *Session) DecryptS2C(pType byte, pID uint16, genID uint32, meta, ciphertext []byte, mac [8]byte, useFake bool) ([]byte, error) {
	return s.DecryptS2CTo(nil, pType, pID, genID, meta, ciphertext, mac, useFake)
}

// DecryptS2CTo decrypts an incoming Server->Client packet payload into dst using SharedIV
// (or FakeKey if useFake is true), reusing dst when cap(dst) >= len(ciphertext).
func (s *Session) DecryptS2CTo(dst []byte, pType byte, pID uint16, genID uint32, meta, ciphertext []byte, mac [8]byte, useFake bool) ([]byte, error) {
	if useFake {
		return EAXDecryptTo(dst, FakeKey[:], FakeNonce[:], meta, ciphertext, mac)
	}
	key, nonce, err := s.deriveKeyNonce(DirS2C, pType, genID, pID)
	if err != nil {
		return nil, err
	}
	return EAXDecryptTo(dst, key[:], nonce[:], meta, ciphertext, mac)
}
