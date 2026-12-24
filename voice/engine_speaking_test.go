package voice

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

// Exercise both ends of a continuous Opus stream, including the real playout
// loop and jitter buffer. No hardware, network or wall-clock sleeps needed.
func TestContinuousVoiceIndicators(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		settings := storage.DefaultSettings().Audio
		settings.CaptureMode = storage.CaptureModeContinuous
		cfg := EngineConfig{
			Settings: settings, EnableCapture: Bool(false), EnablePlayback: Bool(false),
			DisableNoiseSuppression: true, DisableSpeechDSP: true, TalkTimeout: 150 * time.Millisecond,
		}
		sender := &fakeSender{}
		tx, rx := NewEngine(cfg), NewEngine(cfg)
		defer tx.Close()
		defer rx.Close()
		tx.AttachSession(sender, 7)
		if err := rx.Start(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		next := 0
		forward := func() {
			t.Helper()
			for next < len(sender.voices) {
				p, err := vproto.DecodeC2SVoice(sender.voices[next].payload)
				if err != nil {
					t.Fatal(err)
				}
				next++
				raw, err := (vproto.S2CVoicePacket{VoiceID: p.VoiceID, ClientID: 7, Codec: p.Codec, Data: p.Data}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				rx.HandleIncomingVoice(raw, false, time.Now())
			}
			time.Sleep(codec.FrameDuration)
			synctest.Wait()
		}
		stream := func(pcm []float32, n int) {
			t.Helper()
			for range n {
				if err := tx.SendSyntheticFrame(pcm, 1, time.Now()); err != nil {
					t.Fatal(err)
				}
				forward()
			}
		}
		check := func(step string, want bool) {
			t.Helper()
			remote, _ := rx.tracker.State(7)
			if counted := rx.Status().MixerStats.ActiveTalkers == 1; counted != want {
				t.Errorf("%s: remote speaker count disagrees with expected state %v", step, want)
			}
			if local := tx.Status().Talking; local != want || remote != want {
				t.Errorf("%s: talking local=%v remote=%v want %v", step, local, remote, want)
			}
		}
		silence := make([]float32, codec.FrameSamplesPerChannel)
		signal := synthVoiceFrame(1)
		stream(silence, 15)
		check("initial silence", false)
		if next < 15 || !tx.Status().LastLevel.Active || rx.Status().MixerStats.PacketsPlayed == 0 {
			t.Fatal("continuous transport or playout incorrectly suppressed")
		}
		stream(signal, 6)
		check("speech", true)
		stream(silence, 2)
		check("short pause", true)
		stream(silence, 25)
		check("silence without end marker", false)
		stream(signal, 6)
		check("resume", true)
		tx.SetInputMuted(true)
		if tx.Status().Talking {
			t.Error("mute did not clear local indicator immediately")
		}
		for range 4 {
			forward()
		}
		check("mute and drain end marker", false)
		tx.SetInputMuted(false)
		stream(silence, 8)
		check("quiet after unmute", false)
		stream(signal, 6)
		check("resume after unmute", true)

		tx.AttachSession(failedVoiceSender{sender}, 7)
		if err := tx.SendSyntheticFrame(signal, 1, time.Now()); err == nil || tx.Status().Talking {
			t.Error("failed send should clear the local indicator")
		}
	})
}

type failedVoiceSender struct{ *fakeSender }

func (failedVoiceSender) SendVoice([]byte, bool) (uint16, error) {
	return 0, errors.New("test transport unavailable")
}

// Muting inside the first callback invalidates the other member's start
// in this same playout tick. No late "on" can be left without a matching stop.
func TestMuteDuringSpeakingCallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var rx *Engine
		active := make(map[protocol.ClientId]bool)
		started := false
		rx = NewEngine(EngineConfig{EnableCapture: Bool(false), EnablePlayback: Bool(false),
			OnTalkingChanged: func(id protocol.ClientId, talking, whisper bool) {
				active[id] = talking
				if talking && !started {
					started = true
					rx.SetOutputMuted(true)
				}
			},
		})
		defer rx.Close()
		enc, err := codec.NewEncoder(protocol.CodecOpusVoice, codec.EncoderOptions{Quality: 6, QualitySet: true})
		if err != nil {
			t.Fatal(err)
		}
		defer enc.Close()
		buf := make([]byte, vproto.MaxC2SVoiceDataSize)
		n, err := enc.EncodeFloat32(synthVoiceFrame(1), buf)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []protocol.ClientId{7, 8} {
			raw, err := (vproto.S2CVoicePacket{VoiceID: 1, ClientID: id, Codec: protocol.CodecOpusVoice, Data: buf[:n]}).Encode()
			if err != nil {
				t.Fatal(err)
			}
			rx.HandleIncomingVoice(raw, false, time.Now())
		}
		if err := rx.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if !started || active[7] || active[8] {
			t.Fatalf("speaking states after mute: %v", active)
		}
	})
}
