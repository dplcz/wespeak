package components

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/theme"
)

// AvatarBadge renders a circular user avatar with initials and optional speaking/whispering ring.
// M7 Extension Slot: uid and iconID are accepted here so TCP 30033 avatar/icon caching can swap in
// decoded ui.Bitmap images globally without touching callers.
func AvatarBadge(c *ui.Context, p *theme.Palette, uid string, iconID uint32, name string, size float32, talking, whispering bool) ui.Element {
	_ = iconID // Reserved for M7 icon/avatar cache lookup.
	seed := uid
	if seed == "" {
		seed = name
	}
	bg := theme.AvatarColor(seed)
	initial := firstInitial(name)

	outer := ui.Box(c).Size(size, size).Radius(size / 2).Center().Shrink(0).Background(bg)
	switch {
	case whispering:
		outer.Border(2, p.Whisper).Shadow(0, 0, 8, 0, p.Whisper.Alpha(0.45))
	case talking:
		outer.Border(2, p.Talking).Shadow(0, 0, 8, 0, p.Talking.Alpha(0.45))
	}
	fontSize := size * 0.44
	if fontSize < 10 {
		fontSize = 10
	}
	outer.Children(func() {
		ui.Text(c, initial).FontSize(fontSize).Bold().TextColor(ui.RGB(255, 255, 255)).SingleLine()
	})
	return outer
}

func firstInitial(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "?"
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
