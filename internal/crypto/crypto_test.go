package crypto

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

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

func TestTS3IdentityExportImportRoundTripAndSpecConformance(t *testing.T) {
	// Generate several identities until we also exercise the subtle TS3 §4.5 edge case
	// where staticKey XOR produces an embedded 0x00 byte inside ident[20:100].
	seenEmbeddedZero := false
	for attempt := 0; attempt < 64 && !seenEmbeddedZero; attempt++ {
		id, err := GenerateIdentity(8)
		if err != nil {
			t.Fatalf("GenerateIdentity: %v", err)
		}
		exported, err := id.ExportTS3Identity()
		if err != nil {
			t.Fatalf("ExportTS3Identity: %v", err)
		}

		// Verify raw obfuscated bytes against ts3protocol.md §4.5 directly.
		_, b64Part, ok := strings.Cut(exported, "V")
		if !ok {
			t.Fatalf("exported string missing 'V': %q", exported)
		}
		obf, err := base64.StdEncoding.DecodeString(b64Part)
		if err != nil {
			t.Fatalf("outer base64 decode: %v", err)
		}
		if idx := bytes.IndexByte(obf[20:], 0); idx >= 0 {
			seenEmbeddedZero = true
		}

		// Independent §4.5 deobfuscation check (SHA-1 BEFORE staticKey XOR).
		deobf := append([]byte(nil), obf...)
		shaPart := deobf[20:]
		nullIdx := bytes.IndexByte(shaPart, 0)
		if nullIdx < 0 {
			nullIdx = len(shaPart)
		}
		h := sha1.Sum(shaPart[:nullIdx])
		for i := 0; i < 20; i++ {
			deobf[i] ^= h[i]
		}
		for i := 0; i < min(len(deobf), 100); i++ {
			deobf[i] ^= staticIdentityObfuscationKey[i]
		}
		der, err := base64.StdEncoding.DecodeString(string(deobf))
		if err != nil {
			t.Fatalf("independent §4.5 inner base64 decode failed: %v", err)
		}
		var parsed ltcPrivateKeyASN1
		if _, err := asn1.Unmarshal(der, &parsed); err != nil {
			t.Fatalf("independent ASN.1 unmarshal failed: %v", err)
		}
		if parsed.KeyType.BitLength != 1 || parsed.KeyType.At(0) != 1 || parsed.KeySize != 32 {
			t.Fatalf("unexpected LTC header: bits=%d bit0=%d size=%d", parsed.KeyType.BitLength, parsed.KeyType.At(0), parsed.KeySize)
		}

		// Round-trip through ImportTS3Identity (both bare and Qt QSettings double-quoted).
		for _, raw := range []string{exported, `"` + exported + `"`, "  " + exported + "\r\n"} {
			got, err := ImportTS3Identity(raw)
			if err != nil {
				t.Fatalf("ImportTS3Identity(%q): %v", raw, err)
			}
			if got.KeyOffset != id.KeyOffset {
				t.Fatalf("KeyOffset mismatch: got %d want %d", got.KeyOffset, id.KeyOffset)
			}
			if got.PrivateKey.D.Cmp(id.PrivateKey.D) != 0 ||
				got.PrivateKey.X.Cmp(id.PrivateKey.X) != 0 ||
				got.PrivateKey.Y.Cmp(id.PrivateKey.Y) != 0 {
				t.Fatal("private/public key mismatch after round-trip")
			}
			wantUID, _ := id.UID()
			gotUID, _ := got.UID()
			if gotUID != wantUID {
				t.Fatalf("UID mismatch: got %q want %q", gotUID, wantUID)
			}
			wantLvl, _ := id.SecurityLevel()
			gotLvl, _ := got.SecurityLevel()
			if gotLvl != wantLvl {
				t.Fatalf("SecurityLevel mismatch: got %d want %d", gotLvl, wantLvl)
			}
			reExported, err := got.ExportTS3Identity()
			if err != nil {
				t.Fatalf("re-export failed: %v", err)
			}
			if reExported != exported {
				t.Fatalf("re-exported string mismatch:\n got: %s\nwant: %s", reExported, exported)
			}
		}
	}
	if !seenEmbeddedZero {
		t.Log("note: random keys did not hit embedded NUL in 64 attempts; testing deterministic embedded-NUL path")
	}

	// Deterministic test: append trailing NUL byte to inner base64 (older TS3 exports) and confirm import succeeds.
	id, err := GenerateIdentity(8)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	der, err := EncodePrivateKeyLTC(id.PrivateKey)
	if err != nil {
		t.Fatalf("EncodePrivateKeyLTC: %v", err)
	}
	innerWithNul := append([]byte(base64.StdEncoding.EncodeToString(der)), 0x00)
	for i := 0; i < min(len(innerWithNul), 100); i++ {
		innerWithNul[i] ^= staticIdentityObfuscationKey[i]
	}
	sp := innerWithNul[20:]
	ni := bytes.IndexByte(sp, 0)
	if ni < 0 {
		ni = len(sp)
	}
	h := sha1.Sum(sp[:ni])
	for i := 0; i < 20; i++ {
		innerWithNul[i] ^= h[i]
	}
	exportedWithNul := "42V" + base64.StdEncoding.EncodeToString(innerWithNul)
	imported, err := ImportTS3Identity(exportedWithNul)
	if err != nil {
		t.Fatalf("ImportTS3Identity with trailing NUL failed: %v", err)
	}
	wantUID, _ := id.UID()
	gotUID, _ := imported.UID()
	if gotUID != wantUID || imported.KeyOffset != 42 {
		t.Fatalf("trailing-NUL import mismatch: uid=%q/%q offset=%d", gotUID, wantUID, imported.KeyOffset)
	}
}

func TestIdentityValidationAndClone(t *testing.T) {
	id, err := GenerateIdentity(8)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}

	// Clone must be deeply independent.
	cp := id.Clone()
	cp.KeyOffset++
	cp.PrivateKey.D.Add(cp.PrivateKey.D, big.NewInt(1))
	if cp.KeyOffset == id.KeyOffset || cp.PrivateKey.D.Cmp(id.PrivateKey.D) == 0 {
		t.Fatal("Clone mutated original identity")
	}

	// Mismatched D vs (X, Y) must be rejected by both EncodePrivateKeyLTC and DecodePrivateKeyLTC.
	badKey := &ecdsa.PrivateKey{
		PublicKey: id.PrivateKey.PublicKey,
		D:         new(big.Int).Add(id.PrivateKey.D, big.NewInt(1)),
	}
	if _, err := EncodePrivateKeyLTC(badKey); err == nil {
		t.Fatal("expected EncodePrivateKeyLTC error for mismatched scalar")
	}
	badDER, err := asn1.Marshal(ltcPrivateKeyASN1{
		KeyType: asn1.BitString{Bytes: []byte{0x80}, BitLength: 1},
		KeySize: 32,
		X:       id.PrivateKey.X,
		Y:       id.PrivateKey.Y,
		D:       badKey.D,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePrivateKeyLTC(badDER); err == nil {
		t.Fatal("expected DecodePrivateKeyLTC error for mismatched scalar")
	}

	// Wrong KeyType bit (0 instead of 1) must be rejected.
	pubBitDER, err := asn1.Marshal(ltcPrivateKeyASN1{
		KeyType: asn1.BitString{Bytes: []byte{0x00}, BitLength: 1},
		KeySize: 32,
		X:       id.PrivateKey.X,
		Y:       id.PrivateKey.Y,
		D:       id.PrivateKey.D,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePrivateKeyLTC(pubBitDER); err == nil {
		t.Fatal("expected DecodePrivateKeyLTC error for public KeyType bit")
	}

	// Invalid TS3 identity strings.
	for _, bad := range []string{"", "noVhere", "Vabc", "12V", "abcVZm9v", "12V!!!", "12V" + base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := ImportTS3Identity(bad); err == nil {
			t.Fatalf("expected ImportTS3Identity(%q) to fail", bad)
		}
	}

	// Non-P256 curve rejected.
	p384Key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EncodePrivateKeyLTC(p384Key); err == nil {
		t.Fatal("expected EncodePrivateKeyLTC error for P-384 key")
	}
}

func TestMineSecurityLevelContextProgressAndCancel(t *testing.T) {
	id, err := GenerateIdentity(0)
	if err != nil {
		t.Fatalf("GenerateIdentity(0): %v", err)
	}

	var events []MineProgress
	if err := id.MineSecurityLevelContext(context.Background(), 12, func(p MineProgress) {
		events = append(events, p)
	}); err != nil {
		t.Fatalf("MineSecurityLevelContext(12): %v", err)
	}
	lvl, err := id.SecurityLevel()
	if err != nil {
		t.Fatal(err)
	}
	if lvl < 12 {
		t.Fatalf("expected level >= 12, got %d", lvl)
	}
	if len(events) == 0 {
		t.Fatal("expected at least one progress callback")
	}
	last := events[len(events)-1]
	if last.CurrentLevel != lvl || last.KeyOffset != id.KeyOffset || last.TargetLevel != 12 {
		t.Fatalf("unexpected final MineProgress: %+v (want lvl=%d offset=%d)", last, lvl, id.KeyOffset)
	}
	for i := 1; i < len(events); i++ {
		if events[i].CurrentLevel < events[i-1].CurrentLevel {
			t.Fatalf("security level regressed in progress callbacks: %d -> %d", events[i-1].CurrentLevel, events[i].CurrentLevel)
		}
	}

	// Verify responsive cancellation on a high target level (level 48 is infeasible in 80ms)
	// and monotonic preservation of security level.
	beforeLvl, _ := id.SecurityLevel()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = id.MineSecurityLevelContext(ctx, 48, nil)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("cancellation took too long: %s", elapsed)
	}
	afterLvl, _ := id.SecurityLevel()
	if afterLvl < beforeLvl {
		t.Fatalf("security level regressed after cancel: %d -> %d", beforeLvl, afterLvl)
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

func TestLicenseChainValidationAndExpiry(t *testing.T) {
	genPub := func() [32]byte {
		var b [64]byte
		_, _ = rand.Read(b[:])
		s, err := new(edwards25519.Scalar).SetUniformBytes(b[:])
		if err != nil {
			t.Fatal(err)
		}
		var out [32]byte
		copy(out[:], new(edwards25519.Point).ScalarBaseMult(s).Bytes())
		return out
	}
	buildBlock := func(keyType byte, bType LicenseBlockType, nb, na uint32) []byte {
		var buf bytes.Buffer
		pub := genPub()
		buf.WriteByte(keyType)
		buf.Write(pub[:])
		buf.WriteByte(byte(bType))
		_ = binary.Write(&buf, binary.BigEndian, nb)
		_ = binary.Write(&buf, binary.BigEndian, na)
		switch bType {
		case LicenseBlockIntermediate:
			buf.Write([]byte{0, 0, 0, 0})
			buf.WriteString("Root CA\x00")
		case LicenseBlockWebsite, LicenseBlockCode:
			buf.WriteString("Issuer\x00")
		case LicenseBlockTS3Server:
			buf.WriteByte(0x07)
			_ = binary.Write(&buf, binary.BigEndian, uint32(32))
			buf.WriteString("TS3 Issuer\x00")
		case LicenseBlockTS5Server:
			buf.WriteByte(0x01)
			buf.WriteByte(2) // prop count
			issuer := []byte("TS5 Issuer\x00")
			buf.WriteByte(byte(len(issuer) + 2))
			buf.WriteByte(0x02) // issuer prop
			buf.WriteByte(0x00) // string
			buf.Write(issuer)
			buf.WriteByte(6)    // 2 + 4
			buf.WriteByte(0x03) // max clients prop
			buf.WriteByte(0x01) // uint32
			_ = binary.Write(&buf, binary.BigEndian, uint32(64))
		case LicenseBlockEphemeral:
		}
		return buf.Bytes()
	}
	makeChain := func(blocks ...[]byte) []byte {
		var out bytes.Buffer
		out.WriteByte(0x01)
		for _, b := range blocks {
			out.Write(b)
		}
		return out.Bytes()
	}

	// Valid 3-block Intermediate -> TS5Server -> Ephemeral chain with nested validity.
	validRaw := makeChain(
		buildBlock(0x00, LicenseBlockIntermediate, 100, 1000),
		buildBlock(0x00, LicenseBlockTS5Server, 200, 800),
		buildBlock(0x00, LicenseBlockEphemeral, 300, 600),
	)
	chain, err := ParseLicenseChain(validRaw)
	if err != nil {
		t.Fatalf("expected valid TS5 chain, got error: %v", err)
	}
	if chain.Blocks[1].Issuer != "TS5 Issuer" || chain.Blocks[1].MaxClients != 64 {
		t.Fatalf("unexpected TS5 block fields: %+v", chain.Blocks[1])
	}
	if err := chain.ValidateValidity(time.Unix(int64(ts3EpochOffset)+450, 0).UTC()); err != nil {
		t.Fatalf("expected in-window chain to validate: %v", err)
	}
	if err := chain.ValidateValidity(time.Unix(int64(ts3EpochOffset)+250, 0).UTC()); err == nil {
		t.Fatal("expected not-yet-valid error for ephemeral block")
	}
	if err := chain.ValidateValidity(time.Unix(int64(ts3EpochOffset)+650, 0).UTC()); err == nil {
		t.Fatal("expected expired error for ephemeral block")
	}

	badCases := []struct {
		name string
		raw  []byte
	}{
		{"bad key type", makeChain(buildBlock(0x01, LicenseBlockTS3Server, 100, 500), buildBlock(0x00, LicenseBlockEphemeral, 100, 500))},
		{"inverted range", makeChain(buildBlock(0x00, LicenseBlockTS3Server, 500, 100), buildBlock(0x00, LicenseBlockEphemeral, 100, 500))},
		{"child starts before parent", makeChain(buildBlock(0x00, LicenseBlockTS3Server, 200, 500), buildBlock(0x00, LicenseBlockEphemeral, 100, 400))},
		{"child ends after parent", makeChain(buildBlock(0x00, LicenseBlockTS3Server, 100, 400), buildBlock(0x00, LicenseBlockEphemeral, 200, 500))},
		{"penultimate not server", makeChain(buildBlock(0x00, LicenseBlockIntermediate, 100, 500), buildBlock(0x00, LicenseBlockEphemeral, 100, 500))},
		{"final not ephemeral", makeChain(buildBlock(0x00, LicenseBlockIntermediate, 100, 500), buildBlock(0x00, LicenseBlockTS3Server, 100, 500))},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseLicenseChain(tc.raw); err == nil {
				t.Fatalf("expected ParseLicenseChain(%s) to fail", tc.name)
			}
		})
	}

	if _, err := DeriveServerEphemeralKey(chain, []byte{1, 2, 3}); err == nil {
		t.Fatal("expected DeriveServerEphemeralKey to reject malformed root key length")
	}
}

func TestSolveRSAPuzzleLimitsAndCancel(t *testing.T) {
	var xBuf, nBuf [64]byte
	big.NewInt(7).FillBytes(xBuf[:])
	big.NewInt(9876543211).FillBytes(nBuf[:])

	if _, err := SolveRSAPuzzleContext(context.Background(), xBuf[:], nBuf[:], MaxRSAPuzzleLevel+1); !errors.Is(err, ErrRSAPuzzleLevelTooHigh) {
		t.Fatalf("expected ErrRSAPuzzleLevelTooHigh, got %v", err)
	}
	if _, err := SolveRSAPuzzleContext(context.Background(), xBuf[:], nil, 10); err == nil {
		t.Fatal("expected error for zero modulus")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SolveRSAPuzzleContext(ctx, xBuf[:], nBuf[:], 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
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

func TestEAXToReuseAndInPlace(t *testing.T) {
	key := mustHex(t, "8395fcf1e95bebd697bd010bc766aac3")
	nonce := mustHex(t, "22e7add93cfc6393c57ec0b3c17d6b44")
	hdr := mustHex(t, "126735fcc320d25a")
	msg := mustHex(t, "ca40d7446e545ffaed3bd12a740a659ffbbb3ceab7")

	// Empty message into preallocated buffer.
	var emptyBuf [16]byte
	emptyCT, emptyTag, err := EAXEncryptFullTo(emptyBuf[:0], key, nonce, hdr, nil)
	if err != nil || len(emptyCT) != 0 {
		t.Fatalf("empty EAXEncryptFullTo: len=%d err=%v", len(emptyCT), err)
	}
	emptyPT, err := EAXDecryptFullTo(emptyBuf[:0], key, nonce, hdr, emptyCT, emptyTag)
	if err != nil || len(emptyPT) != 0 {
		t.Fatalf("empty EAXDecryptFullTo: len=%d err=%v", len(emptyPT), err)
	}

	// In-place encrypt & decrypt (dst shares backing array and start offset with src).
	work := append([]byte(nil), msg...)
	ct, mac, err := EAXEncryptTo(work[:0], key, nonce, hdr, work)
	if err != nil || len(ct) != len(msg) {
		t.Fatalf("in-place EAXEncryptTo: len=%d err=%v", len(ct), err)
	}
	if &ct[0] != &work[0] {
		t.Fatal("expected in-place EAXEncryptTo to reuse dst backing array")
	}

	// Tampered MAC must return ErrInvalidMAC without mutating dst.
	savedCT := append([]byte(nil), ct...)
	badMAC := mac
	badMAC[0] ^= 0x55
	if _, err := EAXDecryptTo(ct[:0], key, nonce, hdr, ct, badMAC); err != ErrInvalidMAC {
		t.Fatalf("expected ErrInvalidMAC, got %v", err)
	}
	if !bytes.Equal(ct, savedCT) {
		t.Fatal("failed EAXDecryptTo mutated ciphertext buffer in-place")
	}

	// Valid in-place decrypt restores original plaintext.
	pt, err := EAXDecryptTo(ct[:0], key, nonce, hdr, ct, mac)
	if err != nil || !bytes.Equal(pt, msg) {
		t.Fatalf("in-place EAXDecryptTo mismatch: err=%v got=%x want=%x", err, pt, msg)
	}
}

func TestSessionCachePrunesOldGenerations(t *testing.T) {
	sess := NewSession()
	var siv [64]byte
	var smac [8]byte
	_, _ = rand.Read(siv[:])
	_, _ = rand.Read(smac[:])
	if err := sess.SetSharedSecret(siv[:], smac); err != nil {
		t.Fatal(err)
	}

	for gen := uint32(0); gen <= 20; gen++ {
		if _, _, err := sess.deriveKeyNonce(DirS2C, 0, gen, 1); err != nil {
			t.Fatal(err)
		}
		if _, _, err := sess.deriveKeyNonce(DirC2S, 0, gen, 1); err != nil {
			t.Fatal(err)
		}
	}

	sess.mu.RLock()
	cacheLen := len(sess.cache)
	_, hasOld := sess.cache[cacheKey{dir: DirS2C, pType: 0, genID: 17}]
	_, has18 := sess.cache[cacheKey{dir: DirS2C, pType: 0, genID: 18}]
	_, has19 := sess.cache[cacheKey{dir: DirS2C, pType: 0, genID: 19}]
	_, has20 := sess.cache[cacheKey{dir: DirS2C, pType: 0, genID: 20}]
	sess.mu.RUnlock()

	if cacheLen != 6 {
		t.Fatalf("expected 6 retained cache entries (3 per direction), got %d", cacheLen)
	}
	if hasOld || !has18 || !has19 || !has20 {
		t.Fatalf("unexpected retention window: has17=%v has18=%v has19=%v has20=%v", hasOld, has18, has19, has20)
	}

	// Ancient generation lookups must still derive correctly without re-inserting into cache.
	if _, _, err := sess.deriveKeyNonce(DirS2C, 0, 2, 1); err != nil {
		t.Fatal(err)
	}
	sess.mu.RLock()
	afterLen := len(sess.cache)
	sess.mu.RUnlock()
	if afterLen != 6 {
		t.Fatalf("ancient genID polluted cache: len=%d want 6", afterLen)
	}

	// Resetting shared secret clears cache and maxGen tracking.
	if err := sess.SetSharedSecret(siv[:], smac); err != nil {
		t.Fatal(err)
	}
	sess.mu.RLock()
	if len(sess.cache) != 0 || sess.hasMaxGen[0][0] || sess.hasMaxGen[1][0] {
		sess.mu.RUnlock()
		t.Fatal("SetSharedSecret did not reset cache and maxGen state")
	}
	sess.mu.RUnlock()
}

func BenchmarkEAXEncryptTo(b *testing.B) {
	var key, nonce [16]byte
	var hdr [5]byte
	payload := make([]byte, 160)
	var dst [160]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := EAXEncryptTo(dst[:0], key[:], nonce[:], hdr[:], payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEAXDecryptTo(b *testing.B) {
	var key, nonce [16]byte
	var hdr [5]byte
	payload := make([]byte, 160)
	ct, mac, err := EAXEncrypt(key[:], nonce[:], hdr[:], payload)
	if err != nil {
		b.Fatal(err)
	}
	var dst [160]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := EAXDecryptTo(dst[:0], key[:], nonce[:], hdr[:], ct, mac); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSessionEncryptC2STo(b *testing.B) {
	sess := NewSession()
	var siv [64]byte
	var smac [8]byte
	if err := sess.SetSharedSecret(siv[:], smac); err != nil {
		b.Fatal(err)
	}
	var meta [5]byte
	payload := make([]byte, 160)
	var dst [160]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := sess.EncryptC2STo(dst[:0], 0, uint16(i), 0, meta[:], payload, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSessionDecryptS2CTo(b *testing.B) {
	sess := NewSession()
	var siv [64]byte
	var smac [8]byte
	if err := sess.SetSharedSecret(siv[:], smac); err != nil {
		b.Fatal(err)
	}
	var meta [3]byte
	payload := make([]byte, 160)
	key, nonce, err := sess.deriveKeyNonce(DirS2C, 0, 0, 1)
	if err != nil {
		b.Fatal(err)
	}
	ct, mac, err := EAXEncrypt(key[:], nonce[:], meta[:], payload)
	if err != nil {
		b.Fatal(err)
	}
	var dst [160]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := sess.DecryptS2CTo(dst[:0], 0, 1, 0, meta[:], ct, mac, false); err != nil {
			b.Fatal(err)
		}
	}
}
