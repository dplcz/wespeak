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

type voiceAvatarKey struct {
	uid        string
	bmp        *ui.Bitmap
	name       string
	talking    bool
	whispering bool
	dark       bool
}

// The desktop composer shares this height so the two work surfaces align.
const voiceDockHeight = 108

// VoiceDock keeps personal voice controls visible at the bottom of the channel tree.
func VoiceDock(st *store.AppStore) {
	quickOpen := ui.NewSignal(st.QuickAudioPopoverOpen)
	ui.Watch(func() bool {
		st.Revision.Get()
		return st.QuickAudioPopoverOpen
	}, func(v, _ bool) {
		if quickOpen.Peek() != v {
			quickOpen.Set(v)
		}
	})
	ui.Watch(quickOpen.Get, func(v, prev bool) {
		if v != prev && st.QuickAudioPopoverOpen != v {
			st.QuickAudioPopoverOpen = v
			st.Bump()
		}
	})

	dockState := func() (me service.ClientDTO, hasMe bool, nick, statusText string, talking, whispering, muted, deafened, away bool) {
		st.Revision.Get()
		me, hasMe = st.OwnClient()
		vs := st.Voice
		nick = me.Name
		if nick == "" {
			nick = st.QuickConnect.Nickname
		}
		if nick == "" {
			nick = "未命名"
		}
		if hasMe {
			vs.Talking, vs.Whispering = me.IsTalking, me.IsWhispering
		}
		talking, whispering = vs.Talking, vs.Whispering
		muted = vs.InputMuted || me.InputMuted
		deafened = vs.OutputMuted || me.OutputMuted
		away = me.IsAway
		statusText = buildVoiceDockSubtitle(vs, me, muted, deafened, away)
		return
	}

	ui.Column().Style(
		s.NoShrink(true),
		s.MinHeight(voiceDockHeight), s.Justify(s.Center),
		s.Padding(8, 10),
		s.Gap(6),
		s.Background(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().Elevated
		}),
		s.BorderColor(func() s.Color {
			st.Revision.Get()
			return st.PaletteTokens().Border
		}),
		s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		// Top row: avatar + nickname + concise status (click to edit profile/away)
		profileHover := ui.NewSignal(false)
		profileRow := ui.Row().Style(
			s.Gap(9),
			s.Align(s.Center),
			s.Radius(6),
			s.Padding(2, 4),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				st.Revision.Get()
				if profileHover.Get() {
					return s.Background(st.PaletteTokens().Hover)
				}
				return s.Attr{}
			}),
		).OnHover(profileHover.Set).OnClick(func() {
			if _, ok := st.OwnClient(); ok {
				st.OpenProfileModal()
				st.Bump()
			}
		})
		profileRow.Children(func() {
			ui.DynamicOn(func() voiceAvatarKey {
				me, _, nick, _, talking, whispering, muted, _, _ := dockState()
				p := st.PaletteTokens()
				return voiceAvatarKey{
					uid:        me.UID,
					bmp:        st.ClientAvatar(me.ID, me.UID),
					name:       nick,
					talking:    talking && !muted,
					whispering: whispering && !muted,
					dark:       p.Dark,
				}
			}, func(k voiceAvatarKey) {
				AvatarBadge(st.PaletteTokens(), k.uid, k.bmp, k.name, 32, k.talking, k.whispering)
			})
			ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					_, _, nick, _, _, _, _, _, _ := dockState()
					return nick
				}).Style(
					s.FontSize(theme.SizeBody),
					s.FontWeight(s.Semibold),
					s.TextColor(func() s.Color {
						st.Revision.Get()
						return st.PaletteTokens().Text
					}),
					s.SingleLine(true),
				).TooltipTruncated()
				ui.Text(func() string {
					_, _, _, statusText, _, _, _, _, _ := dockState()
					return statusText
				}).Style(
					s.FontSize(theme.SizeMeta),
					s.TextColor(func() s.Color {
						st.Revision.Get()
						return st.PaletteTokens().TextMuted
					}),
					s.SingleLine(true),
				).TooltipTruncated()
			})
		})

		// Slim 4px live microphone capture indicator bar (GPU Painter).
		// Driven exclusively by AudioLevelSeq so 20Hz meter ticks only repaint this bar.
		var meterBar ui.Element
		meterBar = ui.Box().Style(s.Height(4), s.Width(s.Percent(100)), s.Radius(2)).Draw(func(painter *ui.Painter, r ui.Rect) {
			curP := st.PaletteTokens()
			painter.Fill(r, curP.MeterTrack, 1.5)
			me, hasMe := st.OwnClient()
			vs := st.Voice
			if vs.InputMuted || me.InputMuted || vs.OutputMuted || me.OutputMuted {
				return
			}
			lvl := st.AudioLevel()
			norm := float32(dbToRatio(lvl.RMSDB))
			if norm < 0.01 {
				return
			}
			talking, whispering := vs.Talking, vs.Whispering
			if hasMe {
				talking, whispering = me.IsTalking, me.IsWhispering
			}
			fillColor := curP.Accent
			if lvl.Whispering || whispering {
				fillColor = curP.Whisper
			} else if lvl.Active || talking {
				fillColor = curP.Talking
			}
			w := max(float32(3), r.W*norm)
			painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, fillColor, 1.5)
		})
		ui.Effect(func() {
			st.AudioLevelSeq.Get()
			meterBar.Repaint()
		})
		ui.Effect(func() {
			st.Revision.Get()
			meterBar.Repaint()
		})

		// Bottom row: 4 primary voice controls (闭麦 / 全静音 / 离开 / 悄悄话+快捷音频)
		btnH := float32(32)
		if st.PhoneMode {
			btnH = 34
		}
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			dockToggleBtn(st, "mic", btnH,
				func() *ui.SVG {
					_, _, _, _, _, _, muted, _, _ := dockState()
					return chooseIcon(muted, theme.IconMicOff, theme.IconMic)
				},
				func() string {
					_, _, _, _, _, _, muted, _, _ := dockState()
					return chooseString(muted, "已闭麦", "闭麦")
				},
				func() bool {
					_, _, _, _, _, _, muted, _, _ := dockState()
					return muted
				},
				func(p *theme.Palette) (s.Color, s.Color) { return p.Danger, p.DangerSoft },
				func() { st.ToggleInputMute(); st.Bump() },
			)
			dockToggleBtn(st, "deafen", btnH,
				func() *ui.SVG {
					_, _, _, _, _, _, _, deafened, _ := dockState()
					return chooseIcon(deafened, theme.IconDeafen, theme.IconHeadphone)
				},
				func() string {
					_, _, _, _, _, _, _, deafened, _ := dockState()
					return chooseString(deafened, "已静音", "全静音")
				},
				func() bool {
					_, _, _, _, _, _, _, deafened, _ := dockState()
					return deafened
				},
				func(p *theme.Palette) (s.Color, s.Color) { return p.Danger, p.DangerSoft },
				func() { st.ToggleOutputMute(); st.Bump() },
			)
			dockToggleBtn(st, "away", btnH,
				func() *ui.SVG { return theme.IconAway },
				func() string {
					_, _, _, _, _, _, _, _, away := dockState()
					return chooseString(away, "离开中", "离开")
				},
				func() bool {
					_, _, _, _, _, _, _, _, away := dockState()
					return away
				},
				func(p *theme.Palette) (s.Color, s.Color) { return p.Away, p.AwaySoft },
				func() { st.ToggleAway(); st.Bump() },
			)

			// Quick audio & whisper popover trigger
			qHover := ui.NewSignal(false)
			qFG := func() s.Color {
				st.Revision.Get()
				p := st.PaletteTokens()
				if st.Voice.WhisperTarget != nil || quickOpen.Get() {
					return p.Whisper
				}
				if qHover.Get() {
					return p.Text
				}
				return p.TextSecondary
			}
			qBtn := ui.ButtonBase().Key("quick-audio").Style(
				s.Height(btnH),
				s.Width(btnH), s.NoShrink(true),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					st.Revision.Get()
					p := st.PaletteTokens()
					if st.Voice.WhisperTarget != nil || quickOpen.Get() {
						return p.WhisperSoft
					}
					if qHover.Get() {
						return p.Hover
					}
					return p.Elevated
				}),
			).Tooltip("快捷音频与悄悄话").Label("快捷音频").OnHover(qHover.Set).OnClick(func() {
				next := !quickOpen.Peek()
				quickOpen.Set(next)
				st.QuickAudioPopoverOpen = next
				st.Bump()
			})
			qBtn.Children(func() {
				ui.Icon(theme.IconSliders).Style(s.Width(16), s.Height(16), s.TextColor(qFG))
			})
			quickAudioPopover(st, qBtn, quickOpen)
		})
	})
}

func dockToggleBtn(
	st *store.AppStore,
	key string,
	height float32,
	iconFn func() *ui.SVG,
	labelFn func() string,
	activeFn func() bool,
	colorsFn func(*theme.Palette) (fg, bg s.Color),
	onClick func(),
) {
	hover := ui.NewSignal(false)
	fgFn := func() s.Color {
		st.Revision.Get()
		p := st.PaletteTokens()
		if activeFn() {
			fg, _ := colorsFn(p)
			return fg
		}
		if hover.Get() {
			return p.Text
		}
		return p.TextSecondary
	}
	btn := ui.ButtonBase().Key("dock-"+key).Style(
		s.Height(height),
		s.Grow(1),
		s.Basis(0),
		s.Padding(0, 2),
		s.Gap(4),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			st.Revision.Get()
			p := st.PaletteTokens()
			if activeFn() {
				_, bg := colorsFn(p)
				return bg
			}
			if hover.Get() {
				return p.Hover
			}
			return p.Elevated
		}),
	).Tooltip(labelFn).Label(labelFn).OnHover(hover.Set).OnClick(func() {
		if onClick != nil {
			onClick()
		}
	})
	btn.Children(func() {
		ui.Icon(iconFn).Style(s.Width(15), s.Height(15), s.TextColor(fgFn), s.NoShrink(true))
		ui.Text(labelFn).Style(s.FontSize(theme.SizeMeta), s.FontWeight(500), s.TextColor(fgFn), s.SingleLine(true))
	})
}

func quickAudioPopover(st *store.AppStore, anchor ui.Element, open *ui.Signal[bool]) {
	if st.PhoneMode {
		return
	}
	ui.Popover(anchor, open, func(panel ui.Element) {
		panel.Style(s.Width(270), s.Padding(6))
		QuickAudioContent(st, st.PaletteTokens())
	}, ui.Placement{Side: ui.SideTop})
}

// QuickAudioContent renders the quick audio & whisper controls shared by desktop popovers
// and mobile bottom sheets.
func QuickAudioContent(st *store.AppStore, p *theme.Palette) {
	vol := ui.NewSignal(st.Voice.MasterVolume)
	ui.Watch(func() float64 {
		st.Revision.Get()
		return st.Voice.MasterVolume
	}, func(v, _ float64) {
		if math.Abs(vol.Peek()-v) > 1e-6 {
			vol.Set(v)
		}
	})

	tiers := []string{service.NoiseSuppressionOff, service.NoiseSuppressionLow, service.NoiseSuppressionMedium, service.NoiseSuppressionHigh}
	nsIndex := func(level string) int {
		idx := 2
		if runtime.GOOS == "android" {
			idx = 0
		}
		for i, t := range tiers {
			if level == t {
				idx = i
			}
		}
		return idx
	}
	tierIdx := ui.NewSignal(nsIndex(st.Voice.NoiseSuppression))
	ui.Watch(func() int {
		st.Revision.Get()
		return nsIndex(st.Voice.NoiseSuppression)
	}, func(v, _ int) {
		if tierIdx.Peek() != v {
			tierIdx.Set(v)
		}
	})

	textColor := func() s.Color {
		st.Revision.Get()
		return st.PaletteTokens().Text
	}
	secColor := func() s.Color {
		st.Revision.Get()
		return st.PaletteTokens().TextSecondary
	}

	ui.Column().Style(s.Gap(12)).Children(func() {
		ui.Text("快捷音频控制").Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.TextColor(textColor))

		// Master volume slider
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				ui.Text("整体播放音量").Style(s.FontSize(theme.SizeBody), s.TextColor(secColor), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%.0f%%", math.Round(vol.Get()*100))
				}).Style(s.FontSize(theme.SizeBody), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(textColor))
			})
			ui.Slider(vol, 0, 2.0).Style(s.Width(s.Percent(100))).OnChange(func() {
				st.SetMasterVolume(vol.Peek())
				st.Bump()
			})
		})

		// Quick smart noise suppression selector
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Text("智能降噪").Style(s.FontSize(theme.SizeBody), s.TextColor(secColor))
			ui.Segmented(tierIdx, "关闭", "轻度", "标准", "强力").FillEqually().OnChange(func() {
				idx := tierIdx.Peek()
				if idx >= 0 && idx < len(tiers) {
					st.SetNoiseSuppression(tiers[idx])
					st.Bump()
				}
			})
		})

		// Quick whisper action (desktop-only; triggered by hold hotkey)
		if runtime.GOOS != "android" {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("悄悄话").Style(s.FontSize(theme.SizeBody), s.TextColor(secColor), s.Grow(1))
				ui.Show(func() bool {
					st.Revision.Get()
					return st.Voice.WhisperTarget != nil
				}, func() {
					ui.Button("清除").Style(s.Height(26)).OnClick(func() {
						st.ClearWhisper()
						st.Bump()
					})
				})
				ui.Button("选择对象").Style(s.Height(26)).OnClick(func() {
					st.QuickAudioPopoverOpen = false
					st.WhisperModal.Open = true
					st.Bump()
				})
			})
		}

		ui.Divider()
		ui.Button("打开完整音频设置").Style(s.Width(s.Percent(100))).OnClick(func() {
			st.QuickAudioPopoverOpen = false
			st.Navigate(store.PageAudio)
		})
	})
	_ = p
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
