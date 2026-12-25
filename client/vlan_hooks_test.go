package client

import (
	"context"
	"testing"
	"time"

	"ts3client/internal/packet"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/transport"
	vproto "ts3client/voice/protocol"
)

func TestClientPluginCommandEventAndRawWhisperHooks(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()

	audioCfg := storage.DefaultSettings().Audio
	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "VLANHookBot",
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
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	evCh, unsub := c.Subscribe(64)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Disconnect("vlan hook test done")

	// 1. PluginCommandEvent including optional invoker fields omitted (nil safety).
	srv.pushCmd("notifyplugincmd name=wespeak.vlan.v1 data={\"op\":\"ping\"}", false)
	var gotMinimal *PluginCommandEvent
	deadline := time.After(2 * time.Second)
	for gotMinimal == nil {
		select {
		case ev := <-evCh:
			if pc, ok := ev.(PluginCommandEvent); ok {
				cp := pc
				gotMinimal = &cp
			}
		case <-deadline:
			t.Fatal("timed out waiting for minimal PluginCommandEvent")
		}
	}
	if gotMinimal.Name != "wespeak.vlan.v1" || gotMinimal.InvokerID != nil || gotMinimal.InvokerUID != nil {
		t.Fatalf("unexpected minimal PluginCommandEvent: %+v", gotMinimal)
	}

	srv.pushCmd("notifyplugincmd name=wespeak.vlan.v1 data=hello invokerid=9 invokername=Peer invokeruid=uid-peer", false)
	var gotFull *PluginCommandEvent
	deadline = time.After(2 * time.Second)
	for gotFull == nil {
		select {
		case ev := <-evCh:
			if pc, ok := ev.(PluginCommandEvent); ok {
				cp := pc
				gotFull = &cp
			}
		case <-deadline:
			t.Fatal("timed out waiting for full PluginCommandEvent")
		}
	}
	if gotFull.InvokerID == nil || *gotFull.InvokerID != 9 || gotFull.InvokerUID == nil || *gotFull.InvokerUID != "uid-peer" {
		t.Fatalf("unexpected full PluginCommandEvent: %+v", gotFull)
	}

	// 2. Raw whisper handler intercepts WVP0 payloads without flipping Book.IsWhispering.
	gotRaw := make(chan []byte, 1)
	c.SetRawWhisperHandler(func(pkt transport.IncomingVoicePacket) bool {
		sv, err := vproto.DecodeS2CVoice(pkt.Payload, true)
		if err != nil {
			return false
		}
		if len(sv.Data) >= 4 && string(sv.Data[:4]) == "WVP0" {
			gotRaw <- append([]byte(nil), sv.Data...)
			return true
		}
		return false
	})

	rawPayload := []byte{'W', 'V', 'P', '0', 0x00, 0xFF, 0x01, 0x02}
	s2c, err := vproto.S2CVoicePacket{
		VoiceID:  7,
		ClientID: 9,
		Codec:    protocol.CodecOpusVoice,
		Data:     rawPayload,
		Whisper:  true,
	}.Encode()
	if err != nil {
		t.Fatalf("S2CVoicePacket.Encode: %v", err)
	}
	srv.pushVoice(packet.TypeVoiceWhisper, false, s2c)

	select {
	case b := <-gotRaw:
		if string(b) != string(rawPayload) {
			t.Fatalf("raw whisper mismatch: got %x want %x", b, rawPayload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for intercepted raw whisper")
	}

	time.Sleep(50 * time.Millisecond)
	if cl, ok := c.Book().Client(9); ok && cl.IsWhispering {
		t.Fatalf("expected consumed raw whisper not to mark client 9 whispering")
	}

	// 3. SendRawWhisper sends an NP=0 whisper datagram directly.
	c2s, np, err := vproto.C2SWhisperPacket{
		VoiceID: 1,
		Codec:   protocol.CodecOpusVoice,
		Target:  vproto.WhisperTarget{GroupMode: false, ClientIDs: []protocol.ClientId{9}},
		Data:    rawPayload,
	}.Encode()
	if err != nil {
		t.Fatalf("C2SWhisperPacket.Encode: %v", err)
	}
	if np {
		t.Fatal("expected NP=0 whisper")
	}
	if _, err := c.SendRawWhisper(c2s, np, false); err != nil {
		t.Fatalf("SendRawWhisper: %v", err)
	}
}
