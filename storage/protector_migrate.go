package storage

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ts3client/internal/crypto"
)

// Test hook for simulating write failures during migration rollback tests.
var (
	writeJSONAtomicFn = writeJSONAtomic
	writeFileAtomicFn = writeFileAtomic
)

// Protector returns the SecretProtector currently active on the store.
func (s *Store) Protector() SecretProtector {
	if s == nil || s.Identities == nil {
		return PlaintextProtector{}
	}
	s.Identities.mu.RLock()
	defer s.Identities.mu.RUnlock()
	if s.protector == nil {
		return PlaintextProtector{}
	}
	return s.protector
}

// VerifySecrets opens every persisted identity key and bookmark secret using the store's
// current SecretProtector without modifying disk state. Identity keys are also parsed and
// checked against their stored UID.
func (s *Store) VerifySecrets() error {
	if s == nil || s.Identities == nil || s.Bookmarks == nil {
		return fmt.Errorf("%w: store is not initialized", ErrInvalidArgument)
	}

	s.Identities.mu.RLock()
	defer s.Identities.mu.RUnlock()
	s.Bookmarks.mu.RLock()
	defer s.Bookmarks.mu.RUnlock()

	idDoc, idExisted, err := loadIdentitiesFromDisk(s.Identities.path)
	if err != nil {
		return err
	}
	bmDoc, bmExisted, err := loadBookmarksFromDisk(s.Bookmarks.path)
	if err != nil {
		return err
	}

	idProt := normalizeProtector(s.Identities.protector)
	bmProt := normalizeProtector(s.Bookmarks.protector)

	if idExisted {
		for _, rec := range idDoc.Identities {
			if err := verifyIdentitySecret(idProt, rec); err != nil {
				return err
			}
		}
	}
	if bmExisted {
		for _, rec := range bmDoc.Bookmarks {
			if err := verifyBookmarkSecrets(bmProt, rec); err != nil {
				return err
			}
		}
	}
	return nil
}

// MigrateSecretProtector atomically re-encrypts all persisted identity and bookmark secrets
// from the store's current SecretProtector to next.
//
// It verifies every existing secret decrypts cleanly and every re-sealed secret round-trips
// through next before writing either file. If writing bookmarks.json fails after
// identities.json was replaced, identities.json is rolled back to its original bytes.
// The store's active protector is switched to next only after all writes succeed.
//
// Callers must not run IdentityStore.ImproveSecurityLevel or IdentityStore.ExportTS3INI
// concurrently with MigrateSecretProtector, as those helpers read the protector outside
// IdentityStore's mutex.
func (s *Store) MigrateSecretProtector(next SecretProtector) error {
	if s == nil || s.Identities == nil || s.Bookmarks == nil {
		return fmt.Errorf("%w: store is not initialized", ErrInvalidArgument)
	}
	if next == nil {
		return fmt.Errorf("%w: target secret protector is required", ErrInvalidArgument)
	}

	// Global lock order: Identities.mu before Bookmarks.mu.
	s.Identities.mu.Lock()
	defer s.Identities.mu.Unlock()
	s.Bookmarks.mu.Lock()
	defer s.Bookmarks.mu.Unlock()

	idPath := s.Identities.path
	bmPath := s.Bookmarks.path

	idOrigRaw, idExisted, err := readOptionalFile(idPath)
	if err != nil {
		return err
	}
	bmOrigRaw, bmExisted, err := readOptionalFile(bmPath)
	if err != nil {
		return err
	}

	idProt := normalizeProtector(s.Identities.protector)
	bmProt := normalizeProtector(s.Bookmarks.protector)

	var idDoc identitiesFile
	if idExisted {
		if err := decodeIdentitiesJSON(idPath, idOrigRaw, &idDoc); err != nil {
			return err
		}
		for i := range idDoc.Identities {
			rec := &idDoc.Identities[i]
			nextEnv, err := reprotectIdentityKey(idProt, next, *rec)
			if err != nil {
				return err
			}
			rec.Key = nextEnv
		}
	}

	var bmDoc bookmarksFile
	if bmExisted {
		if err := decodeBookmarksJSON(bmPath, bmOrigRaw, &bmDoc); err != nil {
			return err
		}
		for i := range bmDoc.Bookmarks {
			rec := &bmDoc.Bookmarks[i]
			srvPw, err := reprotectOptionalEnvelope(bmProt, next, rec.ServerPassword, fmt.Sprintf("bookmark %q server password", rec.ID))
			if err != nil {
				return err
			}
			chPw, err := reprotectOptionalEnvelope(bmProt, next, rec.ChannelPassword, fmt.Sprintf("bookmark %q channel password", rec.ID))
			if err != nil {
				return err
			}
			tok, err := reprotectOptionalEnvelope(bmProt, next, rec.DefaultToken, fmt.Sprintf("bookmark %q token", rec.ID))
			if err != nil {
				return err
			}
			rec.ServerPassword = srvPw
			rec.ChannelPassword = chPw
			rec.DefaultToken = tok
		}
	}

	// Write identities.json first (if it existed), then bookmarks.json.
	// If bookmarks.json fails, restore the exact original identities.json bytes.
	if idExisted {
		if err := writeJSONAtomicFn(idPath, idDoc, secretFilePerm); err != nil {
			return err
		}
	}
	if bmExisted {
		if err := writeJSONAtomicFn(bmPath, bmDoc, secretFilePerm); err != nil {
			if idExisted {
				if rbErr := writeFileAtomicFn(idPath, idOrigRaw, secretFilePerm); rbErr != nil {
					return errors.Join(err, fmt.Errorf("storage: rollback %q: %w", filepath.Base(idPath), rbErr))
				}
			}
			return err
		}
	}

	s.protector = next
	s.Identities.protector = next
	s.Bookmarks.protector = next
	return nil
}

func normalizeProtector(p SecretProtector) SecretProtector {
	if p == nil {
		return PlaintextProtector{}
	}
	return p
}

func readOptionalFile(path string) ([]byte, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("storage: read %q: %w", filepath.Base(path), err)
	}
	return raw, true, nil
}

func loadIdentitiesFromDisk(path string) (identitiesFile, bool, error) {
	raw, existed, err := readOptionalFile(path)
	if err != nil || !existed {
		return identitiesFile{}, existed, err
	}
	var doc identitiesFile
	if err := decodeIdentitiesJSON(path, raw, &doc); err != nil {
		return identitiesFile{}, true, err
	}
	return doc, true, nil
}

func decodeIdentitiesJSON(path string, raw []byte, doc *identitiesFile) error {
	if err := json.Unmarshal(raw, doc); err != nil {
		return fmt.Errorf("storage: decode %q: %w", filepath.Base(path), err)
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = CurrentSchemaVersion
	}
	if doc.Identities == nil {
		doc.Identities = []persistedIdentity{}
	}
	return nil
}

func loadBookmarksFromDisk(path string) (bookmarksFile, bool, error) {
	raw, existed, err := readOptionalFile(path)
	if err != nil || !existed {
		return bookmarksFile{}, existed, err
	}
	var doc bookmarksFile
	if err := decodeBookmarksJSON(path, raw, &doc); err != nil {
		return bookmarksFile{}, true, err
	}
	return doc, true, nil
}

func decodeBookmarksJSON(path string, raw []byte, doc *bookmarksFile) error {
	if err := json.Unmarshal(raw, doc); err != nil {
		return fmt.Errorf("storage: decode %q: %w", filepath.Base(path), err)
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = CurrentSchemaVersion
	}
	if doc.Bookmarks == nil {
		doc.Bookmarks = []persistedBookmark{}
	}
	return nil
}

func verifyIdentitySecret(prot SecretProtector, rec persistedIdentity) error {
	raw, err := prot.Open(rec.Key)
	if err != nil {
		return fmt.Errorf("storage: open identity key %q: %w", rec.ID, err)
	}
	defer clear(raw)

	return validateIdentityKeyBytes(rec, raw)
}

func validateIdentityKeyBytes(rec persistedIdentity, raw []byte) error {
	id, err := crypto.ImportTS3Identity(string(raw))
	if err != nil {
		return fmt.Errorf("storage: decode identity key %q: %w", rec.ID, err)
	}
	uid, err := id.UID()
	if err != nil {
		return fmt.Errorf("storage: compute identity uid %q: %w", rec.ID, err)
	}
	if rec.UID != "" && uid != rec.UID {
		return fmt.Errorf("storage: identity %q UID mismatch (stored=%q computed=%q)", rec.ID, rec.UID, uid)
	}
	return nil
}

func verifyBookmarkSecrets(prot SecretProtector, rec persistedBookmark) error {
	fields := []struct {
		label string
		env   SecretEnvelope
	}{
		{"server password", rec.ServerPassword},
		{"channel password", rec.ChannelPassword},
		{"token", rec.DefaultToken},
	}
	for _, f := range fields {
		if f.env.IsZero() {
			continue
		}
		raw, err := prot.Open(f.env)
		if err != nil {
			return fmt.Errorf("storage: open bookmark %q %s: %w", rec.ID, f.label, err)
		}
		clear(raw)
	}
	return nil
}

func reprotectIdentityKey(cur, next SecretProtector, rec persistedIdentity) (SecretEnvelope, error) {
	raw, err := cur.Open(rec.Key)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: open identity key %q: %w", rec.ID, err)
	}
	defer clear(raw)

	if err := validateIdentityKeyBytes(rec, raw); err != nil {
		return SecretEnvelope{}, err
	}
	return sealAndVerify(next, raw, fmt.Sprintf("identity key %q", rec.ID))
}

func reprotectOptionalEnvelope(cur, next SecretProtector, env SecretEnvelope, label string) (SecretEnvelope, error) {
	if env.IsZero() {
		return SecretEnvelope{}, nil
	}
	raw, err := cur.Open(env)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: open %s: %w", label, err)
	}
	defer clear(raw)

	return sealAndVerify(next, raw, label)
}

func sealAndVerify(next SecretProtector, raw []byte, label string) (SecretEnvelope, error) {
	sealed, err := next.Seal(raw)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: seal %s: %w", label, err)
	}
	opened, err := next.Open(sealed)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("storage: verify re-sealed %s: %w", label, err)
	}
	defer clear(opened)

	if subtle.ConstantTimeCompare(raw, opened) != 1 {
		return SecretEnvelope{}, fmt.Errorf("%w: re-sealed %s did not round-trip", ErrCorruptSecretEnvelope, label)
	}
	return sealed, nil
}
