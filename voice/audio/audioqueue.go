package audio

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// The Audio Queue worker owns all native buffers. Keep the frame assembly and
// shutdown protocol independent of macOS so they can be tested without devices.
type queueDriver interface {
	wait() error // wait for a completed buffer or wake
	recycle(*queueStream) error
	wake()
	dispose() error
}

type queueStream struct {
	cfg        StreamConfig
	device     DeviceInfo
	driver     queueDriver
	ring       *Float32Ring
	ready      chan struct{}
	done       chan struct{}
	stopped    chan struct{}
	once       sync.Once
	termErr    error // published by closing done
	closeErr   error // published by closing stopped
	written    atomic.Bool
	underflows atomic.Uint64
}

type queueCapture struct{ *queueStream }
type queuePlayback struct{ *queueStream }

func startQueue(cfg StreamConfig, dev DeviceInfo, driver queueDriver) *queueStream {
	s := &queueStream{
		cfg: cfg, device: dev, driver: driver,
		ring:  NewFloat32Ring(8 * cfg.FrameSize * cfg.Channels),
		ready: make(chan struct{}, 1), done: make(chan struct{}), stopped: make(chan struct{}),
	}
	go s.run()
	return s
}

func (s *queueStream) Device() DeviceInfo   { return s.device }
func (s *queueStream) SampleRate() int      { return s.cfg.SampleRate }
func (s *queueStream) Channels() int        { return s.cfg.Channels }
func (s *queueStream) FrameSize() int       { return s.cfg.FrameSize }
func (s *queueCapture) Overruns() uint64    { return s.ring.Overruns() }
func (s *queuePlayback) Underflows() uint64 { return s.underflows.Load() }

func (s *queueStream) finish(err error) {
	s.once.Do(func() {
		s.termErr = err
		close(s.done)
		s.driver.wake()
	})
}

func (s *queueStream) Close() error {
	s.finish(ErrStreamClosed)
	<-s.stopped
	return s.closeErr
}

func (s *queueStream) run() {
	for {
		err := s.driver.wait()
		if err == nil {
			select {
			case <-s.done:
				// A shutdown signal does not transfer ownership of a buffer.
				err = ErrStreamClosed
			default:
				err = s.driver.recycle(s)
			}
		}
		if err != nil {
			if errors.Is(err, ErrStreamClosed) {
				s.finish(err)
			} else {
				s.finish(fmt.Errorf("%w: %v", ErrDeviceInvalidated, err))
			}
			break
		}
	}
	// finish synchronizes with any concurrent wake before the semaphore is released.
	s.closeErr = s.driver.dispose()
	close(s.stopped)
	if cb := s.cfg.OnDeviceLost; cb != nil && errors.Is(s.termErr, ErrDeviceInvalidated) {
		go cb(s.termErr)
	}
}

// Hardware buffers need not align with Opus frames.
func (s *queueStream) capture(samples []float32) {
	s.ring.Write(samples)
	if s.ring.Available() >= s.cfg.FrameSize*s.cfg.Channels {
		select {
		case s.ready <- struct{}{}:
		default:
		}
	}
}

func (s *queueCapture) ReadFrame(ctx context.Context, dst []float32) error {
	n := s.FrameSize() * s.Channels()
	if len(dst) < n {
		return fmt.Errorf("voice/audio: capture dst len=%d < %d", len(dst), n)
	}
	for {
		select {
		case <-s.done:
			return s.termErr
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if s.ring.Available() >= n {
			s.ring.Read(dst[:n])
			return nil
		}
		select {
		case <-s.ready:
		case <-s.done:
			return s.termErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *queuePlayback) WriteFrame(pcm []float32) error {
	if n := s.FrameSize() * s.Channels(); len(pcm) != n {
		return fmt.Errorf("voice/audio: playback frame len=%d != %d", len(pcm), n)
	}
	select {
	case <-s.done:
		return s.termErr
	default:
	}
	if s.ring.WriteAll(pcm) {
		s.written.Store(true)
	}
	return nil
}

func (s *queueStream) playback(dst []float32) {
	if n := s.ring.Read(dst); n < len(dst) {
		clear(dst[n:])
		if s.written.Load() {
			s.underflows.Add(1)
		}
	}
}

// Three buffers give the worker two buffer intervals to refill each one.
// BufferDuration is a total latency preference, not the size of each buffer.
const queueBufferCount = 3

func queueBufferSamples(cfg StreamConfig) (int, error) {
	// Bound user-supplied values before sizing Go or native allocations.
	if cfg.SampleRate > 768000 || cfg.FrameSize > 1<<20 {
		return 0, fmt.Errorf("voice/audio: unsupported sample rate %d or frame size %d", cfg.SampleRate, cfg.FrameSize)
	}
	duration := min(cfg.BufferDuration, time.Second)
	frames := int(duration * time.Duration(cfg.SampleRate) / time.Second / queueBufferCount)
	return max(1, min(cfg.FrameSize, frames)) * cfg.Channels, nil
}
