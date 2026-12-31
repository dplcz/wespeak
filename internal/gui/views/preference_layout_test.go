package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func TestPreferencesKeepExpandedControlsAcrossDesktopResize(t *testing.T) {
	st := newMobileTestStore(t, false)
	st.ActivePage = store.PageSettings
	view := ui.NewTester(func() { AppView(st) }, 1280, 900)
	defer view.Close()
	view.Frame()

	for _, label := range []string{"打开音频设置", "声音处理", "增益与自动平衡"} {
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		advanceFrames(view, 300*time.Millisecond)
	}
	for _, width := range []float32{1280, 760, 1440} {
		view.Resize(width, 1080)
		view.Frame()
		advanceFrames(view, 300*time.Millisecond)
		title := assertWithinWidth(t, view, "麦克风测试", width)
		assertWithinWidth(t, view, "麦克风音量增益", width)
		assertWithinWidth(t, view, "自动音量平衡", width)
		action := assertWithinWidth(t, view, "开始试麦", width)
		if action.Y+action.H > 640 {
			t.Errorf("microphone test outside first screen at %.0f px: %+v", width, action)
		}
		if width == 760 {
			if title.Y+title.H > action.Y {
				t.Errorf("narrow layout should place the action below its label: title=%+v, action=%+v", title, action)
			}
		} else {
			legend := assertWithinWidth(t, view, "背景音", width)
			span := action.X + action.W - title.X
			if title.Y <= action.Y || title.Y > legend.Y || span > 960 {
				t.Errorf("wide layout should center labels next to controls within the sheet: title=%+v, action=%+v", title, action)
			}
		}
	}
	if reads := view.Untracked(); len(reads) > 0 {
		t.Errorf("untracked settings reads: %v", reads)
	}
}
