package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBluetoothAudioSettingsDefaultsPersistenceAndValidation(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	def, err := st.Settings.Load()
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if !def.BluetoothAudio.AutoWakeRoute || def.BluetoothAudio.WakeRouteMode != "session" || def.BluetoothAudio.WakeDelayMs != 250 {
		t.Fatalf("unexpected BluetoothAudio defaults: %+v", def.BluetoothAudio)
	}

	updated, err := st.Settings.Update(func(cfg *Settings) error {
		cfg.BluetoothAudio.LastDeviceID = "  bt-dev-1  "
		cfg.BluetoothAudio.LastDeviceName = "  Mate 90 Pro Max  "
		cfg.BluetoothAudio.AutoConnect = true
		cfg.BluetoothAudio.AutoWakeRoute = false
		cfg.BluetoothAudio.WakeRouteMode = "GLOBAL"
		cfg.BluetoothAudio.WakeDelayMs = 400
		return nil
	})
	if err != nil {
		t.Fatalf("Update BluetoothAudio: %v", err)
	}
	if updated.BluetoothAudio.LastDeviceID != "bt-dev-1" ||
		updated.BluetoothAudio.LastDeviceName != "Mate 90 Pro Max" ||
		!updated.BluetoothAudio.AutoConnect ||
		updated.BluetoothAudio.AutoWakeRoute ||
		updated.BluetoothAudio.WakeRouteMode != "global" ||
		updated.BluetoothAudio.WakeDelayMs != 400 {
		t.Fatalf("unexpected updated BluetoothAudio: %+v", updated.BluetoothAudio)
	}

	// Re-open store and verify persistence.
	st2, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatalf("re-open: %v", err)
	}
	reloaded, err := st2.Settings.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.BluetoothAudio != updated.BluetoothAudio {
		t.Fatalf("reloaded mismatch: got %+v, want %+v", reloaded.BluetoothAudio, updated.BluetoothAudio)
	}

	// Invalid wake_route_mode must be rejected.
	bad := reloaded.Clone()
	bad.BluetoothAudio.WakeRouteMode = "invalid"
	if err := st2.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for bad wake_route_mode, got %v", err)
	}

	// Out-of-range wake_delay_ms must be rejected.
	bad = reloaded.Clone()
	bad.BluetoothAudio.WakeDelayMs = 6000
	if err := st2.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for wake_delay_ms=6000, got %v", err)
	}
	bad = reloaded.Clone()
	bad.BluetoothAudio.WakeDelayMs = -10
	if err := st2.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for negative wake_delay_ms, got %v", err)
	}

	// Legacy settings.json without bluetooth_audio field must inherit sane defaults.
	legacyDir := t.TempDir()
	legacyJSON := `{"schema_version":1,"audio":{"capture_mode":"vad","master_volume":1.0},"logging":{"level":"info"}}`
	if err := os.WriteFile(filepath.Join(legacyDir, "settings.json"), []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	stLegacy, err := Open(Options{Dir: legacyDir})
	if err != nil {
		t.Fatal(err)
	}
	gotLegacy, err := stLegacy.Settings.Load()
	if err != nil {
		t.Fatalf("load legacy settings: %v", err)
	}
	if !gotLegacy.BluetoothAudio.AutoWakeRoute || gotLegacy.BluetoothAudio.WakeRouteMode != "session" || gotLegacy.BluetoothAudio.WakeDelayMs != 250 {
		t.Fatalf("legacy settings did not inherit BluetoothAudio defaults: %+v", gotLegacy.BluetoothAudio)
	}
}
