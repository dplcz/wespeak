//go:build openharmony && ohos && arm64 && cgo

// The ArkUI addon owns its request buffer and frees each returned C string.
package main

/*
#include <stdint.h>
*/
import "C"

import (
	"ts3client/internal/harmony"
	"ts3client/internal/harmonyvoice"
)

var app = harmony.New(harmonyvoice.NewDeviceManager)

//export WeSpeakEpoch
func WeSpeakEpoch() C.uint64_t {
	return C.uint64_t(app.Epoch())
}

//export WeSpeakCall
func WeSpeakCall(data *C.char, length C.int, epoch C.uint64_t) *C.char {
	if data == nil || length <= 0 || length > 64<<10 {
		return nil
	}
	return C.CString(app.CallAt(C.GoStringN(data, length), uint64(epoch)))
}

//export WeSpeakStop
func WeSpeakStop() {
	app.Call(`{"op":"stop"}`)
}

func main() {}
