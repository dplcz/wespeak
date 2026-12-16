package ts3mock

import (
	"context"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/voice/audio"
)

// AudioDeviceManager is an offline, deterministic audio.DeviceManager for unit & stress tests.
type AudioDeviceManager struct {
	mu              sync.Mutex
	captures        []audio.DeviceInfo
	playbacks       []audio.DeviceInfo
	frameInterval   time.Duration
	amplitude       float32
	activeCapture   *mockCaptureStream
	activePlayback  *mockPlaybackStream
	openCapCount    atomic.Int64
	openPlayCount   atomic.Int64
	failNextCapOpen atomic.Bool
}

// NewAudioDeviceManager creates a mock DeviceManager with two capture and two playback endpoints.
func NewAudioDeviceManager() *AudioDeviceManager {
	return &AudioDeviceManager{
		captures: []audio.DeviceInfo{
			{ID: "mic-default", Name: "Mock Mic Default", Kind: audio.DeviceKindCapture, IsDefault: true},
			{ID: "mic-usb", Name: "Mock USB Mic", Kind: audio.DeviceKindCapture, IsDefault: false},
		},
		playbacks: []audio.DeviceInfo{
			{ID: "spk-default", Name: "Mock Speaker Default", Kind: audio.DeviceKindPlayback, IsDefault: true},
			{ID: "spk-headset", Name: "Mock Headset", Kind: audio.DeviceKindPlayback, IsDefault: false},
		},
		frameInterval: 5 * time.Millisecond,
		amplitude:     0.15,
	}
}

func (m *AudioDeviceManager) SetFrameInterval(d time.Duration) {
	m.mu.Lock()
	m.frameInterval = d
	m.mu.Unlock()
}

func (m *AudioDeviceManager) SetAmplitude(amp float32) {
	m.mu.Lock()
	m.amplitude = amp
	m.mu.Unlock()
}

func (m *AudioDeviceManager) OpenCounts() (captures, playbacks int64) {
	return m.openCapCount.Load(), m.openPlayCount.Load()
}

// InvalidateActiveCapture simulates OS audio device unplug / AUDCLNT_E_DEVICE_INVALIDATED.
func (m *AudioDeviceManager) InvalidateActiveCapture() {
	m.mu.Lock()
	st := m.activeCapture
	m.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// InvalidateActivePlayback simulates playback endpoint unplug / invalidation.
func (m *AudioDeviceManager) InvalidateActivePlayback() {
	m.mu.Lock()
	st := m.activePlayback
	m.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

func (m *AudioDeviceManager) ListCaptureDevices() ([]audio.DeviceInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]audio.DeviceInfo(nil), m.captures...), nil
}

func (m *AudioDeviceManager) ListPlaybackDevices() ([]audio.DeviceInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]audio.DeviceInfo(nil), m.playbacks...), nil
}

func (m *AudioDeviceManager) DefaultCaptureDevice() (audio.DeviceInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.captures) == 0 {
		return audio.DeviceInfo{}, audio.ErrNoDefaultDevice
	}
	return m.captures[0], nil
}

func (m *AudioDeviceManager) DefaultPlaybackDevice() (audio.DeviceInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.playbacks) == 0 {
		return audio.DeviceInfo{}, audio.ErrNoDefaultDevice
	}
	return m.playbacks[0], nil
}

func (m *AudioDeviceManager) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	if err := cfg.Normalize(1); err != nil {
		return nil, err
	}
	if m.failNextCapOpen.Swap(false) {
		return nil, audio.ErrDeviceInvalidated
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dev, err := matchDevice(m.captures, cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	st := &mockCaptureStream{
		mgr:        m,
		dev:        dev,
		sampleRate: cfg.SampleRate,
		channels:   cfg.Channels,
		frameSize:  cfg.FrameSize,
		interval:   m.frameInterval,
		closeCh:    make(chan struct{}),
		invCh:      make(chan struct{}),
	}
	m.activeCapture = st
	m.openCapCount.Add(1)
	return st, nil
}

func (m *AudioDeviceManager) OpenPlayback(cfg audio.StreamConfig) (audio.PlaybackStream, error) {
	if err := cfg.Normalize(2); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dev, err := matchDevice(m.playbacks, cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	st := &mockPlaybackStream{
		dev:        dev,
		sampleRate: cfg.SampleRate,
		channels:   cfg.Channels,
		frameSize:  cfg.FrameSize,
	}
	m.activePlayback = st
	m.openPlayCount.Add(1)
	return st, nil
}

func (m *AudioDeviceManager) Close() error { return nil }

func matchDevice(list []audio.DeviceInfo, idOrName string) (audio.DeviceInfo, error) {
	if len(list) == 0 {
		return audio.DeviceInfo{}, audio.ErrNoDefaultDevice
	}
	key := strings.TrimSpace(idOrName)
	if key == "" || strings.EqualFold(key, "default") {
		return list[0], nil
	}
	for _, d := range list {
		if d.ID == key || strings.EqualFold(d.Name, key) {
			return d, nil
		}
	}
	return audio.DeviceInfo{}, audio.ErrDeviceNotFound
}

type mockCaptureStream struct {
	mgr        *AudioDeviceManager
	dev        audio.DeviceInfo
	sampleRate int
	channels   int
	frameSize  int
	interval   time.Duration

	phase      int64
	mu         sync.Mutex
	closed     bool
	invalid    bool
	closeCh    chan struct{}
	invCh      chan struct{}
}

func (s *mockCaptureStream) Device() audio.DeviceInfo { return s.dev }
func (s *mockCaptureStream) SampleRate() int          { return s.sampleRate }
func (s *mockCaptureStream) Channels() int            { return s.channels }
func (s *mockCaptureStream) FrameSize() int           { return s.frameSize }
func (s *mockCaptureStream) Overruns() uint64         { return 0 }

func (s *mockCaptureStream) invalidate() {
	s.mu.Lock()
	if !s.invalid && !s.closed {
		s.invalid = true
		close(s.invCh)
	}
	s.mu.Unlock()
}

func (s *mockCaptureStream) ReadFrame(ctx context.Context, dst []float32) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return audio.ErrStreamClosed
	}
	if s.invalid {
		s.mu.Unlock()
		return audio.ErrDeviceInvalidated
	}
	s.mu.Unlock()

	timer := time.NewTimer(s.interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closeCh:
		return audio.ErrStreamClosed
	case <-s.invCh:
		return audio.ErrDeviceInvalidated
	case <-timer.C:
	}

	s.mgr.mu.Lock()
	amp := s.mgr.amplitude
	s.mgr.mu.Unlock()

	for i := 0; i < s.frameSize; i++ {
		val := float32(float64(amp) * math.Sin(2*math.Pi*440*float64(s.phase)/float64(s.sampleRate)))
		s.phase++
		for ch := 0; ch < s.channels; ch++ {
			idx := i*s.channels + ch
			if idx < len(dst) {
				dst[idx] = val
			}
		}
	}
	return nil
}

func (s *mockCaptureStream) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.closeCh)
	}
	s.mu.Unlock()
	return nil
}

type mockPlaybackStream struct {
	dev        audio.DeviceInfo
	sampleRate int
	channels   int
	frameSize  int

	mu      sync.Mutex
	closed  bool
	invalid bool
	written atomic.Uint64
}

func (s *mockPlaybackStream) Device() audio.DeviceInfo { return s.dev }
func (s *mockPlaybackStream) SampleRate() int          { return s.sampleRate }
func (s *mockPlaybackStream) Channels() int            { return s.channels }
func (s *mockPlaybackStream) FrameSize() int           { return s.frameSize }
func (s *mockPlaybackStream) Underflows() uint64       { return 0 }

func (s *mockPlaybackStream) invalidate() {
	s.mu.Lock()
	s.invalid = true
	s.mu.Unlock()
}

func (s *mockPlaybackStream) WriteFrame(pcm []float32) error {
	s.mu.Lock()
	closed := s.closed
	invalid := s.invalid
	s.mu.Unlock()
	if closed {
		return audio.ErrStreamClosed
	}
	if invalid {
		return audio.ErrDeviceInvalidated
	}
	s.written.Add(1)
	return nil
}

func (s *mockPlaybackStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}
