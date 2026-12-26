package components

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

func isVLANChannelName(name string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), "_vlan")
}

func vlanTUNNotRunning(status service.VLANStatusResp) bool {
	return status.Enabled && status.TUNSupported && !status.TUN.Running
}

func vlanQualityMeta(p *theme.Palette, status service.VLANStatusResp) (label string, dot ui.Color, soft ui.Color) {
	if !status.Enabled {
		return "未开启", p.TextMuted, p.Elevated
	}
	if vlanTUNNotRunning(status) {
		return "网卡未启动", p.Danger, p.DangerSoft
	}
	switch status.Quality {
	case "good":
		return "通道良好", p.Talking, p.TalkingSoft
	case "fair":
		return "通道一般", p.Away, p.AwaySoft
	case "poor":
		return "通道波动", p.Danger, p.DangerSoft
	case "probing":
		return "探测中", p.Accent, p.AccentSoft
	default:
		return "等待对端", p.Accent, p.AccentSoft
	}
}

func formatVLANRTT(ms float64) string {
	if ms <= 0 {
		return "--"
	}
	return fmt.Sprintf("%.0f ms", math.Round(ms))
}

func formatVLANRatePair(txBPS, rxBPS uint64) string {
	return fmt.Sprintf("↑ %s  ↓ %s", theme.FormatBandwidth(txBPS), theme.FormatBandwidth(rxBPS))
}

// VLANTopBarBadge renders a compact status pill next to the channel encryption badge
// when the current channel ends with _vlan or VLAN is currently active.
func VLANTopBarBadge(c *ui.Context, st *store.AppStore, p *theme.Palette, chName string) {
	status := st.VLAN.Status
	if !status.Supported {
		return
	}
	if !status.Enabled && !isVLANChannelName(chName) {
		return
	}
	_, col, bg := vlanQualityMeta(p, status)
	text := "VLAN · 未开启"
	if vlanTUNNotRunning(status) {
		text = "VLAN · 网卡未启动"
	} else if status.Enabled {
		if status.AvgRTTMs > 0 {
			text = fmt.Sprintf("VLAN · %s", formatVLANRTT(status.AvgRTTMs))
		} else {
			text = fmt.Sprintf("VLAN · %d 人", len(status.Peers))
		}
	}
	btn := ui.ButtonBase(c.Key("vlan-topbar-badge")).Padding(2, 8).Radius(999).
		Background(bg).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).
		Tooltip("查看虚拟局域网状态与通道质量").Label("虚拟局域网状态")
	btn.Children(func() {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(col).Shrink(0)
			if !st.PhoneMode {
				ui.Text(c, text).FontSize(11).FontWeight(500).FontFeatures("tnum").TextColor(col).SingleLine()
			} else {
				ui.Text(c, "VLAN").FontSize(10.5).FontWeight(600).TextColor(col).SingleLine()
			}
		})
	})
	if btn.Clicked() {
		st.VLAN.PopoverOpen = !st.VLAN.PopoverOpen
		if st.VLAN.PopoverOpen {
			st.RefreshVLANStatus()
		}
	}
}

// VLANChannelStrip renders the in-channel reminder and live channel-quality strip
// right below the top bar whenever the user is in a _vlan channel or VLAN is running.
func VLANChannelStrip(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	if st.PhoneMode {
		return
	}
	status := st.VLAN.Status
	if !status.Supported {
		return
	}
	ch, hasCh := st.OwnChannel()
	isVLANCh := hasCh && isVLANChannelName(ch.Name)
	if !status.Enabled && !isVLANCh {
		return
	}

	// Case 1: Inside a _vlan channel, but local switch is turned off.
	if !status.Enabled {
		ui.Row(c).Padding(6, 14).Gap(8).AlignItems(ui.Center).
			Background(p.Elevated).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Icon(c, theme.IconSignal).Size(14, 14).TextColor(p.TextMuted).Shrink(0)
			ui.Text(c, "当前频道名称以 _vlan 结尾，可启用虚拟局域网；本机开关尚未开启。").
				FontSize(12).TextColor(p.TextSecondary).Grow(1).MinWidth(0).SingleLine()
			if ui.Button(c, "前往设置").Height(24).Clicked() {
				st.OpenVLANSettings()
			}
		})
		return
	}

	// Case 2: Enabled on a TUN-capable build, but the virtual network adapter is not running.
	if vlanTUNNotRunning(status) {
		msg := "已开启虚拟局域网，但虚拟网卡尚未启动。"
		if !status.TUNElevated {
			msg = "已开启虚拟局域网，但当前未以管理员身份运行，虚拟网卡尚未启动。"
		}
		ui.Row(c).Padding(6, 14).Gap(8).AlignItems(ui.Center).
			Background(p.Elevated).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Icon(c, theme.IconSignal).Size(14, 14).TextColor(p.Danger).Shrink(0)
			ui.Text(c, msg).
				FontSize(12).TextColor(p.TextSecondary).Grow(1).MinWidth(0).SingleLine()
			if !status.TUNElevated && st.RelaunchElevated != nil {
				if ui.PrimaryButton(c, "以管理员权限重启").Height(24).Disabled(st.VLAN.Busy).Clicked() {
					st.StartVLANTUN()
				}
			} else if status.TUNElevated {
				if ui.Button(c, "启动虚拟网卡").Height(24).Disabled(st.VLAN.Busy).Clicked() {
					st.StartVLANTUN()
				}
			}
			if ui.Button(c, "前往设置").Height(24).Clicked() {
				st.OpenVLANSettings()
			}
		})
		return
	}

	// Case 3: VLAN is actively running in this channel.
	qLabel, qCol, qBG := vlanQualityMeta(p, status)
	stripBG := p.Base
	stripBorder := p.BorderSubtle
	if status.Quality == "poor" || len(status.Warnings) > 0 {
		stripBG = p.WhisperSoft
		stripBorder = p.Away.Alpha(0.35)
	} else if status.Quality == "fair" {
		stripBG = p.AwaySoft
		stripBorder = p.Away.Alpha(0.3)
	}

	ui.Row(c).Padding(6, 14).Gap(10).AlignItems(ui.Center).
		Background(stripBG).BorderWidth(0, 0, 1, 0).BorderColor(stripBorder).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Size(7, 7).Radius(4).Background(qCol).Shrink(0)
			ui.Text(c, qLabel).FontSize(11.5).FontWeight(600).TextColor(qCol).
				Padding(2, 7).Radius(999).Background(qBG).SingleLine()
		})

		ownIP := status.OwnVIP
		if ownIP == "" {
			ownIP = "分配中"
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, ownIP).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.Text).SingleLine()
			ui.Textf(c, "对端 %d 人", len(status.Peers)).FontSize(12).FontFeatures("tnum").TextColor(p.TextSecondary).SingleLine()
			ui.Text(c, "延迟 "+formatVLANRTT(status.AvgRTTMs)).FontSize(12).FontFeatures("tnum").TextColor(p.TextSecondary).SingleLine()
			ui.Textf(c, "丢包 %.1f%%", status.ProbeLossPct).FontSize(12).FontFeatures("tnum").TextColor(p.TextSecondary).SingleLine()
			ui.Text(c, formatVLANRatePair(status.TXBytesPerSec, status.RXBytesPerSec)).
				FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
			if status.AllowJumbo {
				ui.Text(c, "高吞吐").FontSize(11).FontWeight(500).TextColor(p.Away).
					Padding(1, 6).Radius(999).Background(p.AwaySoft).SingleLine()
			}
			inLocal := st.Voice.InputMuted || status.InputMuteLocalOnly
			outLocal := st.Voice.OutputMuted || status.OutputMuteLocalOnly
			if inLocal || outLocal {
				muteLbl := "本机静音"
				if inLocal && outLocal {
					muteLbl = "本机静音/闭麦"
				} else if outLocal {
					muteLbl = "本机闭麦"
				}
				ui.Text(c, muteLbl).FontSize(11).FontWeight(500).TextColor(p.TextSecondary).
					Padding(1, 6).Radius(999).Background(p.Elevated).
					Tooltip("为保持虚拟局域网连通，当前仅在本机静音麦克风或关闭扬声器，未向服务器发送静音标记").SingleLine()
			}
			if len(status.Warnings) > 0 {
				ui.Textf(c, "%d 条告警", len(status.Warnings)).FontSize(11).FontWeight(500).TextColor(p.Danger).
					Padding(1, 6).Radius(999).Background(p.DangerSoft).SingleLine()
			}
		})

		detailBtn := ui.Button(c, "监控").Height(24)
		if detailBtn.Clicked() {
			st.VLAN.PopoverOpen = !st.VLAN.PopoverOpen
			if st.VLAN.PopoverOpen {
				st.RefreshVLANStatus()
			}
		}
		ui.Popover(c, detailBtn, &st.VLAN.PopoverOpen, func() {
			VLANStatusPopoverContent(c, st)
		})
		if ui.Button(c, "设置").Height(24).Clicked() {
			st.OpenVLANSettings()
		}
	})
}

// VLANStatusPopoverContent displays detailed live VLAN channel quality, RTT history,
// per-peer latency/loss, warnings, and virtual adapter stats.
func VLANStatusPopoverContent(c *ui.Context, st *store.AppStore) {
	p := st.PaletteTokens()
	status := st.VLAN.Status
	qLabel, qCol, qBG := vlanQualityMeta(p, status)

	ui.Column(c).Width(330).Padding(10).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "虚拟局域网通道").FontSize(14).Bold().TextColor(p.Text).Grow(1)
			ui.Text(c, qLabel).FontSize(11.5).FontWeight(600).TextColor(qCol).
				Padding(2, 8).Radius(999).Background(qBG)
		})

		if !status.Enabled {
			ui.Text(c, "仅当本地开关已开启且当前频道名称以 _vlan 结尾时才会运行。").
				FontSize(12).TextColor(p.TextMuted)
			if ui.PrimaryButton(c, "打开虚拟局域网设置").Height(30).Clicked() {
				st.OpenVLANSettings()
			}
			return
		}

		if vlanTUNNotRunning(status) {
			msg := "虚拟网卡尚未启动，启动后即可查看通道状态与统计。"
			if !status.TUNElevated {
				msg = "当前未以管理员身份运行，虚拟网卡未启动；启动后即可查看通道状态与统计。"
			}
			ui.Text(c, msg).FontSize(12).TextColor(p.TextMuted)
			if msg := strings.TrimSpace(st.VLAN.LastError); msg != "" {
				ui.Text(c, msg).FontSize(11.5).TextColor(p.Danger)
			} else if msg := strings.TrimSpace(status.LastError); msg != "" {
				ui.Text(c, msg).FontSize(11.5).TextColor(p.Danger)
			}
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				if !status.TUNElevated && st.RelaunchElevated != nil {
					if ui.PrimaryButton(c, "以管理员权限重启").Height(30).Disabled(st.VLAN.Busy).Clicked() {
						st.StartVLANTUN()
					}
				} else if status.TUNElevated {
					if ui.PrimaryButton(c, "启动虚拟网卡").Height(30).Disabled(st.VLAN.Busy).Clicked() {
						st.StartVLANTUN()
					}
				}
				if ui.Button(c, "打开虚拟局域网设置").Height(30).Clicked() {
					st.OpenVLANSettings()
				}
			})
			return
		}

		// 3 headline metrics reusing netMetricBox styling
		ui.Grid(c).Columns(3).Gap(8).Children(func() {
			netMetricBox(c, p, "平均延迟", formatVLANRTT(status.AvgRTTMs))
			netMetricBox(c, p, "探测丢包", fmt.Sprintf("%.1f%%", status.ProbeLossPct))
			netMetricBox(c, p, "实时流量", theme.FormatBandwidth(status.TXBytesPerSec+status.RXBytesPerSec))
		})

		// RTT trend sparkline reusing renderLatencySparkline
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Children(func() {
				ui.Text(c, "近期通道延迟变化").FontSize(11.5).TextColor(p.TextMuted).Grow(1)
				if status.MaxRTTMs > 0 {
					ui.Textf(c, "峰值 %.0f ms", math.Round(status.MaxRTTMs)).FontSize(11).FontFeatures("tnum").TextColor(p.TextMuted)
				}
			})
			renderLatencySparkline(c, p, st.VLAN.RTTHistory)
		})

		// Warnings / admin notice
		for _, w := range status.Warnings {
			ui.Text(c, w).FontSize(11.5).TextColor(p.Danger).
				Padding(6, 10).Radius(8).Background(p.WhisperSoft)
		}
		inLocal := st.Voice.InputMuted || status.InputMuteLocalOnly
		outLocal := st.Voice.OutputMuted || status.OutputMuteLocalOnly
		if inLocal || outLocal {
			msg := "已在本机静音麦克风（为保持虚拟局域网连通，未向服务器发送静音标记）。"
			if inLocal && outLocal {
				msg = "已在本机静音麦克风并关闭扬声器（为保持虚拟局域网连通，未向服务器发送静音标记）。"
			} else if outLocal {
				msg = "已在本机关闭扬声器（为保持虚拟局域网连通，未向服务器发送静音标记）。"
			}
			ui.Text(c, msg).
				FontSize(11.5).TextColor(p.TextSecondary).
				Padding(6, 10).Radius(8).Background(p.Elevated)
		}

		// Per-peer live list (sorted by service)
		ui.Column(c).Gap(4).Children(func() {
			ui.Textf(c, "同频道对端（%d 人）", len(status.Peers)).FontSize(11.5).TextColor(p.TextMuted)
			if len(status.Peers) == 0 {
				ui.Text(c, "暂无已连通对端，等待同频道成员开启。").FontSize(12).TextColor(p.TextMuted)
			} else {
				for _, peer := range status.Peers {
					peerCopy := peer
					ui.Row(c.Key(fmt.Sprintf("vlan-pop-peer-%d-%s", peerCopy.ClientID, peerCopy.VIP))).
						Gap(6).Padding(6, 8).Radius(7).Background(p.Elevated).
						Border(1, p.BorderSubtle).AlignItems(ui.Center).Children(func() {
						vip := peerCopy.VIP
						if vip == "" {
							vip = fmt.Sprintf("成员 #%d", peerCopy.ClientID)
						}
						dotCol := p.TextMuted
						if peerCopy.Established {
							dotCol = p.Talking
						}
						ui.Box(c).Size(6, 6).Radius(3).Background(dotCol).Shrink(0)
						ui.Text(c, vip).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.Text).Grow(1)
						if peerCopy.Jumbo {
							ui.Text(c, "大包").FontSize(10.5).TextColor(p.Away)
						}
						ui.Text(c, formatVLANRTT(peerCopy.RTTMs)).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextSecondary)
						if peerCopy.ProbeLossPct > 0 {
							ui.Textf(c, "%.0f%%", peerCopy.ProbeLossPct).FontSize(11).FontFeatures("tnum").TextColor(p.Danger)
						}
					})
				}
			}
		})

		// Detailed counters
		ui.Collapsible(c, "网卡与更多统计", &st.VLAN.DetailsOpen, func() {
			ui.Column(c).Gap(4).Padding(4, 0, 0, 0).Children(func() {
				ownIP := status.OwnVIP
				if ownIP == "" {
					ownIP = "分配中"
				}
				kvRow(c, p, "本机地址", ownIP)
				kvRow(c, p, "密钥纪元", fmt.Sprintf("%d", status.OwnEpoch))
				kvRow(c, p, "上传速度", theme.FormatBandwidth(status.TXBytesPerSec))
				kvRow(c, p, "下载速度", theme.FormatBandwidth(status.RXBytesPerSec))
				kvRow(c, p, "累计发送", fmt.Sprintf("%d 包 · %s", status.TXPackets, theme.FormatBytes(status.TXBytes)))
				kvRow(c, p, "累计接收", fmt.Sprintf("%d 包 · %s", status.RXPackets, theme.FormatBytes(status.RXBytes)))
				kvRow(c, p, "异常丢弃", fmt.Sprintf("%d/s（累计 %d）", status.DroppedPerSec, status.DroppedTotal))
				kvRow(c, p, "解密/重放/格式", fmt.Sprintf("%d / %d / %d", status.DecryptErrors, status.ReplayDrops, status.MalformedFrames))
				kvRow(c, p, "分片超时/错误/限速", fmt.Sprintf("%d / %d / %d", status.FragTimeouts, status.FragErrors, status.DroppedRateLimit))
				if status.DroppedCrossChannel > 0 || status.DroppedInvalidCtrl > 0 {
					kvRow(c, p, "跨频道/无效控制", fmt.Sprintf("%d / %d", status.DroppedCrossChannel, status.DroppedInvalidCtrl))
				}
				if status.TUN.Running {
					kvRow(c, p, "虚拟网卡", fmt.Sprintf("%s · %s", status.TUN.AdapterName, status.TUN.Subnet))
					kvRow(c, p, "网卡传输单元", fmt.Sprintf("%d B（分段 %d B）", status.TUN.MTU, status.TUN.TCPMSS))
					kvRow(c, p, "网卡收发", fmt.Sprintf("↑ %d / ↓ %d 包", status.TUN.TXPackets, status.TUN.RXPackets))
					kvRow(c, p, "网卡错误/无路由", fmt.Sprintf("发 %d / 收 %d / 无路 %d", status.TUN.TXErrors, status.TUN.RXErrors, status.TUN.DroppedNoRoute))
					if status.TUN.DroppedSpoofedTX > 0 || status.TUN.DroppedSpoofedRX > 0 || status.TUN.DroppedOversized > 0 {
						kvRow(c, p, "网卡丢弃", fmt.Sprintf("伪发 %d / 伪收 %d / 超大 %d", status.TUN.DroppedSpoofedTX, status.TUN.DroppedSpoofedRX, status.TUN.DroppedOversized))
					}
				}
				if status.SigErrors > 0 {
					kvRow(c, p, "签名异常", fmt.Sprintf("%d", status.SigErrors))
				}
			})
		})

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "轮换密钥").Height(28).Disabled(st.VLAN.Busy).Clicked() {
				st.RekeyVLAN()
			}
			ui.Spacer(c)
			if ui.Button(c, "打开设置").Height(28).Clicked() {
				st.OpenVLANSettings()
			}
		})
	})
}
