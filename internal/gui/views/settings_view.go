package views

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/sounds"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// settingsAccordionState holds per-view expand/collapse state for SettingsView's secondary sections.
// All sections start collapsed on entry and live summaries expose current settings at a glance.
type settingsAccordionState struct {
	NotifyOpen   bool
	ChatOpen     bool
	HotkeysOpen  bool
	GlobalHKOpen bool
	DataOpen     bool
	LogsOpen     bool
	UpdateOpen   bool
}

// SettingsView renders the L2 General Settings page using the same pattern as AudioView:
// always-visible core controls (appearance and quick entry to audio settings) followed by
// collapsible secondary sections with live summaries, status badges, and multi-level details.
func SettingsView(st *store.AppStore) {
	c := ui.Current()
	p := st.PaletteTokens()
	padY, padX, gap := float32(16), float32(24), float32(12)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	// Key root scroll and accordion containers so element-local state never collides
	// with positional widget IDs on other pages when navigating via AppView.
	// TODO(mygo 1.0): .Background(p.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Key("settings-view-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Background(p.Base), style.Padding(padY, padX), style.Gap(gap)).Children(func() {
		ui.Column().Style(style.MaxWidth(820), style.Width(style.Percent(100)), style.Gap(gap)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !st.PhoneMode {
				ui.Column().Style(style.Gap(2)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("通用设置").Style(style.FontSize(22), style.FontWeight(style.Bold), style.TextColor(p.Text))
					desc := "自定义外观、托盘行为、消息提醒与常用快捷键"
					if runtime.GOOS == "android" {
						desc = "自定义外观、提示音、消息提醒与版本更新"
					}
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(desc).Style(style.FontSize(13), style.TextColor(p.TextMuted))
				})
			}

			// Top-level 1: Appearance card
			audioTopCard(p, "外观", func() {
				modes := []theme.Mode{theme.ModeSystem, theme.ModeDark, theme.ModeLight}
				idx := 1
				for i, m := range modes {
					if st.Prefs.ThemeMode == m {
						idx = i
					}
				}
				applyMode := func(newIdx int) {
					st.Prefs.ThemeMode = modes[newIdx]
					st.SavePrefs()
					if st.OnThemeDirty != nil {
						st.OnThemeDirty(st.Prefs.ThemeMode)
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if st.PhoneMode {
					ui.Column().Style(style.Gap(10)).Children(func() {
						ui.Column().Style(style.Gap(2)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("界面主题").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("支持深色、浅色或自动跟随系统深浅色切换").Style(style.FontSize(12), style.TextColor(p.TextMuted))
						})
						// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep idx in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Segmented(&idx, "跟随系统", "深色", "浅色").FillEqually().Style(style.Width(style.Percent(100))).Changed() {
							applyMode(idx)
						}
					})
				} else {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("界面主题").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("支持深色、浅色或自动跟随系统深浅色切换").Style(style.FontSize(12), style.TextColor(p.TextMuted))
						})
						// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep idx in a *ui.Signal and pass it
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if ui.Segmented(&idx, "跟随系统", "深色", "浅色").FillEqually().Style(style.Width(276)).Changed() {
							applyMode(idx)
						}
					})
				}
			})

			// Top-level 2: Audio settings entry card
			audioTopCard(p, "音频设置", func() {
				audioDesc := "配置输入输出设备、语音检测、降噪强度、本地试麦与手机蓝牙音频"
				if runtime.GOOS == "android" {
					audioDesc = "配置开麦方式、智能降噪与本地试麦"
				}
				audioBtnLabel := "打开音频设置"
				if st.PhoneMode {
					audioBtnLabel = "进入"
				}
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("麦克风、扬声器与降噪").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(audioDesc).Style(style.FontSize(12), style.TextColor(p.TextMuted))
					})
					ui.Button(audioBtnLabel).Style(style.Height(32)).OnClick(func() {
						st.Navigate(store.PageAudio)
					})
				})
			})

			// Secondary collapsible sections (all collapsed by default on entry)
			acc := ui.AccordionBase().Key("settings-accordion")
			// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
			sec := ui.Local(acc.Root, "settings-sections", func() settingsAccordionState { return settingsAccordionState{} })
			// TODO(mygo 1.0): .WidthPercent is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			acc.Root.Gap(gap).WidthPercent(100).Children(func() {
				// Section 1: Window & notifications (or sound & notifications on Android)
				notifyTitle := "窗口与提醒"
				if runtime.GOOS == "android" {
					notifyTitle = "提示音与通知"
				}
				nSummary, nBadge, nBadgeCol, nBadgeBG := windowNotifySummary(st, p)
				audioCollapsibleCard(acc, p, st.PhoneMode, notifyTitle, nSummary, nBadge, nBadgeCol, nBadgeBG, &sec.NotifyOpen, func() {
					if runtime.GOOS != "android" {
						prefSwitchRow(p, "关闭窗口时最小化到系统托盘", "关闭时保持后台运行，取消勾选则关闭窗口直接断开并退出", &st.Prefs.MinimizeToTray, func() {
							st.SavePrefs()
						})
						ui.Divider()
					}
					prefSwitchRow(p, "启用提示音效", "连接、切换频道、成员进出当前频道、消息和戳一戳时播放提示音", &st.Prefs.EnableSoundEffects, func() {
						st.SavePrefs()
					})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if st.Prefs.EnableSoundEffects {
						vol := st.Prefs.SoundEffectsVolume
						ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(2, 0, 2, 0)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("提示音量").Style(style.FontSize(12.5), style.TextColor(p.TextSecondary), style.Width(56), style.NoShrink(true))
							// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep vol in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							if ui.Slider(&vol, 0, 1.5).Style(style.Grow(1), style.MinWidth(0)).Changed() {
								st.Prefs.SoundEffectsVolume = vol
								st.SavePrefs()
							}
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Textf("%.0f%%", math.Round(vol*100)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(p.Text), style.Width(40), style.NoShrink(true))
							ui.Button("试听").Style(style.Height(26)).OnClick(func() {
								st.PlayCueAlways(sounds.CueConnected)
							})
						})
					}
					ui.Divider()
					prefSwitchRow(p, "被戳一戳时显示系统通知", "处于后台时弹出提醒", &st.Prefs.NotifyPoke, func() {
						st.SavePrefs()
					})
					ui.Divider()
					prefSwitchRow(p, "收到私聊消息时显示系统通知", "处于后台时弹出提醒", &st.Prefs.NotifyPrivateMessage, func() {
						st.SavePrefs()
					})
				})

				// Section 2: Chat settings
				cSummary, cBadge, cBadgeCol, cBadgeBG := chatSettingsSummary(st, p)
				audioCollapsibleCard(acc, p, st.PhoneMode, "聊天", cSummary, cBadge, cBadgeCol, cBadgeBG, &sec.ChatOpen, func() {
					limitVal := float64(st.Prefs.ChatHistoryLimit)
					desc := "在聊天输入框按上下方向键快速切换最近发送的消息（设为 0 可关闭）"
					applyLimit := func(v float64) {
						n := int(math.Round(v))
						if n < 0 {
							n = 0
						} else if n > store.MaxChatHistoryLimit {
							n = store.MaxChatHistoryLimit
						}
						st.Prefs.ChatHistoryLimit = n
						st.SavePrefs()
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if st.PhoneMode {
						ui.Column().Style(style.Gap(10)).Children(func() {
							ui.Column().Style(style.Gap(2)).Children(func() {
								// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("历史消息切换条数").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
								// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(desc).Style(style.FontSize(12), style.TextColor(p.TextMuted))
							})
							ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
								// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep limitVal in a *ui.Signal and pass it
								// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
								if ui.NumberInput(&limitVal, 0, store.MaxChatHistoryLimit, 1).Label("历史消息切换条数").Style(style.Width(120)).Changed() {
									applyLimit(limitVal)
								}
								// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("条").Style(style.FontSize(12.5), style.TextColor(p.TextSecondary))
							})
						})
					} else {
						ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
							ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
								// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("历史消息切换条数").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
								// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(desc).Style(style.FontSize(12), style.TextColor(p.TextMuted))
							})
							ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep limitVal in a *ui.Signal and pass it
								// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
								if ui.NumberInput(&limitVal, 0, store.MaxChatHistoryLimit, 1).Label("历史消息切换条数").Style(style.Width(104)).Changed() {
									applyLimit(limitVal)
								}
								// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("条").Style(style.FontSize(12.5), style.TextColor(p.TextSecondary))
							})
						})
					}
				})

				// Section 3: Shortcuts (desktop-only, with nested Level-2 group for global toggle keys)
				if runtime.GOOS != "android" {
					hkSummary, hkBadge, hkBadgeCol, hkBadgeBG := hotkeysSummary(st, p)
					audioCollapsibleCard(acc, p, st.PhoneMode, "快捷键", hkSummary, hkBadge, hkBadgeCol, hkBadgeBG, &sec.HotkeysOpen, func() {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(holdKeyHint(st, true)).Style(style.FontSize(12), style.TextColor(p.TextMuted))
						hotkeyRow(st, p, "ptt", "按键说话（按住）", st.Settings.Hotkeys.PushToTalk, true)
						ui.Divider()
						hotkeyRow(st, p, "whisper", "发送悄悄话（按住）", st.Settings.Hotkeys.Whisper, true)

						nestedCollapsibleGroup(p, st.PhoneMode, "全局快捷切换", globalHotkeysSummary(st), &sec.GlobalHKOpen, func() {
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("全局快捷键支持组合键或单键（Enter、\\、F1–F12），Esc 取消。").
								Style(style.FontSize(12), style.TextColor(p.TextMuted))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("单键绑定可能与其他应用按键冲突。").
								Style(style.FontSize(12), style.TextColor(p.TextMuted))
							hotkeyRow(st, p, "mute", "切换闭麦（全局）", st.Settings.Hotkeys.ToggleInputMute, false)
							ui.Divider()
							hotkeyRow(st, p, "deafen", "切换全静音（全局）", st.Settings.Hotkeys.ToggleOutputMute, false)
							ui.Divider()
							hotkeyRow(st, p, "away", "切换离开状态（全局）", st.Prefs.ToggleAwayHotkey, false)
							ui.Divider()
							hotkeyRow(st, p, "show", "显示 / 隐藏主窗口（全局）", st.Prefs.ShowWindowHotkey, false)
						})
					})
				}

				// Section 4: Data & reset
				dSummary, dBadge, dBadgeCol, dBadgeBG := dataResetSummary(st, p)
				audioCollapsibleCard(acc, p, st.PhoneMode, "数据与重置", dSummary, dBadge, dBadgeCol, dBadgeBG, &sec.DataOpen, func() {
					if runtime.GOOS != "android" {
						canManageDir := st.OpenDirDialog != nil || st.OpenFolder != nil
						ui.Column().Style(style.Gap(6)).Children(func() {
							ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
								ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
									// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text("本地配置与身份目录").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
									// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(st.App.ConfigDir()).Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true)).Selectable()
								})
								// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								if canManageDir {
									ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
										if st.OpenDirDialog != nil {
											ui.Button("更改目录").Style(style.Height(32)).OnClick(func() {
												st.ChangeConfigDirFromDialog()
											})
										}
										if st.ConfiguredLaunchDir != "" {
											ui.Button("恢复默认").Style(style.Height(32)).Tooltip("恢复为默认 AppData 目录").OnClick(func() {
												st.ResetConfigDirToDefault()
											})
										}
										if st.OpenFolder != nil {
											ui.Button("打开目录").Style(style.Height(32)).OnClick(func() {
												st.OpenFolder(st.App.ConfigDir())
											})
										}
									})
								} else {
									ui.Button("复制路径").Style(style.Height(30)).OnClick(func() {
										c.WriteClipboard(st.App.ConfigDir())
										st.PushToast(store.ToastNotice{Title: "已复制配置目录路径", Type: "info"})
									})
								}
							})
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if canManageDir {
								if st.ConfiguredLaunchDir != "" {
									// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text("启动参数："+store.LaunchArgsForDir(st.ConfiguredLaunchDir)).
										Style(style.FontSize(11.5), style.TextColor(p.TextMuted)).Selectable()
								} else {
									// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text("更改目录后会自动迁移配置，并在后续启动时生效。").
										Style(style.FontSize(11.5), style.TextColor(p.TextMuted))
								}
							} else {
								// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("配置、书签与身份均保存在应用私有目录中。").
									Style(style.FontSize(11.5), style.TextColor(p.TextMuted))
							}
						})
						ui.Divider()
					}
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("恢复默认设置").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
							resetDesc := "重置音频参数、界面外观与快捷键，不会删除你的身份与书签"
							if runtime.GOOS == "android" {
								resetDesc = "重置音频参数与界面外观，不会删除你的身份与书签"
							}
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(resetDesc).Style(style.FontSize(12), style.TextColor(p.TextMuted))
						})
						// TODO(mygo 1.0): this handler changes st.DeleteConfirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						ui.Button("恢复默认").Style(style.Height(32)).OnClick(func() {
							resetMsg := "将重置音频设置、外观偏好与快捷键配置，已保存的身份与书签不受影响。"
							if runtime.GOOS == "android" {
								resetMsg = "将重置音频设置与外观偏好，已保存的身份与书签不受影响。"
							}
							st.DeleteConfirm = store.DeleteConfirmState{
								Open:    true,
								Title:   "恢复默认设置？",
								Message: resetMsg,
								Confirm: "恢复默认",
								OnOK:    func() { st.ResetAllSettings() },
							}
						})
					})
				})

				// Section 5: Diagnostics log (Android)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if st.ExportLogs != nil || st.ClearLogs != nil {
					lSummary, lBadge, lBadgeCol, lBadgeBG := diagnosticsSummary(st, p)
					audioCollapsibleCard(acc, p, st.PhoneMode, "诊断日志", lSummary, lBadge, lBadgeCol, lBadgeBG, &sec.LogsOpen, func() {
						ui.Column().Style(style.Gap(8)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("自动记录警告、错误与异常崩溃信息，方便导出排查闪退问题。").
								Style(style.FontSize(12), style.TextColor(p.TextMuted))
							if st.LogStatus != nil {
								if summary := st.LogStatus(); summary != "" {
									// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(summary).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(p.TextSecondary))
								}
							}
							ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
								if st.ExportLogs != nil {
									ui.PrimaryButton("导出日志 (.log)").Style(style.Height(32)).OnClick(func() {
										st.ExportLogs()
									})
								}
								if st.ClearLogs != nil {
									ui.Button("清空日志").Style(style.Height(32)).OnClick(func() {
										st.ClearLogs()
									})
								}
							})
						})
					})
				}

				// Section 6: Experimental desktop channel VLAN card (collapsed by default)
				renderExperimentalVLANCard(acc, st, p)

				// Section 7: Version & manual update
				mirrorDirty := strings.TrimSpace(st.UpdateMirrorInput) != strings.TrimSpace(st.Prefs.UpdateMirrorPrefix)
				uSummary, uBadge, uBadgeCol, uBadgeBG := versionUpdateSummary(st, p, mirrorDirty)
				audioCollapsibleCard(acc, p, st.PhoneMode, "版本与更新", uSummary, uBadge, uBadgeCol, uBadgeBG, &sec.UpdateOpen, func() {
					curVer := displayAppVersion(st)
					busy := st.Update.Phase == store.UpdatePhaseChecking ||
						st.Update.Phase == store.UpdatePhaseDownloading ||
						st.Update.Phase == store.UpdatePhaseVerifying || st.Update.Phase == store.UpdatePhaseInstalling

					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("WeSpeak 版本").Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("当前版本："+curVer).Style(style.FontSize(12), style.TextColor(p.TextMuted))
						})
						checkLabel := "检查更新"
						if st.Update.Phase == store.UpdatePhaseChecking {
							checkLabel = "正在检查…"
						}
						ui.Button(checkLabel).Disabled(busy).Style(style.Height(32)).OnClick(func() {
							st.CheckForUpdate()
						})
					})

					ui.Divider()

					ui.Column().Style(style.Gap(6)).Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("下载加速地址（可选）").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(p.Text), style.Grow(1), style.MinWidth(0))
							components.UnsavedStatusPill(st, store.FormKeyUpdateMirror, mirrorDirty)
						})
						components.UnsavedAccentBar(st, store.FormKeyUpdateMirror, mirrorDirty)
						ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Box().Style(style.Grow(1), style.MinWidth(180)).Children(func() {
								// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.UpdateMirrorInput in a *ui.Signal and pass it
								ui.TextInput(&st.UpdateMirrorInput).
									Placeholder("留空则自动使用系统代理或直接连接").
									Style(style.Width(style.Percent(100)))
							})
							ui.Button("保存").Disabled(busy).Style(style.Height(32)).OnClick(func() {
								if st.SaveUpdateMirrorPrefix(st.UpdateMirrorInput) {
									st.MarkFormSaved(store.FormKeyUpdateMirror)
								}
							})
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if strings.TrimSpace(st.UpdateMirrorInput) != "" || st.Prefs.UpdateMirrorPrefix != "" {
								ui.Button("清空").Disabled(busy).Style(style.Height(32)).OnClick(func() {
									st.ClearUpdateMirrorPrefix()
									st.MarkFormSaved(store.FormKeyUpdateMirror)
								})
							}
						})
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("网络访问受限时可填写镜像加速前缀；未填写时将自动识别系统代理。").
							Style(style.FontSize(11.5), style.TextColor(p.TextMuted))
					})

					renderUpdateStatusSection(st, p)
				})
			})
		})
	})
}

func displayAppVersion(st *store.AppStore) string {
	curVer := st.App.Version()
	if curVer == "" || curVer == "dev" {
		return "开发版"
	}
	return curVer
}

func windowNotifySummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG style.Color) {
	parts := make([]string, 0, 3)
	if runtime.GOOS != "android" {
		if st.Prefs.MinimizeToTray {
			parts = append(parts, "托盘驻留: 开")
		} else {
			parts = append(parts, "托盘驻留: 关")
		}
	}
	if st.Prefs.EnableSoundEffects {
		parts = append(parts, fmt.Sprintf("提示音: %.0f%%", math.Round(st.Prefs.SoundEffectsVolume*100)))
	} else {
		parts = append(parts, "提示音: 关")
	}
	switch {
	case st.Prefs.NotifyPoke && st.Prefs.NotifyPrivateMessage:
		parts = append(parts, "通知: 戳一戳 / 私聊")
	case st.Prefs.NotifyPoke:
		parts = append(parts, "通知: 仅戳一戳")
	case st.Prefs.NotifyPrivateMessage:
		parts = append(parts, "通知: 仅私聊")
	default:
		parts = append(parts, "通知: 关")
	}
	active := st.Prefs.EnableSoundEffects || st.Prefs.NotifyPoke || st.Prefs.NotifyPrivateMessage
	if active {
		return strings.Join(parts, " · "), "已开启", p.Talking, p.TalkingSoft
	}
	return strings.Join(parts, " · "), "静默", p.TextMuted, p.Elevated
}

func chatSettingsSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG style.Color) {
	n := st.Prefs.ChatHistoryLimit
	if n <= 0 {
		return "输入框上下方向键切换最近已发消息已关闭", "已关闭", p.TextMuted, p.Elevated
	}
	return fmt.Sprintf("输入框历史消息回溯上限 %d 条", n), fmt.Sprintf("%d 条", n), p.Accent, p.AccentSoft
}

func countSetStrings(vals ...string) int {
	n := 0
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

func hotkeysSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG style.Color) {
	hk := st.Settings.Hotkeys
	total := countSetStrings(hk.PushToTalk, hk.Whisper, hk.ToggleInputMute, hk.ToggleOutputMute, st.Prefs.ToggleAwayHotkey, st.Prefs.ShowWindowHotkey)
	parts := make([]string, 0, 2)
	if hk.PushToTalk != "" {
		parts = append(parts, "按键说话: "+hk.PushToTalk)
	}
	if hk.Whisper != "" {
		parts = append(parts, "悄悄话: "+hk.Whisper)
	}
	gCount := countSetStrings(hk.ToggleInputMute, hk.ToggleOutputMute, st.Prefs.ToggleAwayHotkey, st.Prefs.ShowWindowHotkey)
	parts = append(parts, fmt.Sprintf("全局切换: %d / 4", gCount))
	if total > 0 {
		return strings.Join(parts, " · "), fmt.Sprintf("已设 %d 项", total), p.Accent, p.AccentSoft
	}
	return "尚未设置快捷键", "未设置", p.TextMuted, p.Elevated
}

func globalHotkeysSummary(st *store.AppStore) string {
	hk := st.Settings.Hotkeys
	gCount := countSetStrings(hk.ToggleInputMute, hk.ToggleOutputMute, st.Prefs.ToggleAwayHotkey, st.Prefs.ShowWindowHotkey)
	return fmt.Sprintf("闭麦 / 全静音 / 离开 / 窗口 · 已设 %d / 4 项", gCount)
}

func dataResetSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG style.Color) {
	if runtime.GOOS == "android" {
		return "配置、书签与身份保存在应用私有目录", "默认目录", p.TextMuted, p.Elevated
	}
	dir := strings.TrimSpace(st.App.ConfigDir())
	if dir == "" {
		dir = "默认目录"
	}
	if st.ConfiguredLaunchDir != "" {
		return dir, "自定义目录", p.Accent, p.AccentSoft
	}
	return dir, "默认目录", p.TextMuted, p.Elevated
}

func diagnosticsSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG style.Color) {
	if st.LogStatus != nil {
		if s := strings.TrimSpace(st.LogStatus()); s != "" {
			if strings.Contains(s, "崩溃") {
				return s, "有异常记录", p.Danger, p.DangerSoft
			}
			return s, "可用", p.TextMuted, p.Elevated
		}
	}
	return "自动记录警告、错误与异常崩溃信息", "可用", p.TextMuted, p.Elevated
}

func versionUpdateSummary(st *store.AppStore, p *theme.Palette, mirrorDirty bool) (summary, badge string, badgeCol, badgeBG style.Color) {
	curVer := displayAppVersion(st)
	parts := []string{"当前版本: " + curVer}
	if strings.TrimSpace(st.Prefs.UpdateMirrorPrefix) != "" {
		parts = append(parts, "下载加速: 已配置")
	}
	if mirrorDirty {
		parts = append(parts, "有未保存修改")
	}
	u := st.Update
	switch u.Phase {
	case store.UpdatePhaseChecking:
		return strings.Join(parts, " · "), "检查中…", p.Accent, p.AccentSoft
	case store.UpdatePhaseAvailable:
		return "发现新版本 " + u.LatestVersion + " · " + strings.Join(parts, " · "), "有新版本", p.Accent, p.AccentSoft
	case store.UpdatePhaseDownloading, store.UpdatePhaseVerifying, store.UpdatePhaseInstalling:
		return "正在更新 " + u.LatestVersion, "更新中…", p.Accent, p.AccentSoft
	case store.UpdatePhaseReady:
		return "新版本 " + u.LatestVersion + " 已就绪，重启后生效", "待重启", p.Talking, p.TalkingSoft
	case store.UpdatePhaseError:
		return strings.Join(parts, " · "), "更新异常", p.Danger, p.DangerSoft
	case store.UpdatePhaseUpToDate:
		return strings.Join(parts, " · "), "最新", p.Talking, p.TalkingSoft
	default:
		if mirrorDirty {
			return strings.Join(parts, " · "), "未保存", p.Whisper, p.WhisperSoft
		}
		return strings.Join(parts, " · "), curVer, p.TextMuted, p.Elevated
	}
}

func renderUpdateStatusSection(st *store.AppStore, p *theme.Palette) {
	u := st.Update
	if u.Phase == store.UpdatePhaseIdle {
		return
	}

	ui.Divider()

	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch u.Phase {
	case store.UpdatePhaseChecking:
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("正在连接更新源并校验版本信息…").Style(style.FontSize(12.5), style.TextColor(p.TextSecondary))
		})

	case store.UpdatePhaseUpToDate:
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("当前已是最新版本（"+u.LatestVersion+"）").Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(p.Talking))
		})

	case store.UpdatePhaseAvailable:
		ui.Column().Style(style.Gap(8)).Children(func() {
			ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("发现新版本 "+u.LatestVersion).Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(p.Text))
				if u.AssetSize > 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(formatFileSizeMB(u.AssetSize)).Style(style.FontSize(11.5), style.TextColor(p.TextMuted), style.Padding(2, 8), style.Radius(999), style.Background(p.Elevated))
				}
				if u.UsedMirror {
					// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(p.AccentSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("已通过加速源获取").Style(style.FontSize(11), style.TextColor(p.Accent), style.Padding(2, 8), style.Radius(999), style.Background(p.AccentSoft))
				}
			})
			if strings.TrimSpace(u.Notes) != "" {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(strings.TrimSpace(u.Notes)).Style(style.FontSize(12), style.TextColor(p.TextSecondary), style.Padding(10, 12), style.Radius(8), style.Background(p.Elevated), style.BorderWidth(1), style.BorderColor(p.BorderSubtle))
			}
			if !u.CanSelfUpdate {
				hint := "当前平台或安装目录不支持应用内更新，请前往发布页手动下载。"
				if runtime.GOOS == "android" {
					hint = "请核对发布页的签名说明。卸载旧版前请备份身份和配置。"
				}
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(hint).Style(style.FontSize(12), style.TextColor(p.TextMuted))
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				if u.CanSelfUpdate {
					ui.PrimaryButton("下载并更新").Style(style.Height(32)).OnClick(func() {
						st.StartDownloadUpdate()
					})
				}
				ui.Button("前往下载页").Style(style.Height(32)).OnClick(func() {
					st.OpenUpdateReleasePage()
				})
			})
		})

	case store.UpdatePhaseDownloading, store.UpdatePhaseVerifying:
		ui.Column().Style(style.Gap(8)).Children(func() {
			prog := -1.0
			if u.Phase == store.UpdatePhaseVerifying {
				prog = 1.0
			} else if u.TotalBytes > 0 && u.Percent > 0 {
				prog = u.Percent / 100.0
				if prog > 1.0 {
					prog = 1.0
				}
			}
			ui.ProgressBar(prog).Style(style.Width(style.Percent(100)))
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				if u.Phase == store.UpdatePhaseVerifying {
					// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("正在进行安装包安全校验…").Style(style.FontSize(12.5), style.TextColor(p.TextSecondary), style.Grow(1))
				} else if u.TotalBytes > 0 {
					// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("正在下载 %s（%s / %s · %.0f%%）",
						u.LatestVersion, formatFileSizeMB(u.DownloadedBytes), formatFileSizeMB(u.TotalBytes), u.Percent).
						Style(style.FontSize(12.5), style.FontFeatures("tnum"), style.TextColor(p.TextSecondary), style.Grow(1))
				} else {
					// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("正在下载 %s（已下载 %s）", u.LatestVersion, formatFileSizeMB(u.DownloadedBytes)).
						Style(style.FontSize(12.5), style.FontFeatures("tnum"), style.TextColor(p.TextSecondary), style.Grow(1))
				}
				if u.Phase == store.UpdatePhaseDownloading {
					ui.Button("取消").Style(style.Height(28)).OnClick(func() {
						st.CancelUpdateDownload()
					})
				}
			})
		})

	case store.UpdatePhaseInstalling:
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("正在安装更新，请稍候…").Style(style.FontSize(12.5), style.TextColor(p.TextSecondary))
		})
	case store.UpdatePhaseReady:
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Gap(2), style.Grow(1)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("新版本 "+u.LatestVersion+" 已下载并校验完成").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(p.Talking))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("重启后自动完成切换并清理旧文件").Style(style.FontSize(12), style.TextColor(p.TextMuted))
			})
			ui.PrimaryButton("立即重启并更新").Style(style.Height(32)).OnClick(func() {
				st.ApplyUpdateAndRestart()
			})
		})

	case store.UpdatePhaseError:
		ui.Column().Style(style.Gap(8)).Children(func() {
			msg := u.ErrorMessage
			if msg == "" {
				msg = "检查更新失败，请稍后重试"
			}
			// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(p.Danger))
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Button("重试检查").Style(style.Height(30)).OnClick(func() {
					st.CheckForUpdate()
				})
				ui.Button("前往下载页").Style(style.Height(30)).OnClick(func() {
					st.OpenUpdateReleasePage()
				})
			})
		})
	}
}

func formatFileSizeMB(bytes int64) string {
	if bytes <= 0 {
		return "0 MB"
	}
	mb := float64(bytes) / (1024.0 * 1024.0)
	if mb < 0.1 {
		return fmt.Sprintf("%.0f KB", float64(bytes)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

func prefSwitchRow(p *theme.Palette, title, subtitle string, val *bool, onChanged func()) {
	ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(p.Text))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(subtitle).Style(style.FontSize(12), style.TextColor(p.TextMuted))
		})
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Switch(val).Label(title).Changed() && onChanged != nil {
			onChanged()
		}
	})
}

func hotkeyRow(st *store.AppStore, p *theme.Palette, kind, label, current string, allowMouseSide bool) {
	recording := st.RecordingHotkey == kind
	ui.Row().Key("hk-"+kind).Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(13), style.TextColor(p.TextSecondary), style.Grow(1))
		if allowMouseSide {
			ui.Button("CapsLock").Style(style.Height(28)).Tooltip("设为大小写切换键").OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "CapsLock")
			})
			ui.Button("侧键4").Style(style.Height(28)).Tooltip("设为鼠标前侧键").OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "Mouse4")
			})
			ui.Button("侧键5").Style(style.Height(28)).Tooltip("设为鼠标后侧键").OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "Mouse5")
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if recording {
			hotkeyRecorder(st, kind, "请按键…").Style(style.MinWidth(116), style.Height(28)).OnClick(func() {
				st.CancelHotkeyRecording()
			})
		} else {
			disp := current
			if disp == "" {
				disp = "点击设置"
			}
			ui.Button(disp).Style(style.MinWidth(116), style.Height(28)).OnClick(func() {
				st.BeginHotkeyRecording(kind)
			})
		}
		if current != "" {
			ui.Button("清除").Style(style.Height(28)).OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "")
			})
		}
	})
}
