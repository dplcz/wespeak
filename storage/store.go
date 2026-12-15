package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// PortableDataDirName is the default subdirectory placed alongside the executable.
	PortableDataDirName = "data"
	// FallbackAppDirName is used under os.UserConfigDir() when the executable directory
	// is a temporary Go build directory or is not writable (intentionally distinct from
	// the official TeamSpeak 3 client's "TS3Client" folder on case-insensitive filesystems).
	FallbackAppDirName = "gots3client"
	// EnvConfigDir overrides the default configuration directory when set.
	EnvConfigDir = "TS3CLIENT_CONFIG_DIR"

	// File names stored inside the configuration directory.
	IdentitiesFileName = "identities.json"
	BookmarksFileName  = "bookmarks.json"
	SettingsFileName   = "settings.json"

	// CurrentSchemaVersion is embedded in persisted JSON documents for future migrations.
	CurrentSchemaVersion = 1

	dirPerm          os.FileMode = 0o700
	secretFilePerm   os.FileMode = 0o600
	settingsFilePerm os.FileMode = 0o644
)

// Test hooks for deterministic ResolveConfigDir unit tests.
var (
	executablePathFn = os.Executable
	userConfigDirFn  = os.UserConfigDir
	dirWritableFn    = isDirWritable
)

var (
	// ErrNotFound is returned when a requested identity or bookmark does not exist.
	ErrNotFound = errors.New("storage: not found")
	// ErrAlreadyExists is returned when creating a record that conflicts with an existing one.
	ErrAlreadyExists = errors.New("storage: already exists")
	// ErrInvalidArgument is returned when input parameters fail validation.
	ErrInvalidArgument = errors.New("storage: invalid argument")
	// ErrUnsupportedSecretScheme is returned when a SecretProtector cannot open an envelope scheme.
	ErrUnsupportedSecretScheme = errors.New("storage: unsupported secret protection scheme")
)

// Options configures a Store instance.
type Options struct {
	// Dir overrides the storage directory. When empty, ResolveConfigDir("") is used.
	Dir string
	// Protector seals and opens sensitive material on disk.
	// When nil, PlaintextProtector is used (files are still written with mode 0600).
	Protector SecretProtector
}

// Store groups local persistence for identities, bookmarks, and application settings.
type Store struct {
	dir       string
	protector SecretProtector

	Identities *IdentityStore
	Bookmarks  *BookmarkStore
	Settings   *SettingsStore
}

// ResolveConfigDir returns the effective configuration directory using the precedence:
// 1. explicit override argument (e.g. -config-dir)
// 2. TS3CLIENT_CONFIG_DIR environment variable
// 3. portable "<executable dir>/data" when the executable is not a temporary go-build
//    binary and the directory is writable
// 4. fallback filepath.Join(os.UserConfigDir(), "gots3client")
func ResolveConfigDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return filepath.Clean(trimmed), nil
	}
	if env := strings.TrimSpace(os.Getenv(EnvConfigDir)); env != "" {
		return filepath.Clean(env), nil
	}
	if exe, err := executablePathFn(); err == nil && exe != "" {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		exeDir := filepath.Dir(filepath.Clean(exe))
		if !isGoBuildTempDir(exeDir) {
			portableDir := filepath.Join(exeDir, PortableDataDirName)
			probeDir := exeDir
			if info, err := os.Stat(portableDir); err == nil && info.IsDir() {
				probeDir = portableDir
			}
			if dirWritableFn(probeDir) {
				return portableDir, nil
			}
		}
	}
	base, err := userConfigDirFn()
	if err != nil {
		return "", fmt.Errorf("storage: resolve user config dir: %w", err)
	}
	return filepath.Join(base, FallbackAppDirName), nil
}

// isGoBuildTempDir detects temporary executables produced by `go run` or `go test`.
func isGoBuildTempDir(dir string) bool {
	cleaned := filepath.Clean(dir)
	for _, seg := range strings.Split(cleaned, string(filepath.Separator)) {
		if strings.HasPrefix(strings.ToLower(seg), "go-build") {
			return true
		}
	}
	return false
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".ts3client-writecheck-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// Open initializes a Store rooted at the resolved configuration directory.
// Files and directories are created lazily on first write.
func Open(opts Options) (*Store, error) {
	dir, err := ResolveConfigDir(opts.Dir)
	if err != nil {
		return nil, err
	}
	protector := opts.Protector
	if protector == nil {
		protector = PlaintextProtector{}
	}
	s := &Store{
		dir:       dir,
		protector: protector,
	}
	s.Identities = newIdentityStore(s.IdentitiesPath(), protector)
	s.Bookmarks = newBookmarkStore(s.BookmarksPath(), protector)
	s.Settings = newSettingsStore(s.SettingsPath())
	return s, nil
}

// Dir returns the root directory used by this store.
func (s *Store) Dir() string { return s.dir }

// IdentitiesPath returns the full path to identities.json.
func (s *Store) IdentitiesPath() string { return filepath.Join(s.dir, IdentitiesFileName) }

// BookmarksPath returns the full path to bookmarks.json.
func (s *Store) BookmarksPath() string { return filepath.Join(s.dir, BookmarksFileName) }

// SettingsPath returns the full path to settings.json.
func (s *Store) SettingsPath() string { return filepath.Join(s.dir, SettingsFileName) }

func generateRecordID(prefix string) (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("storage: generate id: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}
