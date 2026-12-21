package components

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// NetworkStatusPopover displays current latency, packet loss, live upload/download bandwidth,
// a 60-second latency curve via ui/chart, and an optional collapsible details section.
// In PhoneMode, MobileOverlays renders NetworkStatusContent inside a bottom sheet instead.
func NetworkStatusPopover(c *ui.Context, st *store.AppStore, anchor ui.Element) {
	if st.PhoneMode {
		return
	}
	ui.Popover(c, anchor, &st.NetPopoverOpen, func() {
		ui.Column(c).Width(310).Padding(8).Gap(12).Children(func() {
			NetworkStatusContent(c, st)
		})
	})
}

// NetworkStatusContent renders the network diagnostics body shared by desktop popovers
// and mobile bottom sheets.
func NetworkStatusContent(c *ui.Context, st *store.AppStore) {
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

	ui.Column(c).Gap(12).Children(func() {
		// Header
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "连接状态").FontSize(14.5).Bold().TextColor(p.Text).Grow(1)
			ui.Text(c, quality).FontSize(11.5).FontWeight(600).TextColor(qCol).
				Padding(2, 8).Radius(999).Background(qBG)
		})

		// 3 key metrics row
		ui.Grid(c).Columns(3).Gap(8).Children(func() {
			netMetricBox(c, p, "当前延迟", theme.FormatLatency(pingMs))
			netMetricBox(c, p, "丢包率", fmt.Sprintf("%.1f%%", lossRate*100))
			netMetricBox(c, p, "实时流量", theme.FormatBandwidth(upBps+downBps))
		})

		// 60-second latency trend chart via ui/chart
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Children(func() {
				ui.Text(c, "最近 60 秒延迟变化").FontSize(11.5).TextColor(p.TextMuted).Grow(1)
				if jitterMs > 0 {
					ui.Textf(c, "波动 ±%.0f ms", math.Round(jitterMs)).FontSize(11).FontFeatures("tnum").TextColor(p.TextMuted)
				}
			})
			renderLatencySparkline(c, p, sess.PingHistory)
		})

		// Collapsible more details
		ui.Collapsible(c, "更多详情", &sess.NetMoreOpen, func() {
			ui.Column(c).Gap(4).Padding(4, 0, 0, 0).Children(func() {
				kvRow(c, p, "上传速度", theme.FormatBandwidth(upBps))
				kvRow(c, p, "下载速度", theme.FormatBandwidth(downBps))
				kvRow(c, p, "累计发送", theme.FormatBytes(sentBytes))
				kvRow(c, p, "累计接收", theme.FormatBytes(recvBytes))
				if stats != nil && stats.ConnectedMs > 0 {
					kvRow(c, p, "连接时长", theme.FormatDurationShort(stats.ConnectedMs))
				}
				if stats != nil && stats.ServerClientStatsAvailable && stats.ServerClientStats != nil {
					if stats.ServerClientStats.S2CPacketlossTotal != nil {
						kvRow(c, p, "下行丢包", fmt.Sprintf("%.1f%%", *stats.ServerClientStats.S2CPacketlossTotal*100))
					}
					kvRow(c, p, "上行丢包", fmt.Sprintf("%.1f%%", stats.ServerClientStats.C2SPacketlossTotal*100))
				}
				if stats != nil && stats.VoiceRX.ActiveTalkers > 0 {
					kvRow(c, p, "当前发声", fmt.Sprintf("%d 人", stats.VoiceRX.ActiveTalkers))
				}
			})
		})
	})
}

func netMetricBox(c *ui.Context, p *theme.Palette, label, value string) {
	ui.Column(c).Padding(8, 10).Gap(2).Radius(8).Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(p.TextMuted).SingleLine()
		ui.Text(c, value).FontSize(13.5).Bold().FontFeatures("tnum").TextColor(p.Text).SingleLine()
	})
}

func renderLatencySparkline(c *ui.Context, p *theme.Palette, samples []float64) {
	ui.Box(c).Height(72).WidthPercent(100).Radius(8).Background(p.Elevated).Border(1, p.BorderSubtle).Draw(func(painter *ui.Painter, r ui.Rect) {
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
