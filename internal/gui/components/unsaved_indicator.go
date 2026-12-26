package components

import (
	"math"
	"sync"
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

type unsavedLocalKey struct {
	st   *store.AppStore
	form string
}

type unsavedLocalState struct {
	lastSeq      uint64
	lastResetGen uint64
	savedUntil   time.Time
}

var (
	unsavedStateMu sync.Mutex
	unsavedStates  = make(map[unsavedLocalKey]*unsavedLocalState)
)

func unsavedStateFor(st *store.AppStore, formKey string) *unsavedLocalState {
	key := unsavedLocalKey{st: st, form: formKey}
	local := unsavedStates[key]
	if local == nil {
		local = &unsavedLocalState{}
		unsavedStates[key] = local
	}
	return local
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
	return el.Style(s.BorderWidth(1), s.BorderColor(UnsavedBorderColor(p, dirty, now)))
}

func resolveSavedBannerVisible(st *store.AppStore, formKey string, dirty bool) (showSaved bool, remaining time.Duration) {
	c := ui.Current()
	seq, active, resetGen, _ := st.FormSavedState(formKey)
	now := c.Now()

	unsavedStateMu.Lock()
	defer unsavedStateMu.Unlock()
	local := unsavedStateFor(st, formKey)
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

func clearExpiredSavedBanner(st *store.AppStore, formKey string) {
	unsavedStateMu.Lock()
	defer unsavedStateMu.Unlock()
	if local := unsavedStates[unsavedLocalKey{st: st, form: formKey}]; local != nil {
		local.savedUntil = time.Time{}
	}
}

func startUnsavedPulse(c *ui.Context) *ui.Signal[float32] {
	pulse := ui.NewSignal(UnsavedPulseAlpha(c.Now()))
	var cancel func()
	var schedule func()
	schedule = func() {
		cancel = c.After(unsavedPulseStep, func() {
			pulse.Set(UnsavedPulseAlpha(c.Now()))
			schedule()
		})
	}
	schedule()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	return pulse
}

func startSavedExpiry(c *ui.Context, st *store.AppStore, formKey string, remaining time.Duration) *ui.Signal[bool] {
	expired := ui.NewSignal(false)
	cancel := c.After(remaining, func() {
		clearExpiredSavedBanner(st, formKey)
		expired.Set(true)
	})
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	return expired
}

// UnsavedStatusPill renders a reusable pulsing amber "未保存修改" pill while dirty,
// or a brief green "已保存" confirmation pill immediately after a successful save.
// It returns true when either indicator is visible.
func UnsavedStatusPill(st *store.AppStore, formKey string, dirty bool) bool {
	c := ui.Current()
	if dirty {
		_, _ = resolveSavedBannerVisible(st, formKey, true)
		pulse := startUnsavedPulse(c)
		ui.Row().Key("unsaved-pill-"+formKey).Style(
			s.Padding(3, 9),
			s.Gap(5),
			s.Radius(999),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.WhisperSoft })),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				st.Revision.Get()
				return st.PaletteTokens().Whisper.Alpha(0.35 + 0.40*pulse.Get())
			}),
		).Children(func() {
			ui.Box().Style(
				s.Width(7),
				s.Height(7),
				s.Radius(4),
				s.Background(func() s.Color {
					st.Revision.Get()
					return st.PaletteTokens().Whisper.Alpha(pulse.Get())
				}),
				s.NoShrink(true),
			)
			ui.Text("未保存修改").Style(
				s.FontSize(11.5),
				s.FontWeight(600),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Whisper })),
				s.SingleLine(true),
			)
		})
		return true
	}

	showSaved, remaining := resolveSavedBannerVisible(st, formKey, false)
	if !showSaved {
		return false
	}
	expired := startSavedExpiry(c, st, formKey, remaining)
	ui.Show(func() bool { return !expired.Get() }, func() {
		ui.Row().Key("saved-pill-"+formKey).Style(
			s.Padding(3, 9),
			s.Gap(4),
			s.Radius(999),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.TalkingSoft })),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				st.Revision.Get()
				return st.PaletteTokens().Talking.Alpha(0.45)
			}),
		).Children(func() {
			ui.Icon(theme.IconCheck).Style(
				s.Width(12),
				s.Height(12),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Talking })),
				s.NoShrink(true),
			)
			ui.Text("已保存").Style(
				s.FontSize(11.5),
				s.FontWeight(600),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Talking })),
				s.SingleLine(true),
			)
		})
	})
	return true
}

// UnsavedAccentBar renders a fixed-height 2px strip so dirty/saved feedback never shifts modal layout.
func UnsavedAccentBar(st *store.AppStore, formKey string, dirty bool) {
	c := ui.Current()
	if dirty {
		_, _ = resolveSavedBannerVisible(st, formKey, true)
		pulse := startUnsavedPulse(c)
		ui.Box().Key("unsaved-bar-"+formKey).Style(
			s.Height(2),
			s.Width(s.Percent(100)),
			s.Radius(1),
			s.Background(func() s.Color {
				st.Revision.Get()
				return st.PaletteTokens().Whisper.Alpha(0.30 + 0.55*pulse.Get())
			}),
		)
		return
	}
	showSaved, remaining := resolveSavedBannerVisible(st, formKey, false)
	if !showSaved {
		ui.Box().Key("unsaved-bar-"+formKey).Style(s.Height(2), s.Width(s.Percent(100)), s.Radius(1), s.Background(s.Transparent))
		return
	}
	expired := startSavedExpiry(c, st, formKey, remaining)
	ui.Box().Key("unsaved-bar-"+formKey).Style(
		s.Height(2),
		s.Width(s.Percent(100)),
		s.Radius(1),
		s.Background(func() s.Color {
			st.Revision.Get()
			if expired.Get() {
				return s.Transparent
			}
			return st.PaletteTokens().Talking.Alpha(0.55)
		}),
	)
}
