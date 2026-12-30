//go:build windows && (amd64 || arm64)

package screenshare

import (
	"context"
	"fmt"
	"image"
	"runtime"
	"time"

	"github.com/egoist/mygo/plugins/screencapture"
)

// CaptureResult summarizes a timed mygo/plugins/screencapture + fused RGBA->NV12 run.
type CaptureResult struct {
	SrcWidth       int          `json:"srcWidth"`
	SrcHeight      int          `json:"srcHeight"`
	DstWidth       int          `json:"dstWidth"`
	DstHeight      int          `json:"dstHeight"`
	TargetFPS      int          `json:"targetFps"`
	Duration       time.Duration `json:"-"`
	DurationSec    float64      `json:"durationSec"`
	FramesReceived int          `json:"framesReceived"`
	EffectiveFPS   float64      `json:"effectiveFps"`
	ConvertStats   LatencyStats `json:"convertStatsMs"`
	FrameGapStats  LatencyStats `json:"frameGapStatsMs"`
	ProcessCPUMs   float64      `json:"processCpuMs"`
	ProcessCPUPct  float64      `json:"processCpuPctOneCore"`
	TotalAllocMB   float64      `json:"totalAllocMB"`
	NumGC          uint32       `json:"numGC"`
	GCPauseTotalMs float64      `json:"gcPauseTotalMs"`
	StaticNote     string       `json:"staticNote,omitempty"`
}

// CapturePrimaryDisplay records the primary monitor via mygo/plugins/screencapture,
// runs fused RGBA -> NV12 (BT.709 limited range) into a reused buffer, and reports CPU/GC stats.
func CapturePrimaryDisplay(ctx context.Context, targetFPS int, dur time.Duration, dstMaxW, dstMaxH int) (*CaptureResult, *image.RGBA, error) {
	if targetFPS <= 0 {
		targetFPS = 15
	}
	if dur <= 0 {
		dur = 3 * time.Second
	}

	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)
	cpuBefore := ProcessCPUTime()
	start := time.Now()

	capCtx, cancel := context.WithTimeout(ctx, dur)
	defer cancel()

	rec, err := screencapture.Record(capCtx, screencapture.Source{}, screencapture.Options{
		FrameRate: targetFPS,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("screencapture.Record: %w", err)
	}
	defer rec.Stop()

	res := &CaptureResult{
		TargetFPS: targetFPS,
	}
	var nv12 NV12Frame
	var convDurs []time.Duration
	var gapDurs []time.Duration
	var lastFrameAt time.Duration
	var lastImg *image.RGBA

	for f := range rec.Frames() {
		if f.Image == nil {
			continue
		}
		if res.FramesReceived == 0 {
			b := f.Image.Bounds()
			res.SrcWidth = b.Dx()
			res.SrcHeight = b.Dy()
			res.DstWidth, res.DstHeight = FitEvenSize(res.SrcWidth, res.SrcHeight, dstMaxW, dstMaxH)
		} else {
			gapDurs = append(gapDurs, f.Time-lastFrameAt)
		}
		lastFrameAt = f.Time
		lastImg = f.Image

		t0 := time.Now()
		ConvertRGBAToNV12Fused(f.Image, res.DstWidth, res.DstHeight, &nv12)
		convDurs = append(convDurs, time.Since(t0))
		res.FramesReceived++
	}
	if err := rec.Err(); err != nil {
		return nil, lastImg, fmt.Errorf("screencapture stream error: %w", err)
	}

	elapsed := time.Since(start)
	cpuAfter := ProcessCPUTime()
	runtime.ReadMemStats(&mAfter)

	res.Duration = elapsed
	res.DurationSec = elapsed.Seconds()
	if elapsed > 0 {
		res.EffectiveFPS = float64(res.FramesReceived) / elapsed.Seconds()
		cpuDur := cpuAfter - cpuBefore
		res.ProcessCPUMs = float64(cpuDur) / float64(time.Millisecond)
		res.ProcessCPUPct = (cpuDur.Seconds() / elapsed.Seconds()) * 100.0
	}
	res.ConvertStats = SummarizeDurations(convDurs)
	res.FrameGapStats = SummarizeDurations(gapDurs)
	res.TotalAllocMB = float64(mAfter.TotalAlloc-mBefore.TotalAlloc) / (1024 * 1024)
	res.NumGC = mAfter.NumGC - mBefore.NumGC
	res.GCPauseTotalMs = float64(mAfter.PauseTotalNs-mBefore.PauseTotalNs) / float64(time.Millisecond)
	if res.FramesReceived == 0 {
		res.StaticNote = "0 frames emitted (WGC is event-driven: static screen produces 0 frames)"
	}
	return res, lastImg, nil
}
