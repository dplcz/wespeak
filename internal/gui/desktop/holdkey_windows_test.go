//go:build windows

package desktop

import (
	"slices"
	"testing"
)

func TestWindowsHoldIgnoresRecordingPress(t *testing.T) {
	var edges []bool
	b := activeWinBinding{blocked: true, onChange: func(active bool) { edges = append(edges, active) }}
	for _, down := range []bool{true, false, true, true, false, false} {
		b.update(down)
	}
	if !slices.Equal(edges, []bool{true, false}) {
		t.Fatalf("hold transitions = %v, want [true false]", edges)
	}
}

func TestWindowsHoldKeyRoundTrip(t *testing.T) {
	for name, want := range map[string]uint16{"Enter": 0x0D, "\\": 0xDC} {
		got, ok := windowsVKForKey(name)
		if !ok || got != want {
			t.Errorf("%s: got %#x, want %#x", name, got, want)
		}
		found := false
		for _, candidate := range winCaptureCandidates {
			if candidate.vk == want && candidate.name == name {
				found = true
			}
		}
		if !found {
			t.Errorf("%s not offered for recording", name)
		}
	}
}
