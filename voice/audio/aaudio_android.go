//go:build android && cgo

package audio

/*
#cgo LDFLAGS: -laaudio -ldl

#include <aaudio/AAudio.h>
#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>

// API 28+ builder setters are loaded dynamically so minSdk 26 builds cleanly
// and degrades gracefully on Android 8.0/8.1 (API 26-27) devices.
#define WS_AAUDIO_USAGE_VOICE_COMMUNICATION        2
#define WS_AAUDIO_CONTENT_TYPE_SPEECH              1
#define WS_AAUDIO_INPUT_PRESET_VOICE_COMMUNICATION 7

typedef void (*ws_builder_set_i32_fn)(AAudioStreamBuilder*, int32_t);

static pthread_once_t ws_aaudio_once = PTHREAD_ONCE_INIT;
static ws_builder_set_i32_fn ws_set_usage = NULL;
static ws_builder_set_i32_fn ws_set_content_type = NULL;
static ws_builder_set_i32_fn ws_set_input_preset = NULL;

static void ws_load_aaudio_extras(void) {
    void *lib = dlopen("libaaudio.so", RTLD_LAZY | RTLD_LOCAL);
    if (!lib) {
        return;
    }
    ws_set_usage = (ws_builder_set_i32_fn)dlsym(lib, "AAudioStreamBuilder_setUsage");
    ws_set_content_type = (ws_builder_set_i32_fn)dlsym(lib, "AAudioStreamBuilder_setContentType");
    ws_set_input_preset = (ws_builder_set_i32_fn)dlsym(lib, "AAudioStreamBuilder_setInputPreset");
}

static int ws_aaudio_open(
    int is_capture,
    int32_t device_id,
    int32_t sample_rate,
    int32_t channels,
    int32_t is_float,
    int32_t low_latency,
    AAudioStream **out_stream,
    int32_t *out_rate,
    int32_t *out_channels,
    int32_t *out_is_float,
    int32_t *out_burst
) {
    pthread_once(&ws_aaudio_once, ws_load_aaudio_extras);

    AAudioStreamBuilder *builder = NULL;
    aaudio_result_t r = AAudio_createStreamBuilder(&builder);
    if (r != AAUDIO_OK || !builder) {
        return (int)r;
    }

    if (device_id > 0) {
        AAudioStreamBuilder_setDeviceId(builder, device_id);
    }
    AAudioStreamBuilder_setDirection(builder, is_capture ? AAUDIO_DIRECTION_INPUT : AAUDIO_DIRECTION_OUTPUT);
    AAudioStreamBuilder_setSampleRate(builder, sample_rate);
    AAudioStreamBuilder_setChannelCount(builder, channels);
    AAudioStreamBuilder_setFormat(builder, is_float ? AAUDIO_FORMAT_PCM_FLOAT : AAUDIO_FORMAT_PCM_I16);
    AAudioStreamBuilder_setSharingMode(builder, AAUDIO_SHARING_MODE_SHARED);
    AAudioStreamBuilder_setPerformanceMode(
        builder,
        low_latency ? AAUDIO_PERFORMANCE_MODE_LOW_LATENCY : AAUDIO_PERFORMANCE_MODE_NONE
    );

    if (is_capture) {
        if (ws_set_input_preset) {
            ws_set_input_preset(builder, WS_AAUDIO_INPUT_PRESET_VOICE_COMMUNICATION);
        }
    } else {
        if (ws_set_usage) {
            ws_set_usage(builder, WS_AAUDIO_USAGE_VOICE_COMMUNICATION);
        }
        if (ws_set_content_type) {
            ws_set_content_type(builder, WS_AAUDIO_CONTENT_TYPE_SPEECH);
        }
    }

    AAudioStream *stream = NULL;
    r = AAudioStreamBuilder_openStream(builder, &stream);
    AAudioStreamBuilder_delete(builder);
    if (r != AAUDIO_OK || !stream) {
        return (int)r;
    }

    aaudio_format_t actual_fmt = AAudioStream_getFormat(stream);
    if (actual_fmt != AAUDIO_FORMAT_PCM_FLOAT && actual_fmt != AAUDIO_FORMAT_PCM_I16) {
        AAudioStream_close(stream);
        return (int)AAUDIO_ERROR_INVALID_FORMAT;
    }

    int32_t burst = AAudioStream_getFramesPerBurst(stream);
    int32_t cap = AAudioStream_getBufferCapacityInFrames(stream);
    if (burst > 0 && cap > 0) {
        int32_t target = burst * 2;
        if (target > cap) {
            target = cap;
        }
        AAudioStream_setBufferSizeInFrames(stream, target);
    }

    r = AAudioStream_requestStart(stream);
    if (r != AAUDIO_OK) {
        AAudioStream_close(stream);
        return (int)r;
    }

    *out_stream = stream;
    *out_rate = AAudioStream_getSampleRate(stream);
    *out_channels = AAudioStream_getChannelCount(stream);
    *out_is_float = (actual_fmt == AAUDIO_FORMAT_PCM_FLOAT) ? 1 : 0;
    *out_burst = burst;
    return (int)AAUDIO_OK;
}

static int ws_aaudio_status(aaudio_result_t r) {
    if (r == AAUDIO_ERROR_TIMEOUT) {
        return 1;
    }
    if (r == AAUDIO_ERROR_DISCONNECTED) {
        return 2;
    }
    if (r < 0) {
        return 3;
    }
    return 0;
}

static int ws_aaudio_read(AAudioStream *stream, void *buf, int32_t frames, int64_t timeout_ns, int32_t *out_frames, int32_t *out_rc) {
    aaudio_result_t r = AAudioStream_read(stream, buf, frames, timeout_ns);
    *out_rc = (int32_t)r;
    if (r >= 0) {
        *out_frames = (int32_t)r;
        return 0;
    }
    *out_frames = 0;
    return ws_aaudio_status(r);
}

static int ws_aaudio_write(AAudioStream *stream, const void *buf, int32_t frames, int64_t timeout_ns, int32_t *out_frames, int32_t *out_rc) {
    aaudio_result_t r = AAudioStream_write(stream, buf, frames, timeout_ns);
    *out_rc = (int32_t)r;
    if (r >= 0) {
        *out_frames = (int32_t)r;
        return 0;
    }
    *out_frames = 0;
    return ws_aaudio_status(r);
}

static void ws_aaudio_close(AAudioStream *stream) {
    if (!stream) {
        return;
    }
    AAudioStream_requestStop(stream);
    AAudioStream_close(stream);
}

static const char *ws_aaudio_result_text(int32_t r) {
    return AAudio_convertResultToText((aaudio_result_t)r);
}
*/
import "C"

import (
	"fmt"
	"sync/atomic"
	"time"
	"unsafe"
)

const aaudioIOTimeout = 100 * time.Millisecond

// aaudioDriver implements queueDriver using blocking AAudioStream_read/write on
// queueStream's dedicated worker goroutine. wake() only sets an atomic stop flag so
// AAudioStream_requestStop and AAudioStream_close run exclusively from dispose() on
// the worker goroutine after any blocking read/write exits (<= 100 ms), avoiding
// concurrent requestStop/read/write hazards on Android API 26-27.
type aaudioDriver struct {
	stream       *C.AAudioStream
	kind         DeviceKind
	conv         *aaudioConverter
	hwChunk      int
	lastInFrames int
	closed       atomic.Bool
}

func openAAudioStream(cfg StreamConfig, dev DeviceInfo, kind DeviceKind) (*queueStream, error) {
	isCapture := C.int(0)
	if kind == DeviceKindCapture {
		isCapture = 1
	}
	devID := C.int32_t(parseAAudioDeviceID(dev.ID))

	var (
		stream     *C.AAudioStream
		actualRate C.int32_t
		actualCh   C.int32_t
		actualFlt  C.int32_t
		burst      C.int32_t
		lastRC     C.int
	)

	attempts := aaudioOpenAttempts(kind, cfg.Channels)
	for _, a := range attempts {
		isFloat := C.int32_t(0)
		if a.format == SampleFormatFloat32 {
			isFloat = 1
		}
		lowLat := C.int32_t(0)
		if a.lowLat {
			lowLat = 1
		}
		rc := C.ws_aaudio_open(
			isCapture,
			devID,
			C.int32_t(cfg.SampleRate),
			C.int32_t(a.channels),
			isFloat,
			lowLat,
			&stream,
			&actualRate,
			&actualCh,
			&actualFlt,
			&burst,
		)
		if rc == C.AAUDIO_OK && stream != nil {
			lastRC = C.AAUDIO_OK
			break
		}
		lastRC = rc
	}
	if stream == nil {
		return nil, fmt.Errorf("voice/audio: AAudio open %s failed: %s (%d)",
			kind, C.GoString(C.ws_aaudio_result_text(C.int32_t(lastRC))), int(lastRC))
	}

	hwFmt := SampleFormatInt16
	if actualFlt != 0 {
		hwFmt = SampleFormatFloat32
	}
	hwRate := int(actualRate)
	hwCh := int(actualCh)
	hwChunk := aaudioChunkFrames(hwRate, int(burst))

	conv, err := newAAudioConverter(kind, cfg.SampleRate, cfg.Channels, cfg.FrameSize, hwRate, hwCh, hwFmt, hwChunk)
	if err != nil {
		C.ws_aaudio_close(stream)
		return nil, err
	}

	d := &aaudioDriver{
		stream:  stream,
		kind:    kind,
		conv:    conv,
		hwChunk: hwChunk,
	}
	return startQueue(cfg, dev, d), nil
}

func (d *aaudioDriver) wait() error {
	if d.closed.Load() {
		return ErrStreamClosed
	}
	if d.kind != DeviceKindCapture {
		return nil
	}

	buf := d.conv.captureBuffer()
	if len(buf) == 0 {
		return fmt.Errorf("voice/audio: empty capture buffer")
	}
	var (
		outFrames C.int32_t
		outRC     C.int32_t
	)
	status := int(C.ws_aaudio_read(
		d.stream,
		unsafe.Pointer(&buf[0]),
		C.int32_t(d.hwChunk),
		C.int64_t(aaudioIOTimeout),
		&outFrames,
		&outRC,
	))
	if d.closed.Load() {
		return ErrStreamClosed
	}
	n, err := aaudioMapResult("AAudioStream_read", status, int(outFrames), C.GoString(C.ws_aaudio_result_text(outRC)))
	if err != nil {
		return err
	}
	d.lastInFrames = n
	return nil
}

func (d *aaudioDriver) recycle(s *queueStream) error {
	if d.closed.Load() {
		return ErrStreamClosed
	}
	if d.kind == DeviceKindCapture {
		if d.lastInFrames <= 0 {
			return nil
		}
		samples := d.conv.convertCapture(d.lastInFrames)
		d.lastInFrames = 0
		if len(samples) > 0 {
			s.capture(samples)
		}
		return nil
	}

	raw, frames := d.conv.preparePlayback(s.playback)
	if len(raw) == 0 || frames <= 0 {
		return nil
	}
	var (
		outFrames C.int32_t
		outRC     C.int32_t
	)
	status := int(C.ws_aaudio_write(
		d.stream,
		unsafe.Pointer(&raw[0]),
		C.int32_t(frames),
		C.int64_t(aaudioIOTimeout),
		&outFrames,
		&outRC,
	))
	if d.closed.Load() {
		return ErrStreamClosed
	}
	n, err := aaudioMapResult("AAudioStream_write", status, int(outFrames), C.GoString(C.ws_aaudio_result_text(outRC)))
	if err != nil {
		return err
	}
	d.conv.commitPlayback(n)
	return nil
}

func (d *aaudioDriver) wake() {
	d.closed.Store(true)
}

func (d *aaudioDriver) dispose() error {
	if d.stream != nil {
		C.ws_aaudio_close(d.stream)
		d.stream = nil
	}
	return nil
}
