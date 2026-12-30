//go:build windows && (amd64 || arm64)

package screenshare

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/screencapture"
	"golang.org/x/sys/windows"
)

var procIsIconic = windows.NewLazySystemDLL("user32.dll").NewProc("IsIconic")

type mygoCapturer struct {
	rec      *screencapture.Recording
	framesCh chan CapturedFrame
	isWindow bool
	hwnd     uintptr
}

func (c *mygoCapturer) Frames() <-chan CapturedFrame { return c.framesCh }
func (c *mygoCapturer) Err() error                   { return c.rec.Err() }
func (c *mygoCapturer) Stop() error                  { return c.rec.Stop() }

func (c *mygoCapturer) IsMinimized() bool {
	if !c.isWindow || c.hwnd == 0 {
		return false
	}
	r, _, _ := procIsIconic.Call(c.hwnd)
	return r != 0
}

func safeDisplays() (out []mygo.Display) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	return mygo.Screen.Displays()
}

// ListCaptureSources enumerates selectable monitors (primary first) and visible titled windows.
func ListCaptureSources(ctx context.Context) ([]CaptureSource, error) {
	var sources []CaptureSource
	displays := safeDisplays()
	if len(displays) == 0 {
		sources = append(sources, CaptureSource{
			ID:       0,
			IsWindow: false,
			Title:    "主屏幕",
			Primary:  true,
		})
	} else {
		for i, d := range displays {
			title := strings.TrimSpace(d.Label)
			if title == "" {
				if d.Primary || i == 0 {
					title = "主屏幕"
				} else {
					title = fmt.Sprintf("屏幕 %d", i+1)
				}
			}
			w := int(float64(d.Bounds.Width) * d.ScaleFactor)
			h := int(float64(d.Bounds.Height) * d.ScaleFactor)
			if w <= 0 {
				w = d.Bounds.Width
			}
			if h <= 0 {
				h = d.Bounds.Height
			}
			sources = append(sources, CaptureSource{
				ID:       uint64(d.ID),
				IsWindow: false,
				Title:    title,
				Width:    w,
				Height:   h,
				Primary:  d.Primary || i == 0,
			})
		}
	}

	if wins, err := screencapture.Windows(ctx); err == nil {
		for _, w := range wins {
			title := strings.TrimSpace(w.Title)
			if title == "" {
				continue
			}
			sources = append(sources, CaptureSource{
				ID:       w.ID,
				IsWindow: true,
				Title:    title,
				App:      strings.TrimSpace(w.App),
				Width:    w.Bounds.Width,
				Height:   w.Bounds.Height,
			})
		}
	}
	return sources, nil
}

// StartLiveCapture starts a Windows.Graphics.Capture session via mygo/plugins/screencapture.
func StartLiveCapture(ctx context.Context, isWindow bool, sourceID uint64, fps int, hideCursor bool) (Capturer, error) {
	if fps <= 0 {
		fps = 15
	}
	var src screencapture.Source
	if isWindow {
		src = screencapture.WindowSource(sourceID)
	} else if sourceID != 0 {
		src = screencapture.DisplaySource(int64(sourceID))
	}
	rec, err := screencapture.Record(ctx, src, screencapture.Options{
		FrameRate:  fps,
		HideCursor: hideCursor,
	})
	if err != nil {
		return nil, err
	}
	c := &mygoCapturer{
		rec:      rec,
		framesCh: make(chan CapturedFrame, 2),
		isWindow: isWindow,
		hwnd:     uintptr(sourceID),
	}
	go func() {
		defer close(c.framesCh)
		for f := range rec.Frames() {
			cf := CapturedFrame{Image: f.Image}
			// Keep newest frame without blocking WGC delivery.
			for {
				select {
				case c.framesCh <- cf:
					goto next
				default:
				}
				select {
				case <-c.framesCh:
				default:
				}
			}
		next:
		}
	}()
	return c, nil
}
