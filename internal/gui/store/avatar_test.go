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
	st.markSessionDisconnected(resp.SessionID)
	if sess.avatars != nil || st.ProfileModal.Open {
		t.Fatal("retained avatar state after disconnect")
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
