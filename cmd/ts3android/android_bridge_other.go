//go:build !android || !cgo

package main

import (
	"ts3client/internal/gui/store"
	"ts3client/service"
)

func installAndroidBridge(*store.AppStore, *service.App) {}
func clearAndroidBridge()                                {}

func fetchNativeDiagnostics() (string, []diagSection, bool) { return "", nil, false }
func clearNativeDiagnostics()                               {}
