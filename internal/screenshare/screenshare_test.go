//go:build !android && !ios

package screenshare

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func makeSyntheticScreenRGBA(w, h int, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			i := x * 4
			// Mix dark IDE background, horizontal code-like stripes, and moving color block.
			if ((y+seed)%32) < 3 && (x%120) < 88 {
				row[i] = byte((x + seed*7) & 0xff)
				row[i+1] = 220
				row[i+2] = byte((y * 3) & 0xff)
				row[i+3] = 255
			} else if y >= h-16 {
				// High-contrast bottom strip (non-green magenta/blue) to detect bottom 8px green border bugs.
				row[i] = 220
				row[i+1] = 40
				row[i+2] = 210
				row[i+3] = 255
			} else if ((x-seed*5)/64+(y/64))%2 == 0 {
				row[i] = 30
				row[i+1] = 34
				row[i+2] = 46
				row[i+3] = 255
			} else {
				row[i] = byte((x*255)/w)
				row[i+1] = byte((y*180)/h + 30)
				row[i+2] = byte(((x+y+seed*13)*255)/(w+h))
				row[i+3] = 255
			}
		}
	}
	return img
}

func TestFitEvenSize(t *testing.T) {
	cases := []struct {
		sw, sh, mw, mh int
		dw, dh         int
	}{
		{1920, 1080, 1280, 720, 1280, 720},
		{2560, 1440, 1280, 720, 1280, 720},
		{3840, 2160, 1280, 720, 1280, 720},
		{3840, 2160, 1920, 1080, 1920, 1080},
		{800, 600, 1280, 720, 800, 600}, // never upscale
		{1921, 1081, 1920, 1080, 1918, 1080},
		{1000, 2000, 1280, 720, 360, 720},
	}
	for _, tc := range cases {
		w, h := FitEvenSize(tc.sw, tc.sh, tc.mw, tc.mh)
		if w != tc.dw || h != tc.dh || w%2 != 0 || h%2 != 0 {
			t.Errorf("FitEvenSize(%d,%d,%d,%d) = (%d,%d), want (%d,%d)", tc.sw, tc.sh, tc.mw, tc.mh, w, h, tc.dw, tc.dh)
		}
	}
}

func TestConvertRGBAToNV12FusedRangesAndAlloc(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 255, 255, 255, 255
	}
	var dst NV12Frame
	ConvertRGBAToNV12Fused(src, 1280, 720, &dst)
	if dst.Y[0] != 235 || dst.UV[0] != 128 || dst.UV[1] != 128 {
		t.Fatalf("white BT.709 limited = (%d,%d,%d), want (235,128,128)", dst.Y[0], dst.UV[0], dst.UV[1])
	}

	// Black check.
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 0, 0, 0, 255
	}
	ConvertRGBAToNV12Fused(src, 1280, 720, &dst)
	if dst.Y[0] != 16 || dst.UV[0] != 128 || dst.UV[1] != 128 {
		t.Fatalf("black BT.709 limited = (%d,%d,%d), want (16,128,128)", dst.Y[0], dst.UV[0], dst.UV[1])
	}

	// Zero allocs on steady-state downscale.
	srcBig := makeSyntheticScreenRGBA(1920, 1080, 3)
	ConvertRGBAToNV12Fused(srcBig, 1280, 720, &dst)
	allocs := testing.AllocsPerRun(20, func() {
		ConvertRGBAToNV12Fused(srcBig, 1280, 720, &dst)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/frame, got %.1f", allocs)
	}
}

func TestParamSetCacheNormalize(t *testing.T) {
	var c ParamSetCache
	sps := []byte{0x67, 0x4d, 0x40, 0x1f}
	pps := []byte{0x68, 0xee, 0x3c, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x00}
	pframe := []byte{0x41, 0x9a, 0x22}

	raw1 := append(append([]byte{0, 0, 1}, sps...), append([]byte{0, 0, 1}, pps...)...)
	raw1 = append(raw1, append([]byte{0, 0, 1}, idr...)...)
	out1, isKey, hasP, rawHad := c.Normalize(raw1)
	if !isKey || !hasP || !rawHad || len(out1) == 0 {
		t.Fatalf("unexpected first normalize: key=%v hasP=%v rawHad=%v len=%d", isKey, hasP, rawHad, len(out1))
	}

	// Second IDR missing SPS/PPS -> cache must prepend them.
	raw2 := append([]byte{0, 0, 0, 1}, idr...)
	out2, isKey2, hasP2, rawHad2 := c.Normalize(raw2)
	if !isKey2 || !hasP2 || rawHad2 {
		t.Fatalf("expected injected params: key=%v hasP=%v rawHad=%v", isKey2, hasP2, rawHad2)
	}
	nals := ParseAnnexBNALs(out2)
	if len(nals) != 3 || nals[0].Type != 7 || nals[1].Type != 8 || nals[2].Type != 5 {
		t.Fatalf("bad injected NAL sequence: %+v", nals)
	}

	// P-frame should NOT get SPS/PPS prepended.
	raw3 := append([]byte{0, 0, 0, 1}, pframe...)
	out3, isKey3, hasP3, _ := c.Normalize(raw3)
	if isKey3 || hasP3 || len(ParseAnnexBNALs(out3)) != 1 {
		t.Fatalf("unexpected P-frame normalize: key=%v hasP=%v", isKey3, hasP3)
	}
}

func TestWVS1SealOpenAndReplay256(t *testing.T) {
	codec, err := NewWVS1ProbeCodec([]byte("phase0-test-seed"), 7)
	if err != nil {
		t.Fatal(err)
	}
	var rw ReplayWindow256
	payload := make([]byte, 440)
	for i := range payload {
		payload[i] = byte(i * 3)
	}

	// Seal & open out-of-order within 256-bit window.
	var frames [260][]byte
	for seq := uint32(1); seq <= 260; seq++ {
		f, err := codec.Seal(nil, WVS1Header{
			StreamID:     0x12345678,
			Seq:          seq,
			FrameSeq:     1,
			TimestampMs:  42,
			FragIdx:      0,
			FragCnt:      1,
			IsKeyFrame:   seq == 1,
			HasParamSets: seq == 1,
		}, payload)
		if err != nil {
			t.Fatal(err)
		}
		frames[seq-1] = f
	}
	// Open #200 first, then #1 (diff=199 < 256) should succeed!
	if _, _, err := codec.Open(frames[199], &rw); err != nil {
		t.Fatalf("open 200 failed: %v", err)
	}
	if _, _, err := codec.Open(frames[0], &rw); err != nil {
		t.Fatalf("open 1 inside 256-bit window failed: %v", err)
	}
	// Duplicate #1 must be rejected.
	if _, _, err := codec.Open(frames[0], &rw); err == nil {
		t.Fatal("duplicate seq 1 was not rejected")
	}
	// Open #260 pushes #1 outside 256-bit window (260-1 = 259 >= 256).
	if _, _, err := codec.Open(frames[259], &rw); err != nil {
		t.Fatalf("open 260 failed: %v", err)
	}
	if _, _, err := codec.Open(frames[2], &rw); err == nil {
		t.Fatal("stale seq 3 outside 256-bit window was not rejected")
	}
	// Tampered frame must NOT commit replay seq.
	tampered := append([]byte(nil), frames[258]...)
	tampered[len(tampered)-1] ^= 0xff
	if _, _, err := codec.Open(tampered, &rw); err == nil {
		t.Fatal("tampered frame accepted")
	}
	if _, _, err := codec.Open(frames[258], &rw); err != nil {
		t.Fatalf("valid frame 259 after tampered attempt failed: %v", err)
	}
}

func TestTripleBufferDropOldest(t *testing.T) {
	tb := NewTripleBuffer()
	w1 := tb.AcquireWrite(16, 16)
	w1.Y[0] = 10
	tb.Publish()
	w2 := tb.AcquireWrite(16, 16)
	w2.Y[0] = 20
	tb.Publish()

	disp, ok := tb.AcquireDisplay()
	if !ok || disp.Y[0] != 20 {
		t.Fatalf("expected newest frame 20, got ok=%v val=%d", ok, disp.Y[0])
	}
	pres, dropped := tb.Stats()
	if pres != 1 || dropped != 1 {
		t.Fatalf("stats got (%d,%d), want (1,1)", pres, dropped)
	}
}

func TestHeadlessUpdateYUVStabilityAndNoGreenBorder(t *testing.T) {
	// Verify magenta bottom strip converts cleanly through mygo's ui.Bitmap.UpdateYUV without green border.
	src := makeSyntheticScreenRGBA(1920, 1080, 0)
	var frame NV12Frame
	ConvertRGBAToNV12Fused(src, 1920, 1080, &frame)

	bm := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	tt := ui.NewTester(func() {
		ui.Image(bm)
	}, 1920, 1080)
	defer tt.Close()

	tb := NewTripleBuffer()
	for i := 0; i < 60; i++ {
		w := tb.AcquireWrite(1920, 1080)
		w.CopyFrom(&frame)
		tb.Publish()
		disp, ok := tb.AcquireDisplay()
		if !ok {
			t.Fatal("missing frame")
		}
		bm.UpdateYUV(&ui.YUVImage{
			Format:    ui.NV12,
			Width:     disp.Width,
			Height:    disp.Height,
			Planes:    [3][]byte{disp.Y, disp.UV},
			Strides:   [3]int{disp.YStride, disp.UVStride},
			Matrix:    ui.BT709,
			FullRange: false,
		})
		tt.Frame()
	}

	got := tt.Image()
	c := got.RGBAAt(960, 1076)
	if c.G > c.R || c.G > c.B || c.R < 150 || c.B < 150 {
		t.Fatalf("unexpected bottom-row color (possible green border / matrix mismatch): %+v (want magenta-ish)", color.RGBA(c))
	}
}

func BenchmarkConvertRGBAToNV12Fused(b *testing.B) {
	cases := []struct {
		name           string
		sw, sh, dw, dh int
	}{
		{"1080p_to_720p", 1920, 1080, 1280, 720},
		{"1080p_exact", 1920, 1080, 1920, 1080},
		{"1440p_to_720p", 2560, 1440, 1280, 720},
		{"4K_to_720p", 3840, 2160, 1280, 720},
		{"4K_to_1080p", 3840, 2160, 1920, 1080},
	}
	for _, tc := range cases {
		src := makeSyntheticScreenRGBA(tc.sw, tc.sh, 5)
		var dst NV12Frame
		ConvertRGBAToNV12Fused(src, tc.dw, tc.dh, &dst)
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			start := time.Now()
			for b.Loop() {
				ConvertRGBAToNV12Fused(src, tc.dw, tc.dh, &dst)
			}
			_ = start
		})
	}
}
