//go:build darwin && !ios

package audio

import (
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Load AVFoundation only for capture. Enumerating endpoints and playing
// notification sounds must never cause a microphone prompt.
var audioMediaType = sync.OnceValues(func() (objc.ID, error) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/AVFoundation.framework/AVFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return 0, fmt.Errorf("voice/audio: AVFoundation: %w", err)
	}
	addr, err := purego.Dlsym(lib, "AVMediaTypeAudio")
	if err != nil {
		return 0, fmt.Errorf("voice/audio: AVMediaTypeAudio: %w", err)
	}
	// The exported symbol points to an NSString *.
	return **(**objc.ID)(unsafe.Pointer(&addr)), nil
})

func authorizeMicrophone() error {
	media, err := audioMediaType()
	if err != nil {
		return err
	}
	granted := make(chan bool, 1)
	if err := requestMicrophone(media, granted); err != nil {
		return err
	}
	select {
	case ok := <-granted:
		if !ok {
			return fmt.Errorf("%w: allow access in System Settings > Privacy & Security > Microphone", ErrMicrophonePermission)
		}
		return nil
	case <-time.After(time.Minute):
		return fmt.Errorf("%w: authorization timed out", ErrMicrophonePermission)
	}
}

func requestMicrophone(media objc.ID, result chan<- bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	sel := objc.RegisterName
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))

	// TCC terminates a bundled application that requests capture without
	// explaining its use. A standalone CLI runs under its terminal's identity.
	str := func(s string) objc.ID {
		return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
	}
	bundle := objc.ID(objc.GetClass("NSBundle")).Send(sel("mainBundle"))
	if objc.Send[bool](bundle.Send(sel("bundlePath")), sel("hasSuffix:"), str(".app")) {
		description := bundle.Send(sel("objectForInfoDictionaryKey:"), str("NSMicrophoneUsageDescription"))
		if description == 0 || description.Send(sel("length")) == 0 {
			return fmt.Errorf("%w: missing NSMicrophoneUsageDescription in Info.plist", ErrMicrophonePermission)
		}
	}

	device := objc.ID(objc.GetClass("AVCaptureDevice"))
	if device == 0 || media == 0 {
		return fmt.Errorf("voice/audio: AVCaptureDevice unavailable")
	}
	switch objc.Send[int](device, sel("authorizationStatusForMediaType:"), media) {
	case 0: // AVAuthorizationStatusNotDetermined
		completion := objc.NewBlock(func(_ objc.Block, ok bool) { result <- ok })
		defer completion.Release() // AVFoundation copies the block for asynchronous delivery.
		device.Send(sel("requestAccessForMediaType:completionHandler:"), media, completion)
	case 3: // AVAuthorizationStatusAuthorized
		result <- true
	default: // restricted or denied
		result <- false
	}
	return nil
}
