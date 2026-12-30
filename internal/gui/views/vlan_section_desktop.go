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

func renderExperimentalVLANCard(acc *ui.AccordionParts, st *store.AppStore, _ *theme.Palette) {
	// Risk confirmation dialog before first enable or enabling _vlan auto mode.
	riskOpenSig := ui.NewSignal(st.VLAN.RiskDialogOpen)
	syncSignal(st, riskOpenSig, func() bool { return st.VLAN.RiskDialogOpen })
	ui.Watch(riskOpenSig.Get, func(open, prev bool) {
		if prev && !open && st.VLAN.RiskDialogOpen {
			st.CancelVLANRisk()
			st.Bump()
		}
	})
	title := "开启实验性虚拟局域网？"
	msg := "此功能仅供 2–4 人自建可控服务器进行轻量联机测试，请勿在第三方公共服务器使用。\n\n" +
		"• 开关仅对本机生效，不会保存到服务器；同频道成员需各自开启。\n" +
		"• 虚拟网卡需要管理员权限与官方签名的 wintun.dll，不会自动联网下载。\n" +
		"• 大包高吞吐模式默认关闭，仅用于自建服对比测试。\n\n是否已知晓上述风险并继续？"
	ui.AlertDialog(riskOpenSig, title, msg,
		ui.AlertButton{Label: "取消", OnClick: func() {
			st.CancelVLANRisk()
			st.Bump()
		}},
		ui.AlertButton{Label: "我已知晓并继续", OnClick: func() {
			st.ConfirmVLANRisk()
			st.Bump()
		}},
	)

	// Separate privacy risk dialog before first opt-in to P2P direct connections.
	p2pRiskOpenSig := ui.NewSignal(st.VLAN.P2PRiskDialogOpen)
	syncSignal(st, p2pRiskOpenSig, func() bool { return st.VLAN.P2PRiskDialogOpen })
	ui.Watch(p2pRiskOpenSig.Get, func(open, prev bool) {
		if prev && !open && st.VLAN.P2PRiskDialogOpen {
			st.CancelVLANP2PRisk()
			st.Bump()
		}
	})
	p2pRiskTitle := "开启点对点直连？"
	p2pRiskMsg := "• IP 地址可见性：开启后，您的公网和局域网 IP 地址会告知同一 _vlan 频道内同样开启此功能的成员，以便尝试建立直连。请仅在信任的好友频道中使用。\n\n" +
		"• 并非所有网络均可直连：受宽带运营商与路由器环境限制，部分网络下直连可能失败，届时会自动回退到服务器转发，不影响正常通话与联机。\n\n" +
		"• 仅保存在本机：此开关不会写入服务器；关闭开关或离开 _vlan 频道后立即断开直连。"
	ui.AlertDialog(p2pRiskOpenSig, p2pRiskTitle, p2pRiskMsg,
		ui.AlertButton{Label: "取消", OnClick: func() {
			st.CancelVLANP2PRisk()
			st.Bump()
		}},
		ui.AlertButton{Label: "已知晓风险并开启", OnClick: func() {
			st.ConfirmVLANP2PRisk()
			st.Bump()
		}},
	)

	expandedSig := ui.NewSignal(st.VLAN.Expanded)
	syncSignal(st, expandedSig, func() bool { return st.VLAN.Expanded })
	ui.Watch(expandedSig.Get, func(open, _ bool) {
		if open != st.VLAN.Expanded {
			st.VLAN.Expanded = open
			st.Bump()
		}
	})

	badgeFn := func() (string, s.Color, s.Color) {
		p := pal(st)
		status := st.VLAN.Status
		switch {
		case !status.Supported:
			return "不支持", p.TextMuted, p.Elevated
		case status.Enabled && status.TUN.Running:
			return fmt.Sprintf("已连接 · %d 人", len(status.Peers)), p.Talking, p.TalkingSoft
		case status.Enabled:
			return fmt.Sprintf("已开启 · %d 人", len(status.Peers)), p.Accent, p.AccentSoft
		default:
			return "未开启", p.TextMuted, p.Elevated
		}
	}

	audioCollapsibleCard(acc, st, "实验性虚拟局域网",
		func() string { return "仅用于 2–4 人自建可控服务器轻量联机，默认关闭。" },
		badgeFn,
		expandedSig,
		func() {
			ui.Show(revBool(st, func() bool { return !st.VLAN.Status.Supported }), func() {
				ui.Text("当前平台不支持实验性虚拟局域网。").
					Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			}, func() {
				// Local-only toggle + _vlan channel condition (both must hold)
				prefSwitchRow(st,
					"启用虚拟局域网",
					"仅当此开关开启且所在频道名称以 _vlan 结尾时才会运行；关闭此开关或离开该频道时立即停止。",
					func() bool { return st.VLAN.Config.AutoEnableOnVLANChannel },
					func(on bool) { st.SetVLANEnabled(on) },
				)

				ui.Column().Style(s.Gap(6)).Children(func() {
					localBadge := func() (string, s.Color, s.Color) {
						p := pal(st)
						if st.VLAN.Config.AutoEnableOnVLANChannel {
							return "本地开关：已开启", p.Talking, p.TalkingSoft
						}
						return "本地开关：未开启", p.TextMuted, p.Elevated
					}
					chBadge := func() (string, s.Color, s.Color) {
						p := pal(st)
						status := st.VLAN.Status
						if status.Connected && status.CurrentChannelName != "" {
							if status.CurrentChannelIsVLAN {
								return "频道条件：“" + status.CurrentChannelName + "”符合 _vlan", p.Talking, p.TalkingSoft
							}
							return "频道条件：“" + status.CurrentChannelName + "”不以 _vlan 结尾", p.TextMuted, p.Elevated
						}
						return "频道条件：未连接", p.TextMuted, p.Elevated
					}
					ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(func() string { txt, _, _ := localBadge(); return txt }).Style(
							s.FontSize(11.5), s.FontWeight(500),
							s.TextColor(func() s.Color { _, c, _ := localBadge(); return c }),
							s.Padding(3, 10), s.Radius(999),
							s.Background(func() s.Color { _, _, bg := localBadge(); return bg }),
						)
						ui.Text(func() string { txt, _, _ := chBadge(); return txt }).Style(
							s.FontSize(11.5), s.FontWeight(500),
							s.TextColor(func() s.Color { _, c, _ := chBadge(); return c }),
							s.Padding(3, 10), s.Radius(999),
							s.Background(func() s.Color { _, _, bg := chBadge(); return bg }),
						)
					})
					ui.Text("此开关仅保存在本机，不会写入服务器；同频道好友需各自开启后才会互通。").
						Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
				})

				// Runtime utility buttons (no manual enable/disable)
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Show(revBool(st, func() bool { return st.VLAN.Status.Enabled }), func() {
						ui.Button("轮换密钥").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
							st.RekeyVLAN()
							st.Bump()
						})
					})
					ui.Button("刷新状态").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
						st.RefreshVLANStatus()
						st.Bump()
					})
				})

				// Opt-in direct connection switch + collapsed advanced options
				prefSwitchRow(st,
					"优先点对点直连（实验性）",
					"在 _vlan 频道内尝试与好友建立直连通道，以降低延迟并提升游戏联机与屏幕共享流畅度；无法直连时自动回退服务器转发。",
					func() bool { return st.VLAN.Config.P2PEnabled },
					func(on bool) { st.SetVLANP2PEnabled(on) },
				)
				p2pAdvOpenSig := ui.NewSignal(st.VLAN.P2PAdvancedOpen)
				syncSignal(st, p2pAdvOpenSig, func() bool { return st.VLAN.P2PAdvancedOpen })
				ui.Watch(p2pAdvOpenSig.Get, func(open, _ bool) {
					if open != st.VLAN.P2PAdvancedOpen {
						st.VLAN.P2PAdvancedOpen = open
						st.Bump()
					}
				})
				p2pProbeSig := ui.NewSignal(st.VLAN.P2PCustomSTUNInput)
				syncSignal(st, p2pProbeSig, func() string { return st.VLAN.P2PCustomSTUNInput })
				ui.Collapsible("高级连接选项", p2pAdvOpenSig, func() {
					ui.Column().Style(s.Gap(10), s.Padding(8, 0, 0, 0)).Children(func() {
						prefSwitchRow(st,
							"允许使用公网地址探测服务",
							"默认开启。关闭后仅尝试局域网与 IPv6 直连，不访问任何外部探测服务器。",
							func() bool { return st.VLAN.Config.P2PEnableSTUN },
							func(on bool) { st.SetVLANP2PEnableSTUN(on) },
						)
						prefSwitchRow(st,
							"允许路由器自动端口映射",
							"默认开启。尝试向所在路由器申请临时端口映射，关闭后仍可尝试其他直连方式。",
							func() bool { return st.VLAN.Config.P2PEnableUPnP },
							func(on bool) { st.SetVLANP2PEnableUPnP(on) },
						)
						ui.Column().Style(s.Gap(6)).Children(func() {
							ui.Text("自定义探测服务器地址").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
							ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
									ui.TextInput(p2pProbeSig).
										Placeholder("留空使用内置默认，多个地址用逗号分隔").
										OnChange(func() {
											st.VLAN.P2PCustomSTUNInput = p2pProbeSig.Peek()
											st.Bump()
										}).
										Style(s.Width(s.Percent(100)))
								})
								ui.Button("保存探测地址").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
									st.VLAN.P2PCustomSTUNInput = p2pProbeSig.Peek()
									st.SaveVLANP2PCustomSTUN(st.VLAN.P2PCustomSTUNInput)
									st.Bump()
								})
							})
						})
					})
				})

				ui.Divider()

				// Fixed optimal preset summary
				ui.Text(revStr(st, func() string {
					cfg := st.VLAN.Config
					bpsKB := cfg.FixedBytesPerSec / 1024
					if bpsKB <= 0 {
						bpsKB = 200
					}
					return fmt.Sprintf("内置优化参数：传输单元 %d 字节 · %d 包/秒 · %d KB/秒 · 最多 %d 人",
						maxInt(cfg.FixedMTU, 1280), maxInt(cfg.FixedPPS, 250), bpsKB, maxInt(cfg.FixedMaxNodes, 4))
				})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))

				// Opt-in high-throughput jumbo mode (default false)
				prefSwitchRow(st,
					"高吞吐模式（仅限自建服对比测试）",
					"默认关闭。开启后单包吞吐约翻倍，两端开关必须一致；常规语音与私聊保持不变。",
					func() bool { return st.VLAN.Config.AllowJumbo },
					func(on bool) { st.SetVLANAllowJumbo(on) },
				)
				ui.Show(revBool(st, func() bool { return st.VLAN.Config.AllowJumbo }), func() {
					ui.Text("提示：已开启高吞吐模式，仅限自建服对比测试，请确保同频道两端同时开启或关闭。").
						Style(
							s.FontSize(12),
							fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }),
							s.Padding(8, 12), s.Radius(8),
							bgColor(st, func(p *theme.Palette) s.Color { return p.DangerSoft }),
						)
				})

				// Optional LAN-discovery broadcast port allowlist (default empty = deny all)
				portsSig := ui.NewSignal(st.VLAN.BroadcastPortsInput)
				syncSignal(st, portsSig, func() string { return st.VLAN.BroadcastPortsInput })
				ui.Column().Style(s.Gap(6)).Children(func() {
					ui.Text("局域网发现端口（可选，默认全部拒绝）").Style(s.FontSize(13), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))
					ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
							ui.TextInput(portsSig).
								Placeholder("留空拒绝全部广播，例如 4445,27015").
								OnChange(func() {
									st.VLAN.BroadcastPortsInput = portsSig.Peek()
									st.Bump()
								}).
								Style(s.Width(s.Percent(100)))
						})
						ui.Button("保存端口").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
							st.VLAN.BroadcastPortsInput = portsSig.Peek()
							st.SaveVLANBroadcastPorts(st.VLAN.BroadcastPortsInput)
							st.Bump()
						})
					})
				})

				ui.Divider()

				// Windows L3 virtual network adapter section
				renderVLANTUNSection(st)

				// Warnings & feedback
				warnings := ui.NewMemoFunc(func() []string {
					if st.Revision != nil {
						st.Revision.Get()
					}
					return st.VLAN.Status.Warnings
				}, nil)
				ui.For(warnings, func(w string) string { return w }, func(w string) {
					ui.Text(w).Style(
						s.FontSize(12),
						fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }),
						s.Padding(8, 12), s.Radius(8),
						bgColor(st, func(p *theme.Palette) s.Color { return p.WhisperSoft }),
					)
				})

				ui.Show(revBool(st, func() bool {
					return strings.TrimSpace(st.VLAN.LastError) != "" || strings.TrimSpace(st.VLAN.Status.LastError) != ""
				}), func() {
					ui.Text(revStr(st, func() string {
						if msg := strings.TrimSpace(st.VLAN.LastError); msg != "" {
							return msg
						}
						return strings.TrimSpace(st.VLAN.Status.LastError)
					})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }))
				})

				ui.Show(revBool(st, func() bool {
					return strings.TrimSpace(st.VLAN.Notice) != "" || strings.TrimSpace(st.VLAN.Status.Notice) != ""
				}), func() {
					ui.Text(revStr(st, func() string {
						if note := strings.TrimSpace(st.VLAN.Notice); note != "" {
							return note
						}
						return strings.TrimSpace(st.VLAN.Status.Notice)
					})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
				})

				// Active status & ordered peer list
				ui.Show(revBool(st, func() bool {
					return st.VLAN.Status.Enabled || len(st.VLAN.Status.Peers) > 0
				}), func() {
					ui.Divider()
					renderVLANPeerSummary(st)
				})
			})
		},
	)
}

func renderVLANTUNSection(st *store.AppStore) {
	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Text("虚拟网卡").Style(s.FontSize(13.5), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }))

		ui.Show(revBool(st, func() bool { return !st.VLAN.Status.TUNSupported }), func() {
			ui.Text("当前构建未包含 Windows 虚拟网卡驱动支持，请使用带实验构建标签的桌面版本。").
				Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		}, func() {
			elevBadge := func() (string, s.Color, s.Color) {
				p := pal(st)
				if st.VLAN.Status.TUNElevated {
					return "管理员权限：已就绪", p.Talking, p.TalkingSoft
				}
				return "管理员权限：未提权", p.Danger, p.DangerSoft
			}
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { txt, _, _ := elevBadge(); return txt }).Style(
					s.FontSize(11.5), s.FontWeight(500),
					s.TextColor(func() s.Color { _, c, _ := elevBadge(); return c }),
					s.Padding(3, 10), s.Radius(999),
					s.Background(func() s.Color { _, _, bg := elevBadge(); return bg }),
				)
				ui.Text(revStr(st, func() string {
					if st.VLAN.Status.TUNEmbedded {
						return "已内置驱动"
					}
					return "外部 wintun.dll"
				})).Style(
					s.FontSize(11.5), s.FontWeight(500),
					fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }),
					s.Padding(3, 10), s.Radius(999),
					bgColor(st, func(p *theme.Palette) s.Color { return p.Elevated }),
				)
			})

			ui.Show(revBool(st, func() bool { return !st.VLAN.Status.TUNElevated }), func() {
				ui.Text(revStr(st, func() string {
					if st.RelaunchElevated != nil {
						return "启动虚拟网卡需要管理员权限，点击下方按钮将以管理员权限重新启动客户端。"
					}
					return "启动虚拟网卡需要管理员权限，请以管理员身份重新启动客户端。"
				})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))
			})

			ui.Show(revBool(st, func() bool { return st.VLAN.Status.TUNEmbedded }), func() {
				ui.Text("驱动已内置于程序，启用时会自动释放并校验签名到配置目录。").
					Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
			}, func() {
				pathSig := ui.NewSignal(st.VLAN.WintunPathInput)
				syncSignal(st, pathSig, func() string { return st.VLAN.WintunPathInput })
				shaSig := ui.NewSignal(st.VLAN.WintunSHA256Input)
				syncSignal(st, shaSig, func() string { return st.VLAN.WintunSHA256Input })

				ui.Text("请准备官方签名的 wintun.dll（不会自动联网下载）。").
					Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
						ui.TextInput(pathSig).
							Placeholder("留空则自动查找程序目录或系统目录的 wintun.dll").
							OnChange(func() {
								st.VLAN.WintunPathInput = pathSig.Peek()
								st.Bump()
							}).
							Style(s.Width(s.Percent(100)))
					})
					ui.Show(revBool(st, func() bool { return st.OpenFileDialog != nil }), func() {
						ui.Button("选择文件").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
							if st.OpenFileDialog == nil {
								return
							}
							if path, err := st.OpenFileDialog("选择 wintun.dll", []string{"dll"}); err == nil && strings.TrimSpace(path) != "" {
								st.VLAN.WintunPathInput = path
								st.SaveVLANWintunOptions()
								st.Bump()
							}
						})
					})
				})
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
						ui.TextInput(shaSig).
							Placeholder("可选：输入 SHA-256 校验值以固定驱动版本").
							OnChange(func() {
								st.VLAN.WintunSHA256Input = shaSig.Peek()
								st.Bump()
							}).
							Style(s.Width(s.Percent(100)))
					})
					ui.Button("保存驱动设置").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
						st.VLAN.WintunPathInput = pathSig.Peek()
						st.VLAN.WintunSHA256Input = shaSig.Peek()
						st.SaveVLANWintunOptions()
						st.Bump()
					})
				})
			})

			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button(revStr(st, func() string {
					if st.VLAN.Inspecting {
						return "校验中…"
					}
					return "校验驱动"
				})).Style(s.Height(32)).Disabled(revBool(st, func() bool {
					return st.VLAN.Inspecting || st.VLAN.Busy
				})).OnClick(func() {
					st.InspectVLANWintun()
					st.Bump()
				})

				ui.Show(revBool(st, func() bool { return st.VLAN.Status.TUN.Running }), func() {
					ui.Button("停止虚拟网卡").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
						st.StopVLANTUN()
						st.Bump()
					})
				}, func() {
					ui.Show(revBool(st, func() bool { return !st.VLAN.Status.TUNElevated && st.RelaunchElevated != nil }), func() {
						ui.PrimaryButton("以管理员权限重启").Style(s.Height(32)).Disabled(revBool(st, func() bool { return st.VLAN.Busy })).OnClick(func() {
							st.StartVLANTUN()
							st.Bump()
						})
					}, func() {
						ui.PrimaryButton("启动虚拟网卡").Style(s.Height(32)).Disabled(revBool(st, func() bool {
							return st.VLAN.Busy || !st.VLAN.Status.Enabled || !st.VLAN.Status.TUNElevated
						})).OnClick(func() {
							st.StartVLANTUN()
							st.Bump()
						})
					})
				})
			})

			ui.Show(revBool(st, func() bool { return st.VLAN.WintunInspected }), func() {
				ui.Show(revBool(st, func() bool { return st.VLAN.WintunInfo.Error != "" }), func() {
					ui.Text(revStr(st, func() string {
						return "驱动校验未通过：" + st.VLAN.WintunInfo.Error
					})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.Danger }))
				}, func() {
					ui.Text(revStr(st, func() string {
						info := st.VLAN.WintunInfo
						sigLabel := "签名未通过"
						if info.AuthenticodeValid {
							sigLabel = "签名已通过"
						}
						shaShort := info.SHA256
						if len(shaShort) > 16 {
							shaShort = shaShort[:16] + "…"
						}
						return fmt.Sprintf("校验结果：%s · SHA-256 %s", sigLabel, shaShort)
					})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.Talking }))
				})
			})
		})
	})
}

func renderVLANPeerSummary(st *store.AppStore) {
	peers := ui.NewMemoFunc(func() []service.VLANPeerDTO {
		if st.Revision != nil {
			st.Revision.Get()
		}
		return st.VLAN.Status.Peers
	}, nil)

	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Text(revStr(st, func() string {
			status := st.VLAN.Status
			ownIP := status.OwnVIP
			if ownIP == "" {
				ownIP = "分配中"
			}
			return fmt.Sprintf("本机地址：%s · 纪元 %d · 发送 %d / 接收 %d · 丢弃 %d",
				ownIP, status.OwnEpoch, status.TXPackets, status.RXPackets, status.DroppedTotal)
		})).Style(s.FontSize(12.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary }))

		ui.Show(revBool(st, func() bool { return st.VLAN.Status.TUN.Running }), func() {
			ui.Text(revStr(st, func() string {
				tun := st.VLAN.Status.TUN
				return fmt.Sprintf("网卡：%s · %s · 发出 %d / 收到 %d",
					tun.AdapterName, tun.Subnet, tun.TXPackets, tun.RXPackets)
			})).Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		})

		ui.Show(func() bool { return len(peers.Get()) == 0 }, func() {
			ui.Text("暂无同频道已连接成员，等待其他成员开启后自动建立连接。").
				Style(s.FontSize(12), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
		}, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.For(peers, func(peer service.VLANPeerDTO) string {
					return fmt.Sprintf("%d-%s", peer.ClientID, peer.VIP)
				}, func(peer service.VLANPeerDTO) {
					livePeer := func() service.VLANPeerDTO {
						if st.Revision != nil {
							st.Revision.Get()
						}
						for _, cur := range st.VLAN.Status.Peers {
							if cur.ClientID == peer.ClientID && cur.VIP == peer.VIP {
								return cur
							}
						}
						return peer
					}
					ui.Row().Key(fmt.Sprintf("vlan-peer-%d-%s", peer.ClientID, peer.VIP)).Style(
						s.Gap(8), s.Padding(8, 10), s.Radius(8),
						bgColor(st, func(p *theme.Palette) s.Color { return p.Elevated }),
						s.BorderWidth(1), bdColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle }),
						s.Align(s.Center),
					).Children(func() {
						ui.Text(revStr(st, func() string {
							cur := livePeer()
							if cur.VIP != "" {
								return cur.VIP
							}
							return fmt.Sprintf("成员 #%d", cur.ClientID)
						})).Style(s.FontSize(12.5), s.FontWeight(500), fgColor(st, func(p *theme.Palette) s.Color { return p.Text }), s.Grow(1))
						ui.Text(revStr(st, func() string {
							if livePeer().Jumbo {
								return "高吞吐大包"
							}
							return "标准分片"
						})).Style(s.FontSize(11.5), fgColor(st, func(p *theme.Palette) s.Color { return p.TextMuted }))
						ui.Show(revBool(st, func() bool {
							_, _, _, show := vlanSettingsPeerPathMeta(pal(st), st.VLAN.Status, livePeer())
							return show
						}), func() {
							pathMeta := func() (string, s.Color, s.Color) {
								lbl, c, bg, _ := vlanSettingsPeerPathMeta(pal(st), st.VLAN.Status, livePeer())
								return lbl, c, bg
							}
							ui.Text(func() string { lbl, _, _ := pathMeta(); return lbl }).Style(
								s.FontSize(11), s.FontWeight(500),
								s.TextColor(func() s.Color { _, c, _ := pathMeta(); return c }),
								s.Padding(2, 7), s.Radius(999),
								s.Background(func() s.Color { _, _, bg := pathMeta(); return bg }),
							)
						})
						ui.Text(revStr(st, func() string {
							if livePeer().Established {
								return "已连通"
							}
							return "握手中"
						})).Style(
							s.FontSize(11.5), s.FontWeight(500),
							s.TextColor(func() s.Color {
								p := pal(st)
								if livePeer().Established {
									return p.Talking
								}
								return p.TextMuted
							}),
						)
					})
				})
			})
		})
	})
}

func vlanSettingsPeerPathMeta(p *theme.Palette, status service.VLANStatusResp, peer service.VLANPeerDTO) (string, s.Color, s.Color, bool) {
	switch peer.PathMode {
	case "p2p_lan":
		return "局域网直连", p.Talking, p.TalkingSoft, true
	case "p2p_v6", "p2p_udp":
		return "直连", p.Talking, p.TalkingSoft, true
	}
	if !status.P2PEnabled {
		return "", p.TextMuted, p.Elevated, false
	}
	switch peer.P2PState {
	case "gathering", "signaling", "ready_wait", "punching", "verifying", "rebinding":
		return "连接尝试中", p.Accent, p.AccentSoft, true
	default:
		return "兼容转发", p.Away, p.AwaySoft, true
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
