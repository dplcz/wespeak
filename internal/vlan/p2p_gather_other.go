//go:build !windows && !android && !ios

package vlan

import (
	"net"
	"net/netip"
	"runtime"
)

// CollectLocalNetworkSnapshot gathers local IPv4/IPv6 interface addresses using stdlib net.Interfaces.
// PreferredLifetime / DadState and default gateway discovery are Windows-specific in Phase 0.
func CollectLocalNetworkSnapshot() (LocalNetworkSnapshot, error) {
	snap := LocalNetworkSnapshot{
		Platform:        runtime.GOOS,
		HasDetailedIPv6: false,
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return snap, err
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		excluded, reason := isExcludedAdapterName(iface.Name, "")
		if iface.Flags&net.FlagLoopback != 0 {
			excluded, reason = true, "loopback"
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			ones, _ := ipNet.Mask.Size()
			scope := classifyLocalAddrScope(ip)
			itemExcluded, itemReason := excluded, reason
			if !itemExcluded {
				if scope == "vlan_tun" || scope == "loopback" || scope == "link_local" || scope == "ula" || scope == "teredo_tunnel" || scope == "6to4_tunnel" {
					itemExcluded, itemReason = true, scope
				}
			}
			fam := "ip4"
			if ip.Is6() {
				fam = "ip6"
			}
			info := LocalAddrInfo{
				AdapterName:   iface.Name,
				Address:       ip.String(),
				PrefixLength:  uint8(ones),
				Family:        fam,
				Scope:         scope,
				Excluded:      itemExcluded,
				ExcludeReason: itemReason,
			}
			if ip.Is6() && !itemExcluded && scope == "public" {
				info.PreferredGlobalV6 = true
				snap.GlobalIPv6Count++
			}
			if ip.Is4() && !itemExcluded && scope == "public" {
				snap.PublicIPv4Count++
			}
			snap.Addresses = append(snap.Addresses, info)
		}
	}
	return snap, nil
}
