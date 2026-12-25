//go:build !android && !ios

package client

import (
	"bytes"
	"context"
	"fmt"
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
