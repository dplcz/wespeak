package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"errors"
	"fmt"
)

// ErrInvalidMAC is returned when AES-EAX tag verification fails.
var ErrInvalidMAC = errors.New("crypto: invalid EAX authentication tag")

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

func omac1Subkeys(block cipher.Block) (k1, k2 [16]byte) {
	var zero [16]byte
	var l [16]byte
	block.Encrypt(l[:], zero[:])
	k1 = dbl128(l)
	k2 = dbl128(k1)
	return k1, k2
}

// omac1Tag computes OMAC1_K([t]_n || data) as defined in the EAX specification.
func omac1Tag(block cipher.Block, k1, k2 [16]byte, tag byte, data []byte) (mac [16]byte) {
	var tBlock [16]byte
	tBlock[15] = tag

	if len(data) == 0 {
		for i := 0; i < 16; i++ {
			tBlock[i] ^= k1[i]
		}
		block.Encrypt(mac[:], tBlock[:])
		return mac
	}

	block.Encrypt(mac[:], tBlock[:])

	fullBlocks := (len(data) - 1) / 16
	for b := 0; b < fullBlocks; b++ {
		off := b * 16
		for i := 0; i < 16; i++ {
			mac[i] ^= data[off+i]
		}
		block.Encrypt(mac[:], mac[:])
	}

	rem := data[fullBlocks*16:]
	if len(rem) == 16 {
		for i := 0; i < 16; i++ {
			mac[i] ^= rem[i] ^ k1[i]
		}
	} else {
		var padded [16]byte
		copy(padded[:], rem)
		padded[len(rem)] = 0x80
		for i := 0; i < 16; i++ {
			mac[i] ^= padded[i] ^ k2[i]
		}
	}
	block.Encrypt(mac[:], mac[:])
	return mac
}

// EAXEncryptFull encrypts plaintext with AES-128-EAX and returns ciphertext and full 16-byte tag.
func EAXEncryptFull(key, nonce, header, plaintext []byte) ([]byte, [16]byte, error) {
	var tag [16]byte
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, tag, fmt.Errorf("eax: aes key: %w", err)
	}
	k1, k2 := omac1Subkeys(block)

	n := omac1Tag(block, k1, k2, 0, nonce)
	h := omac1Tag(block, k1, k2, 1, header)

	ciphertext := make([]byte, len(plaintext))
	if len(plaintext) > 0 {
		cipher.NewCTR(block, n[:]).XORKeyStream(ciphertext, plaintext)
	}

	c := omac1Tag(block, k1, k2, 2, ciphertext)
	for i := 0; i < 16; i++ {
		tag[i] = n[i] ^ h[i] ^ c[i]
	}
	return ciphertext, tag, nil
}

// EAXDecryptFull verifies the 16-byte AES-128-EAX tag and decrypts ciphertext.
func EAXDecryptFull(key, nonce, header, ciphertext []byte, tag [16]byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("eax: aes key: %w", err)
	}
	k1, k2 := omac1Subkeys(block)

	n := omac1Tag(block, k1, k2, 0, nonce)
	h := omac1Tag(block, k1, k2, 1, header)
	c := omac1Tag(block, k1, k2, 2, ciphertext)

	var expected [16]byte
	for i := 0; i < 16; i++ {
		expected[i] = n[i] ^ h[i] ^ c[i]
	}
	if subtle.ConstantTimeCompare(expected[:], tag[:]) != 1 {
		return nil, ErrInvalidMAC
	}

	plaintext := make([]byte, len(ciphertext))
	if len(ciphertext) > 0 {
		cipher.NewCTR(block, n[:]).XORKeyStream(plaintext, ciphertext)
	}
	return plaintext, nil
}

// EAXEncrypt encrypts plaintext with AES-128-EAX and returns the 8-byte TS3 MAC tag.
func EAXEncrypt(key, nonce, header, plaintext []byte) ([]byte, [8]byte, error) {
	var mac [8]byte
	ct, fullTag, err := EAXEncryptFull(key, nonce, header, plaintext)
	if err != nil {
		return nil, mac, err
	}
	copy(mac[:], fullTag[:8])
	return ct, mac, nil
}

// EAXDecrypt verifies the 8-byte TS3 MAC tag and decrypts ciphertext.
func EAXDecrypt(key, nonce, header, ciphertext []byte, mac [8]byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("eax: aes key: %w", err)
	}
	k1, k2 := omac1Subkeys(block)

	n := omac1Tag(block, k1, k2, 0, nonce)
	h := omac1Tag(block, k1, k2, 1, header)
	c := omac1Tag(block, k1, k2, 2, ciphertext)

	var expected [8]byte
	for i := 0; i < 8; i++ {
		expected[i] = n[i] ^ h[i] ^ c[i]
	}
	if subtle.ConstantTimeCompare(expected[:], mac[:]) != 1 {
		return nil, ErrInvalidMAC
	}

	plaintext := make([]byte, len(ciphertext))
	if len(ciphertext) > 0 {
		cipher.NewCTR(block, n[:]).XORKeyStream(plaintext, ciphertext)
	}
	return plaintext, nil
}
