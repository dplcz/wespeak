//go:build darwin && !ios

package desktop

import "testing"

func TestQuartzHoldKeySymbols(t *testing.T) {
	// Loading and resolving symbols requires no Input Monitoring grant.
	if loadQuartz() == nil {
		t.Fatal("CoreGraphics keyboard and mouse APIs unavailable")
	}
}

func TestQuartzHoldKeyState(t *testing.T) {
	q := &quartzSource{quartzAPI: &quartzAPI{
		canListen:  func() bool { return false },
		keyDown:    func(state int32, key uint16) bool { return state == 1 && (key == 0 || key == 62) },
		buttonDown: func(state int32, key uint32) bool { return state == 1 && key == 3 },
	}}
	if !q.down("A") || !q.down("Ctrl") || !q.down("Mouse4") || q.down("V") || q.down("Mouse5") || q.down("Unknown") {
		t.Fatal("Quartz held state or key-code mapping is wrong")
	}
	for code, name := range map[uint16]string{36: "Enter", 76: "Enter", 42: "\\"} {
		q.keyDown = func(_ int32, key uint16) bool { return key == code }
		if !q.down(name) {
			t.Errorf("Quartz code %d not mapped to %q", code, name)
		}
	}
	if q.sample() {
		t.Fatal("permission loss must stop native polling")
	}
}
