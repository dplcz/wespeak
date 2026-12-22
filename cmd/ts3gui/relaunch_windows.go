//go:build windows

package main

import (
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

func cleanupStaleUpdateFiles() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	_ = os.Remove(exe + ".old")
	_ = os.Remove(exe + ".new")
}

// waitForParentExit waits for the previous WeSpeak process to release audio devices,
// system tray icons, and config file locks before the updated instance starts up.
func waitForParentExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)

	ms := uint32(timeout.Milliseconds())
	if ms == 0 {
		ms = 5000
	}
	_, _ = windows.WaitForSingleObject(h, ms)
}
