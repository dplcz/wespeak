//go:build !android && !ios

package vlan

import (
	"strings"
	"testing"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

func TestReplayWindow256BitBoundaries(t *testing.T) {
	var w ReplayWindow
	if w.Check(0) || w.Commit(0) {
		t.Fatal("seq 0 must always be rejected")
	}
	if !w.Commit(100) {
		t.Fatal("commit 100 failed")
	}
	if !w.Commit(355) { // shift = 255 -> seq 100 moves to bit 255 (word 3, bit 63)
		t.Fatal("commit 355 failed")
	}
	if w.Check(100) || w.Commit(100) {
		t.Fatal("seq 100 at diff=255 must be seen/rejected")
	}
	if !w.Check(101) || !w.Commit(101) { // diff=254 must still be accepted!
		t.Fatal("seq 101 at diff=254 must be accepted")
	}
	if w.Check(99) || w.Commit(99) { // diff=256 must be rejected
		t.Fatal("seq 99 at diff=256 must be rejected")
	}
	// Test cross-word boundary shifts (64, 65, 128, 256).
	if !w.Commit(355 + 65) { // max=420
		t.Fatal("commit 420 failed")
	}
	if w.Check(355) { // diff=65
		t.Fatal("seq 355 must remain seen after shift=65")
	}
	if !w.Check(356) { // diff=64 unseen
		t.Fatal("seq 356 should be unseen")
	}
	if !w.Commit(420 + 256) { // clears entire window
		t.Fatal("commit 676 failed")
	}
	if w.Check(420) { // diff=256
		t.Fatal("seq 420 should be evicted after shift=256")
	}
	w.Reset()
	if !w.Check(1) {
		t.Fatal("reset should reopen window")
	}
}

func TestP2PProtocolBudgetAndSignature(t *testing.T) {
	id, err := ts3crypto.GenerateIdentity(8)
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	omega, err := id.Omega()
	if err != nil {
		t.Fatalf("Omega: %v", err)
	}
	uid := protocol.Uid(ts3crypto.UIDFromOmega(omega))
	cid := protocol.ChannelId(42)

	msg := P2PControlMessage{
		Op:    P2POpOffer,
		V:     1,
		PSID:  "a1b2c3d4e5f60708",
		VSID:  "9f8e7d6c5b4a3210",
		EPKFP: "1a2b3c4d5e6f7081",
		CID32: 305419896,
		NAT:   "cone",
		Delta: 0,
		C: []string{
			"6|240e:3b4:1234:5678:abcd:ef01:2345:6789|54321|120",
			"h|192.168.1.23|54321|110",
			"u|114.242.198.12|54321|95",
			"s|114.242.198.12|61234|85",
			"s|240e:3b4:1234:5678:1122:3344:5566:7788|54321|80",
			"v|100.64.12.34|54321|40",
		},
		TS: time.Now().UnixMilli(),
	}
	if err := SignP2PMessage(id, cid, uid, &msg); err != nil {
		t.Fatalf("SignP2PMessage: %v", err)
	}
	raw, err := MarshalP2PMessage(msg)
	if err != nil {
		t.Fatalf("MarshalP2PMessage: %v", err)
	}
	if len(raw) > MaxP2PControlJSONBytes {
		t.Fatalf("worst-case 6-candidate JSON exceeded 1024B: %dB", len(raw))
	}
	t.Logf("worst-case 6-candidate signed p2p_offer JSON size = %d B", len(raw))

	parsed, err := ParseP2PMessage(raw)
	if err != nil {
		t.Fatalf("ParseP2PMessage: %v", err)
	}
	if err := VerifyP2PSignature(cid, uid, parsed); err != nil {
		t.Fatalf("VerifyP2PSignature: %v", err)
	}
	// Tampering any candidate IP must break signature verification.
	parsed.C[1] = "h|192.168.1.99|54321|110"
	if err := VerifyP2PSignature(cid, uid, parsed); err == nil {
		t.Fatal("expected tampered candidate signature failure")
	}
	// Non-routable / Teredo / WeSpeakVLAN candidates must be rejected.
	for _, bad := range []string{
		"h|10.244.1.2|54321|110",
		"6|2001:0:4136:e378:8000:63bf:3fff:fdd2|54321|120",
		"6|2002:cb00:7101::1|54321|120",
		"6|fe80::1|54321|120",
	} {
		if _, err := DecodeCandidate(bad); err == nil {
			t.Errorf("expected candidate %q rejected", bad)
		}
	}
	// Oversized JSON rejected.
	if _, err := ParseP2PMessage(strings.Repeat("a", MaxP2PControlJSONBytes+1)); err == nil {
		t.Fatal("expected oversized JSON rejected")
	}
}

func TestWVP1WireAndProbeKeys(t *testing.T) {
	kpA, _ := GenerateKeyPair()
	kpB, _ := GenerateKeyPair()
	pubA, pubB := kpA.PublicBytes(), kpB.PublicBytes()
	uidA, uidB := protocol.Uid("aaa_uid"), protocol.Uid("bbb_uid")
	cid := protocol.ChannelId(99)
	pkA, err := DerivePairKeys(kpA, pubB[:], cid, 1, uidA, uidB)
	if err != nil {
		t.Fatalf("DerivePairKeys A: %v", err)
	}
	pkB, err := DerivePairKeys(kpB, pubA[:], cid, 1, uidB, uidA)
	if err != nil {
		t.Fatalf("DerivePairKeys B: %v", err)
	}
	txA, rxA, err := pkA.DeriveP2PProbeKeys(cid, uidA, uidB, "sess01")
	if err != nil {
		t.Fatalf("DeriveP2PProbeKeys A: %v", err)
	}
	txB, rxB, err := pkB.DeriveP2PProbeKeys(cid, uidB, uidA, "sess01")
	if err != nil {
		t.Fatalf("DeriveP2PProbeKeys B: %v", err)
	}
	if txA != rxB || rxA != txB || txA == rxA {
		t.Fatal("probe key symmetry / direction separation failed")
	}

	probe := EncodeWVP1Probe(nil, txA, 0x11223344, 0x9988776655443322, 1234, 5678, true)
	if len(probe) != 42 {
		t.Fatalf("PROBE len = %d, want 42", len(probe))
	}
	hdr, _, err := DecodeAndVerifyWVP1(probe, rxB)
	if err != nil || hdr.ConnID != 0x11223344 || hdr.Seq != 0x9988776655443322 || hdr.Flags&WVP1FlagUseCandidate == 0 {
		t.Fatalf("DecodeAndVerifyWVP1 PROBE failed: hdr=%+v err=%v", hdr, err)
	}
	// Bit flip rejected.
	bad := append([]byte(nil), probe...)
	bad[10] ^= 0x01
	if _, _, err := DecodeAndVerifyWVP1(bad, rxB); err == nil {
		t.Fatal("expected HMAC mismatch on flipped byte")
	}

	pmtud, err := EncodeWVP1PMTUDProbe(txA, 1, 2, WVP1ProbeMTU)
	if err != nil || len(pmtud) != WVP1ProbeMTU {
		t.Fatalf("PMTUD_PROBE len=%d err=%v", len(pmtud), err)
	}
	ack := EncodeWVP1PMTUDAck(nil, txB, 1, 2, WVP1ProbeMTU)
	if len(ack) != WVP1PMTUDAckSize {
		t.Fatalf("PMTUD_ACK len=%d, want %d", len(ack), WVP1PMTUDAckSize)
	}
}

func TestFragsForMaxPayload(t *testing.T) {
	cases := []struct {
		size    int
		maxWire int
		want    int
	}{
		{440, MaxDirectWhisperDataM1, 1},
		{1280, MaxDirectWhisperDataM1, 3},
		{1280, WVP1PromotedMaxPayload, 1},
		{1280, WVP1FloorMTU, 2},
		{440, WVP1FloorMTU, 1},
		{1280, JumboWhisperMaxPayload - 7, 1},
	}
	for _, tc := range cases {
		if got := FragsForMaxPayload(tc.size, tc.maxWire); got != tc.want {
			t.Errorf("FragsForMaxPayload(%d, %d) = %d, want %d", tc.size, tc.maxWire, got, tc.want)
		}
	}
}
