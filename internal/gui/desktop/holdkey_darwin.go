//go:build darwin && !ios

package desktop

import (
	"sync"
	"time"

	"github.com/ebitengine/purego"
)

// ANSI virtual key positions (HIToolbox/Events.h). For a modifier, holding
// either half of a keyboard counts as one press until both are released.
var quartzKeyCodes = map[string][]uint16{
	"A": {0}, "B": {11}, "C": {8}, "D": {2}, "E": {14}, "F": {3}, "G": {5},
	"H": {4}, "I": {34}, "J": {38}, "K": {40}, "L": {37}, "M": {46}, "N": {45},
	"O": {31}, "P": {35}, "Q": {12}, "R": {15}, "S": {1}, "T": {17}, "U": {32},
	"V": {9}, "W": {13}, "X": {7}, "Y": {16}, "Z": {6},
	"0": {29}, "1": {18}, "2": {19}, "3": {20}, "4": {21}, "5": {23}, "6": {22}, "7": {26}, "8": {28}, "9": {25},
	"F1": {122}, "F2": {120}, "F3": {99}, "F4": {118}, "F5": {96}, "F6": {97},
	"F7": {98}, "F8": {100}, "F9": {101}, "F10": {109}, "F11": {103}, "F12": {111},
	"-": {27}, "=": {24}, "[": {33}, "]": {30}, ";": {41}, ",": {43}, ".": {47}, "/": {44},
	"Escape": {53}, "Tab": {48}, "Backquote": {50}, "Space": {49}, "CapsLock": {57},
	"Enter": {36, 76}, "\\": {42},
	"Ctrl": {59, 62}, "Alt": {58, 61}, "Shift": {56, 60},
	"Home": {115}, "End": {119}, "PageUp": {116}, "PageDown": {121}, "Delete": {117}, "Insert": {114},
}

var quartzButtons = map[string]uint32{"Mouse3": 2, "Mouse4": 3, "Mouse5": 4}

type quartzAPI struct {
	canListen  func() bool
	keyDown    func(int32, uint16) bool
	buttonDown func(int32, uint32) bool
}

var loadQuartz = sync.OnceValue(func() *quartzAPI {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	q := &quartzAPI{}
	if !bindHoldFunc(lib, "CGPreflightListenEventAccess", &q.canListen) ||
		!bindHoldFunc(lib, "CGEventSourceKeyState", &q.keyDown) ||
		!bindHoldFunc(lib, "CGEventSourceButtonState", &q.buttonDown) {
		purego.Dlclose(lib)
		return nil
	}
	return q
})

type quartzSource struct {
	*quartzAPI
	nextCheck time.Time
}

func NewHoldKeyMonitor() HoldKeyMonitor {
	return &nativeHoldMonitor{open: openHoldSource}
}

func openHoldSource(_ []string) holdSource {
	// Never trigger a permission prompt during app startup. The view can
	// handle focused keys while Input Monitoring is unavailable.
	q := loadQuartz()
	if q == nil || !q.canListen() {
		return nil
	}
	return &quartzSource{q, time.Now().Add(500 * time.Millisecond)}
}

func (q *quartzSource) sample() bool {
	if time.Now().Before(q.nextCheck) {
		return true
	}
	q.nextCheck = time.Now().Add(500 * time.Millisecond)
	return q.canListen()
}

func (*quartzSource) supports(name string) bool {
	return quartzKeyCodes[name] != nil || quartzButtons[name] != 0
}

func (q *quartzSource) down(name string) bool {
	const hidSystemState = 1
	if b := quartzButtons[name]; b != 0 {
		return q.buttonDown(hidSystemState, b)
	}
	for _, key := range quartzKeyCodes[name] {
		if q.keyDown(hidSystemState, key) {
			return true
		}
	}
	return false
}

func (*quartzSource) close() {}
