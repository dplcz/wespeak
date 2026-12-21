package views

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newMobileTestStore(t *testing.T, connected bool) *store.AppStore {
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
	st.Bootstrap()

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
	phone := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 390, 844)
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
	tablet := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 900, 700)
	tablet.Frame()
	if st.PhoneMode || !st.CompactMode {
		t.Fatalf("expected PhoneMode=false CompactMode=true at 900px, got phone=%v compact=%v", st.PhoneMode, st.CompactMode)
	}
	if !tablet.HasText("Ctrl+K") {
		t.Fatal("expected tablet layout to preserve desktop TitleBar")
	}

	// Desktop (1280x800): both compact and phone modes off.
	desktop := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 1280, 800)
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
			tester := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, tc.w, tc.h)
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
	tester := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 360, 780)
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
	tester.Frame()
	advanceFrames(tester, 800*time.Millisecond)
	st.MobileSessionSheetOpen = false
	advanceFrames(tester, 800*time.Millisecond)

	st.NetPopoverOpen = true
	tester.Frame()
	advanceFrames(tester, 800*time.Millisecond)
	st.NetPopoverOpen = false
	advanceFrames(tester, 800*time.Millisecond)

	st.QuickAudioPopoverOpen = true
	tester.Frame()
	advanceFrames(tester, 800*time.Millisecond)
	st.QuickAudioPopoverOpen = false
	advanceFrames(tester, 800*time.Millisecond)

	st.InspectClient(2)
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
	advanceFrames(tester, 1200*time.Millisecond)
}

func TestPhoneSecondaryPagesAndModalsWithinBounds(t *testing.T) {
	st := newMobileTestStore(t, false)
	tester := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 360, 780)

	// Bookmarks page
	st.Navigate(store.PageBookmarks)
	tester.Frame()
	assertWithinWidth(t, tester, "服务器书签", 360)
	assertWithinWidth(t, tester, "好友开黑房", 360)

	// Identities list -> detail master/detail flow
	st.Navigate(store.PageIdentities)
	tester.Frame()
	assertWithinWidth(t, tester, "身份管理", 360)
	assertWithinWidth(t, tester, "默认账号", 360)

	st.MobileIdentityEditing = true
	tester.Frame()
	assertWithinWidth(t, tester, "身份属性", 360)
	assertWithinWidth(t, tester, "提升安全等级", 360)

	// Audio page (remembers return page)
	st.Navigate(store.PageSettings)
	tester.Frame()
	assertWithinWidth(t, tester, "通用设置", 360)
	assertWithinWidth(t, tester, "外观", 360)
	assertWithinWidth(t, tester, "音频设置", 360)

	st.Navigate(store.PageAudio)
	tester.Frame()
	if st.MobileAudioReturnPage != store.PageSettings {
		t.Fatalf("expected MobileAudioReturnPage=PageSettings, got %q", st.MobileAudioReturnPage)
	}
	assertWithinWidth(t, tester, "声音设备", 360)
	assertWithinWidth(t, tester, "麦克风测试", 360)
	assertWithinWidth(t, tester, "开麦方式", 360)

	// Exercise all modals at narrow 360px phone viewport
	st.QuickConnectModalOpen = true
	tester.Frame()
	assertWithinWidth(t, tester, "快速连接服务器", 360)
	st.QuickConnectModalOpen = false

	st.OpenNewBookmarkModal()
	tester.Frame()
	assertWithinWidth(t, tester, "新建书签", 360)
	st.BookmarkModal.Open = false

	st.ChannelPasswordModal = store.ChannelPasswordModalState{Open: true, ChannelName: "私密房"}
	tester.Frame()
	assertWithinWidth(t, tester, "输入频道密码", 360)
	st.ChannelPasswordModal.Open = false

	st.ProfileModal = store.ProfileModalState{Open: true, Nickname: "PhoneUser"}
	tester.Frame()
	assertWithinWidth(t, tester, "个人资料与状态", 360)
	st.ProfileModal.Open = false

	st.PokeModal = store.PokeModalState{Open: true, ClientName: "Alice"}
	tester.Frame()
	assertWithinWidth(t, tester, "戳一戳 Alice", 360)
	st.PokeModal.Open = false

	st.WhisperModal.Open = true
	tester.Frame()
	assertWithinWidth(t, tester, "选择悄悄话对象", 360)
	st.WhisperModal.Open = false

	st.IdentityCreateModal = store.IdentityCreateModalState{Open: true, MinLevel: 10}
	tester.Frame()
	assertWithinWidth(t, tester, "新建身份", 360)
	st.IdentityCreateModal.Open = false
}
