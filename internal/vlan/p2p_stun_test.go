//go:build !android && !ios

package vlan

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func buildMockSTUNResponse(txID [12]byte, mapped netip.AddrPort, useXOR bool) []byte {
	ip := mapped.Addr().Unmap()
	var attr []byte
	if ip.Is4() {
		attr = make([]byte, 12)
		if useXOR {
			binary.BigEndian.PutUint16(attr[0:2], stunAttrXORMappedAddress)
		} else {
			binary.BigEndian.PutUint16(attr[0:2], stunAttrMappedAddress)
		}
		binary.BigEndian.PutUint16(attr[2:4], 8)
		attr[5] = stunFamilyIPv4
		port := mapped.Port()
		b4 := ip.As4()
		if useXOR {
			port ^= uint16(STUNMagicCookie >> 16)
			var cookie [4]byte
			binary.BigEndian.PutUint32(cookie[:], STUNMagicCookie)
			for i := 0; i < 4; i++ {
				b4[i] ^= cookie[i]
			}
		}
		binary.BigEndian.PutUint16(attr[6:8], port)
		copy(attr[8:12], b4[:])
	} else {
		attr = make([]byte, 24)
		if useXOR {
			binary.BigEndian.PutUint16(attr[0:2], stunAttrXORMappedAddress)
		} else {
			binary.BigEndian.PutUint16(attr[0:2], stunAttrMappedAddress)
		}
		binary.BigEndian.PutUint16(attr[2:4], 20)
		attr[5] = stunFamilyIPv6
		port := mapped.Port()
		b16 := ip.As16()
		if useXOR {
			port ^= uint16(STUNMagicCookie >> 16)
			var mask [16]byte
			binary.BigEndian.PutUint32(mask[0:4], STUNMagicCookie)
			copy(mask[4:16], txID[:])
			for i := 0; i < 16; i++ {
				b16[i] ^= mask[i]
			}
		}
		binary.BigEndian.PutUint16(attr[6:8], port)
		copy(attr[8:24], b16[:])
	}

	pkt := make([]byte, STUNHeaderSize+len(attr))
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingSuccess)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(len(attr)))
	binary.BigEndian.PutUint32(pkt[4:8], STUNMagicCookie)
	copy(pkt[8:20], txID[:])
	copy(pkt[20:], attr)
	return pkt
}

func startMockSTUNServer(t *testing.T, network string, ipStr string, replyFn func(src *net.UDPAddr) netip.AddrPort, useXOR bool) (string, *atomic.Int64) {
	t.Helper()
	bindIP := net.ParseIP(ipStr)
	conn, err := net.ListenUDP(network, &net.UDPAddr{IP: bindIP, Port: 0})
	if err != nil {
		t.Fatalf("listen mock stun: %v", err)
	}
	var count atomic.Int64
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		var buf [1500]byte
		for {
			n, src, err := conn.ReadFromUDP(buf[:])
			if err != nil {
				return
			}
			if !IsSTUNPacket(buf[:n]) {
				continue
			}
			count.Add(1)
			var txID [12]byte
			copy(txID[:], buf[8:20])
			ap := replyFn(src)
			if !ap.IsValid() {
				continue
			}
			resp := buildMockSTUNResponse(txID, ap, useXOR)
			_, _ = conn.WriteToUDP(resp, src)
		}
	}()
	return conn.LocalAddr().String(), &count
}

func TestSTUNCodecIPv4IPv6AndErrors(t *testing.T) {
	req, txID, err := BuildSTUNBindingRequest()
	if err != nil {
		t.Fatalf("BuildSTUNBindingRequest: %v", err)
	}
	if !IsSTUNPacket(req[:]) {
		t.Fatal("expected IsSTUNPacket true")
	}

	wantV4 := netip.MustParseAddrPort("203.0.113.42:54321")
	respV4 := buildMockSTUNResponse(txID, wantV4, true)
	gotV4, err := ParseSTUNBindingResponse(respV4, txID)
	if err != nil || gotV4 != wantV4 {
		t.Fatalf("XOR v4: got=%v err=%v want=%v", gotV4, err, wantV4)
	}

	respMapped := buildMockSTUNResponse(txID, wantV4, false)
	gotMapped, err := ParseSTUNBindingResponse(respMapped, txID)
	if err != nil || gotMapped != wantV4 {
		t.Fatalf("MAPPED v4: got=%v err=%v want=%v", gotMapped, err, wantV4)
	}

	wantV6 := netip.MustParseAddrPort("[2001:db8::cafe:1]:41234")
	respV6 := buildMockSTUNResponse(txID, wantV6, true)
	gotV6, err := ParseSTUNBindingResponse(respV6, txID)
	if err != nil || gotV6 != wantV6 {
		t.Fatalf("XOR v6: got=%v err=%v want=%v", gotV6, err, wantV6)
	}

	// Wrong transaction ID must fail.
	badTx := txID
	badTx[0] ^= 0xFF
	if _, err := ParseSTUNBindingResponse(respV4, badTx); err == nil {
		t.Fatal("expected transaction ID mismatch error")
	}

	// Bad magic cookie must fail.
	badCookie := append([]byte(nil), respV4...)
	badCookie[4] ^= 0x01
	if IsSTUNPacket(badCookie) {
		t.Fatal("expected IsSTUNPacket false for bad cookie")
	}
	if _, err := ParseSTUNBindingResponse(badCookie, txID); err == nil {
		t.Fatal("expected bad magic cookie error")
	}

	// Truncated packet must fail.
	if _, err := ParseSTUNBindingResponse(respV4[:len(respV4)-2], txID); err == nil {
		t.Fatal("expected truncated packet error")
	}
}

func TestClassifyNATMappingVariants(t *testing.T) {
	t.Run("cone", func(t *testing.T) {
		var res STUNNATResult
		mapped := []netip.AddrPort{
			netip.MustParseAddrPort("203.0.113.1:40000"),
			netip.MustParseAddrPort("203.0.113.1:40000"),
			netip.MustParseAddrPort("203.0.113.1:40000"),
		}
		classifySTUNResult(&res, mapped, 50000, nil)
		if res.NATType != NATTypeCone || res.MultiExternalIP {
			t.Fatalf("unexpected cone result: %+v", res)
		}
	})

	t.Run("open", func(t *testing.T) {
		var res STUNNATResult
		mapped := []netip.AddrPort{
			netip.MustParseAddrPort("198.51.100.7:50000"),
			netip.MustParseAddrPort("198.51.100.7:50000"),
		}
		classifySTUNResult(&res, mapped, 50000, []netip.Addr{netip.MustParseAddr("198.51.100.7")})
		if res.NATType != NATTypeOpen {
			t.Fatalf("expected open, got %+v", res)
		}
	})

	t.Run("symmetric_sequential", func(t *testing.T) {
		var res STUNNATResult
		mapped := []netip.AddrPort{
			netip.MustParseAddrPort("203.0.113.1:41000"),
			netip.MustParseAddrPort("203.0.113.1:41002"),
			netip.MustParseAddrPort("203.0.113.1:41004"),
		}
		classifySTUNResult(&res, mapped, 50000, nil)
		if res.NATType != NATTypeSym || res.SymmetricPattern != SymPatternSequential || !res.HasDelta || res.ConstantDelta != 2 {
			t.Fatalf("unexpected sequential sym result: %+v", res)
		}
	})

	t.Run("symmetric_near_sequential", func(t *testing.T) {
		var res STUNNATResult
		mapped := []netip.AddrPort{
			netip.MustParseAddrPort("203.0.113.1:41000"),
			netip.MustParseAddrPort("203.0.113.1:41001"),
			netip.MustParseAddrPort("203.0.113.1:41004"),
		}
		classifySTUNResult(&res, mapped, 50000, nil)
		if res.NATType != NATTypeSym || res.SymmetricPattern != SymPatternNearSequential {
			t.Fatalf("unexpected near_sequential result: %+v", res)
		}
	})

	t.Run("symmetric_random", func(t *testing.T) {
		var res STUNNATResult
		mapped := []netip.AddrPort{
			netip.MustParseAddrPort("203.0.113.1:31000"),
			netip.MustParseAddrPort("203.0.113.1:58412"),
			netip.MustParseAddrPort("203.0.113.1:19205"),
		}
		classifySTUNResult(&res, mapped, 50000, nil)
		if res.NATType != NATTypeSym || res.SymmetricPattern != SymPatternRandom {
			t.Fatalf("unexpected random sym result: %+v", res)
		}
	})

	t.Run("symmetric_single_delta_multi_ip", func(t *testing.T) {
		var res STUNNATResult
		mapped := []netip.AddrPort{
			netip.MustParseAddrPort("203.0.113.1:41000"),
			netip.MustParseAddrPort("203.0.113.2:41001"),
		}
		classifySTUNResult(&res, mapped, 50000, nil)
		if res.NATType != NATTypeSym || res.SymmetricPattern != SymPatternSingleDelta || !res.MultiExternalIP || res.ConstantDelta != 1 {
			t.Fatalf("unexpected single_delta result: %+v", res)
		}
	})

	t.Run("unknown_single_response", func(t *testing.T) {
		var res STUNNATResult
		classifySTUNResult(&res, []netip.AddrPort{netip.MustParseAddrPort("203.0.113.1:41000")}, 50000, nil)
		if res.NATType != NATTypeUnknown {
			t.Fatalf("expected unknown, got %+v", res)
		}
	})
}

func TestProbeSTUNDetailedDisabledSendsZeroPackets(t *testing.T) {
	addr, cnt := startMockSTUNServer(t, "udp4", "127.0.0.1", func(*net.UDPAddr) netip.AddrPort {
		return netip.MustParseAddrPort("203.0.113.10:40000")
	}, true)
	res := ProbeSTUNDetailed(context.Background(), STUNProbeOptions{
		Servers:  []string{addr},
		Network:  "ip4",
		Disabled: true,
	})
	if !res.Disabled || res.NATType != NATTypeUnknown {
		t.Fatalf("unexpected disabled result: %+v", res)
	}
	time.Sleep(30 * time.Millisecond)
	if cnt.Load() != 0 {
		t.Fatalf("expected 0 packets when disabled, got %d", cnt.Load())
	}
}

func TestProbeSTUNDetailedSequentialAndGapDetection(t *testing.T) {
	s1, _ := startMockSTUNServer(t, "udp4", "127.0.0.1", func(*net.UDPAddr) netip.AddrPort {
		return netip.MustParseAddrPort("203.0.113.9:42000")
	}, true)
	// Second server uses a distinct loopback IP (127.0.0.2) and drops packet to test gap detection.
	s2, _ := startMockSTUNServer(t, "udp4", "127.0.0.2", func(*net.UDPAddr) netip.AddrPort {
		return netip.AddrPort{}
	}, true)
	s3, _ := startMockSTUNServer(t, "udp4", "127.0.0.3", func(*net.UDPAddr) netip.AddrPort {
		return netip.MustParseAddrPort("203.0.113.9:42002")
	}, true)

	res := ProbeSTUNDetailed(context.Background(), STUNProbeOptions{
		Servers:          []string{s1, s2, s3},
		Network:          "ip4",
		PerServerTimeout: 120 * time.Millisecond,
		MaxServers:       3,
	})
	if res.DistinctServerIPs != 3 {
		t.Fatalf("expected 3 distinct server IPs, got %d", res.DistinctServerIPs)
	}
	if res.NATType != NATTypeSym || !res.HadGapBetweenSamples || res.ConstantDelta != 2 {
		t.Fatalf("unexpected gap result: %+v", res)
	}
}
