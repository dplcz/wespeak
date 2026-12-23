package components

import (
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// These are server-reported flags. In particular, the recording badge does
// not depend on the client's current speaking or mute state.
func clientFlags(c *ui.Context, p *theme.Palette, cl service.ClientDTO, details bool) {
	flag := func(icon *ui.SVG, caption string, color ui.Color) {
		ui.Icon(c, icon).Size(14, 14).TextColor(color).Shrink(0).Label(caption).Tooltip(caption)
		if details {
			ui.Text(c, caption).FontSize(12).TextColor(color).SingleLine()
		}
	}
	if cl.IsRecording {
		flag(theme.IconRecording, "正在录音", p.Danger)
	}
	if cl.IsChannelCommander {
		flag(theme.IconCommander, "频道指挥官", p.Accent)
	}
}
