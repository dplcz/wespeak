package views

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/service"
)

func TestLibraryBookmarkSelectionAndFiltering(t *testing.T) {
	st := newMobileTestStore(t, false)
	st.ActivePage = store.PageBookmarks
	st.Bookmarks = nil
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("服务器%04d", i)
		st.Bookmarks = append(st.Bookmarks, service.BookmarkDTO{ID: name, Name: name, Address: "voice.example.invalid:9987", Notes: "备注" + name})
	}
	tt := ui.NewTester(func() { AppView(st) }, 960, 640)
	defer tt.Close()
	defer checkLibraryBindings(t, tt)
	tt.Frame()
	if !tt.HasText("备注服务器0000") || tt.HasText("服务器0999") || len(tt.Texts()) > 150 {
		t.Fatalf("first bookmark not selected or list not virtualized (%d texts)", len(tt.Texts()))
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("服务器0001")
	if !tt.HasText("备注服务器0001") {
		t.Fatalf("selection did not update detail %v", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.HasText("备注服务器0002") {
		t.Fatal("arrow key failed to navigate bookmarks")
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	st.Bookmarks[1].Notes = "更新的备注"
	st.Bump()
	tt.Resize(1360, 800)
	tt.Frame()
	if !tt.HasText("更新的备注") {
		t.Fatal("selected bookmark lost or stale after update and resize")
	}
	st.BookmarkFilter = "服务器0999"
	st.Bump()
	tt.Frame()
	if !tt.HasText("备注服务器0999") || tt.HasText("更新的备注") {
		t.Fatal("filtered selection points to hidden bookmark")
	}
	st.BookmarkFilter = "unmatched"
	st.Bump()
	tt.Frame()
	click("清除筛选")
	click("服务器0001")
	click("编辑书签")
	if !st.BookmarkModal.Open || st.BookmarkModal.EditingID != st.Bookmarks[1].ID || st.BookmarkModal.Notes != "更新的备注" {
		t.Fatal("edit did not use selected bookmark")
	}
}

func TestLibraryIdentitySelection(t *testing.T) {
	st := newMobileTestStore(t, false)
	st.ActivePage = store.PageIdentities
	first := st.Identities[0]
	second := service.IdentityDTO{ID: "second", Name: "测试用户", DefaultNickname: "Example", UID: "example-second", SecurityLevel: 17}
	st.Identities = append(st.Identities, second)
	st.SelectIdentity(first.ID)
	tt := ui.NewTester(func() { AppView(st) }, 1280, 800)
	defer tt.Close()
	defer checkLibraryBindings(t, tt)
	tt.Frame()
	if err := tt.Click(second.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.SelectedIdentityID != second.ID || st.IdentityEditName != second.Name || st.IdentityEditNick != second.DefaultNickname || !tt.HasText("身份二维码") {
		t.Fatalf("selection did not update identity editor: %v", tt.Texts())
	}
	st.SelectIdentity(first.ID)
	st.Bump()
	tt.Resize(900, 700)
	tt.Frame()
	if st.SelectedIdentityID != first.ID || st.IdentityEditName != first.Name || tt.HasText("未保存修改") {
		t.Fatal("editor lost selection or incorrectly dirty after resize")
	}
}

func TestLibraryBookmarkEmptyAndConnected(t *testing.T) {
	st := newMobileTestStore(t, true)
	st.ActivePage = store.PageBookmarks
	saved := st.Bookmarks
	st.Bookmarks = nil
	tt := ui.NewTester(func() { AppView(st) }, 860, 600)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("新建第一个书签") || !tt.HasText("收藏当前服务器") {
		t.Fatal("empty library missing creation actions")
	}
	st.Bookmarks = saved
	st.Session().BookmarkID = saved[0].ID
	st.Bump()
	tt.Frame()
	if !tt.HasText("已连接") {
		t.Fatal("missing connection status")
	}
	if err := tt.Click("进入通话"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.ActivePage != store.PageWorkspace || st.ActiveSessionID != "sess-phone" {
		t.Fatal("connected bookmark did not reopen active session")
	}
}

func checkLibraryBindings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
