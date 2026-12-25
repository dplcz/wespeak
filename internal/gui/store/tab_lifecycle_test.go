package store

import (
	"context"
	"sync"
	"testing"
	"time"

	"ts3client/internal/gui/theme"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestFormatBytesUnitConversion(t *testing.T) {
	cases := []struct {
		in   uint64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1024 * 1024, "1.00 MB"},
		{2*1024*1024 + 512*1024, "2.50 MB"},
		{1024 * 1024 * 1024, "1.00 GB"},
		{1024 * 1024 * 1024 * 1024, "1.00 TB"},
	}
	for _, tc := range cases {
		if got := theme.FormatBytes(tc.in); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCloseConnectedTabRemovesTabWithoutGhostResurrection(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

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
	defer st.WaitPrefs()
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

	// 1. Connect to mock server and wait until initial connection stats record sent/received bytes.
	uiMu.Lock()
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "CloseTabUser"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected with non-zero sent/recv byte totals", func() bool {
		if !st.IsConnected() || st.ActiveSessionID == "" {
			return false
		}
		sess := st.Session()
		return sess.BytesSentTotal > 0 && sess.BytesRecvTotal > 0
	})

	uiMu.Lock()
	sessID := st.ActiveSessionID
	st.CloseSessionTab(sessID)
	uiMu.Unlock()

	// 2. Wait for backend disconnect to complete and verify no ghost "连接中…" tab is resurrected.
	waitUntil("backend disconnected after closing connected tab", func() bool {
		resp, err := app.Connection.GetState(context.Background(), service.GetStateReq{})
		return err == nil && !resp.Connected && resp.State == service.ConnectionStateDisconnected
	})
	// Allow any queued bridge events to flush.
	time.Sleep(80 * time.Millisecond)

	uiMu.Lock()
	// Also simulate late out-of-order state/disconnect events for the closed sessionID.
	st.ApplyEvent(service.Event{
		Name:      service.EventConnectionStateChanged,
		SessionID: sessID,
		Payload: service.ConnectionStateChangedEvent{
			SessionID: sessID,
			OldState:  service.ConnectionStateConnected,
			NewState:  service.ConnectionStateDisconnected,
		},
	})
	st.ApplyEvent(service.Event{
		Name:      service.EventDisconnected,
		SessionID: sessID,
		Payload: service.DisconnectedEvent{
			SessionID: sessID,
			Voluntary: true,
		},
	})
	tabs := st.SessionTabs()
	activeID := st.ActiveSessionID
	closed := st.IsSessionClosed(sessID)
	uiMu.Unlock()

	if !closed {
		t.Fatalf("expected session %q to be marked closed", sessID)
	}
	if activeID != "" {
		t.Fatalf("expected ActiveSessionID to return to welcome hub (empty), got %q", activeID)
	}
	if len(tabs) != 0 {
		t.Fatalf("expected closed connected tab to be removed with 0 tabs remaining, got %d (first title=%q state=%q)",
			len(tabs), tabs[0].DisplayTitle(), tabs[0].State)
	}
}

func TestDisconnectSessionTabRetainsTabAndCumulativeBytes(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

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
	defer st.WaitPrefs()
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

	uiMu.Lock()
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "ManualDiscUser"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected with traffic stats", func() bool {
		return st.IsConnected() && st.ActiveSessionID != "" &&
			st.Session().BytesSentTotal > 0 && st.Session().BytesRecvTotal > 0
	})

	// Ensure we test moving to a different permanent channel before manual disconnect
	// (avoiding temporary Session1Only channel 99, which disappears on reconnect).
	var targetChID uint64
	uiMu.Lock()
	for id, ch := range st.Session().ChannelsByID {
		if id != st.Session().OwnChannelID && id != 0 && !ch.HasPassword && ch.ChannelType == "permanent" {
			if targetChID == 0 || id < targetChID {
				targetChID = id
			}
		}
	}
	uiMu.Unlock()
	if targetChID != 0 {
		uiMu.Lock()
		st.JoinChannel(targetChID, "")
		uiMu.Unlock()
		waitUntil("joined target channel before disconnect", func() bool {
			return st.Session().OwnChannelID == targetChID
		})
	}

	uiMu.Lock()
	sessID := st.ActiveSessionID
	prevChID := st.Session().OwnChannelID
	serverTitle := st.Session().DisplayTitle()
	st.DisconnectSessionTab(sessID)
	uiMu.Unlock()

	waitUntil("tab disconnected while staying selected and retaining title + bytes", func() bool {
		sess, ok := st.Sessions[sessID]
		return ok && sess != nil &&
			sess.State == service.ConnectionStateDisconnected &&
			st.ActiveSessionID == sessID &&
			len(st.SessionTabs()) == 1 &&
			sess.DisplayTitle() == serverTitle &&
			sess.BytesSentTotal > 0 && sess.BytesRecvTotal > 0
	})

	// Ensure backend is truly disconnected too.
	resp, err := app.Connection.GetState(context.Background(), service.GetStateReq{})
	if err != nil || resp.Connected {
		t.Fatalf("expected backend disconnected after DisconnectSessionTab, got (%+v, %v)", resp, err)
	}

	// Reconnecting manually from the retained tab succeeds in-place without duplicating tabs
	// and enters the server's default channel (1) instead of restoring the previous channel.
	uiMu.Lock()
	st.ReconnectSessionTab(sessID)
	uiMu.Unlock()

	waitUntil("reconnected retained tab in place on default channel", func() bool {
		return st.IsConnected() && st.ActiveSessionID != "" && len(st.SessionTabs()) == 1 &&
			st.Session().OwnChannelID == 1
	})
	uiMu.Lock()
	reconnectedChID := st.Session().OwnChannelID
	uiMu.Unlock()
	if prevChID != 0 && prevChID != 1 && reconnectedChID == prevChID {
		t.Fatalf("expected manual reconnect to enter default channel 1 instead of previous channel %d", prevChID)
	}
}

func TestFailedConnectDoesNotCreateGhostTab(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: mockAudio,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	st := NewAppStore(app)
	defer st.WaitPrefs()

	const ghostID = "sess-failed-connect"
	st.ApplyEvent(service.Event{
		Name:      service.EventConnectionStateChanged,
		SessionID: ghostID,
		Payload: service.ConnectionStateChangedEvent{
			SessionID: ghostID,
			OldState:  service.ConnectionStateDisconnected,
			NewState:  service.ConnectionStateConnecting,
		},
	})
	st.ApplyEvent(service.Event{
		Name:      service.EventConnectionStateChanged,
		SessionID: ghostID,
		Payload: service.ConnectionStateChangedEvent{
			SessionID: ghostID,
			OldState:  service.ConnectionStateConnecting,
			NewState:  service.ConnectionStateDisconnected,
		},
	})
	st.ApplyEvent(service.Event{
		Name:      service.EventDisconnected,
		SessionID: ghostID,
		Payload: service.DisconnectedEvent{
			SessionID:     ghostID,
			WillReconnect: false,
		},
	})

	if tabs := st.SessionTabs(); len(tabs) != 0 {
		t.Fatalf("expected 0 tabs after failed connect events, got %d", len(tabs))
	}
	if st.ActiveSessionID != "" {
		t.Fatalf("expected empty ActiveSessionID after failed connect, got %q", st.ActiveSessionID)
	}
}

func TestAutoReconnectResetsPerTabTrafficBytes(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: mockAudio,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	st := NewAppStore(app)
	defer st.WaitPrefs()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}

	const sessID = "sess-auto-reconnect"
	uiMu.Lock()
	sess := st.SessionByID(sessID)
	sess.RecordStats(service.ConnectionStatsDTO{
		SessionID: sessID,
		Connected: true,
		Local: service.LocalTransportStatsDTO{
			PingMs:          28.5,
			BytesSentSpeech: 4096,
			BytesRecvSpeech: 8192,
		},
	})
	if sess.BytesSentTotal != 4096 || sess.BytesRecvTotal != 8192 || len(sess.PingHistory) == 0 {
		uiMu.Unlock()
		t.Fatalf("expected seeded stats before reconnect, got sent=%d recv=%d pings=%d",
			sess.BytesSentTotal, sess.BytesRecvTotal, len(sess.PingHistory))
	}

	st.ApplyEvent(service.Event{
		Name:      service.EventReady,
		SessionID: sessID,
		Payload: service.ReadyEvent{
			SessionID:   sessID,
			Reconnected: true,
			Server:      service.ServerSummaryDTO{Name: "Test TS3"},
		},
	})
	st.stopStatsPolling()

	sent := sess.BytesSentTotal
	recv := sess.BytesRecvTotal
	latest := sess.LatestStats
	pings := len(sess.PingHistory)
	uiMu.Unlock()

	if sent != 0 || recv != 0 || latest != nil || pings != 0 {
		t.Fatalf("expected auto-reconnect EventReady to reset traffic stats, got sent=%d recv=%d latest=%v pings=%d",
			sent, recv, latest, pings)
	}
}
