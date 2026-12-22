package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"ts3client/internal/crypto"
)

const (
	// DefaultMinSecurityLevel is the standard TS3 server default security level.
	DefaultMinSecurityLevel = 8
	mineCheckpointInterval  = 1 * time.Second
)

// IdentityProfile is the public, JSON-safe metadata view of a stored identity.
// Private key material is intentionally excluded.
type IdentityProfile struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	DefaultNickname  string    `json:"default_nickname,omitempty"`
	PhoneticNickname string    `json:"phonetic_nickname,omitempty"`
	UID              string    `json:"uid"`
	SecurityLevel    int       `json:"security_level"`
	KeyOffset        uint64    `json:"key_offset"`
	IsDefault        bool      `json:"is_default"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// CreateIdentityOptions configures IdentityStore.Create.
type CreateIdentityOptions struct {
	Name             string
	DefaultNickname  string
	PhoneticNickname string
	// MinSecurityLevel sets the initial Hashcash target level. Zero defaults to DefaultMinSecurityLevel (8).
	MinSecurityLevel int
	// SetDefault marks the newly created identity as the default identity.
	SetDefault bool
}

// UpdateIdentityOptions configures IdentityStore.Update. Nil pointer fields are left unchanged.
type UpdateIdentityOptions struct {
	Name             *string
	DefaultNickname  *string
	PhoneticNickname *string
}

// ImportIdentityOptions configures IdentityStore import operations.
type ImportIdentityOptions struct {
	// Name overrides the profile name from an imported .ini (optional).
	Name string
	// DefaultNickname overrides the nickname from an imported .ini (optional).
	DefaultNickname string
	// PhoneticNickname overrides the phonetic nickname from an imported .ini (optional).
	PhoneticNickname string
	// SetDefault marks the imported identity as the default identity.
	SetDefault bool
	// RejectDuplicateUID prevents repeated QR imports. File imports keep
	// their existing behavior unless explicitly requested.
	RejectDuplicateUID bool
}

type identitiesFile struct {
	SchemaVersion     int                 `json:"schema_version"`
	DefaultIdentityID string              `json:"default_identity_id,omitempty"`
	Identities        []persistedIdentity `json:"identities"`
}

type persistedIdentity struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	DefaultNickname  string         `json:"default_nickname,omitempty"`
	PhoneticNickname string         `json:"phonetic_nickname,omitempty"`
	UID              string         `json:"uid"`
	SecurityLevel    int            `json:"security_level"`
	KeyOffset        uint64         `json:"key_offset"`
	Key              SecretEnvelope `json:"key"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// IdentityStore manages local TeamSpeak 3 identities on disk with atomic 0600 persistence.
type IdentityStore struct {
	mu        sync.RWMutex
	path      string
	protector SecretProtector
}

func newIdentityStore(path string, protector SecretProtector) *IdentityStore {
	return &IdentityStore{
		path:      path,
		protector: protector,
	}
}

func (s *IdentityStore) loadUnlocked() (identitiesFile, error) {
	var doc identitiesFile
	exists, err := readJSONFile(s.path, &doc)
	if err != nil {
		return identitiesFile{}, err
	}
	if !exists {
		return identitiesFile{
			SchemaVersion: CurrentSchemaVersion,
			Identities:    []persistedIdentity{},
		}, nil
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = CurrentSchemaVersion
	}
	if doc.Identities == nil {
		doc.Identities = []persistedIdentity{}
	}
	return doc, nil
}

func (s *IdentityStore) saveUnlocked(doc identitiesFile) error {
	doc.SchemaVersion = CurrentSchemaVersion
	if doc.Identities == nil {
		doc.Identities = []persistedIdentity{}
	}
	return writeJSONAtomic(s.path, doc, secretFilePerm)
}

func toIdentityProfile(rec persistedIdentity, defaultID string) IdentityProfile {
	return IdentityProfile{
		ID:               rec.ID,
		Name:             rec.Name,
		DefaultNickname:  rec.DefaultNickname,
		PhoneticNickname: rec.PhoneticNickname,
		UID:              rec.UID,
		SecurityLevel:    rec.SecurityLevel,
		KeyOffset:        rec.KeyOffset,
		IsDefault:        rec.ID == defaultID && defaultID != "",
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,
	}
}

func findIdentityIndex(doc *identitiesFile, idOrName string) int {
	for i := range doc.Identities {
		if doc.Identities[i].ID == idOrName {
			return i
		}
	}
	for i := range doc.Identities {
		if strings.EqualFold(doc.Identities[i].Name, idOrName) {
			return i
		}
	}
	return -1
}

func hasIdentityName(doc *identitiesFile, name string, excludeID string) bool {
	for _, rec := range doc.Identities {
		if rec.ID != excludeID && strings.EqualFold(rec.Name, name) {
			return true
		}
	}
	return false
}

func uniqueIdentityName(doc *identitiesFile, base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "Default"
	}
	if !hasIdentityName(doc, base, "") {
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s (%d)", base, i)
		if !hasIdentityName(doc, candidate, "") {
			return candidate
		}
	}
}

func (s *IdentityStore) decodeCryptoIdentity(rec persistedIdentity) (*crypto.Identity, error) {
	raw, err := s.protector.Open(rec.Key)
	if err != nil {
		return nil, fmt.Errorf("storage: open identity key %q: %w", rec.ID, err)
	}
	id, err := crypto.ImportTS3Identity(string(raw))
	if err != nil {
		return nil, fmt.Errorf("storage: decode identity key %q: %w", rec.ID, err)
	}
	uid, err := id.UID()
	if err != nil {
		return nil, fmt.Errorf("storage: compute identity uid %q: %w", rec.ID, err)
	}
	if rec.UID != "" && uid != rec.UID {
		return nil, fmt.Errorf("storage: identity %q UID mismatch (stored=%q computed=%q)", rec.ID, rec.UID, uid)
	}
	return id, nil
}

// List returns metadata for all stored identities.
func (s *IdentityStore) List() ([]IdentityProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return nil, err
	}
	out := make([]IdentityProfile, len(doc.Identities))
	for i, rec := range doc.Identities {
		out[i] = toIdentityProfile(rec, doc.DefaultIdentityID)
	}
	return out, nil
}

// Get returns a stored identity by its exact ID.
func (s *IdentityStore) Get(id string) (IdentityProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}
	for _, rec := range doc.Identities {
		if rec.ID == id {
			return toIdentityProfile(rec, doc.DefaultIdentityID), nil
		}
	}
	return IdentityProfile{}, fmt.Errorf("%w: identity %q", ErrNotFound, id)
}

// Find looks up a stored identity by exact ID first, then case-insensitive Name.
func (s *IdentityStore) Find(idOrName string) (IdentityProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}
	idx := findIdentityIndex(&doc, strings.TrimSpace(idOrName))
	if idx < 0 {
		return IdentityProfile{}, fmt.Errorf("%w: identity %q", ErrNotFound, idOrName)
	}
	return toIdentityProfile(doc.Identities[idx], doc.DefaultIdentityID), nil
}

// GetDefault returns the default identity, or ErrNotFound if no identities exist.
func (s *IdentityStore) GetDefault() (IdentityProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}
	if len(doc.Identities) == 0 {
		return IdentityProfile{}, fmt.Errorf("%w: no identities stored", ErrNotFound)
	}
	if doc.DefaultIdentityID != "" {
		for _, rec := range doc.Identities {
			if rec.ID == doc.DefaultIdentityID {
				return toIdentityProfile(rec, doc.DefaultIdentityID), nil
			}
		}
	}
	return toIdentityProfile(doc.Identities[0], doc.Identities[0].ID), nil
}

// EnsureDefault returns the existing default identity, or creates and persists a new
// "Default" identity if the store is empty. The bool return indicates whether a new identity was created.
func (s *IdentityStore) EnsureDefault(ctx context.Context, minSecurityLevel int) (IdentityProfile, bool, error) {
	if prof, err := s.GetDefault(); err == nil {
		return prof, false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return IdentityProfile{}, false, err
	}

	if minSecurityLevel <= 0 {
		minSecurityLevel = DefaultMinSecurityLevel
	}
	cryptoID, err := crypto.GenerateIdentityContext(ctx, minSecurityLevel)
	if err != nil {
		return IdentityProfile{}, false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, false, err
	}
	// Double-check after acquiring write lock in case another caller created one concurrently.
	if len(doc.Identities) > 0 {
		if doc.DefaultIdentityID != "" {
			for _, rec := range doc.Identities {
				if rec.ID == doc.DefaultIdentityID {
					return toIdentityProfile(rec, doc.DefaultIdentityID), false, nil
				}
			}
		}
		return toIdentityProfile(doc.Identities[0], doc.Identities[0].ID), false, nil
	}

	rec, err := s.buildPersistedIdentity(cryptoID, "Default", "", "")
	if err != nil {
		return IdentityProfile{}, false, err
	}
	doc.Identities = append(doc.Identities, rec)
	doc.DefaultIdentityID = rec.ID
	if err := s.saveUnlocked(doc); err != nil {
		return IdentityProfile{}, false, err
	}
	return toIdentityProfile(rec, doc.DefaultIdentityID), true, nil
}

func (s *IdentityStore) buildPersistedIdentity(cryptoID *crypto.Identity, name, defaultNick, phoneticNick string) (persistedIdentity, error) {
	exported, err := cryptoID.ExportTS3Identity()
	if err != nil {
		return persistedIdentity{}, err
	}
	uid, err := cryptoID.UID()
	if err != nil {
		return persistedIdentity{}, err
	}
	lvl, err := cryptoID.SecurityLevel()
	if err != nil {
		return persistedIdentity{}, err
	}
	env, err := s.protector.Seal([]byte(exported))
	if err != nil {
		return persistedIdentity{}, fmt.Errorf("storage: seal identity key: %w", err)
	}
	recID, err := generateRecordID("id")
	if err != nil {
		return persistedIdentity{}, err
	}
	now := time.Now().UTC()
	return persistedIdentity{
		ID:               recID,
		Name:             name,
		DefaultNickname:  strings.TrimSpace(defaultNick),
		PhoneticNickname: strings.TrimSpace(phoneticNick),
		UID:              uid,
		SecurityLevel:    lvl,
		KeyOffset:        cryptoID.KeyOffset,
		Key:              env,
		CreatedAt:        now,
		UpdatedAt:        now,
	}, nil
}

// Create generates a new P-256 identity, mines it to opts.MinSecurityLevel (default 8),
// and persists it atomically.
func (s *IdentityStore) Create(ctx context.Context, opts CreateIdentityOptions) (IdentityProfile, error) {
	if opts.MinSecurityLevel < 0 {
		return IdentityProfile{}, fmt.Errorf("%w: negative min security level", ErrInvalidArgument)
	}
	minLevel := opts.MinSecurityLevel
	if minLevel == 0 {
		minLevel = DefaultMinSecurityLevel
	}
	explicitName := strings.TrimSpace(opts.Name)

	// Perform key generation and Hashcash mining outside the store lock.
	cryptoID, err := crypto.GenerateIdentityContext(ctx, minLevel)
	if err != nil {
		return IdentityProfile{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}
	name := explicitName
	if name == "" {
		name = uniqueIdentityName(&doc, "Default")
	} else if hasIdentityName(&doc, name, "") {
		return IdentityProfile{}, fmt.Errorf("%w: identity named %q", ErrAlreadyExists, name)
	}

	rec, err := s.buildPersistedIdentity(cryptoID, name, opts.DefaultNickname, opts.PhoneticNickname)
	if err != nil {
		return IdentityProfile{}, err
	}
	doc.Identities = append(doc.Identities, rec)
	if opts.SetDefault || doc.DefaultIdentityID == "" {
		doc.DefaultIdentityID = rec.ID
	}
	if err := s.saveUnlocked(doc); err != nil {
		return IdentityProfile{}, err
	}
	return toIdentityProfile(rec, doc.DefaultIdentityID), nil
}

// Update modifies metadata (name, default nickname, phonetic nickname) of an existing identity.
func (s *IdentityStore) Update(id string, opts UpdateIdentityOptions) (IdentityProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}
	idx := -1
	for i := range doc.Identities {
		if doc.Identities[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return IdentityProfile{}, fmt.Errorf("%w: identity %q", ErrNotFound, id)
	}

	rec := doc.Identities[idx]
	if opts.Name != nil {
		newName := strings.TrimSpace(*opts.Name)
		if newName == "" {
			return IdentityProfile{}, fmt.Errorf("%w: identity name cannot be empty", ErrInvalidArgument)
		}
		if hasIdentityName(&doc, newName, rec.ID) {
			return IdentityProfile{}, fmt.Errorf("%w: identity named %q", ErrAlreadyExists, newName)
		}
		rec.Name = newName
	}
	if opts.DefaultNickname != nil {
		rec.DefaultNickname = strings.TrimSpace(*opts.DefaultNickname)
	}
	if opts.PhoneticNickname != nil {
		rec.PhoneticNickname = strings.TrimSpace(*opts.PhoneticNickname)
	}
	rec.UpdatedAt = time.Now().UTC()
	doc.Identities[idx] = rec

	if err := s.saveUnlocked(doc); err != nil {
		return IdentityProfile{}, err
	}
	return toIdentityProfile(rec, doc.DefaultIdentityID), nil
}

// Delete removes an identity by ID. If it was the default identity, the first remaining
// identity (if any) becomes the new default.
func (s *IdentityStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	idx := -1
	for i := range doc.Identities {
		if doc.Identities[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: identity %q", ErrNotFound, id)
	}

	doc.Identities = append(doc.Identities[:idx], doc.Identities[idx+1:]...)
	if doc.DefaultIdentityID == id {
		if len(doc.Identities) > 0 {
			doc.DefaultIdentityID = doc.Identities[0].ID
		} else {
			doc.DefaultIdentityID = ""
		}
	}
	return s.saveUnlocked(doc)
}

// SetDefault marks an existing identity ID as the default identity.
func (s *IdentityStore) SetDefault(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	found := false
	for _, rec := range doc.Identities {
		if rec.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("%w: identity %q", ErrNotFound, id)
	}
	doc.DefaultIdentityID = id
	return s.saveUnlocked(doc)
}

// LoadCryptoIdentity opens and decodes the *crypto.Identity ready for client.Config.Identity,
// verifying UID consistency against the stored profile.
func (s *IdentityStore) LoadCryptoIdentity(id string) (*crypto.Identity, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return nil, err
	}
	for _, rec := range doc.Identities {
		if rec.ID == id {
			return s.decodeCryptoIdentity(rec)
		}
	}
	return nil, fmt.Errorf("%w: identity %q", ErrNotFound, id)
}

// ImportTS3String imports a raw TS3 exported identity string ("<offset>V<base64>") and persists it.
func (s *IdentityStore) ImportTS3String(exported string, opts ImportIdentityOptions) (IdentityProfile, error) {
	cryptoID, err := crypto.ImportTS3Identity(exported)
	if err != nil {
		return IdentityProfile{}, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = uniqueIdentityName(&doc, "Imported")
	} else if hasIdentityName(&doc, name, "") {
		return IdentityProfile{}, fmt.Errorf("%w: identity named %q", ErrAlreadyExists, name)
	}

	rec, err := s.buildPersistedIdentity(cryptoID, name, opts.DefaultNickname, opts.PhoneticNickname)
	if err != nil {
		return IdentityProfile{}, err
	}
	doc.Identities = append(doc.Identities, rec)
	if opts.SetDefault || doc.DefaultIdentityID == "" {
		doc.DefaultIdentityID = rec.ID
	}
	if err := s.saveUnlocked(doc); err != nil {
		return IdentityProfile{}, err
	}
	return toIdentityProfile(rec, doc.DefaultIdentityID), nil
}

// ImportTS3INI parses an official TS3 .ini identity payload and imports it into the store.
// When opts.Name is empty, the INI's id= value is used and auto-disambiguated if a conflict exists.
func (s *IdentityStore) ImportTS3INI(data []byte, opts ImportIdentityOptions) (IdentityProfile, error) {
	parsed, err := ParseTS3IdentityINI(data)
	if err != nil {
		return IdentityProfile{}, err
	}
	cryptoID, err := crypto.ImportTS3Identity(parsed.IdentityString)
	if err != nil {
		return IdentityProfile{}, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}

	nick := strings.TrimSpace(opts.DefaultNickname)
	if nick == "" {
		nick = parsed.Nickname
	}
	phonetic := strings.TrimSpace(opts.PhoneticNickname)
	if phonetic == "" {
		phonetic = parsed.PhoneticNickname
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return IdentityProfile{}, err
	}

	var name string
	if explicit := strings.TrimSpace(opts.Name); explicit != "" {
		if hasIdentityName(&doc, explicit, "") {
			return IdentityProfile{}, fmt.Errorf("%w: identity named %q", ErrAlreadyExists, explicit)
		}
		name = explicit
	} else {
		base := parsed.Name
		if strings.TrimSpace(base) == "" {
			base = "Imported"
		}
		name = uniqueIdentityName(&doc, base)
	}

	rec, err := s.buildPersistedIdentity(cryptoID, name, nick, phonetic)
	if err != nil {
		return IdentityProfile{}, err
	}
	if opts.RejectDuplicateUID {
		for _, existing := range doc.Identities {
			if existing.UID == rec.UID {
				return IdentityProfile{}, fmt.Errorf("%w: identity already imported", ErrAlreadyExists)
			}
		}
	}
	doc.Identities = append(doc.Identities, rec)
	if opts.SetDefault || doc.DefaultIdentityID == "" {
		doc.DefaultIdentityID = rec.ID
	}
	if err := s.saveUnlocked(doc); err != nil {
		return IdentityProfile{}, err
	}
	return toIdentityProfile(rec, doc.DefaultIdentityID), nil
}

// ImportTS3INIFile reads a TS3 .ini file from disk and imports it into the store.
func (s *IdentityStore) ImportTS3INIFile(path string, opts ImportIdentityOptions) (IdentityProfile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return IdentityProfile{}, fmt.Errorf("storage: read identity ini %q: %w", path, err)
	}
	return s.ImportTS3INI(raw, opts)
}

// ExportTS3String exports a stored identity as an official TS3 "<offset>V<base64>" string
// after verifying UID consistency.
func (s *IdentityStore) ExportTS3String(id string) (string, error) {
	cryptoID, err := s.LoadCryptoIdentity(id)
	if err != nil {
		return "", err
	}
	return cryptoID.ExportTS3Identity()
}

// ExportTS3INI exports a stored identity into official TS3 .ini format bytes.
func (s *IdentityStore) ExportTS3INI(id string) ([]byte, error) {
	s.mu.RLock()
	doc, err := s.loadUnlocked()
	if err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	var rec *persistedIdentity
	for i := range doc.Identities {
		if doc.Identities[i].ID == id {
			cp := doc.Identities[i]
			rec = &cp
			break
		}
	}
	s.mu.RUnlock()
	if rec == nil {
		return nil, fmt.Errorf("%w: identity %q", ErrNotFound, id)
	}

	cryptoID, err := s.decodeCryptoIdentity(*rec)
	if err != nil {
		return nil, err
	}
	exported, err := cryptoID.ExportTS3Identity()
	if err != nil {
		return nil, err
	}
	return FormatTS3IdentityINI(TS3IdentityINI{
		Name:             rec.Name,
		Nickname:         rec.DefaultNickname,
		PhoneticNickname: rec.PhoneticNickname,
		IdentityString:   exported,
	})
}

// ExportTS3INIFile exports a stored identity to path atomically with 0600 permissions.
func (s *IdentityStore) ExportTS3INIFile(id, path string) error {
	data, err := s.ExportTS3INI(id)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, secretFilePerm)
}

// ImproveSecurityLevel asynchronously-safely mines a higher Hashcash security level for id.
// Mining runs outside the store lock and responds promptly to ctx cancellation.
// Intermediate improvements are checkpointed periodically and persisted on completion or cancellation,
// so cancelled runs never lose newly discovered higher security levels.
func (s *IdentityStore) ImproveSecurityLevel(ctx context.Context, id string, targetLevel int, onProgress func(crypto.MineProgress)) (IdentityProfile, error) {
	if targetLevel <= 0 {
		return IdentityProfile{}, fmt.Errorf("%w: target security level must be > 0", ErrInvalidArgument)
	}

	s.mu.RLock()
	doc, err := s.loadUnlocked()
	if err != nil {
		s.mu.RUnlock()
		return IdentityProfile{}, err
	}
	idx := -1
	for i := range doc.Identities {
		if doc.Identities[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.RUnlock()
		return IdentityProfile{}, fmt.Errorf("%w: identity %q", ErrNotFound, id)
	}
	rec := doc.Identities[idx]
	defaultID := doc.DefaultIdentityID
	s.mu.RUnlock()

	cryptoID, err := s.decodeCryptoIdentity(rec)
	if err != nil {
		return IdentityProfile{}, err
	}
	startLevel, err := cryptoID.SecurityLevel()
	if err != nil {
		return IdentityProfile{}, err
	}
	if startLevel >= targetLevel {
		if onProgress != nil {
			onProgress(crypto.MineProgress{
				CurrentLevel: startLevel,
				TargetLevel:  targetLevel,
				KeyOffset:    cryptoID.KeyOffset,
				CursorOffset: cryptoID.KeyOffset,
				Attempts:     1,
				Improved:     false,
			})
		}
		return toIdentityProfile(rec, defaultID), nil
	}

	var (
		bestLevel   = startLevel
		bestOffset  = cryptoID.KeyOffset
		savedOffset = cryptoID.KeyOffset
		lastSaveAt  = time.Now()
		persistErr  error
	)

	persistBest := func(offset uint64, level int) (IdentityProfile, error) {
		cand := cryptoID.Clone()
		cand.KeyOffset = offset
		exported, err := cand.ExportTS3Identity()
		if err != nil {
			return IdentityProfile{}, err
		}
		env, err := s.protector.Seal([]byte(exported))
		if err != nil {
			return IdentityProfile{}, fmt.Errorf("storage: seal mined identity: %w", err)
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		curDoc, err := s.loadUnlocked()
		if err != nil {
			return IdentityProfile{}, err
		}
		pos := -1
		for i := range curDoc.Identities {
			if curDoc.Identities[i].ID == id {
				pos = i
				break
			}
		}
		if pos < 0 {
			return IdentityProfile{}, fmt.Errorf("%w: identity %q deleted during mining", ErrNotFound, id)
		}
		cur := curDoc.Identities[pos]
		if level > cur.SecurityLevel {
			cur.KeyOffset = offset
			cur.SecurityLevel = level
			cur.Key = env
			cur.UpdatedAt = time.Now().UTC()
			curDoc.Identities[pos] = cur
			if err := s.saveUnlocked(curDoc); err != nil {
				return IdentityProfile{}, err
			}
			savedOffset = offset
			lastSaveAt = time.Now()
		}
		return toIdentityProfile(cur, curDoc.DefaultIdentityID), nil
	}

	mineErr := cryptoID.MineSecurityLevelContext(ctx, targetLevel, func(p crypto.MineProgress) {
		if p.Improved && p.CurrentLevel > bestLevel {
			bestLevel = p.CurrentLevel
			bestOffset = p.KeyOffset
			if time.Since(lastSaveAt) >= mineCheckpointInterval {
				if _, err := persistBest(bestOffset, bestLevel); err != nil && persistErr == nil {
					persistErr = err
				}
			}
		}
		if onProgress != nil {
			onProgress(p)
		}
	})

	// Capture final state even if onProgress wasn't called or final improvement happened right before return.
	if finalLevel, err := cryptoID.SecurityLevel(); err == nil && finalLevel > bestLevel {
		bestLevel = finalLevel
		bestOffset = cryptoID.KeyOffset
	}

	var updated IdentityProfile
	if bestLevel > startLevel && bestOffset != savedOffset {
		var err error
		updated, err = persistBest(bestOffset, bestLevel)
		if err != nil {
			return IdentityProfile{}, err
		}
	} else {
		var err error
		updated, err = s.Get(id)
		if err != nil {
			return IdentityProfile{}, err
		}
	}

	if persistErr != nil {
		return updated, persistErr
	}
	return updated, mineErr
}
