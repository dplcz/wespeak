package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Mode represents the user-selected appearance preference.
type Mode string

const (
	ModeSystem Mode = "system"
	ModeDark   Mode = "dark"
	ModeLight  Mode = "light"
)

// Palette defines the Calm Studio semantic colors for both dark and light modes.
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

// ForDark returns the active Calm Studio palette for dark or light mode.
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
	t := *ui.DarkTheme()
	p := &Palette{
		Dark:           true,
		Base:           s.Hex("#0E1117"),
		Rail:           s.Hex("#0B0E14"),
		Surface:        s.Hex("#141923"),
		Elevated:       s.Hex("#1A2130"),
		Overlay:        s.Hex("#20293A"),
		Hover:          s.Hex("#1E2636"),
		Pressed:        s.Hex("#253046"),
		Selected:       s.RGBA(59, 130, 246, 0.16),
		Border:         s.Hex("#283347"),
		BorderSubtle:   s.Hex("#1D2535"),
		Text:           s.Hex("#E6EDF7"),
		TextSecondary:  s.Hex("#B3C0D4"),
		TextMuted:      s.Hex("#7D8DA6"),
		Accent:         s.Hex("#3B82F6"),
		AccentHover:    s.Hex("#2563EB"),
		AccentSoft:     s.RGBA(59, 130, 246, 0.18),
		AccentText:     s.Hex("#FFFFFF"),
		Talking:        s.Hex("#10B981"),
		TalkingSoft:    s.RGBA(16, 185, 129, 0.16),
		Whisper:        s.Hex("#F59E0B"),
		WhisperSoft:    s.RGBA(245, 158, 11, 0.18),
		Danger:         s.Hex("#EF4444"),
		DangerSoft:     s.RGBA(239, 68, 68, 0.16),
		Encrypted:      s.Hex("#14B8A6"),
		EncryptedSoft:  s.RGBA(20, 184, 166, 0.16),
		Away:           s.Hex("#EAB308"),
		AwaySoft:       s.RGBA(234, 179, 8, 0.16),
		IdleDot:        s.Hex("#5B6B85"),
		MeterTrack:     s.Hex("#0F141E"),
		MeterNoise:     s.Hex("#475569"),
		MeterThreshold: s.Hex("#F59E0B"),
		MeterPeak:      s.Hex("#34D399"),
	}

	t.Dark = true
	t.Background = p.Base
	t.Surface = p.Elevated
	t.SurfaceHover = p.Hover
	t.SurfacePressed = p.Pressed
	t.Border = p.Border
	t.Text = p.Text
	t.TextMuted = p.TextMuted
	t.Accent = p.Accent
	t.AccentHover = p.AccentHover
	t.AccentPressed = s.Hex("#1D4ED8")
	t.AccentText = p.AccentText
	t.InactiveAccent = p.Accent.Alpha(0.72)
	t.Danger = p.Danger
	t.Warning = p.Whisper
	t.Success = p.Talking
	t.Selection = s.RGBA(59, 130, 246, 0.30)
	t.Focus = p.Accent
	t.Inverse = s.Hex("#1E293B")
	t.InverseText = s.Hex("#F8FAFC")
	t.Scrollbar = s.RGBA(148, 163, 184, 0.28)
	t.ScrollbarWidth = 6
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = 13.5
	p.UI = &t
	return p
}

func buildLightPalette() *Palette {
	t := *ui.LightTheme()
	p := &Palette{
		Dark:           false,
		Base:           s.Hex("#F4F6FA"),
		Rail:           s.Hex("#EAEFF6"),
		Surface:        s.Hex("#FFFFFF"),
		Elevated:       s.Hex("#F8FAFC"),
		Overlay:        s.Hex("#FFFFFF"),
		Hover:          s.Hex("#EDF2F9"),
		Pressed:        s.Hex("#E2E9F4"),
		Selected:       s.RGBA(37, 99, 235, 0.12),
		Border:         s.Hex("#D8E0EC"),
		BorderSubtle:   s.Hex("#E7ECF4"),
		Text:           s.Hex("#141B29"),
		TextSecondary:  s.Hex("#3B4861"),
		TextMuted:      s.Hex("#64748B"),
		Accent:         s.Hex("#2563EB"),
		AccentHover:    s.Hex("#1D4ED8"),
		AccentSoft:     s.RGBA(37, 99, 235, 0.12),
		AccentText:     s.Hex("#FFFFFF"),
		Talking:        s.Hex("#059669"),
		TalkingSoft:    s.RGBA(5, 150, 105, 0.13),
		Whisper:        s.Hex("#D97706"),
		WhisperSoft:    s.RGBA(217, 119, 6, 0.14),
		Danger:         s.Hex("#DC2626"),
		DangerSoft:     s.RGBA(220, 38, 38, 0.12),
		Encrypted:      s.Hex("#0D9488"),
		EncryptedSoft:  s.RGBA(13, 148, 136, 0.12),
		Away:           s.Hex("#CA8A04"),
		AwaySoft:       s.RGBA(202, 138, 4, 0.14),
		IdleDot:        s.Hex("#94A3B8"),
		MeterTrack:     s.Hex("#E2E8F0"),
		MeterNoise:     s.Hex("#94A3B8"),
		MeterThreshold: s.Hex("#D97706"),
		MeterPeak:      s.Hex("#10B981"),
	}

	t.Dark = false
	t.Background = p.Base
	t.Surface = p.Surface
	t.SurfaceHover = p.Hover
	t.SurfacePressed = p.Pressed
	t.Border = p.Border
	t.Text = p.Text
	t.TextMuted = p.TextMuted
	t.Accent = p.Accent
	t.AccentHover = p.AccentHover
	t.AccentPressed = s.Hex("#1E40AF")
	t.AccentText = p.AccentText
	t.InactiveAccent = p.Accent.Alpha(0.72)
	t.Danger = p.Danger
	t.Warning = p.Whisper
	t.Success = p.Talking
	t.Selection = s.RGBA(37, 99, 235, 0.22)
	t.Focus = p.Accent
	t.Inverse = s.Hex("#0F172A")
	t.InverseText = s.Hex("#F8FAFC")
	t.Scrollbar = s.RGBA(100, 116, 139, 0.30)
	t.ScrollbarWidth = 6
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = 13.5
	p.UI = &t
	return p
}

// AvatarColor picks a consistent calm accent hue from a string seed (UID or nickname).
func AvatarColor(seed string) s.Color {
	palette := []s.Color{
		s.Hex("#3B82F6"),
		s.Hex("#10B981"),
		s.Hex("#8B5CF6"),
		s.Hex("#F59E0B"),
		s.Hex("#14B8A6"),
		s.Hex("#EC4899"),
		s.Hex("#06B6D4"),
		s.Hex("#6366F1"),
	}
	var h uint32 = 2166136261
	for i := 0; i < len(seed); i++ {
		h ^= uint32(seed[i])
		h *= 16777619
	}
	return palette[int(h)%len(palette)]
}
