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

	outer := ui.Box().Style(style.Width(size), style.Height(size), style.Radius(size/2), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(bg))
	switch {
	case whispering:
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		outer.Border(2, p.Whisper).Shadow(0, 0, 8, 0, p.Whisper.Alpha(0.45))
	case talking:
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		outer.Border(2, p.Talking).Shadow(0, 0, 8, 0, p.Talking.Alpha(0.45))
	}
	fontSize := size * 0.44
	if fontSize < 10 {
		fontSize = 10
	}
	outer.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
		AvatarBadge(p, me.UID, bitmap, me.Name, 50, false, false)
		ui.Column().Style(style.Gap(4), style.Grow(1), style.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case st.AvatarUploading():
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("正在上传头像…").Style(style.FontSize(13), style.TextColor(p.TextSecondary))
			case d.Preview != nil:
				ui.Row().Style(style.Gap(6)).Children(func() {
					ui.PrimaryButton("确认上传").Style(style.Height(30)).OnClick(func() {
						st.UploadAvatar()
					})
					ui.Button("放弃").Style(style.Height(30)).OnClick(func() {
						d.Discard()
					})
				})
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("上传后立即在当前服务器生效").Style(style.FontSize(12), style.TextColor(p.TextMuted))
			default:
				ui.Row().Children(func() {
					ui.Button("选择头像").Style(style.Height(30)).Disabled(d.Choosing).OnClick(func() {
						st.ChooseAvatar()
					})
				})
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("PNG、JPEG 或 GIF，最大 8 MB").Style(style.FontSize(12), style.TextColor(p.TextMuted))
			}
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.Error != "" {
		// TODO(mygo 1.0): .TextColor(p.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(d.Error).Style(style.FontSize(12.5), style.TextColor(p.Danger))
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
