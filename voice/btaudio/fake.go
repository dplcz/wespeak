package btaudio

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// FakeBackend is an in-memory, thread-safe Backend implementation for offline
// unit tests in voice/btaudio and service layers.
type FakeBackend struct {
	mu sync.Mutex

	Unsupported  bool
	Devices      []Device
	ListErr      error
	ConnectErr   error
	WakeErr      error
	ConnectDelay time.Duration

	closed       bool
	sessions     map[string]*FakeSession
	ConnectCalls int
	WakeCalls    int
	CloseCalls   int
	LastWakeMode RouteBounceMode
	LastWakeWait time.Duration
}

// NewFakeBackend creates a FakeBackend pre-populated with the given paired devices.
func NewFakeBackend(devices ...Device) *FakeBackend {
	copied := make([]Device, len(devices))
	copy(copied, devices)
	return &FakeBackend{
		Devices:  copied,
		sessions: make(map[string]*FakeSession),
	}
}

func (f *FakeBackend) Supported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.Unsupported
}

func (f *FakeBackend) ListDevices(ctx context.Context) ([]Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed {
		return nil, ErrClosed
	}
	if f.Unsupported {
		return nil, ErrUnsupported
	}
	if f.ListErr != nil {
		return nil, f.ListErr
	}
	out := make([]Device, len(f.Devices))
	copy(out, f.Devices)
	return out, nil
}

func (f *FakeBackend) Connect(ctx context.Context, deviceID string, opts ConnectOptions) (Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil, ErrClosed
	}
	if f.Unsupported {
		f.mu.Unlock()
		return nil, ErrUnsupported
	}
	delay := f.ConnectDelay
	f.mu.Unlock()

	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed {
		return nil, ErrClosed
	}
	f.ConnectCalls++
	if f.ConnectErr != nil {
		return nil, f.ConnectErr
	}

	var matched *Device
	for i := range f.Devices {
		if f.Devices[i].ID == deviceID {
			matched = &f.Devices[i]
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("%w: %s", ErrDeviceNotFound, deviceID)
	}

	name := opts.DeviceName
	if name == "" {
		name = matched.Name
	}

	state := StateConnected
	if opts.Passive {
		state = StateDisconnected
	}

	var wakeWarn error
	if !opts.Passive && opts.AutoWakeRoute {
		mode := opts.WakeRouteMode
		if mode == "" {
			mode = RouteBounceSession
		}
		wakeDelay := opts.WakeDelay
		if wakeDelay <= 0 {
			wakeDelay = DefaultWakeDelay
		}
		if mode != RouteBounceNone {
			f.WakeCalls++
			f.LastWakeMode = mode
			f.LastWakeWait = wakeDelay
			if f.WakeErr != nil {
				if ctx.Err() != nil && errors.Is(f.WakeErr, context.Canceled) {
					return nil, f.WakeErr
				}
				wakeWarn = f.WakeErr
			}
		}
	}

	sess := &FakeSession{
		backend:    f,
		deviceID:   deviceID,
		deviceName: name,
		state:      state,
		wakeWarn:   wakeWarn,
	}
	f.sessions[deviceID] = sess
	return sess, nil
}

// SimulateDisconnect transitions an active fake session to StateDisconnected,
// simulating a remote phone disconnect or Bluetooth range drop.
func (f *FakeBackend) SimulateDisconnect(deviceID string) {
	f.mu.Lock()
	sess := f.sessions[deviceID]
	f.mu.Unlock()
	if sess == nil {
		return
	}
	sess.mu.Lock()
	sess.state = StateDisconnected
	sess.mu.Unlock()
}

func (f *FakeBackend) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	f.CloseCalls++
	active := make([]*FakeSession, 0, len(f.sessions))
	for _, s := range f.sessions {
		active = append(active, s)
	}
	clear(f.sessions)
	f.mu.Unlock()

	for _, s := range active {
		_ = s.Close()
	}
	return nil
}

// FakeSession is the in-memory Session returned by FakeBackend.
type FakeSession struct {
	backend    *FakeBackend
	deviceID   string
	deviceName string
	wakeWarn   error

	mu     sync.Mutex
	state  ConnectionState
	closed bool
}

func (s *FakeSession) DeviceID() string   { return s.deviceID }
func (s *FakeSession) DeviceName() string { return s.deviceName }
func (s *FakeSession) WakeWarning() error { return s.wakeWarn }

func (s *FakeSession) State(ctx context.Context) (ConnectionState, error) {
	if err := ctx.Err(); err != nil {
		return StateDisconnected, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return StateDisconnected, ErrClosed
	}
	return s.state, nil
}

func (s *FakeSession) WakeAudioRoute(ctx context.Context, mode RouteBounceMode, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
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
	if mode == RouteBounceNone {
		return nil
	}

	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	s.backend.WakeCalls++
	s.backend.LastWakeMode = mode
	s.backend.LastWakeWait = delay
	return s.backend.WakeErr
}

func (s *FakeSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.state = StateDisconnected
	s.mu.Unlock()

	s.backend.mu.Lock()
	if cur, ok := s.backend.sessions[s.deviceID]; ok && cur == s {
		delete(s.backend.sessions, s.deviceID)
	}
	s.backend.mu.Unlock()
	return nil
}
