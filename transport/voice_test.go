package transport

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"log"
	"net"
	"sync"
	"testing"
	"time"

	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

func deriveTestKeyNonce(dir crypto.Direction, pType packet.PacketType, genID uint32, pID uint16, siv []byte) ([16]byte, [16]byte) {
	tmp := make([]byte, 6+len(siv))
	tmp[0] = byte(dir)
	tmp[1] = byte(pType) & 0x0F
	binary.BigEndian.PutUint32(tmp[2:6], genID)
	copy(tmp[6:], siv)
	h := sha256.Sum256(tmp)
	var key, nonce [16]byte
	copy(key[:], h[:16])
	copy(nonce[:], h[16:32])
	key[0] ^= byte(pID >> 8)
	key[1] ^= byte(pID & 0xFF)
	return key, nonce
}

func makeTestTransportWithUDP(t testing.TB, onVoice func(IncomingVoicePacket)) (*Client, *net.UDPConn, []byte, [8]byte) {
	t.Helper()

	srvConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	t.Cleanup(func() { _ = srvConn.Close() })

	cliConn, err := net.DialUDP("udp", nil, srvConn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	t.Cleanup(func() { _ = cliConn.Close() })

	siv := make([]byte, 64)
	for i := range siv {
		siv[i] = byte(0x30 + i)
	}
	sharedMac := [8]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}

	sess := crypto.NewSession()
	if err := sess.SetSharedSecret(siv, sharedMac); err != nil {
		t.Fatalf("SetSharedSecret: %v", err)
	}

	c := &Client{
		cfg: Config{
			Logger:  log.New(io.Discard, "", 0),
			OnVoice: onVoice,
		},
		conn:     cliConn,
		session:  sess,
		clientID: 17,
		pending:  make(map[uint32]*pendingPacket),
		cmdIn:    newCommandStream(1, true),
		cmdLowIn: newCommandStream(0, false),
		stopCh:   make(chan struct{}),
	}
	c.outPId[packet.TypeVoice] = 1
	c.outPId[packet.TypeVoiceWhisper] = 1
	return c, srvConn, siv, sharedMac
}

func TestVoiceSendEncryptedUnencryptedAndWhisperFlags(t *testing.T) {
	c, srvConn, siv, sharedMac := makeTestTransportWithUDP(t, nil)

	readWire := func() []byte {
		t.Helper()
		_ = srvConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 1024)
		n, _, err := srvConn.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("ReadFromUDP: %v", err)
		}
		return append([]byte(nil), buf[:n]...)
	}

	// 1. Encrypted C2S Voice
	vPayload, err := (vproto.C2SVoicePacket{
		VoiceID: 10,
		Codec:   protocol.CodecOpusVoice,
		Data:    []byte{0xAA, 0xBB, 0xCC, 0xDD},
	}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := c.SendVoice(vPayload, true)
	if err != nil || pid != 1 {
		t.Fatalf("SendVoice encrypted: pid=%d err=%v", pid, err)
	}
	raw := readWire()
	if len(raw) != packet.C2SHeaderSize+len(vPayload) {
		t.Fatalf("wire len=%d, want %d", len(raw), packet.C2SHeaderSize+len(vPayload))
	}
	if gotPT := raw[12]; gotPT != byte(packet.TypeVoice) {
		t.Fatalf("PT=0x%02x, want 0x00 (encrypted Voice)", gotPT)
	}
	key, nonce := deriveTestKeyNonce(crypto.DirC2S, packet.TypeVoice, 0, pid, siv)
	var mac [8]byte
	copy(mac[:], raw[0:8])
	dec, err := crypto.EAXDecrypt(key[:], nonce[:], raw[8:13], raw[13:], mac)
	if err != nil {
		t.Fatalf("server decrypt C2S Voice failed: %v", err)
	}
	if !bytes.Equal(dec, vPayload) {
		t.Fatalf("decrypted payload mismatch: %x vs %x", dec, vPayload)
	}

	// 2. Unencrypted C2S Voice (FlagUnencrypted + SharedMac)
	pid2, err := c.SendVoice(vPayload, false)
	if err != nil || pid2 != 2 {
		t.Fatalf("SendVoice unencrypted: pid=%d err=%v", pid2, err)
	}
	raw2 := readWire()
	if gotPT := raw2[12]; gotPT != (packet.FlagUnencrypted | byte(packet.TypeVoice)) {
		t.Fatalf("PT=0x%02x, want 0x80", gotPT)
	}
	if !bytes.Equal(raw2[0:8], sharedMac[:]) {
		t.Fatalf("unencrypted MAC=%x, want SharedMac=%x", raw2[0:8], sharedMac)
	}
	if !bytes.Equal(raw2[13:], vPayload) {
		t.Fatalf("unencrypted payload mismatch")
	}

	// 3. Encrypted NP=0 VoiceWhisper
	wNP0, np0, err := (vproto.C2SWhisperPacket{
		VoiceID: 11,
		Codec:   protocol.CodecOpusVoice,
		Target:  vproto.WhisperTarget{ClientIDs: []protocol.ClientId{5, 9}},
		Data:    []byte{0x01, 0x02},
	}).Encode()
	if err != nil || np0 {
		t.Fatalf("encode NP=0 whisper: np=%v err=%v", np0, err)
	}
	wpid1, err := c.SendVoiceWhisper(wNP0, np0, true)
	if err != nil || wpid1 != 1 {
		t.Fatalf("SendVoiceWhisper NP=0: pid=%d err=%v", wpid1, err)
	}
	wraw1 := readWire()
	if gotPT := wraw1[12]; gotPT != byte(packet.TypeVoiceWhisper) {
		t.Fatalf("NP=0 whisper PT=0x%02x, want 0x01", gotPT)
	}
	wKey1, wNonce1 := deriveTestKeyNonce(crypto.DirC2S, packet.TypeVoiceWhisper, 0, wpid1, siv)
	copy(mac[:], wraw1[0:8])
	wdec1, err := crypto.EAXDecrypt(wKey1[:], wNonce1[:], wraw1[8:13], wraw1[13:], mac)
	if err != nil || !bytes.Equal(wdec1, wNP0) {
		t.Fatalf("decrypt NP=0 whisper failed: err=%v", err)
	}

	// 4. Unencrypted NP=1 Group VoiceWhisper
	wNP1, np1, err := (vproto.C2SWhisperPacket{
		VoiceID: 12,
		Codec:   protocol.CodecOpusMusic,
		Target: vproto.WhisperTarget{
			GroupMode:   true,
			GroupType:   vproto.GroupWhisperServerGroup,
			GroupTarget: vproto.GroupWhisperTargetAllChannels,
			TargetID:    6,
		},
		Data: []byte{0x99},
	}).Encode()
	if err != nil || !np1 {
		t.Fatalf("encode NP=1 whisper: np=%v err=%v", np1, err)
	}
	wpid2, err := c.SendVoiceWhisper(wNP1, np1, false)
	if err != nil || wpid2 != 2 {
		t.Fatalf("SendVoiceWhisper NP=1: pid=%d err=%v", wpid2, err)
	}
	wraw2 := readWire()
	wantPT := packet.FlagUnencrypted | packet.FlagNewProtocol | byte(packet.TypeVoiceWhisper)
	if gotPT := wraw2[12]; gotPT != wantPT {
		t.Fatalf("NP=1 unencrypted whisper PT=0x%02x, want 0x%02x", gotPT, wantPT)
	}
	if !bytes.Equal(wraw2[0:8], sharedMac[:]) || !bytes.Equal(wraw2[13:], wNP1) {
		t.Fatalf("NP=1 unencrypted whisper MAC or payload mismatch")
	}

	stats := c.Stats()
	if stats.PacketsSentSpeech != 4 || stats.BytesSentSpeech == 0 {
		t.Fatalf("unexpected speech TX stats: %+v", stats)
	}
}

func TestVoiceAndWhisperGenIDWraparoundC2SAndS2C(t *testing.T) {
	var (
		mu       sync.Mutex
		received []IncomingVoicePacket
	)
	c, srvConn, siv, sharedMac := makeTestTransportWithUDP(t, func(pkt IncomingVoicePacket) {
		pkt.Payload = append([]byte(nil), pkt.Payload...)
		mu.Lock()
		received = append(received, pkt)
		mu.Unlock()
	})

	// Test C2S wraparound for both TypeVoice and TypeVoiceWhisper independently: 0xFFFE -> 0xFFFF -> 0x0000 -> 0x0001 -> 0x0002
	c.outPId[packet.TypeVoice] = 0xFFFE
	c.outGenID[packet.TypeVoice] = 0
	c.outPId[packet.TypeVoiceWhisper] = 0xFFFE
	c.outGenID[packet.TypeVoiceWhisper] = 3 // Distinct generation to verify independence

	expectSeq := []struct {
		pid uint16
		gen uint32
	}{
		{0xFFFE, 0},
		{0xFFFF, 0},
		{0x0000, 1},
		{0x0001, 1},
		{0x0002, 1},
	}

	for _, step := range expectSeq {
		payload := []byte{byte(step.pid >> 8), byte(step.pid), byte(protocol.CodecOpusVoice), 0x42}
		// Voice
		vpid, err := c.SendVoice(payload, true)
		if err != nil || vpid != step.pid {
			t.Fatalf("SendVoice pid=%d want %d err=%v", vpid, step.pid, err)
		}
		buf := make([]byte, 512)
		_ = srvConn.SetReadDeadline(time.Now().Add(time.Second))
		n, _, err := srvConn.ReadFromUDP(buf)
		if err != nil {
			t.Fatal(err)
		}
		key, nonce := deriveTestKeyNonce(crypto.DirC2S, packet.TypeVoice, step.gen, step.pid, siv)
		var mac [8]byte
		copy(mac[:], buf[0:8])
		pt, err := crypto.EAXDecrypt(key[:], nonce[:], buf[8:13], buf[13:n], mac)
		if err != nil || !bytes.Equal(pt, payload) {
			t.Fatalf("Voice C2S wrap decrypt pid=0x%04x gen=%d failed: %v", step.pid, step.gen, err)
		}

		// VoiceWhisper (gen starts at 3 -> wraps to 4)
		wpid, err := c.SendVoiceWhisper(payload, false, true)
		if err != nil || wpid != step.pid {
			t.Fatalf("SendVoiceWhisper pid=%d want %d err=%v", wpid, step.pid, err)
		}
		n, _, err = srvConn.ReadFromUDP(buf)
		if err != nil {
			t.Fatal(err)
		}
		wKey, wNonce := deriveTestKeyNonce(crypto.DirC2S, packet.TypeVoiceWhisper, step.gen+3, step.pid, siv)
		copy(mac[:], buf[0:8])
		pt, err = crypto.EAXDecrypt(wKey[:], wNonce[:], buf[8:13], buf[13:n], mac)
		if err != nil || !bytes.Equal(pt, payload) {
			t.Fatalf("Whisper C2S wrap decrypt pid=0x%04x gen=%d failed: %v", step.pid, step.gen+3, err)
		}
	}

	// Test S2C out-of-order decryption across 0xFFFE -> 0x0000 -> 0xFFFF -> 0x0001 -> 0x0002
	// for both TypeVoice and TypeVoiceWhisper, plus unencrypted SharedMac validation.
	buildEncryptedS2C := func(pType packet.PacketType, pid uint16, gen uint32, payload []byte) *packet.S2CPacket {
		var meta [3]byte
		binary.BigEndian.PutUint16(meta[0:2], pid)
		meta[2] = byte(pType)
		key, nonce := deriveTestKeyNonce(crypto.DirS2C, pType, gen, pid, siv)
		ct, mac, err := crypto.EAXEncrypt(key[:], nonce[:], meta[:], payload)
		if err != nil {
			t.Fatal(err)
		}
		return &packet.S2CPacket{
			MAC:     mac,
			PId:     pid,
			Flags:   0,
			Type:    pType,
			Meta:    meta,
			Payload: ct,
		}
	}

	c.voiceInGen = ackGenTracker{initialized: true, lastPId: 0xFFFD, genID: 0}
	c.whisperInGen = ackGenTracker{initialized: true, lastPId: 0xFFFD, genID: 2}

	s2cArrival := []struct {
		pid uint16
		gen uint32
	}{
		{0xFFFE, 0},
		{0x0000, 1}, // arrives BEFORE 0xFFFF!
		{0xFFFF, 0}, // late previous-generation packet!
		{0x0001, 1},
		{0x0002, 1},
	}

	for _, step := range s2cArrival {
		vp, _ := (vproto.S2CVoicePacket{VoiceID: step.pid, ClientID: 8, Codec: protocol.CodecOpusVoice, Data: []byte{0x77}}).Encode()
		c.handlePostHandshakePacket(buildEncryptedS2C(packet.TypeVoice, step.pid, step.gen, vp))

		wp, _ := (vproto.S2CVoicePacket{VoiceID: step.pid, ClientID: 9, Codec: protocol.CodecOpusVoice, Data: []byte{0x88}, Whisper: true}).Encode()
		c.handlePostHandshakePacket(buildEncryptedS2C(packet.TypeVoiceWhisper, step.pid, step.gen+2, wp))
	}

	// Unencrypted S2C Voice with valid SharedMac must pass; tampered SharedMac must be dropped.
	plainPayload, _ := (vproto.S2CVoicePacket{VoiceID: 0x0003, ClientID: 8, Codec: protocol.CodecOpusVoice, Data: []byte{0x55}}).Encode()
	validPlain := &packet.S2CPacket{
		MAC:     sharedMac,
		PId:     0x0003,
		Flags:   packet.FlagUnencrypted,
		Type:    packet.TypeVoice,
		Payload: plainPayload,
	}
	c.handlePostHandshakePacket(validPlain)

	badMac := sharedMac
	badMac[0] ^= 0xFF
	tamperedPlain := &packet.S2CPacket{
		MAC:     badMac,
		PId:     0x0004,
		Flags:   packet.FlagUnencrypted,
		Type:    packet.TypeVoice,
		Payload: plainPayload,
	}
	c.handlePostHandshakePacket(tamperedPlain)

	mu.Lock()
	gotCount := len(received)
	last := received[len(received)-1]
	mu.Unlock()

	// 5 Voice + 5 Whisper + 1 valid unencrypted Voice = 11 packets (tampered dropped)
	if gotCount != 11 {
		t.Fatalf("received %d valid voice packets, want 11", gotCount)
	}
	if last.Encrypted || last.PacketID != 0x0003 || !bytes.Equal(last.Payload, plainPayload) {
		t.Fatalf("unexpected last unencrypted packet: %+v", last)
	}
	if c.voiceInGen.genID != 1 || c.voiceInGen.lastPId != 0x0003 {
		t.Fatalf("unexpected voiceInGen state: %+v", c.voiceInGen)
	}
	if c.whisperInGen.genID != 3 || c.whisperInGen.lastPId != 0x0002 {
		t.Fatalf("unexpected whisperInGen state: %+v", c.whisperInGen)
	}
}

func BenchmarkSendVoiceEncrypted(b *testing.B) {
	c, srvConn, _, _ := makeTestTransportWithUDP(b, nil)
	go func() {
		var buf [512]byte
		for {
			if _, _, err := srvConn.ReadFromUDP(buf[:]); err != nil {
				return
			}
		}
	}()
	payload := make([]byte, 160)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.SendVoice(payload, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHandleVoiceEncrypted(b *testing.B) {
	c, _, siv, _ := makeTestTransportWithUDP(b, func(pkt IncomingVoicePacket) {})
	payload := make([]byte, 160)
	var meta [3]byte
	binary.BigEndian.PutUint16(meta[0:2], 1)
	meta[2] = byte(packet.TypeVoice)
	key, nonce := deriveTestKeyNonce(crypto.DirS2C, packet.TypeVoice, 0, 1, siv)
	ct, mac, err := crypto.EAXEncrypt(key[:], nonce[:], meta[:], payload)
	if err != nil {
		b.Fatal(err)
	}
	pkt := &packet.S2CPacket{
		MAC:     mac,
		PId:     1,
		Type:    packet.TypeVoice,
		Meta:    meta,
		Payload: ct,
	}
	var ptBuf [packet.MaxPacketSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.handlePostHandshakePacketTo(pkt, ptBuf[:0])
	}
}
