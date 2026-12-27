package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func TestPrivilegeKeyDismissalClearsInput(t *testing.T) {
	for _, width := range []int{360, 1280} {
		st := newMobileTestStore(t, true)
		tester := ui.NewTester(func() { AppView(st) }, float32(width), 780)
		tester.Frame()
		st.OpenPrivilegeKeyModal("", true)
		st.Bump()
		tester.Frame()
		advanceFrames(tester, 180*time.Millisecond)
		assertWithinWidth(t, tester, "兑换权限密钥", float32(width))
		tester.Type("TEST-KEY")
		tester.Frame()
		if st.PrivilegeKeyModal.Token != "TEST-KEY" || tester.HasText("TEST-KEY") {
			t.Fatal("key entry was unavailable or displayed in plain text")
		}
		if st.PhoneMode {
			tester.Key(0, ui.KeyBack)
		} else {
			tester.Key(0, ui.KeyEscape)
		}
		tester.Frame()
		if st.PrivilegeKeyModal != (store.PrivilegeKeyModalState{}) {
			t.Errorf("width=%d phone=%v open=%v dismissed privilege key input was retained", width, st.PhoneMode, st.PrivilegeKeyModal.Open)
		}
	}
}
