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
	open := overlaySyncBool(st, func() bool {
		return !st.PhoneMode && st.NetPopoverOpen
	}, func(v bool) {
		st.NetPopoverOpen = v
		st.Bump()
	})
	ui.Popover(anchor, open, func(panel ui.Element) {
		ui.Column().Style(s.Width(310), s.Padding(8), s.Gap(12)).Children(func() {
			NetworkStatusContent(st)
		})
	})
}

type netSnapshot struct {
	isConnected bool
	quality     string
	pingMs      float64
	lossRate    float64
	upBps       uint64
	downBps     uint64
	jitterMs    float64
	sentBytes   uint64
	recvBytes   uint64
	stats       *service.ConnectionStatsDTO
}

func readNetSnapshot(st *store.AppStore) netSnapshot {
	sess := st.Session()
	stats := sess.LatestStats
	isConnected := sess.State == service.ConnectionStateConnected
	snap := netSnapshot{
		isConnected: isConnected,
		pingMs:      sess.Server.PingMs,
		sentBytes:   sess.BytesSentTotal,
		recvBytes:   sess.BytesRecvTotal,
		stats:       stats,
	}
	if stats != nil {
		if stats.Local.PingMs > 0 {
			snap.pingMs = stats.Local.PingMs
		}
		snap.jitterMs = stats.Local.PingDeviationMs
		snap.lossRate = max(stats.Local.PingLossRate, stats.VoiceRX.PacketLossRate)
		if isConnected {
			snap.upBps = stats.Local.BandwidthSent1sTotal
			snap.downBps = stats.Local.BandwidthRecv1sTotal
		}
		if total := stats.Local.BytesSentSpeech + stats.Local.BytesSentCtrl + stats.Local.BytesSentKeep; total > snap.sentBytes {
			snap.sentBytes = total
		}
		if total := stats.Local.BytesRecvSpeech + stats.Local.BytesRecvCtrl + stats.Local.BytesRecvKeep; total > snap.recvBytes {
			snap.recvBytes = total
		}
	}
	if !isConnected {
		snap.quality = "已断开"
	} else {
		snap.quality = theme.NetworkQualityLabel(snap.pingMs, snap.lossRate)
	}
	return snap
}

func netQualityColors(p *theme.Palette, snap netSnapshot) (fg, bg s.Color) {
	if !snap.isConnected {
		return p.TextMuted, p.Elevated
	}
	switch snap.quality {
	case "网络波动":
		return p.Danger, p.DangerSoft
	case "连接一般":
		return p.Away, p.AwaySoft
	default:
		return p.Talking, p.TalkingSoft
	}
}

// NetworkStatusContent renders the network diagnostics body shared by desktop popovers
// and mobile bottom sheets.
func NetworkStatusContent(st *store.AppStore) {
	moreOpen := overlaySyncBool(st, func() bool {
		return st.Session().NetMoreOpen
	}, func(v bool) {
		st.Session().NetMoreOpen = v
		st.Bump()
	})

	ui.Column().Style(s.Gap(12)).Children(func() {
		// Header
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("连接状态").Style(
				s.FontSize(14.5),
				s.FontWeight(s.Bold),
				s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
				s.Grow(1),
			)
			ui.Text(func() string {
				st.Revision.Get()
				return readNetSnapshot(st).quality
			}).Style(
				s.FontSize(11.5),
				s.FontWeight(600),
				s.TextColor(func() s.Color {
					st.Revision.Get()
					fg, _ := netQualityColors(st.PaletteTokens(), readNetSnapshot(st))
					return fg
				}),
				s.Padding(2, 8),
				s.Radius(999),
				s.Background(func() s.Color {
					st.Revision.Get()
					_, bg := netQualityColors(st.PaletteTokens(), readNetSnapshot(st))
					return bg
				}),
			)
		})

		// 3 key metrics row
		ui.Box().Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(8)).Children(func() {
			netMetricBox(st, "当前延迟", func() string {
				st.Revision.Get()
				return theme.FormatLatency(readNetSnapshot(st).pingMs)
			})
			netMetricBox(st, "丢包率", func() string {
				st.Revision.Get()
				return fmt.Sprintf("%.1f%%", readNetSnapshot(st).lossRate*100)
			})
			netMetricBox(st, "实时流量", func() string {
				st.Revision.Get()
				sn := readNetSnapshot(st)
				return theme.FormatBandwidth(sn.upBps + sn.downBps)
			})
		})

		// 60-second latency trend chart via ui/chart
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Children(func() {
				ui.Text("最近 60 秒延迟变化").Style(
					s.FontSize(11.5),
					s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					s.Grow(1),
				)
				ui.Show(func() bool {
					st.Revision.Get()
					return readNetSnapshot(st).jitterMs > 0
				}, func() {
					ui.Text(func() string {
						st.Revision.Get()
						return fmt.Sprintf("波动 ±%.0f ms", math.Round(readNetSnapshot(st).jitterMs))
					}).Style(
						s.FontSize(11),
						s.FontFeatures("tnum"),
						s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
					)
				})
			})
			renderLatencySparkline(st, func() []float64 {
				return st.Session().PingHistory
			})
		})

		// Collapsible more details
		ui.Collapsible("更多详情", moreOpen, func() {
			ui.Dynamic(func() {
				st.Revision.Get()
				p := st.PaletteTokens()
				sn := readNetSnapshot(st)
				stats := sn.stats
				ui.Column().Style(s.Gap(4), s.Padding(4, 0, 0, 0)).Children(func() {
					kvRow(p, "上传速度", theme.FormatBandwidth(sn.upBps))
					kvRow(p, "下载速度", theme.FormatBandwidth(sn.downBps))
					kvRow(p, "累计发送", theme.FormatBytes(sn.sentBytes))
					kvRow(p, "累计接收", theme.FormatBytes(sn.recvBytes))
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
	})
}

func netMetricBox(st *store.AppStore, label string, value func() string) {
	ui.Column().Style(
		s.Padding(8, 10),
		s.Gap(2),
		s.Radius(8),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
		s.BorderWidth(1),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
	).Children(func() {
		ui.Text(label).Style(
			s.FontSize(11),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.TextMuted })),
			s.SingleLine(true),
		)
		ui.Text(value).Style(
			s.FontSize(13.5),
			s.FontWeight(s.Bold),
			s.FontFeatures("tnum"),
			s.TextColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.Text })),
			s.SingleLine(true),
		)
	})
}

func renderLatencySparkline(st *store.AppStore, getSamples func() []float64) {
	var box ui.Element
	ui.Box().Ref(&box).Style(
		s.Height(72),
		s.Width(s.Percent(100)),
		s.Radius(8),
		s.Background(overlayColor(st, func(p *theme.Palette) s.Color { return p.Elevated })),
		s.BorderWidth(1),
		s.BorderColor(overlayColor(st, func(p *theme.Palette) s.Color { return p.BorderSubtle })),
	).Draw(func(painter *ui.Painter, r ui.Rect) {
		p := st.PaletteTokens()
		samples := getSamples()
		if len(samples) < 2 {
			l := painter.ShapeText("正在采集延迟数据…", s.FontSize(12), max(4, r.W-24))
			painter.Text(l, r.X+12, r.Y+26, p.TextMuted)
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
	ui.Effect(func() {
		st.Revision.Get()
		if box.Valid() {
			box.Repaint()
		}
	})
}
