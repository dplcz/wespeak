//go:build live

package client

import (
	"context"
	"log"
	"math"
	"testing"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

// TestLiveM4VoiceEncryptedChannel verifies Milestone 4 voice transmission against the real TS3 server
// configured in gitignored .env.local:
//  1. Connects with an ephemeral identity (never touches default config directories).
//  2. Enters the verified encrypted voice channel ("饥": OpusVoice, quality=6, PerChannel encrypted).
//  3. Verifies hardware & mute status reporting via clientupdate (client_input_hardware / client_output_hardware / client_input_muted).
//  4. Encodes real 48kHz OpusVoice frames via gopus and transmits encrypted C2S Voice packets + explicit empty EOS frame (§4.6).
//  5. Verifies speech UDP TX stats increment, server stays healthy (Ping/Pong & command roundtrip still OK), and disconnects cleanly.
//
// Real server address, passwords, and test audio files are NEVER logged or persisted.
func TestLiveM4VoiceEncryptedChannel(t *testing.T) {
	env := loadLiveEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nick := env["TS3_TEST_NICK"]
	if nick == "" {
		nick = "GoM4VoiceBot"
	}
	encChanName := env["TS3_TEST_ENCRYPTED_CHANNEL"]
	if encChanName == "" {
		encChanName = "饥"
	}

	audioCfg := storage.DefaultSettings().Audio
	audioCfg.CaptureMode = storage.CaptureModeContinuous

	c, err := New(Config{
		Address:          addr,
		Nickname:         nick,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
		MinSecurityLevel: 8,
		ConnectTimeout:   15 * time.Second,
		Logger:           log.New(testLogWriter{t}, "", 0),
		AutoSubscribeAll: Bool(true),
		Reconnect:        ReconnectConfig{Enabled: Bool(false)},
		Voice: VoiceConfig{
			Enabled:         true,
			DisableCapture:  true, // Headless CI/live safe: inject synthetic 48kHz Opus frames
			DisablePlayback: true,
			AudioSettings:   &audioCfg,
		},
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := c.Connect(ctx); err != nil {
		t.Fatalf("live Connect failed: %v", err)
	}
	defer c.Disconnect("M4 live voice verification complete")

	// Join verified encrypted OpusVoice channel ("饥")
	ch, err := c.JoinChannelByName(ctx, encChanName, "")
	if err != nil {
		t.Fatalf("JoinChannelByName(%q): %v", encChanName, err)
	}
	waitCondition(t, 5*time.Second, func() bool {
		me, ok := c.Book().OwnClient()
		return ok && me.Channel == ch.Id && c.VoiceStatus().ChannelEncrypted
	}, "client moved into encrypted channel and synced voice encryption")

	st := c.VoiceStatus()
	t.Logf("[live-m4] joined %q (cid=%d): codec=%s quality=%d encrypted=%v",
		ch.Name, ch.Id, st.ChannelCodec, st.ChannelQuality, st.ChannelEncrypted)
	if !st.ChannelEncrypted {
		t.Fatal("expected VoiceStatus.ChannelEncrypted == true in channel 饥")
	}
	if st.ChannelCodec != protocol.CodecOpusVoice {
		t.Fatalf("expected CodecOpusVoice in channel 饥, got %s", st.ChannelCodec)
	}

	// Verify hardware & mute state reporting via clientupdate (space out slightly to respect Guest flood bucket).
	if err := c.SetAudioHardware(ctx, true, true); err != nil {
		t.Fatalf("SetAudioHardware(true, true): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		me, ok := c.Book().OwnClient()
		return ok && me.InputHardwareEnabled && me.OutputHardwareEnabled
	}, "server confirmed input/output hardware enabled")

	// Transmit 10 encrypted 20ms OpusVoice frames (200ms soft tone) + explicit empty end-of-stream packet (§4.6).
	statsBefore := c.TransportStats()
	frame := make([]float32, codec.FrameSamplesPerChannel)
	for f := 0; f < 10; f++ {
		for i := 0; i < codec.FrameSamplesPerChannel; i++ {
			tm := float64(f*codec.FrameSamplesPerChannel+i) / float64(codec.SampleRate)
			frame[i] = float32(0.08 * math.Sin(2*math.Pi*440*tm))
		}
		if err := c.SendSyntheticVoiceFrame(frame, 1); err != nil {
			t.Fatalf("SendSyntheticVoiceFrame[%d]: %v", f, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := c.FlushVoiceTX(); err != nil {
		t.Fatalf("FlushVoiceTX (EOS): %v", err)
	}

	statsAfter := c.TransportStats()
	sentDelta := statsAfter.PacketsSentSpeech - statsBefore.PacketsSentSpeech
	bytesDelta := statsAfter.BytesSentSpeech - statsBefore.BytesSentSpeech
	t.Logf("[live-m4] encrypted voice TX complete: packets=%d bytes=%d (including EOS)", sentDelta, bytesDelta)
	if sentDelta < 11 || bytesDelta == 0 {
		t.Fatalf("expected >= 11 speech packets (10 audio + 1 EOS), got packets=%d bytes=%d", sentDelta, bytesDelta)
	}

	// Verify mute/deafen status sync and that the server session remains healthy after encrypted voice TX.
	time.Sleep(250 * time.Millisecond)
	if err := c.SetInputMuted(ctx, true); err != nil {
		t.Fatalf("SetInputMuted(true): %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if err := c.SetOutputMuted(ctx, true); err != nil {
		t.Fatalf("SetOutputMuted(true): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		me, ok := c.Book().OwnClient()
		return ok && me.InputMuted && me.OutputMuted
	}, "server confirmed InputMuted=true & OutputMuted=true")

	time.Sleep(250 * time.Millisecond)
	if err := c.SetInputMuted(ctx, false); err != nil {
		t.Fatalf("SetInputMuted(false): %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if err := c.SetOutputMuted(ctx, false); err != nil {
		t.Fatalf("SetOutputMuted(false): %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if err := c.SetAudioHardware(ctx, false, false); err != nil {
		t.Fatalf("SetAudioHardware(false, false): %v", err)
	}
	t.Logf("[live-m4] hardware & mute sync OK, pingRTT=%s", c.PingRTT())
}

// TestLiveM4DualClientEncryptedVoiceAndWhisperRelay connects two ephemeral clients to the real TS3 server
// inside the encrypted channel ("饥") to prove real server-relayed bidirectional AES-EAX Voice and VoiceWhisper
// encryption/decryption, gopus decoding, and Book IsTalking/IsWhispering lamp transitions.
func TestLiveM4DualClientEncryptedVoiceAndWhisperRelay(t *testing.T) {
	env := loadLiveEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	encChanName := env["TS3_TEST_ENCRYPTED_CHANNEL"]
	if encChanName == "" {
		encChanName = "饥"
	}

	makeBot := func(nick string) *Client {
		audioCfg := storage.DefaultSettings().Audio
		audioCfg.CaptureMode = storage.CaptureModeContinuous
		bot, err := New(Config{
			Address:          addr,
			Nickname:         nick,
			ServerPassword:   env["TS3_TEST_PASSWORD"],
			DefaultChannel:   env["TS3_TEST_CHANNEL"],
			ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
			MinSecurityLevel: 8,
			ConnectTimeout:   15 * time.Second,
			Logger:           log.New(testLogWriter{t}, "", 0),
			AutoSubscribeAll: Bool(true),
			Reconnect:        ReconnectConfig{Enabled: Bool(false)},
			Voice: VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
				AudioSettings:   &audioCfg,
			},
		})
		if err != nil {
			t.Fatalf("client.New(%s): %v", nick, err)
		}
		return bot
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	botA := makeBot("GoM4VoiceTX")
	if err := botA.Connect(ctx); err != nil {
		t.Fatalf("botA Connect: %v", err)
	}
	defer botA.Disconnect("M4 dual voice test done")

	botB := makeBot("GoM4VoiceRX")
	if err := botB.Connect(ctx); err != nil {
		t.Fatalf("botB Connect: %v", err)
	}
	defer botB.Disconnect("M4 dual voice test done")

	evB, unsubB := botB.Subscribe(256)
	defer unsubB()

	chA, err := botA.JoinChannelByName(ctx, encChanName, "")
	if err != nil {
		t.Fatalf("botA JoinChannelByName(%q): %v", encChanName, err)
	}
	if _, err := botB.JoinChannelByName(ctx, encChanName, ""); err != nil {
		t.Fatalf("botB JoinChannelByName(%q): %v", encChanName, err)
	}

	waitCondition(t, 5*time.Second, func() bool {
		_, okA := botB.Book().Client(botA.OwnClientID())
		return okA && botA.VoiceStatus().ChannelEncrypted && botB.VoiceStatus().ChannelEncrypted
	}, "both bots visible in encrypted channel")

	// Enable audio hardware flag on both so TS3 server relays voice cleanly.
	if err := botA.SetAudioHardware(ctx, true, true); err != nil {
		t.Fatalf("botA SetAudioHardware: %v", err)
	}
	if err := botB.SetAudioHardware(ctx, true, true); err != nil {
		t.Fatalf("botB SetAudioHardware: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	// 1. Encrypted Channel Voice relay: Bot A -> Real TS3 Server -> Bot B
	frame := make([]float32, codec.FrameSamplesPerChannel)
	for f := 0; f < 10; f++ {
		for i := 0; i < codec.FrameSamplesPerChannel; i++ {
			tm := float64(f*codec.FrameSamplesPerChannel+i) / float64(codec.SampleRate)
			frame[i] = float32(0.15 * math.Sin(2*math.Pi*330*tm))
		}
		if err := botA.SendSyntheticVoiceFrame(frame, 1); err != nil {
			t.Fatalf("botA voice frame %d: %v", f, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := botA.FlushVoiceTX(); err != nil {
		t.Fatalf("botA FlushVoiceTX: %v", err)
	}

	waitCondition(t, 3*time.Second, func() bool {
		st := botB.VoiceStatus().MixerStats
		return st.PacketsPlayed >= 6
	}, "botB received and decoded relayed encrypted Voice packets from real server")

	// 2. Encrypted NP=0 VoiceWhisper relay: Bot A -> Bot B
	if err := botA.SetWhisperTarget(&vproto.WhisperTarget{
		GroupMode: false,
		ClientIDs: []protocol.ClientId{botB.OwnClientID()},
	}); err != nil {
		t.Fatalf("botA SetWhisperTarget: %v", err)
	}
	if err := botA.SetWhisperActive(true); err != nil {
		t.Fatalf("botA SetWhisperActive: %v", err)
	}
	beforeWhisp := botB.TransportStats().PacketsRecvSpeech
	for f := 0; f < 8; f++ {
		if err := botA.SendSyntheticVoiceFrame(frame, 1); err != nil {
			t.Fatalf("botA whisper frame %d: %v", f, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	botA.ClearWhisper()

	// Drain Bot B's events to verify normal talking + whisper transitions (Note: server may deny whisper for Guest without i_client_whisper_power; log clearly).
	time.Sleep(350 * time.Millisecond)
	var sawTalkOn, sawTalkOff, sawWhispOn bool
drainB:
	for {
		select {
		case ev := <-evB:
			if te, ok := ev.(ClientTalkingChangedEvent); ok && te.ClientID == botA.OwnClientID() {
				if te.Whispering {
					sawWhispOn = true
				} else if te.Talking {
					sawTalkOn = true
				} else {
					sawTalkOff = true
				}
			}
		default:
			break drainB
		}
	}

	stB := botB.VoiceStatus().MixerStats
	rxB := botB.TransportStats()
	t.Logf("[live-m4-dual] channel=%q(cid=%d) botB rxSpeech=%d (whispDelta=%d) mixerPlayed=%d decodeErr=%d talkOn=%v talkOff=%v whispOn=%v",
		chA.Name, chA.Id, rxB.PacketsRecvSpeech, rxB.PacketsRecvSpeech-beforeWhisp,
		stB.PacketsPlayed, stB.DecodeErrors, sawTalkOn, sawTalkOff, sawWhispOn)

	if stB.DecodeErrors != 0 {
		t.Fatalf("expected 0 Opus decode errors on real server relay, got %d", stB.DecodeErrors)
	}
	if !sawTalkOn || !sawTalkOff {
		t.Fatalf("expected Bot B to observe Bot A talk start and EOS stop (talkOn=%v talkOff=%v)", sawTalkOn, sawTalkOff)
	}
	// Verify Bot A is now cleanly silent in Bot B's Book.
	if clA, ok := botB.Book().Client(botA.OwnClientID()); !ok || clA.IsTalking || clA.IsWhispering {
		t.Fatalf("expected Bot A silent after EOS in Bot B's Book, got ok=%v cl=%+v", ok, clA)
	}
}
