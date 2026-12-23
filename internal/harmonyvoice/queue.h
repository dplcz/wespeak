#ifndef WESPEAK_OHAUDIO_QUEUE_H
#define WESPEAK_OHAUDIO_QUEUE_H

#include <stdbool.h>
#include <stdatomic.h>
#include <stdint.h>
#include <string.h>

// SPSC PCM16 queue. The real-time callback is the only producer on capture
// and the only consumer on playback. No allocation, blocking or Go calls.
// 4096 frames (~85 ms at 48 kHz). The byte capacity is a power of two in
// either direction so wrapping uint32_t cursors preserve the array offsets.
typedef struct {
    uint8_t data[4096 * 2 * sizeof(int16_t)];
    uint32_t capacity;
    _Atomic uint32_t head;
    _Atomic uint32_t tail;
    _Atomic uint64_t glitches;
    bool rendering; // playback consumer only
} WS_PCMQueue;

static inline void ws_queue_init(WS_PCMQueue *q, bool capture) {
    q->capacity = capture ? sizeof(q->data) / 2 : sizeof(q->data);
    atomic_init(&q->head, 0);
    atomic_init(&q->tail, 0);
    atomic_init(&q->glitches, 0);
    q->rendering = false;
}

// Capture drops excess samples. Playback drops a whole late frame rather
// than splitting it when the device isn't keeping up.
static inline void ws_queue_push(WS_PCMQueue *q, const uint8_t *src, uint32_t n, bool capture) {
    uint32_t tail = atomic_load_explicit(&q->tail, memory_order_relaxed);
    uint32_t head = atomic_load_explicit(&q->head, memory_order_acquire);
    uint32_t free_bytes = q->capacity - (tail - head);
    if (n > free_bytes) {
        if (!capture) return;
        atomic_fetch_add_explicit(&q->glitches, (n - free_bytes) / sizeof(int16_t), memory_order_relaxed);
        n = free_bytes;
    }
    uint32_t off = tail & (q->capacity - 1);
    uint32_t first = q->capacity - off;
    if (first > n) first = n;
    memcpy(q->data + off, src, first);
    memcpy(q->data, src + first, n - first);
    atomic_store_explicit(&q->tail, tail + n, memory_order_release);
}

// A capture read succeeds only when an entire engine frame is ready.
// Playback callbacks must always fill all bytes, even before the first write.
static inline bool ws_queue_pull(WS_PCMQueue *q, uint8_t *dst, uint32_t n, bool capture) {
    uint32_t head = atomic_load_explicit(&q->head, memory_order_relaxed);
    uint32_t tail = atomic_load_explicit(&q->tail, memory_order_acquire);
    uint32_t avail = tail - head;
    if (n > avail) {
        if (capture) return false;
        memset(dst + avail, 0, n - avail);
        if (q->rendering || avail != 0)
            atomic_fetch_add_explicit(&q->glitches, 1, memory_order_relaxed);
        n = avail;
    }
    if (!capture && n != 0) q->rendering = true;
    uint32_t off = head & (q->capacity - 1);
    uint32_t first = q->capacity - off;
    if (first > n) first = n;
    memcpy(dst, q->data + off, first);
    memcpy(dst + first, q->data, n - first);
    atomic_store_explicit(&q->head, head + n, memory_order_release);
    return true;
}

#endif
