package voice

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/audio"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

type fakeSender struct {
	mu       sync.Mutex
	voices   []sentVoice
	whispers []sentWhisper
}

type sentVoice struct {
	payload   []byte
	encrypted bool
}

type sentWhisper struct {
	payload     []byte
	newProtocol bool
	encrypted   bool
}

func (s *fakeSender) SendVoice(payload []byte, encrypted bool) (uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.voices = append(s.voices, sentVoice{
		payload:   append([]byte(nil), payload...),
		encrypted: encrypted,
	})
	return uint16(len(s.voices)), nil
}

func (s *fakeSender) SendVoiceWhisper(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.whispers = append(s.whispers, sentWhisper{
		payload:     append([]byte(nil), payload...),
		newProtocol: newProtocol,
		encrypted:   encrypted,
	})
	return uint16(len(s.whispers)), nil
}

type fakeCaptureStream struct {
	dev     audio.DeviceInfo
	chans   int
	frames  chan []float32
	closed  chan struct{}
	once    sync.Once
	failErr error
}

func (s *fakeCaptureStream) Device() audio.DeviceInfo { return s.dev }
func (s *fakeCaptureStream) SampleRate() int          { return codec.SampleRate }
func (s *fakeCaptureStream) Channels() int            { return s.chans }
func (s *fakeCaptureStream) FrameSize() int           { return codec.FrameSamplesPerChannel }
func (s *fakeCaptureStream) Overruns() uint64         { return 0 }

func (s *fakeCaptureStream) ReadFrame(ctx context.Context, dst []float32) error {
	select {
	case <-s.closed:
		if s.failErr != nil {
			return s.failErr
		}
		return audio.ErrStreamClosed
	case <-ctx.Done():
		return ctx.Err()
	case f := <-s.frames:
		copy(dst, f)
		return nil
	}
}

func (s *fakeCaptureStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

type fakePlaybackStream struct {
	dev    audio.DeviceInfo
	mu     sync.Mutex
	frames [][]float32
	closed bool
}

func (s *fakePlaybackStream) Device() audio.DeviceInfo { return s.dev }
func (s *fakePlaybackStream) SampleRate() int          { return codec.SampleRate }
func (s *fakePlaybackStream) Channels() int            { return 2 }
func (s *fakePlaybackStream) FrameSize() int           { return codec.FrameSamplesPerChannel }
func (s *fakePlaybackStream) Underflows() uint64       { return 0 }

func (s *fakePlaybackStream) WriteFrame(pcm []float32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return audio.ErrStreamClosed
	}
	s.frames = append(s.frames, append([]float32(nil), pcm...))
	return nil
}

func (s *fakePlaybackStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

type fakeDeviceManager struct {
	mu         sync.Mutex
	capOpens   int
	captureErr error
	lastCap    *fakeCaptureStream
	lastPlay   *fakePlaybackStream
}

func (m *fakeDeviceManager) ListCaptureDevices() ([]audio.DeviceInfo, error) {
	return []audio.DeviceInfo{{ID: "mic-1", Name: "Virtual Mic", Kind: audio.DeviceKindCapture, IsDefault: true}}, nil
}
func (m *fakeDeviceManager) ListPlaybackDevices() ([]audio.DeviceInfo, error) {
	return []audio.DeviceInfo{{ID: "spk-1", Name: "Virtual Speaker", Kind: audio.DeviceKindPlayback, IsDefault: true}}, nil
}
func (m *fakeDeviceManager) DefaultCaptureDevice() (audio.DeviceInfo, error) {
	return audio.DeviceInfo{ID: "mic-1", Name: "Virtual Mic", Kind: audio.DeviceKindCapture, IsDefault: true}, nil
}
func (m *fakeDeviceManager) DefaultPlaybackDevice() (audio.DeviceInfo, error) {
	return audio.DeviceInfo{ID: "spk-1", Name: "Virtual Speaker", Kind: audio.DeviceKindPlayback, IsDefault: true}, nil
}
func (m *fakeDeviceManager) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.capOpens++
	if m.captureErr != nil {
		return nil, m.captureErr
	}
	st := &fakeCaptureStream{
		dev:    audio.DeviceInfo{ID: "mic-1", Name: "Virtual Mic", Kind: audio.DeviceKindCapture, IsDefault: true},
		chans:  cfg.Channels,
		frames: make(chan []float32, 16),
		closed: make(chan struct{}),
	}
	m.lastCap = st
	return st, nil
}
func (m *fakeDeviceManager) OpenPlayback(cfg audio.StreamConfig) (audio.PlaybackStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := &fakePlaybackStream{
		dev: audio.DeviceInfo{ID: "spk-1", Name: "Virtual Speaker", Kind: audio.DeviceKindPlayback, IsDefault: true},
	}
	m.lastPlay = st
	return st, nil
}
func (m *fakeDeviceManager) Close() error { return nil }

type pendingCaptureManager struct {
	fakeDeviceManager
	opened  chan *fakeCaptureStream
	release chan struct{}
}

func (m *pendingCaptureManager) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	stream, err := m.fakeDeviceManager.OpenCapture(cfg)
	if cfg.DeviceID == "pending" {
		m.opened <- stream.(*fakeCaptureStream)
		<-m.release
	}
	return stream, err
}

type pendingPlaybackManager struct {
	fakeDeviceManager
	opened  chan struct{}
	release chan struct{}
}

func (m *pendingPlaybackManager) OpenPlayback(cfg audio.StreamConfig) (audio.PlaybackStream, error) {
	stream, err := m.fakeDeviceManager.OpenPlayback(cfg)
	close(m.opened)
	<-m.release
	return stream, err
}

func TestInputSwitchWhileStartingPlayback(t *testing.T) {
	mgr := &pendingPlaybackManager{opened: make(chan struct{}), release: make(chan struct{})}
	eng := NewEngine(EngineConfig{DeviceManager: mgr})
	defer eng.Close()
	result := make(chan error, 1)
	go func() { result <- eng.Start() }()
	<-mgr.opened
	err := eng.SetInputDevice("mic-1")
	close(mgr.release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if mgr.capOpens != 1 {
		t.Fatalf("startup reopened the previous microphone: %d opens", mgr.capOpens)
	}
}

func TestEnginePendingCapture(t *testing.T) {
	for _, action := range []string{"stop", "switch", "restart"} {
		t.Run(action, func(t *testing.T) {
			mgr := &pendingCaptureManager{opened: make(chan *fakeCaptureStream, 1), release: make(chan struct{})}
			settings := storage.DefaultSettings().Audio
			settings.InputDevice = "pending"
			eng := NewEngine(EngineConfig{Settings: settings, DeviceManager: mgr})
			defer eng.Close()
			result := make(chan error, 1)
			go func() { result <- eng.Start() }()
			stale := <-mgr.opened
			if action != "switch" {
				if err := eng.Stop(); err != nil {
					t.Fatal(err)
				}
			}
			if action != "stop" {
				if err := eng.SetInputDevice("mic-1"); err != nil {
					t.Fatal(err)
				}
			}
			if action == "restart" {
				if err := eng.Start(); err != nil {
					t.Fatal(err)
				}
			}
			close(mgr.release)
			err := <-result
			if action == "switch" && err != nil || action != "switch" && !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected initial Start result: %v", err)
			}
			select {
			case <-stale.closed:
			default:
				t.Fatal("superseded capture still open")
			}
			want := action != "stop"
			if in, out := eng.HardwareStatus(); in != want || out != want {
				t.Fatalf("unexpected hardware status: input=%v output=%v", in, out)
			}
		})
	}
}

func synthVoiceFrame(chans int) []float32 {
	out := make([]float32, codec.FrameSamplesPerChannel*chans)
	for i := 0; i < codec.FrameSamplesPerChannel; i++ {
		t := float64(i) / float64(codec.SampleRate)
		v := float32(0.45 * math.Sin(2*math.Pi*300*t))
		if chans == 1 {
			out[i] = v
		} else {
			out[i*2] = v
			out[i*2+1] = v
		}
	}
	return out
}

func TestMicrophonePermissionKeepsPlayback(t *testing.T) {
	mgr := &fakeDeviceManager{captureErr: audio.ErrMicrophonePermission}
	settings := storage.DefaultSettings().Audio
	settings.InputDevice = "mic-1"
	eng := NewEngine(EngineConfig{Settings: settings, DeviceManager: mgr})
	defer eng.Close()
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	if in, out := eng.HardwareStatus(); in || !out {
		t.Fatalf("expected listen-only hardware, got input=%v output=%v", in, out)
	}
	if mgr.capOpens != 1 {
		t.Fatalf("permission applies to all microphones, got %d attempts", mgr.capOpens)
	}
}

func TestEngineTXRXWhisperTalkingAndDeviceSwitching(t *testing.T) {
	mgr := &fakeDeviceManager{}
	sender := &fakeSender{}

	remoteStopped := make(chan struct{}, 1)
	var (
		mu      sync.Mutex
		talkLog []vproto.TalkChange
		hwLog   [][2]bool
	)

	settings := storage.DefaultSettings().Audio
	settings.CaptureMode = storage.CaptureModePTT

	eng := NewEngine(EngineConfig{
		Settings:      settings,
		DeviceManager: mgr,
		TalkTimeout:   120 * time.Millisecond,
		OnTalkingChanged: func(clientID protocol.ClientId, talking, whispering bool) {
			mu.Lock()
			talkLog = append(talkLog, vproto.TalkChange{ClientID: clientID, Talking: talking, Whispering: whispering})
			mu.Unlock()
			if clientID == 42 && !talking {
				select {
				case remoteStopped <- struct{}{}:
				default:
				}
			}
		},
		OnHardwareChanged: func(inputHW, outputHW bool) {
			mu.Lock()
			hwLog = append(hwLog, [2]bool{inputHW, outputHW})
			mu.Unlock()
		},
	})
	defer eng.Close()

	eng.AttachSession(sender, 7)
	eng.SetChannelAudio(protocol.CodecOpusVoice, 6, true, false)

	if err := eng.Start(); err != nil {
		t.Fatalf("Engine.Start: %v", err)
	}
	inHW, outHW := eng.HardwareStatus()
	if !inHW || !outHW {
		t.Fatalf("expected hardware active, got in=%v out=%v", inHW, outHW)
	}

	// Activate PTT and push 2 frames into fake capture stream.
	eng.SetPTT(true)
	mgr.mu.Lock()
	capStream := mgr.lastCap
	mgr.mu.Unlock()
	capStream.frames <- synthVoiceFrame(1)
	capStream.frames <- synthVoiceFrame(1)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sender.mu.Lock()
		n := len(sender.voices)
		sender.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	eng.SetPTT(false) // Must flush EOS packet!
	sender.mu.Lock()
	if len(sender.voices) < 3 {
		sender.mu.Unlock()
		t.Fatalf("expected >= 3 voice packets (2 frames + EOS), got %d", len(sender.voices))
	}
	eosPkt, err := vproto.DecodeC2SVoice(sender.voices[len(sender.voices)-1].payload)
	encFlag := sender.voices[0].encrypted
	sender.mu.Unlock()
	if err != nil || !eosPkt.IsEndOfStream() || !encFlag {
		t.Fatalf("expected encrypted voice + EOS, got eos=%+v enc=%v err=%v", eosPkt, encFlag, err)
	}

	// Channel switch to OpusMusic (2ch) must reopen capture stream with 2 channels.
	eng.SetChannelAudio(protocol.CodecOpusMusic, 8, false, true)
	mgr.mu.Lock()
	if mgr.capOpens < 2 || mgr.lastCap.Channels() != 2 {
		t.Fatalf("expected capture reopen to 2ch for OpusMusic, opens=%d chans=%d", mgr.capOpens, mgr.lastCap.Channels())
	}
	mgr.mu.Unlock()

	// Remote S2C voice packet triggers talking -> timeout expiry turns it off.
	enc, _ := codec.NewEncoder(protocol.CodecOpusVoice, codec.EncoderOptions{Quality: 6, QualitySet: true})
	pktBuf := make([]byte, vproto.MaxC2SVoiceDataSize)
	n, _ := enc.EncodeFloat32(synthVoiceFrame(1), pktBuf)
	s2cRaw, _ := (vproto.S2CVoicePacket{
		VoiceID:  1,
		ClientID: 42,
		Codec:    protocol.CodecOpusVoice,
		Data:     pktBuf[:n],
	}).Encode()
	eng.HandleIncomingVoice(s2cRaw, false, time.Now())

	// Wait for 120ms talk timeout to expire remote speaker 42.
	select {
	case <-remoteStopped:
	case <-time.After(2 * time.Second):
		t.Fatal("remote speaker did not expire")
	}

	mu.Lock()
	var saw42Start, saw42Stop bool
	for _, tc := range talkLog {
		if tc.ClientID == 42 && tc.Talking {
			saw42Start = true
		}
		if tc.ClientID == 42 && !tc.Talking {
			saw42Stop = true
		}
	}
	logSnapshot := append([]vproto.TalkChange(nil), talkLog...)
	mu.Unlock()
	if !saw42Start || !saw42Stop {
		t.Fatalf("expected remote speaker 42 start+timeout stop, got log=%+v", logSnapshot)
	}

	if err := eng.Stop(); err != nil {
		t.Fatalf("Engine.Stop: %v", err)
	}
}
