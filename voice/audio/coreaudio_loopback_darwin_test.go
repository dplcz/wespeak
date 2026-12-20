//go:build darwin && !ios

package audio

import (
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
)

// coreAudioCaptureAuthStatus queries TCC microphone status without triggering a
// blocking permission dialog on headless CI runners.
func coreAudioCaptureAuthStatus() (int, error) {
	media, err := audioMediaType()
	if err != nil {
		return -1, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	sel := objc.RegisterName
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	device := objc.ID(objc.GetClass("AVCaptureDevice"))
	if device == 0 || media == 0 {
		return -1, errors.New("voice/audio: AVCaptureDevice unavailable")
	}
	return objc.Send[int](device, sel("authorizationStatusForMediaType:"), media), nil
}

// TestCoreAudioLoopback verifies real Core Audio device enumeration, playback,
// and (when microphone permission is available) stereo capture loopback through
// a virtual audio driver such as BlackHole 2ch.
//
// Example:
//
//	WESPEAK_COREAUDIO_TEST_DEVICE="BlackHole 2ch" CGO_ENABLED=0 go test -v -count=1 -run '^TestCoreAudioLoopback$' ./voice/audio
//
// Set WESPEAK_COREAUDIO_ALLOW_PROMPT=1 on an interactive Mac to allow requesting
// microphone access if it has not yet been granted.
func TestCoreAudioLoopback(t *testing.T) {
	target := os.Getenv("WESPEAK_COREAUDIO_TEST_DEVICE")
	if target == "" {
		t.Skip("set WESPEAK_COREAUDIO_TEST_DEVICE to a virtual audio device name or UID (e.g. BlackHole 2ch)")
	}
	mgr, err := NewDeviceManager()
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	playDevices, err := mgr.ListPlaybackDevices()
	if err != nil {
		t.Fatalf("ListPlaybackDevices: %v", err)
	}
	outDev, err := matchAudioDevice(playDevices, target)
	if err != nil {
		t.Fatalf("playback device %q not found in %+v: %v", target, playDevices, err)
	}
	capDevices, err := mgr.ListCaptureDevices()
	if err != nil {
		t.Fatalf("ListCaptureDevices: %v", err)
	}
	inDev, err := matchAudioDevice(capDevices, target)
	if err != nil {
		t.Fatalf("capture device %q not found in %+v: %v", target, capDevices, err)
	}

	alive, err := coreAudioDeviceAlive(outDev.ID, DeviceKindPlayback)
	if err != nil || !alive {
		t.Fatalf("coreAudioDeviceAlive(%q) = %v, %v", outDev.ID, alive, err)
	}
	if _, err := mgr.OpenPlayback(StreamConfig{DeviceID: "wespeak_ci.missing"}); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("missing playback device returned %v, want ErrDeviceNotFound", err)
	}

	out, err := mgr.OpenPlayback(StreamConfig{DeviceID: outDev.ID})
	if err != nil {
		t.Fatalf("OpenPlayback(%q): %v", outDev.ID, err)
	}
	defer out.Close()
	if out.Device().ID != outDev.ID || out.Channels() != 2 || out.SampleRate() != DefaultSampleRate {
		t.Fatalf("unexpected playback stream: device=%+v ch=%d rate=%d", out.Device(), out.Channels(), out.SampleRate())
	}

	tone := verifyTone()
	allowPrompt := os.Getenv("WESPEAK_COREAUDIO_ALLOW_PROMPT") == "1"
	if !allowPrompt {
		status, err := coreAudioCaptureAuthStatus()
		if err != nil {
			t.Fatalf("check microphone authorization: %v", err)
		}
		if status != 3 { // AVAuthorizationStatusAuthorized
			for range 5 {
				if err := out.WriteFrame(tone); err != nil {
					t.Fatalf("WriteFrame: %v", err)
				}
			}
			if err := out.Close(); err != nil {
				t.Fatalf("playback close: %v", err)
			}
			if err := out.WriteFrame(tone); !errors.Is(err, ErrStreamClosed) {
				t.Fatalf("closed playback returned %v, want ErrStreamClosed", err)
			}
			t.Skipf("Core Audio playback verified on %q (%s); skipping capture loopback because microphone status=%d (set WESPEAK_COREAUDIO_ALLOW_PROMPT=1 on an interactive Mac)", outDev.Name, outDev.ID, status)
		}
	}

	in, err := mgr.OpenCapture(StreamConfig{DeviceID: inDev.ID, Channels: 2})
	if err != nil {
		t.Fatalf("OpenCapture(%q): %v", inDev.ID, err)
	}
	defer in.Close()
	if in.Device().ID != inDev.ID || in.Channels() != 2 || in.SampleRate() != DefaultSampleRate {
		t.Fatalf("unexpected capture stream: device=%+v ch=%d rate=%d", in.Device(), in.Channels(), in.SampleRate())
	}

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for range 3 {
		if err := out.WriteFrame(tone); err != nil {
			t.Fatalf("prefill WriteFrame: %v", err)
		}
	}
	writer := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(DefaultBufferDuration)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				writer <- nil
				return
			case <-ticker.C:
				if err := out.WriteFrame(tone); err != nil {
					writer <- err
					return
				}
			}
		}
	}()

	buf := make([]float32, len(tone))
	var lastErr error
	for good := 0; good < 10; {
		if err := in.ReadFrame(ctx, buf); err != nil {
			t.Fatalf("capture read: %v, last waveform: %v", err, lastErr)
		}
		lastErr = verifyStereo(buf)
		if lastErr != nil {
			good = 0
		} else {
			good++
		}
	}
	cancel()
	if err := <-writer; err != nil {
		t.Fatalf("playback writer: %v", err)
	}
	if err := in.Close(); err != nil {
		t.Fatalf("capture close: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("playback close: %v", err)
	}
	if err := in.ReadFrame(t.Context(), buf); !errors.Is(err, ErrStreamClosed) {
		t.Fatalf("closed capture returned %v, want ErrStreamClosed", err)
	}
	if err := out.WriteFrame(tone); !errors.Is(err, ErrStreamClosed) {
		t.Fatalf("closed playback returned %v, want ErrStreamClosed", err)
	}
	t.Logf("%s -> %s: 10 consecutive 48 kHz stereo frames, left 500 Hz / right 1000 Hz", outDev.Name, inDev.Name)
}
