package views

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/components"
	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/cmd/ts3gui/internal/theme"
	"ts3client/service"
)

// AudioView renders the L2 Audio Settings page with strictly plain-language labels,
// offline/online microphone testing, 4-mode activation controls, smart noise suppression,
// input gain, auto volume balance, master playback volume, and whisper target summary.
func AudioView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	vs := st.Voice

	ui.Scroll(c).Fill().Background(p.Base).Padding(22, 28).Gap(16).Children(func() {
		ui.Column(c).MaxWidth(860).Gap(16).Children(func() {
			// Page heading
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Children(func() {
					ui.Text(c, "音频设置").FontSize(22).Bold().TextColor(p.Text)
					ui.Text(c, "选择麦克风与扬声器、测试收音效果并调整通话声音").FontSize(13).TextColor(p.TextMuted)
				})
				if ui.Button(c, "刷新设备").Clicked() {
					st.RefreshDevices()
				}
			})

			// Card 1: Devices
			settingsCard(c, p, "声音设备", func() {
				ui.Grid(c).Columns(2).Gap(14).Children(func() {
					// Microphone dropdown
					ui.Column(c).Gap(6).Children(func() {
						ui.Text(c, "麦克风").FontSize(13).FontWeight(500).TextColor(p.TextSecondary)
						inOpts, inSelected, idByLabel := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
						if ui.Select(c, &inSelected, inOpts).WidthPercent(100).Changed() {
							st.SetInputDevice(idByLabel[inSelected])
						}
					})
					// Speaker / Headphones dropdown
					ui.Column(c).Gap(6).Children(func() {
						ui.Text(c, "扬声器与耳机").FontSize(13).FontWeight(500).TextColor(p.TextSecondary)
						outOpts, outSelected, idByLabel := buildDeviceSelectOptions(st.PlaybackDevices, st.Settings.Audio.OutputDevice)
						if ui.Select(c, &outSelected, outOpts).WidthPercent(100).Changed() {
							st.SetOutputDevice(idByLabel[outSelected])
						}
					})
				})
			})

			// Card 2: Microphone Test (works offline & online)
			settingsCard(c, p, "麦克风测试", func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					if st.IsConnected() && vs.Running {
						ui.Text(c, "通话中已实时显示麦克风音量").FontSize(12.5).TextColor(p.TextMuted).Grow(1)
					} else if st.MicTest.Running {
						ui.Text(c, "请对着麦克风正常说话，观察音量变化").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
					} else {
						ui.Text(c, "点击开始试麦即可测试收音与降噪效果").FontSize(12.5).TextColor(p.TextMuted).Grow(1)
					}

					if !st.IsConnected() || !vs.Running {
						loop := st.MicTestLoopback
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							if ui.Switch(c, &loop).Label("监听自己声音").Changed() {
								st.ToggleMicTestLoopback(loop)
							}
							ui.Text(c, "监听自己声音").FontSize(12.5).TextColor(p.TextSecondary)
						})

						if st.MicTest.Running {
							if ui.Button(c, "停止试麦").Height(32).Clicked() {
								st.StopMicTest()
							}
						} else {
							if ui.PrimaryButton(c, "开始试麦").Height(32).Clicked() {
								st.StartMicTest()
							}
						}
					}
				})

				components.MicMeter(c, st)
			})

			// Card 3: Capture Mode (4-way plain-language selector + contextual parameters)
			settingsCard(c, p, "开麦方式", func() {
				modeIdx := currentCaptureIndex(vs.CaptureMode, vs.VADMode)
				if ui.Segmented(c, &modeIdx, "自动识别说话", "手动音量触发", "按键说话", "持续开麦").FillEqually().Changed() {
					switch modeIdx {
					case 0:
						st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeAuto)
					case 1:
						st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeManual)
					case 2:
						st.SetCaptureAndVADMode(service.CaptureModePTT, "")
					case 3:
						st.SetCaptureAndVADMode(service.CaptureModeContinuous, "")
					}
				}

				switch modeIdx {
				case 0:
					sensPct := math.Round(vs.VADSensitivity * 100)
					ui.Column(c).Gap(4).Children(func() {
						ui.Row(c).Children(func() {
							ui.Text(c, "说话识别灵敏度").FontSize(13).TextColor(p.TextSecondary).Grow(1)
							ui.Textf(c, "%.0f%%", sensPct).FontSize(13).Bold().FontFeatures("tnum")
						})
						if ui.Slider(c, &sensPct, 0, 100).WidthPercent(100).Changed() {
							v := sensPct / 100.0
							st.SetVADParams(&v, nil, nil)
						}
					})
					hangoverRow(c, st, p, vs.VADHangoverMs)

				case 1:
					// Map internal threshold [-75, -10] to an intuitive 0..100 trigger scale
					thrVal := vs.VADThresholdDB
					if thrVal == 0 {
						thrVal = -45
					}
					ui.Column(c).Gap(4).Children(func() {
						ui.Row(c).Children(func() {
							ui.Text(c, "触发音量阈值").FontSize(13).TextColor(p.TextSecondary).Grow(1)
							ui.Textf(c, "%.0f", math.Round(thrVal+80)).FontSize(13).Bold().FontFeatures("tnum")
						})
						if ui.Slider(c, &thrVal, -75, -10).WidthPercent(100).Changed() {
							v := thrVal
							st.SetVADParams(nil, &v, nil)
						}
					})
					hangoverRow(c, st, p, vs.VADHangoverMs)

				case 2:
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "按键说话快捷键").FontSize(13).TextColor(p.TextSecondary).Grow(1)
						if ui.Button(c, "CapsLock").Height(30).Tooltip("设为大小写切换键").Clicked() {
							st.CancelHotkeyRecording()
							st.SetHotkey("ptt", "CapsLock")
						}
						if ui.Button(c, "侧键4").Height(30).Tooltip("设为鼠标前侧键").Clicked() {
							st.CancelHotkeyRecording()
							st.SetHotkey("ptt", "Mouse4")
						}
						if ui.Button(c, "侧键5").Height(30).Tooltip("设为鼠标后侧键").Clicked() {
							st.CancelHotkeyRecording()
							st.SetHotkey("ptt", "Mouse5")
						}
						pttKey := st.Settings.Hotkeys.PushToTalk
						if pttKey == "" {
							pttKey = "未设置"
						}
						if st.RecordingHotkey == "ptt" {
							if ui.PrimaryButton(c, "请按下按键…（按 Esc 取消）").Height(30).Clicked() {
								st.CancelHotkeyRecording()
							}
						} else {
							if ui.Button(c, pttKey).MinWidth(108).Height(30).Clicked() {
								st.BeginHotkeyRecording("ptt")
							}
						}
						if st.Settings.Hotkeys.PushToTalk != "" {
							if ui.Button(c, "清除").Height(30).Clicked() {
								st.CancelHotkeyRecording()
								st.SetHotkey("ptt", "")
							}
						}
					})
					ui.Text(c, "点击录制后可直接按下大小写切换键（CapsLock）、鼠标侧键（Mouse4/Mouse5）或常用键盘按键").FontSize(12).TextColor(p.TextMuted)

				case 3:
					ui.Text(c, "麦克风将保持持续开启，可随时在左下角点击闭麦").FontSize(12.5).TextColor(p.TextMuted)
				}
			})

			// Card 4: Noise Suppression & Volume
			settingsCard(c, p, "降噪与音量", func() {
				// Smart noise suppression 4 tiers
				ui.Column(c).Gap(6).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "智能降噪").FontSize(13).FontWeight(500).TextColor(p.TextSecondary).Grow(1)
						ui.Text(c, "音乐频道自动关闭").FontSize(12).TextColor(p.TextMuted)
					})
					tiers := []string{
						service.NoiseSuppressionOff,
						service.NoiseSuppressionLow,
						service.NoiseSuppressionMedium,
						service.NoiseSuppressionHigh,
					}
					tierIdx := 2
					for i, t := range tiers {
						if vs.NoiseSuppression == t {
							tierIdx = i
						}
					}
					if ui.Segmented(c, &tierIdx, "关闭", "轻度", "标准", "强力").FillEqually().Changed() {
						st.SetNoiseSuppression(tiers[tierIdx])
					}
				})

				// Mic input gain
				gain := vs.InputGainDB
				ui.Column(c).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "麦克风音量增益").FontSize(13).TextColor(p.TextSecondary).Grow(1)
						sign := ""
						if gain > 0 {
							sign = "+"
						}
						ui.Textf(c, "%s%.1f", sign, gain).FontSize(13).Bold().FontFeatures("tnum")
						if gain != 0 {
							if ui.Button(c, "归零").Height(24).Clicked() {
								st.SetInputGain(0)
							}
						}
					})
					if ui.Slider(c, &gain, -24, 24).WidthPercent(100).Changed() {
						st.SetInputGain(gain)
					}
				})

				// Auto volume balance toggle
				dspOn := vs.SpeechDSPEnabled
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "自动音量平衡").FontSize(13).FontWeight(500).TextColor(p.Text)
						ui.Text(c, "自动柔化忽大忽小的人声，让对方听得更舒适").FontSize(12).TextColor(p.TextMuted)
					})
					if ui.Switch(c, &dspOn).Label("自动音量平衡").Changed() {
						st.SetSpeechDSP(dspOn)
					}
				})

				ui.Divider(c)

				// Master playback volume
				masterVol := vs.MasterVolume
				if masterVol == 0 && st.Settings.Audio.MasterVolume > 0 {
					masterVol = st.Settings.Audio.MasterVolume
				}
				ui.Column(c).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "整体播放音量").FontSize(13).TextColor(p.TextSecondary).Grow(1)
						ui.Textf(c, "%.0f%%", math.Round(masterVol*100)).FontSize(13).Bold().FontFeatures("tnum")
					})
					if ui.Slider(c, &masterVol, 0, 2.0).WidthPercent(100).Changed() {
						st.SetMasterVolume(masterVol)
					}
				})
			})

			// Card 5: Whisper strip
			settingsCard(c, p, "悄悄话（密语）", func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "发送对象："+describeWhisperTarget(st)).FontSize(13).TextColor(p.Text)
						hk := st.Settings.Hotkeys.Whisper
						if hk == "" {
							hk = "未设置快捷键"
						} else {
							hk = "按住 " + hk + " 发送"
						}
						ui.Text(c, hk).FontSize(12).TextColor(p.TextMuted)
					})
					if st.RecordingHotkey == "whisper" {
						if ui.PrimaryButton(c, "请按下按键…").Height(30).Clicked() {
							st.CancelHotkeyRecording()
						}
					} else {
						if ui.Button(c, "设置快捷键").Height(30).Clicked() {
							st.BeginHotkeyRecording("whisper")
						}
					}
					if ui.Button(c, "选择对象").Height(30).Clicked() {
						st.WhisperModal.Open = true
					}
					if vs.WhisperTarget != nil {
						if ui.Button(c, "清除").Height(30).Clicked() {
							st.ClearWhisper()
						}
					}
				})
			})
		})
	})
}

func hangoverRow(c *ui.Context, st *store.AppStore, p *theme.Palette, hangMs int) {
	if hangMs <= 0 {
		hangMs = 500
	}
	v := float64(hangMs)
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Children(func() {
			ui.Text(c, "收尾延时").FontSize(13).TextColor(p.TextSecondary).Grow(1)
			ui.Textf(c, "%.0f 毫秒", v).FontSize(12.5).Bold().FontFeatures("tnum")
		})
		if ui.Slider(c, &v, 100, 1500).WidthPercent(100).Changed() {
			ms := int(math.Round(v/50) * 50)
			st.SetVADParams(nil, nil, &ms)
		}
	})
}

func settingsCard(c *ui.Context, p *theme.Palette, title string, body func()) {
	ui.Column(c).Padding(18).Gap(12).Radius(12).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Text(c, title).FontSize(15).Bold().TextColor(p.Text)
		body()
	})
}

func buildDeviceSelectOptions(devices []service.AudioDeviceDTO, activeID string) (opts []string, selected string, idByLabel map[string]string) {
	idByLabel = make(map[string]string, len(devices)+1)
	defaultLabel := "系统默认"
	opts = append(opts, defaultLabel)
	idByLabel[defaultLabel] = ""
	selected = defaultLabel

	for _, d := range devices {
		lbl := theme.DeviceDisplayName(d.Name, d.IsDefault)
		if _, exists := idByLabel[lbl]; exists {
			lbl = lbl + " (" + d.ID[:min(6, len(d.ID))] + ")"
		}
		opts = append(opts, lbl)
		idByLabel[lbl] = d.ID
		if activeID != "" && (d.ID == activeID || d.Name == activeID) {
			selected = lbl
		}
	}
	return opts, selected, idByLabel
}

func currentCaptureIndex(captureMode, vadMode string) int {
	switch captureMode {
	case service.CaptureModePTT:
		return 2
	case service.CaptureModeContinuous:
		return 3
	default:
		if vadMode == service.VADModeManual {
			return 1
		}
		return 0
	}
}

func describeWhisperTarget(st *store.AppStore) string {
	wt := st.Voice.WhisperTarget
	if wt == nil {
		return "尚未设置"
	}
	if wt.GroupMode {
		return "按分组发送"
	}
	sess := st.Session()
	parts := make([]string, 0, len(wt.ClientIDs)+len(wt.ChannelIDs))
	for _, cid := range wt.ClientIDs {
		if cl, ok := sess.ClientsByID[cid]; ok {
			parts = append(parts, cl.Name)
		} else {
			parts = append(parts, fmt.Sprintf("成员 #%d", cid))
		}
	}
	for _, chid := range wt.ChannelIDs {
		if ch, ok := sess.ChannelsByID[chid]; ok {
			parts = append(parts, "频道「"+ch.Name+"」")
		} else {
			parts = append(parts, fmt.Sprintf("频道 #%d", chid))
		}
	}
	if len(parts) == 0 {
		return "尚未设置"
	}
	return strings.Join(parts, "、")
}
