//go:build darwin && !ios

package audio

import (
	"testing"
)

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
