package desktop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

var (
	appIconOnce    sync.Once
	appIconPNG     []byte
	appIconICOOnce sync.Once
	appIconICO     []byte
)

// AppIconPNG returns a crisp 256x256 transparent-background PNG emblem in the Calm Studio
// cobalt blue palette with a 3-bar white soundwave, used for the application window icon.
func AppIconPNG() []byte {
	appIconOnce.Do(func() {
		appIconPNG = renderAppIconPNG(256)
	})
	return appIconPNG
}

// AppIconICO returns a multi-resolution Windows .ico file (16, 24, 32, 48, 64, 128, 256)
// compatible with akavel/rsrc and Windows Explorer.
func AppIconICO() []byte {
	appIconICOOnce.Do(func() {
		sizes := []int{16, 24, 32, 48, 64, 128, 256}
		frames := make([][]byte, len(sizes))
		for i, sz := range sizes {
			if sz == 256 {
				frames[i] = AppIconPNG()
			} else {
				frames[i] = renderAppIconPNG(sz)
			}
		}
		appIconICO = encodeICO(sizes, frames)
	})
	return appIconICO
}

func encodeICO(sizes []int, pngFrames [][]byte) []byte {
	n := len(sizes)
	var buf bytes.Buffer
	// ICONDIR header (6 bytes): reserved=0, type=1 (ICO), count=n
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(n))

	// ICONDIRENTRY table (16 bytes each)
	offset := uint32(6 + 16*n)
	for i, sz := range sizes {
		dim := uint8(sz)
		if sz >= 256 {
			dim = 0 // 0 represents 256 in ICO format
		}
		dataLen := uint32(len(pngFrames[i]))
		buf.WriteByte(dim) // width
		buf.WriteByte(dim) // height
		buf.WriteByte(0)   // colorCount
		buf.WriteByte(0)   // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32)) // bitCount
		_ = binary.Write(&buf, binary.LittleEndian, dataLen)    // bytesInRes
		_ = binary.Write(&buf, binary.LittleEndian, offset)     // imageOffset
		offset += dataLen
	}

	for _, frame := range pngFrames {
		buf.Write(frame)
	}
	return buf.Bytes()
}

func renderAppIconPNG(size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fSize := float64(size)

	// Proportions matching the 32x32 tray emblem, scaled with smooth rounded pill bars.
	margin := fSize * (2.0 / 32.0)
	halfBox := (fSize - 2*margin) / 2.0
	center := fSize / 2.0
	boxRadius := fSize * (7.0 / 32.0)

	barHalfW := fSize * (13.0 / 256.0)
	bars := [3]struct {
		cx, cy, halfH float64
	}{
		{cx: fSize * (80.0 / 256.0), cy: center, halfH: fSize * (42.0 / 256.0)},
		{cx: center, cy: center, halfH: fSize * (72.0 / 256.0)},
		{cx: fSize * (176.0 / 256.0), cy: center, halfH: fSize * (42.0 / 256.0)},
	}

	// Cobalt blue vertical gradient (#4A92FC -> #2563EB)
	const (
		topR, topG, topB = 74.0, 146.0, 252.0
		botR, botG, botB = 37.0, 99.0, 235.0
	)

	// 4x4 supersampling for clean anti-aliased edges
	const ss = 4
	const invSS = 1.0 / float64(ss)
	const invSamples = 1.0 / float64(ss*ss)

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var accR, accG, accB, accA float64
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)*invSS
				t := (py - margin) / (fSize - 2*margin)
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				bgR := topR + (botR-topR)*t
				bgG := topG + (botG-topG)*t
				bgB := topB + (botB-topB)*t

				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)*invSS
					dBox := roundedRectSDF(px-center, py-center, halfBox, halfBox, boxRadius)
					if dBox > 0 {
						continue
					}

					r, g, b := bgR, bgG, bgB

					// Subtle inner highlight ring (2px wide at 256px)
					if dBox > -(fSize * (2.5 / 256.0)) && dBox <= -(fSize * (0.5 / 256.0)) {
						const hiA = 36.0 / 255.0
						r = r*(1-hiA) + 255*hiA
						g = g*(1-hiA) + 255*hiA
						b = b*(1-hiA) + 255*hiA
					}

					// Crisp white 3-bar soundwave
					for _, bar := range bars {
						if roundedRectSDF(px-bar.cx, py-bar.cy, barHalfW, bar.halfH, barHalfW) <= 0 {
							r, g, b = 255, 255, 255
							break
						}
					}

					accR += r
					accG += g
					accB += b
					accA += 255
				}
			}

			if accA > 0 {
				a := accA * invSamples
				// Un-premultiply RGB by sample coverage
				coverage := accA / 255.0
				img.SetNRGBA(x, y, color.NRGBA{
					R: clampByte(accR / coverage),
					G: clampByte(accG / coverage),
					B: clampByte(accB / coverage),
					A: clampByte(a),
				})
			}
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func roundedRectSDF(dx, dy, halfW, halfH, r float64) float64 {
	qx := math.Abs(dx) - (halfW - r)
	qy := math.Abs(dy) - (halfH - r)
	ox := math.Max(qx, 0)
	oy := math.Max(qy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(qx, qy), 0) - r
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
