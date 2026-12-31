package components

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/service"
)

func TestNarrowChatKeepsActiveTabAndActionsVisible(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	const width = 420
	for _, id := range []uint16{2, 3, 4, 5} {
		sess.EnsurePMTab(id, "", "昵称很长的成员正在私聊")
	}
	tab := sess.EnsurePMTab(6, "", "昵称很长的成员正在私聊 Alice")
	tester := ui.NewTester(func() { ChatStage(st) }, width, 580)
	defer tester.Close()
	tester.Frame()
	sess.SelectChatTab(tab.ID)
	st.Bump()
	tester.Frame()

	visible := func(label string) ui.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok || r.X < 0 || r.W <= 0 || r.X+r.W > width {
			t.Fatalf("expected %q within chat width %d, found %v at %+v", label, width, ok, r)
		}
		return r
	}
	activity := visible("频道动态")
	if title := visible("@ " + tab.Title); title.X+title.W > activity.X {
		t.Fatal("private conversation overlaps the activity toggle")
	}
	input := visible("聊天消息输入框")
	visible("戳一戳")
	visible("发送")
	sess.Composing[tab.PeerClientID] = time.Now()
	st.Bump()
	tester.Frame()
	if r := visible("聊天消息输入框"); r != input {
		t.Fatalf("typing indicator moved the composer from %+v to %+v", input, r)
	}
	if err := tester.Click("频道动态"); err != nil || !sess.ShowActivityFeed {
		t.Fatalf("activity toggle inaccessible beside private tabs: %v", err)
	}
}

func TestServerInspectorOpenChannelEditor(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	tester := ui.NewTester(func() { InspectorPane(st) }, 280, 640)
	defer tester.Close()
	tester.Frame()
	if err := tester.Click("新建频道"); err != nil {
		t.Fatal(err)
	}
	if modal := st.ChannelEditorModal; !modal.Open || modal.SessionID != st.ActiveSessionID || modal.ParentID != 0 {
		t.Fatal("server action did not open the root channel editor for the active connection")
	}
}

// Desktop content sizes exclude the navigation rail and title bar.
func TestCompactWorkspaceVoiceShareAndChat(t *testing.T) {
	for _, size := range []struct {
		name          string
		width, height float32
	}{{"860x600", 784, 552}, {"960x640", 884, 592}} {
		t.Run(size.name, func(t *testing.T) {
			st, sess := newPopulatedTestStore(t)
			st.CompactMode = true
			ch := sess.ChannelsByID[1]
			ch.Name = "mc_vlan"
			sess.ChannelsByID[1] = ch
			st.VLAN.Status = service.VLANStatusResp{
				Supported: true, Connected: true, Enabled: true, CurrentChannelIsVLAN: true,
				CurrentChannelID: 1, CurrentChannelName: ch.Name, Quality: "good", OwnVIP: "10.244.1.12",
			}
			st.Bump()
			tester := ui.NewTester(func() {
				ui.Split(ui.NewSignal(float32(284)), func() { ChannelTreePane(st) }, func() { ChatStage(st) }).Style(s.Width(s.Fill), s.Height(s.Fill))
			}, size.width, size.height)
			defer tester.Close()
			tester.Frame()
			for _, label := range []string{"闭麦", "全静音", "离开", "快捷音频", "共享屏幕", "聊天消息输入框", "发送"} {
				r, ok := tester.Find(label)
				if !ok || r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X+r.W > size.width || r.Y+r.H > size.height {
					t.Fatalf("expected %q in the workspace, found %v at %+v", label, ok, r)
				}
			}
			if err := tester.Click("聊天消息输入框"); err != nil {
				t.Fatal(err)
			}
			tester.Type("hello")
			tester.Frame()
			if sess.ActiveChatTab().Draft != "hello" {
				t.Fatal("chat composer is inaccessible")
			}
			if err := tester.Click("快捷音频"); err != nil || !st.QuickAudioPopoverOpen {
				t.Fatalf("quick audio button inaccessible: %v", err)
			}
			if err := tester.Click("快捷音频"); err != nil {
				t.Fatal(err)
			}
			// Verify the local modal without enumerating the host's displays.
			app := st.App
			st.App = nil
			defer func() { st.App = app }()
			if err := tester.Click("共享屏幕"); err != nil || !st.Screen.ModalOpen {
				t.Fatalf("share button inaccessible: %v", err)
			}
		})
	}
}
