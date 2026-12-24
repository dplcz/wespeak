//go:build windows

package desktop

import (
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var (
	user32DLL           = windows.NewLazySystemDLL("user32.dll")
	procGetAsyncKeyStat = user32DLL.NewProc("GetAsyncKeyState")
)

type activeWinBinding struct {
	vk       uint16
	pressed  bool
	blocked  bool
	onChange func(bool)
}

type windowsHoldKeyMonitor struct {
	mu       sync.Mutex
	bindings []*activeWinBinding
	stopCh   chan struct{}
	doneCh   chan struct{}
	closed   bool
}

// NewHoldKeyMonitor creates a pure-Go zero-CGO Windows hold-key monitor using GetAsyncKeyState.
// It supports both keyboard keys (including CapsLock) and mouse side buttons (Mouse4 / Mouse5)
// without installing invasive low-level hooks, and only runs its 15ms polling loop while bindings are configured.
func NewHoldKeyMonitor() HoldKeyMonitor {
	return &windowsHoldKeyMonitor{}
}

func (*windowsHoldKeyMonitor) TriggerDescription(HoldKeyAction) string { return "" }

func (m *windowsHoldKeyMonitor) Available(raw string, _ ...HoldKeyAction) bool {
	vk, ok := windowsVKForKey(raw)
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.bindings {
		if b.vk == vk {
			return true
		}
	}
	return false
}

func (m *windowsHoldKeyMonitor) Configure(bindings []HoldKeyBinding) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}

	// Release any previously held keys before swapping bindings.
	for _, old := range m.bindings {
		if old.pressed && old.onChange != nil {
			old.onChange(false)
		}
	}

	var next []*activeWinBinding
	for _, b := range bindings {
		vk, ok := windowsVKForKey(b.KeyName)
		if !ok || b.OnChange == nil {
			continue
		}
		next = append(next, &activeWinBinding{
			vk:       vk,
			blocked:  isWindowsVKDown(vk),
			onChange: b.OnChange,
		})
	}
	m.bindings = next

	if len(next) == 0 {
		m.stopLoopLocked()
		return
	}
	if m.stopCh == nil {
		m.stopCh = make(chan struct{})
		m.doneCh = make(chan struct{})
		go m.pollLoop(m.stopCh, m.doneCh)
	}
}

func (m *windowsHoldKeyMonitor) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for _, b := range m.bindings {
		if b.pressed && b.onChange != nil {
			b.onChange(false)
			b.pressed = false
		}
	}
	m.bindings = nil
	stopCh, doneCh := m.stopCh, m.doneCh
	m.stopCh = nil
	m.doneCh = nil
	m.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
		<-doneCh
	}
}

func (m *windowsHoldKeyMonitor) stopLoopLocked() {
	stopCh, doneCh := m.stopCh, m.doneCh
	m.stopCh = nil
	m.doneCh = nil
	if stopCh != nil {
		close(stopCh)
		m.mu.Unlock()
		<-doneCh
		m.mu.Lock()
	}
}

func (m *windowsHoldKeyMonitor) pollLoop(stopCh <-chan struct{}, doneCh chan struct{}) {
	defer close(doneCh)
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			m.mu.Lock()
			for _, b := range m.bindings {
				b.update(isWindowsVKDown(b.vk))
			}
			m.mu.Unlock()
		}
	}
}

func (b *activeWinBinding) update(down bool) {
	// Do not activate voice on the same press used to record this key.
	if b.blocked {
		b.blocked = down
		return
	}
	if down != b.pressed {
		b.pressed = down
		// Queue both edges in order so a late press cannot undo a release.
		b.onChange(down)
	}
}

func isWindowsVKDown(vk uint16) bool {
	ret, _, _ := procGetAsyncKeyStat.Call(uintptr(vk))
	return (uint16(ret) & 0x8000) != 0
}

type winCaptureCandidate struct {
	vk   uint16
	name string
}

var winCaptureCandidates = buildWinCaptureCandidates()

func buildWinCaptureCandidates() []winCaptureCandidate {
	list := []winCaptureCandidate{
		{0x14, "CapsLock"},
		{0x05, "Mouse4"},
		{0x06, "Mouse5"},
		{0x04, "Mouse3"},
		{0x10, "Shift"},
		{0x11, "Ctrl"},
		{0x12, "Alt"},
		{0x20, "Space"},
		{0x09, "Tab"},
		{0x0D, "Enter"},
		{0xDC, "\\"},
		{0xC0, "Backquote"},
		{0x2D, "Insert"},
		{0x2E, "Delete"},
		{0x24, "Home"},
		{0x23, "End"},
		{0x21, "PageUp"},
		{0x22, "PageDown"},
		{0xBD, "-"},
		{0xBB, "="},
		{0xDB, "["},
		{0xDD, "]"},
		{0xBA, ";"},
		{0xBC, ","},
		{0xBE, "."},
		{0xBF, "/"},
	}
	for i := 0; i < 12; i++ {
		list = append(list, winCaptureCandidate{
			vk:   uint16(0x70 + i),
			name: "F" + string([]byte{byte('0' + (i+1)/10), byte('0' + (i+1)%10)}),
		})
	}
	// Fix F1..F9 names without leading zero
	for i := range list {
		if len(list[i].name) == 3 && list[i].name[0] == 'F' && list[i].name[1] == '0' {
			list[i].name = "F" + list[i].name[2:]
		}
	}
	for ch := byte('A'); ch <= 'Z'; ch++ {
		list = append(list, winCaptureCandidate{vk: uint16(ch), name: string(ch)})
	}
	for ch := byte('0'); ch <= '9'; ch++ {
		list = append(list, winCaptureCandidate{vk: uint16(ch), name: string(ch)})
	}
	return list
}

// StartHoldKeyCapture polls Windows virtual keys (including CapsLock and mouse side buttons)
// on a 15ms cadence and invokes onCaptured on the first new press edge (up -> down),
// or onCancel if Escape is pressed. Returns a stop function to cancel capture early.
func StartHoldKeyCapture(onCaptured func(keyName string), onCancel func()) func() {
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}

	// Snapshot currently held keys so clicks/keys already down at capture start never misfire.
	prevDown := make([]bool, len(winCaptureCandidates))
	for i, cand := range winCaptureCandidates {
		prevDown[i] = isWindowsVKDown(cand.vk)
	}
	prevEsc := isWindowsVKDown(0x1B)

	go func() {
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				escDown := isWindowsVKDown(0x1B)
				if escDown && !prevEsc {
					if onCancel != nil {
						onCancel()
					}
					return
				}
				prevEsc = escDown

				for i, cand := range winCaptureCandidates {
					down := isWindowsVKDown(cand.vk)
					if down && !prevDown[i] {
						if onCaptured != nil {
							onCaptured(cand.name)
						}
						return
					}
					prevDown[i] = down
				}
			}
		}
	}()

	return stop
}

func windowsVKForKey(raw string) (uint16, bool) {
	name := NormalizeHoldKeyName(raw)
	if name == "" {
		return 0, false
	}
	if len(name) == 1 {
		ch := name[0]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			return uint16(ch), true
		}
	}
	switch strings.ToLower(name) {
	case "mouse3":
		return 0x04, true // VK_MBUTTON
	case "mouse4":
		return 0x05, true // VK_XBUTTON1
	case "mouse5":
		return 0x06, true // VK_XBUTTON2
	case "tab":
		return 0x09, true
	case "enter":
		return 0x0D, true // VK_RETURN
	case "\\":
		return 0xDC, true // VK_OEM_5
	case "shift":
		return 0x10, true
	case "ctrl":
		return 0x11, true
	case "alt":
		return 0x12, true
	case "capslock":
		return 0x14, true
	case "space":
		return 0x20, true
	case "pageup":
		return 0x21, true
	case "pagedown":
		return 0x22, true
	case "end":
		return 0x23, true
	case "home":
		return 0x24, true
	case "insert":
		return 0x2D, true
	case "delete":
		return 0x2E, true
	case "backquote":
		return 0xC0, true // VK_OEM_3 (`~)
	case "-":
		return 0xBD, true // VK_OEM_MINUS
	case "=":
		return 0xBB, true // VK_OEM_PLUS
	case "[":
		return 0xDB, true // VK_OEM_4
	case "]":
		return 0xDD, true // VK_OEM_6
	case ";":
		return 0xBA, true // VK_OEM_1
	case ",":
		return 0xBC, true // VK_OEM_COMMA
	case ".":
		return 0xBE, true // VK_OEM_PERIOD
	case "/":
		return 0xBF, true // VK_OEM_2
	case "f1":
		return 0x70, true
	case "f2":
		return 0x71, true
	case "f3":
		return 0x72, true
	case "f4":
		return 0x73, true
	case "f5":
		return 0x74, true
	case "f6":
		return 0x75, true
	case "f7":
		return 0x76, true
	case "f8":
		return 0x77, true
	case "f9":
		return 0x78, true
	case "f10":
		return 0x79, true
	case "f11":
		return 0x7A, true
	case "f12":
		return 0x7B, true
	default:
		return 0, false
	}
}
