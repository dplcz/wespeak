package audio

import (
	"errors"
	"testing"
)

func TestMatchAudioDevice(t *testing.T) {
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
		if got, err := matchAudioDevice(devices, tc.request); err != nil || got != tc.want {
			t.Errorf("%q: got %+v, %v, want %+v", tc.request, got, err, tc.want)
		}
	}
	if _, err := matchAudioDevice(devices[:1], ""); !errors.Is(err, ErrNoDefaultDevice) {
		t.Errorf("missing default: %v", err)
	}
	if _, err := matchAudioDevice(devices, "missing"); !errors.Is(err, ErrDeviceNotFound) {
		t.Errorf("missing device: %v", err)
	}
}
