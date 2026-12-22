package packed

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"testing"
)

func TestRoundTripAndChecksum(t *testing.T) {
	wav := bytes.Repeat([]byte{0, 0x80, 0xff, 0x7f, 255, 0}, 2049)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVE")
	data, err := Encode(wav)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Decode(bytes.NewReader(data))
	if err != nil || !bytes.Equal(result, wav) {
		t.Fatalf("round trip failed: %v", err)
	}
	data[len(data)-1] ^= 1
	if _, err := Decode(bytes.NewReader(data)); err == nil {
		t.Fatal("accepted damaged zlib checksum")
	}
}

func TestRejectInconsistentSizes(t *testing.T) {
	for _, size := range []uint32{0, 44, 45, 48, maxSize + 2, ^uint32(0)} {
		var buf bytes.Buffer
		out := zlib.NewWriter(&buf)
		binary.Write(out, binary.LittleEndian, size)
		out.Write(make([]byte, 46))
		out.Close()
		if _, err := Decode(&buf); err == nil {
			t.Fatalf("accepted size %d for 46 bytes", size)
		}
	}
}
