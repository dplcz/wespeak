//go:build live && darwin && !ios

package audio

import (
	"context"
	"math"
	"testing"
	"time"
)

// Explicitly opt in on a Mac with a microphone and speakers. Never play
// microphone data back or save it. Use the GUI's mic test for audible checks.
func TestLiveCoreAudioDuplex(t *testing.T) {
	mgr, err := NewDeviceManager()
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mic, err := mgr.DefaultCaptureDevice()
	if err != nil {
		t.Fatal(err)
	}
	out, err := mgr.OpenPlayback(StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if out.Channels() != 2 || out.SampleRate() != 48000 || !out.Device().IsDefault {
		t.Fatalf("unexpected output: %+v", out.Device())
	}
	silence := make([]float32, 2*DefaultFrameSize)
	for _, channels := range []int{1, 2} {
		in, err := mgr.OpenCapture(StreamConfig{DeviceID: mic.ID, Channels: channels})
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		if in.Device().ID != mic.ID || in.Channels() != channels || in.SampleRate() != 48000 {
			t.Fatalf("unexpected input: %+v", in.Device())
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		pcm := make([]float32, DefaultFrameSize*channels)
		for range 12 {
			if err := in.ReadFrame(ctx, pcm); err != nil {
				t.Fatal(err)
			}
			for _, v := range pcm {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					t.Fatal("non-finite captured PCM")
				}
			}
			if err := out.WriteFrame(silence); err != nil {
				t.Fatal(err)
			}
		}
		cancel()
		if err := in.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// Writes are asynchronous. Check the native output worker consumed them.
	stream := out.(*queuePlayback)
	deadline := time.Now().Add(2 * time.Second)
	for stream.ring.Available() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if stream.ring.Available() != 0 {
		t.Fatal("playback did not drain")
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
