package views

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

func TestDesktopConnectFormSurvivesResizeAndNavigation(t *testing.T) {
	st := newMobileTestStore(t, false)
	st.QuickConnect.Address = ""
	tt := ui.NewTester(func() { AppView(st) }, 960, 640)
	defer tt.Close()
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("域名或 IP 地址，可包含端口")
	const address = "voice.example.net:9987"
	tt.Type(address)
	tt.Frame()
	for _, size := range []struct {
		w, h float32
		mode theme.Mode
	}{{960, 640, theme.ModeDark}, {1280, 800, theme.ModeLight}, {1600, 960, theme.ModeDark}} {
		st.Prefs.ThemeMode = size.mode
		st.Bump()
		tt.Resize(size.w, size.h)
		tt.Frame()
		for _, label := range []string{"打开快捷命令", "好友开黑房", "管理书签", "连接服务器", "立即连接", "试麦与音频设置", "设置"} {
			r := assertWithinWidth(t, tt, label, size.w)
			if r.W <= 0 || r.H <= 0 || r.Y < 0 || r.Y+r.H > size.h {
				t.Fatalf("%q not in %.0fx%.0f: %+v", label, size.w, size.h, r)
			}
		}
		click("更多连接选项")
		if !tt.HasText("服务器密码") || !st.QuickConnect.AdvancedOpen {
			t.Fatal("advanced fields did not open")
		}
		click("更多连接选项")
		click("设置")
		if st.ActivePage != store.PageSettings {
			t.Fatal("cannot navigate to settings")
		}
		click("通话")
		if st.ActivePage != store.PageWorkspace || st.QuickConnect.Address != address {
			t.Fatalf("lost the connection draft on return: %q", st.QuickConnect.Address)
		}
	}
	if issues := tt.Untracked(); len(issues) > 0 {
		t.Fatalf("untracked reads: %v", issues)
	}
	if issues := tt.StaticEffects(); len(issues) > 0 {
		t.Fatalf("static effects: %v", issues)
	}
}

func TestDesktopQuickConnectToLoopback(t *testing.T) {
	st, address, drain, wait := newLoopbackWorkspace(t)
	st.QuickConnect.AutoReconnect = false
	st.QuickConnect.Nickname = "DesktopUser"
	st.Prefs.EnableSoundEffects = false
	tt := ui.NewTester(func() { AppView(st) }, 1280, 800)
	defer tt.Close()
	drain()
	tt.Frame()
	if err := tt.Click("域名或 IP 地址，可包含端口"); err != nil {
		t.Fatal(err)
	}
	tt.Type(address)
	tt.Frame()
	if err := tt.Click("立即连接"); err != nil {
		t.Fatal(err)
	}
	wait("desktop quick connect", func() bool { return st.IsConnected() && st.ActiveSessionID != "" })
	tt.Frame()
	for _, label := range []string{"断开当前连接", "聊天消息输入框", "快捷音频"} {
		assertWithinWidth(t, tt, label, 1280)
	}
	if err := tt.Click("断开当前连接"); err != nil {
		t.Fatal(err)
	}
	wait("manual disconnect", func() bool { return st.HasSelectedSession() && !st.IsConnected() })
	tt.Frame()
	assertWithinWidth(t, tt, "重新连接", 1280)
}

func TestDesktopActiveServerTabStaysInView(t *testing.T) {
	st := newMobileTestStore(t, true)
	st.Prefs.InspectorOpen = false
	for i := 0; i < 8; i++ {
		sess := st.SessionByID(fmt.Sprintf("saved-%d", i))
		sess.Server.Name = fmt.Sprintf("测试服务器 %d · 一个很长的名称", i)
	}
	tt := ui.NewTester(func() { AppView(st) }, 1280, 800)
	defer tt.Close()
	tt.Frame()
	st.SelectSessionTab("saved-7")
	st.Bump()
	for _, width := range []float32{1280, 960, 860} {
		tt.Resize(width, 640)
		tt.Frame()
		next := assertWithinWidth(t, tt, "快速连接", width)
		last := assertWithinWidth(t, tt, st.Session().DisplayTitle(), width)
		if last.X+last.W > next.X || last.Y >= 48 {
			t.Fatalf("server tab %+v obscured by new connection action %+v", last, next)
		}
		assertWithinWidth(t, tt, "打开快捷命令", width)
	}
}
