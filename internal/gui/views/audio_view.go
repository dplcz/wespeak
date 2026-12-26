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

// audioAccordionState holds per-view expand/collapse state for AudioView's secondary sections.
// All sections start collapsed on entry and live summaries expose current settings at a glance.
type audioAccordionState struct {
	VADDetailsOpen bool
	ProcessingOpen bool
	GainDetailOpen bool
	WhisperOpen    bool
	BluetoothOpen  bool
}

// AudioView renders the L2 Audio Settings page with strictly plain-language labels:
// always-visible core controls (devices on desktop, mic test, activation mode, master volume)
// followed by collapsible secondary sections with live summaries and multi-level details.
func AudioView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	vs := st.Voice

	padY, padX, gap := float32(16), float32(24), float32(12)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	// Key root scroll and accordion containers so element-local state never collides
	// with positional widget IDs on other pages when navigating via AppView.
	ui.Scroll(c.Key("audio-view-root")).Fill().MinHeight(0).Background(p.Base).Padding(padY, padX).Gap(gap).Children(func() {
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

			// Top-level 1: Devices (desktop only; Android routes audio via system communication mode)
			if runtime.GOOS != "android" {
				audioTopCard(c, p, "声音设备", func() {
					cols := 2
					if st.PhoneMode {
						cols = 1
					}
					ui.Grid(c).Columns(cols).Gap(12).Children(func() {
						ui.Column(c).Gap(6).Children(func() {
							ui.Text(c, "麦克风").FontSize(13).FontWeight(500).TextColor(p.TextSecondary)
							inOpts, inSelected, idByLabel := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
							if ui.Select(c, &inSelected, inOpts).WidthPercent(100).Changed() {
								st.SetInputDevice(idByLabel[inSelected])
							}
						})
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

			// Top-level 2: Microphone Test (works offline & online)
			audioTopCard(c, p, "麦克风测试", func() {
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

			// Top-level 3: Capture Mode (Android hides desktop-only Push-to-Talk)
			modeIdx := effectiveCaptureModeIndex(vs.CaptureMode, vs.VADMode)
			audioTopCard(c, p, "开麦方式", func() {
				if runtime.GOOS == "android" {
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
					if modeIdx == 2 {
						ui.Text(c, "麦克风将保持持续开启，可随时在通话控制区点击闭麦").FontSize(12.5).TextColor(p.TextMuted)
					} else {
						ui.Text(c, "灵敏度、触发阈值与收尾延时可在下方“说话检测细调”中调整").FontSize(12).TextColor(p.TextMuted)
					}
					return
				}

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
				case 0, 1:
					ui.Text(c, "灵敏度、触发阈值与收尾延时可在下方“说话检测细调”中调整").FontSize(12).TextColor(p.TextMuted)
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

			// Top-level 4: Master Playback Volume
			audioTopCard(c, p, "整体播放音量", func() {
				masterVol := vs.MasterVolume
				if masterVol == 0 && st.Settings.Audio.MasterVolume > 0 {
					masterVol = st.Settings.Audio.MasterVolume
				}
				ui.Column(c).Gap(6).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "调整所有频道成员与提示的整体输出音量").FontSize(12.5).TextColor(p.TextMuted).Grow(1).MinWidth(0)
						ui.Textf(c, "%.0f%%", math.Round(masterVol*100)).FontSize(13.5).Bold().FontFeatures("tnum").TextColor(p.Text).Shrink(0)
					})
					if ui.Slider(c, &masterVol, 0, 2.0).Label("整体播放音量").WidthPercent(100).Changed() {
						st.SetMasterVolume(masterVol)
					}
				})
			})

			// Secondary collapsible sections (all collapsed by default on entry)
			acc := ui.AccordionBase(c.Key("audio-accordion"))
			sec := ui.Local(acc.Root, "audio-sections", func() audioAccordionState { return audioAccordionState{} })
			acc.Root.Gap(gap).WidthPercent(100).Children(func() {
				// Section 1: Speech detection fine-tuning
				vadSummary, vadBadge, vadBadgeCol, vadBadgeBG := speechDetectionSummary(vs, p)
				audioCollapsibleCard(c, acc, p, st.PhoneMode, "说话检测细调", vadSummary, vadBadge, vadBadgeCol, vadBadgeBG, &sec.VADDetailsOpen, func() {
					renderSpeechDetectionDetails(c, st, p)
				})

				// Section 2: Audio processing (with nested Level-2 group for gain & auto volume balance)
				procSummary, procBadge, procBadgeCol, procBadgeBG := audioProcessingSummary(vs, p)
				audioCollapsibleCard(c, acc, p, st.PhoneMode, "声音处理", procSummary, procBadge, procBadgeCol, procBadgeBG, &sec.ProcessingOpen, func() {
					renderAudioProcessingBody(c, st, p, &sec.GainDetailOpen)
				})

				// Section 3: Whisper (desktop-only; triggered by hold hotkey)
				if runtime.GOOS != "android" {
					wSummary, wBadge, wBadgeCol, wBadgeBG := whisperSummary(st, p)
					audioCollapsibleCard(c, acc, p, st.PhoneMode, "悄悄话设置", wSummary, wBadge, wBadgeCol, wBadgeBG, &sec.WhisperOpen, func() {
						renderWhisperBody(c, st, p)
					})
				}

				// Section 4: Phone Bluetooth Audio Receiver (desktop-only feature)
				if runtime.GOOS != "android" {
					btSummary, btBadge, btBadgeCol, btBadgeBG := bluetoothSummary(st, p)
					audioCollapsibleCard(c, acc, p, st.PhoneMode, "手机蓝牙音频接收", btSummary, btBadge, btBadgeCol, btBadgeBG, &sec.BluetoothOpen, func() {
						renderBluetoothAudioBody(c, st, p)
					})
				}
			})
		})
	})
}

func audioCollapsibleCard(
	c *ui.Context,
	acc ui.AccordionParts,
	p *theme.Palette,
	phoneMode bool,
	title, summary, badge string,
	badgeCol, badgeBG ui.Color,
	open *bool,
	body func(),
) {
	padX, padY := float32(18), float32(14)
	minH := float32(52)
	titleSize := float32(15)
	chevronSize := float32(16)
	if phoneMode {
		padX, padY = 16, 14
		minH = 58
		titleSize = 14.5
		chevronSize = 18
	}

	ui.Column(c).Radius(12).Background(p.Surface).Border(1, p.Border).Clip().Children(func() {
		item := acc.Item(open)
		tr := item.Trigger.
			Label(title).
			WidthPercent(100).
			MinHeight(minH).
			Padding(padY, padX).
			Gap(10).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			FocusRingOffset(-2)
		if tr.Pressed() {
			tr.Background(p.Pressed)
		} else if tr.Hovered() {
			tr.Background(p.Hover)
		}

		tr.Children(func() {
			ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, title).FontSize(titleSize).Bold().TextColor(p.Text)
					if badge != "" {
						ui.Text(c, badge).FontSize(11).FontWeight(500).TextColor(badgeCol).
							Padding(2, 8).Radius(999).Background(badgeBG).Shrink(0)
					}
				})
				if summary != "" {
					ui.Text(c, summary).FontSize(12).TextColor(p.TextMuted)
				}
			})
			ui.Icon(c, theme.IconChevronD).
				Size(chevronSize, chevronSize).
				TextColor(p.TextMuted).
				Rotate(180 * item.Progress()).
				Shrink(0)
		})

		item.Panel(func() {
			ui.Column(c).Padding(0, padX, padY+4).Gap(12).Children(func() {
				ui.Divider(c)
				body()
			})
		})
	})
}

func nestedCollapsibleGroup(
	c *ui.Context,
	p *theme.Palette,
	phoneMode bool,
	title, summary string,
	open *bool,
	body func(),
) {
	padX, padY := float32(12), float32(10)
	minH := float32(44)
	if phoneMode {
		padX, padY = 12, 12
		minH = 50
	}

	ui.Column(c).Radius(10).Background(p.Elevated).Border(1, p.BorderSubtle).Clip().Children(func() {
		sub := ui.CollapsibleBase(c, open)
		tr := sub.Trigger.
			Label(title).
			WidthPercent(100).
			MinHeight(minH).
			Padding(padY, padX).
			Gap(10).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			FocusRingOffset(-2)
		if tr.Pressed() {
			tr.Background(p.Pressed)
		} else if tr.Hovered() {
			tr.Background(p.Hover)
		}

		tr.Children(func() {
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text)
				if summary != "" {
					ui.Text(c, summary).FontSize(11.5).TextColor(p.TextMuted)
				}
			})
			ui.Icon(c, theme.IconChevronD).
				Size(15, 15).
				TextColor(p.TextMuted).
				Rotate(180 * sub.Progress()).
				Shrink(0)
		})

		sub.Panel(func() {
			ui.Column(c).Padding(0, padX, padY+2).Gap(12).Children(func() {
				ui.Divider(c)
				body()
			})
		})
	})
}

func renderSpeechDetectionDetails(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	vs := st.Voice
	modeIdx := effectiveCaptureModeIndex(vs.CaptureMode, vs.VADMode)
	activeDetection := (runtime.GOOS == "android" && modeIdx != 2) || (runtime.GOOS != "android" && (modeIdx == 0 || modeIdx == 1))
	if !activeDetection {
		ui.Text(c, "当前开麦方式不会使用说话检测；切换为自动识别或手动阈值后以下参数会生效。").
			FontSize(12).TextColor(p.TextMuted)
	}

	useManual := vs.VADMode == service.VADModeManual
	if useManual {
		// Map internal threshold [-75, -10] to an intuitive display scale
		thrVal := effectiveThresholdDB(vs.VADThresholdDB)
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
	} else {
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
	}
	hangoverRow(c, st, p, vs.VADHangoverMs)
}

func renderAudioProcessingBody(c *ui.Context, st *store.AppStore, p *theme.Palette, gainDetailOpen *bool) {
	vs := st.Voice

	// Smart noise suppression 4 tiers
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "智能降噪").FontSize(13).FontWeight(500).TextColor(p.TextSecondary).Grow(1)
			ui.Text(c, "音乐频道自动关闭").FontSize(12).TextColor(p.TextMuted)
		})
		tiers := []string{
			service.NoiseSuppressionOff,
			service.NoiseSuppressionLow,
			service.NoiseSuppressionMedium,
			service.NoiseSuppressionHigh,
		}
		tierIdx := effectiveNoiseTierIndex(vs.NoiseSuppression)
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

	// Level-2 nested expandable group for input gain and auto volume balance
	nestedCollapsibleGroup(c, p, st.PhoneMode, "增益与自动平衡", gainAndBalanceSummary(vs), gainDetailOpen, func() {
		gain := vs.InputGainDB
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "麦克风音量增益").FontSize(13).TextColor(p.TextSecondary).Grow(1)
				ui.Text(c, formatGainDB(gain)).FontSize(13).Bold().FontFeatures("tnum").TextColor(p.Text)
				if gain != 0 {
					if ui.Button(c, "归零").Height(24).Clicked() {
						st.SetInputGain(0)
					}
				}
			})
			if ui.Slider(c, &gain, -24, 24).Label("麦克风音量增益").WidthPercent(100).Changed() {
				st.SetInputGain(gain)
			}
		})

		dspOn := vs.SpeechDSPEnabled
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "自动音量平衡").FontSize(13).FontWeight(500).TextColor(p.Text)
				ui.Text(c, "自动柔化忽大忽小的人声，让对方听得更舒适").FontSize(12).TextColor(p.TextMuted)
			})
			if ui.Switch(c, &dspOn).Label("自动音量平衡").Shrink(0).Changed() {
				st.SetSpeechDSP(dspOn)
			}
		})
	})
}

func renderWhisperBody(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	vs := st.Voice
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
}

func renderBluetoothAudioBody(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	bt := st.BluetoothAudio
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
		ui.Text(c, hint).FontSize(12.5).TextColor(p.TextMuted)
		return
	}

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

	ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "连接已配对手机的媒体音频，声音由系统播放到电脑的输出设备。").
			FontSize(12.5).TextColor(p.TextMuted).Grow(1).MinWidth(0)
		ui.Text(c, statusText).FontSize(11.5).FontWeight(500).TextColor(statusCol).
			Padding(3, 10).Radius(999).Background(statusBG).Shrink(0)
	})

	btOpts, btSelected, btIDByLabel := buildBTDeviceSelectOptions(bt.Devices, bt.TargetDeviceID(), bt.Config.LastDeviceName)
	hasDevice := len(bt.Devices) > 0 || bt.TargetDeviceID() != ""
	isConnected := bt.State == store.BTAudioStateConnected
	isConnecting := bt.State == store.BTAudioStateConnecting

	renderBTButtons := func() {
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
	}

	if st.PhoneMode {
		ui.Column(c).Gap(8).Children(func() {
			if ui.Select(c, &btSelected, btOpts).WidthPercent(100).Disabled(bt.Busy || isConnected).Changed() {
				st.SelectBluetoothAudioDevice(btIDByLabel[btSelected])
			}
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(renderBTButtons)
		})
	} else {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).MinWidth(0).Children(func() {
				if ui.Select(c, &btSelected, btOpts).WidthPercent(100).Disabled(bt.Busy || isConnected).Changed() {
					st.SelectBluetoothAudioDevice(btIDByLabel[btSelected])
				}
			})
			renderBTButtons()
		})
	}

	if bt.SupportsRouteWake {
		autoWake := bt.Config.AutoWakeRoute
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "连接后自动修复无声（推荐）").FontSize(13).FontWeight(500).TextColor(p.Text)
				ui.Text(c, "自动刷新手机音频会话输出路由，解决部分系统重连后已连接但无声的问题，不中断其他应用声音").
					FontSize(12).TextColor(p.TextMuted)
			})
			if ui.Switch(c, &autoWake).Label("连接后自动修复无声").Shrink(0).Changed() {
				st.SetBluetoothAudioAutoWake(autoWake)
			}
		})
	}

	if bt.BluetoothHeadsetConflict {
		ui.Text(c, "提示：检测到当前电脑播放设备可能是蓝牙耳机，同一蓝牙网卡同时接收手机音频并连接蓝牙耳机可能出现卡顿或音质下降，建议搭配有线或 2.4G 无线耳机使用。").
			FontSize(12).TextColor(p.Danger).
			Padding(8, 12).Radius(8).Background(p.DangerSoft)
	}

	if msg := strings.TrimSpace(bt.LastError); msg != "" {
		ui.Text(c, msg).FontSize(12).TextColor(p.Danger)
	} else if note := strings.TrimSpace(bt.Notice); note != "" {
		ui.Text(c, note).FontSize(12).TextColor(p.TextSecondary)
	}

	ui.Text(c, "请先在系统蓝牙设置中配对手机。连接后若没有声音，请检查手机的媒体输出和电脑的声音设置。").
		FontSize(11.5).TextColor(p.TextMuted)
}

func speechDetectionSummary(vs service.VoiceStatusDTO, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
	modeIdx := effectiveCaptureModeIndex(vs.CaptureMode, vs.VADMode)
	hangMs := effectiveHangoverMs(vs.VADHangoverMs)
	switch {
	case runtime.GOOS != "android" && modeIdx == 2:
		return fmt.Sprintf("当前为按键说话 · 延时 %d 毫秒", hangMs), "未启用", p.TextMuted, p.Elevated
	case (runtime.GOOS == "android" && modeIdx == 2) || (runtime.GOOS != "android" && modeIdx == 3):
		return fmt.Sprintf("当前为持续开麦 · 延时 %d 毫秒", hangMs), "未启用", p.TextMuted, p.Elevated
	case modeIdx == 1:
		thr := math.Round(effectiveThresholdDB(vs.VADThresholdDB) + 80)
		return fmt.Sprintf("触发阈值 %.0f · 延时 %d 毫秒", thr, hangMs), "生效中", p.Talking, p.TalkingSoft
	default:
		sens := math.Round(vs.VADSensitivity * 100)
		return fmt.Sprintf("灵敏度 %.0f%% · 延时 %d 毫秒", sens, hangMs), "生效中", p.Talking, p.TalkingSoft
	}
}

func audioProcessingSummary(vs service.VoiceStatusDTO, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
	tierIdx := effectiveNoiseTierIndex(vs.NoiseSuppression)
	tierNames := []string{"关", "轻", "标准", "强"}
	parts := []string{"降噪: " + tierNames[tierIdx]}
	if vs.EchoCancellationSupported {
		state := "关"
		if vs.EchoCancellation {
			state = "开"
		}
		parts = append(parts, "回声消除: "+state)
	}
	parts = append(parts, "增益: "+formatGainDB(vs.InputGainDB))
	dspState := "关"
	if vs.SpeechDSPEnabled {
		dspState = "开"
	}
	parts = append(parts, "自动平衡: "+dspState)

	active := tierIdx > 0 || (vs.EchoCancellationSupported && vs.EchoCancellation) || math.Abs(vs.InputGainDB) >= 0.05 || vs.SpeechDSPEnabled
	if active {
		return strings.Join(parts, " · "), "已启用", p.Accent, p.AccentSoft
	}
	return strings.Join(parts, " · "), "原声", p.TextMuted, p.Elevated
}

func gainAndBalanceSummary(vs service.VoiceStatusDTO) string {
	dspState := "关"
	if vs.SpeechDSPEnabled {
		dspState = "开"
	}
	return "增益: " + formatGainDB(vs.InputGainDB) + " · 自动平衡: " + dspState
}

func whisperSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
	target := describeWhisperTarget(st)
	hk := st.Settings.Hotkeys.Whisper
	hkPart := "未设快捷键"
	if hk != "" {
		hkPart = "按住 " + hk
	}
	summary = "对象: " + target + " · " + hkPart
	switch {
	case st.Voice.WhisperTarget != nil && hk != "":
		return summary, "已就绪", p.Whisper, p.WhisperSoft
	case st.Voice.WhisperTarget != nil:
		return summary, "未设按键", p.Whisper, p.WhisperSoft
	default:
		return summary, "未设置", p.TextMuted, p.Elevated
	}
}

func bluetoothSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
	bt := st.BluetoothAudio
	if !bt.Supported {
		return "当前系统不支持接收手机蓝牙音频", "不支持", p.TextMuted, p.Elevated
	}
	switch {
	case bt.WakeRouteRunning:
		return "正在刷新手机音频输出路由…", "刷新输出…", p.Accent, p.AccentSoft
	case bt.State == store.BTAudioStateConnected:
		name := bt.ActiveDisplayName()
		if name == "" {
			name = "已连接手机音频"
		}
		if bt.BluetoothHeadsetConflict {
			name += " · 蓝牙耳机可能冲突"
		}
		return name, "已连接", p.Talking, p.TalkingSoft
	case bt.State == store.BTAudioStateConnecting || bt.Busy:
		return "正在连接已配对手机…", "连接中…", p.Accent, p.AccentSoft
	case strings.TrimSpace(bt.LastError) != "":
		return "连接异常，展开查看详情", "异常", p.Danger, p.DangerSoft
	case len(bt.Devices) > 0:
		return fmt.Sprintf("已配对 %d 台设备", len(bt.Devices)), "未连接", p.TextMuted, p.Elevated
	default:
		return "尚未连接手机", "未连接", p.TextMuted, p.Elevated
	}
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
	v := float64(effectiveHangoverMs(hangMs))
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

func audioTopCard(c *ui.Context, p *theme.Palette, title string, body func()) {
	ui.Column(c).Padding(14, 16).Gap(10).Radius(12).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Text(c, title).FontSize(15).Bold().TextColor(p.Text)
		body()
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

func effectiveCaptureModeIndex(captureMode, vadMode string) int {
	if runtime.GOOS == "android" {
		if captureMode == service.CaptureModeContinuous {
			return 2
		}
		if captureMode != service.CaptureModePTT && vadMode == service.VADModeManual {
			return 1
		}
		return 0
	}
	return currentCaptureIndex(captureMode, vadMode)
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

func effectiveNoiseTierIndex(ns string) int {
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
		if ns == t {
			tierIdx = i
		}
	}
	return tierIdx
}

func effectiveHangoverMs(hangMs int) int {
	if hangMs <= 0 {
		return 500
	}
	return hangMs
}

func effectiveThresholdDB(thr float64) float64 {
	if thr == 0 {
		return -45
	}
	return thr
}

func formatGainDB(gain float64) string {
	rounded := math.Round(gain*10) / 10
	if rounded == 0 {
		return "0 dB"
	}
	sign := ""
	if rounded > 0 {
		sign = "+"
	}
	if math.Abs(rounded-math.Round(rounded)) < 0.05 {
		return fmt.Sprintf("%s%.0f dB", sign, rounded)
	}
	return fmt.Sprintf("%s%.1f dB", sign, rounded)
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
