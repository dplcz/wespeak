package components

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func testIconPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 80, G: 200, B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCustomIconsRenderInTreeInspectorAndFallback(t *testing.T) {
	srv, st, sess, updates := newConnectedMockTreeStore(t)

	const (
		srvIconID uint32 = 4000001
		chIconID  uint32 = 4000002
		sgIconID  uint32 = 4000003
		cgIconID  uint32 = 4000004
		clIconID  uint32 = 4000005
	)
	pngData := testIconPNG(t)
	for _, id := range []uint32{srvIconID, chIconID, sgIconID, cgIconID, clIconID} {
		srv.SetIcon(id, pngData)
	}

	// Attach custom icon IDs across server, channel, server/channel groups, and Alice.
	sess.Server.IconID = srvIconID
	ch := sess.ChannelsByID[1]
	ch.IconID = chIconID
	ch.HasPassword = true
	sess.ChannelsByID[1] = ch
	for i := range sess.Tree {
		if sess.Tree[i].Channel.ID == 1 {
			sess.Tree[i].Channel = ch
		}
	}
	sess.TreeGen++

	sg := sess.ServerGroups[6]
	sg.IconID = sgIconID
	sess.ServerGroups[6] = sg
	cg := sess.ChannelGroups[5]
	cg.IconID = cgIconID
	sess.ChannelGroups[5] = cg

	alice, ok := findClientByName(sess, "Alice")
	if !ok {
		t.Fatal("missing Alice")
	}
	alice.IconID = clIconID
	alice.ServerGroups = []uint64{6}
	alice.ChannelGroupID = 5
	sess.ClientsByID[alice.ID] = alice
	for i := range sess.Tree {
		for j := range sess.Tree[i].Clients {
			if sess.Tree[i].Clients[j].ID == alice.ID {
				sess.Tree[i].Clients[j] = alice
			}
		}
	}
	sess.TreeGen++
	st.Bump()

	// Trigger async loads for all custom icons.
	for _, id := range []uint32{srvIconID, chIconID, sgIconID, cgIconID, clIconID} {
		_ = st.IconBitmap(id)
	}
	waitForDispatch(t, updates, func() bool {
		return st.IconBitmap(srvIconID) != nil && st.IconBitmap(chIconID) != nil &&
			st.IconBitmap(sgIconID) != nil && st.IconBitmap(cgIconID) != nil && st.IconBitmap(clIconID) != nil
	}, "all custom icons loaded")

	// 1. ChannelTreePane displays server, channel, member, and group icons.
	// Server header exposes RoleImage directly; ui.Tree rows fold child labels into RoleTreeItem.
	treeTester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 320, 640)
	defer treeTester.Close()
	treeTester.Frame()
	if _, found := treeTester.AccessByRole(ui.RoleImage, "服务器图标"); !found {
		t.Fatal("expected server custom icon RoleImage in ChannelTreePane header")
	}
	for _, wantLabel := range []string{"服务器图标", ch.Name + "图标", alice.Name + "图标", sg.Name + "图标", cg.Name + "图标"} {
		if !treeTester.HasText(wantLabel) {
			t.Fatalf("expected custom icon %q in ChannelTreePane, texts=%v", wantLabel, treeTester.Texts())
		}
	}

	// 2. InspectorPane displays icons in Server, Channel, and Client views.
	st.InspectServer()
	st.Bump()
	srvInsp := ui.NewTester(func() { InspectorPane(st) }, 320, 640)
	defer srvInsp.Close()
	srvInsp.Frame()
	if _, found := srvInsp.AccessByRole(ui.RoleImage, "服务器图标"); !found {
		t.Fatal("expected server custom icon in InspectorPane")
	}

	st.InspectChannel(ch.ID)
	st.Bump()
	chInsp := ui.NewTester(func() { InspectorPane(st) }, 320, 640)
	defer chInsp.Close()
	chInsp.Frame()
	if _, found := chInsp.AccessByRole(ui.RoleImage, ch.Name+"图标"); !found {
		t.Fatal("expected channel custom icon in InspectorPane")
	}
	for _, lbl := range []string{"上移", "下移", "移动频道"} {
		if !chInsp.HasText(lbl) {
			t.Fatalf("expected channel inspector button %q, texts=%v", lbl, chInsp.Texts())
		}
	}

	st.InspectClient(alice.ID)
	st.Bump()
	clInsp := ui.NewTester(func() { InspectorPane(st) }, 320, 640)
	defer clInsp.Close()
	clInsp.Frame()
	for _, wantLabel := range []string{alice.Name + "图标", sg.Name + "图标", cg.Name + "图标"} {
		if _, found := clInsp.AccessByRole(ui.RoleImage, wantLabel); !found {
			t.Fatalf("expected client inspector custom icon %q", wantLabel)
		}
	}

	// 3. Built-in / missing icon falls back cleanly without crashing or leaving broken images.
	st2, sess2 := newPopulatedTestStore(t)
	st2.Dispatch = func(func()) {}
	t.Cleanup(st2.Shutdown)
	sess2.Server.IconID = 300
	ch2 := sess2.ChannelsByID[1]
	ch2.IconID = 99999999
	sess2.ChannelsByID[1] = ch2
	sess2.Tree[0].Channel = ch2
	// Built-in group icon ID 300 renders crisp vector fallback icon instead of downloading.
	sg2 := sess2.ServerGroups[6]
	sg2.IconID = 300
	sess2.ServerGroups[6] = sg2
	alice2 := sess2.ClientsByID[2]
	alice2.ServerGroups = []uint64{6}
	sess2.ClientsByID[2] = alice2
	sess2.Tree[0].Clients[1] = alice2
	sess2.TreeGen++
	st2.Bump()
	fallbackTester := ui.NewTester(func() {
		ChannelTreePane(st2)
	}, 320, 640)
	defer fallbackTester.Close()
	fallbackTester.Frame()
	if _, found := fallbackTester.AccessByRole(ui.RoleImage, "服务器图标"); found {
		t.Fatal("expected built-in icon ID 300 to fall back without custom image")
	}
	if fallbackTester.HasText(ch2.Name + "图标") {
		t.Fatal("expected missing channel icon to fall back without custom image")
	}
	if !fallbackTester.HasText("Server Admin图标") {
		t.Fatalf("expected built-in Server Admin vector icon fallback, texts=%v", fallbackTester.Texts())
	}
	// Group with IconID 0 falls back to concise text badge ("Admin").
	sg2.IconID = 0
	sess2.ServerGroups[6] = sg2
	st2.Bump()
	fallbackTester.Frame()
	if !fallbackTester.HasText("Admin") {
		t.Fatalf("expected fallback group badge text when group has no icon, texts=%v", fallbackTester.Texts())
	}
}

func TestChannelTreeDragChannelReorderAndReparent(t *testing.T) {
	srv, st, sess, updates := newConnectedMockTreeStore(t)
	roots := sess.ChannelSiblings(0)
	if len(roots) < 3 {
		t.Fatalf("expected >= 3 root channels, got %d", len(roots))
	}
	src := roots[0]
	dst := roots[2]

	tester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 320, 640)
	defer tester.Close()
	for range 3 {
		tester.Frame()
	}

	// Desktop channel rows are 30 DIPs tall with vertically centered labels.
	// Offset from the label center so font-metric differences across OSes stay well inside the drop zone.
	dragBetween := func(from, to string, yOffset float32) {
		t.Helper()
		fromRect, ok := tester.Find(from)
		if !ok {
			t.Fatalf("source channel %q not found", from)
		}
		toRect, ok := tester.Find(to)
		if !ok {
			t.Fatalf("target channel %q not found", to)
		}
		fx := fromRect.X + fromRect.W/2
		fy := fromRect.Y + fromRect.H/2
		tx := toRect.X + toRect.W/2
		ty := toRect.Y + toRect.H/2 + yOffset
		tester.Press(ui.Point{X: fx, Y: fy}, 0)
		tester.MoveTo(ui.Point{X: fx + 6, Y: fy})
		tester.Frame()
		tester.MoveTo(ui.Point{X: tx, Y: ty})
		tester.Frame()
		tester.MoveTo(ui.Point{X: tx, Y: ty})
		tester.Frame()
		tester.Release(ui.Point{X: tx, Y: ty})
		tester.Frame()
	}

	// 0. Verify top-edge helper calculation produces insert-before order before mutating tree.
	if pid, oid := channelDropTarget(sess, roots[0], -1); pid != roots[0].ParentID || oid != 0 {
		t.Fatalf("expected insert-before first -> (%d, 0), got (%d, %d)", roots[0].ParentID, pid, oid)
	}
	if pid, oid := channelDropTarget(sess, roots[1], -1); pid != roots[1].ParentID || oid != roots[0].ID {
		t.Fatalf("expected insert-before second -> (%d, %d), got (%d, %d)", roots[1].ParentID, roots[0].ID, pid, oid)
	}

	// 1. Drop onto bottom edge (+11 DIPs from center -> ~87% of 30 DIP row) -> reorders via channeledit.
	st.PendingToasts = nil
	dragBetween(src.Name, dst.Name, 11)
	waitForDispatch(t, updates, func() bool {
		cid, _ := srv.LastChannelEditOrder()
		return cid == src.ID && len(st.PendingToasts) > 0
	}, "channel drag reorder after dst")
	if cid, order := srv.LastChannelEditOrder(); cid != src.ID || order != dst.ID {
		t.Fatalf("expected same-parent drop-after channeledit (%d, %d), got (%d, %d)", src.ID, dst.ID, cid, order)
	}

	// 2. Drop onto center (0 DIP offset) -> reparent inside dst as first child.
	st.PendingToasts = nil
	dragBetween(src.Name, dst.Name, 0)
	waitForDispatch(t, updates, func() bool {
		_, cpid, _ := srv.LastChannelMove()
		return cpid == dst.ID && len(st.PendingToasts) > 0
	}, "channel drag reparent inside dst")
	if cid, cpid, order := srv.LastChannelMove(); cid != src.ID || cpid != dst.ID || order != 0 {
		t.Fatalf("expected drop-inside (%d, %d, 0), got (%d, %d, %d)", src.ID, dst.ID, cid, cpid, order)
	}
	// Verify no client move was emitted.
	if clid, _ := srv.LastMove(); clid != 0 {
		t.Fatalf("channel drag must not trigger clientmove, got clid=%d", clid)
	}
}

func TestChannelMenuAndMoveChannelModalUI(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	ch := sess.ChannelsByID[2]
	actions := buildChannelMenuActions(st, ch)
	labels := make(map[string]bool, len(actions))
	for _, a := range actions {
		labels[a.Label] = true
	}
	for _, want := range []string{"上移频道", "下移频道", "移动/排序频道…"} {
		if !labels[want] {
			t.Fatalf("expected channel menu action %q, got %v", want, labels)
		}
	}

	st.OpenMoveChannelModal(ch)
	st.Bump()
	tester := ui.NewTester(func() {
		Modals(st)
	}, 640, 640)
	defer tester.Close()
	tester.Frame()
	for _, want := range []string{"移动与排序频道 · " + ch.Name, "目标上级频道", "同级排序位置", "确认移动"} {
		if !tester.HasText(want) {
			t.Fatalf("expected modal text %q, texts=%v", want, tester.Texts())
		}
	}
	_ = store.PageWorkspace
}
