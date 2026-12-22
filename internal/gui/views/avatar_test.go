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
		st := newMobileTestStore(t, true)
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
		updates := make(chan func(), 2)
		st.Dispatch = func(fn func()) { updates <- fn }
		tester := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, width, 780)
		tester.Frame()
		st.OpenProfileModal()
		tester.Frame()
		advanceFrames(tester, 180*time.Millisecond)
		assertWithinWidth(t, tester, "选择头像", float32(width))
		if err := tester.Click("选择头像"); err != nil {
			t.Fatal(err)
		}
		select {
		case fn := <-updates:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("image preview timed out")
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
