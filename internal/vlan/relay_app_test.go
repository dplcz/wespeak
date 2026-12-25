//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/protocol"
)

func TestRunDataPingBench440Vs1280AndOrderStats(t *testing.T) {
	bus := newMockVLANBus()
	baseCfg := func() Config {
		return Config{
			MTU:                FragMTU,
			AllowFrag:          true,
			GlobalPPS:          500,
			GlobalBytesPerSec:  1024 * 1024,
			PerPeerPPS:         500,
			PerPeerBytesPerSec: 1024 * 1024,
		}
	}
	n1 := bus.addNode(1, "uid-aaa", 10, baseCfg())
	n2 := bus.addNode(2, "uid-bbb", 10, baseCfg())

	ctx := context.Background()
	if err := n1.mgr.Enable(ctx); err != nil {
		t.Fatalf("n1 Enable: %v", err)
	}
	if err := n2.mgr.Enable(ctx); err != nil {
		t.Fatalf("n2 Enable: %v", err)
	}

	cfg := BenchConfig{
		Sizes:      []int{DefaultMTU, FragMTU},
		Count:      8,
		Interval:   5 * time.Millisecond,
		SettleWait: 500 * time.Millisecond,
	}
	rep, err := RunDataPingBench(ctx, n1.mgr, 2, cfg, func() time.Duration { return 12 * time.Millisecond })
	if err != nil {
		t.Fatalf("RunDataPingBench: %v", err)
	}
	if len(rep.Tiers) != 2 {
		t.Fatalf("expected 2 tiers, got %d", len(rep.Tiers))
	}
	t440, t1280 := rep.Tiers[0], rep.Tiers[1]
	if t440.Size != 440 || t440.FragsPerPing != 1 || t440.Received != 8 || t440.Lost != 0 {
		t.Fatalf("unexpected 440B tier: %+v", t440)
	}
	if t1280.Size != 1280 || t1280.FragsPerPing != 3 || t1280.Received != 8 || t1280.Lost != 0 {
		t.Fatalf("unexpected 1280B tier: %+v", t1280)
	}
	if t440.TXPacketsDelta != 8 || t1280.TXPacketsDelta != 24 {
		t.Fatalf("unexpected TXPacketsDelta: 440B=%d (want 8), 1280B=%d (want 24)",
			t440.TXPacketsDelta, t1280.TXPacketsDelta)
	}
	if t440.MinRTT > t440.P50RTT || t440.P50RTT > t440.P95RTT || t440.P95RTT > t440.MaxRTT {
		t.Fatalf("unsorted RTT percentiles: min=%v p50=%v p95=%v max=%v",
			t440.MinRTT, t440.P50RTT, t440.P95RTT, t440.MaxRTT)
	}
	summary := FormatBenchReport(rep)
	if !strings.Contains(summary, "440") || !strings.Contains(summary, "1280") || !strings.Contains(summary, "8/8") {
		t.Fatalf("unexpected summary:\n%s", summary)
	}
}

func TestAppRelayTCPEchoUnderLossAndReorder(t *testing.T) {
	// Pair two AppRelays over an in-memory unreliable pipe that drops ~15% of packets
	// and delays/reorders every 5th packet to exercise selective-repeat + SACK + half-close.
	var (
		rA, rB   *AppRelay
		pktCount atomic.Uint64
		wg       sync.WaitGroup
	)
	deliver := func(dst **AppRelay, from protocol.ClientId, payload []byte) error {
		n := pktCount.Add(1)
		// Drop roughly every 7th packet deterministically (~14% loss).
		if n%7 == 0 {
			return nil
		}
		cp := append([]byte(nil), payload...)
		delay := time.Duration(0)
		if n%5 == 0 {
			delay = 35 * time.Millisecond
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if delay > 0 {
				time.Sleep(delay)
			}
			if *dst != nil {
				(*dst).HandlePayload(from, cp)
			}
		}()
		return nil
	}

	rA = NewAppRelay(
		RelayConfig{RTO: 80 * time.Millisecond, MaxTCPChunk: DefaultRelayTCPChunk},
		func(_ protocol.ClientId, _ PayloadType, payload []byte) error { return deliver(&rB, 1, payload) },
		func(target string) (protocol.ClientId, string, error) {
			if target == "10.244.1.2" || target == "2" {
				return 2, "10.244.1.2", nil
			}
			return 0, "", errors.New("not found")
		},
	)
	rB = NewAppRelay(
		RelayConfig{RTO: 80 * time.Millisecond, MaxTCPChunk: DefaultRelayTCPChunk},
		func(_ protocol.ClientId, _ PayloadType, payload []byte) error { return deliver(&rA, 2, payload) },
		nil,
	)
	defer func() {
		_ = rA.Close()
		_ = rB.Close()
		wg.Wait()
	}()

	// Default-deny check first: unexposed port 9099 must fail closed.
	denyFW, err := rA.AddForward("tcp", "127.0.0.1:0", "2", 9099)
	if err != nil {
		t.Fatalf("AddForward deny: %v", err)
	}
	dc, err := net.DialTimeout("tcp", denyFW.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial denyFW: %v", err)
	}
	_ = dc.SetReadDeadline(time.Now().Add(2 * time.Second))
	var b [16]byte
	if n, err := dc.Read(b[:]); err == nil || n != 0 {
		_ = dc.Close()
		t.Fatalf("expected denied TCP forward to close immediately, got n=%d err=%v", n, err)
	}
	_ = dc.Close()
	if rB.Stats().DeniedCount < 1 {
		t.Fatalf("expected DeniedCount >= 1 on unexposed TCP port, got %d", rB.Stats().DeniedCount)
	}
	_ = rA.RemoveForward(denyFW.ID)

	// Expose built-in echo on port 9000 and forward via peer VIP.
	if err := rB.Expose("tcp", 9000, RelayEchoTarget); err != nil {
		t.Fatalf("Expose tcp echo: %v", err)
	}
	fw, err := rA.AddForward("tcp", "127.0.0.1:0", "10.244.1.2", 9000)
	if err != nil {
		t.Fatalf("AddForward echo: %v", err)
	}

	payload := make([]byte, 12*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand: %v", err)
	}
	conn, err := net.DialTimeout("tcp", fw.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial echo: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	readErrCh := make(chan error, 1)
	var got []byte
	go func() {
		var rerr error
		got, rerr = io.ReadAll(conn)
		readErrCh <- rerr
	}()

	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	if err := <-readErrCh; err != nil {
		t.Fatalf("read echoed payload (got %d/%d B, rA=%+v, rB=%+v): %v", len(got), len(payload), rA.Stats(), rB.Stats(), err)
	}
	_ = conn.Close()

	if !bytes.Equal(got, payload) {
		t.Fatalf("echoed payload mismatch: got %dB want %dB", len(got), len(payload))
	}
	if rA.Stats().TCPRetrans == 0 && rB.Stats().TCPRetrans == 0 {
		t.Fatalf("expected retransmits under deterministic 14%% packet loss")
	}

	// Peer departure tears down forward cleanly.
	rA.ClosePeer(2)
	if len(rA.Stats().Forwards) != 0 {
		t.Fatalf("expected ClosePeer to remove forwards for peer 2")
	}
}

func TestAppRelayTCPRealLocalServerAndUDPEcho(t *testing.T) {
	// Real local TCP target replying with a banner + echoed bytes.
	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp target: %v", err)
	}
	defer tcpLn.Close()
	go func() {
		for {
			c, err := tcpLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Real local UDP echo target.
	udpTarget, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp target: %v", err)
	}
	defer udpTarget.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := udpTarget.ReadFrom(buf)
			if err != nil {
				return
			}
			reply := append([]byte("echo:"), buf[:n]...)
			_, _ = udpTarget.WriteTo(reply, addr)
		}
	}()

	var rA, rB *AppRelay
	rA = NewAppRelay(
		RelayConfig{RTO: 80 * time.Millisecond},
		func(_ protocol.ClientId, _ PayloadType, payload []byte) error {
			cp := append([]byte(nil), payload...)
			go rB.HandlePayload(1, cp)
			return nil
		},
		func(target string) (protocol.ClientId, string, error) {
			return 2, "10.244.1.2", nil
		},
	)
	rB = NewAppRelay(
		RelayConfig{RTO: 80 * time.Millisecond},
		func(_ protocol.ClientId, _ PayloadType, payload []byte) error {
			cp := append([]byte(nil), payload...)
			go rA.HandlePayload(2, cp)
			return nil
		},
		nil,
	)
	defer func() {
		_ = rA.Close()
		_ = rB.Close()
	}()

	if err := rB.Expose("tcp", 2222, tcpLn.Addr().String()); err != nil {
		t.Fatalf("Expose tcp: %v", err)
	}
	if err := rB.Expose("udp", 3333, udpTarget.LocalAddr().String()); err != nil {
		t.Fatalf("Expose udp: %v", err)
	}

	// TCP forward to real local TCP listener.
	tcpFW, err := rA.AddForward("tcp", "127.0.0.1:0", "2", 2222)
	if err != nil {
		t.Fatalf("AddForward tcp: %v", err)
	}
	c, err := net.DialTimeout("tcp", tcpFW.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial tcpFW: %v", err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	msg := []byte(fmt.Sprintf("SSH-2.0-Test-%s", strings.Repeat("A", 1200)))
	go func() {
		_, _ = c.Write(msg)
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	got, err := io.ReadAll(c)
	_ = c.Close()
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("tcp real target mismatch: err=%v len=%d/%d", err, len(got), len(msg))
	}

	// UDP forward to real local UDP echo server.
	udpFW, err := rA.AddForward("udp", "127.0.0.1:0", "2", 3333)
	if err != nil {
		t.Fatalf("AddForward udp: %v", err)
	}
	uc, err := net.DialTimeout("udp", udpFW.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial udpFW: %v", err)
	}
	defer uc.Close()
	_ = uc.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := uc.Write([]byte("ping-udp")); err != nil {
		t.Fatalf("udp write: %v", err)
	}
	buf := make([]byte, 512)
	n, err := uc.Read(buf)
	if err != nil || string(buf[:n]) != "echo:ping-udp" {
		t.Fatalf("udp reply mismatch: err=%v got=%q", err, string(buf[:n]))
	}

	// Oversized UDP packet (> MaxUDPSize) is dropped without crashing.
	oversized := make([]byte, DefaultRelayUDPMaxPayload+100)
	_, _ = uc.Write(oversized)
	time.Sleep(50 * time.Millisecond)
	if rA.Stats().UDPDrops == 0 {
		t.Fatal("expected oversized UDP packet to increment UDPDrops")
	}
}
