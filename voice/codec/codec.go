package codec

import (
	"errors"
	"fmt"
	"time"

	"ts3client/protocol"
)

const (
	// SampleRate is the standard Opus audio sampling rate used by TeamSpeak 3 (48 kHz, ts3protocol.md §4.6).
	SampleRate = 48000
	// FrameDuration is the standard 20 ms voice frame duration used by TeamSpeak 3.
	FrameDuration = 20 * time.Millisecond
	// FrameSamplesPerChannel is 20 ms @ 48 kHz = 960 samples per channel.
	FrameSamplesPerChannel = 960

	// DefaultQuality matches TS3's standard channel quality level (6 / 10).
	DefaultQuality uint8 = 6
	// DefaultComplexity selects high-quality SILK/Hybrid modeling while remaining fast in pure Go.
	DefaultComplexity = 8
	// DefaultPacketLossPercent enables In-Band LBRR FEC on OpusVoice without triggering Opus's
	// bandwidth downgrade (libopus decide_fec only downgrades bandwidth when packetLoss > 5).
	DefaultPacketLossPercent = 3
)

var (
	// ErrUnsupportedCodec is returned for non-Opus legacy TS3 codecs (Speex, CELT).
	ErrUnsupportedCodec = errors.New("voice/codec: unsupported codec (only OpusVoice and OpusMusic are supported)")
)

// Encoder encodes 48 kHz interleaved PCM frames into Opus packets.
// Implementations retain stream history and are NOT safe for concurrent use.
type Encoder interface {
	Codec() protocol.Codec
	SampleRate() int
	Channels() int
	FrameSize() int
	Bitrate() int
	Quality() uint8
	SetQuality(quality uint8) error
	EncodeFloat32(pcm []float32, dst []byte) (int, error)
	EncodeInt16(pcm []int16, dst []byte) (int, error)
	Reset()
	Close() error
}

// Decoder decodes Opus packets into 48 kHz interleaved PCM frames, supporting PLC and In-Band FEC.
// Implementations retain stream history and are NOT safe for concurrent use.
type Decoder interface {
	Codec() protocol.Codec
	SampleRate() int
	Channels() int
	// DecodeFloat32 decodes packet into dst and returns samples decoded per channel.
	// Passing nil or empty packet invokes packet-loss concealment (PLC) for len(dst)/Channels() samples.
	DecodeFloat32(packet []byte, dst []float32) (int, error)
	// DecodeInt16 decodes packet into int16 dst and returns samples decoded per channel.
	DecodeInt16(packet []byte, dst []int16) (int, error)
	// DecodePLC generates packet-loss concealment audio into dst (typically 960 * Channels samples = 20 ms).
	DecodePLC(dst []float32) (int, error)
	// DecodeFEC recovers a missing packet from nextPacket's in-band LBRR redundancy (falling back to PLC if absent).
	DecodeFEC(nextPacket []byte, dst []float32) (int, error)
	Reset()
	Close() error
}

// EncoderOptions configures an Opus encoder instance.
type EncoderOptions struct {
	Quality           uint8
	QualitySet        bool // When false and Quality == 0, DefaultQuality (6) is applied
	Complexity        int  // 0..10 (<= 0 defaults to DefaultComplexity = 5)
	EnableFEC         *bool
	PacketLossPercent int // 0..100 (<= 0 defaults to DefaultPacketLossPercent = 10 when FEC enabled)
}

// IsOpusCodec reports whether c is one of the supported TS3 Opus codecs.
func IsOpusCodec(c protocol.Codec) bool {
	return c == protocol.CodecOpusVoice || c == protocol.CodecOpusMusic
}

// ChannelsForCodec returns the PCM channel count (1 for OpusVoice, 2 for OpusMusic).
func ChannelsForCodec(c protocol.Codec) (int, error) {
	switch c {
	case protocol.CodecOpusVoice:
		return 1, nil
	case protocol.CodecOpusMusic:
		return 2, nil
	default:
		return 0, fmt.Errorf("%w: %s", ErrUnsupportedCodec, c)
	}
}
