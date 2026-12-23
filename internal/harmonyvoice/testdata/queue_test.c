// Run without an OHOS SDK: cc -std=c11 -Wall -Wextra -Werror queue_test.c -o queue_test
#include "../queue.h"

#include <assert.h>
#include <stdio.h>

static void capture(void) {
    WS_PCMQueue q;
    ws_queue_init(&q, true);
    uint8_t src[1920], frame[1920];
    for (uint32_t i = 0; i < sizeof(src); ++i) src[i] = (uint8_t)i;

    // Force both a physical wrap and a counter rollover within the first read.
    atomic_store(&q.head, UINT32_MAX - 959);
    atomic_store(&q.tail, UINT32_MAX - 959);
    for (int i = 0; i < 100; ++i) {
        ws_queue_push(&q, src, 480, true);
        ws_queue_push(&q, src + 480, 960, true);
        assert(!ws_queue_pull(&q, frame, sizeof(frame), true));
        ws_queue_push(&q, src + 1440, 480, true);
        assert(ws_queue_pull(&q, frame, sizeof(frame), true));
        assert(memcmp(src, frame, sizeof(frame)) == 0);
    }
    assert(atomic_load(&q.glitches) == 0);
    for (int i = 0; i < 5; ++i) ws_queue_push(&q, src, sizeof(src), true);
    assert(atomic_load(&q.glitches) == (5 * sizeof(src) - q.capacity) / 2);
    for (int i = 0; i < 4; ++i) {
        assert(ws_queue_pull(&q, frame, sizeof(frame), true));
        assert(memcmp(src, frame, sizeof(frame)) == 0);
    }
}

static void playback(void) {
    WS_PCMQueue q;
    ws_queue_init(&q, false);
    uint8_t frame[3840], dst[5760], silence[5760] = {0};
    memset(dst, 0xff, sizeof(dst));
    assert(ws_queue_pull(&q, dst, sizeof(dst), false));
    assert(memcmp(dst, silence, sizeof(dst)) == 0);
    assert(atomic_load(&q.glitches) == 0);

    // Five full engine writes only fit four. A 30 ms callback joins two writes.
    for (int i = 1; i <= 5; ++i) {
        memset(frame, i, sizeof(frame));
        ws_queue_push(&q, frame, sizeof(frame), false);
    }
    for (uint32_t i = 0; i < 3; ++i) {
        assert(ws_queue_pull(&q, dst, sizeof(dst), false));
        for (uint32_t j = 0; j < sizeof(dst); ++j) {
            uint32_t block = (i * (uint32_t)sizeof(dst) + j) / (uint32_t)sizeof(frame);
            assert(dst[j] == (block < 4 ? block + 1 : 0));
        }
    }
    assert(atomic_load(&q.glitches) == 1);
}

int main(void) {
    capture();
    playback();
    puts("OHAudio PCM queue passed");
    return 0;
}
