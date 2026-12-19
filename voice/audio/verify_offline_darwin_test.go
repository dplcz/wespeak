//go:build darwin && !ios

package audio

import (
	"testing"
	"unsafe"
)

// AudioTimeStamp. Only mSampleTime and kAudioTimeStampSampleTimeValid
// are used by AudioQueueOfflineRender.
type verifyTimestamp struct {
	sampleTime float64
	_          [48]byte
	flags      uint32
	_          uint32
}

// Follow Apple's QA1562 ordering. Never open a hardware input or request
// microphone access. The output is rendered by the real AudioToolbox API.
// The returned PCM is then fed through the software capture ring.
func TestVerifyAudioQueueOffline(t *testing.T) {
	if err := loadAudioQueue(); err != nil {
		t.Fatal(err)
	}
	var offline func(uintptr, *queueFormat, uintptr) int32
	var render func(uintptr, *verifyTimestamp, *queueBuffer, uint32) int32
	if err := bindFramework("AudioToolbox", map[string]any{
		"AudioQueueSetOfflineRenderFormat": &offline,
		"AudioQueueOfflineRender":          &render,
	}); err != nil {
		t.Fatal(err)
	}
	check := func(op string, code int32) {
		t.Helper()
		if err := osStatus(op, code); err != nil {
			t.Fatal(err)
		}
	}
	format := queueFormat{
		sampleRate: DefaultSampleRate, formatID: 0x6c70636d, flags: 1 | 8,
		bytesPerPacket: 8, framesPerPacket: 1, bytesPerFrame: 8,
		channelsPerFrame: 2, bitsPerChannel: 32,
	}
	q := &macQueue{semaphore: aq.createSemaphore(0), samples: 2 * verifyFrames}
	if q.semaphore == 0 {
		t.Fatal("no dispatch semaphore")
	}
	defer func() {
		if err := q.dispose(); err != nil {
			t.Error(err)
		}
	}()
	check("AudioQueueNewOutput", aq.newOutput(&format, aq.callback, q.semaphore, 0, 0, 0, &q.handle))
	alloc := func(bytes uint32) *queueBuffer {
		t.Helper()
		var b *queueBuffer
		check("AudioQueueAllocateBuffer", aq.allocate(q.handle, bytes, &b))
		if b == nil || b.data == nil || b.capacity < bytes {
			t.Fatal("invalid native buffer")
		}
		return b
	}
	for i := range q.buffers {
		q.buffers[i] = alloc(uint32(q.samples * 4))
	}
	check("AudioQueueSetOfflineRenderFormat", offline(q.handle, &format, 0))
	const chunk = verifyFrames / 2
	buf := alloc(chunk * 8)
	ts := verifyTimestamp{flags: 1}
	if unsafe.Sizeof(ts) != 64 || unsafe.Offsetof(ts.flags) != 56 {
		t.Fatal("wrong timestamp layout")
	}
	check("AudioQueueStart", aq.start(q.handle, 0))
	check("prime offline renderer", render(q.handle, &ts, buf, 0))

	out := &queuePlayback{verifyStream(DeviceKindPlayback)}
	in := &queueCapture{verifyStream(DeviceKindCapture)}
	// Leave one frame queued when the check finishes to avoid end-of-stream drain.
	for range queueBufferCount {
		if err := out.WriteFrame(verifyTone()); err != nil {
			t.Fatal(err)
		}
		if err := q.recycle(out.queueStream); err != nil {
			t.Fatal(err)
		}
	}
	const target = 2 * verifyFrames
	for ts.sampleTime < target {
		want := min(chunk, target-int(ts.sampleTime))
		buf.size = 0
		check("AudioQueueOfflineRender", render(q.handle, &ts, buf, uint32(want)))
		if buf.size == 0 || buf.size > uint32(want*8) || buf.size%8 != 0 {
			t.Fatalf("invalid render length %d at frame %.0f", buf.size, ts.sampleTime)
		}
		in.capture(unsafe.Slice(buf.data, buf.size/4))
		ts.sampleTime += float64(buf.size / 8)
	}
	if err := q.wait(); err != nil {
		t.Fatalf("missing native buffer completion: %v", err)
	}
	verifyRead(t, in)
	verifyRead(t, in)
	if in.Overruns() != 0 || out.Underflows() != 0 {
		t.Fatal("queue overrun or underflow")
	}
	t.Log("AudioToolbox returned 1920 stereo frames at 48 kHz. Both tones and the native callback were verified.")
}
