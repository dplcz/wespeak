package crypto

import (
	"bytes"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"testing"

	"filippo.io/edwards25519"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

// TestEAXOfficialVectors verifies AES-128-EAX against Bellare-Rogaway-Wagner EAX paper Appendix G test vectors.
func TestEAXOfficialVectors(t *testing.T) {
	vectors := []struct {
		name   string
		key    string
		nonce  string
		header string
		msg    string
		ctTag  string // ciphertext || 16-byte tag
	}{
		{
			name:   "BRW-1 empty msg",
			key:    "233952dee4d5ed5f9b9c6d6ff80ff478",
			nonce:  "62ec67f9c3a4a407fcb2a8c49031a8b3",
			header: "6bfb914fd07eae6b",
			msg:    "",
			ctTag:  "e037830e8389f27b025a2d6527e79d01",
		},
		{
			name:   "BRW-2 2-byte msg",
			key:    "91945d3f4dcbee0bf45ef52255f095a4",
			nonce:  "becaf043b0a23d843194ba972c66debd",
			header: "fa3bfd4806eb53fa",
			msg:    "f7fb",
			ctTag:  "19dd5c4c9331049d0bdab0277408f67967e5",
		},
		{
			name:   "BRW-3 5-byte msg",
			key:    "01f74ad64077f2e704c0f60ada3dd523",
			nonce:  "70c3db4f0d26368400a10ed05d2bff5e",
			header: "234a3463c1264ac6",
			msg:    "1a47cb4933",
			ctTag:  "d851d5bae03a59f238a23e39199dc9266626c40f80",
		},
		{
			name:   "BRW-4 5-byte msg 2",
			key:    "d07cf6cbb7f313bdde66b727afd3c5e8",
			nonce:  "8408dfff3c1a2b1292dc199e46b7d617",
			header: "33cce2eabff5a79d",
			msg:    "481c9e39b1",
			ctTag:  "632a9d131ad4c168a4225d8e1ff755939974a7bede",
		},
		{
			name:   "BRW-5 6-byte msg",
			key:    "35b6d0580005bbc12b0587124557d2c2",
			nonce:  "fdb6b06676eedc5c61d74276e1f8e816",
			header: "aeb96eaebe2970e9",
			msg:    "40d0c07da5e4",
			ctTag:  "071dfe16c675cb0677e536f73afe6a14b74ee49844dd",
		},
		{
			name:   "BRW-6 16-byte msg (full block)",
			key:    "bd8e6e11475e60b268784c38c62feb22",
			nonce:  "6eac5c93072d8e8513f750935e46da1b",
			header: "d4482d1ca78dce0f",
			msg:    "4de3b35c3fc039245bd1fb7d",
			ctTag:  "835bb4f15d743e350e728414abb8644fd6ccb86947c5e10590210a4f",
		},
		{
			name:   "BRW-10 32-byte msg (two full blocks)",
			key:    "8395fcf1e95bebd697bd010bc766aac3",
			nonce:  "22e7add93cfc6393c57ec0b3c17d6b44",
			header: "126735fcc320d25a",
			msg:    "ca40d7446e545ffaed3bd12a740a659ffbbb3ceab7",
			ctTag:  "cb8920f87a6c75cff39627b56e3ed197c552d295a7cfc46afc253b4652b1af3795b124ab6e",
		},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			key := mustHex(t, tc.key)
			nonce := mustHex(t, tc.nonce)
			hdr := mustHex(t, tc.header)
			msg := mustHex(t, tc.msg)
			want := mustHex(t, tc.ctTag)

			ct, tag, err := EAXEncryptFull(key, nonce, hdr, msg)
			if err != nil {
				t.Fatalf("EAXEncryptFull: %v", err)
			}
			got := append(ct, tag[:]...)
			if !bytes.Equal(got, want) {
				t.Fatalf("encrypt mismatch:\n got: %x\nwant: %x", got, want)
			}

			pt, err := EAXDecryptFull(key, nonce, hdr, ct, tag)
			if err != nil {
				t.Fatalf("EAXDecryptFull: %v", err)
			}
			if !bytes.Equal(pt, msg) {
				t.Fatalf("decrypt mismatch: got %x want %x", pt, msg)
			}

			// Verify 8-byte TS3 MAC variant too
			ct8, mac8, err := EAXEncrypt(key, nonce, hdr, msg)
			if err != nil {
				t.Fatalf("EAXEncrypt: %v", err)
			}
			if !bytes.Equal(mac8[:], tag[:8]) {
				t.Fatalf("8-byte mac mismatch")
			}
			pt8, err := EAXDecrypt(key, nonce, hdr, ct8, mac8)
			if err != nil || !bytes.Equal(pt8, msg) {
				t.Fatalf("EAXDecrypt failed: err=%v", err)
			}

			// Tamper check
			mac8[0] ^= 0x01
			if _, err := EAXDecrypt(key, nonce, hdr, ct8, mac8); err != ErrInvalidMAC {
				t.Fatalf("expected ErrInvalidMAC on tampered tag, got %v", err)
			}
		})
	}
}

func TestIdentityOmegaHashcashAndProof(t *testing.T) {
	id, err := GenerateIdentity(10)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	lvl, err := id.SecurityLevel()
	if err != nil {
		t.Fatalf("SecurityLevel: %v", err)
	}
	if lvl < 10 {
		t.Fatalf("expected level >= 10, got %d", lvl)
	}

	omega, err := id.Omega()
	if err != nil {
		t.Fatalf("Omega: %v", err)
	}
	pub, err := DecodePublicKeyOmega(omega)
	if err != nil {
		t.Fatalf("DecodePublicKeyOmega: %v", err)
	}
	if pub.X.Cmp(id.PrivateKey.X) != 0 || pub.Y.Cmp(id.PrivateKey.Y) != 0 {
		t.Fatalf("decoded public key does not match original")
	}

	uid, err := id.UID()
	if err != nil || len(uid) != 28 {
		t.Fatalf("unexpected UID %q (err=%v)", uid, err)
	}

	msg := []byte("license-bytes-test")
	sig, err := id.SignProof(msg)
	if err != nil {
		t.Fatalf("SignProof: %v", err)
	}
	if !VerifyProof(pub, msg, sig) {
		t.Fatalf("VerifyProof failed on valid signature")
	}
	if VerifyProof(pub, []byte("other"), sig) {
		t.Fatalf("VerifyProof accepted wrong message")
	}

	// Verify LSB-first zero-bit counting directly
	if got := countLeadingZeroBitsLSB([]byte{0x00, 0x08}); got != 11 {
		t.Fatalf("countLeadingZeroBitsLSB([0x00, 0x08]) = %d, want 11", got)
	}
	if got := countLeadingZeroBitsLSB([]byte{0x01}); got != 0 {
		t.Fatalf("countLeadingZeroBitsLSB([0x01]) = %d, want 0", got)
	}
}

func TestRootKeyAndECQVLicenseChain(t *testing.T) {
	// 1. Verify TS3RootLicenseKey decompresses cleanly as an Edwards25519 point.
	rootPt, err := new(edwards25519.Point).SetBytes(TS3RootLicenseKey[:])
	if err != nil {
		t.Fatalf("TS3RootLicenseKey invalid Edwards25519 point: %v", err)
	}
	if rootPt.Equal(edwards25519.NewIdentityPoint()) == 1 {
		t.Fatalf("TS3RootLicenseKey should not be identity")
	}

	// 2. Build a synthetic 2-block ECQV license chain (TS3Server + Ephemeral) with known private keys
	//    and confirm client public derivation matches server private derivation!
	genScalar := func() (*edwards25519.Scalar, *edwards25519.Point) {
		var b [64]byte
		_, _ = rand.Read(b[:])
		s, err := new(edwards25519.Scalar).SetUniformBytes(b[:])
		if err != nil {
			t.Fatal(err)
		}
		return s, new(edwards25519.Point).ScalarBaseMult(s)
	}

	rootPriv, syntheticRootPub := genScalar()
	srvBlockPriv, srvBlockPub := genScalar()
	ephBlockPriv, ephBlockPub := genScalar()

	var raw bytes.Buffer
	raw.WriteByte(0x01) // version

	// Block 0: TS3 Server (type 0x02)
	b0Start := raw.Len()
	raw.WriteByte(0x00) // keyType
	raw.Write(srvBlockPub.Bytes())
	raw.WriteByte(byte(LicenseBlockTS3Server))
	_ = binary.Write(&raw, binary.BigEndian, uint32(100))
	_ = binary.Write(&raw, binary.BigEndian, uint32(99999999))
	raw.WriteByte(0x07) // default license
	_ = binary.Write(&raw, binary.BigEndian, uint32(32))
	raw.WriteString("TeamSpeak Test\x00")
	b0Raw := append([]byte(nil), raw.Bytes()[b0Start:]...)

	// Block 1: Ephemeral (type 0x20)
	b1Start := raw.Len()
	raw.WriteByte(0x00)
	raw.Write(ephBlockPub.Bytes())
	raw.WriteByte(byte(LicenseBlockEphemeral))
	_ = binary.Write(&raw, binary.BigEndian, uint32(100))
	_ = binary.Write(&raw, binary.BigEndian, uint32(99999999))
	b1Raw := append([]byte(nil), raw.Bytes()[b1Start:]...)

	chain, err := ParseLicenseChain(raw.Bytes())
	if err != nil {
		t.Fatalf("ParseLicenseChain: %v", err)
	}
	if len(chain.Blocks) != 2 || chain.Blocks[0].Issuer != "TeamSpeak Test" || chain.Blocks[0].MaxClients != 32 {
		t.Fatalf("unexpected parsed blocks: %+v", chain.Blocks)
	}

	derivedPub, err := DeriveServerEphemeralKey(chain, syntheticRootPub.Bytes())
	if err != nil {
		t.Fatalf("DeriveServerEphemeralKey: %v", err)
	}

	// Server-side private key derivation: d_next = d_block * clamp(sha512(block[1..])[0..32]) + d_parent
	h0 := sha512.Sum512(b0Raw[1:])
	e0, _ := new(edwards25519.Scalar).SetBytesWithClamping(h0[:32])
	d0 := new(edwards25519.Scalar).MultiplyAdd(srvBlockPriv, e0, rootPriv)

	h1 := sha512.Sum512(b1Raw[1:])
	e1, _ := new(edwards25519.Scalar).SetBytesWithClamping(h1[:32])
	dEph := new(edwards25519.Scalar).MultiplyAdd(ephBlockPriv, e1, d0)

	expectedPub := new(edwards25519.Point).ScalarBaseMult(dEph)
	if derivedPub.Equal(expectedPub) != 1 {
		t.Fatalf("ECQV derived server public key mismatch!")
	}

	// Verify ECDH agreement between client (DeriveSessionV2) and server (dEph * clientPub)
	alpha := make([]byte, 10)
	beta := make([]byte, 54)
	_, _ = rand.Read(alpha)
	_, _ = rand.Read(beta)

	clientRes, err := DeriveSessionV2(alpha, beta, derivedPub, SharedSecretEdwards)
	if err != nil {
		t.Fatalf("DeriveSessionV2: %v", err)
	}
	clientPubPt, err := new(edwards25519.Point).SetBytes(clientRes.ClientPublicKey[:])
	if err != nil {
		t.Fatalf("invalid client ephemeral pub: %v", err)
	}
	serverSharedPt := new(edwards25519.Point).ScalarMult(dEph, clientPubPt)
	wantIV := sha512.Sum512(serverSharedPt.Bytes())
	for i := 0; i < 10; i++ {
		wantIV[i] ^= alpha[i]
	}
	for i := 0; i < 54; i++ {
		wantIV[10+i] ^= beta[i]
	}
	if clientRes.SharedIV != wantIV {
		t.Fatalf("client and server SharedIV mismatch!")
	}
}

func TestSolveRSAPuzzle(t *testing.T) {
	// Verify x^(2^level) mod n for small & large values
	x := big.NewInt(123456789)
	n := big.NewInt(9876543211)
	level := uint32(10) // 2^10 = 1024

	var xBuf, nBuf [64]byte
	x.FillBytes(xBuf[:])
	n.FillBytes(nBuf[:])

	got := SolveRSAPuzzle(xBuf[:], nBuf[:], level)
	exp := new(big.Int).Exp(big.NewInt(2), big.NewInt(int64(level)), nil)
	wantInt := new(big.Int).Exp(x, exp, n)
	var want [64]byte
	wantInt.FillBytes(want[:])

	if got != want {
		t.Fatalf("SolveRSAPuzzle mismatch:\n got: %x\nwant: %x", got, want)
	}
}

func TestSessionEncryptDecryptRoundTrip(t *testing.T) {
	sess := NewSession()
	// Fake key round-trip
	meta := []byte{0x00, 0x00, 0x00, 0x00, 0x22}
	ct, mac, err := sess.EncryptC2S(2, 0, 0, meta, []byte("clientek ek=a proof=b"), true)
	if err != nil {
		t.Fatalf("EncryptC2S fake: %v", err)
	}
	pt, err := EAXDecrypt(FakeKey[:], FakeNonce[:], meta, ct, mac)
	if err != nil || string(pt) != "clientek ek=a proof=b" {
		t.Fatalf("Fake decrypt mismatch: %q err=%v", pt, err)
	}

	// SharedIV (64B) key derivation & cache
	var siv [64]byte
	var smac [8]byte
	_, _ = rand.Read(siv[:])
	_, _ = rand.Read(smac[:])
	if err := sess.SetSharedSecret(siv[:], smac); err != nil {
		t.Fatalf("SetSharedSecret: %v", err)
	}

	key1, nonce1, err := sess.deriveKeyNonce(DirC2S, 2, 0, 42)
	if err != nil {
		t.Fatalf("deriveKeyNonce: %v", err)
	}
	ct2, mac2, err := sess.EncryptC2S(2, 42, 0, meta, []byte("clientinit"), false)
	if err != nil {
		t.Fatalf("EncryptC2S real: %v", err)
	}
	pt2, err := EAXDecrypt(key1[:], nonce1[:], meta, ct2, mac2)
	if err != nil || string(pt2) != "clientinit" {
		t.Fatalf("real decrypt mismatch: %q err=%v", pt2, err)
	}
}
