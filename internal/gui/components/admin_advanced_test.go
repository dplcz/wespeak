package components

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func TestAdvancedAdminPages(t *testing.T) {
	for _, width := range []int{320, 360, 1024} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			st, sess := newPopulatedTestStore(t)
			st.PhoneMode = width < 500
			st.OpenEditChannelModal(sess.ChannelsByID[2])
			st.Bump()
			view := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(st.PaletteTokens().UI)
				channelEditorModal(st)
				serverEditModal(st)
			}, float32(width), 600)
			defer view.Close()
			view.Frame()
			view.Frame()
			check := func(label string) {
				t.Helper()
				b, ok := view.Find(label)
				if !ok || b.W <= 0 || b.X < 0 || b.Y < 0 || b.X+b.W > float32(width)+1 || b.Y+b.H > 601 {
					t.Fatalf("%q not visible: %+v, texts: %v", label, b, view.Texts())
				}
			}
			click := func(label string) {
				t.Helper()
				check(label)
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
				view.Frame()
				view.Frame()
			}
			check("频道名称")
			click("语音")
			check("频道语音加密")
			check("保存修改")
			click("高级")
			check("频道读音名")
			check("保存修改")
			click("取消")
			if st.ChannelEditorModal.Open {
				t.Fatal("channel cancel failed")
			}
			st.ServerEditModal = store.ServerEditModalState{Open: true, Name: "Test", HostMessageMode: "none", HasPassword: true}
			st.Bump()
			view.Frame()
			view.Frame()
			for _, item := range []struct{ tab, field string }{
				{"外观", "服务器图标 ID"}, {"分组", "默认服务器组"}, {"版本", "桌面最低版本"}, {"防刷屏", "每次扣减积分"}, {"常规", "服务器名称"},
			} {
				click(item.tab)
				check(item.field)
				check("保存设置")
			}
			click("取消")
			if st.ServerEditModal.Open {
				t.Fatal("server cancel failed")
			}
			assertCleanReactiveTest(t, view)
		})
	}
}

func assertCleanReactiveTest(t *testing.T, view *ui.Tester) {
	t.Helper()
	if u := view.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if s := view.StaticEffects(); len(s) > 0 {
		t.Fatalf("static effects: %v", s)
	}
	if w := view.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
}
