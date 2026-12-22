// Package packed stores short PCM WAV cues losslessly in a zlib stream.
// The stream contains a little-endian uint32 byte count, followed by the
// low and high bytes of the second differences of consecutive uint16 words.
// This groups the many near-constant high bytes of speech for DEFLATE.
// Transform the RIFF header too so no WAV metadata needs to be regenerated.
package packed

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
)

const maxSize = 512 << 10 // largest built-in cue is currently under 240 KiB

func validSize(n int) bool { return n >= 44 && n <= maxSize && n%2 == 0 }

// Encode converts an even-length WAV into the representation used by the GUI.
func Encode(wav []byte) ([]byte, error) {
	if !validSize(len(wav)) || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, errors.New("invalid or oversized WAV cue")
	}
	data := make([]byte, 4+len(wav))
	binary.LittleEndian.PutUint32(data, uint32(len(wav)))
	n := len(wav) / 2
	var prev, step uint16
	for i := 0; i < n; i++ {
		word := binary.LittleEndian.Uint16(wav[2*i:])
		diff := word - prev
		delta := diff - step
		data[4+i], data[4+n+i] = byte(delta), byte(delta>>8)
		prev, step = word, diff
	}
	var buf bytes.Buffer
	w, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode restores one complete WAV and verifies the stream checksum.
func Decode(src io.Reader) ([]byte, error) {
	r, err := zlib.NewReader(src)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var length uint32
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return nil, err
	}
	if !validSize(int(length)) {
		return nil, errors.New("invalid packed cue size")
	}
	wav := make([]byte, length)
	n := len(wav) / 2
	// Stage the low bytes in the tail of the result. At word i the write
	// ends at 2*i+1 <= n+i, so it never overwrites an unread low byte.
	if _, err := io.ReadFull(r, wav[n:]); err != nil {
		return nil, err
	}
	var high [4096]byte
	var word, step uint16
	for i := 0; i < n; {
		b := high[:min(len(high), n-i)]
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		for _, h := range b {
			step += uint16(wav[n+i]) | uint16(h)<<8
			word += step
			binary.LittleEndian.PutUint16(wav[2*i:], word)
			i++
		}
	}
	// Read through EOF even if ReadFull already returned all expected bytes.
	if count, err := r.Read(high[:1]); count != 0 || err != io.EOF {
		return nil, errors.New("invalid packed cue length or checksum")
	}
	return wav, nil
}
