//go:build (linux && !android && (amd64 || arm64)) || (darwin && !ios)

package desktop

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
)

// A source belongs to one polling goroutine. Loss of the connection or OS
// permission always ends that polling session and releases all its keys.
type holdSource interface {
	sample() bool
	supports(string) bool
	down(string) bool
	close()
}

func bindHoldFunc(lib uintptr, symbol string, dst any) bool {
	addr, err := purego.Dlsym(lib, symbol)
	if err != nil || addr == 0 {
		return false
	}
	purego.RegisterFunc(dst, addr)
	return true
}

type nativeHoldMonitor struct {
	mu         sync.Mutex
	closed     bool
	stop, done chan struct{}
	// The view queries availability every frame. Never call into the
	// display server or check permissions synchronously on its thread.
	active atomic.Pointer[[]string]
	open   func([]string) holdSource
}

func (*nativeHoldMonitor) TriggerDescription(HoldKeyAction) string { return "" }

func (m *nativeHoldMonitor) Available(raw string, _ ...HoldKeyAction) bool {
	names := m.active.Load()
	if names == nil {
		return false
	}
	name := NormalizeHoldKeyName(raw)
	for _, key := range *names {
		if name == key {
			return true
		}
	}
	return false
}

func (m *nativeHoldMonitor) stopLocked() {
	if m.stop != nil {
		close(m.stop)
		<-m.done
		m.stop, m.done = nil, nil
	}
}

func (m *nativeHoldMonitor) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.stopLocked()
}

func (m *nativeHoldMonitor) Configure(bindings []HoldKeyBinding) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.stopLocked()
	var next []HoldKeyBinding
	var names []string
	for _, b := range bindings {
		b.KeyName = NormalizeHoldKeyName(b.KeyName)
		if b.KeyName != "" && b.OnChange != nil {
			next = append(next, b)
			names = append(names, b.KeyName)
		}
	}
	if len(next) == 0 {
		return
	}
	m.stop, m.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(m.done)
		for {
			if source := m.open(names); source != nil {
				m.poll(source, next)
				source.close()
			}
			// Recheck permission or reconnect without spinning when unavailable.
			select {
			case <-m.stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

const holdPollInterval = 15 * time.Millisecond

func (m *nativeHoldMonitor) poll(source holdSource, bindings []HoldKeyBinding) {
	var keys []string
	var active []HoldKeyBinding
	for _, b := range bindings {
		if source.supports(b.KeyName) {
			keys = append(keys, b.KeyName)
			active = append(active, b)
		}
	}
	if len(keys) == 0 || !source.sample() {
		return
	}
	pressed := make([]bool, len(active))
	// A key held through configuration (e.g. just recorded) or a
	// reconnect must be released before it can activate voice.
	blocked := make([]bool, len(active))
	for i, b := range active {
		blocked[i] = source.down(b.KeyName)
	}
	tick := time.NewTicker(holdPollInterval)
	defer tick.Stop()
	defer func() {
		for i, b := range active {
			if pressed[i] {
				b.OnChange(false)
			}
		}
		m.active.Store(nil)
	}()
	m.active.Store(&keys)
	for {
		select {
		case <-m.stop:
			return
		case <-tick.C:
			if !source.sample() {
				return
			}
		}
		for i, b := range active {
			down := source.down(b.KeyName)
			if blocked[i] {
				blocked[i] = down
				continue
			}
			if down != pressed[i] {
				pressed[i] = down
				// Dispatch UI changes in order. A delayed "down" after "up"
				// could otherwise leave the microphone enabled.
				b.OnChange(down)
			}
		}
	}
}

// The view records ordinary keys in the focused window. Only look for the
// special buttons it cannot reliably identify, and Escape to cancel.
var holdCaptureKeys = []string{"Escape", "CapsLock", "Mouse4", "Mouse5", "Mouse3", "Shift", "Ctrl", "Alt"}

func StartHoldKeyCapture(onCaptured func(string), onCancel func()) func() {
	stop := make(chan struct{})
	go func() {
		source := openHoldSource(holdCaptureKeys)
		if source == nil {
			return
		}
		defer source.close()
		captureHoldKey(source, stop, onCaptured, onCancel)
	}()
	return sync.OnceFunc(func() { close(stop) })
}

func captureHoldKey(source holdSource, stop <-chan struct{}, onCaptured func(string), onCancel func()) {
	prev := make([]bool, len(holdCaptureKeys))
	tick := time.NewTicker(holdPollInterval)
	defer tick.Stop()
	for first := true; source.sample(); first = false {
		for i, name := range holdCaptureKeys {
			if !source.supports(name) {
				continue
			}
			down := source.down(name)
			if !first && down && !prev[i] {
				select {
				case <-stop:
					return
				default:
				}
				if name == "Escape" {
					if onCancel != nil {
						onCancel()
					}
				} else if onCaptured != nil {
					onCaptured(name)
				}
				return
			}
			prev[i] = down
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}
