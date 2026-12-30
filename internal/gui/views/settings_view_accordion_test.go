package views

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestSettingsViewAccordionDefaultsAndLiveSummaries(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	st := store.NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(func()) {}
	st.Bootstrap()
	st.Prefs.MinimizeToTray = true
	st.Prefs.EnableSoundEffects = true
	st.Prefs.SoundEffectsVolume = 0.8
	st.Prefs.NotifyPoke = true
	st.Prefs.NotifyPrivateMessage = true
	st.Prefs.ChatHistoryLimit = 25
	st.Settings.Hotkeys.PushToTalk = "CapsLock"
	st.Settings.Hotkeys.ToggleInputMute = "F3"

	view := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(st.PaletteTokens().UI)
		SettingsView(st)
	}, 1024, 1000)
	defer view.Close()
	view.Frame()

	// Top-level cards remain visible on entry.
	for _, want := range []string{"外观", "界面主题", "音频设置", "麦克风、扬声器与降噪"} {
		if !view.HasText(want) {
			t.Fatalf("expected top-level text %q to be visible, texts=%v", want, view.Texts())
		}
	}

	// Secondary headers and live summaries are visible while collapsed.
	for _, want := range []string{
		"窗口与提醒",
		"提示音: 80%",
		"聊天",
		"25 条",
		"数据与重置",
		"版本与更新",
	} {
		if !view.HasText(want) {
			t.Fatalf("expected collapsed summary text %q, texts=%v", want, view.Texts())
		}
	}
	if runtime.GOOS != "android" {
		for _, want := range []string{"快捷键", "按键说话: CapsLock", "全局切换: 1 / 4", "实验性虚拟局域网"} {
			if !view.HasText(want) {
				t.Fatalf("expected desktop collapsed text %q, texts=%v", want, view.Texts())
			}
		}
	}

	// Secondary inner controls start hidden.
	for _, hidden := range []string{"启用提示音效", "历史消息切换条数", "恢复默认设置", "下载加速地址（可选）"} {
		if view.HasText(hidden) {
			t.Fatalf("expected %q to be hidden while collapsed, texts=%v", hidden, view.Texts())
		}
	}
	if runtime.GOOS != "android" && (view.HasText("按键说话（按住）") || view.HasText("切换闭麦（全局）")) {
		t.Fatalf("expected hotkey controls hidden while collapsed, texts=%v", view.Texts())
	}

	// Dirty download mirror surfaces on collapsed header badge & summary.
	st.UpdateMirrorInput = "https://mirror.example.com/"
	st.Bump()
	view.Frame()
	if !view.HasText("未保存") || !view.HasText("有未保存修改") {
		t.Fatalf("expected dirty mirror summary while collapsed, texts=%v", view.Texts())
	}
}

func TestSettingsViewNestedHotkeysAndNavigationReset(t *testing.T) {
	if runtime.GOOS == "android" {
		t.Skip("desktop-only shortcuts section")
	}
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	st := store.NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(func()) {}
	st.Bootstrap()
	st.ActivePage = store.PageSettings

	view := ui.NewTester(func() {
		AppView(st)
	}, 1200, 1200)
	defer view.Close()
	view.Frame()

	// Expand shortcuts -> hold keys visible, global toggle sub-group still collapsed.
	if err := view.Click("快捷键"); err != nil {
		t.Fatalf("expand 快捷键: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("按键说话（按住）") || !view.HasText("全局快捷切换") {
		t.Fatalf("expected hold keys and nested group header, texts=%v", view.Texts())
	}
	if view.HasText("切换闭麦（全局）") {
		t.Fatalf("expected nested global hotkeys collapsed initially, texts=%v", view.Texts())
	}

	// Expand Level-2 nested group.
	if err := view.Click("全局快捷切换"); err != nil {
		t.Fatalf("expand 全局快捷切换: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("切换闭麦（全局）") || !view.HasText("显示 / 隐藏主窗口（全局）") {
		t.Fatalf("expected nested global hotkey rows after expand, texts=%v", view.Texts())
	}

	// Navigating away and back resets accordion local state cleanly.
	st.ActivePage = store.PageBookmarks
	st.Bump()
	view.Frame()
	st.ActivePage = store.PageSettings
	st.Bump()
	view.Frame()
	if view.HasText("按键说话（按住）") || view.HasText("切换闭麦（全局）") {
		t.Fatalf("expected shortcuts collapsed again after page navigation, texts=%v", view.Texts())
	}
}
