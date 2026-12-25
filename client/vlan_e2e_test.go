//go:build !android && !ios

package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"ts3client/internal/packet"
	"ts3client/internal/ts3mock"
	"ts3client/internal/vlan"
	"ts3client/protocol"
	"ts3client/storage"
	vproto "ts3client/voice/protocol"
)

func TestClientVLANEndToEndIsolationStatsAndLifecycle(t *testing.T) {
	srvA := ts3mock.Start(t)
	defer srvA.Close()
	srvB := ts3mock.Start(t)
	defer srvB.Close()

	var (
		mu    sync.Mutex
		rxB   [][]byte
		pongs int
	)

	audioCfg := storage.DefaultSettings().Audio
	cA, err := New(Config{
		Address:                srvA.Addr(),
		Nickname:               "VlanNodeA",
		MinSecurityLevel:       0,
		AllowCustomLicenseRoot: true,
		Reconnect:              ReconnectConfig{Enabled: Bool(false)},
		Voice: VoiceConfig{
			Enabled:         true,
			DisableCapture:  true,
			DisablePlayback: true,
			AudioSettings:   &audioCfg,
			TalkTimeout:     150 * time.Millisecond,
		},
		VLAN: VLANConfig{
			MTU:               vlan.FragMTU,
			AllowFrag:         true,
			GlobalPPS:         200,
			GlobalBytesPerSec: 256 * 1024,
			OnDataPong: func(_ protocol.ClientId, _ uint32, _ time.Duration) {
				mu.Lock()
				pongs++
				mu.Unlock()
			},
		},
	})
	if err != nil {
		t.Fatalf("client A New: %v", err)
	}
	cB, err := New(Config{
		Address:                srvB.Addr(),
		Nickname:               "VlanNodeB",
		MinSecurityLevel:       0,
		AllowCustomLicenseRoot: true,
		Reconnect:              ReconnectConfig{Enabled: Bool(false)},
		Voice: VoiceConfig{
			Enabled:         true,
			DisableCapture:  true,
			DisablePlayback: true,
			AudioSettings:   &audioCfg,
			TalkTimeout:     150 * time.Millisecond,
		},
		VLAN: VLANConfig{
			MTU:               vlan.FragMTU,
			AllowFrag:         true,
			GlobalPPS:         200,
			GlobalBytesPerSec: 256 * 1024,
			OnPayload: func(_ protocol.ClientId, _ string, _ uint8, payload []byte) {
				mu.Lock()
				rxB = append(rxB, append([]byte(nil), payload...))
				mu.Unlock()
			},
		},
	})
	if err != nil {
		t.Fatalf("client B New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := cA.Connect(ctx); err != nil {
		t.Fatalf("cA Connect: %v", err)
	}
	defer cA.Disconnect("vlan e2e done")
	if err := cB.Connect(ctx); err != nil {
		t.Fatalf("cB Connect: %v", err)
	}
	defer cB.Disconnect("vlan e2e done")

	// Assign distinct client IDs inside each client's view of channel 1 (emulating shared TS3 channel).
	const idA, idB = protocol.ClientId(10), protocol.ClientId(20)
	meA, _ := cA.Book().OwnClient()
	meB, _ := cB.Book().OwnClient()
	uidA := string(*meA.Uid)
	uidB := string(*meB.Uid)

	srvA.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=VlanNodeB", idB, uidB), false)
	srvB.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=VlanNodeA", idA, uidA), false)
	waitCondition(t, 2*time.Second, func() bool {
		_, okB := cA.Book().Client(idB)
		_, okA := cB.Book().Client(idA)
		return okA && okB
	}, "peers visible in both Books")

	// Bridge plugincmd and VoiceWhisper(NP=0) between srvA and srvB.
	srvA.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvB.PushPluginCmd(name, data, uint16(idA), "VlanNodeA", uidA)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvA.PushPluginCmd(name, data, uint16(cA.OwnClientID()), "VlanNodeA", uidA)
		}
	})
	srvB.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvA.PushPluginCmd(name, data, uint16(idB), "VlanNodeB", uidB)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvB.PushPluginCmd(name, data, uint16(cB.OwnClientID()), "VlanNodeB", uidB)
		}
	})

	relayWhisper := func(dstSrv *ts3mock.Server, fromID protocol.ClientId, flags uint8, encrypted bool, payload []byte) {
		c2s, err := vproto.DecodeC2SWhisper(payload, (flags&packet.FlagNewProtocol) != 0)
		if err != nil {
			return
		}
		s2c, err := vproto.S2CVoicePacket{
			VoiceID:  c2s.VoiceID,
			ClientID: fromID,
			Codec:    c2s.Codec,
			Data:     c2s.Data,
			Whisper:  true,
		}.Encode()
		if err != nil {
			return
		}
		dstSrv.PushVoice(packet.TypeVoiceWhisper, encrypted, s2c)
	}
	srvA.SetVoiceWhisperHandler(func(_ uint16, flags uint8, encrypted bool, payload []byte) {
		relayWhisper(srvB, idA, flags, encrypted, payload)
	})
	srvB.SetVoiceWhisperHandler(func(_ uint16, flags uint8, encrypted bool, payload []byte) {
		relayWhisper(srvA, idB, flags, encrypted, payload)
	})

	if err := cA.EnableVLAN(ctx); err != nil {
		t.Fatalf("cA EnableVLAN: %v", err)
	}
	if err := cB.EnableVLAN(ctx); err != nil {
		t.Fatalf("cB EnableVLAN: %v", err)
	}

	waitCondition(t, 3*time.Second, func() bool {
		stA := cA.VLANStatus()
		stB := cB.VLANStatus()
		return len(stA.Peers) == 1 && stA.Peers[0].Established && stA.Peers[0].HasGroupKey &&
			len(stB.Peers) == 1 && stB.Peers[0].Established && stB.Peers[0].HasGroupKey
	}, "mutual VLAN handshake and group key exchange")

	// Unicast 400B + fragmented broadcast 1280B.
	beforeA := cA.TransportStats()
	beforeB := cB.TransportStats()
	msgUni := bytes.Repeat([]byte{0x00, 0xAB, 0xCD, 0xFF}, 100)
	if err := cA.SendVLANUnicast(idB, uint8(vlan.PayloadAppRelay), msgUni); err != nil {
		t.Fatalf("SendVLANUnicast: %v", err)
	}
	msgFrag := bytes.Repeat([]byte{0x11, 0x00, 0x22, 0xEE}, 320)
	if err := cA.SendVLANBroadcast(uint8(vlan.PayloadIPv4), msgFrag); err != nil {
		t.Fatalf("SendVLANBroadcast(1280B): %v", err)
	}
	if _, err := cA.SendVLANDataPing(idB, 32); err != nil {
		t.Fatalf("SendVLANDataPing: %v", err)
	}

	waitCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(rxB) == 2 && pongs == 1
	}, "unicast, 1280B broadcast, and DataPong received")

	mu.Lock()
	if !bytes.Equal(rxB[0], msgUni) || !bytes.Equal(rxB[1], msgFrag) {
		mu.Unlock()
		t.Fatalf("received payload mismatch")
	}
	mu.Unlock()

	// Verify transport data counters are separated from speech stats (setconnectioninfo isolation).
	afterA := cA.TransportStats()
	afterB := cB.TransportStats()
	if afterA.PacketsSentData-beforeA.PacketsSentData < 5 {
		t.Fatalf("expected TX data packets >= 5 (1 uni + 3 frag + 1 ping), got %d", afterA.PacketsSentData-beforeA.PacketsSentData)
	}
	if afterB.PacketsRecvData-beforeB.PacketsRecvData < 5 {
		t.Fatalf("expected RX data packets >= 5, got %d", afterB.PacketsRecvData-beforeB.PacketsRecvData)
	}
	if afterA.PacketsSentSpeech != beforeA.PacketsSentSpeech || afterB.PacketsRecvSpeech != beforeB.PacketsRecvSpeech {
		t.Fatalf("VLAN traffic polluted speech stats: A speech=%d->%d B speech=%d->%d",
			beforeA.PacketsSentSpeech, afterA.PacketsSentSpeech, beforeB.PacketsRecvSpeech, afterB.PacketsRecvSpeech)
	}
	if clA, ok := cB.Book().Client(idA); ok && clA.IsWhispering {
		t.Fatal("WVL1 traffic must not mark sender IsWhispering in Book")
	}

	// Rekey live and send again.
	if err := cA.RekeyVLAN(ctx); err != nil {
		t.Fatalf("RekeyVLAN: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		stB := cB.VLANStatus()
		return len(stB.Peers) == 1 && stB.Peers[0].Epoch == 2
	}, "peer B synced epoch 2")

	// Peer leaving wipes peer whitelist & keys immediately.
	srvA.PushCommand(fmt.Sprintf("notifyclientleftview cfid=1 ctid=0 reasonid=5 clid=%d", idB), false)
	waitCondition(t, 2*time.Second, func() bool {
		return len(cA.VLANStatus().Peers) == 0
	}, "cA wiped peer B after left view")
}

func TestClientVLANPhase2BenchAndPortForwardE2E(t *testing.T) {
	srvA := ts3mock.Start(t)
	defer srvA.Close()
	srvB := ts3mock.Start(t)
	defer srvB.Close()

	audioCfg := storage.DefaultSettings().Audio
	makeNode := func(addr, nick string) *Client {
		c, err := New(Config{
			Address:                addr,
			Nickname:               nick,
			MinSecurityLevel:       0,
			AllowCustomLicenseRoot: true,
			Reconnect:              ReconnectConfig{Enabled: Bool(false)},
			Voice: VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
				AudioSettings:   &audioCfg,
				TalkTimeout:     150 * time.Millisecond,
			},
			VLAN: VLANConfig{
				MTU:                vlan.FragMTU,
				AllowFrag:          true,
				GlobalPPS:          300,
				GlobalBytesPerSec:  512 * 1024,
				PerPeerPPS:         300,
				PerPeerBytesPerSec: 512 * 1024,
			},
		})
		if err != nil {
			t.Fatalf("%s New: %v", nick, err)
		}
		return c
	}

	cA := makeNode(srvA.Addr(), "Phase2NodeA")
	cB := makeNode(srvB.Addr(), "Phase2NodeB")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cA.Connect(ctx); err != nil {
		t.Fatalf("cA Connect: %v", err)
	}
	defer cA.Disconnect("phase2 done")
	if err := cB.Connect(ctx); err != nil {
		t.Fatalf("cB Connect: %v", err)
	}
	defer cB.Disconnect("phase2 done")

	const idA, idB = protocol.ClientId(31), protocol.ClientId(32)
	meA, _ := cA.Book().OwnClient()
	meB, _ := cB.Book().OwnClient()
	uidA := string(*meA.Uid)
	uidB := string(*meB.Uid)

	srvA.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=Phase2NodeB", idB, uidB), false)
	srvB.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=Phase2NodeA", idA, uidA), false)
	waitCondition(t, 2*time.Second, func() bool {
		_, okB := cA.Book().Client(idB)
		_, okA := cB.Book().Client(idA)
		return okA && okB
	}, "peers visible in Books")

	srvA.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvB.PushPluginCmd(name, data, uint16(idA), "Phase2NodeA", uidA)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvA.PushPluginCmd(name, data, uint16(cA.OwnClientID()), "Phase2NodeA", uidA)
		}
	})
	srvB.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvA.PushPluginCmd(name, data, uint16(idB), "Phase2NodeB", uidB)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvB.PushPluginCmd(name, data, uint16(cB.OwnClientID()), "Phase2NodeB", uidB)
		}
	})
	relayWhisper := func(dstSrv *ts3mock.Server, fromID protocol.ClientId, flags uint8, encrypted bool, payload []byte) {
		c2s, err := vproto.DecodeC2SWhisper(payload, (flags&packet.FlagNewProtocol) != 0)
		if err != nil {
			return
		}
		s2c, err := vproto.S2CVoicePacket{
			VoiceID:  c2s.VoiceID,
			ClientID: fromID,
			Codec:    c2s.Codec,
			Data:     c2s.Data,
			Whisper:  true,
		}.Encode()
		if err != nil {
			return
		}
		dstSrv.PushVoice(packet.TypeVoiceWhisper, encrypted, s2c)
	}
	srvA.SetVoiceWhisperHandler(func(_ uint16, flags uint8, encrypted bool, payload []byte) {
		relayWhisper(srvB, idA, flags, encrypted, payload)
	})
	srvB.SetVoiceWhisperHandler(func(_ uint16, flags uint8, encrypted bool, payload []byte) {
		relayWhisper(srvA, idB, flags, encrypted, payload)
	})

	if err := cA.EnableVLAN(ctx); err != nil {
		t.Fatalf("cA EnableVLAN: %v", err)
	}
	if err := cB.EnableVLAN(ctx); err != nil {
		t.Fatalf("cB EnableVLAN: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		stA := cA.VLANStatus()
		stB := cB.VLANStatus()
		if len(stA.Peers) == 1 && stA.Peers[0].Established && stA.Peers[0].HasGroupKey &&
			len(stB.Peers) == 1 && stB.Peers[0].Established && stB.Peers[0].HasGroupKey {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mutual handshake timeout: ownA=%d ownB=%d A=%+v B=%+v", cA.OwnClientID(), cB.OwnClientID(), stA, stB)
		}
		time.Sleep(10 * time.Millisecond)
	}

	beforeA := cA.TransportStats()
	beforeB := cB.TransportStats()

	// 1. DataPing benchmark comparing 440B (1 frag) vs 1280B (3 frags).
	rep, err := cA.RunVLANBench(ctx, idB, VLANBenchConfig{
		Sizes:      []int{vlan.DefaultMTU, vlan.FragMTU},
		Count:      5,
		Interval:   15 * time.Millisecond,
		SettleWait: 1 * time.Second,
	})
	if err != nil {
		t.Fatalf("RunVLANBench: %v", err)
	}
	if len(rep.Tiers) != 2 || rep.Tiers[0].Received != 5 || rep.Tiers[1].Received != 5 {
		t.Fatalf("unexpected bench report: %+v", rep)
	}
	if rep.Tiers[0].FragsPerPing != 1 || rep.Tiers[1].FragsPerPing != 3 {
		t.Fatalf("unexpected frags per ping: %d vs %d", rep.Tiers[0].FragsPerPing, rep.Tiers[1].FragsPerPing)
	}

	// 2. TCP echo forward addressed by peer VIP.
	if err := cB.ExposeVLANPort("tcp", 9000, vlan.RelayEchoTarget); err != nil {
		t.Fatalf("ExposeVLANPort tcp: %v", err)
	}
	if err := cB.ExposeVLANPort("udp", 9001, vlan.RelayEchoTarget); err != nil {
		t.Fatalf("ExposeVLANPort udp: %v", err)
	}
	vipB := cA.VLANStatus().Peers[0].VIP
	tcpFW, err := cA.AddVLANForward("tcp", "127.0.0.1:0", vipB, 9000)
	if err != nil {
		t.Fatalf("AddVLANForward tcp by VIP %s: %v", vipB, err)
	}
	msg := bytes.Repeat([]byte("WeSpeak-Phase2-TCP!"), 300) // ~5.7 KB
	tc, err := net.DialTimeout("tcp", tcpFW.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial tcpFW: %v", err)
	}
	_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
	go func() {
		_, _ = tc.Write(msg)
		if tconn, ok := tc.(*net.TCPConn); ok {
			_ = tconn.CloseWrite()
		}
	}()
	gotTCP, err := io.ReadAll(tc)
	_ = tc.Close()
	if err != nil || !bytes.Equal(gotTCP, msg) {
		t.Fatalf("TCP relay mismatch: err=%v got=%dB want=%dB", err, len(gotTCP), len(msg))
	}

	// 3. UDP echo forward addressed by ClientID.
	udpFW, err := cA.AddVLANForward("udp", "127.0.0.1:0", fmt.Sprintf("%d", idB), 9001)
	if err != nil {
		t.Fatalf("AddVLANForward udp: %v", err)
	}
	uc, err := net.DialTimeout("udp", udpFW.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial udpFW: %v", err)
	}
	_ = uc.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := uc.Write([]byte("hello-udp-e2e")); err != nil {
		t.Fatalf("udp write: %v", err)
	}
	var ubuf [128]byte
	un, err := uc.Read(ubuf[:])
	_ = uc.Close()
	if err != nil || string(ubuf[:un]) != "hello-udp-e2e" {
		t.Fatalf("UDP relay mismatch: err=%v got=%q", err, string(ubuf[:un]))
	}

	// 4. Verify unexposed port denied cleanly.
	denyFW, err := cA.AddVLANForward("tcp", "127.0.0.1:0", vipB, 9999)
	if err != nil {
		t.Fatalf("AddVLANForward deny: %v", err)
	}
	dc, err := net.DialTimeout("tcp", denyFW.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial denyFW: %v", err)
	}
	_ = dc.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, derr := dc.Read(ubuf[:1])
	_ = dc.Close()
	if derr == nil {
		t.Fatal("expected unexposed port to close immediately")
	}
	if cB.VLANRelayStats().DeniedCount < 1 {
		t.Fatalf("expected DeniedCount >= 1 on node B")
	}

	// 5. Speech counters and IsWhispering remain completely isolated.
	afterA := cA.TransportStats()
	afterB := cB.TransportStats()
	if afterA.PacketsSentSpeech != beforeA.PacketsSentSpeech || afterB.PacketsRecvSpeech != beforeB.PacketsRecvSpeech {
		t.Fatalf("Phase 2 relay/bench polluted speech counters")
	}
	if clA, ok := cB.Book().Client(idA); ok && clA.IsWhispering {
		t.Fatal("Phase 2 relay/bench must not mark sender IsWhispering")
	}

	// 6. Peer departure tears down active forwards automatically.
	srvA.PushCommand(fmt.Sprintf("notifyclientleftview cfid=1 ctid=0 reasonid=5 clid=%d", idB), false)
	waitCondition(t, 2*time.Second, func() bool {
		return len(cA.VLANRelayStats().Forwards) == 0 && len(cA.VLANStatus().Peers) == 0
	}, "peer left cleared VLAN peers and forwards")
}

type fakeClientTUN struct {
	name     string
	mu       sync.Mutex
	configs  []netip.Prefix
	inbound  chan []byte
	outbound chan []byte
	closed   bool
	closeCh  chan struct{}
}

func newFakeClientTUN(name string) *fakeClientTUN {
	return &fakeClientTUN{
		name:     name,
		inbound:  make(chan []byte, 16),
		outbound: make(chan []byte, 16),
		closeCh:  make(chan struct{}),
	}
}

func (f *fakeClientTUN) Name() string { return f.name }

func (f *fakeClientTUN) ReadPacket(buf []byte) (int, error) {
	select {
	case <-f.closeCh:
		return 0, io.EOF
	case pkt := <-f.inbound:
		return copy(buf, pkt), nil
	}
}

func (f *fakeClientTUN) WritePacket(pkt []byte) error {
	f.mu.Lock()
	closed := f.closed
	f.mu.Unlock()
	if closed {
		return io.EOF
	}
	select {
	case f.outbound <- append([]byte(nil), pkt...):
		return nil
	default:
		return errors.New("fake client TUN full")
	}
}

func (f *fakeClientTUN) ConfigureIPv4(prefix netip.Prefix, _ int) error {
	f.mu.Lock()
	f.configs = append(f.configs, prefix)
	f.mu.Unlock()
	return nil
}

func (f *fakeClientTUN) Close() error {
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		close(f.closeCh)
	}
	f.mu.Unlock()
	return nil
}

func makeTestIPv4UDP(src, dst netip.Addr, dstPort uint16, payload []byte) []byte {
	total := 28 + len(payload)
	pkt := make([]byte, total)
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], uint16(total))
	pkt[8] = 64
	pkt[9] = 17
	s4, d4 := src.As4(), dst.As4()
	copy(pkt[12:16], s4[:])
	copy(pkt[16:20], d4[:])
	binary.BigEndian.PutUint16(pkt[20:22], 50000)
	binary.BigEndian.PutUint16(pkt[22:24], dstPort)
	binary.BigEndian.PutUint16(pkt[24:26], uint16(8+len(payload)))
	copy(pkt[28:], payload)
	return pkt
}

func TestClientVLANTUNBridgeCoexistenceAndTeardownE2E(t *testing.T) {
	srvA := ts3mock.Start(t)
	defer srvA.Close()
	srvB := ts3mock.Start(t)
	defer srvB.Close()

	audioCfg := storage.DefaultSettings().Audio
	makeClient := func(srv *ts3mock.Server, nick string) *Client {
		t.Helper()
		c, err := New(Config{
			Address:                srv.Addr(),
			Nickname:               nick,
			MinSecurityLevel:       0,
			AllowCustomLicenseRoot: true,
			Reconnect:              ReconnectConfig{Enabled: Bool(false)},
			Voice: VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
				AudioSettings:   &audioCfg,
			},
			VLAN: VLANConfig{
				MTU:               vlan.FragMTU,
				AllowFrag:         true,
				GlobalPPS:         200,
				GlobalBytesPerSec: 256 * 1024,
			},
		})
		if err != nil {
			t.Fatalf("New %s: %v", nick, err)
		}
		return c
	}

	cA := makeClient(srvA, "TunNodeA")
	cB := makeClient(srvB, "TunNodeB")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := cA.Connect(ctx); err != nil {
		t.Fatalf("cA Connect: %v", err)
	}
	defer cA.Disconnect("tun e2e done")
	if err := cB.Connect(ctx); err != nil {
		t.Fatalf("cB Connect: %v", err)
	}
	defer cB.Disconnect("tun e2e done")

	const idA, idB = protocol.ClientId(41), protocol.ClientId(42)
	meA, _ := cA.Book().OwnClient()
	meB, _ := cB.Book().OwnClient()
	srvA.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=TunNodeB", idB, *meB.Uid), false)
	srvB.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=TunNodeA", idA, *meA.Uid), false)
	waitCondition(t, 2*time.Second, func() bool {
		_, okB := cA.Book().Client(idB)
		_, okA := cB.Book().Client(idA)
		return okA && okB
	}, "peers visible")

	uidA, uidB := string(*meA.Uid), string(*meB.Uid)
	srvA.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvB.PushPluginCmd(name, data, uint16(idA), "TunNodeA", uidA)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvA.PushPluginCmd(name, data, uint16(cA.OwnClientID()), "TunNodeA", uidA)
		}
	})
	srvB.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvA.PushPluginCmd(name, data, uint16(idB), "TunNodeB", uidB)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvB.PushPluginCmd(name, data, uint16(cB.OwnClientID()), "TunNodeB", uidB)
		}
	})
	relayWhisper := func(dstSrv *ts3mock.Server, fromID protocol.ClientId, flags uint8, encrypted bool, payload []byte) {
		c2s, err := vproto.DecodeC2SWhisper(payload, (flags&packet.FlagNewProtocol) != 0)
		if err != nil {
			return
		}
		s2c, err := vproto.S2CVoicePacket{
			VoiceID:  c2s.VoiceID,
			ClientID: fromID,
			Codec:    c2s.Codec,
			Data:     c2s.Data,
			Whisper:  true,
		}.Encode()
		if err != nil {
			return
		}
		dstSrv.PushVoice(packet.TypeVoiceWhisper, encrypted, s2c)
	}
	srvA.SetVoiceWhisperHandler(func(_ uint16, flags uint8, encrypted bool, payload []byte) {
		relayWhisper(srvB, idA, flags, encrypted, payload)
	})
	srvB.SetVoiceWhisperHandler(func(_ uint16, flags uint8, encrypted bool, payload []byte) {
		relayWhisper(srvA, idB, flags, encrypted, payload)
	})

	if err := cA.EnableVLAN(ctx); err != nil {
		t.Fatalf("cA EnableVLAN: %v", err)
	}
	if err := cB.EnableVLAN(ctx); err != nil {
		t.Fatalf("cB EnableVLAN: %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		stA, stB := cA.VLANStatus(), cB.VLANStatus()
		return len(stA.Peers) == 1 && stA.Peers[0].Established && stA.Peers[0].HasGroupKey &&
			len(stB.Peers) == 1 && stB.Peers[0].Established && stB.Peers[0].HasGroupKey
	}, "mutual handshake")

	devA := newFakeClientTUN("cliTunA")
	devB := newFakeClientTUN("cliTunB")
	tcfg := vlan.TUNConfig{MTU: vlan.DefaultMTU, BroadcastPorts: []uint16{4445}}
	if err := cA.startVLANTUNWithDevice(devA, tcfg); err != nil {
		t.Fatalf("cA startVLANTUNWithDevice: %v", err)
	}
	if err := cB.startVLANTUNWithDevice(devB, tcfg); err != nil {
		t.Fatalf("cB startVLANTUNWithDevice: %v", err)
	}
	// Verify AppRelay mux coexists with TUN without breaking PayloadIPv4 delivery.
	if err := cB.ExposeVLANPort("udp", 9002, vlan.RelayEchoTarget); err != nil {
		t.Fatalf("ExposeVLANPort coexist: %v", err)
	}

	vipA := netip.MustParseAddr(cA.VLANStatus().OwnVIP)
	vipB := netip.MustParseAddr(cB.VLANStatus().OwnVIP)

	// Unicast IPv4 A -> B
	uni := makeTestIPv4UDP(vipA, vipB, 7777, []byte("tun-uni-e2e"))
	devA.inbound <- uni
	select {
	case got := <-devB.outbound:
		if !bytes.Equal(got, uni) {
			t.Fatalf("unicast IPv4 mismatch: got %x want %x", got, uni)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for unicast IPv4 on cliTunB")
	}

	// Controlled broadcast A -> B on allowed port 4445
	bc := makeTestIPv4UDP(vipA, netip.MustParseAddr("255.255.255.255"), 4445, []byte("tun-bc-e2e"))
	devA.inbound <- bc
	select {
	case got := <-devB.outbound:
		if !bytes.Equal(got, bc) {
			t.Fatalf("broadcast IPv4 mismatch: got %x want %x", got, bc)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for broadcast IPv4 on cliTunB")
	}

	// DisableVLAN cleanly tears down TUN adapter.
	if err := cA.DisableVLAN(ctx); err != nil {
		t.Fatalf("DisableVLAN: %v", err)
	}
	if cA.VLANTUNStatus().Running {
		t.Fatal("expected TUN Running=false after DisableVLAN")
	}
	devA.mu.Lock()
	closed := devA.closed
	devA.mu.Unlock()
	if !closed {
		t.Fatal("expected fakeClientTUN closed on DisableVLAN")
	}
}

func TestClientVLANHardeningMaintenanceAndSigE2E(t *testing.T) {
	srvA := ts3mock.Start(t)
	defer srvA.Close()
	srvB := ts3mock.Start(t)
	defer srvB.Close()

	audioCfg := storage.DefaultSettings().Audio
	makeClient := func(srv *ts3mock.Server, nick string, jumbo bool) *Client {
		t.Helper()
		c, err := New(Config{
			Address:                srv.Addr(),
			Nickname:               nick,
			MinSecurityLevel:       0,
			AllowCustomLicenseRoot: true,
			Reconnect:              ReconnectConfig{Enabled: Bool(false)},
			Voice: VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
				AudioSettings:   &audioCfg,
			},
			VLAN: VLANConfig{
				MTU:               vlan.FragMTU,
				AllowFrag:         true,
				AllowJumbo:        jumbo,
				RekeyInterval:     250 * time.Millisecond,
				KeepaliveInterval: 120 * time.Millisecond,
				PeerTimeout:       600 * time.Millisecond,
			},
		})
		if err != nil {
			t.Fatalf("New %s: %v", nick, err)
		}
		return c
	}

	cA := makeClient(srvA, "HardA", true)
	cB := makeClient(srvB, "HardB", false)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := cA.Connect(ctx); err != nil {
		t.Fatalf("cA Connect: %v", err)
	}
	defer cA.Disconnect("hardening e2e done")
	if err := cB.Connect(ctx); err != nil {
		t.Fatalf("cB Connect: %v", err)
	}
	defer cB.Disconnect("hardening e2e done")

	const idA, idB = protocol.ClientId(51), protocol.ClientId(52)
	meA, _ := cA.Book().OwnClient()
	meB, _ := cB.Book().OwnClient()
	uidA, uidB := string(*meA.Uid), string(*meB.Uid)
	srvA.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=HardB", idB, uidB), false)
	srvB.PushCommand(fmt.Sprintf("notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=HardA", idA, uidA), false)
	waitCondition(t, 2*time.Second, func() bool {
		_, okB := cA.Book().Client(idB)
		_, okA := cB.Book().Client(idA)
		return okA && okB
	}, "peers visible")

	var bridgeMu sync.Mutex
	dropToA := false
	srvA.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		srvB.PushPluginCmd(name, data, uint16(idA), "HardA", uidA)
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvA.PushPluginCmd(name, data, uint16(cA.OwnClientID()), "HardA", uidA)
		}
	})
	srvB.SetPluginCmdHandler(func(_ uint16, name, data string, targetMode int, _ uint16) {
		bridgeMu.Lock()
		drop := dropToA
		bridgeMu.Unlock()
		if !drop {
			srvA.PushPluginCmd(name, data, uint16(idB), "HardB", uidB)
		}
		if targetMode == int(protocol.PluginTargetModeCurrentChannel) {
			srvB.PushPluginCmd(name, data, uint16(cB.OwnClientID()), "HardB", uidB)
		}
	})

	if err := cA.EnableVLAN(ctx); err != nil {
		t.Fatalf("cA EnableVLAN: %v", err)
	}
	if err := cB.EnableVLAN(ctx); err != nil {
		t.Fatalf("cB EnableVLAN: %v", err)
	}

	// Signed handshake succeeds, remote Jumbo capability accurately propagated,
	// background maintenance sends OpPing and triggers automatic RekeyInterval rotation.
	waitCondition(t, 3*time.Second, func() bool {
		stA, stB := cA.VLANStatus(), cB.VLANStatus()
		return len(stA.Peers) == 1 && !stA.Peers[0].Jumbo &&
			len(stB.Peers) == 1 && stB.Peers[0].Jumbo &&
			stA.SigErrors == 0 && stB.SigErrors == 0 &&
			stA.KeepalivesSent >= 1 && stA.RekeyCount >= 1 && stA.OwnEpoch >= 2
	}, "signed handshake, jumbo cap, keepalive, and auto-rekey")

	// Register a forward on cA targeting B, then silently drop B's traffic to simulate a ghost peer.
	if _, err := cA.AddVLANForward("tcp", "127.0.0.1:0", fmt.Sprintf("%d", idB), 9000); err != nil {
		t.Fatalf("AddVLANForward: %v", err)
	}
	bridgeMu.Lock()
	dropToA = true
	bridgeMu.Unlock()
	if err := cB.DisableVLAN(ctx); err != nil {
		t.Fatalf("cB DisableVLAN: %v", err)
	}

	waitCondition(t, 3*time.Second, func() bool {
		return cA.VLANStatus().ExpiredPeers >= 1 &&
			len(cA.VLANStatus().Peers) == 0 &&
			len(cA.VLANRelayStats().Forwards) == 0
	}, "ghost peer evicted and AppRelay forward cleaned up")
}
