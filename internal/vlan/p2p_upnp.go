//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	ssdpMulticastAddr = "239.255.255.250:1900"
	natPMPPort        = 5351

	upnpDiscoveryTimeout = 800 * time.Millisecond
	upnpHTTPTimeout      = 1000 * time.Millisecond
	upnpMaxXMLBytes      = 64 * 1024
	upnpDefaultLeaseSec  = 300
	upnpCleanupTimeout   = 500 * time.Millisecond
	upnpMappingDesc      = "WeSpeak P2P"

	upnpWANIPv1  = "urn:schemas-upnp-org:service:WANIPConnection:1"
	upnpWANIPv2  = "urn:schemas-upnp-org:service:WANIPConnection:2"
	upnpWANPPPv1 = "urn:schemas-upnp-org:service:WANPPPConnection:1"
)

var (
	prefixCGNAT      = netip.MustParsePrefix("100.64.0.0/10")
	prefixRFC1918A   = netip.MustParsePrefix("10.0.0.0/8")
	prefixRFC1918B   = netip.MustParsePrefix("172.16.0.0/12")
	prefixRFC1918C   = netip.MustParsePrefix("192.168.0.0/16")
	prefixBenchmark  = netip.MustParsePrefix("198.18.0.0/15")
	prefixTestNet1   = netip.MustParsePrefix("192.0.2.0/24")
	prefixTestNet2   = netip.MustParsePrefix("198.51.100.0/24")
	prefixTestNet3   = netip.MustParsePrefix("203.0.113.0/24")
	prefixThisNet    = netip.MustParsePrefix("0.0.0.0/8")
	prefixReservedV4 = netip.MustParsePrefix("240.0.0.0/4")
	prefixULA        = netip.MustParsePrefix("fc00::/7")
	prefixWeSpeakV4  = netip.MustParsePrefix("10.244.0.0/16")
)

// IsPrivateIPv4 reports whether ip is an RFC 1918 private IPv4 address.
func IsPrivateIPv4(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.Is4() {
		return false
	}
	return prefixRFC1918A.Contains(ip) || prefixRFC1918B.Contains(ip) || prefixRFC1918C.Contains(ip)
}

// IsCGNATIPv4 reports whether ip is in RFC 6598 carrier-grade NAT space (100.64.0.0/10).
func IsCGNATIPv4(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Is4() && prefixCGNAT.Contains(ip)
}

// IsPublicUnicastIPv4 reports whether ip is a globally routable public unicast IPv4 address.
// Rejects RFC 1918, CGNAT (100.64.0.0/10), loopback, link-local, multicast, unspecified, and reserved ranges.
func IsPublicUnicastIPv4(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.Is4() {
		return false
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if IsPrivateIPv4(ip) || IsCGNATIPv4(ip) {
		return false
	}
	if prefixThisNet.Contains(ip) || prefixBenchmark.Contains(ip) || prefixReservedV4.Contains(ip) {
		return false
	}
	if prefixTestNet1.Contains(ip) || prefixTestNet2.Contains(ip) || prefixTestNet3.Contains(ip) {
		return false
	}
	if ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}
	return true
}

// ClassifyExternalIPv4 classifies a gateway-reported external IPv4 as "public", "cgnat", "double_nat", or "invalid".
func ClassifyExternalIPv4(ip netip.Addr) string {
	ip = ip.Unmap()
	if !ip.Is4() || ip.IsUnspecified() {
		return "invalid"
	}
	if IsCGNATIPv4(ip) {
		return "cgnat"
	}
	if IsPrivateIPv4(ip) {
		return "double_nat"
	}
	if IsPublicUnicastIPv4(ip) {
		return "public"
	}
	return "invalid"
}

// ValidateSSDPLocation enforces the FEAT-031 SSRF guard for SSDP LOCATION URLs:
// http scheme only, literal private IPv4 host inside the default gateway's subnet.
func ValidateSSDPLocation(rawURL string, gateway netip.Addr, gwPrefix netip.Prefix) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("upnp: parse location: %w", err)
	}
	if u.Scheme != "http" {
		return nil, fmt.Errorf("upnp: reject non-http scheme %q", u.Scheme)
	}
	if u.User != nil {
		return nil, errors.New("upnp: reject userinfo in location URL")
	}
	host := u.Hostname()
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return nil, fmt.Errorf("upnp: reject non-IP host %q", host)
	}
	ip = ip.Unmap()
	if !ip.Is4() || !IsPrivateIPv4(ip) {
		return nil, fmt.Errorf("upnp: reject non-private IPv4 host %s", ip)
	}
	gw := gateway.Unmap()
	if !gw.IsValid() || !gw.Is4() {
		return nil, errors.New("upnp: missing default IPv4 gateway for subnet validation")
	}
	if gwPrefix.IsValid() {
		if !gwPrefix.Contains(ip) {
			return nil, fmt.Errorf("upnp: reject host %s outside gateway subnet %s", ip, gwPrefix)
		}
	} else if ip != gw {
		return nil, fmt.Errorf("upnp: reject host %s != gateway %s (no subnet prefix)", ip, gw)
	}
	return u, nil
}

// UPnPProbeResult records UPnP IGD discovery, external IP classification, and optional map/delete check.
type UPnPProbeResult struct {
	Found            bool   `json:"found"`
	Disabled         bool   `json:"disabled,omitempty"`
	Location         string `json:"location,omitempty"`
	ServiceType      string `json:"serviceType,omitempty"`
	ControlURL       string `json:"controlURL,omitempty"`
	ExternalIP       string `json:"externalIP,omitempty"`
	ExternalIPClass  string `json:"externalIPClass,omitempty"` // "public", "cgnat", "double_nat", "invalid"
	MapTested        bool   `json:"mapTested,omitempty"`
	MapSucceeded     bool   `json:"mapSucceeded,omitempty"`
	MappedPort       uint16 `json:"mappedPort,omitempty"`
	CleanupSucceeded bool   `json:"cleanupSucceeded,omitempty"`
	RejectedSSDP     int    `json:"rejectedSSDP,omitempty"`
	ElapsedMs        int64  `json:"elapsedMs"`
	Error            string `json:"error,omitempty"`
}

// NATPMPProbeResult records RFC 6886 NAT-PMP probe outcome against the default gateway.
type NATPMPProbeResult struct {
	Found            bool   `json:"found"`
	Disabled         bool   `json:"disabled,omitempty"`
	Gateway          string `json:"gateway,omitempty"`
	ExternalIP       string `json:"externalIP,omitempty"`
	ExternalIPClass  string `json:"externalIPClass,omitempty"`
	ResultCode       uint16 `json:"resultCode,omitempty"`
	MapTested        bool   `json:"mapTested,omitempty"`
	MapSucceeded     bool   `json:"mapSucceeded,omitempty"`
	MappedPort       uint16 `json:"mappedPort,omitempty"`
	CleanupSucceeded bool   `json:"cleanupSucceeded,omitempty"`
	ElapsedMs        int64  `json:"elapsedMs"`
	Error            string `json:"error,omitempty"`
}

// UPnPProbeOptions configures UPnP IGD discovery and optional port-mapping round-trip verification.
type UPnPProbeOptions struct {
	Gateway        netip.Addr
	GatewayPrefix  netip.Prefix
	LocalIP        netip.Addr
	SSDPAddr       string // optional override for tests (defaults to 239.255.255.250:1900)
	TestPortMap    bool
	Timeout        time.Duration
	HTTPTimeout    time.Duration
	CleanupTimeout time.Duration
	Disabled       bool
}

// ProbeUPnPIGD discovers a local UPnP IGD router via SSDP, validates SSRF constraints,
// queries GetExternalIPAddress, and optionally tests AddPortMapping + DeletePortMapping.
func ProbeUPnPIGD(ctx context.Context, opts UPnPProbeOptions) UPnPProbeResult {
	start := time.Now()
	res := UPnPProbeResult{}
	if opts.Disabled {
		res.Disabled = true
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	if !opts.Gateway.IsValid() || !opts.Gateway.Unmap().Is4() {
		res.Error = "no default IPv4 gateway detected"
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	gw := opts.Gateway.Unmap()
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = upnpDiscoveryTimeout
	}
	httpTimeout := opts.HTTPTimeout
	if httpTimeout <= 0 {
		httpTimeout = upnpHTTPTimeout
	}
	cleanupTimeout := opts.CleanupTimeout
	if cleanupTimeout <= 0 {
		cleanupTimeout = upnpCleanupTimeout
	}
	ssdpTarget := opts.SSDPAddr
	if ssdpTarget == "" {
		ssdpTarget = ssdpMulticastAddr
	}

	locations, rejected, err := discoverSSDPLocations(ctx, ssdpTarget, gw, opts.GatewayPrefix, timeout)
	res.RejectedSSDP = rejected
	if err != nil {
		res.Error = err.Error()
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	if len(locations) == 0 {
		res.Error = "no valid UPnP IGD SSDP response"
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}

	client := newRestrictedHTTPClient(httpTimeout)
	var lastErr error
	for _, loc := range locations {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		svcType, ctrlURL, err := fetchIGDControlURL(ctx, client, loc, gw, opts.GatewayPrefix)
		if err != nil {
			lastErr = err
			continue
		}
		res.Found = true
		res.Location = loc.String()
		res.ServiceType = svcType
		res.ControlURL = ctrlURL.String()

		extIP, err := upnpGetExternalIP(ctx, client, ctrlURL, svcType)
		if err != nil {
			res.Error = fmt.Sprintf("GetExternalIPAddress: %v", err)
			res.ElapsedMs = time.Since(start).Milliseconds()
			return res
		}
		res.ExternalIP = extIP.String()
		res.ExternalIPClass = ClassifyExternalIPv4(extIP)

		if opts.TestPortMap && res.ExternalIPClass == "public" && opts.LocalIP.IsValid() && opts.LocalIP.Unmap().Is4() {
			probeUPnPMapRoundTrip(ctx, client, ctrlURL, svcType, opts.LocalIP.Unmap(), cleanupTimeout, &res)
		}
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}

	if lastErr != nil {
		res.Error = lastErr.Error()
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res
}

func probeUPnPMapRoundTrip(ctx context.Context, client *http.Client, ctrlURL *url.URL, svcType string, localIP netip.Addr, cleanupTimeout time.Duration, res *UPnPProbeResult) {
	res.MapTested = true
	tmpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		res.Error = fmt.Sprintf("alloc test udp port: %v", err)
		return
	}
	port := uint16(tmpConn.LocalAddr().(*net.UDPAddr).Port)
	_ = tmpConn.Close()

	if err := upnpAddPortMapping(ctx, client, ctrlURL, svcType, port, port, localIP, upnpDefaultLeaseSec, upnpMappingDesc); err != nil {
		res.Error = fmt.Sprintf("AddPortMapping: %v", err)
		return
	}
	res.MapSucceeded = true
	res.MappedPort = port

	cleanCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := upnpDeletePortMapping(cleanCtx, client, ctrlURL, svcType, port); err != nil {
		res.Error = fmt.Sprintf("DeletePortMapping: %v", err)
		return
	}
	res.CleanupSucceeded = true
}

func newRestrictedHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("upnp: redirects are disallowed")
		},
	}
}

func discoverSSDPLocations(ctx context.Context, ssdpAddr string, gw netip.Addr, gwPrefix netip.Prefix, timeout time.Duration) ([]*url.URL, int, error) {
	dst, err := net.ResolveUDPAddr("udp4", ssdpAddr)
	if err != nil {
		return nil, 0, fmt.Errorf("upnp: resolve ssdp addr: %w", err)
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, 0, fmt.Errorf("upnp: listen udp4: %w", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	targets := []string{
		"urn:schemas-upnp-org:device:InternetGatewayDevice:1",
		"urn:schemas-upnp-org:device:InternetGatewayDevice:2",
	}
	for _, st := range targets {
		req := fmt.Sprintf("M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: %s\r\n\r\n", ssdpMulticastAddr, st)
		_, _ = conn.WriteToUDP([]byte(req), dst)
	}

	var buf [4096]byte
	seen := make(map[string]bool)
	var out []*url.URL
	rejected := 0

	for {
		n, _, err := conn.ReadFromUDP(buf[:])
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				break
			}
			break
		}
		loc := parseSSDPLocationHeader(string(buf[:n]))
		if loc == "" {
			continue
		}
		u, err := ValidateSSDPLocation(loc, gw, gwPrefix)
		if err != nil {
			rejected++
			continue
		}
		key := u.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, u)
	}
	return out, rejected, nil
}

func parseSSDPLocationHeader(raw string) string {
	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if len(line) > 9 && strings.EqualFold(line[:9], "LOCATION:") {
			return strings.TrimSpace(line[9:])
		}
	}
	return ""
}

type upnpRootXML struct {
	Device upnpDeviceXML `xml:"device"`
}

type upnpDeviceXML struct {
	Services []upnpServiceXML `xml:"serviceList>service"`
	Devices  []upnpDeviceXML  `xml:"deviceList>device"`
}

type upnpServiceXML struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

func fetchIGDControlURL(ctx context.Context, client *http.Client, loc *url.URL, gw netip.Addr, gwPrefix netip.Prefix) (string, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.String(), nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("fetch IGD XML: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("IGD XML HTTP %d", resp.StatusCode)
	}
	body, err := readLimited(resp.Body, upnpMaxXMLBytes)
	if err != nil {
		return "", nil, fmt.Errorf("read IGD XML: %w", err)
	}

	var doc upnpRootXML
	if err := xml.Unmarshal(body, &doc); err != nil {
		return "", nil, fmt.Errorf("parse IGD XML: %w", err)
	}

	svcType, rawCtrl := findIGDService(doc.Device)
	if svcType == "" || rawCtrl == "" {
		return "", nil, errors.New("upnp: no WANIPConnection/WANPPPConnection service found")
	}
	ref, err := url.Parse(rawCtrl)
	if err != nil {
		return "", nil, fmt.Errorf("upnp: parse controlURL: %w", err)
	}
	resolved := loc.ResolveReference(ref)
	if _, err := ValidateSSDPLocation(resolved.String(), gw, gwPrefix); err != nil {
		return "", nil, fmt.Errorf("upnp: invalid controlURL: %w", err)
	}
	return svcType, resolved, nil
}

func findIGDService(dev upnpDeviceXML) (string, string) {
	want := []string{upnpWANIPv2, upnpWANIPv1, upnpWANPPPv1}
	var all []upnpServiceXML
	var walk func(d upnpDeviceXML)
	walk = func(d upnpDeviceXML) {
		all = append(all, d.Services...)
		for _, sub := range d.Devices {
			walk(sub)
		}
	}
	walk(dev)
	for _, pref := range want {
		for _, s := range all {
			if strings.TrimSpace(s.ServiceType) == pref && strings.TrimSpace(s.ControlURL) != "" {
				return pref, strings.TrimSpace(s.ControlURL)
			}
		}
	}
	return "", ""
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes limit", limit)
	}
	return b, nil
}

func upnpSOAPCall(ctx context.Context, client *http.Client, ctrlURL *url.URL, svcType, action, bodyXML string) ([]byte, error) {
	envelope := fmt.Sprintf(
		`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%s xmlns:u="%s">%s</u:%s></s:Body></s:Envelope>`,
		action, svcType, bodyXML, action,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ctrlURL.String(), strings.NewReader(envelope))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf(`"%s#%s"`, svcType, action))

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := readLimited(resp.Body, upnpMaxXMLBytes)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SOAP %s HTTP %d", action, resp.StatusCode)
	}
	return data, nil
}

func extractXMLElement(data []byte, localName string) (string, bool) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		if se, ok := tok.(xml.StartElement); ok && strings.EqualFold(se.Name.Local, localName) {
			var v string
			if err := dec.DecodeElement(&v, &se); err != nil {
				return "", false
			}
			return strings.TrimSpace(v), true
		}
	}
}

func upnpGetExternalIP(ctx context.Context, client *http.Client, ctrlURL *url.URL, svcType string) (netip.Addr, error) {
	data, err := upnpSOAPCall(ctx, client, ctrlURL, svcType, "GetExternalIPAddress", "")
	if err != nil {
		return netip.Addr{}, err
	}
	raw, ok := extractXMLElement(data, "NewExternalIPAddress")
	if !ok {
		return netip.Addr{}, errors.New("missing NewExternalIPAddress in response")
	}
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("invalid external IP %q: %w", raw, err)
	}
	return ip.Unmap(), nil
}

func upnpAddPortMapping(ctx context.Context, client *http.Client, ctrlURL *url.URL, svcType string, extPort, intPort uint16, localIP netip.Addr, leaseSec uint32, desc string) error {
	var esc bytes.Buffer
	_ = xml.EscapeText(&esc, []byte(desc))
	body := fmt.Sprintf(
		`<NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>UDP</NewProtocol><NewInternalPort>%d</NewInternalPort><NewInternalClient>%s</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>%s</NewPortMappingDescription><NewLeaseDuration>%d</NewLeaseDuration>`,
		extPort, intPort, localIP.Unmap().String(), esc.String(), leaseSec,
	)
	_, err := upnpSOAPCall(ctx, client, ctrlURL, svcType, "AddPortMapping", body)
	return err
}

func upnpDeletePortMapping(ctx context.Context, client *http.Client, ctrlURL *url.URL, svcType string, extPort uint16) error {
	body := fmt.Sprintf(
		`<NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>UDP</NewProtocol>`,
		extPort,
	)
	_, err := upnpSOAPCall(ctx, client, ctrlURL, svcType, "DeletePortMapping", body)
	return err
}

// NATPMPProbeOptions configures an RFC 6886 NAT-PMP probe.
type NATPMPProbeOptions struct {
	Gateway        netip.Addr
	Port           int // optional override for tests (defaults to 5351)
	TestPortMap    bool
	Timeout        time.Duration
	CleanupTimeout time.Duration
	Disabled       bool
}

// ProbeNATPMP sends an RFC 6886 external address request (and optional map/delete check) to the gateway.
func ProbeNATPMP(ctx context.Context, opts NATPMPProbeOptions) NATPMPProbeResult {
	start := time.Now()
	res := NATPMPProbeResult{}
	if opts.Disabled {
		res.Disabled = true
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	if !opts.Gateway.IsValid() || !opts.Gateway.Unmap().Is4() {
		res.Error = "no default IPv4 gateway detected"
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	gw := opts.Gateway.Unmap()
	port := opts.Port
	if port <= 0 {
		port = natPMPPort
	}
	res.Gateway = netip.AddrPortFrom(gw, uint16(port)).String()

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = upnpDiscoveryTimeout
	}
	cleanupTimeout := opts.CleanupTimeout
	if cleanupTimeout <= 0 {
		cleanupTimeout = upnpCleanupTimeout
	}

	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: gw.AsSlice(), Port: port})
	if err != nil {
		res.Error = fmt.Sprintf("dial nat-pmp: %v", err)
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	defer conn.Close()

	extIP, code, err := natPMPExternalAddress(ctx, conn, timeout)
	res.ResultCode = code
	if err != nil {
		res.Error = err.Error()
		res.ElapsedMs = time.Since(start).Milliseconds()
		return res
	}
	res.Found = true
	res.ExternalIP = extIP.String()
	res.ExternalIPClass = ClassifyExternalIPv4(extIP)

	if opts.TestPortMap && res.ExternalIPClass == "public" {
		probeNATPMPMapRoundTrip(ctx, conn, timeout, cleanupTimeout, &res)
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res
}

func natPMPExternalAddress(ctx context.Context, conn *net.UDPConn, timeout time.Duration) (netip.Addr, uint16, error) {
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	req := [2]byte{0x00, 0x00} // version=0, opcode=0 (external address)
	if _, err := conn.Write(req[:]); err != nil {
		return netip.Addr{}, 0, fmt.Errorf("nat-pmp write: %w", err)
	}
	var buf [32]byte
	n, err := conn.Read(buf[:])
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("nat-pmp read: %w", err)
	}
	if n != 12 {
		return netip.Addr{}, 0, fmt.Errorf("nat-pmp unexpected response len %d", n)
	}
	if buf[0] != 0 || buf[1] != 128 {
		return netip.Addr{}, 0, fmt.Errorf("nat-pmp unexpected ver/op (%d,%d)", buf[0], buf[1])
	}
	code := binary.BigEndian.Uint16(buf[2:4])
	if code != 0 {
		return netip.Addr{}, code, fmt.Errorf("nat-pmp result code %d", code)
	}
	var ip [4]byte
	copy(ip[:], buf[8:12])
	return netip.AddrFrom4(ip), 0, nil
}

func natPMPMapUDP(ctx context.Context, conn *net.UDPConn, intPort, extPort uint16, lifetimeSec uint32, timeout time.Duration) (uint16, uint16, error) {
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	var req [12]byte
	req[0] = 0 // version
	req[1] = 1 // opcode=1 (map UDP)
	binary.BigEndian.PutUint16(req[4:6], intPort)
	binary.BigEndian.PutUint16(req[6:8], extPort)
	binary.BigEndian.PutUint32(req[8:12], lifetimeSec)
	if _, err := conn.Write(req[:]); err != nil {
		return 0, 0, fmt.Errorf("nat-pmp map write: %w", err)
	}
	var buf [32]byte
	n, err := conn.Read(buf[:])
	if err != nil {
		return 0, 0, fmt.Errorf("nat-pmp map read: %w", err)
	}
	if n != 16 || buf[0] != 0 || buf[1] != 129 {
		return 0, 0, fmt.Errorf("nat-pmp invalid map response (len=%d ver=%d op=%d)", n, buf[0], buf[1])
	}
	code := binary.BigEndian.Uint16(buf[2:4])
	if code != 0 {
		return 0, code, fmt.Errorf("nat-pmp map result code %d", code)
	}
	return binary.BigEndian.Uint16(buf[10:12]), 0, nil
}

func probeNATPMPMapRoundTrip(ctx context.Context, conn *net.UDPConn, timeout, cleanupTimeout time.Duration, res *NATPMPProbeResult) {
	res.MapTested = true
	tmpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		res.Error = fmt.Sprintf("alloc test udp port: %v", err)
		return
	}
	localPort := uint16(tmpConn.LocalAddr().(*net.UDPAddr).Port)
	_ = tmpConn.Close()

	mapped, code, err := natPMPMapUDP(ctx, conn, localPort, localPort, upnpDefaultLeaseSec, timeout)
	if err != nil {
		res.ResultCode = code
		res.Error = err.Error()
		return
	}
	res.MapSucceeded = true
	res.MappedPort = mapped

	cleanCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if _, _, err := natPMPMapUDP(cleanCtx, conn, localPort, 0, 0, cleanupTimeout); err != nil {
		res.Error = fmt.Sprintf("nat-pmp cleanup: %v", err)
		return
	}
	res.CleanupSucceeded = true
}
