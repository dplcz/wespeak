//go:build windows

package btaudio

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
)

type workerTask struct {
	fn   func() error
	done chan error
}

// comWorker runs all WinRT and Core Audio COM calls on a single dedicated OS
// thread initialized with RO_INIT_MULTITHREADED, isolating Bluetooth COM state
// from the GUI main thread and WASAPI audio threads.
type comWorker struct {
	tasks  chan workerTask
	stopCh chan struct{}
	doneCh chan struct{}
}

func startCOMWorker() (*comWorker, error) {
	w := &comWorker{
		tasks:  make(chan workerTask),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	initCh := make(chan error, 1)

	go func() {
		defer close(w.doneCh)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		cleanup, err := initWinRT()
		if err != nil {
			initCh <- err
			return
		}
		defer cleanup()
		initCh <- nil

		for {
			select {
			case <-w.stopCh:
				return
			case task := <-w.tasks:
				task.done <- task.fn()
			}
		}
	}()

	if err := <-initCh; err != nil {
		<-w.doneCh
		return nil, err
	}
	return w, nil
}

func (w *comWorker) do(ctx context.Context, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	task := workerTask{
		fn:   fn,
		done: make(chan error, 1),
	}
	select {
	case <-w.stopCh:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	case w.tasks <- task:
	}

	// Once accepted by the COM thread, always wait for fn to finish so COM
	// objects are cleaned up cleanly on the worker thread (fn itself observes ctx).
	return <-task.done
}

func (w *comWorker) stop() {
	close(w.stopCh)
	<-w.doneCh
}

type windowsBackend struct {
	mu        sync.Mutex
	worker    *comWorker
	closed    bool
	closeDone chan struct{}
	sessions  map[*windowsSession]struct{}
	inflight  sync.WaitGroup
}

// NewSystemBackend returns the Windows WinRT A2DP Sink backend.
// The underlying COM worker thread is started lazily on first operation and
// torn down cleanly when Close() is called.
func NewSystemBackend() Backend {
	return &windowsBackend{
		closeDone: make(chan struct{}),
		sessions:  make(map[*windowsSession]struct{}),
	}
}

func (b *windowsBackend) Supported() bool {
	return true
}

func (*windowsBackend) SupportsRouteWake() bool { return true }

func (b *windowsBackend) beginOp() (*comWorker, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return nil, ErrClosed
	}
	if b.worker == nil {
		w, err := startCOMWorker()
		if err != nil {
			return nil, err
		}
		b.worker = w
	}
	b.inflight.Add(1)
	return b.worker, nil
}

func (b *windowsBackend) endOp() {
	b.inflight.Done()
}

func (b *windowsBackend) ListDevices(ctx context.Context) ([]Device, error) {
	w, err := b.beginOp()
	if err != nil {
		return nil, err
	}
	defer b.endOp()

	var devices []Device
	err = w.do(ctx, func() error {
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
		return nil, ErrDeviceNotFound
	}
	opTimeout := opts.OpTimeout
	if opTimeout <= 0 {
		opTimeout = DefaultOpTimeout
	}

	w, err := b.beginOp()
	if err != nil {
		return nil, err
	}
	defer b.endOp()

	var conn *playbackConnection
	err = w.do(ctx, func() error {
		c, createErr := tryCreateConnection(deviceID)
		if createErr != nil {
			return createErr
		}

		startCtx, startCancel := context.WithTimeout(ctx, opTimeout)
		startErr := c.startAsync(startCtx)
		startCancel()
		if startErr != nil {
			_ = c.close()
			return startErr
		}

		if !opts.Passive {
			openCtx, openCancel := context.WithTimeout(ctx, opTimeout)
			res, openErr := c.openAsync(openCtx)
			openCancel()
			if openErr != nil {
				_ = c.close()
				return openErr
			}
			if res.Status != OpenStatusSuccess {
				_ = c.close()
				return &OpenError{
					Status:        res.Status,
					ExtendedError: res.ExtendedError,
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
		deviceID:   deviceID,
		deviceName: opts.DeviceName,
		conn:       conn,
	}

	b.mu.Lock()
	b.sessions[sess] = struct{}{}
	b.mu.Unlock()

	return sess, nil
}

func (b *windowsBackend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		<-b.closeDone
		return nil
	}
	b.closed = true
	b.mu.Unlock()

	defer close(b.closeDone)

	// Wait for all in-flight operations to finish before closing sessions and
	// stopping the COM worker thread.
	b.inflight.Wait()

	b.mu.Lock()
	worker := b.worker
	b.worker = nil
	sessions := make([]*windowsSession, 0, len(b.sessions))
	for s := range b.sessions {
		sessions = append(sessions, s)
	}
	clear(b.sessions)
	b.mu.Unlock()

	var firstErr error
	if worker != nil {
		for _, s := range sessions {
			if err := s.closeOnWorker(worker); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		worker.stop()
	}
	return firstErr
}

type windowsSession struct {
	backend    *windowsBackend
	deviceID   string
	deviceName string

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

func (s *windowsSession) State(ctx context.Context) (ConnectionState, error) {
	w, err := s.backend.beginOp()
	if err != nil {
		return StateClosed, err
	}
	defer s.backend.endOp()

	s.mu.Lock()
	if s.closed || s.conn == nil {
		s.mu.Unlock()
		return StateClosed, ErrClosed
	}
	conn := s.conn
	s.mu.Unlock()

	var st ConnectionState
	err = w.do(ctx, func() error {
		var stErr error
		st, stErr = conn.state()
		return stErr
	})
	return st, err
}

func (s *windowsSession) WakeAudioRoute(ctx context.Context, mode RouteBounceMode, delay time.Duration) (RouteBounceResult, error) {
	if mode == "" {
		mode = RouteBounceSession
	}
	if mode == RouteBounceNone {
		return RouteBounceResult{Mode: RouteBounceNone}, nil
	}

	w, err := s.backend.beginOp()
	if err != nil {
		return RouteBounceResult{Mode: mode}, err
	}
	defer s.backend.endOp()

	s.mu.Lock()
	if s.closed || s.conn == nil {
		s.mu.Unlock()
		return RouteBounceResult{Mode: mode}, ErrClosed
	}
	targetName := s.deviceName
	if targetName == "" {
		targetName = s.deviceID
	}
	s.mu.Unlock()

	if delay <= 0 {
		delay = DefaultRouteBounceDelay
	}

	var res RouteBounceResult
	err = w.do(ctx, func() error {
		var wakeErr error
		res, wakeErr = wakeAudioRoute(ctx, targetName, mode, delay)
		return wakeErr
	})
	return res, err
}

func (s *windowsSession) Close() error {
	w, err := s.backend.beginOp()
	if err != nil {
		if errors.Is(err, ErrClosed) {
			// Backend.Close() owns tearing down all remaining sessions; wait for it
			// to finish so Close() guarantees the session is closed upon return.
			<-s.backend.closeDone
			return nil
		}
		return err
	}
	defer s.backend.endOp()

	s.backend.mu.Lock()
	delete(s.backend.sessions, s)
	s.backend.mu.Unlock()

	return s.closeOnWorker(w)
}

func (s *windowsSession) closeOnWorker(w *comWorker) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()

	if conn == nil {
		return nil
	}
	return w.do(context.Background(), func() error {
		return conn.close()
	})
}
