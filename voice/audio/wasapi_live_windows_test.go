//go:build live && windows

package audio

import (
	"context"
	"testing"
	"time"
)

// TestLiveWASAPIDeviceAndStreamSmoke verifies real Windows WASAPI enumeration,
// event-driven capture (48kHz mono float32), and stereo playback (48kHz stereo float32)
// open/read/write/close lifecycle with zero leaks or panics.
func TestLiveWASAPIDeviceAndStreamSmoke(t *testing.T) {
	mgr, err := NewDeviceManager()
	if err != nil {
		t.Fatalf("NewDeviceManager: %v", err)
	}
	defer mgr.Close()

	caps, err := mgr.ListCaptureDevices()
	if err != nil {
		t.Fatalf("ListCaptureDevices: %v", err)
	}
	plays, err := mgr.ListPlaybackDevices()
	if err != nil {
		t.Fatalf("ListPlaybackDevices: %v", err)
	}
	t.Logf("[live-wasapi] capture=%d playback=%d", len(caps), len(plays))

	if len(caps) > 0 {
		capStream, err := mgr.OpenCapture(StreamConfig{
			SampleRate:     DefaultSampleRate,
			Channels:       1,
			FrameSize:      DefaultFrameSize,
			BufferDuration: DefaultBufferDuration,
		})
		if err != nil {
			t.Fatalf("OpenCapture(default): %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		buf := make([]float32, DefaultFrameSize)
		for i := 0; i < 3; i++ {
			if err := capStream.ReadFrame(ctx, buf); err != nil {
				cancel()
				_ = capStream.Close()
				t.Fatalf("Capture.ReadFrame[%d]: %v", i, err)
			}
		}
		cancel()
		t.Logf("[live-wasapi] capture OK: dev=%q overruns=%d", capStream.Device().Name, capStream.Overruns())
		if err := capStream.Close(); err != nil {
			t.Fatalf("Capture.Close: %v", err)
		}
	}

	if len(plays) > 0 {
		playStream, err := mgr.OpenPlayback(StreamConfig{
			SampleRate:     DefaultSampleRate,
			Channels:       2,
			FrameSize:      DefaultFrameSize,
			BufferDuration: DefaultBufferDuration,
		})
		if err != nil {
			t.Fatalf("OpenPlayback(default): %v", err)
		}
		silent := make([]float32, DefaultFrameSize*2)
		for i := 0; i < 3; i++ {
			if err := playStream.WriteFrame(silent); err != nil {
				_ = playStream.Close()
				t.Fatalf("Playback.WriteFrame[%d]: %v", i, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Logf("[live-wasapi] playback OK: dev=%q underflows=%d", playStream.Device().Name, playStream.Underflows())
		if err := playStream.Close(); err != nil {
			t.Fatalf("Playback.Close: %v", err)
		}
	}
}
