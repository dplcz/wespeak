//go:build !android && !ios

package vlan

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIPv4ClassificationHelpers(t *testing.T) {
	cases := []struct {
		ip   string
		want string
	}{
		{"1.1.1.1", "public"},
		{"100.64.0.1", "cgnat"},
		{"100.127.255.254", "cgnat"},
		{"192.168.1.1", "double_nat"},
		{"10.0.0.1", "double_nat"},
		{"172.16.5.4", "double_nat"},
		{"127.0.0.1", "invalid"},
		{"169.254.1.1", "invalid"},
		{"0.0.0.0", "invalid"},
		{"198.51.100.1", "invalid"},
	}
	for _, tc := range cases {
		got := ClassifyExternalIPv4(netip.MustParseAddr(tc.ip))
		if got != tc.want {
			t.Errorf("ClassifyExternalIPv4(%s) = %q, want %q", tc.ip, got, tc.want)
		}
	}
}

func TestValidateSSDPLocationSSRFGuard(t *testing.T) {
	gw := netip.MustParseAddr("192.168.1.1")
	pfx := netip.MustParsePrefix("192.168.1.0/24")

	if _, err := ValidateSSDPLocation("http://192.168.1.1:5000/rootDesc.xml", gw, pfx); err != nil {
		t.Fatalf("expected valid gateway URL, got %v", err)
	}
	if _, err := ValidateSSDPLocation("http://192.168.1.25:5000/rootDesc.xml", gw, pfx); err != nil {
		t.Fatalf("expected valid same-subnet URL, got %v", err)
	}

	rejects := []string{
		"https://192.168.1.1:5000/rootDesc.xml",
		"http://router.local:5000/rootDesc.xml",
		"http://127.0.0.1:8080/secret",
		"http://192.168.2.1:5000/rootDesc.xml",
		"http://8.8.8.8:80/rootDesc.xml",
		"http://100.64.0.1:5000/rootDesc.xml",
		"http://user:pass@192.168.1.1:5000/rootDesc.xml",
	}
	for _, raw := range rejects {
		if _, err := ValidateSSDPLocation(raw, gw, pfx); err == nil {
			t.Errorf("expected SSRF reject for %q", raw)
		}
	}
}

func TestUPnPReadLimitedAndSOAPFlow(t *testing.T) {
	var addCalls, delCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/desc.xml":
			fmt.Fprintf(w, `<?xml version="1.0"?><root><device><deviceList><device><serviceList><service><serviceType>%s</serviceType><controlURL>/ctl/IPConn</controlURL></service></serviceList></device></deviceList></device></root>`, upnpWANIPv1)
		case "/big.xml":
			_, _ = io.WriteString(w, strings.Repeat("A", upnpMaxXMLBytes+128))
		case "/redir":
			http.Redirect(w, r, "http://1.1.1.1/", http.StatusFound)
		case "/ctl/IPConn":
			sa := r.Header.Get("SOAPAction")
			switch {
			case strings.Contains(sa, "GetExternalIPAddress"):
				fmt.Fprint(w, `<s:Envelope><s:Body><u:GetExternalIPAddressResponse><NewExternalIPAddress>1.2.3.4</NewExternalIPAddress></u:GetExternalIPAddressResponse></s:Body></s:Envelope>`)
			case strings.Contains(sa, "AddPortMapping"):
				addCalls.Add(1)
				fmt.Fprint(w, `<s:Envelope><s:Body><u:AddPortMappingResponse/></s:Body></s:Envelope>`)
			case strings.Contains(sa, "DeletePortMapping"):
				delCalls.Add(1)
				fmt.Fprint(w, `<s:Envelope><s:Body><u:DeletePortMappingResponse/></s:Body></s:Envelope>`)
			}
		}
	}))
	defer srv.Close()

	// Note: httptest uses 127.0.0.1 which ValidateSSDPLocation intentionally blocks;
	// exercise readLimited, redirect blocking, and SOAP helpers directly.
	client := newRestrictedHTTPClient(time.Second)

	resp, err := client.Get(srv.URL + "/big.xml")
	if err != nil {
		t.Fatalf("get big.xml: %v", err)
	}
	_, err = readLimited(resp.Body, upnpMaxXMLBytes)
	_ = resp.Body.Close()
	if err == nil {
		t.Fatal("expected oversized XML error")
	}

	if _, err := client.Get(srv.URL + "/redir"); err == nil {
		t.Fatal("expected redirect rejection error")
	}

	reqURL := srv.URL + "/ctl/IPConn"
	// Parse srv.URL as *url.URL using net/url via http.NewRequest.
	req, _ := http.NewRequest(http.MethodGet, reqURL, nil)
	extIP, err := upnpGetExternalIP(context.Background(), client, req.URL, upnpWANIPv1)
	if err != nil || extIP != netip.MustParseAddr("1.2.3.4") {
		t.Fatalf("GetExternalIPAddress: ip=%v err=%v", extIP, err)
	}
	if err := upnpAddPortMapping(context.Background(), client, req.URL, upnpWANIPv1, 45678, 45678, netip.MustParseAddr("192.168.1.5"), 300, upnpMappingDesc); err != nil {
		t.Fatalf("AddPortMapping: %v", err)
	}
	if err := upnpDeletePortMapping(context.Background(), client, req.URL, upnpWANIPv1, 45678); err != nil {
		t.Fatalf("DeletePortMapping: %v", err)
	}
	if addCalls.Load() != 1 || delCalls.Load() != 1 {
		t.Fatalf("unexpected SOAP call counts add=%d del=%d", addCalls.Load(), delCalls.Load())
	}
}

func TestProbeNATPMPRoundTrip(t *testing.T) {
	srv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen mock nat-pmp: %v", err)
	}
	defer srv.Close()

	var deletes atomic.Int32
	go func() {
		var buf [64]byte
		for {
			n, src, err := srv.ReadFromUDP(buf[:])
			if err != nil {
				return
			}
			if n == 2 && buf[0] == 0 && buf[1] == 0 {
				var resp [12]byte
				resp[1] = 128
				copy(resp[8:12], []byte{1, 2, 3, 4})
				_, _ = srv.WriteToUDP(resp[:], src)
			} else if n == 12 && buf[0] == 0 && buf[1] == 1 {
				intPort := binary.BigEndian.Uint16(buf[4:6])
				life := binary.BigEndian.Uint32(buf[8:12])
				if life == 0 {
					deletes.Add(1)
				}
				var resp [16]byte
				resp[1] = 129
				binary.BigEndian.PutUint16(resp[8:10], intPort)
				binary.BigEndian.PutUint16(resp[10:12], intPort)
				binary.BigEndian.PutUint32(resp[12:16], life)
				_, _ = srv.WriteToUDP(resp[:], src)
			}
		}
	}()

	port := srv.LocalAddr().(*net.UDPAddr).Port
	res := ProbeNATPMP(context.Background(), NATPMPProbeOptions{
		Gateway:        netip.MustParseAddr("127.0.0.1"),
		Port:           port,
		TestPortMap:    true,
		Timeout:        500 * time.Millisecond,
		CleanupTimeout: 500 * time.Millisecond,
	})
	if !res.Found || res.ExternalIP != "1.2.3.4" || res.ExternalIPClass != "public" {
		t.Fatalf("unexpected nat-pmp result: %+v", res)
	}
	if !res.MapSucceeded || !res.CleanupSucceeded || deletes.Load() != 1 {
		t.Fatalf("expected map/delete round-trip success, got %+v deletes=%d", res, deletes.Load())
	}
}
