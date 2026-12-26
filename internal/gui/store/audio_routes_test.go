package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClassifyAudioRouteKindAndLabels(t *testing.T) {
	cases := []struct {
		id          string
		name        string
		wantKind    AudioRouteKind
		wantShort   string
		wantDisplay string
	}{
		{"earpiece", "听筒", AudioRouteEarpiece, "听筒", "听筒"},
		{"speaker", "扬声器", AudioRouteSpeaker, "扬声器", "扬声器"},
		{"bluetooth:7", "蓝牙耳机", AudioRouteBluetooth, "蓝牙", "蓝牙耳机"},
		{"bluetooth", "", AudioRouteBluetooth, "蓝牙", "蓝牙"},
		{"wired:3", "有线耳机", AudioRouteWired, "耳机", "有线耳机"},
		{"usb:5", "USB 耳机", AudioRouteWired, "耳机", "USB 耳机"},
		{"custom-1", "会议音箱扬声器", AudioRouteSpeaker, "扬声器", "会议音箱扬声器"},
		{"opaque-9", "外接听筒", AudioRouteEarpiece, "听筒", "外接听筒"},
		{"opaque-2", "AirPods 蓝牙", AudioRouteBluetooth, "蓝牙", "AirPods 蓝牙"},
		{"opaque-3", "桌面设备", AudioRouteOther, "桌面设备", "桌面设备"},
		{"opaque-4", "", AudioRouteOther, "音频输出", "音频输出"},
	}
	for _, tc := range cases {
		kind := ClassifyAudioRouteKind(tc.id, tc.name)
		if kind != tc.wantKind {
			t.Errorf("ClassifyAudioRouteKind(%q, %q) = %q, want %q", tc.id, tc.name, kind, tc.wantKind)
		}
		item := AudioRouteItem{ID: tc.id, Name: tc.name, Kind: kind}
		if got := item.ShortLabel(); got != tc.wantShort {
			t.Errorf("ShortLabel(%q, %q) = %q, want %q", tc.id, tc.name, got, tc.wantShort)
		}
		if got := item.DisplayLabel(); got != tc.wantDisplay {
			t.Errorf("DisplayLabel(%q, %q) = %q, want %q", tc.id, tc.name, got, tc.wantDisplay)
		}
	}
}

func TestAudioRoutesNilProviderSafe(t *testing.T) {
	st := &AppStore{}
	if st.HasAudioRoutes() {
		t.Fatal("expected HasAudioRoutes() == false with nil providers")
	}
	if _, ok := st.ActiveAudioRoute(); ok {
		t.Fatal("expected no active route with nil providers")
	}
	st.RefreshAudioRoutes()
	st.ToggleSpeakerRoute()
	st.SelectAudioRoute("speaker")
	st.OpenAudioRoutePicker()
	if st.AudioRoutes.PickerOpen {
		t.Fatal("picker must remain closed when route providers are nil")
	}
}

func TestAudioRoutesRefreshToggleAndPickerFlow(t *testing.T) {
	var (
		mu       sync.Mutex
		uiMu     sync.Mutex
		routes   []AudioRouteItem
		setCalls []string
		setDeadl time.Duration
	)
	routes = []AudioRouteItem{
		{ID: "earpiece", Name: "听筒", Kind: AudioRouteEarpiece, Active: true},
		{ID: "speaker", Name: "扬声器", Kind: AudioRouteSpeaker, Active: false},
		{ID: "", Name: "无效空设备", Kind: AudioRouteOther, Active: false},
		{ID: "speaker", Name: "扬声器", Kind: AudioRouteSpeaker, Active: false},
	}

	st := &AppStore{}
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.ListAudioRoutes = func(ctx context.Context) ([]AudioRouteItem, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("ListAudioRoutes expected context with deadline")
		}
		mu.Lock()
		defer mu.Unlock()
		cp := make([]AudioRouteItem, len(routes))
		copy(cp, routes)
		return cp, nil
	}
	st.SetAudioRoute = func(ctx context.Context, id string) error {
		d, ok := ctx.Deadline()
		if !ok {
			t.Error("SetAudioRoute expected context with deadline")
		}
		mu.Lock()
		setDeadl = time.Until(d)
		setCalls = append(setCalls, id)
		for i := range routes {
			routes[i].Active = routes[i].ID == id
		}
		mu.Unlock()
		return nil
	}

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	// 1. Refresh deduplicates and skips empty IDs.
	uiMu.Lock()
	st.RefreshAudioRoutes()
	uiMu.Unlock()

	waitUntil("initial 2 routes loaded", func() bool {
		return st.AudioRoutes.Loaded && !st.AudioRoutes.Loading && len(st.AudioRoutes.Routes) == 2
	})
	if !st.HasAudioRoutes() {
		t.Fatal("expected HasAudioRoutes() == true")
	}

	// 2. Two-route ToggleSpeakerRoute switches earpiece -> speaker instantly.
	uiMu.Lock()
	st.ToggleSpeakerRoute()
	uiMu.Unlock()

	waitUntil("switched to speaker", func() bool {
		active, ok := st.ActiveAudioRoute()
		return !st.AudioRoutes.Switching && ok && active.ID == "speaker" && active.Active
	})
	if setDeadl < 30*time.Second {
		t.Fatalf("expected long permission-safe SetAudioRoute timeout, got %v", setDeadl)
	}

	// 3. Toggling again switches speaker -> earpiece.
	uiMu.Lock()
	st.ToggleSpeakerRoute()
	uiMu.Unlock()

	waitUntil("switched back to earpiece", func() bool {
		active, ok := st.ActiveAudioRoute()
		return !st.AudioRoutes.Switching && ok && active.ID == "earpiece" && active.Active
	})

	// 4. Hotplugging a Bluetooth headset (3 routes) makes ToggleSpeakerRoute open picker sheet.
	mu.Lock()
	routes = []AudioRouteItem{
		{ID: "earpiece", Name: "听筒", Kind: AudioRouteEarpiece, Active: true},
		{ID: "speaker", Name: "扬声器", Kind: AudioRouteSpeaker, Active: false},
		{ID: "bluetooth:7", Name: "蓝牙耳机", Kind: AudioRouteBluetooth, Active: false},
	}
	prevCalls := len(setCalls)
	mu.Unlock()

	uiMu.Lock()
	st.RefreshAudioRoutes()
	uiMu.Unlock()

	waitUntil("hotplug 3 routes loaded", func() bool {
		return !st.AudioRoutes.Loading && len(st.AudioRoutes.Routes) == 3
	})

	uiMu.Lock()
	st.ToggleSpeakerRoute()
	pickerOpen := st.AudioRoutes.PickerOpen
	uiMu.Unlock()

	if !pickerOpen {
		t.Fatal("expected ToggleSpeakerRoute with 3 routes to open picker sheet")
	}
	mu.Lock()
	afterPickerCalls := len(setCalls)
	mu.Unlock()
	if afterPickerCalls != prevCalls {
		t.Fatalf("expected no SetAudioRoute call when opening 3-route picker, got %d -> %d", prevCalls, afterPickerCalls)
	}

	// 5. Selecting the already-active route closes picker without an RPC.
	uiMu.Lock()
	st.SelectAudioRoute("earpiece")
	pickerOpen = st.AudioRoutes.PickerOpen
	uiMu.Unlock()
	if pickerOpen {
		t.Fatal("expected selecting already-active route to close picker")
	}
	mu.Lock()
	if len(setCalls) != prevCalls {
		t.Fatalf("expected no SetAudioRoute call for already-active route, got %v", setCalls)
	}
	mu.Unlock()

	// 6. Selecting Bluetooth switches route and closes picker.
	uiMu.Lock()
	st.OpenAudioRoutePicker()
	st.SelectAudioRoute("bluetooth:7")
	uiMu.Unlock()

	waitUntil("switched to bluetooth", func() bool {
		active, ok := st.ActiveAudioRoute()
		return !st.AudioRoutes.Switching && !st.AudioRoutes.PickerOpen && ok && active.ID == "bluetooth:7"
	})
}

func TestAudioRoutesSwitchErrorAndStaleRefreshAndClear(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantText string
		banToken string
	}{
		{"bt_perm", errors.New("MissingPermission: BLUETOOTH_CONNECT denied"), "蓝牙设备权限", "BLUETOOTH_CONNECT"},
		{"rejected", errors.New(`android route switch to "usb:5" rejected`), "无法切换", "rejected"},
		{"timeout", context.DeadlineExceeded, "超时", "deadline"},
		{"generic", errors.New("binder dead"), "切换音频输出失败", "binder"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var uiMu sync.Mutex
			st := &AppStore{}
			st.Dispatch = func(fn func()) {
				uiMu.Lock()
				defer uiMu.Unlock()
				fn()
			}
			st.AudioRoutes.Routes = []AudioRouteItem{
				{ID: "earpiece", Name: "听筒", Kind: AudioRouteEarpiece, Active: true},
				{ID: "bluetooth:7", Name: "蓝牙耳机", Kind: AudioRouteBluetooth},
			}
			st.ListAudioRoutes = func(context.Context) ([]AudioRouteItem, error) {
				return st.AudioRoutes.Routes, nil
			}
			st.SetAudioRoute = func(context.Context, string) error {
				return tc.err
			}

			uiMu.Lock()
			st.SelectAudioRoute("bluetooth:7")
			uiMu.Unlock()

			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				uiMu.Lock()
				done := !st.AudioRoutes.Switching
				uiMu.Unlock()
				if done {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}

			uiMu.Lock()
			gotErr := st.AudioRoutes.Error
			pending := st.AudioRoutes.PendingID
			toasts := len(st.PendingToasts)
			active, _ := st.ActiveAudioRoute()
			uiMu.Unlock()

			if pending != "" {
				t.Fatalf("expected PendingID cleared, got %q", pending)
			}
			if !strings.Contains(gotErr, tc.wantText) {
				t.Fatalf("error text = %q, want substring %q", gotErr, tc.wantText)
			}
			if strings.Contains(strings.ToLower(gotErr), strings.ToLower(tc.banToken)) {
				t.Fatalf("error text %q leaked technical token %q", gotErr, tc.banToken)
			}
			if toasts != 1 {
				t.Fatalf("expected 1 error toast, got %d", toasts)
			}
			if active.ID != "earpiece" {
				t.Fatalf("active route should stay earpiece on failure, got %q", active.ID)
			}
		})
	}

	// Verify ClearAudioRouteProviders discards late in-flight refreshes.
	t.Run("stale_and_clear", func(t *testing.T) {
		release := make(chan struct{})
		started := make(chan struct{})
		var uiMu sync.Mutex
		st := &AppStore{}
		st.Dispatch = func(fn func()) {
			uiMu.Lock()
			defer uiMu.Unlock()
			fn()
		}
		st.ListAudioRoutes = func(context.Context) ([]AudioRouteItem, error) {
			close(started)
			<-release
			return []AudioRouteItem{{ID: "speaker", Name: "扬声器", Kind: AudioRouteSpeaker, Active: true}}, nil
		}
		st.SetAudioRoute = func(context.Context, string) error { return nil }

		uiMu.Lock()
		st.RefreshAudioRoutes()
		uiMu.Unlock()

		<-started
		uiMu.Lock()
		st.ClearAudioRouteProviders()
		uiMu.Unlock()
		close(release)
		time.Sleep(50 * time.Millisecond)

		uiMu.Lock()
		defer uiMu.Unlock()
		if st.ListAudioRoutes != nil || st.SetAudioRoute != nil {
			t.Fatal("expected providers cleared")
		}
		if len(st.AudioRoutes.Routes) != 0 || st.AudioRoutes.Loaded {
			t.Fatalf("expected late refresh ignored after clear, got %+v", st.AudioRoutes)
		}
	})
}

func TestAudioRoutesTransientRefreshErrorKeepsExistingRoutes(t *testing.T) {
	var uiMu sync.Mutex
	st := &AppStore{}
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.AudioRoutes.Routes = []AudioRouteItem{
		{ID: "earpiece", Name: "听筒", Kind: AudioRouteEarpiece, Active: true},
		{ID: "speaker", Name: "扬声器", Kind: AudioRouteSpeaker},
	}
	st.ListAudioRoutes = func(context.Context) ([]AudioRouteItem, error) {
		return nil, errors.New("temporary error")
	}
	st.SetAudioRoute = func(context.Context, string) error { return nil }

	uiMu.Lock()
	st.RefreshAudioRoutes()
	uiMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		uiMu.Lock()
		done := !st.AudioRoutes.Loading
		uiMu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	uiMu.Lock()
	defer uiMu.Unlock()
	if len(st.AudioRoutes.Routes) != 2 {
		t.Fatalf("expected existing routes retained on transient refresh error, got %+v", st.AudioRoutes.Routes)
	}
	if len(st.PendingToasts) != 0 {
		t.Fatalf("expected silent background refresh failure, got toasts %+v", st.PendingToasts)
	}
}
