//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"ts3client/internal/gui/store"
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
)

var (
	modOle32           = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize = modOle32.NewProc("CoUninitialize")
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
// system tray icons, and config file locks before the updated or elevated instance starts up.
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

func canRelaunchElevated() bool {
	return true
}

func buildElevatedRelaunchArgs(pid int, configDir string) []string {
	var args []string
	if pid > 0 {
		args = append(args, "-wait-pid", strconv.Itoa(pid))
	}
	if dir := strings.TrimSpace(configDir); dir != "" {
		args = append(args, "-config-dir", dir)
	}
	return args
}

// relaunchElevated starts a new elevated WeSpeak instance via ShellExecuteW("runas")
// preserving the active configuration directory and passing -wait-pid so the new process
// waits for the current instance to finish graceful teardown.
func relaunchElevated(configDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	exePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	argLine := windows.ComposeCommandLine(buildElevatedRelaunchArgs(os.Getpid(), configDir))
	argsPtr, err := windows.UTF16PtrFromString(argLine)
	if err != nil {
		return err
	}
	cwdPtr, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// ShellExecuteW recommends STA COM initialization on the calling thread.
	hr, _, _ := procCoInitializeEx.Call(0, uintptr(coinitApartmentThreaded|coinitDisableOLE1DDE))
	if hr == 0 || hr == 1 { // S_OK or S_FALSE
		defer func() { _, _, _ = procCoUninitialize.Call() }()
	}

	if err := windows.ShellExecute(0, verbPtr, exePtr, argsPtr, cwdPtr, windows.SW_SHOWNORMAL); err != nil {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return store.ErrElevationCancelled
		}
		return err
	}
	return nil
}
