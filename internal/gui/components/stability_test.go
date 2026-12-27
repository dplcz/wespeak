package components

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newPopulatedTestStore(t *testing.T) (*store.AppStore, *store.SessionState) {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	st := store.NewAppStore(app)
	t.Cleanup(st.Shutdown)
	st.ActiveSessionID = "sess-1"
	sess := st.SessionByID("sess-1")
	sess.State = service.ConnectionStateConnected

	snap := service.ChannelTreeSnapshotDTO{
		SessionID:   "sess-1",
		Revision:    1,
		OwnClientID: 1,
		Server:      service.ServerSummaryDTO{Name: "测试语音服"},
		ServerGroups: []service.ServerGroupDTO{
			{ID: 6, Name: "Server Admin", SortID: 1},
			{ID: 7, Name: "Normal", SortID: 2},
			{ID: 8, Name: "Guest", SortID: 3},
		},
		ChannelGroups: []service.ChannelGroupDTO{
			{ID: 5, Name: "Channel Admin", SortID: 1},
			{ID: 8, Name: "Guest", SortID: 2},
		},
		Tree: []service.ChannelTreeNodeDTO{
			{
				Channel: service.ChannelDTO{ID: 1, Name: "大厅", IsDefault: true},
				Clients: []service.ClientDTO{
					{ID: 1, ChannelID: 1, Name: "Me", TalkPower: 75},
					{ID: 2, ChannelID: 1, Name: "Alice", TalkPower: 50},
					{ID: 3, ChannelID: 1, Name: "Bob", TalkPower: 25},
				},
			},
			{
				Channel: service.ChannelDTO{ID: 2, Name: "开黑一房"},
				Clients: []service.ClientDTO{
					{ID: 4, ChannelID: 2, Name: "Charlie"},
					{ID: 5, ChannelID: 2, Name: "David"},
				},
				Children: []service.ChannelTreeNodeDTO{
					{
						Channel: service.ChannelDTO{ID: 3, ParentID: 2, Name: "子频道 Alpha"},
						Clients: []service.ClientDTO{
							{ID: 6, ChannelID: 3, Name: "Eve"},
						},
					},
				},
			},
			{
				Channel: service.ChannelDTO{ID: 4, Name: "开黑二房"},
				Clients: []service.ClientDTO{
					{ID: 7, ChannelID: 4, Name: "Frank"},
				},
			},
		},
	}
	sess.ApplySnapshot(snap)
	st.Bump()
	return st, sess
}

func TestCommandPaletteItemsOrderIsDeterministic(t *testing.T) {
	st, _ := newPopulatedTestStore(t)

	baseline := buildPaletteItems(st)
	if len(baseline) == 0 {
		t.Fatal("expected non-empty palette items")
	}

	// Verify channel and client items appear in exact TS3 tree order and never reshuffle.
	for i := 0; i < 50; i++ {
		got := buildPaletteItems(st)
		if !slices.Equal(baseline, got) {
			t.Fatalf("iteration %d: palette items order changed across calls", i)
		}
	}

	// Render CommandPalette across 20 consecutive frames (simulating 20Hz audio level repaints).
	st.Palette.Open.Set(true)
	st.Palette.Query.Set("开黑")
	tester := ui.NewTester(func() {
		CommandPalette(st)
	}, 900, 640)
	defer tester.Close()
	for i := 0; i < 20; i++ {
		tester.Frame()
	}
}

func TestChannelTreeFilterExpandsCollapsedMatchesAndRestoresState(t *testing.T) {
	st, sess := newPopulatedTestStore(t)

	// User collapses channel 2 ("开黑一房") in normal tree view.
	sess.TreeOutline.Delete("ch:2")

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 280, 600)
	defer tester.Close()
	tester.Frame()

	// Filtering for "eve" (inside collapsed channel 2 -> subchannel 3) must expand matches
	// and keep row ordering 100% stable across repeated 20Hz frames.
	sess.ChannelFilter = "eve"
	st.Bump()
	tester.Frame()
	if !tester.HasText("Eve") {
		t.Fatalf("expected filtered tree to expand collapsed parent and show Eve, texts=%v", tester.Texts())
	}
	wantTexts := tester.Texts()
	for frame := 0; frame < 20; frame++ {
		tester.Frame()
		gotTexts := tester.Texts()
		if !slices.Equal(wantTexts, gotTexts) {
			t.Fatalf("frame %d: filtered tree texts drifted from %v to %v", frame, wantTexts, gotTexts)
		}
	}

	// Clearing the filter restores normal tree with user's collapsed state preserved.
	sess.ChannelFilter = ""
	st.Bump()
	tester.Frame()
	if sess.TreeOutline.PeekHas("ch:2") {
		t.Fatal("expected ch:2 to remain collapsed in normal tree after clearing filter")
	}
}

func TestWhisperModalDeterministicAcrossFrames(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	st.WhisperModal.Open = true
	st.Bump()

	tester := ui.NewTester(func() {
		Modals(st)
	}, 900, 640)
	defer tester.Close()

	// Direct clients & channels mode
	st.WhisperModal.GroupMode = false
	st.Bump()
	for i := 0; i < 15; i++ {
		tester.Frame()
	}

	// Group mode: TargetGroupID should deterministically default to first sorted server group (ID=6).
	st.WhisperModal.GroupMode = true
	st.WhisperModal.GroupType = service.WhisperGroupServerGroup
	st.WhisperModal.TargetGroupID = 0
	st.Bump()
	tester.Frame()
	firstID := st.WhisperModal.TargetGroupID
	if firstID != 6 {
		t.Fatalf("expected default server group ID 6 (SortID=1), got %d", firstID)
	}
	for i := 0; i < 15; i++ {
		tester.Frame()
		if st.WhisperModal.TargetGroupID != firstID {
			t.Fatalf("frame %d: TargetGroupID changed from %d to %d", i, firstID, st.WhisperModal.TargetGroupID)
		}
	}
	_ = sess
}

func TestClientContextMenuWithInlineVolumeSliderRendersCleanly(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	// Open right-click context menu on remote client Alice (ID=2).
	sess.ClientContextMenuID = 2
	st.Bump()

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 320, 640)
	defer tester.Close()
	for i := 0; i < 10; i++ {
		tester.Frame()
	}
}

func TestClickingDifferentUsersUpdatesInspectorImmediately(t *testing.T) {
	st, sess := newPopulatedTestStore(t)

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 280, 600)
	defer tester.Close()
	tester.Frame()

	// Click Alice -> immediately switches right inspector to Alice (ID=2).
	if err := tester.Click("Alice"); err != nil {
		t.Fatalf("click Alice: %v", err)
	}
	if sess.InspectorKind != store.InspectClient || sess.InspectClientID != 2 {
		t.Fatalf("after clicking Alice: got kind=%v id=%d, want InspectClient id=2", sess.InspectorKind, sess.InspectClientID)
	}

	// Immediately click Bob -> switches right inspector to Bob (ID=3) on the very first click.
	if err := tester.Click("Bob"); err != nil {
		t.Fatalf("click Bob: %v", err)
	}
	if sess.InspectorKind != store.InspectClient || sess.InspectClientID != 3 {
		t.Fatalf("after clicking Bob: got kind=%v id=%d, want InspectClient id=3", sess.InspectorKind, sess.InspectClientID)
	}
}

func TestDoubleClickChannelDoesNotSendDuplicateJoinError(t *testing.T) {
	srv := ts3mock.Start(t)
	t.Cleanup(srv.Close)

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	autoRec := false
	resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "JoinTester",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	snap, err := app.Channel.GetTree(t.Context(), service.GetChannelTreeReq{SessionID: resp.SessionID})
	if err != nil {
		t.Fatalf("get tree: %v", err)
	}

	st := store.NewAppStore(app)
	t.Cleanup(st.Shutdown)
	updates := make(chan func(), 32)
	st.Dispatch = func(fn func()) { updates <- fn }
	st.ActiveSessionID = resp.SessionID
	sess := st.SessionByID(resp.SessionID)
	sess.State = service.ConnectionStateConnected
	sess.ApplySnapshot(snap)
	st.Bump()

	var targetCh service.ChannelDTO
	for _, ch := range sess.OrderedChannels() {
		if ch.ID != sess.OwnChannelID && !ch.HasPassword {
			targetCh = ch
			break
		}
	}
	if targetCh.ID == 0 {
		t.Fatal("expected an unlocked non-current channel in mock server")
	}

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 280, 600)
	defer tester.Close()
	tester.Frame()

	// Double-click target channel (two clicks within double-click window); must join cleanly once with zero error toast.
	if err := tester.Click(targetCh.Name); err != nil {
		t.Fatalf("first click channel %q: %v", targetCh.Name, err)
	}
	if err := tester.Click(targetCh.Name); err != nil {
		t.Fatalf("second click channel %q: %v", targetCh.Name, err)
	}
	// Wait briefly for async join goroutine to complete.
	deadline := time.After(2 * time.Second)
	for sess.OwnChannelID != targetCh.ID || sess.JoiningChannelID != 0 {
		select {
		case fn := <-updates:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for OwnChannelID=%d (got %d, joining=%d)", targetCh.ID, sess.OwnChannelID, sess.JoiningChannelID)
		}
	}
	if sess.OwnChannelID != targetCh.ID {
		t.Fatalf("expected OwnChannelID=%d, got %d", targetCh.ID, sess.OwnChannelID)
	}
	for _, toast := range st.PendingToasts {
		if toast.Type == "error" {
			t.Fatalf("unexpected error toast on channel switch: %+v", toast)
		}
	}
}
