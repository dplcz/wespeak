package store

import (
	"strings"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestBookmarkStarMultipleProfiles(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{
		ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	st := NewAppStore(app)
	defer st.Shutdown()
	for _, ch := range []string{"A", "B"} {
		bm, err := app.Bookmark.Create(t.Context(), service.CreateBookmarkReq{
			Name: "Team " + ch, Host: "voice.example.com", DefaultChannel: ch,
		})
		if err != nil {
			t.Fatal(err)
		}
		st.Bookmarks = append(st.Bookmarks, bm)
	}
	a, b := st.Bookmarks[0], st.Bookmarks[1]
	st.ActiveSessionID = "test"
	sess := st.SessionByID(st.ActiveSessionID)
	sess.Address = "voice.example.com:9987"
	sess.State = service.ConnectionStateConnected
	sess.BookmarkID, sess.BookmarkName = b.ID, b.Name
	sess.ConnectReq = &service.ConnectReq{BookmarkIDOrName: b.ID}
	dispatch := make(chan func(), 2)
	st.Dispatch = func(f func()) { dispatch <- f }
	step := func() {
		t.Helper()
		select {
		case f := <-dispatch:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("missing bookmark callback")
		}
	}
	if st.IsBookmarkCurrent(a) || !st.IsBookmarkCurrent(b) {
		t.Error("only the selected profile should be marked connected")
	}
	st.ToggleCurrentServerBookmark()
	step()
	step() // RefreshBookmarks
	list, err := app.Bookmark.List(t.Context(), service.ListBookmarksReq{})
	if err != nil || len(list.Bookmarks) != 1 || list.Bookmarks[0].ID != a.ID {
		t.Fatalf("only Team B should have been deleted, got %+v, err %v", list.Bookmarks, err)
	}
	if len(st.Bookmarks) != 1 || st.Bookmarks[0].ID != a.ID || !st.IsCurrentServerBookmarked() {
		t.Fatalf("remaining profile missing from GUI: %+v", st.Bookmarks)
	}
	if sess.BookmarkID != "" || sess.BookmarkName != "" || sess.ConnectReq.BookmarkIDOrName != "" || sess.ConnectReq.Address != sess.Address {
		t.Fatal("reconnect still references deleted bookmark")
	}

	// A delayed second click must never resolve the removed ID as a name.
	other, err := app.Bookmark.Create(t.Context(), service.CreateBookmarkReq{Name: b.ID, Host: "other.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	st.DeleteBookmark(b.ID)
	step()
	step()
	if _, err := app.Bookmark.Get(t.Context(), service.GetBookmarkReq{IDOrName: other.ID}); err != nil {
		t.Fatalf("stale deletion removed another bookmark: %v", err)
	}
}

func TestBookmarkStarAmbiguousQuickConnect(t *testing.T) {
	st := &AppStore{Sessions: make(map[string]*SessionState)}
	st.ActiveSessionID = "test"
	sess := st.SessionByID(st.ActiveSessionID)
	sess.State = service.ConnectionStateConnected
	sess.Address = "voice.example.com:9987"
	st.Bookmarks = []service.BookmarkDTO{
		{ID: "A", Host: "voice.example.com", DefaultChannel: "A"},
		{ID: "B", Host: "VOICE.example.com.", DefaultChannel: "B"},
	}
	st.SaveCurrentServerAsBookmark()
	if sess.BookmarkID != "" || !st.IsCurrentServerBookmarked() {
		t.Fatal("quick connect should recognize the server without choosing an arbitrary profile")
	}
	st.ToggleCurrentServerBookmark()
	if len(st.Bookmarks) != 2 || len(st.PendingToasts) < 2 || !strings.Contains(st.PendingToasts[1].Title, "服务器书签") {
		t.Fatalf("expected direction to the bookmarks page, got %+v", st.PendingToasts)
	}
}

func TestBookmarkServerUIDAcrossRestart(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	dir := t.TempDir()
	openApp := func() *service.App {
		t.Helper()
		app, err := service.NewApp(service.AppOptions{
			ConfigDir: dir, DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}

	app := openApp()
	defer app.Close()
	ctx := t.Context()
	legacy, err := app.Bookmark.Create(ctx, service.CreateBookmarkReq{Name: "Legacy", Host: srv.Addr()})
	if err != nil || legacy.ServerUID != "" {
		t.Fatalf("creating bookmark without handshake: %+v, %v", legacy, err)
	}
	resp, err := app.Connection.Connect(ctx, service.ConnectReq{BookmarkIDOrName: legacy.ID, NoAudio: true})
	if err != nil || resp.Server.UID == "" {
		t.Fatalf("missing handshake UID: %q, %v", resp.Server.UID, err)
	}
	saved, err := app.Bookmark.SaveCurrentSession(ctx, service.SaveCurrentSessionBookmarkReq{
		Name: "Saved", SessionID: resp.SessionID,
	})
	if err != nil || saved.ServerUID != resp.Server.UID {
		t.Fatalf("saving current server: %+v, %v", saved, err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openApp()
	defer reopened.Close()
	st := NewAppStore(reopened)
	defer st.Shutdown()
	st.ActiveSessionID = "restarted"
	sess := st.SessionByID(st.ActiveSessionID)
	sess.Address = "voice.example.invalid:9987"
	sess.State = service.ConnectionStateConnected
	sess.Server = resp.Server
	for _, id := range []string{legacy.ID, saved.ID} {
		bm, err := reopened.Bookmark.Get(ctx, service.GetBookmarkReq{IDOrName: id})
		if err != nil || bm.ServerUID != resp.Server.UID {
			t.Fatalf("persisted UID not found for %q: %+v, %v", id, bm, err)
		}
		st.Bookmarks = []service.BookmarkDTO{bm}
		if !st.IsCurrentServerBookmarked() || !st.IsBookmarkCurrent(bm) {
			t.Fatal("server UID should match an alias even after restarting")
		}
	}
	sess.Address, sess.BookmarkID = saved.Address, saved.ID
	sess.Server.UID = "different"
	if st.IsCurrentServerBookmarked() {
		t.Fatal("same address and ID must not override a mismatched server UID")
	}
	host := "other.example.invalid"
	edited, err := reopened.Bookmark.Update(ctx, service.UpdateBookmarkReq{IDOrName: saved.ID, Host: &host})
	if err != nil || edited.ServerUID != "" || st.bookmarkMatchesSession(sess, edited) {
		t.Fatalf("bookmark retained a stale link after changing host: %+v, %v", edited, err)
	}
}
