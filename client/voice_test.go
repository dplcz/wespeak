package client

import (
	"context"
	"math"
	"testing"
	"time"

	"ts3client/internal/packet"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

func synthTestFrame(chans int) []float32 {
	out := make([]float32, codec.FrameSamplesPerChannel*chans)
	for i := 0; i < codec.FrameSamplesPerChannel; i++ {
		t := float64(i) / float64(codec.SampleRate)
		v := float32(0.45 * math.Sin(2*math.Pi*260*t))
		if chans == 1 {
			out[i] = v
		} else {
			out[i*2] = v
			out[i*2+1] = v
		}
	}
	return out
}

func TestClientVoiceEncryptionSwitchWhisperAndTalkingEvents(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()

	audioCfg := storage.DefaultSettings().Audio
	audioCfg.CaptureMode = storage.CaptureModeContinuous

	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "VoiceSDKBot",
		MinSecurityLevel:       0,
		AllowCustomLicenseRoot: true,
		Reconnect:        ReconnectConfig{Enabled: Bool(false)},
		Voice: VoiceConfig{
			Enabled:         true,
			DisableCapture:  true, // Headless deterministic test: no host mic/speaker touched
			DisablePlayback: true,
			AudioSettings:   &audioCfg,
			TalkTimeout:     150 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	evCh, unsub := c.Subscribe(128)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Disconnect("voice test done")

	// Wait for initial hardware=false sync (since DisableCapture/DisablePlayback = true).
	waitCondition(t, 2*time.Second, func() bool {
		me, ok := c.Book().OwnClient()
		return ok && !me.InputHardwareEnabled && !me.OutputHardwareEnabled
	}, "client_input_hardware=0 and client_output_hardware=0 reported via clientupdate")

	// Channel 1 is unencrypted -> TX must send unencrypted Voice with SharedMac.
	if c.IsCurrentChannelVoiceEncrypted() {
		t.Fatal("expected channel 1 to be unencrypted")
	}
	if err := c.SendSyntheticVoiceFrame(synthTestFrame(1), 1); err != nil {
		t.Fatalf("SendSyntheticVoiceFrame ch1: %v", err)
	}
	if err := c.FlushVoiceTX(); err != nil {
		t.Fatalf("FlushVoiceTX ch1: %v", err)
	}

	waitCondition(t, 2*time.Second, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return len(srv.rxVoices) >= 2
	}, "2 unencrypted C2S voice packets (frame + EOS)")

	srv.mu.Lock()
	if srv.rxVoices[0].encrypted || srv.rxVoices[1].encrypted {
		t.Fatalf("expected unencrypted voice in channel 1, got %+v", srv.rxVoices)
	}
	eos0, err := vproto.DecodeC2SVoice(srv.rxVoices[1].payload)
	srv.mu.Unlock()
	if err != nil || !eos0.IsEndOfStream() {
		t.Fatalf("expected EOS packet in ch1, got %+v err=%v", eos0, err)
	}

	// Move to Channel 2 ("饥", channel_codec_is_unencrypted=0) -> TX must auto-switch to encrypted Voice!
	if _, err := c.JoinChannelByName(ctx, "饥", ""); err != nil {
		t.Fatalf("JoinChannelByName(饥): %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		return c.IsCurrentChannelVoiceEncrypted() && c.VoiceStatus().ChannelEncrypted
	}, "voice engine synced encrypted channel 饥")

	if err := c.SendSyntheticVoiceFrame(synthTestFrame(1), 1); err != nil {
		t.Fatalf("SendSyntheticVoiceFrame ch2: %v", err)
	}
	// Switch to Whisper NP=1 GroupWhisper while transmitting -> sends Voice EOS + encrypted Whisper!
	if err := c.SetWhisperTarget(&vproto.WhisperTarget{
		GroupMode:   true,
		GroupType:   vproto.GroupWhisperAllClients,
		GroupTarget: vproto.GroupWhisperTargetAllChannels,
	}); err != nil {
		t.Fatalf("SetWhisperTarget: %v", err)
	}
	if err := c.SetWhisperActive(true); err != nil {
		t.Fatalf("SetWhisperActive: %v", err)
	}
	if err := c.SendSyntheticVoiceFrame(synthTestFrame(1), 1); err != nil {
		t.Fatalf("SendSyntheticVoiceFrame whisper: %v", err)
	}
	c.ClearWhisper()

	waitCondition(t, 2*time.Second, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return len(srv.rxVoices) >= 6
	}, "encrypted voice + voice EOS + encrypted NP=1 whisper + whisper EOS")

	srv.mu.Lock()
	encVoice := srv.rxVoices[2]
	encWhisper := srv.rxVoices[4]
	srv.mu.Unlock()
	if !encVoice.encrypted || encVoice.pType != packet.TypeVoice {
		t.Fatalf("expected encrypted Voice in channel 饥, got %+v", encVoice)
	}
	if !encWhisper.encrypted || encWhisper.pType != packet.TypeVoiceWhisper || (encWhisper.flags&packet.FlagNewProtocol) == 0 {
		t.Fatalf("expected encrypted NP=1 VoiceWhisper, got %+v", encWhisper)
	}

	// Add remote client 9 to channel 2 so Book tracks its talking/whispering flags.
	srv.pushCmd(`notifycliententerview cfid=0 ctid=2 reasonid=0 clid=9 client_unique_identifier=remoteUID9= client_nickname=RemoteSpeaker client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=109 client_channel_group_id=8 client_servergroups=8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=50 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country client_channel_group_inherited_channel_id=2 client_badges`, false)
	waitCondition(t, 2*time.Second, func() bool {
		_, ok := c.Book().Client(9)
		return ok
	}, "remote client 9 entered Book")

	// Encrypted continuous silence must reach the decoder without creating
	// even a brief normal speaking event. The next whisper must still work.
	enc, err := codec.NewEncoder(protocol.CodecOpusVoice, codec.EncoderOptions{Quality: 6, QualitySet: true})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	pktBuf := make([]byte, vproto.MaxC2SVoiceDataSize)
	for id := uint16(1); id <= 6; id++ {
		n, err := enc.EncodeFloat32(make([]float32, codec.FrameSamplesPerChannel), pktBuf)
		if err != nil {
			t.Fatal(err)
		}
		data, err := (vproto.S2CVoicePacket{VoiceID: id, ClientID: 9, Codec: protocol.CodecOpusVoice, Data: pktBuf[:n]}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		srv.pushVoice(packet.TypeVoice, true, data)
	}
	// Incoming S2C VoiceWhisper from remote client 9 -> Book.IsWhispering=true -> timeout after 150ms -> false!
	n, _ := enc.EncodeFloat32(synthTestFrame(1), pktBuf)
	s2cWhisp, _ := (vproto.S2CVoicePacket{
		VoiceID:  7,
		ClientID: 9,
		Codec:    protocol.CodecOpusVoice,
		Data:     pktBuf[:n],
		Whisper:  true,
	}).Encode()
	srv.pushVoice(packet.TypeVoiceWhisper, true, s2cWhisp)

	waitCondition(t, 2*time.Second, func() bool {
		cl, ok := c.Book().Client(9)
		return ok && cl.IsTalking && cl.IsWhispering
	}, "remote client 9 marked talking+whispering")

	// Wait for 150ms talk timeout expiry -> client 9 must automatically return to silent!
	waitCondition(t, 2*time.Second, func() bool {
		cl, ok := c.Book().Client(9)
		return ok && !cl.IsTalking && !cl.IsWhispering
	}, "remote client 9 auto-expired to silent")

	if stats := c.VoiceStatus().MixerStats; stats.PacketsPlayed < 7 || stats.ActiveTalkers != 0 {
		t.Errorf("expected all silent frames and whisper played with no remaining speakers: %+v", stats)
	}

	// Drain event bus and confirm ClientTalkingChangedEvent was emitted.
	var sawTalkOn, sawTalkOff bool
	drainDeadline := time.After(300 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-evCh:
			if te, ok := ev.(ClientTalkingChangedEvent); ok && te.ClientID == 9 {
				if te.Talking && !te.Whispering {
					t.Error("silent voice packets raised a speaking event")
				}
				if te.Talking && te.Whispering {
					sawTalkOn = true
				}
				if !te.Talking && !te.Whispering {
					sawTalkOff = true
				}
			}
		case <-drainDeadline:
			break drain
		}
	}
	if !sawTalkOn || !sawTalkOff {
		t.Fatalf("expected ClientTalkingChangedEvent on+off for client 9, got on=%v off=%v", sawTalkOn, sawTalkOff)
	}

	// Test SetInputMuted and SetOutputMuted (Deafen blocks TX without mutating InputMuted)
	if err := c.SetOutputMuted(ctx, true); err != nil {
		t.Fatalf("SetOutputMuted(true): %v", err)
	}
	srv.mu.Lock()
	beforeDeafen := len(srv.rxVoices)
	srv.mu.Unlock()
	if err := c.SendSyntheticVoiceFrame(synthTestFrame(1), 1); err != nil {
		t.Fatalf("SendSyntheticVoiceFrame while deafened: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	srv.mu.Lock()
	afterDeafen := len(srv.rxVoices)
	srv.mu.Unlock()
	if afterDeafen != beforeDeafen {
		t.Fatalf("expected deafen to suppress TX, sent %d packets", afterDeafen-beforeDeafen)
	}
	me, _ := c.Book().OwnClient()
	if !me.OutputMuted || me.InputMuted {
		t.Fatalf("expected OutputMuted=true and InputMuted=false, got out=%v in=%v", me.OutputMuted, me.InputMuted)
	}
}
