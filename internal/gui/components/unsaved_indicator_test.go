package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestUnsavedPulseAlphaAndBorder(t *testing.T) {
	base := time.Unix(1000, 0)
	minSeen, maxSeen := float32(2), float32(-1)
	for step := 0; step < 36; step++ {
		a := UnsavedPulseAlpha(base.Add(time.Duration(step) * 50 * time.Millisecond))
		if a < 0.54 || a > 1.01 {
			t.Fatalf("alpha out of range [0.55,1.0]: %v", a)
		}
		if a < minSeen {
			minSeen = a
		}
		if a > maxSeen {
			maxSeen = a
		}
	}
	if maxSeen-minSeen < 0.35 {
		t.Fatalf("expected visible pulse oscillation, got min=%v max=%v", minSeen, maxSeen)
	}
	p := theme.ForDark(true)
	if got := UnsavedBorderColor(p, false, base); got != p.Border {
		t.Fatalf("clean border color = %v, want %v", got, p.Border)
	}
	if got := UnsavedBorderColor(p, true, base); got == p.Border {
		t.Fatal("dirty border color should differ from clean border color")
	}
}

func TestUnsavedStatusPillLifecycle(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	dirty := ui.NewSignal(false)
	formKey := "test-pill"

	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		ui.Row().Children(func() {
			ui.Dynamic(func() {
				st.Revision.Get()
				UnsavedStatusPill(st, formKey, dirty.Get())
			})
		})
	}, 320, 100)
	defer view.Close()

	view.Frame()
	if view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("clean state should show no pill, texts=%v", view.Texts())
	}

	// Dirty state shows amber pulsing pill.
	dirty.Set(true)
	view.Frame()
	if !view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("dirty state mismatch, texts=%v", view.Texts())
	}

	// Saving clears dirty and shows green saved confirmation pill.
	dirty.Set(false)
	st.MarkFormSaved(formKey)
	st.Bump()
	view.Frame()
	if view.HasText("未保存修改") || !view.HasText("已保存") {
		t.Fatalf("saved state mismatch, texts=%v", view.Texts())
	}

	// After SavedNoticeDuration expires, confirmation clears automatically.
	view.Advance(SavedNoticeDuration + 100*time.Millisecond)
	view.Frame()
	if view.HasText("已保存") || view.HasText("未保存修改") {
		t.Fatalf("expired saved state should be empty, texts=%v", view.Texts())
	}

	// New edit immediately switches to unsaved pill even if a save just occurred.
	st.MarkFormSaved(formKey)
	st.Bump()
	view.Frame()
	if !view.HasText("已保存") {
		t.Fatalf("expected 已保存 pill, texts=%v", view.Texts())
	}
	dirty.Set(true)
	view.Frame()
	if !view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("editing right after save should replace 已保存 with 未保存修改, texts=%v", view.Texts())
	}
	// Reverting manually after editing must NOT resurrect the old 已保存 pill.
	dirty.Set(false)
	view.Frame()
	if view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("reverting after edit should return clean without resurrecting 已保存, texts=%v", view.Texts())
	}
	assertCleanReactiveTest(t, view)
}

func newConnectedUnsavedTestStore(t *testing.T) (*ts3mock.Server, *store.AppStore, chan func()) {
	t.Helper()
	srv := ts3mock.Start(t)
	t.Cleanup(srv.Close)
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		DisableCapture:         true,
		DisablePlayback:        true,
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	conn, err := app.Connection.Connect(t.Context(), service.ConnectReq{
		Address: srv.Addr(), Nickname: "Editor", Ephemeral: true, NoAudio: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewAppStore(app)
	t.Cleanup(st.Shutdown)
	st.ActiveSessionID = conn.SessionID
	sess := st.SessionByID(conn.SessionID)
	sess.State = service.ConnectionStateConnected
	sess.OwnClientID = conn.OwnClientID
	snap, err := app.Channel.GetTree(t.Context(), service.GetChannelTreeReq{SessionID: conn.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	sess.ApplySnapshot(snap)
	posted := make(chan func(), 16)
	st.Dispatch = func(fn func()) { posted <- fn }
	return srv, st, posted
}

func drainNext(t *testing.T, posted chan func()) {
	t.Helper()
	select {
	case fn := <-posted:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async UI dispatch")
	}
}

func TestServerEditModalUnsavedAndStayOpen(t *testing.T) {
	srv, st, posted := newConnectedUnsavedTestStore(t)
	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		serverEditModal(st)
	}, 900, 700)
	defer view.Close()

	st.OpenServerEditModal()
	st.Bump()
	drainNext(t, posted) // initial GetServerInfo refresh
	view.Frame()
	if view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("expected clean server modal on open, texts=%v", view.Texts())
	}

	origName := st.ServerEditModal.Name
	st.ServerEditModal.Name = "Edited Server"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") || !st.ServerEditModal.Dirty {
		t.Fatalf("expected unsaved indicator after edit, texts=%v", view.Texts())
	}

	// Reverting back to saved snapshot clears dirty automatically.
	st.ServerEditModal.Name = origName
	st.Bump()
	view.Frame()
	if view.HasText("未保存修改") || st.ServerEditModal.Dirty {
		t.Fatalf("expected reverting field to clear dirty, texts=%v", view.Texts())
	}

	// Error during save keeps modal open, dirty state, and user edits intact.
	st.ServerEditModal.Name = "Rejected Server"
	st.Bump()
	view.Frame()
	srv.InjectPermissionDenied("serveredit")
	if err := view.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	view.Frame()
	if !st.ServerEditModal.Open || !st.ServerEditModal.Dirty || st.ServerEditModal.Name != "Rejected Server" {
		t.Fatalf("error should preserve modal, dirty, and edits: %+v", st.ServerEditModal)
	}
	if !view.HasText("未保存修改") || view.HasText("已保存") || st.ServerEditModal.Error == "" {
		t.Fatalf("expected error + unsaved indicator, texts=%v", view.Texts())
	}

	// Successful save clears dirty, shows 已保存, and keeps modal open.
	srv.InjectPermissionDenied("")
	if err := view.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	view.Frame()
	if !st.ServerEditModal.Open || st.ServerEditModal.Dirty || st.ServerEditModal.Error != "" {
		t.Fatalf("expected open clean modal after save: %+v", st.ServerEditModal)
	}
	if view.HasText("未保存修改") || !view.HasText("已保存") {
		t.Fatalf("expected 已保存 pill after save, texts=%v", view.Texts())
	}

	// Explicit cancel closes modal and clears saved marker.
	if err := view.Click("取消"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if st.ServerEditModal.Open {
		t.Fatal("expected cancel to close server edit modal")
	}
	assertCleanReactiveTest(t, view)
}

func TestChannelEditorModalUnsavedAndStayOpen(t *testing.T) {
	srv, st, posted := newConnectedUnsavedTestStore(t)
	ch := st.Session().ChannelsByID[1]
	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		channelEditorModal(st)
	}, 900, 700)
	defer view.Close()

	st.OpenEditChannelModal(ch)
	st.Bump()
	view.Frame()
	if view.HasText("未保存修改") {
		t.Fatalf("expected clean channel modal on open, texts=%v", view.Texts())
	}

	st.ChannelEditorModal.Name = "Updated Lobby"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") {
		t.Fatalf("expected unsaved indicator after channel edit, texts=%v", view.Texts())
	}

	// Failed save keeps modal open, dirty state, and edits.
	srv.InjectPermissionDenied("channeledit")
	if err := view.Click("保存修改"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	view.Frame()
	if !st.ChannelEditorModal.Open || !st.ChannelEditorModal.HasUnsavedChanges() || st.ChannelEditorModal.Name != "Updated Lobby" {
		t.Fatalf("failed save should preserve modal/dirty/edits: %+v", st.ChannelEditorModal)
	}
	if !view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("expected unsaved pill after failure, texts=%v", view.Texts())
	}

	// Successful save clears dirty, shows 已保存, and keeps modal open.
	srv.InjectPermissionDenied("")
	if err := view.Click("保存修改"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	view.Frame()
	if !st.ChannelEditorModal.Open || st.ChannelEditorModal.HasUnsavedChanges() || st.ChannelEditorModal.Error != "" {
		t.Fatalf("expected open clean channel modal after save: %+v", st.ChannelEditorModal)
	}
	if view.HasText("未保存修改") || !view.HasText("已保存") {
		t.Fatalf("expected 已保存 pill after save, texts=%v", view.Texts())
	}

	// Regression: edits made while EditChannel is in flight must stay dirty after save returns.
	var nonDefault service.ChannelDTO
	for _, item := range st.Session().OrderedChannels() {
		if !item.IsDefault {
			nonDefault = item
			break
		}
	}
	if nonDefault.ID == 0 {
		t.Fatal("expected a non-default channel in mock server")
	}
	st.OpenEditChannelModal(nonDefault)
	st.ChannelEditorModal.Name = "First In-Flight"
	st.ChannelEditorModal.Password = "newpw"
	st.Bump()
	view.Frame()
	if err := view.Click("保存修改"); err != nil {
		t.Fatal(err)
	}
	// Simulate user continuing to edit before the async dispatch lands.
	st.ChannelEditorModal.Name = "Second Unsaved"
	st.ChannelEditorModal.ClearPassword = true
	st.Bump()
	deadline := time.After(3 * time.Second)
	for st.ChannelEditorModal.Submitting {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for in-flight EditChannel dispatch")
		}
	}
	view.Frame()
	if !st.ChannelEditorModal.Open || !st.ChannelEditorModal.HasUnsavedChanges() {
		t.Fatalf("in-flight edit should stay dirty after save completes: %+v", st.ChannelEditorModal)
	}
	if st.ChannelEditorModal.Name != "Second Unsaved" || !st.ChannelEditorModal.ClearPassword || !st.ChannelEditorModal.HasPassword || st.ChannelEditorModal.Password != "" {
		t.Fatalf("in-flight edits or password flags corrupted: %+v", st.ChannelEditorModal)
	}
	if !view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("expected 未保存修改 (not 已保存) when in-flight edits exist, texts=%v", view.Texts())
	}
	assertCleanReactiveTest(t, view)
}

func TestBookmarkModalUnsavedCreateToEditAndStayOpen(t *testing.T) {
	_, st, posted := newConnectedUnsavedTestStore(t)
	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		bookmarkModal(st)
	}, 900, 700)
	defer view.Close()

	st.OpenNewBookmarkModal()
	st.Bump()
	view.Frame()
	if view.HasText("未保存修改") {
		t.Fatalf("expected clean new bookmark modal on open, texts=%v", view.Texts())
	}

	// Missing address keeps modal open with error & dirty preserved.
	st.BookmarkModal.Name = "My Voice"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") {
		t.Fatalf("expected unsaved indicator after bookmark name edit, texts=%v", view.Texts())
	}
	if err := view.Click("保存书签"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !st.BookmarkModal.Open || st.BookmarkModal.Error == "" || !view.HasText("未保存修改") {
		t.Fatalf("validation error should keep modal open & dirty: %+v texts=%v", st.BookmarkModal, view.Texts())
	}

	// Create succeeds -> stays open, transitions to edit mode, clears secret inputs, shows 已保存.
	st.BookmarkModal.Address = "voice.example.com:9987"
	st.BookmarkModal.ServerPassword = "secret"
	st.Bump()
	view.Frame()
	if err := view.Click("保存书签"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted) // SubmitBookmarkModal dispatch
	drainNext(t, posted) // RefreshBookmarks dispatch
	view.Frame()
	if !st.BookmarkModal.Open || st.BookmarkModal.EditingID == "" {
		t.Fatalf("expected bookmark modal open in edit mode after create: %+v", st.BookmarkModal)
	}
	if st.BookmarkModal.ServerPassword != "" || !st.BookmarkModal.HasServerPassword {
		t.Fatalf("expected raw secret cleared and HasServerPassword set: %+v", st.BookmarkModal)
	}
	if view.HasText("未保存修改") || !view.HasText("已保存") || !view.HasText("编辑书签") {
		t.Fatalf("expected clean saved state in edit mode, texts=%v", view.Texts())
	}
	createdID := st.BookmarkModal.EditingID

	// Subsequent save updates existing bookmark (no duplicate) and stays open.
	st.BookmarkModal.Notes = "Team channel"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") {
		t.Fatalf("expected unsaved indicator on follow-up edit, texts=%v", view.Texts())
	}
	if err := view.Click("保存书签"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	drainNext(t, posted)
	view.Frame()
	if st.BookmarkModal.EditingID != createdID || !st.BookmarkModal.Open || view.HasText("未保存修改") || !view.HasText("已保存") {
		t.Fatalf("unexpected bookmark state after update: %+v texts=%v", st.BookmarkModal, view.Texts())
	}
	if len(st.Bookmarks) != 1 {
		t.Fatalf("expected 1 bookmark (updated in place), got %d", len(st.Bookmarks))
	}
	assertCleanReactiveTest(t, view)
}

func TestProfileModalUnsavedAndStayOpen(t *testing.T) {
	srv, st, posted := newConnectedUnsavedTestStore(t)
	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		profileModal(st)
	}, 900, 700)
	defer view.Close()

	st.OpenProfileModal()
	st.Bump()
	view.Frame()
	if view.HasText("未保存修改") {
		t.Fatalf("expected clean profile modal on open, texts=%v", view.Texts())
	}

	st.ProfileModal.Nickname = "RenamedUser"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") {
		t.Fatalf("expected unsaved indicator after nickname edit, texts=%v", view.Texts())
	}

	// Failed save keeps modal open, dirty, and edits.
	srv.InjectPermissionDenied("clientupdate")
	st.ProfileModal.Description = "bio"
	st.Bump()
	view.Frame()
	if err := view.Click("保存"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	view.Frame()
	if !st.ProfileModal.Open || st.ProfileModal.Error == "" || st.ProfileModal.Description != "bio" || !view.HasText("未保存修改") {
		t.Fatalf("profile failure should keep modal open & dirty: %+v texts=%v", st.ProfileModal, view.Texts())
	}

	// Successful save clears dirty, shows 已保存, and keeps modal open.
	srv.InjectPermissionDenied("")
	if err := view.Click("保存"); err != nil {
		t.Fatal(err)
	}
	drainNext(t, posted)
	view.Frame()
	if !st.ProfileModal.Open || st.ProfileModal.Error != "" || view.HasText("未保存修改") || !view.HasText("已保存") {
		t.Fatalf("expected open clean saved profile modal: %+v texts=%v", st.ProfileModal, view.Texts())
	}
	assertCleanReactiveTest(t, view)
}
