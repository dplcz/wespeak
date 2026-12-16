package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"ts3client/internal/packet"
	tsproto "ts3client/protocol"
)

func TestC2SAndS2CVoiceRoundtrip(t *testing.T) {
	c2s := C2SVoicePacket{
		VoiceID: 0xABCD,
		Codec:   tsproto.CodecOpusVoice,
		Data:    []byte{0x48, 0x01, 0x02, 0x03},
	}
	raw, err := c2s.Encode()
	if err != nil {
		t.Fatalf("Encode C2S voice: %v", err)
	}
	if len(raw) != 7 {
		t.Fatalf("len=%d, want 7", len(raw))
	}
	if raw[0] != 0xAB || raw[1] != 0xCD || raw[2] != byte(tsproto.CodecOpusVoice) {
		t.Fatalf("unexpected header bytes: %x", raw[:3])
	}
	dec, err := DecodeC2SVoice(raw)
	if err != nil {
		t.Fatalf("DecodeC2SVoice: %v", err)
	}
	if dec.VoiceID != c2s.VoiceID || dec.Codec != c2s.Codec || !bytes.Equal(dec.Data, c2s.Data) || dec.IsEndOfStream() {
		t.Fatalf("decoded mismatch: got %+v want %+v", dec, c2s)
	}

	// Empty end-of-stream voice frame (§4.6)
	eos := C2SVoicePacket{VoiceID: 0x0000, Codec: tsproto.CodecOpusMusic}
	eosRaw, err := eos.Encode()
	if err != nil {
		t.Fatalf("Encode EOS: %v", err)
	}
	if len(eosRaw) != C2SVoiceHeaderSize {
		t.Fatalf("EOS len=%d, want %d", len(eosRaw), C2SVoiceHeaderSize)
	}
	eosDec, err := DecodeC2SVoice(eosRaw)
	if err != nil {
		t.Fatalf("DecodeC2SVoice EOS: %v", err)
	}
	if !eosDec.IsEndOfStream() || eosDec.Codec != tsproto.CodecOpusMusic {
		t.Fatalf("expected EOS OpusMusic, got %+v", eosDec)
	}

	// S2C Voice and VoiceWhisper
	for _, whisper := range []bool{false, true} {
		s2c := S2CVoicePacket{
			VoiceID:  0xFFFE,
			ClientID: 42,
			Codec:    tsproto.CodecOpusVoice,
			Data:     []byte{0xDE, 0xAD, 0xBE, 0xEF},
			Whisper:  whisper,
		}
		s2cRaw, err := s2c.Encode()
		if err != nil {
			t.Fatalf("Encode S2C (whisper=%v): %v", whisper, err)
		}
		if len(s2cRaw) != 9 {
			t.Fatalf("S2C len=%d, want 9", len(s2cRaw))
		}
		got, err := DecodeS2CVoice(s2cRaw, whisper)
		if err != nil {
			t.Fatalf("DecodeS2CVoice (whisper=%v): %v", whisper, err)
		}
		if got.VoiceID != s2c.VoiceID || got.ClientID != s2c.ClientID || got.Codec != s2c.Codec ||
			got.Whisper != whisper || !bytes.Equal(got.Data, s2c.Data) {
			t.Fatalf("S2C mismatch: got %+v want %+v", got, s2c)
		}
	}

	// Oversized C2S payload must fail.
	oversized := C2SVoicePacket{
		VoiceID: 1,
		Codec:   tsproto.CodecOpusVoice,
		Data:    make([]byte, MaxC2SVoiceDataSize+1),
	}
	if _, err := oversized.Encode(); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
	if _, err := DecodeC2SVoice([]byte{0x00, 0x01}); !errors.Is(err, ErrPacketTooShort) {
		t.Fatalf("expected ErrPacketTooShort for C2S, got %v", err)
	}
	if _, err := DecodeS2CVoice([]byte{0x00, 0x01, 0x00, 0x02}, false); !errors.Is(err, ErrPacketTooShort) {
		t.Fatalf("expected ErrPacketTooShort for S2C, got %v", err)
	}
}

func TestC2SWhisperDirectNP0Roundtrip(t *testing.T) {
	pkt := C2SWhisperPacket{
		VoiceID: 0x1234,
		Codec:   tsproto.CodecOpusVoice,
		Target: WhisperTarget{
			GroupMode:  false,
			ChannelIDs: []tsproto.ChannelId{7, 0x0102030405060708},
			ClientIDs:  []tsproto.ClientId{11, 512, 65530},
		},
		Data: []byte{0xAA, 0xBB, 0xCC},
	}

	raw, np, err := pkt.Encode()
	if err != nil {
		t.Fatalf("Encode NP=0 whisper: %v", err)
	}
	if np {
		t.Fatal("expected newProtocol=false for direct whisper")
	}
	// Expected header: VId(2) + C(1) + N(1) + M(1) + 2*8 + 3*2 = 27 bytes, + 3 data = 30 bytes
	if len(raw) != 30 {
		t.Fatalf("len=%d, want 30", len(raw))
	}
	if raw[3] != 2 || raw[4] != 3 {
		t.Fatalf("counts N=%d M=%d, want 2, 3", raw[3], raw[4])
	}
	if gotCh1 := binary.BigEndian.Uint64(raw[13:21]); gotCh1 != 0x0102030405060708 {
		t.Fatalf("big-endian channel ID mismatch: 0x%x", gotCh1)
	}
	if gotCl2 := binary.BigEndian.Uint16(raw[25:27]); gotCl2 != 65530 {
		t.Fatalf("big-endian client ID mismatch: %d", gotCl2)
	}

	dec, err := DecodeC2SWhisper(raw, false)
	if err != nil {
		t.Fatalf("DecodeC2SWhisper NP=0: %v", err)
	}
	if dec.Target.GroupMode || dec.VoiceID != pkt.VoiceID || dec.Codec != pkt.Codec {
		t.Fatalf("decoded header mismatch: %+v", dec)
	}
	if len(dec.Target.ChannelIDs) != 2 || dec.Target.ChannelIDs[0] != 7 || dec.Target.ChannelIDs[1] != 0x0102030405060708 {
		t.Fatalf("decoded channels mismatch: %+v", dec.Target.ChannelIDs)
	}
	if len(dec.Target.ClientIDs) != 3 || dec.Target.ClientIDs[0] != 11 || dec.Target.ClientIDs[1] != 512 || dec.Target.ClientIDs[2] != 65530 {
		t.Fatalf("decoded clients mismatch: %+v", dec.Target.ClientIDs)
	}
	if !bytes.Equal(dec.Data, pkt.Data) {
		t.Fatalf("decoded data mismatch: %x vs %x", dec.Data, pkt.Data)
	}

	// Empty direct whisper target must fail validation.
	emptyTarget := C2SWhisperPacket{VoiceID: 1, Codec: tsproto.CodecOpusVoice}
	if _, _, err := emptyTarget.Encode(); !errors.Is(err, ErrInvalidWhisperTarget) {
		t.Fatalf("expected ErrInvalidWhisperTarget, got %v", err)
	}

	// Empty end-of-stream NP=0 whisper (channels only).
	eos := C2SWhisperPacket{
		VoiceID: 99,
		Codec:   tsproto.CodecOpusVoice,
		Target:  WhisperTarget{ClientIDs: []tsproto.ClientId{5}},
	}
	eosRaw, eosNP, err := eos.Encode()
	if err != nil || eosNP {
		t.Fatalf("EOS NP=0 encode failed: np=%v err=%v", eosNP, err)
	}
	eosDec, err := DecodeC2SWhisper(eosRaw, false)
	if err != nil || !eosDec.IsEndOfStream() || len(eosDec.Target.ClientIDs) != 1 || eosDec.Target.ClientIDs[0] != 5 {
		t.Fatalf("EOS NP=0 decode mismatch: %+v err=%v", eosDec, err)
	}
}

func TestC2SWhisperGroupNP1Roundtrip(t *testing.T) {
	cases := []struct {
		name     string
		gType    GroupWhisperType
		gTarget  GroupWhisperTarget
		targetID uint64
		wantID   uint64
	}{
		{"ServerGroup", GroupWhisperServerGroup, GroupWhisperTargetAllChannels, 6, 6},
		{"ChannelGroup", GroupWhisperChannelGroup, GroupWhisperTargetChannelFamily, 12, 12},
		{"ChannelCommander", GroupWhisperChannelCommander, GroupWhisperTargetCompleteChannelFamily, 999, 0},
		{"AllClients", GroupWhisperAllClients, GroupWhisperTargetSubchannels, 777, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkt := C2SWhisperPacket{
				VoiceID: 0xFFFF,
				Codec:   tsproto.CodecOpusMusic,
				Target: WhisperTarget{
					GroupMode:   true,
					GroupType:   tc.gType,
					GroupTarget: tc.gTarget,
					TargetID:    tc.targetID,
				},
				Data: []byte{0x10, 0x20, 0x30, 0x40},
			}
			raw, np, err := pkt.Encode()
			if err != nil {
				t.Fatalf("Encode NP=1: %v", err)
			}
			if !np {
				t.Fatal("expected newProtocol=true for group whisper")
			}
			if len(raw) != C2SWhisperGroupHeaderSize+4 {
				t.Fatalf("len=%d, want %d", len(raw), C2SWhisperGroupHeaderSize+4)
			}
			dec, err := DecodeC2SWhisper(raw, true)
			if err != nil {
				t.Fatalf("DecodeC2SWhisper NP=1: %v", err)
			}
			if !dec.Target.GroupMode || dec.Target.GroupType != tc.gType || dec.Target.GroupTarget != tc.gTarget || dec.Target.TargetID != tc.wantID {
				t.Fatalf("decoded mismatch: got %+v want targetID=%d", dec.Target, tc.wantID)
			}
			if !bytes.Equal(dec.Data, pkt.Data) {
				t.Fatalf("data mismatch: %x vs %x", dec.Data, pkt.Data)
			}
		})
	}

	// Invalid group whisper enums
	bad := C2SWhisperPacket{
		VoiceID: 1,
		Codec:   tsproto.CodecOpusVoice,
		Target:  WhisperTarget{GroupMode: true, GroupType: GroupWhisperType(9), GroupTarget: GroupWhisperTargetCurrentChannel},
	}
	if _, _, err := bad.Encode(); !errors.Is(err, ErrInvalidWhisperTarget) {
		t.Fatalf("expected ErrInvalidWhisperTarget, got %v", err)
	}

	// Oversized NP=1 data
	big := C2SWhisperPacket{
		VoiceID: 1,
		Codec:   tsproto.CodecOpusVoice,
		Target:  WhisperTarget{GroupMode: true, GroupType: GroupWhisperAllClients, GroupTarget: GroupWhisperTargetAllChannels},
		Data:    make([]byte, packet.MaxC2SPayload-C2SWhisperGroupHeaderSize+1),
	}
	if _, _, err := big.Encode(); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
}

func TestVoiceEncryptionRequired(t *testing.T) {
	tr := true
	fl := false

	tests := []struct {
		mode   tsproto.CodecEncryptionMode
		chUnen *bool
		want   bool
	}{
		{tsproto.CodecEncryptionModeForcedOn, &tr, true},
		{tsproto.CodecEncryptionModeForcedOn, &fl, true},
		{tsproto.CodecEncryptionModeForcedOn, nil, true},
		{tsproto.CodecEncryptionModeForcedOff, &tr, false},
		{tsproto.CodecEncryptionModeForcedOff, &fl, false},
		{tsproto.CodecEncryptionModeForcedOff, nil, false},
		{tsproto.CodecEncryptionModePerChannel, &fl, true},  // channel_codec_is_unencrypted=0 => encrypted
		{tsproto.CodecEncryptionModePerChannel, &tr, false}, // channel_codec_is_unencrypted=1 => unencrypted
		{tsproto.CodecEncryptionModePerChannel, nil, false},
	}
	for i, tc := range tests {
		if got := VoiceEncryptionRequired(tc.mode, tc.chUnen); got != tc.want {
			t.Errorf("case %d (mode=%s): got %v, want %v", i, tc.mode, got, tc.want)
		}
	}
}

func TestSeqDiff16AndVoiceSequenceWraparound(t *testing.T) {
	seq := NewVoiceSequence(0xFFFE)
	want := []uint16{0xFFFE, 0xFFFF, 0x0000, 0x0001, 0x0002}
	for i, w := range want {
		if got := seq.Next(); got != w {
			t.Fatalf("step %d: got 0x%04x, want 0x%04x", i, got, w)
		}
	}

	if d := SeqDiff16(0x0002, 0xFFFE); d != 4 {
		t.Fatalf("SeqDiff16(0x0002, 0xFFFE) = %d, want 4", d)
	}
	if d := SeqDiff16(0xFFFE, 0x0002); d != -4 {
		t.Fatalf("SeqDiff16(0xFFFE, 0x0002) = %d, want -4", d)
	}
	if d := SeqDiff16(0x0000, 0xFFFF); d != 1 {
		t.Fatalf("SeqDiff16(0x0000, 0xFFFF) = %d, want 1", d)
	}
	if d := SeqDiff16(0xFFFF, 0x0000); d != -1 {
		t.Fatalf("SeqDiff16(0xFFFF, 0x0000) = %d, want -1", d)
	}
}

func TestTalkTrackerLifecycleAndTimeout(t *testing.T) {
	tracker := NewTalkTracker(300 * time.Millisecond)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Start normal talking
	ch, changed := tracker.OnPacket(10, false, false, t0)
	if !changed || !ch.Talking || ch.Whispering || ch.ClientID != 10 {
		t.Fatalf("unexpected start change: %+v changed=%v", ch, changed)
	}

	// Repeated voice frame does not re-emit state change, but refreshes timestamp
	_, changed = tracker.OnPacket(10, false, false, t0.Add(150*time.Millisecond))
	if changed {
		t.Fatal("expected duplicate voice packet not to trigger change")
	}

	// At t0+350ms, only 200ms since refresh -> must NOT expire yet
	if exp := tracker.Expire(t0.Add(350 * time.Millisecond)); len(exp) != 0 {
		t.Fatalf("unexpected early expiry: %+v", exp)
	}

	// Transition from normal talk to whisper emits change
	ch, changed = tracker.OnPacket(10, true, false, t0.Add(360*time.Millisecond))
	if !changed || !ch.Talking || !ch.Whispering {
		t.Fatalf("expected whisper transition, got %+v changed=%v", ch, changed)
	}

	// Explicit empty end-of-stream packet immediately stops talking
	ch, changed = tracker.OnPacket(10, true, true, t0.Add(380*time.Millisecond))
	if !changed || ch.Talking || ch.Whispering {
		t.Fatalf("expected immediate EOS stop, got %+v changed=%v", ch, changed)
	}
	// Duplicate EOS is a no-op
	if _, changed := tracker.OnPacket(10, true, true, t0.Add(390*time.Millisecond)); changed {
		t.Fatal("expected duplicate EOS not to emit change")
	}

	// Start another client and let it expire after 300ms without EOS packet
	_, changed = tracker.OnPacket(20, false, false, t0.Add(400*time.Millisecond))
	if !changed {
		t.Fatal("expected client 20 start")
	}
	exp := tracker.Expire(t0.Add(700 * time.Millisecond))
	if len(exp) != 1 || exp[0].ClientID != 20 || exp[0].Talking || exp[0].Whispering {
		t.Fatalf("expected client 20 timeout expiry, got %+v", exp)
	}
	if talking, whisp := tracker.State(20); talking || whisp {
		t.Fatalf("expected client 20 silent after expiry, got talking=%v whisp=%v", talking, whisp)
	}
}
