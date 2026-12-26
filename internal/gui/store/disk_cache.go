package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	avatarCacheNamespace    = "avatars"
	avatarDiskMaxFileBytes  = 512 << 10 // 512 KiB
	avatarDiskMaxTotalBytes = 16 << 20  // 16 MiB
	avatarCachedMaxDim      = 512

	iconCacheNamespace    = "icons"
	iconDiskMaxFileBytes  = 64 << 10 // 64 KiB
	iconDiskMaxTotalBytes = 4 << 20  // 4 MiB
	iconCachedMaxDim      = 512

	bbcodeCacheNamespace    = "bbcode"
	bbcodeDiskMaxFileBytes  = MaxBBCodeImageBytes
	bbcodeDiskMaxTotalBytes = 64 << 20 // 64 MiB

	diskCacheExt      = ".png"
	diskCacheTmpGlob  = ".tmp-*.png"
	diskCacheStaleTmp = 5 * time.Minute
)

var (
	diskCacheLocksMu sync.Mutex
	diskCacheLocks   = make(map[string]*sync.Mutex)
)

func diskCacheDirLock(dir string) *sync.Mutex {
	k := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		k = strings.ToLower(k)
	}
	diskCacheLocksMu.Lock()
	defer diskCacheLocksMu.Unlock()
	mu, ok := diskCacheLocks[k]
	if !ok {
		mu = &sync.Mutex{}
		diskCacheLocks[k] = mu
	}
	return mu
}

// diskCache is a bounded, best-effort, LRU-evicted on-disk cache storing validated PNG blobs
// under <configDir>/cache/<namespace>/<safeHexKey>.png.
// All operations are safe for concurrent use across goroutines and never return panics or
// traverse outside the namespace directory.
type diskCache struct {
	cacheRoot     string
	dir           string
	maxTotalBytes int64
	maxFileBytes  int64
	now           func() time.Time
}

func newDiskCache(configDir, namespace string, maxTotalBytes, maxFileBytes int64) *diskCache {
	configDir = strings.TrimSpace(configDir)
	if configDir == "" || !isSafeNamespace(namespace) || maxTotalBytes <= 0 || maxFileBytes <= 0 {
		return &diskCache{}
	}
	if maxFileBytes > maxTotalBytes {
		maxFileBytes = maxTotalBytes
	}
	absConfig, err := filepath.Abs(configDir)
	if err != nil {
		return &diskCache{}
	}
	cacheRoot := filepath.Join(absConfig, "cache")
	dir := filepath.Join(cacheRoot, namespace)
	return &diskCache{
		cacheRoot:     cacheRoot,
		dir:           dir,
		maxTotalBytes: maxTotalBytes,
		maxFileBytes:  maxFileBytes,
		now:           time.Now,
	}
}

func newAvatarDiskCache(configDir string) *diskCache {
	return newDiskCache(configDir, avatarCacheNamespace, avatarDiskMaxTotalBytes, avatarDiskMaxFileBytes)
}

func newIconDiskCache(configDir string) *diskCache {
	return newDiskCache(configDir, iconCacheNamespace, iconDiskMaxTotalBytes, iconDiskMaxFileBytes)
}

func newBBCodeDiskCache(configDir string) *diskCache {
	return newDiskCache(configDir, bbcodeCacheNamespace, bbcodeDiskMaxTotalBytes, bbcodeDiskMaxFileBytes)
}

func (c *diskCache) enabled() bool {
	return c != nil && c.dir != ""
}

func (c *diskCache) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *diskCache) safePath(key string) (string, bool) {
	if !c.enabled() || !isSafeDiskKey(key) {
		return "", false
	}
	if !isSafeCacheDir(c.cacheRoot) || !isSafeCacheDir(c.dir) {
		return "", false
	}
	fileName := key + diskCacheExt
	absBase := filepath.Clean(c.dir)
	absDst := filepath.Clean(filepath.Join(absBase, fileName))
	rel, err := filepath.Rel(absBase, absDst)
	if err != nil || rel != fileName || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	if filepath.Dir(absDst) != absBase || filepath.Base(absDst) != fileName {
		return "", false
	}
	return absDst, true
}

func isSafeCacheDir(p string) bool {
	info, err := os.Lstat(p)
	if err != nil {
		return os.IsNotExist(err)
	}
	return info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 && info.IsDir()
}

func (c *diskCache) get(key string) ([]byte, bool) {
	if !c.enabled() {
		return nil, false
	}
	mu := diskCacheDirLock(c.dir)
	mu.Lock()
	defer mu.Unlock()

	dst, ok := c.safePath(key)
	if !ok {
		return nil, false
	}
	info, err := os.Lstat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	if info.Size() <= 0 || info.Size() > c.maxFileBytes {
		_ = os.Remove(dst)
		return nil, false
	}
	f, err := os.Open(dst)
	if err != nil {
		return nil, false
	}
	data, readErr := io.ReadAll(io.LimitReader(f, c.maxFileBytes+1))
	_ = f.Close()
	if readErr != nil || len(data) == 0 || int64(len(data)) > c.maxFileBytes {
		_ = os.Remove(dst)
		return nil, false
	}
	now := c.clock()
	_ = os.Chtimes(dst, now, now)
	return data, true
}

func (c *diskCache) put(key string, data []byte) error {
	if !c.enabled() {
		return nil
	}
	if !isSafeDiskKey(key) {
		return errors.New("invalid disk cache key")
	}
	if len(data) == 0 || int64(len(data)) > c.maxFileBytes {
		return errors.New("disk cache entry size out of bounds")
	}
	mu := diskCacheDirLock(c.dir)
	mu.Lock()
	defer mu.Unlock()

	dst, ok := c.safePath(key)
	if !ok {
		return errors.New("unsafe disk cache path")
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return err
	}
	if !isSafeCacheDir(c.cacheRoot) || !isSafeCacheDir(c.dir) {
		return errors.New("unsafe disk cache directory")
	}
	if info, err := os.Lstat(dst); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("disk cache destination is not a regular file")
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	tmp, err := os.CreateTemp(c.dir, diskCacheTmpGlob)
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	now := c.clock()
	_ = os.Chtimes(tmpPath, now, now)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	c.pruneLocked(filepath.Base(dst), now)
	return nil
}

func (c *diskCache) remove(key string) {
	if !c.enabled() {
		return
	}
	mu := diskCacheDirLock(c.dir)
	mu.Lock()
	defer mu.Unlock()

	dst, ok := c.safePath(key)
	if !ok {
		return
	}
	info, err := os.Lstat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	_ = os.Remove(dst)
}

type diskCacheFile struct {
	name    string
	size    int64
	modTime time.Time
}

func (c *diskCache) pruneLocked(keepName string, now time.Time) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	var total int64
	files := make([]diskCacheFile, 0, len(entries))
	for _, de := range entries {
		if !de.Type().IsRegular() {
			continue
		}
		name := de.Name()
		if !strings.HasSuffix(name, diskCacheExt) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(name, ".tmp-") {
			if now.Sub(info.ModTime()) > diskCacheStaleTmp {
				_ = os.Remove(filepath.Join(c.dir, name))
			}
			continue
		}
		size := info.Size()
		total += size
		files = append(files, diskCacheFile{
			name:    name,
			size:    size,
			modTime: info.ModTime(),
		})
	}
	if total <= c.maxTotalBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.Before(files[j].modTime)
		}
		return files[i].name < files[j].name
	})
	for _, f := range files {
		if total <= c.maxTotalBytes {
			break
		}
		if f.name == keepName {
			continue
		}
		if err := os.Remove(filepath.Join(c.dir, f.name)); err == nil || os.IsNotExist(err) {
			total -= f.size
		}
	}
}

func isSafeNamespace(ns string) bool {
	if len(ns) == 0 || len(ns) > 32 {
		return false
	}
	for i := 0; i < len(ns); i++ {
		ch := ns[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '_' && ch != '-' {
			return false
		}
	}
	return true
}

func isSafeDiskKey(key string) bool {
	if len(key) == 0 || len(key) > 128 {
		return false
	}
	for i := 0; i < len(key); i++ {
		ch := key[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

func avatarDiskKey(hash string) (string, bool) {
	if len(hash) != 32 {
		return "", false
	}
	lower := strings.ToLower(hash)
	if !isSafeDiskKey(lower) {
		return "", false
	}
	return lower, true
}

func iconDiskKey(serverUID string, iconID uint32) (string, bool) {
	if serverUID == "" || iconID == 0 {
		return "", false
	}
	sum := sha256.Sum256([]byte(serverUID + "\x00" + strconv.FormatUint(uint64(iconID), 10)))
	return hex.EncodeToString(sum[:]), true
}

func bbcodeDiskKey(safeURL string) (string, bool) {
	if safeURL == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(safeURL))
	return hex.EncodeToString(sum[:]), true
}

func decodeCachedPNG(data []byte, maxDim int) (*ui.Bitmap, bool) {
	if len(data) == 0 || maxDim <= 0 {
		return nil, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" {
		return nil, false
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxDim || cfg.Height > maxDim {
		return nil, false
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil || bmp == nil {
		return nil, false
	}
	return bmp, true
}

func (s *AppStore) cacheConfigDir() string {
	if s == nil || s.App == nil {
		return ""
	}
	return s.App.ConfigDir()
}
