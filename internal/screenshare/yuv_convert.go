//go:build !android && !ios

package screenshare

import (
	"image"
	"sync"
)

// FitEvenSize computes even dimensions <= (maxW, maxH) preserving aspect ratio without upscaling.
func FitEvenSize(srcW, srcH, maxW, maxH int) (dstW, dstH int) {
	if srcW <= 0 || srcH <= 0 {
		return 2, 2
	}
	if maxW <= 0 || maxH <= 0 {
		w, h := srcW&^1, srcH&^1
		if w < 2 {
			w = 2
		}
		if h < 2 {
			h = 2
		}
		return w, h
	}
	if srcW <= maxW && srcH <= maxH {
		w, h := srcW&^1, srcH&^1
		if w < 2 {
			w = 2
		}
		if h < 2 {
			h = 2
		}
		return w, h
	}
	// Compare srcW/maxW vs srcH/maxH in integer math.
	if int64(srcW)*int64(maxH) >= int64(srcH)*int64(maxW) {
		dstW = maxW &^ 1
		dstH = int(int64(srcH)*int64(dstW)/int64(srcW)) &^ 1
	} else {
		dstH = maxH &^ 1
		dstW = int(int64(srcW)*int64(dstH)/int64(srcH)) &^ 1
	}
	if dstW < 2 {
		dstW = 2
	}
	if dstH < 2 {
		dstH = 2
	}
	return dstW, dstH
}

// rgbToBT709Limited converts sRGB (0..255) into BT.709 video-range Y (16..235), Cb/Cr (16..240).
func rgbToBT709Limited(r, g, b int) (y, cb, cr byte) {
	yv := 16 + ((47*r + 157*g + 16*b + 128) >> 8)
	if yv < 16 {
		yv = 16
	} else if yv > 235 {
		yv = 235
	}
	uv := 128 + ((-25*r - 87*g + 112*b + 128) >> 8)
	if uv < 16 {
		uv = 16
	} else if uv > 240 {
		uv = 240
	}
	vv := 128 + ((112*r - 102*g - 10*b + 128) >> 8)
	if vv < 16 {
		vv = 16
	} else if vv > 240 {
		vv = 240
	}
	return byte(yv), byte(uv), byte(vv)
}

func rgbToYBT709(r, g, b int) byte {
	yv := 16 + ((47*r + 157*g + 16*b + 128) >> 8)
	if yv < 16 {
		return 16
	}
	if yv > 235 {
		return 235
	}
	return byte(yv)
}

// ConvertRGBAToNV12Fused performs single-pass fused scaling (with aspect-preserving letterbox
// into dstW×dstH) and RGBA -> NV12 BT.709 limited-range conversion with zero heap allocations
// once dst is sized. Both dstW and dstH are rounded down to even numbers.
func ConvertRGBAToNV12Fused(src *image.RGBA, dstW, dstH int, dst *NV12Frame) {
	dstW &^= 1
	dstH &^= 1
	if dstW < 2 {
		dstW = 2
	}
	if dstH < 2 {
		dstH = 2
	}
	dst.Ensure(dstW, dstH)

	srcBounds := src.Bounds()
	srcW := srcBounds.Dx()
	srcH := srcBounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		clear(dst.Y)
		for i := range dst.UV {
			dst.UV[i] = 128
		}
		return
	}

	// Fast exact-size path (no scaling math needed).
	if srcW == dstW && srcH == dstH {
		convertExactRGBAToNV12(src.Pix, src.Stride, dstW, dstH, dst.Y, dst.UV)
		return
	}

	// Compute centered letterbox rect inside dstW×dstH preserving aspect ratio.
	var fitW, fitH int
	if int64(srcW)*int64(dstH) >= int64(srcH)*int64(dstW) {
		fitW = dstW
		fitH = int(int64(srcH)*int64(dstW)/int64(srcW)) &^ 1
	} else {
		fitH = dstH
		fitW = int(int64(srcW)*int64(dstH)/int64(srcH)) &^ 1
	}
	if fitW < 2 {
		fitW = 2
	}
	if fitH < 2 {
		fitH = 2
	}
	offX := ((dstW - fitW) / 2) &^ 1
	offY := ((dstH - fitH) / 2) &^ 1

	// Fill black bars only when letterboxing is actually active.
	if offX > 0 || offY > 0 || fitW < dstW || fitH < dstH {
		for i := range dst.Y {
			dst.Y[i] = 16
		}
		for i := range dst.UV {
			dst.UV[i] = 128
		}
	}

	// 16.16 fixed-point source coordinates for fused bilinear-like sampling (2x2 box for crisp text on downscale).
	pix := src.Pix
	stride := src.Stride
	stepX := (int64(srcW) << 16) / int64(fitW)
	stepY := (int64(srcH) << 16) / int64(fitH)
	maxSX := srcW - 1
	maxSY := srcH - 1
	downscale := srcW > fitW || srcH > fitH

	for by := 0; by < fitH; by += 2 {
		sy0f := int64(by) * stepY
		sy1f := int64(by+1) * stepY
		sy0 := int(sy0f >> 16)
		sy1 := int(sy1f >> 16)
		if sy0 > maxSY {
			sy0 = maxSY
		}
		if sy1 > maxSY {
			sy1 = maxSY
		}
		// Secondary sample row for 2x2 area filter when downscaling >= 1.5x.
		sy0b := sy0
		sy1b := sy1
		if downscale {
			if sy0b+1 <= maxSY {
				sy0b++
			}
			if sy1b+1 <= maxSY {
				sy1b++
			}
		}

		row0Off := sy0 * stride
		row1Off := sy1 * stride
		row0bOff := sy0b * stride
		row1bOff := sy1b * stride

		dy0 := offY + by
		dy1 := dy0 + 1
		yRow0 := dst.Y[dy0*dstW : dy0*dstW+dstW]
		yRow1 := dst.Y[dy1*dstW : dy1*dstW+dstW]
		uvRow := dst.UV[(dy0>>1)*dstW : (dy0>>1)*dstW+dstW]

		sxf := int64(0)
		for bx := 0; bx < fitW; bx += 2 {
			sx0 := int(sxf >> 16)
			sxf += stepX
			sx1 := int(sxf >> 16)
			sxf += stepX
			if sx0 > maxSX {
				sx0 = maxSX
			}
			if sx1 > maxSX {
				sx1 = maxSX
			}

			dx0 := offX + bx
			dx1 := dx0 + 1

			if !downscale {
				p00 := row0Off + sx0*4
				p01 := row0Off + sx1*4
				p10 := row1Off + sx0*4
				p11 := row1Off + sx1*4

				r00, g00, b00 := int(pix[p00]), int(pix[p00+1]), int(pix[p00+2])
				r01, g01, b01 := int(pix[p01]), int(pix[p01+1]), int(pix[p01+2])
				r10, g10, b10 := int(pix[p10]), int(pix[p10+1]), int(pix[p10+2])
				r11, g11, b11 := int(pix[p11]), int(pix[p11+1]), int(pix[p11+2])

				yRow0[dx0] = rgbToYBT709(r00, g00, b00)
				yRow0[dx1] = rgbToYBT709(r01, g01, b01)
				yRow1[dx0] = rgbToYBT709(r10, g10, b10)
				yRow1[dx1] = rgbToYBT709(r11, g11, b11)

				ra := (r00 + r01 + r10 + r11 + 2) >> 2
				ga := (g00 + g01 + g10 + g11 + 2) >> 2
				ba := (b00 + b01 + b10 + b11 + 2) >> 2
				_, cb, cr := rgbToBT709Limited(ra, ga, ba)
				uvRow[dx0] = cb
				uvRow[dx1] = cr
				continue
			}

			// Downscale 2x2 average per output luma sample keeps crisp UI/code strokes.
			sx0b := sx0
			sx1b := sx1
			if sx0b+1 <= maxSX {
				sx0b++
			}
			if sx1b+1 <= maxSX {
				sx1b++
			}

			p00a := row0Off + sx0*4
			p00b := row0Off + sx0b*4
			p00c := row0bOff + sx0*4
			p00d := row0bOff + sx0b*4
			r00 := (int(pix[p00a]) + int(pix[p00b]) + int(pix[p00c]) + int(pix[p00d]) + 2) >> 2
			g00 := (int(pix[p00a+1]) + int(pix[p00b+1]) + int(pix[p00c+1]) + int(pix[p00d+1]) + 2) >> 2
			b00 := (int(pix[p00a+2]) + int(pix[p00b+2]) + int(pix[p00c+2]) + int(pix[p00d+2]) + 2) >> 2

			p01a := row0Off + sx1*4
			p01b := row0Off + sx1b*4
			p01c := row0bOff + sx1*4
			p01d := row0bOff + sx1b*4
			r01 := (int(pix[p01a]) + int(pix[p01b]) + int(pix[p01c]) + int(pix[p01d]) + 2) >> 2
			g01 := (int(pix[p01a+1]) + int(pix[p01b+1]) + int(pix[p01c+1]) + int(pix[p01d+1]) + 2) >> 2
			b01 := (int(pix[p01a+2]) + int(pix[p01b+2]) + int(pix[p01c+2]) + int(pix[p01d+2]) + 2) >> 2

			p10a := row1Off + sx0*4
			p10b := row1Off + sx0b*4
			p10c := row1bOff + sx0*4
			p10d := row1bOff + sx0b*4
			r10 := (int(pix[p10a]) + int(pix[p10b]) + int(pix[p10c]) + int(pix[p10d]) + 2) >> 2
			g10 := (int(pix[p10a+1]) + int(pix[p10b+1]) + int(pix[p10c+1]) + int(pix[p10d+1]) + 2) >> 2
			b10 := (int(pix[p10a+2]) + int(pix[p10b+2]) + int(pix[p10c+2]) + int(pix[p10d+2]) + 2) >> 2

			p11a := row1Off + sx1*4
			p11b := row1Off + sx1b*4
			p11c := row1bOff + sx1*4
			p11d := row1bOff + sx1b*4
			r11 := (int(pix[p11a]) + int(pix[p11b]) + int(pix[p11c]) + int(pix[p11d]) + 2) >> 2
			g11 := (int(pix[p11a+1]) + int(pix[p11b+1]) + int(pix[p11c+1]) + int(pix[p11d+1]) + 2) >> 2
			b11 := (int(pix[p11a+2]) + int(pix[p11b+2]) + int(pix[p11c+2]) + int(pix[p11d+2]) + 2) >> 2

			yRow0[dx0] = rgbToYBT709(r00, g00, b00)
			yRow0[dx1] = rgbToYBT709(r01, g01, b01)
			yRow1[dx0] = rgbToYBT709(r10, g10, b10)
			yRow1[dx1] = rgbToYBT709(r11, g11, b11)

			ra := (r00 + r01 + r10 + r11 + 2) >> 2
			ga := (g00 + g01 + g10 + g11 + 2) >> 2
			ba := (b00 + b01 + b10 + b11 + 2) >> 2
			_, cb, cr := rgbToBT709Limited(ra, ga, ba)
			uvRow[dx0] = cb
			uvRow[dx1] = cr
		}
	}
}

func convertExactRGBAToNV12(pix []byte, stride, w, h int, yPlane, uvPlane []byte) {
	for y := 0; y < h; y += 2 {
		s0 := pix[y*stride : y*stride+w*4]
		s1 := pix[(y+1)*stride : (y+1)*stride+w*4]
		y0 := yPlane[y*w : y*w+w]
		y1 := yPlane[(y+1)*w : (y+1)*w+w]
		uv := uvPlane[(y>>1)*w : (y>>1)*w+w]
		for x := 0; x < w; x += 2 {
			i := x * 4
			r00, g00, b00 := int(s0[i]), int(s0[i+1]), int(s0[i+2])
			r01, g01, b01 := int(s0[i+4]), int(s0[i+5]), int(s0[i+6])
			r10, g10, b10 := int(s1[i]), int(s1[i+1]), int(s1[i+2])
			r11, g11, b11 := int(s1[i+4]), int(s1[i+5]), int(s1[i+6])

			y0[x] = rgbToYBT709(r00, g00, b00)
			y0[x+1] = rgbToYBT709(r01, g01, b01)
			y1[x] = rgbToYBT709(r10, g10, b10)
			y1[x+1] = rgbToYBT709(r11, g11, b11)

			ra := (r00 + r01 + r10 + r11 + 2) >> 2
			ga := (g00 + g01 + g10 + g11 + 2) >> 2
			ba := (b00 + b01 + b10 + b11 + 2) >> 2
			_, cb, cr := rgbToBT709Limited(ra, ga, ba)
			uv[x] = cb
			uv[x+1] = cr
		}
	}
}

// TripleBuffer provides lock-safe drop-oldest handoff between the decoder goroutine
// and the UI thread holding the currently displayed frame slices for ui.Bitmap.UpdateYUV.
type TripleBuffer struct {
	mu          sync.Mutex
	slots       [3]NV12Frame
	displayed   int
	pending     int
	writing     int
	hasPending  bool
	droppedOld  uint64
	presented   uint64
}

// NewTripleBuffer initializes the three-slot NV12 buffer pool.
func NewTripleBuffer() *TripleBuffer {
	return &TripleBuffer{
		displayed: 0,
		pending:   1,
		writing:   2,
	}
}

// AcquireWrite returns the exclusive decoder write buffer.
func (tb *TripleBuffer) AcquireWrite(w, h int) *NV12Frame {
	tb.mu.Lock()
	idx := tb.writing
	tb.mu.Unlock()
	f := &tb.slots[idx]
	f.Ensure(w, h)
	return f
}

// Publish promotes the write buffer to pending (dropping any unconsumed pending frame).
func (tb *TripleBuffer) Publish() {
	tb.mu.Lock()
	if tb.hasPending {
		tb.droppedOld++
	}
	tb.pending, tb.writing = tb.writing, tb.pending
	tb.hasPending = true
	tb.mu.Unlock()
}

// AcquireDisplay swaps pending into displayed for UI UpdateYUV consumption.
// Returns (nil, false) when no new frame is waiting.
func (tb *TripleBuffer) AcquireDisplay() (*NV12Frame, bool) {
	tb.mu.Lock()
	if !tb.hasPending {
		tb.mu.Unlock()
		return nil, false
	}
	tb.displayed, tb.pending = tb.pending, tb.displayed
	tb.hasPending = false
	tb.presented++
	idx := tb.displayed
	tb.mu.Unlock()
	return &tb.slots[idx], true
}

// Stats returns (presented, droppedOld).
func (tb *TripleBuffer) Stats() (presented, droppedOld uint64) {
	tb.mu.Lock()
	p, d := tb.presented, tb.droppedOld
	tb.mu.Unlock()
	return p, d
}
