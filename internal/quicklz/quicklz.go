package quicklz

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	hashValues      = 4096
	maxDecompSize   = 4 * 1024 * 1024 // 4 MiB safety guard
	uncompressedEnd = 4
	cwordLen        = 4
	minOffset       = 2
)

var (
	ErrCorruptData = errors.New("quicklz: corrupt or truncated compressed data")
	ErrTooLarge    = errors.New("quicklz: decompressed size exceeds safety limit")
)

func qlzHash(data []byte, pos int) int {
	v := uint32(data[pos]) | uint32(data[pos+1])<<8 | uint32(data[pos+2])<<16
	return int(((v >> 12) ^ v) & (hashValues - 1))
}

func readLE32Safe(src []byte, pos int) uint32 {
	if pos+4 <= len(src) {
		return binary.LittleEndian.Uint32(src[pos : pos+4])
	}
	var v uint32
	for i := 0; i < 4 && pos+i < len(src); i++ {
		v |= uint32(src[pos+i]) << (8 * uint(i))
	}
	return v
}

// HeaderInfo parses a QuickLZ header and returns header length, compressed size, decompressed size, and compressed flag.
func HeaderInfo(src []byte) (headerLen, compSize, decompSize int, compressed bool, err error) {
	if len(src) < 3 {
		return 0, 0, 0, false, ErrCorruptData
	}
	flags := src[0]
	compressed = (flags & 1) == 1
	if (flags & 2) == 2 {
		if len(src) < 9 {
			return 0, 0, 0, false, ErrCorruptData
		}
		headerLen = 9
		compSize = int(binary.LittleEndian.Uint32(src[1:5]))
		decompSize = int(binary.LittleEndian.Uint32(src[5:9]))
	} else {
		headerLen = 3
		compSize = int(src[1])
		decompSize = int(src[2])
	}
	if decompSize < 0 || decompSize > maxDecompSize {
		return 0, 0, 0, false, ErrTooLarge
	}
	if compSize < headerLen || compSize > len(src) {
		return 0, 0, 0, false, fmt.Errorf("%w: compSize=%d len=%d", ErrCorruptData, compSize, len(src))
	}
	return headerLen, compSize, decompSize, compressed, nil
}

// Decompress decompresses a QuickLZ 1.5.0 Level 1 block (used by TeamSpeak 3 Command packets).
func Decompress(src []byte) ([]byte, error) {
	headerLen, _, decompSize, compressed, err := HeaderInfo(src)
	if err != nil {
		return nil, err
	}
	if decompSize == 0 {
		return []byte{}, nil
	}
	if !compressed {
		if headerLen+decompSize > len(src) {
			return nil, ErrCorruptData
		}
		out := make([]byte, decompSize)
		copy(out, src[headerLen:headerLen+decompSize])
		return out, nil
	}

	dst := make([]byte, decompSize)
	var hashTab [hashValues]int
	cwordVal := uint32(1)
	srcPos := headerLen
	dstPos := 0
	lastHashed := -1
	lastMatchStart := decompSize - 1 - 6 - 4 // decompSize - 11

	updateHashUpTo := func(limit int) {
		for lastHashed < limit {
			lastHashed++
			if lastHashed+2 < decompSize {
				hashTab[qlzHash(dst, lastHashed)] = lastHashed
			}
		}
	}

	for dstPos < decompSize {
		if cwordVal == 1 {
			if srcPos+4 > len(src) {
				return nil, ErrCorruptData
			}
			cwordVal = binary.LittleEndian.Uint32(src[srcPos : srcPos+4])
			srcPos += 4
		}

		if (cwordVal & 1) == 1 {
			cwordVal >>= 1
			if srcPos+2 > len(src) {
				return nil, ErrCorruptData
			}
			fetch := readLE32Safe(src, srcPos)
			hash := int((fetch >> 4) & 0xFFF)
			offset2 := hashTab[hash]

			var matchLen int
			if (fetch & 0x0F) != 0 {
				matchLen = int(fetch&0x0F) + 2
				srcPos += 2
			} else {
				if srcPos+3 > len(src) {
					return nil, ErrCorruptData
				}
				matchLen = int(src[srcPos+2])
				srcPos += 3
			}

			if matchLen < 3 || offset2 < 0 || offset2 >= dstPos || dstPos+matchLen > decompSize {
				return nil, fmt.Errorf("%w: bad match offset=%d len=%d dstPos=%d decompSize=%d", ErrCorruptData, offset2, matchLen, dstPos, decompSize)
			}

			matchStart := dstPos
			for i := 0; i < matchLen; i++ {
				dst[dstPos+i] = dst[offset2+i]
			}
			dstPos += matchLen

			updateHashUpTo(matchStart)
			lastHashed = dstPos - 1
		} else {
			if dstPos <= lastMatchStart {
				if srcPos >= len(src) {
					return nil, ErrCorruptData
				}
				dst[dstPos] = src[srcPos]
				dstPos++
				srcPos++
				cwordVal >>= 1
				if dstPos >= 3 {
					updateHashUpTo(dstPos - 3)
				}
			} else {
				// Tail loop: copy remaining literals (matching QuickLZ 1.5.0 C reference).
				for dstPos < decompSize {
					if cwordVal == 1 {
						srcPos += cwordLen
						cwordVal = 0x80000000
					}
					if srcPos >= len(src) {
						return nil, ErrCorruptData
					}
					dst[dstPos] = src[srcPos]
					dstPos++
					srcPos++
					cwordVal >>= 1
				}
				break
			}
		}
	}

	return dst, nil
}

// Compress compresses data using QuickLZ 1.5.0 Level 1 format.
// If compression does not reduce size, an uncompressed QuickLZ block is returned.
func Compress(src []byte) []byte {
	n := len(src)
	headerLen := 9
	flags := byte(0x44 | 0x02 | 0x01) // Level 1 (0x44), 9B header, compressed
	if n < 216 {
		headerLen = 3
		flags = byte(0x44 | 0x01)
	}

	if n <= 16 {
		return emitUncompressed(src)
	}

	// Worst-case compressed buffer
	dst := make([]byte, headerLen+n+n/8+64)
	var hashTab [hashValues]int
	var hashPresent [hashValues]bool

	cwordPos := headerLen
	dstPos := headerLen + cwordLen
	srcPos := 0
	cwordVal := uint32(1 << 31)
	lastMatchStart := n - 1 - 6 - 4 // n - 11
	lastByte := n - 1

	flushCword := func() {
		binary.LittleEndian.PutUint32(dst[cwordPos:cwordPos+4], (cwordVal>>1)|(1<<31))
		cwordVal = 1 << 31
		cwordPos = dstPos
		dstPos += cwordLen
	}

	for srcPos <= lastMatchStart {
		if (cwordVal & 1) == 1 {
			// Bail out to uncompressed if we're not saving space
			if dstPos > n-headerLen {
				return emitUncompressed(src)
			}
			flushCword()
		}

		h := qlzHash(src, srcPos)
		oldPos := hashTab[h]
		present := hashPresent[h]
		hashTab[h] = srcPos
		hashPresent[h] = true

		if present && srcPos-oldPos > minOffset &&
			src[oldPos] == src[srcPos] &&
			src[oldPos+1] == src[srcPos+1] &&
			src[oldPos+2] == src[srcPos+2] {

			// Find match length (3..255, capped by remaining bytes before uncompressedEnd)
			maxLen := lastByte - uncompressedEnd - srcPos + 1
			if maxLen > 255 {
				maxLen = 255
			}
			matchLen := 3
			for matchLen < maxLen && src[oldPos+matchLen] == src[srcPos+matchLen] {
				matchLen++
			}

			cwordVal = (cwordVal >> 1) | (1 << 31)
			if matchLen <= 17 { // 3..17 -> nibble 1..15
				word := uint16((h << 4) | (matchLen - 2))
				binary.LittleEndian.PutUint16(dst[dstPos:dstPos+2], word)
				dstPos += 2
			} else {
				word := uint16(h << 4)
				binary.LittleEndian.PutUint16(dst[dstPos:dstPos+2], word)
				dst[dstPos+2] = byte(matchLen)
				dstPos += 3
			}
			srcPos += matchLen
		} else {
			cwordVal >>= 1
			dst[dstPos] = src[srcPos]
			dstPos++
			srcPos++
		}
	}

	// Tail literals
	for srcPos < n {
		if (cwordVal & 1) == 1 {
			flushCword()
		}
		cwordVal >>= 1
		dst[dstPos] = src[srcPos]
		dstPos++
		srcPos++
	}

	// Finalize last cword
	for (cwordVal & 1) != 1 {
		cwordVal >>= 1
	}
	binary.LittleEndian.PutUint32(dst[cwordPos:cwordPos+4], (cwordVal>>1)|(1<<31))

	if dstPos >= n+headerLen {
		return emitUncompressed(src)
	}

	// Write header
	if headerLen == 9 {
		dst[0] = flags
		binary.LittleEndian.PutUint32(dst[1:5], uint32(dstPos))
		binary.LittleEndian.PutUint32(dst[5:9], uint32(n))
	} else {
		if dstPos >= 256 {
			// Re-pack with 9-byte header via uncompressed fallback or shifting
			return emitUncompressed(src)
		}
		dst[0] = flags
		dst[1] = byte(dstPos)
		dst[2] = byte(n)
	}
	return dst[:dstPos]
}

func emitUncompressed(src []byte) []byte {
	n := len(src)
	if n+3 < 256 {
		out := make([]byte, 3+n)
		out[0] = 0x44 // level 1, short header, uncompressed
		out[1] = byte(3 + n)
		out[2] = byte(n)
		copy(out[3:], src)
		return out
	}
	out := make([]byte, 9+n)
	out[0] = 0x46 // level 1, long header, uncompressed
	binary.LittleEndian.PutUint32(out[1:5], uint32(9+n))
	binary.LittleEndian.PutUint32(out[5:9], uint32(n))
	copy(out[9:], src)
	return out
}
