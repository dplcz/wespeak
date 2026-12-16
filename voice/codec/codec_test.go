package codec

import (
	"errors"
	"math"
	"testing"

	"github.com/thesyncim/gopus"

	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

func synthSpeechFloat32(frames, chans int) [][]float32 {
	out := make([][]float32, frames)
	sampleIdx := 0
	for f := 0; f < frames; f++ {
		buf := make([]float32, FrameSamplesPerChannel*chans)
		for i := 0; i < FrameSamplesPerChannel; i++ {
			t := float64(sampleIdx) / float64(SampleRate)
			sampleIdx++
			vL := 0.40*math.Sin(2*math.Pi*220*t) + 0.25*math.Sin(2*math.Pi*660*t) + 0.15*math.Sin(2*math.Pi*1400*t)
			if chans == 1 {
				buf[i] = float32(vL)
			} else {
				vR := 0.35*math.Sin(2*math.Pi*330*t) + 0.25*math.Sin(2*math.Pi*880*t)
				buf[i*2] = float32(vL)
				buf[i*2+1] = float32(vR)
			}
		}
		out[f] = buf
	}
	return out
}

func rmsFloat32(pcm []float32) float64 {
	if len(pcm) == 0 {
		return 0
	}
	var sum float64
	for _, s := range pcm {
		v := float64(s)
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(pcm)))
}

func TestOpusVoiceAndMusicRoundtrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		codec   protocol.Codec
		chans   int
		quality uint8
	}{
		{"OpusVoice_Q6", protocol.CodecOpusVoice, 1, 6},
		{"OpusVoice_Q2", protocol.CodecOpusVoice, 1, 2},
		{"OpusVoice_Q10", protocol.CodecOpusVoice, 1, 10},
		{"OpusMusic_Q6", protocol.CodecOpusMusic, 2, 6},
		{"OpusMusic_Q10", protocol.CodecOpusMusic, 2, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enc, err := NewEncoder(tc.codec, EncoderOptions{
				Quality:    tc.quality,
				QualitySet: true,
			})
			if err != nil {
				t.Fatalf("NewEncoder: %v", err)
			}
			defer enc.Close()

			dec, err := NewDecoder(tc.codec)
			if err != nil {
				t.Fatalf("NewDecoder: %v", err)
			}
			defer dec.Close()

			if enc.Channels() != tc.chans || dec.Channels() != tc.chans {
				t.Fatalf("channels mismatch: enc=%d dec=%d want=%d", enc.Channels(), dec.Channels(), tc.chans)
			}

			frames := synthSpeechFloat32(15, tc.chans)
			pktBuf := make([]byte, vproto.MaxC2SVoiceDataSize)
			decBuf := make([]float32, FrameSamplesPerChannel*tc.chans)

			var totalBytes int
			var lastRMS float64
			for i, pcm := range frames {
				n, err := enc.EncodeFloat32(pcm, pktBuf)
				if err != nil {
					t.Fatalf("frame %d encode: %v", i, err)
				}
				if n <= 0 || n > vproto.MaxC2SVoiceDataSize {
					t.Fatalf("frame %d invalid packet size %d", i, n)
				}
				totalBytes += n

				samples, err := dec.DecodeFloat32(pktBuf[:n], decBuf)
				if err != nil {
					t.Fatalf("frame %d decode: %v", i, err)
				}
				if samples != FrameSamplesPerChannel {
					t.Fatalf("frame %d decoded samples=%d, want %d", i, samples, FrameSamplesPerChannel)
				}
				lastRMS = rmsFloat32(decBuf[:samples*tc.chans])
			}

			if lastRMS < 0.10 {
				t.Fatalf("decoded RMS too low (%.4f), audio may be silent or corrupted", lastRMS)
			}
			t.Logf("%s: bitrate=%d avgBytes=%.1f lastRMS=%.4f", tc.name, enc.Bitrate(), float64(totalBytes)/float64(len(frames)), lastRMS)
		})
	}
}

func TestOpusPLCAndFECRecovery(t *testing.T) {
	enc, err := NewEncoder(protocol.CodecOpusVoice, EncoderOptions{
		Quality:    6,
		QualitySet: true,
	})
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	defer enc.Close()

	dec, err := NewDecoder(protocol.CodecOpusVoice)
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	defer dec.Close()

	frames := synthSpeechFloat32(12, 1)
	pkts := make([][]byte, len(frames))
	buf := make([]byte, vproto.MaxC2SVoiceDataSize)
	for i, pcm := range frames {
		n, err := enc.EncodeFloat32(pcm, buf)
		if err != nil {
			t.Fatalf("encode %d: %v", i, err)
		}
		pkts[i] = append([]byte(nil), buf[:n]...)
	}

	out := make([]float32, FrameSamplesPerChannel)

	// Decode first 6 frames normally to warm up decoder history.
	for i := 0; i < 6; i++ {
		n, err := dec.DecodeFloat32(pkts[i], out)
		if err != nil || n != FrameSamplesPerChannel {
			t.Fatalf("warmup decode %d: n=%d err=%v", i, n, err)
		}
	}

	// Simulate packet 6 lost -> recover using DecodeFEC with packet 7 (or PLC fallback).
	nFEC, err := dec.DecodeFEC(pkts[7], out)
	if err != nil || nFEC != FrameSamplesPerChannel {
		t.Fatalf("DecodeFEC: n=%d err=%v", nFEC, err)
	}
	if rms := rmsFloat32(out); rms < 0.05 {
		t.Fatalf("FEC/PLC recovery RMS too low: %.4f", rms)
	}
	// Then decode packet 7's primary audio.
	if n7, err := dec.DecodeFloat32(pkts[7], out); err != nil || n7 != FrameSamplesPerChannel {
		t.Fatalf("decode packet 7 after FEC: n=%d err=%v", n7, err)
	}

	// Simulate consecutive packet loss (packets 8 & 9 lost) -> pure PLC.
	for lossIdx := 0; lossIdx < 2; lossIdx++ {
		nPLC, err := dec.DecodePLC(out)
		if err != nil || nPLC != FrameSamplesPerChannel {
			t.Fatalf("DecodePLC #%d: n=%d err=%v", lossIdx, nPLC, err)
		}
		if rms := rmsFloat32(out); rms < 0.01 {
			t.Fatalf("PLC #%d produced near-silence RMS=%.5f", lossIdx, rms)
		}
	}
}

func TestQualityDynamicAdjustmentAndUnsupportedCodecs(t *testing.T) {
	enc, err := NewEncoder(protocol.CodecOpusVoice, EncoderOptions{})
	if err != nil {
		t.Fatalf("NewEncoder default: %v", err)
	}
	if enc.Quality() != DefaultQuality || enc.Bitrate() != 40000 {
		t.Fatalf("unexpected default quality=%d bitrate=%d", enc.Quality(), enc.Bitrate())
	}

	if err := enc.SetQuality(10); err != nil {
		t.Fatalf("SetQuality(10): %v", err)
	}
	if enc.Quality() != 10 || enc.Bitrate() != 80000 {
		t.Fatalf("after SetQuality(10): q=%d br=%d", enc.Quality(), enc.Bitrate())
	}
	// Clamping > 10
	if err := enc.SetQuality(25); err != nil {
		t.Fatalf("SetQuality(25): %v", err)
	}
	if enc.Quality() != 10 {
		t.Fatalf("expected quality clamped to 10, got %d", enc.Quality())
	}

	// Unsupported legacy codecs must return ErrUnsupportedCodec
	for _, legacy := range []protocol.Codec{
		protocol.CodecSpeexNarrowband,
		protocol.CodecSpeexWideband,
		protocol.CodecSpeexUltrawideband,
		protocol.CodecCeltMono,
	} {
		if _, err := NewEncoder(legacy, EncoderOptions{}); !errors.Is(err, ErrUnsupportedCodec) {
			t.Fatalf("NewEncoder(%s): got %v, want ErrUnsupportedCodec", legacy, err)
		}
		if _, err := NewDecoder(legacy); !errors.Is(err, ErrUnsupportedCodec) {
			t.Fatalf("NewDecoder(%s): got %v, want ErrUnsupportedCodec", legacy, err)
		}
	}

	// SoftClip should bound extreme peaks smoothly without NaN/Inf.
	clip := []float32{2.5, -2.5, 0.5, -0.5, 1.8, -1.8}
	var state [2]float32
	SoftClipFloat32(clip, 2, state[:])
	for i, s := range clip {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s > 1.0001 || s < -1.0001 {
			t.Fatalf("SoftClip sample[%d]=%f out of range", i, s)
		}
	}
}

func TestOpusVoiceQuality6PreservesFullbandWithFEC(t *testing.T) {
	enc, err := NewEncoder(protocol.CodecOpusVoice, EncoderOptions{
		Quality:    6,
		QualitySet: true,
	})
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	defer enc.Close()

	// Broadband speech-like signal containing both low harmonics and high-frequency sibilant energy (14 kHz).
	frames := make([][]float32, 12)
	sampleIdx := 0
	for f := range frames {
		buf := make([]float32, FrameSamplesPerChannel)
		for i := 0; i < FrameSamplesPerChannel; i++ {
			tm := float64(sampleIdx) / float64(SampleRate)
			sampleIdx++
			buf[i] = float32(0.30*math.Sin(2*math.Pi*240*tm) +
				0.20*math.Sin(2*math.Pi*1200*tm) +
				0.12*math.Sin(2*math.Pi*5000*tm) +
				0.08*math.Sin(2*math.Pi*14000*tm))
		}
		frames[f] = buf
	}

	buf := make([]byte, vproto.MaxC2SVoiceDataSize)
	sawFullband := false
	sawFEC := false
	for i, pcm := range frames {
		n, err := enc.EncodeFloat32(pcm, buf)
		if err != nil {
			t.Fatalf("encode frame %d: %v", i, err)
		}
		pkt := buf[:n]
		bw, ok := PacketBandwidth(pkt)
		if !ok {
			t.Fatalf("frame %d empty packet", i)
		}
		if bw == gopus.BandwidthFullband {
			sawFullband = true
		}
		if PacketHasFEC(pkt) {
			sawFEC = true
		}
	}
	if !sawFullband {
		t.Fatal("expected OpusVoice quality=6 to preserve Fullband (20 kHz) without FEC bandwidth downgrade")
	}
	if !sawFEC {
		t.Fatal("expected OpusVoice quality=6 to emit in-band LBRR FEC frames")
	}
}
