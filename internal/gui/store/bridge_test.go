package store

import (
	"runtime"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestMicrophonePermissionNotice(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	updates := make(chan func(), 2)
	st := &AppStore{App: app, Dispatch: func(fn func()) { updates <- fn }}
	st.ApplyEvent(service.Event{
		Name: service.EventVoiceDevice,
		Payload: service.VoiceDeviceEvent{
			Kind: service.AudioDeviceKindCapture, Error: "denied", ErrorCode: service.ErrCodeMicrophonePermission,
		},
	})
	// Device and voice-status refreshes still complete after the error.
	for range 2 {
		select {
		case apply := <-updates:
			apply()
		case <-time.After(3 * time.Second):
			t.Fatal("audio state did not refresh")
		}
	}
	want := "请在系统设置的“隐私与安全性”中允许麦克风访问，然后重试"
	if runtime.GOOS == "linux" {
		want = "请在系统声音设置中检查麦克风，并允许应用录音后重试"
	}
	if len(st.PendingToasts) != 1 || st.PendingToasts[0].Title != want {
		t.Fatalf("unexpected microphone notice: %+v", st.PendingToasts)
	}
}

func TestAudioLevelRepaintGating(t *testing.T) {
	st := &AppStore{
		ActivePage:     PageWorkspace,
		DefaultSession: NewSessionState(),
	}
	st.DefaultSession.State = service.ConnectionStateConnected
	st.SetWindowVisible(true)

	b := NewEventBridge(st)
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	prev := service.AudioLevelDTO{RMSDB: -30.0, PeakDB: -22.0, Active: true}

	// 1. Hidden window suppresses all repaints.
	st.SetWindowVisible(false)
	if b.shouldRepaintAudioLevel(prev, false, service.AudioLevelDTO{}, t0, time.Time{}) {
		t.Fatal("expected hidden window to suppress audio level repaint")
	}
	st.SetWindowVisible(true)

	// 2. Workspace VoiceDock caps continuous RMS updates to 10Hz (>=100ms) and >=1.8 dB delta.
	if b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -24.0, Active: true}, true, prev, t0.Add(50*time.Millisecond), t0) {
		t.Fatal("expected workspace meter update within 100ms to be throttled")
	}
	if b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -28.5, Active: true}, true, prev, t0.Add(120*time.Millisecond), t0) {
		t.Fatal("expected workspace meter delta <1.8 dB to be skipped")
	}
	if !b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -28.0, Active: true}, true, prev, t0.Add(120*time.Millisecond), t0) {
		t.Fatal("expected workspace meter delta >=1.8 dB after 100ms to repaint")
	}
	// Active/Whispering edge transitions must bypass the 10Hz cadence immediately.
	if !b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -30.0, Active: false}, true, prev, t0.Add(20*time.Millisecond), t0) {
		t.Fatal("expected talking active transition to repaint immediately")
	}

	// 3. Muted/deafened state suppresses repaints unless offline mic test is running.
	st.Voice.InputMuted = true
	if b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -20.0, Active: false}, true, prev, t0.Add(200*time.Millisecond), t0) {
		t.Fatal("expected muted workspace to suppress audio level repaint")
	}
	st.Voice.InputMuted = false

	// 4. Audio settings page keeps full 20Hz responsiveness (0.6 dB threshold, no 100ms cap).
	st.ActivePage = PageAudio
	if !b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -29.2, PeakDB: -22.0, Active: true}, true, prev, t0.Add(50*time.Millisecond), t0) {
		t.Fatal("expected audio page to keep 20Hz responsiveness for >=0.6 dB delta")
	}
}

func TestStoreRetainedUIContract(t *testing.T) {
	// Zero AppStore helpers are nil-safe.
	var zero AppStore
	zero.Bump()
	zero.BumpAudioLevel()
	zero.DispatchAudioLevel()

	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	st := NewAppStore(app)
	if st.Revision == nil || st.AudioLevelSeq == nil {
		t.Fatal("expected Revision and AudioLevelSeq signals to be initialized")
	}
	if st.Palette == nil || st.Palette.Open == nil || st.Palette.Query == nil {
		t.Fatal("expected Palette to be initialized via command.NewState()")
	}
	if st.Palette.Label == "" || st.Palette.Placeholder == "" || st.Palette.EmptyText == "" {
		t.Fatal("expected Palette localized strings to be populated")
	}

	sess := NewSessionState()
	if sess.TreeOutline == nil || sess.FilterOutline == nil {
		t.Fatal("expected TreeOutline and FilterOutline sets to be initialized")
	}
	if !sess.ActivityList.FollowEnd {
		t.Fatal("expected ActivityList.FollowEnd to default true")
	}
	for _, tab := range sess.ChatTabs {
		if !tab.ListState.FollowEnd {
			t.Fatalf("expected default tab %q ListState.FollowEnd to be true", tab.ID)
		}
	}
	pm := sess.EnsurePMTab(2, "uid-2", "Alice")
	if !pm.ListState.FollowEnd {
		t.Fatal("expected PM tab ListState.FollowEnd to be true")
	}
	pm.ListState.FollowEnd = false
	pm.ListState.RequestScrollToEnd()
	if !pm.ListState.FollowEnd || pm.ListState.ScrollToEndSeq != 1 {
		t.Fatalf("unexpected ListScrollState after RequestScrollToEnd: %+v", pm.ListState)
	}

	// Bare SessionState without NewSessionState initializes outline sets on ApplySnapshot / EventChannelAdded.
	bare := &SessionState{}
	bare.ApplySnapshot(service.ChannelTreeSnapshotDTO{
		SessionID: "s1",
		Tree:      []service.ChannelTreeNodeDTO{{Channel: service.ChannelDTO{ID: 7, Name: "Lobby"}}},
	})
	if bare.TreeOutline == nil || !bare.TreeOutline.PeekHas("ch:7") {
		t.Fatal("expected ApplySnapshot to initialize TreeOutline and open ch:7")
	}
	bare2 := &SessionState{SessionID: "s2", ChannelsByID: make(map[uint64]service.ChannelDTO)}
	st.Sessions["s2"] = bare2
	st.ApplyEvent(service.Event{
		SessionID: "s2",
		Name:      service.EventChannelAdded,
		Payload:   service.ChannelAddedEvent{SessionID: "s2", Channel: service.ChannelDTO{ID: 9, Name: "Room"}},
	})
	if bare2.TreeOutline == nil || !bare2.TreeOutline.PeekHas("ch:9") {
		t.Fatal("expected EventChannelAdded to initialize TreeOutline and open ch:9")
	}

	// DispatchUI bumps Revision exactly once even if fn already bumped it.
	rev0 := st.Revision.Peek()
	st.DispatchUI(func() {})
	if got := st.Revision.Peek(); got != rev0+1 {
		t.Fatalf("DispatchUI revision = %d, want %d", got, rev0+1)
	}
	st.DispatchUI(func() { st.Bump() })
	if got := st.Revision.Peek(); got != rev0+2 {
		t.Fatalf("DispatchUI double-bumped revision = %d, want %d", got, rev0+2)
	}

	// SetAudioLevel and DispatchAudioLevel stay isolated from Revision.
	revBefore := st.Revision.Peek()
	lvlBefore := st.AudioLevelSeq.Peek()
	st.SetAudioLevel(service.AudioLevelDTO{RMSDB: -18})
	if st.Revision.Peek() != revBefore || st.AudioLevelSeq.Peek() != lvlBefore {
		t.Fatal("SetAudioLevel must not touch Revision or AudioLevelSeq")
	}
	st.DispatchAudioLevel() // Dispatch is nil: safe no-op
	if st.AudioLevelSeq.Peek() != lvlBefore {
		t.Fatal("DispatchAudioLevel with nil Dispatch must be a no-op")
	}
	var dispatched []func()
	st.Dispatch = func(fn func()) { dispatched = append(dispatched, fn) }
	st.DispatchAudioLevel()
	if len(dispatched) != 1 {
		t.Fatalf("expected 1 dispatched audio tick, got %d", len(dispatched))
	}
	dispatched[0]()
	if st.AudioLevelSeq.Peek() != lvlBefore+1 {
		t.Fatalf("AudioLevelSeq = %d, want %d", st.AudioLevelSeq.Peek(), lvlBefore+1)
	}
	if st.Revision.Peek() != revBefore {
		t.Fatal("DispatchAudioLevel must not bump Revision")
	}

	// SetWindowVisible bumps Revision only when visibility changes.
	st.SetWindowVisible(true)
	if st.Revision.Peek() != revBefore {
		t.Fatal("redundant SetWindowVisible(true) should not bump Revision")
	}
	st.SetWindowVisible(false)
	if st.Revision.Peek() != revBefore+1 {
		t.Fatalf("SetWindowVisible(false) revision = %d, want %d", st.Revision.Peek(), revBefore+1)
	}
}
