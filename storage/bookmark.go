package storage

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultPort is the standard TeamSpeak 3 UDP voice server port.
const DefaultPort uint16 = 9987

// Bookmark stores a saved TeamSpeak 3 server connection profile.
type Bookmark struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Host             string     `json:"host"`
	Port             uint16     `json:"port"`
	ServerUID        string     `json:"server_uid,omitempty"`
	ServerPassword   string     `json:"server_password,omitempty"`
	DefaultChannel   string     `json:"default_channel,omitempty"`
	ChannelPassword  string     `json:"channel_password,omitempty"`
	IdentityID       string     `json:"identity_id,omitempty"`
	Nickname         string     `json:"nickname,omitempty"`
	DefaultToken     string     `json:"default_token,omitempty"`
	AutoSubscribeAll bool       `json:"auto_subscribe_all"`
	Notes            string     `json:"notes,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	LastConnectedAt  *time.Time `json:"last_connected_at,omitempty"`
}

// Address returns the formatted "host:port" address suitable for client.Config.Address.
func (b Bookmark) Address() string {
	port := b.Port
	if port == 0 {
		port = DefaultPort
	}
	return net.JoinHostPort(b.Host, strconv.Itoa(int(port)))
}

// ParseHostPort parses "host", "host:port", "[ipv6]", or "[ipv6]:port".
func ParseHostPort(raw string, defaultPort uint16) (string, uint16, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, fmt.Errorf("%w: empty server address", ErrInvalidArgument)
	}
	if defaultPort == 0 {
		defaultPort = DefaultPort
	}

	// Bracketed IPv6 without port: [::1]
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		host := strings.TrimSpace(s[1 : len(s)-1])
		if host == "" {
			return "", 0, fmt.Errorf("%w: empty ipv6 host", ErrInvalidArgument)
		}
		return host, defaultPort, nil
	}

	if host, portStr, err := net.SplitHostPort(s); err == nil {
		host = strings.TrimSpace(host)
		if host == "" {
			return "", 0, fmt.Errorf("%w: empty host in %q", ErrInvalidArgument, raw)
		}
		p, perr := strconv.ParseUint(strings.TrimSpace(portStr), 10, 16)
		if perr != nil || p == 0 {
			return "", 0, fmt.Errorf("%w: invalid port %q", ErrInvalidArgument, portStr)
		}
		return host, uint16(p), nil
	}

	// Plain hostname, IPv4, or unbracketed IPv6 without port.
	if strings.Count(s, ":") == 1 {
		// Ambiguous malformed host:port (SplitHostPort failed), reject invalid port.
		return "", 0, fmt.Errorf("%w: invalid host:port %q", ErrInvalidArgument, raw)
	}
	return s, defaultPort, nil
}

type bookmarksFile struct {
	SchemaVersion int                 `json:"schema_version"`
	Bookmarks     []persistedBookmark `json:"bookmarks"`
}

type persistedBookmark struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Host             string         `json:"host"`
	Port             uint16         `json:"port"`
	ServerUID        string         `json:"server_uid,omitempty"`
	ServerPassword   SecretEnvelope `json:"server_password,omitempty"`
	DefaultChannel   string         `json:"default_channel,omitempty"`
	ChannelPassword  SecretEnvelope `json:"channel_password,omitempty"`
	IdentityID       string         `json:"identity_id,omitempty"`
	Nickname         string         `json:"nickname,omitempty"`
	DefaultToken     SecretEnvelope `json:"default_token,omitempty"`
	AutoSubscribeAll bool           `json:"auto_subscribe_all"`
	Notes            string         `json:"notes,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	LastConnectedAt  *time.Time     `json:"last_connected_at,omitempty"`
}

// BookmarkStore manages local server bookmarks on disk with atomic 0600 persistence.
type BookmarkStore struct {
	mu        sync.RWMutex
	path      string
	protector SecretProtector
}

func newBookmarkStore(path string, protector SecretProtector) *BookmarkStore {
	return &BookmarkStore{
		path:      path,
		protector: protector,
	}
}

func (s *BookmarkStore) loadUnlocked() (bookmarksFile, error) {
	var doc bookmarksFile
	exists, err := readJSONFile(s.path, &doc)
	if err != nil {
		return bookmarksFile{}, err
	}
	if !exists {
		return bookmarksFile{
			SchemaVersion: CurrentSchemaVersion,
			Bookmarks:     []persistedBookmark{},
		}, nil
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = CurrentSchemaVersion
	}
	if doc.Bookmarks == nil {
		doc.Bookmarks = []persistedBookmark{}
	}
	return doc, nil
}

func (s *BookmarkStore) saveUnlocked(doc bookmarksFile) error {
	doc.SchemaVersion = CurrentSchemaVersion
	if doc.Bookmarks == nil {
		doc.Bookmarks = []persistedBookmark{}
	}
	return writeJSONAtomic(s.path, doc, secretFilePerm)
}

func (s *BookmarkStore) sealBookmark(b Bookmark) (persistedBookmark, error) {
	srvPw, err := sealOptionalString(s.protector, b.ServerPassword)
	if err != nil {
		return persistedBookmark{}, fmt.Errorf("storage: seal bookmark server password: %w", err)
	}
	chPw, err := sealOptionalString(s.protector, b.ChannelPassword)
	if err != nil {
		return persistedBookmark{}, fmt.Errorf("storage: seal bookmark channel password: %w", err)
	}
	tok, err := sealOptionalString(s.protector, b.DefaultToken)
	if err != nil {
		return persistedBookmark{}, fmt.Errorf("storage: seal bookmark token: %w", err)
	}
	var lastConn *time.Time
	if b.LastConnectedAt != nil {
		t := b.LastConnectedAt.UTC()
		lastConn = &t
	}
	return persistedBookmark{
		ID:               b.ID,
		Name:             b.Name,
		Host:             b.Host,
		Port:             b.Port,
		ServerUID:        b.ServerUID,
		ServerPassword:   srvPw,
		DefaultChannel:   b.DefaultChannel,
		ChannelPassword:  chPw,
		IdentityID:       b.IdentityID,
		Nickname:         b.Nickname,
		DefaultToken:     tok,
		AutoSubscribeAll: b.AutoSubscribeAll,
		Notes:            b.Notes,
		CreatedAt:        b.CreatedAt,
		UpdatedAt:        b.UpdatedAt,
		LastConnectedAt:  lastConn,
	}, nil
}

func (s *BookmarkStore) openBookmark(p persistedBookmark) (Bookmark, error) {
	srvPw, err := openOptionalString(s.protector, p.ServerPassword)
	if err != nil {
		return Bookmark{}, fmt.Errorf("storage: open bookmark %q server password: %w", p.ID, err)
	}
	chPw, err := openOptionalString(s.protector, p.ChannelPassword)
	if err != nil {
		return Bookmark{}, fmt.Errorf("storage: open bookmark %q channel password: %w", p.ID, err)
	}
	tok, err := openOptionalString(s.protector, p.DefaultToken)
	if err != nil {
		return Bookmark{}, fmt.Errorf("storage: open bookmark %q token: %w", p.ID, err)
	}
	port := p.Port
	if port == 0 {
		port = DefaultPort
	}
	var lastConn *time.Time
	if p.LastConnectedAt != nil {
		t := *p.LastConnectedAt
		lastConn = &t
	}
	return Bookmark{
		ID:               p.ID,
		Name:             p.Name,
		Host:             p.Host,
		Port:             port,
		ServerUID:        p.ServerUID,
		ServerPassword:   srvPw,
		DefaultChannel:   p.DefaultChannel,
		ChannelPassword:  chPw,
		IdentityID:       p.IdentityID,
		Nickname:         p.Nickname,
		DefaultToken:     tok,
		AutoSubscribeAll: p.AutoSubscribeAll,
		Notes:            p.Notes,
		CreatedAt:        p.CreatedAt,
		UpdatedAt:        p.UpdatedAt,
		LastConnectedAt:  lastConn,
	}, nil
}

func normalizeBookmarkInput(b *Bookmark) error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		return fmt.Errorf("%w: bookmark name is required", ErrInvalidArgument)
	}
	b.Host = strings.TrimSpace(b.Host)
	if b.Host == "" {
		return fmt.Errorf("%w: bookmark host is required", ErrInvalidArgument)
	}
	// If caller passed "host:port" inside Host with Port==0, parse it cleanly.
	if b.Port == 0 {
		host, port, err := ParseHostPort(b.Host, DefaultPort)
		if err != nil {
			return err
		}
		b.Host = host
		b.Port = port
	}
	b.DefaultChannel = strings.TrimSpace(b.DefaultChannel)
	b.IdentityID = strings.TrimSpace(b.IdentityID)
	b.Nickname = strings.TrimSpace(b.Nickname)
	b.DefaultToken = strings.TrimSpace(b.DefaultToken)
	b.Notes = strings.TrimSpace(b.Notes)
	return nil
}

func hasBookmarkName(doc *bookmarksFile, name, excludeID string) bool {
	for _, rec := range doc.Bookmarks {
		if rec.ID != excludeID && strings.EqualFold(rec.Name, name) {
			return true
		}
	}
	return false
}

// List returns all stored bookmarks.
func (s *BookmarkStore) List() ([]Bookmark, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return nil, err
	}
	out := make([]Bookmark, 0, len(doc.Bookmarks))
	for _, rec := range doc.Bookmarks {
		b, err := s.openBookmark(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// Get returns a bookmark by exact ID.
func (s *BookmarkStore) Get(id string) (Bookmark, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return Bookmark{}, err
	}
	for _, rec := range doc.Bookmarks {
		if rec.ID == id {
			return s.openBookmark(rec)
		}
	}
	return Bookmark{}, fmt.Errorf("%w: bookmark %q", ErrNotFound, id)
}

// Find looks up a bookmark by exact ID first, then case-insensitive Name.
func (s *BookmarkStore) Find(idOrName string) (Bookmark, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return Bookmark{}, err
	}
	key := strings.TrimSpace(idOrName)
	for _, rec := range doc.Bookmarks {
		if rec.ID == key {
			return s.openBookmark(rec)
		}
	}
	for _, rec := range doc.Bookmarks {
		if strings.EqualFold(rec.Name, key) {
			return s.openBookmark(rec)
		}
	}
	return Bookmark{}, fmt.Errorf("%w: bookmark %q", ErrNotFound, idOrName)
}

// Create validates and persists a new bookmark atomically.
func (s *BookmarkStore) Create(b Bookmark) (Bookmark, error) {
	if err := normalizeBookmarkInput(&b); err != nil {
		return Bookmark{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return Bookmark{}, err
	}
	if hasBookmarkName(&doc, b.Name, "") {
		return Bookmark{}, fmt.Errorf("%w: bookmark named %q", ErrAlreadyExists, b.Name)
	}

	id, err := generateRecordID("bm")
	if err != nil {
		return Bookmark{}, err
	}
	now := time.Now().UTC()
	b.ID = id
	b.CreatedAt = now
	b.UpdatedAt = now

	sealed, err := s.sealBookmark(b)
	if err != nil {
		return Bookmark{}, err
	}
	doc.Bookmarks = append(doc.Bookmarks, sealed)
	if err := s.saveUnlocked(doc); err != nil {
		return Bookmark{}, err
	}
	return b, nil
}

// Update replaces an existing bookmark's fields (matching by b.ID) atomically.
func (s *BookmarkStore) Update(b Bookmark) (Bookmark, error) {
	if strings.TrimSpace(b.ID) == "" {
		return Bookmark{}, fmt.Errorf("%w: bookmark id is required", ErrInvalidArgument)
	}
	if err := normalizeBookmarkInput(&b); err != nil {
		return Bookmark{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return Bookmark{}, err
	}
	idx := -1
	for i := range doc.Bookmarks {
		if doc.Bookmarks[i].ID == b.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Bookmark{}, fmt.Errorf("%w: bookmark %q", ErrNotFound, b.ID)
	}
	if hasBookmarkName(&doc, b.Name, b.ID) {
		return Bookmark{}, fmt.Errorf("%w: bookmark named %q", ErrAlreadyExists, b.Name)
	}

	// Only a successful connection can teach us the UID. A stale edit must
	// neither lose a newly learned UID nor carry it over to another address.
	old := &doc.Bookmarks[idx]
	b.ServerUID = ""
	if strings.EqualFold(old.Host, b.Host) && old.Port == b.Port {
		b.ServerUID = old.ServerUID
	}
	b.CreatedAt = old.CreatedAt
	if b.LastConnectedAt == nil && old.LastConnectedAt != nil {
		t := *old.LastConnectedAt
		b.LastConnectedAt = &t
	}
	b.UpdatedAt = time.Now().UTC()

	sealed, err := s.sealBookmark(b)
	if err != nil {
		return Bookmark{}, err
	}
	doc.Bookmarks[idx] = sealed
	if err := s.saveUnlocked(doc); err != nil {
		return Bookmark{}, err
	}
	return b, nil
}

// Delete removes a bookmark by exact ID.
func (s *BookmarkStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	idx := -1
	for i := range doc.Bookmarks {
		if doc.Bookmarks[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: bookmark %q", ErrNotFound, id)
	}
	doc.Bookmarks = append(doc.Bookmarks[:idx], doc.Bookmarks[idx+1:]...)
	return s.saveUnlocked(doc)
}

// MarkConnected records the last connection timestamp for an existing bookmark.
func (s *BookmarkStore) MarkConnected(id string, at time.Time) error {
	return s.MarkServerConnected(id, "", "", at)
}

// MarkServerConnected records a successful bookmark connection and learns
// the handshake UID for a new or legacy bookmark without changing its secrets.
func (s *BookmarkStore) MarkServerConnected(id, address, serverUID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	idx := -1
	for i := range doc.Bookmarks {
		if doc.Bookmarks[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: bookmark %q", ErrNotFound, id)
	}
	rec := &doc.Bookmarks[idx]
	// An explicit address override, a concurrent edit, or a different
	// server at the old address must not silently rebind the bookmark.
	if serverUID != "" {
		saved := Bookmark{Host: rec.Host, Port: rec.Port}
		if address != saved.Address() || (rec.ServerUID != "" && rec.ServerUID != serverUID) {
			return nil
		}
		rec.ServerUID = serverUID
	}
	t := at.UTC()
	rec.LastConnectedAt = &t
	rec.UpdatedAt = t
	return s.saveUnlocked(doc)
}
