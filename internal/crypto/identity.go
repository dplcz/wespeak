package crypto

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

var staticIdentityObfuscationKey = []byte("b9dfaa7bee6ac57ac7b65f1094a1c155e747327bc2fe5d51c512023fe54a280201004e90ad1daaae1075d53b7d571c30e063b5a62a4a017bb394833aa0983e6e")

// Identity represents a TeamSpeak 3 P-256 client identity and its Hashcash key offset.
type Identity struct {
	PrivateKey *ecdsa.PrivateKey
	KeyOffset  uint64
}

// MineProgress reports incremental progress while mining a higher Hashcash security level.
type MineProgress struct {
	CurrentLevel int
	TargetLevel  int
	KeyOffset    uint64
	CursorOffset uint64
	Attempts     uint64
	Elapsed      time.Duration
	Improved     bool
}

type ltcPublicKeyASN1 struct {
	KeyType asn1.BitString
	KeySize int
	X       *big.Int
	Y       *big.Int
}

type ltcPrivateKeyASN1 struct {
	KeyType asn1.BitString
	KeySize int
	X       *big.Int
	Y       *big.Int
	D       *big.Int
}

// Clone returns a deep copy of the Identity.
func (id *Identity) Clone() *Identity {
	if id == nil {
		return nil
	}
	cp := &Identity{KeyOffset: id.KeyOffset}
	if id.PrivateKey != nil {
		priv := &ecdsa.PrivateKey{
			PublicKey: ecdsa.PublicKey{
				Curve: id.PrivateKey.Curve,
			},
		}
		if id.PrivateKey.X != nil {
			priv.X = new(big.Int).Set(id.PrivateKey.X)
		}
		if id.PrivateKey.Y != nil {
			priv.Y = new(big.Int).Set(id.PrivateKey.Y)
		}
		if id.PrivateKey.D != nil {
			priv.D = new(big.Int).Set(id.PrivateKey.D)
		}
		cp.PrivateKey = priv
	}
	return cp
}

// GenerateIdentity creates a new P-256 identity and mines a Hashcash offset
// meeting at least minSecurityLevel (typical TS3 server default is 8).
func GenerateIdentity(minSecurityLevel int) (*Identity, error) {
	return GenerateIdentityContext(context.Background(), minSecurityLevel)
}

// GenerateIdentityContext creates a new P-256 identity and mines a Hashcash offset
// meeting at least minSecurityLevel, stopping early if ctx is cancelled.
func GenerateIdentityContext(ctx context.Context, minSecurityLevel int) (*Identity, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("identity: generate P-256 key: %w", err)
	}
	id := &Identity{PrivateKey: priv}
	if minSecurityLevel > 0 {
		if err := id.MineSecurityLevelContext(ctx, minSecurityLevel, nil); err != nil {
			return nil, err
		}
	}
	return id, nil
}

// ImportTS3Identity imports an exported TeamSpeak 3 client identity string
// of the form "<key_offset>V<obfuscated_base64>" (ts3protocol.md §4.5).
func ImportTS3Identity(exported string) (*Identity, error) {
	exported = strings.TrimSpace(exported)
	if len(exported) >= 2 && exported[0] == '"' && exported[len(exported)-1] == '"' {
		exported = exported[1 : len(exported)-1]
	}

	idx := strings.IndexByte(exported, 'V')
	if idx <= 0 || idx+1 >= len(exported) {
		return nil, errors.New("identity: invalid TS3 export format (expected '<offset>V<base64>')")
	}
	offset, err := strconv.ParseUint(exported[:idx], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("identity: parse key offset: %w", err)
	}
	ident, err := base64.StdEncoding.DecodeString(exported[idx+1:])
	if err != nil {
		return nil, fmt.Errorf("identity: decode base64: %w", err)
	}
	if len(ident) <= 20 {
		return nil, errors.New("identity: decoded identity too short")
	}

	// Per ts3protocol.md §4.5:
	// 1. Compute SHA-1 over ident[20:] up to the first NUL byte and XOR into ident[0:20].
	shaPart := ident[20:]
	nullIdx := bytes.IndexByte(shaPart, 0)
	if nullIdx < 0 {
		nullIdx = len(shaPart)
	}
	h := sha1.Sum(shaPart[:nullIdx])
	for i := 0; i < 20; i++ {
		ident[i] ^= h[i]
	}

	// 2. XOR the first min(len(ident), 100) bytes with the static obfuscation key.
	xorLen := min(len(ident), 100)
	for i := 0; i < xorLen; i++ {
		ident[i] ^= staticIdentityObfuscationKey[i]
	}

	// Deobfuscated ident is a (possibly null-terminated) base64 string of the LibTomCrypt ASN.1 private key.
	if endIdx := bytes.IndexByte(ident, 0); endIdx >= 0 {
		ident = ident[:endIdx]
	}
	der, err := base64.StdEncoding.DecodeString(string(ident))
	if err != nil {
		return nil, fmt.Errorf("identity: decode inner base64 key: %w", err)
	}

	priv, err := DecodePrivateKeyLTC(der)
	if err != nil {
		return nil, err
	}
	return &Identity{
		PrivateKey: priv,
		KeyOffset:  offset,
	}, nil
}

// ExportTS3Identity exports the identity into the official TeamSpeak 3 string format
// "<key_offset>V<obfuscated_base64>" (exact inverse of ts3protocol.md §4.5).
func (id *Identity) ExportTS3Identity() (string, error) {
	if id == nil || id.PrivateKey == nil {
		return "", errors.New("identity: nil private key")
	}
	der, err := EncodePrivateKeyLTC(id.PrivateKey)
	if err != nil {
		return "", err
	}
	final := []byte(base64.StdEncoding.EncodeToString(der))
	if len(final) <= 20 {
		return "", errors.New("identity: encoded private key unexpectedly short")
	}

	// 1. XOR the first min(len(final), 100) bytes with the static obfuscation key.
	xorLen := min(len(final), 100)
	for i := 0; i < xorLen; i++ {
		final[i] ^= staticIdentityObfuscationKey[i]
	}

	// 2. Compute SHA-1 over final[20:] up to the first NUL byte (matching TS3's strlen behavior)
	//    and XOR into final[0:20].
	shaPart := final[20:]
	nullIdx := bytes.IndexByte(shaPart, 0)
	if nullIdx < 0 {
		nullIdx = len(shaPart)
	}
	h := sha1.Sum(shaPart[:nullIdx])
	for i := 0; i < 20; i++ {
		final[i] ^= h[i]
	}

	return strconv.FormatUint(id.KeyOffset, 10) + "V" + base64.StdEncoding.EncodeToString(final), nil
}

// EncodePrivateKeyLTC encodes a P-256 private key into LibTomCrypt's ASN.1 DER format.
func EncodePrivateKeyLTC(priv *ecdsa.PrivateKey) ([]byte, error) {
	if priv == nil || priv.X == nil || priv.Y == nil || priv.D == nil {
		return nil, errors.New("identity: incomplete private key")
	}
	curve := elliptic.P256()
	if priv.Curve != nil && priv.Curve != curve {
		return nil, errors.New("identity: private key is not on P-256")
	}
	if priv.D.Sign() <= 0 || priv.D.Cmp(curve.Params().N) >= 0 {
		return nil, errors.New("identity: private scalar out of P-256 range")
	}
	if !curve.IsOnCurve(priv.X, priv.Y) {
		return nil, errors.New("identity: public key point not on P-256")
	}
	cx, cy := curve.ScalarBaseMult(priv.D.Bytes())
	if cx.Cmp(priv.X) != 0 || cy.Cmp(priv.Y) != 0 {
		return nil, errors.New("identity: private scalar does not match public key")
	}
	der, err := asn1.Marshal(ltcPrivateKeyASN1{
		KeyType: asn1.BitString{Bytes: []byte{0x80}, BitLength: 1}, // LibTomCrypt PK_PRIVATE = 1
		KeySize: 32,
		X:       priv.X,
		Y:       priv.Y,
		D:       priv.D,
	})
	if err != nil {
		return nil, fmt.Errorf("identity: marshal LTC private key: %w", err)
	}
	return der, nil
}

// DecodePrivateKeyLTC decodes a LibTomCrypt ASN.1 DER encoded P-256 private key.
func DecodePrivateKeyLTC(der []byte) (*ecdsa.PrivateKey, error) {
	var parsed ltcPrivateKeyASN1
	rest, err := asn1.Unmarshal(der, &parsed)
	if err != nil {
		return nil, fmt.Errorf("identity: unmarshal LTC private key: %w", err)
	}
	if len(rest) != 0 {
		return nil, errors.New("identity: trailing bytes in LTC private key")
	}
	if parsed.KeyType.BitLength != 1 || parsed.KeyType.At(0) != 1 {
		return nil, fmt.Errorf("identity: unexpected LTC key type bitstring (bits=%d, bit0=%d)", parsed.KeyType.BitLength, parsed.KeyType.At(0))
	}
	if parsed.KeySize != 32 {
		return nil, fmt.Errorf("identity: unexpected LTC key size %d (want 32)", parsed.KeySize)
	}
	curve := elliptic.P256()
	if parsed.X == nil || parsed.Y == nil || parsed.D == nil {
		return nil, errors.New("identity: incomplete LTC private key")
	}
	if parsed.D.Sign() <= 0 || parsed.D.Cmp(curve.Params().N) >= 0 {
		return nil, errors.New("identity: private scalar out of P-256 range")
	}
	if !curve.IsOnCurve(parsed.X, parsed.Y) {
		return nil, errors.New("identity: public key point not on P-256")
	}
	cx, cy := curve.ScalarBaseMult(parsed.D.Bytes())
	if cx.Cmp(parsed.X) != 0 || cy.Cmp(parsed.Y) != 0 {
		return nil, errors.New("identity: private scalar does not match public key")
	}
	return &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{
			Curve: curve,
			X:     parsed.X,
			Y:     parsed.Y,
		},
		D: parsed.D,
	}, nil
}

// EncodePublicKeyOmega encodes a P-256 public key into TS3's base64(LibTomCrypt ASN.1 DER) "omega" format.
func EncodePublicKeyOmega(pub *ecdsa.PublicKey) (string, error) {
	if pub == nil || pub.X == nil || pub.Y == nil {
		return "", errors.New("identity: nil public key")
	}
	der, err := asn1.Marshal(ltcPublicKeyASN1{
		KeyType: asn1.BitString{Bytes: []byte{0x00}, BitLength: 1},
		KeySize: 32,
		X:       pub.X,
		Y:       pub.Y,
	})
	if err != nil {
		return "", fmt.Errorf("identity: marshal LTC public key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(der), nil
}

// DecodePublicKeyOmega decodes TS3's "omega" base64 string into a P-256 public key.
func DecodePublicKeyOmega(omega string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(omega)
	if err != nil {
		return nil, fmt.Errorf("identity: decode omega base64: %w", err)
	}
	var parsed ltcPublicKeyASN1
	if _, err := asn1.Unmarshal(der, &parsed); err != nil {
		return nil, fmt.Errorf("identity: unmarshal omega ASN.1: %w", err)
	}
	if parsed.KeySize != 32 {
		return nil, fmt.Errorf("identity: unexpected omega key size %d", parsed.KeySize)
	}
	curve := elliptic.P256()
	if parsed.X == nil || parsed.Y == nil || !curve.IsOnCurve(parsed.X, parsed.Y) {
		return nil, errors.New("identity: omega key point not on P-256")
	}
	return &ecdsa.PublicKey{
		Curve: curve,
		X:     parsed.X,
		Y:     parsed.Y,
	}, nil
}

// Omega returns this identity's base64-encoded LibTomCrypt public key string.
func (id *Identity) Omega() (string, error) {
	return EncodePublicKeyOmega(&id.PrivateKey.PublicKey)
}

// UIDFromOmega computes the TeamSpeak Unique Identifier base64(sha1(omega)) from an omega string.
func UIDFromOmega(omega string) string {
	if omega == "" {
		return ""
	}
	sum := sha1.Sum([]byte(omega))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// UID computes the TeamSpeak Unique Identifier: base64(sha1(omega)).
func (id *Identity) UID() (string, error) {
	omega, err := id.Omega()
	if err != nil {
		return "", err
	}
	return UIDFromOmega(omega), nil
}

// HashcashLevel computes the TS3 security level of an omega string and keyOffset.
// Per ts3protocol.md §4.1: count continuous zero bits from byte 0..19, LSB to MSB in each byte.
func HashcashLevel(omega string, keyOffset uint64) int {
	h := sha1.New()
	h.Write([]byte(omega))
	var numBuf [24]byte
	h.Write(strconv.AppendUint(numBuf[:0], keyOffset, 10))
	var sum [sha1.Size]byte
	h.Sum(sum[:0])

	level := 0
	for _, b := range sum {
		if b == 0 {
			level += 8
			continue
		}
		for bit := 0; bit < 8; bit++ {
			if (b>>uint(bit))&1 == 0 {
				level++
			} else {
				return level
			}
		}
	}
	return level
}

// SecurityLevel returns the Hashcash security level of this identity.
func (id *Identity) SecurityLevel() (int, error) {
	omega, err := id.Omega()
	if err != nil {
		return 0, err
	}
	return HashcashLevel(omega, id.KeyOffset), nil
}

// MineSecurityLevel increases KeyOffset until SecurityLevel() >= targetLevel.
func (id *Identity) MineSecurityLevel(targetLevel int) error {
	return id.MineSecurityLevelContext(context.Background(), targetLevel, nil)
}

// MineSecurityLevelContext searches for a KeyOffset achieving at least targetLevel.
// Whenever a strictly higher security level is discovered, id.KeyOffset is monotonically
// updated to the best offset found so far (preserved even if ctx is later cancelled).
// If onProgress is non-nil, it is invoked on each level improvement, periodically during
// long searches, and upon reaching targetLevel.
func (id *Identity) MineSecurityLevelContext(ctx context.Context, targetLevel int, onProgress func(MineProgress)) error {
	if id == nil || id.PrivateKey == nil {
		return errors.New("identity: nil private key")
	}
	if targetLevel <= 0 {
		return nil
	}
	if targetLevel > sha1.Size*8 {
		return fmt.Errorf("identity: target security level %d exceeds maximum %d", targetLevel, sha1.Size*8)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	omega, err := id.Omega()
	if err != nil {
		return err
	}
	omegaBytes := []byte(omega)
	buf := make([]byte, len(omegaBytes), len(omegaBytes)+24)
	copy(buf, omegaBytes)

	start := time.Now()
	lastReport := start

	bestOffset := id.KeyOffset
	bestLevel := hashcashLevelBuf(buf, len(omegaBytes), bestOffset)
	if bestLevel >= targetLevel {
		if onProgress != nil {
			onProgress(MineProgress{
				CurrentLevel: bestLevel,
				TargetLevel:  targetLevel,
				KeyOffset:    bestOffset,
				CursorOffset: bestOffset,
				Attempts:     1,
				Elapsed:      time.Since(start),
				Improved:     false,
			})
		}
		return nil
	}

	const (
		checkMask      = 4095 // check ctx & periodic progress every 4096 hashes
		reportInterval = 200 * time.Millisecond
	)

	cursor := id.KeyOffset
	var attempts uint64 = 1
	for {
		if cursor == math.MaxUint64 {
			return errors.New("identity: key offset search space exhausted")
		}
		cursor++
		attempts++

		lvl := hashcashLevelBuf(buf, len(omegaBytes), cursor)
		if lvl > bestLevel {
			bestLevel = lvl
			bestOffset = cursor
			id.KeyOffset = bestOffset
			if onProgress != nil {
				lastReport = time.Now()
				onProgress(MineProgress{
					CurrentLevel: bestLevel,
					TargetLevel:  targetLevel,
					KeyOffset:    bestOffset,
					CursorOffset: cursor,
					Attempts:     attempts,
					Elapsed:      time.Since(start),
					Improved:     true,
				})
			}
			if bestLevel >= targetLevel {
				return nil
			}
		}

		if attempts&checkMask == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if onProgress != nil {
				now := time.Now()
				if now.Sub(lastReport) >= reportInterval {
					lastReport = now
					onProgress(MineProgress{
						CurrentLevel: bestLevel,
						TargetLevel:  targetLevel,
						KeyOffset:    bestOffset,
						CursorOffset: cursor,
						Attempts:     attempts,
						Elapsed:      now.Sub(start),
						Improved:     false,
					})
				}
			}
		}
	}
}

func hashcashLevelBuf(buf []byte, omegaLen int, keyOffset uint64) int {
	input := strconv.AppendUint(buf[:omegaLen], keyOffset, 10)
	sum := sha1.Sum(input)
	return countLeadingZeroBitsLSB(sum[:])
}

func countLeadingZeroBitsLSB(data []byte) int {
	level := 0
	for _, b := range data {
		if b == 0 {
			level += 8
			continue
		}
		for bit := 0; bit < 8; bit++ {
			if (b>>uint(bit))&1 == 0 {
				level++
			} else {
				return level
			}
		}
	}
	return level
}

// SignProof signs raw data with the identity's P-256 key using SHA-256 and ASN.1 DER encoding.
func (id *Identity) SignProof(data []byte) ([]byte, error) {
	digest := sha256.Sum256(data)
	return ecdsa.SignASN1(rand.Reader, id.PrivateKey, digest[:])
}

// VerifyProof verifies an ASN.1 DER ECDSA-SHA256 signature with a P-256 public key.
func VerifyProof(pub *ecdsa.PublicKey, data, sig []byte) bool {
	digest := sha256.Sum256(data)
	return ecdsa.VerifyASN1(pub, digest[:], sig)
}

// HashPassword hashes a TeamSpeak server or channel password as base64(sha1(password)).
// Empty passwords stay empty.
func HashPassword(password string) string {
	if password == "" {
		return ""
	}
	sum := sha1.Sum([]byte(password))
	return base64.StdEncoding.EncodeToString(sum[:])
}
