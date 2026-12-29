//go:build !android && !ios

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"ts3client/client"
	"ts3client/internal/vlan"
	"ts3client/protocol"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

type commonNodeFlags struct {
	envFile                string
	addr                   string
	password               string
	channel                string
	channelPass            string
	nick                   string
	secLevel               int
	allowCustomLicenseRoot bool
	debug                  bool
	voice                  bool
	mtu                    int
	allowFrag              bool
	jumbo                  bool
	p2p                    bool
	p2pNoHostV4            bool
	p2pNoSTUN              bool
	p2pNoUPnP              bool
	p2pSTUNServers         string
	globalPPS              float64
	globalBPS              float64
	yieldVoice             bool
	ctl                    string
	ctlToken               string
}

func bindCommonNodeFlags(fs *flag.FlagSet, f *commonNodeFlags, defaultNick string) {
	fs.StringVar(&f.envFile, "env", "", "Optional local env file (e.g. .env.local) supplying TS3_TEST_* defaults")
	fs.StringVar(&f.addr, "addr", "", "Self-hosted TS3 test server address (host:port)")
	fs.StringVar(&f.password, "password", "", "Server password (optional)")
	fs.StringVar(&f.channel, "channel", "", "Target channel name or path (optional)")
	fs.StringVar(&f.channelPass, "channel-password", "", "Target channel password (optional)")
	fs.StringVar(&f.nick, "nick", defaultNick, "Client nickname")
	fs.IntVar(&f.secLevel, "security-level", 8, "Minimum Hashcash security level for ephemeral identity")
	fs.BoolVar(&f.allowCustomLicenseRoot, "allow-custom-license-root", false, "Allow custom/test license root key")
	fs.BoolVar(&f.debug, "debug", false, "Enable verbose protocol logs")
	fs.BoolVar(&f.voice, "voice", false, "Enable real microphone/speaker audio for concurrent voice call testing")
	fs.IntVar(&f.mtu, "mtu", vlan.FragMTU, "VLAN advertised MTU (440 unfragmented or 1280 fragmented)")
	fs.BoolVar(&f.allowFrag, "allow-frag", true, "Allow WVL1 outer fragmentation (required for 1280B DataPing)")
	fs.BoolVar(&f.jumbo, "jumbo", false, "EXPERIMENTAL: allow single-packet VoiceWhisper(NP=0) up to 1400B UDP (non-official; self-hosted servers only)")
	fs.BoolVar(&f.p2p, "p2p", false, "EXPERIMENTAL: enable FEAT-031 P2P UDP direct paths (LAN/IPv6 + STUN/UPnP + WVP1/PLPMTUD)")
	fs.BoolVar(&f.p2pNoHostV4, "p2p-no-host-v4", false, "Debug/test: exclude LAN host_v4 candidates to force WAN/IPv6/Hairpin paths")
	fs.BoolVar(&f.p2pNoSTUN, "p2p-no-stun", false, "Disable STUN server queries (zero DNS/UDP to external STUN servers)")
	fs.BoolVar(&f.p2pNoUPnP, "p2p-no-upnp", false, "Disable UPnP IGD / NAT-PMP automatic port mapping")
	fs.StringVar(&f.p2pSTUNServers, "p2p-stun", "", "Optional comma-separated custom STUN servers (host:port)")
	fs.Float64Var(&f.globalPPS, "pps", 60, "Global VLAN TX packet rate limit (packets/sec)")
	fs.Float64Var(&f.globalBPS, "bps", 32*1024, "Global VLAN TX byte rate limit (bytes/sec)")
	fs.BoolVar(&f.yieldVoice, "yield-voice", false, "Drop/defer VLAN TX while local microphone is transmitting")
	fs.StringVar(&f.ctl, "ctl", "", "Loopback control HTTP endpoint (e.g. 127.0.0.1:17777)")
	fs.StringVar(&f.ctlToken, "ctl-token", "", "Optional shared token header (X-TS3VLAN-Token) for -ctl")
}

func resolveNodeEnv(f *commonNodeFlags, visited map[string]bool) error {
	envVals, err := vlan.MergeLiveEnv(f.envFile)
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}
	pick := func(cur, name, key string) string {
		if visited[name] {
			return cur
		}
		if cur != "" {
			return cur
		}
		return envVals[key]
	}
	f.addr = pick(f.addr, "addr", "TS3_TEST_ADDR")
	f.password = pick(f.password, "password", "TS3_TEST_PASSWORD")
	if !visited["channel"] && f.channel == "" {
		f.channel = envVals["TS3_TEST_ENCRYPTED_CHANNEL"]
		if f.channel == "" {
			f.channel = envVals["TS3_TEST_CHANNEL"]
		}
	}
	f.channelPass = pick(f.channelPass, "channel-password", "TS3_TEST_CHANNEL_PASSWORD")
	if !visited["nick"] && envVals["TS3_TEST_NICK"] != "" && f.nick == "WeSpeakVLAN" {
		f.nick = envVals["TS3_TEST_NICK"] + "_vlan"
	}
	return nil
}

type exposeSpec struct {
	proto  string
	port   uint16
	target string
}

// parseExposeSpec parses "proto:port:target" (target may contain colons or be "echo").
func parseExposeSpec(raw string) (exposeSpec, error) {
	parts := strings.SplitN(strings.TrimSpace(raw), ":", 3)
	if len(parts) != 3 {
		return exposeSpec{}, fmt.Errorf("invalid expose spec %q (want proto:port:target)", raw)
	}
	proto := strings.ToLower(strings.TrimSpace(parts[0]))
	if proto != "tcp" && proto != "udp" {
		return exposeSpec{}, fmt.Errorf("invalid expose proto %q (want tcp or udp)", proto)
	}
	port, err := parsePort(parts[1])
	if err != nil {
		return exposeSpec{}, fmt.Errorf("invalid expose port in %q: %w", raw, err)
	}
	target := strings.TrimSpace(parts[2])
	if target == "" {
		return exposeSpec{}, fmt.Errorf("empty expose target in %q", raw)
	}
	return exposeSpec{proto: proto, port: port, target: target}, nil
}

type forwardSpec struct {
	proto      string
	listenAddr string
	peer       string
	remotePort uint16
}

// parseForwardSpec parses "proto:listenAddr:peer:remotePort" cleanly even with IPv6 listen addresses.
func parseForwardSpec(raw string) (forwardSpec, error) {
	s := strings.TrimSpace(raw)
	proto, rest, ok := strings.Cut(s, ":")
	if !ok {
		return forwardSpec{}, fmt.Errorf("invalid forward spec %q (want proto:listenAddr:peer:remotePort)", raw)
	}
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto != "tcp" && proto != "udp" {
		return forwardSpec{}, fmt.Errorf("invalid forward proto %q (want tcp or udp)", proto)
	}
	lastColon := strings.LastIndex(rest, ":")
	if lastColon < 0 {
		return forwardSpec{}, fmt.Errorf("invalid forward spec %q (missing remotePort)", raw)
	}
	port, err := parsePort(rest[lastColon+1:])
	if err != nil {
		return forwardSpec{}, fmt.Errorf("invalid remotePort in %q: %w", raw, err)
	}
	mid := rest[:lastColon]
	peerColon := strings.LastIndex(mid, ":")
	if peerColon < 0 {
		return forwardSpec{}, fmt.Errorf("invalid forward spec %q (missing peer)", raw)
	}
	listenAddr := strings.TrimSpace(mid[:peerColon])
	peer := strings.TrimSpace(mid[peerColon+1:])
	if listenAddr == "" || peer == "" {
		return forwardSpec{}, fmt.Errorf("invalid forward spec %q (empty listenAddr or peer)", raw)
	}
	return forwardSpec{proto: proto, listenAddr: listenAddr, peer: peer, remotePort: port}, nil
}

func parsePort(s string) (uint16, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("port %q out of [1, 65535]", s)
	}
	return uint16(v), nil
}

type vlanNode struct {
	c         *client.Client
	startedAt time.Time
	voiceOn   bool
	doneCh    chan struct{}
}

type vlanWarningWriter struct {
	dst io.Writer
}

func (w vlanWarningWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "WARNING:") {
		_, _ = w.dst.Write(p)
	}
	return len(p), nil
}

func connectVLANNode(ctx context.Context, f commonNodeFlags, stderr io.Writer) (*vlanNode, error) {
	if f.addr == "" {
		return nil, errors.New("server address is required (-addr, -env, or TS3_TEST_ADDR)")
	}
	logger := log.New(vlanWarningWriter{dst: stderr}, "", log.LstdFlags)
	if f.debug {
		logger = log.New(stderr, "", log.LstdFlags)
	}
	c, err := client.New(client.Config{
		Address:                f.addr,
		Nickname:               f.nick,
		ServerPassword:         f.password,
		DefaultChannel:         f.channel,
		ChannelPassword:        f.channelPass,
		MinSecurityLevel:       f.secLevel,
		AllowCustomLicenseRoot: f.allowCustomLicenseRoot,
		ConnectTimeout:         15 * time.Second,
		Logger:                 logger,
		DebugPackets:           f.debug,
		AutoSubscribeAll:       client.Bool(true),
		Reconnect:              client.ReconnectConfig{Enabled: client.Bool(false)},
		Voice: client.VoiceConfig{
			Enabled:         true,
			DisableCapture:  !f.voice,
			DisablePlayback: !f.voice,
		},
		VLAN: client.VLANConfig{
			MTU:               f.mtu,
			AllowFrag:         f.allowFrag,
			AllowJumbo:        f.jumbo,
			P2P:                  f.p2p,
			P2PAllowHostV4:       client.Bool(!f.p2pNoHostV4),
			P2PEnableSTUN:        client.Bool(!f.p2pNoSTUN),
			P2PEnableUPnP:        client.Bool(!f.p2pNoUPnP),
			P2PCustomSTUNServers: parseSTUNServerList(f.p2pSTUNServers),
			GlobalPPS:            f.globalPPS,
			GlobalBytesPerSec: f.globalBPS,
			YieldToVoice:      f.yieldVoice,
		},
	})
	if err != nil {
		return nil, err
	}
	if err := c.Connect(ctx); err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if f.channel != "" {
		if _, err := c.JoinChannelByName(ctx, f.channel, f.channelPass); err != nil {
			fmt.Fprintf(stderr, "ts3vlan: note: JoinChannelByName failed (%v); continuing in current channel\n", err)
		}
	}
	if !f.voice {
		_ = c.SetAudioHardware(ctx, true, true)
	}
	if err := c.EnableVLAN(ctx); err != nil {
		c.Disconnect("ts3vlan enable failed")
		return nil, fmt.Errorf("EnableVLAN: %w", err)
	}
	return &vlanNode{
		c:         c,
		startedAt: time.Now(),
		voiceOn:   f.voice,
		doneCh:    make(chan struct{}),
	}, nil
}

func (n *vlanNode) close(ctx context.Context) {
	dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = n.c.DisableVLAN(dctx)
	n.c.Disconnect("ts3vlan shutdown")
}

func (n *vlanNode) disable(ctx context.Context) error {
	return n.c.DisableVLAN(ctx)
}

func (n *vlanNode) status() nodeStatusSnapshot {
	vst := n.c.VoiceStatus()
	tst := n.c.TransportStats()
	chName := ""
	if me, ok := n.c.Book().OwnClient(); ok {
		if ch, ok := n.c.Book().Channel(me.Channel); ok {
			chName = ch.Name
		}
	}
	return nodeStatusSnapshot{
		Timestamp:         time.Now(),
		UptimeSec:         time.Since(n.startedAt).Seconds(),
		OwnClientID:       n.c.OwnClientID(),
		ChannelName:       chName,
		PingRTTMs:         float64(n.c.PingRTT().Microseconds()) / 1000.0,
		VoiceEnabled:      n.voiceOn,
		VoiceTalking:      vst.Talking,
		VoiceWhispering:   vst.Whispering,
		PacketsSentSpeech: tst.PacketsSentSpeech,
		PacketsRecvSpeech: tst.PacketsRecvSpeech,
		PacketsSentData:   tst.PacketsSentData,
		PacketsRecvData:   tst.PacketsRecvData,
		VLAN:              n.c.VLANStatus(),
		P2P:               n.c.VLANP2PStatus(),
		Relay:             n.c.VLANRelayStats(),
		TUN:               n.c.VLANTUNStatus(),
	}
}

func (n *vlanNode) resolvePeerID(target string) (protocol.ClientId, error) {
	target = strings.TrimSpace(target)
	st := n.c.VLANStatus()
	var established []client.VLANPeerInfo
	for _, p := range st.Peers {
		if p.Established {
			established = append(established, p)
		}
	}
	if target == "" || strings.EqualFold(target, "first") {
		if len(established) == 0 {
			return 0, errors.New("no established VLAN peers")
		}
		return established[0].ClientID, nil
	}
	for _, p := range established {
		if p.VIP != "" && p.VIP == target {
			return p.ClientID, nil
		}
	}
	if id, err := strconv.ParseUint(target, 10, 16); err == nil && id > 0 {
		want := protocol.ClientId(id)
		for _, p := range established {
			if p.ClientID == want {
				return p.ClientID, nil
			}
		}
	}
	return 0, fmt.Errorf("peer %q not found among %d established VLAN peers", target, len(established))
}

func (n *vlanNode) waitPeers(ctx context.Context, minPeers int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		est := 0
		for _, p := range n.c.VLANStatus().Peers {
			if p.Established && p.HasGroupKey {
				est++
			}
		}
		if est >= minPeers {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %d established VLAN peer(s) (got %d)", minPeers, est)
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

func formatStatusSummary(st nodeStatusSnapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "VLAN enabled=%v  cid=%d(%s)  self=%d  vip=%s  epoch=%d  mtu=%d  uptime=%.0fs\n",
		st.VLAN.Enabled, st.VLAN.ChannelID, st.ChannelName, st.OwnClientID, st.VLAN.OwnVIP, st.VLAN.OwnEpoch, st.VLAN.MTU, st.UptimeSec)
	fmt.Fprintf(&b, "Control: ping=%.2fms  flood524=%d  ctrlRateDrops=%d  invalidCtrl=%d  sigErr=%d  selfLoop=%d  crossChan=%d  ka=%d  exp=%d\n",
		st.PingRTTMs, st.VLAN.CtrlFlood524, st.VLAN.CtrlRateDrops, st.VLAN.DroppedInvalidCtrl, st.VLAN.SigErrors,
		st.VLAN.DroppedSelfLoop, st.VLAN.DroppedCrossChannel, st.VLAN.KeepalivesSent, st.VLAN.ExpiredPeers)
	fmt.Fprintf(&b, "Voice: enabled=%v talking=%v whispering=%v speechTX=%d speechRX=%d | Data: tx=%d rx=%d\n",
		st.VoiceEnabled, st.VoiceTalking, st.VoiceWhispering, st.PacketsSentSpeech, st.PacketsRecvSpeech, st.PacketsSentData, st.PacketsRecvData)
	fmt.Fprintf(&b, "VLAN Counters: tx=%d(%dB) rx=%d(%dB) decErr=%d replay=%d mal=%d fragTO=%d rateDrop=%d voiceYield=%d\n",
		st.VLAN.TXPackets, st.VLAN.TXBytes, st.VLAN.RXPackets, st.VLAN.RXBytes,
		st.VLAN.DecryptErrors, st.VLAN.ReplayDrops, st.VLAN.MalformedFrames, st.VLAN.FragTimeouts,
		st.VLAN.DroppedRateLimit, st.VLAN.DroppedVoiceYield)
	if st.P2P.Enabled {
		stunErr := ""
		if st.P2P.LastSTUNError != "" {
			stunErr = fmt.Sprintf(" stunErr=%q", st.P2P.LastSTUNError)
		}
		fmt.Fprintf(&b, "P2P: port=%d ctrlSent=%d ctrlErr=%d ctrlDrop=%d flood524=%d sigErr=%d authDrop=%d unkCID=%d%s\n",
			st.P2P.LocalPort, st.P2P.CtrlSent, st.P2P.CtrlErrors, st.P2P.CtrlDropped, st.P2P.CtrlFlood524,
			st.P2P.SigErrors, st.P2P.AuthDrops, st.P2P.UnknownConnID, stunErr)
	}
	p2pPeerByID := make(map[protocol.ClientId]client.VLANP2PPeerStatus, len(st.P2P.Peers))
	for _, pp := range st.P2P.Peers {
		p2pPeerByID[pp.ClientID] = pp
	}
	fmt.Fprintf(&b, "Peers (%d):\n", len(st.VLAN.Peers))
	for _, p := range st.VLAN.Peers {
		p2pInfo := ""
		if p.PathMode != "" || p.P2PState != "" {
			p2pInfo = fmt.Sprintf(" path=%s p2p=%s p2p_mtu=%d drtt=%dms", p.PathMode, p.P2PState, p.P2PMTU, p.DirectRTTMs)
			if pp, ok := p2pPeerByID[p.ClientID]; ok {
				if pp.LocalNAT != "" || pp.RemoteNAT != "" {
					p2pInfo += fmt.Sprintf(" nat=%s(d=%d)->%s(d=%d)", pp.LocalNAT, pp.LocalDelta, pp.RemoteNAT, pp.RemoteDelta)
				}
				if pp.LocalCandSummary != "" || pp.RemoteCandSummary != "" {
					p2pInfo += fmt.Sprintf(" cand=[L:%s R:%s]", pp.LocalCandSummary, pp.RemoteCandSummary)
				}
				p2pInfo += fmt.Sprintf(" prb=%d/%d/%d pred=%d/%d", pp.ProbesSent, pp.ProbesRecv, pp.ProbeAcksRecv, pp.PredictPortsTried, pp.PredictPacketsSent)
				if pp.FallbackReason != "" {
					p2pInfo += fmt.Sprintf(" reason=%s", pp.FallbackReason)
				}
				if pp.BackoffLocked {
					p2pInfo += " backoff=locked"
				} else if pp.BackoffFailures > 0 {
					p2pInfo += fmt.Sprintf(" backoff=%d", pp.BackoffFailures)
				}
				if pp.TrickleCandSent {
					p2pInfo += " trickle=sent"
				}
			}
		}
		fmt.Fprintf(&b, "  id=%d vip=%s est=%v gk=%v epoch=%d mtu=%d frag=%v jumbo=%v%s\n",
			p.ClientID, p.VIP, p.Established, p.HasGroupKey, p.Epoch, p.MTU, p.Frag, p.Jumbo, p2pInfo)
	}
	if len(st.Relay.Exposes) > 0 || len(st.Relay.Forwards) > 0 || st.Relay.StreamsOpen > 0 || st.Relay.DeniedCount > 0 {
		fmt.Fprintf(&b, "Relay: streams=%d tcpTX=%dB tcpRX=%dB retrans=%d udpTX=%d udpRX=%d udpDrop=%d denied=%d\n",
			st.Relay.StreamsOpen, st.Relay.TCPTXBytes, st.Relay.TCPRXBytes, st.Relay.TCPRetrans,
			st.Relay.UDPTXPackets, st.Relay.UDPRXPackets, st.Relay.UDPDrops, st.Relay.DeniedCount)
		for _, e := range st.Relay.Exposes {
			fmt.Fprintf(&b, "  expose %s:%d -> %s\n", e.Proto, e.Port, e.Target)
		}
		for _, fw := range st.Relay.Forwards {
			fmt.Fprintf(&b, "  fwd %s (active=%d tx=%dB rx=%dB)\n", fw.ID, fw.Active, fw.TXBytes, fw.RXBytes)
		}
	}
	if st.TUN.Running || st.TUN.TXPackets > 0 || st.TUN.RXPackets > 0 {
		fmt.Fprintf(&b, "TUN: running=%v adapter=%s vip=%s subnet=%s mtu=%d mss=%d bcastPorts=%v\n",
			st.TUN.Running, st.TUN.AdapterName, st.TUN.VIP, st.TUN.Subnet, st.TUN.MTU, st.TUN.TCPMSS, st.TUN.BroadcastPorts)
		fmt.Fprintf(&b, "  tx=%d(%dB bcast=%d mss=%d err=%d) rx=%d(%dB bcast=%d mss=%d err=%d) drops(non4=%d mal=%d spTX=%d spRX=%d noRt=%d big=%d bcDeny=%d bcRate=%d)\n",
			st.TUN.TXPackets, st.TUN.TXBytes, st.TUN.TXBroadcastPackets, st.TUN.TXMSSClamped, st.TUN.TXErrors,
			st.TUN.RXPackets, st.TUN.RXBytes, st.TUN.RXBroadcastPackets, st.TUN.RXMSSClamped, st.TUN.RXErrors,
			st.TUN.DroppedNonIPv4, st.TUN.DroppedMalformed, st.TUN.DroppedSpoofedTX, st.TUN.DroppedSpoofedRX,
			st.TUN.DroppedNoRoute, st.TUN.DroppedOversized, st.TUN.DroppedBroadcastDenied, st.TUN.DroppedBroadcastRate)
	}
	return b.String()
}

func formatCompactHealthLine(st nodeStatusSnapshot) string {
	base := fmt.Sprintf("[%s] up=%.0fs peers=%d ping=%.1fms voice(on=%v talk=%v tx=%d rx=%d) data(tx=%d rx=%d) err(dec=%d rp=%d ft=%d rl=%d vy=%d f524=%d) relay(s=%d rtx=%d drop=%d)",
		st.Timestamp.Format("15:04:05"),
		st.UptimeSec,
		len(st.VLAN.Peers),
		st.PingRTTMs,
		st.VoiceEnabled,
		st.VoiceTalking,
		st.PacketsSentSpeech,
		st.PacketsRecvSpeech,
		st.PacketsSentData,
		st.PacketsRecvData,
		st.VLAN.DecryptErrors,
		st.VLAN.ReplayDrops,
		st.VLAN.FragTimeouts,
		st.VLAN.DroppedRateLimit,
		st.VLAN.DroppedVoiceYield,
		st.VLAN.CtrlFlood524,
		st.Relay.StreamsOpen,
		st.Relay.TCPRetrans,
		st.Relay.UDPDrops,
	)
	if st.TUN.Running {
		base += fmt.Sprintf(" tun(vip=%s tx=%d rx=%d mss=%d/%d bc=%d/%d big=%d err=%d/%d)",
			st.TUN.VIP, st.TUN.TXPackets, st.TUN.RXPackets,
			st.TUN.TXMSSClamped, st.TUN.RXMSSClamped,
			st.TUN.TXBroadcastPackets, st.TUN.RXBroadcastPackets,
			st.TUN.DroppedOversized, st.TUN.TXErrors, st.TUN.RXErrors)
	}
	return base
}

func formatClientBenchReport(rep *client.VLANBenchReport) string {
	vr := &vlan.BenchReport{
		StartedAt: rep.StartedAt,
		TargetID:  rep.TargetID,
		TargetVIP: rep.TargetVIP,
		MTU:       rep.MTU,
		AllowFrag: rep.AllowFrag,
		Tiers:     make([]vlan.BenchTierResult, len(rep.Tiers)),
	}
	for i, t := range rep.Tiers {
		vr.Tiers[i] = vlan.BenchTierResult(t)
	}
	return vlan.FormatBenchReport(vr)
}

func runNodeCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan on", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f commonNodeFlags
	bindCommonNodeFlags(fs, &f, "WeSpeakVLAN")
	var exposes multiFlag
	var fwds multiFlag
	fs.Var(&exposes, "expose", "Repeatable expose rule proto:port:target (e.g. tcp:9000:echo or tcp:22:127.0.0.1:22)")
	fs.Var(&fwds, "fwd", "Repeatable forward rule proto:listenAddr:peer:remotePort")
	tunOn := fs.Bool("tun", false, "Enable Phase 3 Windows L3 TUN (requires Administrator + -tags experimental_vlan)")
	tunName := fs.String("tun-name", vlan.DefaultTUNAdapterName, "Ephemeral Wintun adapter name")
	wintunPath := fs.String("wintun", "", "Explicit path to trusted wintun.dll (no auto-download)")
	wintunSHA := fs.String("wintun-sha256", "", "Optional SHA-256 hex digest pin for wintun.dll")
	allowUnsignedWintun := fs.Bool("allow-unsigned-wintun", false, "Skip Authenticode check on wintun.dll (not recommended)")
	tunMTU := fs.Int("tun-mtu", 0, "TUN IPv4 MTU (0 follows -mtu; 440 zero-frag or 1280 fragmented)")
	tunMSS := fs.Int("tun-mss", 0, "TCP MSS clamp override (0 = auto MTU - 40)")
	bcastPortsStr := fs.String("bcast-ports", "", "Comma-separated UDP ports allowed for controlled LAN broadcast replication (default deny)")
	bcastPPS := fs.Float64("bcast-pps", vlan.DefaultTUNBroadcastPPS, "Max replicated UDP broadcast packets/sec per node")
	reportInterval := fs.Duration("report-interval", 0, "Optional periodic health summary interval (e.g. 30s for 5-min voice test)")
	noREPL := fs.Bool("no-repl", false, "Disable interactive stdin REPL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	visited := visitedFlags(fs)
	if err := resolveNodeEnv(&f, visited); err != nil {
		return err
	}

	bcastPorts, err := parsePortList(*bcastPortsStr)
	if err != nil {
		return fmt.Errorf("-bcast-ports: %w", err)
	}
	if *tunOn && !client.VLANTUNSupported() {
		return vlan.ErrTUNUnsupported
	}

	parsedExposes := make([]exposeSpec, 0, len(exposes))
	for _, raw := range exposes {
		e, err := parseExposeSpec(raw)
		if err != nil {
			return err
		}
		parsedExposes = append(parsedExposes, e)
	}
	parsedFwds := make([]forwardSpec, 0, len(fwds))
	for _, raw := range fwds {
		fw, err := parseForwardSpec(raw)
		if err != nil {
			return err
		}
		parsedFwds = append(parsedFwds, fw)
	}

	if f.jumbo {
		fmt.Fprintf(stderr, "ts3vlan: WARNING: -jumbo enabled (experimental >500B VoiceWhisper up to %dB UDP; both peers must run self-hosted ts3server)\n", vlan.JumboWhisperWireSize)
	}
	node, err := connectVLANNode(ctx, f, stderr)
	if err != nil {
		return err
	}
	defer node.close(ctx)

	if *tunOn {
		if err := node.c.StartVLANTUN(client.VLANTUNConfig{
			AdapterName:         *tunName,
			WintunPath:          *wintunPath,
			WintunSHA256:        *wintunSHA,
			AllowUnsignedWintun: *allowUnsignedWintun,
			MTU:                 *tunMTU,
			TCPMSS:              *tunMSS,
			BroadcastPorts:      bcastPorts,
			BroadcastPPS:        *bcastPPS,
		}); err != nil {
			return fmt.Errorf("StartVLANTUN: %w", err)
		}
	}

	for _, e := range parsedExposes {
		if err := node.c.ExposeVLANPort(e.proto, e.port, e.target); err != nil {
			return fmt.Errorf("expose %s:%d: %w", e.proto, e.port, err)
		}
	}
	if len(parsedFwds) > 0 {
		if err := node.waitPeers(ctx, 1, 15*time.Second); err != nil {
			fmt.Fprintf(stderr, "ts3vlan: warning: %v (skipping startup -fwd)\n", err)
		} else {
			for _, fw := range parsedFwds {
				info, err := node.c.AddVLANForward(fw.proto, fw.listenAddr, fw.peer, fw.remotePort)
				if err != nil {
					return fmt.Errorf("fwd %s: %w", fw.listenAddr, err)
				}
				fmt.Fprintf(stdout, "forwarding %s\n", info.ID)
			}
		}
	}

	if f.ctl != "" {
		srv, bound, err := startControlServer(f.ctl, f.ctlToken, node)
		if err != nil {
			return fmt.Errorf("control server: %w", err)
		}
		defer func() {
			sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
		fmt.Fprintf(stdout, "control listening on http://%s\n", bound)
	}

	fmt.Fprint(stdout, formatStatusSummary(node.status()))

	if *reportInterval > 0 {
		go func() {
			t := time.NewTicker(*reportInterval)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-node.doneCh:
					return
				case <-t.C:
					fmt.Fprintln(stdout, formatCompactHealthLine(node.status()))
				}
			}
		}()
	}

	if *noREPL {
		<-ctx.Done()
		close(node.doneCh)
		return nil
	}

	fmt.Fprintln(stdout, "REPL ready (status|peers|channels|join|ping|bench|expose|unexpose|fwd|unfwd|rekey|off|on|quit)")
	sc := bufio.NewScanner(os.Stdin)
	lineCh := make(chan string)
	go func() {
		defer close(lineCh)
		for sc.Scan() {
			lineCh <- sc.Text()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			close(node.doneCh)
			return nil
		case line, ok := <-lineCh:
			if !ok {
				// Non-interactive stdin closed; keep running until signal.
				<-ctx.Done()
				close(node.doneCh)
				return nil
			}
			quit := execREPLLine(ctx, node, strings.TrimSpace(line), stdout)
			if quit {
				close(node.doneCh)
				return nil
			}
		}
	}
}

func execREPLLine(ctx context.Context, node *vlanNode, line string, out io.Writer) bool {
	if line == "" {
		return false
	}
	parts := strings.Fields(line)
	cmd := strings.ToLower(parts[0])
	switch cmd {
	case "quit", "exit":
		return true
	case "status":
		fmt.Fprint(out, formatStatusSummary(node.status()))
	case "peers":
		for _, p := range node.c.VLANStatus().Peers {
			fmt.Fprintf(out, "id=%d vip=%s est=%v gk=%v epoch=%d mtu=%d frag=%v jumbo=%v\n",
				p.ClientID, p.VIP, p.Established, p.HasGroupKey, p.Epoch, p.MTU, p.Frag, p.Jumbo)
		}
	case "channels":
		var ownCID protocol.ChannelId
		if me, ok := node.c.Book().OwnClient(); ok {
			ownCID = me.Channel
		}
		for _, ch := range node.c.Book().Channels() {
			mark := " "
			if ch.Id == ownCID {
				mark = "*"
			}
			fmt.Fprintf(out, "%s cid=%d name=%s\n", mark, ch.Id, ch.Name)
		}
	case "join":
		if len(parts) < 2 {
			fmt.Fprintln(out, "usage: join <cid|name> [password]")
			return false
		}
		pw := ""
		if len(parts) >= 3 {
			pw = parts[2]
		}
		if id, err := strconv.ParseUint(parts[1], 10, 64); err == nil && id > 0 {
			if err := node.c.JoinChannel(ctx, protocol.ChannelId(id), pw); err != nil {
				fmt.Fprintf(out, "error: %v\n", err)
			} else {
				fmt.Fprintf(out, "joined cid=%d (check status for updated VLAN VIP/subnet)\n", id)
			}
		} else {
			ch, err := node.c.JoinChannelByName(ctx, parts[1], pw)
			if err != nil {
				fmt.Fprintf(out, "error: %v\n", err)
			} else {
				fmt.Fprintf(out, "joined cid=%d name=%s (check status for updated VLAN VIP/subnet)\n", ch.Id, ch.Name)
			}
		}
	case "on":
		if err := node.c.EnableVLAN(ctx); err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
		} else {
			fmt.Fprintln(out, "vlan enabled")
		}
	case "off":
		if err := node.c.DisableVLAN(ctx); err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
		} else {
			fmt.Fprintln(out, "vlan disabled")
		}
	case "rekey":
		if err := node.c.RekeyVLAN(ctx); err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
		} else {
			fmt.Fprintln(out, "rekey dispatched")
		}
	case "ping":
		peer := "first"
		size := 440
		count := 5
		if len(parts) >= 2 {
			peer = parts[1]
		}
		if len(parts) >= 3 {
			if v, err := strconv.Atoi(parts[2]); err == nil {
				size = v
			}
		}
		if len(parts) >= 4 {
			if v, err := strconv.Atoi(parts[3]); err == nil {
				count = v
			}
		}
		peerID, err := node.resolvePeerID(peer)
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return false
		}
		rep, err := node.c.RunVLANBench(ctx, peerID, client.VLANBenchConfig{
			Sizes:    []int{size},
			Count:    count,
			Interval: 150 * time.Millisecond,
		})
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return false
		}
		fmt.Fprint(out, formatClientBenchReport(rep))
	case "bench":
		peer := "first"
		count := 50
		interval := 100 * time.Millisecond
		if len(parts) >= 2 {
			peer = parts[1]
		}
		if len(parts) >= 3 {
			if v, err := strconv.Atoi(parts[2]); err == nil {
				count = v
			}
		}
		if len(parts) >= 4 {
			if d, err := time.ParseDuration(parts[3]); err == nil {
				interval = d
			}
		}
		peerID, err := node.resolvePeerID(peer)
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return false
		}
		rep, err := node.c.RunVLANBench(ctx, peerID, client.VLANBenchConfig{
			Sizes:    []int{vlan.DefaultMTU, vlan.FragMTU},
			Count:    count,
			Interval: interval,
		})
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return false
		}
		fmt.Fprint(out, formatClientBenchReport(rep))
	case "expose":
		if len(parts) != 2 {
			fmt.Fprintln(out, "usage: expose proto:port:target")
			return false
		}
		e, err := parseExposeSpec(parts[1])
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return false
		}
		if err := node.c.ExposeVLANPort(e.proto, e.port, e.target); err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
		} else {
			fmt.Fprintf(out, "exposed %s:%d -> %s\n", e.proto, e.port, e.target)
		}
	case "unexpose":
		if len(parts) != 2 {
			fmt.Fprintln(out, "usage: unexpose proto:port")
			return false
		}
		p, portStr, ok := strings.Cut(parts[1], ":")
		port, err := parsePort(portStr)
		if !ok || err != nil {
			fmt.Fprintln(out, "usage: unexpose proto:port")
			return false
		}
		node.c.UnexposeVLANPort(p, port)
		fmt.Fprintf(out, "unexposed %s:%d\n", p, port)
	case "fwd":
		if len(parts) != 2 {
			fmt.Fprintln(out, "usage: fwd proto:listenAddr:peer:remotePort")
			return false
		}
		fw, err := parseForwardSpec(parts[1])
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return false
		}
		info, err := node.c.AddVLANForward(fw.proto, fw.listenAddr, fw.peer, fw.remotePort)
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
		} else {
			fmt.Fprintf(out, "forwarding %s\n", info.ID)
		}
	case "unfwd":
		if len(parts) != 2 {
			fmt.Fprintln(out, "usage: unfwd <id>")
			return false
		}
		if err := node.c.RemoveVLANForward(parts[1]); err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
		} else {
			fmt.Fprintf(out, "removed %s\n", parts[1])
		}
	default:
		fmt.Fprintln(out, "commands: status|peers|channels|join|ping|bench|expose|unexpose|fwd|unfwd|rekey|off|on|quit")
	}
	return false
}

func runOffCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan off", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ctl := fs.String("ctl", "127.0.0.1:17777", "Loopback control endpoint of running node")
	token := fs.String("ctl-token", "", "Optional shared token")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := doControlCall(ctx, *ctl, *token, "POST", "/off", nil, nil); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "vlan disabled")
	return nil
}

func runStatusCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ctl := fs.String("ctl", "127.0.0.1:17777", "Loopback control endpoint of running node")
	token := fs.String("ctl-token", "", "Optional shared token")
	jsonOut := fs.Bool("json", false, "Print JSON status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var st nodeStatusSnapshot
	if err := doControlCall(ctx, *ctl, *token, "GET", "/status", nil, &st); err != nil {
		return err
	}
	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	fmt.Fprint(stdout, formatStatusSummary(st))
	return nil
}

func runRetryCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan retry", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ctl := fs.String("ctl", "127.0.0.1:17777", "Loopback control endpoint of running node")
	token := fs.String("ctl-token", "", "Optional shared token")
	peer := fs.String("peer", "", "Optional target peer VIP or ClientId (empty/all resets all peers)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := doControlCall(ctx, *ctl, *token, "POST", "/p2p/retry", ctlIDReq{ID: *peer}, nil); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "p2p retry triggered")
	return nil
}

func parseSTUNServerList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if tok := strings.TrimSpace(p); tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

func runPingCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan ping", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f commonNodeFlags
	bindCommonNodeFlags(fs, &f, "WeSpeakVLANPing")
	peer := fs.String("peer", "first", "Target peer VIP, ClientId, or 'first'")
	size := fs.Int("size", vlan.DefaultMTU, "DataPing payload bytes (12..1280)")
	count := fs.Int("count", 10, "Number of DataPing probes")
	interval := fs.Duration("interval", 150*time.Millisecond, "Interval between DataPing probes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if f.ctl != "" {
		var rep client.VLANBenchReport
		req := ctlBenchReq{
			Peer:       *peer,
			Sizes:      []int{*size},
			Count:      *count,
			IntervalMs: int(interval.Milliseconds()),
		}
		if err := doControlCall(ctx, f.ctl, f.ctlToken, "POST", "/bench", req, &rep); err != nil {
			return err
		}
		fmt.Fprint(stdout, formatClientBenchReport(&rep))
		return nil
	}
	if err := resolveNodeEnv(&f, visitedFlags(fs)); err != nil {
		return err
	}
	if f.jumbo {
		fmt.Fprintf(stderr, "ts3vlan: WARNING: -jumbo enabled (experimental >500B VoiceWhisper up to %dB UDP; both peers must run self-hosted ts3server)\n", vlan.JumboWhisperWireSize)
	}
	node, err := connectVLANNode(ctx, f, stderr)
	if err != nil {
		return err
	}
	defer node.close(ctx)
	if err := node.waitPeers(ctx, 1, 15*time.Second); err != nil {
		return err
	}
	peerID, err := node.resolvePeerID(*peer)
	if err != nil {
		return err
	}
	rep, err := node.c.RunVLANBench(ctx, peerID, client.VLANBenchConfig{
		Sizes:    []int{*size},
		Count:    *count,
		Interval: *interval,
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, formatClientBenchReport(rep))
	return nil
}

func runBenchCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f commonNodeFlags
	bindCommonNodeFlags(fs, &f, "WeSpeakVLANBenchTX")
	nickRX := fs.String("nick-rx", "WeSpeakVLANBenchRX", "RX bot nickname for -pair mode")
	pair := fs.Bool("pair", false, "Spawn two local VLAN nodes (TX+RX) in one command to benchmark 440B vs 1280B")
	peer := fs.String("peer", "first", "Target peer VIP, ClientId, or 'first'")
	sizesStr := fs.String("sizes", "440,1280", "Comma-separated DataPing payload sizes in bytes")
	count := fs.Int("count", 50, "Number of DataPing probes per size tier")
	interval := fs.Duration("interval", 100*time.Millisecond, "Interval between DataPing probes")
	settle := fs.Duration("settle", 1*time.Second, "Wait after each tier for trailing DataPong packets")
	jsonOut := fs.String("json", "", "Write JSON report to path, or '-' for stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sizes, err := parseIntList(*sizesStr)
	if err != nil {
		return fmt.Errorf("-sizes: %w", err)
	}

	var rep *client.VLANBenchReport
	if f.ctl != "" {
		var r client.VLANBenchReport
		req := ctlBenchReq{
			Peer:       *peer,
			Sizes:      sizes,
			Count:      *count,
			IntervalMs: int(interval.Milliseconds()),
			SettleMs:   int(settle.Milliseconds()),
		}
		if err := doControlCall(ctx, f.ctl, f.ctlToken, "POST", "/bench", req, &r); err != nil {
			return err
		}
		rep = &r
	} else {
		if err := resolveNodeEnv(&f, visitedFlags(fs)); err != nil {
			return err
		}
		if f.jumbo {
			fmt.Fprintf(stderr, "ts3vlan: WARNING: -jumbo enabled (experimental >500B VoiceWhisper up to %dB UDP; both peers must run self-hosted ts3server)\n", vlan.JumboWhisperWireSize)
		}
		nodeTX, err := connectVLANNode(ctx, f, stderr)
		if err != nil {
			return err
		}
		defer nodeTX.close(ctx)

		var targetID protocol.ClientId
		if *pair {
			fRX := f
			fRX.nick = *nickRX
			nodeRX, err := connectVLANNode(ctx, fRX, stderr)
			if err != nil {
				return fmt.Errorf("RX node: %w", err)
			}
			defer nodeRX.close(ctx)
			if err := nodeTX.waitPeers(ctx, 1, 15*time.Second); err != nil {
				return err
			}
			targetID = nodeRX.c.OwnClientID()
		} else {
			if err := nodeTX.waitPeers(ctx, 1, 15*time.Second); err != nil {
				return err
			}
			targetID, err = nodeTX.resolvePeerID(*peer)
			if err != nil {
				return err
			}
		}
		rep, err = nodeTX.c.RunVLANBench(ctx, targetID, client.VLANBenchConfig{
			Sizes:      sizes,
			Count:      *count,
			Interval:   *interval,
			SettleWait: *settle,
		})
		if err != nil {
			return err
		}
	}

	summary := formatClientBenchReport(rep)
	if *jsonOut == "-" {
		fmt.Fprintln(stderr, summary)
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	fmt.Fprint(stdout, summary)
	if *jsonOut != "" {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*jsonOut, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func runFwdCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ts3vlan fwd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f commonNodeFlags
	bindCommonNodeFlags(fs, &f, "WeSpeakVLANFwd")
	spec := fs.String("spec", "", "Forward spec: proto:listenAddr:peer:remotePort")
	removeID := fs.String("rm", "", "Remove an existing forward ID (requires -ctl)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *removeID != "" {
		if f.ctl == "" {
			return errors.New("-rm requires -ctl")
		}
		if err := doControlCall(ctx, f.ctl, f.ctlToken, "POST", "/unfwd", ctlIDReq{ID: *removeID}, nil); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "removed %s\n", *removeID)
		return nil
	}
	fw, err := parseForwardSpec(*spec)
	if err != nil {
		return err
	}
	if f.ctl != "" {
		var info client.VLANForwardInfo
		req := ctlFwdReq{
			Proto:      fw.proto,
			ListenAddr: fw.listenAddr,
			Peer:       fw.peer,
			RemotePort: fw.remotePort,
		}
		if err := doControlCall(ctx, f.ctl, f.ctlToken, "POST", "/fwd", req, &info); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "forwarding %s\n", info.ID)
		return nil
	}
	if err := resolveNodeEnv(&f, visitedFlags(fs)); err != nil {
		return err
	}
	if f.jumbo {
		fmt.Fprintf(stderr, "ts3vlan: WARNING: -jumbo enabled (experimental >500B VoiceWhisper up to %dB UDP; both peers must run self-hosted ts3server)\n", vlan.JumboWhisperWireSize)
	}
	node, err := connectVLANNode(ctx, f, stderr)
	if err != nil {
		return err
	}
	defer node.close(ctx)
	if err := node.waitPeers(ctx, 1, 15*time.Second); err != nil {
		return err
	}
	info, err := node.c.AddVLANForward(fw.proto, fw.listenAddr, fw.peer, fw.remotePort)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "forwarding %s (press Ctrl+C to stop)\n", info.ID)
	<-ctx.Done()
	return nil
}

func visitedFlags(fs *flag.FlagSet) map[string]bool {
	m := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { m[f.Name] = true })
	return m
}

func parsePortList(s string) ([]uint16, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	out := make([]uint16, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		port, err := parsePort(p)
		if err != nil {
			return nil, err
		}
		out = append(out, port)
	}
	return out, nil
}
