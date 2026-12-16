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
