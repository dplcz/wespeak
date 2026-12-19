//go:build !windows && (!darwin || ios) && (!linux || android || (!amd64 && !arm64))

package desktop

type stubHoldKeyMonitor struct{}

// NewHoldKeyMonitor returns a no-op monitor on unsupported platforms.
// Focused-window hold-key detection runs inside the UI view loop via ui.Context.KeyDown.
func NewHoldKeyMonitor() HoldKeyMonitor {
	return stubHoldKeyMonitor{}
}

func (stubHoldKeyMonitor) Configure([]HoldKeyBinding)              {}
func (stubHoldKeyMonitor) Available(string, ...HoldKeyAction) bool { return false }
func (stubHoldKeyMonitor) TriggerDescription(HoldKeyAction) string { return "" }
func (stubHoldKeyMonitor) Close()                                  {}

// StartHoldKeyCapture leaves key capture to ui.Context on unsupported platforms.
func StartHoldKeyCapture(onCaptured func(keyName string), onCancel func()) func() {
	return func() {}
}
