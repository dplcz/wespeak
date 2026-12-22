package components

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// CommandPalette renders the Ctrl+K searchable quick command palette across the entire app.
func CommandPalette(c *ui.Context, st *store.AppStore) {
	var items []command.Item
	if st.Palette.Open {
		items = buildPaletteItems(st)
	}
	id, ok := command.Palette(c, &st.Palette, items)
	if !ok {
		return
	}
	executePaletteCommand(st, id)
}

func buildPaletteItems(st *store.AppStore) []command.Item {
	sess := st.Session()
	items := make([]command.Item, 0, 32+len(sess.ChannelsByID)+len(sess.ClientsByID)+len(st.Bookmarks))

	// Quick voice & session actions when connected
	if st.IsConnected() {
		muteTitle := "闭麦（静音麦克风）"
		if st.Voice.InputMuted {
			muteTitle = "取消闭麦（开启麦克风）"
		}
		deafenTitle := "全静音（关闭声音与麦克风）"
		if st.Voice.OutputMuted {
			deafenTitle = "取消全静音"
		}
		items = append(items,
			command.Item{ID: "act:mute", Title: muteTitle, Detail: "切换麦克风开关", Keywords: "mute mic 闭麦 静音 麦克风"},
			command.Item{ID: "act:deafen", Title: deafenTitle, Detail: "切换耳机与麦克风全静音", Keywords: "deafen headphone 全静音 耳机"},
			command.Item{ID: "act:away", Title: "切换离开状态", Detail: "在线 / 离开", Keywords: "away 离开 状态"},
			command.Item{ID: "act:suball", Title: "显示全部频道成员", Detail: "展开所有频道的在线人数", Keywords: "subscribe all 显示 全部 成员"},
			command.Item{ID: "act:bookmark_cur", Title: "收藏当前服务器", Detail: "保存到服务器书签", Keywords: "bookmark save 收藏 书签"},
			command.Item{ID: "act:token", Title: "兑换权限密钥", Detail: "使用管理员提供的权限密钥", Keywords: "token privilege key 权限 密钥 兑换"},
			command.Item{ID: "act:keys", Title: "管理权限密钥", Detail: "生成、复制与删除未使用密钥", Keywords: "token key manage admin 管理 密钥 生成 邀请"},
			command.Item{ID: "act:server_edit", Title: "编辑服务器设置", Detail: "名称、欢迎语、公告、密码与人数", Keywords: "server edit settings 服务器 设置 欢迎 公告 密码"},
			command.Item{ID: "act:bans", Title: "封禁记录管理", Detail: "查看、添加与解除服务器封禁", Keywords: "ban bans unban 封禁 黑名单 解除"},
			command.Item{ID: "act:new_channel", Title: "新建频道", Detail: "创建新的语音频道", Keywords: "channel create 新建 创建 频道"},
			command.Item{ID: "act:disconnect", Title: "断开当前服务器", Detail: sess.Server.Name, Keywords: "disconnect 断开 退出 服务器"},
		)

		// Channels (deterministic TS3 tree order)
		for _, ch := range sess.OrderedChannels() {
			detail := "进入频道"
			if ch.ID == sess.OwnChannelID {
				detail = "当前所在频道"
			} else if ch.HasPassword {
				detail = "需要密码"
			}
			items = append(items, command.Item{
				ID:       "ch:" + strconv.FormatUint(ch.ID, 10),
				Title:    "频道：" + ch.Name,
				Detail:   detail,
				Keywords: "channel join 频道 切换 " + ch.Name,
			})
		}

		// Visible members (deterministic TS3 display order)
		for _, cl := range sess.OrderedClients() {
			if cl.ID == sess.OwnClientID {
				continue
			}
			chName := ""
			if ch, ok := sess.ChannelsByID[cl.ChannelID]; ok {
				chName = "位于「" + ch.Name + "」"
			}
			items = append(items, command.Item{
				ID:       "cl:" + strconv.FormatUint(uint64(cl.ID), 10),
				Title:    "成员：" + cl.Name,
				Detail:   chName + " · 查看详情或发私聊",
				Keywords: "user client member pm 成员 私聊 " + cl.Name,
			})
		}
	}

	// Bookmarks
	for _, bm := range st.Bookmarks {
		items = append(items, command.Item{
			ID:       "bm:" + bm.ID,
			Title:    "连接书签：" + bm.Name,
			Detail:   bm.Address,
			Keywords: "bookmark connect 连接 书签 " + bm.Name + " " + bm.Address,
		})
	}

	// Audio & Noise Suppression quick switches
	items = append(items,
		command.Item{ID: "ns:off", Title: "智能降噪：关闭", Detail: "音频设置", Keywords: "noise 降噪 关闭"},
		command.Item{ID: "ns:low", Title: "智能降噪：轻度", Detail: "音频设置", Keywords: "noise 降噪 轻度"},
		command.Item{ID: "ns:medium", Title: "智能降噪：标准", Detail: "音频设置", Keywords: "noise 降噪 标准"},
		command.Item{ID: "ns:high", Title: "智能降噪：强力", Detail: "音频设置", Keywords: "noise 降噪 强力"},
	)

	// Navigation & Appearance
	settingsDetail := "外观、托盘与快捷键"
	settingsKeywords := "settings 设置 外观 快捷键"
	if runtime.GOOS == "android" {
		settingsDetail = "外观、提示音与更新"
		settingsKeywords = "settings 设置 外观 提示音 更新"
	}
	items = append(items,
		command.Item{ID: "nav:workspace", Title: "切换到：通话工作区", Detail: "主页面", Keywords: "workspace home 通话 主页"},
		command.Item{ID: "nav:bookmarks", Title: "切换到：服务器书签", Detail: "管理常用服务器", Keywords: "bookmarks 书签"},
		command.Item{ID: "nav:identities", Title: "切换到：身份管理", Detail: "导入导出与提升安全等级", Keywords: "identity 身份 安全等级"},
		command.Item{ID: "nav:audio", Title: "切换到：音频设置", Detail: "试麦、开麦方式与降噪", Keywords: "audio mic 音频 试麦 麦克风"},
		command.Item{ID: "nav:settings", Title: "切换到：通用设置", Detail: settingsDetail, Keywords: settingsKeywords},
		command.Item{ID: "theme:dark", Title: "外观：深色模式", Detail: "切换界面主题", Keywords: "theme dark 深色 暗黑"},
		command.Item{ID: "theme:light", Title: "外观：浅色模式", Detail: "切换界面主题", Keywords: "theme light 浅色 明亮"},
		command.Item{ID: "theme:system", Title: "外观：跟随系统", Detail: "自动适配系统深浅色", Keywords: "theme system 跟随 系统"},
	)

	return items
}

func executePaletteCommand(st *store.AppStore, id string) {
	sess := st.Session()
	switch {
	case id == "act:mute":
		st.ToggleInputMute()
	case id == "act:deafen":
		st.ToggleOutputMute()
	case id == "act:away":
		st.ToggleAway()
	case id == "act:suball":
		st.SubscribeAllChannels()
	case id == "act:bookmark_cur":
		st.SaveCurrentServerAsBookmark()
	case id == "act:token":
		st.OpenPrivilegeKeyModal(sess.SessionID, false)
	case id == "act:keys":
		st.OpenPrivilegeKeysModal()
	case id == "act:server_edit":
		st.OpenServerEditModal()
	case id == "act:bans":
		st.OpenBansModal()
	case id == "act:new_channel":
		st.OpenCreateChannelModal(nil)
	case id == "act:disconnect":
		st.Disconnect()

	case strings.HasPrefix(id, "ch:"):
		cid, err := strconv.ParseUint(strings.TrimPrefix(id, "ch:"), 10, 64)
		if err == nil {
			if ch, ok := sess.ChannelsByID[cid]; ok {
				st.Navigate(store.PageWorkspace)
				st.RequestJoinChannel(ch)
			}
		}

	case strings.HasPrefix(id, "cl:"):
		cid, err := strconv.ParseUint(strings.TrimPrefix(id, "cl:"), 10, 16)
		if err == nil {
			if cl, ok := sess.ClientsByID[uint16(cid)]; ok {
				st.Navigate(store.PageWorkspace)
				st.InspectClient(cl.ID)
				st.PushToast(store.ToastNotice{
					Title:       fmt.Sprintf("已定位成员 %s", cl.Name),
					ActionLabel: "发私聊",
					OnAction:    func() { st.OpenPrivateChat(cl) },
				})
			}
		}

	case strings.HasPrefix(id, "bm:"):
		st.ConnectBookmark(strings.TrimPrefix(id, "bm:"))

	case strings.HasPrefix(id, "ns:"):
		lvl := strings.TrimPrefix(id, "ns:")
		st.SetNoiseSuppression(lvl)
		st.PushToast(store.ToastNotice{
			Title: "智能降噪已切换为：" + theme.NoiseSuppressionLabel(lvl),
			Type:  "info",
		})

	case strings.HasPrefix(id, "nav:"):
		st.Navigate(store.Page(strings.TrimPrefix(id, "nav:")))

	case strings.HasPrefix(id, "theme:"):
		mode := theme.Mode(strings.TrimPrefix(id, "theme:"))
		st.Prefs.ThemeMode = mode
		st.SavePrefs()
		if st.OnThemeDirty != nil {
			st.OnThemeDirty(mode)
		}
	}
}

// Keep service package referenced cleanly for future palette extensions.
var _ = service.NoiseSuppressionOff
