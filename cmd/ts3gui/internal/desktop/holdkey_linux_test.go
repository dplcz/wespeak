//go:build linux && !android && (amd64 || arm64)

package desktop

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestWaylandSkipsXWaylandHoldKeys(t *testing.T) {
	t.Setenv("DISPLAY", ":99")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	if s := openHoldSource([]string{"V"}); s != nil {
		s.close()
		t.Fatal("must leave Wayland to focused key handling")
	}
}

func TestX11KeyMapping(t *testing.T) {
	for sym, want := range map[uint32]string{'v': "V", '6': "6", 0xffc9: "F12", 0xffe2: "Shift", 0xffe5: "CapsLock", 0xff51: ""} {
		if got := xKeyName(sym); got != want {
			t.Errorf("keysym %#x = %q, want %q", sym, got, want)
		}
	}
	s := x11Source{codes: map[string][]uint8{"Shift": {50, 62}}, buttons: 1 << 8}
	s.keys[62/8] = 1 << (62 % 8)
	if !s.down("Shift") || !s.down("Mouse4") || s.down("Mouse5") || s.down("V") {
		t.Fatal("wrong X11 keyboard/button mask")
	}
}

// Run only on an isolated virtual display. xdotool submits actual XTEST events.
func TestX11HoldKeys(t *testing.T) {
	if os.Getenv("WESPEAK_X11_TEST") != "1" {
		t.Skip("requires explicit opt-in under xvfb-run")
	}
	m := NewHoldKeyMonitor()
	defer m.Close()
	ptt, whisper := make(chan bool, 8), make(chan bool, 8)
	m.Configure([]HoldKeyBinding{
		{Action: HoldActionPTT, KeyName: "V", OnChange: func(v bool) { ptt <- v }},
		{Action: HoldActionWhisper, KeyName: "Mouse4", OnChange: func(v bool) { whisper <- v }},
	})
	until := time.Now().Add(3 * time.Second)
	for !m.Available("V") || !m.Available("Mouse4") {
		if time.Now().After(until) {
			t.Fatalf("X11 monitor unavailable (keyboard=%v XI2=%v)", m.Available("V"), m.Available("Mouse4"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	send := func(command, name string) {
		t.Helper()
		if out, err := exec.Command("xdotool", command, name).CombinedOutput(); err != nil {
			t.Fatalf("xdotool %s %s: %v (%s)", command, name, err, out)
		}
	}
	send("keydown", "v")
	defer send("keyup", "v")
	waitHoldChange(t, ptt, true)
	send("mousedown", "8")
	defer send("mouseup", "8")
	waitHoldChange(t, whisper, true)
	send("keyup", "v")
	waitHoldChange(t, ptt, false)
	send("mouseup", "8")
	waitHoldChange(t, whisper, false)
}
