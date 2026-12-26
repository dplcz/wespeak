package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestAppViewDesktopDragMovesClientAndKeepsInspectorButtons(t *testing.T) {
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

	autoRec := false
	resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "FullViewAdmin",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	snap, err := app.Channel.GetTree(t.Context(), service.GetChannelTreeReq{SessionID: resp.SessionID})
	if err != nil {
		t.Fatalf("get tree: %v", err)
	}

	updates := make(chan func(), 32)
	st := store.NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(fn func()) { updates <- fn }
	st.ActiveSessionID = resp.SessionID
	st.Prefs.InspectorOpen = true
	sess := st.SessionByID(resp.SessionID)
	sess.State = service.ConnectionStateConnected
	sess.ApplySnapshot(snap)

	var alice service.ClientDTO
	for _, cl := range sess.ClientsByID {
		if cl.Name == "Alice" {
			alice = cl
			break
		}
	}
	if alice.ID == 0 {
		t.Fatal("missing Alice")
	}
	var targetCh service.ChannelDTO
	for _, ch := range sess.OrderedChannels() {
		if ch.ID != alice.ChannelID && ch.ID != sess.OwnChannelID && !ch.HasPassword {
			targetCh = ch
			break
		}
	}
	if targetCh.ID == 0 {
		t.Fatal("missing target channel")
	}

	tester := ui.NewTester(func() {
		AppView(st)
	}, 1280, 760)
	tester.Frame()

	// Click Alice -> inspector keeps auxiliary move buttons.
	if err := tester.Click("Alice"); err != nil {
		t.Fatalf("click Alice: %v", err)
	}
	tester.Frame()
	if !tester.HasText("拉到当前频道") || !tester.HasText("移动频道") {
		t.Fatalf("expected inspector move buttons to remain, texts=%v", tester.Texts())
	}

	// Drag Alice inside the full AppView (TitleBar + NavRail + Split + ChannelTreePane) onto targetCh.
	aliceRect, ok := tester.Find("Alice")
	if !ok {
		t.Fatal("Alice not visible")
	}
	targetRect, ok := tester.Find(targetCh.Name)
	if !ok {
		t.Fatalf("target channel %q not visible", targetCh.Name)
	}
	ax, ay := aliceRect.X+aliceRect.W/2, aliceRect.Y+aliceRect.H/2
	tx, ty := targetRect.X+targetRect.W/2, targetRect.Y+targetRect.H/2
	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.MoveTo(ui.Point{X: ax + 12, Y: ay + 12})
	tester.MoveTo(ui.Point{X: tx, Y: ty})
	tester.Release(ui.Point{X: tx, Y: ty})

	deadline := time.After(3 * time.Second)
	for {
		clid, cid := srv.LastMove()
		if clid == alice.ID && cid == targetCh.ID {
			break
		}
		select {
		case fn := <-updates:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for AppView drag clientmove, last=%d->%d", clid, cid)
		}
	}
}
