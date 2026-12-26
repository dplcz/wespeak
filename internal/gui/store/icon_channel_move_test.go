package store

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func makeIconPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 120, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIconBitmapCachingAndBuiltinSkip(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	const customID uint32 = 3456789012
	srv.SetIcon(customID, makeIconPNG(t, 16, 16))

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

	autoRec := false
	resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "IconStore",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatal(err)
	}
	uiMu.Lock()
	st.ActiveSessionID = resp.SessionID
	sess := st.SessionByID(resp.SessionID)
	sess.State = service.ConnectionStateConnected

	// Built-in TS3 icon IDs (<= 1000) never trigger network downloads.
	if bmp := st.IconBitmap(300); bmp != nil {
		uiMu.Unlock()
		t.Fatal("expected nil for built-in icon ID 300")
	}
	if sess.icons != nil && len(sess.icons.loading) != 0 {
		uiMu.Unlock()
		t.Fatal("built-in icon ID 300 should not enqueue a download")
	}

	// Custom icon triggers async load and returns nil on first call.
	if bmp := st.IconBitmap(customID); bmp != nil {
		uiMu.Unlock()
		t.Fatal("expected nil on initial async fetch")
	}
	uiMu.Unlock()

	deadline := time.Now().Add(3 * time.Second)
	loaded := false
	for time.Now().Before(deadline) {
		uiMu.Lock()
		if st.IconBitmap(customID) != nil {
			loaded = true
		}
		uiMu.Unlock()
		if loaded {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !loaded {
		t.Fatal("timed out waiting for custom icon bitmap to load")
	}

	// Missing icon caches negative entry with retry backoff.
	const missingID uint32 = 3456789099
	uiMu.Lock()
	_ = st.IconBitmap(missingID)
	uiMu.Unlock()
	deadline = time.Now().Add(3 * time.Second)
	negCached := false
	for time.Now().Before(deadline) {
		uiMu.Lock()
		entry, ok := sess.icons.entries[missingID]
		negCached = ok && entry.bitmap == nil && time.Now().Before(entry.retryAt)
		uiMu.Unlock()
		if negCached {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !negCached {
		t.Fatal("expected failed icon fetch to cache negative retry backoff")
	}

	// Disconnect reset preserves loaded icons while dropping failed backoff entries.
	uiMu.Lock()
	sess.State = service.ConnectionStateDisconnected
	st.resetSessionOperations(resp.SessionID, true)
	if sess.icons == nil || len(sess.icons.loading) != 0 {
		uiMu.Unlock()
		t.Fatal("expected icon cache retained with zero in-flight transfers on disconnect")
	}
	if _, hasFailed := sess.icons.entries[missingID]; hasFailed {
		uiMu.Unlock()
		t.Fatal("expected failed icon backoff entry pruned on disconnect")
	}
	if st.IconBitmap(customID) == nil {
		uiMu.Unlock()
		t.Fatal("expected loaded icon to stay visible while disconnected")
	}
	if st.IconBitmap(missingID) != nil || len(sess.icons.loading) != 0 {
		uiMu.Unlock()
		t.Fatal("expected disconnected icon lookup not to start network transfer")
	}
	// Closing session clears cached icons completely.
	st.resetSessionOperations(resp.SessionID, false)
	if sess.icons != nil {
		uiMu.Unlock()
		t.Fatal("expected icon cache to be cleared on session close")
	}
	uiMu.Unlock()
}

func TestChannelMoveHelpersAndModalActions(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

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
	bridge := NewEventBridge(st)
	bridge.Start()
	defer bridge.Stop()

	autoRec := false
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "MoveAdmin"
	st.QuickConnect.AutoReconnect = autoRec
	uiMu.Lock()
	st.ConnectQuick()
	uiMu.Unlock()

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
		t.Fatalf("timed out waiting for %s", desc)
	}

	waitUntil("connected with root channels", func() bool {
		return st.IsConnected() && len(st.Session().ChannelSiblings(0)) >= 4
	})

	uiMu.Lock()
	sess := st.Session()
	roots := sess.ChannelSiblings(0)
	if len(roots) < 4 {
		uiMu.Unlock()
		t.Fatalf("expected >= 4 root channels, got %d", len(roots))
	}
	second := roots[1]
	first := roots[0]
	_, upOrder, downOrder, canUp, canDown := sess.ChannelMoveNeighbors(second.ID)
	if !canUp || upOrder != 0 || !canDown || downOrder != roots[2].ID {
		uiMu.Unlock()
		t.Fatalf("unexpected neighbors for %d: upOrder=%d canUp=%v downOrder=%d canDown=%v", second.ID, upOrder, canUp, downOrder, canDown)
	}

	// Nudge second channel up to the top (order 0).
	st.MoveChannelStep(second, -1)
	uiMu.Unlock()

	waitUntil("second channel moved above first", func() bool {
		cur := st.Session().ChannelSiblings(0)
		return len(cur) >= 2 && cur[0].ID == second.ID && cur[1].ID == first.ID
	})

	// Modal reparents channel 3 beneath channel 2.
	uiMu.Lock()
	ch3 := st.Session().ChannelsByID[3]
	st.OpenMoveChannelModal(ch3)
	for _, choice := range st.Session().ChannelParentChoices(ch3.ID) {
		if choice.ID == ch3.ID {
			uiMu.Unlock()
			t.Fatal("ChannelParentChoices must exclude self")
		}
	}
	st.MoveChannelModal.ParentID = 2
	st.MoveChannelModal.OrderID = 0
	st.SubmitMoveChannelModal()
	uiMu.Unlock()

	waitUntil("channel 3 reparented under channel 2", func() bool {
		ch, ok := st.Session().ChannelsByID[3]
		return !st.MoveChannelModal.Open && ok && ch.ParentID == 2
	})

	// Verify subtree exclusion after reparenting.
	uiMu.Lock()
	for _, choice := range st.Session().ChannelParentChoices(2) {
		if choice.ID == 2 || choice.ID == 3 {
			uiMu.Unlock()
			t.Fatalf("ChannelParentChoices(2) leaked invalid parent %d", choice.ID)
		}
	}
	// Permission denied triggers friendly toast (same-parent reorder uses channeledit).
	st.PendingToasts = nil
	srv.InjectPermissionDenied("channeledit")
	st.MoveChannel(4, "Music", 0, 0)
	uiMu.Unlock()

	waitUntil("permission denied toast shown", func() bool {
		for _, toast := range st.PendingToasts {
			if toast.Type == "error" {
				return true
			}
		}
		return false
	})
}
