package store

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newHostMediaTestStore(t *testing.T) (*AppStore, chan func()) {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	uiCh := make(chan func(), 32)
	st := NewAppStore(app)
	st.Dispatch = func(fn func()) { uiCh <- fn }
	t.Cleanup(st.Shutdown)
	return st, uiCh
}

func drainUntil(t *testing.T, uiCh chan func(), cond func() bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for !cond() {
		select {
		case fn := <-uiCh:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for async UI dispatch condition")
		}
	}
}

func TestParseSafeHTTPURLRejectsUserinfo(t *testing.T) {
	rejected := []string{
		"https://user:pass@example.com/banner.png",
		"http://admin@example.com/",
		"https://evil.com:443@example.com/x",
	}
	for _, raw := range rejected {
		if got, ok := ValidateBBCodeURL(raw); ok {
			t.Fatalf("expected userinfo URL %q to be rejected, got %q", raw, got)
		}
		if got, ok := ValidateBBCodeImageURL(raw); ok {
			t.Fatalf("expected userinfo image URL %q to be rejected, got %q", raw, got)
		}
	}
}

func TestHostMessageEventsAndPrivilegeKeyDeferral(t *testing.T) {
	st, _ := newHostMediaTestStore(t)

	// 1. Log mode writes to activity feed and deduplicates identical reconnect message.
	st.ApplyEvent(service.Event{
		Name: service.EventReady,
		Payload: service.ReadyEvent{
			SessionID: "sess-log",
			Server: service.ServerSummaryDTO{
				Name:            "LogSrv",
				HostMessageMode: "log",
				HostMessage:     "Line 1\n  Line 2",
			},
		},
	})
	sessLog := st.SessionByID("sess-log")
	countLog := func() int {
		n := 0
		for _, a := range sessLog.ActivityFeed {
			if a.Summary == "服务器公告：Line 1 Line 2" {
				n++
			}
		}
		return n
	}
	if got := countLog(); got != 1 {
		t.Fatalf("expected 1 log entry, got %d (%+v)", got, sessLog.ActivityFeed)
	}
	// Identical reconnect should not duplicate.
	st.ApplyEvent(service.Event{
		Name: service.EventReady,
		Payload: service.ReadyEvent{
			SessionID:   "sess-log",
			Reconnected: true,
			Server: service.ServerSummaryDTO{
				Name:            "LogSrv",
				HostMessageMode: "log",
				HostMessage:     "Line 1\n  Line 2",
			},
		},
	})
	if got := countLog(); got != 1 {
		t.Fatalf("expected identical reconnect log to be deduplicated, got %d", got)
	}

	// 2. Modal mode + AskForPrivilegekey defers privilege key modal until dismissed.
	st.ApplyEvent(service.Event{
		Name: service.EventReady,
		Payload: service.ReadyEvent{
			SessionID: "sess-modal",
			Server: service.ServerSummaryDTO{
				Name:               "ModalSrv",
				HostMessageMode:    "modal",
				HostMessage:        "Read rules first",
				AskForPrivilegekey: true,
			},
		},
	})
	if !st.HostMessageModal.Open || st.HostMessageModal.IsQuit || !st.HostMessageModal.DeferredPrivilegeKey {
		t.Fatalf("expected modal with DeferredPrivilegeKey=true, got %+v", st.HostMessageModal)
	}
	if st.PrivilegeKeyModal.Open {
		t.Fatal("PrivilegeKeyModal must wait until HostMessageModal is closed")
	}
	st.CloseHostMessageModal()
	if !st.PrivilegeKeyModal.Open || st.PrivilegeKeyModal.SessionID != "sess-modal" {
		t.Fatalf("expected deferred PrivilegeKeyModal to open on dismiss, got %+v", st.PrivilegeKeyModal)
	}
	st.ClosePrivilegeKeyModal()

	// 3. Mid-session EventServerUpdated switching to modalquit must never open modal or disconnect.
	st.ApplyEvent(service.Event{
		Name: service.EventServerUpdated,
		Payload: service.ServerUpdatedEvent{
			SessionID: "sess-modal",
			Edited:    true,
			Server: service.ServerSummaryDTO{
				Name:            "ModalSrv",
				HostMessageMode: "modalquit",
				HostMessage:     "Should not kick now",
			},
		},
	})
	if st.HostMessageModal.Open || !st.IsConnected() {
		t.Fatalf("EventServerUpdated must not open modal or disconnect (modal=%+v connected=%v)", st.HostMessageModal, st.IsConnected())
	}

	// 4. DisconnectedEvent with HostMessageQuit=true opens quit modal without warning toast.
	st.PendingToasts = nil
	st.ApplyEvent(service.Event{
		Name: service.EventDisconnected,
		Payload: service.DisconnectedEvent{
			SessionID:       "sess-modal",
			Reason:          "Clientdisconnect",
			ServerName:      "ModalSrv",
			ReasonMessage:   "Closed on reconnect",
			HostMessageQuit: true,
			Voluntary:       false,
			WillReconnect:   false,
		},
	})
	if !st.HostMessageModal.Open || !st.HostMessageModal.IsQuit || st.HostMessageModal.Message != "Closed on reconnect" {
		t.Fatalf("expected quit modal on HostMessageQuit disconnect, got %+v", st.HostMessageModal)
	}
	if len(st.PendingToasts) != 0 {
		t.Fatalf("expected no generic warning toast on modalquit, got %+v", st.PendingToasts)
	}
}

func TestHostMessageModalImageLoadsWhileDisconnected(t *testing.T) {
	st, uiCh := newHostMediaTestStore(t)
	pngData := makeTestPNG(t, 120, 60)
	st.bbcodeImageClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "image/png")
			_, _ = rec.Write(pngData)
			return rec.Result(), nil
		}),
	}

	const imgURL = "https://cdn.example.com/quit-banner.png"
	if res := st.HostMessageBBCodeImage(imgURL); res.Status != RemoteImageIdle {
		t.Fatalf("expected Idle when modal closed, got %v", res.Status)
	}
	if st.IsConnected() {
		t.Fatal("test precondition expects disconnected store")
	}

	st.OpenHostMessageModal("", "Gate", "[img]"+imgURL+"[/img]", true, false)
	if res := st.HostMessageBBCodeImage(imgURL); res.Status != RemoteImageLoading {
		t.Fatalf("expected Loading for modalquit image while disconnected, got %v", res.Status)
	}
	drainUntil(t, uiCh, func() bool {
		return st.HostMessageBBCodeImage(imgURL).Status == RemoteImageReady
	})
	if st.HostMessageBBCodeImage(imgURL).Bitmap == nil {
		t.Fatal("expected decoded bitmap for modalquit image")
	}

	st.CloseHostMessageModal()
	if st.HostMessageModal.images != nil {
		t.Fatal("expected modal image cache to be released on close")
	}
	if res := st.HostMessageBBCodeImage(imgURL); res.Status != RemoteImageIdle {
		t.Fatalf("expected Idle after modal close, got %v", res.Status)
	}
}

func TestHostBannerAndButtonMediaLifecycle(t *testing.T) {
	if got := clampBannerRefreshInterval(0); got != 0 {
		t.Fatalf("expected 0 interval, got %v", got)
	}
	if got := clampBannerRefreshInterval(5); got != MinHostBannerRefreshInterval {
		t.Fatalf("expected min clamp %v for 5s, got %v", MinHostBannerRefreshInterval, got)
	}
	if got := clampBannerRefreshInterval(60); got != 60*time.Second {
		t.Fatalf("expected 60s, got %v", got)
	}

	st, uiCh := newHostMediaTestStore(t)
	var failNext atomic.Bool
	bannerPNG := makeTestPNG(t, 800, 120)
	buttonPNG := makeTestPNG(t, 48, 48)
	st.bbcodeImageClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if failNext.Load() {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: http.NoBody}, nil
			}
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "image/png")
			if req.URL.Path == "/btn.png" {
				_, _ = rec.Write(buttonPNG)
			} else {
				_, _ = rec.Write(bannerPNG)
			}
			return rec.Result(), nil
		}),
	}

	sess := st.SessionByID("sess-media")
	st.ActiveSessionID = "sess-media"
	sess.State = service.ConnectionStateConnected
	sess.Server = service.ServerSummaryDTO{
		HostBannerGfxURL:         "https://cdn.example.com/banner.png",
		HostBannerGfxIntervalSec: 1, // must clamp to 30s
		HostButtonGfxURL:         "https://cdn.example.com/btn.png",
	}

	st.SyncHostMedia(sess)
	if sess.hostMedia == nil || sess.hostMedia.bannerInterval != MinHostBannerRefreshInterval {
		t.Fatalf("expected clamped banner interval %v, got %+v", MinHostBannerRefreshInterval, sess.hostMedia)
	}
	drainUntil(t, uiCh, func() bool {
		return st.HostBannerMedia(sess).Status == RemoteImageReady && st.HostButtonMedia(sess).Status == RemoteImageReady
	})

	// Failed background refresh keeps the previously decoded banner bitmap to avoid flicker.
	prevBmp := st.HostBannerMedia(sess).Bitmap
	failNext.Store(true)
	st.fetchHostMediaSlot(sess, sess.hostMedia, &sess.hostMedia.banner, maxHostBannerRenderedW, maxHostBannerRenderedH, true)
	drainUntil(t, uiCh, func() bool {
		return !sess.hostMedia.banner.loading
	})
	if st.HostBannerMedia(sess).Bitmap != prevBmp || st.HostBannerMedia(sess).Status != RemoteImageReady {
		t.Fatal("failed background refresh must preserve previous decoded banner bitmap")
	}

	// Blocked loopback URL never attempts network I/O.
	sess.Server.HostBannerGfxURL = "http://127.0.0.1:9999/secret.png"
	st.SyncHostMedia(sess)
	if st.HostBannerMedia(sess).Status != RemoteImageBlocked {
		t.Fatalf("expected RemoteImageBlocked for loopback banner URL, got %v", st.HostBannerMedia(sess).Status)
	}

	// Disconnect clears host media state and cancels refresh timer.
	st.markSessionDisconnected("sess-media")
	if sess.hostMedia != nil {
		t.Fatal("expected hostMedia cleared on disconnect")
	}
}
