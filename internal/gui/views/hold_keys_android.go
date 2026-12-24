//go:build android

package views

import (
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
)

func hotkeyRecorder(c *ui.Context, _ *store.AppStore, _, label string) ui.Element {
	return ui.PrimaryButton(c, label)
}
func pollFocusedHoldKeys(*ui.Context, *store.AppStore) {}
func holdKeyHint(*store.AppStore, bool) string         { return "" }
