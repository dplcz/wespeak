package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"

	"ts3client/internal/packet"
	tsproto "ts3client/protocol"
)

const (
	// C2SVoiceHeaderSize is the fixed header size for C2S Voice packets: VId(2) + Codec(1).
	C2SVoiceHeaderSize = 3
	// S2CVoiceHeaderSize is the fixed header size for S2C Voice and VoiceWhisper packets: VId(2) + CId(2) + Codec(1).
	S2CVoiceHeaderSize = 5
	// C2SWhisperDirectBaseHeaderSize is VId(2) + Codec(1) + N(1) + M(1).
	C2SWhisperDirectBaseHeaderSize = 5
	// C2SWhisperGroupHeaderSize is VId(2) + Codec(1) + Type(1) + Target(1) + TargetId(8).
	C2SWhisperGroupHeaderSize = 13

	// MaxC2SVoiceDataSize is the maximum encoded audio bytes in a C2S Voice packet (487 - 3 = 484).
	MaxC2SVoiceDataSize = packet.MaxC2SPayload - C2SVoiceHeaderSize
	// MaxC2SWhisperGroupDataSize is the maximum encoded audio bytes in an NP=1 Group Whisper packet (487 - 13 = 474).
	MaxC2SWhisperGroupDataSize = packet.MaxC2SPayload - C2SWhisperGroupHeaderSize
)

var (
	// ErrPacketTooShort indicates a truncated voice or whisper payload.
	ErrPacketTooShort = errors.New("voice/protocol: packet payload too short")
	// ErrPayloadTooLarge indicates the serialized voice payload would exceed TS3's 500-byte UDP limit.
	ErrPayloadTooLarge = errors.New("voice/protocol: payload exceeds TS3 max packet size")
	// ErrInvalidWhisperTarget indicates a missing, oversized, or malformed whisper target definition.
	ErrInvalidWhisperTarget = errors.New("voice/protocol: invalid whisper target")
)

// GroupWhisperType selects the target group category for NewProtocol (NP=1) VoiceWhisper packets
// per ts3protocol.md §1.8.2.1.
type GroupWhisperType uint8

const (
	GroupWhisperServerGroup      GroupWhisperType = 0 // TargetID = ServerGroupId
	GroupWhisperChannelGroup     GroupWhisperType = 1 // TargetID = ChannelGroupId
	GroupWhisperChannelCommander GroupWhisperType = 2 // TargetID = 0 (ignored)
	GroupWhisperAllClients       GroupWhisperType = 3 // TargetID = 0 (ignored)
)

func (t GroupWhisperType) Valid() bool {
	return t <= GroupWhisperAllClients
}

func (t GroupWhisperType) String() string {
	switch t {
	case GroupWhisperServerGroup:
		return "ServerGroup"
	case GroupWhisperChannelGroup:
		return "ChannelGroup"
	case GroupWhisperChannelCommander:
		return "ChannelCommander"
	case GroupWhisperAllClients:
		return "AllClients"
	default:
		return fmt.Sprintf("GroupWhisperType(%d)", uint8(t))
	}
}

// GroupWhisperTarget selects the channel scope for NewProtocol (NP=1) VoiceWhisper packets
// per ts3protocol.md §1.8.2.1.
type GroupWhisperTarget uint8

const (
	GroupWhisperTargetAllChannels           GroupWhisperTarget = 0
	GroupWhisperTargetCurrentChannel        GroupWhisperTarget = 1
	GroupWhisperTargetParentChannel         GroupWhisperTarget = 2
	GroupWhisperTargetAllParentChannel      GroupWhisperTarget = 3
	GroupWhisperTargetChannelFamily         GroupWhisperTarget = 4
	GroupWhisperTargetCompleteChannelFamily GroupWhisperTarget = 5
	GroupWhisperTargetSubchannels           GroupWhisperTarget = 6
)

func (t GroupWhisperTarget) Valid() bool {
	return t <= GroupWhisperTargetSubchannels
}

func (t GroupWhisperTarget) String() string {
	switch t {
	case GroupWhisperTargetAllChannels:
		return "AllChannels"
	case GroupWhisperTargetCurrentChannel:
		return "CurrentChannel"
	case GroupWhisperTargetParentChannel:
		return "ParentChannel"
	case GroupWhisperTargetAllParentChannel:
		return "AllParentChannel"
	case GroupWhisperTargetChannelFamily:
		return "ChannelFamily"
	case GroupWhisperTargetCompleteChannelFamily:
		return "CompleteChannelFamily"
	case GroupWhisperTargetSubchannels:
		return "Subchannels"
	default:
		return fmt.Sprintf("GroupWhisperTarget(%d)", uint8(t))
	}
}

// WhisperTarget describes the recipients of an outgoing C2S VoiceWhisper packet.
// When GroupMode is false (NP=0), ChannelIDs and/or ClientIDs are targeted directly.
// When GroupMode is true (NP=1), GroupType, GroupTarget, and TargetID are encoded.
type WhisperTarget struct {
	GroupMode bool

	// Direct targeting (NP=0)
	ChannelIDs []tsproto.ChannelId
	ClientIDs  []tsproto.ClientId

	// Group targeting (NP=1)
	GroupType   GroupWhisperType
	GroupTarget GroupWhisperTarget
	TargetID    uint64
}

// Clone returns a deep copy of WhisperTarget.
func (w WhisperTarget) Clone() WhisperTarget {
	cp := w
	if len(w.ChannelIDs) > 0 {
		cp.ChannelIDs = append([]tsproto.ChannelId(nil), w.ChannelIDs...)
	}
	if len(w.ClientIDs) > 0 {
		cp.ClientIDs = append([]tsproto.ClientId(nil), w.ClientIDs...)
	}
	return cp
}

// IsNewProtocol reports whether this whisper target uses the NP=1 group whisper wire layout.
func (w WhisperTarget) IsNewProtocol() bool {
	return w.GroupMode
}

// HeaderSize returns the wire header length in bytes (before audio data).
func (w WhisperTarget) HeaderSize() int {
	if w.GroupMode {
		return C2SWhisperGroupHeaderSize
	}
	return C2SWhisperDirectBaseHeaderSize + len(w.ChannelIDs)*8 + len(w.ClientIDs)*2
}

// MaxDataSize returns the maximum Opus frame payload size that fits in one UDP packet with this target.
func (w WhisperTarget) MaxDataSize() int {
	rem := packet.MaxC2SPayload - w.HeaderSize()
	if rem < 0 {
		return 0
	}
	return rem
}

// Validate verifies that the whisper target is structurally valid and fits within TS3 UDP limits.
func (w WhisperTarget) Validate() error {
	if w.GroupMode {
		if !w.GroupType.Valid() {
			return fmt.Errorf("%w: unknown group whisper type %d", ErrInvalidWhisperTarget, w.GroupType)
		}
		if !w.GroupTarget.Valid() {
			return fmt.Errorf("%w: unknown group whisper target %d", ErrInvalidWhisperTarget, w.GroupTarget)
		}
		return nil
	}
	if len(w.ChannelIDs) == 0 && len(w.ClientIDs) == 0 {
		return fmt.Errorf("%w: direct whisper requires at least one channel or client", ErrInvalidWhisperTarget)
	}
	if len(w.ChannelIDs) > 255 {
		return fmt.Errorf("%w: too many channel targets (%d > 255)", ErrInvalidWhisperTarget, len(w.ChannelIDs))
	}
	if len(w.ClientIDs) > 255 {
		return fmt.Errorf("%w: too many client targets (%d > 255)", ErrInvalidWhisperTarget, len(w.ClientIDs))
	}
	if w.HeaderSize() > packet.MaxC2SPayload {
		return fmt.Errorf("%w: whisper target header %dB exceeds max payload %dB", ErrPayloadTooLarge, w.HeaderSize(), packet.MaxC2SPayload)
	}
	return nil
}

// C2SVoicePacket represents an outgoing Client -> Server Voice packet payload (ts3protocol.md §1.8.1.1).
type C2SVoicePacket struct {
	VoiceID uint16
	Codec   tsproto.Codec
	Data    []byte // Empty Data signals end of voice stream (§4.6)
}

// IsEndOfStream reports whether this packet is an empty TS3 end-of-speech marker.
func (p C2SVoicePacket) IsEndOfStream() bool {
	return len(p.Data) == 0
}

// Encode serializes the C2S Voice payload into a newly allocated slice.
func (p C2SVoicePacket) Encode() ([]byte, error) {
	total := C2SVoiceHeaderSize + len(p.Data)
	if total > packet.MaxC2SPayload {
		return nil, fmt.Errorf("%w: C2S voice payload %dB > %dB", ErrPayloadTooLarge, total, packet.MaxC2SPayload)
	}
	buf := make([]byte, total)
	_, err := p.EncodeInto(buf)
	return buf, err
}

// EncodeInto writes the C2S Voice payload into dst and returns the number of bytes written.
func (p C2SVoicePacket) EncodeInto(dst []byte) (int, error) {
	total := C2SVoiceHeaderSize + len(p.Data)
	if total > packet.MaxC2SPayload {
		return 0, fmt.Errorf("%w: C2S voice payload %dB > %dB", ErrPayloadTooLarge, total, packet.MaxC2SPayload)
	}
	if len(dst) < total {
		return 0, fmt.Errorf("voice/protocol: destination buffer %dB < %dB", len(dst), total)
	}
	binary.BigEndian.PutUint16(dst[0:2], p.VoiceID)
	dst[2] = byte(p.Codec)
	copy(dst[3:total], p.Data)
	return total, nil
}

// DecodeC2SVoice decodes a C2S Voice payload.
func DecodeC2SVoice(raw []byte) (C2SVoicePacket, error) {
	if len(raw) < C2SVoiceHeaderSize {
		return C2SVoicePacket{}, fmt.Errorf("%w: C2S voice len=%d", ErrPacketTooShort, len(raw))
	}
	var data []byte
	if len(raw) > C2SVoiceHeaderSize {
		data = append([]byte(nil), raw[C2SVoiceHeaderSize:]...)
	}
	return C2SVoicePacket{
		VoiceID: binary.BigEndian.Uint16(raw[0:2]),
		Codec:   tsproto.Codec(raw[2]),
		Data:    data,
	}, nil
}

// C2SWhisperPacket represents an outgoing Client -> Server VoiceWhisper payload (ts3protocol.md §1.8.2.1).
type C2SWhisperPacket struct {
	VoiceID uint16
	Codec   tsproto.Codec
	Target  WhisperTarget
	Data    []byte // Empty Data signals end of whisper stream (§4.6)
}

// IsEndOfStream reports whether this packet is an empty end-of-whisper marker.
func (p C2SWhisperPacket) IsEndOfStream() bool {
	return len(p.Data) == 0
}

// Encode serializes the C2S VoiceWhisper payload and reports whether FlagNewProtocol (NP=1) must be set.
func (p C2SWhisperPacket) Encode() (payload []byte, newProtocol bool, err error) {
	if err := p.Target.Validate(); err != nil {
		return nil, false, err
	}
	total := p.Target.HeaderSize() + len(p.Data)
	if total > packet.MaxC2SPayload {
		return nil, false, fmt.Errorf("%w: C2S whisper payload %dB > %dB", ErrPayloadTooLarge, total, packet.MaxC2SPayload)
	}
	buf := make([]byte, total)
	n, np, err := p.EncodeInto(buf)
	if err != nil {
		return nil, false, err
	}
	return buf[:n], np, nil
}

// EncodeInto writes the C2S VoiceWhisper payload into dst, returning bytes written and the NP flag.
func (p C2SWhisperPacket) EncodeInto(dst []byte) (int, bool, error) {
	if err := p.Target.Validate(); err != nil {
		return 0, false, err
	}
	total := p.Target.HeaderSize() + len(p.Data)
	if total > packet.MaxC2SPayload {
		return 0, false, fmt.Errorf("%w: C2S whisper payload %dB > %dB", ErrPayloadTooLarge, total, packet.MaxC2SPayload)
	}
	if len(dst) < total {
		return 0, false, fmt.Errorf("voice/protocol: destination buffer %dB < %dB", len(dst), total)
	}

	binary.BigEndian.PutUint16(dst[0:2], p.VoiceID)
	dst[2] = byte(p.Codec)

	if p.Target.GroupMode {
		dst[3] = byte(p.Target.GroupType)
		dst[4] = byte(p.Target.GroupTarget)
		targetID := p.Target.TargetID
		if p.Target.GroupType == GroupWhisperChannelCommander || p.Target.GroupType == GroupWhisperAllClients {
			targetID = 0
		}
		binary.BigEndian.PutUint64(dst[5:13], targetID)
		copy(dst[13:total], p.Data)
		return total, true, nil
	}

	dst[3] = byte(len(p.Target.ChannelIDs))
	dst[4] = byte(len(p.Target.ClientIDs))
	off := 5
	for _, cid := range p.Target.ChannelIDs {
		binary.BigEndian.PutUint64(dst[off:off+8], uint64(cid))
		off += 8
	}
	for _, clid := range p.Target.ClientIDs {
		binary.BigEndian.PutUint16(dst[off:off+2], uint16(clid))
		off += 2
	}
	copy(dst[off:total], p.Data)
	return total, false, nil
}

// DecodeC2SWhisper decodes a C2S VoiceWhisper payload using newProtocol (FlagNewProtocol / NP bit).
func DecodeC2SWhisper(raw []byte, newProtocol bool) (C2SWhisperPacket, error) {
	if newProtocol {
		if len(raw) < C2SWhisperGroupHeaderSize {
			return C2SWhisperPacket{}, fmt.Errorf("%w: C2S NP=1 whisper len=%d", ErrPacketTooShort, len(raw))
		}
		gt := GroupWhisperType(raw[3])
		ta := GroupWhisperTarget(raw[4])
		if !gt.Valid() || !ta.Valid() {
			return C2SWhisperPacket{}, fmt.Errorf("%w: groupType=%d groupTarget=%d", ErrInvalidWhisperTarget, gt, ta)
		}
		var data []byte
		if len(raw) > C2SWhisperGroupHeaderSize {
			data = append([]byte(nil), raw[C2SWhisperGroupHeaderSize:]...)
		}
		return C2SWhisperPacket{
			VoiceID: binary.BigEndian.Uint16(raw[0:2]),
			Codec:   tsproto.Codec(raw[2]),
			Target: WhisperTarget{
				GroupMode:   true,
				GroupType:   gt,
				GroupTarget: ta,
				TargetID:    binary.BigEndian.Uint64(raw[5:13]),
			},
			Data: data,
		}, nil
	}

	if len(raw) < C2SWhisperDirectBaseHeaderSize {
		return C2SWhisperPacket{}, fmt.Errorf("%w: C2S NP=0 whisper len=%d", ErrPacketTooShort, len(raw))
	}
	nChans := int(raw[3])
	nClients := int(raw[4])
	hdrLen := C2SWhisperDirectBaseHeaderSize + nChans*8 + nClients*2
	if len(raw) < hdrLen {
		return C2SWhisperPacket{}, fmt.Errorf("%w: C2S NP=0 whisper len=%d < expected header %d", ErrPacketTooShort, len(raw), hdrLen)
	}
	var chans []tsproto.ChannelId
	if nChans > 0 {
		chans = make([]tsproto.ChannelId, nChans)
	}
	var clients []tsproto.ClientId
	if nClients > 0 {
		clients = make([]tsproto.ClientId, nClients)
	}
	off := 5
	for i := 0; i < nChans; i++ {
		chans[i] = tsproto.ChannelId(binary.BigEndian.Uint64(raw[off : off+8]))
		off += 8
	}
	for i := 0; i < nClients; i++ {
		clients[i] = tsproto.ClientId(binary.BigEndian.Uint16(raw[off : off+2]))
		off += 2
	}
	var data []byte
	if len(raw) > hdrLen {
		data = append([]byte(nil), raw[hdrLen:]...)
	}
	return C2SWhisperPacket{
		VoiceID: binary.BigEndian.Uint16(raw[0:2]),
		Codec:   tsproto.Codec(raw[2]),
		Target: WhisperTarget{
			GroupMode:  false,
			ChannelIDs: chans,
			ClientIDs:  clients,
		},
		Data: data,
	}, nil
}

// S2CVoicePacket represents an incoming Server -> Client Voice or VoiceWhisper payload
// per ts3protocol.md §1.8.1.2 and §1.8.2.2.
type S2CVoicePacket struct {
	VoiceID  uint16
	ClientID tsproto.ClientId
	Codec    tsproto.Codec
	Data     []byte // Empty Data signals end of voice stream (§4.6)
	Whisper  bool   // True when received as PacketTypeVoiceWhisper (0x01)
}

// IsEndOfStream reports whether this packet marks the end of the remote client's speech burst.
func (p S2CVoicePacket) IsEndOfStream() bool {
	return len(p.Data) == 0
}

// Encode serializes the S2C Voice/VoiceWhisper payload.
func (p S2CVoicePacket) Encode() ([]byte, error) {
	total := S2CVoiceHeaderSize + len(p.Data)
	if total > packet.MaxS2CPayload {
		return nil, fmt.Errorf("%w: S2C voice payload %dB > %dB", ErrPayloadTooLarge, total, packet.MaxS2CPayload)
	}
	buf := make([]byte, total)
	binary.BigEndian.PutUint16(buf[0:2], p.VoiceID)
	binary.BigEndian.PutUint16(buf[2:4], uint16(p.ClientID))
	buf[4] = byte(p.Codec)
	copy(buf[5:], p.Data)
	return buf, nil
}

// DecodeS2CVoice decodes an S2C Voice or VoiceWhisper payload.
func DecodeS2CVoice(raw []byte, whisper bool) (S2CVoicePacket, error) {
	if len(raw) < S2CVoiceHeaderSize {
		return S2CVoicePacket{}, fmt.Errorf("%w: S2C voice len=%d", ErrPacketTooShort, len(raw))
	}
	var data []byte
	if len(raw) > S2CVoiceHeaderSize {
		data = append([]byte(nil), raw[S2CVoiceHeaderSize:]...)
	}
	return S2CVoicePacket{
		VoiceID:  binary.BigEndian.Uint16(raw[0:2]),
		ClientID: tsproto.ClientId(binary.BigEndian.Uint16(raw[2:4])),
		Codec:    tsproto.Codec(raw[4]),
		Data:     data,
		Whisper:  whisper,
	}, nil
}

// VoiceEncryptionRequired determines whether outgoing Voice / VoiceWhisper packets must be
// encrypted according to Server.CodecEncryptionMode and Channel.IsUnencrypted.
func VoiceEncryptionRequired(mode tsproto.CodecEncryptionMode, channelUnencrypted *bool) bool {
	switch mode {
	case tsproto.CodecEncryptionModeForcedOn:
		return true
	case tsproto.CodecEncryptionModeForcedOff:
		return false
	default: // CodecEncryptionModePerChannel
		return channelUnencrypted != nil && !*channelUnencrypted
	}
}

// SeqDiff16 computes the signed modular distance (a - b) in [-32768, 32767] for 16-bit wrapping IDs.
// A positive value means a is ahead of b; negative means a is behind b; zero means equal.
func SeqDiff16(a, b uint16) int32 {
	d := int32(a) - int32(b)
	if d < -32768 {
		d += 65536
	} else if d > 32767 {
		d -= 65536
	}
	return d
}

// VoiceSequence generates monotonic 16-bit wrapping Voice Packet IDs (VId).
type VoiceSequence struct {
	v atomic.Uint32
}

// NewVoiceSequence creates a VoiceSequence whose first Next() returns start.
func NewVoiceSequence(start uint16) *VoiceSequence {
	s := &VoiceSequence{}
	s.v.Store(uint32(start))
	return s
}

// Next returns the current VId and advances by 1 modulo 65536.
func (s *VoiceSequence) Next() uint16 {
	return uint16(s.v.Add(1) - 1)
}

// Reset sets the next VId to start.
func (s *VoiceSequence) Reset(start uint16) {
	s.v.Store(uint32(start))
}
