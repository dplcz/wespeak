package views

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newAudioAccordionTestStore(t *testing.T) (*store.AppStore, <-chan func()) {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	posted := make(chan func(), 16)
	st := store.NewAppStore(app)
	t.Cleanup(func() { st.Shutdown() })
	st.Dispatch = func(fn func()) {
		select {
		case posted <- fn:
		default:
		}
	}
	st.Bootstrap()
	// Drain Bootstrap's initial async callbacks so test-seeded state isn't overwritten mid-test.
	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case fn := <-posted:
			fn()
		case <-time.After(25 * time.Millisecond):
			return st, posted
		case <-deadline:
			return st, posted
		}
	}
}

func TestAudioViewAccordionDefaultCollapsedAndSummaries(t *testing.T) {
	st, _ := newAudioAccordionTestStore(t)
	st.Voice.CaptureMode = service.CaptureModeVAD
	st.Voice.VADMode = service.VADModeAuto
	st.Voice.VADSensitivity = 0.65
	st.Voice.VADHangoverMs = 350
	st.Voice.NoiseSuppression = service.NoiseSuppressionMedium
	st.Voice.EchoCancellationSupported = true
	st.Voice.EchoCancellation = true
	st.Voice.InputGainDB = 3.5
	st.Voice.SpeechDSPEnabled = true
	st.Voice.WhisperTarget = &service.WhisperTargetDTO{ClientIDs: []uint16{42}}
	st.Settings.Hotkeys.Whisper = "F6"
	st.BluetoothAudio.Supported = true
	st.BluetoothAudio.Devices = []service.BluetoothAudioDeviceDTO{{ID: "bt-1", Name: "Mate 90", IsEnabled: true}}
	st.BluetoothAudio.SelectedDeviceID = "bt-1"
	st.BluetoothAudio.DeviceID = "bt-1"
	st.BluetoothAudio.DeviceName = "Mate 90"
	st.BluetoothAudio.State = store.BTAudioStateConnected
	st.BluetoothAudio.BluetoothHeadsetConflict = true

	view := ui.NewTester(func() { AudioView(st) }, 1024, 1400)
	view.Frame()

	// Top-level controls are always visible on first screen.
	for _, want := range []string{"麦克风测试", "开麦方式", "整体播放音量"} {
		if !view.HasText(want) {
			t.Fatalf("expected top-level section %q visible on entry, texts=%v", want, view.Texts())
		}
	}
	if runtime.GOOS != "android" && !view.HasText("声音设备") {
		t.Fatal("expected 声音设备 visible on desktop")
	}

	// Collapsible headers + live summaries are visible while collapsed.
	wantSummaries := []string{
		"说话检测细调",
		"灵敏度 65% · 延时 350 毫秒",
		"生效中",
		"声音处理",
		"降噪: 标准 · 回声消除: 开 · 增益: +3.5 dB · 自动平衡: 开",
		"已启用",
	}
	if runtime.GOOS != "android" {
		wantSummaries = append(wantSummaries,
			"悄悄话设置",
			"对象: 成员 #42 · 按住 F6",
			"已就绪",
			"手机蓝牙音频接收",
			"Mate 90 · 蓝牙耳机可能冲突",
			"已连接",
		)
	}
	for _, want := range wantSummaries {
		if !view.HasText(want) {
			t.Fatalf("expected live summary %q visible while collapsed, texts=%v", want, view.Texts())
		}
	}

	// Detailed controls stay hidden until their section is expanded.
	for _, hidden := range []string{
		"说话识别灵敏度",
		"智能降噪",
		"增益与自动平衡",
		"麦克风音量增益",
		"自动音量平衡",
		"选择对象",
		"连接后自动修复无声（推荐）",
	} {
		if view.HasText(hidden) {
			t.Fatalf("expected %q hidden while sections are collapsed", hidden)
		}
	}
	if _, ok := view.Find("收尾延时"); ok {
		t.Fatal("expected 收尾延时 slider label hidden while 说话检测细调 is collapsed")
	}
	if _, ok := view.Find("回声消除开关"); ok {
		t.Fatal("expected 回声消除开关 hidden while 声音处理 is collapsed")
	}

	// Switching processing controls to off / unsupported removes echo text and shows 原声 badge.
	st.Voice.NoiseSuppression = service.NoiseSuppressionOff
	st.Voice.EchoCancellationSupported = false
	st.Voice.EchoCancellation = false
	st.Voice.InputGainDB = 0
	st.Voice.SpeechDSPEnabled = false
	st.Bump()
	view.Frame()
	if !view.HasText("降噪: 关 · 增益: 0 dB · 自动平衡: 关") || !view.HasText("原声") {
		t.Fatalf("expected updated 原声 summary, texts=%v", view.Texts())
	}
	if _, ok := view.Find("回声消除"); ok {
		t.Fatal("expected 回声消除 omitted from summary when unsupported")
	}
}

func TestAudioViewAccordionExpandCollapseAndInteractions(t *testing.T) {
	st, posted := newAudioAccordionTestStore(t)
	st.Voice.CaptureMode = service.CaptureModeVAD
	st.Voice.VADMode = service.VADModeAuto
	st.Voice.VADSensitivity = 0.5
	st.Voice.VADHangoverMs = 500
	st.Voice.NoiseSuppression = service.NoiseSuppressionMedium
	st.Voice.EchoCancellationSupported = true
	st.Voice.EchoCancellation = false
	st.Voice.InputGainDB = 0
	st.Voice.SpeechDSPEnabled = false
	st.Voice.WhisperTarget = &service.WhisperTargetDTO{ClientIDs: []uint16{7}}
	st.BluetoothAudio.Supported = true
	st.BluetoothAudio.SupportsRouteWake = true
	st.BluetoothAudio.Devices = []service.BluetoothAudioDeviceDTO{{ID: "bt-1", Name: "Pixel 9", IsEnabled: true}}
	st.BluetoothAudio.SelectedDeviceID = "bt-1"
	st.BluetoothAudio.DeviceID = "bt-1"
	st.BluetoothAudio.DeviceName = "Pixel 9"
	st.BluetoothAudio.State = store.BTAudioStateConnected
	st.BluetoothAudio.BluetoothHeadsetConflict = true

	view := ui.NewTester(func() { AudioView(st) }, 1024, 1600)
	view.Frame()

	// 1. Speech detection section: expand -> verify controls -> keyboard collapse & reopen.
	if err := view.Click("说话检测细调"); err != nil {
		t.Fatalf("expand 说话检测细调: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("说话识别灵敏度") || !view.HasText("收尾延时") {
		t.Fatalf("expected speech detection controls after expand, texts=%v", view.Texts())
	}

	// Switch to manual threshold mode and verify summary + slider adapt.
	st.Voice.VADMode = service.VADModeManual
	st.Voice.VADThresholdDB = -40
	st.Bump()
	view.Frame()
	if !view.HasText("触发音量阈值") || !view.HasText("触发阈值 40 · 延时 500 毫秒") {
		t.Fatalf("expected manual threshold controls and summary, texts=%v", view.Texts())
	}

	// Switch to PTT on desktop and verify PTT hotkey stays top-level while detection shows 未启用.
	if runtime.GOOS != "android" {
		st.Voice.CaptureMode = service.CaptureModePTT
		st.Bump()
		view.Frame()
		if !view.HasText("按键说话快捷键") || !view.HasText("未启用") {
			t.Fatalf("expected top-level PTT binding and 未启用 badge, texts=%v", view.Texts())
		}
		if err := view.Click("说话检测细调"); err != nil {
			t.Fatalf("collapse 说话检测细调: %v", err)
		}
		advanceFrames(view, 300*time.Millisecond)
		if _, ok := view.Find("收尾延时"); ok {
			t.Fatal("expected 收尾延时 hidden after collapse")
		}
		view.Key(0, ui.KeySpace)
		advanceFrames(view, 300*time.Millisecond)
		if _, ok := view.Find("收尾延时"); !ok {
			t.Fatal("expected Space to re-expand focused accordion header")
		}
		view.Key(0, ui.KeyEnter)
		advanceFrames(view, 300*time.Millisecond)
		if _, ok := view.Find("收尾延时"); ok {
			t.Fatal("expected Enter to collapse focused accordion header")
		}
	}

	// 2. Audio processing + Level-2 nested 增益与自动平衡.
	if err := view.Click("声音处理"); err != nil {
		t.Fatalf("expand 声音处理: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("智能降噪") || !view.HasText("增益与自动平衡") {
		t.Fatalf("expected level-1 processing controls, texts=%v", view.Texts())
	}
	if _, ok := view.Find("回声消除开关"); !ok {
		t.Fatal("expected 回声消除开关 visible inside expanded 声音处理")
	}
	if view.HasText("麦克风音量增益") || view.HasText("自动音量平衡") {
		t.Fatal("expected level-2 gain & balance controls collapsed by default")
	}
	if err := view.Click("增益与自动平衡"); err != nil {
		t.Fatalf("expand 增益与自动平衡: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("麦克风音量增益") {
		t.Fatal("expected 麦克风音量增益 visible after expanding level-2 group")
	}
	// Focus the 自动音量平衡 switch via Tab from the expanded level-2 header and toggle with Space,
	// since the sibling title text shares the same accessible name "自动音量平衡".
	for {
		select {
		case fn := <-posted:
			fn()
		default:
			goto drained
		}
	}
drained:
	view.Key(0, ui.KeyTab) // slider 麦克风音量增益
	view.Key(0, ui.KeyTab) // switch 自动音量平衡
	if !view.Focused("自动音量平衡") {
		t.Fatalf("expected Tab to focus 自动音量平衡 switch")
	}
	view.Key(0, ui.KeySpace)
	deadline := time.After(3 * time.Second)
	for {
		loaded, err := st.App.Connection.GetSettings(t.Context(), service.GetSettingsReq{})
		if err == nil && loaded.Settings.Audio.SpeechDSPEnabled {
			break
		}
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for SetSpeechDSP persistence")
		}
	}
	// Drain the completion callback from SetSpeechDSP so it settles before frame checks.
	select {
	case fn := <-posted:
		fn()
	case <-time.After(200 * time.Millisecond):
	}
	view.Frame()
	if !st.Voice.SpeechDSPEnabled {
		t.Fatal("expected SpeechDSPEnabled=true after toggling 自动音量平衡 switch")
	}
	if !view.HasText("增益: 0 dB · 自动平衡: 开") {
		t.Fatalf("expected level-2 live summary to update, texts=%v", view.Texts())
	}

	// Collapse level-1 hides level-2 contents too.
	if err := view.Click("声音处理"); err != nil {
		t.Fatalf("collapse 声音处理: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if view.HasText("麦克风音量增益") || view.HasText("智能降噪") {
		t.Fatal("expected processing and nested controls hidden after collapse")
	}

	if runtime.GOOS == "android" {
		return
	}

	// 3. Whisper section actions (seed target after SetSpeechDSP's server snapshot replaced st.Voice).
	st.Voice.WhisperTarget = &service.WhisperTargetDTO{ClientIDs: []uint16{7}}
	st.Bump()
	view.Frame()
	if err := view.Click("悄悄话设置"); err != nil {
		t.Fatalf("expand 悄悄话设置: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if err := view.Click("选择对象"); err != nil {
		t.Fatalf("click 选择对象: %v", err)
	}
	if !st.WhisperModal.Open {
		t.Fatal("expected 选择对象 to open WhisperModal")
	}
	if err := view.Click("清除"); err != nil {
		t.Fatalf("click 清除: %v", err)
	}
	view.Frame()
	if st.Voice.WhisperTarget != nil {
		t.Fatal("expected 清除 to reset WhisperTarget")
	}

	// 4. Bluetooth section shows controls and conflict warning when expanded.
	if err := view.Click("手机蓝牙音频接收"); err != nil {
		t.Fatalf("expand 手机蓝牙音频接收: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("断开") || !view.HasText("无声修复") || !view.HasText("连接后自动修复无声（推荐）") {
		t.Fatalf("expected bluetooth action controls after expand, texts=%v", view.Texts())
	}
}

func TestAudioViewAccordionPhoneModeBounds(t *testing.T) {
	st, _ := newAudioAccordionTestStore(t)
	st.PhoneMode = true
	st.Voice.EchoCancellationSupported = true
	st.BluetoothAudio.Supported = true
	st.BluetoothAudio.SupportsRouteWake = true
	st.BluetoothAudio.Devices = []service.BluetoothAudioDeviceDTO{{ID: "bt-1", Name: "Mate 90 Pro Max", IsEnabled: true}}
	st.BluetoothAudio.SelectedDeviceID = "bt-1"
	st.BluetoothAudio.DeviceID = "bt-1"
	st.BluetoothAudio.DeviceName = "Mate 90 Pro Max"
	st.BluetoothAudio.State = store.BTAudioStateConnected
	st.BluetoothAudio.BluetoothHeadsetConflict = true

	view := ui.NewTester(func() { AudioView(st) }, 360, 2200)
	view.Frame()

	headers := []string{"说话检测细调", "声音处理"}
	if runtime.GOOS != "android" {
		headers = append(headers, "悄悄话设置", "手机蓝牙音频接收")
	}
	for _, title := range []string{"整体播放音量"} {
		assertWithinWidth(t, view, title, 360)
	}
	for _, h := range headers {
		r := assertWithinWidth(t, view, h, 360)
		if r.H < 56 {
			t.Fatalf("expected phone accordion header %q touch height >= 56, got %.1f", h, r.H)
		}
		if err := view.Click(h); err != nil {
			t.Fatalf("expand %q in PhoneMode: %v", h, err)
		}
		advanceFrames(view, 300*time.Millisecond)
	}

	assertWithinWidth(t, view, "智能降噪", 360)
	assertWithinWidth(t, view, "回声消除开关", 360)
	if err := view.Click("增益与自动平衡"); err != nil {
		t.Fatalf("expand 增益与自动平衡 in PhoneMode: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	assertWithinWidth(t, view, "麦克风音量增益", 360)
	assertWithinWidth(t, view, "自动音量平衡", 360)

	if runtime.GOOS != "android" {
		assertWithinWidth(t, view, "选择对象", 360)
		assertWithinWidth(t, view, "断开", 360)
		assertWithinWidth(t, view, "无声修复", 360)
	}
}

func TestAudioViewAccordionStateResetsOnReentry(t *testing.T) {
	st, _ := newAudioAccordionTestStore(t)
	st.ActivePage = store.PageAudio
	view := ui.NewTester(func() { AppView(st) }, 1200, 1200)
	view.Frame()

	if err := view.Click("声音处理"); err != nil {
		t.Fatalf("expand 声音处理: %v", err)
	}
	advanceFrames(view, 300*time.Millisecond)
	if !view.HasText("智能降噪") {
		t.Fatal("expected 声音处理 open")
	}

	// Navigating away and back re-initializes view-local accordion state to collapsed.
	st.ActivePage = store.PageSettings
	st.Bump()
	view.Frame()
	st.ActivePage = store.PageAudio
	st.Bump()
	view.Frame()
	if view.HasText("智能降噪") {
		t.Fatal("expected 声音处理 collapsed again on re-entry")
	}
}

func TestAudioViewFormatHelpers(t *testing.T) {
	p := theme.ForDark(true)
	for _, tc := range []struct {
		gain float64
		want string
	}{
		{0, "0 dB"},
		{-0.01, "0 dB"},
		{3, "+3 dB"},
		{-2.5, "-2.5 dB"},
		{12.04, "+12 dB"},
	} {
		if got := formatGainDB(tc.gain); got != tc.want {
			t.Errorf("formatGainDB(%v) = %q, want %q", tc.gain, got, tc.want)
		}
	}

	sum, badge, _, _ := speechDetectionSummary(service.VoiceStatusDTO{
		CaptureMode:    service.CaptureModeVAD,
		VADMode:        service.VADModeAuto,
		VADSensitivity: 0.72,
		VADHangoverMs:  0,
	}, p)
	if badge != "生效中" || !strings.Contains(sum, "72%") || !strings.Contains(sum, "500") {
		t.Fatalf("unexpected auto summary: %q badge=%q", sum, badge)
	}

	sum, badge, _, _ = speechDetectionSummary(service.VoiceStatusDTO{
		CaptureMode:   service.CaptureModeContinuous,
		VADHangoverMs: 400,
	}, p)
	if badge != "未启用" || !strings.Contains(sum, "持续开麦") {
		t.Fatalf("unexpected continuous summary: %q badge=%q", sum, badge)
	}
}
