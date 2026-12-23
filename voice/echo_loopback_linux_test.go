//go:build linux && !android && (amd64 || arm64)

package voice

import (
	"context"
	"math"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/voice/audio"
	"ts3client/voice/pipeline"
)

// TestPulseEchoLoopback opts in only to the dedicated CI null sink and its
// monitor. It never opens a default endpoint or a physical microphone.
// This tests the real device path, not acoustic performance in a room.
func TestPulseEchoLoopback(t *testing.T) {
	const sink = "wespeak_ci"
	const monitor = sink + ".monitor"
	switch os.Getenv("WESPEAK_PULSE_TEST_SINK") {
	case "":
		t.Skip("requires a dedicated PulseAudio null sink named wespeak_ci")
	case sink:
	default:
		t.Fatal("refusing to use any sink other than wespeak_ci")
	}
	mgr, err := audio.NewDeviceManager()
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	out, err := mgr.OpenPlayback(audio.StreamConfig{DeviceID: sink, Channels: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if out.Device().ID != sink {
		t.Fatal("did not open the dedicated null sink")
	}
	in, err := mgr.OpenCapture(audio.StreamConfig{DeviceID: monitor, Channels: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if in.Device().ID != monitor {
		t.Fatal("did not open the null sink monitor")
	}
	if out.SampleRate() != 48000 || in.SampleRate() != 48000 || out.Channels() != 2 || in.Channels() != 2 || out.FrameSize() != 960 || in.FrameSize() != 960 {
		t.Fatal("expected 20 ms of 48 kHz stereo per frame")
	}

	// Repeat a seamless multi-tone frame in both speakers. Integer cycles
	// avoid clicks and give an exact reference at any callback phase.
	probe := make([]float32, 2*audio.DefaultFrameSize)
	for i := range audio.DefaultFrameSize {
		phase := 2 * math.Pi * float64(i) / audio.DefaultFrameSize
		v := float32(0.09 * (math.Sin(7*phase) + math.Sin(22*phase) + math.Sin(53*phase)))
		probe[2*i], probe[2*i+1] = v, v
	}
	aec := pipeline.NewEchoCanceller()
	var writes atomic.Uint64
	write := func() error {
		if err := out.WriteFrame(probe); err != nil {
			return err
		}
		aec.PushPlayback(probe, 2)
		writes.Add(1)
		return nil
	}
	// Give the playback queue three frames of headroom for runner jitter.
	for range 3 {
		if err := write(); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	writer := make(chan error, 1)
	go func() {
		tick := time.NewTicker(audio.DefaultBufferDuration)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				writer <- nil
				return
			case <-tick.C:
				if err := write(); err != nil {
					writer <- err
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		if err := <-writer; err != nil {
			t.Errorf("null sink playback: %v", err)
		}
	}()

	// Select a continuous window using ONLY the original monitor levels.
	// Startup silence or an underrun breaks the window. After warmup every
	// frame counts, including any that the canceller fails to attenuate.
	const warmup, measured = 6, 25
	var before, after [2]float64
	// Only report the virtual test signal. Distinguish delayed read
	// callbacks from signal alignment errors without logging audio.
	var renderClock [warmup + measured]uint64
	var residual [warmup + measured]int
	pcm := make([]float32, len(probe))
	for n := 0; n < warmup+measured; {
		if err := in.ReadFrame(ctx, pcm); err != nil {
			t.Fatalf("monitor read after %d continuous frames: %v", n, err)
		}
		input := pulseEchoEnergy(pcm)
		aec.ProcessCapture(pcm, 2)
		if !(input[0] >= 0.001 && input[1] >= 0.001) {
			n = 0
			before, after = [2]float64{}, [2]float64{}
			continue
		}
		output := pulseEchoEnergy(pcm)
		renderClock[n] = writes.Load()
		residual[n] = int(math.Round(100 * math.Sqrt(output[0]/input[0])))
		n++
		if n <= warmup {
			continue
		}
		for ch := range 2 {
			before[ch] += input[ch]
			after[ch] += output[ch]
		}
	}
	t.Logf("render frame at each read %v, residual RMS (%%) %v, overruns %d, underflows %d", renderClock, residual, in.Overruns(), out.Underflows())
	for ch := range 2 {
		reduction := 10 * math.Log10(before[ch]/max(after[ch], 1e-15))
		t.Logf("PulseAudio channel %d: %d frames, RMS %.5f -> %.5f, echo reduction %.1f dB", ch, measured, math.Sqrt(before[ch]/measured), math.Sqrt(after[ch]/measured), reduction)
		if !(reduction >= 10) || math.IsInf(reduction, 0) {
			t.Errorf("channel %d: expected at least 10 dB of echo reduction", ch)
		}
	}
}

func pulseEchoEnergy(pcm []float32) (power [2]float64) {
	for i, v := range pcm {
		power[i%2] += float64(v) * float64(v)
	}
	for ch := range power {
		power[ch] /= float64(len(pcm) / 2)
	}
	return power
}
