package theme

import (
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
	Base     ui.Color
	Rail     ui.Color
	Surface  ui.Color
	Elevated ui.Color
	Overlay  ui.Color
	Hover    ui.Color
	Pressed  ui.Color
	Selected ui.Color

	// Borders and dividers
	Border       ui.Color
	BorderSubtle ui.Color

	// Typography
	Text          ui.Color
	TextSecondary ui.Color
	TextMuted     ui.Color

	// Brand & semantic acoustic colors
	Accent       ui.Color
	AccentHover  ui.Color
	AccentSoft   ui.Color
	AccentText   ui.Color
	Talking      ui.Color
	TalkingSoft  ui.Color
	Whisper      ui.Color
	WhisperSoft  ui.Color
	Danger       ui.Color
	DangerSoft   ui.Color
	Encrypted    ui.Color
	EncryptedSoft ui.Color
	Away         ui.Color
	AwaySoft     ui.Color
	IdleDot      ui.Color

	// Meters & charts
	MeterTrack     ui.Color
	MeterNoise     ui.Color
	MeterThreshold ui.Color
	MeterPeak      ui.Color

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
		Dark:          true,
		Base:          ui.Hex("#0E1117"),
		Rail:          ui.Hex("#0B0E14"),
		Surface:       ui.Hex("#141923"),
		Elevated:      ui.Hex("#1A2130"),
		Overlay:       ui.Hex("#20293A"),
		Hover:         ui.Hex("#1E2636"),
		Pressed:       ui.Hex("#253046"),
		Selected:      ui.RGBA(59, 130, 246, 0.16),
		Border:        ui.Hex("#283347"),
		BorderSubtle:  ui.Hex("#1D2535"),
		Text:          ui.Hex("#E6EDF7"),
		TextSecondary: ui.Hex("#B3C0D4"),
		TextMuted:     ui.Hex("#7D8DA6"),
		Accent:        ui.Hex("#3B82F6"),
		AccentHover:   ui.Hex("#2563EB"),
		AccentSoft:    ui.RGBA(59, 130, 246, 0.18),
		AccentText:    ui.Hex("#FFFFFF"),
		Talking:       ui.Hex("#10B981"),
		TalkingSoft:   ui.RGBA(16, 185, 129, 0.16),
		Whisper:       ui.Hex("#F59E0B"),
		WhisperSoft:   ui.RGBA(245, 158, 11, 0.18),
		Danger:        ui.Hex("#EF4444"),
		DangerSoft:    ui.RGBA(239, 68, 68, 0.16),
		Encrypted:     ui.Hex("#14B8A6"),
		EncryptedSoft: ui.RGBA(20, 184, 166, 0.16),
		Away:          ui.Hex("#EAB308"),
		AwaySoft:      ui.RGBA(234, 179, 8, 0.16),
		IdleDot:       ui.Hex("#5B6B85"),
		MeterTrack:    ui.Hex("#0F141E"),
		MeterNoise:    ui.Hex("#475569"),
		MeterThreshold: ui.Hex("#F59E0B"),
		MeterPeak:     ui.Hex("#34D399"),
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
	t.AccentPressed = ui.Hex("#1D4ED8")
	t.AccentText = p.AccentText
	t.InactiveAccent = p.Accent.Alpha(0.72)
	t.Danger = p.Danger
	t.Warning = p.Whisper
	t.Success = p.Talking
	t.Selection = ui.RGBA(59, 130, 246, 0.30)
	t.Focus = p.Accent
	t.Inverse = ui.Hex("#1E293B")
	t.InverseText = ui.Hex("#F8FAFC")
	t.Scrollbar = ui.RGBA(148, 163, 184, 0.28)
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
		Dark:          false,
		Base:          ui.Hex("#F4F6FA"),
		Rail:          ui.Hex("#EAEFF6"),
		Surface:       ui.Hex("#FFFFFF"),
		Elevated:      ui.Hex("#F8FAFC"),
		Overlay:       ui.Hex("#FFFFFF"),
		Hover:         ui.Hex("#EDF2F9"),
		Pressed:       ui.Hex("#E2E9F4"),
		Selected:      ui.RGBA(37, 99, 235, 0.12),
		Border:        ui.Hex("#D8E0EC"),
		BorderSubtle:  ui.Hex("#E7ECF4"),
		Text:          ui.Hex("#141B29"),
		TextSecondary: ui.Hex("#3B4861"),
		TextMuted:     ui.Hex("#64748B"),
		Accent:        ui.Hex("#2563EB"),
		AccentHover:   ui.Hex("#1D4ED8"),
		AccentSoft:    ui.RGBA(37, 99, 235, 0.12),
		AccentText:    ui.Hex("#FFFFFF"),
		Talking:       ui.Hex("#059669"),
		TalkingSoft:   ui.RGBA(5, 150, 105, 0.13),
		Whisper:       ui.Hex("#D97706"),
		WhisperSoft:   ui.RGBA(217, 119, 6, 0.14),
		Danger:        ui.Hex("#DC2626"),
		DangerSoft:    ui.RGBA(220, 38, 38, 0.12),
		Encrypted:     ui.Hex("#0D9488"),
		EncryptedSoft: ui.RGBA(13, 148, 136, 0.12),
		Away:          ui.Hex("#CA8A04"),
		AwaySoft:      ui.RGBA(202, 138, 4, 0.14),
		IdleDot:       ui.Hex("#94A3B8"),
		MeterTrack:    ui.Hex("#E2E8F0"),
		MeterNoise:    ui.Hex("#94A3B8"),
		MeterThreshold: ui.Hex("#D97706"),
		MeterPeak:     ui.Hex("#10B981"),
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
	t.AccentPressed = ui.Hex("#1E40AF")
	t.AccentText = p.AccentText
	t.InactiveAccent = p.Accent.Alpha(0.72)
	t.Danger = p.Danger
	t.Warning = p.Whisper
	t.Success = p.Talking
	t.Selection = ui.RGBA(37, 99, 235, 0.22)
	t.Focus = p.Accent
	t.Inverse = ui.Hex("#0F172A")
	t.InverseText = ui.Hex("#F8FAFC")
	t.Scrollbar = ui.RGBA(100, 116, 139, 0.30)
	t.ScrollbarWidth = 6
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = 13.5
	p.UI = &t
	return p
}

// AvatarColor picks a consistent calm accent hue from a string seed (UID or nickname).
func AvatarColor(seed string) ui.Color {
	palette := []ui.Color{
		ui.Hex("#3B82F6"),
		ui.Hex("#10B981"),
		ui.Hex("#8B5CF6"),
		ui.Hex("#F59E0B"),
		ui.Hex("#14B8A6"),
		ui.Hex("#EC4899"),
		ui.Hex("#06B6D4"),
		ui.Hex("#6366F1"),
	}
	var h uint32 = 2166136261
	for i := 0; i < len(seed); i++ {
		h ^= uint32(seed[i])
		h *= 16777619
	}
	return palette[int(h)%len(palette)]
}
