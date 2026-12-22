package sounds

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestEmbeddedCuesMatchOriginalWAVs(t *testing.T) {
	cues := AllCues()
	files, err := assetsFS.ReadDir("assets")
	if err != nil || len(cues) != 29 || len(files) != len(cues) {
		t.Fatalf("cues=%d files=%d err=%v", len(cues), len(files), err)
	}
	// Hash the original filename followed by all uncompressed bytes in lexical
	// order. This pins the v0.2.0 assets without storing a second set of WAVs.
	h := sha256.New()
	slices.Sort(cues)
	for _, cue := range cues {
		raw, err := Load(string(cue))
		if err != nil {
			t.Fatalf("load %q: %v", cue, err)
		}
		h.Write([]byte(cue))
		h.Write(raw)
	}
	const want = "b63b902d9f69b862cf81d5680a2d5e09d9fd847f26627ec3e3d7122ea91934f7"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("restored WAVs differ from originals: %s", got)
	}
	if Bytes("missing.wav") != nil {
		t.Fatal("expected nil for a missing cue")
	}
}

func TestAllEmbeddedTS3SoundsValidAndPlayable(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
		LoadSound:     Load,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	for _, cue := range AllCues() {
		resp, err := app.AudioDevice.PlaySound(context.Background(), service.PlaySoundReq{
			CueName: string(cue),
			Volume:  0.5,
		})
		if err != nil || !resp.Played {
			t.Fatalf("PlaySound(%q) failed: resp=%+v err=%v", cue, resp, err)
		}
	}
}

func BenchmarkLoad(b *testing.B) {
	for _, cue := range []Cue{CueMicClickOn, CueUserMovedFromChannel} {
		b.Run(string(cue), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Load(string(cue)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
