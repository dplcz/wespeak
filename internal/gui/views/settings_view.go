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

// SettingsView renders the L2 General Settings page using the same pattern as AudioView:
// always-visible core controls (appearance and quick entry to audio settings) followed by
// collapsible secondary sections with live summaries, status badges, and multi-level details.
func SettingsView(st *store.AppStore) {
	c := ui.Current()
	// Per-view expand/collapse state; all sections start collapsed on entry and reset on re-entry.
	notifyOpen := ui.NewSignal(false)
	chatOpen := ui.NewSignal(false)
	hotkeysOpen := ui.NewSignal(false)
	globalHKOpen := ui.NewSignal(false)
	dataOpen := ui.NewSignal(false)
	logsOpen := ui.NewSignal(false)
	updateOpen := ui.NewSignal(false)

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
	ui.ScrollView().Key("settings-view-root").Style(
		style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0),
		bgColor(st, func(p *theme.Palette) style.Color { return p.Base }),
		style.PaddingY(padY), style.PaddingX(padX), style.Gap(gap),
	).Children(func() {
		ui.Column().Style(style.MaxWidth(820), style.Width(style.Percent(100)), style.Gap(gap)).Children(func() {
			ui.Show(revBool(st, func() bool { return !st.PhoneMode }), func() {
				ui.Column().Style(style.Gap(2)).Children(func() {
					ui.Text("通用设置").Style(style.FontSize(22), style.FontWeight(style.Bold), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
					desc := "自定义外观、托盘行为、消息提醒与常用快捷键"
					if runtime.GOOS == "android" {
						desc = "自定义外观、提示音、消息提醒与版本更新"
					}
					ui.Text(desc).Style(style.FontSize(13), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
				})
			})

			// Top-level 1: Appearance card
			audioTopCard(st, "外观", func() {
				modes := []theme.Mode{theme.ModeSystem, theme.ModeDark, theme.ModeLight}
				modeIndex := func(m theme.Mode) int {
					for i, item := range modes {
						if m == item {
							return i
						}
					}
					return 1
				}
				modeSig := ui.NewSignal(modeIndex(st.Prefs.ThemeMode))
				syncSignal(st, modeSig, func() int { return modeIndex(st.Prefs.ThemeMode) })
				applyMode := func() {
					idx := modeSig.Peek()
					if idx >= 0 && idx < len(modes) {
						st.Prefs.ThemeMode = modes[idx]
						st.SavePrefs()
						if st.OnThemeDirty != nil {
							st.OnThemeDirty(st.Prefs.ThemeMode)
						}
						st.Bump()
					}
				}
				ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
					ui.Column().Style(style.Gap(10)).Children(func() {
						ui.Column().Style(style.Gap(2)).Children(func() {
							ui.Text("界面主题").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
							ui.Text("支持深色、浅色或自动跟随系统深浅色切换").Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
						})
						ui.Segmented(modeSig, "跟随系统", "深色", "浅色").FillEqually().Style(style.Width(style.Percent(100))).OnChange(applyMode)
					})
				}, func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
							ui.Text("界面主题").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
							ui.Text("支持深色、浅色或自动跟随系统深浅色切换").Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
						})
						ui.Segmented(modeSig, "跟随系统", "深色", "浅色").FillEqually().Style(style.Width(276)).OnChange(applyMode)
					})
				})
			})

			// Top-level 2: Audio settings entry card
			audioTopCard(st, "音频设置", func() {
				audioDesc := "配置输入输出设备、语音检测、降噪强度、本地试麦与手机蓝牙音频"
				if runtime.GOOS == "android" {
					audioDesc = "配置开麦方式、智能降噪与本地试麦"
				}
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Text("麦克风、扬声器与降噪").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
						ui.Text(audioDesc).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
					})
					ui.Button(revStr(st, func() string {
						if st.PhoneMode {
							return "进入"
						}
						return "打开音频设置"
					})).Style(style.Height(32)).OnClick(func() {
						st.Navigate(store.PageAudio)
					})
				})
			})

			// Secondary collapsible sections (all collapsed by default on entry)
			acc := ui.AccordionBase()
			acc.Root.Key("settings-accordion").Style(style.Gap(gap), style.Width(style.Percent(100))).Children(func() {
				// Section 1: Window & notifications (or sound & notifications on Android)
				notifyTitle := "窗口与提醒"
				if runtime.GOOS == "android" {
					notifyTitle = "提示音与通知"
				}
				audioCollapsibleCard(acc, st, notifyTitle,
					func() string {
						sum, _, _, _ := windowNotifySummary(st, pal(st))
						return sum
					},
					func() (string, style.Color, style.Color) {
						_, b, col, bg := windowNotifySummary(st, pal(st))
						return b, col, bg
					},
					notifyOpen,
					func() {
						if runtime.GOOS != "android" {
							prefSwitchRow(st, "关闭窗口时最小化到系统托盘", "关闭时保持后台运行，取消勾选则关闭窗口直接断开并退出",
								func() bool { return st.Prefs.MinimizeToTray },
								func(v bool) {
									st.Prefs.MinimizeToTray = v
									st.SavePrefs()
								})
							ui.Divider()
						}
						prefSwitchRow(st, "启用提示音效", "连接、切换频道、成员进出当前频道、消息和戳一戳时播放提示音",
							func() bool { return st.Prefs.EnableSoundEffects },
							func(v bool) {
								st.Prefs.EnableSoundEffects = v
								st.SavePrefs()
							})
						ui.Show(revBool(st, func() bool { return st.Prefs.EnableSoundEffects }), func() {
							volSig := ui.NewSignal(st.Prefs.SoundEffectsVolume)
							syncSignal(st, volSig, func() float64 { return st.Prefs.SoundEffectsVolume })
							ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(2, 0, 2, 0)).Children(func() {
								ui.Text("提示音量").Style(style.FontSize(12.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }), style.Width(56), style.NoShrink(true))
								ui.Slider(volSig, 0, 1.5).Style(style.Grow(1), style.MinWidth(0)).OnChange(func() {
									st.Prefs.SoundEffectsVolume = volSig.Peek()
									st.SavePrefs()
									st.Bump()
								})
								ui.Text(func() string {
									return fmt.Sprintf("%.0f%%", math.Round(volSig.Get()*100))
								}).Style(style.FontSize(12), style.FontWeight(style.Bold), style.FontFeatures("tnum"), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }), style.Width(40), style.NoShrink(true))
								ui.Button("试听").Style(style.Height(26)).OnClick(func() {
									st.PlayCueAlways(sounds.CueConnected)
								})
							})
						})
						ui.Divider()
						prefSwitchRow(st, "被戳一戳时显示系统通知", "处于后台时弹出提醒",
							func() bool { return st.Prefs.NotifyPoke },
							func(v bool) {
								st.Prefs.NotifyPoke = v
								st.SavePrefs()
							})
						ui.Divider()
						prefSwitchRow(st, "收到私聊消息时显示系统通知", "处于后台时弹出提醒",
							func() bool { return st.Prefs.NotifyPrivateMessage },
							func(v bool) {
								st.Prefs.NotifyPrivateMessage = v
								st.SavePrefs()
							})
					},
				)

				// Section 2: Chat settings
				audioCollapsibleCard(acc, st, "聊天",
					func() string {
						sum, _, _, _ := chatSettingsSummary(st, pal(st))
						return sum
					},
					func() (string, style.Color, style.Color) {
						_, b, col, bg := chatSettingsSummary(st, pal(st))
						return b, col, bg
					},
					chatOpen,
					func() {
						limitSig := ui.NewSignal(float64(st.Prefs.ChatHistoryLimit))
						syncSignal(st, limitSig, func() float64 { return float64(st.Prefs.ChatHistoryLimit) })
						desc := "在聊天输入框按上下方向键快速切换最近发送的消息（设为 0 可关闭）"
						applyLimit := func() {
							n := int(math.Round(limitSig.Peek()))
							if n < 0 {
								n = 0
							} else if n > store.MaxChatHistoryLimit {
								n = store.MaxChatHistoryLimit
							}
							st.Prefs.ChatHistoryLimit = n
							st.SavePrefs()
							st.Bump()
						}
						ui.Show(revBool(st, func() bool { return st.PhoneMode }), func() {
							ui.Column().Style(style.Gap(10)).Children(func() {
								ui.Column().Style(style.Gap(2)).Children(func() {
									ui.Text("历史消息切换条数").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
									ui.Text(desc).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
								})
								ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.NumberInput(limitSig, 0, store.MaxChatHistoryLimit, 1).Label("历史消息切换条数").Style(style.Width(120)).OnChange(applyLimit)
									ui.Text("条").Style(style.FontSize(12.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }))
								})
							})
						}, func() {
							ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
								ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
									ui.Text("历史消息切换条数").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
									ui.Text(desc).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
								})
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									ui.NumberInput(limitSig, 0, store.MaxChatHistoryLimit, 1).Label("历史消息切换条数").Style(style.Width(104)).OnChange(applyLimit)
									ui.Text("条").Style(style.FontSize(12.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }))
								})
							})
						})
					},
				)

				// Section 3: Shortcuts (desktop-only, with nested Level-2 group for global toggle keys)
				if runtime.GOOS != "android" {
					audioCollapsibleCard(acc, st, "快捷键",
						func() string {
							sum, _, _, _ := hotkeysSummary(st, pal(st))
							return sum
						},
						func() (string, style.Color, style.Color) {
							_, b, col, bg := hotkeysSummary(st, pal(st))
							return b, col, bg
						},
						hotkeysOpen,
						func() {
							ui.Text(revStr(st, func() string { return holdKeyHint(st, true) })).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
							hotkeyRow(st, "ptt", "按键说话（按住）", func() string { return st.Settings.Hotkeys.PushToTalk }, true)
							ui.Divider()
							hotkeyRow(st, "whisper", "发送悄悄话（按住）", func() string { return st.Settings.Hotkeys.Whisper }, true)

							nestedCollapsibleGroup(st, "全局快捷切换", func() string {
								if st.Revision != nil {
									st.Revision.Get()
								}
								return globalHotkeysSummary(st)
							}, globalHKOpen, func() {
								ui.Text("全局快捷键支持组合键或单键（Enter、\\、F1–F12），Esc 取消。").
									Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
								ui.Text("单键绑定可能与其他应用按键冲突。").
									Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
								hotkeyRow(st, "mute", "切换闭麦（全局）", func() string { return st.Settings.Hotkeys.ToggleInputMute }, false)
								ui.Divider()
								hotkeyRow(st, "deafen", "切换全静音（全局）", func() string { return st.Settings.Hotkeys.ToggleOutputMute }, false)
								ui.Divider()
								hotkeyRow(st, "away", "切换离开状态（全局）", func() string { return st.Prefs.ToggleAwayHotkey }, false)
								ui.Divider()
								hotkeyRow(st, "show", "显示 / 隐藏主窗口（全局）", func() string { return st.Prefs.ShowWindowHotkey }, false)
							})
						},
					)
				}

				// Section 4: Data & reset
				audioCollapsibleCard(acc, st, "数据与重置",
					func() string {
						sum, _, _, _ := dataResetSummary(st, pal(st))
						return sum
					},
					func() (string, style.Color, style.Color) {
						_, b, col, bg := dataResetSummary(st, pal(st))
						return b, col, bg
					},
					dataOpen,
					func() {
						if runtime.GOOS != "android" {
							canManageDir := revBool(st, func() bool { return st.OpenDirDialog != nil || st.OpenFolder != nil })
							ui.Column().Style(style.Gap(6)).Children(func() {
								ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
										ui.Text("本地配置与身份目录").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
										ui.Text(revStr(st, func() string { return st.App.ConfigDir() })).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }), style.SingleLine(true)).Selectable()
									})
									ui.Show(canManageDir, func() {
										ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
											ui.Show(revBool(st, func() bool { return st.OpenDirDialog != nil }), func() {
												ui.Button("更改目录").Style(style.Height(32)).OnClick(func() {
													st.ChangeConfigDirFromDialog()
													st.Bump()
												})
											})
											ui.Show(revBool(st, func() bool { return st.ConfiguredLaunchDir != "" }), func() {
												ui.Button("恢复默认").Style(style.Height(32)).Tooltip("恢复为默认 AppData 目录").OnClick(func() {
													st.ResetConfigDirToDefault()
													st.Bump()
												})
											})
											ui.Show(revBool(st, func() bool { return st.OpenFolder != nil }), func() {
												ui.Button("打开目录").Style(style.Height(32)).OnClick(func() {
													st.OpenFolder(st.App.ConfigDir())
												})
											})
										})
									}, func() {
										ui.Button("复制路径").Style(style.Height(30)).OnClick(func() {
											c.WriteClipboard(st.App.ConfigDir())
											st.PushToast(store.ToastNotice{Title: "已复制配置目录路径", Type: "info"})
										})
									})
								})
								ui.Show(canManageDir, func() {
									ui.Show(revBool(st, func() bool { return st.ConfiguredLaunchDir != "" }), func() {
										ui.Text(revStr(st, func() string {
											return "启动参数：" + store.LaunchArgsForDir(st.ConfiguredLaunchDir)
										})).Style(style.FontSize(11.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted })).Selectable()
									}, func() {
										ui.Text("更改目录后会自动迁移配置，并在后续启动时生效。").
											Style(style.FontSize(11.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
									})
								}, func() {
									ui.Text("配置、书签与身份均保存在应用私有目录中。").
										Style(style.FontSize(11.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
								})
							})
							ui.Divider()
						}
						ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
							ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
								ui.Text("恢复默认设置").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
								resetDesc := "重置音频参数、界面外观与快捷键，不会删除你的身份与书签"
								if runtime.GOOS == "android" {
									resetDesc = "重置音频参数与界面外观，不会删除你的身份与书签"
								}
								ui.Text(resetDesc).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
							})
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
									OnOK: func() {
										st.ResetAllSettings()
										st.Bump()
									},
								}
								st.Bump()
							})
						})
					},
				)

				// Section 5: Diagnostics log (Android)
				ui.Show(revBool(st, func() bool { return st.ExportLogs != nil || st.ClearLogs != nil }), func() {
					audioCollapsibleCard(acc, st, "诊断日志",
						func() string {
							sum, _, _, _ := diagnosticsSummary(st, pal(st))
							return sum
						},
						func() (string, style.Color, style.Color) {
							_, b, col, bg := diagnosticsSummary(st, pal(st))
							return b, col, bg
						},
						logsOpen,
						func() {
							ui.Column().Style(style.Gap(8)).Children(func() {
								ui.Text("自动记录警告、错误与异常崩溃信息，方便导出排查闪退问题。").
									Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
								ui.Show(revBool(st, func() bool {
									return st.LogStatus != nil && st.LogStatus() != ""
								}), func() {
									ui.Text(revStr(st, func() string {
										if st.LogStatus == nil {
											return ""
										}
										return st.LogStatus()
									})).Style(style.FontSize(12.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }))
								})
								ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Show(revBool(st, func() bool { return st.ExportLogs != nil }), func() {
										ui.PrimaryButton("导出日志 (.log)").Style(style.Height(32)).OnClick(func() {
											if st.ExportLogs != nil {
												st.ExportLogs()
											}
										})
									})
									ui.Show(revBool(st, func() bool { return st.ClearLogs != nil }), func() {
										ui.Button("清空日志").Style(style.Height(32)).OnClick(func() {
											if st.ClearLogs != nil {
												st.ClearLogs()
											}
										})
									})
								})
							})
						},
					)
				})

				// Section 6: Experimental desktop channel VLAN card (collapsed by default)
				renderExperimentalVLANCard(acc, st, nil)

				// Section 7: Version & manual update
				mirrorDirty := revBool(st, func() bool {
					return strings.TrimSpace(st.UpdateMirrorInput) != strings.TrimSpace(st.Prefs.UpdateMirrorPrefix)
				})
				audioCollapsibleCard(acc, st, "版本与更新",
					func() string {
						sum, _, _, _ := versionUpdateSummary(st, pal(st), mirrorDirty())
						return sum
					},
					func() (string, style.Color, style.Color) {
						_, b, col, bg := versionUpdateSummary(st, pal(st), mirrorDirty())
						return b, col, bg
					},
					updateOpen,
					func() {
						mirrorSig := ui.NewSignal(st.UpdateMirrorInput)
						syncSignal(st, mirrorSig, func() string { return st.UpdateMirrorInput })
						isMirrorDirty := func() bool {
							if st.Revision != nil {
								st.Revision.Get()
							}
							return strings.TrimSpace(mirrorSig.Get()) != strings.TrimSpace(st.Prefs.UpdateMirrorPrefix)
						}
						busy := revBool(st, func() bool {
							ph := st.Update.Phase
							return ph == store.UpdatePhaseChecking ||
								ph == store.UpdatePhaseDownloading ||
								ph == store.UpdatePhaseVerifying ||
								ph == store.UpdatePhaseInstalling
						})

						ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
							ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
								ui.Text("WeSpeak 版本").Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
								ui.Text(revStr(st, func() string { return "当前版本：" + displayAppVersion(st) })).
									Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
							})
							ui.Button(revStr(st, func() string {
								if st.Update.Phase == store.UpdatePhaseChecking {
									return "正在检查…"
								}
								return "检查更新"
							})).Disabled(busy).Style(style.Height(32)).OnClick(func() {
								st.CheckForUpdate()
								st.Bump()
							})
						})

						ui.Divider()

						ui.Column().Style(style.Gap(6)).Children(func() {
							ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
								ui.Text("下载加速地址（可选）").Style(style.FontSize(13), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }), style.Grow(1), style.MinWidth(0))
								ui.DynamicOn(func() unsavedIndicatorKey {
									if st.Revision != nil {
										st.Revision.Get()
									}
									seq, _, resetGen, _ := st.FormSavedState(store.FormKeyUpdateMirror)
									return unsavedIndicatorKey{formKey: store.FormKeyUpdateMirror, dirty: isMirrorDirty(), savedSeq: seq, resetGen: resetGen}
								}, func(k unsavedIndicatorKey) {
									components.UnsavedStatusPill(st, k.formKey, k.dirty)
								})
							})
							ui.DynamicOn(func() unsavedIndicatorKey {
								if st.Revision != nil {
									st.Revision.Get()
								}
								seq, _, resetGen, _ := st.FormSavedState(store.FormKeyUpdateMirror)
								return unsavedIndicatorKey{formKey: store.FormKeyUpdateMirror, dirty: isMirrorDirty(), savedSeq: seq, resetGen: resetGen}
							}, func(k unsavedIndicatorKey) {
								components.UnsavedAccentBar(st, k.formKey, k.dirty)
							})
							ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
								ui.Box().Style(style.Grow(1), style.MinWidth(180)).Children(func() {
									ui.TextInput(mirrorSig).
										Placeholder("留空则自动使用系统代理或直接连接").
										OnChange(func() {
											st.UpdateMirrorInput = mirrorSig.Peek()
											st.Bump()
										}).
										Style(style.Width(style.Percent(100)))
								})
								ui.Button("保存").Disabled(busy).Style(style.Height(32)).OnClick(func() {
									st.UpdateMirrorInput = mirrorSig.Peek()
									if st.SaveUpdateMirrorPrefix(st.UpdateMirrorInput) {
										st.MarkFormSaved(store.FormKeyUpdateMirror)
									}
									st.Bump()
								})
								ui.Show(func() bool {
									if st.Revision != nil {
										st.Revision.Get()
									}
									return strings.TrimSpace(mirrorSig.Get()) != "" || st.Prefs.UpdateMirrorPrefix != ""
								}, func() {
									ui.Button("清空").Disabled(busy).Style(style.Height(32)).OnClick(func() {
										st.ClearUpdateMirrorPrefix()
										st.MarkFormSaved(store.FormKeyUpdateMirror)
										st.Bump()
									})
								})
							})
							ui.Text("网络访问受限时可填写镜像加速前缀；未填写时将自动识别系统代理。").
								Style(style.FontSize(11.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
						})

						renderUpdateStatusSection(st)
					},
				)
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

func renderUpdateStatusSection(st *store.AppStore) {
	ui.DynamicOn(func() string {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.Update.Phase
	}, func(phase string) {
		if phase == store.UpdatePhaseIdle {
			return
		}

		ui.Divider()

		switch phase {
		case store.UpdatePhaseChecking:
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				ui.Text("正在连接更新源并校验版本信息…").Style(style.FontSize(12.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }))
			})

		case store.UpdatePhaseUpToDate:
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(revStr(st, func() string {
					return "当前已是最新版本（" + st.Update.LatestVersion + "）"
				})).Style(style.FontSize(12.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Talking }))
			})

		case store.UpdatePhaseAvailable:
			ui.Column().Style(style.Gap(8)).Children(func() {
				ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(revStr(st, func() string { return "发现新版本 " + st.Update.LatestVersion })).
						Style(style.FontSize(13.5), style.FontWeight(style.Bold), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
					ui.Show(revBool(st, func() bool { return st.Update.AssetSize > 0 }), func() {
						ui.Text(revStr(st, func() string { return formatFileSizeMB(st.Update.AssetSize) })).Style(
							style.FontSize(11.5),
							fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }),
							style.Padding(2, 8), style.Radius(999),
							bgColor(st, func(p *theme.Palette) style.Color { return p.Elevated }),
						)
					})
					ui.Show(revBool(st, func() bool { return st.Update.UsedMirror }), func() {
						ui.Text("已通过加速源获取").Style(
							style.FontSize(11),
							fgColor(st, func(p *theme.Palette) style.Color { return p.Accent }),
							style.Padding(2, 8), style.Radius(999),
							bgColor(st, func(p *theme.Palette) style.Color { return p.AccentSoft }),
						)
					})
				})
				ui.Show(revBool(st, func() bool { return strings.TrimSpace(st.Update.Notes) != "" }), func() {
					ui.Text(revStr(st, func() string { return strings.TrimSpace(st.Update.Notes) })).Style(
						style.FontSize(12),
						fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }),
						style.Padding(10, 12), style.Radius(8),
						bgColor(st, func(p *theme.Palette) style.Color { return p.Elevated }),
						style.BorderWidth(1), bdColor(st, func(p *theme.Palette) style.Color { return p.BorderSubtle }),
					)
				})
				ui.Show(revBool(st, func() bool { return !st.Update.CanSelfUpdate }), func() {
					hint := "当前平台或安装目录不支持应用内更新，请前往发布页手动下载。"
					if runtime.GOOS == "android" {
						hint = "请核对发布页的签名说明。卸载旧版前请备份身份和配置。"
					}
					ui.Text(hint).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Show(revBool(st, func() bool { return st.Update.CanSelfUpdate }), func() {
						ui.PrimaryButton("下载并更新").Style(style.Height(32)).OnClick(func() {
							st.StartDownloadUpdate()
							st.Bump()
						})
					})
					ui.Button("前往下载页").Style(style.Height(32)).OnClick(func() {
						st.OpenUpdateReleasePage()
					})
				})
			})

		case store.UpdatePhaseDownloading, store.UpdatePhaseVerifying:
			ui.Column().Style(style.Gap(8)).Children(func() {
				ui.ProgressBar(func() float64 {
					if st.Revision != nil {
						st.Revision.Get()
					}
					u := st.Update
					if u.Phase == store.UpdatePhaseVerifying {
						return 1.0
					}
					if u.TotalBytes > 0 && u.Percent > 0 {
						return min(u.Percent/100.0, 1.0)
					}
					return -1.0
				}).Style(style.Width(style.Percent(100)))
				ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Spinner()
					ui.Text(revStr(st, func() string {
						u := st.Update
						if u.Phase == store.UpdatePhaseVerifying {
							return "正在进行安装包安全校验…"
						}
						if u.TotalBytes > 0 {
							return fmt.Sprintf("正在下载 %s（%s / %s · %.0f%%）",
								u.LatestVersion, formatFileSizeMB(u.DownloadedBytes), formatFileSizeMB(u.TotalBytes), u.Percent)
						}
						return fmt.Sprintf("正在下载 %s（已下载 %s）", u.LatestVersion, formatFileSizeMB(u.DownloadedBytes))
					})).Style(
						style.FontSize(12.5), style.FontFeatures("tnum"),
						fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }),
						style.Grow(1),
					)
					ui.Show(revBool(st, func() bool { return st.Update.Phase == store.UpdatePhaseDownloading }), func() {
						ui.Button("取消").Style(style.Height(28)).OnClick(func() {
							st.CancelUpdateDownload()
							st.Bump()
						})
					})
				})
			})

		case store.UpdatePhaseInstalling:
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				ui.Text("正在安装更新，请稍候…").Style(style.FontSize(12.5), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }))
			})

		case store.UpdatePhaseReady:
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Gap(2), style.Grow(1)).Children(func() {
					ui.Text(revStr(st, func() string {
						return "新版本 " + st.Update.LatestVersion + " 已下载并校验完成"
					})).Style(style.FontSize(13), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Talking }))
					ui.Text("重启后自动完成切换并清理旧文件").Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
				})
				ui.PrimaryButton("立即重启并更新").Style(style.Height(32)).OnClick(func() {
					st.ApplyUpdateAndRestart()
				})
			})

		case store.UpdatePhaseError:
			ui.Column().Style(style.Gap(8)).Children(func() {
				ui.Text(revStr(st, func() string {
					if st.Update.ErrorMessage == "" {
						return "检查更新失败，请稍后重试"
					}
					return st.Update.ErrorMessage
				})).Style(style.FontSize(12.5), fgColor(st, func(p *theme.Palette) style.Color { return p.Danger }))
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Button("重试检查").Style(style.Height(30)).OnClick(func() {
						st.CheckForUpdate()
						st.Bump()
					})
					ui.Button("前往下载页").Style(style.Height(30)).OnClick(func() {
						st.OpenUpdateReleasePage()
					})
				})
			})
		}
	})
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

func prefSwitchRow(st *store.AppStore, title, subtitle string, read func() bool, write func(bool)) {
	sig := ui.NewSignal(read())
	syncSignal(st, sig, read)
	ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(500), fgColor(st, func(p *theme.Palette) style.Color { return p.Text }))
			ui.Text(subtitle).Style(style.FontSize(12), fgColor(st, func(p *theme.Palette) style.Color { return p.TextMuted }))
		})
		ui.Switch(sig, "").Label(title).OnChange(func() {
			if write != nil {
				write(sig.Peek())
				st.Bump()
			}
		})
	})
}

func hotkeyRow(st *store.AppStore, kind, label string, readCurrent func() string, allowMouseSide bool) {
	ui.Row().Key("hk-"+kind).Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(13), fgColor(st, func(p *theme.Palette) style.Color { return p.TextSecondary }), style.Grow(1))
		if allowMouseSide {
			ui.Button("CapsLock").Style(style.Height(28)).Tooltip("设为大小写切换键").OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "CapsLock")
				st.Bump()
			})
			ui.Button("侧键4").Style(style.Height(28)).Tooltip("设为鼠标前侧键").OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "Mouse4")
				st.Bump()
			})
			ui.Button("侧键5").Style(style.Height(28)).Tooltip("设为鼠标后侧键").OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "Mouse5")
				st.Bump()
			})
		}
		ui.Show(revBool(st, func() bool { return st.RecordingHotkey == kind }), func() {
			hotkeyRecorder(st, kind, "请按键…").Style(style.MinWidth(116), style.Height(28)).OnClick(func() {
				st.CancelHotkeyRecording()
				st.Bump()
			})
		}, func() {
			ui.Button(revStr(st, func() string {
				if cur := readCurrent(); cur != "" {
					return cur
				}
				return "点击设置"
			})).Style(style.MinWidth(116), style.Height(28)).OnClick(func() {
				st.BeginHotkeyRecording(kind)
				st.Bump()
			})
		})
		ui.Show(revBool(st, func() bool { return readCurrent() != "" }), func() {
			ui.Button("清除").Style(style.Height(28)).OnClick(func() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "")
				st.Bump()
			})
		})
	})
}
