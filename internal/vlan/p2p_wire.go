//go:build !android && !ios

package vlan

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
)

var (
	// WVP1Magic identifies FEAT-031 P2P control/probe/keepalive/PMTUD packets.
	WVP1Magic = [4]byte{'W', 'V', 'P', '1'}
	// WVL1Magic identifies FEAT-029 encrypted VLAN data frames.
	WVL1Magic = [4]byte{'W', 'V', 'L', '1'}
	// WVS1Magic identifies FEAT-030 encrypted screen-share media frames.
	WVS1Magic = [4]byte{'W', 'V', 'S', '1'}
)

const (
	WVP1Version uint8 = 0x01

	WVP1FlagUseCandidate uint8 = 0x04

	WVP1TypeProbe        uint8 = 0x01
	WVP1TypeProbeAck     uint8 = 0x02
	WVP1TypeNominate     uint8 = 0x03
	WVP1TypeKeepalive    uint8 = 0x04
	WVP1TypeKeepaliveAck uint8 = 0x05
	WVP1TypePMTUDProbe   uint8 = 0x06
	WVP1TypePMTUDAck     uint8 = 0x07
	WVP1TypeClose        uint8 = 0x08

	WVP1HeaderSize = 18
	WVP1MACSize    = 16
	WVP1MinSize    = WVP1HeaderSize + WVP1MACSize // 34 B

	WVP1FloorMTU           = 1200 // safe initial UDP payload floor
	WVP1ProbeMTU           = 1320 // PLPMTUD upgrade probe UDP payload
	WVP1PromotedMaxPayload = 1306 // carries full 1280B IPv4 + 10B WVL1 + 16B GCM tag
	WVP1PMTUDAckSize       = 36   // fixed 36 B reply (<0.03x amplification)
	WVP1MinWVS1Size        = 40   // 14B AAD + 10B inner header + 16B GCM tag
)

// IsWVP1Packet reports whether b has the WVP1 magic and minimum 34-byte size.
func IsWVP1Packet(b []byte) bool {
	return len(b) >= WVP1MinSize && b[0] == 'W' && b[1] == 'V' && b[2] == 'P' && b[3] == '1'
}

// IsWVS1Packet reports whether b has the WVS1 magic and minimum 40-byte size.
func IsWVS1Packet(b []byte) bool {
	return len(b) >= WVP1MinWVS1Size && b[0] == 'W' && b[1] == 'V' && b[2] == 'S' && b[3] == '1'
}

// WVP1Header holds the decoded 18-byte Big-Endian WVP1 prefix.
type WVP1Header struct {
	Type   uint8
	Flags  uint8
	ConnID uint32
	Seq    uint64 // Nonce for PROBE/PROBE_ACK; monotonic sequence for other packet types
}

// ParseWVP1ConnID extracts the target 32-bit ConnID without allocating or authenticating.
func ParseWVP1ConnID(pkt []byte) (uint32, bool) {
	if !IsWVP1Packet(pkt) {
		return 0, false
	}
	return binary.BigEndian.Uint32(pkt[6:10]), true
}

// EncodeWVP1 seals a WVP1 packet (header + body + truncated HMAC-SHA256-16).
func EncodeWVP1(dst []byte, macKey [GroupKeySize]byte, hdr WVP1Header, body []byte) []byte {
	total := WVP1HeaderSize + len(body) + WVP1MACSize
	var out []byte
	if cap(dst) >= total {
		out = dst[:total]
	} else {
		out = make([]byte, total)
	}
	copy(out[0:4], WVP1Magic[:])
	out[4] = hdr.Type
	out[5] = (hdr.Flags &^ 0x03) | WVP1Version
	binary.BigEndian.PutUint32(out[6:10], hdr.ConnID)
	binary.BigEndian.PutUint64(out[10:18], hdr.Seq)
	copy(out[18:18+len(body)], body)
	mac := hmac.New(sha256.New, macKey[:])
	mac.Write(out[:18+len(body)])
	var sum [32]byte
	mac.Sum(sum[:0])
	copy(out[18+len(body):total], sum[:WVP1MACSize])
	return out
}

// DecodeAndVerifyWVP1 checks magic, version, reserved flags, and constant-time HMAC-SHA256-16.
// Returns header and body slice referencing pkt.
func DecodeAndVerifyWVP1(pkt []byte, macKey [GroupKeySize]byte) (WVP1Header, []byte, error) {
	if !IsWVP1Packet(pkt) {
		return WVP1Header{}, nil, errors.New("wvp1: invalid magic or length")
	}
	if pkt[5]&0x03 != WVP1Version {
		return WVP1Header{}, nil, fmt.Errorf("wvp1: unsupported version %d", pkt[5]&0x03)
	}
	if pkt[5]&0xF8 != 0 {
		return WVP1Header{}, nil, errors.New("wvp1: reserved flag bits non-zero")
	}
	macStart := len(pkt) - WVP1MACSize
	mac := hmac.New(sha256.New, macKey[:])
	mac.Write(pkt[:macStart])
	var sum [32]byte
	mac.Sum(sum[:0])
	if !hmac.Equal(sum[:WVP1MACSize], pkt[macStart:]) {
		return WVP1Header{}, nil, errors.New("wvp1: HMAC mismatch")
	}
	hdr := WVP1Header{
		Type:   pkt[4],
		Flags:  pkt[5],
		ConnID: binary.BigEndian.Uint32(pkt[6:10]),
		Seq:    binary.BigEndian.Uint64(pkt[10:18]),
	}
	return hdr, pkt[WVP1HeaderSize:macStart], nil
}

// EncodeWVP1Probe builds a 42-byte WVP1 PROBE packet.
func EncodeWVP1Probe(dst []byte, macKey [GroupKeySize]byte, connID uint32, nonce uint64, candPrio uint32, txMs uint32, useCandidate bool) []byte {
	var body [8]byte
	binary.BigEndian.PutUint32(body[0:4], candPrio)
	binary.BigEndian.PutUint32(body[4:8], txMs)
	var flg uint8
	if useCandidate {
		flg = WVP1FlagUseCandidate
	}
	return EncodeWVP1(dst, macKey, WVP1Header{Type: WVP1TypeProbe, Flags: flg, ConnID: connID, Seq: nonce}, body[:])
}

// EncodeWVP1ProbeAck builds a 45-byte (IPv4) or 57-byte (IPv6) WVP1 PROBE_ACK packet.
func EncodeWVP1ProbeAck(dst []byte, macKey [GroupKeySize]byte, connID uint32, echoNonce uint64, echoTxMs uint32, obs netip.AddrPort) []byte {
	ip := obs.Addr().Unmap()
	var bodyBuf [23]byte
	binary.BigEndian.PutUint32(bodyBuf[0:4], echoTxMs)
	if ip.Is4() {
		bodyBuf[4] = 4
		binary.BigEndian.PutUint16(bodyBuf[5:7], obs.Port())
		b4 := ip.As4()
		copy(bodyBuf[7:11], b4[:])
		return EncodeWVP1(dst, macKey, WVP1Header{Type: WVP1TypeProbeAck, ConnID: connID, Seq: echoNonce}, bodyBuf[:11])
	}
	bodyBuf[4] = 6
	binary.BigEndian.PutUint16(bodyBuf[5:7], obs.Port())
	b16 := ip.As16()
	copy(bodyBuf[7:23], b16[:])
	return EncodeWVP1(dst, macKey, WVP1Header{Type: WVP1TypeProbeAck, ConnID: connID, Seq: echoNonce}, bodyBuf[:23])
}

// ParseWVP1ProbeAck decodes echoTxMs and observed AddrPort from a verified PROBE_ACK body.
func ParseWVP1ProbeAck(body []byte) (echoTxMs uint32, obs netip.AddrPort, ok bool) {
	if len(body) < 11 {
		return 0, netip.AddrPort{}, false
	}
	echoTxMs = binary.BigEndian.Uint32(body[0:4])
	fam := body[4]
	port := binary.BigEndian.Uint16(body[5:7])
	switch fam {
	case 4:
		if len(body) != 11 {
			return 0, netip.AddrPort{}, false
		}
		var b4 [4]byte
		copy(b4[:], body[7:11])
		return echoTxMs, netip.AddrPortFrom(netip.AddrFrom4(b4), port), true
	case 6:
		if len(body) != 23 {
			return 0, netip.AddrPort{}, false
		}
		var b16 [16]byte
		copy(b16[:], body[7:23])
		return echoTxMs, netip.AddrPortFrom(netip.AddrFrom16(b16).Unmap(), port), true
	default:
		return 0, netip.AddrPort{}, false
	}
}

// EncodeWVP1Nominate builds a 40-byte WVP1 NOMINATE packet.
func EncodeWVP1Nominate(dst []byte, macKey [GroupKeySize]byte, connID uint32, seq uint64, pathGen uint32, baseMTU uint16) []byte {
	var body [6]byte
	binary.BigEndian.PutUint32(body[0:4], pathGen)
	binary.BigEndian.PutUint16(body[4:6], baseMTU)
	return EncodeWVP1(dst, macKey, WVP1Header{Type: WVP1TypeNominate, Flags: WVP1FlagUseCandidate, ConnID: connID, Seq: seq}, body[:])
}

// EncodeWVP1Keepalive builds a 38-byte WVP1 KEEPALIVE or KEEPALIVE_ACK packet.
func EncodeWVP1Keepalive(dst []byte, macKey [GroupKeySize]byte, connID uint32, seq uint64, txMs uint32, isAck bool) []byte {
	var body [4]byte
	binary.BigEndian.PutUint32(body[0:4], txMs)
	typ := WVP1TypeKeepalive
	if isAck {
		typ = WVP1TypeKeepaliveAck
	}
	return EncodeWVP1(dst, macKey, WVP1Header{Type: typ, ConnID: connID, Seq: seq}, body[:])
}

// EncodeWVP1PMTUDProbe builds a zero-padded PMTUD_PROBE of exact probeSize bytes (e.g. 1200 or 1320).
func EncodeWVP1PMTUDProbe(macKey [GroupKeySize]byte, connID uint32, seq uint64, probeSize int) ([]byte, error) {
	if probeSize < WVP1PMTUDAckSize || probeSize > 1472 {
		return nil, fmt.Errorf("wvp1: invalid PMTUD probe size %d", probeSize)
	}
	bodyLen := probeSize - WVP1HeaderSize - WVP1MACSize
	body := make([]byte, bodyLen)
	binary.BigEndian.PutUint16(body[0:2], uint16(probeSize))
	return EncodeWVP1(nil, macKey, WVP1Header{Type: WVP1TypePMTUDProbe, ConnID: connID, Seq: seq}, body), nil
}

// EncodeWVP1PMTUDAck builds a strictly 36-byte PMTUD_ACK (anti-amplification < 0.03x).
func EncodeWVP1PMTUDAck(dst []byte, macKey [GroupKeySize]byte, connID uint32, seq uint64, ackedSize uint16) []byte {
	var body [2]byte
	binary.BigEndian.PutUint16(body[0:2], ackedSize)
	return EncodeWVP1(dst, macKey, WVP1Header{Type: WVP1TypePMTUDAck, ConnID: connID, Seq: seq}, body[:])
}

// EncodeWVP1Close builds a 35-byte WVP1 CLOSE packet.
func EncodeWVP1Close(dst []byte, macKey [GroupKeySize]byte, connID uint32, seq uint64, reason uint8) []byte {
	body := [1]byte{reason}
	return EncodeWVP1(dst, macKey, WVP1Header{Type: WVP1TypeClose, ConnID: connID, Seq: seq}, body[:])
}

// ReplayWindow64 is a 64-bit sliding anti-replay window for monotonic uint64 WVP1 control sequences.
type ReplayWindow64 struct {
	mu          sync.Mutex
	initialized bool
	maxSeq      uint64
	bitmap      uint64
}

// CheckAndCommit verifies seq is fresh and records it atomically (call after HMAC verification).
func (w *ReplayWindow64) CheckAndCommit(seq uint64) bool {
	if seq == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.initialized {
		w.initialized = true
		w.maxSeq = seq
		w.bitmap = 1
		return true
	}
	if seq > w.maxSeq {
		shift := seq - w.maxSeq
		if shift >= 64 {
			w.bitmap = 1
		} else {
			w.bitmap = (w.bitmap << shift) | 1
		}
		w.maxSeq = seq
		return true
	}
	diff := w.maxSeq - seq
	if diff >= 64 {
		return false
	}
	bit := uint64(1) << diff
	if w.bitmap&bit != 0 {
		return false
	}
	w.bitmap |= bit
	return true
}

// Reset clears the window.
func (w *ReplayWindow64) Reset() {
	w.mu.Lock()
	w.initialized = false
	w.maxSeq = 0
	w.bitmap = 0
	w.mu.Unlock()
}
