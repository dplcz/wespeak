//go:build !android && !ios

package vlan

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"

	"ts3client/internal/packet"
	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

const (
	// JumboWhisperWireSize is the opt-in experimental UDP datagram ceiling (below 1472 B Ethernet UDP limit).
	JumboWhisperWireSize = 1400
	// JumboWhisperMaxPayload is JumboWhisperWireSize minus the 13-byte TS3 C2S header (1387 B).
	JumboWhisperMaxPayload = JumboWhisperWireSize - packet.C2SHeaderSize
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

// PathAwareDataPlane is an optional extension implemented by HybridDataPlane so Manager
// can apply path-specific rate limits and voice-yield rules without changing DataPlane.
type PathAwareDataPlane interface {
	// IsDirect reports whether every target in targets is currently routed over P2P direct UDP.
	IsDirect(targets []protocol.ClientId) bool
}

// JumboAwareDataPlane is an optional extension implemented by WhisperDataPlane (and HybridDataPlane)
// so higher layers can query whether experimental >500B VoiceWhisper(NP=0) frames are enabled.
type JumboAwareDataPlane interface {
	IsJumbo() bool
}

// WhisperDataPlane implements DataPlane over TS3 VoiceWhisper(NP=0).
// Per Phase 0 empirical findings, only CodecOpusVoice(4) and CodecOpusMusic(5) are accepted
// by ts3server; all other Codec values are 100% dropped.
type WhisperDataPlane struct {
	sendFn      func(payload []byte, newProtocol bool, encrypted bool) (uint16, error)
	codecFn     func() protocol.Codec
	encryptedFn func() bool
	seq         *vproto.VoiceSequence
	jumbo       atomic.Bool
}

// SetJumbo enables or disables opt-in experimental >500B VoiceWhisper(NP=0) frames (capped at 1400 B UDP).
func (w *WhisperDataPlane) SetJumbo(enabled bool) {
	if w != nil {
		w.jumbo.Store(enabled)
	}
}

// IsJumbo reports whether opt-in experimental >500B VoiceWhisper(NP=0) frames are enabled.
func (w *WhisperDataPlane) IsJumbo() bool {
	return w != nil && w.jumbo.Load()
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

// MaxPayload returns the max WVL1 wire bytes for targets:
// standard 487 - (5 + 2*len(targets)), or 1387 - (5 + 2*len(targets)) when experimental jumbo is enabled.
func (w *WhisperDataPlane) MaxPayload(targets []protocol.ClientId) int {
	if len(targets) == 0 || len(targets) > HardMaxNodes-1 {
		return 0
	}
	base := packet.MaxC2SPayload
	if w != nil && w.jumbo.Load() {
		base = JumboWhisperMaxPayload
	}
	rem := base - (vproto.C2SWhisperDirectBaseHeaderSize + 2*len(targets))
	if rem < 0 {
		return 0
	}
	return rem
}

// Send encodes a C2S VoiceWhisper(NP=0) datagram and transmits it.
// Packets within the official 500 B TS3 limit use the stack buffer and vproto.C2SWhisperPacket;
// opt-in jumbo frames (<= 1400 B UDP) bypass vproto's 487 B guard without altering voice paths.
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

	stdMax := packet.MaxC2SPayload - (vproto.C2SWhisperDirectBaseHeaderSize + 2*len(targets))
	if len(frame) <= stdMax {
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

	// Experimental jumbo NP=0 encoding: VId(2) + Codec(1) + N(1=0) + M(1) + ClientId[M] + frame.
	hdrLen := vproto.C2SWhisperDirectBaseHeaderSize + 2*len(targets)
	buf := make([]byte, hdrLen+len(frame))
	binary.BigEndian.PutUint16(buf[0:2], w.seq.Next())
	buf[2] = byte(codec)
	buf[3] = 0
	buf[4] = byte(len(targets))
	off := 5
	for _, clid := range targets {
		binary.BigEndian.PutUint16(buf[off:off+2], uint16(clid))
		off += 2
	}
	copy(buf[off:], frame)
	_, err := w.sendFn(buf, false, encrypted)
	return err
}

// Close is a no-op because transport ownership stays with the TS3 Client.
func (w *WhisperDataPlane) Close() error { return nil }
