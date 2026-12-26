//go:build android

package views

import (
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func hotkeyRecorder(_ *store.AppStore, _, label string) ui.Element {
	return ui.PrimaryButton(label)
}
func pollFocusedHoldKeys(*store.AppStore)      {}
func holdKeyHint(*store.AppStore, bool) string { return "" }
