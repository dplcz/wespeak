//go:build windows

package desktop

import (
	"runtime/debug"
	"syscall"
)

var (
	kernel32Trim          = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess = kernel32Trim.NewProc("GetCurrentProcess")
	procSetProcessWSSize  = kernel32Trim.NewProc("SetProcessWorkingSetSize")
)

// TrimMemoryOnHide returns unused Go heap spans to the OS and asks Windows to trim
// cold working-set pages (such as idle GPU/font pages) while the window stays hidden in tray.
func TrimMemoryOnHide() {
	debug.FreeOSMemory()
	h, _, _ := procGetCurrentProcess.Call()
	if h != 0 {
		negOne := ^uintptr(0)
		_, _, _ = procSetProcessWSSize.Call(h, negOne, negOne)
	}
}
