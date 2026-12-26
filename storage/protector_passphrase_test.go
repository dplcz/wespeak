package storage

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func newFastTestPassphraseProtector(t *testing.T, passphrase string) *PassphraseProtector {
	t.Helper()
	p, err := NewPassphraseProtector(passphrase, WithPBKDF2Iterations(MinPBKDF2Iterations))
	if err != nil {
		t.Fatalf("NewPassphraseProtector: %v", err)
	}
	return p
}

func mustDecodePassphrasePayload(t *testing.T, env SecretEnvelope) passphrasePayload {
	t.Helper()
	var payload passphrasePayload
	if err := json.Unmarshal([]byte(env.Data), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	return payload
}

func mustEncodePassphrasePayload(t *testing.T, payload passphrasePayload) SecretEnvelope {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return SecretEnvelope{
		Scheme: SchemeAES256GCMPBKDF2V1,
		Data:   string(raw),
	}
}

func TestPassphraseProtectorDefaultsAndScheme(t *testing.T) {
	if DefaultPBKDF2Iterations < 210_000 {
		t.Fatalf("DefaultPBKDF2Iterations = %d, want >= 210000", DefaultPBKDF2Iterations)
	}

	p, err := NewPassphraseProtector("correct horse battery staple")
	if err != nil {
		t.Fatalf("NewPassphraseProtector default: %v", err)
	}
	if got := p.Scheme(); got != SchemeAES256GCMPBKDF2V1 {
		t.Fatalf("Scheme() = %q, want %q", got, SchemeAES256GCMPBKDF2V1)
	}

	want := []byte("ts3-default-iterations-secret")
	env, err := p.Seal(want)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if env.Scheme != SchemeAES256GCMPBKDF2V1 {
		t.Fatalf("env.Scheme = %q, want %q", env.Scheme, SchemeAES256GCMPBKDF2V1)
	}
	payload := mustDecodePassphrasePayload(t, env)
	if payload.Version != 1 || payload.KDF != "pbkdf2-sha256" || payload.Iterations != DefaultPBKDF2Iterations {
		t.Fatalf("unexpected payload metadata: %+v", payload)
	}

	got, err := p.Open(env)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Open mismatch: got %q, want %q", got, want)
	}
}

func TestPassphraseProtectorRoundTripAndUniqueness(t *testing.T) {
	passphrase := "  pass with spaces  "
	p := newFastTestPassphraseProtector(t, passphrase)

	// Plaintext slice must not be mutated.
	plain := []byte("0Vbinary\x00utf8-秘密-secret")
	plainSnapshot := append([]byte(nil), plain...)

	env1, err := p.Seal(plain)
	if err != nil {
		t.Fatalf("Seal #1: %v", err)
	}
	env2, err := p.Seal(plain)
	if err != nil {
		t.Fatalf("Seal #2: %v", err)
	}
	if !bytes.Equal(plain, plainSnapshot) {
		t.Fatal("Seal mutated caller plaintext slice")
	}
	if strings.Contains(env1.Data, string(plain)) || strings.Contains(env1.Data, passphrase) {
		t.Fatal("sealed envelope leaked plaintext or passphrase")
	}

	pay1 := mustDecodePassphrasePayload(t, env1)
	pay2 := mustDecodePassphrasePayload(t, env2)
	if pay1.Salt == pay2.Salt {
		t.Fatal("expected distinct salt per Seal")
	}
	if pay1.Nonce == pay2.Nonce {
		t.Fatal("expected distinct nonce per Seal")
	}
	if pay1.Ciphertext == pay2.Ciphertext {
		t.Fatal("expected distinct ciphertext per Seal")
	}

	saltBytes, err := base64.StdEncoding.DecodeString(pay1.Salt)
	if err != nil || len(saltBytes) < 16 {
		t.Fatalf("invalid salt length: len=%d err=%v", len(saltBytes), err)
	}
	nonceBytes, err := base64.StdEncoding.DecodeString(pay1.Nonce)
	if err != nil || len(nonceBytes) != gcmNonceLen {
		t.Fatalf("invalid nonce length: len=%d err=%v", len(nonceBytes), err)
	}
	ctBytes, err := base64.StdEncoding.DecodeString(pay1.Ciphertext)
	if err != nil || len(ctBytes) != len(plain)+gcmTagLen {
		t.Fatalf("invalid ciphertext length: len=%d want=%d err=%v", len(ctBytes), len(plain)+gcmTagLen, err)
	}

	// Whitespace in passphrase must be significant (never trimmed).
	trimmed, err := NewPassphraseProtector(strings.TrimSpace(passphrase), WithPBKDF2Iterations(MinPBKDF2Iterations))
	if err != nil {
		t.Fatalf("NewPassphraseProtector trimmed: %v", err)
	}
	if _, err := trimmed.Open(env1); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase for trimmed passphrase, got %v", err)
	}

	// Empty plaintext (both []byte{} and nil) round-trips cleanly.
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{name: "empty", in: []byte{}},
		{name: "nil", in: nil},
	} {
		env, err := p.Seal(tc.in)
		if err != nil {
			t.Fatalf("Seal(%s): %v", tc.name, err)
		}
		got, err := p.Open(env)
		if err != nil {
			t.Fatalf("Open(%s): %v", tc.name, err)
		}
		if len(got) != 0 {
			t.Fatalf("Open(%s): got len %d, want 0", tc.name, len(got))
		}
	}

	// Cross-iteration Open uses envelope iterations, not protector default iterations.
	higher, err := NewPassphraseProtector(passphrase, WithPBKDF2Iterations(MinPBKDF2Iterations+500))
	if err != nil {
		t.Fatalf("NewPassphraseProtector higher: %v", err)
	}
	envHigh, err := higher.Seal(plain)
	if err != nil {
		t.Fatalf("Seal higher: %v", err)
	}
	gotFromLower, err := p.Open(envHigh)
	if err != nil || !bytes.Equal(gotFromLower, plain) {
		t.Fatalf("cross-iteration Open failed: got=%q err=%v", gotFromLower, err)
	}
}

func TestPassphraseProtectorValidationAndErrors(t *testing.T) {
	for _, bad := range []string{"", " ", "   \t\r\n"} {
		if _, err := NewPassphraseProtector(bad); !errors.Is(err, ErrInvalidPassphrase) {
			t.Fatalf("NewPassphraseProtector(%q) err = %v, want ErrInvalidPassphrase", bad, err)
		}
	}

	for _, iter := range []int{-10, 0, MinPBKDF2Iterations - 1, MaxPBKDF2Iterations + 1} {
		if _, err := NewPassphraseProtector("valid-pw", WithPBKDF2Iterations(iter)); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("WithPBKDF2Iterations(%d) err = %v, want ErrInvalidArgument", iter, err)
		}
	}

	var nilProt *PassphraseProtector
	if nilProt.Scheme() != SchemeAES256GCMPBKDF2V1 {
		t.Fatalf("nil receiver Scheme() = %q", nilProt.Scheme())
	}
	if _, err := nilProt.Seal([]byte("x")); !errors.Is(err, ErrInvalidPassphrase) {
		t.Fatalf("nil Seal err = %v, want ErrInvalidPassphrase", err)
	}
	if _, err := nilProt.Open(SecretEnvelope{Scheme: SchemeAES256GCMPBKDF2V1}); !errors.Is(err, ErrInvalidPassphrase) {
		t.Fatalf("nil Open err = %v, want ErrInvalidPassphrase", err)
	}

	p := newFastTestPassphraseProtector(t, "right-passphrase")
	wrong := newFastTestPassphraseProtector(t, "wrong-passphrase-never-log")
	env, err := p.Seal([]byte("secret-data"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	_, err = wrong.Open(env)
	if !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase err = %v, want ErrWrongPassphrase", err)
	}
	if strings.Contains(err.Error(), "wrong-passphrase-never-log") || strings.Contains(err.Error(), "right-passphrase") {
		t.Fatalf("error leaked passphrase: %v", err)
	}

	for _, scheme := range []string{"", SchemePlaintext, "other-scheme-v1"} {
		if _, err := p.Open(SecretEnvelope{Scheme: scheme, Data: env.Data}); !errors.Is(err, ErrUnsupportedSecretScheme) {
			t.Fatalf("Open scheme %q err = %v, want ErrUnsupportedSecretScheme", scheme, err)
		}
	}
}

func flipFirstByte(t *testing.T, encoded string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		t.Fatalf("decode %q: err=%v len=%d", encoded, err, len(raw))
	}
	raw[0] ^= 0x01
	return base64.StdEncoding.EncodeToString(raw)
}

func flipLastByte(t *testing.T, encoded string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		t.Fatalf("decode %q: err=%v len=%d", encoded, err, len(raw))
	}
	raw[len(raw)-1] ^= 0x01
	return base64.StdEncoding.EncodeToString(raw)
}

func TestPassphraseProtectorTamperAndDoSRejection(t *testing.T) {
	p := newFastTestPassphraseProtector(t, "tamper-test-pass")
	env, err := p.Seal([]byte("authenticated-secret"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	base := mustDecodePassphrasePayload(t, env)

	// Cryptographic tampering (still structurally valid payload) -> ErrWrongPassphrase.
	authCases := []struct {
		name   string
		mutate func(*passphrasePayload)
	}{
		{name: "ciphertext byte", mutate: func(pl *passphrasePayload) { pl.Ciphertext = flipFirstByte(t, pl.Ciphertext) }},
		{name: "gcm tag byte", mutate: func(pl *passphrasePayload) { pl.Ciphertext = flipLastByte(t, pl.Ciphertext) }},
		{name: "nonce byte", mutate: func(pl *passphrasePayload) { pl.Nonce = flipFirstByte(t, pl.Nonce) }},
		{name: "salt byte", mutate: func(pl *passphrasePayload) { pl.Salt = flipFirstByte(t, pl.Salt) }},
		{name: "valid iteration tweak", mutate: func(pl *passphrasePayload) { pl.Iterations++ }},
	}
	for _, tc := range authCases {
		pl := base
		tc.mutate(&pl)
		if _, err := p.Open(mustEncodePassphrasePayload(t, pl)); !errors.Is(err, ErrWrongPassphrase) {
			t.Fatalf("%s: err = %v, want ErrWrongPassphrase", tc.name, err)
		}
	}

	// Structural / DoS / downgrade tampering -> ErrCorruptSecretEnvelope.
	corruptCases := []struct {
		name string
		env  SecretEnvelope
	}{
		{
			name: "iterations zero",
			env:  func() SecretEnvelope { pl := base; pl.Iterations = 0; return mustEncodePassphrasePayload(t, pl) }(),
		},
		{
			name: "iterations negative",
			env:  func() SecretEnvelope { pl := base; pl.Iterations = -5; return mustEncodePassphrasePayload(t, pl) }(),
		},
		{
			name: "iterations below floor",
			env: func() SecretEnvelope {
				pl := base
				pl.Iterations = MinPBKDF2Iterations - 1
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "iterations above DoS cap",
			env: func() SecretEnvelope {
				pl := base
				pl.Iterations = MaxPBKDF2Iterations + 1
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "version zero",
			env:  func() SecretEnvelope { pl := base; pl.Version = 0; return mustEncodePassphrasePayload(t, pl) }(),
		},
		{
			name: "version downgrade/unknown",
			env:  func() SecretEnvelope { pl := base; pl.Version = 2; return mustEncodePassphrasePayload(t, pl) }(),
		},
		{
			name: "unsupported kdf",
			env:  func() SecretEnvelope { pl := base; pl.KDF = "scrypt"; return mustEncodePassphrasePayload(t, pl) }(),
		},
		{
			name: "short salt",
			env: func() SecretEnvelope {
				pl := base
				pl.Salt = base64.StdEncoding.EncodeToString(make([]byte, minPBKDF2SaltLen-1))
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "oversized salt",
			env: func() SecretEnvelope {
				pl := base
				pl.Salt = base64.StdEncoding.EncodeToString(make([]byte, maxPBKDF2SaltLen+1))
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "short nonce",
			env: func() SecretEnvelope {
				pl := base
				pl.Nonce = base64.StdEncoding.EncodeToString(make([]byte, gcmNonceLen-1))
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "long nonce",
			env: func() SecretEnvelope {
				pl := base
				pl.Nonce = base64.StdEncoding.EncodeToString(make([]byte, gcmNonceLen+1))
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "truncated ciphertext",
			env: func() SecretEnvelope {
				pl := base
				pl.Ciphertext = base64.StdEncoding.EncodeToString(make([]byte, gcmTagLen-1))
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "invalid base64 salt",
			env: func() SecretEnvelope {
				pl := base
				pl.Salt = "!!!not-base64!!!"
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "non-canonical base64 padding",
			env: func() SecretEnvelope {
				pl := base
				// 16 bytes -> ends with "=="; flip an unused padding bit in the last data char.
				s := base64.StdEncoding.EncodeToString(make([]byte, 16))
				raw := []byte(s)
				raw[len(raw)-3] = 'B'
				pl.Salt = string(raw)
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "newline injected in base64 salt",
			env: func() SecretEnvelope {
				pl := base
				pl.Salt = pl.Salt[:4] + "\n" + pl.Salt[4:]
				return mustEncodePassphrasePayload(t, pl)
			}(),
		},
		{
			name: "empty data",
			env:  SecretEnvelope{Scheme: SchemeAES256GCMPBKDF2V1, Data: ""},
		},
		{
			name: "malformed json",
			env:  SecretEnvelope{Scheme: SchemeAES256GCMPBKDF2V1, Data: "{bad-json"},
		},
		{
			name: "unknown json field",
			env:  SecretEnvelope{Scheme: SchemeAES256GCMPBKDF2V1, Data: strings.TrimSuffix(env.Data, "}") + `,"extra":"x"}`},
		},
		{
			name: "trailing json garbage",
			env:  SecretEnvelope{Scheme: SchemeAES256GCMPBKDF2V1, Data: env.Data + `{}`},
		},
		{
			name: "oversized payload",
			env:  SecretEnvelope{Scheme: SchemeAES256GCMPBKDF2V1, Data: strings.Repeat("a", maxEnvelopeDataLen+1)},
		},
	}

	for _, tc := range corruptCases {
		start := time.Now()
		_, err := p.Open(tc.env)
		if !errors.Is(err, ErrCorruptSecretEnvelope) {
			t.Fatalf("%s: err = %v, want ErrCorruptSecretEnvelope", tc.name, err)
		}
		if tc.name == "iterations above DoS cap" && time.Since(start) > 200*time.Millisecond {
			t.Fatalf("DoS iteration cap took too long: %s", time.Since(start))
		}
	}
}

func TestPassphraseProtectorConcurrency(t *testing.T) {
	p := newFastTestPassphraseProtector(t, "concurrent-pass")
	const workers = 8
	const iters = 25

	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		nonces = make(map[string]struct{}, workers*iters)
	)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				want := []byte(fmt.Sprintf("worker-%d-iter-%d", id, i))
				env, err := p.Seal(want)
				if err != nil {
					t.Errorf("Seal(%d,%d): %v", id, i, err)
					return
				}
				var payload passphrasePayload
				if err := json.Unmarshal([]byte(env.Data), &payload); err != nil {
					t.Errorf("unmarshal(%d,%d): %v", id, i, err)
					return
				}
				mu.Lock()
				if _, dup := nonces[payload.Nonce]; dup {
					t.Errorf("duplicate nonce detected: %s", payload.Nonce)
				}
				nonces[payload.Nonce] = struct{}{}
				mu.Unlock()

				got, err := p.Open(env)
				if err != nil {
					t.Errorf("Open(%d,%d): %v", id, i, err)
					return
				}
				if !bytes.Equal(got, want) {
					t.Errorf("Open(%d,%d) = %q, want %q", id, i, got, want)
					return
				}
			}
		}(w)
	}
	wg.Wait()
}
