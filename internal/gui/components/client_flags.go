package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// These are server-reported flags. In particular, the recording badge does
// not depend on the client's current speaking or mute state.
func clientFlags(p *theme.Palette, cl service.ClientDTO, details bool) {
	flag := func(icon *ui.SVG, caption string, color s.Color) {
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(color), s.NoShrink(true)).Label(caption).Tooltip(caption)
		if details {
			ui.Text(caption).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true))
		}
	}
	if cl.IsRecording {
		flag(theme.IconRecording, "正在录音", p.Danger)
	}
	if cl.IsChannelCommander {
		flag(theme.IconCommander, "频道指挥官", p.Accent)
	}
}
