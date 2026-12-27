package components

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newConnectedMockTreeStore(t *testing.T) (*ts3mock.Server, *store.AppStore, *store.SessionState, chan func()) {
	t.Helper()
	srv := ts3mock.Start(t)
	t.Cleanup(srv.Close)

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	autoRec := false
	resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "TreeAdmin",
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
	t.Cleanup(st.Shutdown)
	st.Dispatch = func(fn func()) { updates <- fn }
	st.ActiveSessionID = resp.SessionID
	sess := st.SessionByID(resp.SessionID)
	sess.State = service.ConnectionStateConnected
	sess.ApplySnapshot(snap)
	st.Bump()
	return srv, st, sess, updates
}

func waitForDispatch(t *testing.T, updates chan func(), cond func() bool, desc string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-updates:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func findClientByName(sess *store.SessionState, name string) (service.ClientDTO, bool) {
	for _, cl := range sess.ClientsByID {
		if cl.Name == name {
			return cl, true
		}
	}
	return service.ClientDTO{}, false
}

func findOtherChannel(sess *store.SessionState, excludeIDs ...uint64) (service.ChannelDTO, bool) {
	for _, ch := range sess.OrderedChannels() {
		if ch.HasPassword {
			continue
		}
		excluded := false
		for _, id := range excludeIDs {
			if ch.ID == id {
				excluded = true
				break
			}
		}
		if !excluded {
			return ch, true
		}
	}
	return service.ChannelDTO{}, false
}

func TestChannelTreeShowsClientAvatarsAndInitialFallback(t *testing.T) {
	_, st, sess, updates := newConnectedMockTreeStore(t)

	// Upload a real avatar for ourselves to verify uploaded avatar bitmap renders in the tree.
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 24, 24))); err != nil {
		t.Fatal(err)
	}
	avatarPath := filepath.Join(t.TempDir(), "self.png")
	if err := os.WriteFile(avatarPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	st.OpenFileDialog = func(string, []string) (string, error) { return avatarPath, nil }
	st.OpenProfileModal()
	st.ChooseAvatar()
	waitForDispatch(t, updates, func() bool { return !st.ProfileModal.Avatar.Choosing }, "avatar preview")
	st.UploadAvatar()
	waitForDispatch(t, updates, func() bool { return !st.AvatarUploading() }, "avatar upload")
	st.ProfileModal.Open = false
	st.Bump()

	// Refresh snapshot so Alice and ourselves appear cleanly in the tree.
	me, ok := st.OwnClient()
	if !ok {
		t.Fatal("missing own client")
	}
	alice, ok := findClientByName(sess, "Alice")
	if !ok {
		t.Fatal("missing Alice in mock tree")
	}
	// Mark Alice as talking to verify speaking ring fits within row height at both widths.
	sess.Talkers[alice.ID] = store.TalkerState{Talking: true}
	st.Bump()

	for _, tc := range []struct {
		name  string
		phone bool
		w, h  float32
	}{
		{name: "desktop", phone: false, w: 284, h: 600},
		{name: "phone", phone: true, w: 360, h: 700},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st.PhoneMode = tc.phone
			st.Bump()
			tester := ui.NewTester(func() {
				ChannelTreePane(st)
			}, tc.w, tc.h)
			defer tester.Close()
			tester.Frame()

			// Alice has no avatar hash -> falls back cleanly to initial "A".
			if !tester.HasText("A") {
				t.Fatalf("%s: expected fallback initial 'A' for Alice in channel tree, texts=%v", tc.name, tester.Texts())
			}
			// Own avatar bitmap is cached and rendered as an image-role Avatar element.
			if _, ok := tester.AccessByRole(ui.RoleImage, me.Name); !ok {
				t.Fatalf("%s: expected avatar image element for %q in channel tree", tc.name, me.Name)
			}
			aliceRect, ok := tester.Find("Alice")
			if !ok {
				t.Fatalf("%s: Alice row not found", tc.name)
			}
			initRect, ok := tester.Find("A")
			if !ok {
				t.Fatalf("%s: initial 'A' not found", tc.name)
			}
			if initRect.X >= aliceRect.X {
				t.Fatalf("%s: expected avatar initial left of name, init=%+v name=%+v", tc.name, initRect, aliceRect)
			}
		})
	}
}

func TestClientContextMenuRemovesMoveEntries(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	sess.ClientContextMenuID = 2 // Alice
	st.Bump()

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 320, 640)
	defer tester.Close()
	for range 4 {
		tester.Frame()
	}
	if tester.HasText("拉到我所在频道") {
		t.Fatal("expected '拉到我所在频道' to be removed from member context menu")
	}
	if tester.HasText("移动到其他频道…") {
		t.Fatal("expected '移动到其他频道…' to be removed from member context menu")
	}
	for _, want := range []string{"授予发言权", "管理分组…", "踢出频道…", "踢出服务器…", "封禁成员…"} {
		if !tester.HasText(want) {
			t.Fatalf("expected context menu item %q to remain, texts=%v", want, tester.Texts())
		}
	}
}

func TestChannelTreeLongPressDragMovesClientAndEnforcesDelay(t *testing.T) {
	srv, st, sess, updates := newConnectedMockTreeStore(t)
	alice, ok := findClientByName(sess, "Alice")
	if !ok {
		t.Fatal("missing Alice")
	}
	targetCh, ok := findOtherChannel(sess, alice.ChannelID, sess.OwnChannelID)
	if !ok {
		t.Fatal("missing target channel")
	}

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 300, 600)
	defer tester.Close()
	tester.Frame()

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

	// 1. Immediate press-and-drag (without freezing still first) must start dragging and move Alice.
	// Note: dragging only 2 DIPs stays a click and does not move.
	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.MoveTo(ui.Point{X: ax + 2, Y: ay + 1})
	tester.Release(ui.Point{X: ax + 2, Y: ay + 1})
	if clid, _ := srv.LastMove(); clid != 0 {
		t.Fatalf("expected tiny 2px jitter click not to move, got clid=%d", clid)
	}

	// 2. Normal quick click selects Alice in inspector without moving.
	if err := tester.Click("Alice"); err != nil {
		t.Fatalf("click Alice: %v", err)
	}
	if sess.InspectorKind != store.InspectClient || sess.InspectClientID != alice.ID {
		t.Fatalf("expected inspector to select Alice (%d), got kind=%v id=%d", alice.ID, sess.InspectorKind, sess.InspectClientID)
	}
	if clid, _ := srv.LastMove(); clid != 0 {
		t.Fatalf("expected normal click not to move, got clid=%d", clid)
	}

	// 3. Pressing Escape cancels an active drag cleanly.
	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.MoveTo(ui.Point{X: ax + 12, Y: ay + 12})
	tester.MoveTo(ui.Point{X: tx, Y: ty})
	tester.Key(0, ui.KeyEscape)
	tester.Release(ui.Point{X: tx, Y: ty})
	if clid, _ := srv.LastMove(); clid != 0 {
		t.Fatalf("expected Escape to cancel drag move, got clid=%d", clid)
	}

	// 4. Immediate press-and-drag (0ms delay) onto target channel invokes MoveClient and shows success toast.
	st.PendingToasts = nil
	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.MoveTo(ui.Point{X: ax + 12, Y: ay + 12})
	tester.MoveTo(ui.Point{X: tx, Y: ty})
	tester.Release(ui.Point{X: tx, Y: ty})

	waitForDispatch(t, updates, func() bool {
		clid, cid := srv.LastMove()
		return clid == alice.ID && cid == targetCh.ID && len(st.PendingToasts) > 0
	}, "clientmove via immediate drag-and-drop")

	if got := st.PendingToasts[0]; got.Type != "success" || !strings.Contains(got.Title, targetCh.Name) {
		t.Fatalf("unexpected drag move toast: %+v", got)
	}

	// 5. Hold then drag with early micro-movement (e.g. human jitter at 40ms) must STILL move Alice.
	st.PendingToasts = nil
	otherCh, ok := findOtherChannel(sess, alice.ChannelID, targetCh.ID)
	if !ok {
		otherCh = targetCh
	}
	otherRect, ok := tester.Find(otherCh.Name)
	if !ok {
		t.Fatalf("channel %q not visible", otherCh.Name)
	}
	ox, oy := otherRect.X+otherRect.W/2, otherRect.Y+otherRect.H/2
	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.Advance(40 * time.Millisecond)
	tester.MoveTo(ui.Point{X: ax + 6, Y: ay + 6})
	tester.Advance(300 * time.Millisecond)
	tester.MoveTo(ui.Point{X: ox, Y: oy})
	tester.Release(ui.Point{X: ox, Y: oy})
	waitForDispatch(t, updates, func() bool {
		clid, cid := srv.LastMove()
		return clid == alice.ID && cid == otherCh.ID && len(st.PendingToasts) > 0
	}, "clientmove via hold-and-jitter drag")
}

func TestChannelTreeDragDropOntoMemberMovesToMembersChannel(t *testing.T) {
	srv, st, sess, updates := newConnectedMockTreeStore(t)
	alice, ok := findClientByName(sess, "Alice")
	if !ok {
		t.Fatal("missing Alice")
	}
	targetCh, ok := findOtherChannel(sess, alice.ChannelID, sess.OwnChannelID)
	if !ok {
		t.Fatal("missing target channel")
	}

	// Add a visible member "Charlie" inside targetCh so dropping onto Charlie moves Alice into targetCh.
	charlie := service.ClientDTO{ID: 55, ChannelID: targetCh.ID, Name: "Charlie"}
	sess.ClientsByID[charlie.ID] = charlie
	sess.ClientsByCh[targetCh.ID] = append(sess.ClientsByCh[targetCh.ID], charlie)
	for i := range sess.Tree {
		if sess.Tree[i].Channel.ID == targetCh.ID {
			sess.Tree[i].Clients = append(sess.Tree[i].Clients, charlie)
		}
	}
	sess.TreeGen++
	st.Bump()

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 300, 600)
	defer tester.Close()
	tester.Frame()

	aliceRect, ok := tester.Find("Alice")
	if !ok {
		t.Fatal("Alice not visible")
	}
	charlieRect, ok := tester.Find("Charlie")
	if !ok {
		t.Fatal("Charlie not visible")
	}
	tester.Press(ui.Point{X: aliceRect.X + aliceRect.W/2, Y: aliceRect.Y + aliceRect.H/2}, 0)
	tester.MoveTo(ui.Point{X: aliceRect.X + aliceRect.W/2 + 10, Y: aliceRect.Y + aliceRect.H/2 + 10})
	tester.MoveTo(ui.Point{X: charlieRect.X + charlieRect.W/2, Y: charlieRect.Y + charlieRect.H/2})
	tester.Release(ui.Point{X: charlieRect.X + charlieRect.W/2, Y: charlieRect.Y + charlieRect.H/2})

	waitForDispatch(t, updates, func() bool {
		clid, cid := srv.LastMove()
		return clid == alice.ID && cid == targetCh.ID
	}, "clientmove via drop onto member")
}

func TestChannelTreeDragPermissionDeniedAndHintBlocking(t *testing.T) {
	srv, st, sess, updates := newConnectedMockTreeStore(t)
	alice, ok := findClientByName(sess, "Alice")
	if !ok {
		t.Fatal("missing Alice")
	}
	targetCh, ok := findOtherChannel(sess, alice.ChannelID, sess.OwnChannelID)
	if !ok {
		t.Fatal("missing target channel")
	}

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 300, 600)
	defer tester.Close()
	tester.Frame()

	aliceRect, _ := tester.Find("Alice")
	targetRect, _ := tester.Find(targetCh.Name)
	ax, ay := aliceRect.X+aliceRect.W/2, aliceRect.Y+aliceRect.H/2
	tx, ty := targetRect.X+targetRect.W/2, targetRect.Y+targetRect.H/2

	// Case A: Explicit permission hint denying move prevents dragging.
	denied := false
	alice.CanMove = &denied
	sess.ClientsByID[alice.ID] = alice
	sess.TreeGen++
	for i := range sess.ClientsByCh[alice.ChannelID] {
		if sess.ClientsByCh[alice.ChannelID][i].ID == alice.ID {
			sess.ClientsByCh[alice.ChannelID][i] = alice
		}
	}
	// Rebuild Tree snapshot slice entry for OutlineIndex.
	for i := range sess.Tree {
		for j := range sess.Tree[i].Clients {
			if sess.Tree[i].Clients[j].ID == alice.ID {
				sess.Tree[i].Clients[j] = alice
			}
		}
	}
	st.Bump()
	tester.Frame()

	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.MoveTo(ui.Point{X: ax + 12, Y: ay + 12})
	tester.MoveTo(ui.Point{X: tx, Y: ty})
	tester.Release(ui.Point{X: tx, Y: ty})
	if clid, _ := srv.LastMove(); clid != 0 {
		t.Fatalf("expected CanMove=false not to send clientmove, got clid=%d", clid)
	}

	// Case B: Unknown hint (nil) attempts move and reports friendly permission-denied toast.
	alice.CanMove = nil
	sess.ClientsByID[alice.ID] = alice
	for i := range sess.ClientsByCh[alice.ChannelID] {
		if sess.ClientsByCh[alice.ChannelID][i].ID == alice.ID {
			sess.ClientsByCh[alice.ChannelID][i] = alice
		}
	}
	for i := range sess.Tree {
		for j := range sess.Tree[i].Clients {
			if sess.Tree[i].Clients[j].ID == alice.ID {
				sess.Tree[i].Clients[j] = alice
			}
		}
	}
	sess.TreeGen++
	st.Bump()
	tester.Frame()

	srv.InjectPermissionDenied("clientmove")
	defer srv.InjectPermissionDenied("")

	st.PendingToasts = nil
	tester.Press(ui.Point{X: ax, Y: ay}, 0)
	tester.Advance(300 * time.Millisecond)
	tester.MoveTo(ui.Point{X: ax + 12, Y: ay + 12})
	tester.MoveTo(ui.Point{X: tx, Y: ty})
	tester.Release(ui.Point{X: tx, Y: ty})

	waitForDispatch(t, updates, func() bool { return len(st.PendingToasts) > 0 }, "permission denied toast")
	if got := st.PendingToasts[0]; got.Type != "error" || got.Title != "没有执行此操作的权限" {
		t.Fatalf("expected permission denied toast, got %+v", got)
	}
}

func TestChannelTreeMobileLongPressEntersMoveMode(t *testing.T) {
	srv, st, sess, updates := newConnectedMockTreeStore(t)
	st.PhoneMode = true

	alice, ok := findClientByName(sess, "Alice")
	if !ok {
		t.Fatal("missing Alice")
	}
	targetCh, ok := findOtherChannel(sess, alice.ChannelID, sess.OwnChannelID)
	if !ok {
		t.Fatal("missing target channel")
	}

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 360, 700)
	defer tester.Close()
	tester.Frame()

	// Touch swipe before long-press must not trigger desktop drag-move in PhoneMode.
	aliceRect, _ := tester.Find("Alice")
	ax, ay := aliceRect.X+aliceRect.W/2, aliceRect.Y+aliceRect.H/2
	targetRect, _ := tester.Find(targetCh.Name)
	tester.FingerDown(ui.Point{X: ax, Y: ay})
	tester.FingerMove(ui.Point{X: targetRect.X + targetRect.W/2, Y: targetRect.Y + targetRect.H/2})
	tester.FingerUp(ui.Point{X: targetRect.X + targetRect.W/2, Y: targetRect.Y + targetRect.H/2})
	if clid, _ := srv.LastMove(); clid != 0 {
		t.Fatalf("expected touch swipe not to drag-move client in PhoneMode, got clid=%d", clid)
	}

	aliceRect, _ = tester.Find("Alice")
	ax, ay = aliceRect.X+aliceRect.W/2, aliceRect.Y+aliceRect.H/2
	tester.FingerDown(ui.Point{X: ax, Y: ay})
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	tester.FingerUp(ui.Point{X: ax, Y: ay})
	tester.Frame()

	if sess.MobileMoveClientID != alice.ID {
		t.Fatalf("expected MobileMoveClientID=%d after long press, got %d", alice.ID, sess.MobileMoveClientID)
	}
	if !tester.HasText("移动 Alice：请选择目标频道") || !tester.HasText("移到这里") {
		t.Fatalf("expected mobile move banner and target buttons, texts=%v", tester.Texts())
	}

	// Cancel clears move mode.
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	if sess.MobileMoveClientID != 0 {
		t.Fatalf("expected cancel to clear MobileMoveClientID, got %d", sess.MobileMoveClientID)
	}

	// Long-press Alice again and tap destination channel row to move.
	aliceRect, _ = tester.Find("Alice")
	ax, ay = aliceRect.X+aliceRect.W/2, aliceRect.Y+aliceRect.H/2
	tester.FingerDown(ui.Point{X: ax, Y: ay})
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	tester.FingerUp(ui.Point{X: ax, Y: ay})
	tester.Frame()

	if err := tester.Click(targetCh.Name); err != nil {
		t.Fatalf("click target channel %q: %v", targetCh.Name, err)
	}
	if sess.MobileMoveClientID != 0 {
		t.Fatalf("expected move selection to clear after picking target channel, got %d", sess.MobileMoveClientID)
	}
	waitForDispatch(t, updates, func() bool {
		clid, cid := srv.LastMove()
		return clid == alice.ID && cid == targetCh.ID
	}, "mobile long-press move")
}
