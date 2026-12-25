package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ts3client/internal/gui/theme"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestGUIPrefsPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := DefaultGUIPrefs()
	p.ThemeMode = theme.ModeLight
	p.MinimizeToTray = false
	p.LeftSplitWidth = 310
	p.LastQuickAddress = "voice.example.invalid:9987"
	p.ShowWindowHotkey = "CmdOrCtrl+Shift+V"

	if err := SaveGUIPrefs(dir, p); err != nil {
		t.Fatalf("SaveGUIPrefs: %v", err)
	}
	got := LoadGUIPrefs(dir)
	if got.ThemeMode != theme.ModeLight || got.MinimizeToTray || got.LeftSplitWidth != 310 ||
		got.LastQuickAddress != "voice.example.invalid:9987" || got.ShowWindowHotkey != "CmdOrCtrl+Shift+V" {
		t.Fatalf("loaded prefs mismatch: %+v", got)
	}

	// Verify explicit v2 MinimizeToTray=true is preserved.
	p.MinimizeToTray = true
	if err := SaveGUIPrefs(dir, p); err != nil {
		t.Fatalf("SaveGUIPrefs v2: %v", err)
	}
	got2 := LoadGUIPrefs(dir)
	if !got2.MinimizeToTray {
		t.Fatal("expected explicit v2 MinimizeToTray=true to persist")
	}

	// Verify legacy v0 gui_prefs.json without prefsVersion migrates MinimizeToTray to false.
	legacyDir := t.TempDir()
	if err := SaveGUIPrefs(legacyDir, DefaultGUIPrefs()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, prefsFileName), []byte(`{"themeMode":"dark","minimizeToTray":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	migrated := LoadGUIPrefs(legacyDir)
	if migrated.MinimizeToTray || !migrated.EnableSoundEffects || migrated.PrefsVersion != currentPrefsVersion {
		t.Fatalf("unexpected migrated legacy prefs: %+v", migrated)
	}
}

func TestAppStoreAndEventBridgeEndToEndWithMockServer(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	mockAudio.SetFrameInterval(5 * time.Millisecond)
	mockAudio.SetAmplitude(0.2)

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AudioLevelInterval:     10 * time.Millisecond,
		AllowCustomLicenseRoot: true,
		ServerStatsTTL:     -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	st := NewAppStore(app)
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.Bootstrap()

	bridge := NewEventBridge(st)
	bridge.Start()
	defer bridge.Stop()

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	// 1. Offline mic test updates isolated 20Hz audio level slot without touching connection state.
	uiMu.Lock()
	st.StartMicTest()
	uiMu.Unlock()
	waitUntil("offline mic test running and level received", func() bool {
		return st.MicTest.Running && st.AudioLevel().RMSDB > -110
	})
	uiMu.Lock()
	st.StopMicTest()
	uiMu.Unlock()
	waitUntil("offline mic test stopped", func() bool {
		return !st.MicTest.Running
	})

	// 2. Quick connect to mock TS3 server -> EventReady + ChannelTreeSnapshot populate store.
	uiMu.Lock()
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "GuiTester"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected and tree populated", func() bool {
		return st.IsConnected() && len(st.Session().ChannelsByID) >= 3 && len(st.Session().ClientsByID) >= 2
	})

	// 3. Join password-protected channel: wrong password populates modal error; right password succeeds.
	var lockedCh service.ChannelDTO
	uiMu.Lock()
	for _, ch := range st.Session().ChannelsByID {
		if ch.HasPassword {
			lockedCh = ch
			break
		}
	}
	if lockedCh.ID == 0 {
		uiMu.Unlock()
		t.Fatal("expected a password-protected channel in ts3mock")
	}
	st.RequestJoinChannel(lockedCh)
	if !st.ChannelPasswordModal.Open {
		uiMu.Unlock()
		t.Fatal("expected ChannelPasswordModal to open for locked channel")
	}
	st.JoinChannel(lockedCh.ID, "wrong-pw")
	uiMu.Unlock()

	waitUntil("wrong channel password error shown", func() bool {
		return !st.ChannelPasswordModal.Submitting && st.ChannelPasswordModal.Error == "密码不正确，请重新输入"
	})

	uiMu.Lock()
	st.JoinChannel(lockedCh.ID, "secret")
	uiMu.Unlock()
	waitUntil("joined locked channel", func() bool {
		return !st.ChannelPasswordModal.Open && st.Session().OwnChannelID == lockedCh.ID
	})

	// 4. Multi-tab chat + ring buffer bounding + Poke card + Talking indicator.
	uiMu.Lock()
	sess := st.Session()
	st.ApplyEvent(service.Event{
		Name:      service.EventPoke,
		SessionID: sess.SessionID,
		At:        time.Now(),
		Payload: service.PokeEvent{
			SessionID:   sess.SessionID,
			InvokerID:   2,
			InvokerName: "Alice",
			Message:     "开黑啦",
		},
	})
	st.ApplyEvent(service.Event{
		Name:      service.EventClientTalkingChanged,
		SessionID: sess.SessionID,
		Payload: service.ClientTalkingChangedEvent{
			SessionID:  sess.SessionID,
			ClientID:   2,
			ClientName: "Alice",
			Talking:    true,
			Whispering: true,
		},
	})
	if !sess.Talkers[2].Talking || !sess.Talkers[2].Whispering {
		uiMu.Unlock()
		t.Fatalf("expected Alice talker state talking+whispering, got %+v", sess.Talkers[2])
	}
	if len(st.PendingToasts) == 0 || st.PendingToasts[len(st.PendingToasts)-1].ActionLabel != "回戳" {
		uiMu.Unlock()
		t.Fatalf("expected poke toast with 回戳 action, got %+v", st.PendingToasts)
	}

	// Test 500-message ring buffer cap on PM tab.
	pmTab := sess.EnsurePMTab(2, "aliceUID123=", "Alice")
	for i := 0; i < MaxChatMessagesPerTab+35; i++ {
		st.AppendMessage(sess, pmTab, ChatMessage{SenderID: 2, SenderName: "Alice", Text: "msg"})
	}
	if len(pmTab.Messages) != MaxChatMessagesPerTab {
		uiMu.Unlock()
		t.Fatalf("expected ring buffer cap %d, got %d", MaxChatMessagesPerTab, len(pmTab.Messages))
	}
	uiMu.Unlock()

	// 5. Voice mute / deafen toggles & Bookmark save current server.
	uiMu.Lock()
	if st.IsCurrentServerBookmarked() {
		uiMu.Unlock()
		t.Fatal("expected current server not bookmarked before saving")
	}
	st.ToggleInputMute()
	st.SaveCurrentServerAsBookmark()
	uiMu.Unlock()
	waitUntil("input muted and bookmark saved", func() bool {
		return st.Voice.InputMuted && len(st.Bookmarks) >= 1 && st.IsCurrentServerBookmarked()
	})
	// Toggle star off removes the bookmark and restores hollow star state.
	uiMu.Lock()
	st.ToggleCurrentServerBookmark()
	uiMu.Unlock()
	waitUntil("bookmark removed by toggle", func() bool {
		return !st.IsCurrentServerBookmarked() && len(st.Bookmarks) == 0
	})
	// Toggle star back on saves again.
	uiMu.Lock()
	st.ToggleCurrentServerBookmark()
	uiMu.Unlock()
	waitUntil("bookmark restored by toggle", func() bool {
		return st.IsCurrentServerBookmarked() && len(st.Bookmarks) == 1
	})

	// 6. Disconnect cleanly.
	uiMu.Lock()
	st.Disconnect()
	uiMu.Unlock()
	waitUntil("disconnected cleanly", func() bool {
		return !st.IsConnected() && st.ActiveSessionID == ""
	})
}

func TestFriendlyErrorPlainLanguage(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&service.Error{Code: service.ErrCodeTS3InvalidPassword}, "密码不正确，请重新输入"},
		{&service.Error{Code: service.ErrCodeTS3InvalidPrivilegeKey}, "权限密钥无效或已被使用"},
		{&service.Error{Code: service.ErrCodeTS3Flooding, RetryAfterMs: 2500}, "操作过于频繁，请 3 秒后再试"},
		{&service.Error{Code: service.ErrCodeTS3PermissionDenied}, "没有执行此操作的权限"},
		{&service.Error{Code: service.ErrCodeAudioUnavailable}, "未检测到可用音频设备"},
		{errors.New("raw internal err"), "操作未能完成，请稍后重试"},
	}
	for _, tc := range cases {
		if got := theme.FriendlyError(tc.err); got != tc.want {
			t.Errorf("FriendlyError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	// Ensure context cancellation is friendly.
	if got := theme.FriendlyError(&service.Error{Code: service.ErrCodeCanceled, Cause: context.Canceled}); got != "操作已取消" {
		t.Errorf("unexpected canceled copy: %q", got)
	}
}

func TestSwitchServerBookmarkFromConnectedSession(t *testing.T) {
	srv1 := ts3mock.Start(t)
	defer srv1.Close()
	srv2 := ts3mock.Start(t)
	defer srv2.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AudioLevelInterval:     20 * time.Millisecond,
		AllowCustomLicenseRoot: true,
		ServerStatsTTL:     -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	st := NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.Bootstrap()

	bridge := NewEventBridge(st)
	bridge.Start()
	defer bridge.Stop()

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	// 1. Connect to server 1 via QuickConnect.
	uiMu.Lock()
	st.QuickConnect.Address = srv1.Addr()
	st.QuickConnect.Nickname = "Switcher"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected to srv1", func() bool {
		return st.IsConnected() && !st.DefaultSession.Connecting && st.ActiveSessionID != ""
	})
	uiMu.Lock()
	firstSessID := st.ActiveSessionID
	uiMu.Unlock()

	// 2. Create a bookmark for server 2 while still connected to server 1, then switch to it.
	host2, port2 := splitHostPort(srv2.Addr())
	bmResp, err := app.Bookmark.Create(context.Background(), service.CreateBookmarkReq{
		Name:     "ServerTwo",
		Host:     host2,
		Port:     port2,
		Nickname: "Switcher2",
	})
	if err != nil {
		t.Fatalf("create bookmark: %v", err)
	}

	uiMu.Lock()
	st.ConnectBookmark(bmResp.ID)
	uiMu.Unlock()

	waitUntil("switched to srv2 cleanly while retaining srv1 tab as disconnected", func() bool {
		if !st.IsConnected() || st.DefaultSession.Connecting || st.ActiveSessionID == "" ||
			st.ActiveSessionID == firstSessID || st.Session().BookmarkID != bmResp.ID {
			return false
		}
		prev, ok := st.Sessions[firstSessID]
		return ok && prev.State == service.ConnectionStateDisconnected && len(st.SessionTabs()) == 2
	})
	uiMu.Lock()
	secondSessID := st.ActiveSessionID
	// 3. Selecting the retained disconnected tab displays it without breaking state; reconnecting reuses its tab slot.
	st.SelectSessionTab(firstSessID)
	if !st.HasSelectedSession() || st.IsConnected() || st.ActiveSessionID != firstSessID {
		uiMu.Unlock()
		t.Fatalf("expected retained disconnected tab %q to be selectable", firstSessID)
	}
	st.ReconnectSessionTab(firstSessID)
	if tabs := st.SessionTabs(); len(tabs) != 2 || tabs[0].SessionID != firstSessID || !tabs[0].Connecting {
		uiMu.Unlock()
		t.Fatalf("expected ReconnectSessionTab to reuse existing tab %q in-place while connecting, got %d tabs", firstSessID, len(tabs))
	}
	uiMu.Unlock()

	waitUntil("reconnected srv1 tab in place while retaining srv2 tab as disconnected", func() bool {
		if !st.IsConnected() || st.DefaultSession.Connecting || st.ActiveSessionID == "" || st.ActiveSessionID == secondSessID {
			return false
		}
		tabs := st.SessionTabs()
		srv2Tab, ok := st.Sessions[secondSessID]
		return ok && srv2Tab.State == service.ConnectionStateDisconnected && len(tabs) == 2 && tabs[0].SessionID == st.ActiveSessionID
	})

	// 4. Switching to a failing target disconnects cleanly while still retaining existing tabs.
	uiMu.Lock()
	st.ConnectBookmark("non-existent-bookmark")
	uiMu.Unlock()

	waitUntil("failed switch leaves disconnected state with tabs retained", func() bool {
		return !st.IsSessionActive() && !st.Session().Connecting && st.ActiveSessionID == "" &&
			len(st.SessionTabs()) == 2 &&
			len(st.PendingToasts) > 0 && st.PendingToasts[len(st.PendingToasts)-1].Title == "连接失败"
	})

	// 5. Closing a disconnected tab removes it immediately; reconnecting via bookmark succeeds (no ErrCodeAlreadyConnected).
	uiMu.Lock()
	st.CloseSessionTab(secondSessID)
	if len(st.SessionTabs()) != 1 {
		uiMu.Unlock()
		t.Fatalf("expected 1 retained tab after closing disconnected tab, got %d", len(st.SessionTabs()))
	}
	st.ConnectBookmark(bmResp.ID)
	uiMu.Unlock()

	waitUntil("reconnect to srv2 succeeds after failed switch", func() bool {
		// Ready can arrive before Connect finishes persisting bookmark metadata.
		return st.IsConnected() && !st.DefaultSession.Connecting && st.Session().BookmarkID == bmResp.ID && len(st.SessionTabs()) == 2
	})
}

func TestPrivilegeKeyAutoPromptAndRedeem(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	srv.SetAskForPrivilegeKey(true, "GUI-TOKEN-123")

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	st := NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.Bootstrap()

	bridge := NewEventBridge(st)
	bridge.Start()
	defer bridge.Stop()

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	uiMu.Lock()
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "TokenGuiUser"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("privilege key modal auto-opens on connect", func() bool {
		return st.IsConnected() && st.PrivilegeKeyModal.Open && st.PrivilegeKeyModal.FromServerHint && st.Session().Server.AskForPrivilegekey
	})

	// Empty submit shows inline validation error.
	uiMu.Lock()
	st.PrivilegeKeyModal.Token = "   "
	st.SubmitPrivilegeKeyModal()
	if st.PrivilegeKeyModal.Error != "请输入权限密钥" {
		uiMu.Unlock()
		t.Fatalf("unexpected empty error: %q", st.PrivilegeKeyModal.Error)
	}
	// Wrong key shows friendly error and keeps modal open.
	st.PrivilegeKeyModal.Token = "WRONG"
	st.SubmitPrivilegeKeyModal()
	uiMu.Unlock()

	waitUntil("invalid token error displayed", func() bool {
		return st.PrivilegeKeyModal.Open && !st.PrivilegeKeyModal.Submitting && st.PrivilegeKeyModal.Error == "权限密钥无效或已被使用"
	})

	// Valid key closes modal, clears token, clears AskForPrivilegekey flag, and shows success toast.
	uiMu.Lock()
	st.PrivilegeKeyModal.Token = "GUI-TOKEN-123"
	st.SubmitPrivilegeKeyModal()
	uiMu.Unlock()

	waitUntil("valid token redeems and closes modal", func() bool {
		return !st.PrivilegeKeyModal.Open && st.PrivilegeKeyModal.Token == "" && !st.Session().Server.AskForPrivilegekey
	})

	// Reconnect EventReady with AskForPrivilegekey=true must not re-open once already prompted for this session.
	uiMu.Lock()
	st.ApplyEvent(service.Event{
		Name:      service.EventReady,
		SessionID: st.ActiveSessionID,
		Payload: service.ReadyEvent{
			SessionID:   st.ActiveSessionID,
			OwnClientID: st.Session().OwnClientID,
			Server:      service.ServerSummaryDTO{Name: "Mock", AskForPrivilegekey: true},
			Reconnected: true,
		},
	})
	reopened := st.PrivilegeKeyModal.Open
	uiMu.Unlock()
	if reopened {
		t.Fatal("expected auto-reconnect EventReady not to re-open already-prompted privilege key modal")
	}
}

func TestBookmarkStarPersistsAcrossRestartAndNoNameConflict(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	cfgDir := t.TempDir()

	runSession := func(fn func(st *AppStore, waitUntil func(string, func() bool), uiMu *sync.Mutex)) {
		t.Helper()
		app, err := service.NewApp(service.AppOptions{
			ConfigDir:              cfgDir,
			DeviceManager:          ts3mock.NewAudioDeviceManager(),
			AllowCustomLicenseRoot: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close()

		var uiMu sync.Mutex
		st := NewAppStore(app)
		defer st.Shutdown()
		st.Dispatch = func(f func()) {
			uiMu.Lock()
			defer uiMu.Unlock()
			f()
		}
		st.Bootstrap()

		bridge := NewEventBridge(st)
		bridge.Start()
		defer bridge.Stop()

		waitUntil := func(desc string, cond func() bool) {
			t.Helper()
			deadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(deadline) {
				uiMu.Lock()
				ok := cond()
				uiMu.Unlock()
				if ok {
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Fatalf("timed out waiting for: %s", desc)
		}
		fn(st, waitUntil, &uiMu)
	}

	// 1. Save current server as bookmark, then simulate full app restart.
	var savedID string
	runSession(func(st *AppStore, waitUntil func(string, func() bool), uiMu *sync.Mutex) {
		uiMu.Lock()
		st.QuickConnect.Address = srv.Addr()
		st.QuickConnect.Nickname = "StarUser"
		st.QuickConnect.AutoReconnect = false
		st.ConnectQuick()
		uiMu.Unlock()
		waitUntil("initial quick connect", func() bool { return st.IsConnected() })

		uiMu.Lock()
		st.SaveCurrentServerAsBookmark()
		uiMu.Unlock()
		waitUntil("bookmark persisted", func() bool {
			return len(st.Bookmarks) == 1 && st.IsCurrentServerBookmarked()
		})
		uiMu.Lock()
		savedID = st.Bookmarks[0].ID
		uiMu.Unlock()
	})

	// 2. Restart and reconnect via Bookmark card -> ReadyEvent & ConnectResp carry Address & BookmarkID immediately.
	runSession(func(st *AppStore, waitUntil func(string, func() bool), uiMu *sync.Mutex) {
		uiMu.Lock()
		if len(st.Bookmarks) != 1 || st.Bookmarks[0].ID != savedID {
			uiMu.Unlock()
			t.Fatalf("expected persisted bookmark %q after restart, got %+v", savedID, st.Bookmarks)
		}
		st.ConnectBookmark(savedID)
		uiMu.Unlock()
		waitUntil("reconnected via bookmark with filled star and address", func() bool {
			return st.IsConnected() && st.IsCurrentServerBookmarked() &&
				st.Session().BookmarkID == savedID && st.Session().Address != ""
		})
		// Calling SaveCurrentServerAsBookmark when already bookmarked must not raise "already exists".
		uiMu.Lock()
		st.SaveCurrentServerAsBookmark()
		lastToast := ""
		if n := len(st.PendingToasts); n > 0 {
			lastToast = st.PendingToasts[n-1].Title
		}
		uiMu.Unlock()
		if lastToast != "当前服务器已在书签中" {
			t.Fatalf("expected already-bookmarked notice, got %q", lastToast)
		}
	})

	// 3. Restart and verify host normalization + duplicate-name disambiguation.
	runSession(func(st *AppStore, waitUntil func(string, func() bool), uiMu *sync.Mutex) {
		uiMu.Lock()
		// Create a conflicting-name bookmark pointing at a different host to test deduplication.
		st.QuickConnect.Address = srv.Addr()
		st.QuickConnect.Nickname = "StarUser2"
		st.QuickConnect.AutoReconnect = false
		st.ConnectQuick()
		uiMu.Unlock()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := st.IsConnected() && st.IsCurrentServerBookmarked() && st.IsBookmarkCurrent(st.Bookmarks[0])
			uiMu.Unlock()
			if ok {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		uiMu.Lock()
		if !(st.IsConnected() && st.IsCurrentServerBookmarked() && st.IsBookmarkCurrent(st.Bookmarks[0])) {
			t.Fatalf("quick reconnect failed match: connected=%v active=%q sessAddr=%q sessBm=%q bm=%+v err=%q toasts=%+v",
				st.IsConnected(), st.ActiveSessionID, st.Session().Address, st.Session().BookmarkID, st.Bookmarks, st.QuickConnect.Error, st.PendingToasts)
		}
		uiMu.Unlock()
	})

	// Direct check for trailing-dot host normalization and uniqueBookmarkName.
	st := &AppStore{
		Bookmarks: []service.BookmarkDTO{
			{ID: "bm-1", Name: "Mock TS3", Host: "voice.example.com.", Port: 9987},
		},
	}
	sess := &SessionState{Address: "VOICE.EXAMPLE.COM"}
	if !st.bookmarkMatchesSession(sess, st.Bookmarks[0]) {
		t.Fatal("expected trailing-dot and case-insensitive host match")
	}
	gotName := st.uniqueBookmarkName("Mock TS3", "127.0.0.1:10011")
	if gotName == "Mock TS3" {
		t.Fatalf("expected disambiguated bookmark name, got %q", gotName)
	}
}
