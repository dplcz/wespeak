package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newUnsavedViewTestStore(t *testing.T) (*store.AppStore, chan func()) {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	st := store.NewAppStore(app)
	t.Cleanup(st.Shutdown)
	posted := make(chan func(), 16)
	st.Dispatch = func(fn func()) { posted <- fn }
	return st, posted
}

func waitPosted(t *testing.T, posted chan func()) {
	t.Helper()
	select {
	case fn := <-posted:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for dispatched UI update")
	}
}

func TestIdentitiesViewUnsavedIndicatorAndIsolation(t *testing.T) {
	st, posted := newUnsavedViewTestStore(t)
	idA, err := st.App.Identity.Create(t.Context(), service.CreateIdentityReq{
		Name: "主账号", DefaultNickname: "Alpha", MinSecurityLevel: 8, SetDefault: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	idB, err := st.App.Identity.Create(t.Context(), service.CreateIdentityReq{
		Name: "备用账号", DefaultNickname: "Beta", MinSecurityLevel: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Identities = []service.IdentityDTO{idA, idB}
	st.SelectIdentity(idA.ID)

	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		IdentitiesView(st)
	}, 1100, 760)
	view.Frame()
	if view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("expected clean identities view on open, texts=%v", view.Texts())
	}

	// Edit name -> unsaved pill appears.
	st.IdentityEditName = " 主账号-新 "
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") {
		t.Fatalf("expected 未保存修改 pill after edit, texts=%v", view.Texts())
	}

	// Empty name validation keeps dirty state & does not show 已保存.
	st.IdentityEditName = "   "
	st.Bump()
	view.Frame()
	if err := view.Click("保存修改"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("invalid save should keep 未保存修改 pill, texts=%v", view.Texts())
	}

	// Successful save trims, clears dirty immediately, keeps editor open, and shows 已保存.
	st.IdentityEditName = " 主账号-已改 "
	st.IdentityEditNick = "Alpha2"
	st.Bump()
	view.Frame()
	if err := view.Click("保存修改"); err != nil {
		t.Fatal(err)
	}
	waitPosted(t, posted) // SaveSelectedIdentity dispatch
	st.Bump()
	view.Frame()
	if view.HasText("未保存修改") || !view.HasText("已保存") {
		t.Fatalf("expected 已保存 pill immediately after save, texts=%v", view.Texts())
	}
	if st.IdentityEditName != "主账号-已改" || st.SelectedIdentityID != idA.ID {
		t.Fatalf("unexpected identity state after save: name=%q selected=%q", st.IdentityEditName, st.SelectedIdentityID)
	}
	waitPosted(t, posted) // RefreshIdentities dispatch

	// Switching to identity B must not inherit A's 已保存 pill.
	st.SelectIdentity(idB.ID)
	st.Bump()
	view.Frame()
	if view.HasText("已保存") || view.HasText("未保存修改") {
		t.Fatalf("expected clean state after switching identity, texts=%v", view.Texts())
	}
}

func TestSettingsViewUpdateMirrorUnsavedIndicator(t *testing.T) {
	st, _ := newUnsavedViewTestStore(t)
	defer st.WaitPrefs()
	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		SettingsView(st)
	}, 1100, 2200)
	view.Frame()
	if err := view.Click("版本与更新"); err != nil {
		t.Fatalf("expand 版本与更新: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if view.HasText("未保存修改") || view.HasText("已保存") {
		t.Fatalf("expected clean settings view initially, texts=%v", view.Texts())
	}

	// Invalid mirror URL shows 未保存修改 and preserves dirty on failed save.
	st.UpdateMirrorInput = "http://invalid.example.com/"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存修改") {
		t.Fatalf("expected 未保存修改 pill for mirror input, texts=%v", view.Texts())
	}
	if err := view.Click("保存"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("未保存修改") || view.HasText("已保存") || st.Prefs.UpdateMirrorPrefix != "" {
		t.Fatalf("invalid mirror URL should keep dirty state, texts=%v pref=%q", view.Texts(), st.Prefs.UpdateMirrorPrefix)
	}

	// Valid mirror URL clears dirty and shows 已保存.
	st.UpdateMirrorInput = "https://mirror.example.com/"
	st.Bump()
	view.Frame()
	if err := view.Click("保存"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if view.HasText("未保存修改") || !view.HasText("已保存") || st.Prefs.UpdateMirrorPrefix != "https://mirror.example.com/" {
		t.Fatalf("expected saved mirror state, texts=%v pref=%q", view.Texts(), st.Prefs.UpdateMirrorPrefix)
	}

	// Clear persists empty prefix and shows 已保存.
	if err := view.Click("清空"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if view.HasText("未保存修改") || !view.HasText("已保存") || st.Prefs.UpdateMirrorPrefix != "" {
		t.Fatalf("expected cleared mirror state, texts=%v pref=%q", view.Texts(), st.Prefs.UpdateMirrorPrefix)
	}
}
