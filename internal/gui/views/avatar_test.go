package views

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestAvatarPreviewAtPhoneAndDesktopWidths(t *testing.T) {
	for _, width := range []int{360, 1280} {
		// Bootstrap also posts device refreshes. Install the dispatcher before
		// startup and wait for the specific photo operation, in either order.
		updates := make(chan func(), 8)
		st := newMobileTestStoreWithDispatch(t, true, func(fn func()) { updates <- fn })
		path := filepath.Join(t.TempDir(), "photo.png")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 12, 12))); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		st.OpenFileDialog = func(string, []string) (string, error) { return path, nil }
		tester := ui.NewTester(func() { AppView(st) }, float32(width), 780)
		tester.Frame()
		st.OpenProfileModal()
		st.Bump()
		tester.Frame()
		advanceFrames(tester, 180*time.Millisecond)
		assertWithinWidth(t, tester, "选择头像", float32(width))
		if err := tester.Click("选择头像"); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(3 * time.Second)
		for st.ProfileModal.Avatar.Choosing {
			select {
			case fn := <-updates:
				fn()
			case <-deadline:
				t.Fatal("image preview timed out")
			}
		}
		if draft := st.ProfileModal.Avatar; draft.Preview == nil || draft.Error != "" {
			t.Fatalf("width %d: no photo preview, error %q", width, draft.Error)
		}
		tester.Frame()
		assertWithinWidth(t, tester, "确认上传", float32(width))
		assertWithinWidth(t, tester, "放弃", float32(width))
		if err := tester.Click("放弃"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		if st.ProfileModal.Avatar.Pending() || !tester.HasText("选择头像") {
			t.Fatal("discard did not clear local preview")
		}
	}
}
