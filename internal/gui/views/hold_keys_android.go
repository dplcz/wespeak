//go:build android

package views

import (
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func capturePressedHotkey(*ui.Context, bool) (string, bool) { return "", false }
func pollFocusedHoldKeys(*ui.Context, *store.AppStore)      {}
func holdKeyHint(*store.AppStore, bool) string              { return "" }
