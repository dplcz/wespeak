//go:build live && !android && !ios

package vlan_test

import (
	"context"
	"fmt"
	"log"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/packet"
	"ts3client/internal/vlan"
	"ts3client/protocol"
	"ts3client/transport"
	vproto "ts3client/voice/protocol"
)

type liveEndpoint struct {
	c       *client.Client
	evCh    <-chan client.Event
	unsub   func()
	pcCh    chan vlan.PluginCmdMsg
	done    chan struct{}
	seq     *vproto.VoiceSequence
}

func newLiveEndpoint(c *client.Client) *liveEndpoint {
	evCh, unsub := c.Subscribe(256)
	ep := &liveEndpoint{
		c:     c,
		evCh:  evCh,
		unsub: unsub,
		pcCh:  make(chan vlan.PluginCmdMsg, 128),
		done:  make(chan struct{}),
		seq:   vproto.NewVoiceSequence(1),
	}
	go func() {
		defer close(ep.pcCh)
		for {
			select {
			case ev, ok := <-evCh:
				if !ok {
					return
				}
				if pc, ok := ev.(client.PluginCommandEvent); ok {
					msg := vlan.PluginCmdMsg{
						Name:        pc.Name,
						Data:        pc.Data,
						InvokerID:   pc.InvokerID,
						InvokerName: pc.InvokerName,
						InvokerUID:  pc.InvokerUID,
						ReceivedAt:  pc.At,
					}
					select {
					case ep.pcCh <- msg:
					default:
					}
				}
			case <-ep.done:
				return
			}
		}
	}()
	return ep
}

func (e *liveEndpoint) close() {
	close(e.done)
	e.c.SetRawWhisperHandler(nil)
	e.unsub()
}

func (e *liveEndpoint) OwnClientID() protocol.ClientId { return e.c.OwnClientID() }

func (e *liveEndpoint) OwnUID() protocol.Uid {
	if me, ok := e.c.Book().OwnClient(); ok && me.Uid != nil {
		return *me.Uid
	}
	return ""
}

func (e *liveEndpoint) ChannelInfo() vlan.ProbeChannelInfo {
	me, ok := e.c.Book().OwnClient()
	if !ok {
		return vlan.ProbeChannelInfo{}
	}
	ch, ok := e.c.Book().Channel(me.Channel)
	if !ok {
		return vlan.ProbeChannelInfo{ID: me.Channel}
	}
	var q uint8
	if ch.CodecQuality != nil {
		q = *ch.CodecQuality
	}
	enc, _ := e.c.Book().IsChannelVoiceEncrypted(ch.Id)
	return vlan.ProbeChannelInfo{
		ID:        ch.Id,
		Name:      ch.Name,
		Codec:     uint8(ch.Codec),
		CodecName: ch.Codec.String(),
		Quality:   q,
		Encrypted: enc,
	}
}

func (e *liveEndpoint) PingRTT() time.Duration              { return e.c.PingRTT() }
func (e *liveEndpoint) PluginCmdEvents() <-chan vlan.PluginCmdMsg { return e.pcCh }

func (e *liveEndpoint) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	return e.c.SendMessageAndWait(ctx, &protocol.PluginCommandRequest{
		Name:           name,
		Data:           data,
		Target:         target,
		TargetClientId: targetClientID,
	})
}

func (e *liveEndpoint) SendWhisper(codec uint8, targetClientID protocol.ClientId, data []byte, encrypted bool) error {
	var buf [packet.MaxC2SPayload]byte
	n, np, err := (vproto.C2SWhisperPacket{
		VoiceID: e.seq.Next(),
		Codec:   protocol.Codec(codec),
		Target:  vproto.WhisperTarget{GroupMode: false, ClientIDs: []protocol.ClientId{targetClientID}},
		Data:    data,
	}).EncodeInto(buf[:])
	if err != nil {
		return err
	}
	_, err = e.c.SendRawWhisper(buf[:n], np, encrypted)
	return err
}

func (e *liveEndpoint) SetWhisperReceiver(fn func(vlan.WhisperRx)) {
	if fn == nil {
		e.c.SetRawWhisperHandler(nil)
		return
	}
	e.c.SetRawWhisperHandler(func(pkt transport.IncomingVoicePacket) bool {
		if len(pkt.Payload) < vproto.S2CVoiceHeaderSize {
			return false
		}
		fromID := protocol.ClientId(uint16(pkt.Payload[2])<<8 | uint16(pkt.Payload[3]))
		codec := pkt.Payload[4]
		data := pkt.Payload[vproto.S2CVoiceHeaderSize:]
		if len(data) == 0 {
			fn(vlan.WhisperRx{FromClientID: fromID, Codec: codec, Encrypted: pkt.Encrypted, ReceivedAt: pkt.ReceivedAt, IsEOS: true})
			return false
		}
		if len(data) < 4 || data[0] != 'W' || data[1] != 'V' || data[2] != 'P' || data[3] != '0' {
			return false
		}
		fn(vlan.WhisperRx{FromClientID: fromID, Codec: codec, Data: data, Encrypted: pkt.Encrypted, ReceivedAt: pkt.ReceivedAt})
		return true
	})
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s", string(p))
	return len(p), nil
}

// TestLivePhase0Probe runs the FEAT-029 Phase 0 black-box probe against a self-hosted TS3 server
// configured via environment variables or gitignored .env.local (TS3_TEST_ADDR, etc.).
// Never logs server addresses, passwords, or tokens.
func TestLivePhase0Probe(t *testing.T) {
	env, err := vlan.MergeLiveEnv("../../.env.local")
	if err != nil {
		t.Fatalf("MergeLiveEnv: %v", err)
	}
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nickTX := env["TS3_TEST_NICK"]
	if nickTX == "" {
		nickTX = "WeSpeakProbeTX"
	} else {
		nickTX += "_vtx"
	}
	nickRX := env["TS3_TEST_NICK_RX"]
	if nickRX == "" {
		nickRX = "WeSpeakProbeRX"
	}

	makeBot := func(nick string) *client.Client {
		c, err := client.New(client.Config{
			Address:          addr,
			Nickname:         nick,
			ServerPassword:   env["TS3_TEST_PASSWORD"],
			DefaultChannel:   env["TS3_TEST_CHANNEL"],
			ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
			MinSecurityLevel: 8,
			ConnectTimeout:   15 * time.Second,
			Logger:           log.New(testWriter{t}, "", 0),
			AutoSubscribeAll: client.Bool(true),
			Reconnect:        client.ReconnectConfig{Enabled: client.Bool(false)},
			Voice: client.VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
			},
		})
		if err != nil {
			t.Fatalf("client.New(%s): %v", nick, err)
		}
		return c
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	botTX := makeBot(nickTX)
	if err := botTX.Connect(ctx); err != nil {
		t.Fatalf("botTX Connect: %v", err)
	}
	defer botTX.Disconnect("phase0 probe done")

	botRX := makeBot(nickRX)
	if err := botRX.Connect(ctx); err != nil {
		t.Fatalf("botRX Connect: %v", err)
	}
	defer botRX.Disconnect("phase0 probe done")

	if chName := env["TS3_TEST_ENCRYPTED_CHANNEL"]; chName != "" {
		if _, err := botTX.JoinChannelByName(ctx, chName, env["TS3_TEST_CHANNEL_PASSWORD"]); err != nil {
			t.Logf("warning: botTX JoinChannelByName(%q): %v", chName, err)
		} else if _, err := botRX.JoinChannelByName(ctx, chName, env["TS3_TEST_CHANNEL_PASSWORD"]); err != nil {
			t.Logf("warning: botRX JoinChannelByName(%q): %v", chName, err)
		}
	}

	_ = botTX.SetAudioHardware(ctx, true, true)
	_ = botRX.SetAudioHardware(ctx, true, true)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, okA := botRX.Book().Client(botTX.OwnClientID())
		_, okB := botTX.Book().Client(botRX.OwnClientID())
		if okA && okB {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	epTX := newLiveEndpoint(botTX)
	defer epTX.close()
	epRX := newLiveEndpoint(botRX)
	defer epRX.close()

	report, err := vlan.RunPhase0Probe(ctx, epTX, epRX, vlan.DefaultProbeConfig())
	if report != nil {
		t.Logf("\n%s", vlan.FormatProbeReport(report))
	}
	if err != nil {
		t.Fatalf("RunPhase0Probe: %v", fmt.Errorf("%w", err))
	}
}
