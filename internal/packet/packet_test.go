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
