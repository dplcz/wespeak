//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	// STUNMagicCookie is the fixed RFC 5389 magic cookie (0x2112A442).
	STUNMagicCookie uint32 = 0x2112A442

	// STUNHeaderSize is the fixed RFC 5389 message header length in bytes.
	STUNHeaderSize = 20

	stunBindingRequest       uint16 = 0x0001
	stunBindingSuccess       uint16 = 0x0101
	stunAttrMappedAddress    uint16 = 0x0001
	stunAttrXORMappedAddress uint16 = 0x0020

	stunFamilyIPv4 byte = 0x01
	stunFamilyIPv6 byte = 0x02

	defaultSTUNServerTimeout = 1200 * time.Millisecond
	defaultSTUNMaxIPv4       = 4
	defaultSTUNMaxIPv6       = 2
)

// DefaultSTUNServers lists public STUN endpoints queried by the Phase 0 NAT probe.
// Live-verified globally reachable providers come first; domestic/additional fallbacks follow.
var DefaultSTUNServers = []string{
	"stun.cloudflare.com:3478",
	"global.stun.twilio.com:3478",
	"stun.nextcloud.com:3478",
	"stun.l.google.com:19302",
	"stun.miwifi.com:3478",
	"stun.qq.com:3478",
}

// DefaultIPv6STUNServers lists live-verified dual-stack STUN servers (omits IPv4-only twilio).
var DefaultIPv6STUNServers = []string{
	"stun.cloudflare.com:3478",
	"stun.nextcloud.com:3478",
}

// DefaultNon3478STUNServers lists live-verified STUN endpoints on non-3478 ports used
// to detect port-bucketed NATs that look sequential/cone on 3478 but jump port pools elsewhere.
var DefaultNon3478STUNServers = []string{
	"stun.nextcloud.com:443",
	"stun.relay.metered.ca:80",
}

// NATMappingType classifies RFC 5389 / RFC 4787 NAT mapping behavior.
type NATMappingType string

const (
	NATTypeOpen    NATMappingType = "open"
	NATTypeCone    NATMappingType = "cone"
	NATTypeSym     NATMappingType = "sym"
	NATTypeUnknown NATMappingType = "unknown"
)

// SymmetricPattern summarizes observed port allocation steps for symmetric NATs.
type SymmetricPattern string

const (
	SymPatternNone           SymmetricPattern = ""
	SymPatternSequential     SymmetricPattern = "sequential"      // constant delta, 0 < |delta| <= 16
	SymPatternNearSequential SymmetricPattern = "near_sequential" // same-sign small deltas, 0 < |delta| <= 16
	SymPatternConstantWide   SymmetricPattern = "constant_wide"   // constant delta, |delta| > 16
	SymPatternRandom         SymmetricPattern = "random"
	SymPatternSingleDelta    SymmetricPattern = "single_delta" // only 2 valid samples; cannot confirm constancy
	SymPatternPortBucketed   SymmetricPattern = "port_bucketed"
)

// STUNSample records a single STUN Binding exchange result.
type STUNSample struct {
	Server     string `json:"server"`
	ResolvedIP string `json:"resolvedIP,omitempty"`
	Port       uint16 `json:"port"`
	MappedAddr string `json:"mappedAddr,omitempty"`
	RTTMs      int64  `json:"rttMs,omitempty"`
	Error      string `json:"error,omitempty"`
}

// STUNNATResult holds the classified NAT mapping outcome for one address family.
type STUNNATResult struct {
	Family               string           `json:"family"` // "ip4" or "ip6"
	Disabled             bool             `json:"disabled,omitempty"`
	LocalAddr            string           `json:"localAddr,omitempty"`
	NATType              NATMappingType   `json:"natType"`
	SymmetricPattern     SymmetricPattern `json:"symmetricPattern,omitempty"`
	ExtIP                string           `json:"extIP,omitempty"`
	MultiExternalIP      bool             `json:"multiExternalIP,omitempty"`
	Deltas               []int            `json:"deltas,omitempty"`
	HasDelta             bool             `json:"hasDelta,omitempty"`
	ConstantDelta        int              `json:"constantDelta,omitempty"`
	MaxAbsDelta          int              `json:"maxAbsDelta,omitempty"`
	HadGapBetweenSamples bool             `json:"hadGapBetweenSamples,omitempty"`
	PortPoolJumped       bool             `json:"portPoolJumped,omitempty"`
	AltPortSample        *STUNSample      `json:"altPortSample,omitempty"`
	DistinctServerIPs    int              `json:"distinctServerIPs"`
	Samples              []STUNSample     `json:"samples,omitempty"`
	ElapsedMs            int64            `json:"elapsedMs"`
	Error                string           `json:"error,omitempty"`
}

// STUNProbeOptions configures STUN NAT mapping probing.
type STUNProbeOptions struct {
	Servers          []string
	AltPortServers   []string // optional non-3478 check targets; nil uses DefaultNon3478STUNServers when Servers uses defaults
	Network          string   // "ip4" or "ip6"
	PerServerTimeout time.Duration
	MaxServers       int
	LocalPublicIPs   []netip.Addr
	Disabled         bool
}

// IsSTUNPacket reports whether b starts with a plausible RFC 5389 STUN header.
func IsSTUNPacket(b []byte) bool {
	if len(b) < STUNHeaderSize {
		return false
	}
	if b[0]&0xC0 != 0 {
		return false
	}
	return binary.BigEndian.Uint32(b[4:8]) == STUNMagicCookie
}

// BuildSTUNBindingRequest constructs a 20-byte RFC 5389 Binding Request with a random 12-byte transaction ID.
func BuildSTUNBindingRequest() (pkt [STUNHeaderSize]byte, txID [12]byte, err error) {
	if _, err = rand.Read(txID[:]); err != nil {
		return pkt, txID, fmt.Errorf("stun: generate txid: %w", err)
	}
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(pkt[2:4], 0)
	binary.BigEndian.PutUint32(pkt[4:8], STUNMagicCookie)
	copy(pkt[8:20], txID[:])
	return pkt, txID, nil
}

// ParseSTUNBindingResponse validates an RFC 5389 Binding Success Response and returns the mapped address.
// XOR-MAPPED-ADDRESS (0x0020) is preferred over MAPPED-ADDRESS (0x0001).
func ParseSTUNBindingResponse(b []byte, wantTxID [12]byte) (netip.AddrPort, error) {
	if len(b) < STUNHeaderSize {
		return netip.AddrPort{}, errors.New("stun: packet too short")
	}
	msgType := binary.BigEndian.Uint16(b[0:2])
	if msgType != stunBindingSuccess {
		return netip.AddrPort{}, fmt.Errorf("stun: unexpected message type 0x%04x", msgType)
	}
	msgLen := int(binary.BigEndian.Uint16(b[2:4]))
	if msgLen%4 != 0 || STUNHeaderSize+msgLen > len(b) {
		return netip.AddrPort{}, fmt.Errorf("stun: invalid message length %d (packet len %d)", msgLen, len(b))
	}
	if binary.BigEndian.Uint32(b[4:8]) != STUNMagicCookie {
		return netip.AddrPort{}, errors.New("stun: bad magic cookie")
	}
	if !bytes.Equal(b[8:20], wantTxID[:]) {
		return netip.AddrPort{}, errors.New("stun: transaction ID mismatch")
	}

	end := STUNHeaderSize + msgLen
	pos := STUNHeaderSize
	var mapped netip.AddrPort
	var hasMapped bool
	var xorMapped netip.AddrPort
	var hasXOR bool

	for pos < end {
		if end-pos < 4 {
			return netip.AddrPort{}, errors.New("stun: truncated attribute header")
		}
		attrType := binary.BigEndian.Uint16(b[pos : pos+2])
		attrLen := int(binary.BigEndian.Uint16(b[pos+2 : pos+4]))
		pos += 4
		if end-pos < attrLen {
			return netip.AddrPort{}, fmt.Errorf("stun: truncated attribute 0x%04x", attrType)
		}
		val := b[pos : pos+attrLen]
		pos += attrLen
		if rem := attrLen % 4; rem != 0 {
			pad := 4 - rem
			if end-pos < pad {
				return netip.AddrPort{}, errors.New("stun: truncated attribute padding")
			}
			pos += pad
		}

		switch attrType {
		case stunAttrXORMappedAddress:
			ap, err := parseSTUNAddrAttr(val, true, b[4:20])
			if err == nil {
				xorMapped = ap
				hasXOR = true
			}
		case stunAttrMappedAddress:
			ap, err := parseSTUNAddrAttr(val, false, nil)
			if err == nil {
				mapped = ap
				hasMapped = true
			}
		}
	}

	if hasXOR {
		return xorMapped, nil
	}
	if hasMapped {
		return mapped, nil
	}
	return netip.AddrPort{}, errors.New("stun: response missing mapped address attribute")
}

func parseSTUNAddrAttr(val []byte, xor bool, cookieAndTxID []byte) (netip.AddrPort, error) {
	if len(val) < 4 {
		return netip.AddrPort{}, errors.New("stun: address attribute too short")
	}
	family := val[1]
	port := binary.BigEndian.Uint16(val[2:4])
	if xor {
		port ^= uint16(STUNMagicCookie >> 16)
	}
	switch family {
	case stunFamilyIPv4:
		if len(val) != 8 {
			return netip.AddrPort{}, fmt.Errorf("stun: invalid IPv4 attr len %d", len(val))
		}
		var ip [4]byte
		copy(ip[:], val[4:8])
		if xor {
			for i := 0; i < 4; i++ {
				ip[i] ^= cookieAndTxID[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom4(ip), port), nil
	case stunFamilyIPv6:
		if len(val) != 20 {
			return netip.AddrPort{}, fmt.Errorf("stun: invalid IPv6 attr len %d", len(val))
		}
		var ip [16]byte
		copy(ip[:], val[4:20])
		if xor {
			for i := 0; i < 16; i++ {
				ip[i] ^= cookieAndTxID[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom16(ip).Unmap(), port), nil
	default:
		return netip.AddrPort{}, fmt.Errorf("stun: unsupported address family 0x%02x", family)
	}
}

type resolvedSTUNTarget struct {
	server string
	addr   netip.AddrPort
}

func resolveDistinctSTUNTargets(ctx context.Context, servers []string, network string, maxServers int) ([]resolvedSTUNTarget, []STUNSample) {
	if maxServers <= 0 {
		if network == "ip6" {
			maxServers = defaultSTUNMaxIPv6
		} else {
			maxServers = defaultSTUNMaxIPv4
		}
	}
	seenIP := make(map[netip.Addr]bool)
	var targets []resolvedSTUNTarget
	var failures []STUNSample

	for _, raw := range servers {
		if len(targets) >= maxServers {
			break
		}
		if ctx.Err() != nil {
			break
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		host, portStr, err := net.SplitHostPort(raw)
		if err != nil {
			failures = append(failures, STUNSample{Server: raw, Error: fmt.Sprintf("invalid host:port: %v", err)})
			continue
		}
		portNum, err := strconv.Atoi(portStr)
		if err != nil || portNum <= 0 || portNum > 65535 {
			failures = append(failures, STUNSample{Server: raw, Error: fmt.Sprintf("invalid port %q", portStr)})
			continue
		}
		port := uint16(portNum)

		if ip, err := netip.ParseAddr(host); err == nil {
			ip = ip.Unmap()
			if (network == "ip4" && !ip.Is4()) || (network == "ip6" && !ip.Is6()) {
				continue
			}
			if seenIP[ip] {
				continue
			}
			seenIP[ip] = true
			targets = append(targets, resolvedSTUNTarget{
				server: raw,
				addr:   netip.AddrPortFrom(ip, port),
			})
			continue
		}

		resCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		ips, err := net.DefaultResolver.LookupNetIP(resCtx, network, host)
		cancel()
		if err != nil {
			failures = append(failures, STUNSample{Server: raw, Port: port, Error: fmt.Sprintf("dns: %v", err)})
			continue
		}
		var picked netip.Addr
		for _, ip := range ips {
			ip = ip.Unmap()
			if (network == "ip4" && !ip.Is4()) || (network == "ip6" && !ip.Is6()) {
				continue
			}
			if seenIP[ip] {
				continue
			}
			picked = ip
			break
		}
		if !picked.IsValid() {
			continue
		}
		seenIP[picked] = true
		targets = append(targets, resolvedSTUNTarget{
			server: raw,
			addr:   netip.AddrPortFrom(picked, port),
		})
	}
	return targets, failures
}

// ProbeSTUNDetailed sends RFC 5389 Binding Requests serially from a single UDP socket
// to multiple distinct STUN server IPs so allocation deltas accurately reflect NAT mapping order.
// When opts.Disabled is true, zero DNS lookups and zero UDP packets are sent.
func ProbeSTUNDetailed(ctx context.Context, opts STUNProbeOptions) STUNNATResult {
	start := time.Now()
	network := opts.Network
	if network == "" {
		network = "ip4"
	}
	res := STUNNATResult{
		Family:  network,
		NATType: NATTypeUnknown,
	}
	if opts.Disabled {
		res.Disabled = true
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	if network != "ip4" && network != "ip6" {
		res.Error = fmt.Sprintf("unsupported STUN network %q", network)
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	servers := opts.Servers
	if len(servers) == 0 {
		servers = DefaultSTUNServers
	}
	timeout := opts.PerServerTimeout
	if timeout <= 0 {
		timeout = defaultSTUNServerTimeout
	}

	targets, dnsFailures := resolveDistinctSTUNTargets(ctx, servers, network, opts.MaxServers)
	res.Samples = append(res.Samples, dnsFailures...)
	res.DistinctServerIPs = len(targets)
	if len(targets) == 0 {
		res.Error = "no reachable STUN servers resolved"
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}

	udpNet := "udp4"
	bindIP := net.IPv4zero
	if network == "ip6" {
		udpNet = "udp6"
		bindIP = net.IPv6zero
	}
	conn, err := net.ListenUDP(udpNet, &net.UDPAddr{IP: bindIP, Port: 0})
	if err != nil {
		res.Error = fmt.Sprintf("listen %s: %v", udpNet, err)
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	defer conn.Close()

	if laddr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		res.LocalAddr = laddr.String()
	}

	localPort := uint16(0)
	if laddr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		localPort = uint16(laddr.Port)
	}

	var mapped []netip.AddrPort
	sawFailureAfterSuccess := false
	var buf [1500]byte

	for _, t := range targets {
		if ctx.Err() != nil {
			res.Samples = append(res.Samples, STUNSample{
				Server:     t.server,
				ResolvedIP: t.addr.Addr().String(),
				Port:       t.addr.Port(),
				Error:      ctx.Err().Error(),
			})
			break
		}
		sample, ap, err := querySTUNOnce(ctx, conn, t, timeout, buf[:])
		res.Samples = append(res.Samples, sample)
		if err != nil {
			if len(mapped) > 0 {
				sawFailureAfterSuccess = true
			}
			continue
		}
		if sawFailureAfterSuccess {
			res.HadGapBetweenSamples = true
		}
		mapped = append(mapped, ap)
	}

	classifySTUNResult(&res, mapped, localPort, opts.LocalPublicIPs)

	// Cross-check non-3478 destination port to detect NATs that appear sequential/cone
	// on dstPort=3478 but hash into an unrelated port pool on other destination ports.
	if network == "ip4" && len(mapped) >= 2 && ctx.Err() == nil &&
		(res.NATType == NATTypeCone || (res.NATType == NATTypeSym && res.HasDelta && absInt(res.ConstantDelta) <= 16)) {
		altServers := opts.AltPortServers
		if altServers == nil && (len(opts.Servers) == 0 || stringSlicesEqual(opts.Servers, DefaultSTUNServers)) {
			altServers = DefaultNon3478STUNServers
		}
		if len(altServers) > 0 {
			altTargets, _ := resolveDistinctSTUNTargets(ctx, altServers, network, len(altServers))
			for _, at := range altTargets {
				if ctx.Err() != nil {
					break
				}
				altSample, altAP, altErr := querySTUNOnce(ctx, conn, at, timeout, buf[:])
				if altErr != nil {
					res.AltPortSample = &altSample
					continue
				}
				res.AltPortSample = &altSample
				lastPort := mapped[len(mapped)-1].Port()
				if res.NATType == NATTypeCone {
					if altAP.Port() != mapped[0].Port() || altAP.Addr().Unmap() != mapped[0].Addr().Unmap() {
						res.PortPoolJumped = true
						res.NATType = NATTypeSym
						res.SymmetricPattern = SymPatternPortBucketed
						res.HasDelta = false
						res.ConstantDelta = 0
					}
				} else if isPortPoolJump(lastPort, altAP.Port(), res.ConstantDelta) {
					res.PortPoolJumped = true
					res.SymmetricPattern = SymPatternPortBucketed
					res.HasDelta = false
					res.ConstantDelta = 0
				}
				break
			}
		}
	}

	res.ElapsedMs = time.Since(start).Milliseconds()
	return res
}

func isPortPoolJump(lastPort, altPort uint16, delta int) bool {
	diff := absInt(int(altPort) - int(lastPort))
	bound := 4 * absInt(delta)
	if bound < 64 {
		bound = 64
	}
	return diff > bound
}

func querySTUNOnce(ctx context.Context, conn *net.UDPConn, target resolvedSTUNTarget, timeout time.Duration, buf []byte) (STUNSample, netip.AddrPort, error) {
	sample := STUNSample{
		Server:     target.server,
		ResolvedIP: target.addr.Addr().String(),
		Port:       target.addr.Port(),
	}
	req, txID, err := BuildSTUNBindingRequest()
	if err != nil {
		sample.Error = err.Error()
		return sample, netip.AddrPort{}, err
	}
	dst := net.UDPAddrFromAddrPort(target.addr)
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	if err := conn.SetDeadline(deadline); err != nil {
		sample.Error = err.Error()
		return sample, netip.AddrPort{}, err
	}

	sentAt := time.Now()
	if _, err := conn.WriteToUDP(req[:], dst); err != nil {
		sample.Error = fmt.Sprintf("write: %v", err)
		return sample, netip.AddrPort{}, err
	}

	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			sample.Error = fmt.Sprintf("read: %v", err)
			return sample, netip.AddrPort{}, err
		}
		if !IsSTUNPacket(buf[:n]) {
			continue
		}
		ap, err := ParseSTUNBindingResponse(buf[:n], txID)
		if err != nil {
			// Ignore stale/unrelated responses until deadline.
			continue
		}
		sample.MappedAddr = ap.String()
		sample.RTTMs = time.Since(sentAt).Milliseconds()
		return sample, ap, nil
	}
}

func classifySTUNResult(res *STUNNATResult, mapped []netip.AddrPort, localPort uint16, localPublicIPs []netip.Addr) {
	if len(mapped) == 0 {
		res.NATType = NATTypeUnknown
		if res.Error == "" {
			res.Error = "no STUN responses received"
		}
		return
	}

	firstIP := mapped[0].Addr().Unmap()
	firstPort := mapped[0].Port()
	res.ExtIP = firstIP.String()

	if len(mapped) < 2 {
		res.NATType = NATTypeUnknown
		return
	}

	allSameIP := true
	allSamePort := true
	for _, ap := range mapped[1:] {
		if ap.Addr().Unmap() != firstIP {
			allSameIP = false
		}
		if ap.Port() != firstPort {
			allSamePort = false
		}
	}
	res.MultiExternalIP = !allSameIP

	if allSameIP && allSamePort {
		if firstPort == localPort && containsAddr(localPublicIPs, firstIP) {
			res.NATType = NATTypeOpen
		} else {
			res.NATType = NATTypeCone
		}
		return
	}

	res.NATType = NATTypeSym
	deltas := make([]int, 0, len(mapped)-1)
	maxAbs := 0
	for i := 1; i < len(mapped); i++ {
		d := int(mapped[i].Port()) - int(mapped[i-1].Port())
		deltas = append(deltas, d)
		if a := absInt(d); a > maxAbs {
			maxAbs = a
		}
	}
	res.Deltas = deltas
	res.MaxAbsDelta = maxAbs

	if len(deltas) == 1 {
		res.SymmetricPattern = SymPatternSingleDelta
		res.HasDelta = true
		res.ConstantDelta = deltas[0]
		return
	}

	allEqual := true
	for _, d := range deltas[1:] {
		if d != deltas[0] {
			allEqual = false
			break
		}
	}
	if allEqual && deltas[0] != 0 {
		res.HasDelta = true
		res.ConstantDelta = deltas[0]
		if absInt(deltas[0]) <= 16 {
			res.SymmetricPattern = SymPatternSequential
		} else {
			res.SymmetricPattern = SymPatternConstantWide
		}
		return
	}

	allSmallSameSign := true
	sign := 0
	for _, d := range deltas {
		if d == 0 || absInt(d) > 16 {
			allSmallSameSign = false
			break
		}
		s := 1
		if d < 0 {
			s = -1
		}
		if sign == 0 {
			sign = s
		} else if sign != s {
			allSmallSameSign = false
			break
		}
	}
	if allSmallSameSign {
		res.SymmetricPattern = SymPatternNearSequential
	} else {
		res.SymmetricPattern = SymPatternRandom
	}
}

func containsAddr(list []netip.Addr, target netip.Addr) bool {
	target = target.Unmap()
	for _, a := range list {
		if a.Unmap() == target {
			return true
		}
	}
	return false
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
