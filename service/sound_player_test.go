package service

import (
	"context"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func buildTestPCM16MonoWAV(sampleRate uint32, frames int) []byte {
	dataSize := frames * 2
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i := 0; i < frames; i++ {
		v := int16(4000)
		if i%2 == 1 {
			v = -4000
		}
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(v))
	}
	return buf
}

func TestDecodeWAVAndPlaySoundCue(t *testing.T) {
	wav44 := buildTestPCM16MonoWAV(44100, 4410) // 100ms mono 44.1kHz
	pcm16, err := decodeWAVToPCM16(wav44)
	if err != nil {
		t.Fatalf("decodeWAVToPCM16: %v", err)
	}
	if !pcm16.mono || len(pcm16.samples) < 4750 || len(pcm16.samples) > 4850 {
		t.Fatalf("unexpected mono int16 length: mono=%v len=%d", pcm16.mono, len(pcm16.samples))
	}

	pcm, err := decodeWAVToStereo48k(wav44)
	if err != nil {
		t.Fatalf("decodeWAVToStereo48k: %v", err)
	}
	// ~100ms at 48kHz stereo = 4800 frames * 2 = 9600 samples.
	if len(pcm) < 9500 || len(pcm) > 9700 || len(pcm)%2 != 0 {
		t.Fatalf("unexpected resampled stereo length: %d", len(pcm))
	}

	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := NewApp(AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: mockAudio,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	resp, err := app.AudioDevice.PlaySound(context.Background(), PlaySoundReq{
		WAVData: wav44,
		Volume:  0.8,
	})
	if err != nil || !resp.Played {
		t.Fatalf("PlaySound failed: resp=%+v err=%v", resp, err)
	}

	// Verify synchronous Wait=true waits for cue playback + drain ticks before returning.
	start := time.Now()
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	respWait, err := app.AudioDevice.PlaySound(waitCtx, PlaySoundReq{
		WAVData:          wav44,
		Volume:           0.8,
		IgnoreOutputMute: true,
		Wait:             true,
	})
	if err != nil || !respWait.Played {
		t.Fatalf("PlaySound(Wait=true) failed: resp=%+v err=%v", respWait, err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("expected Wait=true to block for at least 100ms cue duration, returned in %v", elapsed)
	}
}

func TestSoundPlayerCacheByteBudgetAndIdleTrim(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := NewApp(AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: mockAudio,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	// Feed 10 distinct ~96KB mono int16 cues (1s @ 48kHz = 96000 bytes each) to exceed 512KB budget.
	for i := 0; i < 10; i++ {
		wav := buildTestPCM16MonoWAV(48000, 48000)
		// Perturb one sample so FNV hash is unique per cue.
		binary.LittleEndian.PutUint16(wav[44:46], uint16(int16(1000+i)))
		if _, err := app.soundPlayer.decodeCached(PlaySoundReq{WAVData: wav}); err != nil {
			t.Fatalf("decodeCached[%d]: %v", i, err)
		}
	}

	app.soundPlayer.mu.Lock()
	bytesUsed := app.soundPlayer.pcmCacheBytes
	app.soundPlayer.trimLargeCacheEntriesLocked()
	bytesAfterTrim := app.soundPlayer.pcmCacheBytes
	app.soundPlayer.mu.Unlock()

	if bytesUsed > soundCacheMaxBytes {
		t.Fatalf("cache bytes %d exceeded budget %d", bytesUsed, soundCacheMaxBytes)
	}
	if bytesAfterTrim != 0 {
		t.Fatalf("expected large (>32KB) cues to be trimmed on idle, remaining=%d", bytesAfterTrim)
	}
}

func TestNamedCuesLoadOnlyOnCacheMiss(t *testing.T) {
	var loads atomic.Int32
	app := &App{opts: AppOptions{LoadSound: func(name string) ([]byte, error) {
		loads.Add(1)
		return buildTestPCM16MonoWAV(48000, 48000), nil
	}}}
	p := newSoundPlayer(app)
	req := PlaySoundReq{CueName: "connected.wav"}
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if _, err := p.decodeCached(req); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if loads.Load() != 1 || p.pcmCacheBytes != 96000 {
		t.Fatalf("identical burst: loads=%d bytes=%d", loads.Load(), p.pcmCacheBytes)
	}
	p.trimLargeCacheEntriesLocked()
	if _, err := p.decodeCached(req); err != nil || loads.Load() != 2 {
		t.Fatalf("after idle eviction: loads=%d err=%v", loads.Load(), err)
	}
	p.Close()
	if _, err := p.decodeCached(req); err != nil || loads.Load() != 2 || p.pcmCacheBytes != 0 {
		t.Fatalf("after Close: loads=%d bytes=%d err=%v", loads.Load(), p.pcmCacheBytes, err)
	}
}

func TestCachedCueDoesNotWaitForAnotherLoad(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	app := &App{opts: AppOptions{LoadSound: func(name string) ([]byte, error) {
		if name == "connected.wav" {
			close(started)
			<-release
		}
		return buildTestPCM16MonoWAV(48000, 960), nil
	}}}
	p := newSoundPlayer(app)
	defer p.Close()
	click := PlaySoundReq{CueName: "mic_click_on.wav"}
	warm, err := p.decodeCached(click)
	if err != nil || len(warm.samples) == 0 {
		t.Fatalf("warm up click: %v", err)
	}

	var group sync.WaitGroup
	defer group.Wait()
	defer close(release)
	group.Go(func() {
		if _, err := p.decodeCached(PlaySoundReq{CueName: "connected.wav"}); err != nil {
			t.Error(err)
		}
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("expected a cache miss for connected.wav")
	}
	done := make(chan struct{})
	group.Go(func() {
		defer close(done)
		got, err := p.decodeCached(click)
		if err != nil || len(got.samples) == 0 || &got.samples[0] != &warm.samples[0] {
			t.Errorf("did not reuse cached click: %v", err)
		}
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cached click blocked on an unrelated cue load")
	}
}

func TestPlayRejectsMissingOrAmbiguousSource(t *testing.T) {
	p := newSoundPlayer(&App{})
	for _, req := range []PlaySoundReq{
		{}, {CueName: "no-loader"}, {CueName: "ambiguous", WAVData: []byte("raw")},
	} {
		if _, err := p.Play(context.Background(), req); err == nil {
			t.Fatalf("expected source error for %+v", req)
		}
	}
}
