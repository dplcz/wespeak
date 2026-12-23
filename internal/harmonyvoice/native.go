//go:build ohos && cgo && (linux || openharmony) && arm64

package harmonyvoice

/*
#cgo LDFLAGS: -lohaudio
#include "native.h"
*/
import "C"

import (
	"fmt"
	"unsafe"

	"ts3client/voice/audio"
)

// NewDeviceManager opens the system communication routes on demand.
// The frontend must resolve ohos.permission.MICROPHONE before opting in.
func NewDeviceManager(allowMic bool) (audio.DeviceManager, error) {
	return &manager{allowMic: allowMic, openDevice: openNative}, nil
}

type nativeDevice struct {
	ptr *C.WS_OHAudio
}

func openNative(capture bool) (deviceIO, error) {
	var ptr *C.WS_OHAudio
	if rc := C.ws_oh_open(C.bool(capture), &ptr); rc != 0 {
		return nil, fmt.Errorf("OHAudio: open stream: result %d", rc)
	}
	return nativeDevice{ptr: ptr}, nil
}

func (d nativeDevice) frame(pcm []byte) (bool, error) {
	// Only this synchronous call sees the Go buffer. Callback state and queues
	// are allocated by C and hold no Go pointers.
	rc := C.ws_oh_frame(d.ptr, (*C.uint8_t)(unsafe.Pointer(&pcm[0])), C.uint32_t(len(pcm)))
	if rc < 0 {
		return false, audio.ErrDeviceInvalidated
	}
	return rc > 0, nil
}

func (d nativeDevice) glitches() uint64 { return uint64(C.ws_oh_glitches(d.ptr)) }

func (d nativeDevice) close() error {
	if rc := C.ws_oh_close(d.ptr); rc != 0 {
		return fmt.Errorf("OHAudio: release stream: result %d", rc)
	}
	return nil
}
