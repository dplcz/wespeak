//go:build android && cgo

package main

import "ts3client/internal/androidvoice"

func installAndroidBridge() {
	androidvoice.Install()
}

func clearAndroidBridge() {
	androidvoice.Uninstall()
}
