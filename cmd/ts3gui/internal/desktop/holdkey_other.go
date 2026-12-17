//go:build !windows

package desktop

type stubHoldKeyMonitor struct{}

// NewHoldKeyMonitor returns a no-op OS monitor on non-Windows platforms.
// Focused-window hold-key detection runs inside the UI view loop via ui.Context.KeyDown.
func NewHoldKeyMonitor() HoldKeyMonitor {
	return stubHoldKeyMonitor{}
}

func (stubHoldKeyMonitor) Configure([]HoldKeyBinding) {}
func (stubHoldKeyMonitor) Close()                     {}

// StartHoldKeyCapture is a no-op on non-Windows platforms where key capture runs via ui.Context.
func StartHoldKeyCapture(onCaptured func(keyName string), onCancel func()) func() {
	return func() {}
}
