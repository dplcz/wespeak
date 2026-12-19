//go:build darwin && !ios

package audio

import (
	"testing"
	"unsafe"
)

// No microphone request or audio device is required for this test.
func TestCoreAudioBindings(t *testing.T) {
	var b queueBuffer
	if unsafe.Sizeof(queueFormat{}) != 40 || unsafe.Offsetof(b.data) != 8 || unsafe.Offsetof(b.size) != 16 {
		t.Fatal("AudioToolbox ABI mismatch")
	}
	if err := loadAudioQueue(); err != nil {
		t.Fatal(err)
	}
	if media, err := audioMediaType(); err != nil || media == 0 {
		t.Fatalf("AVMediaTypeAudio: %v, %v", media, err)
	}
	q := &macQueue{semaphore: aq.createSemaphore(0)}
	if q.semaphore == 0 {
		t.Fatal("dispatch_semaphore_create failed")
	}
	defer q.dispose()
	q.wake()
	if err := q.wait(); err != nil {
		t.Fatal(err)
	}
}
