package components

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/service"
)

// Keep the actions and section switcher accessible while only the fields scroll.
func advancedModalBody(c *ui.Context, width float32, body func()) {
	if w, _ := c.Size(); w > 0 {
		width = min(width, max(float32(220), w-64))
	}
	ui.Column(c).Width(width).Gap(12).Children(body)
}

func adminPage(c *ui.Context, page int, body func()) {
	_, h := c.Size()
	if h <= 0 {
		h = 720
	}
	ui.Scroll(c.Key(fmt.Sprintf("admin-page-%d", page))).WidthPercent(100).MaxHeight(min(float32(512), max(float32(100), h-256))).MinHeight(0).Gap(10).Children(body)
}

func channelVoiceSettings(c *ui.Context, st *store.AppStore) {
	m, p := &st.ChannelEditorModal, st.PaletteTokens()
	labeledField(c, p, "频道语音加密", func() {
		keep := "默认"
		if m.Editing {
			keep = "不修改"
		}
		ui.Segmented(c, &m.Encryption, keep, "加密", "不加密").FillEqually()
	})
	switch st.Session().Server.VoiceEncryptionMode {
	case service.VoiceEncryptionForcedOn:
		ui.Text(c, "服务器强制开启语音加密，覆盖频道设置").FontSize(12).TextColor(p.TextMuted).Wrap()
	case service.VoiceEncryptionForcedOff:
		ui.Text(c, "服务器强制关闭语音加密，覆盖频道设置").FontSize(12).TextColor(p.TextMuted).Wrap()
	}
	labeledField(c, p, "所需发言权重", func() {
		ui.TextInput(c, &m.NeededTalkPowerStr).Placeholder("留空沿用现有设置").WidthPercent(100)
	})
	labeledField(c, p, "所需订阅权重", func() {
		ui.TextInput(c, &m.NeededSubscribePowerStr).Placeholder("未读取，留空不修改").WidthPercent(100)
	})
}

func channelAdvancedSettings(c *ui.Context, st *store.AppStore) {
	m, p := &st.ChannelEditorModal, st.PaletteTokens()
	labeledField(c, p, "频道读音名", func() { ui.TextInput(c, &m.PhoneticName).Placeholder("用于语音播报").WidthPercent(100) })
	labeledField(c, p, "频道图标 ID", func() { ui.TextInput(c, &m.IconIDStr).Placeholder("0 表示移除图标").WidthPercent(100) })
	labeledField(c, p, "含子频道人数上限", func() {
		ui.TextInput(c, &m.MaxFamilyClientsStr).Placeholder("-2 继承上级，-1 不限").WidthPercent(100)
	})
	labeledField(c, p, "临时频道删除延迟（秒）", func() { ui.TextInput(c, &m.DeleteDelayStr).Placeholder("留空沿用现有设置").WidthPercent(100) })
	if m.Editing && st.Session().ChannelsByID[m.ChannelID].IsDefault {
		ui.Text(c, "当前默认频道。如需更换，请编辑新的默认频道。").FontSize(12).TextColor(p.TextMuted).Wrap()
	} else {
		ui.Checkbox(c, &m.IsDefault, "设为默认频道")
		ui.Text(c, "仅适用于无密码的永久频道，将替换原默认频道。").FontSize(12).TextColor(p.TextMuted).Wrap()
	}
	ui.Text(c, "图标和订阅权重需单独的频道权限。").FontSize(12).TextColor(p.TextMuted).Wrap()
}

func serverAdvancedSettings(c *ui.Context, st *store.AppStore) {
	m, p := &st.ServerEditModal, st.PaletteTokens()
	input := func(label string, v *string, hint string) {
		labeledField(c, p, label, func() {
			if ui.TextInput(c, v).Placeholder(hint).WidthPercent(100).Changed() {
				m.Dirty = true
			}
		})
	}
	switch m.Page {
	case 1:
		input("服务器图标 ID", &m.IconIDStr, "0 表示移除图标")
		input("横幅图片地址", &m.HostBannerGfxURL, "https://")
		input("横幅点击链接", &m.HostBannerURL, "https://")
		input("横幅刷新间隔（秒）", &m.HostBannerIntervalStr, "0 表示不自动刷新")
		labeledField(c, p, "横幅缩放", func() {
			if ui.Segmented(c, &m.HostBannerMode, "原图", "拉伸", "等比").FillEqually().Changed() {
				m.Dirty = true
			}
		})
		input("按钮提示", &m.HostButtonTooltip, "鼠标悬停时显示")
		input("按钮图片地址", &m.HostButtonGfxURL, "https://")
		input("按钮点击链接", &m.HostButtonURL, "https://")
	case 2:
		labeledField(c, p, "语音加密", func() {
			options := []string{service.VoiceEncryptionPerChannel, service.VoiceEncryptionForcedOn, service.VoiceEncryptionForcedOff}
			index := max(0, slices.Index(options, m.VoiceEncryptionMode))
			if ui.Segmented(c, &index, "按频道", "强制开", "强制关").FillEqually().Changed() {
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
			labeledField(c, p, label, func() {
				if ui.Select(c, &selected, labels).WidthPercent(100).Changed() {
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
		ui.Text(c, "默认分组会影响成员权限，请核对后再保存。").FontSize(12).TextColor(p.TextMuted).Wrap()
	case 3:
		ui.Text(c, "填写 TS3 客户端构建时间戳（Unix 秒）。").FontSize(12.5).TextColor(p.TextSecondary).Wrap()
		ui.Text(c, "提高门槛可能阻止旧版客户端连接。").FontSize(12).TextColor(p.TextMuted).Wrap()
		input("桌面最低版本", &m.MinClientVersionStr, "0 表示不限制")
		input("Android 最低版本", &m.MinAndroidVersionStr, "0 表示不限制")
		input("iOS 最低版本", &m.MinIOSVersionStr, "0 表示不限制")
	case 4:
		ui.Text(c, "防刷屏积分").FontSize(13).Bold()
		input("每次扣减积分", &m.AntifloodTickStr, "留空不修改")
		input("命令限制阈值", &m.AntifloodCommandStr, "留空不修改")
		input("IP 限制阈值", &m.AntifloodIPStr, "留空不修改")
		input("插件限制阈值", &m.AntifloodPluginStr, "留空不修改")
		ui.Text(c, "投诉处理").FontSize(13).Bold()
		input("自动封禁投诉数", &m.ComplainCountStr, "留空不修改")
		input("自动封禁时长（秒）", &m.ComplainAutobanStr, "留空不修改")
		input("投诉保留时长（秒）", &m.ComplainRemoveStr, "留空不修改")
	}
}
