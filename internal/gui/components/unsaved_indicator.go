package components

import (
	"math"
	"time"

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
func UnsavedBorderColor(p *theme.Palette, dirty bool, now time.Time) ui.Color {
	if !dirty {
		return p.Border
	}
	alpha := UnsavedPulseAlpha(now)
	return p.Whisper.Alpha(0.35 + 0.45*alpha)
}

// ApplyUnsavedBorder highlights el with a pulsing amber border when dirty and restores p.Border when clean.
func ApplyUnsavedBorder(el ui.Element, p *theme.Palette, dirty bool, now time.Time) ui.Element {
	return el.Border(1, UnsavedBorderColor(p, dirty, now))
}

func resolveSavedBannerVisible(c *ui.Context, st *store.AppStore, formKey string, dirty bool) (showSaved bool, remaining time.Duration) {
	seq, active, resetGen, _ := st.FormSavedState(formKey)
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
func UnsavedStatusPill(c *ui.Context, st *store.AppStore, formKey string, dirty bool) bool {
	p := st.PaletteTokens()
	if dirty {
		_, _ = resolveSavedBannerVisible(c, st, formKey, true)
		alpha := UnsavedPulseAlpha(c.Now())
		c.After(unsavedPulseStep)
		ui.Row(c.Key("unsaved-pill-"+formKey)).Padding(3, 9).Gap(5).Radius(999).
			AlignItems(ui.Center).Shrink(0).
			Background(p.WhisperSoft).
			Border(1, p.Whisper.Alpha(0.35+0.40*alpha)).
			Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(p.Whisper.Alpha(alpha)).Shrink(0)
				ui.Text(c, "未保存修改").FontSize(11.5).FontWeight(600).TextColor(p.Whisper).SingleLine()
			})
		return true
	}

	showSaved, remaining := resolveSavedBannerVisible(c, st, formKey, false)
	if !showSaved {
		return false
	}
	c.After(min(remaining, 250*time.Millisecond))
	ui.Row(c.Key("saved-pill-"+formKey)).Padding(3, 9).Gap(4).Radius(999).
		AlignItems(ui.Center).Shrink(0).
		Background(p.TalkingSoft).
		Border(1, p.Talking.Alpha(0.45)).
		Children(func() {
			ui.Icon(c, theme.IconCheck).Size(12, 12).TextColor(p.Talking).Shrink(0)
			ui.Text(c, "已保存").FontSize(11.5).FontWeight(600).TextColor(p.Talking).SingleLine()
		})
	return true
}

// UnsavedAccentBar renders a fixed-height 2px strip so dirty/saved feedback never shifts modal layout.
func UnsavedAccentBar(c *ui.Context, st *store.AppStore, formKey string, dirty bool) {
	p := st.PaletteTokens()
	col := ui.Transparent
	if dirty {
		_, _ = resolveSavedBannerVisible(c, st, formKey, true)
		alpha := UnsavedPulseAlpha(c.Now())
		col = p.Whisper.Alpha(0.30 + 0.55*alpha)
	} else if showSaved, _ := resolveSavedBannerVisible(c, st, formKey, false); showSaved {
		col = p.Talking.Alpha(0.55)
	}
	ui.Box(c.Key("unsaved-bar-" + formKey)).Height(2).WidthPercent(100).Radius(1).Background(col)
}
