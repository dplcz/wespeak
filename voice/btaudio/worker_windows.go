//go:build windows

package btaudio

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
)

type comJob struct {
	fn   func() error
	done chan error
}

// comWorker owns a single OS-locked thread initialized in WinRT MTA
// (RO_INIT_MULTITHREADED). All WinRT and Core Audio COM operations for btaudio
// are serialized onto this thread so they never collide with the GUI STA thread
// or WASAPI real-time audio threads.
type comWorker struct {
	mu      sync.Mutex
	started bool
	closed  bool
	initErr error

	jobs    chan comJob
	closing chan struct{}
	stopped chan struct{}
	wg      sync.WaitGroup
}

func newCOMWorker() *comWorker {
	return &comWorker{
		jobs:    make(chan comJob),
		closing: make(chan struct{}),
		stopped: make(chan struct{}),
	}
}

// ensureStartedLocked lazily spawns the dedicated COM OS thread on first use.
// Caller must hold w.mu.
func (w *comWorker) ensureStartedLocked() error {
	if w.started {
		return w.initErr
	}
	ready := make(chan error, 1)
	w.started = true

	go func() {
		defer close(w.stopped)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		cleanup, err := initWinRT()
		ready <- err
		if err != nil {
			return
		}
		defer cleanup()

		for job := range w.jobs {
			job.done <- job.fn()
		}
	}()

	w.initErr = <-ready
	return w.initErr
}

// do executes fn synchronously on the dedicated COM thread.
// Once accepted by the worker, do always waits for fn to finish so COM cleanup
// completes before returning; long-running fn should observe ctx.Done() internally.
func (w *comWorker) do(ctx context.Context, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrClosed
	}
	if err := w.ensureStartedLocked(); err != nil {
		w.mu.Unlock()
		return err
	}
	w.wg.Add(1)
	w.mu.Unlock()
	defer w.wg.Done()

	job := comJob{
		fn:   fn,
		done: make(chan error, 1),
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.closing:
		return ErrClosed
	case w.jobs <- job:
	}

	return <-job.done
}

func (w *comWorker) close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	started := w.started
	close(w.closing)
	w.mu.Unlock()

	// Wait for all in-flight do() calls to complete before shutting down the loop.
	w.wg.Wait()

	if started {
		close(w.jobs)
		<-w.stopped
	}
}

type windowsBackend struct {
	worker *comWorker

	supportedOnce sync.Once
	supported     bool

	mu       sync.Mutex
	closed   bool
	sessions map[*windowsSession]struct{}
}

func newPlatformBackend() Backend {
	return &windowsBackend{
		worker:   newCOMWorker(),
		sessions: make(map[*windowsSession]struct{}),
	}
}

func (b *windowsBackend) Supported() bool {
	b.supportedOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err := b.worker.do(ctx, func() error {
			_, err := getAudioPlaybackSelector()
			return err
		})
		b.supported = err == nil
	})
	return b.supported
}

func (b *windowsBackend) ListDevices(ctx context.Context) ([]Device, error) {
	var devices []Device
	err := b.worker.do(ctx, func() error {
		var listErr error
		devices, listErr = listAudioPlaybackDevices(ctx)
		return listErr
	})
	if err != nil {
		return nil, err
	}
	return devices, nil
}

func (b *windowsBackend) Connect(ctx context.Context, deviceID string, opts ConnectOptions) (Session, error) {
	if deviceID == "" {
		return nil, fmt.Errorf("%w: empty device ID", ErrDeviceNotFound)
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, ErrClosed
	}
	b.mu.Unlock()

	var conn *playbackConnection
	var wakeWarn error

	err := b.worker.do(ctx, func() error {
		c, err := tryCreateConnection(deviceID)
		if err != nil {
			return err
		}

		if err := c.startAsync(ctx); err != nil {
			_ = c.close()
			return err
		}

		if !opts.Passive {
			res, err := c.openAsync(ctx)
			if err != nil {
				_ = c.close()
				return err
			}
			if res.Status != OpenStatusSuccess {
				_ = c.close()
				switch res.Status {
				case OpenStatusRequestTimedOut:
					return fmt.Errorf("%w (extended=%s)", ErrOpenTimedOut, formatHRESULT(res.ExtendedError))
				case OpenStatusDeniedBySystem:
					return fmt.Errorf("%w (extended=%s)", ErrOpenDenied, formatHRESULT(res.ExtendedError))
				default:
					return fmt.Errorf("%w: status=%s extended=%s", ErrOpenFailed, res.Status, formatHRESULT(res.ExtendedError))
				}
			}

			if opts.AutoWakeRoute {
				mode := opts.WakeRouteMode
				if mode == "" {
					mode = RouteBounceSession
				}
				delay := opts.WakeDelay
				if delay <= 0 {
					delay = DefaultWakeDelay
				}
				if wErr := wakeAudioRouteOnCOMThread(ctx, opts.DeviceName, mode, delay); wErr != nil {
					if ctx.Err() != nil && errors.Is(wErr, context.Canceled) {
						_ = c.close()
						return wErr
					}
					wakeWarn = wErr
				}
			}
		}

		conn = c
		return nil
	})
	if err != nil {
		return nil, err
	}

	sess := &windowsSession{
		backend:    b,
		worker:     b.worker,
		conn:       conn,
		deviceID:   deviceID,
		deviceName: opts.DeviceName,
		wakeWarn:   wakeWarn,
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = sess.Close()
		return nil, ErrClosed
	}
	b.sessions[sess] = struct{}{}
	b.mu.Unlock()

	return sess, nil
}

func (b *windowsBackend) unregisterSession(s *windowsSession) {
	b.mu.Lock()
	delete(b.sessions, s)
	b.mu.Unlock()
}

func (b *windowsBackend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	active := make([]*windowsSession, 0, len(b.sessions))
	for s := range b.sessions {
		active = append(active, s)
	}
	clear(b.sessions)
	b.mu.Unlock()

	var firstErr error
	for _, s := range active {
		if err := s.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	b.worker.close()
	return firstErr
}

type windowsSession struct {
	backend    *windowsBackend
	worker     *comWorker
	deviceID   string
	deviceName string
	wakeWarn   error

	mu     sync.Mutex
	conn   *playbackConnection
	closed bool
}

func (s *windowsSession) DeviceID() string {
	return s.deviceID
}

func (s *windowsSession) DeviceName() string {
	return s.deviceName
}

func (s *windowsSession) WakeWarning() error {
	return s.wakeWarn
}

func (s *windowsSession) State(ctx context.Context) (ConnectionState, error) {
	s.mu.Lock()
	if s.closed || s.conn == nil {
		s.mu.Unlock()
		return StateDisconnected, ErrClosed
	}
	conn := s.conn
	s.mu.Unlock()

	var st ConnectionState
	err := s.worker.do(ctx, func() error {
		var stateErr error
		st, stateErr = conn.state()
		return stateErr
	})
	if err != nil {
		return StateDisconnected, err
	}
	return st, nil
}

func (s *windowsSession) WakeAudioRoute(ctx context.Context, mode RouteBounceMode, delay time.Duration) error {
	s.mu.Lock()
	if s.closed || s.conn == nil {
		s.mu.Unlock()
		return ErrClosed
	}
	s.mu.Unlock()

	if mode == "" {
		mode = RouteBounceSession
	}
	if delay <= 0 {
		delay = DefaultWakeDelay
	}

	return s.worker.do(ctx, func() error {
		return wakeAudioRouteOnCOMThread(ctx, s.deviceName, mode, delay)
	})
}

func (s *windowsSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()

	if s.backend != nil {
		s.backend.unregisterSession(s)
	}
	if conn == nil {
		return nil
	}

	// Always use Background context so IClosable::Close() is never skipped on cancel.
	return s.worker.do(context.Background(), func() error {
		return conn.close()
	})
}

func wakeAudioRouteOnCOMThread(ctx context.Context, deviceName string, mode RouteBounceMode, delay time.Duration) error {
	switch mode {
	case RouteBounceSession:
		_, _, err := bounceSessionAudioEndpoint(ctx, deviceName, delay)
		return err
	case RouteBounceGlobal:
		_, _, err := bounceDefaultAudioEndpoint(ctx, delay)
		return err
	case RouteBounceNone:
		return nil
	default:
		_, _, err := bounceSessionAudioEndpoint(ctx, deviceName, delay)
		return err
	}
}
