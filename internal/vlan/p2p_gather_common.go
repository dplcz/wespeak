//go:build !android && !ios

package vlan

import (
	"net/netip"
	"strings"
)

var (
	prefixTeredo = netip.MustParsePrefix("2001:0::/32")
	prefix6to4   = netip.MustParsePrefix("2002::/16")
)

// LocalAddrInfo describes a discovered local IPv4 or IPv6 unicast address.
type LocalAddrInfo struct {
	AdapterName       string `json:"adapterName"`
	Address           string `json:"address"`
	PrefixLength      uint8  `json:"prefixLength"`
	Family            string `json:"family"`             // "ip4" or "ip6"
	Scope             string `json:"scope"`              // "public", "private", "cgnat", "ula", "teredo_tunnel", "6to4_tunnel", "link_local", "loopback", "vlan_tun"
	DadState          string `json:"dadState,omitempty"` // Windows: "preferred", "deprecated", "tentative", etc.
	SuffixOrigin      string `json:"suffixOrigin,omitempty"`
	PreferredLifetime uint32 `json:"preferredLifetime,omitempty"` // seconds (0xFFFFFFFF = infinite)
	ValidLifetime     uint32 `json:"validLifetime,omitempty"`
	Excluded          bool   `json:"excluded,omitempty"`
	ExcludeReason     string `json:"excludeReason,omitempty"`
	PreferredGlobalV6 bool   `json:"preferredGlobalV6,omitempty"`
}

// LocalNetworkSnapshot holds local addresses and default IPv4 gateway metadata for Phase 0 probing.
type LocalNetworkSnapshot struct {
	Platform        string          `json:"platform"`
	HasDetailedIPv6 bool            `json:"hasDetailedIPv6"`
	DefaultGateway  string          `json:"defaultGateway,omitempty"`
	GatewayPrefix   string          `json:"gatewayPrefix,omitempty"`
	GatewayLocalIP  string          `json:"gatewayLocalIP,omitempty"`
	GatewayAdapter  string          `json:"gatewayAdapter,omitempty"`
	GlobalIPv6Count int             `json:"globalIPv6Count"`
	PublicIPv4Count int             `json:"publicIPv4Count"`
	Addresses       []LocalAddrInfo `json:"addresses"`
}

func isExcludedAdapterName(name, desc string) (bool, string) {
	combined := strings.ToLower(name + " " + desc)
	switch {
	case strings.Contains(combined, "wespeakvlan"):
		return true, "self_vlan_tun"
	case strings.Contains(combined, "wintun"):
		return true, "wintun_tunnel"
	case strings.Contains(combined, "vethernet (wsl") || strings.Contains(combined, "wsl"):
		return true, "virtual_wsl"
	case strings.Contains(combined, "docker"):
		return true, "virtual_docker"
	case strings.Contains(combined, "vmware") || strings.Contains(combined, "vmnet"):
		return true, "virtual_vmware"
	case strings.Contains(combined, "virtualbox") || strings.Contains(combined, "vbox"):
		return true, "virtual_vbox"
	case strings.Contains(combined, "hyper-v") || strings.Contains(combined, "vethernet"):
		return true, "virtual_hyperv"
	case strings.Contains(combined, "teredo"):
		return true, "tunnel_teredo"
	case strings.Contains(combined, "isatap"):
		return true, "tunnel_isatap"
	case strings.Contains(combined, "6to4"):
		return true, "tunnel_6to4"
	case strings.Contains(combined, "loopback"):
		return true, "loopback"
	}
	return false, ""
}

func classifyLocalAddrScope(ip netip.Addr) string {
	ip = ip.Unmap()
	if ip.IsLoopback() {
		return "loopback"
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return "link_local"
	}
	if ip.Is4() {
		if prefixWeSpeakV4.Contains(ip) {
			return "vlan_tun"
		}
		if IsCGNATIPv4(ip) {
			return "cgnat"
		}
		if IsPrivateIPv4(ip) {
			return "private"
		}
		if IsPublicUnicastIPv4(ip) {
			return "public"
		}
		return "other"
	}
	if ip.Is6() {
		if prefixULA.Contains(ip) {
			return "ula"
		}
		if prefixTeredo.Contains(ip) {
			return "teredo_tunnel"
		}
		if prefix6to4.Contains(ip) {
			return "6to4_tunnel"
		}
		if ip.IsGlobalUnicast() {
			return "public"
		}
	}
	return "other"
}
