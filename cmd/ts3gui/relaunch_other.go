//go:build !windows

package main

import (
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
