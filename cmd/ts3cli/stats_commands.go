package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ts3client/service"
)

func handleStatsCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	req := service.GetConnectionStatsReq{
		RefreshServerStats: true,
	}

	kind, target := cutFirstArg(rest)
	switch strings.ToLower(kind) {
	case "", "self", "me":
	case "server", "srv":
		req.IncludeServer = true
	case "client", "cl":
		if target == "" {
			return "", fmt.Errorf("usage: /stats client <id|name>")
		}
		if id, perr := strconv.ParseUint(target, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = target
		}
	default:
		// Shorthand: "/stats <clid|nick>"
		if id, perr := strconv.ParseUint(kind, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = kind
		}
	}

	st, err := app.Connection.GetStats(ctx, req)
	if err != nil {
		return "", err
	}
	return formatConnectionStats(st), nil
}

func formatConnectionStats(st service.ConnectionStatsDTO) string {
	var b strings.Builder
	scope := fmt.Sprintf("client [%d] %s", st.ClientID, emptyOr(st.ClientName, "self"))
	if st.IsSelf {
		scope = fmt.Sprintf("self [%d] %s", st.ClientID, emptyOr(st.ClientName, ""))
	}
	fmt.Fprintf(&b, "Connection Stats (%s, connected=%v, uptime=%s):\n",
		strings.TrimSpace(scope), st.Connected, formatMillisDuration(st.ConnectedMs))
	fmt.Fprintf(&b, "  Ping (Local)    : %.1f ms +/- %.1f ms (pings=%d pongs=%d lost=%d loss=%.2f%%)\n",
		st.Local.PingMs, st.Local.PingDeviationMs,
		st.Local.PingsSent, st.Local.PongsReceived, st.Local.PingsLost, st.Local.PingLossRate*100)
	fmt.Fprintf(&b, "  Bandwidth (1s)  : TX %s (speech=%s ctrl=%s keep=%s) | RX %s (speech=%s ctrl=%s keep=%s)\n",
		formatBytesPerSec(st.Local.BandwidthSent1sTotal),
		formatBytesPerSec(st.Local.BandwidthSent1sSpeech),
		formatBytesPerSec(st.Local.BandwidthSent1sCtrl),
		formatBytesPerSec(st.Local.BandwidthSent1sKeep),
		formatBytesPerSec(st.Local.BandwidthRecv1sTotal),
		formatBytesPerSec(st.Local.BandwidthRecv1sSpeech),
		formatBytesPerSec(st.Local.BandwidthRecv1sCtrl),
		formatBytesPerSec(st.Local.BandwidthRecv1sKeep))
	fmt.Fprintf(&b, "  Bandwidth (1m)  : TX %s | RX %s\n",
		formatBytesPerSec(st.Local.BandwidthSent1mTotal),
		formatBytesPerSec(st.Local.BandwidthRecv1mTotal))
	fmt.Fprintf(&b, "  Packets (Local) : Speech tx=%d(%s)/rx=%d(%s) | Ctrl tx=%d/rx=%d (retx=%d) | Keep tx=%d/rx=%d\n",
		st.Local.PacketsSentSpeech, formatByteCount(st.Local.BytesSentSpeech),
		st.Local.PacketsRecvSpeech, formatByteCount(st.Local.BytesRecvSpeech),
		st.Local.PacketsSentCtrl, st.Local.PacketsRecvCtrl, st.Local.PacketsRetransmittedCtrl,
		st.Local.PacketsSentKeep, st.Local.PacketsRecvKeep)
	fmt.Fprintf(&b, "  Voice RX        : played=%d lost=%d (%.2f%%) fec=%d plc=%d err=%d | overruns=%d underflows=%d",
		st.VoiceRX.PacketsPlayed, st.VoiceRX.PacketsLost, st.VoiceRX.PacketLossRate*100,
		st.VoiceRX.FECRecovered, st.VoiceRX.PLCCount, st.VoiceRX.DecodeErrors,
		st.VoiceRX.CaptureOverruns, st.VoiceRX.PlaybackUnderflows)

	if st.ServerClientStatsAvailable && st.ServerClientStats != nil {
		sc := st.ServerClientStats
		pingStr := "n/a"
		if sc.PingMs != nil {
			if sc.PingDeviationMs != nil {
				pingStr = fmt.Sprintf("%.1f ms +/- %.1f ms", *sc.PingMs, *sc.PingDeviationMs)
			} else {
				pingStr = fmt.Sprintf("%.1f ms", *sc.PingMs)
			}
		}
		s2cLoss := "n/a"
		if sc.S2CPacketlossTotal != nil {
			s2cLoss = fmt.Sprintf("%.2f%%", *sc.S2CPacketlossTotal*100)
		}
		fmt.Fprintf(&b, "\n  Server View     : Ping=%s | Loss C2S=%.2f%% (speech=%.2f%% ctrl=%.2f%%) S2C=%s | Idle=%s",
			pingStr,
			sc.C2SPacketlossTotal*100, sc.C2SPacketlossSpeech*100, sc.C2SPacketlossControl*100,
			s2cLoss, formatMillisDuration(sc.IdleMs))
	} else {
		fmt.Fprintf(&b, "\n  Server View     : (unavailable or permission restricted)")
	}

	if st.ServerStatsAvailable && st.ServerStats != nil {
		ss := st.ServerStats
		fmt.Fprintf(&b, "\n  Server Global   : AvgPing=%.1f ms | Loss=%.2f%% | TX %s (1s) / %s (1m) | RX %s (1s) / %s (1m)",
			ss.PingMs, ss.PacketlossTotal*100,
			formatBytesPerSec(ss.BandwidthSent1sTotal), formatBytesPerSec(ss.BandwidthSent1mTotal),
			formatBytesPerSec(ss.BandwidthRecv1sTotal), formatBytesPerSec(ss.BandwidthRecv1mTotal))
	}
	return b.String()
}

// formatChannelTree renders the ordered service.ChannelTreeNodeDTO hierarchy identically to official TS3/M2 CLI output.
func formatChannelTree(roots []service.ChannelTreeNodeDTO, ownClientID uint16) string {
	var b strings.Builder
	var walk func(nodes []service.ChannelTreeNodeDTO, prefix string)
	walk = func(nodes []service.ChannelTreeNodeDTO, prefix string) {
		for i, n := range nodes {
			last := i == len(nodes)-1
			branch := "|-- "
			childPrefix := prefix + "|   "
			if last {
				branch = "`-- "
				childPrefix = prefix + "    "
			}

			var tags []string
			if n.Channel.IsDefault {
				tags = append(tags, "default")
			}
			if n.Channel.HasPassword {
				tags = append(tags, "pw")
			}
			if n.Channel.VoiceEncrypted {
				tags = append(tags, "enc")
			}
			if n.Channel.Subscribed {
				tags = append(tags, "sub")
			}
			tagStr := ""
			if len(tags) > 0 {
				tagStr = " [" + strings.Join(tags, ",") + "]"
			}
			fmt.Fprintf(&b, "%s%s#%d %s%s\n", prefix, branch, n.Channel.ID, n.Channel.Name, tagStr)

			for _, cl := range n.Clients {
				marker := "-"
				if cl.ID == ownClientID {
					marker = "*"
				}
				var ctags []string
				if cl.IsWhispering {
					ctags = append(ctags, "WHISP")
				} else if cl.IsTalking {
					ctags = append(ctags, "TALK")
				}
				if cl.InputMuted {
					ctags = append(ctags, "M")
				}
				if cl.OutputMuted {
					ctags = append(ctags, "D")
				}
				if cl.IsAway {
					if cl.AwayMessage != "" {
						ctags = append(ctags, "Away:"+cl.AwayMessage)
					} else {
						ctags = append(ctags, "Away")
					}
				}
				if cl.TalkPowerGranted {
					ctags = append(ctags, "TP")
				}
				if cl.IsPrioritySpeaker {
					ctags = append(ctags, "PS")
				}
				if cl.IsChannelCommander {
					ctags = append(ctags, "CC")
				}
				if cl.ClientType == "query" {
					ctags = append(ctags, "Query")
				}
				ctagStr := ""
				if len(ctags) > 0 {
					ctagStr = " (" + strings.Join(ctags, ", ") + ")"
				}
				fmt.Fprintf(&b, "%s%s [%d] %s%s\n", childPrefix, marker, cl.ID, cl.Name, ctagStr)
			}

			if len(n.Children) > 0 {
				walk(n.Children, childPrefix)
			}
		}
	}
	walk(roots, "")
	return b.String()
}

func formatBytesPerSec(bps uint64) string {
	switch {
	case bps >= 1024*1024:
		return fmt.Sprintf("%.2f MiB/s", float64(bps)/(1024*1024))
	case bps >= 1024:
		return fmt.Sprintf("%.1f KiB/s", float64(bps)/1024)
	default:
		return fmt.Sprintf("%d B/s", bps)
	}
}

func formatByteCount(n uint64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.2f MiB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatMillisDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	d := (time.Duration(ms) * time.Millisecond).Round(time.Second)
	if ms > 0 && d == 0 {
		return fmt.Sprintf("%dms", ms)
	}
	return d.String()
}
