//go:build !android && !ios

package vlan

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"sync"
	"testing"
	"time"

	"ts3client/protocol"
)

type fakeTUNDevice struct {
	name     string
	mu       sync.Mutex
	configs  []tunConfigRecord
	inbound  chan []byte
	outbound chan []byte
	closed   bool
	closeCh  chan struct{}
}

type tunConfigRecord struct {
	prefix netip.Prefix
	mtu    int
}

func newFakeTUNDevice(name string) *fakeTUNDevice {
	return &fakeTUNDevice{
		name:     name,
		inbound:  make(chan []byte, 32),
		outbound: make(chan []byte, 32),
		closeCh:  make(chan struct{}),
	}
}

func (f *fakeTUNDevice) Name() string { return f.name }

func (f *fakeTUNDevice) ReadPacket(buf []byte) (int, error) {
	select {
	case <-f.closeCh:
		return 0, io.EOF
	case pkt := <-f.inbound:
		return copy(buf, pkt), nil
	}
}

func (f *fakeTUNDevice) WritePacket(pkt []byte) error {
	f.mu.Lock()
	closed := f.closed
	f.mu.Unlock()
	if closed {
		return io.EOF
	}
	cp := append([]byte(nil), pkt...)
	select {
	case f.outbound <- cp:
		return nil
	default:
		return errors.New("fake TUN outbound full")
	}
}

func (f *fakeTUNDevice) ConfigureIPv4(prefix netip.Prefix, mtu int) error {
	f.mu.Lock()
	f.configs = append(f.configs, tunConfigRecord{prefix: prefix, mtu: mtu})
	f.mu.Unlock()
	return nil
}

func (f *fakeTUNDevice) lastConfig() (tunConfigRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.configs) == 0 {
		return tunConfigRecord{}, false
	}
	return f.configs[len(f.configs)-1], true
}

func (f *fakeTUNDevice) Close() error {
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		close(f.closeCh)
	}
	f.mu.Unlock()
	return nil
}

func internetChecksum(data []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[i : i+2]))
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	return ^uint16(sum)
}

func computeTCPChecksum(ipPkt []byte) uint16 {
	ihl := int(ipPkt[0]&0x0F) * 4
	tcp := append([]byte(nil), ipPkt[ihl:]...)
	tcp[16] = 0
	tcp[17] = 0
	pseudo := make([]byte, 12+len(tcp))
	copy(pseudo[0:4], ipPkt[12:16])
	copy(pseudo[4:8], ipPkt[16:20])
	pseudo[9] = ipv4ProtoTCP
	binary.BigEndian.PutUint16(pseudo[10:12], uint16(len(tcp)))
	copy(pseudo[12:], tcp)
	return internetChecksum(pseudo)
}

func buildTestIPv4TCPSYN(src, dst netip.Addr, mss uint16, flags byte, fragOffset uint16) []byte {
	// Options: NOP, NOP, MSS(4), SACK-Permitted(2) = 8 bytes -> TCP hdr 28 bytes.
	opts := []byte{1, 1, 2, 4, 0, 0, 4, 2}
	binary.BigEndian.PutUint16(opts[4:6], mss)
	tcpLen := 20 + len(opts)
	totalLen := 20 + tcpLen
	pkt := make([]byte, totalLen)
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], uint16(totalLen))
	binary.BigEndian.PutUint16(pkt[6:8], fragOffset)
	pkt[8] = 64
	pkt[9] = ipv4ProtoTCP
	s4, d4 := src.As4(), dst.As4()
	copy(pkt[12:16], s4[:])
	copy(pkt[16:20], d4[:])
	binary.BigEndian.PutUint16(pkt[10:12], internetChecksum(pkt[:20]))

	tcp := pkt[20:]
	binary.BigEndian.PutUint16(tcp[0:2], 51234)
	binary.BigEndian.PutUint16(tcp[2:4], 443)
	binary.BigEndian.PutUint32(tcp[4:8], 0x01020304)
	tcp[12] = byte((tcpLen / 4) << 4)
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], 64240)
	copy(tcp[20:], opts)
	binary.BigEndian.PutUint16(tcp[16:18], computeTCPChecksum(pkt))
	return pkt
}

func buildTestIPv4UDP(src, dst netip.Addr, srcPort, dstPort uint16, payload []byte, fragFlags uint16) []byte {
	udpLen := 8 + len(payload)
	totalLen := 20 + udpLen
	pkt := make([]byte, totalLen)
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], uint16(totalLen))
	binary.BigEndian.PutUint16(pkt[6:8], fragFlags)
	pkt[8] = 64
	pkt[9] = ipv4ProtoUDP
	s4, d4 := src.As4(), dst.As4()
	copy(pkt[12:16], s4[:])
	copy(pkt[16:20], d4[:])
	binary.BigEndian.PutUint16(pkt[10:12], internetChecksum(pkt[:20]))
	binary.BigEndian.PutUint16(pkt[20:22], srcPort)
	binary.BigEndian.PutUint16(pkt[22:24], dstPort)
	binary.BigEndian.PutUint16(pkt[24:26], uint16(udpLen))
	copy(pkt[28:], payload)
	return pkt
}

func extractMSSOption(t *testing.T, pkt []byte) uint16 {
	t.Helper()
	ihl := int(pkt[0]&0x0F) * 4
	tcp := pkt[ihl:]
	return binary.BigEndian.Uint16(tcp[24:26])
}

func TestParseIPv4PacketAndBroadcast(t *testing.T) {
	subnet := netip.MustParsePrefix("10.244.1.0/24")
	src := netip.MustParseAddr("10.244.1.10")
	dst := netip.MustParseAddr("10.244.1.20")
	udp := buildTestIPv4UDP(src, dst, 1234, 5678, []byte("hello"), 0)
	padded := append(append([]byte(nil), udp...), 0xAA, 0xBB, 0xCC)

	info, trimmed, ok := ParseIPv4Packet(padded)
	if !ok || len(trimmed) != len(udp) || info.Src != src || info.Dst != dst || info.Proto != ipv4ProtoUDP {
		t.Fatalf("unexpected parse result: ok=%v len=%d info=%+v", ok, len(trimmed), info)
	}
	if _, _, ok := ParseIPv4Packet([]byte{0x60, 0x00, 0x00, 0x00}); ok {
		t.Fatal("expected IPv6 packet rejected")
	}
	badTotal := append([]byte(nil), udp...)
	binary.BigEndian.PutUint16(badTotal[2:4], 999)
	if _, _, ok := ParseIPv4Packet(badTotal); ok {
		t.Fatal("expected truncated totalLen rejected")
	}

	if !IsIPv4Broadcast(netip.MustParseAddr("255.255.255.255"), subnet) {
		t.Fatal("expected limited broadcast true")
	}
	if !IsIPv4Broadcast(netip.MustParseAddr("10.244.1.255"), subnet) {
		t.Fatal("expected directed broadcast true")
	}
	if IsIPv4Broadcast(netip.MustParseAddr("10.244.1.20"), subnet) {
		t.Fatal("expected unicast false")
	}
	if IsIPv4Broadcast(netip.MustParseAddr("10.244.2.255"), subnet) {
		t.Fatal("expected foreign subnet broadcast false")
	}
}

func TestClampTCPMSSMatchesFullChecksum(t *testing.T) {
	src := netip.MustParseAddr("10.244.1.10")
	dst := netip.MustParseAddr("10.244.1.20")

	// SYN with MSS 1460 -> clamped to 400.
	syn := buildTestIPv4TCPSYN(src, dst, 1460, tcpFlagSYN, 0)
	if !ClampTCPMSS(syn, 400) {
		t.Fatal("expected SYN MSS clamped")
	}
	if got := extractMSSOption(t, syn); got != 400 {
		t.Fatalf("got MSS %d, want 400", got)
	}
	gotCheck := binary.BigEndian.Uint16(syn[36:38])
	wantCheck := computeTCPChecksum(syn)
	if gotCheck != wantCheck {
		t.Fatalf("incremental checksum 0x%04X != full checksum 0x%04X", gotCheck, wantCheck)
	}

	// SYN-ACK with MSS 1400 -> clamped to 1240.
	synAck := buildTestIPv4TCPSYN(src, dst, 1400, tcpFlagSYN|0x10, 0)
	if !ClampTCPMSS(synAck, 1240) {
		t.Fatal("expected SYN-ACK MSS clamped")
	}
	if got := extractMSSOption(t, synAck); got != 1240 {
		t.Fatalf("got MSS %d, want 1240", got)
	}
	if binary.BigEndian.Uint16(synAck[36:38]) != computeTCPChecksum(synAck) {
		t.Fatal("SYN-ACK checksum mismatch after MSS clamp")
	}

	// Already smaller MSS (360 <= 400) must not be increased.
	small := buildTestIPv4TCPSYN(src, dst, 360, tcpFlagSYN, 0)
	if ClampTCPMSS(small, 400) {
		t.Fatal("must not clamp smaller MSS")
	}
	if got := extractMSSOption(t, small); got != 360 {
		t.Fatalf("smaller MSS mutated to %d", got)
	}

	// Non-SYN ACK must not be modified.
	ack := buildTestIPv4TCPSYN(src, dst, 1460, 0x10, 0)
	if ClampTCPMSS(ack, 400) {
		t.Fatal("must not clamp non-SYN packet")
	}

	// Fragmented packet must not be modified.
	frag := buildTestIPv4TCPSYN(src, dst, 1460, tcpFlagSYN, ipv4FlagMF)
	if ClampTCPMSS(frag, 400) {
		t.Fatal("must not clamp fragmented SYN")
	}
}

func TestTUNBridgeRoutingSpoofBroadcastAndChannelSwitch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	bus := newMockVLANBus()
	cfg := Config{MTU: DefaultMTU, AllowFrag: false, GlobalPPS: 200, GlobalBytesPerSec: 256 * 1024}
	nA := bus.addNode(1, "uidA", 1, cfg)
	nB := bus.addNode(2, "uidB", 1, cfg)
	mgrA, mgrB := nA.mgr, nB.mgr

	if err := mgrA.Enable(ctx); err != nil {
		t.Fatalf("mgrA Enable: %v", err)
	}
	if err := mgrB.Enable(ctx); err != nil {
		t.Fatalf("mgrB Enable: %v", err)
	}

	devA := newFakeTUNDevice("tunA")
	devB := newFakeTUNDevice("tunB")
	tcfg := TUNConfig{
		MTU:            FragMTU, // intentionally oversized while mgr.AllowFrag==false; must clamp to 440
		BroadcastPorts: []uint16{4445},
		BroadcastPPS:   2,
	}
	bridgeA, err := NewTUNBridge(devA, mgrA, tcfg)
	if err != nil {
		t.Fatalf("NewTUNBridge A: %v", err)
	}
	bridgeB, err := NewTUNBridge(devB, mgrB, tcfg)
	if err != nil {
		t.Fatalf("NewTUNBridge B: %v", err)
	}
	mgrA.SetPayloadHandler(func(from protocol.ClientId, fromVIP netip.Addr, pType PayloadType, payload []byte) {
		if pType == PayloadIPv4 {
			bridgeA.HandleRemoteIPv4(from, fromVIP, payload)
		}
	})
	mgrB.SetPayloadHandler(func(from protocol.ClientId, fromVIP netip.Addr, pType PayloadType, payload []byte) {
		if pType == PayloadIPv4 {
			bridgeB.HandleRemoteIPv4(from, fromVIP, payload)
		}
	})

	if err := bridgeA.Start(); err != nil {
		t.Fatalf("bridgeA Start: %v", err)
	}
	defer bridgeA.Close()
	if err := bridgeB.Start(); err != nil {
		t.Fatalf("bridgeB Start: %v", err)
	}
	defer bridgeB.Close()

	vipA, vipB := mgrA.OwnVIP(), mgrB.OwnVIP()
	recA, ok := devA.lastConfig()
	if !ok || recA.prefix != netip.PrefixFrom(vipA, 24) || recA.mtu != DefaultMTU {
		t.Fatalf("unexpected devA config: %+v (want %s mtu=%d)", recA, vipA, DefaultMTU)
	}

	// 1. Unicast TCP SYN A -> B clamps MSS 1460 -> 380 (reserving 20B IP + 40B TCP options) and preserves TCP checksum.
	syn := buildTestIPv4TCPSYN(vipA, vipB, 1460, tcpFlagSYN, 0)
	devA.inbound <- syn
	select {
	case got := <-devB.outbound:
		if extractMSSOption(t, got) != 380 {
			t.Fatalf("got MSS %d, want 380", extractMSSOption(t, got))
		}
		if binary.BigEndian.Uint16(got[36:38]) != computeTCPChecksum(got) {
			t.Fatal("forwarded SYN checksum invalid")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unicast TCP SYN on devB")
	}

	// 2. Allowlisted UDP broadcast 4445 passes; unallowed 1900 and fragmented 4445 drop.
	bcastOK := buildTestIPv4UDP(vipA, netip.MustParseAddr("255.255.255.255"), 50000, 4445, []byte("lan-disc"), 0)
	devA.inbound <- bcastOK
	select {
	case got := <-devB.outbound:
		if !bytes.Equal(got, bcastOK) {
			t.Fatalf("broadcast mismatch: got %x want %x", got, bcastOK)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for allowlisted UDP broadcast on devB")
	}

	devA.inbound <- buildTestIPv4UDP(vipA, netip.MustParseAddr("255.255.255.255"), 50000, 1900, []byte("ssdp"), 0)
	devA.inbound <- buildTestIPv4UDP(vipA, netip.MustParseAddr("255.255.255.255"), 50000, 4445, []byte("frag"), ipv4FlagMF)
	// Non-IPv4, malformed, spoofed TX, unknown dst, oversized.
	devA.inbound <- []byte{0x60, 0x00, 0x00, 0x00}
	devA.inbound <- []byte{0x45, 0x00, 0x00, 0x05}
	devA.inbound <- buildTestIPv4UDP(netip.MustParseAddr("10.244.1.250"), vipB, 1000, 2000, []byte("spoof"), 0)
	devA.inbound <- buildTestIPv4UDP(vipA, netip.MustParseAddr("8.8.8.8"), 1000, 53, []byte("ext"), 0)
	bigPayload := make([]byte, 450)
	devA.inbound <- buildTestIPv4UDP(vipA, vipB, 1000, 2000, bigPayload, 0)

	// Wait briefly for readLoop to consume bad frames.
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := bridgeA.Stats()
		if st.DroppedBroadcastDenied >= 2 && st.DroppedNonIPv4 >= 1 && st.DroppedMalformed >= 1 &&
			st.DroppedSpoofedTX >= 1 && st.DroppedNoRoute >= 1 && st.DroppedOversized >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stA := bridgeA.Stats()
	if stA.TXMSSClamped != 1 || stA.TXBroadcastPackets != 1 || stA.DroppedBroadcastDenied < 2 ||
		stA.DroppedNonIPv4 < 1 || stA.DroppedMalformed < 1 || stA.DroppedSpoofedTX < 1 ||
		stA.DroppedNoRoute < 1 || stA.DroppedOversized < 1 {
		t.Fatalf("unexpected bridgeA stats: %+v", stA)
	}

	// 3. Spoofed RX (fromVIP != srcIP or wrong dstIP) and unallowed RX broadcast must be dropped.
	bridgeB.HandleRemoteIPv4(1, vipA, buildTestIPv4UDP(netip.MustParseAddr("10.244.1.251"), vipB, 1, 2, []byte("x"), 0))
	bridgeB.HandleRemoteIPv4(1, vipA, buildTestIPv4UDP(vipA, netip.MustParseAddr("8.8.8.8"), 1, 2, []byte("x"), 0))
	bridgeB.HandleRemoteIPv4(1, vipA, buildTestIPv4UDP(vipA, netip.MustParseAddr("10.244.1.255"), 1, 1900, []byte("x"), 0))
	// Inbound SYN with oversized MSS is also clamped on RX.
	bridgeB.HandleRemoteIPv4(1, vipA, buildTestIPv4TCPSYN(vipA, vipB, 1460, tcpFlagSYN|0x10, 0))
	stB := bridgeB.Stats()
	if stB.DroppedSpoofedRX != 2 || stB.DroppedBroadcastDenied != 1 || stB.RXMSSClamped != 1 || stB.RXBroadcastPackets != 1 {
		t.Fatalf("unexpected bridgeB stats: %+v", stB)
	}

	// 4. Broadcast rate limit drops burst beyond token bucket burst (max(2*pps, 4) = 4).
	for i := 0; i < 8; i++ {
		bridgeA.handleLocalPacket(bcastOK)
	}
	if bridgeA.Stats().DroppedBroadcastRate == 0 {
		t.Fatal("expected broadcast rate limit drops during burst")
	}

	// 5. Channel switch updates adapter IPv4 prefix cleanly.
	nA.chanID = 2
	if err := mgrA.OnOwnChannelChanged(ctx, 2); err != nil {
		t.Fatalf("OnOwnChannelChanged: %v", err)
	}
	if err := bridgeA.SyncInterface(); err != nil {
		t.Fatalf("SyncInterface: %v", err)
	}
	recA2, _ := devA.lastConfig()
	if recA2.prefix.Addr().As4()[2] != 2 {
		t.Fatalf("expected subnet 10.244.2.0/24 after channel switch, got %s", recA2.prefix)
	}

	// 5b. Simulated VIP conflict update followed by RX auto-syncs adapter IP without waiting for TX.
	mgrA.mu.Lock()
	mgrA.ownVIP = NextVIP(mgrA.ownVIP)
	reassigned := mgrA.ownVIP
	mgrA.mu.Unlock()
	bridgeA.HandleRemoteIPv4(2, vipB, buildTestIPv4UDP(vipB, reassigned, 1234, 5678, []byte("after-conflict"), 0))
	recA3, _ := devA.lastConfig()
	if recA3.prefix.Addr() != reassigned {
		t.Fatalf("expected RX auto-sync to %s after VIP reassignment, got %s", reassigned, recA3.prefix.Addr())
	}

	// 6. Close unblocks ReadPacket promptly.
	if err := bridgeA.Close(); err != nil {
		t.Fatalf("bridgeA Close: %v", err)
	}
	if bridgeA.Stats().Running {
		t.Fatal("expected Running=false after Close")
	}
}

func TestOpenTUNMatchesBuildTag(t *testing.T) {
	if TUNSupported() {
		t.Skip("experimental_vlan Wintun build active")
	}
	if _, err := OpenTUN(TUNConfig{}); !errors.Is(err, ErrTUNUnsupported) {
		t.Fatalf("expected ErrTUNUnsupported, got %v", err)
	}
}

func TestAllowDataBatchAtomicNoPartialLeak(t *testing.T) {
	now := time.Now()
	lim := NewTrafficLimiter(LimiterConfig{
		GlobalPPS:          2, // burst min is 4
		GlobalBytesPerSec:  1000,
		PerPeerPPS:         2,
		PerPeerBytesPerSec: 1000,
	}, now)
	targets := []protocol.ClientId{2}

	// Consume 2 packets (2 remaining in burst=4).
	if !lim.AllowDataBatch(targets, 2, 400, now) {
		t.Fatal("expected initial 2-packet batch allowed")
	}
	// Requesting a 3-fragment packet must fail atomically WITHOUT consuming the 2 remaining tokens.
	if lim.AllowDataBatch(targets, 3, 900, now) {
		t.Fatal("expected 3-packet batch rejected when only 2 tokens remain")
	}
	// The 2 remaining tokens must still be intact for a 2-packet message.
	if !lim.AllowDataBatch(targets, 2, 400, now) {
		t.Fatal("rejected batch leaked tokens")
	}
	// Now exhausted.
	if lim.AllowDataBatch(targets, 1, 100, now) {
		t.Fatal("expected limiter exhausted")
	}
}

func TestFragmentedSendDoesNotLeakPartialFragmentsOnRateLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	bus := newMockVLANBus()
	cfg := Config{
		MTU:               FragMTU,
		AllowFrag:         true,
		GlobalPPS:         2, // burst=4
		GlobalBytesPerSec: 100 * 1024,
	}
	nA := bus.addNode(1, "uidA", 1, cfg)
	nB := bus.addNode(2, "uidB", 1, cfg)
	if err := nA.mgr.Enable(ctx); err != nil {
		t.Fatalf("nA Enable: %v", err)
	}
	if err := nB.mgr.Enable(ctx); err != nil {
		t.Fatalf("nB Enable: %v", err)
	}

	// First 1280B message consumes 3 of 4 burst tokens and delivers completely.
	big := make([]byte, FragMTU)
	if err := nA.mgr.SendUnicast(2, PayloadIPv4, big); err != nil {
		t.Fatalf("first 1280B send failed: %v", err)
	}
	// Second 1280B message needs 3 tokens while only 1 remains -> must reject BEFORE sending fragment 0.
	if err := nA.mgr.SendUnicast(2, PayloadIPv4, big); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	stA := nA.mgr.Stats()
	stB := nB.mgr.Stats()
	if stA.TXPackets != 3 || stA.DroppedRateLimit != 1 {
		t.Fatalf("expected exactly 3 wire fragments and 1 rate drop, got tx=%d rl=%d", stA.TXPackets, stA.DroppedRateLimit)
	}
	// Advance past reassembly timeout and verify zero orphaned fragments arrived at B.
	bus.advance(DefaultReassemblyTimeout + 50*time.Millisecond)
	if stB = nB.mgr.Stats(); stB.FragTimeouts != 0 || stB.RXPackets != 3 {
		t.Fatalf("partial fragment leaked to peer B: rx=%d fragTO=%d", stB.RXPackets, stB.FragTimeouts)
	}
}

func TestJumboWhisperSinglePacketAndBounds(t *testing.T) {
	var sent []byte
	var sentNP bool
	dp := NewWhisperDataPlane(func(payload []byte, np bool, _ bool) (uint16, error) {
		sent = append([]byte(nil), payload...)
		sentNP = np
		return 1, nil
	}, func() protocol.Codec { return protocol.CodecOpusVoice }, func() bool { return true })

	targets := []protocol.ClientId{42}
	jumboFrame := make([]byte, 1280+FrameHeaderSize+GCMTagSize) // 1306 B WVL1 wire
	copy(jumboFrame[0:4], FrameMagic)

	// Disabled by default: rejects > 480 B.
	if err := dp.Send(targets, jumboFrame); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge when jumbo disabled, got %v", err)
	}

	// Enabled: sends 1306 B frame in a single NP=0 whisper datagram (7 + 1306 = 1313 B payload, 1326 B UDP wire).
	dp.SetJumbo(true)
	if got := dp.MaxPayload(targets); got != JumboWhisperMaxPayload-7 {
		t.Fatalf("jumbo MaxPayload(M=1) = %d, want %d", got, JumboWhisperMaxPayload-7)
	}
	if err := dp.Send(targets, jumboFrame); err != nil {
		t.Fatalf("jumbo Send failed: %v", err)
	}
	if sentNP || len(sent) != 7+len(jumboFrame) {
		t.Fatalf("unexpected jumbo wire: np=%v len=%d want=%d", sentNP, len(sent), 7+len(jumboFrame))
	}
	// Above 1400 B UDP ceiling is still rejected.
	tooBig := make([]byte, JumboWhisperMaxPayload-7+1)
	copy(tooBig[0:4], FrameMagic)
	if err := dp.Send(targets, tooBig); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected >1400B UDP jumbo rejected, got %v", err)
	}

	// End-to-end Manager unicast + broadcast with AllowJumbo=true and AllowFrag=false delivers 1280B in 1 packet.
	var (
		mu      sync.Mutex
		rxUni   []byte
		rxBcast []byte
	)
	type rawBus struct {
		nodes map[protocol.ClientId]*Manager
	}
	rb := &rawBus{nodes: make(map[protocol.ClientId]*Manager)}
	makeHost := func(id protocol.ClientId, uid protocol.Uid) *mockVLANHostForJumbo {
		return &mockVLANHostForJumbo{id: id, uid: uid, nodes: rb.nodes}
	}
	makeDP := func(from protocol.ClientId) *WhisperDataPlane {
		w := NewWhisperDataPlane(func(payload []byte, np bool, enc bool) (uint16, error) {
			if np {
				return 0, errors.New("unexpected NP=1")
			}
			m := int(payload[4])
			dataStart := 5 + 2*m
			s2c := make([]byte, 5+len(payload[dataStart:]))
			binary.BigEndian.PutUint16(s2c[0:2], binary.BigEndian.Uint16(payload[0:2]))
			binary.BigEndian.PutUint16(s2c[2:4], uint16(from))
			s2c[4] = payload[2]
			copy(s2c[5:], payload[dataStart:])
			for i := 0; i < m; i++ {
				dstID := protocol.ClientId(binary.BigEndian.Uint16(payload[5+2*i : 7+2*i]))
				if dst := rb.nodes[dstID]; dst != nil {
					dst.TryConsumeWhisper(s2c, time.Now())
				}
			}
			return 1, nil
		}, func() protocol.Codec { return protocol.CodecOpusVoice }, func() bool { return true })
		w.SetJumbo(true)
		return w
	}
	cfg := Config{
		MTU:               FragMTU,
		AllowFrag:         false,
		AllowJumbo:        true,
		GlobalPPS:         200,
		GlobalBytesPerSec: 1024 * 1024,
		OnPayload: func(_ protocol.ClientId, _ netip.Addr, pType PayloadType, payload []byte) {
			mu.Lock()
			if len(rxUni) == 0 && pType == PayloadIPv4 {
				rxUni = append([]byte(nil), payload...)
			} else if pType == PayloadAppRelay {
				rxBcast = append([]byte(nil), payload...)
			}
			mu.Unlock()
		},
	}
	mA := NewManager(cfg, makeHost(1, "uidA"), makeDP(1))
	mB := NewManager(cfg, makeHost(2, "uidB"), makeDP(2))
	rb.nodes[1] = mA
	rb.nodes[2] = mB
	ctx := context.Background()
	if err := mA.Enable(ctx); err != nil {
		t.Fatalf("mA Enable: %v", err)
	}
	if err := mB.Enable(ctx); err != nil {
		t.Fatalf("mB Enable: %v", err)
	}
	msg := bytes.Repeat([]byte{0x42, 0x99, 0x00, 0xFE}, 320) // 1280 B
	if err := mA.SendUnicast(2, PayloadIPv4, msg); err != nil {
		t.Fatalf("jumbo SendUnicast(1280): %v", err)
	}
	if err := mA.SendBroadcast(PayloadAppRelay, msg); err != nil {
		t.Fatalf("jumbo SendBroadcast(1280): %v", err)
	}
	stA := mA.Stats()
	if stA.TXPackets != 2 {
		t.Fatalf("expected 2 single-packet jumbo frames (1 uni + 1 bcast), got %d", stA.TXPackets)
	}
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(rxUni, msg) || !bytes.Equal(rxBcast, msg) {
		t.Fatalf("jumbo payload mismatch: uni=%dB bcast=%dB", len(rxUni), len(rxBcast))
	}
}

type mockVLANHostForJumbo struct {
	id    protocol.ClientId
	uid   protocol.Uid
	nodes map[protocol.ClientId]*Manager
}

func (h *mockVLANHostForJumbo) OwnClientID() protocol.ClientId       { return h.id }
func (h *mockVLANHostForJumbo) OwnUID() protocol.Uid                 { return h.uid }
func (h *mockVLANHostForJumbo) CurrentChannelID() protocol.ChannelId { return 1 }
func (h *mockVLANHostForJumbo) CurrentChannelCodec() protocol.Codec  { return protocol.CodecOpusVoice }
func (h *mockVLANHostForJumbo) IsCurrentChannelVoiceEncrypted() bool { return true }
func (h *mockVLANHostForJumbo) IsLocalSpeaking() bool                { return false }
func (h *mockVLANHostForJumbo) PeerInCurrentChannel(id protocol.ClientId) (protocol.Uid, bool) {
	if m, ok := h.nodes[id]; ok {
		return m.host.OwnUID(), true
	}
	return "", false
}
func (h *mockVLANHostForJumbo) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetID *protocol.ClientId) error {
	invID, invUID := h.id, h.uid
	if target == protocol.PluginTargetModeClient && targetID != nil {
		if m := h.nodes[*targetID]; m != nil {
			m.HandlePluginCommand(ctx, PluginCommandInput{Name: name, Data: data, InvokerID: &invID, InvokerUID: &invUID, ReceivedAt: time.Now()})
		}
		return nil
	}
	for _, m := range h.nodes {
		m.HandlePluginCommand(ctx, PluginCommandInput{Name: name, Data: data, InvokerID: &invID, InvokerUID: &invUID, ReceivedAt: time.Now()})
	}
	return nil
}
