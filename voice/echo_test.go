package voice

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

func TestEngineEchoSwitch(t *testing.T) {
	settings := storage.DefaultSettings().Audio
	e := NewEngine(EngineConfig{Settings: settings, DeviceManager: &fakeDeviceManager{}})
	defer e.Close()
	if e.Status().EchoCancellation || e.echo.Load() != nil {
		t.Fatal("AEC must be opt in")
	}
	settings.EchoCancellation = true
	if err := e.ApplyAudioSettings(settings); err != nil {
		t.Fatal(err)
	}
	if e.Status().EchoCancellation != EchoCancellationSupported() {
		t.Fatal("effective capability mismatch")
	}
	if !EchoCancellationSupported() {
		return
	}
	first := e.echo.Load()
	settings.MasterVolume = .4
	if err := e.ApplyAudioSettings(settings); err != nil {
		t.Fatal(err)
	}
	if first != e.echo.Load() {
		t.Fatal("unrelated setting reset the learned path")
	}
	e.SetChannelAudio(protocol.CodecOpusVoice, 6, true, true)
	if now := e.echo.Load(); now == nil || first == now {
		t.Fatal("retained previous session's audio")
	}
	e.SetEchoCancellation(false)
	e.DetachSession(false)
	if e.echo.Load() != nil || e.Status().EchoCancellation {
		t.Fatal("disabled AEC reactivated")
	}
}

type echoPowerMeter chan float64

func (m echoPowerMeter) Process(pcm []float32, _ int) {
	var power float64
	for _, s := range pcm {
		power += float64(s) * float64(s)
	}
	m <- power
}

// Exercise the running engine from incoming Opus through mixing and playback,
// then feed its rendered output back to capture with a two-frame delay.
// A meter at the input to TX processing measures the samples before VAD.
func TestEngineEchoSignalPath(t *testing.T) {
	if !EchoCancellationSupported() {
		t.Skip("desktop software AEC only")
	}
	mgr := &fakeDeviceManager{}
	settings := storage.DefaultSettings().Audio
	settings.EchoCancellation = true
	settings.CaptureMode = storage.CaptureModePTT
	settings.MasterVolume = .65
	e := NewEngine(EngineConfig{Settings: settings, DeviceManager: mgr, DisableNoiseSuppression: true, DisableSpeechDSP: true})
	defer e.Close()
	meter := make(echoPowerMeter, 1)
	e.SetPreprocessor(meter)
	e.AttachSession(&fakeSender{}, 7)
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewEncoder(protocol.CodecOpusVoice, codec.EncoderOptions{Quality: 6, QualitySet: true})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	rng := rand.New(rand.NewPCG(1, 2))
	pcm := make([]float32, codec.FrameSamplesPerChannel)
	data := make([]byte, vproto.MaxC2SVoiceDataSize)
	var prev float32
	push := func(n int) {
		t.Helper()
		for i := range pcm {
			prev = .88*prev + .12*(rng.Float32()-.5)
			pcm[i] = prev
		}
		size, err := enc.EncodeFloat32(pcm, data)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := (vproto.S2CVoicePacket{VoiceID: uint16(n), ClientID: 42, Codec: protocol.CodecOpusVoice, Data: data[:size]}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		e.HandleIncomingVoice(wire, false, time.Now())
	}
	for i := 1; i <= 4; i++ {
		push(i)
	}
	deadline := time.Now().Add(6 * time.Second)
	var before, after float64
	play, capStream := mgr.lastPlay, mgr.lastCap
	for i := 0; i < 40; i++ {
		push(i + 5)
		var played []float32
		for played == nil {
			play.mu.Lock()
			if len(play.frames) >= i+3 {
				played = play.frames[i]
			}
			play.mu.Unlock()
			if time.Now().After(deadline) {
				t.Fatal("no playback")
			}
			if played == nil {
				time.Sleep(time.Millisecond)
			}
		}
		var input float64
		for j := range pcm {
			// Uncorrelated background noise keeps this from being an exact copy.
			pcm[j] = .25*(played[j*2]+played[j*2+1]) + .002*(rng.Float32()-.5)
			input += float64(pcm[j]) * float64(pcm[j])
		}
		capStream.frames <- pcm
		select {
		case output := <-meter:
			if i >= 12 {
				before += input
				after += output
			}
		case <-time.After(time.Second):
			t.Fatal("no capture")
		}
	}
	if !(before > 0.1) {
		t.Fatalf("no audible input from decoder, power %g", before)
	}
	reduction := 10 * math.Log10(before/max(after, 1e-16))
	t.Logf("Opus playback to capture, %.1f dB echo reduction", reduction)
	if !(reduction >= 10) {
		t.Fatalf("expected at least 10 dB, got %.1f", reduction)
	}
}
