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
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	btn := ui.ButtonBase().Key("vlan-topbar-badge").Style(s.Padding(2, 8), s.Radius(999), s.Background(bg), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).
		Tooltip("查看虚拟局域网状态与通道质量").Label("虚拟局域网状态")
	btn.Children(func() {
		ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(col), s.NoShrink(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !st.PhoneMode {
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(text).Style(s.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(col), s.SingleLine(true))
			} else {
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("VLAN").Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(col), s.SingleLine(true))
			}
		})
	})
	// TODO(mygo 1.0): this handler changes st.VLAN.PopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	btn.OnClick(func() {
		st.VLAN.PopoverOpen = !st.VLAN.PopoverOpen
		if st.VLAN.PopoverOpen {
			st.RefreshVLANStatus()
		}
	})
}

// VLANChannelStrip renders the in-channel reminder and live channel-quality strip
// right below the top bar whenever the user is in a _vlan channel or VLAN is running.
func VLANChannelStrip(st *store.AppStore, p *theme.Palette) {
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !status.Enabled {
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Padding(6, 14), s.Gap(8), s.Align(s.Center), s.Background(p.Elevated), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconSignal).Style(s.Width(14), s.Height(14), s.TextColor(p.TextMuted), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("当前频道名称以 _vlan 结尾，可启用虚拟局域网；本机开关尚未开启。").
				Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Button("前往设置").Style(s.Height(24)).OnClick(func() {
				st.OpenVLANSettings()
			})
		})
		return
	}

	// Case 2: Enabled on a TUN-capable build, but the virtual network adapter is not running.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if vlanTUNNotRunning(status) {
		msg := "已开启虚拟局域网，但虚拟网卡尚未启动。"
		if !status.TUNElevated {
			msg = "已开启虚拟局域网，但当前未以管理员身份运行，虚拟网卡尚未启动。"
		}
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Padding(6, 14), s.Gap(8), s.Align(s.Center), s.Background(p.Elevated), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconSignal).Style(s.Width(14), s.Height(14), s.TextColor(p.Danger), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).
				Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			if !status.TUNElevated && st.RelaunchElevated != nil {
				ui.PrimaryButton("以管理员权限重启").Style(s.Height(24)).Disabled(st.VLAN.Busy).OnClick(func() {
					st.StartVLANTUN()
				})
			} else if status.TUNElevated {
				ui.Button("启动虚拟网卡").Style(s.Height(24)).Disabled(st.VLAN.Busy).OnClick(func() {
					st.StartVLANTUN()
				})
			}
			ui.Button("前往设置").Style(s.Height(24)).OnClick(func() {
				st.OpenVLANSettings()
			})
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

	// TODO(mygo 1.0): .Background(stripBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(stripBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Padding(6, 14), s.Gap(10), s.Align(s.Center), s.Background(stripBG), s.BorderColor(stripBorder), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): .Background(qCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(qCol), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(qCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(qBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(qLabel).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(qCol), s.Padding(2, 7), s.Radius(999), s.Background(qBG), s.SingleLine(true))
		})

		ownIP := status.OwnVIP
		if ownIP == "" {
			ownIP = "分配中"
		}
		ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(ownIP).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("对端 %d 人", len(status.Peers)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.TextSecondary), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("延迟 "+formatVLANRTT(status.AvgRTTMs)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.TextSecondary), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("丢包 %.1f%%", status.ProbeLossPct).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.TextSecondary), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(formatVLANRatePair(status.TXBytesPerSec, status.RXBytesPerSec)).
				Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.TextMuted), s.SingleLine(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if status.AllowJumbo {
				// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.AwaySoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("高吞吐").Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Away), s.Padding(1, 6), s.Radius(999), s.Background(p.AwaySoft), s.SingleLine(true))
			}
			inLocal := st.Voice.InputMuted || status.InputMuteLocalOnly
			outLocal := st.Voice.OutputMuted || status.OutputMuteLocalOnly
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if inLocal || outLocal {
				muteLbl := "本机静音"
				if inLocal && outLocal {
					muteLbl = "本机静音/闭麦"
				} else if outLocal {
					muteLbl = "本机闭麦"
				}
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(muteLbl).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.TextSecondary), s.Padding(1, 6), s.Radius(999), s.Background(p.Elevated), s.SingleLine(true)).Tooltip("为保持虚拟局域网连通，当前仅在本机静音麦克风或关闭扬声器，未向服务器发送静音标记")
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(status.Warnings) > 0 {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.DangerSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d 条告警", len(status.Warnings)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Danger), s.Padding(1, 6), s.Radius(999), s.Background(p.DangerSoft), s.SingleLine(true))
			}
		})

		detailBtn := ui.Button("监控").Style(s.Height(24))
		// TODO(mygo 1.0): this handler changes st.VLAN.PopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		detailBtn.OnClick(func() {
			st.VLAN.PopoverOpen = !st.VLAN.PopoverOpen
			if st.VLAN.PopoverOpen {
				st.RefreshVLANStatus()
			}
		})
		// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep st.VLAN.PopoverOpen in a *ui.Signal and pass it
		ui.Popover(detailBtn, &st.VLAN.PopoverOpen, func() {
			VLANStatusPopoverContent(st)
		})
		ui.Button("设置").Style(s.Height(24)).OnClick(func() {
			st.OpenVLANSettings()
		})
	})
}

// VLANStatusPopoverContent displays detailed live VLAN channel quality, RTT history,
// per-peer latency/loss, warnings, and virtual adapter stats.
func VLANStatusPopoverContent(st *store.AppStore) {
	p := st.PaletteTokens()
	status := st.VLAN.Status
	qLabel, qCol, qBG := vlanQualityMeta(p, status)

	ui.Column().Style(s.Width(330), s.Padding(10), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("虚拟局域网通道").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
			// TODO(mygo 1.0): .TextColor(qCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(qBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(qLabel).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(qCol), s.Padding(2, 8), s.Radius(999), s.Background(qBG))
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !status.Enabled {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("仅当本地开关已开启且当前频道名称以 _vlan 结尾时才会运行。").
				Style(s.FontSize(12), s.TextColor(p.TextMuted))
			ui.PrimaryButton("打开虚拟局域网设置").Style(s.Height(30)).OnClick(func() {
				st.OpenVLANSettings()
			})
			return
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if vlanTUNNotRunning(status) {
			msg := "虚拟网卡尚未启动，启动后即可查看通道状态与统计。"
			if !status.TUNElevated {
				msg = "当前未以管理员身份运行，虚拟网卡未启动；启动后即可查看通道状态与统计。"
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.TextMuted))
			if msg := strings.TrimSpace(st.VLAN.LastError); msg != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(msg).Style(s.FontSize(11.5), s.TextColor(p.Danger))
			} else if msg := strings.TrimSpace(status.LastError); msg != "" {
				// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(msg).Style(s.FontSize(11.5), s.TextColor(p.Danger))
			}
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				if !status.TUNElevated && st.RelaunchElevated != nil {
					ui.PrimaryButton("以管理员权限重启").Style(s.Height(30)).Disabled(st.VLAN.Busy).OnClick(func() {
						st.StartVLANTUN()
					})
				} else if status.TUNElevated {
					ui.PrimaryButton("启动虚拟网卡").Style(s.Height(30)).Disabled(st.VLAN.Busy).OnClick(func() {
						st.StartVLANTUN()
					})
				}
				ui.Button("打开虚拟局域网设置").Style(s.Height(30)).OnClick(func() {
					st.OpenVLANSettings()
				})
			})
			return
		}

		// 3 headline metrics reusing netMetricBox styling
		ui.Box().Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(8)).Children(func() {
			netMetricBox(p, "平均延迟", formatVLANRTT(status.AvgRTTMs))
			netMetricBox(p, "探测丢包", fmt.Sprintf("%.1f%%", status.ProbeLossPct))
			netMetricBox(p, "实时流量", theme.FormatBandwidth(status.TXBytesPerSec+status.RXBytesPerSec))
		})

		// RTT trend sparkline reusing renderLatencySparkline
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("近期通道延迟变化").Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.Grow(1))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if status.MaxRTTMs > 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("峰值 %.0f ms", math.Round(status.MaxRTTMs)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.TextMuted))
				}
			})
			renderLatencySparkline(p, st.VLAN.RTTHistory)
		})

		// Warnings / admin notice
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, w := range status.Warnings {
			// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(p.WhisperSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(w).Style(s.FontSize(11.5), s.TextColor(p.Danger), s.Padding(6, 10), s.Radius(8), s.Background(p.WhisperSoft))
		}
		inLocal := st.Voice.InputMuted || status.InputMuteLocalOnly
		outLocal := st.Voice.OutputMuted || status.OutputMuteLocalOnly
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if inLocal || outLocal {
			msg := "已在本机静音麦克风（为保持虚拟局域网连通，未向服务器发送静音标记）。"
			if inLocal && outLocal {
				msg = "已在本机静音麦克风并关闭扬声器（为保持虚拟局域网连通，未向服务器发送静音标记）。"
			} else if outLocal {
				msg = "已在本机关闭扬声器（为保持虚拟局域网连通，未向服务器发送静音标记）。"
			}
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).
				Style(s.FontSize(11.5), s.TextColor(p.TextSecondary), s.Padding(6, 10), s.Radius(8), s.Background(p.Elevated))
		}

		// Per-peer live list (sorted by service)
		ui.Column().Style(s.Gap(4)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("同频道对端（%d 人）", len(status.Peers)).Style(s.FontSize(11.5), s.TextColor(p.TextMuted))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(status.Peers) == 0 {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("暂无已连通对端，等待同频道成员开启。").Style(s.FontSize(12), s.TextColor(p.TextMuted))
			} else {
				for _, peer := range status.Peers {
					peerCopy := peer
					// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Key(fmt.Sprintf("vlan-pop-peer-%d-%s", peerCopy.ClientID, peerCopy.VIP)).
						Style(s.Gap(6), s.Padding(6, 8), s.Radius(7), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.Align(s.Center)).Children(func() {
						vip := peerCopy.VIP
						if vip == "" {
							vip = fmt.Sprintf("成员 #%d", peerCopy.ClientID)
						}
						dotCol := p.TextMuted
						if peerCopy.Established {
							dotCol = p.Talking
						}
						// TODO(mygo 1.0): .Background(dotCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotCol), s.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(vip).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.Text), s.Grow(1))
						if peerCopy.Jumbo {
							// TODO(mygo 1.0): .TextColor(p.Away) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("大包").Style(s.FontSize(10.5), s.TextColor(p.Away))
						}
						// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(formatVLANRTT(peerCopy.RTTMs)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.TextSecondary))
						if peerCopy.ProbeLossPct > 0 {
							// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Textf("%.0f%%", peerCopy.ProbeLossPct).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Danger))
						}
					})
				}
			}
		})

		// Detailed counters
		// TODO(mygo 1.0): ui.Collapsible takes a signal in 1.0, not a pointer: keep st.VLAN.DetailsOpen in a *ui.Signal and pass it
		ui.Collapsible("网卡与更多统计", &st.VLAN.DetailsOpen, func() {
			ui.Column().Style(s.Gap(4), s.Padding(4, 0, 0, 0)).Children(func() {
				ownIP := status.OwnVIP
				if ownIP == "" {
					ownIP = "分配中"
				}
				kvRow(p, "本机地址", ownIP)
				kvRow(p, "密钥纪元", fmt.Sprintf("%d", status.OwnEpoch))
				kvRow(p, "上传速度", theme.FormatBandwidth(status.TXBytesPerSec))
				kvRow(p, "下载速度", theme.FormatBandwidth(status.RXBytesPerSec))
				kvRow(p, "累计发送", fmt.Sprintf("%d 包 · %s", status.TXPackets, theme.FormatBytes(status.TXBytes)))
				kvRow(p, "累计接收", fmt.Sprintf("%d 包 · %s", status.RXPackets, theme.FormatBytes(status.RXBytes)))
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

		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Button("轮换密钥").Style(s.Height(28)).Disabled(st.VLAN.Busy).OnClick(func() {
				st.RekeyVLAN()
			})
			ui.Spacer()
			ui.Button("打开设置").Style(s.Height(28)).OnClick(func() {
				st.OpenVLANSettings()
			})
		})
	})
}
