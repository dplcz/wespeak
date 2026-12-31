package theme

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
)

// WCAG relative luminance for opaque sRGB colors.
func luminance(c s.Color) float64 {
	linear := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

func TestDesktopContrast(t *testing.T) {
	for _, p := range []*Palette{ForDark(false), ForDark(true)} {
		check := func(fg, bg s.Color) {
			t.Helper()
			a, b := luminance(fg), luminance(bg)
			ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05)
			if fg.A != 255 || bg.A != 255 || ratio < 4.5 {
				t.Errorf("dark=%t fg=%v bg=%v contrast=%.2f, want opaque colors with at least 4.5:1", p.Dark, fg, bg, ratio)
			}
		}
		for _, bg := range []s.Color{p.Base, p.Surface, p.Rail, p.Elevated, p.Hover, p.Pressed, p.Selected} {
			for _, fg := range []s.Color{p.Text, p.TextSecondary, p.TextMuted, p.Accent} {
				check(fg, bg)
			}
		}
		for _, bg := range []s.Color{p.Accent, p.AccentHover, p.UI.AccentPressed, p.UI.InactiveAccent} {
			check(p.AccentText, bg)
		}
	}
}
