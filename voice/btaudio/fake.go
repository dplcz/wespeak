package btaudio

import (
	"context"
	"sync"
	"time"
)

// FakeBackend is a thread-safe in-memory Backend implementation for offline
// unit tests in voice/btaudio and service.
type FakeBackend struct {
	mu           sync.Mutex
	unsupported  bool
	closed       bool
	devices      []Device
	listErr      error
	connectErr   error
	stateErr     error
	wakeErr      error
	closeErr     error
	connectDelay time.Duration
	wakeDelay    time.Duration

	connectCalls int
	wakeCalls    int
	sessions     []*FakeSession
}

// NewFakeBackend creates a FakeBackend pre-populated with the given devices.
func NewFakeBackend(devices ...Device) *FakeBackend {
	copied := append([]Device(nil), devices...)
	return &FakeBackend{devices: copied}
}

func (f *FakeBackend) SetUnsupported(v bool) {
	f.mu.Lock()
	f.unsupported = v
	f.mu.Unlock()
}

func (f *FakeBackend) SetDevices(devices ...Device) {
	f.mu.Lock()
	f.devices = append([]Device(nil), devices...)
	f.mu.Unlock()
}

func (f *FakeBackend) SetListErr(err error) {
	f.mu.Lock()
	f.listErr = err
	f.mu.Unlock()
}

func (f *FakeBackend) SetConnectErr(err error) {
	f.mu.Lock()
	f.connectErr = err
	f.mu.Unlock()
}

func (f *FakeBackend) SetWakeErr(err error) {
	f.mu.Lock()
	f.wakeErr = err
	f.mu.Unlock()
}

func (f *FakeBackend) SetStateErr(err error) {
	f.mu.Lock()
	f.stateErr = err
	f.mu.Unlock()
}

func (f *FakeBackend) SetCloseErr(err error) {
	f.mu.Lock()
	f.closeErr = err
	f.mu.Unlock()
}

func (f *FakeBackend) SetDelays(connectDelay, wakeDelay time.Duration) {
	f.mu.Lock()
	f.connectDelay = connectDelay
	f.wakeDelay = wakeDelay
	f.mu.Unlock()
}

func (f *FakeBackend) ConnectCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connectCalls
}

func (f *FakeBackend) WakeCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wakeCalls
}

func (f *FakeBackend) SupportsRouteWake() bool { return true }

func (f *FakeBackend) Supported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.unsupported
}

func (f *FakeBackend) ListDevices(ctx context.Context) ([]Device, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, ErrClosed
	}
	if f.unsupported {
		return nil, ErrUnsupported
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]Device(nil), f.devices...), nil
}

func (f *FakeBackend) Connect(ctx context.Context, deviceID string, opts ConnectOptions) (Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil, ErrClosed
	}
	if f.unsupported {
		f.mu.Unlock()
		return nil, ErrUnsupported
	}
	delay := f.connectDelay
	f.mu.Unlock()

	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	} else if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, ErrClosed
	}
	f.connectCalls++
	if f.connectErr != nil {
		return nil, f.connectErr
	}

	var matched *Device
	for i := range f.devices {
		if f.devices[i].ID == deviceID {
			matched = &f.devices[i]
			break
		}
	}
	if matched == nil {
		return nil, ErrDeviceNotFound
	}

	name := opts.DeviceName
	if name == "" {
		name = matched.Name
	}
	initialState := StateOpened
	if opts.Passive {
		initialState = StateClosed
	}

	sess := &FakeSession{
		backend:    f,
		deviceID:   deviceID,
		deviceName: name,
		state:      initialState,
	}
	f.sessions = append(f.sessions, sess)
	return sess, nil
}

func (f *FakeBackend) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	sessions := append([]*FakeSession(nil), f.sessions...)
	closeErr := f.closeErr
	f.mu.Unlock()

	for _, s := range sessions {
		_ = s.Close()
	}
	return closeErr
}

// FakeSession is an in-memory Session created by FakeBackend.
type FakeSession struct {
	backend    *FakeBackend
	deviceID   string
	deviceName string

	mu     sync.Mutex
	state  ConnectionState
	closed bool
}

func (s *FakeSession) DeviceID() string   { return s.deviceID }
func (s *FakeSession) DeviceName() string { return s.deviceName }

// SetState simulates an external state change (e.g. phone disconnected or reconnected).
func (s *FakeSession) SetState(st ConnectionState) {
	s.mu.Lock()
	s.state = st
	s.mu.Unlock()
}

func (s *FakeSession) IsClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *FakeSession) State(ctx context.Context) (ConnectionState, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return StateClosed, err
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return StateClosed, ErrClosed
	}
	st := s.state
	s.mu.Unlock()

	s.backend.mu.Lock()
	stateErr := s.backend.stateErr
	s.backend.mu.Unlock()
	if stateErr != nil {
		return StateClosed, stateErr
	}
	return st, nil
}

func (s *FakeSession) WakeAudioRoute(ctx context.Context, mode RouteBounceMode, delay time.Duration) (RouteBounceResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if mode == "" {
		mode = RouteBounceSession
	}
	if mode == RouteBounceNone {
		return RouteBounceResult{Mode: RouteBounceNone}, nil
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return RouteBounceResult{Mode: mode}, ErrClosed
	}
	name := s.deviceName
	s.mu.Unlock()

	s.backend.mu.Lock()
	wakeDelay := s.backend.wakeDelay
	wakeErr := s.backend.wakeErr
	s.backend.wakeCalls++
	s.backend.mu.Unlock()

	if wakeDelay > 0 {
		timer := time.NewTimer(wakeDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return RouteBounceResult{Mode: mode}, ctx.Err()
		case <-timer.C:
		}
	} else if err := ctx.Err(); err != nil {
		return RouteBounceResult{Mode: mode}, err
	}

	if wakeErr != nil {
		return RouteBounceResult{Mode: mode}, wakeErr
	}
	return RouteBounceResult{
		Mode: mode,
		MatchedSession: AudioSessionInfo{
			PID:         4242,
			DisplayName: name + " A2DP SNK",
		},
		OriginalEndpointID:  "fake-default-endpoint",
		AlternateEndpointID: "fake-alt-endpoint",
	}, nil
}

func (s *FakeSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.state = StateClosed
	s.mu.Unlock()
	return nil
}
