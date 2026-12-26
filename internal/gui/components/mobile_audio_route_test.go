package components

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newMobileAudioRouteTestStore(t *testing.T) (*store.AppStore, chan func()) {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	st := store.NewAppStore(app)
	st.PhoneMode = true
	st.ActivePage = store.PageWorkspace
	st.ActiveSessionID = "s1"
	sess := st.SessionByID("s1")
	sess.State = service.ConnectionStateConnected
	sess.Server.Name = "测试语音频道"

	posted := make(chan func(), 8)
	st.Dispatch = func(fn func()) { posted <- fn }
	return st, posted
}

func drainPostedUI(t *testing.T, posted chan func()) {
	t.Helper()
	select {
	case fn := <-posted:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for dispatched UI callback")
	}
}

func settleFrames(view *ui.Tester) {
	for range 45 {
		view.Advance(16 * time.Millisecond)
		view.Frame()
	}
}

func TestMobileAudioRouteHiddenStates(t *testing.T) {
	st, _ := newMobileAudioRouteTestStore(t)

	view := ui.NewTester(func(c *ui.Context) {
		MobileTopBar(c, st)
		MobileOverlays(c, st)
	}, 360, 720)

	// 1. Nil providers: hidden.
	view.Frame()
	if _, ok := view.Find("听筒"); ok {
		t.Fatalf("expected route control hidden with nil providers, texts=%v", view.Texts())
	}

	// 2. Installed providers with 0 routes: hidden.
	st.ListAudioRoutes = func(context.Context) ([]store.AudioRouteItem, error) { return nil, nil }
	st.SetAudioRoute = func(context.Context, string) error { return nil }
	view.Frame()
	if _, ok := view.Find("扬声器"); ok {
		t.Fatalf("expected route control hidden with empty routes, texts=%v", view.Texts())
	}

	// 3. Disconnected session with routes: hidden.
	st.AudioRoutes.Routes = []store.AudioRouteItem{
		{ID: "earpiece", Name: "听筒", Kind: store.AudioRouteEarpiece, Active: true},
		{ID: "speaker", Name: "扬声器", Kind: store.AudioRouteSpeaker},
	}
	st.SessionByID("s1").State = service.ConnectionStateDisconnected
	view.Frame()
	if _, ok := view.Find("听筒"); ok {
		t.Fatalf("expected route control hidden when disconnected, texts=%v", view.Texts())
	}

	// 4. Desktop mode safety: MobileOverlays renders no mobile route sheet.
	st.SessionByID("s1").State = service.ConnectionStateConnected
	st.PhoneMode = false
	st.AudioRoutes.PickerOpen = true
	settleFrames(view)
	if _, ok := view.Find("刷新音频输出"); ok {
		t.Fatalf("expected MobileOverlays to stay hidden outside PhoneMode, texts=%v", view.Texts())
	}
}

func TestMobileAudioRouteTwoRouteToggleAndSheet(t *testing.T) {
	for _, width := range []int{360, 390} {
		t.Run(fmt.Sprintf("w=%d", width), func(t *testing.T) {
			st, posted := newMobileAudioRouteTestStore(t)
			routes := []store.AudioRouteItem{
				{ID: "earpiece", Name: "听筒", Kind: store.AudioRouteEarpiece, Active: true},
				{ID: "speaker", Name: "扬声器", Kind: store.AudioRouteSpeaker},
			}
			var setCalls []string
			st.ListAudioRoutes = func(context.Context) ([]store.AudioRouteItem, error) {
				return slices.Clone(routes), nil
			}
			st.SetAudioRoute = func(_ context.Context, id string) error {
				setCalls = append(setCalls, id)
				for i := range routes {
					routes[i].Active = routes[i].ID == id
				}
				return nil
			}
			st.AudioRoutes.Routes = slices.Clone(routes)

			view := ui.NewTester(func(c *ui.Context) {
				MobileTopBar(c, st)
				MobileOverlays(c, st)
			}, width, 720)
			view.Frame()

			checkInBounds := func(label string) {
				t.Helper()
				box, ok := view.Find(label)
				if !ok || box.W <= 0 || box.X < 0 || box.X+box.W > float32(width)+1 || box.Y < 0 || box.Y+box.H > 721 {
					t.Fatalf("element %q out of viewport (%dx720): %+v in %v", label, width, box, view.Texts())
				}
			}

			// Initial active route is earpiece.
			checkInBounds("听筒")
			checkInBounds("点按切至扬声器")
			checkInBounds("选择音频输出")

			// Tap toggles instantly to speaker.
			if err := view.Click("听筒"); err != nil {
				t.Fatalf("click 听筒: %v; texts=%v", err, view.Texts())
			}
			drainPostedUI(t, posted)
			view.Frame()
			checkInBounds("扬声器")
			checkInBounds("点按切至听筒")

			// Chevron opens picker sheet even with 2 routes.
			if err := view.Click("选择音频输出"); err != nil {
				t.Fatalf("click 选择音频输出: %v; texts=%v", err, view.Texts())
			}
			settleFrames(view)
			checkInBounds("当前使用")
			if err := view.Click("听筒"); err != nil {
				t.Fatalf("click 听筒 in sheet: %v; texts=%v", err, view.Texts())
			}
			drainPostedUI(t, posted)
			settleFrames(view)
			checkInBounds("听筒")
			if st.AudioRoutes.PickerOpen {
				t.Fatal("expected picker sheet to close after selecting route")
			}
			if !slices.Equal(setCalls, []string{"speaker", "earpiece"}) {
				t.Fatalf("unexpected SetAudioRoute calls: %v", setCalls)
			}
		})
	}
}

func TestMobileAudioRouteThreePlusPickerAndError(t *testing.T) {
	st, posted := newMobileAudioRouteTestStore(t)
	routes := []store.AudioRouteItem{
		{ID: "earpiece", Name: "听筒", Kind: store.AudioRouteEarpiece},
		{ID: "speaker", Name: "扬声器", Kind: store.AudioRouteSpeaker},
		{ID: "bluetooth:7", Name: "蓝牙耳机", Kind: store.AudioRouteBluetooth, Active: true},
		{ID: "usb:5", Name: "USB 耳机", Kind: store.AudioRouteWired},
	}
	failNext := false
	var lastTarget string
	st.ListAudioRoutes = func(context.Context) ([]store.AudioRouteItem, error) {
		return slices.Clone(routes), nil
	}
	st.SetAudioRoute = func(_ context.Context, id string) error {
		lastTarget = id
		if failNext {
			return errors.New("MissingPermission: BLUETOOTH_CONNECT denied")
		}
		for i := range routes {
			routes[i].Active = routes[i].ID == id
		}
		return nil
	}
	st.AudioRoutes.Routes = slices.Clone(routes)
	st.MobileWorkspaceTab = store.MobileTabChat // route bar remains accessible during chat

	view := ui.NewTester(func(c *ui.Context) {
		MobileTopBar(c, st)
		MobileOverlays(c, st)
	}, 390, 780)
	view.Frame()

	// Shows active bluetooth label and opens sheet on tap (no direct switch call).
	if _, ok := view.Find("蓝牙"); !ok {
		t.Fatalf("expected active 蓝牙 label, texts=%v", view.Texts())
	}
	if err := view.Click("蓝牙"); err != nil {
		t.Fatalf("click 蓝牙: %v; texts=%v", err, view.Texts())
	}
	settleFrames(view)
	if !st.AudioRoutes.PickerOpen {
		t.Fatal("expected picker sheet opened when tapping with 4 routes")
	}
	if lastTarget != "" {
		t.Fatalf("expected no immediate SetAudioRoute call, got %q", lastTarget)
	}
	for _, want := range []string{"听筒", "扬声器", "蓝牙耳机", "USB 耳机", "当前使用"} {
		if _, ok := view.Find(want); !ok {
			t.Fatalf("missing %q in picker sheet, texts=%v", want, view.Texts())
		}
	}

	// Selecting USB 耳机 switches route and updates bar to 耳机.
	if err := view.Click("USB 耳机"); err != nil {
		t.Fatalf("click USB 耳机: %v; texts=%v", err, view.Texts())
	}
	drainPostedUI(t, posted)
	settleFrames(view)
	if lastTarget != "usb:5" {
		t.Fatalf("expected usb:5, got %q", lastTarget)
	}
	if st.AudioRoutes.PickerOpen {
		t.Fatal("expected picker closed after selection")
	}
	if _, ok := view.Find("耳机"); !ok {
		t.Fatalf("expected active 耳机 label after switch, texts=%v", view.Texts())
	}

	// Failure surfaces plain-language Chinese feedback in bar and error toast.
	failNext = true
	if err := view.Click("耳机"); err != nil {
		t.Fatalf("click 耳机: %v; texts=%v", err, view.Texts())
	}
	settleFrames(view)
	if err := view.Click("蓝牙耳机"); err != nil {
		t.Fatalf("click 蓝牙耳机: %v; texts=%v", err, view.Texts())
	}
	drainPostedUI(t, posted)
	settleFrames(view)
	if !strings.Contains(st.AudioRoutes.Error, "蓝牙设备权限") {
		t.Fatalf("unexpected route error text: %q", st.AudioRoutes.Error)
	}
	if _, ok := view.Find(st.AudioRoutes.Error); !ok {
		t.Fatalf("expected error text rendered in route bar, texts=%v", view.Texts())
	}
	if len(st.PendingToasts) == 0 || st.PendingToasts[len(st.PendingToasts)-1].Type != "error" {
		t.Fatalf("expected error toast queued, got %+v", st.PendingToasts)
	}
}
