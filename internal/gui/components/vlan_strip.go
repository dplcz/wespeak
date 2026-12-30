package components

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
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

func vlanQualityMeta(p *theme.Palette, status service.VLANStatusResp) (label string, dot s.Color, soft s.Color) {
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

func isDirectPathMode(mode string) bool {
	return mode == "p2p_lan" || mode == "p2p_v6" || mode == "p2p_udp"
}

func vlanPeerPathMeta(p *theme.Palette, status service.VLANStatusResp, peer service.VLANPeerDTO) (label string, fg s.Color, bg s.Color, show bool) {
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

func vlanP2PStripSummary(p *theme.Palette, status service.VLANStatusResp) (label string, fg s.Color, bg s.Color, show bool) {
	if !status.P2PEnabled {
		return "", p.TextMuted, p.Elevated, false
	}
	var established, direct int
	for _, peer := range status.Peers {
		if !peer.Established {
			continue
		}
		established++
		if isDirectPathMode(peer.PathMode) {
			direct++
		}
	}
	if established == 0 || direct == 0 {
		return "", p.TextMuted, p.Elevated, false
	}
	if direct == established {
		return "直连", p.Talking, p.TalkingSoft, true
	}
	return "混合转发", p.Accent, p.AccentSoft, true
}

func hasFallbackP2PPeer(status service.VLANStatusResp) bool {
	if !status.P2PEnabled {
		return false
	}
	for _, peer := range status.Peers {
		if !peer.Established || isDirectPathMode(peer.PathMode) {
			continue
		}
		switch peer.P2PState {
		case "gathering", "signaling", "ready_wait", "punching", "verifying", "rebinding":
			continue
		default:
			return true
		}
	}
	return false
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
func VLANTopBarBadge(st *store.AppStore, p *theme.Palette, chName string) {
	_ = p
	ui.Show(func() bool {
		st.Revision.Get()
		status := st.VLAN.Status
		if !status.Supported {
			return false
		}
		return status.Enabled || isVLANChannelName(chName)
	}, func() {
		btn := ui.ButtonBase().Key("vlan-topbar-badge").Style(
			s.Padding(2, 8),
			s.Radius(999),
			s.Background(func() s.Color {
				st.Revision.Get()
				_, _, bg := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
				return bg
			}),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
		).Tooltip("查看虚拟局域网状态与通道质量").Label("虚拟局域网状态")
		btn.Children(func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Box().Style(
					s.Width(6),
					s.Height(6),
					s.Radius(3),
					s.Background(func() s.Color {
						st.Revision.Get()
						_, col, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
						return col
					}),
					s.NoShrink(true),
				)
				ui.Text(func() string {
					st.Revision.Get()
					if st.PhoneMode {
						return "VLAN"
					}
					status := st.VLAN.Status
					if vlanTUNNotRunning(status) {
						return "VLAN · 网卡未启动"
					}
					if status.Enabled {
						if status.AvgRTTMs > 0 {
							return fmt.Sprintf("VLAN · %s", formatVLANRTT(status.AvgRTTMs))
						}
						return fmt.Sprintf("VLAN · %d 人", len(status.Peers))
					}
					return "VLAN · 未开启"
				}).Style(
					s.FontSize(func() float32 {
						st.Revision.Get()
						if st.PhoneMode {
							return 10.5
						}
						return 11
					}),
					s.FontWeight(func() s.Weight {
						st.Revision.Get()
						if st.PhoneMode {
							return 600
						}
						return 500
					}),
					s.FontFeatures("tnum"),
					s.TextColor(func() s.Color {
						st.Revision.Get()
						_, col, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
						return col
					}),
					s.SingleLine(true),
				)
			})
		})
		btn.OnClick(func() {
			st.VLAN.PopoverOpen = !st.VLAN.PopoverOpen
			if st.VLAN.PopoverOpen {
				st.RefreshVLANStatus()
			}
			st.Bump()
		})
	})
}

type vlanStripMode struct {
	caseKind    int // 0=hidden, 1=disabled, 2=noTUN, 3=active
	elevated    bool
	hasRelaunch bool
}

// VLANChannelStrip renders the in-channel reminder and live channel-quality strip
// right below the top bar whenever the user is in a _vlan channel or VLAN is running.
func VLANChannelStrip(st *store.AppStore, p *theme.Palette) {
	_ = p
	popoverOpen := overlaySyncBool(st, func() bool {
		return st.VLAN.PopoverOpen
	}, func(v bool) {
		st.VLAN.PopoverOpen = v
		st.Bump()
	})

	ui.DynamicOn(func() vlanStripMode {
		st.Revision.Get()
		if st.PhoneMode {
			return vlanStripMode{}
		}
		status := st.VLAN.Status
		if !status.Supported {
			return vlanStripMode{}
		}
		ch, hasCh := st.OwnChannel()
		isVLANCh := hasCh && isVLANChannelName(ch.Name)
		if !status.Enabled && !isVLANCh {
			return vlanStripMode{}
		}
		if !status.Enabled {
			return vlanStripMode{caseKind: 1}
		}
		if vlanTUNNotRunning(status) {
			return vlanStripMode{
				caseKind:    2,
				elevated:    status.TUNElevated,
				hasRelaunch: st.RelaunchElevated != nil,
			}
		}
		return vlanStripMode{caseKind: 3}
	}, func(mode vlanStripMode) {
		switch mode.caseKind {
		case 1:
			// Case 1: Inside a _vlan channel, but local switch is turned off.
			ui.Row().Style(
				s.Padding(6, 14),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
				s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
				s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				ui.Icon(theme.IconSignal).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					s.NoShrink(true),
				)
				ui.Text("当前频道名称以 _vlan 结尾，可启用虚拟局域网；本机开关尚未开启。").Style(
					s.FontSize(12),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
					s.Grow(1),
					s.MinWidth(0),
					s.SingleLine(true),
				)
				ui.Button("前往设置").Style(s.Height(24)).OnClick(func() {
					st.OpenVLANSettings()
					st.Bump()
				})
			})
		case 2:
			// Case 2: Enabled on a TUN-capable build, but the virtual network adapter is not running.
			msg := "已开启虚拟局域网，但虚拟网卡尚未启动。"
			if !mode.elevated {
				msg = "已开启虚拟局域网，但当前未以管理员身份运行，虚拟网卡尚未启动。"
			}
			ui.Row().Style(
				s.Padding(6, 14),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
				s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
				s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				ui.Icon(theme.IconSignal).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
					s.NoShrink(true),
				)
				ui.Text(msg).Style(
					s.FontSize(12),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
					s.Grow(1),
					s.MinWidth(0),
					s.SingleLine(true),
				)
				if !mode.elevated && mode.hasRelaunch {
					ui.PrimaryButton("以管理员权限重启").Style(s.Height(24)).Disabled(func() bool {
						st.Revision.Get()
						return st.VLAN.Busy
					}).OnClick(func() {
						st.StartVLANTUN()
						st.Bump()
					})
				} else if mode.elevated {
					ui.Button("启动虚拟网卡").Style(s.Height(24)).Disabled(func() bool {
						st.Revision.Get()
						return st.VLAN.Busy
					}).OnClick(func() {
						st.StartVLANTUN()
						st.Bump()
					})
				}
				screenShareStripButton(st)
				ui.Button("前往设置").Style(s.Height(24)).OnClick(func() {
					st.OpenVLANSettings()
					st.Bump()
				})
			})
		case 3:
			// Case 3: VLAN is actively running in this channel.
			stripColors := func() (bg, border s.Color) {
				pal := st.PaletteTokens()
				status := st.VLAN.Status
				if status.Quality == "poor" || len(status.Warnings) > 0 {
					return pal.WhisperSoft, pal.Away.Alpha(0.35)
				}
				if status.Quality == "fair" {
					return pal.AwaySoft, pal.Away.Alpha(0.3)
				}
				return pal.Base, pal.BorderSubtle
			}
			ui.Row().Style(
				s.Padding(6, 14),
				s.Gap(10),
				s.Align(s.Center),
				s.Background(func() s.Color {
					st.Revision.Get()
					bg, _ := stripColors()
					return bg
				}),
				s.BorderColor(func() s.Color {
					st.Revision.Get()
					_, bd := stripColors()
					return bd
				}),
				s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Box().Style(
						s.Width(7),
						s.Height(7),
						s.Radius(4),
						s.Background(func() s.Color {
							st.Revision.Get()
							_, col, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
							return col
						}),
						s.NoShrink(true),
					)
					ui.Text(func() string {
						st.Revision.Get()
						lbl, _, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
						return lbl
					}).Style(
						s.FontSize(11.5),
						s.FontWeight(600),
						s.TextColor(func() s.Color {
							st.Revision.Get()
							_, col, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
							return col
						}),
						s.Padding(2, 7),
						s.Radius(999),
						s.Background(func() s.Color {
							st.Revision.Get()
							_, _, bg := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
							return bg
						}),
						s.SingleLine(true),
					)
				})

				ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(func() string {
						st.Revision.Get()
						if st.VLAN.Status.OwnVIP == "" {
							return "分配中"
						}
						return st.VLAN.Status.OwnVIP
					}).Style(
						s.FontSize(12),
						s.FontWeight(500),
						s.FontFeatures("tnum"),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
						s.SingleLine(true),
					)
					ui.Text(func() string {
						st.Revision.Get()
						return fmt.Sprintf("对端 %d 人", len(st.VLAN.Status.Peers))
					}).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.SingleLine(true),
					)
					ui.Text(func() string {
						st.Revision.Get()
						return "延迟 " + formatVLANRTT(st.VLAN.Status.AvgRTTMs)
					}).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.SingleLine(true),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						_, _, _, show := vlanP2PStripSummary(st.PaletteTokens(), st.VLAN.Status)
						return show
					}, func() {
						ui.Row().Style(
							s.Gap(4),
							s.Align(s.Center),
							s.Padding(1, 6),
							s.Radius(999),
							s.Background(func() s.Color {
								st.Revision.Get()
								_, _, bg, _ := vlanP2PStripSummary(st.PaletteTokens(), st.VLAN.Status)
								return bg
							}),
							s.NoShrink(true),
						).Children(func() {
							ui.Box().Style(
								s.Width(5),
								s.Height(5),
								s.Radius(3),
								s.Background(func() s.Color {
									st.Revision.Get()
									_, col, _, _ := vlanP2PStripSummary(st.PaletteTokens(), st.VLAN.Status)
									return col
								}),
								s.NoShrink(true),
							)
							ui.Text(func() string {
								st.Revision.Get()
								lbl, _, _, _ := vlanP2PStripSummary(st.PaletteTokens(), st.VLAN.Status)
								return lbl
							}).Style(
								s.FontSize(11),
								s.FontWeight(500),
								s.TextColor(func() s.Color {
									st.Revision.Get()
									_, col, _, _ := vlanP2PStripSummary(st.PaletteTokens(), st.VLAN.Status)
									return col
								}),
								s.SingleLine(true),
							)
						})
					})
					ui.Text(func() string {
						st.Revision.Get()
						return fmt.Sprintf("丢包 %.1f%%", st.VLAN.Status.ProbeLossPct)
					}).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.SingleLine(true),
					)
					ui.Text(func() string {
						st.Revision.Get()
						return formatVLANRatePair(
							st.VLAN.Status.TXBytesPerSec+st.VLAN.Status.ScreenTXBytesPerSec,
							st.VLAN.Status.RXBytesPerSec+st.VLAN.Status.ScreenRXBytesPerSec,
						)
					}).Style(
						s.FontSize(11.5),
						s.FontFeatures("tnum"),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						s.SingleLine(true),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						return st.VLAN.Status.AllowJumbo
					}, func() {
						ui.Text("高吞吐").Style(
							s.FontSize(11),
							s.FontWeight(500),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Away })),
							s.Padding(1, 6),
							s.Radius(999),
							s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.AwaySoft })),
							s.SingleLine(true),
						)
					})
					ui.Show(func() bool {
						st.Revision.Get()
						status := st.VLAN.Status
						return st.Voice.InputMuted || status.InputMuteLocalOnly || st.Voice.OutputMuted || status.OutputMuteLocalOnly
					}, func() {
						ui.Text(func() string {
							st.Revision.Get()
							status := st.VLAN.Status
							inLocal := st.Voice.InputMuted || status.InputMuteLocalOnly
							outLocal := st.Voice.OutputMuted || status.OutputMuteLocalOnly
							if inLocal && outLocal {
								return "本机静音/闭麦"
							}
							if outLocal {
								return "本机闭麦"
							}
							return "本机静音"
						}).Style(
							s.FontSize(11),
							s.FontWeight(500),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
							s.Padding(1, 6),
							s.Radius(999),
							s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
							s.SingleLine(true),
						).Tooltip("为保持虚拟局域网连通，当前仅在本机静音麦克风或关闭扬声器，未向服务器发送静音标记")
					})
					ui.Show(func() bool {
						st.Revision.Get()
						return len(st.VLAN.Status.Warnings) > 0
					}, func() {
						ui.Text(func() string {
							st.Revision.Get()
							return fmt.Sprintf("%d 条告警", len(st.VLAN.Status.Warnings))
						}).Style(
							s.FontSize(11),
							s.FontWeight(500),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
							s.Padding(1, 6),
							s.Radius(999),
							s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.DangerSoft })),
							s.SingleLine(true),
						)
					})
				})

				detailBtn := ui.Button("监控").Style(s.Height(24))
				detailBtn.OnClick(func() {
					next := !st.VLAN.PopoverOpen
					st.VLAN.PopoverOpen = next
					if next {
						st.RefreshVLANStatus()
					}
					st.Bump()
				})
				ui.Popover(detailBtn, popoverOpen, func(panel ui.Element) {
					VLANStatusPopoverContent(st)
				})
				screenShareStripButton(st)
				ui.Button("设置").Style(s.Height(24)).OnClick(func() {
					st.OpenVLANSettings()
					st.Bump()
				})
			})
		}
	})
}

type vlanPopMode struct {
	caseKind    int // 0=disabled, 1=noTUN, 2=active
	elevated    bool
	hasRelaunch bool
}

// VLANStatusPopoverContent displays detailed live VLAN channel quality, RTT history,
// per-peer latency/loss, warnings, and virtual adapter stats.
func VLANStatusPopoverContent(st *store.AppStore) {
	detailsOpen := overlaySyncBool(st, func() bool {
		return st.VLAN.DetailsOpen
	}, func(v bool) {
		st.VLAN.DetailsOpen = v
		st.Bump()
	})

	ui.Column().Style(s.Width(330), s.Padding(10), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("虚拟局域网通道").Style(
				s.FontSize(14),
				s.FontWeight(s.Bold),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
				s.Grow(1),
			)
			ui.Text(func() string {
				st.Revision.Get()
				qLabel, _, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
				return qLabel
			}).Style(
				s.FontSize(11.5),
				s.FontWeight(600),
				s.TextColor(func() s.Color {
					st.Revision.Get()
					_, qCol, _ := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
					return qCol
				}),
				s.Padding(2, 8),
				s.Radius(999),
				s.Background(func() s.Color {
					st.Revision.Get()
					_, _, qBG := vlanQualityMeta(st.PaletteTokens(), st.VLAN.Status)
					return qBG
				}),
			)
		})

		ui.DynamicOn(func() vlanPopMode {
			st.Revision.Get()
			status := st.VLAN.Status
			if !status.Enabled {
				return vlanPopMode{caseKind: 0}
			}
			if vlanTUNNotRunning(status) {
				return vlanPopMode{
					caseKind:    1,
					elevated:    status.TUNElevated,
					hasRelaunch: st.RelaunchElevated != nil,
				}
			}
			return vlanPopMode{caseKind: 2}
		}, func(mode vlanPopMode) {
			switch mode.caseKind {
			case 0:
				ui.Text("仅当本地开关已开启且当前频道名称以 _vlan 结尾时才会运行。").Style(
					s.FontSize(12),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
				)
				ui.PrimaryButton("打开虚拟局域网设置").Style(s.Height(30)).OnClick(func() {
					st.OpenVLANSettings()
					st.Bump()
				})
			case 1:
				msg := "虚拟网卡尚未启动，启动后即可查看通道状态与统计。"
				if !mode.elevated {
					msg = "当前未以管理员身份运行，虚拟网卡未启动；启动后即可查看通道状态与统计。"
				}
				ui.Text(msg).Style(
					s.FontSize(12),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
				)
				ui.Show(func() bool {
					st.Revision.Get()
					return strings.TrimSpace(st.VLAN.LastError) != "" || strings.TrimSpace(st.VLAN.Status.LastError) != ""
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						if m := strings.TrimSpace(st.VLAN.LastError); m != "" {
							return m
						}
						return strings.TrimSpace(st.VLAN.Status.LastError)
					}).Style(
						s.FontSize(11.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
					)
				})
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					if !mode.elevated && mode.hasRelaunch {
						ui.PrimaryButton("以管理员权限重启").Style(s.Height(30)).Disabled(func() bool {
							st.Revision.Get()
							return st.VLAN.Busy
						}).OnClick(func() {
							st.StartVLANTUN()
							st.Bump()
						})
					} else if mode.elevated {
						ui.PrimaryButton("启动虚拟网卡").Style(s.Height(30)).Disabled(func() bool {
							st.Revision.Get()
							return st.VLAN.Busy
						}).OnClick(func() {
							st.StartVLANTUN()
							st.Bump()
						})
					}
					ui.Button("打开虚拟局域网设置").Style(s.Height(30)).OnClick(func() {
						st.OpenVLANSettings()
						st.Bump()
					})
				})
			case 2:
				// 3 headline metrics reusing netMetricBox styling
				ui.Box().Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(8)).Children(func() {
					netMetricBox(st, "平均延迟", func() string {
						st.Revision.Get()
						return formatVLANRTT(st.VLAN.Status.AvgRTTMs)
					})
					netMetricBox(st, "探测丢包", func() string {
						st.Revision.Get()
						return fmt.Sprintf("%.1f%%", st.VLAN.Status.ProbeLossPct)
					})
					netMetricBox(st, "实时流量", func() string {
						st.Revision.Get()
						vs := st.VLAN.Status
						return theme.FormatBandwidth(vs.TXBytesPerSec + vs.RXBytesPerSec + vs.ScreenTXBytesPerSec + vs.ScreenRXBytesPerSec)
					})
				})

				// RTT trend sparkline reusing renderLatencySparkline
				ui.Column().Style(s.Gap(4)).Children(func() {
					ui.Row().Children(func() {
						ui.Text("近期通道延迟变化").Style(
							s.FontSize(11.5),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
							s.Grow(1),
						)
						ui.Show(func() bool {
							st.Revision.Get()
							return st.VLAN.Status.MaxRTTMs > 0
						}, func() {
							ui.Text(func() string {
								st.Revision.Get()
								return fmt.Sprintf("峰值 %.0f ms", math.Round(st.VLAN.Status.MaxRTTMs))
							}).Style(
								s.FontSize(11),
								s.FontFeatures("tnum"),
								s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
							)
						})
					})
					renderLatencySparkline(st, func() []float64 {
						return st.VLAN.RTTHistory
					})
				})

				// Warnings / admin notice
				ui.For(func() []string {
					st.Revision.Get()
					return st.VLAN.Status.Warnings
				}, func(w string) string {
					return w
				}, func(w string) {
					ui.Text(w).Style(
						s.FontSize(11.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
						s.Padding(6, 10),
						s.Radius(8),
						s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.WhisperSoft })),
					)
				})
				ui.Show(func() bool {
					st.Revision.Get()
					status := st.VLAN.Status
					return st.Voice.InputMuted || status.InputMuteLocalOnly || st.Voice.OutputMuted || status.OutputMuteLocalOnly
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						status := st.VLAN.Status
						inLocal := st.Voice.InputMuted || status.InputMuteLocalOnly
						outLocal := st.Voice.OutputMuted || status.OutputMuteLocalOnly
						if inLocal && outLocal {
							return "已在本机静音麦克风并关闭扬声器（为保持虚拟局域网连通，未向服务器发送静音标记）。"
						}
						if outLocal {
							return "已在本机关闭扬声器（为保持虚拟局域网连通，未向服务器发送静音标记）。"
						}
						return "已在本机静音麦克风（为保持虚拟局域网连通，未向服务器发送静音标记）。"
					}).Style(
						s.FontSize(11.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
						s.Padding(6, 10),
						s.Radius(8),
						s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
					)
				})

				// Per-peer live list (sorted by service)
				ui.Column().Style(s.Gap(4)).Children(func() {
					ui.Text(func() string {
						st.Revision.Get()
						return fmt.Sprintf("同频道对端（%d 人）", len(st.VLAN.Status.Peers))
					}).Style(
						s.FontSize(11.5),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
					ui.Show(func() bool {
						st.Revision.Get()
						return len(st.VLAN.Status.Peers) == 0
					}, func() {
						ui.Text("暂无已连通对端，等待同频道成员开启。").Style(
							s.FontSize(12),
							s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
						)
					}, func() {
						ui.For(func() []service.VLANPeerDTO {
							st.Revision.Get()
							return st.VLAN.Status.Peers
						}, func(peer service.VLANPeerDTO) string {
							return fmt.Sprintf("%d-%s", peer.ClientID, peer.VIP)
						}, func(peer service.VLANPeerDTO) {
							cid, vipKey := peer.ClientID, peer.VIP
							curPeer := func() service.VLANPeerDTO {
								for _, cand := range st.VLAN.Status.Peers {
									if cand.ClientID == cid && cand.VIP == vipKey {
										return cand
									}
								}
								return peer
							}
							ui.Row().Key(fmt.Sprintf("vlan-pop-peer-%d-%s", cid, vipKey)).Style(
								s.Gap(6),
								s.Padding(6, 8),
								s.Radius(7),
								s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
								s.BorderWidth(1),
								s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
								s.Align(s.Center),
							).Children(func() {
								vip := vipKey
								if vip == "" {
									vip = fmt.Sprintf("成员 #%d", cid)
								}
								ui.Box().Style(
									s.Width(6),
									s.Height(6),
									s.Radius(3),
									s.Background(func() s.Color {
										st.Revision.Get()
										pal := st.PaletteTokens()
										if curPeer().Established {
											return pal.Talking
										}
										return pal.TextMuted
									}),
									s.NoShrink(true),
								)
								ui.Text(vip).Style(
									s.FontSize(12),
									s.FontWeight(500),
									s.FontFeatures("tnum"),
									s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
									s.Grow(1),
								)
								ui.Show(func() bool {
									st.Revision.Get()
									return curPeer().Jumbo
								}, func() {
									ui.Text("大包").Style(
										s.FontSize(10.5),
										s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Away })),
									)
								})
								ui.Show(func() bool {
									st.Revision.Get()
									_, _, _, show := vlanPeerPathMeta(st.PaletteTokens(), st.VLAN.Status, curPeer())
									return show
								}, func() {
									ui.Text(func() string {
										st.Revision.Get()
										lbl, _, _, _ := vlanPeerPathMeta(st.PaletteTokens(), st.VLAN.Status, curPeer())
										return lbl
									}).Style(
										s.FontSize(10.5),
										s.FontWeight(500),
										s.TextColor(func() s.Color {
											st.Revision.Get()
											_, fg, _, _ := vlanPeerPathMeta(st.PaletteTokens(), st.VLAN.Status, curPeer())
											return fg
										}),
										s.Padding(1, 6),
										s.Radius(999),
										s.Background(func() s.Color {
											st.Revision.Get()
											_, _, bg, _ := vlanPeerPathMeta(st.PaletteTokens(), st.VLAN.Status, curPeer())
											return bg
										}),
										s.SingleLine(true),
									)
								})
								ui.Text(func() string {
									st.Revision.Get()
									cur := curPeer()
									if isDirectPathMode(cur.PathMode) && cur.DirectRTTMs > 0 {
										return formatVLANRTT(float64(cur.DirectRTTMs))
									}
									return formatVLANRTT(cur.RTTMs)
								}).Style(
									s.FontSize(11.5),
									s.FontFeatures("tnum"),
									s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextSecondary })),
								)
								ui.Show(func() bool {
									st.Revision.Get()
									return curPeer().ProbeLossPct > 0
								}, func() {
									ui.Text(func() string {
										st.Revision.Get()
										return fmt.Sprintf("%.0f%%", curPeer().ProbeLossPct)
									}).Style(
										s.FontSize(11),
										s.FontFeatures("tnum"),
										s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Danger })),
									)
								})
							})
						})
					})
				})

				// Detailed counters
				ui.Collapsible("网卡与更多统计", detailsOpen, func() {
					ui.Dynamic(func() {
						st.Revision.Get()
						p := st.PaletteTokens()
						status := st.VLAN.Status
						ui.Column().Style(s.Gap(4), s.Padding(4, 0, 0, 0)).Children(func() {
							ownIP := status.OwnVIP
							if ownIP == "" {
								ownIP = "分配中"
							}
							kvRow(p, "本机地址", ownIP)
							kvRow(p, "密钥纪元", fmt.Sprintf("%d", status.OwnEpoch))
							kvRow(p, "上传速度", theme.FormatBandwidth(status.TXBytesPerSec+status.ScreenTXBytesPerSec))
							kvRow(p, "下载速度", theme.FormatBandwidth(status.RXBytesPerSec+status.ScreenRXBytesPerSec))
							kvRow(p, "累计发送", fmt.Sprintf("%d 包 · %s", status.TXPackets+status.ScreenTXPackets, theme.FormatBytes(status.TXBytes+status.ScreenTXBytes)))
							kvRow(p, "累计接收", fmt.Sprintf("%d 包 · %s", status.RXPackets+status.ScreenRXPackets, theme.FormatBytes(status.RXBytes+status.ScreenRXBytes)))
							if status.ScreenTXPackets > 0 || status.ScreenRXPackets > 0 || status.ScreenTXBytesPerSec > 0 || status.ScreenRXBytesPerSec > 0 {
								kvRow(p, "屏幕共享速率", formatVLANRatePair(status.ScreenTXBytesPerSec, status.ScreenRXBytesPerSec))
								kvRow(p, "屏幕共享累计", fmt.Sprintf("↑ %d 包 · %s  ↓ %d 包 · %s", status.ScreenTXPackets, theme.FormatBytes(status.ScreenTXBytes), status.ScreenRXPackets, theme.FormatBytes(status.ScreenRXBytes)))
							}
							kvRow(p, "异常丢弃", fmt.Sprintf("%d/s（累计 %d）", status.DroppedPerSec, status.DroppedTotal))
							kvRow(p, "解密/重放/格式", fmt.Sprintf("%d / %d / %d", status.DecryptErrors, status.ReplayDrops, status.MalformedFrames))
							kvRow(p, "分片超时/错误/限速", fmt.Sprintf("%d / %d / %d", status.FragTimeouts, status.FragErrors, status.DroppedRateLimit))
							if status.DroppedCrossChannel > 0 || status.DroppedInvalidCtrl > 0 {
								kvRow(p, "跨频道/无效控制", fmt.Sprintf("%d / %d", status.DroppedCrossChannel, status.DroppedInvalidCtrl))
							}
							if status.TUN.Running {
								kvRow(p, "虚拟网卡", fmt.Sprintf("%s · %s", status.TUN.AdapterName, status.TUN.Subnet))
								kvRow(p, "网卡传输单元", fmt.Sprintf("%d B（分段 %d B）", status.TUN.MTU, status.TUN.TCPMSS))
								kvRow(p, "网卡收发", fmt.Sprintf("↑ %d / ↓ %d 包", status.TUN.TXPackets, status.TUN.RXPackets))
								kvRow(p, "网卡错误/无路由", fmt.Sprintf("发 %d / 收 %d / 无路 %d", status.TUN.TXErrors, status.TUN.RXErrors, status.TUN.DroppedNoRoute))
								if status.TUN.DroppedSpoofedTX > 0 || status.TUN.DroppedSpoofedRX > 0 || status.TUN.DroppedOversized > 0 {
									kvRow(p, "网卡丢弃", fmt.Sprintf("伪发 %d / 伪收 %d / 超大 %d", status.TUN.DroppedSpoofedTX, status.TUN.DroppedSpoofedRX, status.TUN.DroppedOversized))
								}
							}
							if status.SigErrors > 0 {
								kvRow(p, "签名异常", fmt.Sprintf("%d", status.SigErrors))
							}
						})
					})
				})

				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Show(func() bool {
						st.Revision.Get()
						return hasFallbackP2PPeer(st.VLAN.Status)
					}, func() {
						ui.Button("重新尝试直连").Style(s.Height(28)).Disabled(func() bool {
							st.Revision.Get()
							return st.VLAN.Busy
						}).OnClick(func() {
							st.RetryVLANP2P(0)
							st.Bump()
						})
					})
					ui.Button("轮换密钥").Style(s.Height(28)).Disabled(func() bool {
						st.Revision.Get()
						return st.VLAN.Busy
					}).OnClick(func() {
						st.RekeyVLAN()
						st.Bump()
					})
					ui.Spacer()
					ui.Button("打开设置").Style(s.Height(28)).OnClick(func() {
						st.OpenVLANSettings()
						st.Bump()
					})
				})
			}
		})
	})
}
