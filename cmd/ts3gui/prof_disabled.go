//go:build !prof

package main

func startProfiling() func() {
	return func() {}
}
