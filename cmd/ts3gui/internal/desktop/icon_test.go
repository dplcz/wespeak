package desktop

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

func TestAppIconPNGIsValid256TransparentBadge(t *testing.T) {
	raw := AppIconPNG()
	if len(raw) == 0 {
		t.Fatal("AppIconPNG returned empty bytes")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode AppIconPNG: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 256 || bounds.Dy() != 256 {
		t.Fatalf("AppIconPNG size = %dx%d, want 256x256", bounds.Dx(), bounds.Dy())
	}

	// Outer corner must be fully transparent.
	_, _, _, cornerA := img.At(0, 0).RGBA()
	if cornerA != 0 {
		t.Fatalf("expected transparent corner at (0,0), got alpha=%d", cornerA)
	}

	// Center of middle soundwave bar must be opaque white.
	cr, cg, cb, ca := img.At(128, 128).RGBA()
	if cr != 0xffff || cg != 0xffff || cb != 0xffff || ca != 0xffff {
		t.Fatalf("expected white center bar at (128,128), got rgba=(%d,%d,%d,%d)", cr, cg, cb, ca)
	}

	// Background badge area must be opaque blue (B > R).
	br, _, bb, ba := img.At(40, 128).RGBA()
	if ba != 0xffff || bb <= br {
		t.Fatalf("expected opaque blue badge at (40,128), got r=%d b=%d a=%d", br, bb, ba)
	}
}

func TestAppIconICOIsValidMultiSizeICO(t *testing.T) {
	raw := AppIconICO()
	if len(raw) < 6+16*7 {
		t.Fatalf("AppIconICO too small: %d bytes", len(raw))
	}
	reserved := binary.LittleEndian.Uint16(raw[0:2])
	typ := binary.LittleEndian.Uint16(raw[2:4])
	count := binary.LittleEndian.Uint16(raw[4:6])
	if reserved != 0 || typ != 1 || count != 7 {
		t.Fatalf("unexpected ICO header: reserved=%d type=%d count=%d", reserved, typ, count)
	}
}
