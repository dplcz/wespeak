//go:build !android && !ios

package views

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

func renderExperimentalVLANCard(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	v := &st.VLAN
	status := v.Status

	// Risk confirmation dialog before first enable or enabling _vlan auto mode.
	if v.RiskDialogOpen {
		title := "开启实验性虚拟局域网？"
		msg := "此功能仅供 2–4 人自建可控服务器进行轻量联机测试，请勿在第三方公共服务器使用。\n\n" +
			"• 开关仅对本机生效，不会保存到服务器；同频道成员需各自开启。\n" +
			"• 虚拟网卡需要管理员权限与官方签名的 wintun.dll，不会自动联网下载。\n" +
			"• 大包高吞吐模式默认关闭，仅用于自建服对比测试。\n\n是否已知晓上述风险并继续？"
		choice := ui.AlertDialogWith(c, &v.RiskDialogOpen, title, msg,
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: "我已知晓并继续"},
		)
		if choice == 1 {
			st.ConfirmVLANRisk()
		} else if choice == 0 {
			st.CancelVLANRisk()
		}
	}

	settingsCard(c, p, "实验性虚拟局域网", func() {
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

		toggleLabel := "展开"
		if v.Expanded {
			toggleLabel = "收起"
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "仅用于 2–4 人自建可控服务器轻量联机，默认关闭。").
				FontSize(12.5).TextColor(p.TextMuted).Grow(1)
			ui.Text(c, badgeText).FontSize(11.5).FontWeight(500).TextColor(badgeCol).
				Padding(3, 10).Radius(999).Background(badgeBG)
			if ui.Button(c, toggleLabel).Height(28).Clicked() {
				st.ToggleVLANExpanded()
			}
		})

		if !v.Expanded {
			return
		}

		if !status.Supported {
			ui.Text(c, "当前平台不支持实验性虚拟局域网。").
				FontSize(12.5).TextColor(p.TextMuted)
			return
		}

		ui.Divider(c)

		// Local-only toggle + _vlan channel condition (both must hold)
		localOn := v.Config.AutoEnableOnVLANChannel
		prefSwitchRow(c, p,
			"启用虚拟局域网",
			"仅当此开关开启且所在频道名称以 _vlan 结尾时才会运行；关闭此开关或离开该频道时立即停止。",
			&localOn,
			func() { st.SetVLANEnabled(localOn) },
		)

		ui.Column(c).Gap(6).Children(func() {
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
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, localBadge).FontSize(11.5).FontWeight(500).TextColor(localCol).
					Padding(3, 10).Radius(999).Background(localBG)
				ui.Text(c, chBadge).FontSize(11.5).FontWeight(500).TextColor(chCol).
					Padding(3, 10).Radius(999).Background(chBG)
			})
			ui.Text(c, "此开关仅保存在本机，不会写入服务器；同频道好友需各自开启后才会互通。").
				FontSize(12).TextColor(p.TextMuted)
		})

		// Runtime utility buttons (no manual enable/disable)
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if status.Enabled {
				if ui.Button(c, "轮换密钥").Height(32).Disabled(v.Busy).Clicked() {
					st.RekeyVLAN()
				}
			}
			if ui.Button(c, "刷新状态").Height(32).Disabled(v.Busy).Clicked() {
				st.RefreshVLANStatus()
			}
		})

		ui.Divider(c)

		// Fixed optimal preset summary
		bpsKB := v.Config.FixedBytesPerSec / 1024
		if bpsKB <= 0 {
			bpsKB = 200
		}
		ui.Text(c, fmt.Sprintf("内置优化参数：传输单元 %d 字节 · %d 包/秒 · %d KB/秒 · 最多 %d 人",
			maxInt(v.Config.FixedMTU, 1280), maxInt(v.Config.FixedPPS, 250), bpsKB, maxInt(v.Config.FixedMaxNodes, 4))).
			FontSize(12).TextColor(p.TextMuted)

		// Opt-in high-throughput jumbo mode (default false)
		jumboOn := v.Config.AllowJumbo
		prefSwitchRow(c, p,
			"高吞吐模式（仅限自建服对比测试）",
			"默认关闭。开启后单包吞吐约翻倍，两端开关必须一致；常规语音与私聊保持不变。",
			&jumboOn,
			func() { st.SetVLANAllowJumbo(jumboOn) },
		)
		if v.Config.AllowJumbo {
			ui.Text(c, "提示：已开启高吞吐模式，仅限自建服对比测试，请确保同频道两端同时开启或关闭。").
				FontSize(12).TextColor(p.Danger).
				Padding(8, 12).Radius(8).Background(p.DangerSoft)
		}

		// Optional LAN-discovery broadcast port allowlist (default empty = deny all)
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "局域网发现端口（可选，默认全部拒绝）").FontSize(13).FontWeight(500).TextColor(p.Text)
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).MinWidth(180).Children(func() {
					ui.TextInput(c, &v.BroadcastPortsInput).
						Placeholder("留空拒绝全部广播，例如 4445,27015").
						WidthPercent(100)
				})
				if ui.Button(c, "保存端口").Height(32).Disabled(v.Busy).Clicked() {
					st.SaveVLANBroadcastPorts(v.BroadcastPortsInput)
				}
			})
		})

		ui.Divider(c)

		// Windows L3 virtual network adapter section
		renderVLANTUNSection(c, st, p)

		// Warnings & feedback
		for _, w := range status.Warnings {
			ui.Text(c, w).
				FontSize(12).TextColor(p.Danger).
				Padding(8, 12).Radius(8).Background(p.WhisperSoft)
		}
		if msg := strings.TrimSpace(v.LastError); msg != "" {
			ui.Text(c, msg).FontSize(12).TextColor(p.Danger)
		} else if msg := strings.TrimSpace(status.LastError); msg != "" {
			ui.Text(c, msg).FontSize(12).TextColor(p.Danger)
		}
		if note := strings.TrimSpace(v.Notice); note != "" {
			ui.Text(c, note).FontSize(12).TextColor(p.TextSecondary)
		} else if note := strings.TrimSpace(status.Notice); note != "" {
			ui.Text(c, note).FontSize(12).TextColor(p.TextSecondary)
		}

		// Active status & ordered peer list
		if status.Enabled || len(status.Peers) > 0 {
			ui.Divider(c)
			renderVLANPeerSummary(c, p, status)
		}
	})
}

func renderVLANTUNSection(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	v := &st.VLAN
	status := v.Status

	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "虚拟网卡").FontSize(13.5).FontWeight(500).TextColor(p.Text)

		if !status.TUNSupported {
			ui.Text(c, "当前构建未包含 Windows 虚拟网卡驱动支持，请使用带实验构建标签的桌面版本。").
				FontSize(12).TextColor(p.TextMuted)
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
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, elevText).FontSize(11.5).FontWeight(500).TextColor(elevCol).
				Padding(3, 10).Radius(999).Background(elevBG)
			ui.Text(c, srcText).FontSize(11.5).FontWeight(500).TextColor(p.TextSecondary).
				Padding(3, 10).Radius(999).Background(p.Elevated)
		})

		if !status.TUNElevated {
			hint := "启动虚拟网卡需要管理员权限，请以管理员身份重新启动客户端。"
			if st.RelaunchElevated != nil {
				hint = "启动虚拟网卡需要管理员权限，点击下方按钮将以管理员权限重新启动客户端。"
			}
			ui.Text(c, hint).
				FontSize(12).TextColor(p.TextSecondary)
		}

		if status.TUNEmbedded {
			ui.Text(c, "驱动已内置于程序，启用时会自动释放并校验签名到配置目录。").
				FontSize(12).TextColor(p.TextMuted)
		} else {
			ui.Text(c, "请准备官方签名的 wintun.dll（不会自动联网下载）。").
				FontSize(12).TextColor(p.TextMuted)
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).MinWidth(180).Children(func() {
					ui.TextInput(c, &v.WintunPathInput).
						Placeholder("留空则自动查找程序目录或系统目录的 wintun.dll").
						WidthPercent(100)
				})
				if st.OpenFileDialog != nil {
					if ui.Button(c, "选择文件").Height(32).Disabled(v.Busy).Clicked() {
						if path, err := st.OpenFileDialog("选择 wintun.dll", []string{"dll"}); err == nil && strings.TrimSpace(path) != "" {
							v.WintunPathInput = path
							st.SaveVLANWintunOptions()
						}
					}
				}
			})
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).MinWidth(180).Children(func() {
					ui.TextInput(c, &v.WintunSHA256Input).
						Placeholder("可选：输入 SHA-256 校验值以固定驱动版本").
						WidthPercent(100)
				})
				if ui.Button(c, "保存驱动设置").Height(32).Disabled(v.Busy).Clicked() {
					st.SaveVLANWintunOptions()
				}
			})
		}

		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			checkLabel := "校验驱动"
			if v.Inspecting {
				checkLabel = "校验中…"
			}
			if ui.Button(c, checkLabel).Height(32).Disabled(v.Inspecting || v.Busy).Clicked() {
				st.InspectVLANWintun()
			}
			if status.TUN.Running {
				if ui.Button(c, "停止虚拟网卡").Height(32).Disabled(v.Busy).Clicked() {
					st.StopVLANTUN()
				}
			} else if !status.TUNElevated && st.RelaunchElevated != nil {
				if ui.PrimaryButton(c, "以管理员权限重启").Height(32).
					Disabled(v.Busy).Clicked() {
					st.StartVLANTUN()
				}
			} else {
				if ui.PrimaryButton(c, "启动虚拟网卡").Height(32).
					Disabled(v.Busy || !status.Enabled || !status.TUNElevated).Clicked() {
					st.StartVLANTUN()
				}
			}
		})

		if v.WintunInspected {
			info := v.WintunInfo
			if info.Error != "" {
				ui.Text(c, "驱动校验未通过："+info.Error).
					FontSize(12).TextColor(p.Danger)
			} else {
				sigLabel := "签名未通过"
				if info.AuthenticodeValid {
					sigLabel = "签名已通过"
				}
				shaShort := info.SHA256
				if len(shaShort) > 16 {
					shaShort = shaShort[:16] + "…"
				}
				ui.Text(c, fmt.Sprintf("校验结果：%s · SHA-256 %s", sigLabel, shaShort)).
					FontSize(12).TextColor(p.Talking)
			}
		}
	})
}

func renderVLANPeerSummary(c *ui.Context, p *theme.Palette, status service.VLANStatusResp) {
	ui.Column(c).Gap(8).Children(func() {
		ownIP := status.OwnVIP
		if ownIP == "" {
			ownIP = "分配中"
		}
		summary := fmt.Sprintf("本机地址：%s · 纪元 %d · 发送 %d / 接收 %d · 丢弃 %d",
			ownIP, status.OwnEpoch, status.TXPackets, status.RXPackets, status.DroppedTotal)
		ui.Text(c, summary).FontSize(12.5).TextColor(p.TextSecondary)

		if status.TUN.Running {
			tunSummary := fmt.Sprintf("网卡：%s · %s · 发出 %d / 收到 %d",
				status.TUN.AdapterName, status.TUN.Subnet, status.TUN.TXPackets, status.TUN.RXPackets)
			ui.Text(c, tunSummary).FontSize(12).TextColor(p.TextMuted)
		}

		if len(status.Peers) == 0 {
			ui.Text(c, "暂无同频道已连接成员，等待其他成员开启后自动建立连接。").
				FontSize(12).TextColor(p.TextMuted)
			return
		}

		ui.Column(c).Gap(6).Children(func() {
			for _, peer := range status.Peers {
				peerCopy := peer
				ui.Row(c.Key(fmt.Sprintf("vlan-peer-%d-%s", peerCopy.ClientID, peerCopy.VIP))).
					Gap(8).Padding(8, 10).Radius(8).Background(p.Elevated).
					Border(1, p.BorderSubtle).AlignItems(ui.Center).Children(func() {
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
					ui.Text(c, vip).FontSize(12.5).FontWeight(500).TextColor(p.Text).Grow(1)
					ui.Text(c, modeLabel).FontSize(11.5).TextColor(p.TextMuted)
					ui.Text(c, stateLabel).FontSize(11.5).FontWeight(500).TextColor(stateCol)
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
