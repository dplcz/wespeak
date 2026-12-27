package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
)

func TestHostMessageModalPhoneAndDesktop(t *testing.T) {
	for _, width := range []int{360, 1280} {
		st := newMobileTestStore(t, true)
		tester := ui.NewTester(func() { AppView(st) }, float32(width), 780)
		tester.Frame()

		// 1. modalquit with empty message shows fallback copy and closes via Back/Escape.
		st.OpenHostMessageModal("", "MaintSrv", "", true, false)
		st.Bump()
		tester.Frame()
		advanceFrames(tester, 180*time.Millisecond)
		assertWithinWidth(t, tester, "服务器已断开连接", float32(width))
		if !tester.HasText("服务器要求断开连接") {
			t.Fatalf("width=%d expected fallback modalquit copy", width)
		}
		if st.PhoneMode {
			tester.Key(0, ui.KeyBack)
		} else {
			tester.Key(0, ui.KeyEscape)
		}
		tester.Frame()
		if st.HostMessageModal.Open {
			t.Fatalf("width=%d expected modalquit modal to close", width)
		}

		// 2. modal with BBCode + DeferredPrivilegeKey opens PrivilegeKeyModal after dismissal.
		sessID := st.ActiveSessionID
		st.OpenHostMessageModal(sessID, "RulesSrv", "[b]欢迎使用[/b] [url=https://example.org]规则[/url]", false, true)
		st.Bump()
		tester.Frame()
		advanceFrames(tester, 180*time.Millisecond)
		assertWithinWidth(t, tester, "服务器公告", float32(width))
		if st.PrivilegeKeyModal.Open {
			t.Fatalf("width=%d PrivilegeKeyModal should be deferred while HostMessageModal is open", width)
		}
		if err := tester.Click("我知道了"); err != nil {
			t.Fatalf("width=%d failed to click 我知道了: %v", width, err)
		}
		tester.Frame()
		if st.HostMessageModal.Open {
			t.Fatalf("width=%d expected HostMessageModal to close on button click", width)
		}
		if !st.PrivilegeKeyModal.Open {
			tester.Close()
			t.Fatalf("width=%d expected deferred PrivilegeKeyModal to open", width)
		}
		tester.Close()
	}
}

func TestHostButtonFallbackLinkAndSafety(t *testing.T) {
	st := newMobileTestStore(t, true)
	var opened []string
	st.OpenExternalURL = func(raw string) {
		opened = append(opened, raw)
	}
	sess := st.Session()
	sess.Server.HostButtonURL = "https://example.org/docs"
	sess.Server.HostButtonTooltip = "帮助中心"

	tester := ui.NewTester(func() {
		components.HostButtonBadge(st, st.PaletteTokens(), sess, 26)
	}, 200, 80)
	defer tester.Close()
	tester.Frame()
	if err := tester.Click("帮助中心"); err != nil {
		t.Fatalf("failed to click HostButtonBadge fallback link: %v", err)
	}
	tester.Frame()
	if len(opened) != 1 || opened[0] != "https://example.org/docs" {
		t.Fatalf("expected https://example.org/docs opened, got %+v", opened)
	}

	// Unsafe scheme must never render a clickable link or invoke OpenExternalURL.
	opened = nil
	sess.Server.HostButtonURL = "javascript:alert(1)"
	st.Bump()
	tester.Frame()
	if err := tester.Click("帮助中心"); err == nil {
		t.Fatal("unsafe HostButtonURL should not remain clickable")
	}
	tester.Frame()
	if len(opened) != 0 {
		t.Fatalf("unsafe HostButtonURL must not open external URL, got %+v", opened)
	}
}
