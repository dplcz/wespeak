#ifndef WESPEAK_OHAUDIO_NATIVE_H
#define WESPEAK_OHAUDIO_NATIVE_H

#include <stdbool.h>
#include <stdint.h>

typedef struct WS_OHAudio WS_OHAudio;
int ws_oh_open(bool capture, WS_OHAudio **out);
int ws_oh_frame(WS_OHAudio *s, uint8_t *pcm, uint32_t bytes);
uint64_t ws_oh_glitches(WS_OHAudio *s);
int ws_oh_close(WS_OHAudio *s);

#endif
