package views

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// AudioView renders the L2 Audio Settings page with strictly plain-language labels:
// always-visible core controls (devices on desktop, mic test, activation mode, master volume)
// followed by collapsible secondary sections with live summaries and multi-level details.
func AudioView(st *store.AppStore) {
	// Per-view expand/collapse state; all sections start collapsed on entry and reset on re-entry.
	vadOpen := ui.NewSignal(false)
	procOpen := ui.NewSignal(false)
	gainOpen := ui.NewSignal(false)
	whisperOpen := ui.NewSignal(false)
	btOpen := ui.NewSignal(false)

	padY := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 14
		}
		return 16
	}
	padX := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 14
		}
		return 24
	}
	gap := float32(12)

	// Key root scroll and accordion containers so element-local state never collides
	// with positional widget IDs on other pages when navigating via AppView.
	ui.ScrollView().Key("audio-view-root").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Base }),
		s.PaddingY(padY), s.PaddingX(padX), s.Gap(gap),
	).Children(func() {
		ui.Column().Style(s.MaxWidth(860), s.Width(s.Percent(100)), s.Gap(gap)).Children(func() {
			// Page heading (MobileTopBar already shows title + refresh on phone)
			ui.Show(revBool(st, func() bool { return !st.PhoneMode }), func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
						ui.Text("音频设置").Style(s.FontSize(22), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
						ui.Text("选择麦克风与扬声器、测试收音效果并调整通话声音").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
					})
					ui.Button("刷新设备").OnClick(func() {
						st.RefreshDevices()
						st.RefreshBluetoothAudio()
					})
				})
			})

			// Top-level 1: Devices (desktop only; Android routes audio via system communication mode)
			if runtime.GOOS != "android" {
				audioTopCard(st, "声音设备", func() {
					_, initInSel, _ := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
					inSelSig := ui.NewSignal(initInSel)
					syncSignal(st, inSelSig, func() string {
						_, sel, _ := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
						return sel
					})
					inOpts := func() []string {
						if st.Revision != nil {
							st.Revision.Get()
						}
						opts, _, _ := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
						return opts
					}

					_, initOutSel, _ := buildDeviceSelectOptions(st.PlaybackDevices, st.Settings.Audio.OutputDevice)
					outSelSig := ui.NewSignal(initOutSel)
					syncSignal(st, outSelSig, func() string {
						_, sel, _ := buildDeviceSelectOptions(st.PlaybackDevices, st.Settings.Audio.OutputDevice)
						return sel
					})
					outOpts := func() []string {
						if st.Revision != nil {
							st.Revision.Get()
						}
						opts, _, _ := buildDeviceSelectOptions(st.PlaybackDevices, st.Settings.Audio.OutputDevice)
						return opts
					}

					ui.Box().Style(
						s.Columns(func() s.TrackList {
							if st.Revision != nil {
								st.Revision.Get()
							}
							if st.PhoneMode {
								return s.Repeat(1, s.Fr(1))
							}
							return s.Repeat(2, s.Fr(1))
						}),
						s.Gap(12),
					).Children(func() {
						ui.Column().Style(s.Gap(6)).Children(func() {
							ui.Text("麦克风").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
							ui.Select(inSelSig, inOpts).Style(s.Width(s.Percent(100))).OnChange(func() {
								_, _, idByLabel := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
								st.SetInputDevice(idByLabel[inSelSig.Peek()])
								st.Bump()
							})
						})
						ui.Column().Style(s.Gap(6)).Children(func() {
							ui.Text("扬声器与耳机").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
							ui.Select(outSelSig, outOpts).Style(s.Width(s.Percent(100))).OnChange(func() {
								_, _, idByLabel := buildDeviceSelectOptions(st.PlaybackDevices, st.Settings.Audio.OutputDevice)
								st.SetOutputDevice(idByLabel[outSelSig.Peek()])
								st.Bump()
							})
						})
					})
				})
			}

			// Top-level 2: Microphone Test (works offline & online)
			audioTopCard(st, "麦克风测试", func() {
				renderMicTestHint := func() {
					ui.Text(revStr(st, func() string {
						if st.IsConnected() && st.Voice.Running {
							return "通话中已实时显示麦克风音量"
						}
						if st.MicTest.Running {
							return "请对着麦克风正常说话，观察音量变化"
						}
						return "点击开始试麦即可测试收音与降噪效果"
					})).Style(
						s.FontSize(12.5),
						s.TextColor(func() s.Color {
							p := pal(st)
							if st.MicTest.Running && !(st.IsConnected() && st.Voice.Running) {
								return p.TextSecondary
							}
							return p.TextMuted
						}),
						s.Grow(1),
					)
				}
				renderMicTestActions := func() {
					loopSig := ui.NewSignal(st.MicTestLoopback)
					syncSignal(st, loopSig, func() bool { return st.MicTestLoopback })
					ui.Show(revBool(st, func() bool {
						return !(st.IsConnected() && st.Voice.Running)
					}), func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Switch(loopSig, "").Label("监听自己声音").OnChange(func() {
								st.ToggleMicTestLoopback(loopSig.Peek())
								st.Bump()
							})
							ui.Text("监听自己声音").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
						})
						ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
							ui.Spacer()
						})
						ui.Show(revBool(st, func() bool { return st.MicTest.Running }), func() {
							ui.Button("停止试麦").Style(s.Height(32)).OnClick(func() {
								st.StopMicTest()
								st.Bump()
							})
						}, func() {
							ui.PrimaryButton("开始试麦").Style(s.Height(32)).OnClick(func() {
								st.StartMicTest()
								st.Bump()
							})
						})
					})
				}

				ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
					ui.Column().Style(s.Gap(10)).Children(func() {
						renderMicTestHint()
						ui.Show(revBool(st, func() bool {
							return !st.IsConnected() || !st.Voice.Running
						}), func() {
							ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(renderMicTestActions)
						})
					})
				}, func() {
					ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
						renderMicTestHint()
						renderMicTestActions()
					})
				})

				// MicMeter is mounted directly here so 20Hz audio level ticks only repaint the bar.
				components.MicMeter(st)
			})

			// Top-level 3: Capture Mode (Android hides desktop-only Push-to-Talk)
			modeSig := ui.NewSignal(effectiveCaptureModeIndex(st.Voice.CaptureMode, st.Voice.VADMode))
			syncSignal(st, modeSig, func() int {
				return effectiveCaptureModeIndex(st.Voice.CaptureMode, st.Voice.VADMode)
			})
			audioTopCard(st, "开麦方式", func() {
				if runtime.GOOS == "android" {
					applyAndroid := func() {
						switch modeSig.Peek() {
						case 0:
							st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeAuto)
						case 1:
							st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeManual)
						case 2:
							st.SetCaptureAndVADMode(service.CaptureModeContinuous, "")
						}
						st.Bump()
					}
					ui.Segmented(modeSig, "自动识别", "手动阈值", "持续开麦").FillEqually().OnChange(applyAndroid)
					ui.Text(func() string {
						if modeSig.Get() == 2 {
							return "麦克风将保持持续开启，可随时在通话控制区点击闭麦"
						}
						return "灵敏度、触发阈值与收尾延时可在下方“说话检测细调”中调整"
					}).Style(
						s.FontSize(func() float32 {
							if modeSig.Get() == 2 {
								return 12.5
							}
							return 12
						}),
						fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					)
					return
				}

				applyDesktop := func() {
					switch modeSig.Peek() {
					case 0:
						st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeAuto)
					case 1:
						st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeManual)
					case 2:
						st.SetCaptureAndVADMode(service.CaptureModePTT, "")
					case 3:
						st.SetCaptureAndVADMode(service.CaptureModeContinuous, "")
					}
					st.Bump()
				}
				ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
					ui.Segmented(modeSig, "自动识别", "手动阈值", "按键说话", "持续开麦").FillEqually().OnChange(applyDesktop)
				}, func() {
					ui.Segmented(modeSig, "自动识别说话", "手动音量触发", "按键说话", "持续开麦").FillEqually().OnChange(applyDesktop)
				})

				ui.DynamicOn(modeSig.Get, func(idx int) {
					switch idx {
					case 0, 1:
						ui.Text("灵敏度、触发阈值与收尾延时可在下方“说话检测细调”中调整").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
					case 2:
						ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text("按键说话快捷键").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
							ui.Button("CapsLock").Style(s.Height(30)).Tooltip("设为大小写切换键").OnClick(func() {
								st.CancelHotkeyRecording()
								st.SetHotkey("ptt", "CapsLock")
								st.Bump()
							})
							ui.Button("侧键4").Style(s.Height(30)).Tooltip("设为鼠标前侧键").OnClick(func() {
								st.CancelHotkeyRecording()
								st.SetHotkey("ptt", "Mouse4")
								st.Bump()
							})
							ui.Button("侧键5").Style(s.Height(30)).Tooltip("设为鼠标后侧键").OnClick(func() {
								st.CancelHotkeyRecording()
								st.SetHotkey("ptt", "Mouse5")
								st.Bump()
							})
							ui.Show(revBool(st, func() bool { return st.RecordingHotkey == "ptt" }), func() {
								hotkeyRecorder(st, "ptt", "请按下按键…（按 Esc 取消）").Style(s.Height(30)).OnClick(func() {
									st.CancelHotkeyRecording()
									st.Bump()
								})
							}, func() {
								ui.Button(revStr(st, func() string {
									if st.Settings.Hotkeys.PushToTalk == "" {
										return "未设置"
									}
									return st.Settings.Hotkeys.PushToTalk
								})).Style(s.MinWidth(108), s.Height(30)).OnClick(func() {
									st.BeginHotkeyRecording("ptt")
									st.Bump()
								})
							})
							ui.Show(revBool(st, func() bool { return st.Settings.Hotkeys.PushToTalk != "" }), func() {
								ui.Button("清除").Style(s.Height(30)).OnClick(func() {
									st.CancelHotkeyRecording()
									st.SetHotkey("ptt", "")
									st.Bump()
								})
							})
						})
						ui.Text(revStr(st, func() string { return holdKeyHint(st, false) })).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
					case 3:
						ui.Text(revStr(st, func() string {
							if st.PhoneMode {
								return "麦克风将保持持续开启，可随时在通话控制区点击闭麦"
							}
							return "麦克风将保持持续开启，可随时在左下角点击闭麦"
						})).Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
					}
				})
			})

			// Top-level 4: Master Playback Volume
			audioTopCard(st, "整体播放音量", func() {
				initVol := st.Voice.MasterVolume
				if initVol == 0 && st.Settings.Audio.MasterVolume > 0 {
					initVol = st.Settings.Audio.MasterVolume
				}
				masterSig := ui.NewSignal(initVol)
				syncSignal(st, masterSig, func() float64 {
					v := st.Voice.MasterVolume
					if v == 0 && st.Settings.Audio.MasterVolume > 0 {
						return st.Settings.Audio.MasterVolume
					}
					return v
				})
				ui.Column().Style(s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						ui.Text("调整所有频道成员与提示的整体输出音量").Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.Grow(1), s.MinWidth(0))
						ui.Text(func() string {
							return fmt.Sprintf("%.0f%%", math.Round(masterSig.Get()*100))
						}).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.NoShrink(true))
					})
					ui.Slider(masterSig, 0, 2.0).Label("整体播放音量").Style(s.Width(s.Percent(100))).OnChange(func() {
						st.SetMasterVolume(masterSig.Peek())
						st.Bump()
					})
				})
			})

			// Secondary collapsible sections (all collapsed by default on entry)
			acc := ui.AccordionBase()
			acc.Root.Key("audio-accordion").Style(s.Gap(gap), s.Width(s.Percent(100))).Children(func() {
				// Section 1: Speech detection fine-tuning
				audioCollapsibleCard(acc, st, "说话检测细调",
					func() string {
						if st.Revision != nil {
							st.Revision.Get()
						}
						sum, _, _, _ := speechDetectionSummary(st.Voice, pal(st))
						return sum
					},
					func() (string, s.Color, s.Color) {
						_, b, c, bg := speechDetectionSummary(st.Voice, pal(st))
						return b, c, bg
					},
					vadOpen,
					func() { renderSpeechDetectionDetails(st) },
				)

				// Section 2: Audio processing (with nested Level-2 group for gain & auto volume balance)
				audioCollapsibleCard(acc, st, "声音处理",
					func() string {
						sum, _, _, _ := audioProcessingSummary(st.Voice, pal(st))
						return sum
					},
					func() (string, s.Color, s.Color) {
						_, b, c, bg := audioProcessingSummary(st.Voice, pal(st))
						return b, c, bg
					},
					procOpen,
					func() { renderAudioProcessingBody(st, gainOpen) },
				)

				// Section 3: Whisper (desktop-only; triggered by hold hotkey)
				if runtime.GOOS != "android" {
					audioCollapsibleCard(acc, st, "悄悄话设置",
						func() string {
							sum, _, _, _ := whisperSummary(st, pal(st))
							return sum
						},
						func() (string, s.Color, s.Color) {
							_, b, c, bg := whisperSummary(st, pal(st))
							return b, c, bg
						},
						whisperOpen,
						func() { renderWhisperBody(st) },
					)
				}

				// Section 4: Phone Bluetooth Audio Receiver (desktop-only feature)
				if runtime.GOOS != "android" {
					audioCollapsibleCard(acc, st, "手机蓝牙音频接收",
						func() string {
							sum, _, _, _ := bluetoothSummary(st, pal(st))
							return sum
						},
						func() (string, s.Color, s.Color) {
							_, b, c, bg := bluetoothSummary(st, pal(st))
							return b, c, bg
						},
						btOpen,
						func() { renderBluetoothAudioBody(st) },
					)
				}
			})
		})
	})
}

func audioCollapsibleCard(
	acc *ui.AccordionParts,
	st *store.AppStore,
	title string,
	summaryFn func() string,
	badgeFn func() (string, s.Color, s.Color),
	open *ui.Signal[bool],
	body func(),
) {
	padX := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 16
		}
		return 18
	}
	padY := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return 14
	}
	minH := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 58
		}
		return 52
	}
	titleSize := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 14.5
		}
		return 15
	}
	chevronSize := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 18
		}
		return 16
	}

	ui.Column().Style(
		s.Radius(12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
		s.Overflow(s.Clip),
	).Children(func() {
		item := acc.Item(open)
		tr := item.Trigger.
			Label(title).
			FocusRingOffset(-2).
			Style(
				s.Width(s.Percent(100)),
				s.MinHeight(minH),
				s.PaddingY(padY),
				s.PaddingX(padX),
				s.Gap(10),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)

		tr.Children(func() {
			ui.Column().Style(s.Gap(4), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(
						s.FontSize(titleSize), s.FontWeight(s.Bold),
						fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
					)
					ui.Show(func() bool {
						b, _, _ := badgeFn()
						return b != ""
					}, func() {
						ui.Text(func() string {
							b, _, _ := badgeFn()
							return b
						}).Style(
							s.FontSize(11), s.FontWeight(500),
							s.TextColor(func() s.Color {
								_, c, _ := badgeFn()
								return c
							}),
							s.Padding(2, 8), s.Radius(999),
							s.Background(func() s.Color {
								_, _, bg := badgeFn()
								return bg
							}),
							s.NoShrink(true),
						)
					})
				})
				ui.Show(func() bool {
					return summaryFn() != ""
				}, func() {
					ui.Text(summaryFn).Style(
						s.FontSize(12),
						fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					)
				})
			})
			ui.Icon(theme.IconChevronD).Style(
				s.Width(chevronSize), s.Height(chevronSize),
				fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
				s.NoShrink(true),
				s.Rotate(func() float64 {
					if open.Get() {
						return 180
					}
					return 0
				}),
				ui.Animate(&ui.Transition{Pose: true}),
			)
		})

		item.Panel(func(panel ui.Element) {
			ui.Column().Style(
				s.PaddingTop(0),
				s.PaddingX(padX),
				s.PaddingBottom(func() float32 { return padY() + 4 }),
				s.Gap(12),
			).Children(func() {
				ui.Divider()
				body()
			})
		})
	})
}

func nestedCollapsibleGroup(
	st *store.AppStore,
	title string,
	summaryFn func() string,
	open *ui.Signal[bool],
	body func(),
) {
	padX := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return 12
	}
	padY := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 12
		}
		return 10
	}
	minH := func() float32 {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if st.PhoneMode {
			return 50
		}
		return 44
	}

	ui.Column().Style(
		s.Radius(10),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Elevated }),
		s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
		s.Overflow(s.Clip),
	).Children(func() {
		sub := ui.CollapsibleBase(open)
		tr := sub.Trigger.
			Label(title).
			FocusRingOffset(-2).
			Style(
				s.Width(s.Percent(100)),
				s.MinHeight(minH),
				s.PaddingY(padY),
				s.PaddingX(padX),
				s.Gap(10),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)

		tr.Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(13), s.FontWeight(500),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Text }),
				)
				ui.Show(func() bool {
					return summaryFn() != ""
				}, func() {
					ui.Text(summaryFn).Style(
						s.FontSize(11.5),
						fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
					)
				})
			})
			ui.Icon(theme.IconChevronD).Style(
				s.Width(15), s.Height(15),
				fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }),
				s.NoShrink(true),
				s.Rotate(func() float64 {
					if open.Get() {
						return 180
					}
					return 0
				}),
				ui.Animate(&ui.Transition{Pose: true}),
			)
		})

		sub.Panel(func(panel ui.Element) {
			ui.Column().Style(
				s.PaddingTop(0),
				s.PaddingX(padX),
				s.PaddingBottom(func() float32 { return padY() + 2 }),
				s.Gap(12),
			).Children(func() {
				ui.Divider()
				body()
			})
		})
	})
}

func renderSpeechDetectionDetails(st *store.AppStore) {
	activeDetection := revBool(st, func() bool {
		modeIdx := effectiveCaptureModeIndex(st.Voice.CaptureMode, st.Voice.VADMode)
		return (runtime.GOOS == "android" && modeIdx != 2) || (runtime.GOOS != "android" && (modeIdx == 0 || modeIdx == 1))
	})
	ui.Show(func() bool { return !activeDetection() }, func() {
		ui.Text("当前开麦方式不会使用说话检测；切换为自动识别或手动阈值后以下参数会生效。").
			Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
	})

	ui.Show(revBool(st, func() bool { return st.Voice.VADMode == service.VADModeManual }), func() {
		thrSig := ui.NewSignal(effectiveThresholdDB(st.Voice.VADThresholdDB))
		syncSignal(st, thrSig, func() float64 { return effectiveThresholdDB(st.Voice.VADThresholdDB) })
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				ui.Text("触发音量阈值").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%.0f", math.Round(thrSig.Get()+80))
				}).Style(s.FontSize(13), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			ui.Slider(thrSig, -75, -10).Style(s.Width(s.Percent(100))).OnChange(func() {
				v := thrSig.Peek()
				st.SetVADParams(nil, &v, nil)
				st.Bump()
			})
		})
	}, func() {
		sensSig := ui.NewSignal(math.Round(st.Voice.VADSensitivity * 100))
		syncSignal(st, sensSig, func() float64 { return math.Round(st.Voice.VADSensitivity * 100) })
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				ui.Text("说话识别灵敏度").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%.0f%%", sensSig.Get())
				}).Style(s.FontSize(13), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			ui.Slider(sensSig, 0, 100).Style(s.Width(s.Percent(100))).OnChange(func() {
				v := sensSig.Peek() / 100.0
				st.SetVADParams(&v, nil, nil)
				st.Bump()
			})
		})
	})

	hangoverRow(st)
}

func renderAudioProcessingBody(st *store.AppStore, gainDetailOpen *ui.Signal[bool]) {
	// Smart noise suppression 4 tiers
	tiers := []string{
		service.NoiseSuppressionOff,
		service.NoiseSuppressionLow,
		service.NoiseSuppressionMedium,
		service.NoiseSuppressionHigh,
	}
	tierSig := ui.NewSignal(effectiveNoiseTierIndex(st.Voice.NoiseSuppression))
	syncSignal(st, tierSig, func() int { return effectiveNoiseTierIndex(st.Voice.NoiseSuppression) })

	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("智能降噪").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
			ui.Text("音乐频道自动关闭").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		})
		ui.Segmented(tierSig, "关闭", "轻度", "标准", "强力").FillEqually().OnChange(func() {
			idx := tierSig.Peek()
			if idx >= 0 && idx < len(tiers) {
				st.SetNoiseSuppression(tiers[idx])
				st.Bump()
			}
		})
		if runtime.GOOS == "android" {
			ui.Text("默认优先使用系统通话降噪以节省电量；嘈杂环境可按需开启软件降噪").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		}
	})

	ui.Show(revBool(st, func() bool { return st.Voice.EchoCancellationSupported }), func() {
		echoSig := ui.NewSignal(st.Voice.EchoCancellation)
		syncSignal(st, echoSig, func() bool { return st.Voice.EchoCancellation })
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text("回声消除").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				ui.Text("用扬声器通话时，减少对方听到的回声。戴耳机时可关闭。").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			})
			ui.Switch(echoSig, "").Key("echo-cancellation").Label("回声消除开关").Style(s.NoShrink(true)).Disabled(revBool(st, func() bool {
				return st.EchoCancellationSaving
			})).OnChange(func() {
				st.SetEchoCancellation(echoSig.Peek())
				st.Bump()
			})
		})
	})

	// Level-2 nested expandable group for input gain and auto volume balance
	nestedCollapsibleGroup(st, "增益与自动平衡", func() string {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return gainAndBalanceSummary(st.Voice)
	}, gainDetailOpen, func() {
		gainSig := ui.NewSignal(st.Voice.InputGainDB)
		syncSignal(st, gainSig, func() float64 { return st.Voice.InputGainDB })
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("麦克风音量增益").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
				ui.Text(func() string {
					return formatGainDB(gainSig.Get())
				}).Style(s.FontSize(13), s.FontWeight(s.Bold), s.FontFeatures("tnum"), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				ui.Show(func() bool { return gainSig.Get() != 0 }, func() {
					ui.Button("归零").Style(s.Height(24)).OnClick(func() {
						st.SetInputGain(0)
						st.Bump()
					})
				})
			})
			ui.Slider(gainSig, -24, 24).Label("麦克风音量增益").Style(s.Width(s.Percent(100))).OnChange(func() {
				st.SetInputGain(gainSig.Peek())
				st.Bump()
			})
		})

		dspSig := ui.NewSignal(st.Voice.SpeechDSPEnabled)
		syncSignal(st, dspSig, func() bool { return st.Voice.SpeechDSPEnabled })
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text("自动音量平衡").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
				ui.Text("自动柔化忽大忽小的人声，让对方听得更舒适").Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			})
			ui.Switch(dspSig, "").Label("自动音量平衡").Style(s.NoShrink(true)).OnChange(func() {
				st.SetSpeechDSP(dspSig.Peek())
				st.Bump()
			})
		})
	})
}

func renderWhisperBody(st *store.AppStore) {
	ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(revStr(st, func() string { return "发送对象：" + describeWhisperTarget(st) })).Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
			ui.Text(revStr(st, func() string {
				hk := st.Settings.Hotkeys.Whisper
				if hk == "" {
					return "未设置快捷键"
				}
				return "按住 " + hk + " 发送"
			})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		})
		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(revBool(st, func() bool { return st.RecordingHotkey == "whisper" }), func() {
				hotkeyRecorder(st, "whisper", "请按下按键…").Style(s.Height(30)).OnClick(func() {
					st.CancelHotkeyRecording()
					st.Bump()
				})
			}, func() {
				ui.Button("设置快捷键").Style(s.Height(30)).OnClick(func() {
					st.BeginHotkeyRecording("whisper")
					st.Bump()
				})
			})
			ui.Button("选择对象").Style(s.Height(30)).OnClick(func() {
				st.WhisperModal.Open = true
				st.Bump()
			})
			ui.Show(revBool(st, func() bool { return st.Voice.WhisperTarget != nil }), func() {
				ui.Button("清除").Style(s.Height(30)).OnClick(func() {
					st.ClearWhisper()
					st.Bump()
				})
			})
		})
	})
}

func renderBluetoothAudioBody(st *store.AppStore) {
	ui.Show(revBool(st, func() bool { return !st.BluetoothAudio.Supported }), func() {
		hint := "当前系统不支持接收手机蓝牙音频。"
		switch runtime.GOOS {
		case "windows":
			hint = "接收手机音频需要 Windows 10 2004 及以上或 Windows 11，请确认蓝牙已开启。"
		case "darwin":
			hint = "Mac 版暂不支持接收手机蓝牙音频。支持隔空播放的设备可使用系统的“隔空播放接收器”。"
		case "linux":
			hint = "当前无法接收手机音频。请确认系统蓝牙已开启，音频服务支持接收手机媒体声音。"
		}
		ui.Text(hint).Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
	}, func() {
		btStatus := func() (string, s.Color, s.Color) {
			p := pal(st)
			bt := st.BluetoothAudio
			switch {
			case bt.WakeRouteRunning:
				return "正在刷新音频输出…", p.Accent, p.AccentSoft
			case bt.State == store.BTAudioStateConnected:
				if name := bt.ActiveDisplayName(); name != "" {
					return "已连接 · " + name, p.Talking, p.TalkingSoft
				}
				return "已连接", p.Talking, p.TalkingSoft
			case bt.State == store.BTAudioStateConnecting || bt.Busy:
				return "正在连接…", p.Accent, p.AccentSoft
			default:
				return "未连接", p.TextMuted, p.Elevated
			}
		}

		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("连接已配对手机的媒体音频，声音由系统播放到电脑的输出设备。").
				Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }), s.Grow(1), s.MinWidth(0))
			ui.Text(func() string {
				txt, _, _ := btStatus()
				return txt
			}).Style(
				s.FontSize(11.5), s.FontWeight(500),
				s.TextColor(func() s.Color {
					_, c, _ := btStatus()
					return c
				}),
				s.Padding(3, 10), s.Radius(999),
				s.Background(func() s.Color {
					_, _, bg := btStatus()
					return bg
				}),
				s.NoShrink(true),
			)
		})

		_, initBTSel, _ := buildBTDeviceSelectOptions(st.BluetoothAudio.Devices, st.BluetoothAudio.TargetDeviceID(), st.BluetoothAudio.Config.LastDeviceName)
		btSelSig := ui.NewSignal(initBTSel)
		syncSignal(st, btSelSig, func() string {
			_, sel, _ := buildBTDeviceSelectOptions(st.BluetoothAudio.Devices, st.BluetoothAudio.TargetDeviceID(), st.BluetoothAudio.Config.LastDeviceName)
			return sel
		})
		btOpts := func() []string {
			if st.Revision != nil {
				st.Revision.Get()
			}
			opts, _, _ := buildBTDeviceSelectOptions(st.BluetoothAudio.Devices, st.BluetoothAudio.TargetDeviceID(), st.BluetoothAudio.Config.LastDeviceName)
			return opts
		}
		onBTSelect := func() {
			_, _, idByLabel := buildBTDeviceSelectOptions(st.BluetoothAudio.Devices, st.BluetoothAudio.TargetDeviceID(), st.BluetoothAudio.Config.LastDeviceName)
			st.SelectBluetoothAudioDevice(idByLabel[btSelSig.Peek()])
			st.Bump()
		}

		renderBTButtons := func() {
			ui.Button(revStr(st, func() string {
				if st.BluetoothAudio.LoadingDevices {
					return "刷新中…"
				}
				return "刷新"
			})).Style(s.Height(32)).Disabled(revBool(st, func() bool {
				return st.BluetoothAudio.LoadingDevices || st.BluetoothAudio.Busy
			})).OnClick(func() {
				st.RefreshBluetoothAudio()
				st.Bump()
			})

			ui.Show(revBool(st, func() bool {
				return st.BluetoothAudio.State == store.BTAudioStateConnected || st.BluetoothAudio.State == store.BTAudioStateConnecting
			}), func() {
				ui.Button("断开").Style(s.Height(32)).Disabled(revBool(st, func() bool {
					return st.BluetoothAudio.Busy
				})).OnClick(func() {
					st.DisconnectBluetoothAudio()
					st.Bump()
				})
			}, func() {
				ui.PrimaryButton("连接手机").Style(s.Height(32)).Disabled(revBool(st, func() bool {
					bt := st.BluetoothAudio
					hasDevice := len(bt.Devices) > 0 || bt.TargetDeviceID() != ""
					return bt.Busy || !hasDevice
				})).OnClick(func() {
					st.ConnectBluetoothAudio(st.BluetoothAudio.TargetDeviceID())
					st.Bump()
				})
			})

			ui.Show(revBool(st, func() bool {
				return st.BluetoothAudio.State == store.BTAudioStateConnected && st.BluetoothAudio.SupportsRouteWake
			}), func() {
				ui.Button(revStr(st, func() string {
					if st.BluetoothAudio.WakeRouteRunning {
						return "修复中…"
					}
					return "无声修复"
				})).Style(s.Height(32)).Disabled(revBool(st, func() bool {
					return st.BluetoothAudio.WakeRouteRunning || st.BluetoothAudio.Busy
				})).Tooltip("仅刷新手机音频会话的输出路由，不影响通话与游戏声音").OnClick(func() {
					st.WakeBluetoothAudioRoute()
					st.Bump()
				})
			})
		}

		ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Select(btSelSig, btOpts).Style(s.Width(s.Percent(100))).Disabled(revBool(st, func() bool {
					return st.BluetoothAudio.Busy || st.BluetoothAudio.State == store.BTAudioStateConnected
				})).OnChange(onBTSelect)
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(renderBTButtons)
			})
		}, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Select(btSelSig, btOpts).Style(s.Width(s.Percent(100))).Disabled(revBool(st, func() bool {
						return st.BluetoothAudio.Busy || st.BluetoothAudio.State == store.BTAudioStateConnected
					})).OnChange(onBTSelect)
				})
				renderBTButtons()
			})
		})

		ui.Show(revBool(st, func() bool { return st.BluetoothAudio.SupportsRouteWake }), func() {
			autoWakeSig := ui.NewSignal(st.BluetoothAudio.Config.AutoWakeRoute)
			syncSignal(st, autoWakeSig, func() bool { return st.BluetoothAudio.Config.AutoWakeRoute })
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text("连接后自动修复无声（推荐）").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
					ui.Text("自动刷新手机音频会话输出路由，解决部分系统重连后已连接但无声的问题，不中断其他应用声音").
						Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
				})
				ui.Switch(autoWakeSig, "").Label("连接后自动修复无声").Style(s.NoShrink(true)).OnChange(func() {
					st.SetBluetoothAudioAutoWake(autoWakeSig.Peek())
					st.Bump()
				})
			})
		})

		ui.Show(revBool(st, func() bool { return st.BluetoothAudio.BluetoothHeadsetConflict }), func() {
			ui.Text("提示：检测到当前电脑播放设备可能是蓝牙耳机，同一蓝牙网卡同时接收手机音频并连接蓝牙耳机可能出现卡顿或音质下降，建议搭配有线或 2.4G 无线耳机使用。").
				Style(
					s.FontSize(12),
					fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }),
					s.Padding(8, 12), s.Radius(8),
					bgColor(st, func(p *theme.Palette) s.Color { return p.DangerSoft }),
				)
		})

		ui.Show(revBool(st, func() bool {
			return strings.TrimSpace(st.BluetoothAudio.LastError) != ""
		}), func() {
			ui.Text(revStr(st, func() string { return strings.TrimSpace(st.BluetoothAudio.LastError) })).
				Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }))
		}, func() {
			ui.Show(revBool(st, func() bool {
				return strings.TrimSpace(st.BluetoothAudio.Notice) != ""
			}), func() {
				ui.Text(revStr(st, func() string { return strings.TrimSpace(st.BluetoothAudio.Notice) })).
					Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
			})
		})

		ui.Text("请先在系统蓝牙设置中配对手机。连接后若没有声音，请检查手机的媒体输出和电脑的声音设置。").
			Style(s.FontSize(11.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
	})
}

func speechDetectionSummary(vs service.VoiceStatusDTO, p *theme.Palette) (summary, badge string, badgeCol, badgeBG s.Color) {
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

func audioProcessingSummary(vs service.VoiceStatusDTO, p *theme.Palette) (summary, badge string, badgeCol, badgeBG s.Color) {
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

func whisperSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG s.Color) {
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

func bluetoothSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG s.Color) {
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

func hangoverRow(st *store.AppStore) {
	hangSig := ui.NewSignal(float64(effectiveHangoverMs(st.Voice.VADHangoverMs)))
	syncSignal(st, hangSig, func() float64 { return float64(effectiveHangoverMs(st.Voice.VADHangoverMs)) })
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Row().Children(func() {
			ui.Text("收尾延时").Style(s.FontSize(13), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }), s.Grow(1))
			ui.Text(func() string {
				return fmt.Sprintf("%.0f 毫秒", hangSig.Get())
			}).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
		})
		ui.Slider(hangSig, 100, 1500).Style(s.Width(s.Percent(100))).OnChange(func() {
			ms := int(math.Round(hangSig.Peek()/50) * 50)
			st.SetVADParams(nil, nil, &ms)
			st.Bump()
		})
	})
}

func audioTopCard(st *store.AppStore, title string, body func()) {
	ui.Column().Style(
		s.Padding(14, 16), s.Gap(10), s.Radius(12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
		body()
	})
}

func settingsCard(st *store.AppStore, title string, body func()) {
	ui.Column().Style(
		s.Padding(18), s.Gap(12), s.Radius(12),
		bgColor(st, func(p *theme.Palette) s.Color { return p.Surface }),
		s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.Border }),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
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
