//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "bt_test Phase 1 PoC uses Windows WinRT AudioPlaybackConnection and requires Windows 10 (2004+) / Windows 11.")
	os.Exit(1)
}
