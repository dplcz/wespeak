// Package harmonyvoice adapts HarmonyOS OHAudio callbacks to the voice
// engine's fixed-size PCM frames. The manager and converters are host-testable.
package harmonyvoice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ts3client/voice/audio"
)

// frame moves one whole native PCM16 frame without waiting. It returns
// false for a partial capture buffer, leaving the queued samples intact.
type deviceIO interface {
	frame([]byte) (bool, error)
	glitches() uint64
	close() error
}

type manager struct {
	allowMic   bool
	openDevice func(capture bool) (deviceIO, error)

	mu      sync.Mutex
	streams map[*stream]struct{}
	closed  bool
}

func (*manager) DefaultCaptureDevice() (audio.DeviceInfo, error) {
	return audio.DeviceInfo{ID: "default", Name: "系统默认麦克风", Kind: audio.DeviceKindCapture, IsDefault: true}, nil
}

func (*manager) DefaultPlaybackDevice() (audio.DeviceInfo, error) {
	return audio.DeviceInfo{ID: "default", Name: "系统默认音频输出", Kind: audio.DeviceKindPlayback, IsDefault: true}, nil
}

func (m *manager) ListCaptureDevices() ([]audio.DeviceInfo, error) {
	dev, _ := m.DefaultCaptureDevice()
	return []audio.DeviceInfo{dev}, nil
}

func (m *manager) ListPlaybackDevices() ([]audio.DeviceInfo, error) {
	dev, _ := m.DefaultPlaybackDevice()
	return []audio.DeviceInfo{dev}, nil
}

func (m *manager) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	if !m.allowMic {
		return nil, audio.ErrMicrophonePermission
	}
	dev, _ := m.DefaultCaptureDevice()
	s, err := m.open(dev, cfg, 1)
	if err != nil {
		return nil, err
	}
	return &captureStream{s}, nil
}

func (m *manager) OpenPlayback(cfg audio.StreamConfig) (audio.PlaybackStream, error) {
	dev, _ := m.DefaultPlaybackDevice()
	s, err := m.open(dev, cfg, 2)
	if err != nil {
		return nil, err
	}
	return &playbackStream{s}, nil
}

func (m *manager) open(dev audio.DeviceInfo, cfg audio.StreamConfig, hwChannels int) (*stream, error) {
	if err := cfg.Normalize(hwChannels); err != nil {
		return nil, err
	}
	if id := strings.TrimSpace(cfg.DeviceID); id != "" && !strings.EqualFold(id, dev.ID) && id != dev.Name {
		return nil, audio.ErrDeviceNotFound
	}
	if cfg.SampleRate != audio.DefaultSampleRate || cfg.FrameSize != audio.DefaultFrameSize {
		return nil, fmt.Errorf("OHAudio: expected 48 kHz and 960 samples per channel")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, audio.ErrStreamClosed
	}
	capture := dev.Kind == audio.DeviceKindCapture
	d, err := m.openDevice(capture)
	if err != nil {
		return nil, err
	}
	s := &stream{manager: m, dev: dev, cfg: cfg, io: d, done: make(chan struct{}), pcm: make([]byte, cfg.FrameSize*hwChannels*2)}
	if cfg.Channels != hwChannels {
		s.scratch = make([]float32, cfg.FrameSize*hwChannels)
	}
	if capture {
		s.poll = time.NewTicker(4 * time.Millisecond)
	}
	if m.streams == nil {
		m.streams = make(map[*stream]struct{})
	}
	m.streams[s] = struct{}{}
	return s, nil
}

func (m *manager) Close() error {
	m.mu.Lock()
	m.closed = true
	streams := make([]*stream, 0, len(m.streams))
	for s := range m.streams {
		streams = append(streams, s)
	}
	m.mu.Unlock()

	var err error
	for _, s := range streams {
		err = errors.Join(err, s.Close())
	}
	return err
}

type stream struct {
	manager *manager
	dev     audio.DeviceInfo
	cfg     audio.StreamConfig
	done    chan struct{}
	poll    *time.Ticker
	lost    sync.Once

	// Synchronizes Go frame calls with Release. Native callbacks only touch
	// the C queue and never acquire this lock.
	mu         sync.Mutex
	io         deviceIO
	pcm        []byte
	scratch    []float32
	finalCount uint64
	closeErr   error
}

type captureStream struct{ *stream }
type playbackStream struct{ *stream }

func (s *stream) Device() audio.DeviceInfo   { return s.dev }
func (s *stream) SampleRate() int            { return s.cfg.SampleRate }
func (s *stream) Channels() int              { return s.cfg.Channels }
func (s *stream) FrameSize() int             { return s.cfg.FrameSize }
func (s *captureStream) Overruns() uint64    { return s.glitches() }
func (s *playbackStream) Underflows() uint64 { return s.glitches() }

func (s *stream) glitches() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.io == nil {
		return s.finalCount
	}
	return s.io.glitches()
}

func (s *stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.io != nil {
		close(s.done)
		if s.poll != nil {
			s.poll.Stop()
		}
		s.finalCount = s.io.glitches()
		s.closeErr = s.io.close()
		s.io = nil
		s.manager.mu.Lock()
		delete(s.manager.streams, s)
		s.manager.mu.Unlock()
	}
	return s.closeErr
}

func (s *stream) transfer() (bool, error) {
	if s.io == nil {
		return false, audio.ErrStreamClosed
	}
	ok, err := s.io.frame(s.pcm)
	if cb := s.cfg.OnDeviceLost; cb != nil && errors.Is(err, audio.ErrDeviceInvalidated) {
		s.lost.Do(func() { go cb(err) })
	}
	return ok, err
}

func (s *captureStream) ReadFrame(ctx context.Context, dst []float32) error {
	if len(dst) < s.FrameSize()*s.Channels() {
		return fmt.Errorf("OHAudio: capture frame too short")
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		ok, err := s.transfer()
		if ok {
			mono := dst
			if s.scratch != nil {
				mono = s.scratch
			}
			audio.DecodePCMToFloat32(s.pcm, audio.SampleFormatInt16, mono)
			if s.scratch != nil {
				audio.ConvertChannels(mono, 1, 2, dst)
			}
		}
		s.mu.Unlock()
		if ok || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.done:
			return audio.ErrStreamClosed
		case <-s.poll.C:
		}
	}
}

func (s *playbackStream) WriteFrame(src []float32) error {
	if len(src) != s.FrameSize()*s.Channels() {
		return fmt.Errorf("OHAudio: invalid playback frame size")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scratch != nil {
		audio.ConvertChannels(src, 1, 2, s.scratch)
		src = s.scratch
	}
	audio.EncodeFloat32ToPCM(src, audio.SampleFormatInt16, s.pcm)
	_, err := s.transfer()
	return err
}
