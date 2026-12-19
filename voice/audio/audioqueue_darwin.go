//go:build darwin && !ios

package audio

import (
	"fmt"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Framework handles live as long as the registered functions.
func bindFramework(name string, symbols map[string]any) error {
	lib, err := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return fmt.Errorf("voice/audio: load %s: %w", name, err)
	}
	for symbol, target := range symbols {
		addr, err := purego.Dlsym(lib, symbol)
		if err != nil {
			return fmt.Errorf("voice/audio: %s: %w", symbol, err)
		}
		purego.RegisterFunc(target, addr)
	}
	return nil
}

func osStatus(op string, status int32) error {
	if status == 0 {
		return nil
	}
	return fmt.Errorf("voice/audio: %s failed (OSStatus %d)", op, status)
}

// AudioStreamBasicDescription and the fields we access in AudioQueueBuffer.
// AudioToolbox allocates and owns both the buffer header and its data.
type queueFormat struct {
	sampleRate                                     float64
	formatID, flags                                uint32
	bytesPerPacket, framesPerPacket, bytesPerFrame uint32
	channelsPerFrame, bitsPerChannel, reserved     uint32
}

type queueBuffer struct {
	capacity uint32
	data     *float32
	size     uint32
}

type newQueueFunc func(format *queueFormat, callback, user, runLoop, mode uintptr, flags uint32, out *uintptr) int32

var aq struct {
	newInput, newOutput newQueueFunc
	setProperty         func(uintptr, uint32, *uintptr, uint32) int32
	allocate            func(uintptr, uint32, **queueBuffer) int32
	enqueue             func(uintptr, *queueBuffer, uint32, uintptr) int32
	start               func(uintptr, uintptr) int32
	stop, dispose       func(uintptr, bool) int32

	createSemaphore func(int) uintptr
	signal          func(uintptr) int
	wait            func(uintptr, uint64) int
	deadline        func(uint64, int64) uint64
	release         func(uintptr)
	callback        uintptr
}

var loadAudioQueue = sync.OnceValue(func() error {
	if err := bindFramework("AudioToolbox", map[string]any{
		"AudioQueueNewInput":       &aq.newInput,
		"AudioQueueNewOutput":      &aq.newOutput,
		"AudioQueueSetProperty":    &aq.setProperty,
		"AudioQueueAllocateBuffer": &aq.allocate,
		"AudioQueueEnqueueBuffer":  &aq.enqueue,
		"AudioQueueStart":          &aq.start,
		"AudioQueueStop":           &aq.stop,
		"AudioQueueDispose":        &aq.dispose,
	}); err != nil {
		return err
	}
	for name, target := range map[string]any{
		"dispatch_semaphore_create": &aq.createSemaphore,
		"dispatch_semaphore_signal": &aq.signal,
		"dispatch_semaphore_wait":   &aq.wait,
		"dispatch_time":             &aq.deadline,
		"dispatch_release":          &aq.release,
	} {
		addr, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return fmt.Errorf("voice/audio: %s: %w", name, err)
		}
		purego.RegisterFunc(target, addr)
		if name == "dispatch_semaphore_signal" {
			aq.callback = addr
		}
	}
	return nil
})

func (*coreAudioDeviceManager) OpenCapture(cfg StreamConfig) (CaptureStream, error) {
	if err := cfg.Normalize(1); err != nil {
		return nil, err
	}
	s, err := openAudioQueue(cfg, DeviceKindCapture)
	if err != nil {
		return nil, err
	}
	return &queueCapture{s}, nil
}

func (*coreAudioDeviceManager) OpenPlayback(cfg StreamConfig) (PlaybackStream, error) {
	if err := cfg.Normalize(2); err != nil {
		return nil, err
	}
	s, err := openAudioQueue(cfg, DeviceKindPlayback)
	if err != nil {
		return nil, err
	}
	return &queuePlayback{s}, nil
}

// Audio Queue returns buffers in FIFO order. As in mygo's macOS output
// driver, the callback is dispatch_semaphore_signal: on both Darwin ABIs
// the first argument is our semaphore and extra register arguments are
// ignored. No Go pointers, allocation or Go execution on the audio thread.
type macQueue struct {
	handle, semaphore uintptr
	buffers           [queueBufferCount]*queueBuffer
	next, samples     int
}

func openAudioQueue(cfg StreamConfig, kind DeviceKind) (*queueStream, error) {
	samples, err := queueBufferSamples(cfg)
	if err != nil {
		return nil, err
	}
	dev, err := resolveCoreAudioDevice(kind, cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	if err := loadAudioQueue(); err != nil {
		return nil, err
	}
	create := aq.newOutput
	if kind == DeviceKindCapture {
		if err := authorizeMicrophone(); err != nil {
			return nil, err
		}
		create = aq.newInput
	}

	q := &macQueue{semaphore: aq.createSemaphore(0), samples: samples}
	if q.semaphore == 0 {
		return nil, fmt.Errorf("voice/audio: could not create queue semaphore")
	}
	if err := q.open(cfg, dev, create); err != nil {
		_ = q.dispose()
		return nil, err
	}
	s := startQueue(cfg, dev, q)
	go watchCoreAudioDevice(s)
	return s, nil
}

func (q *macQueue) open(cfg StreamConfig, dev DeviceInfo, create newQueueFunc) error {
	// Request interleaved packed float32 PCM. Audio Queue handles hardware
	// sample-rate conversion without changing the system device's format.
	bytesPerFrame := uint32(cfg.Channels * 4)
	format := queueFormat{
		sampleRate: float64(cfg.SampleRate),
		formatID:   0x6c70636d, flags: 1 | 8, // 'lpcm', Float | Packed
		bytesPerPacket: bytesPerFrame, framesPerPacket: 1, bytesPerFrame: bytesPerFrame,
		channelsPerFrame: uint32(cfg.Channels), bitsPerChannel: 32,
	}
	if err := osStatus("AudioQueueNew "+dev.Kind.String(), create(&format, aq.callback, q.semaphore, 0, 0, 0, &q.handle)); err != nil {
		return err
	}
	if err := withDeviceUID(dev.ID, func(uid uintptr) error {
		const currentDevice = 0x61716364 // 'aqcd'
		return osStatus("AudioQueueSetProperty(CurrentDevice)", aq.setProperty(q.handle, currentDevice, &uid, uint32(unsafe.Sizeof(uid))))
	}); err != nil {
		return err
	}
	size := uint32(q.samples * 4)
	for i := range q.buffers {
		if err := osStatus("AudioQueueAllocateBuffer", aq.allocate(q.handle, size, &q.buffers[i])); err != nil {
			return err
		}
		b := q.buffers[i]
		if b == nil || b.data == nil || b.capacity < size {
			return fmt.Errorf("voice/audio: invalid Audio Queue buffer")
		}
		if dev.Kind == DeviceKindPlayback {
			clear(unsafe.Slice(b.data, q.samples))
			b.size = size
		}
		if err := q.enqueue(b); err != nil {
			return err
		}
	}
	return osStatus("AudioQueueStart", aq.start(q.handle, 0))
}

func (q *macQueue) enqueue(b *queueBuffer) error {
	return osStatus("AudioQueueEnqueueBuffer", aq.enqueue(q.handle, b, 0, 0))
}

func (q *macQueue) wait() error {
	if aq.wait(q.semaphore, aq.deadline(0, int64(2*time.Second))) != 0 {
		return fmt.Errorf("Audio Queue stopped returning buffers")
	}
	return nil
}

func (q *macQueue) wake() { aq.signal(q.semaphore) }

func (q *macQueue) recycle(s *queueStream) error {
	b := q.buffers[q.next]
	q.next = (q.next + 1) % len(q.buffers)
	if s.device.Kind == DeviceKindCapture {
		if b.size > b.capacity || b.size%uint32(s.Channels()*4) != 0 {
			return fmt.Errorf("invalid Audio Queue input length %d", b.size)
		}
		s.capture(unsafe.Slice(b.data, b.size/4))
	} else {
		s.playback(unsafe.Slice(b.data, q.samples))
		b.size = uint32(q.samples * 4)
	}
	return q.enqueue(b)
}

func (q *macQueue) dispose() error {
	if q.handle != 0 {
		aq.stop(q.handle, true)
		// Synchronous disposal also frees all the buffers. If disposal fails,
		// the native callback may still use the semaphore.
		if err := osStatus("AudioQueueDispose", aq.dispose(q.handle, true)); err != nil {
			return err
		}
	}
	aq.release(q.semaphore)
	return nil
}

// Some devices keep completing silent buffers after removal. Check the UID
// away from the refill worker so a slow HAL query cannot interrupt audio.
func watchCoreAudioDevice(s *queueStream) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
			alive, err := coreAudioDeviceAlive(s.device.ID, s.device.Kind)
			if err == nil && !alive {
				s.finish(ErrDeviceInvalidated)
				return
			}
		}
	}
}
