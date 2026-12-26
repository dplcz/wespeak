package components

import (
	"fmt"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// Keep the actions and section switcher accessible while only the fields scroll.
func advancedModalBody(width float32, body func()) {
	size := ui.Current().Size()
	ui.Column().Style(s.Width(func() float32 {
		if w := size.Get().Width; w > 0 {
			return min(width, max(float32(220), w-64))
		}
		return width
	}), s.Gap(12)).Children(body)
}

func adminPage(page int, body func()) {
	size := ui.Current().Size()
	ui.ScrollView().Key(fmt.Sprintf("admin-page-%d", page)).Style(
		s.Width(s.Percent(100)),
		s.MaxHeight(func() float32 {
			h := size.Get().Height
			if h <= 0 {
				h = 720
			}
			return min(float32(512), max(float32(100), h-256))
		}),
		s.MinHeight(0),
		s.Gap(10),
	).Children(body)
}

func channelVoiceSettings(st *store.AppStore, dirtyRev *ui.Signal[uint64]) {
	m := &st.ChannelEditorModal
	bump := func() { dirtyRev.Set(dirtyRev.Peek() + 1) }

	encryption := overlaySync(st, func() int { return m.Encryption }, func(v int) { m.Encryption = v; bump() })
	neededTalk := overlaySync(st, func() string { return m.NeededTalkPowerStr }, func(v string) { m.NeededTalkPowerStr = v; bump() })
	neededSub := overlaySync(st, func() string { return m.NeededSubscribePowerStr }, func(v string) { m.NeededSubscribePowerStr = v; bump() })

	overlayLabeledField(st, "频道语音加密", func() {
		keep := "默认"
		if m.Editing {
			keep = "不修改"
		}
		ui.Segmented(encryption, keep, "加密", "不加密").FillEqually()
	})
	ui.Show(func() bool {
		st.Revision.Get()
		mode := st.Session().Server.VoiceEncryptionMode
		return mode == service.VoiceEncryptionForcedOn || mode == service.VoiceEncryptionForcedOff
	}, func() {
		ui.Text(func() string {
			st.Revision.Get()
			if st.Session().Server.VoiceEncryptionMode == service.VoiceEncryptionForcedOn {
				return "服务器强制开启语音加密，覆盖频道设置"
			}
			return "服务器强制关闭语音加密，覆盖频道设置"
		}).Style(s.FontSize(12), s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })))
	})
	overlayLabeledField(st, "所需发言权重", func() {
		ui.TextInput(neededTalk).Placeholder("留空沿用现有设置").Style(s.Width(s.Percent(100)))
	})
	overlayLabeledField(st, "所需订阅权重", func() {
		ui.TextInput(neededSub).Placeholder("未读取，留空不修改").Style(s.Width(s.Percent(100)))
	})
}

func channelAdvancedSettings(st *store.AppStore, dirtyRev *ui.Signal[uint64]) {
	m := &st.ChannelEditorModal
	bump := func() { dirtyRev.Set(dirtyRev.Peek() + 1) }

	phonetic := overlaySync(st, func() string { return m.PhoneticName }, func(v string) { m.PhoneticName = v; bump() })
	iconID := overlaySync(st, func() string { return m.IconIDStr }, func(v string) { m.IconIDStr = v; bump() })
	maxFamily := overlaySync(st, func() string { return m.MaxFamilyClientsStr }, func(v string) { m.MaxFamilyClientsStr = v; bump() })
	deleteDelay := overlaySync(st, func() string { return m.DeleteDelayStr }, func(v string) { m.DeleteDelayStr = v; bump() })
	isDefault := overlaySync(st, func() bool { return m.IsDefault }, func(v bool) { m.IsDefault = v; bump() })

	overlayLabeledField(st, "频道读音名", func() {
		ui.TextInput(phonetic).Placeholder("用于语音播报").Style(s.Width(s.Percent(100)))
	})
	overlayLabeledField(st, "频道图标 ID", func() {
		ui.TextInput(iconID).Placeholder("0 表示移除图标").Style(s.Width(s.Percent(100)))
	})
	overlayLabeledField(st, "含子频道人数上限", func() {
		ui.TextInput(maxFamily).Placeholder("-2 继承上级，-1 不限").Style(s.Width(s.Percent(100)))
	})
	overlayLabeledField(st, "临时频道删除延迟（秒）", func() {
		ui.TextInput(deleteDelay).Placeholder("留空沿用现有设置").Style(s.Width(s.Percent(100)))
	})
	ui.Show(func() bool {
		st.Revision.Get()
		return m.Editing && st.Session().ChannelsByID[m.ChannelID].IsDefault
	}, func() {
		ui.Text("当前默认频道。如需更换，请编辑新的默认频道。").Style(
			s.FontSize(12),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
		)
	}, func() {
		ui.Checkbox(isDefault, "设为默认频道")
		ui.Text("仅适用于无密码的永久频道，将替换原默认频道。").Style(
			s.FontSize(12),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
		)
	})
	ui.Text("图标和订阅权重需单独的频道权限。").Style(
		s.FontSize(12),
		s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
	)
}

func serverAdvancedSettings(st *store.AppStore, page int, dirtyRev *ui.Signal[uint64]) {
	m := &st.ServerEditModal
	markDirty := func() {
		m.Dirty = true
		dirtyRev.Set(dirtyRev.Peek() + 1)
	}
	input := func(label string, v *string, hint string) {
		sig := overlaySync(st, func() string { return *v }, func(next string) {
			*v = next
			markDirty()
		})
		overlayLabeledField(st, label, func() {
			ui.TextInput(sig).Placeholder(hint).Style(s.Width(s.Percent(100)))
		})
	}
	switch page {
	case 1:
		input("服务器图标 ID", &m.IconIDStr, "0 表示移除图标")
		input("横幅图片地址", &m.HostBannerGfxURL, "https://")
		input("横幅点击链接", &m.HostBannerURL, "https://")
		input("横幅刷新间隔（秒）", &m.HostBannerIntervalStr, "0 表示不自动刷新")
		bannerMode := overlaySync(st, func() int { return m.HostBannerMode }, func(v int) {
			m.HostBannerMode = v
			markDirty()
		})
		overlayLabeledField(st, "横幅缩放", func() {
			ui.Segmented(bannerMode, "原图", "拉伸", "等比").FillEqually()
		})
		input("按钮提示", &m.HostButtonTooltip, "鼠标悬停时显示")
		input("按钮图片地址", &m.HostButtonGfxURL, "https://")
		input("按钮点击链接", &m.HostButtonURL, "https://")
	case 2:
		overlayLabeledField(st, "语音加密", func() {
			options := []string{service.VoiceEncryptionPerChannel, service.VoiceEncryptionForcedOn, service.VoiceEncryptionForcedOff}
			index := overlaySync(st, func() int {
				return max(0, slices.Index(options, m.VoiceEncryptionMode))
			}, func(idx int) {
				if idx >= 0 && idx < len(options) {
					m.VoiceEncryptionMode = options[idx]
					markDirty()
				}
			})
			ui.Segmented(index, "按频道", "强制开", "强制关").FillEqually()
		})
		group := func(label string, v *string, getOptions func() ([]string, []uint64)) {
			ui.Show(func() bool {
				st.Revision.Get()
				_, ids := getOptions()
				return len(ids) == 0
			}, func() {
				input(label+" ID", v, "填写已有分组的 ID")
			}, func() {
				selected := overlaySync(st, func() string {
					labels, ids := getOptions()
					id, _ := strconv.ParseUint(*v, 10, 64)
					if i := slices.Index(ids, id); i >= 0 {
						return labels[i]
					}
					if id > 0 {
						return fmt.Sprintf("当前组 #%d", id)
					}
					return "未读取，保留现有设置"
				}, func(sel string) {
					labels, ids := getOptions()
					if i := slices.Index(labels, sel); i >= 0 {
						*v = strconv.FormatUint(ids[i], 10)
						markDirty()
					}
				})
				overlayLabeledField(st, label, func() {
					ui.Select(selected, func() []string {
						st.Revision.Get()
						labels, _ := getOptions()
						return labels
					}).Style(s.Width(s.Percent(100)))
				})
			})
		}
		serverOpts := func() ([]string, []uint64) {
			return uniqueServerGroupOptions(st.Session().OrderedAssignableServerGroups())
		}
		chanOpts := func() ([]string, []uint64) {
			return uniqueChannelGroupOptions(st.Session().OrderedAssignableChannelGroups())
		}
		group("默认服务器组", &m.DefaultServerGroupStr, serverOpts)
		group("默认频道组", &m.DefaultChannelGroupStr, chanOpts)
		group("默认频道管理员组", &m.DefaultChannelAdminGroupStr, chanOpts)
		ui.Text("默认分组会影响成员权限，请核对后再保存。").Style(
			s.FontSize(12),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
		)
	case 3:
		ui.Text("填写 TS3 客户端构建时间戳（Unix 秒）。").Style(
			s.FontSize(12.5),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
		)
		ui.Text("提高门槛可能阻止旧版客户端连接。").Style(
			s.FontSize(12),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
		)
		input("桌面最低版本", &m.MinClientVersionStr, "0 表示不限制")
		input("Android 最低版本", &m.MinAndroidVersionStr, "0 表示不限制")
		input("iOS 最低版本", &m.MinIOSVersionStr, "0 表示不限制")
	case 4:
		ui.Text("防刷屏积分").Style(s.FontSize(13), s.FontWeight(s.Bold))
		input("每次扣减积分", &m.AntifloodTickStr, "留空不修改")
		input("命令限制阈值", &m.AntifloodCommandStr, "留空不修改")
		input("IP 限制阈值", &m.AntifloodIPStr, "留空不修改")
		input("插件限制阈值", &m.AntifloodPluginStr, "留空不修改")
		ui.Text("投诉处理").Style(s.FontSize(13), s.FontWeight(s.Bold))
		input("自动封禁投诉数", &m.ComplainCountStr, "留空不修改")
		input("自动封禁时长（秒）", &m.ComplainAutobanStr, "留空不修改")
		input("投诉保留时长（秒）", &m.ComplainRemoveStr, "留空不修改")
	}
}
