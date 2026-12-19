//go:build (linux && !android && (amd64 || arm64)) || (darwin && !ios)

package desktop

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

type testHoldSource struct {
	pressed, lost atomic.Bool
}

func (s *testHoldSource) supports(name string) bool { return name == "V" }
func (s *testHoldSource) sample() bool              { return !s.lost.Load() }
func (s *testHoldSource) down(name string) bool     { return name == "V" && s.pressed.Load() }
func (s *testHoldSource) close()                    {}

func waitHoldChange(t *testing.T, ch <-chan bool, want bool) {
	t.Helper()
	select {
	case state := <-ch:
		if state != want {
			t.Fatalf("hold event = %v, want %v", state, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for hold event %v", want)
	}
}

func TestNativeHoldTransitions(t *testing.T) {
	for _, action := range []string{"close", "reconfigure", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			s := &testHoldSource{}
			m := &nativeHoldMonitor{open: func([]string) holdSource { return s }}
			defer m.Close()
			events := make(chan bool, 16)
			bindings := []HoldKeyBinding{
				{KeyName: "v", OnChange: func(v bool) { events <- v }},
				{KeyName: "Space", OnChange: func(v bool) { events <- v }},
				{KeyName: "V"},
			}
			m.Configure(bindings)
			deadline := time.Now().Add(3 * time.Second)
			for !m.Available("v") {
				if time.Now().After(deadline) {
					t.Fatal("monitor unavailable")
				}
				time.Sleep(time.Millisecond)
			}
			s.pressed.Store(true)
			waitHoldChange(t, events, true)
			if !m.Available("v") || m.Available("Space") {
				t.Fatal("wrong per-key availability")
			}
			s.pressed.Store(false)
			waitHoldChange(t, events, false)
			s.pressed.Store(true)
			waitHoldChange(t, events, true)
			switch action {
			case "close":
				m.Close()
			case "reconfigure":
				m.Configure(nil)
			case "disconnect":
				s.lost.Store(true)
			}
			waitHoldChange(t, events, false)
			m.Close()
			m.Configure(bindings)
			if m.Available("V") || len(events) != 0 {
				t.Fatal("stale hold after shutdown")
			}
		})
	}
}

type captureSequence struct {
	frames [][]string
	frame  []string
}

func (s *captureSequence) sample() bool {
	if len(s.frames) == 0 {
		return false
	}
	s.frame, s.frames = s.frames[0], s.frames[1:]
	return true
}
func (*captureSequence) supports(string) bool    { return true }
func (s *captureSequence) down(name string) bool { return slices.Contains(s.frame, name) }
func (*captureSequence) close()                  {}

func TestHoldKeyDownWhenConfiguredMustRearm(t *testing.T) {
	source := &captureSequence{frames: [][]string{{"V"}, {"V"}, nil, {"V"}}}
	m := &nativeHoldMonitor{}
	var got []bool
	m.poll(source, []HoldKeyBinding{{KeyName: "V", OnChange: func(v bool) { got = append(got, v) }}})
	if !slices.Equal(got, []bool{true, false}) {
		t.Fatalf("expected only new press and final release, got %v", got)
	}
}

func TestHoldCaptureOnlyNewPressOrCancel(t *testing.T) {
	for _, tt := range []struct {
		next []string
		want string
	}{
		{[]string{"Mouse4"}, "Mouse4"},
		{[]string{"Mouse4", "Escape"}, "cancel"},
		{[]string{"A"}, ""},
	} {
		s := &captureSequence{frames: [][]string{{"Shift"}, {"Shift"}, nil, tt.next}}
		var got string
		captureHoldKey(s, make(chan struct{}), func(k string) { got = k }, func() { got = "cancel" })
		if got != tt.want {
			t.Errorf("capture = %q, want %q", got, tt.want)
		}
	}
}
