//go:build windows && (amd64 || arm64)

package screenshare

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestWindowsMFEndToEndHWAndSW(t *testing.T) {
	encs, err := ListH264Encoders()
	if err != nil {
		t.Fatalf("ListH264Encoders: %v", err)
	}
	t.Logf("Enumerated %d encoders:", len(encs))
	for _, e := range encs {
		t.Logf("  index=%d name=%q hw=%v vendor=0x%04x async=%v builtin=%v", e.Index, e.Name, e.Hardware, e.VendorID, e.Async, e.BuiltinCLSID)
	}

	srcRGBA := makeSyntheticScreenRGBA(1920, 1080, 1)
	var src720 NV12Frame
	ConvertRGBAToNV12Fused(srcRGBA, 1280, 720, &src720)

	// Encode 30 frames with SW CMSH264EncoderMFT (verifies ForceKeyFrame & inline SPS/PPS).
	swEnc, err := NewMFEncoder(EncoderConfig{
		Width:         1280,
		Height:        720,
		FPS:           15,
		BitrateBps:    750_000,
		GOPFrames:     60,
		ForceSoftware: true,
	})
	if err != nil {
		t.Fatalf("NewMFEncoder(SW): %v", err)
	}
	defer swEnc.Close()

	var packets []*EncodedPacket
	var encDurs []time.Duration
	for i := 0; i < 30; i++ {
		frame := src720.Clone()
		// Animate small bar so P-frames carry real motion.
		for y := 200; y < 260; y++ {
			off := y*frame.YStride + (i*30)%1000
			for x := 0; x < 120; x++ {
				frame.Y[off+x] = 230
			}
		}
		forceIDR := i == 15
		pkt, err := swEnc.Encode(frame, forceIDR)
		if err != nil {
			t.Fatalf("SW encode frame %d: %v", i, err)
		}
		if pkt != nil {
			encDurs = append(encDurs, pkt.EncodeDur)
			packets = append(packets, pkt)
			if forceIDR && !pkt.IsKeyFrame {
				t.Errorf("frame 15 ForceKeyFrame did not emit IDR (nal check)")
			}
			if pkt.IsKeyFrame && !pkt.HasParamSets {
				t.Errorf("IDR frame %d missing inline SPS/PPS after Normalize", i)
			}
		}
	}
	if len(packets) == 0 {
		t.Fatal("SW encoder emitted 0 packets")
	}
	t.Logf("SW enc 720p@15fps: packets=%d stats=%+v", len(packets), SummarizeDurations(encDurs))

	// Decode same bitstream in BOTH isolated SW mode and HW D3D11VA mode.
	for _, mode := range []DecodeMode{DecodeModeSoftware, DecodeModeHardware} {
		dec, err := NewMFDecoder(mode, 1280, 720)
		if err != nil {
			if mode == DecodeModeHardware && errors.Is(err, ErrHardwareUnavailable) {
				t.Logf("skipping HW D3D11VA decode check on no-GPU environment: %v", err)
				continue
			}
			t.Fatalf("NewMFDecoder(%s): %v", mode, err)
		}
		var decDurs []time.Duration
		var lastFrame *NV12Frame
		for _, p := range packets {
			frames, err := dec.Decode(p.Data, p.TimestampHNS)
			if err != nil {
				dec.Close()
				t.Fatalf("Decode(%s): %v", mode, err)
			}
			for _, f := range frames {
				decDurs = append(decDurs, f.DecodeDur)
				lastFrame = f.Frame
			}
		}
		info := dec.Info()
		dec.Close()
		t.Logf("DEC(%s): info=%+v stats=%+v", mode, info, SummarizeDurations(decDurs))
		if mode == DecodeModeSoftware && (info.D3DManagerBound || info.DXGIOutputFrames > 0) {
			t.Errorf("SW decoder leaked into DXGI/D3D11VA: %+v", info)
		}
		if lastFrame != nil {
			t.Logf("DEC(%s) ref=%dx%d(ys=%d,yl=%d,uvs=%d,uvl=%d) got=%dx%d(ys=%d,yl=%d,uvs=%d,uvl=%d)",
				mode,
				src720.Width, src720.Height, src720.YStride, len(src720.Y), src720.UVStride, len(src720.UV),
				lastFrame.Width, lastFrame.Height, lastFrame.YStride, len(lastFrame.Y), lastFrame.UVStride, len(lastFrame.UV))
			q := CompareNV12Frames(&src720, lastFrame)
			t.Logf("DEC(%s) quality: %+v", mode, q)
			if q.Bottom8LooksGreen {
				t.Errorf("DEC(%s) bottom 8 rows look green: %+v", mode, q)
			}
		}
	}

	// Verify Hardware encoder if present (at least index 0).
	if len(encs) > 0 && encs[0].Hardware {
		sampler := NewGPUEngineSampler(uint32(os.Getpid()))
		defer sampler.Close()
		hwEnc, err := NewMFEncoder(EncoderConfig{
			Width:         1280,
			Height:        720,
			FPS:           15,
			BitrateBps:    750_000,
			GOPFrames:     60,
			PreferHW:      true,
			HardwareIndex: encs[0].Index,
		})
		if err != nil {
			t.Logf("HW encoder[0] %q init warning: %v", encs[0].Name, err)
			return
		}
		defer hwEnc.Close()
		var hwDurs []time.Duration
		var hwIDR bool
		for i := 0; i < 30; i++ {
			pkt, err := hwEnc.Encode(&src720, i == 15)
			if err != nil {
				t.Fatalf("HW encode frame %d: %v", i, err)
			}
			if pkt != nil {
				hwDurs = append(hwDurs, pkt.EncodeDur)
				if i == 15 && pkt.IsKeyFrame {
					hwIDR = true
				}
			}
		}
		ePct, dPct, ok := sampler.Sample()
		t.Logf("HW enc[0] %q 720p@15fps: stats=%+v forceIDR=%v pdh=(enc=%.1f%% dec=%.1f%% ok=%v)",
			hwEnc.Info().Name, SummarizeDurations(hwDurs), hwIDR, ePct, dPct, ok)
		if len(hwDurs) == 0 {
			t.Error(fmt.Sprintf("HW encoder %q produced 0 frames", hwEnc.Info().Name))
		}
	}
}
