package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
)

// ErrInvalidMAC is returned when AES-EAX tag verification fails.
var ErrInvalidMAC = errors.New("crypto: invalid EAX authentication tag")

// eaxScratch holds the 16-byte temporary blocks passed to cipher.Block.Encrypt.
// Reusing them via sync.Pool prevents interface calls from escaping local [16]byte
// arrays to the heap on every UDP packet.
type eaxScratch struct {
	zero   [16]byte
	l      [16]byte
	mac    [16]byte
	tBlock [16]byte
	padded [16]byte
	ctr    [16]byte
	ks     [16]byte
}

var eaxScratchPool = sync.Pool{
	New: func() any { return new(eaxScratch) },
}

func dbl128(in [16]byte) (out [16]byte) {
	carry := byte(0)
	for i := 15; i >= 0; i-- {
		out[i] = (in[i] << 1) | carry
		carry = in[i] >> 7
	}
	if in[0]&0x80 != 0 {
		out[15] ^= 0x87
	}
	return out
}

func omac1Subkeys(block cipher.Block, sc *eaxScratch) (k1, k2 [16]byte) {
	clear(sc.zero[:])
	block.Encrypt(sc.l[:], sc.zero[:])
	k1 = dbl128(sc.l)
	k2 = dbl128(k1)
	return k1, k2
}

// omac1Tag computes OMAC1_K([t]_n || data) as defined in the EAX specification.
func omac1Tag(block cipher.Block, sc *eaxScratch, k1, k2 [16]byte, tag byte, data []byte) [16]byte {
	clear(sc.tBlock[:])
	sc.tBlock[15] = tag

	if len(data) == 0 {
		for i := 0; i < 16; i++ {
			sc.tBlock[i] ^= k1[i]
		}
		block.Encrypt(sc.mac[:], sc.tBlock[:])
		return sc.mac
	}

	block.Encrypt(sc.mac[:], sc.tBlock[:])

	fullBlocks := (len(data) - 1) / 16
	for b := 0; b < fullBlocks; b++ {
		off := b * 16
		for i := 0; i < 16; i++ {
			sc.mac[i] ^= data[off+i]
		}
		block.Encrypt(sc.mac[:], sc.mac[:])
	}

	rem := data[fullBlocks*16:]
	if len(rem) == 16 {
		for i := 0; i < 16; i++ {
			sc.mac[i] ^= rem[i] ^ k1[i]
		}
	} else {
		clear(sc.padded[:])
		copy(sc.padded[:], rem)
		sc.padded[len(rem)] = 0x80
		for i := 0; i < 16; i++ {
			sc.mac[i] ^= sc.padded[i] ^ k2[i]
		}
	}
	block.Encrypt(sc.mac[:], sc.mac[:])
	return sc.mac
}

func prepareOutBuf(dst []byte, n int) []byte {
	if n == 0 {
		return dst[:0]
	}
	if cap(dst) < n {
		return make([]byte, n)
	}
	return dst[:n]
}

// eaxCTR applies AES-CTR with the given 128-bit big-endian initial counter block
// without allocating a heap-backed cipher.Stream. Safe for disjoint or identical-start in-place buffers.
func eaxCTR(block cipher.Block, sc *eaxScratch, iv [16]byte, dst, src []byte) {
	if len(src) == 0 {
		return
	}
	sc.ctr = iv
	for off := 0; off < len(src); off += 16 {
		block.Encrypt(sc.ks[:], sc.ctr[:])
		for i := 15; i >= 0; i-- {
			sc.ctr[i]++
			if sc.ctr[i] != 0 {
				break
			}
		}
		end := off + 16
		if end > len(src) {
			end = len(src)
		}
		for i := off; i < end; i++ {
			dst[i] = src[i] ^ sc.ks[i-off]
		}
	}
}

// EAXEncryptFull encrypts plaintext with AES-128-EAX and returns ciphertext and full 16-byte tag.
func EAXEncryptFull(key, nonce, header, plaintext []byte) ([]byte, [16]byte, error) {
	return EAXEncryptFullTo(nil, key, nonce, header, plaintext)
}

// EAXEncryptFullTo encrypts plaintext into dst (reusing dst if cap(dst) >= len(plaintext),
// or allocating a new slice otherwise) and returns ciphertext and full 16-byte tag.
// Safe for in-place encryption when dst and plaintext share the same starting offset.
func EAXEncryptFullTo(dst, key, nonce, header, plaintext []byte) ([]byte, [16]byte, error) {
	var tag [16]byte
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, tag, fmt.Errorf("eax: aes key: %w", err)
	}
	sc := eaxScratchPool.Get().(*eaxScratch)
	defer eaxScratchPool.Put(sc)

	k1, k2 := omac1Subkeys(block, sc)

	n := omac1Tag(block, sc, k1, k2, 0, nonce)
	h := omac1Tag(block, sc, k1, k2, 1, header)

	ciphertext := prepareOutBuf(dst, len(plaintext))
	eaxCTR(block, sc, n, ciphertext, plaintext)

	c := omac1Tag(block, sc, k1, k2, 2, ciphertext)
	for i := 0; i < 16; i++ {
		tag[i] = n[i] ^ h[i] ^ c[i]
	}
	return ciphertext, tag, nil
}

// EAXDecryptFull verifies the 16-byte AES-128-EAX tag and decrypts ciphertext.
func EAXDecryptFull(key, nonce, header, ciphertext []byte, tag [16]byte) ([]byte, error) {
	return EAXDecryptFullTo(nil, key, nonce, header, ciphertext, tag)
}

// EAXDecryptFullTo verifies the 16-byte AES-128-EAX tag and decrypts ciphertext into dst
// (reusing dst if cap(dst) >= len(ciphertext)). dst is untouched on authentication failure.
func EAXDecryptFullTo(dst, key, nonce, header, ciphertext []byte, tag [16]byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("eax: aes key: %w", err)
	}
	sc := eaxScratchPool.Get().(*eaxScratch)
	defer eaxScratchPool.Put(sc)

	k1, k2 := omac1Subkeys(block, sc)

	n := omac1Tag(block, sc, k1, k2, 0, nonce)
	h := omac1Tag(block, sc, k1, k2, 1, header)
	c := omac1Tag(block, sc, k1, k2, 2, ciphertext)

	var expected [16]byte
	for i := 0; i < 16; i++ {
		expected[i] = n[i] ^ h[i] ^ c[i]
	}
	if subtle.ConstantTimeCompare(expected[:], tag[:]) != 1 {
		return nil, ErrInvalidMAC
	}

	plaintext := prepareOutBuf(dst, len(ciphertext))
	eaxCTR(block, sc, n, plaintext, ciphertext)
	return plaintext, nil
}

// EAXEncrypt encrypts plaintext with AES-128-EAX and returns the 8-byte TS3 MAC tag.
func EAXEncrypt(key, nonce, header, plaintext []byte) ([]byte, [8]byte, error) {
	return EAXEncryptTo(nil, key, nonce, header, plaintext)
}

// EAXEncryptTo encrypts plaintext into dst and returns the 8-byte TS3 MAC tag.
func EAXEncryptTo(dst, key, nonce, header, plaintext []byte) ([]byte, [8]byte, error) {
	var mac [8]byte
	ct, fullTag, err := EAXEncryptFullTo(dst, key, nonce, header, plaintext)
	if err != nil {
		return nil, mac, err
	}
	copy(mac[:], fullTag[:8])
	return ct, mac, nil
}

// EAXDecrypt verifies the 8-byte TS3 MAC tag and decrypts ciphertext.
func EAXDecrypt(key, nonce, header, ciphertext []byte, mac [8]byte) ([]byte, error) {
	return EAXDecryptTo(nil, key, nonce, header, ciphertext, mac)
}

// EAXDecryptTo verifies the 8-byte TS3 MAC tag and decrypts ciphertext into dst.
// dst is untouched on authentication failure.
func EAXDecryptTo(dst, key, nonce, header, ciphertext []byte, mac [8]byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("eax: aes key: %w", err)
	}
	sc := eaxScratchPool.Get().(*eaxScratch)
	defer eaxScratchPool.Put(sc)

	k1, k2 := omac1Subkeys(block, sc)

	n := omac1Tag(block, sc, k1, k2, 0, nonce)
	h := omac1Tag(block, sc, k1, k2, 1, header)
	c := omac1Tag(block, sc, k1, k2, 2, ciphertext)

	var expected [8]byte
	for i := 0; i < 8; i++ {
		expected[i] = n[i] ^ h[i] ^ c[i]
	}
	if subtle.ConstantTimeCompare(expected[:], mac[:]) != 1 {
		return nil, ErrInvalidMAC
	}

	plaintext := prepareOutBuf(dst, len(ciphertext))
	eaxCTR(block, sc, n, plaintext, ciphertext)
	return plaintext, nil
}
