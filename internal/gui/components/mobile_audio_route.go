package components

import (
	"fmt"

	s "github.com/egoist/mygo/style"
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

func audioRouteColors(p *theme.Palette, kind store.AudioRouteKind) (fg, bg, border s.Color) {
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
func MobileAudioRouteBar(st *store.AppStore) {
	ui.Dynamic(func() {
		if st.Revision != nil {
			st.Revision.Get()
		}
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

		ui.Row().Key("mob-audio-route-bar").Style(
			s.Height(38),
			s.NoShrink(true),
			s.Width(s.Fill),
			s.Padding(0, 12),
			s.Gap(8),
			s.Align(s.Center),
			s.Background(p.Surface),
			s.BorderColor(p.BorderSubtle),
			s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			btnAttrs := []s.Attr{
				s.Height(30),
				s.Padding(0, 10),
				s.Gap(5),
				s.Radius(999),
				s.Align(s.Center),
				s.NoShrink(true),
				s.Background(bg),
				s.BorderWidth(1),
				s.BorderColor(border),
				s.Cursor(s.CursorPointer),
			}
			if !busy {
				btnAttrs = append(btnAttrs, s.Hover(s.Background(p.Hover)))
			}
			ui.ButtonBase().Key("mob-audio-route-btn").Style(btnAttrs...).Tooltip(tooltip).Label(shortLabel).Children(func() {
				if busy {
					ui.Spinner()
				} else {
					ui.Icon(audioRouteIcon(active.Kind)).Style(s.Width(14), s.Height(14), s.TextColor(fg), s.NoShrink(true))
				}
				ui.Text(shortLabel).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(fg), s.SingleLine(true))
				if count >= 3 {
					ui.Icon(theme.IconChevronD).Style(s.Width(12), s.Height(12), s.TextColor(fg), s.NoShrink(true))
				}
			}).OnClick(func() {
				if busy {
					return
				}
				if count == 2 {
					st.ToggleSpeakerRoute()
				} else {
					st.OpenAudioRoutePicker()
				}
				st.Bump()
			})

			if count == 2 {
				pickAttrs := []s.Attr{
					s.Width(28),
					s.Height(28),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Background(p.Elevated),
					s.BorderWidth(1),
					s.BorderColor(p.BorderSubtle),
					s.Cursor(s.CursorPointer),
				}
				if !busy {
					pickAttrs = append(pickAttrs, s.Hover(s.Background(p.Hover)))
				}
				ui.ButtonBase().Key("mob-audio-route-picker").Style(pickAttrs...).Tooltip("选择音频输出").Label("选择音频输出").Children(func() {
					ui.Icon(theme.IconChevronD).Style(s.Width(13), s.Height(13), s.TextColor(p.TextSecondary))
				}).OnClick(func() {
					if busy {
						return
					}
					st.OpenAudioRoutePicker()
					st.Bump()
				})
			}

			switch {
			case busy:
				ui.Text("正在切换…").Style(s.FontSize(12), s.TextColor(p.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			case st.AudioRoutes.Error != "":
				ui.Text(st.AudioRoutes.Error).Style(s.FontSize(11.5), s.TextColor(p.Danger), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Tooltip(st.AudioRoutes.Error)
			case count == 2:
				if other, hasOther := st.AlternateAudioRoute(); hasOther {
					ui.Text("点按切至"+other.ShortLabel()).Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				}
			case count >= 3:
				hint := fmt.Sprintf("%d 个可选设备", count)
				if fullLabel != shortLabel {
					hint = fmt.Sprintf("%s · %d 个可选", fullLabel, count)
				}
				ui.Text(hint).Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			default:
				ui.Text(fullLabel).Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			}
		})
	})
}

// MobileAudioRouteSheet renders the bottom sheet listing all available call audio
// output routes with an active checkmark.
func MobileAudioRouteSheet(st *store.AppStore) {
	sheetBG := s.LightDark(theme.ForDark(false).Surface, theme.ForDark(true).Surface)
	mobileSheet(st,
		func() bool {
			return st.ListAudioRoutes != nil && st.SetAudioRoute != nil && st.AudioRoutes.PickerOpen
		},
		func(on bool) {
			st.AudioRoutes.PickerOpen = on
		},
		mobile.SheetOptions{
			Detents:    []float32{0.48, 0.72},
			Background: sheetBG,
			Label:      "选择音频输出",
		},
		func() {
			renderMobileAudioRouteSheetBody(st)
		},
	)
}

func renderMobileAudioRouteSheetBody(st *store.AppStore) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 16, 16, 16), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("选择音频输出").Style(
				s.FontSize(16),
				s.FontWeight(s.Bold),
				s.TextColor(func() s.Color { st.Revision.Get(); return st.PaletteTokens().Text }),
				s.Grow(1),
				s.SingleLine(true),
			)
			mobileIconButton(st.PaletteTokens(), "mob-route-refresh", theme.IconRefresh, "刷新音频输出", false, func() {
				st.RefreshAudioRoutes()
				st.Bump()
			})
			ui.Button("关闭").Style(s.Height(30)).OnClick(func() {
				st.AudioRoutes.PickerOpen = false
				st.Bump()
			})
		})

		ui.Dynamic(func() {
			if st.Revision != nil {
				st.Revision.Get()
			}
			p := st.PaletteTokens()
			if st.AudioRoutes.Error != "" {
				ui.Text(st.AudioRoutes.Error).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			}
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				if st.Revision != nil {
					st.Revision.Get()
				}
				p := st.PaletteTokens()
				active, hasActive := st.ActiveAudioRoute()
				routes := st.AudioRoutes.Routes
				if len(routes) == 0 {
					ui.Text("暂无可用音频输出设备").Style(s.FontSize(13), s.TextColor(p.TextMuted))
					return
				}
				for _, route := range routes {
					isActive := hasActive && route.ID == active.ID
					isPending := st.AudioRoutes.Switching && st.AudioRoutes.PendingID == route.ID
					rowFG, _, _ := audioRouteColors(p, route.Kind)

					cardAttrs := []s.Attr{
						s.Width(s.Percent(100)),
						s.MinHeight(48),
						s.Padding(10, 12),
						s.Gap(10),
						s.Radius(10),
						s.Align(s.Center),
						s.Cursor(s.CursorPointer),
					}
					if isActive {
						cardAttrs = append(cardAttrs,
							s.Background(p.AccentSoft),
							s.BorderWidth(1.5),
							s.BorderColor(p.Accent),
						)
					} else {
						cardAttrs = append(cardAttrs,
							s.Background(p.Elevated),
							s.BorderWidth(1),
							s.BorderColor(p.BorderSubtle),
							s.Hover(s.Background(p.Hover)),
						)
					}
					ui.ButtonBase().Key("mob-route-"+route.ID).Style(cardAttrs...).Label(route.DisplayLabel()).Children(func() {
						iconColor := rowFG
						if isActive {
							iconColor = p.Accent
						}
						ui.Icon(audioRouteIcon(route.Kind)).Style(s.Width(18), s.Height(18), s.TextColor(iconColor), s.NoShrink(true))
						ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(route.DisplayLabel()).Style(
								s.FontSize(14),
								s.FontWeight(s.Weight(chooseWeight(isActive, 600, 500))),
								s.TextColor(p.Text),
								s.SingleLine(true),
							)
							if isActive {
								ui.Text("当前使用").Style(s.FontSize(11.5), s.TextColor(p.Accent), s.SingleLine(true))
							}
						})
						if isPending {
							ui.Spinner()
						} else if isActive {
							ui.Icon(theme.IconCheck).Style(s.Width(17), s.Height(17), s.TextColor(p.Accent), s.NoShrink(true))
						}
					}).OnClick(func() {
						if !st.AudioRoutes.Switching {
							st.SelectAudioRoute(route.ID)
							st.Bump()
						}
					})
				}
			})
		})
	})
}
