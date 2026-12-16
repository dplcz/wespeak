package codec

import (
	"fmt"

	"github.com/thesyncim/gopus"

	"ts3client/protocol"
)

// QualityProfile defines the target Opus bitrate and maximum audio bandwidth for a TS3 channel quality (0..10).
type QualityProfile struct {
	Quality      uint8
	Bitrate      int
	MaxBandwidth gopus.Bandwidth
}

var opusVoiceProfiles = [11]QualityProfile{
	{Quality: 0, Bitrate: 8000, MaxBandwidth: gopus.BandwidthNarrowband},
	{Quality: 1, Bitrate: 12000, MaxBandwidth: gopus.BandwidthMediumband},
	{Quality: 2, Bitrate: 16000, MaxBandwidth: gopus.BandwidthWideband},
	{Quality: 3, Bitrate: 22000, MaxBandwidth: gopus.BandwidthWideband},
	{Quality: 4, Bitrate: 28000, MaxBandwidth: gopus.BandwidthSuperwideband},
	{Quality: 5, Bitrate: 34000, MaxBandwidth: gopus.BandwidthSuperwideband},
	{Quality: 6, Bitrate: 40000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 7, Bitrate: 48000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 8, Bitrate: 56000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 9, Bitrate: 64000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 10, Bitrate: 80000, MaxBandwidth: gopus.BandwidthFullband},
}

var opusMusicProfiles = [11]QualityProfile{
	{Quality: 0, Bitrate: 16000, MaxBandwidth: gopus.BandwidthWideband},
	{Quality: 1, Bitrate: 24000, MaxBandwidth: gopus.BandwidthWideband},
	{Quality: 2, Bitrate: 32000, MaxBandwidth: gopus.BandwidthSuperwideband},
	{Quality: 3, Bitrate: 40000, MaxBandwidth: gopus.BandwidthSuperwideband},
	{Quality: 4, Bitrate: 48000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 5, Bitrate: 56000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 6, Bitrate: 64000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 7, Bitrate: 80000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 8, Bitrate: 96000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 9, Bitrate: 112000, MaxBandwidth: gopus.BandwidthFullband},
	{Quality: 10, Bitrate: 128000, MaxBandwidth: gopus.BandwidthFullband},
}

// ProfileForQuality maps TS3's channel_codec_quality (0..10) to target bitrate and max bandwidth.
// Values above 10 are clamped to 10.
func ProfileForQuality(c protocol.Codec, quality uint8) (QualityProfile, error) {
	if quality > 10 {
		quality = 10
	}
	switch c {
	case protocol.CodecOpusVoice:
		return opusVoiceProfiles[quality], nil
	case protocol.CodecOpusMusic:
		return opusMusicProfiles[quality], nil
	default:
		return QualityProfile{}, fmt.Errorf("%w: %s", ErrUnsupportedCodec, c)
	}
}

// PacketHasFEC reports whether a coded Opus packet contains in-band SILK/Hybrid LBRR FEC data.
func PacketHasFEC(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	return gopus.PacketHasLBRR(data)
}

// PacketBandwidth decodes the Opus TOC bandwidth signaled by data.
func PacketBandwidth(data []byte) (gopus.Bandwidth, bool) {
	if len(data) == 0 {
		return 0, false
	}
	return gopus.ParseTOC(data[0]).Bandwidth, true
}

// SoftClipFloat32 applies Opus's stateful soft-clipping limiter in-place to interleaved float32 PCM.
// state must have length >= channels and be reused across successive blocks of the same output stream.
func SoftClipFloat32(pcm []float32, channels int, state []float32) {
	gopus.PCMSoftClip(pcm, channels, state)
}

type gopusEncoder struct {
	codec   protocol.Codec
	chans   int
	quality uint8
	bitrate int
	enc     *gopus.Encoder
}

// NewEncoder constructs a pure-Go gopus Encoder configured for TS3 OpusVoice (mono) or OpusMusic (stereo).
func NewEncoder(c protocol.Codec, opts EncoderOptions) (Encoder, error) {
	chans, err := ChannelsForCodec(c)
	if err != nil {
		return nil, err
	}

	app := gopus.ApplicationVoIP
	signal := gopus.SignalVoice
	defaultFEC := true
	if c == protocol.CodecOpusMusic {
		app = gopus.ApplicationAudio
		signal = gopus.SignalMusic
		defaultFEC = false
	}

	enc, err := gopus.NewEncoder(gopus.EncoderConfig{
		SampleRate:  SampleRate,
		Channels:    chans,
		Application: app,
	})
	if err != nil {
		return nil, fmt.Errorf("voice/codec: create gopus encoder: %w", err)
	}

	if err := enc.SetFrameSize(FrameSamplesPerChannel); err != nil {
		return nil, fmt.Errorf("voice/codec: set frame size: %w", err)
	}
	if err := enc.SetSignal(signal); err != nil {
		return nil, fmt.Errorf("voice/codec: set signal hint: %w", err)
	}

	complexity := opts.Complexity
	if complexity <= 0 {
		complexity = DefaultComplexity
	}
	if complexity > 10 {
		complexity = 10
	}
	if err := enc.SetComplexity(complexity); err != nil {
		return nil, fmt.Errorf("voice/codec: set complexity %d: %w", complexity, err)
	}

	// Keep DTX disabled so TS3's explicit VAD + empty end-of-stream packet (§4.6) drives speech indicators cleanly.
	enc.SetDTX(false)

	fecEnabled := defaultFEC
	if opts.EnableFEC != nil {
		fecEnabled = *opts.EnableFEC
	}
	if fecEnabled {
		if err := enc.SetInBandFEC(gopus.InBandFECEnabled); err != nil {
			return nil, fmt.Errorf("voice/codec: enable in-band FEC: %w", err)
		}
		loss := opts.PacketLossPercent
		if loss <= 0 {
			loss = DefaultPacketLossPercent
		}
		if loss > 100 {
			loss = 100
		}
		if err := enc.SetPacketLoss(loss); err != nil {
			return nil, fmt.Errorf("voice/codec: set packet loss %d: %w", loss, err)
		}
	} else {
		_ = enc.SetInBandFEC(gopus.InBandFECDisabled)
		_ = enc.SetPacketLoss(0)
	}

	q := opts.Quality
	if !opts.QualitySet && q == 0 {
		q = DefaultQuality
	}
	ge := &gopusEncoder{
		codec: c,
		chans: chans,
		enc:   enc,
	}
	if err := ge.SetQuality(q); err != nil {
		return nil, err
	}
	return ge, nil
}

func (e *gopusEncoder) Codec() protocol.Codec { return e.codec }
func (e *gopusEncoder) SampleRate() int       { return SampleRate }
func (e *gopusEncoder) Channels() int         { return e.chans }
func (e *gopusEncoder) FrameSize() int        { return FrameSamplesPerChannel }
func (e *gopusEncoder) Bitrate() int          { return e.bitrate }
func (e *gopusEncoder) Quality() uint8        { return e.quality }

func (e *gopusEncoder) SetQuality(quality uint8) error {
	prof, err := ProfileForQuality(e.codec, quality)
	if err != nil {
		return err
	}
	if err := e.enc.SetBitrate(prof.Bitrate); err != nil {
		return fmt.Errorf("voice/codec: set bitrate %d: %w", prof.Bitrate, err)
	}
	if err := e.enc.SetMaxBandwidth(prof.MaxBandwidth); err != nil {
		return fmt.Errorf("voice/codec: set max bandwidth: %w", err)
	}
	e.quality = prof.Quality
	e.bitrate = prof.Bitrate
	return nil
}

func (e *gopusEncoder) EncodeFloat32(pcm []float32, dst []byte) (int, error) {
	return e.enc.Encode(pcm, dst)
}

func (e *gopusEncoder) EncodeInt16(pcm []int16, dst []byte) (int, error) {
	return e.enc.EncodeInt16(pcm, dst)
}

func (e *gopusEncoder) Reset()       { e.enc.Reset() }
func (e *gopusEncoder) Close() error { return nil }

type gopusDecoder struct {
	codec protocol.Codec
	chans int
	dec   *gopus.Decoder
}

// NewDecoder constructs a pure-Go gopus Decoder configured for TS3 OpusVoice (mono) or OpusMusic (stereo).
func NewDecoder(c protocol.Codec) (Decoder, error) {
	chans, err := ChannelsForCodec(c)
	if err != nil {
		return nil, err
	}
	cfg := gopus.DefaultDecoderConfig(SampleRate, chans)
	dec, err := gopus.NewDecoder(cfg)
	if err != nil {
		return nil, fmt.Errorf("voice/codec: create gopus decoder: %w", err)
	}
	return &gopusDecoder{
		codec: c,
		chans: chans,
		dec:   dec,
	}, nil
}

func (d *gopusDecoder) Codec() protocol.Codec { return d.codec }
func (d *gopusDecoder) SampleRate() int       { return SampleRate }
func (d *gopusDecoder) Channels() int         { return d.chans }

func (d *gopusDecoder) DecodeFloat32(packet []byte, dst []float32) (int, error) {
	return d.dec.Decode(packet, dst)
}

func (d *gopusDecoder) DecodeInt16(packet []byte, dst []int16) (int, error) {
	return d.dec.DecodeInt16(packet, dst)
}

func (d *gopusDecoder) DecodePLC(dst []float32) (int, error) {
	return d.dec.Decode(nil, dst)
}

func (d *gopusDecoder) DecodeFEC(nextPacket []byte, dst []float32) (int, error) {
	return d.dec.DecodeWithFEC(nextPacket, dst, true)
}

func (d *gopusDecoder) Reset()       { d.dec.Reset() }
func (d *gopusDecoder) Close() error { return nil }
