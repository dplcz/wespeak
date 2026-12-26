package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestDiskCacheKeyValidationAndPathSafety(t *testing.T) {
	for _, badNS := range []string{"", "../x", "a/b", `a\b`, "Avatars", "a.b", strings.Repeat("a", 33)} {
		if isSafeNamespace(badNS) {
			t.Fatalf("expected namespace %q to be rejected", badNS)
		}
		if dc := newDiskCache(t.TempDir(), badNS, 1024, 512); dc.enabled() {
			t.Fatalf("expected disk cache with namespace %q to be disabled", badNS)
		}
	}

	for _, badKey := range []string{"", "../secret", "a/b", `a\b`, "abc.png", "CON", "ABCDEF", "g123", strings.Repeat("a", 129)} {
		if isSafeDiskKey(badKey) {
			t.Fatalf("expected key %q to be rejected", badKey)
		}
	}

	upper := strings.Repeat("A1", 16)
	got, ok := avatarDiskKey(upper)
	if !ok || got != strings.ToLower(upper) {
		t.Fatalf("expected normalized 32-hex avatar key, got (%q, %v)", got, ok)
	}
	for _, badAvatar := range []string{"", "short", strings.Repeat("z", 32), strings.Repeat("a", 31), "../" + strings.Repeat("a", 29)} {
		if _, ok := avatarDiskKey(badAvatar); ok {
			t.Fatalf("expected avatar key %q to be rejected", badAvatar)
		}
	}

	if _, ok := iconDiskKey("", 1234); ok {
		t.Fatal("expected empty serverUID icon key to be rejected")
	}
	if _, ok := iconDiskKey("srv/+=:", 0); ok {
		t.Fatal("expected zero iconID icon key to be rejected")
	}
	k1, ok := iconDiskKey("srvA/+=:", 1234)
	if !ok || len(k1) != 64 || !isSafeDiskKey(k1) {
		t.Fatalf("unexpected icon key: (%q, %v)", k1, ok)
	}
	k2, _ := iconDiskKey("srvB/+=:", 1234)
	k3, _ := iconDiskKey("srvA/+=:", 1235)
	if k1 == k2 || k1 == k3 {
		t.Fatal("expected distinct icon disk keys across serverUID and iconID")
	}

	if _, ok := bbcodeDiskKey(""); ok {
		t.Fatal("expected empty URL bbcode key to be rejected")
	}
	urlKey, ok := bbcodeDiskKey("https://cdn.example.com/pic.png")
	sum := sha256.Sum256([]byte("https://cdn.example.com/pic.png"))
	if !ok || urlKey != hex.EncodeToString(sum[:]) {
		t.Fatalf("expected SHA-256 hex key, got (%q, %v)", urlKey, ok)
	}

	dir := t.TempDir()
	dc := newDiskCache(dir, "avatars", 4096, 1024)
	if err := dc.put("../escape", []byte("bad")); err == nil {
		t.Fatal("expected traversal key write to fail")
	}
	if _, ok := dc.get("../escape"); ok {
		t.Fatal("expected traversal key read to miss")
	}
	dc.remove("../escape")
	if _, err := os.Stat(filepath.Join(dir, "cache", "escape.png")); !os.IsNotExist(err) {
		t.Fatalf("expected no traversal file created, stat err=%v", err)
	}

	// Non-regular target (directory) must not be read, overwritten, or deleted.
	badKey := strings.Repeat("d", 32)
	targetDir := filepath.Join(dc.dir, badKey+diskCacheExt)
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := dc.get(badKey); ok {
		t.Fatal("expected directory target read to miss")
	}
	if err := dc.put(badKey, []byte("data")); err == nil {
		t.Fatal("expected directory target write to fail")
	}
	dc.remove(badKey)
	if info, err := os.Stat(targetDir); err != nil || !info.IsDir() {
		t.Fatalf("expected directory target to remain untouched, err=%v", err)
	}
}

func TestDiskCacheEmptyConfigDirFallback(t *testing.T) {
	for _, dir := range []string{"", "   "} {
		dc := newDiskCache(dir, "avatars", 1024, 512)
		if dc.enabled() {
			t.Fatalf("expected disabled cache for configDir %q", dir)
		}
		key := strings.Repeat("a", 32)
		if err := dc.put(key, []byte("abc")); err != nil {
			t.Fatalf("expected nil error on disabled put, got %v", err)
		}
		if _, ok := dc.get(key); ok {
			t.Fatal("expected miss on disabled get")
		}
		dc.remove(key)
	}
	var nilStore *AppStore
	if nilStore.cacheConfigDir() != "" {
		t.Fatal("expected empty configDir for nil AppStore")
	}
	if (&AppStore{}).cacheConfigDir() != "" {
		t.Fatal("expected empty configDir for AppStore with nil App")
	}
}

func TestDiskCachePersistenceLRUEvictionAndLimits(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	advance := func(dc *diskCache) {
		dc.now = func() time.Time {
			now = now.Add(time.Second)
			return now
		}
	}

	// Capacity holds 3 x 100-byte entries (300 bytes max).
	dc1 := newDiskCache(dir, "bbcode", 300, 150)
	advance(dc1)

	kA := strings.Repeat("a", 64)
	kB := strings.Repeat("b", 64)
	kC := strings.Repeat("c", 64)
	kD := strings.Repeat("d", 64)
	kBig := strings.Repeat("e", 64)

	if err := dc1.put(kA, bytes.Repeat([]byte{1}, 100)); err != nil {
		t.Fatal(err)
	}
	if err := dc1.put(kB, bytes.Repeat([]byte{2}, 100)); err != nil {
		t.Fatal(err)
	}
	if err := dc1.put(kC, bytes.Repeat([]byte{3}, 100)); err != nil {
		t.Fatal(err)
	}

	// No temp files left behind after atomic writes.
	entries, err := os.ReadDir(dc1.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range entries {
		if strings.HasPrefix(de.Name(), ".tmp-") {
			t.Fatalf("leftover temp file %q", de.Name())
		}
	}

	// Per-file cap and empty payload are rejected.
	if err := dc1.put(kBig, nil); err == nil {
		t.Fatal("expected empty write to fail")
	}
	if err := dc1.put(kBig, bytes.Repeat([]byte{9}, 151)); err == nil {
		t.Fatal("expected oversized write to fail")
	}

	// Fresh cache instance persists entries and promotes kA on read so kB becomes LRU.
	dc2 := newDiskCache(dir, "bbcode", 300, 150)
	advance(dc2)
	if data, ok := dc2.get(kA); !ok || len(data) != 100 || data[0] != 1 {
		t.Fatalf("expected persisted read hit for kA, ok=%v len=%d", ok, len(data))
	}

	// Put kD -> should evict kB (oldest), retaining kA, kC, kD.
	if err := dc2.put(kD, bytes.Repeat([]byte{4}, 100)); err != nil {
		t.Fatal(err)
	}
	if _, ok := dc2.get(kB); ok {
		t.Fatal("expected LRU entry kB to be evicted")
	}
	for _, kept := range []string{kA, kC, kD} {
		if _, ok := dc2.get(kept); !ok {
			t.Fatalf("expected %s to remain cached", kept)
		}
	}

	// Stale temp file is cleaned during prune; fresh temp file is preserved.
	staleTmp := filepath.Join(dc2.dir, ".tmp-stale.png")
	freshTmp := filepath.Join(dc2.dir, ".tmp-fresh.png")
	if err := os.WriteFile(staleTmp, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(staleTmp, now.Add(-diskCacheStaleTmp-time.Minute), now.Add(-diskCacheStaleTmp-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshTmp, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(freshTmp, now, now); err != nil {
		t.Fatal(err)
	}
	dc2.pruneLocked("", now)
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Fatalf("expected stale temp file removed, err=%v", err)
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Fatalf("expected fresh temp file preserved, err=%v", err)
	}

	// Oversized file placed out-of-band is removed on get.
	if err := os.WriteFile(filepath.Join(dc2.dir, kBig+diskCacheExt), bytes.Repeat([]byte{7}, 151), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := dc2.get(kBig); ok {
		t.Fatal("expected oversized out-of-band file to miss")
	}
	if _, err := os.Stat(filepath.Join(dc2.dir, kBig+diskCacheExt)); !os.IsNotExist(err) {
		t.Fatalf("expected oversized out-of-band file to be removed, err=%v", err)
	}
}

func TestDecodeCachedPNGRejectsCorruptAndOversized(t *testing.T) {
	if _, ok := decodeCachedPNG(nil, 128); ok {
		t.Fatal("expected empty bytes rejected")
	}
	if _, ok := decodeCachedPNG([]byte("not a png"), 128); ok {
		t.Fatal("expected garbage bytes rejected")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	if bmp, ok := decodeCachedPNG(buf.Bytes(), 128); !ok || bmp == nil {
		t.Fatal("expected valid 16x16 PNG accepted")
	}
	if _, ok := decodeCachedPNG(buf.Bytes(), 8); ok {
		t.Fatal("expected PNG exceeding maxDim rejected")
	}
}

func TestIconBitmapDiskCachePersistenceAndRecovery(t *testing.T) {
	configDir := t.TempDir()
	const (
		customID uint32 = 3456789012
		srvUIDA         = "server-uid-A/+=1"
		srvUIDB         = "server-uid-B/+=2"
	)

	makeStore := func(t *testing.T, srv *ts3mock.Server) (*AppStore, *SessionState, *sync.Mutex, func(func() bool)) {
		t.Helper()
		app, err := service.NewApp(service.AppOptions{
			ConfigDir:              configDir,
			DeviceManager:          ts3mock.NewAudioDeviceManager(),
			AllowCustomLicenseRoot: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.Close() })
		st := NewAppStore(app)
		t.Cleanup(st.Shutdown)
		var uiMu sync.Mutex
		st.Dispatch = func(fn func()) {
			uiMu.Lock()
			defer uiMu.Unlock()
			fn()
		}
		autoRec := false
		resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
			Address:       srv.Addr(),
			Nickname:      "IconDisk",
			AutoReconnect: &autoRec,
		})
		if err != nil {
			t.Fatal(err)
		}
		uiMu.Lock()
		st.ActiveSessionID = resp.SessionID
		sess := st.SessionByID(resp.SessionID)
		sess.State = service.ConnectionStateConnected
		uiMu.Unlock()
		wait := func(cond func() bool) {
			t.Helper()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				uiMu.Lock()
				ok := cond()
				uiMu.Unlock()
				if ok {
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Fatal("timed out waiting for icon cache condition")
		}
		return st, sess, &uiMu, wait
	}

	// 1. First store downloads icon from srv1 and persists it to disk keyed by (srvUIDA, customID).
	srv1 := ts3mock.Start(t)
	defer srv1.Close()
	iconImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			iconImg.SetNRGBA(x, y, color.NRGBA{R: 20, G: 200, B: 120, A: 255})
		}
	}
	var iconBuf bytes.Buffer
	if err := png.Encode(&iconBuf, iconImg); err != nil {
		t.Fatal(err)
	}
	srv1.SetIcon(customID, iconBuf.Bytes())

	st1, sess1, uiMu1, wait1 := makeStore(t, srv1)
	uiMu1.Lock()
	sess1.Server.UID = srvUIDA
	if bmp := st1.IconBitmap(customID); bmp != nil {
		uiMu1.Unlock()
		t.Fatal("expected async nil on initial icon fetch")
	}
	uiMu1.Unlock()
	wait1(func() bool { return st1.IconBitmap(customID) != nil })

	diskKeyA, ok := iconDiskKey(srvUIDA, customID)
	if !ok {
		t.Fatal("expected valid icon disk key")
	}
	diskPathA := filepath.Join(configDir, "cache", iconCacheNamespace, diskKeyA+diskCacheExt)
	if info, err := os.Stat(diskPathA); err != nil || info.Size() == 0 {
		t.Fatalf("expected persisted icon file at %s, err=%v", diskPathA, err)
	}

	// 2. Second store connected to a mock server WITHOUT the icon serves from disk for srvUIDA.
	srv2 := ts3mock.Start(t)
	defer srv2.Close()
	st2, sess2, uiMu2, wait2 := makeStore(t, srv2)
	uiMu2.Lock()
	sess2.Server.UID = srvUIDA
	if bmp := st2.IconBitmap(customID); bmp != nil {
		uiMu2.Unlock()
		t.Fatal("expected disk lookup to be asynchronous")
	}
	uiMu2.Unlock()
	wait2(func() bool { return st2.IconBitmap(customID) != nil })

	// 3. Different server UID must NOT reuse srvUIDA's cached icon.
	uiMu2.Lock()
	sess2.clearIcons()
	sess2.Server.UID = srvUIDB
	_ = st2.IconBitmap(customID)
	uiMu2.Unlock()
	wait2(func() bool {
		if sess2.icons == nil {
			return false
		}
		e, found := sess2.icons.entries[customID]
		return found && e.bitmap == nil && time.Now().Before(e.retryAt)
	})

	// 4. Empty Server.UID skips disk cache safely (no hit from disk).
	uiMu2.Lock()
	sess2.clearIcons()
	sess2.Server.UID = ""
	_ = st2.IconBitmap(customID)
	uiMu2.Unlock()
	wait2(func() bool {
		if sess2.icons == nil {
			return false
		}
		e, found := sess2.icons.entries[customID]
		return found && e.bitmap == nil && time.Now().Before(e.retryAt)
	})

	// 5. Corrupt cached icon file is deleted and re-fetched from server.
	if err := os.WriteFile(diskPathA, []byte("corrupt-icon"), 0o600); err != nil {
		t.Fatal(err)
	}
	uiMu1.Lock()
	sess1.clearIcons()
	sess1.Server.UID = srvUIDA
	_ = st1.IconBitmap(customID)
	uiMu1.Unlock()
	wait1(func() bool { return st1.IconBitmap(customID) != nil })
	repaired, err := os.ReadFile(diskPathA)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeCachedPNG(repaired, iconCachedMaxDim); !ok {
		t.Fatal("expected corrupt icon cache file to be replaced with valid PNG")
	}
}
