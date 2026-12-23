//go:build linux && !android && !ohos && (amd64 || arm64)

package audio

import (
	"fmt"
	"time"
	"unsafe"
)

func (pulseManager) OpenCapture(cfg StreamConfig) (CaptureStream, error) {
	s, err := openPulseStream(cfg, DeviceKindCapture)
	if err != nil {
		return nil, err
	}
	return &queueCapture{s}, nil
}

func (pulseManager) OpenPlayback(cfg StreamConfig) (PlaybackStream, error) {
	s, err := openPulseStream(cfg, DeviceKindPlayback)
	if err != nil {
		return nil, err
	}
	return &queuePlayback{s}, nil
}

const pulseStreamReady = 2

type pulseQueue struct {
	*pulseClient
	stream uintptr
	buffer []float32
	lastIO time.Time
}

func openPulseStream(cfg StreamConfig, kind DeviceKind) (*queueStream, error) {
	channels := 1
	if kind == DeviceKindPlayback {
		channels = 2
	}
	if err := cfg.Normalize(channels); err != nil {
		return nil, err
	}
	samples, err := queueBufferSamples(cfg)
	if err != nil {
		return nil, err
	}
	c, err := connectPulse()
	if err != nil {
		return nil, err
	}
	devices, err := c.devices(kind, cfg.DeviceID)
	if err != nil {
		c.close()
		return nil, err
	}
	dev, err := matchAudioDevice(devices, cfg.DeviceID)
	if err != nil {
		c.close()
		return nil, err
	}
	q := &pulseQueue{pulseClient: c, buffer: make([]float32, samples*queueBufferCount)}
	if err := q.open(cfg, dev, samples); err != nil {
		q.dispose()
		return nil, err
	}
	return startQueue(cfg, dev, q), nil
}

func (q *pulseQueue) open(cfg StreamConfig, d DeviceInfo, samples int) error {
	// Interleaved float32, with the server performing device conversion.
	// DONT_MOVE prevents a removed device silently rerouting a live call.
	const (
		float32LE     = 5
		dontMove      = 0x0200
		adjustLatency = 0x2000
		serverDefault = ^uint32(0)
	)
	spec := pulseSampleSpec{format: float32LE, rate: uint32(cfg.SampleRate), channels: uint8(cfg.Channels)}
	q.stream = pa.streamNew(q.ctx, "WeSpeak "+d.Kind.String(), &spec, 0)
	if q.stream == 0 {
		return q.failure("create stream")
	}
	attr := pulseBufferAttr{
		maxLength: serverDefault, targetLength: uint32(len(q.buffer) * 4),
		prebuf: serverDefault, minreq: uint32(samples * 4), fragSize: uint32(samples * 4),
	}
	var result int32
	if d.Kind == DeviceKindCapture {
		result = pa.connectRecord(q.stream, d.ID, &attr, dontMove|adjustLatency)
	} else {
		result = pa.connectPlayback(q.stream, d.ID, &attr, dontMove|adjustLatency, 0, 0)
	}
	var err error
	if result < 0 {
		err = q.failure("open " + d.Kind.String())
	} else {
		err = q.await(d.Kind.String()+" stream", "stream", pa.streamState, q.stream, pulseStreamReady)
	}
	const paErrAccess = 1
	if err != nil && d.Kind == DeviceKindCapture && pa.contextErrno(q.ctx) == paErrAccess {
		return fmt.Errorf("%w: %v", ErrMicrophonePermission, err)
	}
	return err
}

func (q *pulseQueue) wait() error {
	if q.lastIO.IsZero() {
		// A newly ready playback stream may already be asking for data.
		q.lastIO = time.Now()
		return nil
	}
	if err := q.poll(); err != nil {
		return err
	}
	if pa.streamState(q.stream) != pulseStreamReady {
		return q.failure("stream lost")
	}
	if time.Since(q.lastIO) >= 3*time.Second {
		return fmt.Errorf("voice/audio: PulseAudio stream stalled")
	}
	return nil
}

func (q *pulseQueue) wake() { pa.mainloopWakeup(q.loop) }

func (q *pulseQueue) dispose() error {
	if q.stream != 0 {
		if pa.streamState(q.stream) == pulseStreamReady {
			pa.streamDisconnect(q.stream)
		}
		pa.streamUnref(q.stream)
	}
	q.close()
	return nil
}

func (q *pulseQueue) recycle(s *queueStream) error {
	if s.device.Kind == DeviceKindCapture {
		return q.capture(s)
	}
	size := pa.writable(q.stream)
	if size == ^uintptr(0) {
		return q.failure("playback size")
	}
	if size%uintptr(s.Channels()*4) != 0 {
		return fmt.Errorf("unaligned PulseAudio playback size %d", size)
	}
	for size > 0 {
		n := min(size/4, uintptr(len(q.buffer)))
		s.playback(q.buffer[:n])
		// A nil free callback makes libpulse copy the data before returning.
		if pa.write(q.stream, &q.buffer[0], n*4, 0, 0, 0) < 0 {
			return q.failure("playback")
		}
		size -= n * 4
		q.lastIO = time.Now()
	}
	return nil
}

func (q *pulseQueue) capture(s *queueStream) error {
	for {
		var data *float32
		var size uintptr
		if pa.peek(q.stream, &data, &size) < 0 {
			return q.failure("capture")
		}
		if size == 0 {
			return nil
		}
		if size%uintptr(s.Channels()*4) != 0 {
			return fmt.Errorf("unaligned PulseAudio capture size %d", size)
		}
		// A nonempty fragment with no data is a timing hole. Keep the sample
		// clock advancing with silence and drop it exactly like a real packet.
		if data == nil {
			for left := size / 4; left > 0; {
				n := min(left, uintptr(len(q.buffer)))
				s.capture(q.buffer[:n])
				left -= n
			}
		} else {
			s.capture(unsafe.Slice(data, size/4))
		}
		if pa.drop(q.stream) < 0 {
			return q.failure("capture drop")
		}
		q.lastIO = time.Now()
	}
}
