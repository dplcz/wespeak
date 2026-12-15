package crypto

import "math/big"

// SolveRSAPuzzle solves the TS3 low-level handshake time-lock puzzle:
// y = x ^ (2 ^ level) mod n, encoded as a 64-byte big-endian unsigned integer
// left-padded with 0x00 (ts3protocol.md §2.5).
func SolveRSAPuzzle(xBytes, nBytes []byte, level uint32) [64]byte {
	var out [64]byte
	x := new(big.Int).SetBytes(xBytes)
	n := new(big.Int).SetBytes(nBytes)
	if n.Sign() <= 0 {
		return out
	}

	x.Mod(x, n)
	for i := uint32(0); i < level; i++ {
		x.Mul(x, x)
		x.Mod(x, n)
	}

	// FillBytes panics if len(x.Bytes()) > len(out), which cannot happen when n is 64 bytes
	// and x < n. Guard defensively anyway.
	if xb := x.Bytes(); len(xb) <= 64 {
		x.FillBytes(out[:])
	} else {
		copy(out[:], xb[len(xb)-64:])
	}
	return out
}
