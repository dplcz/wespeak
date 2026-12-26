package components

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

const (
	// SavedNoticeDuration controls how long the green saved confirmation pill stays visible.
	SavedNoticeDuration = 3 * time.Second
	unsavedPulsePeriod  = 1800 * time.Millisecond
	unsavedPulseStep    = 60 * time.Millisecond
)

type unsavedLocalKey struct{ form string }

type unsavedLocalState struct {
	lastSeq      uint64
	lastResetGen uint64
	savedUntil   time.Time
}

// UnsavedPulseAlpha returns a subtle breathing opacity in [0.55, 1.0] for active unsaved indicators.
func UnsavedPulseAlpha(now time.Time) float32 {
	ms := now.UnixMilli() % unsavedPulsePeriod.Milliseconds()
	if ms < 0 {
		ms += unsavedPulsePeriod.Milliseconds()
	}
	phase := float64(ms) / float64(unsavedPulsePeriod.Milliseconds())
	wave := 0.5 + 0.5*math.Sin(2*math.Pi*phase)
	return float32(0.55 + 0.45*wave)
}

// UnsavedBorderColor returns the active border color for an edit container or card.
func UnsavedBorderColor(p *theme.Palette, dirty bool, now time.Time) s.Color {
	if !dirty {
		return p.Border
	}
	alpha := UnsavedPulseAlpha(now)
	return p.Whisper.Alpha(0.35 + 0.45*alpha)
}

// ApplyUnsavedBorder highlights el with a pulsing amber border when dirty and restores p.Border when clean.
func ApplyUnsavedBorder(el ui.Element, p *theme.Palette, dirty bool, now time.Time) ui.Element {
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	return el.Border(1, UnsavedBorderColor(p, dirty, now))
}

func resolveSavedBannerVisible(st *store.AppStore, formKey string, dirty bool) (showSaved bool, remaining time.Duration) {
	c := ui.Current()
	seq, active, resetGen, _ := st.FormSavedState(formKey)
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	local := ui.Local(c.Root(), unsavedLocalKey{formKey}, func() unsavedLocalState {
		return unsavedLocalState{}
	})
	now := c.Now()
	if resetGen != local.lastResetGen {
		local.lastResetGen = resetGen
		local.lastSeq = seq
		local.savedUntil = time.Time{}
	}
	if dirty {
		local.savedUntil = time.Time{}
		if seq > local.lastSeq {
			local.lastSeq = seq
		}
		return false, 0
	}
	if active && seq != local.lastSeq {
		local.lastSeq = seq
		local.savedUntil = now.Add(SavedNoticeDuration)
	}
	if !active || local.savedUntil.IsZero() {
		return false, 0
	}
	remaining = local.savedUntil.Sub(now)
	if remaining <= 0 {
		local.savedUntil = time.Time{}
		return false, 0
	}
	return true, remaining
}

// UnsavedStatusPill renders a reusable pulsing amber "未保存修改" pill while dirty,
// or a brief green "已保存" confirmation pill immediately after a successful save.
// It returns true when either indicator is visible.
func UnsavedStatusPill(st *store.AppStore, formKey string, dirty bool) bool {
	c := ui.Current()
	p := st.PaletteTokens()
	if dirty {
		_, _ = resolveSavedBannerVisible(st, formKey, true)
		alpha := UnsavedPulseAlpha(c.Now())
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(unsavedPulseStep)
		// TODO(mygo 1.0): .Background(p.WhisperSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Whisper.Alpha(0.35 + 0.40*alpha)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Key("unsaved-pill-"+formKey).Style(s.Padding(3, 9), s.Gap(5), s.Radius(999), s.Align(s.Center), s.NoShrink(true), s.Background(p.WhisperSoft), s.BorderWidth(1), s.BorderColor(p.Whisper.Alpha(0.35+0.40*alpha))).
			Children(func() {
				// TODO(mygo 1.0): .Background(p.Whisper.Alpha(alpha)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(p.Whisper.Alpha(alpha)), s.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(p.Whisper) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("未保存修改").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(p.Whisper), s.SingleLine(true))
			})
		return true
	}

	showSaved, remaining := resolveSavedBannerVisible(st, formKey, false)
	if !showSaved {
		return false
	}
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	c.After(min(remaining, 250*time.Millisecond))
	// TODO(mygo 1.0): .Background(p.TalkingSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Talking.Alpha(0.45)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("saved-pill-"+formKey).Style(s.Padding(3, 9), s.Gap(4), s.Radius(999), s.Align(s.Center), s.NoShrink(true), s.Background(p.TalkingSoft), s.BorderWidth(1), s.BorderColor(p.Talking.Alpha(0.45))).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconCheck).Style(s.Width(12), s.Height(12), s.TextColor(p.Talking), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("已保存").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(p.Talking), s.SingleLine(true))
		})
	return true
}

// UnsavedAccentBar renders a fixed-height 2px strip so dirty/saved feedback never shifts modal layout.
func UnsavedAccentBar(st *store.AppStore, formKey string, dirty bool) {
	c := ui.Current()
	p := st.PaletteTokens()
	col := s.Transparent
	if dirty {
		_, _ = resolveSavedBannerVisible(st, formKey, true)
		alpha := UnsavedPulseAlpha(c.Now())
		col = p.Whisper.Alpha(0.30 + 0.55*alpha)
	} else if showSaved, _ := resolveSavedBannerVisible(st, formKey, false); showSaved {
		col = p.Talking.Alpha(0.55)
	}
	ui.Box().Key("unsaved-bar-"+formKey).Style(s.Height(2), s.Width(s.Percent(100)), s.Radius(1), s.Background(col))
}
