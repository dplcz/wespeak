//go:build darwin && !ios

package audio

import (
	"errors"
	"testing"
)

func TestMatchCoreAudioDevice(t *testing.T) {
	devices := []DeviceInfo{
		{ID: "a", Name: "USB Studio Mic"},
		{ID: "b", Name: "Studio Mic", IsDefault: true},
		{ID: "Studio Mic", Name: "内建麦克风"},
	}
	for _, tc := range []struct {
		request string
		want    DeviceInfo
	}{
		{"", devices[1]},
		{"DEFAULT", devices[1]},
		{"Studio Mic", devices[2]}, // UID beats exact name.
		{"studio mic", devices[1]}, // Exact name beats substring.
		{"usb", devices[0]},
		{"麦克风", devices[2]},
	} {
		if got, err := matchCoreAudioDevice(devices, tc.request); err != nil || got != tc.want {
			t.Errorf("%q: got %+v, %v, want %+v", tc.request, got, err, tc.want)
		}
	}
	if _, err := matchCoreAudioDevice(devices[:1], ""); !errors.Is(err, ErrNoDefaultDevice) {
		t.Errorf("missing default: %v", err)
	}
	if _, err := matchCoreAudioDevice(devices, "missing"); !errors.Is(err, ErrDeviceNotFound) {
		t.Errorf("missing device: %v", err)
	}
}

// Exercise the native bindings without starting playback or requesting mic access.
// A headless Mac may have no input or output endpoints.
func TestCoreAudioEnumerateDevices(t *testing.T) {
	mgr, err := NewDeviceManager()
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	for _, tc := range []struct {
		kind DeviceKind
		list func() ([]DeviceInfo, error)
	}{
		{DeviceKindCapture, mgr.ListCaptureDevices},
		{DeviceKindPlayback, mgr.ListPlaybackDevices},
	} {
		devices, err := tc.list()
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range devices {
			if d.ID == "" || d.Name == "" || d.Kind != tc.kind {
				t.Fatalf("invalid %s endpoint: %+v", tc.kind, d)
			}
			if alive, err := coreAudioDeviceAlive(d.ID, tc.kind); err != nil || !alive {
				t.Errorf("cannot resolve listed %s device %q: alive=%v, err=%v", tc.kind, d.Name, alive, err)
			}
		}
	}
}
