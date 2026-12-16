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
// It supports both keyboard keys and mouse side buttons (Mouse4 / Mouse5) without installing
// invasive low-level hooks, and only runs its 15ms polling loop while bindings are configured.
func NewHoldKeyMonitor() HoldKeyMonitor {
	return &windowsHoldKeyMonitor{}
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
				down := isWindowsVKDown(b.vk)
				if down != b.pressed {
					b.pressed = down
					cb := b.onChange
					state := down
					if cb != nil {
						go cb(state)
					}
				}
			}
			m.mu.Unlock()
		}
	}
}

func isWindowsVKDown(vk uint16) bool {
	ret, _, _ := procGetAsyncKeyStat.Call(uintptr(vk))
	return (uint16(ret) & 0x8000) != 0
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
