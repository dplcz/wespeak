package views

import (
	"math"

	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/sounds"
	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/cmd/ts3gui/internal/theme"
)

// SettingsView renders the L2 General Settings page: appearance, tray behavior,
// desktop notifications, unified keyboard/mouse shortcuts, data folder, and reset.
func SettingsView(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()

	ui.Scroll(c).Fill().Background(p.Base).Padding(22, 28).Gap(16).Children(func() {
		ui.Column(c).MaxWidth(820).Gap(16).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "通用设置").FontSize(22).Bold().TextColor(p.Text)
				ui.Text(c, "自定义外观、托盘行为、消息提醒与常用快捷键").FontSize(13).TextColor(p.TextMuted)
			})

			// Appearance card
			settingsCard(c, p, "外观", func() {
				modes := []theme.Mode{theme.ModeSystem, theme.ModeDark, theme.ModeLight}
				idx := 1
				for i, m := range modes {
					if st.Prefs.ThemeMode == m {
						idx = i
					}
				}
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "界面主题").FontSize(13.5).FontWeight(500).TextColor(p.Text)
						ui.Text(c, "支持深色、浅色或自动跟随系统深浅色切换").FontSize(12).TextColor(p.TextMuted)
					})
					if ui.Segmented(c, &idx, "跟随系统", "深色", "浅色").FillEqually().Width(276).Changed() {
						st.Prefs.ThemeMode = modes[idx]
						st.SavePrefs()
						if st.OnThemeDirty != nil {
							st.OnThemeDirty(st.Prefs.ThemeMode)
						}
					}
				})
			})

			// Window & notifications card
			settingsCard(c, p, "窗口与提醒", func() {
				prefSwitchRow(c, p, "关闭窗口时最小化到系统托盘", "关闭时保持后台运行，取消勾选则关闭窗口直接断开并退出", &st.Prefs.MinimizeToTray, func() {
					st.SavePrefs()
				})
				ui.Divider(c)
				prefSwitchRow(c, p, "启用提示音效", "连接、切换频道、成员进出当前频道、消息和戳一戳时播放提示音", &st.Prefs.EnableSoundEffects, func() {
					st.SavePrefs()
				})
				if st.Prefs.EnableSoundEffects {
					vol := st.Prefs.SoundEffectsVolume
					ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(2, 0, 2, 0).Children(func() {
						ui.Text(c, "提示音量").FontSize(12.5).TextColor(p.TextSecondary).Width(64).Shrink(0)
						if ui.Slider(c, &vol, 0, 1.5).Grow(1).Changed() {
							st.Prefs.SoundEffectsVolume = vol
							st.SavePrefs()
						}
						ui.Textf(c, "%.0f%%", math.Round(vol*100)).FontSize(12).Bold().FontFeatures("tnum").
							TextColor(p.Text).Width(42).Shrink(0)
						if ui.Button(c, "试听").Height(26).Clicked() {
							st.PlayCueAlways(sounds.CueConnected)
						}
					})
				}
				ui.Divider(c)
				prefSwitchRow(c, p, "被戳一戳时显示系统通知", "窗口处于后台或最小化时弹出提醒", &st.Prefs.NotifyPoke, func() {
					st.SavePrefs()
				})
				ui.Divider(c)
				prefSwitchRow(c, p, "收到私聊消息时显示系统通知", "窗口处于后台或最小化时弹出提醒", &st.Prefs.NotifyPrivateMessage, func() {
					st.SavePrefs()
				})
			})

			// Shortcuts card
			settingsCard(c, p, "快捷键", func() {
				ui.Text(c, "点击按钮后按下键盘按键即可录制，按 Esc 取消录制。按住型快捷键另支持鼠标侧键。").
					FontSize(12).TextColor(p.TextMuted)

				hotkeyRow(c, st, p, "ptt", "按键说话（按住）", st.Settings.Hotkeys.PushToTalk, true)
				ui.Divider(c)
				hotkeyRow(c, st, p, "whisper", "发送悄悄话（按住）", st.Settings.Hotkeys.Whisper, true)
				ui.Divider(c)
				hotkeyRow(c, st, p, "mute", "切换闭麦（全局）", st.Settings.Hotkeys.ToggleInputMute, false)
				ui.Divider(c)
				hotkeyRow(c, st, p, "deafen", "切换全静音（全局）", st.Settings.Hotkeys.ToggleOutputMute, false)
				ui.Divider(c)
				hotkeyRow(c, st, p, "away", "切换离开状态（全局）", st.Prefs.ToggleAwayHotkey, false)
				ui.Divider(c)
				hotkeyRow(c, st, p, "show", "显示 / 隐藏主窗口（全局）", st.Prefs.ShowWindowHotkey, false)
			})

			// Data & reset card
			settingsCard(c, p, "数据与重置", func() {
				ui.Column(c).Gap(6).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, "本地配置与身份目录").FontSize(13.5).FontWeight(500).TextColor(p.Text)
							ui.Text(c, st.App.ConfigDir()).FontSize(12).TextColor(p.TextMuted).SingleLine().Selectable()
						})
						if ui.Button(c, "更改目录").Height(32).Clicked() {
							st.ChangeConfigDirFromDialog()
						}
						if st.ConfiguredLaunchDir != "" {
							if ui.Button(c, "恢复默认").Height(32).Tooltip("恢复为默认 AppData 目录").Clicked() {
								st.ResetConfigDirToDefault()
							}
						}
						if ui.Button(c, "打开目录").Height(32).Clicked() {
							if st.OpenFolder != nil {
								st.OpenFolder(st.App.ConfigDir())
							}
						}
					})
					if st.ConfiguredLaunchDir != "" {
						ui.Text(c, "已保存启动参数："+store.LaunchArgsForDir(st.ConfiguredLaunchDir)+"（后续直接启动将自动加载该目录）").
							FontSize(11.5).TextColor(p.TextMuted).Selectable()
					} else {
						ui.Text(c, "首次启动默认保存在系统 AppData 的 TeamSpeak\\WeSpeak 目录；更改目录后会自动保存启动参数，后续启动直接生效。").
							FontSize(11.5).TextColor(p.TextMuted)
					}
				})
				ui.Divider(c)
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "恢复默认设置").FontSize(13.5).FontWeight(500).TextColor(p.Text)
						ui.Text(c, "重置音频参数、界面外观与快捷键，不会删除你的身份与书签").FontSize(12).TextColor(p.TextMuted)
					})
					if ui.Button(c, "恢复默认").Height(32).Clicked() {
						st.DeleteConfirm = store.DeleteConfirmState{
							Open:    true,
							Title:   "恢复默认设置？",
							Message: "将重置音频设置、外观偏好与快捷键配置，已保存的身份与书签不受影响。",
							Confirm: "恢复默认",
							OnOK:    func() { st.ResetAllSettings() },
						}
					}
				})
			})
		})
	})
}

func prefSwitchRow(c *ui.Context, p *theme.Palette, title, subtitle string, val *bool, onChanged func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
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
	ui.Row(c.Key("hk-"+kind)).Gap(8).AlignItems(ui.Center).Children(func() {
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
			if ui.PrimaryButton(c, "请按键…").MinWidth(116).Height(28).Clicked() {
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
