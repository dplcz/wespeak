package packet

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Packet size limits per ts3protocol.md §1.1.
const (
	MaxPacketSize = 500
	C2SHeaderSize = 13 // MAC(8) + PId(2) + CId(2) + PT(1)
	S2CHeaderSize = 11 // MAC(8) + PId(2) + PT(1)
	MaxC2SPayload = MaxPacketSize - C2SHeaderSize
	MaxS2CPayload = MaxPacketSize - S2CHeaderSize

	InitPacketID  uint16 = 101
	TS3EpochStart int64  = 1356998400 // 2013-01-01 00:00:00 UTC
)

// InitMAC is the literal 8-byte MAC used on all Init1 packets ("TS3INIT1").
var InitMAC = [8]byte{'T', 'S', '3', 'I', 'N', 'I', 'T', '1'}

// PacketType is the lower 4 bits of the PT byte (ts3protocol.md §1.2).
type PacketType uint8

const (
	TypeVoice        PacketType = 0x00
	TypeVoiceWhisper PacketType = 0x01
	TypeCommand      PacketType = 0x02
	TypeCommandLow   PacketType = 0x03
	TypePing         PacketType = 0x04
	TypePong         PacketType = 0x05
	TypeAck          PacketType = 0x06
	TypeAckLow       PacketType = 0x07
	TypeInit         PacketType = 0x08
)

func (t PacketType) String() string {
	switch t {
	case TypeVoice:
		return "Voice"
	case TypeVoiceWhisper:
		return "VoiceWhisper"
	case TypeCommand:
		return "Command"
	case TypeCommandLow:
		return "CommandLow"
	case TypePing:
		return "Ping"
	case TypePong:
		return "Pong"
	case TypeAck:
		return "Ack"
	case TypeAckLow:
		return "AckLow"
	case TypeInit:
		return "Init"
	default:
		return fmt.Sprintf("Unknown(0x%02x)", uint8(t))
	}
}

// Packet flags in the upper 4 bits of the PT byte (ts3protocol.md §1.3).
const (
	FlagUnencrypted uint8 = 0x80
	FlagCompressed  uint8 = 0x40
	FlagNewProtocol uint8 = 0x20
	FlagFragmented  uint8 = 0x10
)

// VersionTimestamp encodes a client build Unix timestamp for Init0/2/4 packets.
func VersionTimestamp(unixBuild int64) uint32 {
	if unixBuild <= TS3EpochStart {
		return 0
	}
	return uint32(unixBuild - TS3EpochStart)
}

// C2SHeader represents the 13-byte Client->Server packet header.
type C2SHeader struct {
	MAC   [8]byte
	PId   uint16
	CId   uint16
	Flags uint8
	Type  PacketType
}

// PT returns the combined Flags|Type byte.
func (h C2SHeader) PT() byte {
	return (h.Flags & 0xF0) | (uint8(h.Type) & 0x0F)
}

// Meta returns the 5-byte EAX Associated Data (PId + CId + PT).
func (h C2SHeader) Meta() [5]byte {
	var m [5]byte
	binary.BigEndian.PutUint16(m[0:2], h.PId)
	binary.BigEndian.PutUint16(m[2:4], h.CId)
	m[4] = h.PT()
	return m
}

// WriteTo writes the 13-byte C2S header into dst[:C2SHeaderSize].
// The caller must ensure len(dst) >= C2SHeaderSize.
func (h C2SHeader) WriteTo(dst []byte) {
	copy(dst[0:8], h.MAC[:])
	binary.BigEndian.PutUint16(dst[8:10], h.PId)
	binary.BigEndian.PutUint16(dst[10:12], h.CId)
	dst[12] = h.PT()
}

// EncodeTo serializes header + payload into dst, reusing dst when cap(dst) is sufficient.
// Safe when payload already starts at dst[C2SHeaderSize:].
func (h C2SHeader) EncodeTo(dst, payload []byte) []byte {
	n := C2SHeaderSize + len(payload)
	if cap(dst) < n {
		dst = make([]byte, n)
	} else {
		dst = dst[:n]
	}
	h.WriteTo(dst)
	if len(payload) > 0 && &dst[C2SHeaderSize] != &payload[0] {
		copy(dst[C2SHeaderSize:], payload)
	}
	return dst
}

// Encode serializes header + payload into a complete UDP datagram.
func (h C2SHeader) Encode(payload []byte) []byte {
	return h.EncodeTo(nil, payload)
}

// S2CPacket represents a decoded raw Server->Client UDP packet before decryption.
type S2CPacket struct {
	MAC     [8]byte
	PId     uint16
	Flags   uint8
	Type    PacketType
	Meta    [3]byte // PId + PT (EAX AAD)
	Payload []byte
}

// ParseS2CTo parses a raw Server->Client UDP datagram header into dst without allocating.
// dst.Payload aliases raw[S2CHeaderSize:] and remains valid only until raw is modified.
func ParseS2CTo(dst *S2CPacket, raw []byte) error {
	if len(raw) < S2CHeaderSize {
		return fmt.Errorf("packet: S2C packet too short (%d bytes)", len(raw))
	}
	pType := PacketType(raw[10] & 0x0F)
	if pType > TypeInit {
		return fmt.Errorf("packet: invalid S2C packet type 0x%02x", uint8(pType))
	}
	copy(dst.MAC[:], raw[0:8])
	dst.PId = binary.BigEndian.Uint16(raw[8:10])
	dst.Flags = raw[10] & 0xF0
	dst.Type = pType
	copy(dst.Meta[:], raw[8:11])
	dst.Payload = raw[S2CHeaderSize:]
	return nil
}

// ParseS2C parses a raw Server->Client UDP datagram header and copies the payload.
func ParseS2C(raw []byte) (*S2CPacket, error) {
	var pkt S2CPacket
	if err := ParseS2CTo(&pkt, raw); err != nil {
		return nil, err
	}
	pkt.Payload = append([]byte(nil), pkt.Payload...)
	return &pkt, nil
}

// IsUnencrypted reports whether this S2C packet does not use AES-EAX encryption.
func (p *S2CPacket) IsUnencrypted() bool {
	return p.Type == TypeInit || p.Type == TypePing || p.Type == TypePong || (p.Flags&FlagUnencrypted) != 0
}

// --- Low-level Init1 packets (ts3protocol.md §2) ---

// BuildInit0 builds the 21-byte Init0 payload.
func BuildInit0(versionTS uint32, unixNow uint32, random0 [4]byte) []byte {
	buf := make([]byte, 21)
	binary.BigEndian.PutUint32(buf[0:4], versionTS)
	buf[4] = 0x00 // step 0
	binary.BigEndian.PutUint32(buf[5:9], unixNow)
	copy(buf[9:13], random0[:])
	// buf[13:21] = 8 reserved zero bytes
	return buf
}

// Init1Data is the parsed server response for Init step 1.
type Init1Data struct {
	Random1  [16]byte
	Random0R [4]byte
}

// ParseInit1 parses an Init1 payload (21 bytes).
func ParseInit1(payload []byte) (*Init1Data, error) {
	if len(payload) < 21 || payload[0] != 0x01 {
		return nil, fmt.Errorf("packet: invalid Init1 payload (len=%d)", len(payload))
	}
	var d Init1Data
	copy(d.Random1[:], payload[1:17])
	copy(d.Random0R[:], payload[17:21])
	return &d, nil
}

// BuildInit2 builds the 25-byte Init2 payload.
func BuildInit2(versionTS uint32, random1 [16]byte, random0R [4]byte) []byte {
	buf := make([]byte, 25)
	binary.BigEndian.PutUint32(buf[0:4], versionTS)
	buf[4] = 0x02 // step 2
	copy(buf[5:21], random1[:])
	copy(buf[21:25], random0R[:])
	return buf
}

// Init3Data is the parsed server response for Init step 3 (RSA puzzle).
type Init3Data struct {
	X       [64]byte
	N       [64]byte
	Level   uint32
	Random2 [100]byte
}

// ErrInitReset is returned when the server replies with Init step 127 (client must restart from Init0).
var ErrInitReset = errors.New("packet: server requested init reset (step 127)")

// ParseInit3 parses an Init3 (233 bytes) or Init127 payload.
func ParseInit3(payload []byte) (*Init3Data, error) {
	if len(payload) >= 1 && payload[0] == 127 {
		return nil, ErrInitReset
	}
	if len(payload) < 233 || payload[0] != 0x03 {
		return nil, fmt.Errorf("packet: invalid Init3 payload (len=%d)", len(payload))
	}
	var d Init3Data
	copy(d.X[:], payload[1:65])
	copy(d.N[:], payload[65:129])
	d.Level = binary.BigEndian.Uint32(payload[129:133])
	copy(d.Random2[:], payload[133:233])
	return &d, nil
}

// BuildInit4 builds the Init4 payload embedding the puzzle solution y and clientinitiv command bytes.
func BuildInit4(versionTS uint32, init3 *Init3Data, y [64]byte, clientInitIV []byte) []byte {
	buf := make([]byte, 4+1+64+64+4+100+64+len(clientInitIV))
	off := 0
	binary.BigEndian.PutUint32(buf[off:off+4], versionTS)
	off += 4
	buf[off] = 0x04 // step 4
	off++
	copy(buf[off:off+64], init3.X[:])
	off += 64
	copy(buf[off:off+64], init3.N[:])
	off += 64
	binary.BigEndian.PutUint32(buf[off:off+4], init3.Level)
	off += 4
	copy(buf[off:off+100], init3.Random2[:])
	off += 100
	copy(buf[off:off+64], y[:])
	off += 64
	copy(buf[off:], clientInitIV)
	return buf
}

// BuildAckPayload encodes the 2-byte acknowledged PId for Ack / AckLow / Pong packets.
func BuildAckPayload(ackPId uint16) []byte {
	buf := make([]byte, 2)
	binary.BigEndian.PutUint16(buf, ackPId)
	return buf
}

// ParseAckPayload decodes the 2-byte acknowledged PId from Ack / AckLow / Pong payloads.
func ParseAckPayload(payload []byte) (uint16, error) {
	if len(payload) < 2 {
		return 0, fmt.Errorf("packet: ack/pong payload too short (%d bytes)", len(payload))
	}
	return binary.BigEndian.Uint16(payload[0:2]), nil
}

// CommandFragment represents a single wire fragment of an outgoing C2S Command/CommandLow payload.
type CommandFragment struct {
	Flags uint8
	Data  []byte
}

// SplitCommand splits an outgoing C2S command payload (already compressed if compressed==true)
// into <= MaxC2SPayload fragments following ts3protocol.md §1.5:
//   - NewProtocol is set on all fragments
//   - Compressed is set only on the first fragment (if compressed)
//   - Fragmented is set on the first and last fragment ONLY when split across >= 2 packets.
func SplitCommand(data []byte, compressed bool) []CommandFragment {
	baseFlags := FlagNewProtocol
	if len(data) <= MaxC2SPayload {
		flags := baseFlags
		if compressed {
			flags |= FlagCompressed
		}
		return []CommandFragment{{Flags: flags, Data: append([]byte(nil), data...)}}
	}

	var frags []CommandFragment
	for off := 0; off < len(data); off += MaxC2SPayload {
		end := off + MaxC2SPayload
		if end > len(data) {
			end = len(data)
		}
		flags := baseFlags
		if off == 0 {
			flags |= FlagFragmented
			if compressed {
				flags |= FlagCompressed
			}
		}
		if end == len(data) {
			flags |= FlagFragmented
		}
		frags = append(frags, CommandFragment{
			Flags: flags,
			Data:  append([]byte(nil), data[off:end]...),
		})
	}
	return frags
}
