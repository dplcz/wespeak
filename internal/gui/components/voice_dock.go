package components

import (
	"fmt"
	"math"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// VoiceDock renders the 72px sticky bottom personal voice control bar in the left workspace pane.
func VoiceDock(st *store.AppStore) {
	p := st.PaletteTokens()
	me, hasMe := st.OwnClient()
	vs := st.Voice
	lvl := st.AudioLevel()

	nick := me.Name
	if nick == "" {
		nick = st.QuickConnect.Nickname
	}
	if nick == "" {
		nick = "未命名"
	}
	if hasMe {
		vs.Talking, vs.Whispering = me.IsTalking, me.IsWhispering
	}
	talking, whispering := vs.Talking, vs.Whispering
	muted := vs.InputMuted || me.InputMuted
	deafened := vs.OutputMuted || me.OutputMuted
	away := me.IsAway

	statusText := buildVoiceDockSubtitle(vs, me, muted, deafened, away)

	// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.NoShrink(true), s.Padding(8, 10, 10, 10), s.Gap(7), s.Background(p.Elevated), s.BorderColor(p.Border), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		// Top row: avatar + nickname + concise status (click to edit profile/away)
		profileRow := ui.Row().Style(s.Gap(9), s.Align(s.Center), s.Radius(6), s.Padding(2, 4), s.Cursor(s.CursorPointer))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if profileRow.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			profileRow.Background(p.Hover)
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if profileRow.Clicked() && hasMe {
			st.OpenProfileModal()
		}
		profileRow.Children(func() {
			AvatarBadge(p, me.UID, st.ClientAvatar(me.ID, me.UID), nick, 30, talking && !muted, whispering && !muted)
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(nick).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(statusText).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
			})
		})

		// Slim 4px live microphone capture indicator bar (GPU Painter)
		ui.Box().Style(s.Height(4), s.Width(s.Percent(100)), s.Radius(2)).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(r, p.MeterTrack, 1.5)
			if muted || deafened {
				return
			}
			norm := float32(dbToRatio(lvl.RMSDB))
			if norm < 0.01 {
				return
			}
			fillColor := p.Accent
			if lvl.Whispering || whispering {
				fillColor = p.Whisper
			} else if lvl.Active || talking {
				fillColor = p.Talking
			}
			w := max(float32(3), r.W*norm)
			painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, fillColor, 1.5)
		})

		// Bottom row: 4 primary voice controls (闭麦 / 全静音 / 离开 / 悄悄话+快捷音频)
		btnH := float32(26)
		if st.PhoneMode {
			btnH = 34
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			dockToggleBtn(p, "mic", btnH,
				chooseIcon(muted, theme.IconMicOff, theme.IconMic),
				chooseString(muted, "已闭麦", "闭麦"),
				muted, p.Danger, p.DangerSoft,
				func() { st.ToggleInputMute() },
			)
			dockToggleBtn(p, "deafen", btnH,
				chooseIcon(deafened, theme.IconDeafen, theme.IconHeadphone),
				chooseString(deafened, "已静音", "全静音"),
				deafened, p.Danger, p.DangerSoft,
				func() { st.ToggleOutputMute() },
			)
			dockToggleBtn(p, "away", btnH,
				theme.IconAway,
				chooseString(away, "离开中", "离开"),
				away, p.Away, p.AwaySoft,
				func() { st.ToggleAway() },
			)

			// Quick audio & whisper popover trigger
			hasWhisper := vs.WhisperTarget != nil
			qBtn := ui.ButtonBase().Key("quick-audio").Style(s.Height(btnH), s.Padding(0, 8), s.Gap(4), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("快捷音频与悄悄话").Label("快捷音频")
			fg := p.TextSecondary
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if hasWhisper || st.QuickAudioPopoverOpen {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				qBtn.Background(p.WhisperSoft)
				fg = p.Whisper
			} else if qBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				qBtn.Background(p.Hover)
				fg = p.Text
			} else {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				qBtn.Background(p.Surface)
			}
			qBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconSliders).Style(s.Width(13), s.Height(13), s.TextColor(fg))
				// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconChevronU).Style(s.Width(10), s.Height(10), s.TextColor(fg))
			})
			// TODO(mygo 1.0): this handler changes st.QuickAudioPopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			qBtn.OnClick(func() {
				st.QuickAudioPopoverOpen = !st.QuickAudioPopoverOpen
			})
			quickAudioPopover(st, qBtn, p)
		})
	})
}

func dockToggleBtn(p *theme.Palette, key string, height float32, ic *ui.SVG, label string, active bool, activeFG, activeBG s.Color, onClick func()) {
	btn := ui.ButtonBase().Key("dock-"+key).Style(s.Height(height), s.Grow(1), s.Basis(0), s.Padding(0, 6), s.Gap(4), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip(label).Label(label)
	fg := p.TextSecondary
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(activeBG)
		fg = activeFG
	} else if btn.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Hover)
		fg = p.Text
	} else {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Surface)
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(ic).Style(s.Width(13), s.Height(13), s.TextColor(fg), s.NoShrink(true))
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func quickAudioPopover(st *store.AppStore, anchor ui.Element, p *theme.Palette) {
	if st.PhoneMode {
		return
	}
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep st.QuickAudioPopoverOpen in a *ui.Signal and pass it
	ui.Popover(anchor, &st.QuickAudioPopoverOpen, func() {
		ui.Column().Style(s.Width(270), s.Padding(6), s.Gap(12)).Children(func() {
			QuickAudioContent(st, p)
		})
	})
}

// QuickAudioContent renders the quick audio & whisper controls shared by desktop popovers
// and mobile bottom sheets.
func QuickAudioContent(st *store.AppStore, p *theme.Palette) {
	vs := st.Voice
	ui.Column().Style(s.Gap(12)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("快捷音频控制").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text))

		// Master volume slider
		volPct := math.Round(vs.MasterVolume * 100)
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("整体播放音量").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1))
				ui.Textf("%.0f%%", volPct).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			vol := vs.MasterVolume
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep vol in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Slider(&vol, 0, 2.0).Style(s.Width(s.Percent(100))).Changed() {
				st.SetMasterVolume(vol)
			}
		})

		// Quick smart noise suppression selector
		ui.Column().Style(s.Gap(6)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("智能降噪").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
			tiers := []string{service.NoiseSuppressionOff, service.NoiseSuppressionLow, service.NoiseSuppressionMedium, service.NoiseSuppressionHigh}
			idx := 2
			if runtime.GOOS == "android" {
				idx = 0
			}
			for i, t := range tiers {
				if vs.NoiseSuppression == t {
					idx = i
				}
			}
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep idx in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&idx, "关闭", "轻度", "标准", "强力").FillEqually().Changed() {
				st.SetNoiseSuppression(tiers[idx])
			}
		})

		// Quick whisper action (desktop-only; triggered by hold hotkey)
		if runtime.GOOS != "android" {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("悄悄话").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if vs.WhisperTarget != nil {
					ui.Button("清除").Style(s.Height(26)).OnClick(func() {
						st.ClearWhisper()
					})
				}
				// TODO(mygo 1.0): this handler changes st.WhisperModal.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("选择对象").Style(s.Height(26)).OnClick(func() {
					st.QuickAudioPopoverOpen = false
					st.WhisperModal.Open = true
				})
			})
		}

		ui.Divider()
		// TODO(mygo 1.0): this handler changes st.QuickAudioPopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button("打开完整音频设置").Style(s.Width(s.Percent(100))).OnClick(func() {
			st.QuickAudioPopoverOpen = false
			st.Navigate(store.PageAudio)
		})
	})
}

func buildVoiceDockSubtitle(vs service.VoiceStatusDTO, me service.ClientDTO, muted, deafened, away bool) string {
	switch {
	case away && me.AwayMessage != "":
		return "离开：" + me.AwayMessage
	case away:
		return "离开状态"
	case deafened:
		return "已关闭声音与麦克风"
	case muted:
		return "麦克风已关闭"
	case vs.Whispering:
		return "正在发送悄悄话"
	default:
		mode := theme.CaptureModeLabel(vs.CaptureMode, vs.VADMode)
		if vs.NoiseSuppression != "" && vs.NoiseSuppression != service.NoiseSuppressionOff {
			return fmt.Sprintf("%s · 降噪中", mode)
		}
		return mode
	}
}

func dbToRatio(db float64) float64 {
	const minDB = -72.0
	const maxDB = -4.0
	if db <= minDB {
		return 0
	}
	if db >= maxDB {
		return 1
	}
	return (db - minDB) / (maxDB - minDB)
}

func chooseIcon(cond bool, a, b *ui.SVG) *ui.SVG {
	if cond {
		return a
	}
	return b
}

func chooseString(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
