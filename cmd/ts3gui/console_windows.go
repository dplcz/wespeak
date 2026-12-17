//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcessList = modKernel32.NewProc("GetConsoleProcessList")
	procFreeConsole           = modKernel32.NewProc("FreeConsole")
)

// detachOwnConsole releases the console window when WeSpeak is launched standalone
// (e.g. double-clicked from Explorer), while preserving terminal output when run from
// an existing cmd/PowerShell session.
func detachOwnConsole() {
	var pids [2]uint32
	count, _, _ := procGetConsoleProcessList.Call(
		uintptr(unsafe.Pointer(&pids[0])),
		uintptr(len(pids)),
	)
	if count == 1 {
		_, _, _ = procFreeConsole.Call()
	}
}
