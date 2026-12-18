//go:build !windows

package main

import "time"

func waitForParentExit(pid int, timeout time.Duration) {}
