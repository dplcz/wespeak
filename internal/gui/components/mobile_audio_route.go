package components

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

var (
	routeIconEarpiece  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6 19.79 19.79 0 0 1-3.07-8.67A2 2 0 0 1 4.11 2h3a2 2 0 0 1 2 1.72 12.84 12.84 0 0 0 .7 2.81 2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45 12.84 12.84 0 0 0 2.81.7A2 2 0 0 1 22 16.92z"/></svg>`))
	routeIconBluetooth = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="m7 7 10 10-5 5V2l5 5L7 17"/></svg>`))
)

func audioRouteIcon(kind store.AudioRouteKind) *ui.SVG {
	switch kind {
	case store.AudioRouteSpeaker:
		return theme.IconVolume
	case store.AudioRouteEarpiece:
		return routeIconEarpiece
	case store.AudioRouteBluetooth:
		return routeIconBluetooth
	case store.AudioRouteWired:
		return theme.IconHeadphone
	default:
		return theme.IconVolume
	}
}

func audioRouteColors(p *theme.Palette, kind store.AudioRouteKind) (fg, bg, border ui.Color) {
	switch kind {
	case store.AudioRouteSpeaker:
		return p.Accent, p.AccentSoft, p.Accent.Alpha(0.45)
	case store.AudioRouteBluetooth:
		return p.Talking, p.TalkingSoft, p.Talking.Alpha(0.45)
	case store.AudioRouteWired:
		return p.Accent, p.AccentSoft, p.Accent.Alpha(0.35)
	default:
		return p.Text, p.Elevated, p.Border
	}
}

// MobileAudioRouteBar renders the compact quick audio-route switcher strip for
// active mobile calls when platform route hooks are installed and have routes.
func MobileAudioRouteBar(c *ui.Context, st *store.AppStore) {
	if !st.IsSessionActive() || !st.HasAudioRoutes() {
		return
	}
	active, ok := st.ActiveAudioRoute()
	if !ok {
		return
	}
	p := st.PaletteTokens()
	count := len(st.AudioRoutes.Routes)
	busy := st.AudioRoutes.Switching
	shortLabel := active.ShortLabel()
	fullLabel := active.DisplayLabel()
	fg, bg, border := audioRouteColors(p, active.Kind)

	tooltip := "当前使用" + fullLabel
	switch {
	case count == 2:
		tooltip = "当前使用" + fullLabel + "，点按切换"
	case count >= 3:
		tooltip = "当前使用" + fullLabel + "，点按选择音频输出"
	}

	ui.Row(c.Key("mob-audio-route-bar")).Height(38).Shrink(0).FillWidth().Padding(0, 12).Gap(8).
		AlignItems(ui.Center).Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).
		Children(func() {
			btn := ui.ButtonBase(c.Key("mob-audio-route-btn")).Height(30).Padding(0, 10).Gap(5).
				Radius(999).AlignItems(ui.Center).Shrink(0).Background(bg).Border(1, border).
				Cursor(ui.CursorPointer).Tooltip(tooltip).Label(shortLabel)
			if btn.Hovered() && !busy {
				btn.Background(p.Hover)
			}
			btn.Children(func() {
				if busy {
					ui.Spinner(c)
				} else {
					ui.Icon(c, audioRouteIcon(active.Kind)).Size(14, 14).TextColor(fg).Shrink(0)
				}
				ui.Text(c, shortLabel).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
				if count >= 3 {
					ui.Icon(c, theme.IconChevronD).Size(12, 12).TextColor(fg).Shrink(0)
				}
			})
			if btn.Clicked() && !busy {
				if count == 2 {
					st.ToggleSpeakerRoute()
				} else {
					st.OpenAudioRoutePicker()
				}
			}

			if count == 2 {
				pickBtn := ui.ButtonBase(c.Key("mob-audio-route-picker")).Size(28, 28).Radius(999).
					Center().Shrink(0).Background(p.Elevated).Border(1, p.BorderSubtle).
					Cursor(ui.CursorPointer).Tooltip("选择音频输出").Label("选择音频输出")
				if pickBtn.Hovered() && !busy {
					pickBtn.Background(p.Hover)
				}
				pickBtn.Children(func() {
					ui.Icon(c, theme.IconChevronD).Size(13, 13).TextColor(p.TextSecondary)
				})
				if pickBtn.Clicked() && !busy {
					st.OpenAudioRoutePicker()
				}
			}

			switch {
			case busy:
				ui.Text(c, "正在切换…").FontSize(12).TextColor(p.TextMuted).Grow(1).MinWidth(0).SingleLine()
			case st.AudioRoutes.Error != "":
				ui.Text(c, st.AudioRoutes.Error).FontSize(11.5).TextColor(p.Danger).
					Tooltip(st.AudioRoutes.Error).Grow(1).MinWidth(0).SingleLine()
			case count == 2:
				if other, hasOther := st.AlternateAudioRoute(); hasOther {
					ui.Text(c, "点按切至"+other.ShortLabel()).FontSize(11.5).TextColor(p.TextMuted).
						Grow(1).MinWidth(0).SingleLine()
				}
			case count >= 3:
				hint := fmt.Sprintf("%d 个可选设备", count)
				if fullLabel != shortLabel {
					hint = fmt.Sprintf("%s · %d 个可选", fullLabel, count)
				}
				ui.Text(c, hint).FontSize(11.5).TextColor(p.TextMuted).Grow(1).MinWidth(0).SingleLine()
			default:
				ui.Text(c, fullLabel).FontSize(11.5).TextColor(p.TextMuted).Grow(1).MinWidth(0).SingleLine()
			}
		})
}

// MobileAudioRouteSheet renders the bottom sheet listing all available call audio
// output routes with an active checkmark.
func MobileAudioRouteSheet(c *ui.Context, st *store.AppStore) {
	if st.ListAudioRoutes == nil || st.SetAudioRoute == nil {
		st.AudioRoutes.PickerOpen = false
		return
	}
	p := st.PaletteTokens()
	bg := p.Surface
	mobileSheet(c, &st.AudioRoutes.PickerOpen, mobile.SheetOptions{
		Detents:    []float32{0.48, 0.72},
		Background: &bg,
		Label:      "选择音频输出",
	}, func() {
		renderMobileAudioRouteSheetBody(c, st, p)
	})
}

func renderMobileAudioRouteSheetBody(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	active, hasActive := st.ActiveAudioRoute()
	routes := st.AudioRoutes.Routes

	ui.Column(c).Grow(1).MinHeight(0).Padding(8, 16, 16, 16).Gap(12).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "选择音频输出").FontSize(16).Bold().TextColor(p.Text).Grow(1).SingleLine()
			mobileIconButton(c, p, "mob-route-refresh", theme.IconRefresh, "刷新音频输出", false, func() {
				st.RefreshAudioRoutes()
			})
			if ui.Button(c, "关闭").Height(30).Clicked() {
				st.AudioRoutes.PickerOpen = false
			}
		})

		if st.AudioRoutes.Error != "" {
			ui.Text(c, st.AudioRoutes.Error).FontSize(12.5).TextColor(p.Danger)
		}

		ui.Scroll(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
			if len(routes) == 0 {
				ui.Text(c, "暂无可用音频输出设备").FontSize(13).TextColor(p.TextMuted)
				return
			}
			for _, route := range routes {
				isActive := hasActive && route.ID == active.ID
				isPending := st.AudioRoutes.Switching && st.AudioRoutes.PendingID == route.ID
				rowFG, _, _ := audioRouteColors(p, route.Kind)

				card := ui.ButtonBase(c.Key("mob-route-"+route.ID)).WidthPercent(100).MinHeight(48).
					Padding(10, 12).Gap(10).Radius(10).AlignItems(ui.Center).
					Background(p.Elevated).Border(1, p.BorderSubtle).Cursor(ui.CursorPointer).
					Label(route.DisplayLabel())
				if isActive {
					card.Background(p.AccentSoft).Border(1.5, p.Accent)
				} else if card.Hovered() {
					card.Background(p.Hover)
				}
				card.Children(func() {
					iconColor := rowFG
					if isActive {
						iconColor = p.Accent
					}
					ui.Icon(c, audioRouteIcon(route.Kind)).Size(18, 18).TextColor(iconColor).Shrink(0)
					ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, route.DisplayLabel()).FontSize(14).FontWeight(chooseWeight(isActive, 600, 500)).
							TextColor(p.Text).SingleLine()
						if isActive {
							ui.Text(c, "当前使用").FontSize(11.5).TextColor(p.Accent).SingleLine()
						}
					})
					if isPending {
						ui.Spinner(c)
					} else if isActive {
						ui.Icon(c, theme.IconCheck).Size(17, 17).TextColor(p.Accent).Shrink(0)
					}
				})
				if card.Clicked() && !st.AudioRoutes.Switching {
					st.SelectAudioRoute(route.ID)
				}
			}
		})
	})
}
