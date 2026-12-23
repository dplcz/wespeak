//go:build linux && !android && !ohos && (amd64 || arm64)

package audio

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

// libpulse's asynchronous client API works with both PulseAudio and the
// PipeWire Pulse server. Only load it on audio use, keeping CLI builds and
// non-voice operation independent of the host's audio setup.
var pa struct {
	mainloopNew                    func() uintptr
	mainloopAPI                    func(uintptr) uintptr
	mainloopPrepare                func(uintptr, int32) int32
	mainloopPoll, mainloopDispatch func(uintptr) int32
	mainloopWakeup, mainloopFree   func(uintptr)

	contextNew                      func(uintptr, string) uintptr
	contextConnect                  func(uintptr, uintptr, uint32, uintptr) int32
	contextState, contextErrno      func(uintptr) int32
	strerror                        func(int32) string
	contextDisconnect, contextUnref func(uintptr)
	serverInfo, sources, sinks      func(uintptr, uintptr, uintptr) uintptr
	opState                         func(uintptr) int32
	opUnref                         func(uintptr)
	serverCallback, deviceCallback  uintptr

	streamNew                     func(uintptr, string, *pulseSampleSpec, uintptr) uintptr
	connectRecord                 func(uintptr, string, *pulseBufferAttr, uint32) int32
	connectPlayback               func(uintptr, string, *pulseBufferAttr, uint32, uintptr, uintptr) int32
	streamState, streamDisconnect func(uintptr) int32
	streamUnref                   func(uintptr)
	peek                          func(uintptr, **float32, *uintptr) int32
	drop                          func(uintptr) int32
	writable                      func(uintptr) uintptr
	write                         func(uintptr, *float32, uintptr, uintptr, int64, int32) int32
}

// C ABI from pulse/sample.h, def.h and introspect.h.
type pulseSampleSpec struct {
	format, rate uint32
	channels     uint8
	_            [3]byte
}

type pulseBufferAttr struct {
	maxLength, targetLength, prebuf, minreq, fragSize uint32
}

type pulseServerInfo struct {
	user, host, version, name *byte
	spec                      pulseSampleSpec
	sink, source              *byte
}

type pulseDeviceInfo struct {
	name        *byte
	index       uint32
	description *byte
	// Read the following fields only on a pa_source_info. A pa_channel_map
	// and pa_cvolume each start with a channel count padded to 4 bytes.
	spec          pulseSampleSpec
	channelMap    [1 + 32]uint32
	ownerModule   uint32
	volume        [1 + 32]uint32
	mute          int32
	monitorOfSink uint32
}

var loadPulse = sync.OnceValue(func() error {
	lib, err := purego.Dlopen("libpulse.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return fmt.Errorf("voice/audio: loading libpulse.so.0: %w", err)
	}
	for symbol, target := range map[string]any{
		"pa_mainloop_new":                 &pa.mainloopNew,
		"pa_mainloop_get_api":             &pa.mainloopAPI,
		"pa_mainloop_prepare":             &pa.mainloopPrepare,
		"pa_mainloop_poll":                &pa.mainloopPoll,
		"pa_mainloop_dispatch":            &pa.mainloopDispatch,
		"pa_mainloop_wakeup":              &pa.mainloopWakeup,
		"pa_mainloop_free":                &pa.mainloopFree,
		"pa_context_new":                  &pa.contextNew,
		"pa_context_connect":              &pa.contextConnect,
		"pa_context_get_state":            &pa.contextState,
		"pa_context_errno":                &pa.contextErrno,
		"pa_strerror":                     &pa.strerror,
		"pa_context_disconnect":           &pa.contextDisconnect,
		"pa_context_unref":                &pa.contextUnref,
		"pa_context_get_server_info":      &pa.serverInfo,
		"pa_context_get_source_info_list": &pa.sources,
		"pa_context_get_sink_info_list":   &pa.sinks,
		"pa_operation_get_state":          &pa.opState,
		"pa_operation_unref":              &pa.opUnref,
		"pa_stream_new":                   &pa.streamNew,
		"pa_stream_connect_record":        &pa.connectRecord,
		"pa_stream_connect_playback":      &pa.connectPlayback,
		"pa_stream_get_state":             &pa.streamState,
		"pa_stream_disconnect":            &pa.streamDisconnect,
		"pa_stream_unref":                 &pa.streamUnref,
		"pa_stream_peek":                  &pa.peek,
		"pa_stream_drop":                  &pa.drop,
		"pa_stream_writable_size":         &pa.writable,
		"pa_stream_write":                 &pa.write,
	} {
		addr, err := purego.Dlsym(lib, symbol)
		if err != nil {
			purego.Dlclose(lib)
			return fmt.Errorf("voice/audio: binding %s: %w", symbol, err)
		}
		purego.RegisterFunc(target, addr)
	}
	// purego callback slots are permanent, so allocate only two per process.
	pa.serverCallback = purego.NewCallback(pulseServerCallback)
	pa.deviceCallback = purego.NewCallback(pulseDeviceCallback)
	return nil
})
