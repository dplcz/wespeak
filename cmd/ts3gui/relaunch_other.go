//go:build !windows

package main

import (
	"errors"
	"os"
	"time"
)

func cleanupStaleUpdateFiles() {}

func waitForParentExit(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for pid > 0 && os.Getppid() == pid && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
}

func canRelaunchElevated() bool {
	return false
}

func relaunchElevated(string) error {
	return errors.New("elevated relaunch is only supported on Windows")
}
