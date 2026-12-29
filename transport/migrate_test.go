package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/protocol"
)

func TestSameUDPPeer(t *testing.T) {
	v4a := netip.MustParseAddrPort("203.0.113.5:9987")
	v4b := netip.MustParseAddrPort("203.0.113.5:9988")
	v4c := netip.MustParseAddrPort("203.0.113.6:9987")
	v4mapped := netip.MustParseAddrPort("[::ffff:203.0.113.5]:9987")
	v6a := netip.MustParseAddrPort("[fe80::1%12]:9987")
	v6b := netip.MustParseAddrPort("[fe80::1%15]:9987")
	v6noz := netip.MustParseAddrPort("[fe80::1]:9987")

	if !sameUDPPeer(v4a, v4a) {
		t.Fatal("identical v4 should match")
	}
	if !sameUDPPeer(v4a, v4mapped) {
		t.Fatal("v4-mapped v6 should match v4")
	}
	if sameUDPPeer(v4a, v4b) {
		t.Fatal("different ports must not match")
	}
	if sameUDPPeer(v4a, v4c) {
		t.Fatal("different IPs must not match")
	}
	if !sameUDPPeer(v6a, v6noz) {
		t.Fatal("missing zone should match")
	}
	if sameUDPPeer(v6a, v6b) {
		t.Fatal("conflicting zones must not match")
	}
}

type testMigrateHarness struct {
	cli       *Client
	srvConn   *net.UDPConn
	origPort  uint16
	sharedMac [8]byte
	discCalls atomic.Int32
}

func newTestMigrateHarness(t *testing.T) *testMigrateHarness {
	t.Helper()
	srvConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	remote := normalizeAddrPort(srvConn.LocalAddr().(*net.UDPAddr).AddrPort())
	cliConn, err := openUnconnectedUDP(remote)
	if err != nil {
		_ = srvConn.Close()
		t.Fatal(err)
	}

	var sharedIV [64]byte
	for i := range sharedIV {
		sharedIV[i] = byte(i + 1)
	}
	sharedMac := [8]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	sess := crypto.NewSession()
	if err := sess.SetSharedSecret(sharedIV[:], sharedMac); err != nil {
		_ = cliConn.Close()
		_ = srvConn.Close()
		t.Fatal(err)
	}

	h := &testMigrateHarness{
		srvConn:   srvConn,
		origPort:  uint16(cliConn.LocalAddr().(*net.UDPAddr).Port),
		sharedMac: sharedMac,
	}
	c := &Client{
		cfg: Config{
			Logger: log.New(io.Discard, "", 0),
			OnDisconnect: func(error) {
				h.discCalls.Add(1)
			},
		},
		conn:               cliConn,
		remoteAddrPort:     remote,
		localIP:            probeRouteLocalIP(remote),
		session:            sess,
		clientID:           7,
		connected:          true,
		pending:            make(map[uint32]*pendingPacket),
		cmdIn:              newCommandStream(1, true),
		cmdLowIn:           newCommandStream(0, false),
		pingFlags:          packet.FlagUnencrypted,
		waiters:            make(map[string]chan *protocol.CommandError),
		handshakeCh:        make(chan *packet.S2CPacket, 4),
		loginDoneCh:        make(chan error, 1),
		pings:              newPingTracker(),
		stopCh:             make(chan struct{}),
		connectedAt:        time.Now(),
		lastAckTime:        time.Now(),
		lastServerPacketAt: time.Now(),
	}
	c.outPId[packet.TypePing] = 1
	c.outPId[packet.TypeCommand] = 1
	c.wg.Add(1)
	go c.readLoop()
	h.cli = c

	t.Cleanup(func() {
		_ = c.Close()
		_ = srvConn.Close()
	})
	return h
}

func (h *testMigrateHarness) buildUnencryptedS2C(pType packet.PacketType, pID uint16, acked uint16) []byte {
	wire := make([]byte, packet.S2CHeaderSize+2)
	copy(wire[0:8], h.sharedMac[:])
	binary.BigEndian.PutUint16(wire[8:10], pID)
	wire[10] = packet.FlagUnencrypted | byte(pType)
	binary.BigEndian.PutUint16(wire[11:13], acked)
	return wire
}

func TestMigrateSessionSameSocketPing(t *testing.T) {
	h := newTestMigrateHarness(t)
	var sawPing atomic.Bool
	go func() {
		var buf [2048]byte
		for {
			n, from, err := h.srvConn.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			if n < packet.C2SHeaderSize {
				continue
			}
			pType := packet.PacketType(buf[12] & 0x0F)
			pID := binary.BigEndian.Uint16(buf[8:10])
			if pType == packet.TypePing {
				sawPing.Store(true)
				_, _ = h.srvConn.WriteToUDPAddrPort(h.buildUnencryptedS2C(packet.TypePong, 1, pID), from)
			}
		}
	}()

	err := h.cli.migrateSessionWithOptions(context.Background(), migrateOptions{
		cmdDelay:     120 * time.Millisecond,
		rebindDelay:  250 * time.Millisecond,
		retryPingAt:  400 * time.Millisecond,
		totalTimeout: 700 * time.Millisecond,
		pollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected seamless same-socket migration, got %v", err)
	}
	if !sawPing.Load() {
		t.Fatal("expected server to receive Ping")
	}
	if h.cli.ClientID() != 7 {
		t.Fatalf("expected preserved ClientID=7, got %d", h.cli.ClientID())
	}
	h.cli.mu.Lock()
	sockGen := h.cli.sockGen
	h.cli.mu.Unlock()
	if sockGen != 0 {
		t.Fatalf("expected no socket rebind on Phase 1 success, got sockGen=%d", sockGen)
	}
	if h.discCalls.Load() != 0 {
		t.Fatalf("expected 0 disconnect callbacks, got %d", h.discCalls.Load())
	}
}

func TestMigrateSessionRebindEncryptedCommandOnly(t *testing.T) {
	h := newTestMigrateHarness(t)
	var sawCmdFromNewPort atomic.Bool
	go func() {
		var buf [2048]byte
		for {
			n, from, err := h.srvConn.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			if n < packet.C2SHeaderSize {
				continue
			}
			pType := packet.PacketType(buf[12] & 0x0F)
			pID := binary.BigEndian.Uint16(buf[8:10])
			cid := binary.BigEndian.Uint16(buf[10:12])
			// Simulate a server that ignores old-port traffic and unencrypted Pings,
			// only accepting an encrypted Command carrying the valid CId from a new port.
			if from.Port() != h.origPort && pType == packet.TypeCommand && cid == 7 {
				sawCmdFromNewPort.Store(true)
				_, _ = h.srvConn.WriteToUDPAddrPort(h.buildUnencryptedS2C(packet.TypeAck, 1, pID), from)
			}
		}
	}()

	err := h.cli.migrateSessionWithOptions(context.Background(), migrateOptions{
		cmdDelay:     50 * time.Millisecond,
		rebindDelay:  120 * time.Millisecond,
		retryPingAt:  220 * time.Millisecond,
		totalTimeout: 600 * time.Millisecond,
		pollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected rebind + encrypted Command migration to succeed, got %v", err)
	}
	if !sawCmdFromNewPort.Load() {
		t.Fatal("expected encrypted Command from rebound port")
	}
	h.cli.mu.Lock()
	sockGen := h.cli.sockGen
	h.cli.mu.Unlock()
	if sockGen != 1 {
		t.Fatalf("expected sockGen=1 after rebind, got %d", sockGen)
	}
	if h.discCalls.Load() != 0 {
		t.Fatalf("expected 0 disconnect callbacks, got %d", h.discCalls.Load())
	}
}

func TestMigrateSessionStrictServerFailsFast(t *testing.T) {
	h := newTestMigrateHarness(t)
	go func() {
		var buf [2048]byte
		for {
			if _, _, err := h.srvConn.ReadFromUDPAddrPort(buf[:]); err != nil {
				return
			}
		}
	}()

	start := time.Now()
	err := h.cli.migrateSessionWithOptions(context.Background(), migrateOptions{
		cmdDelay:     40 * time.Millisecond,
		rebindDelay:  80 * time.Millisecond,
		retryPingAt:  140 * time.Millisecond,
		totalTimeout: 250 * time.Millisecond,
		pollInterval: 10 * time.Millisecond,
	})
	if !errors.Is(err, ErrMigrationFailed) {
		t.Fatalf("expected ErrMigrationFailed, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1*time.Second {
		t.Fatalf("expected prompt failure, took %v", elapsed)
	}
}

func TestReadLoopIgnoresUnexpectedPeer(t *testing.T) {
	h := newTestMigrateHarness(t)
	h.cli.mu.Lock()
	seqBefore := h.cli.serverPacketSeq
	cliAddr := h.cli.conn.LocalAddr().(*net.UDPAddr)
	h.cli.mu.Unlock()

	rogue, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer rogue.Close()

	// Send a valid-looking Pong from a rogue UDP port (not srvConn).
	_, _ = rogue.WriteToUDPAddrPort(h.buildUnencryptedS2C(packet.TypePong, 1, 1), normalizeAddrPort(cliAddr.AddrPort()))
	time.Sleep(50 * time.Millisecond)

	h.cli.mu.Lock()
	seqAfter := h.cli.serverPacketSeq
	h.cli.mu.Unlock()
	if seqAfter != seqBefore {
		t.Fatalf("expected packet from unexpected peer to be ignored (seq %d -> %d)", seqBefore, seqAfter)
	}
}
