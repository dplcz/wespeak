package views

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newMobileTestStore(t *testing.T, connected bool) *store.AppStore {
	t.Helper()
	return newMobileTestStoreWithDispatch(t, connected, nil)
}

func newMobileTestStoreWithDispatch(t *testing.T, connected bool, dispatch func(func())) *store.AppStore {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	ctx := context.Background()
	_, _ = app.Identity.Create(ctx, service.CreateIdentityReq{
		Name:             "默认账号",
		DefaultNickname:  "PhoneUser",
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	_, _ = app.Bookmark.Create(ctx, service.CreateBookmarkReq{
		Name:     "好友开黑房",
		Host:     "voice.example.invalid",
		Port:     9987,
		Nickname: "PhoneUser",
	})

	st := store.NewAppStore(app)
	t.Cleanup(func() { st.Shutdown() })
	// Drain Bootstrap's background RefreshDevices callback onto the test goroutine
	// before returning so it cannot invoke st.Bump() concurrently with ui.Tester frames.
	bootDone := make(chan func(), 4)
	st.Dispatch = func(fn func()) {
		bootDone <- fn
	}
	st.Bootstrap()
	select {
	case fn := <-bootDone:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("Bootstrap RefreshDevices timed out")
	}
	st.Dispatch = dispatch

	if connected {
		st.ActiveSessionID = "sess-phone"
		sess := st.SessionByID("sess-phone")
		sess.State = service.ConnectionStateConnected
		sess.ApplySnapshot(service.ChannelTreeSnapshotDTO{
			SessionID:   "sess-phone",
			Revision:    1,
			OwnClientID: 1,
			Server:      service.ServerSummaryDTO{Name: "测试语音服", PingMs: 28, MaxClients: 32},
			Tree: []service.ChannelTreeNodeDTO{
				{
					Channel: service.ChannelDTO{ID: 1, Name: "大厅", IsDefault: true, VoiceEncrypted: true},
					Clients: []service.ClientDTO{
						{ID: 1, ChannelID: 1, Name: "PhoneUser", UID: "uid-self"},
						{ID: 2, ChannelID: 1, Name: "Alice", UID: "uid-alice"},
					},
				},
				{
					Channel: service.ChannelDTO{ID: 2, Name: "开黑一房"},
					Clients: []service.ClientDTO{
						{ID: 3, ChannelID: 2, Name: "Bob", UID: "uid-bob"},
					},
				},
			},
		})
		sess.EnsurePMTab(2, "uid-alice", "Alice").Unread = 3
	}
	return st
}

func advanceFrames(tt *ui.Tester, d time.Duration) {
	for range int(d / (16 * time.Millisecond)) {
		tt.Advance(16 * time.Millisecond)
	}
}

func assertWithinWidth(t *testing.T, tester *ui.Tester, text string, maxW float32) ui.Rect {
	t.Helper()
	r, ok := tester.Find(text)
	if !ok {
		t.Fatalf("expected element %q to be visible, texts=%v", text, tester.Texts())
	}
	if r.X < -1 || r.X+r.W > maxW+1 {
		t.Fatalf("element %q overflows viewport width %.1f: rect=%+v", text, maxW, r)
	}
	return r
}

func TestPhoneVsTabletBreakpoints(t *testing.T) {
	st := newMobileTestStore(t, false)

	// Phone portrait (390x844): PhoneMode active, mobile bottom nav shown, no desktop Ctrl+K badge.
	phone := ui.NewTester(func() { AppView(st) }, 390, 844)
	defer phone.Close()
	phone.Frame()
	if !st.PhoneMode || !st.CompactMode {
		t.Fatalf("expected PhoneMode=true CompactMode=true at 390px, got phone=%v compact=%v", st.PhoneMode, st.CompactMode)
	}
	if phone.HasText("Ctrl+K") {
		t.Fatal("desktop Ctrl+K badge should not appear in PhoneMode")
	}
	for _, tab := range []string{"通话", "书签", "身份", "设置"} {
		assertWithinWidth(t, phone, tab, 390)
	}

	// Tablet (900x700): PhoneMode off, CompactMode on, existing desktop/tablet shell preserved.
	tablet := ui.NewTester(func() { AppView(st) }, 900, 700)
	defer tablet.Close()
	tablet.Frame()
	if st.PhoneMode || !st.CompactMode {
		t.Fatalf("expected PhoneMode=false CompactMode=true at 900px, got phone=%v compact=%v", st.PhoneMode, st.CompactMode)
	}
	if !tablet.HasText("Ctrl+K") {
		t.Fatal("expected tablet layout to preserve desktop TitleBar")
	}

	// Desktop (1280x800): both compact and phone modes off.
	desktop := ui.NewTester(func() { AppView(st) }, 1280, 800)
	defer desktop.Close()
	desktop.Frame()
	if st.PhoneMode || st.CompactMode {
		t.Fatalf("expected PhoneMode=false CompactMode=false at 1280px, got phone=%v compact=%v", st.PhoneMode, st.CompactMode)
	}
}

func TestPhoneWelcomeHubLayoutWithinBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{name: "compact_360x780", w: 360, h: 780},
		{name: "standard_390x844", w: 390, h: 844},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newMobileTestStore(t, false)
			tester := ui.NewTester(func() { AppView(st) }, float32(tc.w), float32(tc.h))
			defer tester.Close()
			tester.Frame()

			maxW := float32(tc.w)
			heroRect := assertWithinWidth(t, tester, "开始语音频道通话", maxW)
			if heroRect.Y < 48 {
				t.Fatalf("expected welcome hero below 48px MobileTopBar, got Y=%.1f", heroRect.Y)
			}
			assertWithinWidth(t, tester, "快速直连", maxW)
			assertWithinWidth(t, tester, "服务器地址", maxW)
			assertWithinWidth(t, tester, "立即连接", maxW)
			assertWithinWidth(t, tester, "常用书签", maxW)
			assertWithinWidth(t, tester, "好友开黑房", maxW)
		})
	}
}

func TestPhoneConnectedWorkspaceChannelChatAndSheets(t *testing.T) {
	st := newMobileTestStore(t, true)
	tester := ui.NewTester(func() { AppView(st) }, 360, 780)
	defer tester.Close()
	tester.Frame()

	// Default connected tab on phone is Channel Tree with inline Join button and VoiceDock.
	// Inspector sheet must NOT auto-open on connect even though desktop Prefs.InspectorOpen defaults true.
	if st.MobileWorkspaceTab != store.MobileTabChannels {
		t.Fatalf("expected initial MobileTabChannels, got %v", st.MobileWorkspaceTab)
	}
	if st.MobileInspectorOpen {
		t.Fatal("expected MobileInspectorOpen=false initially on connect")
	}
	assertWithinWidth(t, tester, "测试语音服", 360)
	assertWithinWidth(t, tester, "大厅", 360)
	assertWithinWidth(t, tester, "加入", 360)
	assertWithinWidth(t, tester, "闭麦", 360)

	// OpenPrivateChat jumps directly to MobileTabChat and closes Inspector sheet.
	st.MobileInspectorOpen = true
	st.OpenPrivateChat(service.ClientDTO{ID: 2, UID: "uid-alice", Name: "Alice"})
	st.Bump()
	tester.Frame()
	if st.MobileWorkspaceTab != store.MobileTabChat {
		t.Fatalf("expected OpenPrivateChat to switch to MobileTabChat, got %v", st.MobileWorkspaceTab)
	}
	if st.MobileInspectorOpen {
		t.Fatal("expected OpenPrivateChat to close MobileInspectorOpen in PhoneMode")
	}
	assertWithinWidth(t, tester, "发送", 360)

	// Simulate soft keyboard opening (300dp bottom inset): bottom tab bar hides.
	tester.SetInsets(24, 0, 300, 0)
	tester.Frame()
	if tester.HasText("书签") {
		t.Fatal("expected MobileBottomNav to hide when soft keyboard inset > 120dp")
	}
	tester.SetInsets(24, 0, 0, 0)
	tester.Frame()
	assertWithinWidth(t, tester, "书签", 360)

	// Exercise all mobile bottom sheets cleanly without panics.
	st.MobileSessionSheetOpen = true
	st.Bump()
	tester.Frame()
	advanceFrames(tester, 800*time.Millisecond)
	st.MobileSessionSheetOpen = false
	st.Bump()
	advanceFrames(tester, 800*time.Millisecond)

	st.NetPopoverOpen = true
	st.Bump()
	tester.Frame()
	advanceFrames(tester, 800*time.Millisecond)
	st.NetPopoverOpen = false
	st.Bump()
	advanceFrames(tester, 800*time.Millisecond)

	st.QuickAudioPopoverOpen = true
	st.Bump()
	tester.Frame()
	advanceFrames(tester, 800*time.Millisecond)
	st.QuickAudioPopoverOpen = false
	st.Bump()
	advanceFrames(tester, 800*time.Millisecond)

	st.InspectClient(2)
	st.Bump()
	tester.Frame()
	advanceFrames(tester, 1200*time.Millisecond)
	if !st.MobileInspectorOpen {
		t.Fatal("expected InspectClient to set MobileInspectorOpen=true in PhoneMode")
	}
	rInsp := assertWithinWidth(t, tester, "成员详情", 360)
	if rInsp.Y <= 0 || rInsp.Y >= 780 || rInsp.W <= 0 || rInsp.H <= 0 {
		t.Fatalf("expected inspector bottom sheet to animate on-screen, got rect=%+v", rInsp)
	}
	assertWithinWidth(t, tester, "TA 的通话音量", 360)
	st.MobileInspectorOpen = false
	st.Bump()
	advanceFrames(tester, 1200*time.Millisecond)
}

func TestPhoneSecondaryPagesAndModalsWithinBounds(t *testing.T) {
	var dispatchMu sync.Mutex
	var pendingDispatch []func()
	st := newMobileTestStoreWithDispatch(t, false, func(fn func()) {
		dispatchMu.Lock()
		pendingDispatch = append(pendingDispatch, fn)
		dispatchMu.Unlock()
	})
	drainDispatch := func() {
		for {
			dispatchMu.Lock()
			if len(pendingDispatch) == 0 {
				dispatchMu.Unlock()
				return
			}
			batch := pendingDispatch
			pendingDispatch = nil
			dispatchMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}
	tester := ui.NewTester(func() { AppView(st) }, 360, 780)
	defer tester.Close()

	// Bookmarks page
	st.Navigate(store.PageBookmarks)
	drainDispatch()
	tester.Frame()
	assertWithinWidth(t, tester, "服务器书签", 360)
	assertWithinWidth(t, tester, "好友开黑房", 360)

	// Identities list -> detail master/detail flow
	st.Navigate(store.PageIdentities)
	drainDispatch()
	tester.Frame()
	assertWithinWidth(t, tester, "身份管理", 360)
	assertWithinWidth(t, tester, "默认账号", 360)

	st.MobileIdentityEditing = true
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "身份属性", 360)
	assertWithinWidth(t, tester, "提升安全等级", 360)

	// Audio page (remembers return page)
	st.Navigate(store.PageSettings)
	drainDispatch()
	tester.Frame()
	assertWithinWidth(t, tester, "通用设置", 360)
	assertWithinWidth(t, tester, "外观", 360)
	assertWithinWidth(t, tester, "音频设置", 360)

	st.Navigate(store.PageAudio)
	drainDispatch()
	tester.Frame()
	if st.MobileAudioReturnPage != store.PageSettings {
		t.Fatalf("expected MobileAudioReturnPage=PageSettings, got %q", st.MobileAudioReturnPage)
	}
	assertWithinWidth(t, tester, "声音设备", 360)
	assertWithinWidth(t, tester, "麦克风测试", 360)
	assertWithinWidth(t, tester, "开麦方式", 360)

	// Exercise all modals at narrow 360px phone viewport
	st.QuickConnectModalOpen = true
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "快速连接服务器", 360)
	st.QuickConnectModalOpen = false
	st.Bump()

	st.OpenNewBookmarkModal()
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "新建书签", 360)
	st.BookmarkModal.Open = false
	st.Bump()

	st.ChannelPasswordModal = store.ChannelPasswordModalState{Open: true, ChannelName: "私密房"}
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "输入频道密码", 360)
	st.ChannelPasswordModal.Open = false
	st.Bump()

	st.ProfileModal = store.ProfileModalState{Open: true, Nickname: "PhoneUser"}
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "个人资料与状态", 360)
	st.ProfileModal.Open = false
	st.Bump()

	st.PokeModal = store.PokeModalState{Open: true, ClientName: "Alice"}
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "戳一戳 Alice", 360)
	st.PokeModal.Open = false
	st.Bump()

	st.WhisperModal.Open = true
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "选择悄悄话对象", 360)
	st.WhisperModal.Open = false
	st.Bump()

	st.IdentityCreateModal = store.IdentityCreateModalState{Open: true, MinLevel: 10}
	st.Bump()
	tester.Frame()
	assertWithinWidth(t, tester, "新建身份", 360)
	st.IdentityCreateModal.Open = false
	st.Bump()
}

// Both desktop and phone tests drive the same local TS3 connection on the UI thread.
func newLoopbackWorkspace(t *testing.T) (*store.AppStore, string, func(), func(string, func() bool)) {
	t.Helper()
	srv := ts3mock.Start(t)
	t.Cleanup(srv.Close)

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AudioLevelInterval:     20 * time.Millisecond,
		AllowCustomLicenseRoot: true,
		ServerStatsTTL:         -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	var dispatchMu sync.Mutex
	var pendingDispatch []func()
	st := store.NewAppStore(app)
	t.Cleanup(func() { st.Shutdown() })
	st.Dispatch = func(fn func()) {
		dispatchMu.Lock()
		pendingDispatch = append(pendingDispatch, fn)
		dispatchMu.Unlock()
	}
	drainDispatch := func() {
		for {
			dispatchMu.Lock()
			if len(pendingDispatch) == 0 {
				dispatchMu.Unlock()
				return
			}
			batch := pendingDispatch
			pendingDispatch = nil
			dispatchMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}
	st.Bootstrap()

	bridge := store.NewEventBridge(st)
	bridge.Start()
	t.Cleanup(bridge.Stop)

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			drainDispatch()
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	return st, srv.Addr(), drainDispatch, waitUntil
}

func TestPhoneHeaderDisconnectSwitchesToReconnect(t *testing.T) {
	st, address, drainDispatch, waitUntil := newLoopbackWorkspace(t)

	st.QuickConnect.Address = address
	st.QuickConnect.Nickname = "PhoneUser"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	waitUntil("initial connection", func() bool {
		return st.IsConnected() && st.ActiveSessionID != ""
	})

	tester := ui.NewTester(func() {
		AppView(st)
	}, 360, 780)
	defer tester.Close()
	drainDispatch()
	tester.Frame()

	sessID := st.ActiveSessionID

	if _, ok := tester.Find("断开当前连接"); !ok {
		t.Fatalf("expected connected phone header to expose disconnect button")
	}
	if _, ok := tester.Find("重新连接"); ok {
		t.Fatalf("did not expect reconnect button while connected")
	}

	// Tap disconnect in the phone channel tree header.
	if err := tester.Click("断开当前连接"); err != nil {
		t.Fatalf("click disconnect: %v", err)
	}
	waitUntil("manual disconnect retains session", func() bool {
		return st.HasSelectedSession() && !st.IsConnected() && st.ActiveSessionID == sessID
	})
	drainDispatch()
	tester.Frame()

	recRect := assertWithinWidth(t, tester, "重新连接", 360)
	if recRect.W <= 0 || recRect.H <= 0 {
		t.Fatalf("expected visible reconnect icon button, got rect=%+v", recRect)
	}
	if _, ok := tester.Find("断开当前连接"); ok {
		t.Fatalf("expected disconnect button to be replaced by reconnect button when disconnected")
	}

	// Tap reconnect directly from the header icon button.
	if err := tester.Click("重新连接"); err != nil {
		t.Fatalf("click reconnect: %v", err)
	}
	drainDispatch()
	tester.Frame()
	if _, ok := tester.Find("正在连接…"); !ok {
		sess := st.Session()
		state, connecting := sess.State, sess.Connecting
		if state != service.ConnectionStateConnected {
			t.Fatalf("expected connecting button immediately after click, state=%q connecting=%v", state, connecting)
		}
	}

	waitUntil("reconnected via header button", func() bool {
		return st.IsConnected() && st.ActiveSessionID != ""
	})
	drainDispatch()
	tester.Frame()

	if _, ok := tester.Find("断开当前连接"); !ok {
		t.Fatalf("expected reconnect button to switch back to disconnect after reconnecting")
	}
	if _, ok := tester.Find("重新连接"); ok {
		t.Fatalf("did not expect reconnect button after reconnecting")
	}
}

func TestHandlePhoneBackPriority(t *testing.T) {
	st := newMobileTestStore(t, true)
	st.PhoneMode = true
	st.ActivePage = store.PageSettings
	st.MobileAudioReturnPage = store.PageSettings
	st.MobileSessionSheetOpen = true
	st.NetPopoverOpen = true
	st.QuickAudioPopoverOpen = true
	st.MobileInspectorOpen = true
	st.QuickConnectModalOpen = true
	st.Palette.Open.Set(true)

	// 1. Overlays close before any navigation.
	for _, want := range []string{"palette", "quickconnect", "inspector", "quickaudio", "net", "session"} {
		if !handlePhoneBack(st) {
			t.Fatalf("expected back to consume %s overlay", want)
		}
		if st.ActivePage != store.PageSettings {
			t.Fatalf("closing %s overlay changed ActivePage to %q", want, st.ActivePage)
		}
	}

	// 2. Audio subpage returns to caller page.
	st.ActivePage = store.PageAudio
	if !handlePhoneBack(st) || st.ActivePage != store.PageSettings {
		t.Fatalf("expected back from PageAudio to return to PageSettings, got %q", st.ActivePage)
	}

	// 3. Identity detail exits to identity list before leaving the tab.
	st.ActivePage = store.PageIdentities
	st.MobileIdentityEditing = true
	if !handlePhoneBack(st) || st.MobileIdentityEditing || st.ActivePage != store.PageIdentities {
		t.Fatalf("expected back from identity editor to return to list, editing=%v page=%q", st.MobileIdentityEditing, st.ActivePage)
	}

	// 4. Primary non-workspace tab returns to Workspace.
	if !handlePhoneBack(st) || st.ActivePage != store.PageWorkspace {
		t.Fatalf("expected back from PageIdentities to return to PageWorkspace, got %q", st.ActivePage)
	}

	// 5. Chat tab inside connected workspace returns to Channels tab.
	st.MobileWorkspaceTab = store.MobileTabChat
	if !handlePhoneBack(st) || st.MobileWorkspaceTab != store.MobileTabChannels {
		t.Fatalf("expected back from chat tab to switch to channels tab, got %v", st.MobileWorkspaceTab)
	}

	// 6. Root Workspace with nothing open returns false so Android calls moveTaskToBack(true).
	if handlePhoneBack(st) {
		t.Fatal("expected back on root workspace tab to remain unhandled for background keep-alive")
	}
}

func TestIdentityExportUsesSaveDataDialog(t *testing.T) {
	st := newMobileTestStore(t, false)
	if len(st.Identities) == 0 {
		t.Fatal("expected seeded identity")
	}
	id := st.Identities[0]

	var uiMu sync.Mutex
	var gotName string
	var gotBytes []byte
	var pendingDispatch []func()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		pendingDispatch = append(pendingDispatch, fn)
		uiMu.Unlock()
	}
	drainDispatch := func() {
		for {
			uiMu.Lock()
			if len(pendingDispatch) == 0 {
				uiMu.Unlock()
				return
			}
			batch := pendingDispatch
			pendingDispatch = nil
			uiMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}
	st.SaveFileDialog = nil
	st.SaveDataDialog = func(_ string, defaultName string, data []byte, _ []string) (string, error) {
		uiMu.Lock()
		gotName = defaultName
		gotBytes = append([]byte(nil), data...)
		uiMu.Unlock()
		return "content://mock/exported.ini", nil
	}

	// Verify mobile identity detail exposes export button when only SaveDataDialog is set.
	st.ActivePage = store.PageIdentities
	st.SelectIdentity(id.ID)
	st.MobileIdentityEditing = true
	tester := ui.NewTester(func() {
		AppView(st)
	}, 390, 844)
	defer tester.Close()
	tester.Frame()
	assertWithinWidth(t, tester, "导出 .ini", 390)

	st.ExportIdentityINIToDialog(id)
	deadline := time.Now().Add(3 * time.Second)
	for {
		drainDispatch()
		tester.Frame()
		if tester.HasText("身份文件已导出") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for SaveDataDialog export toast; texts=%v", tester.Texts())
		}
		time.Sleep(15 * time.Millisecond)
	}
	uiMu.Lock()
	defer uiMu.Unlock()
	if gotName != id.Name+".ini" {
		t.Fatalf("expected default filename %q, got %q", id.Name+".ini", gotName)
	}
	if len(gotBytes) == 0 {
		t.Fatal("expected exported .ini bytes to be non-empty")
	}
}

func TestSettingsDiagnosticsCardRendersWithinPhoneWidth(t *testing.T) {
	st := newMobileTestStore(t, false)
	st.ActivePage = store.PageSettings
	st.LogStatus = func() string { return "检测到异常崩溃记录 · 当前日志 12 KB" }
	exported := false
	cleared := false
	st.ExportLogs = func() { exported = true }
	st.ClearLogs = func() { cleared = true }

	tester := ui.NewTester(func() { AppView(st) }, 360, 2200)
	defer tester.Close()
	tester.Frame()
	assertWithinWidth(t, tester, "诊断日志", 360)
	if err := tester.Click("诊断日志"); err != nil {
		t.Fatalf("expand diagnostics section: %v", err)
	}
	advanceFrames(tester, 300*time.Millisecond)
	assertWithinWidth(t, tester, "导出日志 (.log)", 360)
	assertWithinWidth(t, tester, "清空日志", 360)

	if err := tester.Click("导出日志 (.log)"); err != nil {
		t.Fatalf("click export logs: %v", err)
	}
	if err := tester.Click("清空日志"); err != nil {
		t.Fatalf("click clear logs: %v", err)
	}
	if !exported || !cleared {
		t.Fatalf("expected callbacks to fire: exported=%v cleared=%v", exported, cleared)
	}
}
