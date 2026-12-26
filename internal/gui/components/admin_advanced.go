package components

import (
	"fmt"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/service"
)

// Keep the actions and section switcher accessible while only the fields scroll.
func advancedModalBody(width float32, body func()) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	if w, _ := c.Size(); w > 0 {
		width = min(width, max(float32(220), w-64))
	}
	ui.Column().Style(s.Width(width), s.Gap(12)).Children(body)
}

func adminPage(page int, body func()) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	_, h := c.Size()
	if h <= 0 {
		h = 720
	}
	// TODO(mygo 1.0): .MaxHeight(min(float32(512), max(float32(100), h-256))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Key(fmt.Sprintf("admin-page-%d", page)).Style(s.Width(s.Percent(100)), s.MaxHeight(min(float32(512), max(float32(100), h-256))), s.MinHeight(0), s.Gap(10)).Children(body)
}

func channelVoiceSettings(st *store.AppStore) {
	m, p := &st.ChannelEditorModal, st.PaletteTokens()
	labeledField(p, "频道语音加密", func() {
		keep := "默认"
		if m.Editing {
			keep = "不修改"
		}
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep m.Encryption in a *ui.Signal and pass it
		ui.Segmented(&m.Encryption, keep, "加密", "不加密").FillEqually()
	})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch st.Session().Server.VoiceEncryptionMode {
	case service.VoiceEncryptionForcedOn:
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("服务器强制开启语音加密，覆盖频道设置").Style(s.FontSize(12), s.TextColor(p.TextMuted))
	case service.VoiceEncryptionForcedOff:
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("服务器强制关闭语音加密，覆盖频道设置").Style(s.FontSize(12), s.TextColor(p.TextMuted))
	}
	labeledField(p, "所需发言权重", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.NeededTalkPowerStr in a *ui.Signal and pass it
		ui.TextInput(&m.NeededTalkPowerStr).Placeholder("留空沿用现有设置").Style(s.Width(s.Percent(100)))
	})
	labeledField(p, "所需订阅权重", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.NeededSubscribePowerStr in a *ui.Signal and pass it
		ui.TextInput(&m.NeededSubscribePowerStr).Placeholder("未读取，留空不修改").Style(s.Width(s.Percent(100)))
	})
}

func channelAdvancedSettings(st *store.AppStore) {
	m, p := &st.ChannelEditorModal, st.PaletteTokens()
	labeledField(p, "频道读音名", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.PhoneticName in a *ui.Signal and pass it
		ui.TextInput(&m.PhoneticName).Placeholder("用于语音播报").Style(s.Width(s.Percent(100)))
	})
	labeledField(p, "频道图标 ID", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.IconIDStr in a *ui.Signal and pass it
		ui.TextInput(&m.IconIDStr).Placeholder("0 表示移除图标").Style(s.Width(s.Percent(100)))
	})
	labeledField(p, "含子频道人数上限", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.MaxFamilyClientsStr in a *ui.Signal and pass it
		ui.TextInput(&m.MaxFamilyClientsStr).Placeholder("-2 继承上级，-1 不限").Style(s.Width(s.Percent(100)))
	})
	labeledField(p, "临时频道删除延迟（秒）", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.DeleteDelayStr in a *ui.Signal and pass it
		ui.TextInput(&m.DeleteDelayStr).Placeholder("留空沿用现有设置").Style(s.Width(s.Percent(100)))
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m.Editing && st.Session().ChannelsByID[m.ChannelID].IsDefault {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("当前默认频道。如需更换，请编辑新的默认频道。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
	} else {
		// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep m.IsDefault in a *ui.Signal and pass it
		ui.Checkbox(&m.IsDefault, "设为默认频道")
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("仅适用于无密码的永久频道，将替换原默认频道。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
	}
	// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text("图标和订阅权重需单独的频道权限。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
}

func serverAdvancedSettings(st *store.AppStore) {
	m, p := &st.ServerEditModal, st.PaletteTokens()
	input := func(label string, v *string, hint string) {
		labeledField(p, label, func() {
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.TextInput(v).Placeholder(hint).Style(s.Width(s.Percent(100))).Changed() {
				m.Dirty = true
			}
		})
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch m.Page {
	case 1:
		input("服务器图标 ID", &m.IconIDStr, "0 表示移除图标")
		input("横幅图片地址", &m.HostBannerGfxURL, "https://")
		input("横幅点击链接", &m.HostBannerURL, "https://")
		input("横幅刷新间隔（秒）", &m.HostBannerIntervalStr, "0 表示不自动刷新")
		labeledField(p, "横幅缩放", func() {
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep m.HostBannerMode in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Segmented(&m.HostBannerMode, "原图", "拉伸", "等比").FillEqually().Changed() {
				m.Dirty = true
			}
		})
		input("按钮提示", &m.HostButtonTooltip, "鼠标悬停时显示")
		input("按钮图片地址", &m.HostButtonGfxURL, "https://")
		input("按钮点击链接", &m.HostButtonURL, "https://")
	case 2:
		labeledField(p, "语音加密", func() {
			options := []string{service.VoiceEncryptionPerChannel, service.VoiceEncryptionForcedOn, service.VoiceEncryptionForcedOff}
			index := max(0, slices.Index(options, m.VoiceEncryptionMode))
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep index in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.Segmented(&index, "按频道", "强制开", "强制关").FillEqually().Changed() {
				m.VoiceEncryptionMode = options[index]
				m.Dirty = true
			}
		})
		group := func(label string, v *string, labels []string, ids []uint64) {
			if len(ids) == 0 {
				input(label+" ID", v, "填写已有分组的 ID")
				return
			}
			id, _ := strconv.ParseUint(*v, 10, 64)
			selected := "未读取，保留现有设置"
			if i := slices.Index(ids, id); i >= 0 {
				selected = labels[i]
			} else if id > 0 {
				selected = fmt.Sprintf("当前组 #%d", id)
			}
			labeledField(p, label, func() {
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Select(&selected, labels).Style(s.Width(s.Percent(100))).Changed() {
					if i := slices.Index(labels, selected); i >= 0 {
						*v = strconv.FormatUint(ids[i], 10)
						m.Dirty = true
					}
				}
			})
		}
		labels, ids := uniqueServerGroupOptions(st.Session().OrderedAssignableServerGroups())
		group("默认服务器组", &m.DefaultServerGroupStr, labels, ids)
		labels, ids = uniqueChannelGroupOptions(st.Session().OrderedAssignableChannelGroups())
		group("默认频道组", &m.DefaultChannelGroupStr, labels, ids)
		group("默认频道管理员组", &m.DefaultChannelAdminGroupStr, labels, ids)
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("默认分组会影响成员权限，请核对后再保存。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
	case 3:
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("填写 TS3 客户端构建时间戳（Unix 秒）。").Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("提高门槛可能阻止旧版客户端连接。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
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
