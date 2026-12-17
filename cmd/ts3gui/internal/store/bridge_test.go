package store

import (
	"testing"
	"time"

	"ts3client/service"
)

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
