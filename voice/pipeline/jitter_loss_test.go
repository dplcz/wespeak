package pipeline

import (
	"testing"
	"time"

	"ts3client/protocol"
)

func TestJitterBufferEndOfBurstWithoutEOSDoesNotInflatePacketLoss(t *testing.T) {
	jb := NewJitterBuffer(JitterConfig{
		MinDepth:     1,
		InitialDepth: 2,
		MaxDepth:     3,
		MaxPLCFrames: 5,
	})

	now := time.Now()
	const burstLen = 80
	for i := 0; i < burstLen; i++ {
		jb.Push(JitterPacket{
			VoiceID:    uint16(100 + i),
			Codec:      protocol.CodecOpusVoice,
			Data:       []byte{0xfc, 0xff, 0xfe},
			ReceivedAt: now,
		})
		_ = jb.Pop()
	}

	// Drain remaining buffered packets plus end-of-speech tail (no EOS packet sent).
	sawSilence := false
	for i := 0; i < 20; i++ {
		res := jb.Pop()
		if res.Kind == PopSilence {
			sawSilence = true
			break
		}
	}
	if !sawSilence {
		t.Fatal("expected jitter buffer to return to PopSilence after speech burst ends")
	}

	st := jb.Stats()
	if st.PacketsPlayed != burstLen {
		t.Fatalf("PacketsPlayed = %d, want %d", st.PacketsPlayed, burstLen)
	}
	if st.PacketsLost != 0 {
		t.Fatalf("PacketsLost = %d, want 0 (end-of-speech fadeout must not count as network loss)", st.PacketsLost)
	}
}
