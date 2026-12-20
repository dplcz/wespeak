//go:build !windows

package desktop

import "runtime/debug"

// TrimMemoryOnHide returns unused Go heap spans to the OS when the window is hidden.
func TrimMemoryOnHide() {
	debug.FreeOSMemory()
}
