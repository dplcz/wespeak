package components

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// AvatarBadge preserves the speaking ring and falls back to initials while loading.
func AvatarBadge(p *theme.Palette, uid string, bitmap *ui.Bitmap, name string, size float32, talking, whispering bool) ui.Element {
	seed := uid
	if seed == "" {
		seed = name
	}
	bg := theme.AvatarColor(seed)
	initial := firstInitial(name)

	attrs := []style.Attr{
		style.Width(size),
		style.Height(size),
		style.Radius(size / 2),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.NoShrink(true),
		style.Background(bg),
	}
	switch {
	case whispering:
		attrs = append(attrs,
			style.BorderWidth(2),
			style.BorderColor(p.Whisper),
			style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 8, Spread: 0, Color: p.Whisper.Alpha(0.45)}),
		)
	case talking:
		attrs = append(attrs,
			style.BorderWidth(2),
			style.BorderColor(p.Talking),
			style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 8, Spread: 0, Color: p.Talking.Alpha(0.45)}),
		)
	}
	outer := ui.Box().Style(attrs...)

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
			ui.Avatar(name, bitmap).Style(style.Width(side), style.Height(side), style.Radius(side/2))
			return
		}
		ui.Text(initial).Style(style.FontSize(fontSize), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
	})
	return outer
}

func profileAvatar(st *store.AppStore, p *theme.Palette) {
	ui.Dynamic(func() {
		if st.Revision != nil {
			st.Revision.Get()
		}
		curP := st.PaletteTokens()
		if curP == nil {
			curP = p
		}
		d := st.ProfileModal.Avatar
		me, ok := st.OwnClient()
		if d == nil || !ok || !st.IsConnected() || st.OpenFileDialog == nil {
			return
		}
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			bitmap := d.Preview
			if bitmap == nil {
				bitmap = st.ClientAvatar(me.ID, me.UID)
			}
			AvatarBadge(curP, me.UID, bitmap, me.Name, 50, false, false)
			ui.Column().Style(style.Gap(4), style.Grow(1), style.MinWidth(0)).Children(func() {
				switch {
				case st.AvatarUploading():
					ui.Text("正在上传头像…").Style(style.FontSize(13), style.TextColor(curP.TextSecondary))
				case d.Preview != nil:
					ui.Row().Style(style.Gap(6)).Children(func() {
						ui.PrimaryButton("确认上传").Style(style.Height(30)).OnClick(func() {
							st.UploadAvatar()
							st.Bump()
						})
						ui.Button("放弃").Style(style.Height(30)).OnClick(func() {
							d.Discard()
							st.Bump()
						})
					})
					ui.Text("上传后立即在当前服务器生效").Style(style.FontSize(12), style.TextColor(curP.TextMuted))
				default:
					ui.Row().Children(func() {
						ui.Button("选择头像").Disabled(d.Choosing).Style(style.Height(30)).OnClick(func() {
							st.ChooseAvatar()
							st.Bump()
						})
					})
					ui.Text("PNG、JPEG 或 GIF，最大 8 MB").Style(style.FontSize(12), style.TextColor(curP.TextMuted))
				}
			})
		})
		if d.Error != "" {
			ui.Text(d.Error).Style(style.FontSize(12.5), style.TextColor(curP.Danger))
		}
	})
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
