//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/screenshare"
)

const usageText = `ts3screen-probe — FEAT-030 Phase 0 feasibility probe (zero CGO, desktop only)

Usage:
  ts3screen-probe capture         [flags]   Measure screencapture + fused RGBA->NV12 CPU/GC overhead
  ts3screen-probe codec           [flags]   Test MF H.264 HW/SW encode, ForceKeyFrame, SPS/PPS & D3D11VA/SW decode
  ts3screen-probe yuv-render      [flags]   Soak test ui.Bitmap.UpdateYUV (headless or live GPU window)
  ts3screen-probe whisper-coexist [flags]   Sustained WVS1 750kbps Whisper + bidirectional voice test (self-hosted TS3)
  ts3screen-probe all             [flags]   Run capture + codec + headless yuv-render summary
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "ts3screen-probe: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stdout, usageText)
		return nil
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return nil
	case "capture":
		return runCaptureCmd(ctx, args[1:], stdout, stderr)
	case "codec":
		return runCodecCmd(ctx, args[1:], stdout, stderr)
	case "yuv-render":
		return runYUVRenderCmd(ctx, args[1:], stdout, stderr)
	case "whisper-coexist":
		return runWhisperCoexistCmd(ctx, args[1:], stdout, stderr)
	case "all":
		if err := runCaptureCmd(ctx, args[1:], stdout, stderr); err != nil {
			return err
		}
		if err := runCodecCmd(ctx, args[1:], stdout, stderr); err != nil {
			return err
		}
		return runYUVRenderCmd(ctx, []string{"-headless", "-duration", "10s"}, stdout, stderr)
	default:
		return fmt.Errorf("unknown subcommand %q\n\n%s", args[0], usageText)
	}
}

func makePatternRGBA(w, h, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			i := x * 4
			if y >= h-12 {
				// Distinct magenta footer to detect 1080p bottom-8px green-border defects.
				row[i], row[i+1], row[i+2], row[i+3] = 220, 40, 210, 255
			} else if ((y+seed)%36) < 4 && (x%140) < 96 {
				row[i], row[i+1], row[i+2], row[i+3] = byte((x+seed*9)&0xff), 228, byte((y*3)&0xff), 255
			} else if ((x-seed*7)/64+(y/64))%2 == 0 {
				row[i], row[i+1], row[i+2], row[i+3] = 28, 32, 44, 255
			} else {
				row[i], row[i+1], row[i+2], row[i+3] = byte((x*255)/w), byte((y*180)/h+24), byte(((x+y+seed*11)*255)/(w+h)), 255
			}
		}
	}
	return img
}

func runCaptureCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("capture", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dur := fs.Duration("duration", 3*time.Second, "Capture duration per FPS tier")
	fpsList := fs.String("fps", "15,30", "Comma-separated FPS values (e.g. 15,30)")
	dstW := fs.Int("dst-w", 1280, "Target max width for fused RGBA->NV12")
	dstH := fs.Int("dst-h", 720, "Target max height for fused RGBA->NV12")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	if err := fs.Parse(args); err != nil {
		return err
	}

	fpsValues := parseFPSList(*fpsList)
	type synthEntry struct {
		Name        string                   `json:"name"`
		SrcW        int                      `json:"srcW"`
		SrcH        int                      `json:"srcH"`
		DstW        int                      `json:"dstW"`
		DstH        int                      `json:"dstH"`
		ConvertMs   screenshare.LatencyStats `json:"convertMs"`
		AllocsFrame float64                  `json:"allocsPerFrame"`
		EstCPUPct15 float64                  `json:"estCpuPctAt15Fps"`
		EstCPUPct30 float64                  `json:"estCpuPctAt30Fps"`
	}
	report := struct {
		Synth   []synthEntry                 `json:"syntheticFusedConvert"`
		Capture []*screenshare.CaptureResult `json:"livePrimaryDisplayCapture"`
	}{}

	for _, sc := range []struct {
		name           string
		sw, sh, dw, dh int
	}{
		{"1080p->720p", 1920, 1080, 1280, 720},
		{"1080p->1080p", 1920, 1080, 1920, 1080},
		{"1440p->720p", 2560, 1440, 1280, 720},
		{"4K->720p", 3840, 2160, 1280, 720},
		{"4K->1080p", 3840, 2160, 1920, 1080},
	} {
		src := makePatternRGBA(sc.sw, sc.sh, 3)
		var dst screenshare.NV12Frame
		screenshare.ConvertRGBAToNV12Fused(src, sc.dw, sc.dh, &dst)
		var durs []time.Duration
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		const iters = 30
		for i := 0; i < iters; i++ {
			t0 := time.Now()
			screenshare.ConvertRGBAToNV12Fused(src, sc.dw, sc.dh, &dst)
			durs = append(durs, time.Since(t0))
		}
		runtime.ReadMemStats(&m1)
		st := screenshare.SummarizeDurations(durs)
		allocs := float64(m1.Mallocs-m0.Mallocs) / iters
		report.Synth = append(report.Synth, synthEntry{
			Name:        sc.name,
			SrcW:        sc.sw,
			SrcH:        sc.sh,
			DstW:        sc.dw,
			DstH:        sc.dh,
			ConvertMs:   st,
			AllocsFrame: allocs,
			EstCPUPct15: st.AvgMs * 15.0 / 10.0,
			EstCPUPct30: st.AvgMs * 30.0 / 10.0,
		})
	}

	for _, fps := range fpsValues {
		res, _, err := screenshare.CapturePrimaryDisplay(ctx, fps, *dur, *dstW, *dstH)
		if err != nil {
			fmt.Fprintf(stderr, "capture@%dfps error: %v\n", fps, err)
			continue
		}
		report.Capture = append(report.Capture, res)
	}

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	fmt.Fprintln(stdout, "=== Capture & Fused RGBA->NV12 (BT.709 limited) ===")
	for _, s := range report.Synth {
		fmt.Fprintf(stdout, "  [synth] %-13s avg=%.2fms p95=%.2fms max=%.2fms allocs=%.1f/f  est1Core: @15fps=%.1f%% @30fps=%.1f%%\n",
			s.Name, s.ConvertMs.AvgMs, s.ConvertMs.P95Ms, s.ConvertMs.MaxMs, s.AllocsFrame, s.EstCPUPct15, s.EstCPUPct30)
	}
	for _, c := range report.Capture {
		fmt.Fprintf(stdout, "  [live]  %dx%d->%dx%d target=%dfps dur=%.2fs frames=%d eff=%.1ffps convAvg=%.2fms p95=%.2fms cpu1Core=%.1f%% alloc=%.1fMB gc=%d (pause=%.2fms) %s\n",
			c.SrcWidth, c.SrcHeight, c.DstWidth, c.DstHeight, c.TargetFPS, c.DurationSec, c.FramesReceived, c.EffectiveFPS,
			c.ConvertStats.AvgMs, c.ConvertStats.P95Ms, c.ProcessCPUPct, c.TotalAllocMB, c.NumGC, c.GCPauseTotalMs, c.StaticNote)
	}
	return nil
}

func runCodecCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	_ = ctx
	fs := flag.NewFlagSet("codec", flag.ContinueOnError)
	fs.SetOutput(stderr)
	framesCount := fs.Int("frames", 60, "Frames per profile/encoder benchmark")
	include1080p := fs.Bool("include-1080p", true, "Also benchmark 1920x1080@30fps 3.5Mbps (Phase 2 P2P target)")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	if err := fs.Parse(args); err != nil {
		return err
	}

	encs, err := screenshare.ListH264Encoders()
	if err != nil {
		return err
	}

	type decResult struct {
		Mode          string                         `json:"mode"`
		Info          screenshare.DecoderBackendInfo `json:"info"`
		StatsMs       screenshare.LatencyStats       `json:"statsMs"`
		FramesOut     int                            `json:"framesOut"`
		PrimingFrames int                            `json:"primingFrames"`
		Quality       screenshare.FrameQualityReport `json:"quality"`
		PDHEncPct     float64                        `json:"pdhEncPct"`
		PDHDecPct     float64                        `json:"pdhDecPct"`
		PDHOK         bool                           `json:"pdhOk"`
		Err           string                         `json:"err,omitempty"`
	}
	type encResult struct {
		Profile      string                  `json:"profile"`
		Encoder      screenshare.EncoderInfo `json:"encoder"`
		StatsMs      screenshare.LatencyStats `json:"statsMs"`
		FirstIDRMs   float64                 `json:"firstIdrMs"`
		FramesOut    int                     `json:"framesOut"`
		IDRs         int                     `json:"idrs"`
		ForceIDROK   bool                    `json:"forceIdrOk"`
		RawParamsAll bool                    `json:"rawParamsAll"`
		OutParamsAll bool                    `json:"outParamsAll"`
		TotalBytes   int                     `json:"totalBytes"`
		ActualBps    int                     `json:"actualBps"`
		PDHEncPct    float64                 `json:"pdhEncPct"`
		PDHDecPct    float64                 `json:"pdhDecPct"`
		PDHOK        bool                    `json:"pdhOk"`
		Decoders     []decResult             `json:"decoders"`
		Err          string                  `json:"err,omitempty"`
	}
	report := struct {
		Encoders []screenshare.EncoderInfo `json:"encoders"`
		Results  []encResult               `json:"results"`
	}{Encoders: encs}

	type prof struct {
		name    string
		w, h    int
		fps     int
		bitrate int
	}
	profiles := []prof{{"720p15_750k", 1280, 720, 15, 750_000}}
	if *include1080p {
		profiles = append(profiles, prof{"1080p30_3500k", 1920, 1080, 30, 3_500_000})
	}

	// Pre-build animated NV12 source frames once per profile.
	for _, p := range profiles {
		baseRGBA := makePatternRGBA(p.w, p.h, 1)
		var baseNV12 screenshare.NV12Frame
		screenshare.ConvertRGBAToNV12Fused(baseRGBA, p.w, p.h, &baseNV12)
		srcFrames := make([]*screenshare.NV12Frame, *framesCount)
		for i := 0; i < *framesCount; i++ {
			f := baseNV12.Clone()
			barX := (i * 28) % max(p.w-160, 1)
			for y := 120; y < min(240, p.h-20); y++ {
				row := f.Y[y*f.YStride:]
				for x := barX; x < barX+120 && x < p.w; x++ {
					row[x] = 232
				}
			}
			srcFrames[i] = f
		}

		for _, ei := range encs {
			cfg := screenshare.EncoderConfig{
				Width:         p.w,
				Height:        p.h,
				FPS:           p.fps,
				BitrateBps:    p.bitrate,
				GOPFrames:     p.fps * 4,
				PreferHW:      ei.Hardware,
				ForceSoftware: !ei.Hardware,
				HardwareIndex: ei.Index,
			}
			er := encResult{Profile: p.name, Encoder: ei}
			enc, err := screenshare.NewMFEncoder(cfg)
			if err != nil {
				er.Err = err.Error()
				fmt.Fprintf(stderr, "  [progress] %s enc idx=%d ven=0x%04x init error: %v\n", p.name, ei.Index, ei.VendorID, err)
				report.Results = append(report.Results, er)
				continue
			}
			er.Encoder = enc.Info()
			fmt.Fprintf(stderr, "  [progress] %s enc idx=%d hw=%v ven=0x%04x async=%v started\n",
				p.name, er.Encoder.Index, er.Encoder.Hardware, er.Encoder.VendorID, er.Encoder.Async)

			sampler := screenshare.NewGPUEngineSampler(uint32(os.Getpid()))
			var durs []time.Duration
			var pkts []*screenshare.EncodedPacket
			forceIdx := *framesCount / 2
			rawAll := true
			outAll := true
			totalBytes := 0
			encLoopStart := time.Now()
			for i, fr := range srcFrames {
				force := i == forceIdx
				pkt, err := enc.Encode(fr, force)
				if err != nil {
					er.Err = err.Error()
					break
				}
				if pkt == nil {
					continue
				}
				if i == 0 {
					er.FirstIDRMs = float64(pkt.EncodeDur) / float64(time.Millisecond)
				}
				durs = append(durs, pkt.EncodeDur)
				pkts = append(pkts, pkt)
				totalBytes += len(pkt.Data)
				if pkt.IsKeyFrame {
					er.IDRs++
					if !pkt.RawHadParams {
						rawAll = false
					}
					if !pkt.HasParamSets {
						outAll = false
					}
					if i >= forceIdx && i <= forceIdx+1 {
						er.ForceIDROK = true
					}
				}
			}
			// Ensure PDH rate window has enough elapsed time on fast RTX 5080 GPUs.
			if time.Since(encLoopStart) < 150*time.Millisecond {
				time.Sleep(150*time.Millisecond - time.Since(encLoopStart))
			}
			er.PDHEncPct, er.PDHDecPct, er.PDHOK = sampler.Sample()
			sampler.Close()
			enc.Close()

			er.StatsMs = screenshare.SummarizeDurations(durs)
			er.FramesOut = len(pkts)
			er.RawParamsAll = rawAll
			er.OutParamsAll = outAll
			er.TotalBytes = totalBytes
			if len(srcFrames) > 0 && p.fps > 0 {
				er.ActualBps = int(float64(totalBytes*8) * float64(p.fps) / float64(len(srcFrames)))
			}

			// Decode bitstream with both isolated SW and D3D11VA HW (for first HW encoder + SW encoder).
			shouldDecode := !ei.Hardware || ei.Index == 0
			if shouldDecode && len(pkts) > 0 {
				for _, mode := range []screenshare.DecodeMode{screenshare.DecodeModeHardware, screenshare.DecodeModeSoftware} {
					dr := decResult{Mode: mode.String()}
					dec, err := screenshare.NewMFDecoder(mode, p.w, p.h)
					if err != nil {
						dr.Err = err.Error()
						er.Decoders = append(er.Decoders, dr)
						continue
					}
					dsamp := screenshare.NewGPUEngineSampler(uint32(os.Getpid()))
					decStart := time.Now()
					var decDurs []time.Duration
					var lastOut *screenshare.NV12Frame
					priming := 0
					outCount := 0
					for idx, pkt := range pkts {
						frs, err := dec.Decode(pkt.Data, pkt.TimestampHNS)
						if err != nil {
							dr.Err = err.Error()
							break
						}
						if outCount == 0 && len(frs) == 0 {
							priming = idx + 1
						}
						for _, f := range frs {
							decDurs = append(decDurs, f.DecodeDur)
							lastOut = f.Frame
							outCount++
						}
					}
					if drained, err := dec.Drain(); err == nil {
						for _, f := range drained {
							decDurs = append(decDurs, f.DecodeDur)
							lastOut = f.Frame
							outCount++
						}
					}
					if time.Since(decStart) < 150*time.Millisecond {
						time.Sleep(150*time.Millisecond - time.Since(decStart))
					}
					dr.PDHEncPct, dr.PDHDecPct, dr.PDHOK = dsamp.Sample()
					dsamp.Close()
					dr.Info = dec.Info()
					dec.Close()
					dr.StatsMs = screenshare.SummarizeDurations(decDurs)
					dr.FramesOut = outCount
					dr.PrimingFrames = priming
					if lastOut != nil {
						dr.Quality = screenshare.CompareNV12Frames(srcFrames[len(srcFrames)-1], lastOut)
					}
					er.Decoders = append(er.Decoders, dr)
				}
			}
			report.Results = append(report.Results, er)
		}
	}

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	fmt.Fprintln(stdout, "=== Media Foundation H.264 Codec Matrix ===")
	fmt.Fprintf(stdout, "Enumerated %d encoder(s):\n", len(encs))
	for _, e := range encs {
		fmt.Fprintf(stdout, "  idx=%d hw=%v vendor=0x%04x async=%v name=%q\n", e.Index, e.Hardware, e.VendorID, e.Async, e.Name)
	}
	for _, r := range report.Results {
		if r.Err != "" {
			fmt.Fprintf(stdout, "  [%s] enc(idx=%d hw=%v ven=0x%04x) ERROR: %s\n", r.Profile, r.Encoder.Index, r.Encoder.Hardware, r.Encoder.VendorID, r.Err)
			continue
		}
		fmt.Fprintf(stdout, "  [%s] ENC idx=%d hw=%v ven=0x%04x async=%v frames=%d avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms first=%.2fms idrs=%d forceIDR=%v rawPS=%v outPS=%v bps=%d pdh=(enc=%.1f%% dec=%.1f%% ok=%v)\n",
			r.Profile, r.Encoder.Index, r.Encoder.Hardware, r.Encoder.VendorID, r.Encoder.Async,
			r.FramesOut, r.StatsMs.AvgMs, r.StatsMs.P50Ms, r.StatsMs.P95Ms, r.StatsMs.MaxMs, r.FirstIDRMs,
			r.IDRs, r.ForceIDROK, r.RawParamsAll, r.OutParamsAll, r.ActualBps, r.PDHEncPct, r.PDHDecPct, r.PDHOK)
		for _, d := range r.Decoders {
			if d.Err != "" {
				fmt.Fprintf(stdout, "      DEC(%s) ERROR: %s\n", d.Mode, d.Err)
				continue
			}
			fmt.Fprintf(stdout, "      DEC(%s->%s) d3dMgr=%v accelFlag=%d dxgi=%d sys=%d coded=%dx%d vis=%dx%d crop=(%d,%d) stride=%d prime=%d avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms psnr=%.1fdB b8Green=%v(d=%.2f) pdh=(enc=%.1f%% dec=%.1f%%)\n",
				d.Mode, d.Info.ActiveBackend, d.Info.D3DManagerBound, d.Info.H264AccelFlagVal,
				d.Info.DXGIOutputFrames, d.Info.SysMemOutputFrames,
				d.Info.CodedWidth, d.Info.CodedHeight, d.Info.VisibleWidth, d.Info.VisibleHeight,
				d.Info.CropX, d.Info.CropY, d.Info.Stride, d.PrimingFrames,
				d.StatsMs.AvgMs, d.StatsMs.P50Ms, d.StatsMs.P95Ms, d.StatsMs.MaxMs,
				d.Quality.LumaPSNR, d.Quality.Bottom8LooksGreen, d.Quality.Bottom8GreenDelta,
				d.PDHEncPct, d.PDHDecPct)
		}
	}
	return nil
}

func runYUVRenderCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("yuv-render", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dur := fs.Duration("duration", 10*time.Second, "Render soak duration (use 10m for full acceptance)")
	fps := fs.Int("fps", 15, "Target UpdateYUV frame rate")
	w := fs.Int("w", 1920, "Frame width")
	h := fs.Int("h", 1080, "Frame height")
	headless := fs.Bool("headless", true, "Run headless ui.NewTester soak (set -headless=false for native GPU window)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// Prepare 2 alternating NV12 frames (with non-green magenta footer strip).
	var frA, frB screenshare.NV12Frame
	screenshare.ConvertRGBAToNV12Fused(makePatternRGBA(*w, *h, 0), *w, *h, &frA)
	screenshare.ConvertRGBAToNV12Fused(makePatternRGBA(*w, *h, 23), *w, *h, &frB)

	tb := screenshare.NewTripleBuffer()
	var mStart, mMid, mEnd runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&mStart)
	start := time.Now()
	interval := time.Second / time.Duration(max(*fps, 1))
	deadline := start.Add(*dur)

	if *headless {
		bm := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
		tt := ui.NewTester(func() { ui.Image(bm) }, float32(*w), float32(*h))
		defer tt.Close()

		var updDurs []time.Duration
		idx := 0
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		midCaptured := false
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				goto doneHeadless
			case <-ticker.C:
			}
			src := &frA
			if idx%2 == 1 {
				src = &frB
			}
			wr := tb.AcquireWrite(*w, *h)
			wr.CopyFrom(src)
			tb.Publish()
			disp, ok := tb.AcquireDisplay()
			if ok {
				t0 := time.Now()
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
				updDurs = append(updDurs, time.Since(t0))
			}
			idx++
			if !midCaptured && time.Since(start) >= *dur/2 {
				runtime.GC()
				runtime.ReadMemStats(&mMid)
				midCaptured = true
			}
		}
	doneHeadless:
		img := tt.Image()
		c := img.RGBAAt(*w/2, *h-4)
		greenBad := c.G > c.R || c.G > c.B || c.R < 150 || c.B < 150
		runtime.GC()
		runtime.ReadMemStats(&mEnd)
		pres, drop := tb.Stats()
		st := screenshare.SummarizeDurations(updDurs)
		fmt.Fprintf(stdout, "=== ui.Bitmap.UpdateYUV Soak (headless CPU raster) ===\n")
		fmt.Fprintf(stdout, "  size=%dx%d dur=%.2fs frames=%d droppedOld=%d avg=%.2fms p95=%.2fms max=%.2fms\n",
			*w, *h, time.Since(start).Seconds(), pres, drop, st.AvgMs, st.P95Ms, st.MaxMs)
		fmt.Fprintf(stdout, "  heapInUse: start=%.2fMB mid=%.2fMB end=%.2fMB (delta=%.2fMB) gc=%d\n",
			mb(mStart.HeapInuse), mb(mMid.HeapInuse), mb(mEnd.HeapInuse),
			mb(mEnd.HeapInuse)-mb(mStart.HeapInuse), mEnd.NumGC-mStart.NumGC)
		fmt.Fprintf(stdout, "  bottomPixel=(R=%d G=%d B=%d) greenBorder=%v\n", c.R, c.G, c.B, greenBad)
		if greenBad {
			return fmt.Errorf("bottom pixel looks green: %+v", c)
		}
		return nil
	}

	// Native GPU window soak via mygo (D3D11 NV12 upload on Windows).
	bm := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	var updDurs []time.Duration
	var runErr error
	mygo.App.OnReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:  "WeSpeak Phase 0 YUV Soak",
			Width:  960,
			Height: 540,
			Content: ui.View(func() {
				ui.Image(bm)
			}),
		})
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			idx := 0
			midCaptured := false
			for time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					goto finish
				case <-ticker.C:
				}
				src := &frA
				if idx%2 == 1 {
					src = &frB
				}
				wr := tb.AcquireWrite(*w, *h)
				wr.CopyFrom(src)
				tb.Publish()
				win.Update(func() {
					disp, ok := tb.AcquireDisplay()
					if !ok {
						return
					}
					t0 := time.Now()
					bm.UpdateYUV(&ui.YUVImage{
						Format:    ui.NV12,
						Width:     disp.Width,
						Height:    disp.Height,
						Planes:    [3][]byte{disp.Y, disp.UV},
						Strides:   [3]int{disp.YStride, disp.UVStride},
						Matrix:    ui.BT709,
						FullRange: false,
					})
					updDurs = append(updDurs, time.Since(t0))
				})
				idx++
				if !midCaptured && time.Since(start) >= *dur/2 {
					runtime.GC()
					runtime.ReadMemStats(&mMid)
					midCaptured = true
				}
			}
		finish:
			win.Update(func() {
				win.Close()
				mygo.App.Quit()
			})
		}()
	})
	if err := mygo.App.Run(); err != nil {
		runErr = err
	}
	runtime.GC()
	runtime.ReadMemStats(&mEnd)
	pres, drop := tb.Stats()
	st := screenshare.SummarizeDurations(updDurs)
	fmt.Fprintf(stdout, "=== ui.Bitmap.UpdateYUV Soak (native GPU window) ===\n")
	fmt.Fprintf(stdout, "  size=%dx%d dur=%.2fs frames=%d droppedOld=%d updateAvg=%.2fms p95=%.2fms max=%.2fms\n",
		*w, *h, time.Since(start).Seconds(), pres, drop, st.AvgMs, st.P95Ms, st.MaxMs)
	fmt.Fprintf(stdout, "  heapInUse: start=%.2fMB mid=%.2fMB end=%.2fMB (delta=%.2fMB) gc=%d\n",
		mb(mStart.HeapInuse), mb(mMid.HeapInuse), mb(mEnd.HeapInuse),
		mb(mEnd.HeapInuse)-mb(mStart.HeapInuse), mEnd.NumGC-mStart.NumGC)
	return runErr
}

func mb(b uint64) float64 { return float64(b) / (1024 * 1024) }

func parseFPSList(s string) []int {
	var out []int
	cur := 0
	have := false
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if have && cur > 0 {
				out = append(out, cur)
			}
			cur = 0
			have = false
			continue
		}
		if s[i] >= '0' && s[i] <= '9' {
			cur = cur*10 + int(s[i]-'0')
			have = true
		}
	}
	if len(out) == 0 {
		return []int{15, 30}
	}
	return out
}
