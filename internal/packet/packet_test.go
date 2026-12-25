package packet

import (
	"bytes"
	"testing"
)

func TestInitPacketsAndFragmentation(t *testing.T) {
	// Version timestamp example from ts3protocol.md §2: 1461588969 - 1356998400 = 0x063bece9
	if got := VersionTimestamp(1461588969); got != 0x063bece9 {
		t.Fatalf("VersionTimestamp mismatch: got 0x%08x want 0x063bece9", got)
	}

	hdr := C2SHeader{
		MAC:   InitMAC,
		PId:   InitPacketID,
		CId:   0,
		Flags: FlagUnencrypted,
		Type:  TypeInit,
	}
	p0 := BuildInit0(0x063bece9, 1700000000, [4]byte{1, 2, 3, 4})
	wire := hdr.Encode(p0)
	if len(wire) != 34 {
		t.Fatalf("Init0 wire length = %d, want 34", len(wire))
	}
	if !bytes.Equal(wire[0:8], []byte("TS3INIT1")) || wire[8] != 0x00 || wire[9] != 0x65 || wire[12] != 0x88 {
		t.Fatalf("Init0 header unexpected: %x", wire[:13])
	}

	// Fragmentation rules (§1.5): 3 fragments -> [CP|NP|FR], [NP], [NP|FR]
	big := bytes.Repeat([]byte("A"), MaxC2SPayload*2+10)
	frags := SplitCommand(big, true)
	if len(frags) != 3 {
		t.Fatalf("expected 3 fragments, got %d", len(frags))
	}
	if frags[0].Flags != (FlagCompressed | FlagNewProtocol | FlagFragmented) {
		t.Fatalf("frag 0 flags = 0x%02x", frags[0].Flags)
	}
	if frags[1].Flags != FlagNewProtocol {
		t.Fatalf("frag 1 flags = 0x%02x", frags[1].Flags)
	}
	if frags[2].Flags != (FlagNewProtocol | FlagFragmented) {
		t.Fatalf("frag 2 flags = 0x%02x", frags[2].Flags)
	}
}

func TestEncodeToAndParseS2CTo(t *testing.T) {
	hdr := C2SHeader{
		MAC:   [8]byte{1, 2, 3, 4, 5, 6, 7, 8},
		PId:   0x1234,
		CId:   0x0007,
		Flags: FlagNewProtocol,
		Type:  TypeVoiceWhisper,
	}
	payload := []byte("hello-voice")
	var wireBuf [MaxPacketSize]byte
	copy(wireBuf[C2SHeaderSize:], payload)
	// Same-offset in-place payload should not corrupt data.
	wire := hdr.EncodeTo(wireBuf[:0], wireBuf[C2SHeaderSize:C2SHeaderSize+len(payload)])
	if len(wire) != C2SHeaderSize+len(payload) || &wire[0] != &wireBuf[0] {
		t.Fatalf("unexpected EncodeTo result: len=%d reused=%v", len(wire), &wire[0] == &wireBuf[0])
	}
	if !bytes.Equal(wire[C2SHeaderSize:], payload) {
		t.Fatalf("in-place EncodeTo payload mismatch: %q", wire[C2SHeaderSize:])
	}

	raw := make([]byte, S2CHeaderSize+len(payload))
	copy(raw[0:8], hdr.MAC[:])
	raw[8], raw[9] = 0x12, 0x34
	raw[10] = FlagNewProtocol | byte(TypeVoiceWhisper)
	copy(raw[S2CHeaderSize:], payload)

	var pkt S2CPacket
	if err := ParseS2CTo(&pkt, raw); err != nil {
		t.Fatalf("ParseS2CTo: %v", err)
	}
	if pkt.PId != 0x1234 || pkt.Flags != FlagNewProtocol || pkt.Type != TypeVoiceWhisper || !bytes.Equal(pkt.Payload, payload) {
		t.Fatalf("unexpected ParseS2CTo result: %+v", pkt)
	}
	if &pkt.Payload[0] != &raw[S2CHeaderSize] {
		t.Fatal("expected ParseS2CTo payload to alias raw buffer")
	}

	// ParseS2C must return an independent copy.
	owned, err := ParseS2C(raw)
	if err != nil {
		t.Fatalf("ParseS2C: %v", err)
	}
	raw[S2CHeaderSize] ^= 0xFF
	if !bytes.Equal(owned.Payload, payload) {
		t.Fatal("ParseS2C payload aliased raw input")
	}
}

func BenchmarkEncodeTo(b *testing.B) {
	hdr := C2SHeader{PId: 42, CId: 7, Type: TypeVoice}
	payload := make([]byte, 160)
	var dst [MaxPacketSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = hdr.EncodeTo(dst[:0], payload)
	}
}

func BenchmarkParseS2CTo(b *testing.B) {
	raw := make([]byte, S2CHeaderSize+160)
	raw[10] = byte(TypeVoice)
	var pkt S2CPacket
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ParseS2CTo(&pkt, raw); err != nil {
			b.Fatal(err)
		}
	}
}
