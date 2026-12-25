//go:build !android && !ios

package main

import (
	"context"
	"time"

	"ts3client/client"
	"ts3client/internal/packet"
	"ts3client/internal/vlan"
	"ts3client/protocol"
	"ts3client/transport"
	vproto "ts3client/voice/protocol"
)

type clientEndpoint struct {
	c     *client.Client
	evCh  <-chan client.Event
	unsub func()
	pcCh  chan vlan.PluginCmdMsg
	done  chan struct{}
	seq   *vproto.VoiceSequence
}

func newClientEndpoint(c *client.Client) *clientEndpoint {
	evCh, unsub := c.Subscribe(256)
	ep := &clientEndpoint{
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

func (e *clientEndpoint) close() {
	close(e.done)
	e.c.SetRawWhisperHandler(nil)
	e.unsub()
}

func (e *clientEndpoint) OwnClientID() protocol.ClientId { return e.c.OwnClientID() }

func (e *clientEndpoint) OwnUID() protocol.Uid {
	if me, ok := e.c.Book().OwnClient(); ok && me.Uid != nil {
		return *me.Uid
	}
	return ""
}

func (e *clientEndpoint) ChannelInfo() vlan.ProbeChannelInfo {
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

func (e *clientEndpoint) PingRTT() time.Duration                    { return e.c.PingRTT() }
func (e *clientEndpoint) PluginCmdEvents() <-chan vlan.PluginCmdMsg { return e.pcCh }

func (e *clientEndpoint) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	return e.c.SendMessageAndWait(ctx, &protocol.PluginCommandRequest{
		Name:           name,
		Data:           data,
		Target:         target,
		TargetClientId: targetClientID,
	})
}

func (e *clientEndpoint) SendWhisper(codec uint8, targetClientID protocol.ClientId, data []byte, encrypted bool) error {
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

func (e *clientEndpoint) SetWhisperReceiver(fn func(vlan.WhisperRx)) {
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
