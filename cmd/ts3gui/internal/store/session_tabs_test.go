package store

import (
	"sync"
	"testing"
	"time"

	"ts3client/cmd/ts3gui/internal/theme"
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
		{5 * 1024 * 1024 / 2, "2.50 MB"},
		{1024 * 1024 * 1024, "1.00 GB"},
		{3 * 1024 * 1024 * 1024 / 2, "1.50 GB"},
		{1024 * 1024 * 1024 * 1024, "1.00 TB"},
	}
	for _, tc := range cases {
		if got := theme.FormatBytes(tc.in); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCloseConnectedSessionTabRemovesTabWithoutGhost(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:          t.TempDir(),
		DeviceManager:      ts3mock.NewAudioDeviceManager(),
		AudioLevelInterval: 20 * time.Millisecond,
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
	st.QuickConnect.Nickname = "CloseTabTester"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected to server", func() bool {
		return st.IsConnected() && st.ActiveSessionID != "" && len(st.SessionTabs()) == 1
	})

	uiMu.Lock()
	sessID := st.ActiveSessionID
	st.CloseSessionTab(sessID)
	if len(st.SessionTabs()) != 0 || st.ActiveSessionID != "" {
		uiMu.Unlock()
		t.Fatalf("expected closed tab to be removed immediately, tabs=%d active=%q", len(st.SessionTabs()), st.ActiveSessionID)
	}
	uiMu.Unlock()

	// Wait for backend disconnect + EventDisconnected / EventConnectionStateChanged to drain.
	time.Sleep(250 * time.Millisecond)

	// Explicitly inject late disconnect/state events to verify closed tombstones block resurrection.
	uiMu.Lock()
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
	active := st.ActiveSessionID
	uiMu.Unlock()

	if len(tabs) != 0 || active != "" {
		t.Fatalf("expected zero tabs after closing connected tab and draining late events, got tabs=%d active=%q", len(tabs), active)
	}
}

func TestDisconnectSessionTabRetainsTabAndTrafficBytes(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:          t.TempDir(),
		DeviceManager:      ts3mock.NewAudioDeviceManager(),
		AudioLevelInterval: 20 * time.Millisecond,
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
	st.QuickConnect.Nickname = "ManualDiscTester"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected and initial traffic bytes recorded", func() bool {
		sess := st.Session()
		return st.IsConnected() && sess.SessionID != "" && sess.BytesSentTotal > 0 && sess.BytesRecvTotal > 0
	})

	uiMu.Lock()
	sessID := st.ActiveSessionID
	origTitle := st.Session().DisplayTitle()
	st.DisconnectSessionTab(sessID)
	uiMu.Unlock()

	waitUntil("disconnected while retaining and keeping tab selected", func() bool {
		sess := st.ExistingSession(sessID)
		return sess != nil &&
			sess.State == service.ConnectionStateDisconnected &&
			st.ActiveSessionID == sessID &&
			len(st.SessionTabs()) == 1
	})

	// Let any trailing EventDisconnected settle and verify the tab stays focused with its title and byte stats.
	time.Sleep(150 * time.Millisecond)
	uiMu.Lock()
	sess := st.ExistingSession(sessID)
	if sess == nil || st.ActiveSessionID != sessID {
		uiMu.Unlock()
		t.Fatalf("expected tab %q to remain selected after manual disconnect, active=%q", sessID, st.ActiveSessionID)
	}
	if sess.DisplayTitle() != origTitle || sess.DisplayTitle() == "连接中…" {
		uiMu.Unlock()
		t.Fatalf("expected preserved server title %q, got %q", origTitle, sess.DisplayTitle())
	}
	if sess.BytesSentTotal == 0 || sess.BytesRecvTotal == 0 {
		uiMu.Unlock()
		t.Fatalf("expected recorded sent/recv bytes to persist after disconnect, got sent=%d recv=%d", sess.BytesSentTotal, sess.BytesRecvTotal)
	}

	// Reconnecting from the retained tab should succeed in place.
	st.ReconnectSessionTab(sessID)
	uiMu.Unlock()

	waitUntil("reconnected retained tab in place", func() bool {
		return st.IsConnected() && len(st.SessionTabs()) == 1 && st.ActiveSessionID != ""
	})
}
