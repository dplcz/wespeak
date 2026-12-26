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
func AudioView(st *store.AppStore) {
	p := st.PaletteTokens()
	vs := st.Voice

	padY, padX, gap := float32(16), float32(24), float32(12)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	// Key root scroll and accordion containers so element-local state never collides
	// with positional widget IDs on other pages when navigating via AppView.
	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Key("audio-view-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Background(p.Base), s.Padding(padY, padX), s.Gap(gap)).Children(func() {
		ui.Column().Style(s.MaxWidth(860), s.Width(s.Percent(100)), s.Gap(gap)).Children(func() {
			// Page heading (MobileTopBar already shows title + refresh on phone)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !st.PhoneMode {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("音频设置").Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(p.Text))
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("选择麦克风与扬声器、测试收音效果并调整通话声音").Style(s.FontSize(13), s.TextColor(p.TextMuted))
					})
					ui.Button("刷新设备").OnClick(func() {
						st.RefreshDevices()
						st.RefreshBluetoothAudio()
					})
				})
			}

			// Top-level 1: Devices (desktop only; Android routes audio via system communication mode)
			if runtime.GOOS != "android" {
				audioTopCard(p, "声音设备", func() {
					cols := 2
					if st.PhoneMode {
						cols = 1
					}
					ui.Box().Style(s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(12)).Children(func() {
						ui.Column().Style(s.Gap(6)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("麦克风").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.TextSecondary))
							inOpts, inSelected, idByLabel := buildDeviceSelectOptions(st.CaptureDevices, st.Settings.Audio.InputDevice)
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep inSelected in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if ui.Select(&inSelected, inOpts).Style(s.Width(s.Percent(100))).Changed() {
								st.SetInputDevice(idByLabel[inSelected])
							}
						})
						ui.Column().Style(s.Gap(6)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("扬声器与耳机").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.TextSecondary))
							outOpts, outSelected, idByLabel := buildDeviceSelectOptions(st.PlaybackDevices, st.Settings.Audio.OutputDevice)
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep outSelected in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if ui.Select(&outSelected, outOpts).Style(s.Width(s.Percent(100))).Changed() {
								st.SetOutputDevice(idByLabel[outSelected])
							}
						})
					})
				})
			}

			// Top-level 2: Microphone Test (works offline & online)
			audioTopCard(p, "麦克风测试", func() {
				renderMicTestHint := func() {
					if st.IsConnected() && vs.Running {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("通话中已实时显示麦克风音量").Style(s.FontSize(12.5), s.TextColor(p.TextMuted), s.Grow(1))
					} else if st.MicTest.Running {
						// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("请对着麦克风正常说话，观察音量变化").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary), s.Grow(1))
					} else {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("点击开始试麦即可测试收音与降噪效果").Style(s.FontSize(12.5), s.TextColor(p.TextMuted), s.Grow(1))
					}
				}
				renderMicTestActions := func() {
					if st.IsConnected() && vs.Running {
						return
					}
					loop := st.MicTestLoopback
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep loop in a *ui.Signal and pass it
						// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Switch(&loop).Label("监听自己声音").Changed() {
							st.ToggleMicTestLoopback(loop)
						}
						// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("监听自己声音").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
					})
					if st.PhoneMode {
						ui.Spacer()
					}
					if st.MicTest.Running {
						ui.Button("停止试麦").Style(s.Height(32)).OnClick(func() {
							st.StopMicTest()
						})
					} else {
						ui.PrimaryButton("开始试麦").Style(s.Height(32)).OnClick(func() {
							st.StartMicTest()
						})
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if st.PhoneMode {
					ui.Column().Style(s.Gap(10)).Children(func() {
						renderMicTestHint()
						if !st.IsConnected() || !vs.Running {
							ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(renderMicTestActions)
						}
					})
				} else {
					ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
						renderMicTestHint()
						renderMicTestActions()
					})
				}

				components.MicMeter(st)
			})

			// Top-level 3: Capture Mode (Android hides desktop-only Push-to-Talk)
			modeIdx := effectiveCaptureModeIndex(vs.CaptureMode, vs.VADMode)
			audioTopCard(p, "开麦方式", func() {
				if runtime.GOOS == "android" {
					// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep modeIdx in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Segmented(&modeIdx, "自动识别", "手动阈值", "持续开麦").FillEqually().Changed() {
						switch modeIdx {
						case 0:
							st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeAuto)
						case 1:
							st.SetCaptureAndVADMode(service.CaptureModeVAD, service.VADModeManual)
						case 2:
							st.SetCaptureAndVADMode(service.CaptureModeContinuous, "")
						}
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if modeIdx == 2 {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("麦克风将保持持续开启，可随时在通话控制区点击闭麦").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
					} else {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("灵敏度、触发阈值与收尾延时可在下方“说话检测细调”中调整").Style(s.FontSize(12), s.TextColor(p.TextMuted))
					}
					return
				}

				var modeSeg ui.Element
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if st.PhoneMode {
					// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep modeIdx in a *ui.Signal and pass it
					modeSeg = ui.Segmented(&modeIdx, "自动识别", "手动阈值", "按键说话", "持续开麦").FillEqually()
				} else {
					// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep modeIdx in a *ui.Signal and pass it
					modeSeg = ui.Segmented(&modeIdx, "自动识别说话", "手动音量触发", "按键说话", "持续开麦").FillEqually()
				}
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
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

				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch modeIdx {
				case 0, 1:
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("灵敏度、触发阈值与收尾延时可在下方“说话检测细调”中调整").Style(s.FontSize(12), s.TextColor(p.TextMuted))
				case 2:
					ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("按键说话快捷键").Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.Grow(1))
						ui.Button("CapsLock").Style(s.Height(30)).Tooltip("设为大小写切换键").OnClick(func() {
							st.CancelHotkeyRecording()
							st.SetHotkey("ptt", "CapsLock")
						})
						ui.Button("侧键4").Style(s.Height(30)).Tooltip("设为鼠标前侧键").OnClick(func() {
							st.CancelHotkeyRecording()
							st.SetHotkey("ptt", "Mouse4")
						})
						ui.Button("侧键5").Style(s.Height(30)).Tooltip("设为鼠标后侧键").OnClick(func() {
							st.CancelHotkeyRecording()
							st.SetHotkey("ptt", "Mouse5")
						})
						pttKey := st.Settings.Hotkeys.PushToTalk
						if pttKey == "" {
							pttKey = "未设置"
						}
						if st.RecordingHotkey == "ptt" {
							hotkeyRecorder(st, "ptt", "请按下按键…（按 Esc 取消）").Style(s.Height(30)).OnClick(func() {
								st.CancelHotkeyRecording()
							})
						} else {
							ui.Button(pttKey).Style(s.MinWidth(108), s.Height(30)).OnClick(func() {
								st.BeginHotkeyRecording("ptt")
							})
						}
						if st.Settings.Hotkeys.PushToTalk != "" {
							ui.Button("清除").Style(s.Height(30)).OnClick(func() {
								st.CancelHotkeyRecording()
								st.SetHotkey("ptt", "")
							})
						}
					})
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(holdKeyHint(st, false)).Style(s.FontSize(12), s.TextColor(p.TextMuted))
				case 3:
					hint := "麦克风将保持持续开启，可随时在左下角点击闭麦"
					if st.PhoneMode {
						hint = "麦克风将保持持续开启，可随时在通话控制区点击闭麦"
					}
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(hint).Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
				}
			})

			// Top-level 4: Master Playback Volume
			audioTopCard(p, "整体播放音量", func() {
				masterVol := vs.MasterVolume
				if masterVol == 0 && st.Settings.Audio.MasterVolume > 0 {
					masterVol = st.Settings.Audio.MasterVolume
				}
				ui.Column().Style(s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("调整所有频道成员与提示的整体输出音量").Style(s.FontSize(12.5), s.TextColor(p.TextMuted), s.Grow(1), s.MinWidth(0))
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("%.0f%%", math.Round(masterVol*100)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(p.Text), s.NoShrink(true))
					})
					// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep masterVol in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Slider(&masterVol, 0, 2.0).Label("整体播放音量").Style(s.Width(s.Percent(100))).Changed() {
						st.SetMasterVolume(masterVol)
					}
				})
			})

			// Secondary collapsible sections (all collapsed by default on entry)
			acc := ui.AccordionBase().Key("audio-accordion")
			// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
			sec := ui.Local(acc.Root, "audio-sections", func() audioAccordionState { return audioAccordionState{} })
			// TODO(mygo 1.0): .WidthPercent is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			acc.Root.Gap(gap).WidthPercent(100).Children(func() {
				// Section 1: Speech detection fine-tuning
				vadSummary, vadBadge, vadBadgeCol, vadBadgeBG := speechDetectionSummary(vs, p)
				audioCollapsibleCard(acc, p, st.PhoneMode, "说话检测细调", vadSummary, vadBadge, vadBadgeCol, vadBadgeBG, &sec.VADDetailsOpen, func() {
					renderSpeechDetectionDetails(st, p)
				})

				// Section 2: Audio processing (with nested Level-2 group for gain & auto volume balance)
				procSummary, procBadge, procBadgeCol, procBadgeBG := audioProcessingSummary(vs, p)
				audioCollapsibleCard(acc, p, st.PhoneMode, "声音处理", procSummary, procBadge, procBadgeCol, procBadgeBG, &sec.ProcessingOpen, func() {
					renderAudioProcessingBody(st, p, &sec.GainDetailOpen)
				})

				// Section 3: Whisper (desktop-only; triggered by hold hotkey)
				if runtime.GOOS != "android" {
					wSummary, wBadge, wBadgeCol, wBadgeBG := whisperSummary(st, p)
					audioCollapsibleCard(acc, p, st.PhoneMode, "悄悄话设置", wSummary, wBadge, wBadgeCol, wBadgeBG, &sec.WhisperOpen, func() {
						renderWhisperBody(st, p)
					})
				}

				// Section 4: Phone Bluetooth Audio Receiver (desktop-only feature)
				if runtime.GOOS != "android" {
					btSummary, btBadge, btBadgeCol, btBadgeBG := bluetoothSummary(st, p)
					audioCollapsibleCard(acc, p, st.PhoneMode, "手机蓝牙音频接收", btSummary, btBadge, btBadgeCol, btBadgeBG, &sec.BluetoothOpen, func() {
						renderBluetoothAudioBody(st, p)
					})
				}
			})
		})
	})
}

func audioCollapsibleCard(

	acc ui.AccordionParts,
	p *theme.Palette,
	phoneMode bool,
	title, summary, badge string,
	badgeCol, badgeBG s.Color,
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

	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).Children(func() {
		item := acc.Item(open)
		tr := item.Trigger.
			Label(title).
			WidthPercent(100).
			MinHeight(minH).
			Padding(padY, padX).
			Gap(10).
			AlignItems(s.Center).
			Cursor(s.CursorPointer).
			FocusRingOffset(-2)
		if tr.Pressed() {
			tr.Background(p.Pressed)
		} else if tr.Hovered() {
			tr.Background(p.Hover)
		}

		tr.Children(func() {
			ui.Column().Style(s.Gap(4), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(title).Style(s.FontSize(titleSize), s.FontWeight(s.Bold), s.TextColor(p.Text))
					if badge != "" {
						ui.Text(badge).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(badgeCol), s.Padding(2, 8), s.Radius(999), s.Background(badgeBG), s.NoShrink(true))
					}
				})
				if summary != "" {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(summary).Style(s.FontSize(12), s.TextColor(p.TextMuted))
				}
			})
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			ui.Icon(theme.IconChevronD).
				Style(s.Width(chevronSize), s.Height(chevronSize), s.TextColor(p.TextMuted), s.NoShrink(true)).Rotate(180 * item.Progress())

		})

		item.Panel(func() {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			ui.Column().Padding(0, padX, padY+4).Style(s.Gap(12)).Children(func() {
				ui.Divider()
				body()
			})
		})
	})
}

func nestedCollapsibleGroup(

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

	// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Radius(10), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Overflow(s.Clip)).Children(func() {
		sub := ui.CollapsibleBase(open)
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .WidthPercent is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		tr := sub.Trigger.
			Label(title).
			WidthPercent(100).
			MinHeight(minH).
			Padding(padY, padX).
			Gap(10).
			AlignItems(s.Center).
			Cursor(s.CursorPointer).
			FocusRingOffset(-2)
		if tr.Pressed() {
			tr.Background(p.Pressed)
		} else if tr.Hovered() {
			tr.Background(p.Hover)
		}

		tr.Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Text))
				if summary != "" {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(summary).Style(s.FontSize(11.5), s.TextColor(p.TextMuted))
				}
			})
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			// TODO(mygo 1.0): .Progress is not in 1.0: see docs/ui/migration.md
			ui.Icon(theme.IconChevronD).
				Style(s.Width(15), s.Height(15), s.TextColor(p.TextMuted), s.NoShrink(true)).Rotate(180 * sub.Progress())

		})

		sub.Panel(func() {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			ui.Column().Padding(0, padX, padY+2).Style(s.Gap(12)).Children(func() {
				ui.Divider()
				body()
			})
		})
	})
}

func renderSpeechDetectionDetails(st *store.AppStore, p *theme.Palette) {
	vs := st.Voice
	modeIdx := effectiveCaptureModeIndex(vs.CaptureMode, vs.VADMode)
	activeDetection := (runtime.GOOS == "android" && modeIdx != 2) || (runtime.GOOS != "android" && (modeIdx == 0 || modeIdx == 1))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !activeDetection {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("当前开麦方式不会使用说话检测；切换为自动识别或手动阈值后以下参数会生效。").
			Style(s.FontSize(12), s.TextColor(p.TextMuted))
	}

	useManual := vs.VADMode == service.VADModeManual
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if useManual {
		// Map internal threshold [-75, -10] to an intuitive display scale
		thrVal := effectiveThresholdDB(vs.VADThresholdDB)
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("触发音量阈值").Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.Grow(1))
				ui.Textf("%.0f", math.Round(thrVal+80)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep thrVal in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Slider(&thrVal, -75, -10).Style(s.Width(s.Percent(100))).Changed() {
				v := thrVal
				st.SetVADParams(nil, &v, nil)
			}
		})
	} else {
		sensPct := math.Round(vs.VADSensitivity * 100)
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("说话识别灵敏度").Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.Grow(1))
				ui.Textf("%.0f%%", sensPct).Style(s.FontSize(13), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
			})
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep sensPct in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Slider(&sensPct, 0, 100).Style(s.Width(s.Percent(100))).Changed() {
				v := sensPct / 100.0
				st.SetVADParams(&v, nil, nil)
			}
		})
	}
	hangoverRow(st, p, vs.VADHangoverMs)
}

func renderAudioProcessingBody(st *store.AppStore, p *theme.Palette, gainDetailOpen *bool) {
	vs := st.Voice

	// Smart noise suppression 4 tiers
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("智能降噪").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.TextSecondary), s.Grow(1))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("音乐频道自动关闭").Style(s.FontSize(12), s.TextColor(p.TextMuted))
		})
		tiers := []string{
			service.NoiseSuppressionOff,
			service.NoiseSuppressionLow,
			service.NoiseSuppressionMedium,
			service.NoiseSuppressionHigh,
		}
		tierIdx := effectiveNoiseTierIndex(vs.NoiseSuppression)
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep tierIdx in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Segmented(&tierIdx, "关闭", "轻度", "标准", "强力").FillEqually().Changed() {
			st.SetNoiseSuppression(tiers[tierIdx])
		}
		if runtime.GOOS == "android" {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("默认优先使用系统通话降噪以节省电量；嘈杂环境可按需开启软件降噪").Style(s.FontSize(12), s.TextColor(p.TextMuted))
		}
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if vs.EchoCancellationSupported {
		enabled := vs.EchoCancellation
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("回声消除").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("用扬声器通话时，减少对方听到的回声。戴耳机时可关闭。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
			})
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Switch(&enabled).Key("echo-cancellation").Label("回声消除开关").Style(s.NoShrink(true)).Disabled(st.EchoCancellationSaving).Changed() {
				st.SetEchoCancellation(enabled)
			}
		})
	}

	// Level-2 nested expandable group for input gain and auto volume balance
	nestedCollapsibleGroup(p, st.PhoneMode, "增益与自动平衡", gainAndBalanceSummary(vs), gainDetailOpen, func() {
		gain := vs.InputGainDB
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("麦克风音量增益").Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.Grow(1))
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(formatGainDB(gain)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(p.Text))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if gain != 0 {
					ui.Button("归零").Style(s.Height(24)).OnClick(func() {
						st.SetInputGain(0)
					})
				}
			})
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep gain in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Slider(&gain, -24, 24).Label("麦克风音量增益").Style(s.Width(s.Percent(100))).Changed() {
				st.SetInputGain(gain)
			}
		})

		dspOn := vs.SpeechDSPEnabled
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("自动音量平衡").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("自动柔化忽大忽小的人声，让对方听得更舒适").Style(s.FontSize(12), s.TextColor(p.TextMuted))
			})
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep dspOn in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&dspOn).Label("自动音量平衡").Style(s.NoShrink(true)).Changed() {
				st.SetSpeechDSP(dspOn)
			}
		})
	})
}

func renderWhisperBody(st *store.AppStore, p *theme.Palette) {
	vs := st.Voice
	ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("发送对象："+describeWhisperTarget(st)).Style(s.FontSize(13), s.TextColor(p.Text))
			hk := st.Settings.Hotkeys.Whisper
			if hk == "" {
				hk = "未设置快捷键"
			} else {
				hk = "按住 " + hk + " 发送"
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hk).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		})
		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.RecordingHotkey == "whisper" {
				hotkeyRecorder(st, "whisper", "请按下按键…").Style(s.Height(30)).OnClick(func() {
					st.CancelHotkeyRecording()
				})
			} else {
				ui.Button("设置快捷键").Style(s.Height(30)).OnClick(func() {
					st.BeginHotkeyRecording("whisper")
				})
			}
			// TODO(mygo 1.0): this handler changes st.WhisperModal.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("选择对象").Style(s.Height(30)).OnClick(func() {
				st.WhisperModal.Open = true
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if vs.WhisperTarget != nil {
				ui.Button("清除").Style(s.Height(30)).OnClick(func() {
					st.ClearWhisper()
				})
			}
		})
	})
}

func renderBluetoothAudioBody(st *store.AppStore, p *theme.Palette) {
	bt := st.BluetoothAudio
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(hint).Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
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

	ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("连接已配对手机的媒体音频，声音由系统播放到电脑的输出设备。").
			Style(s.FontSize(12.5), s.TextColor(p.TextMuted), s.Grow(1), s.MinWidth(0))
		// TODO(mygo 1.0): .TextColor(statusCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(statusBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(statusText).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(statusCol), s.Padding(3, 10), s.Radius(999), s.Background(statusBG), s.NoShrink(true))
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
		ui.Button(refreshLbl).Style(s.Height(32)).Disabled(bt.LoadingDevices || bt.Busy).OnClick(func() {
			st.RefreshBluetoothAudio()
		})

		if isConnected || isConnecting {
			ui.Button("断开").Style(s.Height(32)).Disabled(bt.Busy).OnClick(func() {
				st.DisconnectBluetoothAudio()
			})
		} else {
			ui.PrimaryButton("连接手机").Style(s.Height(32)).Disabled(bt.Busy || !hasDevice).OnClick(func() {
				st.ConnectBluetoothAudio(bt.TargetDeviceID())
			})
		}

		if isConnected && bt.SupportsRouteWake {
			wakeLbl := "无声修复"
			if bt.WakeRouteRunning {
				wakeLbl = "修复中…"
			}
			ui.Button(wakeLbl).Style(s.Height(32)).Disabled(bt.WakeRouteRunning || bt.Busy).Tooltip("仅刷新手机音频会话的输出路由，不影响通话与游戏声音").OnClick(func() {
				st.WakeBluetoothAudioRoute()
			})
		}
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if st.PhoneMode {
		ui.Column().Style(s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep btSelected in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Select(&btSelected, btOpts).Style(s.Width(s.Percent(100))).Disabled(bt.Busy || isConnected).Changed() {
				st.SelectBluetoothAudioDevice(btIDByLabel[btSelected])
			}
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(renderBTButtons)
		})
	} else {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep btSelected in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Select(&btSelected, btOpts).Style(s.Width(s.Percent(100))).Disabled(bt.Busy || isConnected).Changed() {
					st.SelectBluetoothAudioDevice(btIDByLabel[btSelected])
				}
			})
			renderBTButtons()
		})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if bt.SupportsRouteWake {
		autoWake := bt.Config.AutoWakeRoute
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("连接后自动修复无声（推荐）").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("自动刷新手机音频会话输出路由，解决部分系统重连后已连接但无声的问题，不中断其他应用声音").
					Style(s.FontSize(12), s.TextColor(p.TextMuted))
			})
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep autoWake in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Switch(&autoWake).Label("连接后自动修复无声").Style(s.NoShrink(true)).Changed() {
				st.SetBluetoothAudioAutoWake(autoWake)
			}
		})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if bt.BluetoothHeadsetConflict {
		// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(p.DangerSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("提示：检测到当前电脑播放设备可能是蓝牙耳机，同一蓝牙网卡同时接收手机音频并连接蓝牙耳机可能出现卡顿或音质下降，建议搭配有线或 2.4G 无线耳机使用。").
			Style(s.FontSize(12), s.TextColor(p.Danger), s.Padding(8, 12), s.Radius(8), s.Background(p.DangerSoft))
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if msg := strings.TrimSpace(bt.LastError); msg != "" {
		// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.Danger))
	} else if note := strings.TrimSpace(bt.Notice); note != "" {
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(note).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
	}

	// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text("请先在系统蓝牙设置中配对手机。连接后若没有声音，请检查手机的媒体输出和电脑的声音设置。").
		Style(s.FontSize(11.5), s.TextColor(p.TextMuted))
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

func hangoverRow(st *store.AppStore, p *theme.Palette, hangMs int) {
	v := float64(effectiveHangoverMs(hangMs))
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Row().Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("收尾延时").Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.Grow(1))
			ui.Textf("%.0f 毫秒", v).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
		})
		// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Slider(&v, 100, 1500).Style(s.Width(s.Percent(100))).Changed() {
			ms := int(math.Round(v/50) * 50)
			st.SetVADParams(nil, nil, &ms)
		}
	})
}

func audioTopCard(p *theme.Palette, title string, body func()) {
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Padding(14, 16), s.Gap(10), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text))
		body()
	})
}

func settingsCard(p *theme.Palette, title string, body func()) {
	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Padding(18), s.Gap(12), s.Radius(12), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(p.Text))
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
