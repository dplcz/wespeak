//go:build !android && !ios

package vlan

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// NATProbeConfig controls the standalone Phase 0 NAT / UPnP / IPv6 baseline probe.
type NATProbeConfig struct {
	EnableSTUN         bool
	EnableUPnP         bool
	EnableNATPMP       bool
	TestPortMap        bool
	EnableIPv6STUN     bool
	STUNServers        []string
	STUNTimeout        time.Duration
	MaxSTUNServersIPv4 int
	MaxSTUNServersIPv6 int
	UPnPTimeout        time.Duration
}

// DefaultNATProbeConfig returns safe defaults for the Phase 0 baseline probe.
// TestPortMap defaults to false so read-only probing never mutates router state unless opted in.
func DefaultNATProbeConfig() NATProbeConfig {
	return NATProbeConfig{
		EnableSTUN:         true,
		EnableUPnP:         true,
		EnableNATPMP:       true,
		TestPortMap:        false,
		EnableIPv6STUN:     true,
		STUNServers:        append([]string(nil), DefaultSTUNServers...),
		STUNTimeout:        defaultSTUNServerTimeout,
		MaxSTUNServersIPv4: defaultSTUNMaxIPv4,
		MaxSTUNServersIPv6: defaultSTUNMaxIPv6,
		UPnPTimeout:        upnpDiscoveryTimeout,
	}
}

// NATProbeReport summarizes one network's Phase 0 NAT, UPnP/NAT-PMP, and IPv6 readiness baseline.
type NATProbeReport struct {
	StartedAt       time.Time            `json:"startedAt"`
	CompletedAt     time.Time            `json:"completedAt"`
	ElapsedMs       int64                `json:"elapsedMs"`
	Local           LocalNetworkSnapshot `json:"local"`
	STUNv4          STUNNATResult        `json:"stunV4"`
	STUNv6          STUNNATResult        `json:"stunV6"`
	UPnP            UPnPProbeResult      `json:"upnp"`
	NATPMP          NATPMPProbeResult    `json:"natPMP"`
	LikelyDoubleNAT bool                 `json:"likelyDoubleNAT,omitempty"`
	LikelyCGNAT     bool                 `json:"likelyCGNAT,omitempty"`
	PublicIPv6Ready bool                 `json:"publicIPv6Ready"`
	Verdict         string               `json:"verdict"`
	Notes           []string             `json:"notes"`
}

// RunNATProbe executes the standalone FEAT-031 Phase 0 network probe with zero TS3 dependency.
func RunNATProbe(ctx context.Context, cfg NATProbeConfig) (*NATProbeReport, error) {
	started := time.Now().UTC()
	report := &NATProbeReport{
		StartedAt: started,
	}

	snap, err := CollectLocalNetworkSnapshot()
	if err != nil {
		report.Notes = append(report.Notes, fmt.Sprintf("collect local interfaces: %v", err))
	}
	report.Local = snap

	var localPubIPv4 []netip.Addr
	var localPubIPv6 []netip.Addr
	for _, a := range snap.Addresses {
		if a.Excluded || a.Scope != "public" {
			continue
		}
		ip, err := netip.ParseAddr(a.Address)
		if err != nil {
			continue
		}
		if a.Family == "ip4" {
			localPubIPv4 = append(localPubIPv4, ip)
		} else if a.Family == "ip6" && a.PreferredGlobalV6 {
			localPubIPv6 = append(localPubIPv6, ip)
		}
	}

	var gwIP, gwLocalIP netip.Addr
	var gwPrefix netip.Prefix
	if snap.DefaultGateway != "" {
		gwIP, _ = netip.ParseAddr(snap.DefaultGateway)
	}
	if snap.GatewayLocalIP != "" {
		gwLocalIP, _ = netip.ParseAddr(snap.GatewayLocalIP)
	}
	if snap.GatewayPrefix != "" {
		gwPrefix, _ = netip.ParsePrefix(snap.GatewayPrefix)
	}

	report.STUNv4 = ProbeSTUNDetailed(ctx, STUNProbeOptions{
		Servers:          cfg.STUNServers,
		Network:          "ip4",
		PerServerTimeout: cfg.STUNTimeout,
		MaxServers:       cfg.MaxSTUNServersIPv4,
		LocalPublicIPs:   localPubIPv4,
		Disabled:         !cfg.EnableSTUN,
	})

	if cfg.EnableSTUN && cfg.EnableIPv6STUN && len(localPubIPv6) > 0 && ctx.Err() == nil {
		v6Servers := cfg.STUNServers
		if len(v6Servers) == 0 || stringSlicesEqual(v6Servers, DefaultSTUNServers) {
			v6Servers = DefaultIPv6STUNServers
		}
		report.STUNv6 = ProbeSTUNDetailed(ctx, STUNProbeOptions{
			Servers:          v6Servers,
			Network:          "ip6",
			PerServerTimeout: cfg.STUNTimeout,
			MaxServers:       cfg.MaxSTUNServersIPv6,
			LocalPublicIPs:   localPubIPv6,
		})
	} else {
		report.STUNv6 = STUNNATResult{
			Family:   "ip6",
			Disabled: !cfg.EnableSTUN || !cfg.EnableIPv6STUN,
			NATType:  NATTypeUnknown,
		}
		if cfg.EnableSTUN && cfg.EnableIPv6STUN && len(localPubIPv6) == 0 {
			report.STUNv6.Error = "no preferred global IPv6 unicast address on non-excluded adapters"
		}
	}

	if ctx.Err() == nil {
		report.UPnP = ProbeUPnPIGD(ctx, UPnPProbeOptions{
			Gateway:       gwIP,
			GatewayPrefix: gwPrefix,
			LocalIP:       gwLocalIP,
			TestPortMap:   cfg.TestPortMap,
			Timeout:       cfg.UPnPTimeout,
			Disabled:      !cfg.EnableUPnP,
		})
	}
	if ctx.Err() == nil {
		report.NATPMP = ProbeNATPMP(ctx, NATPMPProbeOptions{
			Gateway:     gwIP,
			TestPortMap: cfg.TestPortMap,
			Timeout:     cfg.UPnPTimeout,
			Disabled:    !cfg.EnableNATPMP,
		})
	}

	evaluateNATProbeReport(report)
	report.CompletedAt = time.Now().UTC()
	report.ElapsedMs = report.CompletedAt.Sub(started).Milliseconds()
	return report, ctx.Err()
}

func evaluateNATProbeReport(r *NATProbeReport) {
	if r.UPnP.Found {
		switch r.UPnP.ExternalIPClass {
		case "double_nat":
			r.LikelyDoubleNAT = true
		case "cgnat":
			r.LikelyCGNAT = true
		}
	}
	if r.NATPMP.Found {
		switch r.NATPMP.ExternalIPClass {
		case "double_nat":
			r.LikelyDoubleNAT = true
		case "cgnat":
			r.LikelyCGNAT = true
		}
	}
	if r.Local.GlobalIPv6Count > 0 {
		for _, s := range r.STUNv6.Samples {
			if s.Error == "" && s.MappedAddr != "" {
				r.PublicIPv6Ready = true
				break
			}
		}
	}

	upnpPublic := (r.UPnP.Found && r.UPnP.ExternalIPClass == "public") || (r.NATPMP.Found && r.NATPMP.ExternalIPClass == "public")

	switch {
	case r.STUNv4.NATType == NATTypeOpen:
		r.Verdict = "p2p_direct_open"
		r.Notes = append(r.Notes, "IPv4 appears directly reachable (no NAT rewrite); P2P direct success rate is very high.")
	case upnpPublic:
		r.Verdict = "p2p_direct_upnp"
		r.Notes = append(r.Notes, "Gateway exposes public IPv4 via UPnP IGD / NAT-PMP; port mapping can bypass NAT restrictions (~95%).")
	case r.STUNv4.NATType == NATTypeCone:
		r.Verdict = "p2p_direct_cone"
		r.Notes = append(r.Notes, "IPv4 mapping is Endpoint-Independent (cone); hole punching succeeds against other cones (~85-95%) and may attempt bounded prediction against sequential symmetric peers.")
	case r.STUNv4.NATType == NATTypeSym && r.PublicIPv6Ready:
		r.Verdict = "p2p_ipv6_ready_v4_sym"
		r.Notes = append(r.Notes, "IPv4 is symmetric NAT, but public IPv6 reached STUN; FEAT-031 can bypass IPv4 CGNAT via IPv6 direct path against IPv6-capable peers (~95%+).")
	case r.STUNv4.PortPoolJumped:
		r.Verdict = "p2p_sym_port_bucketed_fallback"
		r.Notes = append(r.Notes, "IPv4 looked sequential/cone on dstPort=3478, but a non-3478 STUN check jumped to a different port pool; port prediction is disabled and FEAT-031 fast-falls back to WhisperDataPlane.")
	case r.STUNv4.NATType == NATTypeSym && (r.STUNv4.SymmetricPattern == SymPatternSequential || r.STUNv4.SymmetricPattern == SymPatternNearSequential):
		r.Verdict = "p2p_sym_sequential"
		r.Notes = append(r.Notes, fmt.Sprintf("IPv4 is symmetric NAT with small step deltas (%v); bounded prediction only helps against cone peers (~30-60%%), and dual symmetric falls back to WhisperDataPlane.", r.STUNv4.Deltas))
	case r.STUNv4.NATType == NATTypeSym:
		r.Verdict = "p2p_sym_random_fallback"
		r.Notes = append(r.Notes, "IPv4 is symmetric NAT without usable IPv6 or public UPnP; dual symmetric IPv4 has ~0% direct rate and FEAT-031 should fast-fallback (<1.2s) to WhisperDataPlane.")
	default:
		r.Verdict = "inconclusive"
		r.Notes = append(r.Notes, "Insufficient STUN responses to classify IPv4 NAT mapping behavior.")
	}

	if r.LikelyDoubleNAT {
		r.Notes = append(r.Notes, "Gateway reports a private RFC 1918 external IP (likely double NAT, e.g. ISP modem router + secondary router). Consider bridge mode on the modem if feasible.")
	}
	if r.LikelyCGNAT {
		r.Notes = append(r.Notes, "Gateway reports an RFC 6598 CGNAT IP (100.64.0.0/10); UPnP/NAT-PMP mappings will be discarded by FEAT-031.")
	}
	if r.STUNv4.MultiExternalIP {
		r.Notes = append(r.Notes, "Multiple distinct external IPv4 addresses observed across STUN targets (carrier multi-WAN / CGNAT IP pool).")
	}
	if r.STUNv4.HadGapBetweenSamples {
		r.Notes = append(r.Notes, "At least one STUN target timed out between successful samples; observed port delta may skip an allocated port.")
	}
	if r.Local.GlobalIPv6Count > 0 && !r.PublicIPv6Ready && !r.STUNv6.Disabled {
		r.Notes = append(r.Notes, "Local preferred global IPv6 address exists, but no IPv6 STUN server responded (check IPv6 egress or firewall).")
	}
	if r.UPnP.RejectedSSDP > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("SSDP SSRF guard rejected %d off-subnet or non-private LOCATION header(s).", r.UPnP.RejectedSSDP))
	}
	if r.STUNv4.Disabled {
		r.Notes = append(r.Notes, "STUN probing was disabled (-no-stun); zero external STUN DNS/UDP packets were sent.")
	}
}

// RedactAddr masks public IPv4/IPv6 prefixes while preserving host:port structure and private/LAN readability.
func RedactAddr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		return fmt.Sprintf("%s:%d", redactIP(ap.Addr()), ap.Port())
	}
	if ip, err := netip.ParseAddr(raw); err == nil {
		return redactIP(ip)
	}
	return raw
}

func redactIP(ip netip.Addr) string {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || IsPrivateIPv4(ip) || IsCGNATIPv4(ip) || prefixULA.Contains(ip) {
		return ip.String()
	}
	if ip.Is4() {
		b := ip.As4()
		return fmt.Sprintf("%d.%d.*.*", b[0], b[1])
	}
	if ip.Is6() {
		s := ip.String()
		parts := strings.Split(s, ":")
		if len(parts) >= 2 {
			return parts[0] + ":" + parts[1] + ":*"
		}
		return "*:*"
	}
	return "*"
}

// RedactNATProbeReport returns a shallow/deep copy with public IP addresses masked.
func RedactNATProbeReport(r *NATProbeReport) *NATProbeReport {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Local.Addresses = append([]LocalAddrInfo(nil), r.Local.Addresses...)
	for i := range cp.Local.Addresses {
		cp.Local.Addresses[i].Address = RedactAddr(cp.Local.Addresses[i].Address)
	}
	cp.Local.DefaultGateway = RedactAddr(cp.Local.DefaultGateway)
	cp.Local.GatewayLocalIP = RedactAddr(cp.Local.GatewayLocalIP)
	cp.STUNv4 = redactSTUNResult(r.STUNv4)
	cp.STUNv6 = redactSTUNResult(r.STUNv6)
	cp.UPnP.ExternalIP = RedactAddr(r.UPnP.ExternalIP)
	cp.NATPMP.ExternalIP = RedactAddr(r.NATPMP.ExternalIP)
	return &cp
}

func redactSTUNResult(in STUNNATResult) STUNNATResult {
	out := in
	out.ExtIP = RedactAddr(in.ExtIP)
	out.LocalAddr = RedactAddr(in.LocalAddr)
	if len(in.Samples) > 0 {
		out.Samples = make([]STUNSample, len(in.Samples))
		for i, s := range in.Samples {
			s.MappedAddr = RedactAddr(s.MappedAddr)
			s.ResolvedIP = RedactAddr(s.ResolvedIP)
			out.Samples[i] = s
		}
	}
	if in.AltPortSample != nil {
		cp := *in.AltPortSample
		cp.MappedAddr = RedactAddr(cp.MappedAddr)
		cp.ResolvedIP = RedactAddr(cp.ResolvedIP)
		out.AltPortSample = &cp
	}
	return out
}

// FormatNATProbeReport formats a human-readable Phase 0 NAT baseline summary.
// Public IPs are masked unless showIP is true.
func FormatNATProbeReport(r *NATProbeReport, showIP bool) string {
	if r == nil {
		return ""
	}
	view := r
	if !showIP {
		view = RedactNATProbeReport(r)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== FEAT-031 Phase 0 NAT Probe (%s, %d ms) ===\n", view.Local.Platform, view.ElapsedMs)
	fmt.Fprintf(&b, "Verdict: %s\n", view.Verdict)
	if !showIP {
		fmt.Fprintln(&b, "Privacy: public IPs redacted (pass -show-ip to display raw addresses)")
	}

	fmt.Fprintf(&b, "\n[Local Network]\n")
	if view.Local.DefaultGateway != "" {
		fmt.Fprintf(&b, "  Default Gateway : %s (subnet=%s local=%s adapter=%s)\n",
			view.Local.DefaultGateway, view.Local.GatewayPrefix, view.Local.GatewayLocalIP, view.Local.GatewayAdapter)
	} else {
		fmt.Fprintln(&b, "  Default Gateway : (not detected)")
	}
	excluded := 0
	for _, a := range view.Local.Addresses {
		if a.Excluded {
			excluded++
		}
	}
	fmt.Fprintf(&b, "  Addresses       : total=%d excluded=%d public_v4=%d preferred_global_v6=%d (detailed_v6=%v)\n",
		len(view.Local.Addresses), excluded, view.Local.PublicIPv4Count, view.Local.GlobalIPv6Count, view.Local.HasDetailedIPv6)
	for _, a := range view.Local.Addresses {
		if a.Excluded && a.Scope != "vlan_tun" && a.Scope != "cgnat" {
			continue
		}
		extra := ""
		if a.Family == "ip6" && view.Local.HasDetailedIPv6 {
			extra = fmt.Sprintf(" dad=%s suffix=%s pref_life=%ds", a.DadState, a.SuffixOrigin, a.PreferredLifetime)
		}
		if a.Excluded {
			extra += fmt.Sprintf(" [EXCLUDED:%s]", a.ExcludeReason)
		}
		fmt.Fprintf(&b, "    - %s %s/%d (%s, %s)%s\n", a.Family, a.Address, a.PrefixLength, a.Scope, a.AdapterName, extra)
	}

	writeSTUNSection(&b, "STUN IPv4", view.STUNv4)
	writeSTUNSection(&b, "STUN IPv6", view.STUNv6)

	fmt.Fprintf(&b, "\n[UPnP IGD]\n")
	switch {
	case view.UPnP.Disabled:
		fmt.Fprintln(&b, "  Disabled")
	case !view.UPnP.Found:
		fmt.Fprintf(&b, "  Not found (rejected_ssdp=%d, %d ms): %s\n", view.UPnP.RejectedSSDP, view.UPnP.ElapsedMs, view.UPnP.Error)
	default:
		fmt.Fprintf(&b, "  Found: %s extIP=%s class=%s rejected_ssdp=%d (%d ms)\n",
			view.UPnP.ServiceType, view.UPnP.ExternalIP, view.UPnP.ExternalIPClass, view.UPnP.RejectedSSDP, view.UPnP.ElapsedMs)
		if view.UPnP.MapTested {
			fmt.Fprintf(&b, "  PortMap round-trip: add=%v port=%d delete=%v\n",
				view.UPnP.MapSucceeded, view.UPnP.MappedPort, view.UPnP.CleanupSucceeded)
		}
		if view.UPnP.Error != "" {
			fmt.Fprintf(&b, "  Note: %s\n", view.UPnP.Error)
		}
	}

	fmt.Fprintf(&b, "\n[NAT-PMP]\n")
	switch {
	case view.NATPMP.Disabled:
		fmt.Fprintln(&b, "  Disabled")
	case !view.NATPMP.Found:
		fmt.Fprintf(&b, "  Not found (%d ms): %s\n", view.NATPMP.ElapsedMs, view.NATPMP.Error)
	default:
		fmt.Fprintf(&b, "  Found: extIP=%s class=%s (%d ms)\n",
			view.NATPMP.ExternalIP, view.NATPMP.ExternalIPClass, view.NATPMP.ElapsedMs)
		if view.NATPMP.MapTested {
			fmt.Fprintf(&b, "  PortMap round-trip: add=%v port=%d delete=%v\n",
				view.NATPMP.MapSucceeded, view.NATPMP.MappedPort, view.NATPMP.CleanupSucceeded)
		}
		if view.NATPMP.Error != "" {
			fmt.Fprintf(&b, "  Note: %s\n", view.NATPMP.Error)
		}
	}

	if len(view.Notes) > 0 {
		fmt.Fprintf(&b, "\n[Assessment Notes]\n")
		for _, n := range view.Notes {
			fmt.Fprintf(&b, "  * %s\n", n)
		}
	}
	return b.String()
}

func writeSTUNSection(b *strings.Builder, title string, res STUNNATResult) {
	fmt.Fprintf(b, "\n[%s]\n", title)
	if res.Disabled {
		fmt.Fprintln(b, "  Disabled (zero external STUN packets sent)")
		return
	}
	fmt.Fprintf(b, "  NAT Type : %s", res.NATType)
	if res.SymmetricPattern != SymPatternNone {
		fmt.Fprintf(b, " (pattern=%s", res.SymmetricPattern)
		if res.HasDelta {
			fmt.Fprintf(b, " constant_delta=%+d", res.ConstantDelta)
		}
		fmt.Fprintf(b, " deltas=%v max_abs=%d)", res.Deltas, res.MaxAbsDelta)
	}
	fmt.Fprintf(b, " (%d ms)\n", res.ElapsedMs)
	if res.ExtIP != "" {
		fmt.Fprintf(b, "  Ext IP   : %s (multi_ip=%v distinct_servers=%d)\n", res.ExtIP, res.MultiExternalIP, res.DistinctServerIPs)
	}
	if res.Error != "" {
		fmt.Fprintf(b, "  Error    : %s\n", res.Error)
	}
	for _, s := range res.Samples {
		if s.Error != "" {
			fmt.Fprintf(b, "    - %-28s (%s) ERR: %s\n", s.Server, s.ResolvedIP, s.Error)
		} else {
			fmt.Fprintf(b, "    - %-28s (%s) -> %s (%d ms)\n", s.Server, s.ResolvedIP, s.MappedAddr, s.RTTMs)
		}
	}
	if res.AltPortSample != nil {
		s := *res.AltPortSample
		tag := "alt_port"
		if res.PortPoolJumped {
			tag = "alt_port JUMP"
		}
		if s.Error != "" {
			fmt.Fprintf(b, "    - [%s] %-18s (%s) ERR: %s\n", tag, s.Server, s.ResolvedIP, s.Error)
		} else {
			fmt.Fprintf(b, "    - [%s] %-18s (%s) -> %s (%d ms)\n", tag, s.Server, s.ResolvedIP, s.MappedAddr, s.RTTMs)
		}
	}
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
