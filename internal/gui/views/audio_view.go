package views

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// AudioView renders the L2 Audio Settings page with strictly plain-language labels,
// offline/online microphone testing, 4-mode activation controls, smart noise suppression,
// input gain, auto volume balance, master playback volume, whisper target summary,
// and phone Bluetooth audio receiver controls.
func AudioView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	vs := st.Voice

	padY, padX, gap := float32(22), float32(28), float32(16)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	ui.Scroll(c).Fill().MinHeight(0).Background(p.Base).Padding(padY, padX).Gap(gap).Children(func() {
		ui.Column(c).MaxWidth(860).WidthPercent(100).Gap(gap).Children(func() {
			// Page heading (MobileTopBar already shows title + refresh on phone)
			if !st.PhoneMode {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "音频设置").FontSize(22).Bold().TextColor(p.Text)
						ui.Text(c, "选择麦克风与扬声器、测试收音效果并调整通话声音").FontSize(13).TextColor(p.TextMuted)
					})
					if ui.Button(c, "刷新设备").Clicked() {
						st.RefreshDevices()
						st.RefreshBluetoothAudio()
					}
				})
			}

			// Card 1: Devices (desktop only; Android routes audio via system communication mode)
			if runtime.GOOS != "android" {
				settingsCard(c, p, "声音设备", func() {
					cols := 2
					if st.PhoneMode {
						cols = 1
					}
					ui.Grid(c).Columns(cols).Gap(12).Children(func() {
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
			}

			// Card 2: Microphone Test (works offline & online)
			settingsCard(c, p, "麦克风测试", func() {
				renderMicTestHint := func() {
					if st.IsConnected() && vs.Running {
						ui.Text(c, "通话中已实时显示麦克风音量").FontSize(12.5).TextColor(p.TextMuted).Grow(1)
					} else if st.MicTest.Running {
						ui.Text(c, "请对着麦克风正常说话，观察音量变化").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
					} else {
						ui.Text(c, "点击开始试麦即可测试收音与降噪效果").FontSize(12.5).TextColor(p.TextMuted).Grow(1)
					}
				}
				renderMicTestActions := func() {
					if st.IsConnected() && vs.Running {
						return
					}
					loop := st.MicTestLoopback
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						if ui.Switch(c, &loop).Label("监听自己声音").Changed() {
							st.ToggleMicTestLoopback(loop)
						}
						ui.Text(c, "监听自己声音").FontSize(12.5).TextColor(p.TextSecondary)
					})
					if st.PhoneMode {
						ui.Spacer(c)
					}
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
				if st.PhoneMode {
					ui.Column(c).Gap(10).Children(func() {
						renderMicTestHint()
						if !st.IsConnected() || !vs.Running {
							ui.Row(c).Gap(10).AlignItems(ui.Center).Children(renderMicTestActions)
						}
					})
				} else {
					ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						renderMicTestHint()
						renderMicTestActions()
					})
				}

				components.MicMeter(c, st)
			})

			// Card 3: Capture Mode (Android hides desktop-only Push-to-Talk)
			settingsCard(c, p, "开麦方式", func() {
				if runtime.GOOS == "android" {
					modeIdx := 0
					if vs.CaptureMode == service.CaptureModeContinuous {
						modeIdx = 2
					} else if vs.CaptureMode != service.CaptureModePTT && vs.VADMode == service.VADModeManual {
						modeIdx = 1
					}
					if ui.Segmented(c, &modeIdx, "自动识别", "手动阈值", "持续开麦").FillEqually().Changed() {
						switch modeIdx {
						case 0:
							st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeAuto)
						case 1:
							st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeManual)
						case 2:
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
						ui.Text(c, "麦克风将保持持续开启，可随时在通话控制区点击闭麦").FontSize(12.5).TextColor(p.TextMuted)
					}
					return
				}

				modeIdx := currentCaptureIndex(vs.CaptureMode, vs.VADMode)
				var modeSeg ui.Element
				if st.PhoneMode {
					modeSeg = ui.Segmented(c, &modeIdx, "自动识别", "手动阈值", "按键说话", "持续开麦").FillEqually()
				} else {
					modeSeg = ui.Segmented(c, &modeIdx, "自动识别说话", "手动音量触发", "按键说话", "持续开麦").FillEqually()
				}
				if modeSeg.Changed() {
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
					ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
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
							if hotkeyRecorder(c, st, "ptt", "请按下按键…（按 Esc 取消）").Height(30).Clicked() {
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
					ui.Text(c, holdKeyHint(st, false)).FontSize(12).TextColor(p.TextMuted)

				case 3:
					hint := "麦克风将保持持续开启，可随时在左下角点击闭麦"
					if st.PhoneMode {
						hint = "麦克风将保持持续开启，可随时在通话控制区点击闭麦"
					}
					ui.Text(c, hint).FontSize(12.5).TextColor(p.TextMuted)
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
					if runtime.GOOS == "android" {
						tierIdx = 0
					}
					for i, t := range tiers {
						if vs.NoiseSuppression == t {
							tierIdx = i
						}
					}
					if ui.Segmented(c, &tierIdx, "关闭", "轻度", "标准", "强力").FillEqually().Changed() {
						st.SetNoiseSuppression(tiers[tierIdx])
					}
					if runtime.GOOS == "android" {
						ui.Text(c, "默认优先使用系统通话降噪以节省电量；嘈杂环境可按需开启软件降噪").FontSize(12).TextColor(p.TextMuted)
					}
				})

				if vs.EchoCancellationSupported {
					enabled := vs.EchoCancellation
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, "回声消除").FontSize(13).FontWeight(500).TextColor(p.Text)
							ui.Text(c, "用扬声器通话时，减少对方听到的回声。戴耳机时可关闭。").FontSize(12).TextColor(p.TextMuted)
						})
						if ui.Switch(c.Key("echo-cancellation"), &enabled).Label("回声消除开关").Shrink(0).Disabled(st.EchoCancellationSaving).Changed() {
							st.SetEchoCancellation(enabled)
						}
					})
				}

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

			// Card 5: Whisper strip (desktop-only; triggered by hold hotkey)
			if runtime.GOOS != "android" {
				settingsCard(c, p, "悄悄话（密语）", func() {
					ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, "发送对象："+describeWhisperTarget(st)).FontSize(13).TextColor(p.Text)
							hk := st.Settings.Hotkeys.Whisper
							if hk == "" {
								hk = "未设置快捷键"
							} else {
								hk = "按住 " + hk + " 发送"
							}
							ui.Text(c, hk).FontSize(12).TextColor(p.TextMuted)
						})
						ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
							if st.RecordingHotkey == "whisper" {
								if hotkeyRecorder(c, st, "whisper", "请按下按键…").Height(30).Clicked() {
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
			}

			// Card 6: Phone Bluetooth Audio Receiver (desktop-only feature)
			if runtime.GOOS != "android" {
				renderBluetoothAudioCard(c, st, p)
			}
		})
	})
}

func renderBluetoothAudioCard(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	bt := st.BluetoothAudio

	settingsCard(c, p, "手机蓝牙音频接收", func() {
		if !bt.Supported {
			hint := "当前系统不支持接收手机蓝牙音频。"
			switch runtime.GOOS {
			case "windows":
				hint = "接收手机音频需要 Windows 10 2004 及以上或 Windows 11，请确认蓝牙已开启。"
			case "darwin":
				hint = "Mac 版暂不支持接收手机蓝牙音频。支持隔空播放的设备可使用系统的“隔空播放接收器”。"
			case "linux":
				hint = "当前无法接收手机音频。请确认系统蓝牙已开启，音频服务支持接收手机媒体声音。"
			}
			ui.Text(c, hint).
				FontSize(12.5).TextColor(p.TextMuted)
			return
		}

		// Status badge row
		statusText := "未连接"
		statusCol := p.TextMuted
		statusBG := p.Elevated
		switch {
		case bt.WakeRouteRunning:
			statusText = "正在刷新音频输出…"
			statusCol = p.Accent
			statusBG = p.AccentSoft
		case bt.State == store.BTAudioStateConnected:
			if name := bt.ActiveDisplayName(); name != "" {
				statusText = "已连接 · " + name
			} else {
				statusText = "已连接"
			}
			statusCol = p.Talking
			statusBG = p.TalkingSoft
		case bt.State == store.BTAudioStateConnecting || bt.Busy:
			statusText = "正在连接…"
			statusCol = p.Accent
			statusBG = p.AccentSoft
		}

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "连接已配对手机的媒体音频，声音由系统播放到电脑的输出设备。").
				FontSize(12.5).TextColor(p.TextMuted).Grow(1)
			ui.Text(c, statusText).FontSize(11.5).FontWeight(500).TextColor(statusCol).
				Padding(3, 10).Radius(999).Background(statusBG)
		})

		// Device dropdown + Connect/Disconnect + Wake Route button
		btOpts, btSelected, btIDByLabel := buildBTDeviceSelectOptions(bt.Devices, bt.TargetDeviceID(), bt.Config.LastDeviceName)
		hasDevice := len(bt.Devices) > 0 || bt.TargetDeviceID() != ""
		isConnected := bt.State == store.BTAudioStateConnected
		isConnecting := bt.State == store.BTAudioStateConnecting

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).MinWidth(0).Children(func() {
				if ui.Select(c, &btSelected, btOpts).WidthPercent(100).Disabled(bt.Busy || isConnected).Changed() {
					st.SelectBluetoothAudioDevice(btIDByLabel[btSelected])
				}
			})

			refreshLbl := "刷新"
			if bt.LoadingDevices {
				refreshLbl = "刷新中…"
			}
			if ui.Button(c, refreshLbl).Height(32).Disabled(bt.LoadingDevices || bt.Busy).Clicked() {
				st.RefreshBluetoothAudio()
			}

			if isConnected || isConnecting {
				if ui.Button(c, "断开").Height(32).Disabled(bt.Busy).Clicked() {
					st.DisconnectBluetoothAudio()
				}
			} else {
				if ui.PrimaryButton(c, "连接手机").Height(32).Disabled(bt.Busy || !hasDevice).Clicked() {
					st.ConnectBluetoothAudio(bt.TargetDeviceID())
				}
			}

			if isConnected && bt.SupportsRouteWake {
				wakeLbl := "无声修复"
				if bt.WakeRouteRunning {
					wakeLbl = "修复中…"
				}
				if ui.Button(c, wakeLbl).Height(32).Disabled(bt.WakeRouteRunning || bt.Busy).Tooltip("仅刷新手机音频会话的输出路由，不影响通话与游戏声音").Clicked() {
					st.WakeBluetoothAudioRoute()
				}
			}
		})

		// Auto-wake toggle
		if bt.SupportsRouteWake {
			autoWake := bt.Config.AutoWakeRoute
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Children(func() {
					ui.Text(c, "连接后自动修复无声（推荐）").FontSize(13).FontWeight(500).TextColor(p.Text)
					ui.Text(c, "自动刷新手机音频会话输出路由，解决部分系统重连后已连接但无声的问题，不中断其他应用声音").
						FontSize(12).TextColor(p.TextMuted)
				})
				if ui.Switch(c, &autoWake).Label("连接后自动修复无声").Changed() {
					st.SetBluetoothAudioAutoWake(autoWake)
				}
			})
		}

		// Bluetooth headset conflict warning
		if bt.BluetoothHeadsetConflict {
			ui.Text(c, "提示：检测到当前电脑播放设备可能是蓝牙耳机，同一蓝牙网卡同时接收手机音频并连接蓝牙耳机可能出现卡顿或音质下降，建议搭配有线或 2.4G 无线耳机使用。").
				FontSize(12).TextColor(p.Danger).
				Padding(8, 12).Radius(8).Background(p.DangerSoft)
		}

		// Non-fatal notice or error
		if msg := strings.TrimSpace(bt.LastError); msg != "" {
			ui.Text(c, msg).FontSize(12).TextColor(p.Danger)
		} else if note := strings.TrimSpace(bt.Notice); note != "" {
			ui.Text(c, note).FontSize(12).TextColor(p.TextSecondary)
		}

		ui.Text(c, "请先在系统蓝牙设置中配对手机。连接后若没有声音，请检查手机的媒体输出和电脑的声音设置。").
			FontSize(11.5).TextColor(p.TextMuted)
	})
}

func buildBTDeviceSelectOptions(devices []service.BluetoothAudioDeviceDTO, activeID, fallbackName string) (opts []string, selected string, idByLabel map[string]string) {
	idByLabel = make(map[string]string, len(devices)+1)
	if len(devices) == 0 {
		if activeID != "" {
			lbl := strings.TrimSpace(fallbackName)
			if lbl == "" {
				lbl = "上次连接的手机"
			}
			opts = append(opts, lbl)
			idByLabel[lbl] = activeID
			return opts, lbl, idByLabel
		}
		emptyLbl := "未检测到已配对手机（请先在系统蓝牙中配对）"
		opts = append(opts, emptyLbl)
		idByLabel[emptyLbl] = ""
		return opts, emptyLbl, idByLabel
	}

	for _, d := range devices {
		lbl := strings.TrimSpace(d.Name)
		if lbl == "" {
			lbl = d.ID
		}
		if _, exists := idByLabel[lbl]; exists {
			lbl = lbl + " (" + d.ID[:min(6, len(d.ID))] + ")"
		}
		opts = append(opts, lbl)
		idByLabel[lbl] = d.ID
		if d.ID == activeID {
			selected = lbl
		}
	}
	if selected == "" && len(opts) > 0 {
		selected = opts[0]
	}
	return opts, selected, idByLabel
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
