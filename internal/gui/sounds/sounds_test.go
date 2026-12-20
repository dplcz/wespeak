package sounds

import (
	"context"
	"testing"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestAllEmbeddedTS3SoundsValidAndPlayable(t *testing.T) {
	cues := AllCues()
	if len(cues) < 20 {
		t.Fatalf("expected >= 20 embedded cues, got %d", len(cues))
	}

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	for _, cue := range cues {
		raw := Bytes(cue)
		if len(raw) < 44 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
			t.Fatalf("embedded cue %q is missing or invalid WAV (%d bytes)", cue, len(raw))
		}
		resp, err := app.AudioDevice.PlaySound(context.Background(), service.PlaySoundReq{
			WAVData: raw,
			Volume:  0.5,
		})
		if err != nil || !resp.Played {
			t.Fatalf("PlaySound(%q) failed: resp=%+v err=%v", cue, resp, err)
		}
	}
}
