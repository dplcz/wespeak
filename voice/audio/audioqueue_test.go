package audio

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

// Simulate hardware returning one buffer at a time. The worker still performs
// the same ring transfers, wakeups and shutdown as on macOS.
type testQueue struct {
	buffers  chan []float32
	returned chan struct{}
	stop     chan struct{}
	buf      []float32
	disposed bool
}

func (q *testQueue) wait() error {
	select {
	case <-q.stop:
	case q.buf = <-q.buffers:
	}
	return nil
}

func (q *testQueue) recycle(s *queueStream) error {
	if q.buf == nil {
		return errors.New("simulated queue failure")
	}
	if s.device.Kind == DeviceKindCapture {
		s.capture(q.buf)
	} else {
		s.playback(q.buf)
	}
	q.returned <- struct{}{}
	return nil
}

func (q *testQueue) wake()          { close(q.stop) }
func (q *testQueue) dispose() error { q.disposed = true; return nil }

func (q *testQueue) transfer(t *testing.T, buf []float32) {
	t.Helper()
	select {
	case q.buffers <- buf:
	case <-time.After(time.Second):
		t.Fatal("worker did not accept buffer")
	}
	select {
	case <-q.returned:
	case <-time.After(time.Second):
		t.Fatal("worker did not return buffer")
	}
}

func newTestQueue(t *testing.T, kind DeviceKind, cfg StreamConfig) (*queueStream, *testQueue) {
	t.Helper()
	if err := cfg.Normalize(1); err != nil {
		t.Fatal(err)
	}
	q := &testQueue{buffers: make(chan []float32), returned: make(chan struct{}, 1), stop: make(chan struct{})}
	s := startQueue(cfg, DeviceInfo{ID: "test", Kind: kind}, q)
	t.Cleanup(func() { _ = s.Close() })
	return s, q
}

func TestAudioQueueCapture(t *testing.T) {
	for _, channels := range []int{1, 2} {
		cfg := StreamConfig{Channels: channels}
		if err := cfg.Normalize(1); err != nil {
			t.Fatal(err)
		}
		samples, err := queueBufferSamples(cfg)
		if err != nil || samples != 320*channels {
			t.Fatalf("unexpected queue size %d: %v", samples, err)
		}
		s, q := newTestQueue(t, DeviceKindCapture, cfg)
		in := &queueCapture{s}
		frame := make([]float32, cfg.FrameSize*channels)
		if err := in.ReadFrame(t.Context(), frame[:len(frame)-1]); err == nil {
			t.Fatal("short capture destination accepted")
		}
		// Split a stereo/mono stream both inside a frame and across its boundary.
		src := make([]float32, 2*len(frame))
		for i := range src {
			src[i] = float32(i)
		}
		q.transfer(t, src[:samples])
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := in.ReadFrame(ctx, frame); !errors.Is(err, context.Canceled) {
			t.Fatalf("partial frame on cancellation: %v", err)
		}
		q.transfer(t, src[samples:len(frame)+channels])
		q.transfer(t, src[len(frame)+channels:])
		ctx, cancel = context.WithTimeout(t.Context(), time.Second)
		for i := 0; i < 2; i++ {
			if err := in.ReadFrame(ctx, frame); err != nil || !slices.Equal(frame, src[i*len(frame):(i+1)*len(frame)]) {
				cancel()
				t.Fatalf("bad %d-channel frame %d: %v", channels, i, err)
			}
		}
		cancel()
		q.transfer(t, make([]float32, s.ring.Cap()+channels))
		if got := in.Overruns(); got != uint64(channels) {
			t.Fatalf("overruns = %d, want %d", got, channels)
		}
	}
}

func TestAudioQueuePlayback(t *testing.T) {
	s, q := newTestQueue(t, DeviceKindPlayback, StreamConfig{FrameSize: 3, Channels: 2})
	out := &queuePlayback{s}
	dst := []float32{9, 9, 9, 9}
	q.transfer(t, dst)
	if !slices.Equal(dst, []float32{0, 0, 0, 0}) || out.Underflows() != 0 {
		t.Fatal("startup silence counted as underflow or contained stale samples")
	}
	if err := out.WriteFrame(dst); err == nil {
		t.Fatal("short frame accepted")
	}
	src := []float32{1, 2, 3, 4, 5, 6}
	if err := out.WriteFrame(src); err != nil {
		t.Fatal(err)
	}
	clear(src)
	q.transfer(t, dst)
	if !slices.Equal(dst, []float32{1, 2, 3, 4}) {
		t.Fatalf("playback retained caller memory: %v", dst)
	}
	q.transfer(t, dst)
	if !slices.Equal(dst, []float32{5, 6, 0, 0}) || out.Underflows() != 1 {
		t.Fatalf("underflow: %v, count=%d", dst, out.Underflows())
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.WriteFrame(src); !errors.Is(err, ErrStreamClosed) {
		t.Fatalf("closed write: %v", err)
	}
}

func TestAudioQueuePlaybackDropsWholeFrameWhenFull(t *testing.T) {
	s, q := newTestQueue(t, DeviceKindPlayback, StreamConfig{FrameSize: 3, Channels: 2})
	out := &queuePlayback{s}
	// Ring capacity is rounded up from 8*3*2=48 to 64 samples (10 full 6-sample frames, 4 left free).
	frame := []float32{1, 2, 3, 4, 5, 6}
	for range 10 {
		if err := out.WriteFrame(frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := out.WriteFrame([]float32{9, 9, 9, 9, 9, 9}); err != nil {
		t.Fatal(err)
	}
	if got := s.ring.Available(); got != 60 {
		t.Fatalf("available = %d, want 60 (no torn partial frame)", got)
	}
	if got := s.ring.Overruns(); got != 6 {
		t.Fatalf("overruns = %d, want 6", got)
	}
	dst := make([]float32, 6)
	for i := range 10 {
		q.transfer(t, dst)
		if !slices.Equal(dst, frame) {
			t.Fatalf("frame %d corrupted: %v", i, dst)
		}
	}
	q.transfer(t, dst)
	if !slices.Equal(dst, make([]float32, 6)) {
		t.Fatalf("unexpected trailing samples after whole-frame drop: %v", dst)
	}
}

func TestAudioQueueCloseAndDeviceLoss(t *testing.T) {
	for _, lost := range []bool{false, true} {
		notify := make(chan error, 1)
		s, q := newTestQueue(t, DeviceKindCapture, StreamConfig{OnDeviceLost: func(err error) { notify <- err }})
		read := make(chan error, 1)
		go func() { read <- (&queueCapture{s}).ReadFrame(t.Context(), make([]float32, DefaultFrameSize)) }()
		want := ErrStreamClosed
		if lost {
			want = ErrDeviceInvalidated
			q.buffers <- nil
			select {
			case err := <-notify:
				if !errors.Is(err, want) {
					t.Fatalf("callback: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("no device loss notification")
			}
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if !q.disposed {
			t.Fatal("close returned before disposal")
		}
		select {
		case err := <-read:
			if !errors.Is(err, want) {
				t.Fatalf("read: %v, want %v", err, want)
			}
		case <-time.After(time.Second):
			t.Fatal("blocked capture was not woken")
		}
	}
}
