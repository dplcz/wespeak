package pipeline

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

func synthToneFrames(frames, chans int, freqHz, amp float64) [][]float32 {
	out := make([][]float32, frames)
	sample := 0
	for f := 0; f < frames; f++ {
		buf := make([]float32, codec.FrameSamplesPerChannel*chans)
		for i := 0; i < codec.FrameSamplesPerChannel; i++ {
			t := float64(sample) / float64(codec.SampleRate)
			sample++
			v := amp * (0.6*math.Sin(2*math.Pi*freqHz*t) + 0.3*math.Sin(2*math.Pi*(freqHz*2.5)*t))
			if chans == 1 {
				buf[i] = float32(v)
			} else {
				vR := amp * (0.6*math.Sin(2*math.Pi*(freqHz*1.25)*t) + 0.3*math.Sin(2*math.Pi*(freqHz*3.0)*t))
				buf[i*2] = float32(v)
				buf[i*2+1] = float32(vR)
			}
		}
		out[f] = buf
	}
	return out
}

func writeStereo48kWAV(path string, interleaved []float32) error {
	dataSize := uint32(len(interleaved) * 2)
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 2) // Stereo
	binary.LittleEndian.PutUint32(buf[24:28], codec.SampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], codec.SampleRate*4)
	binary.LittleEndian.PutUint16(buf[32:34], 4)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	for i, s := range interleaved {
		if s > 1.0 {
			s = 1.0
		} else if s < -1.0 {
			s = -1.0
		}
		v := int16(math.Round(float64(s) * 32767.0))
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(v))
	}
	return os.WriteFile(path, buf, 0o600)
}

func readStereo48kWAV(path string) ([]float32, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pcmBytes := raw[44:]
	out := make([]float32, len(pcmBytes)/2)
	for i := range out {
		s := int16(binary.LittleEndian.Uint16(pcmBytes[i*2 : i*2+2]))
		out[i] = float32(s) / 32768.0
	}
	return out, nil
}

func TestJitterBufferReorderLossWraparoundAndFEC(t *testing.T) {
	// Produce real OpusVoice packets (with FEC enabled) so PacketHasFEC is exercised realistically.
	enc, err := codec.NewEncoder(protocol.CodecOpusVoice, codec.EncoderOptions{Quality: 6, QualitySet: true})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()

	frames := synthToneFrames(8, 1, 240, 0.5)
	opusPkts := make([][]byte, len(frames))
	buf := make([]byte, vproto.MaxC2SVoiceDataSize)
	for i, pcm := range frames {
		n, err := enc.EncodeFloat32(pcm, buf)
		if err != nil {
			t.Fatal(err)
		}
		opusPkts[i] = append([]byte(nil), buf[:n]...)
	}

	jb := NewJitterBuffer(JitterConfig{
		MinDepth:     1,
		InitialDepth: 2,
		MaxDepth:     3,
		MaxPLCFrames: 2,
	})

	now := time.Now()
	// Push across 16-bit wraparound: 0xFFFE, 0x0000 (out-of-order before 0xFFFF!), 0xFFFF, drop 0x0001, push 0x0002, 0x0003(EOS)
	jb.Push(JitterPacket{VoiceID: 0xFFFE, Codec: protocol.CodecOpusVoice, Data: opusPkts[0], ReceivedAt: now})
	jb.Push(JitterPacket{VoiceID: 0x0000, Codec: protocol.CodecOpusVoice, Data: opusPkts[2], ReceivedAt: now})
	jb.Push(JitterPacket{VoiceID: 0xFFFF, Codec: protocol.CodecOpusVoice, Data: opusPkts[1], ReceivedAt: now})
	// Drop 0x0001!
	jb.Push(JitterPacket{VoiceID: 0x0002, Codec: protocol.CodecOpusVoice, Data: opusPkts[4], ReceivedAt: now})
	jb.Push(JitterPacket{VoiceID: 0x0003, Codec: protocol.CodecOpusVoice, EndOfStream: true, ReceivedAt: now})

	// Expect exact playout order: 0xFFFE, 0xFFFF, 0x0000, (FEC or PLC for 0x0001), 0x0002, EOS(0x0003), Silence
	r0 := jb.Pop()
	r1 := jb.Pop()
	r2 := jb.Pop()
	r3 := jb.Pop()
	r4 := jb.Pop()
	r5 := jb.Pop()
	r6 := jb.Pop()

	if r0.Kind != PopPacket || r0.Packet.VoiceID != 0xFFFE {
		t.Fatalf("r0=%+v, want PopPacket 0xFFFE", r0.Kind)
	}
	if r1.Kind != PopPacket || r1.Packet.VoiceID != 0xFFFF {
		t.Fatalf("r1=%+v (vid=0x%04x), want PopPacket 0xFFFF", r1.Kind, r1.Packet.VoiceID)
	}
	if r2.Kind != PopPacket || r2.Packet.VoiceID != 0x0000 {
		t.Fatalf("r2=%+v (vid=0x%04x), want PopPacket 0x0000", r2.Kind, r2.Packet.VoiceID)
	}
	if r3.Kind != PopFEC && r3.Kind != PopPLC {
		t.Fatalf("r3=%v, want PopFEC or PopPLC for missing 0x0001", r3.Kind)
	}
	if r4.Kind != PopPacket || r4.Packet.VoiceID != 0x0002 {
		t.Fatalf("r4=%v (vid=0x%04x), want PopPacket 0x0002", r4.Kind, r4.Packet.VoiceID)
	}
	if r5.Kind != PopEndOfStream {
		t.Fatalf("r5=%v, want PopEndOfStream", r5.Kind)
	}
	if r6.Kind != PopSilence {
		t.Fatalf("r6=%v, want PopSilence after EOS", r6.Kind)
	}

	st := jb.Stats()
	if st.OutOfOrder == 0 || st.PacketsLost != 1 || st.PacketsPlayed != 4 {
		t.Fatalf("unexpected JB stats: %+v", st)
	}
}

func TestTXModesVADHangoverPTTDeafenAndWhisper(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tx := NewTXProcessor(TXConfig{
		CaptureMode:    storage.CaptureModeVAD,
		VADThresholdDB: -35.0,
		VADHangover:    100 * time.Millisecond,
		Codec:          protocol.CodecOpusVoice,
		Quality:        6,
		QualitySet:     true,
		Encrypted:      true,
	})
	defer tx.Close()

	loud := synthToneFrames(1, 1, 300, 0.4)[0]
	silence := make([]float32, codec.FrameSamplesPerChannel)

	// 1. Silence stays inactive in VAD mode.
	res, err := tx.ProcessFrame(silence, 1, t0)
	if err != nil || len(res.Packets) != 0 || res.Level.Active {
		t.Fatalf("expected silence inactive, got pkts=%d active=%v err=%v", len(res.Packets), res.Level.Active, err)
	}

	// 2. Loud frame triggers VAD -> encrypted OpusVoice packet.
	res, err = tx.ProcessFrame(loud, 1, t0.Add(20*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || res.Packets[0].EndOfStream || !res.Packets[0].Encrypted || res.Packets[0].IsWhisper {
		t.Fatalf("expected active voice packet, got %+v err=%v", res.Packets, err)
	}

	// 3. Silence during hangover (60ms < 100ms) keeps transmitting.
	res, err = tx.ProcessFrame(silence, 1, t0.Add(80*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || res.Packets[0].EndOfStream {
		t.Fatalf("expected hangover transmission, got %+v err=%v", res.Packets, err)
	}

	// 4. Silence past hangover (120ms >= 100ms) emits explicit empty EOS packet.
	res, err = tx.ProcessFrame(silence, 1, t0.Add(140*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || !res.Packets[0].EndOfStream {
		t.Fatalf("expected EOS after hangover, got %+v err=%v", res.Packets, err)
	}

	// 5. Next silence produces nothing.
	res, err = tx.ProcessFrame(silence, 1, t0.Add(160*time.Millisecond))
	if err != nil || len(res.Packets) != 0 {
		t.Fatalf("expected no packet after EOS, got %d", len(res.Packets))
	}

	// 6. PTT mode + Deafen blocking TX.
	tx.SetCaptureMode(storage.CaptureModePTT)
	tx.SetPTT(true)
	res, err = tx.ProcessFrame(loud, 1, t0.Add(180*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || res.Packets[0].EndOfStream {
		t.Fatalf("expected PTT packet, got %+v", res.Packets)
	}
	// Deafen (OutputMuted=true) blocks local TX and sends EOS cleanly.
	tx.SetOutputMuted(true)
	res, err = tx.ProcessFrame(loud, 1, t0.Add(200*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || !res.Packets[0].EndOfStream {
		t.Fatalf("expected EOS on deafen, got %+v", res.Packets)
	}
	tx.SetOutputMuted(false)

	// 7. Whisper activation while PTT active -> sends normal voice first, then switches cleanly to Whisper with EOS on normal voice.
	res, err = tx.ProcessFrame(loud, 1, t0.Add(220*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || res.Packets[0].IsWhisper {
		t.Fatalf("expected normal PTT packet, got %+v", res.Packets)
	}
	wTarget := &vproto.WhisperTarget{ClientIDs: []protocol.ClientId{99}}
	if err := tx.SetWhisperTarget(wTarget); err != nil {
		t.Fatal(err)
	}
	if err := tx.SetWhisperActive(true); err != nil {
		t.Fatal(err)
	}
	res, err = tx.ProcessFrame(loud, 1, t0.Add(240*time.Millisecond))
	if err != nil || len(res.Packets) != 2 {
		t.Fatalf("expected 2 packets on Voice->Whisper switch (EOS + Whisper), got %d err=%v", len(res.Packets), err)
	}
	if !res.Packets[0].EndOfStream || res.Packets[0].IsWhisper {
		t.Fatalf("pkt[0] should be normal Voice EOS, got %+v", res.Packets[0])
	}
	if res.Packets[1].EndOfStream || !res.Packets[1].IsWhisper || res.Packets[1].WhisperTarget == nil {
		t.Fatalf("pkt[1] should be active Whisper, got %+v", res.Packets[1])
	}

	// Disable both PTT and Whisper -> sends Whisper EOS.
	tx.SetPTT(false)
	_ = tx.SetWhisperActive(false)
	res, err = tx.ProcessFrame(loud, 1, t0.Add(260*time.Millisecond))
	if err != nil || len(res.Packets) != 1 || !res.Packets[0].EndOfStream || !res.Packets[0].IsWhisper {
		t.Fatalf("expected Whisper EOS, got %+v", res.Packets)
	}
}

func TestOfflineEndToEndVoiceLoopbackWAV(t *testing.T) {
	// Full offline voice loopback:
	// Two speakers (Speaker A OpusVoice mono + Speaker B OpusMusic stereo) -> TX -> gopus encode
	// -> TS3 voice/protocol pack -> AES-128-EAX encrypt across 16-bit PId/GenId wraparound
	// -> decrypt -> unpack -> TalkTracker + Mixer/JitterBuffer (with reorder & packet loss)
	// -> gopus decode (with FEC/PLC) -> multi-speaker mix + per-user volume + soft limiter
	// -> write & read back 48kHz stereo WAV in t.TempDir() -> verify audio integrity.
	siv := make([]byte, 64)
	for i := range siv {
		siv[i] = byte(i + 1)
	}
	sharedMac := [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0x11, 0x22, 0x33, 0x44}
	cryptoSess := crypto.NewSession()
	if err := cryptoSess.SetSharedSecret(siv, sharedMac); err != nil {
		t.Fatal(err)
	}

	txA := NewTXProcessor(TXConfig{
		CaptureMode: storage.CaptureModeContinuous,
		Codec:       protocol.CodecOpusVoice,
		Quality:     6,
		QualitySet:  true,
		Encrypted:   true,
	})
	defer txA.Close()
	txA.seq.Reset(0xFFFD) // Force 16-bit VId wraparound mid-stream!

	txB := NewTXProcessor(TXConfig{
		CaptureMode: storage.CaptureModeContinuous,
		Codec:       protocol.CodecOpusMusic,
		Quality:     8,
		QualitySet:  true,
		Encrypted:   true,
	})
	defer txB.Close()
	txB.seq.Reset(0xFFFE)

	uids := map[protocol.ClientId]string{101: "uid-alice", 102: "uid-bob"}
	mixer := NewMixer(MixerConfig{
		MasterVolume: 1.4, // Intentionally push combined peaks above 1.0 to exercise soft limiter
		UserVolumes:  map[string]float64{"uid-alice": 1.2, "uid-bob": 1.1},
		UIDResolver:  func(id protocol.ClientId) string { return uids[id] },
	})
	tracker := vproto.NewTalkTracker(300 * time.Millisecond)

	const totalFrames = 25 // 500ms of dual-speaker audio
	framesA := synthToneFrames(totalFrames, 1, 220, 0.55)
	framesB := synthToneFrames(totalFrames, 2, 330, 0.55)

	// Encrypt S2C wire datagrams with wrapping PId/GenId (starting at 0xFFFA)
	type wireItem struct {
		raw []byte
		gen uint32
	}
	pID := uint16(0xFFFA)
	genID := uint32(0)
	nextWireID := func() (uint16, uint32) {
		id, g := pID, genID
		pID++
		if pID == 0 {
			genID++
		}
		return id, g
	}

	encryptAsS2C := func(clid protocol.ClientId, txPkt TXPacket) wireItem {
		// Verify C2S encode/decode first
		c2sRaw, err := (vproto.C2SVoicePacket{VoiceID: txPkt.VoiceID, Codec: txPkt.Codec, Data: txPkt.Data}).Encode()
		if err != nil {
			t.Fatalf("C2S encode: %v", err)
		}
		c2sDec, err := vproto.DecodeC2SVoice(c2sRaw)
		if err != nil {
			t.Fatalf("C2S decode: %v", err)
		}

		// Server relays as S2C encrypted Voice packet
		s2cPayload, err := (vproto.S2CVoicePacket{
			VoiceID:  c2sDec.VoiceID,
			ClientID: clid,
			Codec:    c2sDec.Codec,
			Data:     c2sDec.Data,
		}).Encode()
		if err != nil {
			t.Fatalf("S2C encode: %v", err)
		}

		id, g := nextWireID()
		var meta [3]byte
		binary.BigEndian.PutUint16(meta[0:2], id)
		meta[2] = byte(packet.TypeVoice)

		// Encrypt using S2C direction key (reuse session's EncryptC2S? No, test exact S2C key derivation via EAX)
		ct, mac, err := encryptS2CForTest(siv, packet.TypeVoice, g, id, meta[:], s2cPayload)
		if err != nil {
			t.Fatalf("EAX encrypt S2C: %v", err)
		}
		datagram := make([]byte, packet.S2CHeaderSize+len(ct))
		copy(datagram[0:8], mac[:])
		copy(datagram[8:11], meta[:])
		copy(datagram[11:], ct)
		return wireItem{raw: datagram, gen: g}
	}

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Stream packets incrementally at realistic 20ms cadence while popping MixFrame on each tick.
	type scheduledWire struct {
		deliverTick int
		item        wireItem
	}
	var schedule []scheduledWire
	for i := 0; i < totalFrames; i++ {
		now := t0.Add(time.Duration(i) * codec.FrameDuration)
		resA, err := txA.ProcessFrame(framesA[i], 1, now)
		if err != nil || len(resA.Packets) != 1 {
			t.Fatalf("txA frame %d: err=%v pkts=%d", i, err, len(resA.Packets))
		}
		resB, err := txB.ProcessFrame(framesB[i], 2, now)
		if err != nil || len(resB.Packets) != 1 {
			t.Fatalf("txB frame %d: err=%v pkts=%d", i, err, len(resB.Packets))
		}

		// Simulate realistic network impairments:
		// - Drop Alice's frame 10 (triggers FEC/PLC recovery)
		// - Deliver Bob's frame 14 one tick late (after frame 15 -> out-of-order delivery)
		if i != 10 {
			schedule = append(schedule, scheduledWire{deliverTick: i, item: encryptAsS2C(101, resA.Packets[0])})
		}
		deliverB := i
		if i == 14 {
			deliverB = 15
		} else if i == 15 {
			deliverB = 14
		}
		schedule = append(schedule, scheduledWire{deliverTick: deliverB, item: encryptAsS2C(102, resB.Packets[0])})
	}
	// Emit explicit EOS packets for both speakers at tick totalFrames.
	if eosA := txA.FlushEndOfStream(); eosA != nil {
		schedule = append(schedule, scheduledWire{deliverTick: totalFrames, item: encryptAsS2C(101, *eosA)})
	}
	if eosB := txB.FlushEndOfStream(); eosB != nil {
		schedule = append(schedule, scheduledWire{deliverTick: totalFrames, item: encryptAsS2C(102, *eosB)})
	}

	var mixed []float32
	frameOut := make([]float32, StereoFrameSamples)
	activeTicks := 0
	for tick := 0; tick < totalFrames+10; tick++ {
		now := t0.Add(time.Duration(tick) * codec.FrameDuration)
		for _, sw := range schedule {
			if sw.deliverTick != tick {
				continue
			}
			s2cRaw, err := packet.ParseS2C(sw.item.raw)
			if err != nil {
				t.Fatalf("ParseS2C tick=%d: %v", tick, err)
			}
			pt, err := cryptoSess.DecryptS2C(byte(s2cRaw.Type), s2cRaw.PId, sw.item.gen, s2cRaw.Meta[:], s2cRaw.Payload, s2cRaw.MAC, false)
			if err != nil {
				t.Fatalf("DecryptS2C tick=%d pid=0x%04x gen=%d: %v", tick, s2cRaw.PId, sw.item.gen, err)
			}
			vp, err := vproto.DecodeS2CVoice(pt, s2cRaw.Type == packet.TypeVoiceWhisper)
			if err != nil {
				t.Fatalf("DecodeS2CVoice tick=%d: %v", tick, err)
			}
			tracker.OnPacket(vp.ClientID, vp.Whisper, vp.IsEndOfStream(), now)
			mixer.PushPacket(vp, now)
		}
		if n := mixer.MixFrame(frameOut, now); n > 0 {
			activeTicks++
		}
		mixed = append(mixed, frameOut...)
	}

	// After EOS frames, both speakers must be marked silent in TalkTracker.
	if talkA, _ := tracker.State(101); talkA {
		t.Fatal("expected Alice silent after EOS")
	}
	if talkB, _ := tracker.State(102); talkB {
		t.Fatal("expected Bob silent after EOS")
	}

	if activeTicks < totalFrames-4 {
		t.Fatalf("too few active mixed ticks: %d (want >= %d)", activeTicks, totalFrames-4)
	}

	wavPath := filepath.Join(t.TempDir(), "loopback_mixed.wav")
	if err := writeStereo48kWAV(wavPath, mixed); err != nil {
		t.Fatalf("writeStereo48kWAV: %v", err)
	}
	readBack, err := readStereo48kWAV(wavPath)
	if err != nil {
		t.Fatalf("readStereo48kWAV: %v", err)
	}

	rmsDB, peakDB := ComputeAudioLevel(readBack)
	if rmsDB < -25.0 || peakDB > 0.01 {
		t.Fatalf("unexpected loopback WAV levels: rms=%.2f dBFS peak=%.2f dBFS", rmsDB, peakDB)
	}
	stats := mixer.Stats()
	if stats.DecodeErrors != 0 || stats.PacketsLost == 0 || (stats.FECRecovered+stats.PLCCount) == 0 {
		t.Fatalf("unexpected mixer stats: %+v", stats)
	}
	t.Logf("End-to-end loopback OK: activeTicks=%d rms=%.2f dBFS peak=%.2f dBFS stats=%+v",
		activeTicks, rmsDB, peakDB, stats)
}

func encryptS2CForTest(siv []byte, pType packet.PacketType, genID uint32, pID uint16, meta, payload []byte) ([]byte, [8]byte, error) {
	// Derive S2C key/nonce via temporary crypto.Session helper (matching ts3protocol.md §1.6.2).
	tmp := make([]byte, 6+len(siv))
	tmp[0] = byte(crypto.DirS2C)
	tmp[1] = byte(pType) & 0x0F
	binary.BigEndian.PutUint32(tmp[2:6], genID)
	copy(tmp[6:], siv)
	key, nonce := deriveS2CKeyNonce(tmp, pID)
	return crypto.EAXEncrypt(key[:], nonce[:], meta, payload)
}

func deriveS2CKeyNonce(tmp []byte, pID uint16) ([16]byte, [16]byte) {
	h := sha256.Sum256(tmp)
	var key, nonce [16]byte
	copy(key[:], h[:16])
	copy(nonce[:], h[16:32])
	key[0] ^= byte(pID >> 8)
	key[1] ^= byte(pID & 0xFF)
	return key, nonce
}

func TestMixerIdleReclaimOutputMutedAndLegacyCodecSkip(t *testing.T) {
	mixer := NewMixer(MixerConfig{
		IdleTimeout:  200 * time.Millisecond,
		MasterVolume: 1.0,
	})
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Legacy Speex packet must not create decode errors or crash.
	mixer.PushPacket(vproto.S2CVoicePacket{
		VoiceID:  1,
		ClientID: 77,
		Codec:    protocol.CodecSpeexWideband,
		Data:     []byte{0x01, 0x02, 0x03},
	}, t0)

	enc, err := codec.NewEncoder(protocol.CodecOpusVoice, codec.EncoderOptions{Quality: 6, QualitySet: true})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()

	frames := synthToneFrames(4, 1, 250, 0.5)
	buf := make([]byte, vproto.MaxC2SVoiceDataSize)
	for i, pcm := range frames {
		n, err := enc.EncodeFloat32(pcm, buf)
		if err != nil {
			t.Fatal(err)
		}
		mixer.PushPacket(vproto.S2CVoicePacket{
			VoiceID:  uint16(i + 1),
			ClientID: 88,
			Codec:    protocol.CodecOpusVoice,
			Data:     append([]byte(nil), buf[:n]...),
		}, t0.Add(time.Duration(i)*20*time.Millisecond))
	}
	mixer.PushPacket(vproto.S2CVoicePacket{
		VoiceID:  5,
		ClientID: 88,
		Codec:    protocol.CodecOpusVoice,
	}, t0.Add(80*time.Millisecond))

	out := make([]float32, StereoFrameSamples)
	active := 0
	for i := 0; i < 6; i++ {
		if n := mixer.MixFrame(out, t0.Add(time.Duration(i)*20*time.Millisecond)); n > 0 {
			active++
		}
	}
	if active < 3 {
		t.Fatalf("expected active decoded ticks >= 3, got %d", active)
	}

	// After idle timeout passes, inactive decoders are reclaimed cleanly.
	mixer.MixFrame(out, t0.Add(500*time.Millisecond))
	st := mixer.Stats()
	if st.ActiveDecoders != 0 || st.DecodeErrors != 0 {
		t.Fatalf("expected 0 active decoders and 0 decode errors after idle reclaim, got %+v", st)
	}

	// OutputMuted drops incoming audio and produces silence.
	mixer.SetOutputMuted(true)
	n, _ := enc.EncodeFloat32(frames[0], buf)
	mixer.PushPacket(vproto.S2CVoicePacket{
		VoiceID:  10,
		ClientID: 88,
		Codec:    protocol.CodecOpusVoice,
		Data:     append([]byte(nil), buf[:n]...),
	}, t0.Add(600*time.Millisecond))
	if act := mixer.MixFrame(out, t0.Add(620*time.Millisecond)); act != 0 {
		t.Fatalf("expected 0 active streams while OutputMuted, got %d", act)
	}
}

func makeMonoSineFrame(freqHz, rmsDB float64, startSample int) []float32 {
	// For a pure sine wave, peak = rms * sqrt(2).
	peak := math.Pow(10.0, rmsDB/20.0) * math.Sqrt2
	buf := make([]float32, codec.FrameSamplesPerChannel)
	for i := range buf {
		tm := float64(startSample+i) / float64(codec.SampleRate)
		buf[i] = float32(peak * math.Sin(2*math.Pi*freqHz*tm))
	}
	return buf
}

func TestTXVADHysteresisPreRollFadeAndDeferredReset(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tx := NewTXProcessor(TXConfig{
		CaptureMode:      storage.CaptureModeVAD,
		VADThresholdDB:   -45.0,
		VADHysteresisDB:  6.0, // Hold threshold = -51 dBFS
		VADHangover:      100 * time.Millisecond,
		VADPreRollFrames: 3,
		EncoderIdleReset: 1500 * time.Millisecond,
		Codec:            protocol.CodecOpusVoice,
		Quality:          6,
		QualitySet:       true,
		Encrypted:        true,
	})
	defer tx.Close()

	sampleIdx := 0
	nextTick := func(step int) time.Time {
		return t0.Add(time.Duration(step) * codec.FrameDuration)
	}

	// 1. Feed 3 soft speech-onset frames below open threshold (-45 dBFS) -> buffered as pre-roll, not yet sent.
	onsetLevels := []float64{-54.0, -50.0, -47.0}
	for i, db := range onsetLevels {
		f := makeMonoSineFrame(350, db, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		res, err := tx.ProcessFrame(f, 1, nextTick(i))
		if err != nil || len(res.Packets) != 0 || res.Level.Active {
			t.Fatalf("onset frame %d (%.1fdB): expected buffered idle, got pkts=%d active=%v err=%v",
				i, db, len(res.Packets), res.Level.Active, err)
		}
	}

	// 2. Vowel crosses -45 dBFS -> must flush all 3 pre-roll frames + current frame = 4 packets in strict VId order.
	vowel := makeMonoSineFrame(350, -28.0, sampleIdx)
	sampleIdx += codec.FrameSamplesPerChannel
	res, err := tx.ProcessFrame(vowel, 1, nextTick(3))
	if err != nil || len(res.Packets) != 4 {
		t.Fatalf("expected 4 packets (3 pre-roll + 1 current), got %d err=%v", len(res.Packets), err)
	}
	for i := 1; i < len(res.Packets); i++ {
		if res.Packets[i].VoiceID != res.Packets[i-1].VoiceID+1 || res.Packets[i].EndOfStream {
			t.Fatalf("unexpected pre-roll packet sequence at %d: %+v", i, res.Packets)
		}
	}

	// 3. Soft syllables at -49 dBFS (below -45 open, above -51 hold) for 200ms (> 100ms hangover) must stay continuously active!
	tick := 4
	for i := 0; i < 10; i++ {
		soft := makeMonoSineFrame(350, -49.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		res, err = tx.ProcessFrame(soft, 1, nextTick(tick))
		tick++
		if err != nil || len(res.Packets) != 1 || res.Packets[0].EndOfStream || !res.Level.Active {
			t.Fatalf("hysteresis frame %d (-49dB): expected continuous TX, got pkts=%+v active=%v err=%v",
				i, res.Packets, res.Level.Active, err)
		}
	}

	// 4. Drop to -65 dBFS floor for 100ms hangover (5 * 20ms): frames 1..4 stay active (frame 4 fades out), frame 5 emits EOS.
	dec, err := codec.NewDecoder(protocol.CodecOpusVoice)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	// Warm up decoder with a loud frame so decoded tail fade-out reflects actual signal attenuation.
	resWarm, err := tx.ProcessFrame(makeMonoSineFrame(350, -22.0, sampleIdx), 1, nextTick(tick))
	sampleIdx += codec.FrameSamplesPerChannel
	tick++
	if err != nil || len(resWarm.Packets) != 1 {
		t.Fatalf("warmup frame failed: %v", err)
	}
	decBuf := make([]float32, codec.FrameSamplesPerChannel)
	_, _ = dec.DecodeFloat32(resWarm.Packets[0].Data, decBuf)

	var tailDecoded []float32
	for i := 0; i < 4; i++ {
		// Use low-level floor (-60 dBFS, below -51 hold)
		bg := makeMonoSineFrame(350, -60.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		res, err = tx.ProcessFrame(bg, 1, nextTick(tick))
		tick++
		if err != nil || len(res.Packets) != 1 || res.Packets[0].EndOfStream {
			t.Fatalf("hangover frame %d: expected active audio frame, got %+v err=%v", i, res.Packets, err)
		}
		_, _ = dec.DecodeFloat32(res.Packets[0].Data, decBuf)
		if i == 3 {
			tailDecoded = append([]float32(nil), decBuf...)
		}
	}
	// Verify tail frame ends smoothly near zero.
	lastTailRMS, _ := ComputeAudioLevel(tailDecoded[len(tailDecoded)-160:])
	if lastTailRMS > -55.0 {
		t.Fatalf("expected faded-out tail end to be quiet (<= -55 dBFS), got %.2f dBFS", lastTailRMS)
	}

	// 5th silent frame hits 100ms hangover -> emits EOS without immediately resetting Opus encoder!
	eosAt := nextTick(tick)
	tick++
	res, err = tx.ProcessFrame(makeMonoSineFrame(350, -65.0, sampleIdx), 1, eosAt)
	sampleIdx += codec.FrameSamplesPerChannel
	if err != nil || len(res.Packets) != 1 || !res.Packets[0].EndOfStream {
		t.Fatalf("expected EOS on hangover expiry, got %+v err=%v", res.Packets, err)
	}
	if tx.EncoderResets() != 0 {
		t.Fatalf("expected deferred encoder reset (0 resets right after short EOS), got %d", tx.EncoderResets())
	}

	// 5. Resume speaking after 400ms (< 1500ms) -> encoder stays warm (still 0 resets).
	res, err = tx.ProcessFrame(makeMonoSineFrame(350, -26.0, sampleIdx), 1, eosAt.Add(400*time.Millisecond))
	sampleIdx += codec.FrameSamplesPerChannel
	if err != nil || len(res.Packets) == 0 || tx.EncoderResets() != 0 {
		t.Fatalf("short pause resume should NOT reset encoder: pkts=%d resets=%d err=%v", len(res.Packets), tx.EncoderResets(), err)
	}

	// End burst again, then pause 2000ms (>= 1500ms) and resume -> encoder resets once.
	_, _ = tx.ProcessFrame(makeMonoSineFrame(350, -65.0, sampleIdx), 1, eosAt.Add(600*time.Millisecond))
	sampleIdx += codec.FrameSamplesPerChannel
	res, err = tx.ProcessFrame(makeMonoSineFrame(350, -26.0, sampleIdx), 1, eosAt.Add(2600*time.Millisecond))
	sampleIdx += codec.FrameSamplesPerChannel
	if err != nil || len(res.Packets) == 0 || tx.EncoderResets() != 1 {
		t.Fatalf("long pause resume should trigger 1 deferred encoder reset: pkts=%d resets=%d err=%v", len(res.Packets), tx.EncoderResets(), err)
	}

	// 6. Muting must clear buffered pre-roll so pre-mute audio cannot leak upon unmute.
	_ = tx.FlushEndOfStream()
	_, _ = tx.ProcessFrame(makeMonoSineFrame(350, -50.0, sampleIdx), 1, eosAt.Add(2620*time.Millisecond))
	tx.SetInputMuted(true)
	tx.SetInputMuted(false)
	res, err = tx.ProcessFrame(makeMonoSineFrame(350, -25.0, sampleIdx), 1, eosAt.Add(2640*time.Millisecond))
	if err != nil || len(res.Packets) != 1 {
		t.Fatalf("expected pre-roll cleared across mute (1 packet only), got %d err=%v", len(res.Packets), err)
	}
}

func TestSpeechPreprocessorHPFAGCAndNoiseFloorSafety(t *testing.T) {
	dsp := NewSpeechPreprocessor(DefaultSpeechDSPConfig())

	// 1. HPF removes DC bias + 25 Hz rumble while passing 400 Hz speech cleanly.
	sampleIdx := 0
	var rumbleOutRMS float64
	for f := 0; f < 10; f++ {
		buf := make([]float32, codec.FrameSamplesPerChannel)
		for i := range buf {
			tm := float64(sampleIdx) / float64(codec.SampleRate)
			sampleIdx++
			buf[i] = float32(0.15 + 0.20*math.Sin(2*math.Pi*25*tm))
		}
		dsp.Process(buf, 1)
		rumbleOutRMS, _ = ComputeAudioLevel(buf)
	}
	if rumbleOutRMS > -28.0 {
		t.Fatalf("expected DC + 25Hz rumble attenuated well below -28 dBFS, got %.2f dBFS", rumbleOutRMS)
	}

	// 2. Stationary background noise (-58 dBFS) must NOT be amplified above its raw level.
	dsp.Reset()
	var noiseOutDB float64
	for f := 0; f < 20; f++ {
		buf := makeMonoSineFrame(600, -58.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		dsp.Process(buf, 1)
		noiseOutDB, _ = ComputeAudioLevel(buf)
	}
	if noiseOutDB > -57.5 {
		t.Fatalf("expected stationary noise (-58 dBFS) not amplified, got %.2f dBFS", noiseOutDB)
	}

	// 3. Quiet speech (-36 dBFS) above noise floor should be slowly, smoothly lifted toward -24 dBFS.
	var speechOutDB float64
	for f := 0; f < 80; f++ {
		buf := makeMonoSineFrame(440, -36.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		dsp.Process(buf, 1)
		speechOutDB, _ = ComputeAudioLevel(buf)
	}
	if speechOutDB < -29.0 || speechOutDB > -21.0 {
		t.Fatalf("expected quiet speech (-36 dBFS) gently boosted near -24 dBFS, got %.2f dBFS (gain=%.2f dB)",
			speechOutDB, dsp.CurrentGainDB())
	}

	// 4. Optional pause attenuation (when explicitly configured > 0) keeps post-speech noise below raw floor.
	dspAttenCfg := DefaultSpeechDSPConfig()
	dspAttenCfg.MaxNoiseAttenDB = 10.0
	dspAtten := NewSpeechPreprocessor(dspAttenCfg)
	for f := 0; f < 10; f++ {
		buf := makeMonoSineFrame(600, -58.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		dspAtten.Process(buf, 1)
	}
	for f := 0; f < 40; f++ {
		buf := makeMonoSineFrame(440, -34.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		dspAtten.Process(buf, 1)
	}
	var postSpeechNoiseDB float64
	for f := 0; f < 5; f++ {
		buf := makeMonoSineFrame(600, -58.0, sampleIdx)
		sampleIdx += codec.FrameSamplesPerChannel
		dspAtten.Process(buf, 1)
		postSpeechNoiseDB, _ = ComputeAudioLevel(buf)
	}
	if postSpeechNoiseDB > -58.0 {
		t.Fatalf("post-speech background noise with pause attenuation must stay <= -58 dBFS, got %.2f dBFS", postSpeechNoiseDB)
	}

	// 5. Sudden loud clipping spike must be safely bounded inside [-1.0, 1.0].
	spike := make([]float32, codec.FrameSamplesPerChannel)
	for i := range spike {
		tm := float64(sampleIdx+i) / float64(codec.SampleRate)
		spike[i] = float32(1.8 * math.Sin(2*math.Pi*500*tm))
	}
	dsp.Process(spike, 1)
	for i, s := range spike {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s > 1.0001 || s < -1.0001 {
			t.Fatalf("spike sample[%d]=%f out of safe bounds", i, s)
		}
	}

	// 6. Disabling DSP passes samples through bit-identically.
	dsp.SetEnabled(false)
	raw := makeMonoSineFrame(440, -30.0, 0)
	want := append([]float32(nil), raw...)
	dsp.Process(raw, 1)
	for i := range raw {
		if raw[i] != want[i] {
			t.Fatalf("disabled DSP mutated sample[%d]: got %f want %f", i, raw[i], want[i])
		}
	}
}

func makeWhiteNoiseFrame(rmsDB float64, seed uint64) ([]float32, uint64) {
	rmsTarget := math.Pow(10.0, rmsDB/20.0)
	buf := make([]float32, codec.FrameSamplesPerChannel)
	var sumSq float64
	s := seed
	if s == 0 {
		s = 0x9e3779b97f4a7c15
	}
	for i := range buf {
		// Deterministic xorshift64*
		s ^= s >> 12
		s ^= s << 25
		s ^= s >> 27
		u := float64((s*2685821657736338717)>>11) / float64(1<<53)
		v := u*2.0 - 1.0
		buf[i] = float32(v)
		sumSq += v * v
	}
	scale := float32(rmsTarget / math.Sqrt(sumSq/float64(len(buf))))
	for i := range buf {
		buf[i] *= scale
	}
	return buf, s
}

func makeDistantSpeechFrame(rmsDB float64, startSample int) []float32 {
	// Voiced formant-rich speech-like waveform (fundamental ~165 Hz + vowel formants) scaled to rmsDB.
	rmsTarget := math.Pow(10.0, rmsDB/20.0)
	buf := make([]float32, codec.FrameSamplesPerChannel)
	var sumSq float64
	for i := range buf {
		tm := float64(startSample+i) / float64(codec.SampleRate)
		f0 := 165.0 + 12.0*math.Sin(2*math.Pi*3.5*tm)
		env := 0.7 + 0.3*math.Sin(2*math.Pi*4.0*tm)
		v := env * (0.45*math.Sin(2*math.Pi*f0*tm) +
			0.35*math.Sin(2*math.Pi*2*f0*tm) +
			0.25*math.Sin(2*math.Pi*3*f0*tm) +
			0.18*math.Sin(2*math.Pi*5*f0*tm) +
			0.12*math.Sin(2*math.Pi*8*f0*tm) +
			0.08*math.Sin(2*math.Pi*14*f0*tm))
		buf[i] = float32(v)
		sumSq += v * v
	}
	scale := float32(rmsTarget / math.Sqrt(sumSq/float64(len(buf))))
	for i := range buf {
		buf[i] *= scale
	}
	return buf
}

func TestTXAutomaticVADDistantSpeechVsNoiseAndClicks(t *testing.T) {
	dsp := NewSpeechPreprocessor(DefaultSpeechDSPConfig())
	tx := NewTXProcessor(TXConfig{
		CaptureMode:       storage.CaptureModeVAD,
		VADMode:           storage.VADModeAuto,
		VADSensitivity:    0.5,
		VADSensitivitySet: true,
		VADHangover:       160 * time.Millisecond,
		Codec:             protocol.CodecOpusVoice,
		Quality:           6,
		QualitySet:        true,
		Preprocessor:      dsp,
	})
	defer tx.Close()

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	seed := uint64(42)
	sampleIdx := 0

	// 1. Warm up neural detector & noise floor with 25 frames (500ms) of stationary -66 dBFS room noise.
	for i := 0; i < 25; i++ {
		var f []float32
		f, seed = makeWhiteNoiseFrame(-66.0, seed)
		res, err := tx.ProcessFrame(f, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
		tick++
		if err != nil {
			t.Fatalf("noise warmup frame %d: %v", i, err)
		}
		if len(res.Packets) != 0 {
			t.Fatalf("stationary room noise frame %d unexpectedly triggered Auto VAD (prob=%.3f rms=%.1f nf=%.1f)",
				i, res.Level.SpeechProb, res.Level.RMSDB, res.Level.NoiseFloorDB)
		}
	}

	// 2. Speak at distant quiet level (-55 dBFS, 10 dB BELOW the classic -45 dBFS threshold!) -> must trigger!
	txPackets := 0
	var maxProb float64
	for i := 0; i < 25; i++ {
		sp := makeDistantSpeechFrame(-55.0, sampleIdx)
		var bg []float32
		bg, seed = makeWhiteNoiseFrame(-68.0, seed)
		for j := range sp {
			sp[j] += bg[j]
		}
		sampleIdx += codec.FrameSamplesPerChannel
		res, err := tx.ProcessFrame(sp, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
		tick++
		if err != nil {
			t.Fatalf("distant speech frame %d: %v", i, err)
		}
		if res.Level.SpeechProb > maxProb {
			maxProb = res.Level.SpeechProb
		}
		for _, p := range res.Packets {
			if !p.EndOfStream {
				txPackets++
			}
		}
	}
	if txPackets < 15 {
		t.Fatalf("expected Auto VAD to activate smoothly on distant -55 dBFS speech, got only %d audio packets (maxProb=%.3f nf=%.1f)",
			txPackets, maxProb, tx.NoiseFloorDB())
	}
	if dsp.CurrentGainDB() < 2.0 {
		t.Fatalf("expected slow post-VAD AGC to gently lift distant -55 dBFS speech, got gain=%.2f dB", dsp.CurrentGainDB())
	}

	// 3. Return to quiet room noise -> must close cleanly with EOS after hangover.
	sawEOS := false
	for i := 0; i < 15; i++ {
		var f []float32
		f, seed = makeWhiteNoiseFrame(-66.0, seed)
		res, err := tx.ProcessFrame(f, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
		tick++
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Packets {
			if p.EndOfStream {
				sawEOS = true
			}
		}
	}
	if !sawEOS {
		t.Fatal("expected Auto VAD to emit EOS after returning to room noise")
	}

	// 4. Isolated single-frame keyboard click impulse surrounded by room noise -> must NOT trigger Auto VAD.
	click, nextSeed := makeWhiteNoiseFrame(-66.0, seed)
	seed = nextSeed
	click[200] = 0.25
	click[201] = -0.20
	click[202] = 0.12
	resClick, err := tx.ProcessFrame(click, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
	tick++
	if err != nil {
		t.Fatal(err)
	}
	if len(resClick.Packets) != 0 {
		t.Fatalf("isolated click impulse should not trigger Auto VAD (prob=%.3f rms=%.1f)", resClick.Level.SpeechProb, resClick.Level.RMSDB)
	}
	for i := 0; i < 4; i++ {
		var post []float32
		post, seed = makeWhiteNoiseFrame(-66.0, seed)
		resPost, err := tx.ProcessFrame(post, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
		tick++
		if err != nil {
			t.Fatal(err)
		}
		if len(resPost.Packets) != 0 {
			t.Fatalf("post-click room noise frame %d triggered Auto VAD (prob=%.3f)", i, resPost.Level.SpeechProb)
		}
	}

	// 5. Sudden loud stationary white noise (-38 dBFS, +28 dB jump, 7 dB louder than classic -45 dBFS)
	//    turning on: Opus's recurrent GRU takes ~1-1.5s to classify a sudden +28 dB step as stationary,
	//    after which Auto VAD must close cleanly (never lock open) and track noiseFloorDB upward.
	for i := 0; i < 160; i++ {
		var fan []float32
		fan, seed = makeWhiteNoiseFrame(-38.0, seed)
		res, err := tx.ProcessFrame(fan, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
		tick++
		if err != nil {
			t.Fatal(err)
		}
		if i >= 110 && len(res.Packets) != 0 {
			t.Fatalf("settled loud stationary white noise frame %d locked Auto VAD open (prob=%.3f rms=%.1f nf=%.1f)",
				i, res.Level.SpeechProb, res.Level.RMSDB, res.Level.NoiseFloorDB)
		}
	}
	if tx.NoiseFloorDB() < -55.0 {
		t.Fatalf("expected adaptive noise floor to track loud fan upward (> -55 dBFS), got %.1f dBFS", tx.NoiseFloorDB())
	}

	// 6. Steady loud noisy room (-38 dBFS white noise from start) stays silent once warmed up.
	txNoisy := NewTXProcessor(TXConfig{
		CaptureMode:       storage.CaptureModeVAD,
		VADMode:           storage.VADModeAuto,
		VADSensitivity:    0.5,
		VADSensitivitySet: true,
		VADHangover:       160 * time.Millisecond,
		Codec:             protocol.CodecOpusVoice,
		Quality:           6,
		QualitySet:        true,
	})
	defer txNoisy.Close()
	for i := 0; i < 40; i++ {
		var fan []float32
		fan, seed = makeWhiteNoiseFrame(-38.0, seed)
		res, err := txNoisy.ProcessFrame(fan, 1, t0.Add(time.Duration(i)*codec.FrameDuration))
		if err != nil {
			t.Fatal(err)
		}
		if i >= 15 && len(res.Packets) != 0 {
			t.Fatalf("steady loud -38 dBFS room noise frame %d triggered Auto VAD (prob=%.3f nf=%.1f)",
				i, res.Level.SpeechProb, res.Level.NoiseFloorDB)
		}
	}
}

func TestTXTwoStageDSPNoOnsetSuppression(t *testing.T) {
	// With two-stage DSP (HPF pre-VAD, AGC/suppression post-VAD), a -44 dBFS speech onset over
	// a -51 dBFS floor (+7 dB SNR) must NOT be attenuated below a -45 dBFS manual threshold before VAD.
	dsp := NewSpeechPreprocessor(DefaultSpeechDSPConfig())
	tx := NewTXProcessor(TXConfig{
		CaptureMode:    storage.CaptureModeVAD,
		VADMode:        storage.VADModeManual,
		VADThresholdDB: -45.0,
		VADHangover:    100 * time.Millisecond,
		Codec:          protocol.CodecOpusVoice,
		Quality:        6,
		QualitySet:     true,
		Preprocessor:   dsp,
	})
	defer tx.Close()

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := uint64(99)
	for i := 0; i < 10; i++ {
		var bg []float32
		bg, seed = makeWhiteNoiseFrame(-51.0, seed)
		_, _ = tx.ProcessFrame(bg, 1, t0.Add(time.Duration(i)*codec.FrameDuration))
	}

	onset := makeMonoSineFrame(400, -44.0, 0)
	res, err := tx.ProcessFrame(onset, 1, t0.Add(10*codec.FrameDuration))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Level.Active || len(res.Packets) == 0 {
		t.Fatalf("expected -44 dBFS onset to trigger -45 dBFS manual VAD without pre-VAD attenuation, got rms=%.2f active=%v pkts=%d",
			res.Level.RMSDB, res.Level.Active, len(res.Packets))
	}
}

// makeFormantSpeechFrame synthesizes a voiced 48 kHz mono 20 ms frame with 3 vowel formants
// and syllable modulation so neural denoisers (RNNoise) and Opus's SpeechDetector recognize it as speech.
func makeFormantSpeechFrame(frameIdx int, scale float64) []float32 {
	formants := [3][2]float64{{700, 90}, {1220, 110}, {2600, 170}}
	out := make([]float32, codec.FrameSamplesPerChannel)
	base := frameIdx * codec.FrameSamplesPerChannel
	for i := range out {
		t := float64(base+i) / float64(codec.SampleRate)
		env := 0.55 + 0.45*math.Max(0, math.Sin(2*math.Pi*3.0*t))
		var v float64
		for h := 1; h <= 45; h++ {
			freq := 130.0 * float64(h)
			var g float64
			for _, fm := range formants {
				d := (freq - fm[0]) / fm[1]
				g += 1.0 / (1.0 + d*d)
			}
			v += g / float64(h) * math.Cos(2*math.Pi*freq*t+float64(h*h%7))
		}
		out[i] = float32(scale * env * v)
	}
	return out
}

func TestRNNoiseDenoiserSpeechPreservationHangoverAndZeroAllocs(t *testing.T) {
	d, err := NewRNNoiseDenoiser(storage.NoiseSuppressionMedium)
	if err != nil {
		t.Fatalf("NewRNNoiseDenoiser: %v", err)
	}
	if !d.Enabled() || d.Level() != storage.NoiseSuppressionMedium {
		t.Fatalf("unexpected denoiser state: enabled=%v level=%s", d.Enabled(), d.Level())
	}

	// Build 25 noise frames + 35 speech+noise frames + 30 hangover-tail noise frames.
	seed := uint64(0x5eed1234)
	var preNoise, postNoise, preSpeech, postSpeech, preTail, postTail []float32
	var maxNoiseProb, maxSpeechProb, tailProb float64
	for f := 0; f < 90; f++ {
		var noise []float32
		noise, seed = makeWhiteNoiseFrame(-46.0, seed)
		raw := make([]float32, codec.FrameSamplesPerChannel)
		copy(raw, noise)
		if f >= 25 && f < 60 {
			sp := makeFormantSpeechFrame(f, 0.14)
			for i := range raw {
				raw[i] += sp[i]
			}
		}
		buf := append([]float32(nil), raw...)
		prob, active := d.ProcessMono20ms(buf)
		if !active {
			t.Fatal("expected denoiser active=true")
		}
		switch {
		case f >= 10 && f < 24:
			preNoise = append(preNoise, raw...)
			postNoise = append(postNoise, buf...)
			if prob > maxNoiseProb {
				maxNoiseProb = prob
			}
		case f >= 28 && f < 59:
			preSpeech = append(preSpeech, raw...)
			postSpeech = append(postSpeech, buf...)
			if prob > maxSpeechProb {
				maxSpeechProb = prob
			}
		case f >= 63 && f < 88: // 60ms..560ms post-speech hangover tail
			preTail = append(preTail, raw...)
			postTail = append(postTail, buf...)
			if f == 67 {
				tailProb = prob
			}
		}
	}

	preNoiseDB, _ := ComputeAudioLevel(preNoise)
	postNoiseDB, _ := ComputeAudioLevel(postNoise)
	preSpeechDB, _ := ComputeAudioLevel(preSpeech)
	postSpeechDB, _ := ComputeAudioLevel(postSpeech)
	preTailDB, _ := ComputeAudioLevel(preTail)
	postTailDB, _ := ComputeAudioLevel(postTail)

	if postNoiseDB > preNoiseDB-20.0 {
		t.Fatalf("expected >=20 dB stationary noise suppression, got %.1f -> %.1f dBFS", preNoiseDB, postNoiseDB)
	}
	if postTailDB > preTailDB-20.0 {
		t.Fatalf("expected >=20 dB hangover tail noise suppression, got %.1f -> %.1f dBFS", preTailDB, postTailDB)
	}
	if postSpeechDB < preSpeechDB-4.0 {
		t.Fatalf("expected formant speech preserved within 4 dB, got %.1f -> %.1f dBFS", preSpeechDB, postSpeechDB)
	}
	if maxSpeechProb < 0.70 || maxNoiseProb > 0.25 || tailProb > 0.25 {
		t.Fatalf("unexpected RNNoise aligned VAD probs: noise=%.2f speech=%.2f tail=%.2f", maxNoiseProb, maxSpeechProb, tailProb)
	}

	// Verify hot path makes zero heap allocations (both normal and overloaded frames).
	benchFrame := makeFormantSpeechFrame(0, 0.14)
	allocs := testing.AllocsPerRun(50, func() {
		_, _ = d.ProcessMono20ms(benchFrame)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/frame in RNNoise ProcessMono20ms, got %.1f", allocs)
	}
	hotFrame := makeFormantSpeechFrame(0, 1.6)
	hotAllocs := testing.AllocsPerRun(50, func() {
		_, _ = d.ProcessMono20ms(hotFrame)
	})
	if hotAllocs != 0 {
		t.Fatalf("expected 0 allocs/frame in RNNoise ProcessMono20ms on hot input, got %.1f", hotAllocs)
	}
}

func TestTXProcessorRNNoiseDownwardLevelerInputGainAndOpusMusicBypass(t *testing.T) {
	dspCfg := DefaultSpeechDSPConfig()
	dspCfg.Enabled = false
	dspCfg.DownwardLeveler = true
	dsp := NewSpeechPreprocessor(dspCfg)

	tx := NewTXProcessor(TXConfig{
		CaptureMode:       storage.CaptureModeVAD,
		VADMode:           storage.VADModeAuto,
		VADSensitivity:    0.5,
		VADSensitivitySet: true,
		VADHangover:       400 * time.Millisecond,
		NoiseSuppression:  storage.NoiseSuppressionMedium,
		Codec:             protocol.CodecOpusVoice,
		Quality:           6,
		QualitySet:        true,
		Preprocessor:      dsp,
	})
	defer tx.Close()

	dec, err := codec.NewDecoder(protocol.CodecOpusVoice)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := uint64(0x998877)

	// 1. Steady -46 dBFS room noise: RNNoise suppresses floor deeply and Auto VAD stays idle.
	for f := 0; f < 25; f++ {
		var bg []float32
		bg, seed = makeWhiteNoiseFrame(-46.0, seed)
		res, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(f)*codec.FrameDuration))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Packets) != 0 {
			t.Fatalf("frame %d: steady -46 dBFS noise should not open Auto VAD with RNNoise", f)
		}
	}
	if tx.NoiseFloorDB() > -70.0 {
		t.Fatalf("expected denoised noise floor below -70 dBFS, got %.1f dBFS", tx.NoiseFloorDB())
	}

	// 2. Hot speech (~-12 dBFS raw) opens Auto VAD and is gently tamed downward near -18 dBFS (never boosted or crushed).
	var hotDecoded []float32
	pcmOut := make([]float32, codec.FrameSamplesPerChannel)
	txSpeechPackets := 0
	for f := 25; f < 75; f++ {
		var bg []float32
		bg, seed = makeWhiteNoiseFrame(-46.0, seed)
		sp := makeFormantSpeechFrame(f, 0.75) // hot loud mic speech (~-12..-15 dBFS)
		for i := range bg {
			bg[i] += sp[i]
		}
		res, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(f)*codec.FrameDuration))
		if err != nil {
			t.Fatal(err)
		}
		for _, pkt := range res.Packets {
			if !pkt.EndOfStream {
				txSpeechPackets++
				if _, derr := dec.DecodeFloat32(pkt.Data, pcmOut); derr == nil && f >= 55 {
					hotDecoded = append(hotDecoded, pcmOut...)
				}
			}
		}
	}
	if txSpeechPackets < 35 {
		t.Fatalf("expected hot formant speech to stay continuously active, got only %d packets", txSpeechPackets)
	}
	if dsp.CurrentGainDB() >= -1.0 || dsp.CurrentGainDB() < -6.05 {
		t.Fatalf("expected DownwardLeveler to gently attenuate hot speech within [-6, -1] dB, got gain=%.2f dB", dsp.CurrentGainDB())
	}
	hotOutDB, _ := ComputeAudioLevel(hotDecoded)
	if hotOutDB > -15.5 || hotOutDB < -23.0 {
		t.Fatalf("expected DownwardLeveler to pull hot speech gently near -18 dBFS ([-23, -15.5]), got %.2f dBFS", hotOutDB)
	}

	// 3. Hangover tail (first 16 frames = 320 ms after speech stops): packets still transmit cleanly,
	//    but decoded hangover noise is deeply suppressed (below -65 dBFS, vs -46 dBFS raw!).
	var tailDecoded []float32
	sawEOS := false
	for f := 75; f < 105; f++ {
		var bg []float32
		bg, seed = makeWhiteNoiseFrame(-46.0, seed)
		res, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(f)*codec.FrameDuration))
		if err != nil {
			t.Fatal(err)
		}
		for _, pkt := range res.Packets {
			if pkt.EndOfStream {
				sawEOS = true
				continue
			}
			if _, derr := dec.DecodeFloat32(pkt.Data, pcmOut); derr == nil {
				if f >= 79 && f < 91 {
					tailDecoded = append(tailDecoded, pcmOut...)
				}
			}
		}
	}
	if !sawEOS {
		t.Fatal("expected clean EOS after hangover elapsed")
	}
	if len(tailDecoded) > 0 {
		tailOutDB, _ := ComputeAudioLevel(tailDecoded)
		if tailOutDB > -65.0 {
			t.Fatalf("expected RNNoise hangover tail decoded RMS < -65 dBFS (raw was -46 dBFS), got %.2f dBFS", tailOutDB)
		}
	}

	// 4. DownwardLeveler must NEVER apply positive boost on quiet speech (gain stays <= 0 dB).
	dsp.Reset()
	quiet := makeFormantSpeechFrame(0, 0.05) // ~-38 dBFS
	for i := 0; i < 30; i++ {
		buf := append([]float32(nil), quiet...)
		dsp.ProcessPostVAD(buf, 1, true, 0.95, -80.0)
	}
	if dsp.CurrentGainDB() > 0.001 {
		t.Fatalf("DownwardLeveler must never boost quiet speech, got gain=%.3f dB", dsp.CurrentGainDB())
	}

	// 5. SetInputGainDB trims TX output cleanly, and OpusMusic stereo channels bypass RNNoise completely.
	txMusic := NewTXProcessor(TXConfig{
		CaptureMode:      storage.CaptureModeContinuous,
		NoiseSuppression: storage.NoiseSuppressionHigh,
		InputGainDB:      -6.0,
		Codec:            protocol.CodecOpusMusic,
		Quality:          6,
		QualitySet:       true,
	})
	defer txMusic.Close()
	decMusic, err := codec.NewDecoder(protocol.CodecOpusMusic)
	if err != nil {
		t.Fatal(err)
	}
	defer decMusic.Close()

	stereoOut := make([]float32, StereoFrameSamples)
	var musicDecoded []float32
	for f := 0; f < 10; f++ {
		stereoIn := make([]float32, StereoFrameSamples)
		for i := 0; i < codec.FrameSamplesPerChannel; i++ {
			tm := float64(f*codec.FrameSamplesPerChannel+i) / float64(codec.SampleRate)
			s := float32(0.25 * math.Sin(2*math.Pi*440*tm))
			stereoIn[i*2] = s
			stereoIn[i*2+1] = s
		}
		res, err := txMusic.ProcessFrame(stereoIn, 2, t0.Add(time.Duration(f)*codec.FrameDuration))
		if err != nil {
			t.Fatal(err)
		}
		for _, pkt := range res.Packets {
			if _, derr := decMusic.DecodeFloat32(pkt.Data, stereoOut); derr == nil && f >= 3 {
				musicDecoded = append(musicDecoded, stereoOut...)
			}
		}
	}
	// Raw 0.25 sine RMS = -15.05 dBFS; with -6 dB input gain -> ~-21 dBFS (would be -55 dBFS if RNNoise ran on sine!).
	musicDB, _ := ComputeAudioLevel(musicDecoded)
	if musicDB < -24.0 || musicDB > -18.0 {
		t.Fatalf("expected OpusMusic to bypass RNNoise and apply -6 dB InputGainDB (~-21 dBFS), got %.2f dBFS", musicDB)
	}
}

func TestRNNoiseSuddenMicSpikePreservesClarityAndRecoversQuickly(t *testing.T) {
	for _, level := range []storage.NoiseSuppressionLevel{
		storage.NoiseSuppressionMedium,
		storage.NoiseSuppressionHigh,
	} {
		t.Run(string(level), func(t *testing.T) {
			dspCfg := DefaultSpeechDSPConfig()
			dspCfg.Enabled = false
			dspCfg.DownwardLeveler = true
			dsp := NewSpeechPreprocessor(dspCfg)

			tx := NewTXProcessor(TXConfig{
				CaptureMode:       storage.CaptureModeVAD,
				VADMode:           storage.VADModeAuto,
				VADSensitivity:    0.5,
				VADSensitivitySet: true,
				VADHangover:       400 * time.Millisecond,
				NoiseSuppression:  level,
				Codec:             protocol.CodecOpusVoice,
				Quality:           6,
				QualitySet:        true,
				Preprocessor:      dsp,
			})
			defer tx.Close()

			dec, err := codec.NewDecoder(protocol.CodecOpusVoice)
			if err != nil {
				t.Fatal(err)
			}
			defer dec.Close()

			t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			seed := uint64(0x424242)
			pcmOut := make([]float32, codec.FrameSamplesPerChannel)
			tick := 0

			// 1. Warm up background floor.
			for i := 0; i < 15; i++ {
				var bg []float32
				bg, seed = makeWhiteNoiseFrame(-48.0, seed)
				_, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
				tick++
				if err != nil {
					t.Fatal(err)
				}
			}

			// 2. Establish baseline normal speech level.
			var baseDecoded []float32
			for i := 0; i < 25; i++ {
				var bg []float32
				bg, seed = makeWhiteNoiseFrame(-48.0, seed)
				sp := makeFormantSpeechFrame(tick, 0.18)
				for j := range bg {
					bg[j] += sp[j]
				}
				res, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
				tick++
				if err != nil {
					t.Fatal(err)
				}
				for _, pkt := range res.Packets {
					if !pkt.EndOfStream {
						if _, derr := dec.DecodeFloat32(pkt.Data, pcmOut); derr == nil && i >= 10 {
							baseDecoded = append(baseDecoded, pcmOut...)
						}
					}
				}
			}
			baseDB, _ := ComputeAudioLevel(baseDecoded)
			if baseDB < -36.0 {
				t.Fatalf("unexpectedly low baseline speech RMS: %.2f dBFS", baseDB)
			}

			// 3. Sudden loud / overdriven mic volume surge (clipped to [-1, 1] like a hot WASAPI mic).
			var spikeDecoded []float32
			var maxSpikeProb float64
			for i := 0; i < 25; i++ {
				var bg []float32
				bg, seed = makeWhiteNoiseFrame(-48.0, seed)
				sp := makeFormantSpeechFrame(tick, 1.6)
				for j := range bg {
					v := bg[j] + sp[j]
					if v > 1.0 {
						v = 1.0
					} else if v < -1.0 {
						v = -1.0
					}
					bg[j] = v
				}
				res, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
				tick++
				if err != nil {
					t.Fatal(err)
				}
				if res.Level.SpeechProb > maxSpikeProb {
					maxSpikeProb = res.Level.SpeechProb
				}
				if dsp.CurrentGainDB() < downwardMinGainDB-0.05 {
					t.Fatalf("DownwardLeveler over-attenuated sudden loud spike: gain=%.2f dB (< %.1f dB)",
						dsp.CurrentGainDB(), downwardMinGainDB)
				}
				for _, pkt := range res.Packets {
					if !pkt.EndOfStream {
						if _, derr := dec.DecodeFloat32(pkt.Data, pcmOut); derr == nil {
							for idx, s := range pcmOut {
								if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s > 1.15 || s < -1.15 {
									t.Fatalf("decoded spike sample[%d]=%f out of safe bounds", idx, s)
								}
							}
							if i >= 5 {
								spikeDecoded = append(spikeDecoded, pcmOut...)
							}
						}
					}
				}
			}
			if maxSpikeProb < 0.65 {
				t.Fatalf("RNNoise (%s) misclassified sudden loud speech as noise: maxProb=%.2f", level, maxSpikeProb)
			}
			spikeDB, _ := ComputeAudioLevel(spikeDecoded)
			if spikeDB < baseDB {
				t.Fatalf("sudden loud speech collapsed below baseline normal speech: spike=%.2f dBFS < base=%.2f dBFS", spikeDB, baseDB)
			}

			// 4. Return to normal speech for 35 frames (700 ms): attenuation must recover quickly.
			var recoveredDecoded []float32
			for i := 0; i < 35; i++ {
				var bg []float32
				bg, seed = makeWhiteNoiseFrame(-48.0, seed)
				sp := makeFormantSpeechFrame(tick, 0.18)
				for j := range bg {
					bg[j] += sp[j]
				}
				res, err := tx.ProcessFrame(bg, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
				tick++
				if err != nil {
					t.Fatal(err)
				}
				for _, pkt := range res.Packets {
					if !pkt.EndOfStream {
						if _, derr := dec.DecodeFloat32(pkt.Data, pcmOut); derr == nil && i >= 22 {
							recoveredDecoded = append(recoveredDecoded, pcmOut...)
						}
					}
				}
			}
			if dsp.CurrentGainDB() < -0.6 {
				t.Fatalf("DownwardLeveler failed to recover promptly after loud spike: gain=%.2f dB", dsp.CurrentGainDB())
			}
			recDB, _ := ComputeAudioLevel(recoveredDecoded)
			if recDB < baseDB-2.5 {
				t.Fatalf("post-spike normal speech stayed ducked: recovered=%.2f dBFS vs baseline=%.2f dBFS", recDB, baseDB)
			}

			// 5. High positive InputGainDB (+18 dB) on hot speech must stay safely limited without runaway clipping.
			tx.SetInputGainDB(18.0)
			for i := 0; i < 10; i++ {
				sp := makeFormantSpeechFrame(tick, 0.5)
				res, err := tx.ProcessFrame(sp, 1, t0.Add(time.Duration(tick)*codec.FrameDuration))
				tick++
				if err != nil {
					t.Fatal(err)
				}
				for _, pkt := range res.Packets {
					if !pkt.EndOfStream {
						if _, derr := dec.DecodeFloat32(pkt.Data, pcmOut); derr == nil {
							for idx, s := range pcmOut {
								if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s > 1.2 || s < -1.2 {
									t.Fatalf("high InputGain decoded sample[%d]=%f out of safe bounds", idx, s)
								}
							}
						}
					}
				}
			}
		})
	}
}
