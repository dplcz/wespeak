package crypto

import (
	"context"
	"errors"
	"fmt"
	"math/big"
)

// MaxRSAPuzzleLevel caps the number of sequential modular squarings accepted from Init3
// to prevent CPU exhaustion from malicious or misconfigured servers.
const MaxRSAPuzzleLevel uint32 = 1_000_000

// ErrRSAPuzzleLevelTooHigh indicates an Init3 RSA puzzle exceeded MaxRSAPuzzleLevel.
var ErrRSAPuzzleLevelTooHigh = errors.New("crypto: RSA puzzle level exceeds limit")

// SolveRSAPuzzle solves the TS3 low-level handshake time-lock puzzle:
// y = x ^ (2 ^ level) mod n, encoded as a 64-byte big-endian unsigned integer
// left-padded with 0x00 (ts3protocol.md §2.5).
func SolveRSAPuzzle(xBytes, nBytes []byte, level uint32) [64]byte {
	out, err := SolveRSAPuzzleContext(context.Background(), xBytes, nBytes, level)
	if err != nil {
		return [64]byte{}
	}
	return out
}

// SolveRSAPuzzleContext solves the TS3 Init3 RSA puzzle while enforcing MaxRSAPuzzleLevel
// and cooperative context cancellation.
func SolveRSAPuzzleContext(ctx context.Context, xBytes, nBytes []byte, level uint32) ([64]byte, error) {
	var out [64]byte
	if level > MaxRSAPuzzleLevel {
		return out, fmt.Errorf("%w: %d > %d", ErrRSAPuzzleLevelTooHigh, level, MaxRSAPuzzleLevel)
	}
	x := new(big.Int).SetBytes(xBytes)
	n := new(big.Int).SetBytes(nBytes)
	if n.Sign() <= 0 {
		return out, errors.New("crypto: RSA puzzle modulus must be positive")
	}

	x.Mod(x, n)
	for i := uint32(0); i < level; i++ {
		if ctx != nil && (i&1023) == 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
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
	return out, nil
}
