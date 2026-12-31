package components

import (
	"image"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func makeMagentaNV12(w, h int) *ui.YUVImage {
	y := make([]byte, w*h)
	uv := make([]byte, w*(h/2))
	for i := range y {
		y[i] = 105
	}
	for i := 0; i < len(uv); i += 2 {
		uv[i] = 212   // Cb
		uv[i+1] = 234 // Cr -> bright magenta
	}
	return &ui.YUVImage{
		Format:    ui.NV12,
		Width:     w,
		Height:    h,
		Planes:    [3][]byte{y, uv, nil},
		Strides:   [3]int{w, w, 0},
		Matrix:    ui.BT709,
		FullRange: false,
	}
}

func measureVideoBounds(img *image.RGBA) (minX, minY, maxX, maxY int, found bool) {
	b := img.Bounds()
	minX, minY = b.Max.X, b.Max.Y
	maxX, maxY = -1, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 120 && c.B > 120 && c.G < 80 {
				found = true
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	return
}

func TestScreenCanvasFitScalesWithPopoutWindow(t *testing.T) {
	const toolbarH = 36
	src := makeMagentaNV12(320, 180) // 16:9

	cases := []struct {
		name      string
		winW      int
		winH      int
		fit       ui.Fit
		wantW     int
		wantH     int
		tolerance int
	}{
		{"contain_wide_short", 1200, 400 + toolbarH, ui.Contain, 711, 400, 6},
		{"contain_narrow_tall", 480, 700 + toolbarH, ui.Contain, 480, 270, 6},
		{"contain_enlarge", 960, 540 + toolbarH, ui.Contain, 960, 540, 6},
		{"scaledown_keeps_native", 960, 540 + toolbarH, ui.ScaleDown, 320, 180, 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
			bmp.UpdateYUV(src)
			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(12, 13, 16, 1))).Children(func() {
					ui.DynamicOn(func() int { return 1 }, func(_ int) {
						ui.Box().Style(s.Width(s.Fill), s.Height(toolbarH))
						ui.Box().Style(
							s.Width(s.Fill),
							s.Grow(1),
							s.MinWidth(0),
							s.MinHeight(0),
							s.Overflow(s.Clip),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
							ui.DynamicOn(func() string { return "video" }, func(_ string) {
								ui.Image(bmp).Fit(tc.fit).Style(
									s.Width(s.Fill),
									s.Height(s.Fill),
									s.MinWidth(0),
									s.MinHeight(0),
								)
							})
						})
					})
				})
			}, float32(tc.winW), float32(tc.winH))
			defer tt.Close()
			tt.Frame()

			x0, y0, x1, y1, ok := measureVideoBounds(tt.Image())
			if !ok {
				t.Fatalf("no magenta video pixels rendered")
			}
			gotW := x1 - x0 + 1
			gotH := y1 - y0 + 1
			abs := func(v int) int {
				if v < 0 {
					return -v
				}
				return v
			}
			if abs(gotW-tc.wantW) > tc.tolerance || abs(gotH-tc.wantH) > tc.tolerance {
				t.Fatalf("rendered video %dx%d (bounds %d,%d..%d,%d), want ~%dx%d", gotW, gotH, x0, y0, x1, y1, tc.wantW, tc.wantH)
			}
		})
	}
}
