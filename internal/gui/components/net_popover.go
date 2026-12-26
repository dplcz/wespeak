package components

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// NetworkStatusPopover displays current latency, packet loss, live upload/download bandwidth,
// a 60-second latency curve via ui/chart, and an optional collapsible details section.
// In PhoneMode, MobileOverlays renders NetworkStatusContent inside a bottom sheet instead.
func NetworkStatusPopover(st *store.AppStore, anchor ui.Element) {
	if st.PhoneMode {
		return
	}
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep st.NetPopoverOpen in a *ui.Signal and pass it
	ui.Popover(anchor, &st.NetPopoverOpen, func() {
		ui.Column().Style(s.Width(310), s.Padding(8), s.Gap(12)).Children(func() {
			NetworkStatusContent(st)
		})
	})
}

// NetworkStatusContent renders the network diagnostics body shared by desktop popovers
// and mobile bottom sheets.
func NetworkStatusContent(st *store.AppStore) {
	p := st.PaletteTokens()
	sess := st.Session()
	stats := sess.LatestStats
	isConnected := sess.State == service.ConnectionStateConnected

	pingMs := sess.Server.PingMs
	lossRate := 0.0
	upBps := uint64(0)
	downBps := uint64(0)
	jitterMs := 0.0
	sentBytes := sess.BytesSentTotal
	recvBytes := sess.BytesRecvTotal
	if stats != nil {
		if stats.Local.PingMs > 0 {
			pingMs = stats.Local.PingMs
		}
		jitterMs = stats.Local.PingDeviationMs
		lossRate = max(stats.Local.PingLossRate, stats.VoiceRX.PacketLossRate)
		if isConnected {
			upBps = stats.Local.BandwidthSent1sTotal
			downBps = stats.Local.BandwidthRecv1sTotal
		}
		if total := stats.Local.BytesSentSpeech + stats.Local.BytesSentCtrl + stats.Local.BytesSentKeep; total > sentBytes {
			sentBytes = total
		}
		if total := stats.Local.BytesRecvSpeech + stats.Local.BytesRecvCtrl + stats.Local.BytesRecvKeep; total > recvBytes {
			recvBytes = total
		}
	}

	quality := theme.NetworkQualityLabel(pingMs, lossRate)
	qCol := p.Talking
	qBG := p.TalkingSoft
	if !isConnected {
		quality = "已断开"
		qCol = p.TextMuted
		qBG = p.Elevated
	} else if quality == "网络波动" {
		qCol = p.Danger
		qBG = p.DangerSoft
	} else if quality == "连接一般" {
		qCol = p.Away
		qBG = p.AwaySoft
	}

	ui.Column().Style(s.Gap(12)).Children(func() {
		// Header
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("连接状态").Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.TextColor(p.Text), s.Grow(1))
			// TODO(mygo 1.0): .TextColor(qCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(qBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(quality).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(qCol), s.Padding(2, 8), s.Radius(999), s.Background(qBG))
		})

		// 3 key metrics row
		ui.Box().Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(8)).Children(func() {
			netMetricBox(p, "当前延迟", theme.FormatLatency(pingMs))
			netMetricBox(p, "丢包率", fmt.Sprintf("%.1f%%", lossRate*100))
			netMetricBox(p, "实时流量", theme.FormatBandwidth(upBps+downBps))
		})

		// 60-second latency trend chart via ui/chart
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("最近 60 秒延迟变化").Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.Grow(1))
				if jitterMs > 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("波动 ±%.0f ms", math.Round(jitterMs)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.TextMuted))
				}
			})
			renderLatencySparkline(p, sess.PingHistory)
		})

		// Collapsible more details
		// TODO(mygo 1.0): ui.Collapsible takes a signal in 1.0, not a pointer: keep sess.NetMoreOpen in a *ui.Signal and pass it
		ui.Collapsible("更多详情", &sess.NetMoreOpen, func() {
			ui.Column().Style(s.Gap(4), s.Padding(4, 0, 0, 0)).Children(func() {
				kvRow(p, "上传速度", theme.FormatBandwidth(upBps))
				kvRow(p, "下载速度", theme.FormatBandwidth(downBps))
				kvRow(p, "累计发送", theme.FormatBytes(sentBytes))
				kvRow(p, "累计接收", theme.FormatBytes(recvBytes))
				if stats != nil && stats.ConnectedMs > 0 {
					kvRow(p, "连接时长", theme.FormatDurationShort(stats.ConnectedMs))
				}
				if stats != nil && stats.ServerClientStatsAvailable && stats.ServerClientStats != nil {
					if stats.ServerClientStats.S2CPacketlossTotal != nil {
						kvRow(p, "下行丢包", fmt.Sprintf("%.1f%%", *stats.ServerClientStats.S2CPacketlossTotal*100))
					}
					kvRow(p, "上行丢包", fmt.Sprintf("%.1f%%", stats.ServerClientStats.C2SPacketlossTotal*100))
				}
				if stats != nil && stats.VoiceRX.ActiveTalkers > 0 {
					kvRow(p, "当前发声", fmt.Sprintf("%d 人", stats.VoiceRX.ActiveTalkers))
				}
			})
		})
	})
}

func netMetricBox(p *theme.Palette, label, value string) {
	// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Padding(8, 10), s.Gap(2), s.Radius(8), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(value).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
	})
}

func renderLatencySparkline(p *theme.Palette, samples []float64) {
	// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Height(72), s.Width(s.Percent(100)), s.Radius(8), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.BorderSubtle)).Draw(func(painter *ui.Painter, r ui.Rect) {
		if len(samples) < 2 {
			painter.Text(r.X+12, r.Y+26, "正在采集延迟数据…", 12, p.TextMuted)
			return
		}
		lo, hi := chart.Extent(samples...)
		lo = math.Max(0, lo-5)
		hi = math.Max(lo+20, hi+10)

		pad := float32(6)
		plotRect := ui.Rect{X: r.X + pad, Y: r.Y + pad, W: max(4, r.W-pad*2), H: max(4, r.H-pad*2)}

		// Subtle horizontal grid lines
		for _, frac := range []float32{0.25, 0.5, 0.75} {
			gy := plotRect.Y + plotRect.H*frac
			painter.Line(plotRect.X, gy, plotRect.X+plotRect.W, gy, 1, p.BorderSubtle.Alpha(0.7))
		}

		xs := make([]float32, len(samples))
		ys := make([]float32, len(samples))
		zeros := make([]float32, len(samples))
		span := hi - lo
		for i, v := range samples {
			xs[i] = float32(i) / float32(len(samples)-1)
			norm := (v - lo) / span
			if norm < 0 {
				norm = 0
			}
			if norm > 1 {
				norm = 1
			}
			ys[i] = float32(norm)
		}

		areaPath := chart.Area(plotRect, xs, zeros, ys, chart.CurveLinear)
		painter.FillPath(areaPath, p.Accent.Alpha(0.18))
		linePath := chart.Line(plotRect, xs, ys, chart.CurveLinear)
		painter.StrokePath(linePath, 2, p.Accent)
	})
}
