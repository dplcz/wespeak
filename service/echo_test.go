package service

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ts3client/internal/ts3mock"
	"ts3client/storage"
)

func TestEchoCancellationSettings(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	// Existing profiles have no echo_cancellation key.
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"audio":{"master_volume":0.75}}`), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(AppOptions{ConfigDir: dir, DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	desktop := runtime.GOOS == "windows" || runtime.GOOS == "linux" || runtime.GOOS == "darwin"
	check := func(live, saved bool) {
		t.Helper()
		status, err := app.Voice.GetStatus(ctx, GetVoiceStatusReq{})
		if err != nil || status.EchoCancellationSupported != desktop || status.EchoCancellation != live {
			t.Fatalf("effective=%v supported=%v, want effective=%v supported=%v: %v", status.EchoCancellation, status.EchoCancellationSupported, live, desktop, err)
		}
		settings, err := app.Connection.GetSettings(ctx, GetSettingsReq{})
		if err != nil || settings.Settings.Audio.EchoCancellation != saved {
			t.Fatalf("saved=%v, want %v: %v", settings.Settings.Audio.EchoCancellation, saved, err)
		}
	}
	check(false, false)
	if !desktop {
		// A profile copied from desktop must not enable software processing
		// on a phone alongside the system's own communication mode.
		if _, err := app.store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.EchoCancellation = true
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		check(false, false)
		_, err = app.Voice.SetEchoCancellation(ctx, SetEchoCancellationReq{Enabled: boolPtr(true)})
		if CodeOf(err) != ErrCodeInvalidArgument {
			t.Fatalf("unsupported software AEC accepted: %v", err)
		}
		return
	}
	if _, err = app.Voice.SetEchoCancellation(ctx, SetEchoCancellationReq{Enabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	check(true, true)
	if cfg, err := app.store.Settings.Load(); err != nil || cfg.Audio.MasterVolume != 0.75 {
		t.Fatalf("changing AEC damaged existing preferences: %v", err)
	}
	srv := ts3mock.Start(t)
	t.Cleanup(srv.Close)
	conn, err := app.Connection.Connect(ctx, ConnectReq{Address: srv.Addr(), Nickname: "Desktop", NoAudio: true})
	if err != nil {
		t.Fatal(err)
	}
	check(true, true)
	if _, err = app.Voice.SetEchoCancellation(ctx, SetEchoCancellationReq{
		SessionID: conn.SessionID, Persist: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	if _, err = app.Voice.SetEchoCancellation(ctx, SetEchoCancellationReq{
		SessionID: "stale", Enabled: boolPtr(false),
	}); CodeOf(err) != ErrCodeSessionMismatch {
		t.Fatalf("stale session: %v", err)
	}
	check(false, true)
	if _, err = app.Connection.SetSetting(ctx, SetSettingReq{Key: "audio.echoCancellation", Value: "invalid"}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("invalid setting: %v", err)
	}
	check(false, true)
	for _, key := range []string{"audio.echoCancellation", "audio.echo_cancellation"} {
		updated, err := app.Connection.SetSetting(ctx, SetSettingReq{Key: key, Value: "false"})
		if err != nil {
			t.Fatal(err)
		}
		check(false, false)
		updated.Settings.Audio.EchoCancellation = true
		if _, err = app.Connection.UpdateSettings(ctx, UpdateSettingsReq{Settings: updated.Settings}); err != nil {
			t.Fatal(err)
		}
		check(true, true)
	}
	if _, err = app.Connection.ResetSettings(ctx, ResetSettingsReq{}); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	// A failed settings update must leave the active call unchanged.
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = app.Voice.SetEchoCancellation(ctx, SetEchoCancellationReq{Enabled: boolPtr(true)}); err == nil {
		t.Fatal("expected unreadable settings error")
	}
	if vs, err := app.Voice.GetStatus(ctx, GetVoiceStatusReq{}); err != nil || vs.EchoCancellation {
		t.Fatalf("failed write changed live state: %v", err)
	}
}
