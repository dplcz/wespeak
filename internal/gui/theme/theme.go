package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Desktop type scale. Use weight and color to distinguish labels from body copy.
const (
	SizeTitle = 20
	SizeBody  = 14
	SizeMeta  = 12
)

// ControlFeedback animates color alone. Native reduced-motion preferences
// apply without moving text or delaying hit-testing.
var ControlFeedback = s.Of(
	s.Cursor(s.CursorPointer),
	s.Hover(s.Background(s.Palette.SurfaceHover)),
	s.Pressed(s.Background(s.Palette.SurfacePressed)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
	}),
)

// Mode represents the user-selected appearance preference.
type Mode string

const (
	ModeSystem Mode = "system"
	ModeDark   Mode = "dark"
	ModeLight  Mode = "light"
)

// Palette defines the semantic colors for both dark and light modes.
type Palette struct {
	Dark bool

	// Canvas elevation hierarchy
	Base     s.Color
	Rail     s.Color
	Surface  s.Color
	Elevated s.Color
	Overlay  s.Color
	Hover    s.Color
	Pressed  s.Color
	Selected s.Color

	// Borders and dividers
	Border       s.Color
	BorderSubtle s.Color

	// Typography
	Text          s.Color
	TextSecondary s.Color
	TextMuted     s.Color

	// Brand & semantic acoustic colors
	Accent        s.Color
	AccentHover   s.Color
	AccentSoft    s.Color
	AccentText    s.Color
	Talking       s.Color
	TalkingSoft   s.Color
	Whisper       s.Color
	WhisperSoft   s.Color
	Danger        s.Color
	DangerSoft    s.Color
	Encrypted     s.Color
	EncryptedSoft s.Color
	Away          s.Color
	AwaySoft      s.Color
	IdleDot       s.Color

	// Meters & charts
	MeterTrack     s.Color
	MeterNoise     s.Color
	MeterThreshold s.Color
	MeterPeak      s.Color

	// Underlying mygo/ui Theme
	UI *ui.Theme
}

var (
	darkPalette  = buildDarkPalette()
	lightPalette = buildLightPalette()
)

// ForDark returns the active palette for dark or light mode.
func ForDark(dark bool) *Palette {
	if dark {
		return darkPalette
	}
	return lightPalette
}

// ResolveDark decides whether dark appearance should be used given preference and system dark state.
func ResolveDark(mode Mode, systemDark bool) bool {
	switch mode {
	case ModeDark:
		return true
	case ModeLight:
		return false
	default:
		return systemDark
	}
}

func buildDarkPalette() *Palette {
	return finishPalette(&Palette{
		Dark: true,
		Base: s.Hex("#15191B"), Rail: s.Hex("#101416"), Surface: s.Hex("#1B2123"),
		Elevated: s.Hex("#22292B"), Overlay: s.Hex("#252D2F"),
		Hover: s.Hex("#293234"), Pressed: s.Hex("#334042"), Selected: s.Hex("#1D403D"),
		Border: s.Hex("#3B474A"), BorderSubtle: s.Hex("#2D3638"),
		Text: s.Hex("#F0F5F4"), TextSecondary: s.Hex("#C0CECE"), TextMuted: s.Hex("#A3B4B6"),
		Accent: s.Hex("#65D8C2"), AccentHover: s.Hex("#82E4D1"), AccentText: s.Hex("#092B27"),
		Talking: s.Hex("#66DA99"), Whisper: s.Hex("#F8C475"), Danger: s.Hex("#FF8889"),
		Encrypted: s.Hex("#73CFC3"), Away: s.Hex("#E9B679"), IdleDot: s.Hex("#859597"),
		MeterTrack: s.Hex("#111617"), MeterNoise: s.Hex("#596A6D"),
	}, s.Hex("#43C3AC"))
}

func buildLightPalette() *Palette {
	return finishPalette(&Palette{
		Base: s.Hex("#FFFFFF"), Rail: s.Hex("#EAF0F1"), Surface: s.Hex("#F5F8F9"),
		Elevated: s.Hex("#FFFFFF"), Overlay: s.Hex("#FFFFFF"),
		Hover: s.Hex("#E8EFF0"), Pressed: s.Hex("#DFE8E9"), Selected: s.Hex("#D6EEEA"),
		Border: s.Hex("#D5DFE1"), BorderSubtle: s.Hex("#E4EAEB"),
		Text: s.Hex("#16272B"), TextSecondary: s.Hex("#3D5056"), TextMuted: s.Hex("#51646B"),
		Accent: s.Hex("#006B60"), AccentHover: s.Hex("#00584F"), AccentText: s.Hex("#FFFFFF"),
		Talking: s.Hex("#127446"), Whisper: s.Hex("#935200"), Danger: s.Hex("#B52D3B"),
		Encrypted: s.Hex("#006863"), Away: s.Hex("#8D5816"), IdleDot: s.Hex("#74888B"),
		MeterTrack: s.Hex("#DDE7E9"), MeterNoise: s.Hex("#829699"),
	}, s.Hex("#044C45"))
}

// Derive interaction surfaces from resolved colors, never from unresolved style tokens.
func finishPalette(p *Palette, pressed s.Color) *Palette {
	t := *ui.LightTheme()
	if p.Dark {
		t = *ui.DarkTheme()
	}
	p.AccentSoft = p.Accent.Alpha(0.12)
	p.TalkingSoft = p.Talking.Alpha(0.12)
	p.WhisperSoft = p.Whisper.Alpha(0.12)
	p.DangerSoft = p.Danger.Alpha(0.12)
	p.EncryptedSoft = p.Encrypted.Alpha(0.12)
	p.AwaySoft = p.Away.Alpha(0.12)
	p.MeterThreshold, p.MeterPeak = p.Whisper, p.Talking

	t.Background = p.Base
	t.Surface = p.Elevated
	t.SurfaceHover = p.Hover
	t.SurfacePressed = p.Pressed
	t.Border = p.Border
	t.Text = p.Text
	t.TextMuted = p.TextMuted
	t.Accent = p.Accent
	t.AccentHover = p.AccentHover
	t.AccentPressed = pressed
	t.AccentText = p.AccentText
	t.InactiveAccent = p.Accent.Mix(p.TextMuted, 0.42)
	t.DisabledOpacity = 0.7
	t.Danger, t.Warning, t.Success = p.Danger, p.Whisper, p.Talking
	t.Selection = p.Accent.Alpha(0.20)
	t.Focus = p.Accent
	t.Inverse, t.InverseText = p.Text, p.Base
	t.Scrollbar = p.TextSecondary.Alpha(0.33)
	t.ScrollbarWidth = 6
	t.Radius = 7
	t.Spacing = 4
	t.FontSize = SizeBody
	p.UI = &t
	return p
}

// AvatarColor picks a consistent calm accent hue from a string seed (UID or nickname).
func AvatarColor(seed string) s.Color {
	palette := []s.Color{
		s.Hex("#3A6478"),
		s.Hex("#356B5A"),
		s.Hex("#655B7B"),
		s.Hex("#855C38"),
		s.Hex("#27706D"),
		s.Hex("#8C5161"),
		s.Hex("#316B86"),
		s.Hex("#4D6187"),
	}
	var h uint32 = 2166136261
	for i := 0; i < len(seed); i++ {
		h ^= uint32(seed[i])
		h *= 16777619
	}
	return palette[int(h)%len(palette)]
}
