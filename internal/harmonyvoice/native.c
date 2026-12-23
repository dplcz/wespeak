//go:build ohos && cgo && (linux || openharmony) && arm64

#include "native.h"
#include "queue.h"

#include <ohaudio/native_audiocapturer.h>
#include <ohaudio/native_audiorenderer.h>
#include <ohaudio/native_audiostreambuilder.h>
#include <stdlib.h>

struct WS_OHAudio {
    OH_AudioCapturer *mic;
    OH_AudioRenderer *speaker;
    WS_PCMQueue queue;
    _Atomic bool lost;
};

static int32_t on_capture(OH_AudioCapturer *mic, void *user, void *data, int32_t bytes) {
    (void)mic;
    WS_OHAudio *s = user;
    if (!data || bytes <= 0 || bytes % 2 != 0) {
        atomic_store(&s->lost, true);
    } else if (!atomic_load(&s->lost)) {
        ws_queue_push(&s->queue, data, (uint32_t)bytes, true);
    }
    return 0;
}

static int32_t on_playback(OH_AudioRenderer *speaker, void *user, void *data, int32_t bytes) {
    (void)speaker;
    WS_OHAudio *s = user;
    if (!data || bytes <= 0 || bytes % 4 != 0) atomic_store(&s->lost, true);
    if (data && bytes > 0) {
        if (atomic_load(&s->lost)) memset(data, 0, (size_t)bytes);
        else ws_queue_pull(&s->queue, data, (uint32_t)bytes, false);
    }
    return 0;
}

static int32_t on_capture_error(OH_AudioCapturer *mic, void *user, OH_AudioStream_Result error) {
    (void)mic; (void)error;
    atomic_store(&((WS_OHAudio *)user)->lost, true);
    return 0;
}

static int32_t on_playback_error(OH_AudioRenderer *speaker, void *user, OH_AudioStream_Result error) {
    (void)speaker; (void)error;
    atomic_store(&((WS_OHAudio *)user)->lost, true);
    return 0;
}

// Report interruptions to the engine's device recovery loop. OHAudio
// stream controls must not run inside the real-time callbacks.
static int32_t on_capture_interrupt(OH_AudioCapturer *mic, void *user,
                                  OH_AudioInterrupt_ForceType type, OH_AudioInterrupt_Hint hint) {
    (void)mic; (void)type;
    if (hint == AUDIOSTREAM_INTERRUPT_HINT_PAUSE || hint == AUDIOSTREAM_INTERRUPT_HINT_STOP)
        atomic_store(&((WS_OHAudio *)user)->lost, true);
    return 0;
}

static int32_t on_playback_interrupt(OH_AudioRenderer *speaker, void *user,
                                   OH_AudioInterrupt_ForceType type, OH_AudioInterrupt_Hint hint) {
    (void)speaker; (void)type;
    if (hint == AUDIOSTREAM_INTERRUPT_HINT_PAUSE || hint == AUDIOSTREAM_INTERRUPT_HINT_STOP)
        atomic_store(&((WS_OHAudio *)user)->lost, true);
    return 0;
}

int ws_oh_close(WS_OHAudio *s) {
    atomic_store(&s->lost, true);
    OH_AudioStream_Result rc = AUDIOSTREAM_SUCCESS;
    if (s->mic) {
        OH_AudioCapturer_Stop(s->mic);
        rc = OH_AudioCapturer_Release(s->mic);
    } else if (s->speaker) {
        OH_AudioRenderer_Stop(s->speaker);
        rc = OH_AudioRenderer_Release(s->speaker);
    }
    // On a release failure the native service may still own the callback context.
    if (rc == AUDIOSTREAM_SUCCESS) free(s);
    return rc;
}

int ws_oh_open(bool capture, WS_OHAudio **out) {
    WS_OHAudio *s = calloc(1, sizeof(*s));
    if (!s) return AUDIOSTREAM_ERROR_SYSTEM;
    ws_queue_init(&s->queue, capture);
    atomic_init(&s->lost, false);
    OH_AudioStreamBuilder *builder = NULL;
    OH_AudioStream_Result rc = OH_AudioStreamBuilder_Create(&builder,
        capture ? AUDIOSTREAM_TYPE_CAPTURER : AUDIOSTREAM_TYPE_RENDERER);
    if (rc != AUDIOSTREAM_SUCCESS) {
        free(s);
        return rc;
    }

#define CHECK(call) do { rc = (call); if (rc != AUDIOSTREAM_SUCCESS) goto finish; } while (0)
    CHECK(OH_AudioStreamBuilder_SetSamplingRate(builder, 48000));
    CHECK(OH_AudioStreamBuilder_SetChannelCount(builder, capture ? 1 : 2));
    CHECK(OH_AudioStreamBuilder_SetSampleFormat(builder, AUDIOSTREAM_SAMPLE_S16LE));
    CHECK(OH_AudioStreamBuilder_SetEncodingType(builder, AUDIOSTREAM_ENCODING_TYPE_RAW));
    if (capture) {
        OH_AudioCapturer_Callbacks callbacks = {
            .OH_AudioCapturer_OnReadData = on_capture,
            .OH_AudioCapturer_OnInterruptEvent = on_capture_interrupt,
            .OH_AudioCapturer_OnError = on_capture_error,
        };
        CHECK(OH_AudioStreamBuilder_SetCapturerInfo(builder, AUDIOSTREAM_SOURCE_TYPE_VOICE_COMMUNICATION));
        CHECK(OH_AudioStreamBuilder_SetCapturerCallback(builder, callbacks, s));
        CHECK(OH_AudioStreamBuilder_GenerateCapturer(builder, &s->mic));
    } else {
        OH_AudioRenderer_Callbacks callbacks = {
            .OH_AudioRenderer_OnWriteData = on_playback,
            .OH_AudioRenderer_OnInterruptEvent = on_playback_interrupt,
            .OH_AudioRenderer_OnError = on_playback_error,
        };
        CHECK(OH_AudioStreamBuilder_SetRendererInfo(builder, AUDIOSTREAM_USAGE_VOICE_COMMUNICATION));
        CHECK(OH_AudioStreamBuilder_SetRendererCallback(builder, callbacks, s));
        CHECK(OH_AudioStreamBuilder_GenerateRenderer(builder, &s->speaker));
    }
#undef CHECK

finish:
    OH_AudioStreamBuilder_Destroy(builder);
    if (rc == AUDIOSTREAM_SUCCESS)
        rc = capture ? OH_AudioCapturer_Start(s->mic) : OH_AudioRenderer_Start(s->speaker);
    if (rc != AUDIOSTREAM_SUCCESS) {
        ws_oh_close(s);
        return rc;
    }
    *out = s;
    return AUDIOSTREAM_SUCCESS;
}

int ws_oh_frame(WS_OHAudio *s, uint8_t *pcm, uint32_t bytes) {
    if (atomic_load(&s->lost)) return -1;
    if (s->mic) return ws_queue_pull(&s->queue, pcm, bytes, true);
    ws_queue_push(&s->queue, pcm, bytes, false);
    return 1;
}

uint64_t ws_oh_glitches(WS_OHAudio *s) {
    return atomic_load_explicit(&s->queue.glitches, memory_order_relaxed);
}
