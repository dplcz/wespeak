//go:build !android && !ios

package vlan

import (
	"errors"
	"fmt"

	"ts3client/internal/packet"
	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

// DataPlane abstracts the underlying packet relay so VoiceWhisper(NP=0) can later
// be replaced by a standalone UDP/QUIC relay without changing control or crypto layers.
type DataPlane interface {
	// MaxPayload returns the maximum WVL1 wire frame size (including header and GCM tag)
	// that can be sent in one datagram to targets.
	MaxPayload(targets []protocol.ClientId) int
	// Send transmits an already-framed WVL1 byte slice to whitelisted targets (len >= 1).
	Send(targets []protocol.ClientId, frame []byte) error
	// Close releases underlying data-plane resources.
	Close() error
}

// WhisperDataPlane implements DataPlane over TS3 VoiceWhisper(NP=0).
// Per Phase 0 empirical findings, only CodecOpusVoice(4) and CodecOpusMusic(5) are accepted
// by ts3server; all other Codec values are 100% dropped.
type WhisperDataPlane struct {
	sendFn      func(payload []byte, newProtocol bool, encrypted bool) (uint16, error)
	codecFn     func() protocol.Codec
	encryptedFn func() bool
	seq         *vproto.VoiceSequence
}

// NewWhisperDataPlane constructs a DataPlane backed by a TS3 raw whisper sender.
func NewWhisperDataPlane(
	sendFn func(payload []byte, newProtocol bool, encrypted bool) (uint16, error),
	codecFn func() protocol.Codec,
	encryptedFn func() bool,
) *WhisperDataPlane {
	return &WhisperDataPlane{
		sendFn:      sendFn,
		codecFn:     codecFn,
		encryptedFn: encryptedFn,
		seq:         vproto.NewVoiceSequence(1),
	}
}

func legalWhisperCodec(c protocol.Codec) protocol.Codec {
	if c == protocol.CodecOpusVoice || c == protocol.CodecOpusMusic {
		return c
	}
	return protocol.CodecOpusVoice
}

// MaxPayload returns 487 - (5 + 2*len(targets)), or 0 when targets is empty or oversized.
func (w *WhisperDataPlane) MaxPayload(targets []protocol.ClientId) int {
	if len(targets) == 0 || len(targets) > HardMaxNodes-1 {
		return 0
	}
	rem := packet.MaxC2SPayload - (vproto.C2SWhisperDirectBaseHeaderSize + 2*len(targets))
	if rem < 0 {
		return 0
	}
	return rem
}

// Send encodes a C2S VoiceWhisper(NP=0) datagram into a stack buffer and transmits it.
func (w *WhisperDataPlane) Send(targets []protocol.ClientId, frame []byte) error {
	if w == nil || w.sendFn == nil {
		return errors.New("vlan: whisper dataplane unavailable")
	}
	if len(targets) == 0 {
		return errors.New("vlan: whisper target list is empty")
	}
	if len(frame) < MinFrameSize {
		return fmt.Errorf("%w: frame %dB < min %dB (refusing empty EOS)", ErrInvalidFrame, len(frame), MinFrameSize)
	}
	maxData := w.MaxPayload(targets)
	if maxData == 0 || len(frame) > maxData {
		return fmt.Errorf("%w: frame %dB > max %dB for %d targets", ErrPayloadTooLarge, len(frame), maxData, len(targets))
	}

	codec := protocol.CodecOpusVoice
	if w.codecFn != nil {
		codec = legalWhisperCodec(w.codecFn())
	}
	encrypted := false
	if w.encryptedFn != nil {
		encrypted = w.encryptedFn()
	}

	var buf [packet.MaxC2SPayload]byte
	n, np, err := (vproto.C2SWhisperPacket{
		VoiceID: w.seq.Next(),
		Codec:   codec,
		Target: vproto.WhisperTarget{
			GroupMode: false,
			ClientIDs: targets,
		},
		Data: frame,
	}).EncodeInto(buf[:])
	if err != nil {
		return err
	}
	_, err = w.sendFn(buf[:n], np, encrypted)
	return err
}

// Close is a no-op because transport ownership stays with the TS3 Client.
func (w *WhisperDataPlane) Close() error { return nil }
