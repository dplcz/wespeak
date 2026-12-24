package desktop

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestNormalizeHoldKeyNameAndUIKeyRoundTrip(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"xbutton1", "Mouse4"},
		{"Mouse4", "Mouse4"},
		{"mouse_4", "Mouse4"},
		{"xbutton2", "Mouse5"},
		{"mouse_5", "Mouse5"},
		{"caps", "CapsLock"},
		{"caps_lock", "CapsLock"},
		{"capital", "CapsLock"},
		{"spacebar", "Space"},
		{"Return", "Enter"},
		{"enter", "Enter"},
		{"Backslash", "\\"},
		{"`", "Backquote"},
		{"v", "V"},
		{"f10", "F10"},
		{"f12", "F12"},
	}
	for _, tc := range cases {
		if got := NormalizeHoldKeyName(tc.in); got != tc.want {
			t.Errorf("NormalizeHoldKeyName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, k := range []ui.Key{ui.KeyA, ui.KeyV, ui.Key0, ui.KeyF1, ui.KeyF10, ui.KeyF12, ui.KeySpace, ui.KeyBack, ui.KeyForward, ui.KeyEnter, ui.KeyBackslash} {
		name := KeyNameFromUIKey(k)
		if name == "" {
			t.Fatalf("KeyNameFromUIKey(%v) returned empty", k)
		}
		gotKey, ok := UIKeyFromName(name)
		if !ok || gotKey != k {
			t.Fatalf("UIKeyFromName(%q) = (%v, %v), want (%v, true)", name, gotKey, ok, k)
		}
	}
}

func TestRenderTrayPNGAllStatesValid(t *testing.T) {
	states := []trayVisualState{
		trayOffline,
		trayOnline,
		trayTalking,
		trayMuted,
		trayDeafened,
		trayAway,
	}
	for _, s := range states {
		raw := renderTrayPNG(s)
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("renderTrayPNG(%q) invalid PNG: %v", s, err)
		}
		if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
			t.Fatalf("renderTrayPNG(%q) unexpected size %v", s, img.Bounds())
		}
	}
}
