package store

import (
	"runtime"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestMicrophonePermissionNotice(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	updates := make(chan func(), 2)
	st := &AppStore{App: app, Dispatch: func(fn func()) { updates <- fn }}
	st.ApplyEvent(service.Event{
		Name: service.EventVoiceDevice,
		Payload: service.VoiceDeviceEvent{
			Kind: service.AudioDeviceKindCapture, Error: "denied", ErrorCode: service.ErrCodeMicrophonePermission,
		},
	})
	// Device and voice-status refreshes still complete after the error.
	for range 2 {
		select {
		case apply := <-updates:
			apply()
		case <-time.After(3 * time.Second):
			t.Fatal("audio state did not refresh")
		}
	}
	want := "请在系统设置的“隐私与安全性”中允许麦克风访问，然后重试"
	if runtime.GOOS == "linux" {
		want = "请在系统声音设置中检查麦克风，并允许应用录音后重试"
	}
	if len(st.PendingToasts) != 1 || st.PendingToasts[0].Title != want {
		t.Fatalf("unexpected microphone notice: %+v", st.PendingToasts)
	}
}

func TestAudioLevelRepaintGating(t *testing.T) {
	st := &AppStore{
		ActivePage:     PageWorkspace,
		DefaultSession: NewSessionState(),
	}
	st.DefaultSession.State = service.ConnectionStateConnected
	st.SetWindowVisible(true)

	b := NewEventBridge(st)
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	prev := service.AudioLevelDTO{RMSDB: -30.0, PeakDB: -22.0, Active: true}

	// 1. Hidden window suppresses all repaints.
	st.SetWindowVisible(false)
	if b.shouldRepaintAudioLevel(prev, false, service.AudioLevelDTO{}, t0, time.Time{}) {
		t.Fatal("expected hidden window to suppress audio level repaint")
	}
	st.SetWindowVisible(true)

	// 2. Workspace VoiceDock caps continuous RMS updates to 10Hz (>=100ms) and >=1.8 dB delta.
	if b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -24.0, Active: true}, true, prev, t0.Add(50*time.Millisecond), t0) {
		t.Fatal("expected workspace meter update within 100ms to be throttled")
	}
	if b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -28.5, Active: true}, true, prev, t0.Add(120*time.Millisecond), t0) {
		t.Fatal("expected workspace meter delta <1.8 dB to be skipped")
	}
	if !b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -28.0, Active: true}, true, prev, t0.Add(120*time.Millisecond), t0) {
		t.Fatal("expected workspace meter delta >=1.8 dB after 100ms to repaint")
	}
	// Active/Whispering edge transitions must bypass the 10Hz cadence immediately.
	if !b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -30.0, Active: false}, true, prev, t0.Add(20*time.Millisecond), t0) {
		t.Fatal("expected talking active transition to repaint immediately")
	}

	// 3. Muted/deafened state suppresses repaints unless offline mic test is running.
	st.Voice.InputMuted = true
	if b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -20.0, Active: false}, true, prev, t0.Add(200*time.Millisecond), t0) {
		t.Fatal("expected muted workspace to suppress audio level repaint")
	}
	st.Voice.InputMuted = false

	// 4. Audio settings page keeps full 20Hz responsiveness (0.6 dB threshold, no 100ms cap).
	st.ActivePage = PageAudio
	if !b.shouldRepaintAudioLevel(service.AudioLevelDTO{RMSDB: -29.2, PeakDB: -22.0, Active: true}, true, prev, t0.Add(50*time.Millisecond), t0) {
		t.Fatal("expected audio page to keep 20Hz responsiveness for >=0.6 dB delta")
	}
}
