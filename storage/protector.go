package storage

import "fmt"

// SchemePlaintext identifies unencrypted secret envelopes protected only by OS file permissions (0600).
const SchemePlaintext = "plain"

// SecretEnvelope wraps sensitive persisted material together with its protection scheme.
// This extension point allows adding optional master-password encryption in the future
// without breaking the on-disk JSON schema.
type SecretEnvelope struct {
	Scheme string `json:"scheme,omitempty"`
	Data   string `json:"data,omitempty"`
}

// IsZero reports whether the envelope is empty.
func (e SecretEnvelope) IsZero() bool {
	return e.Scheme == "" && e.Data == ""
}

// SecretProtector seals and opens sensitive values (e.g., identity private keys
// and bookmark credentials) before writing to or after reading from disk.
type SecretProtector interface {
	Scheme() string
	Seal(plaintext []byte) (SecretEnvelope, error)
	Open(env SecretEnvelope) ([]byte, error)
}

// PlaintextProtector is the default SecretProtector storing values without extra encryption,
// relying on restrictive file permissions (0600) on the underlying storage files.
type PlaintextProtector struct{}

// Scheme returns SchemePlaintext.
func (PlaintextProtector) Scheme() string { return SchemePlaintext }

// Seal wraps plaintext in a SchemePlaintext envelope.
func (PlaintextProtector) Seal(plaintext []byte) (SecretEnvelope, error) {
	return SecretEnvelope{
		Scheme: SchemePlaintext,
		Data:   string(plaintext),
	}, nil
}

// Open unwraps a SchemePlaintext envelope.
func (PlaintextProtector) Open(env SecretEnvelope) ([]byte, error) {
	if env.Scheme != "" && env.Scheme != SchemePlaintext {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedSecretScheme, env.Scheme)
	}
	return []byte(env.Data), nil
}

func sealOptionalString(p SecretProtector, plain string) (SecretEnvelope, error) {
	if plain == "" {
		return SecretEnvelope{}, nil
	}
	return p.Seal([]byte(plain))
}

func openOptionalString(p SecretProtector, env SecretEnvelope) (string, error) {
	if env.IsZero() {
		return "", nil
	}
	b, err := p.Open(env)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
