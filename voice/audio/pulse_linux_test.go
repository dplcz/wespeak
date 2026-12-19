//go:build linux && !android && (amd64 || arm64)

package audio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPulseDeviceMetadata(t *testing.T) {
	cstr := func(value string) *byte {
		p, err := unix.BytePtrFromString(value)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	const ctx = uintptr(1)
	defer pulseQueries.Delete(ctx)
	server := pulseServerInfo{sink: cstr("out"), source: cstr("in")}
	for kind, id := range map[DeviceKind]string{DeviceKindCapture: "in", DeviceKindPlayback: "out"} {
		q := &pulseQuery{kind: kind}
		pulseQueries.Store(ctx, q)
		pulseServerCallback(ctx, &server, 0)
		pulseDeviceCallback(ctx, &pulseDeviceInfo{name: cstr("another"), monitorOfSink: ^uint32(0)}, 0, 0)
		info := pulseDeviceInfo{name: cstr(id), description: cstr("USB headset"), monitorOfSink: ^uint32(0)}
		pulseDeviceCallback(ctx, &info, 0, 0)
		*info.name = 'X' // libpulse reclaims borrowed strings after the callback
		pulseDeviceCallback(ctx, nil, 1, 0)
		if q.failed || len(q.devices) != 2 || q.devices[0].Name != "another" || q.devices[0].IsDefault {
			t.Fatalf("unexpected device list: %+v", q)
		}
		want := DeviceInfo{ID: id, Name: "USB headset", Kind: kind, IsDefault: true}
		if q.devices[1] != want {
			t.Fatalf("metadata = %+v, want %+v", q.devices[1], want)
		}
		pulseDeviceCallback(ctx, nil, -1, 0)
		if !q.failed {
			t.Fatal("server list error was ignored")
		}
	}
}

func TestPulseNeverDefaultsToSpeakerMonitor(t *testing.T) {
	const ctx = uintptr(2)
	defer pulseQueries.Delete(ctx)
	const id = "desktop-output"
	name, _ := unix.BytePtrFromString(id)
	desc, _ := unix.BytePtrFromString("Monitor of headset")
	info := pulseDeviceInfo{name: name, description: desc, monitorOfSink: 0}
	for _, requested := range []string{"", "default", "headset", "Monitor of headset", id} {
		q := &pulseQuery{kind: DeviceKindCapture, defaultID: id, explicitID: requested}
		pulseQueries.Store(ctx, q)
		pulseDeviceCallback(ctx, &info, 0, 0)
		if _, err := matchAudioDevice(q.devices, "default"); !errors.Is(err, ErrNoDefaultDevice) {
			t.Fatal("speaker output selected as the default microphone")
		}
		if requested != id && len(q.devices) != 0 {
			t.Fatalf("implicit microphone lookup %q exposed speaker audio", requested)
		}
		if requested == id && (len(q.devices) != 1 || q.devices[0].ID != id) {
			t.Fatal("explicit loopback lookup failed")
		}
	}
}

func TestPulseUnavailable(t *testing.T) {
	// Force an absent UNIX socket even on desktops with a running server.
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(t.TempDir(), "not-running"))
	m, err := NewDeviceManager()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.ListPlaybackDevices(); err == nil || errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("missing PulseAudio server or library: %v", err)
	}
	if _, err := m.OpenPlayback(StreamConfig{Channels: 3}); err == nil {
		t.Fatal("invalid channel count accepted")
	}
}

// TestPulseLoopback requires an explicitly named virtual output. To enable it:
//
//	pactl load-module module-null-sink sink_name=wespeak_ci rate=48000 channels=2
//	WESPEAK_PULSE_TEST_SINK=wespeak_ci go test -v -count=1 -run '^TestPulseLoopback$' ./voice/audio
func TestPulseLoopback(t *testing.T) {
	sink := os.Getenv("WESPEAK_PULSE_TEST_SINK")
	if sink == "" {
		t.Skip("set WESPEAK_PULSE_TEST_SINK to a null sink name")
	}
	if sink != "wespeak_ci" {
		t.Fatal("use a dedicated null sink named wespeak_ci")
	}
	monitor := sink + ".monitor"
	m, err := NewDeviceManager()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sources, err := m.ListCaptureDevices()
	if err != nil {
		t.Fatal(err)
	}
	for _, dev := range sources {
		if dev.ID == monitor {
			t.Fatal("speaker monitor exposed in the microphone list")
		}
	}
	if _, err := m.OpenPlayback(StreamConfig{DeviceID: "wespeak_ci.missing"}); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("missing sink: %v", err)
	}
	out, err := m.OpenPlayback(StreamConfig{DeviceID: sink})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	in, err := m.OpenCapture(StreamConfig{DeviceID: monitor, Channels: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if out.Device().ID != sink || in.Device().ID != monitor {
		t.Fatalf("wrong endpoints: %+v -> %+v", out.Device(), in.Device())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	tone := verifyTone()
	// Prefill before the clock starts to tolerate normal CI scheduling jitter.
	for range 3 {
		if err := out.WriteFrame(tone); err != nil {
			t.Fatal(err)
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
	// Startup may include silence. Require contiguous, clean stereo audio.
	for good := 0; good < 10; {
		if err := in.ReadFrame(ctx, buf); err != nil {
			t.Fatalf("monitor read: %v, last waveform: %v", err, lastErr)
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
		t.Fatal(err)
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := in.ReadFrame(t.Context(), buf); !errors.Is(err, ErrStreamClosed) {
		t.Fatalf("closed capture returned %v", err)
	}
	if err := out.WriteFrame(tone); !errors.Is(err, ErrStreamClosed) {
		t.Fatalf("closed playback returned %v", err)
	}
	t.Logf("%s -> %s: 10 consecutive 48 kHz stereo frames, left 500 Hz / right 1000 Hz", sink, monitor)
}
