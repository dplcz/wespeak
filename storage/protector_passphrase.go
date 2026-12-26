package storage

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	// SchemeAES256GCMPBKDF2V1 identifies secret envelopes encrypted with AES-256-GCM
	// using a key derived via PBKDF2-HMAC-SHA256.
	SchemeAES256GCMPBKDF2V1 = "aes256gcm-pbkdf2-v1"

	passphraseEnvelopeVersion = 1
	passphraseKDFPBKDF2SHA256 = "pbkdf2-sha256"

	// DefaultPBKDF2Iterations is the default PBKDF2-HMAC-SHA256 iteration count.
	// It satisfies the >= 210,000 baseline while keeping multi-secret store opens responsive.
	DefaultPBKDF2Iterations = 210_000
	// MinPBKDF2Iterations rejects dangerously weak KDF parameters on both Seal and Open.
	MinPBKDF2Iterations = 1_000
	// MaxPBKDF2Iterations caps KDF work on Open to prevent CPU DoS from untrusted envelopes.
	MaxPBKDF2Iterations = 10_000_000

	defaultPBKDF2SaltLen = 32
	minPBKDF2SaltLen     = 16
	maxPBKDF2SaltLen     = 64
	aes256KeyLen         = 32
	gcmNonceLen          = 12
	gcmTagLen            = 16
	maxEnvelopeDataLen   = 4 << 20
)

var (
	// ErrInvalidPassphrase is returned when a passphrase is empty or blank.
	ErrInvalidPassphrase = errors.New("storage: invalid passphrase")
	// ErrWrongPassphrase is returned when AES-GCM authentication fails during Open,
	// indicating an incorrect passphrase or tampered envelope contents/parameters.
	ErrWrongPassphrase = errors.New("storage: wrong passphrase or authentication failed")
	// ErrCorruptSecretEnvelope is returned when an encrypted envelope payload is malformed
	// or violates supported version/KDF/length bounds.
	ErrCorruptSecretEnvelope = errors.New("storage: corrupt secret envelope")
)

// PassphraseOption configures a PassphraseProtector.
type PassphraseOption func(*passphraseConfig)

type passphraseConfig struct {
	iterations int
}

// WithPBKDF2Iterations overrides the PBKDF2-HMAC-SHA256 iteration count used by Seal.
// Values must be within [MinPBKDF2Iterations, MaxPBKDF2Iterations].
// Values below DefaultPBKDF2Iterations are intended only for fast unit tests.
func WithPBKDF2Iterations(iterations int) PassphraseOption {
	return func(cfg *passphraseConfig) {
		cfg.iterations = iterations
	}
}

// PassphraseProtector implements SecretProtector using PBKDF2-HMAC-SHA256 key derivation
// and AES-256-GCM authenticated encryption. It is immutable after construction and safe
// for concurrent use by multiple goroutines.
type PassphraseProtector struct {
	passphrase []byte
	iterations int
}

type passphrasePayload struct {
	Version    int    `json:"v"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iter"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ct"`
}

// NewPassphraseProtector constructs a PassphraseProtector using a non-blank passphrase.
// The passphrase bytes are copied and preserved verbatim (never trimmed).
func NewPassphraseProtector(passphrase string, opts ...PassphraseOption) (*PassphraseProtector, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, ErrInvalidPassphrase
	}
	cfg := passphraseConfig{iterations: DefaultPBKDF2Iterations}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.iterations < MinPBKDF2Iterations || cfg.iterations > MaxPBKDF2Iterations {
		return nil, fmt.Errorf("%w: PBKDF2 iterations %d out of range [%d, %d]",
			ErrInvalidArgument, cfg.iterations, MinPBKDF2Iterations, MaxPBKDF2Iterations)
	}
	pwCopy := []byte(passphrase)
	return &PassphraseProtector{
		passphrase: pwCopy,
		iterations: cfg.iterations,
	}, nil
}

// Scheme returns SchemeAES256GCMPBKDF2V1.
func (*PassphraseProtector) Scheme() string { return SchemeAES256GCMPBKDF2V1 }

// Seal encrypts plaintext with a fresh random salt and 12-byte GCM nonce.
// It never modifies plaintext and zeroes derived key bytes before returning.
func (p *PassphraseProtector) Seal(plaintext []byte) (SecretEnvelope, error) {
	if p == nil || len(p.passphrase) == 0 {
		return SecretEnvelope{}, ErrInvalidPassphrase
	}

	salt := make([]byte, defaultPBKDF2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: generate kdf salt: %w", err)
	}
	nonce := make([]byte, gcmNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: generate gcm nonce: %w", err)
	}

	key, err := pbkdf2.Key(sha256.New, string(p.passphrase), salt, p.iterations, aes256KeyLen)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: derive encryption key: %w", err)
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: init gcm cipher: %w", err)
	}

	aad := buildPassphraseAAD(SchemeAES256GCMPBKDF2V1, passphraseEnvelopeVersion, passphraseKDFPBKDF2SHA256, p.iterations, salt)
	ciphertext := gcm.Seal(nil, nonce, plaintext, aad)

	payload := passphrasePayload{
		Version:    passphraseEnvelopeVersion,
		KDF:        passphraseKDFPBKDF2SHA256,
		Iterations: p.iterations,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ciphertext),
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: encode secret envelope: %w", err)
	}
	return SecretEnvelope{
		Scheme: SchemeAES256GCMPBKDF2V1,
		Data:   string(rawPayload),
	}, nil
}

// Open validates and decrypts a SchemeAES256GCMPBKDF2V1 envelope.
// Mismatched schemes (including plain/empty) fail with ErrUnsupportedSecretScheme.
func (p *PassphraseProtector) Open(env SecretEnvelope) ([]byte, error) {
	if p == nil || len(p.passphrase) == 0 {
		return nil, ErrInvalidPassphrase
	}
	if env.Scheme != SchemeAES256GCMPBKDF2V1 {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedSecretScheme, env.Scheme)
	}
	if len(env.Data) == 0 || len(env.Data) > maxEnvelopeDataLen {
		return nil, fmt.Errorf("%w: payload length out of bounds", ErrCorruptSecretEnvelope)
	}

	payload, salt, nonce, ciphertext, err := parsePassphrasePayload(env.Data)
	if err != nil {
		return nil, err
	}

	key, err := pbkdf2.Key(sha256.New, string(p.passphrase), salt, payload.Iterations, aes256KeyLen)
	if err != nil {
		return nil, fmt.Errorf("storage: derive decryption key: %w", err)
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("storage: init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("storage: init gcm cipher: %w", err)
	}

	aad := buildPassphraseAAD(SchemeAES256GCMPBKDF2V1, payload.Version, payload.KDF, payload.Iterations, salt)
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	if plaintext == nil {
		return []byte{}, nil
	}
	return plaintext, nil
}

func parsePassphrasePayload(data string) (passphrasePayload, []byte, []byte, []byte, error) {
	var payload passphrasePayload
	dec := json.NewDecoder(strings.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: decode json", ErrCorruptSecretEnvelope)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: trailing json data", ErrCorruptSecretEnvelope)
	}
	if payload.Version != passphraseEnvelopeVersion {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: unsupported version %d", ErrCorruptSecretEnvelope, payload.Version)
	}
	if payload.KDF != passphraseKDFPBKDF2SHA256 {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: unsupported kdf %q", ErrCorruptSecretEnvelope, payload.KDF)
	}
	if payload.Iterations < MinPBKDF2Iterations || payload.Iterations > MaxPBKDF2Iterations {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: iterations %d out of bounds", ErrCorruptSecretEnvelope, payload.Iterations)
	}

	salt, err := decodeStrictBase64(payload.Salt)
	if err != nil || len(salt) < minPBKDF2SaltLen || len(salt) > maxPBKDF2SaltLen {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: invalid salt", ErrCorruptSecretEnvelope)
	}
	nonce, err := decodeStrictBase64(payload.Nonce)
	if err != nil || len(nonce) != gcmNonceLen {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: invalid nonce", ErrCorruptSecretEnvelope)
	}
	ciphertext, err := decodeStrictBase64(payload.Ciphertext)
	if err != nil || len(ciphertext) < gcmTagLen {
		return passphrasePayload{}, nil, nil, nil, fmt.Errorf("%w: invalid ciphertext", ErrCorruptSecretEnvelope)
	}
	return payload, salt, nonce, ciphertext, nil
}

func decodeStrictBase64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, ErrCorruptSecretEnvelope
	}
	return base64.StdEncoding.Strict().DecodeString(s)
}

func buildPassphraseAAD(scheme string, version int, kdf string, iterations int, salt []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString(scheme)
	buf.WriteByte(0)
	buf.WriteByte('v')
	buf.WriteString(strconv.Itoa(version))
	buf.WriteByte(0)
	buf.WriteString(kdf)
	buf.WriteByte(0)
	buf.WriteString(strconv.Itoa(iterations))
	buf.WriteByte(0)
	buf.Write(salt)
	return buf.Bytes()
}
