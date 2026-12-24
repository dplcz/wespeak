package components

import (
	"fmt"
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// VoiceDock renders the 72px sticky bottom personal voice control bar in the left workspace pane.
func VoiceDock(c *ui.Context, st *store.AppStore) {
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

	ui.Column(c).Shrink(0).Padding(8, 10, 10, 10).Gap(7).
		Background(p.Elevated).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		// Top row: avatar + nickname + concise status (click to edit profile/away)
		profileRow := ui.Row(c).Gap(9).AlignItems(ui.Center).Radius(6).Padding(2, 4).Cursor(ui.CursorPointer)
		if profileRow.Hovered() {
			profileRow.Background(p.Hover)
		}
		if profileRow.Clicked() && hasMe {
			st.OpenProfileModal()
		}
		profileRow.Children(func() {
			AvatarBadge(c, p, me.UID, st.ClientAvatar(me.ID, me.UID), nick, 30, talking && !muted, whispering && !muted)
			ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, nick).FontSize(13).Bold().TextColor(p.Text).SingleLine()
				ui.Text(c, statusText).FontSize(11).TextColor(p.TextMuted).SingleLine()
			})
		})

		// Slim 4px live microphone capture indicator bar (GPU Painter)
		ui.Box(c).Height(4).WidthPercent(100).Radius(2).Draw(func(painter *ui.Painter, r ui.Rect) {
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
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			dockToggleBtn(c, p, "mic", btnH,
				chooseIcon(muted, theme.IconMicOff, theme.IconMic),
				chooseString(muted, "已闭麦", "闭麦"),
				muted, p.Danger, p.DangerSoft,
				func() { st.ToggleInputMute() },
			)
			dockToggleBtn(c, p, "deafen", btnH,
				chooseIcon(deafened, theme.IconDeafen, theme.IconHeadphone),
				chooseString(deafened, "已静音", "全静音"),
				deafened, p.Danger, p.DangerSoft,
				func() { st.ToggleOutputMute() },
			)
			dockToggleBtn(c, p, "away", btnH,
				theme.IconAway,
				chooseString(away, "离开中", "离开"),
				away, p.Away, p.AwaySoft,
				func() { st.ToggleAway() },
			)

			// Quick audio & whisper popover trigger
			hasWhisper := vs.WhisperTarget != nil
			qBtn := ui.ButtonBase(c.Key("quick-audio")).Height(btnH).Padding(0, 8).Gap(4).Radius(6).
				Center().Cursor(ui.CursorPointer).Tooltip("快捷音频与悄悄话").Label("快捷音频")
			fg := p.TextSecondary
			if hasWhisper || st.QuickAudioPopoverOpen {
				qBtn.Background(p.WhisperSoft)
				fg = p.Whisper
			} else if qBtn.Hovered() {
				qBtn.Background(p.Hover)
				fg = p.Text
			} else {
				qBtn.Background(p.Surface)
			}
			qBtn.Children(func() {
				ui.Icon(c, theme.IconSliders).Size(13, 13).TextColor(fg)
				ui.Icon(c, theme.IconChevronU).Size(10, 10).TextColor(fg)
			})
			if qBtn.Clicked() {
				st.QuickAudioPopoverOpen = !st.QuickAudioPopoverOpen
			}
			quickAudioPopover(c, st, qBtn, p)
		})
	})
}

func dockToggleBtn(c *ui.Context, p *theme.Palette, key string, height float32, ic *ui.SVG, label string, active bool, activeFG, activeBG ui.Color, onClick func()) {
	btn := ui.ButtonBase(c.Key("dock-"+key)).Height(height).Grow(1).Basis(0).Padding(0, 6).Gap(4).
		Radius(6).Center().Cursor(ui.CursorPointer).Tooltip(label).Label(label)
	fg := p.TextSecondary
	if active {
		btn.Background(activeBG)
		fg = activeFG
	} else if btn.Hovered() {
		btn.Background(p.Hover)
		fg = p.Text
	} else {
		btn.Background(p.Surface)
	}
	btn.Children(func() {
		ui.Icon(c, ic).Size(13, 13).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func quickAudioPopover(c *ui.Context, st *store.AppStore, anchor ui.Element, p *theme.Palette) {
	if st.PhoneMode {
		return
	}
	ui.Popover(c, anchor, &st.QuickAudioPopoverOpen, func() {
		ui.Column(c).Width(270).Padding(6).Gap(12).Children(func() {
			QuickAudioContent(c, st, p)
		})
	})
}

// QuickAudioContent renders the quick audio & whisper controls shared by desktop popovers
// and mobile bottom sheets.
func QuickAudioContent(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	vs := st.Voice
	ui.Column(c).Gap(12).Children(func() {
		ui.Text(c, "快捷音频控制").FontSize(14).Bold().TextColor(p.Text)

		// Master volume slider
		volPct := math.Round(vs.MasterVolume * 100)
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Children(func() {
				ui.Text(c, "整体播放音量").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
				ui.Textf(c, "%.0f%%", volPct).FontSize(12.5).Bold().FontFeatures("tnum")
			})
			vol := vs.MasterVolume
			if ui.Slider(c, &vol, 0, 2.0).WidthPercent(100).Changed() {
				st.SetMasterVolume(vol)
			}
		})

		// Quick smart noise suppression selector
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "智能降噪").FontSize(12.5).TextColor(p.TextSecondary)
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
			if ui.Segmented(c, &idx, "关闭", "轻度", "标准", "强力").FillEqually().Changed() {
				st.SetNoiseSuppression(tiers[idx])
			}
		})

		// Quick whisper action (desktop-only; triggered by hold hotkey)
		if runtime.GOOS != "android" {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "悄悄话").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
				if vs.WhisperTarget != nil {
					if ui.Button(c, "清除").Height(26).Clicked() {
						st.ClearWhisper()
					}
				}
				if ui.Button(c, "选择对象").Height(26).Clicked() {
					st.QuickAudioPopoverOpen = false
					st.WhisperModal.Open = true
				}
			})
		}

		ui.Divider(c)
		if ui.Button(c, "打开完整音频设置").WidthPercent(100).Clicked() {
			st.QuickAudioPopoverOpen = false
			st.Navigate(store.PageAudio)
		}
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
