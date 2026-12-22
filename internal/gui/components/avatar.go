package components

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// AvatarBadge preserves the speaking ring and falls back to initials while loading.
func AvatarBadge(c *ui.Context, p *theme.Palette, uid string, bitmap *ui.Bitmap, name string, size float32, talking, whispering bool) ui.Element {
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
		if bitmap != nil {
			side := size
			if talking || whispering {
				side -= 4
			}
			ui.Avatar(c, name, bitmap).Size(side, side).Radius(side / 2)
			return
		}
		ui.Text(c, initial).FontSize(fontSize).Bold().TextColor(ui.RGB(255, 255, 255)).SingleLine()
	})
	return outer
}

func profileAvatar(c *ui.Context, st *store.AppStore, p *theme.Palette) {
	d := st.ProfileModal.Avatar
	me, ok := st.OwnClient()
	if d == nil || !ok || !st.IsConnected() || st.OpenFileDialog == nil {
		return
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		bitmap := d.Preview
		if bitmap == nil {
			bitmap = st.ClientAvatar(me.ID, me.UID)
		}
		AvatarBadge(c, p, me.UID, bitmap, me.Name, 50, false, false)
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			switch {
			case st.AvatarUploading():
				ui.Text(c, "正在上传头像…").FontSize(13).TextColor(p.TextSecondary)
			case d.Preview != nil:
				ui.Row(c).Gap(6).Children(func() {
					if ui.PrimaryButton(c, "确认上传").Height(30).Clicked() {
						st.UploadAvatar()
					}
					if ui.Button(c, "放弃").Height(30).Clicked() {
						d.Discard()
					}
				})
				ui.Text(c, "上传后立即在当前服务器生效").FontSize(12).TextColor(p.TextMuted)
			default:
				ui.Row(c).Children(func() {
					if ui.Button(c, "选择头像").Height(30).Disabled(d.Choosing).Clicked() {
						st.ChooseAvatar()
					}
				})
				ui.Text(c, "PNG、JPEG 或 GIF，最大 8 MB").FontSize(12).TextColor(p.TextMuted)
			}
		})
	})
	if d.Error != "" {
		ui.Text(c, d.Error).FontSize(12.5).TextColor(p.Danger)
	}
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
