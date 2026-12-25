package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/voice/audio"
)

type pendingMicManager struct {
	audio.DeviceManager
	blocked atomic.Bool
	opened  chan audio.CaptureStream
	release chan struct{}
}

func (m *pendingMicManager) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	stream, err := m.DeviceManager.OpenCapture(cfg)
	if err == nil && !m.blocked.Swap(true) {
		m.opened <- stream
		<-m.release
	}
	return stream, err
}

func TestPendingMicTestIsCanceled(t *testing.T) {
	for _, action := range []string{"stop", "close", "replace"} {
		t.Run(action, func(t *testing.T) {
			mgr := &pendingMicManager{
				DeviceManager: ts3mock.NewAudioDeviceManager(),
				opened:        make(chan audio.CaptureStream, 1),
				release:       make(chan struct{}),
			}
			app, err := NewApp(AppOptions{ConfigDir: t.TempDir(), DeviceManager: mgr})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			result := make(chan error, 1)
			go func() {
				_, err := app.startMicTest("", true)
				result <- err
			}()
			var stale audio.CaptureStream
			select {
			case stale = <-mgr.opened:
			case err := <-result:
				t.Fatalf("unexpected early return: %v", err)
			}
			switch action {
			case "stop":
				app.stopMicTest()
			case "close":
				err = app.Close()
			case "replace":
				_, err = app.startMicTest("", false)
			}
			close(mgr.release)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-result; !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
			if err := stale.ReadFrame(context.Background(), make([]float32, stale.FrameSize())); !errors.Is(err, audio.ErrStreamClosed) {
				t.Fatalf("superseded capture still open: %v", err)
			}
			app.micTestMu.Lock()
			active := app.micTest
			app.micTestMu.Unlock()
			if (active != nil) != (action == "replace") || (active != nil && active.loopback) {
				t.Fatal("late open replaced the current mic test")
			}
		})
	}
}

func TestOfflineMicTestLifecycleAndAutoStopOnConnect(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	mockAudio.SetFrameInterval(5 * time.Millisecond)
	mockAudio.SetAmplitude(0.15)

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AudioLevelInterval:     10 * time.Millisecond,
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	evCh, unsub := app.Subscribe(64)
	defer unsub()

	ctx := context.Background()

	// 1. Start offline mic test with loopback enabled.
	st, err := app.AudioDevice.StartMicTest(ctx, StartMicTestReq{Loopback: true})
	if err != nil {
		t.Fatalf("StartMicTest failed: %v", err)
	}
	if !st.Running || !st.Loopback || st.UsingActiveSession || st.InputDevice.ID == "" || st.OutputDevice.ID == "" {
		t.Fatalf("unexpected mic test status: %+v", st)
	}

	// Wait for at least one throttled AudioLevelEvent with SessionID == "".
	gotLevel := false
	deadline := time.After(2 * time.Second)
	for !gotLevel {
		select {
		case ev := <-evCh:
			if ev.Name == EventAudioLevel {
				if payload, ok := ev.Payload.(AudioLevelEvent); ok && payload.SessionID == "" && payload.Level.RMSDB > -110 {
					gotLevel = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for offline EventAudioLevel")
		}
	}

	// 2. Live-update audio settings while offline mic test is running.
	if _, err := app.Voice.SetNoiseSuppression(ctx, SetNoiseSuppressionReq{Level: NoiseSuppressionHigh}); err != nil {
		t.Fatalf("SetNoiseSuppression during mic test: %v", err)
	}
	if _, err := app.Voice.SetInputGain(ctx, SetInputGainReq{GainDB: 6.0}); err != nil {
		t.Fatalf("SetInputGain during mic test: %v", err)
	}
	if _, err := app.AudioDevice.SetInputDevice(ctx, SetAudioDeviceReq{DeviceID: "mic-usb"}); err != nil {
		t.Fatalf("SetInputDevice during mic test: %v", err)
	}

	// 3. Explicit stop releases streams cleanly.
	stopped, err := app.AudioDevice.StopMicTest(ctx, StopMicTestReq{})
	if err != nil || stopped.Running {
		t.Fatalf("StopMicTest failed: status=%+v err=%v", stopped, err)
	}

	// 4. Restart mic test, then connect to mock server — Connect must auto-stop offline test
	// and subsequent StartMicTest while connected must report UsingActiveSession without stealing devices.
	if _, err := app.AudioDevice.StartMicTest(ctx, StartMicTestReq{}); err != nil {
		t.Fatalf("restart StartMicTest failed: %v", err)
	}

	srv := ts3mock.Start(t)
	defer srv.Close()
	autoRec := false
	if _, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "MicTester",
		AutoReconnect: &autoRec,
	}); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	activeSt, err := app.AudioDevice.StartMicTest(ctx, StartMicTestReq{})
	if err != nil {
		t.Fatalf("StartMicTest while connected failed: %v", err)
	}
	if activeSt.Running || !activeSt.UsingActiveSession {
		t.Fatalf("expected UsingActiveSession=true while connected, got %+v", activeSt)
	}
}
