package service

import (
	"context"
	"encoding/binary"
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
