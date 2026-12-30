//go:build !android && !ios

package vlan

import (
	"net/netip"
	"sort"
)

// CandidatePair represents a same-family (local, remote) probe target ordered by pair priority.
type CandidatePair struct {
	Local    Candidate
	Remote   Candidate
	Priority int
	SameLAN  bool
}

// GatherLocalCandidates converts a LocalNetworkSnapshot plus socket port into a filtered,
// deduplicated, priority-sorted list of up to MaxP2PCandidates local candidates.
// Excludes WeSpeakVLAN (10.244.0.0/16), loopback, link-local, ULA, Teredo, 6to4, and virtual bridges.
func GatherLocalCandidates(snap LocalNetworkSnapshot, localPort uint16, allowHostV4 bool, extra ...Candidate) []Candidate {
	if localPort == 0 {
		return nil
	}
	var hostV6Temp, hostV6Stable, hostV4, vpnV4 []Candidate
	for _, a := range snap.Addresses {
		if a.Excluded {
			continue
		}
		ip, err := netip.ParseAddr(a.Address)
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		switch {
		case a.Family == "ip6" && a.Scope == "public":
			if snap.HasDetailedIPv6 && !a.PreferredGlobalV6 {
				continue
			}
			c := Candidate{
				Type:     CandHostV6,
				Addr:     netip.AddrPortFrom(ip, localPort),
				Priority: PrioHostV6,
			}
			// Prefer RFC 4941 random_temp privacy address ahead of EUI-64/link_layer.
			if a.SuffixOrigin == "random_temp" {
				hostV6Temp = append(hostV6Temp, c)
			} else {
				hostV6Stable = append(hostV6Stable, c)
			}
		case a.Family == "ip4" && a.Scope == "private" && allowHostV4:
			prio := PrioHostV4
			if snap.GatewayLocalIP != "" && a.Address == snap.GatewayLocalIP {
				prio++ // prefer primary default-route NIC
			}
			hostV4 = append(hostV4, Candidate{
				Type:     CandHostV4,
				Addr:     netip.AddrPortFrom(ip, localPort),
				Priority: prio,
			})
		case a.Family == "ip4" && a.Scope == "public" && allowHostV4:
			hostV4 = append(hostV4, Candidate{
				Type:     CandHostV4,
				Addr:     netip.AddrPortFrom(ip, localPort),
				Priority: PrioHostV4 + 2,
			})
		case a.Family == "ip4" && a.Scope == "cgnat" && allowHostV4:
			vpnV4 = append(vpnV4, Candidate{
				Type:     CandVPNV4,
				Addr:     netip.AddrPortFrom(ip, localPort),
				Priority: PrioVPNV4,
			})
		}
	}

	var combined []Candidate
	v6All := append(hostV6Temp, hostV6Stable...)
	if len(v6All) > 2 {
		v6All = v6All[:2]
	}
	combined = append(combined, v6All...)
	if len(hostV4) > 2 {
		sort.SliceStable(hostV4, func(i, j int) bool { return hostV4[i].Priority > hostV4[j].Priority })
		hostV4 = hostV4[:2]
	}
	combined = append(combined, hostV4...)
	combined = append(combined, extra...)
	if len(vpnV4) > 1 {
		vpnV4 = vpnV4[:1]
	}
	combined = append(combined, vpnV4...)

	// Deduplicate by exact AddrPort keeping highest-priority candidate type.
	sort.SliceStable(combined, func(i, j int) bool { return combined[i].Priority > combined[j].Priority })
	seen := make(map[netip.AddrPort]bool, len(combined))
	out := make([]Candidate, 0, MaxP2PCandidates)
	for _, c := range combined {
		if !c.Addr.IsValid() || c.Addr.Port() == 0 {
			continue
		}
		if c.Type == CandHostV4 && !allowHostV4 {
			continue
		}
		if seen[c.Addr] {
			continue
		}
		seen[c.Addr] = true
		out = append(out, c)
		if len(out) >= MaxP2PCandidates {
			break
		}
	}
	return out
}

// PairCandidates forms same-family (local, remote) pairs ordered by priority (capped at MaxP2PCandidatePairs).
// Same-/24 LAN IPv4 pairs are boosted above public paths to avoid Hairpin NAT.
func PairCandidates(local, remote []Candidate, allowHostV4 bool) []CandidatePair {
	var pairs []CandidatePair
	seenRemote := make(map[netip.AddrPort]bool)
	for _, l := range local {
		lIP := l.Addr.Addr().Unmap()
		for _, r := range remote {
			if r.Type == CandHostV4 && !allowHostV4 {
				continue
			}
			rIP := r.Addr.Addr().Unmap()
			if lIP.Is4() != rIP.Is4() {
				continue
			}
			if seenRemote[r.Addr] {
				continue
			}
			lo, hi := l.Priority, r.Priority
			if lo > hi {
				lo, hi = hi, lo
			}
			prio := lo*256 + hi
			sameLAN := false
			if l.Type == CandHostV4 && r.Type == CandHostV4 && lIP.Is4() && rIP.Is4() && IsPrivateIPv4(lIP) && IsPrivateIPv4(rIP) {
				la, ra := lIP.As4(), rIP.As4()
				if la[0] == ra[0] && la[1] == ra[1] && la[2] == ra[2] {
					sameLAN = true
					prio += 1 << 20 // boost same-/24 LAN IPv4 to top priority
				}
			}
			pairs = append(pairs, CandidatePair{
				Local:    l,
				Remote:   r,
				Priority: prio,
				SameLAN:  sameLAN,
			})
			seenRemote[r.Addr] = true
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		return pairs[i].Priority > pairs[j].Priority
	})
	if len(pairs) > MaxP2PCandidatePairs {
		pairs = pairs[:MaxP2PCandidatePairs]
	}
	return pairs
}

func pathModeForCandidate(c Candidate, sameLAN bool) PathMode {
	if sameLAN {
		return PathP2PLAN
	}
	if c.Addr.Addr().Unmap().Is6() {
		return PathP2PV6
	}
	if c.Type == CandHostV4 && IsPrivateIPv4(c.Addr.Addr().Unmap()) {
		return PathP2PLAN
	}
	return PathP2PUDP
}
