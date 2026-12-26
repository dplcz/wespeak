package store

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestAvatarChooseConfirmAndDownload(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{Address: srv.Addr(), Nickname: "Avatar", Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	st := NewAppStore(app)
	defer st.Shutdown()
	st.ActiveSessionID = resp.SessionID
	sess := st.SessionByID(resp.SessionID)
	sess.State = service.ConnectionStateConnected
	snapshot := func() {
		snap, err := app.Channel.GetTree(t.Context(), service.GetChannelTreeReq{SessionID: resp.SessionID})
		if err != nil {
			t.Fatal(err)
		}
		sess.ApplySnapshot(snap)
	}
	snapshot()
	me, ok := st.OwnClient()
	if !ok || me.UID == "" {
		t.Fatal("no own identity")
	}
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "avatar.png")
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 8)
	st.Dispatch = func(fn func()) { updates <- fn }
	next := func() {
		t.Helper()
		select {
		case fn := <-updates:
			fn()
		case <-time.After(18 * time.Second):
			t.Fatal("avatar operation timed out")
		}
	}
	st.OpenFileDialog = func(string, []string) (string, error) { return path, nil }
	st.OpenProfileModal()
	st.ChooseAvatar()
	st.OpenProfileModal()
	next()
	d := st.ProfileModal.Avatar
	if d.Pending() {
		t.Fatal("stale dialog picked up a photo")
	}
	st.ChooseAvatar()
	next()
	if d.Preview == nil || d.Error != "" || st.AvatarUploading() {
		t.Fatalf("preview: %s", d.Error)
	}
	if _, err := app.Connection.UploadAvatar(t.Context(), service.UploadAvatarReq{SessionID: resp.SessionID, UID: "different", PNG: d.data}); service.CodeOf(err) != service.ErrCodeSessionMismatch {
		t.Fatalf("unexpected identity accepted: %v", err)
	}
	snapshot()
	if sess.ClientsByID[me.ID].AvatarHash != "" {
		t.Fatal("selection uploaded without confirmation")
	}
	st.UploadAvatar()
	st.UploadAvatar()
	if !st.AvatarUploading() {
		t.Fatal("missing upload guard")
	}
	next()
	if d.Error != "" || d.Pending() || st.AvatarUploading() {
		t.Fatalf("upload failed: %s", d.Error)
	}
	if st.ClientAvatar(me.ID, me.UID) == nil {
		t.Fatal("missing immediate preview after upload")
	}
	snapshot()
	hash := sess.ClientsByID[me.ID].AvatarHash
	if len(hash) != 32 {
		t.Fatalf("missing avatar hash after server snapshot: %q", hash)
	}
	sess.clearAvatars()
	if st.ClientAvatar(me.ID, "different") != nil || sess.avatars != nil {
		t.Fatal("lookup used a recycled client id")
	}
	for range 4 {
		if st.ClientAvatar(me.ID, me.UID) != nil {
			t.Fatal("download should be asynchronous")
		}
	}
	if len(sess.avatars.loading) != 1 {
		t.Fatal("duplicate downloads")
	}
	next()
	if st.ClientAvatar(me.ID, me.UID) == nil {
		t.Fatal("no avatar after download")
	}
	cl := sess.ClientsByID[me.ID]
	cl.AvatarHash = strings.Repeat("1", 32)
	sess.ClientsByID[me.ID] = cl
	if st.ClientAvatar(me.ID, me.UID) != nil {
		t.Fatal("stale avatar displayed after revision change")
	}
	next()
	if st.ClientAvatar(me.ID, me.UID) != nil || len(sess.avatars.loading) != 0 {
		t.Fatal("retrying a failed lookup every frame")
	}
	// Disconnect keeps already-loaded avatar bitmaps visible while canceling transfers
	// and dropping failed backoff entries.
	st.markSessionDisconnected(resp.SessionID)
	if st.ProfileModal.Open {
		t.Fatal("retained profile modal after disconnect")
	}
	if sess.avatars == nil || len(sess.avatars.loading) != 0 {
		t.Fatal("expected avatar cache retained with zero in-flight transfers after disconnect")
	}
	if _, hasFailed := sess.avatars.entries[avatarKey{me.UID, strings.Repeat("1", 32)}]; hasFailed {
		t.Fatal("expected failed backoff entry pruned on disconnect")
	}
	cl.AvatarHash = hash
	sess.ClientsByID[me.ID] = cl
	if st.ClientAvatar(me.ID, me.UID) == nil {
		t.Fatal("loaded avatar disappeared after manual disconnect")
	}
	// Uncached avatars must not trigger network requests while disconnected.
	cl.AvatarHash = strings.Repeat("2", 32)
	sess.ClientsByID[me.ID] = cl
	if st.ClientAvatar(me.ID, me.UID) != nil || len(sess.avatars.loading) != 0 {
		t.Fatal("started avatar download while disconnected")
	}
	// Closing the tab releases all avatar bitmaps and cancels transfers.
	st.markSessionClosed(resp.SessionID)
	if sess.avatars != nil {
		t.Fatal("retained avatar cache after tab close")
	}
}

func TestAvatarCacheEvictsOldEntries(t *testing.T) {
	sess := NewSessionState()
	cache := sess.avatarCache()
	for i := range avatarCacheLimit + 5 {
		cache.put(avatarKey{uid: string(rune('a' + i))}, nil)
	}
	if len(cache.entries) != avatarCacheLimit {
		t.Fatalf("cache grew to %d entries", len(cache.entries))
	}
	sess.clearAvatars()
	if cache.ctx.Err() == nil {
		t.Fatal("outstanding transfers were not canceled")
	}
}

func TestAvatarDiskCachePersistenceCorruptAndBackoff(t *testing.T) {
	configDir := t.TempDir()
	newStore := func(t *testing.T, srv *ts3mock.Server) (*AppStore, *SessionState, service.ClientDTO, chan func()) {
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
		resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
			Address: srv.Addr(), Nickname: "AvatarDisk", Ephemeral: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		st := NewAppStore(app)
		t.Cleanup(st.Shutdown)
		st.ActiveSessionID = resp.SessionID
		sess := st.SessionByID(resp.SessionID)
		sess.State = service.ConnectionStateConnected
		snap, err := app.Channel.GetTree(t.Context(), service.GetChannelTreeReq{SessionID: resp.SessionID})
		if err != nil {
			t.Fatal(err)
		}
		sess.ApplySnapshot(snap)
		me, ok := st.OwnClient()
		if !ok || me.UID == "" {
			t.Fatal("no own identity")
		}
		updates := make(chan func(), 8)
		st.Dispatch = func(fn func()) { updates <- fn }
		return st, sess, me, updates
	}
	next := func(t *testing.T, ch chan func()) {
		t.Helper()
		select {
		case fn := <-ch:
			fn()
		case <-time.After(18 * time.Second):
			t.Fatal("avatar disk cache operation timed out")
		}
	}

	// 1. Upload avatar on srv1 -> persisted under <configDir>/cache/avatars/<hash>.png.
	srv1 := ts3mock.Start(t)
	defer srv1.Close()
	st1, sess1, me1, ch1 := newStore(t, srv1)

	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	srcPath := filepath.Join(t.TempDir(), "avatar.png")
	if err := os.WriteFile(srcPath, file.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	st1.OpenFileDialog = func(string, []string) (string, error) { return srcPath, nil }
	st1.OpenProfileModal()
	st1.ChooseAvatar()
	next(t, ch1)
	st1.UploadAvatar()
	next(t, ch1)
	hash := sess1.ClientsByID[me1.ID].AvatarHash
	diskKey, ok := avatarDiskKey(hash)
	if !ok {
		t.Fatalf("expected 32-hex avatar hash, got %q", hash)
	}
	diskPath := filepath.Join(configDir, "cache", avatarCacheNamespace, diskKey+diskCacheExt)
	if info, err := os.Stat(diskPath); err != nil || info.Size() == 0 {
		t.Fatalf("expected avatar persisted at %s, err=%v", diskPath, err)
	}

	// 2. Fresh AppStore on srv2 (no avatar uploaded on srv2) loads bitmap from disk.
	srv2 := ts3mock.Start(t)
	defer srv2.Close()
	st2, sess2, me2, ch2 := newStore(t, srv2)
	cl2 := sess2.ClientsByID[me2.ID]
	cl2.AvatarHash = hash
	sess2.ClientsByID[me2.ID] = cl2
	if st2.ClientAvatar(me2.ID, me2.UID) != nil {
		t.Fatal("disk cache load should remain asynchronous")
	}
	next(t, ch2)
	if st2.ClientAvatar(me2.ID, me2.UID) == nil {
		t.Fatal("expected avatar loaded from persistent disk cache without server upload")
	}

	// 3. Corrupt cached file on srv1 is deleted and re-fetched cleanly from server.
	if err := os.WriteFile(diskPath, []byte("not-a-png"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess1.clearAvatars()
	_ = st1.ClientAvatar(me1.ID, me1.UID)
	next(t, ch1)
	if st1.ClientAvatar(me1.ID, me1.UID) == nil {
		t.Fatal("expected corrupt avatar cache file to recover via server download")
	}
	repaired, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeCachedPNG(repaired, avatarCachedMaxDim); !ok {
		t.Fatal("expected repaired avatar file to be a valid PNG")
	}

	// 4. Corrupt file for missing hash is deleted and enters failure backoff.
	missingHash := strings.Repeat("2", 32)
	missingPath := filepath.Join(configDir, "cache", avatarCacheNamespace, missingHash+diskCacheExt)
	if err := os.WriteFile(missingPath, []byte("corrupt-missing"), 0o600); err != nil {
		t.Fatal(err)
	}
	cl1 := sess1.ClientsByID[me1.ID]
	cl1.AvatarHash = missingHash
	sess1.ClientsByID[me1.ID] = cl1
	_ = st1.ClientAvatar(me1.ID, me1.UID)
	next(t, ch1)
	if _, err := os.Stat(missingPath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt missing avatar file removed, err=%v", err)
	}
	if st1.ClientAvatar(me1.ID, me1.UID) != nil || len(sess1.avatars.loading) != 0 {
		t.Fatal("expected failure backoff after corrupt missing avatar")
	}
}
