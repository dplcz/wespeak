package storage

import (
	"errors"
	"testing"
)

func TestBluetoothAudioSettingsPersistenceAndValidation(t *testing.T) {
	st := openTestStore(t)

	// 1. Default values when settings.json does not exist yet.
	def, err := st.Settings.Load()
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if !def.BluetoothAudio.AutoWakeRoute || def.BluetoothAudio.WakeRouteMode != "session" || def.BluetoothAudio.WakeDelayMs != 250 || def.BluetoothAudio.AutoConnect {
		t.Fatalf("unexpected BluetoothAudio defaults: %+v", def.BluetoothAudio)
	}

	// 2. Round-trip persistence and mode normalization.
	def.BluetoothAudio.LastDeviceID = `\\?\BTHENUM#{0000110a-0000-1000-8000-00805f9b34fb}`
	def.BluetoothAudio.LastDeviceName = "Mate 90 Pro Max"
	def.BluetoothAudio.AutoConnect = true
	def.BluetoothAudio.AutoWakeRoute = false
	def.BluetoothAudio.WakeRouteMode = " GLOBAL "
	def.BluetoothAudio.WakeDelayMs = 400
	if err := st.Settings.Save(def); err != nil {
		t.Fatalf("Save BluetoothAudio settings: %v", err)
	}

	stReopen, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := stReopen.Settings.Load()
	if err != nil {
		t.Fatalf("reopen Load: %v", err)
	}
	if got.BluetoothAudio.LastDeviceID != def.BluetoothAudio.LastDeviceID ||
		got.BluetoothAudio.LastDeviceName != "Mate 90 Pro Max" ||
		!got.BluetoothAudio.AutoConnect ||
		got.BluetoothAudio.AutoWakeRoute ||
		got.BluetoothAudio.WakeRouteMode != "global" ||
		got.BluetoothAudio.WakeDelayMs != 400 {
		t.Fatalf("reopened BluetoothAudio settings mismatch: %+v", got.BluetoothAudio)
	}

	// 3. Validation rejects unsupported mode and out-of-range delay.
	bad := got.Clone()
	bad.BluetoothAudio.WakeRouteMode = "invalid"
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid wake_route_mode error, got %v", err)
	}
	bad = got.Clone()
	bad.BluetoothAudio.WakeDelayMs = -10
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected negative wake_delay_ms error, got %v", err)
	}
	bad = got.Clone()
	bad.BluetoothAudio.WakeDelayMs = 6000
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected oversized wake_delay_ms error, got %v", err)
	}

	// 4. Backward compatibility: legacy settings.json without bluetooth_audio inherits defaults.
	if err := writeFileAtomic(stReopen.SettingsPath(), []byte(`{"schema_version":1,"audio":{"input_device":"MicLegacy"}}`), settingsFilePerm); err != nil {
		t.Fatal(err)
	}
	legacy, err := stReopen.Settings.Load()
	if err != nil {
		t.Fatalf("Load legacy settings: %v", err)
	}
	if !legacy.BluetoothAudio.AutoWakeRoute || legacy.BluetoothAudio.WakeRouteMode != "session" || legacy.BluetoothAudio.WakeDelayMs != 250 {
		t.Fatalf("legacy settings did not inherit BluetoothAudio defaults: %+v", legacy.BluetoothAudio)
	}
}
