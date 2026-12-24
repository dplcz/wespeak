//go:build windows

package audio

import (
	"encoding/binary"
	"testing"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

func buildPackedWaveFormatExtensible(sampleRate uint32, channels, bits uint16, subFormat *ole.GUID) [waveFormatExtensibleSize]byte {
	var raw [waveFormatExtensibleSize]byte
	blockAlign := channels * (bits / 8)
	avgBytes := sampleRate * uint32(blockAlign)

	binary.LittleEndian.PutUint16(raw[0:2], waveFormatExtensible)
	binary.LittleEndian.PutUint16(raw[2:4], channels)
	binary.LittleEndian.PutUint32(raw[4:8], sampleRate)
	binary.LittleEndian.PutUint32(raw[8:12], avgBytes)
	binary.LittleEndian.PutUint16(raw[12:14], blockAlign)
	binary.LittleEndian.PutUint16(raw[14:16], bits)
	binary.LittleEndian.PutUint16(raw[16:18], 22)   // cbSize
	binary.LittleEndian.PutUint16(raw[18:20], bits) // wValidBitsPerSample
	binary.LittleEndian.PutUint32(raw[20:24], 0x3)  // SPEAKER_FRONT_LEFT | SPEAKER_FRONT_RIGHT
	guidBytes := unsafe.Slice((*byte)(unsafe.Pointer(subFormat)), 16)
	copy(raw[24:40], guidBytes)
	return raw
}

func TestParseNativeMixFormatPackedWaveFormatExtensible(t *testing.T) {
	cases := []struct {
		name      string
		sr        uint32
		ch        uint16
		bits      uint16
		subFormat *ole.GUID
		wantFmt   SampleFormat
	}{
		{"float32_48k_2ch", 48000, 2, 32, ksSubtypeIEEEFloat, SampleFormatFloat32},
		{"pcm16_44k_2ch", 44100, 2, 16, ksSubtypePCM, SampleFormatInt16},
		{"pcm24_48k_1ch", 48000, 1, 24, ksSubtypePCM, SampleFormatInt24},
		{"pcm32_96k_2ch", 96000, 2, 32, ksSubtypePCM, SampleFormatInt32},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildPackedWaveFormatExtensible(tc.sr, tc.ch, tc.bits, tc.subFormat)
			wfx := (*wca.WAVEFORMATEX)(unsafe.Pointer(&raw[0]))
			spec, err := parseNativeMixFormat(wfx)
			if err != nil {
				t.Fatalf("parseNativeMixFormat failed: %v", err)
			}
			if spec.sampleRate != int(tc.sr) || spec.channels != int(tc.ch) || spec.format != tc.wantFmt {
				t.Fatalf("got %+v, want sr=%d ch=%d fmt=%s", spec, tc.sr, tc.ch, tc.wantFmt)
			}
		})
	}
}

func TestWASAPIPlaybackDropsWholeFrameWhenFull(t *testing.T) {
	// Ring capacity rounds up from 48 to 64 samples (10 full 6-sample frames, 4 left free).
	s := &wasapiPlaybackStream{
		ring:         NewFloat32Ring(48),
		frameSamples: 6,
		doneCh:       make(chan struct{}),
	}
	frame := []float32{1, 2, 3, 4, 5, 6}
	for range 10 {
		if err := s.WriteFrame(frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.WriteFrame([]float32{9, 9, 9, 9, 9, 9}); err != nil {
		t.Fatal(err)
	}
	if got := s.ring.Available(); got != 60 {
		t.Fatalf("available = %d, want 60 (no torn partial frame)", got)
	}
	if got := s.ring.Overruns(); got != 6 {
		t.Fatalf("overruns = %d, want 6", got)
	}
	if !s.hasWritten.Load() {
		t.Fatal("hasWritten should be true after accepted frames")
	}

	// If the very first write does not fit, hasWritten must stay false.
	s2 := &wasapiPlaybackStream{
		ring:         NewFloat32Ring(64),
		frameSamples: 80,
		doneCh:       make(chan struct{}),
	}
	if err := s2.WriteFrame(make([]float32, 80)); err != nil {
		t.Fatal(err)
	}
	if s2.ring.Available() != 0 || s2.ring.Overruns() != 80 || s2.hasWritten.Load() {
		t.Fatalf("unexpected state after rejected first write: avail=%d overruns=%d hasWritten=%t",
			s2.ring.Available(), s2.ring.Overruns(), s2.hasWritten.Load())
	}
}
