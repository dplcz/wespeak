//go:build !android && !ios

package views

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

func renderExperimentalVLANCard(acc ui.AccordionParts, st *store.AppStore, p *theme.Palette) {
	v := &st.VLAN
	status := v.Status

	// Risk confirmation dialog before first enable or enabling _vlan auto mode.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.RiskDialogOpen {
		title := "开启实验性虚拟局域网？"
		msg := "此功能仅供 2–4 人自建可控服务器进行轻量联机测试，请勿在第三方公共服务器使用。\n\n" +
			"• 开关仅对本机生效，不会保存到服务器；同频道成员需各自开启。\n" +
			"• 虚拟网卡需要管理员权限与官方签名的 wintun.dll，不会自动联网下载。\n" +
			"• 大包高吞吐模式默认关闭，仅用于自建服对比测试。\n\n是否已知晓上述风险并继续？"
		// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep v.RiskDialogOpen in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
		choice := ui.AlertDialogWith(&v.RiskDialogOpen, title, msg,
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: "我已知晓并继续"},
		)
		if choice == 1 {
			st.ConfirmVLANRisk()
		} else if choice == 0 {
			st.CancelVLANRisk()
		}
	}

	badgeText := "未开启"
	badgeCol := p.TextMuted
	badgeBG := p.Elevated
	switch {
	case !status.Supported:
		badgeText = "不支持"
	case status.Enabled && status.TUN.Running:
		badgeText = fmt.Sprintf("已连接 · %d 人", len(status.Peers))
		badgeCol = p.Talking
		badgeBG = p.TalkingSoft
	case status.Enabled:
		badgeText = fmt.Sprintf("已开启 · %d 人", len(status.Peers))
		badgeCol = p.Accent
		badgeBG = p.AccentSoft
	}

	audioCollapsibleCard(acc, p, st.PhoneMode, "实验性虚拟局域网",
		"仅用于 2–4 人自建可控服务器轻量联机，默认关闭。",
		badgeText, badgeCol, badgeBG, &v.Expanded, func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !status.Supported {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("当前平台不支持实验性虚拟局域网。").
					Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
				return
			}

			// Local-only toggle + _vlan channel condition (both must hold)
			localOn := v.Config.AutoEnableOnVLANChannel
			prefSwitchRow(p,
				"启用虚拟局域网",
				"仅当此开关开启且所在频道名称以 _vlan 结尾时才会运行；关闭此开关或离开该频道时立即停止。",
				&localOn,
				func() { st.SetVLANEnabled(localOn) },
			)

			ui.Column().Style(s.Gap(6)).Children(func() {
				localBadge := "本地开关：未开启"
				localCol := p.TextMuted
				localBG := p.Elevated
				if v.Config.AutoEnableOnVLANChannel {
					localBadge = "本地开关：已开启"
					localCol = p.Talking
					localBG = p.TalkingSoft
				}
				chBadge := "频道条件：未连接"
				chCol := p.TextMuted
				chBG := p.Elevated
				if status.Connected && status.CurrentChannelName != "" {
					if status.CurrentChannelIsVLAN {
						chBadge = "频道条件：“" + status.CurrentChannelName + "”符合 _vlan"
						chCol = p.Talking
						chBG = p.TalkingSoft
					} else {
						chBadge = "频道条件：“" + status.CurrentChannelName + "”不以 _vlan 结尾"
					}
				}
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(localCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(localBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(localBadge).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(localCol), s.Padding(3, 10), s.Radius(999), s.Background(localBG))
					// TODO(mygo 1.0): .TextColor(chCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(chBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(chBadge).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(chCol), s.Padding(3, 10), s.Radius(999), s.Background(chBG))
				})
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("此开关仅保存在本机，不会写入服务器；同频道好友需各自开启后才会互通。").
					Style(s.FontSize(12), s.TextColor(p.TextMuted))
			})

			// Runtime utility buttons (no manual enable/disable)
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if status.Enabled {
					ui.Button("轮换密钥").Style(s.Height(32)).Disabled(v.Busy).OnClick(func() {
						st.RekeyVLAN()
					})
				}
				ui.Button("刷新状态").Style(s.Height(32)).Disabled(v.Busy).OnClick(func() {
					st.RefreshVLANStatus()
				})
			})

			ui.Divider()

			// Fixed optimal preset summary
			bpsKB := v.Config.FixedBytesPerSec / 1024
			if bpsKB <= 0 {
				bpsKB = 200
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("内置优化参数：传输单元 %d 字节 · %d 包/秒 · %d KB/秒 · 最多 %d 人",
				maxInt(v.Config.FixedMTU, 1280), maxInt(v.Config.FixedPPS, 250), bpsKB, maxInt(v.Config.FixedMaxNodes, 4)).
				Style(s.FontSize(12), s.TextColor(p.TextMuted))

			// Opt-in high-throughput jumbo mode (default false)
			jumboOn := v.Config.AllowJumbo
			prefSwitchRow(p,
				"高吞吐模式（仅限自建服对比测试）",
				"默认关闭。开启后单包吞吐约翻倍，两端开关必须一致；常规语音与私聊保持不变。",
				&jumboOn,
				func() { st.SetVLANAllowJumbo(jumboOn) },
			)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.Config.AllowJumbo {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.DangerSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("提示：已开启高吞吐模式，仅限自建服对比测试，请确保同频道两端同时开启或关闭。").
					Style(s.FontSize(12), s.TextColor(p.Danger), s.Padding(8, 12), s.Radius(8), s.Background(p.DangerSoft))
			}

			// Optional LAN-discovery broadcast port allowlist (default empty = deny all)
			ui.Column().Style(s.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("局域网发现端口（可选，默认全部拒绝）").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Text))
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.BroadcastPortsInput in a *ui.Signal and pass it
						ui.TextInput(&v.BroadcastPortsInput).
							Placeholder("留空拒绝全部广播，例如 4445,27015").
							Style(s.Width(s.Percent(100)))
					})
					ui.Button("保存端口").Style(s.Height(32)).Disabled(v.Busy).OnClick(func() {
						st.SaveVLANBroadcastPorts(v.BroadcastPortsInput)
					})
				})
			})

			ui.Divider()

			// Windows L3 virtual network adapter section
			renderVLANTUNSection(st, p)

			// Warnings & feedback
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, w := range status.Warnings {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.WhisperSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(w).
					Style(s.FontSize(12), s.TextColor(p.Danger), s.Padding(8, 12), s.Radius(8), s.Background(p.WhisperSoft))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if msg := strings.TrimSpace(v.LastError); msg != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.Danger))
			} else if msg := strings.TrimSpace(status.LastError); msg != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.Danger))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if note := strings.TrimSpace(v.Notice); note != "" {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(note).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
			} else if note := strings.TrimSpace(status.Notice); note != "" {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(note).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
			}

			// Active status & ordered peer list
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if status.Enabled || len(status.Peers) > 0 {
				ui.Divider()
				renderVLANPeerSummary(p, status)
			}
		})
}

func renderVLANTUNSection(st *store.AppStore, p *theme.Palette) {
	v := &st.VLAN
	status := v.Status

	ui.Column().Style(s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("虚拟网卡").Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(p.Text))

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !status.TUNSupported {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("当前构建未包含 Windows 虚拟网卡驱动支持，请使用带实验构建标签的桌面版本。").
				Style(s.FontSize(12), s.TextColor(p.TextMuted))
			return
		}

		elevText := "管理员权限：未提权"
		elevCol := p.Danger
		elevBG := p.DangerSoft
		if status.TUNElevated {
			elevText = "管理员权限：已就绪"
			elevCol = p.Talking
			elevBG = p.TalkingSoft
		}
		srcText := "外部 wintun.dll"
		if status.TUNEmbedded {
			srcText = "已内置驱动"
		}
		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(elevCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(elevBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(elevText).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(elevCol), s.Padding(3, 10), s.Radius(999), s.Background(elevBG))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(srcText).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.TextSecondary), s.Padding(3, 10), s.Radius(999), s.Background(p.Elevated))
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !status.TUNElevated {
			hint := "启动虚拟网卡需要管理员权限，请以管理员身份重新启动客户端。"
			if st.RelaunchElevated != nil {
				hint = "启动虚拟网卡需要管理员权限，点击下方按钮将以管理员权限重新启动客户端。"
			}
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hint).
				Style(s.FontSize(12), s.TextColor(p.TextSecondary))
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if status.TUNEmbedded {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("驱动已内置于程序，启用时会自动释放并校验签名到配置目录。").
				Style(s.FontSize(12), s.TextColor(p.TextMuted))
		} else {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("请准备官方签名的 wintun.dll（不会自动联网下载）。").
				Style(s.FontSize(12), s.TextColor(p.TextMuted))
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.WintunPathInput in a *ui.Signal and pass it
					ui.TextInput(&v.WintunPathInput).
						Placeholder("留空则自动查找程序目录或系统目录的 wintun.dll").
						Style(s.Width(s.Percent(100)))
				})
				if st.OpenFileDialog != nil {
					// TODO(mygo 1.0): this handler changes v.WintunPathInput, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button("选择文件").Style(s.Height(32)).Disabled(v.Busy).OnClick(func() {
						if path, err := st.OpenFileDialog("选择 wintun.dll", []string{"dll"}); err == nil && strings.TrimSpace(path) != "" {
							v.WintunPathInput = path
							st.SaveVLANWintunOptions()
						}
					})
				}
			})
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.WintunSHA256Input in a *ui.Signal and pass it
					ui.TextInput(&v.WintunSHA256Input).
						Placeholder("可选：输入 SHA-256 校验值以固定驱动版本").
						Style(s.Width(s.Percent(100)))
				})
				ui.Button("保存驱动设置").Style(s.Height(32)).Disabled(v.Busy).OnClick(func() {
					st.SaveVLANWintunOptions()
				})
			})
		}

		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			checkLabel := "校验驱动"
			if v.Inspecting {
				checkLabel = "校验中…"
			}
			ui.Button(checkLabel).Style(s.Height(32)).Disabled(v.Inspecting || v.Busy).OnClick(func() {
				st.InspectVLANWintun()
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if status.TUN.Running {
				ui.Button("停止虚拟网卡").Style(s.Height(32)).Disabled(v.Busy).OnClick(func() {
					st.StopVLANTUN()
				})
			} else if !status.TUNElevated && st.RelaunchElevated != nil {
				ui.PrimaryButton("以管理员权限重启").Style(s.Height(32)).
					Disabled(v.Busy).OnClick(func() {
					st.StartVLANTUN()
				})
			} else {
				ui.PrimaryButton("启动虚拟网卡").Style(s.Height(32)).
					Disabled(v.Busy || !status.Enabled || !status.TUNElevated).OnClick(func() {
					st.StartVLANTUN()
				})
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.WintunInspected {
			info := v.WintunInfo
			if info.Error != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("驱动校验未通过："+info.Error).
					Style(s.FontSize(12), s.TextColor(p.Danger))
			} else {
				sigLabel := "签名未通过"
				if info.AuthenticodeValid {
					sigLabel = "签名已通过"
				}
				shaShort := info.SHA256
				if len(shaShort) > 16 {
					shaShort = shaShort[:16] + "…"
				}
				// TODO(mygo 1.0): .TextColor(p.Talking) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("校验结果：%s · SHA-256 %s", sigLabel, shaShort).
					Style(s.FontSize(12), s.TextColor(p.Talking))
			}
		}
	})
}

func renderVLANPeerSummary(p *theme.Palette, status service.VLANStatusResp) {
	ui.Column().Style(s.Gap(8)).Children(func() {
		ownIP := status.OwnVIP
		if ownIP == "" {
			ownIP = "分配中"
		}
		summary := fmt.Sprintf("本机地址：%s · 纪元 %d · 发送 %d / 接收 %d · 丢弃 %d",
			ownIP, status.OwnEpoch, status.TXPackets, status.RXPackets, status.DroppedTotal)
		// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(summary).Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))

		if status.TUN.Running {
			tunSummary := fmt.Sprintf("网卡：%s · %s · 发出 %d / 收到 %d",
				status.TUN.AdapterName, status.TUN.Subnet, status.TUN.TXPackets, status.TUN.RXPackets)
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tunSummary).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		}

		if len(status.Peers) == 0 {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("暂无同频道已连接成员，等待其他成员开启后自动建立连接。").
				Style(s.FontSize(12), s.TextColor(p.TextMuted))
			return
		}

		ui.Column().Style(s.Gap(6)).Children(func() {
			for _, peer := range status.Peers {
				peerCopy := peer
				// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Key(fmt.Sprintf("vlan-peer-%d-%s", peerCopy.ClientID, peerCopy.VIP)).
					Style(s.Gap(8), s.Padding(8, 10), s.Radius(8), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Align(s.Center)).Children(func() {
					stateLabel := "握手中"
					stateCol := p.TextMuted
					if peerCopy.Established {
						stateLabel = "已连通"
						stateCol = p.Talking
					}
					modeLabel := "标准分片"
					if peerCopy.Jumbo {
						modeLabel = "高吞吐大包"
					}
					vip := peerCopy.VIP
					if vip == "" {
						vip = fmt.Sprintf("成员 #%d", peerCopy.ClientID)
					}
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(vip).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.Text), s.Grow(1))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(modeLabel).Style(s.FontSize(11.5), s.TextColor(p.TextMuted))
					// TODO(mygo 1.0): .TextColor(stateCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(stateLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(stateCol))
				})
			}
		})
	})
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
