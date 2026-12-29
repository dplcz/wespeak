//go:build windows && !android && !ios

package vlan

import (
	"fmt"
	"net/netip"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CollectLocalNetworkSnapshot gathers local IPv4/IPv6 addresses, IPv6 DAD/lifetime metadata,
// and the active default IPv4 gateway via iphlpapi!GetAdaptersAddresses (zero CGO).
func CollectLocalNetworkSnapshot() (LocalNetworkSnapshot, error) {
	snap := LocalNetworkSnapshot{
		Platform:        runtime.GOOS,
		HasDetailedIPv6: true,
	}

	flags := uint32(windows.GAA_FLAG_INCLUDE_GATEWAYS |
		windows.GAA_FLAG_SKIP_ANYCAST |
		windows.GAA_FLAG_SKIP_MULTICAST |
		windows.GAA_FLAG_SKIP_DNS_SERVER)

	size := uint32(32 * 1024)
	var buf []byte
	for attempt := 0; attempt < 4; attempt++ {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(
			windows.AF_UNSPEC,
			flags,
			0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])),
			&size,
		)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return snap, fmt.Errorf("GetAdaptersAddresses: %w", err)
		}
		if attempt == 3 {
			return snap, fmt.Errorf("GetAdaptersAddresses: buffer overflow after %d attempts", attempt+1)
		}
	}

	bestGWMetric := ^uint32(0)

	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp {
			continue
		}
		friendly := windows.UTF16PtrToString(aa.FriendlyName)
		desc := windows.UTF16PtrToString(aa.Description)
		adapterExcluded, adapterReason := isExcludedAdapterName(friendly, desc)
		if aa.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			adapterExcluded, adapterReason = true, "loopback"
		}

		var adapterIPv4s []netip.Prefix
		for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
			rawIP := ua.Address.IP()
			if rawIP == nil {
				continue
			}
			ip, ok := netip.AddrFromSlice(rawIP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			prefixLen := ua.OnLinkPrefixLength
			scope := classifyLocalAddrScope(ip)
			excluded, reason := adapterExcluded, adapterReason
			if !excluded {
				switch scope {
				case "vlan_tun", "loopback", "link_local", "ula", "teredo_tunnel", "6to4_tunnel":
					excluded, reason = true, scope
				}
			}

			fam := "ip4"
			if ip.Is6() {
				fam = "ip6"
			} else if prefixLen > 0 && prefixLen <= 32 {
				adapterIPv4s = append(adapterIPv4s, netip.PrefixFrom(ip, int(prefixLen)).Masked())
			}

			info := LocalAddrInfo{
				AdapterName:       friendly,
				Address:           ip.String(),
				PrefixLength:      prefixLen,
				Family:            fam,
				Scope:             scope,
				DadState:          dadStateString(ua.DadState),
				SuffixOrigin:      suffixOriginString(ua.SuffixOrigin),
				PreferredLifetime: ua.PreferredLifetime,
				ValidLifetime:     ua.ValidLifetime,
				Excluded:          excluded,
				ExcludeReason:     reason,
			}

			if ip.Is6() && !excluded && scope == "public" {
				if ua.DadState == windows.IpDadStatePreferred && ua.PreferredLifetime > 0 {
					info.PreferredGlobalV6 = true
					snap.GlobalIPv6Count++
				} else if ua.DadState != windows.IpDadStatePreferred {
					info.Excluded = true
					info.ExcludeReason = "ipv6_" + info.DadState
				} else {
					info.Excluded = true
					info.ExcludeReason = "ipv6_zero_preferred_lifetime"
				}
			}
			if ip.Is4() && !excluded && scope == "public" {
				snap.PublicIPv4Count++
			}
			snap.Addresses = append(snap.Addresses, info)
		}

		if adapterExcluded {
			continue
		}
		for ga := aa.FirstGatewayAddress; ga != nil; ga = ga.Next {
			rawGW := ga.Address.IP()
			if rawGW == nil {
				continue
			}
			gw, ok := netip.AddrFromSlice(rawGW)
			if !ok {
				continue
			}
			gw = gw.Unmap()
			if !gw.Is4() || gw.IsUnspecified() {
				continue
			}
			if aa.Ipv4Metric >= bestGWMetric {
				continue
			}
			bestGWMetric = aa.Ipv4Metric
			snap.DefaultGateway = gw.String()
			snap.GatewayAdapter = friendly
			snap.GatewayPrefix = ""
			snap.GatewayLocalIP = ""
			for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
				lip, ok := netip.AddrFromSlice(ua.Address.IP())
				if !ok {
					continue
				}
				lip = lip.Unmap()
				if !lip.Is4() || ua.OnLinkPrefixLength == 0 || ua.OnLinkPrefixLength > 32 {
					continue
				}
				pfx := netip.PrefixFrom(lip, int(ua.OnLinkPrefixLength)).Masked()
				if pfx.Contains(gw) {
					snap.GatewayPrefix = pfx.String()
					snap.GatewayLocalIP = lip.String()
					break
				}
			}
			if snap.GatewayPrefix == "" && len(adapterIPv4s) > 0 {
				snap.GatewayPrefix = adapterIPv4s[0].String()
			}
		}
	}

	return snap, nil
}

func dadStateString(state int32) string {
	switch state {
	case windows.IpDadStateInvalid:
		return "invalid"
	case windows.IpDadStateTentative:
		return "tentative"
	case windows.IpDadStateDuplicate:
		return "duplicate"
	case windows.IpDadStateDeprecated:
		return "deprecated"
	case windows.IpDadStatePreferred:
		return "preferred"
	default:
		return fmt.Sprintf("unknown(%d)", state)
	}
}

func suffixOriginString(origin int32) string {
	switch origin {
	case windows.IpSuffixOriginOther:
		return "other"
	case windows.IpSuffixOriginManual:
		return "manual"
	case windows.IpSuffixOriginWellKnown:
		return "well_known"
	case windows.IpSuffixOriginDhcp:
		return "dhcp"
	case windows.IpSuffixOriginLinkLayerAddress:
		return "link_layer"
	case windows.IpSuffixOriginRandom:
		return "random_temp"
	default:
		return fmt.Sprintf("origin(%d)", origin)
	}
}
