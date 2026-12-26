package views

import (
	"fmt"
	"math"
	"runtime"
	"strings"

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
func SettingsView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	padY, padX, gap := float32(16), float32(24), float32(12)
	if st.PhoneMode {
		padY, padX, gap = 14, 14, 12
	}

	// Key root scroll and accordion containers so element-local state never collides
	// with positional widget IDs on other pages when navigating via AppView.
	ui.Scroll(c.Key("settings-view-root")).Fill().MinHeight(0).Background(p.Base).Padding(padY, padX).Gap(gap).Children(func() {
		ui.Column(c).MaxWidth(820).WidthPercent(100).Gap(gap).Children(func() {
			if !st.PhoneMode {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "通用设置").FontSize(22).Bold().TextColor(p.Text)
					desc := "自定义外观、托盘行为、消息提醒与常用快捷键"
					if runtime.GOOS == "android" {
						desc = "自定义外观、提示音、消息提醒与版本更新"
					}
					ui.Text(c, desc).FontSize(13).TextColor(p.TextMuted)
				})
			}

			// Top-level 1: Appearance card
			audioTopCard(c, p, "外观", func() {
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
				if st.PhoneMode {
					ui.Column(c).Gap(10).Children(func() {
						ui.Column(c).Gap(2).Children(func() {
							ui.Text(c, "界面主题").FontSize(13.5).FontWeight(500).TextColor(p.Text)
							ui.Text(c, "支持深色、浅色或自动跟随系统深浅色切换").FontSize(12).TextColor(p.TextMuted)
						})
						if ui.Segmented(c, &idx, "跟随系统", "深色", "浅色").FillEqually().WidthPercent(100).Changed() {
							applyMode(idx)
						}
					})
				} else {
					ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, "界面主题").FontSize(13.5).FontWeight(500).TextColor(p.Text)
							ui.Text(c, "支持深色、浅色或自动跟随系统深浅色切换").FontSize(12).TextColor(p.TextMuted)
						})
						if ui.Segmented(c, &idx, "跟随系统", "深色", "浅色").FillEqually().Width(276).Changed() {
							applyMode(idx)
						}
					})
				}
			})

			// Top-level 2: Audio settings entry card
			audioTopCard(c, p, "音频设置", func() {
				audioDesc := "配置输入输出设备、语音检测、降噪强度、本地试麦与手机蓝牙音频"
				if runtime.GOOS == "android" {
					audioDesc = "配置开麦方式、智能降噪与本地试麦"
				}
				audioBtnLabel := "打开音频设置"
				if st.PhoneMode {
					audioBtnLabel = "进入"
				}
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, "麦克风、扬声器与降噪").FontSize(13.5).FontWeight(500).TextColor(p.Text)
						ui.Text(c, audioDesc).FontSize(12).TextColor(p.TextMuted)
					})
					if ui.Button(c, audioBtnLabel).Height(32).Clicked() {
						st.Navigate(store.PageAudio)
					}
				})
			})

			// Secondary collapsible sections (all collapsed by default on entry)
			acc := ui.AccordionBase(c.Key("settings-accordion"))
			sec := ui.Local(acc.Root, "settings-sections", func() settingsAccordionState { return settingsAccordionState{} })
			acc.Root.Gap(gap).WidthPercent(100).Children(func() {
				// Section 1: Window & notifications (or sound & notifications on Android)
				notifyTitle := "窗口与提醒"
				if runtime.GOOS == "android" {
					notifyTitle = "提示音与通知"
				}
				nSummary, nBadge, nBadgeCol, nBadgeBG := windowNotifySummary(st, p)
				audioCollapsibleCard(c, acc, p, st.PhoneMode, notifyTitle, nSummary, nBadge, nBadgeCol, nBadgeBG, &sec.NotifyOpen, func() {
					if runtime.GOOS != "android" {
						prefSwitchRow(c, p, "关闭窗口时最小化到系统托盘", "关闭时保持后台运行，取消勾选则关闭窗口直接断开并退出", &st.Prefs.MinimizeToTray, func() {
							st.SavePrefs()
						})
						ui.Divider(c)
					}
					prefSwitchRow(c, p, "启用提示音效", "连接、切换频道、成员进出当前频道、消息和戳一戳时播放提示音", &st.Prefs.EnableSoundEffects, func() {
						st.SavePrefs()
					})
					if st.Prefs.EnableSoundEffects {
						vol := st.Prefs.SoundEffectsVolume
						ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(2, 0, 2, 0).Children(func() {
							ui.Text(c, "提示音量").FontSize(12.5).TextColor(p.TextSecondary).Width(56).Shrink(0)
							if ui.Slider(c, &vol, 0, 1.5).Grow(1).MinWidth(0).Changed() {
								st.Prefs.SoundEffectsVolume = vol
								st.SavePrefs()
							}
							ui.Textf(c, "%.0f%%", math.Round(vol*100)).FontSize(12).Bold().FontFeatures("tnum").
								TextColor(p.Text).Width(40).Shrink(0)
							if ui.Button(c, "试听").Height(26).Clicked() {
								st.PlayCueAlways(sounds.CueConnected)
							}
						})
					}
					ui.Divider(c)
					prefSwitchRow(c, p, "被戳一戳时显示系统通知", "处于后台时弹出提醒", &st.Prefs.NotifyPoke, func() {
						st.SavePrefs()
					})
					ui.Divider(c)
					prefSwitchRow(c, p, "收到私聊消息时显示系统通知", "处于后台时弹出提醒", &st.Prefs.NotifyPrivateMessage, func() {
						st.SavePrefs()
					})
				})

				// Section 2: Chat settings
				cSummary, cBadge, cBadgeCol, cBadgeBG := chatSettingsSummary(st, p)
				audioCollapsibleCard(c, acc, p, st.PhoneMode, "聊天", cSummary, cBadge, cBadgeCol, cBadgeBG, &sec.ChatOpen, func() {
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
					if st.PhoneMode {
						ui.Column(c).Gap(10).Children(func() {
							ui.Column(c).Gap(2).Children(func() {
								ui.Text(c, "历史消息切换条数").FontSize(13.5).FontWeight(500).TextColor(p.Text)
								ui.Text(c, desc).FontSize(12).TextColor(p.TextMuted)
							})
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								if ui.NumberInput(c, &limitVal, 0, store.MaxChatHistoryLimit, 1).Label("历史消息切换条数").Width(120).Changed() {
									applyLimit(limitVal)
								}
								ui.Text(c, "条").FontSize(12.5).TextColor(p.TextSecondary)
							})
						})
					} else {
						ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
							ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
								ui.Text(c, "历史消息切换条数").FontSize(13.5).FontWeight(500).TextColor(p.Text)
								ui.Text(c, desc).FontSize(12).TextColor(p.TextMuted)
							})
							ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
								if ui.NumberInput(c, &limitVal, 0, store.MaxChatHistoryLimit, 1).Label("历史消息切换条数").Width(104).Changed() {
									applyLimit(limitVal)
								}
								ui.Text(c, "条").FontSize(12.5).TextColor(p.TextSecondary)
							})
						})
					}
				})

				// Section 3: Shortcuts (desktop-only, with nested Level-2 group for global toggle keys)
				if runtime.GOOS != "android" {
					hkSummary, hkBadge, hkBadgeCol, hkBadgeBG := hotkeysSummary(st, p)
					audioCollapsibleCard(c, acc, p, st.PhoneMode, "快捷键", hkSummary, hkBadge, hkBadgeCol, hkBadgeBG, &sec.HotkeysOpen, func() {
						ui.Text(c, holdKeyHint(st, true)).FontSize(12).TextColor(p.TextMuted)
						hotkeyRow(c, st, p, "ptt", "按键说话（按住）", st.Settings.Hotkeys.PushToTalk, true)
						ui.Divider(c)
						hotkeyRow(c, st, p, "whisper", "发送悄悄话（按住）", st.Settings.Hotkeys.Whisper, true)

						nestedCollapsibleGroup(c, p, st.PhoneMode, "全局快捷切换", globalHotkeysSummary(st), &sec.GlobalHKOpen, func() {
							ui.Text(c, "全局快捷键支持组合键或单键（Enter、\\、F1–F12），Esc 取消。").
								FontSize(12).TextColor(p.TextMuted)
							ui.Text(c, "单键绑定可能与其他应用按键冲突。").
								FontSize(12).TextColor(p.TextMuted)
							hotkeyRow(c, st, p, "mute", "切换闭麦（全局）", st.Settings.Hotkeys.ToggleInputMute, false)
							ui.Divider(c)
							hotkeyRow(c, st, p, "deafen", "切换全静音（全局）", st.Settings.Hotkeys.ToggleOutputMute, false)
							ui.Divider(c)
							hotkeyRow(c, st, p, "away", "切换离开状态（全局）", st.Prefs.ToggleAwayHotkey, false)
							ui.Divider(c)
							hotkeyRow(c, st, p, "show", "显示 / 隐藏主窗口（全局）", st.Prefs.ShowWindowHotkey, false)
						})
					})
				}

				// Section 4: Data & reset
				dSummary, dBadge, dBadgeCol, dBadgeBG := dataResetSummary(st, p)
				audioCollapsibleCard(c, acc, p, st.PhoneMode, "数据与重置", dSummary, dBadge, dBadgeCol, dBadgeBG, &sec.DataOpen, func() {
					if runtime.GOOS != "android" {
						canManageDir := st.OpenDirDialog != nil || st.OpenFolder != nil
						ui.Column(c).Gap(6).Children(func() {
							ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
									ui.Text(c, "本地配置与身份目录").FontSize(13.5).FontWeight(500).TextColor(p.Text)
									ui.Text(c, st.App.ConfigDir()).FontSize(12).TextColor(p.TextMuted).SingleLine().Selectable()
								})
								if canManageDir {
									ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
										if st.OpenDirDialog != nil {
											if ui.Button(c, "更改目录").Height(32).Clicked() {
												st.ChangeConfigDirFromDialog()
											}
										}
										if st.ConfiguredLaunchDir != "" {
											if ui.Button(c, "恢复默认").Height(32).Tooltip("恢复为默认 AppData 目录").Clicked() {
												st.ResetConfigDirToDefault()
											}
										}
										if st.OpenFolder != nil {
											if ui.Button(c, "打开目录").Height(32).Clicked() {
												st.OpenFolder(st.App.ConfigDir())
											}
										}
									})
								} else {
									if ui.Button(c, "复制路径").Height(30).Clicked() {
										c.WriteClipboard(st.App.ConfigDir())
										st.PushToast(store.ToastNotice{Title: "已复制配置目录路径", Type: "info"})
									}
								}
							})
							if canManageDir {
								if st.ConfiguredLaunchDir != "" {
									ui.Text(c, "启动参数："+store.LaunchArgsForDir(st.ConfiguredLaunchDir)).
										FontSize(11.5).TextColor(p.TextMuted).Selectable()
								} else {
									ui.Text(c, "更改目录后会自动迁移配置，并在后续启动时生效。").
										FontSize(11.5).TextColor(p.TextMuted)
								}
							} else {
								ui.Text(c, "配置、书签与身份均保存在应用私有目录中。").
									FontSize(11.5).TextColor(p.TextMuted)
							}
						})
						ui.Divider(c)
					}
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, "恢复默认设置").FontSize(13.5).FontWeight(500).TextColor(p.Text)
							resetDesc := "重置音频参数、界面外观与快捷键，不会删除你的身份与书签"
							if runtime.GOOS == "android" {
								resetDesc = "重置音频参数与界面外观，不会删除你的身份与书签"
							}
							ui.Text(c, resetDesc).FontSize(12).TextColor(p.TextMuted)
						})
						if ui.Button(c, "恢复默认").Height(32).Clicked() {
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
						}
					})
				})

				// Section 5: Diagnostics log (Android)
				if st.ExportLogs != nil || st.ClearLogs != nil {
					lSummary, lBadge, lBadgeCol, lBadgeBG := diagnosticsSummary(st, p)
					audioCollapsibleCard(c, acc, p, st.PhoneMode, "诊断日志", lSummary, lBadge, lBadgeCol, lBadgeBG, &sec.LogsOpen, func() {
						ui.Column(c).Gap(8).Children(func() {
							ui.Text(c, "自动记录警告、错误与异常崩溃信息，方便导出排查闪退问题。").
								FontSize(12).TextColor(p.TextMuted)
							if st.LogStatus != nil {
								if summary := st.LogStatus(); summary != "" {
									ui.Text(c, summary).FontSize(12.5).FontWeight(500).TextColor(p.TextSecondary)
								}
							}
							ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
								if st.ExportLogs != nil {
									if ui.PrimaryButton(c, "导出日志 (.log)").Height(32).Clicked() {
										st.ExportLogs()
									}
								}
								if st.ClearLogs != nil {
									if ui.Button(c, "清空日志").Height(32).Clicked() {
										st.ClearLogs()
									}
								}
							})
						})
					})
				}

				// Section 6: Experimental desktop channel VLAN card (collapsed by default)
				renderExperimentalVLANCard(c, acc, st, p)

				// Section 7: Version & manual update
				mirrorDirty := strings.TrimSpace(st.UpdateMirrorInput) != strings.TrimSpace(st.Prefs.UpdateMirrorPrefix)
				uSummary, uBadge, uBadgeCol, uBadgeBG := versionUpdateSummary(st, p, mirrorDirty)
				audioCollapsibleCard(c, acc, p, st.PhoneMode, "版本与更新", uSummary, uBadge, uBadgeCol, uBadgeBG, &sec.UpdateOpen, func() {
					curVer := displayAppVersion(st)
					busy := st.Update.Phase == store.UpdatePhaseChecking ||
						st.Update.Phase == store.UpdatePhaseDownloading ||
						st.Update.Phase == store.UpdatePhaseVerifying || st.Update.Phase == store.UpdatePhaseInstalling

					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, "WeSpeak 版本").FontSize(13.5).FontWeight(500).TextColor(p.Text)
							ui.Text(c, "当前版本："+curVer).FontSize(12).TextColor(p.TextMuted)
						})
						checkLabel := "检查更新"
						if st.Update.Phase == store.UpdatePhaseChecking {
							checkLabel = "正在检查…"
						}
						if ui.Button(c, checkLabel).Disabled(busy).Height(32).Clicked() {
							st.CheckForUpdate()
						}
					})

					ui.Divider(c)

					ui.Column(c).Gap(6).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "下载加速地址（可选）").FontSize(13).FontWeight(500).TextColor(p.Text).Grow(1).MinWidth(0)
							components.UnsavedStatusPill(c, st, store.FormKeyUpdateMirror, mirrorDirty)
						})
						components.UnsavedAccentBar(c, st, store.FormKeyUpdateMirror, mirrorDirty)
						ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Grow(1).MinWidth(180).Children(func() {
								ui.TextInput(c, &st.UpdateMirrorInput).
									Placeholder("留空则自动使用系统代理或直接连接").
									WidthPercent(100)
							})
							if ui.Button(c, "保存").Disabled(busy).Height(32).Clicked() {
								if st.SaveUpdateMirrorPrefix(st.UpdateMirrorInput) {
									st.MarkFormSaved(store.FormKeyUpdateMirror)
								}
							}
							if strings.TrimSpace(st.UpdateMirrorInput) != "" || st.Prefs.UpdateMirrorPrefix != "" {
								if ui.Button(c, "清空").Disabled(busy).Height(32).Clicked() {
									st.ClearUpdateMirrorPrefix()
									st.MarkFormSaved(store.FormKeyUpdateMirror)
								}
							}
						})
						ui.Text(c, "网络访问受限时可填写镜像加速前缀；未填写时将自动识别系统代理。").
							FontSize(11.5).TextColor(p.TextMuted)
					})

					renderUpdateStatusSection(c, st, p)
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

func windowNotifySummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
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

func chatSettingsSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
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

func hotkeysSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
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

func dataResetSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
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

func diagnosticsSummary(st *store.AppStore, p *theme.Palette) (summary, badge string, badgeCol, badgeBG ui.Color) {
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

func versionUpdateSummary(st *store.AppStore, p *theme.Palette, mirrorDirty bool) (summary, badge string, badgeCol, badgeBG ui.Color) {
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

func renderUpdateStatusSection(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	u := st.Update
	if u.Phase == store.UpdatePhaseIdle {
		return
	}

	ui.Divider(c)

	switch u.Phase {
	case store.UpdatePhaseChecking:
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, "正在连接更新源并校验版本信息…").FontSize(12.5).TextColor(p.TextSecondary)
		})

	case store.UpdatePhaseUpToDate:
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "当前已是最新版本（"+u.LatestVersion+"）").FontSize(12.5).FontWeight(500).TextColor(p.Talking)
		})

	case store.UpdatePhaseAvailable:
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "发现新版本 "+u.LatestVersion).FontSize(13.5).Bold().TextColor(p.Text)
				if u.AssetSize > 0 {
					ui.Text(c, formatFileSizeMB(u.AssetSize)).FontSize(11.5).TextColor(p.TextMuted).
						Padding(2, 8).Radius(999).Background(p.Elevated)
				}
				if u.UsedMirror {
					ui.Text(c, "已通过加速源获取").FontSize(11).TextColor(p.Accent).
						Padding(2, 8).Radius(999).Background(p.AccentSoft)
				}
			})
			if strings.TrimSpace(u.Notes) != "" {
				ui.Text(c, strings.TrimSpace(u.Notes)).FontSize(12).TextColor(p.TextSecondary).
					Padding(10, 12).Radius(8).Background(p.Elevated).Border(1, p.BorderSubtle)
			}
			if !u.CanSelfUpdate {
				hint := "当前平台或安装目录不支持应用内更新，请前往发布页手动下载。"
				if runtime.GOOS == "android" {
					hint = "请核对发布页的签名说明。卸载旧版前请备份身份和配置。"
				}
				ui.Text(c, hint).FontSize(12).TextColor(p.TextMuted)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if u.CanSelfUpdate {
					if ui.PrimaryButton(c, "下载并更新").Height(32).Clicked() {
						st.StartDownloadUpdate()
					}
				}
				if ui.Button(c, "前往下载页").Height(32).Clicked() {
					st.OpenUpdateReleasePage()
				}
			})
		})

	case store.UpdatePhaseDownloading, store.UpdatePhaseVerifying:
		ui.Column(c).Gap(8).Children(func() {
			prog := -1.0
			if u.Phase == store.UpdatePhaseVerifying {
				prog = 1.0
			} else if u.TotalBytes > 0 && u.Percent > 0 {
				prog = u.Percent / 100.0
				if prog > 1.0 {
					prog = 1.0
				}
			}
			ui.Progress(c, prog).WidthPercent(100)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				if u.Phase == store.UpdatePhaseVerifying {
					ui.Text(c, "正在进行安装包安全校验…").FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
				} else if u.TotalBytes > 0 {
					ui.Textf(c, "正在下载 %s（%s / %s · %.0f%%）",
						u.LatestVersion, formatFileSizeMB(u.DownloadedBytes), formatFileSizeMB(u.TotalBytes), u.Percent).
						FontSize(12.5).FontFeatures("tnum").TextColor(p.TextSecondary).Grow(1)
				} else {
					ui.Textf(c, "正在下载 %s（已下载 %s）", u.LatestVersion, formatFileSizeMB(u.DownloadedBytes)).
						FontSize(12.5).FontFeatures("tnum").TextColor(p.TextSecondary).Grow(1)
				}
				if u.Phase == store.UpdatePhaseDownloading {
					if ui.Button(c, "取消").Height(28).Clicked() {
						st.CancelUpdateDownload()
					}
				}
			})
		})

	case store.UpdatePhaseInstalling:
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, "正在安装更新，请稍候…").FontSize(12.5).TextColor(p.TextSecondary)
		})
	case store.UpdatePhaseReady:
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, "新版本 "+u.LatestVersion+" 已下载并校验完成").FontSize(13).FontWeight(500).TextColor(p.Talking)
				ui.Text(c, "重启后自动完成切换并清理旧文件").FontSize(12).TextColor(p.TextMuted)
			})
			if ui.PrimaryButton(c, "立即重启并更新").Height(32).Clicked() {
				st.ApplyUpdateAndRestart()
			}
		})

	case store.UpdatePhaseError:
		ui.Column(c).Gap(8).Children(func() {
			msg := u.ErrorMessage
			if msg == "" {
				msg = "检查更新失败，请稍后重试"
			}
			ui.Text(c, msg).FontSize(12.5).TextColor(p.Danger)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Button(c, "重试检查").Height(30).Clicked() {
					st.CheckForUpdate()
				}
				if ui.Button(c, "前往下载页").Height(30).Clicked() {
					st.OpenUpdateReleasePage()
				}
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

func prefSwitchRow(c *ui.Context, p *theme.Palette, title, subtitle string, val *bool, onChanged func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.Text)
			ui.Text(c, subtitle).FontSize(12).TextColor(p.TextMuted)
		})
		if ui.Switch(c, val).Label(title).Changed() && onChanged != nil {
			onChanged()
		}
	})
}

func hotkeyRow(c *ui.Context, st *store.AppStore, p *theme.Palette, kind, label, current string, allowMouseSide bool) {
	recording := st.RecordingHotkey == kind
	ui.Row(c.Key("hk-" + kind)).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(p.TextSecondary).Grow(1)
		if allowMouseSide {
			if ui.Button(c, "CapsLock").Height(28).Tooltip("设为大小写切换键").Clicked() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "CapsLock")
			}
			if ui.Button(c, "侧键4").Height(28).Tooltip("设为鼠标前侧键").Clicked() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "Mouse4")
			}
			if ui.Button(c, "侧键5").Height(28).Tooltip("设为鼠标后侧键").Clicked() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "Mouse5")
			}
		}
		if recording {
			if hotkeyRecorder(c, st, kind, "请按键…").MinWidth(116).Height(28).Clicked() {
				st.CancelHotkeyRecording()
			}
		} else {
			disp := current
			if disp == "" {
				disp = "点击设置"
			}
			if ui.Button(c, disp).MinWidth(116).Height(28).Clicked() {
				st.BeginHotkeyRecording(kind)
			}
		}
		if current != "" {
			if ui.Button(c, "清除").Height(28).Clicked() {
				st.CancelHotkeyRecording()
				st.SetHotkey(kind, "")
			}
		}
	})
}
