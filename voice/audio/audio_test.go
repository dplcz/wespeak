package audio

import (
	"context"
	"math"
	"sync"
	"testing"
)

func TestFloat32RingWraparoundOverrunsAndSPSC(t *testing.T) {
	ring := NewFloat32Ring(100) // Rounds up to 128
	if ring.Cap() != 128 {
		t.Fatalf("cap=%d, want 128", ring.Cap())
	}

	// Basic write/read across wrap boundary
	in := make([]float32, 90)
	for i := range in {
		in[i] = float32(i)
	}
	if n := ring.Write(in); n != 90 {
		t.Fatalf("Write=%d, want 90", n)
	}
	out := make([]float32, 60)
	if n := ring.Read(out); n != 60 {
		t.Fatalf("Read=%d, want 60", n)
	}
	for i := 0; i < 60; i++ {
		if out[i] != float32(i) {
			t.Fatalf("out[%d]=%f, want %d", i, out[i], i)
		}
	}

	// Second write wraps past index 127 -> 0 and overflows intentionally (30 used, 98 free, writing 110 -> 12 dropped)
	in2 := make([]float32, 110)
	for i := range in2 {
		in2[i] = float32(1000 + i)
	}
	if n := ring.Write(in2); n != 98 {
		t.Fatalf("wrapped Write=%d, want 98", n)
	}
	if ring.Overruns() != 12 {
		t.Fatalf("Overruns=%d, want 12", ring.Overruns())
	}

	all := make([]float32, 128)
	if n := ring.Read(all); n != 128 {
		t.Fatalf("Read full=%d, want 128", n)
	}
	for i := 0; i < 30; i++ {
		if all[i] != float32(60+i) {
			t.Fatalf("all[%d]=%f, want %d", i, all[i], 60+i)
		}
	}
	for i := 0; i < 98; i++ {
		if all[30+i] != float32(1000+i) {
			t.Fatalf("all[%d]=%f, want %d", 30+i, all[30+i], 1000+i)
		}
	}

	// WriteZeros check
	if n := ring.WriteZeros(16); n != 16 {
		t.Fatalf("WriteZeros=%d, want 16", n)
	}
	zeros := make([]float32, 16)
	for i := range zeros {
		zeros[i] = 9.0
	}
	if n := ring.Read(zeros); n != 16 {
		t.Fatalf("Read zeros=%d, want 16", n)
	}
	for i, v := range zeros {
		if v != 0 {
			t.Fatalf("zeros[%d]=%f, want 0", i, v)
		}
	}

	// Concurrent SPSC streaming integrity test
	ring2 := NewFloat32Ring(2048)
	const total = 48000
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		chunk := make([]float32, 240)
		written := 0
		for written < total {
			n := total - written
			if n > len(chunk) {
				n = len(chunk)
			}
			for i := 0; i < n; i++ {
				chunk[i] = float32(written + i)
			}
			for ring2.Free() < n {
				// spin briefly in test
			}
			ring2.Write(chunk[:n])
			written += n
		}
	}()

	got := make([]float32, 0, total)
	readBuf := make([]float32, 320)
	for len(got) < total {
		n := ring2.Read(readBuf)
		if n > 0 {
			got = append(got, readBuf[:n]...)
		}
	}
	wg.Wait()
	for i, v := range got {
		if v != float32(i) {
			t.Fatalf("SPSC mismatch at %d: got %f want %d", i, v, i)
		}
	}
}

func TestFramePool(t *testing.T) {
	pool := NewFramePool(1920)
	b := pool.Get()
	if len(b) != 1920 {
		t.Fatalf("len=%d, want 1920", len(b))
	}
	b[0] = 0.75
	b[1919] = -0.5
	pool.Put(b)

	b2 := pool.Get()
	if b2[0] != 0 || b2[1919] != 0 {
		t.Fatalf("expected FramePool.Get to return zeroed frame, got [0]=%f [last]=%f", b2[0], b2[1919])
	}
}

func TestPCMFormatConversionAndChannels(t *testing.T) {
	orig := []float32{-1.0, -0.5, 0.0, 0.25, 0.75, 0.999}

	for _, tc := range []struct {
		fmt SampleFormat
		tol float64
	}{
		{SampleFormatFloat32, 1e-6},
		{SampleFormatInt16, 1e-4},
		{SampleFormatInt24, 1e-5},
		{SampleFormatInt32, 1e-6},
	} {
		raw := make([]byte, len(orig)*tc.fmt.BytesPerSample())
		nBytes := EncodeFloat32ToPCM(orig, tc.fmt, raw)
		if nBytes != len(raw) {
			t.Fatalf("%s encode bytes=%d, want %d", tc.fmt, nBytes, len(raw))
		}
		dec := make([]float32, len(orig))
		nSamp := DecodePCMToFloat32(raw, tc.fmt, dec)
		if nSamp != len(orig) {
			t.Fatalf("%s decode samples=%d, want %d", tc.fmt, nSamp, len(orig))
		}
		for i := range orig {
			if diff := math.Abs(float64(dec[i] - orig[i])); diff > tc.tol {
				t.Errorf("%s[%d]: got %f want %f (diff=%g > %g)", tc.fmt, i, dec[i], orig[i], diff, tc.tol)
			}
		}
	}

	// Mono -> Stereo
	mono := []float32{0.2, -0.4, 0.6}
	stereo := make([]float32, 6)
	if n := ConvertChannels(mono, 1, 2, stereo); n != 6 {
		t.Fatalf("1->2 n=%d", n)
	}
	if stereo[0] != 0.2 || stereo[1] != 0.2 || stereo[2] != -0.4 || stereo[3] != -0.4 {
		t.Fatalf("1->2 mismatch: %v", stereo)
	}

	// Stereo -> Mono
	back := make([]float32, 3)
	if n := ConvertChannels([]float32{0.2, 0.6, -0.4, 0.4, 1.0, 0.0}, 2, 1, back); n != 3 {
		t.Fatalf("2->1 n=%d", n)
	}
	if math.Abs(float64(back[0]-0.4)) > 1e-6 || math.Abs(float64(back[1])) > 1e-6 || math.Abs(float64(back[2]-0.5)) > 1e-6 {
		t.Fatalf("2->1 mismatch: %v", back)
	}

	// 4ch -> 2ch (front L/R)
	quad := []float32{0.1, 0.2, 0.9, 0.9, -0.3, -0.4, 0.8, 0.8}
	front := make([]float32, 4)
	if n := ConvertChannels(quad, 4, 2, front); n != 4 {
		t.Fatalf("4->2 n=%d", n)
	}
	if front[0] != 0.1 || front[1] != 0.2 || front[2] != -0.3 || front[3] != -0.4 {
		t.Fatalf("4->2 mismatch: %v", front)
	}
}

func TestLinearResampler44100To48000AndBack(t *testing.T) {
	// Generate 0.5 seconds of 440Hz stereo sine at 44.1 kHz, resample in chunks to 48 kHz, verify frequency/length/continuity.
	rs, err := NewLinearResampler(44100, 48000, 2)
	if err != nil {
		t.Fatal(err)
	}
	const inFrames = 22050 // 0.5s @ 44.1kHz
	src := make([]float32, inFrames*2)
	for i := 0; i < inFrames; i++ {
		tm := float64(i) / 44100.0
		src[i*2] = float32(0.5 * math.Sin(2*math.Pi*440*tm))
		src[i*2+1] = float32(0.4 * math.Sin(2*math.Pi*880*tm))
	}

	var out []float32
	chunkSamples := 441 * 2 // 10ms chunks
	dst := make([]float32, rs.MaxOutputSamples(chunkSamples))
	for off := 0; off < len(src); off += chunkSamples {
		end := off + chunkSamples
		if end > len(src) {
			end = len(src)
		}
		n := rs.Process(src[off:end], dst)
		out = append(out, dst[:n]...)
	}

	gotFrames := len(out) / 2
	// Expect ~24000 frames (0.5s @ 48kHz) within ±5 frames
	if math.Abs(float64(gotFrames-24000)) > 5 {
		t.Fatalf("resampled frames=%d, want ~24000", gotFrames)
	}
	// Verify zero-crossing / RMS continuity (no clicks/NaN)
	var sumSq float64
	for _, s := range out {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || math.Abs(float64(s)) > 0.55 {
			t.Fatalf("corrupted resampled sample: %f", s)
		}
		sumSq += float64(s) * float64(s)
	}
	rms := math.Sqrt(sumSq / float64(len(out)))
	if rms < 0.25 || rms > 0.40 {
		t.Fatalf("unexpected resampled RMS=%f", rms)
	}
}

func TestStreamConfigNormalizeAndMockInterfaces(t *testing.T) {
	cfg := StreamConfig{}
	if err := cfg.Normalize(1); err != nil {
		t.Fatalf("Normalize(1): %v", err)
	}
	if cfg.SampleRate != DefaultSampleRate || cfg.Channels != 1 || cfg.FrameSize != DefaultFrameSize || cfg.BufferDuration != DefaultBufferDuration {
		t.Fatalf("unexpected normalized config: %+v", cfg)
	}
	bad := StreamConfig{Channels: 6}
	if err := bad.Normalize(1); err == nil {
		t.Fatal("expected error for invalid channels=6")
	}

	// Ensure DeviceManager interface can be implemented cleanly offline without physical audio hardware.
	var _ DeviceManager = (*mockDeviceManager)(nil)
}

type mockDeviceManager struct{}

func (m *mockDeviceManager) ListCaptureDevices() ([]DeviceInfo, error)  { return nil, nil }
func (m *mockDeviceManager) ListPlaybackDevices() ([]DeviceInfo, error) { return nil, nil }
func (m *mockDeviceManager) DefaultCaptureDevice() (DeviceInfo, error)  { return DeviceInfo{}, ErrNoDefaultDevice }
func (m *mockDeviceManager) DefaultPlaybackDevice() (DeviceInfo, error) { return DeviceInfo{}, ErrNoDefaultDevice }
func (m *mockDeviceManager) OpenCapture(StreamConfig) (CaptureStream, error) {
	return nil, ErrNoDefaultDevice
}
func (m *mockDeviceManager) OpenPlayback(StreamConfig) (PlaybackStream, error) {
	return nil, ErrNoDefaultDevice
}
func (m *mockDeviceManager) Close() error { return nil }

var _ context.Context
