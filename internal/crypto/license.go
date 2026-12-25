package crypto

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"filippo.io/edwards25519"
)

const ts3EpochOffset uint64 = 0x50e22700 // 1356998400 (2013-01-01 00:00:00 UTC)

// TS3RootLicenseKey is the fixed root compressed Edwards25519 public key (ts3protocol.md §3.2.2.4).
var TS3RootLicenseKey = [32]byte{
	0xcd, 0x0d, 0xe2, 0xae, 0xd4, 0x63, 0x45, 0x50,
	0x9a, 0x7e, 0x3c, 0xfd, 0x8f, 0x68, 0xb3, 0xdc,
	0x75, 0x55, 0xb2, 0x9d, 0xcc, 0xec, 0x73, 0xcd,
	0x18, 0x75, 0x0f, 0x99, 0x38, 0x12, 0x40, 0x8a,
}

// LicenseBlockType identifies the kind of TS3 license block.
type LicenseBlockType uint8

const (
	LicenseBlockIntermediate LicenseBlockType = 0x00
	LicenseBlockWebsite      LicenseBlockType = 0x01
	LicenseBlockTS3Server    LicenseBlockType = 0x02
	LicenseBlockCode         LicenseBlockType = 0x03
	LicenseBlockTS5Server    LicenseBlockType = 0x08
	LicenseBlockEphemeral    LicenseBlockType = 0x20 // 32 decimal
)

// LicenseBlock represents one parsed block in an initivexpand2 license chain.
type LicenseBlock struct {
	Raw         []byte
	KeyType     byte
	PubKey      [32]byte
	BlockType   LicenseBlockType
	NotBefore   time.Time
	NotAfter    time.Time
	Issuer      string
	LicenseType uint8
	MaxClients  uint32
}

// LicenseChain is a parsed TS3 3.1+ license payload.
type LicenseChain struct {
	Version byte
	Blocks  []LicenseBlock
}

// ParseLicenseChain parses the raw (base64-decoded) `l` parameter from initivexpand2.
func ParseLicenseChain(raw []byte) (*LicenseChain, error) {
	if len(raw) < 2 {
		return nil, errors.New("license: payload too short")
	}
	if raw[0] != 0x01 {
		return nil, fmt.Errorf("license: unsupported version 0x%02x", raw[0])
	}

	chain := &LicenseChain{Version: raw[0]}
	off := 1
	for off < len(raw) {
		blockStart := off
		if off+1+32+1+4+4 > len(raw) {
			return nil, fmt.Errorf("license: truncated block header at offset %d", off)
		}
		var b LicenseBlock
		b.KeyType = raw[off]
		off++
		copy(b.PubKey[:], raw[off:off+32])
		off += 32
		b.BlockType = LicenseBlockType(raw[off])
		off++
		nb := binary.BigEndian.Uint32(raw[off : off+4])
		off += 4
		na := binary.BigEndian.Uint32(raw[off : off+4])
		off += 4
		b.NotBefore = time.Unix(int64(uint64(nb)+ts3EpochOffset), 0).UTC()
		b.NotAfter = time.Unix(int64(uint64(na)+ts3EpochOffset), 0).UTC()

		switch b.BlockType {
		case LicenseBlockIntermediate:
			if off+4 > len(raw) {
				return nil, fmt.Errorf("license: truncated intermediate block at %d", blockStart)
			}
			off += 4 // unknown 4 bytes
			issuer, nextOff, err := readNullString(raw, off)
			if err != nil {
				return nil, fmt.Errorf("license: intermediate issuer: %w", err)
			}
			b.Issuer = issuer
			off = nextOff

		case LicenseBlockWebsite, LicenseBlockCode:
			issuer, nextOff, err := readNullString(raw, off)
			if err != nil {
				return nil, fmt.Errorf("license: block %d issuer: %w", b.BlockType, err)
			}
			b.Issuer = issuer
			off = nextOff

		case LicenseBlockTS3Server:
			if off+5 > len(raw) {
				return nil, fmt.Errorf("license: truncated TS3 server block at %d", blockStart)
			}
			b.LicenseType = raw[off]
			off++
			b.MaxClients = binary.BigEndian.Uint32(raw[off : off+4])
			off += 4
			issuer, nextOff, err := readNullString(raw, off)
			if err != nil {
				return nil, fmt.Errorf("license: TS3 server issuer: %w", err)
			}
			b.Issuer = issuer
			off = nextOff

		case LicenseBlockTS5Server:
			if off+2 > len(raw) {
				return nil, fmt.Errorf("license: truncated TS5 server block at %d", blockStart)
			}
			b.LicenseType = raw[off]
			propCount := int(raw[off+1])
			off += 2
			b.MaxClients = 32
			for i := 0; i < propCount; i++ {
				if off+3 > len(raw) {
					return nil, fmt.Errorf("license: truncated TS5 property %d header", i)
				}
				propLen := int(raw[off])
				propID := raw[off+1]
				dataType := raw[off+2]
				off += 3

				// ts3protocol.md §3.2.2.2: "Length of following data" precedes propID and dataType.
				// Determine content length defensively depending on whether propLen includes the 2-byte header.
				var contentLen int
				switch dataType {
				case 0x01, 0x03:
					contentLen = 4
				case 0x02, 0x04:
					contentLen = 8
				case 0x00:
					if propLen >= 2 && off+propLen-2 <= len(raw) && raw[off+propLen-3] == 0 {
						contentLen = propLen - 2
					} else if off+propLen <= len(raw) {
						contentLen = propLen
					} else {
						return nil, fmt.Errorf("license: invalid TS5 string property len %d", propLen)
					}
				default:
					if propLen >= 2 && off+propLen-2 <= len(raw) {
						contentLen = propLen - 2
					} else {
						contentLen = propLen
					}
				}
				if off+contentLen > len(raw) {
					return nil, fmt.Errorf("license: truncated TS5 property %d content", i)
				}
				val := raw[off : off+contentLen]
				off += contentLen

				switch propID {
				case 0x02:
					b.Issuer = string(bytes.TrimRight(val, "\x00"))
				case 0x03:
					if len(val) == 4 {
						b.MaxClients = binary.BigEndian.Uint32(val)
					}
				}
			}

		case LicenseBlockEphemeral:
			// No extra content.

		default:
			return nil, fmt.Errorf("license: unknown block type 0x%02x at offset %d", b.BlockType, blockStart)
		}

		b.Raw = raw[blockStart:off]
		chain.Blocks = append(chain.Blocks, b)
	}

	if len(chain.Blocks) < 2 || len(chain.Blocks) > 8 {
		return nil, fmt.Errorf("license: invalid block count %d (want 2..8)", len(chain.Blocks))
	}
	for i, b := range chain.Blocks {
		if b.KeyType != 0x00 {
			return nil, fmt.Errorf("license: block %d unsupported key type 0x%02x (want 0x00)", i, b.KeyType)
		}
		if b.NotAfter.Before(b.NotBefore) {
			return nil, fmt.Errorf("license: block %d invalid validity range %s..%s",
				i, b.NotBefore.Format(time.RFC3339), b.NotAfter.Format(time.RFC3339))
		}
		if i > 0 {
			parent := chain.Blocks[i-1]
			if b.NotBefore.Before(parent.NotBefore) || b.NotAfter.After(parent.NotAfter) {
				return nil, fmt.Errorf("license: block %d validity %s..%s exceeds parent range %s..%s",
					i,
					b.NotBefore.Format(time.RFC3339), b.NotAfter.Format(time.RFC3339),
					parent.NotBefore.Format(time.RFC3339), parent.NotAfter.Format(time.RFC3339))
			}
		}
	}
	serverBlock := chain.Blocks[len(chain.Blocks)-2]
	if serverBlock.BlockType != LicenseBlockTS3Server && serverBlock.BlockType != LicenseBlockTS5Server {
		return nil, fmt.Errorf("license: penultimate block must be server (0x02/0x08), got 0x%02x", serverBlock.BlockType)
	}
	lastBlock := chain.Blocks[len(chain.Blocks)-1]
	if lastBlock.BlockType != LicenseBlockEphemeral {
		return nil, fmt.Errorf("license: final block must be ephemeral (0x20), got 0x%02x", lastBlock.BlockType)
	}
	return chain, nil
}

// ValidateValidity checks that every block in the license chain is valid at now.
func (c *LicenseChain) ValidateValidity(now time.Time) error {
	if c == nil || len(c.Blocks) == 0 {
		return errors.New("license: empty chain")
	}
	now = now.UTC()
	for i, b := range c.Blocks {
		if now.Before(b.NotBefore) {
			return fmt.Errorf("license: block %d not yet valid (now=%s, validFrom=%s)",
				i, now.Format(time.RFC3339), b.NotBefore.Format(time.RFC3339))
		}
		if now.After(b.NotAfter) {
			return fmt.Errorf("license: block %d expired (now=%s, validUntil=%s)",
				i, now.Format(time.RFC3339), b.NotAfter.Format(time.RFC3339))
		}
	}
	return nil
}

func readNullString(data []byte, off int) (string, int, error) {
	rel := bytes.IndexByte(data[off:], 0)
	if rel < 0 {
		return "", 0, errors.New("unterminated string")
	}
	return string(data[off : off+rel]), off + rel + 1, nil
}

// clampAndShiftDiv8 clamps a 32-byte little-endian integer per RFC 8032 / ts3protocol.md
// and divides it by 8, yielding a canonical scalar < 2^252 < L so ScalarMult(c>>3, 8*P)
// equals exact unclamped-modulo-L raw clamped multiplication even if P has torsion.
func clampedScalarDiv8(raw32 []byte) (*edwards25519.Scalar, error) {
	var c [32]byte
	copy(c[:], raw32[:32])
	c[0] &= 0xF8
	c[31] &= 0x3F
	c[31] |= 0x40

	// Shift right by 3 bits (little-endian).
	var div8 [32]byte
	for i := 0; i < 31; i++ {
		div8[i] = (c[i] >> 3) | (c[i+1] << 5)
	}
	div8[31] = c[31] >> 3

	s, err := new(edwards25519.Scalar).SetCanonicalBytes(div8[:])
	if err != nil {
		return nil, fmt.Errorf("edwards25519: canonical scalar: %w", err)
	}
	return s, nil
}

// scalarMultClamped computes clamp(raw32) * P on Edwards25519 without losing cofactor clearing.
func scalarMultClamped(raw32 []byte, p *edwards25519.Point) (*edwards25519.Point, error) {
	s, err := clampedScalarDiv8(raw32)
	if err != nil {
		return nil, err
	}
	p8 := new(edwards25519.Point).MultByCofactor(p)
	return new(edwards25519.Point).ScalarMult(s, p8), nil
}

// DeriveServerEphemeralKey walks the license chain from TS3RootLicenseKey (or rootKey if len==32)
// computing: next_key = public_key * clamp(sha512(block[1..])[0..32]) + parent.
func DeriveServerEphemeralKey(chain *LicenseChain, rootKey []byte) (*edwards25519.Point, error) {
	if len(rootKey) == 0 {
		rootKey = TS3RootLicenseKey[:]
	} else if len(rootKey) != 32 {
		return nil, fmt.Errorf("license: invalid root key length %d (want 32)", len(rootKey))
	}
	parent, err := new(edwards25519.Point).SetBytes(rootKey)
	if err != nil {
		return nil, fmt.Errorf("license: invalid root key: %w", err)
	}

	for i, b := range chain.Blocks {
		pub, err := new(edwards25519.Point).SetBytes(b.PubKey[:])
		if err != nil {
			return nil, fmt.Errorf("license: block %d invalid public key: %w", i, err)
		}
		h := sha512.Sum512(b.Raw[1:])
		term, err := scalarMultClamped(h[:32], pub)
		if err != nil {
			return nil, fmt.Errorf("license: block %d scalar mult: %w", i, err)
		}
		parent = new(edwards25519.Point).Add(term, parent)
	}
	return parent, nil
}

// DeriveV2Result holds the client ephemeral public key and derived TS3 3.1+ SharedIV/SharedMac.
type DeriveV2Result struct {
	ClientPublicKey [32]byte // Raw 32-byte ephemeral public key for `ek` and `proof`
	SharedIV        [64]byte
	SharedMac       [8]byte
}

// SharedSecretMode controls how the Edwards25519 ephemeral keypair and shared secret are serialized.
// Default (SharedSecretEdwards) uses compressed Edwards25519 points (matching ts3protocol.md §3.2.2.4).
type SharedSecretMode int

const (
	SharedSecretEdwards SharedSecretMode = iota
	SharedSecretMontgomery
	SharedSecretEdwardsPubMontgomeryShared
)

// DeriveSessionV2 generates an ephemeral Curve25519/Edwards25519 keypair and computes
// SharedIV (64B) and SharedMac (8B) for initivexpand2 (ts3protocol.md §3.2.2.4).
func DeriveSessionV2(alpha, beta []byte, serverEphPub *edwards25519.Point, mode SharedSecretMode) (*DeriveV2Result, error) {
	if len(alpha) != 10 {
		return nil, fmt.Errorf("crypto: alpha must be 10 bytes, got %d", len(alpha))
	}
	if len(beta) != 54 {
		return nil, fmt.Errorf("crypto: beta must be 54 bytes, got %d", len(beta))
	}

	var privRaw [32]byte
	if _, err := rand.Read(privRaw[:]); err != nil {
		return nil, fmt.Errorf("crypto: rand ephemeral key: %w", err)
	}
	return deriveSessionV2WithPriv(privRaw[:], alpha, beta, serverEphPub, mode)
}

func deriveSessionV2WithPriv(privRaw, alpha, beta []byte, serverEphPub *edwards25519.Point, mode SharedSecretMode) (*DeriveV2Result, error) {
	// Client ephemeral public key: priv * B
	s, err := new(edwards25519.Scalar).SetBytesWithClamping(privRaw[:32])
	if err != nil {
		return nil, fmt.Errorf("crypto: clamp client priv: %w", err)
	}
	clientPubPoint := new(edwards25519.Point).ScalarBaseMult(s)

	// Shared secret point: priv * serverEphPub
	sharedPoint, err := scalarMultClamped(privRaw[:32], serverEphPub)
	if err != nil {
		return nil, fmt.Errorf("crypto: shared point: %w", err)
	}

	var res DeriveV2Result
	var sharedData []byte
	switch mode {
	case SharedSecretMontgomery:
		copy(res.ClientPublicKey[:], clientPubPoint.BytesMontgomery())
		sharedData = sharedPoint.BytesMontgomery()
	case SharedSecretEdwardsPubMontgomeryShared:
		copy(res.ClientPublicKey[:], clientPubPoint.Bytes())
		sharedData = sharedPoint.BytesMontgomery()
	default: // SharedSecretEdwards
		copy(res.ClientPublicKey[:], clientPubPoint.Bytes())
		sharedData = sharedPoint.Bytes()
	}

	res.SharedIV = sha512.Sum512(sharedData[:32])
	for i := 0; i < 10; i++ {
		res.SharedIV[i] ^= alpha[i]
	}
	for i := 0; i < 54; i++ {
		res.SharedIV[10+i] ^= beta[i]
	}
	macHash := sha1.Sum(res.SharedIV[:])
	copy(res.SharedMac[:], macHash[:8])
	return &res, nil
}

// DeriveSessionV1 computes legacy (<3.1) SharedIV (20B) and SharedMac (8B) using P-256 ECDH (ts3protocol.md §3.2.1).
func DeriveSessionV1(ownPriv *ecdsa.PrivateKey, serverPub *ecdsa.PublicKey, alpha, beta []byte) (sharedIV [20]byte, sharedMac [8]byte, err error) {
	if len(alpha) != 10 || len(beta) != 10 {
		return sharedIV, sharedMac, fmt.Errorf("crypto: v1 alpha/beta must be 10 bytes (got %d, %d)", len(alpha), len(beta))
	}
	ecdhPriv, err := ownPriv.ECDH()
	if err != nil {
		return sharedIV, sharedMac, fmt.Errorf("crypto: own P-256 ECDH: %w", err)
	}
	ecdhPub, err := serverPub.ECDH()
	if err != nil {
		return sharedIV, sharedMac, fmt.Errorf("crypto: server P-256 ECDH: %w", err)
	}
	sharedData, err := ecdhPriv.ECDH(ecdhPub) // Always 32 bytes big-endian X coordinate on P-256
	if err != nil {
		return sharedIV, sharedMac, fmt.Errorf("crypto: P-256 ECDH multiply: %w", err)
	}

	sharedIV = sha1.Sum(sharedData)
	for i := 0; i < 10; i++ {
		sharedIV[i] ^= alpha[i]
		sharedIV[10+i] ^= beta[i]
	}
	macHash := sha1.Sum(sharedIV[:])
	copy(sharedMac[:], macHash[:8])
	return sharedIV, sharedMac, nil
}
