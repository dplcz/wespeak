package components

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// HostBannerStrip renders the connected server's HostBanner above the chat tab bar.
// It collapses cleanly, respects the server's HostBannerMode, hides when empty/failed
// or when the mobile soft keyboard is open, and opens validated http/https URLs on click.
func HostBannerStrip(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	c := ui.Current()
	if sess == nil || sess.State != service.ConnectionStateConnected {
		return
	}
	if st.PhoneMode {
		// TODO(mygo 1.0): c.SafeArea() returns a ui.Reader[ui.Insets] in 1.0: read it with Get in a binding to follow it
		_, _, bottom, _ := c.SafeArea()
		if bottom > mobileKeyboardInsetThreshold {
			return
		}
	}
	res := st.HostBannerMedia(sess)
	if res.Status != store.RemoteImageReady || res.Bitmap == nil {
		return
	}

	btnSize := float32(24)
	padV, padH := float32(6), float32(12)
	maxH := float32(80)
	if st.PhoneMode {
		btnSize = 32
		padV, padH = 4, 10
		maxH = 58
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if sess.BannerCollapsed {
		// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Key("host-banner-collapsed").Style(s.Padding(3, padH), s.Gap(8), s.Align(s.Center), s.Background(p.Surface), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("服务器横幅").Style(s.FontSize(11.5), s.TextColor(p.TextMuted), s.Grow(1), s.SingleLine(true))
			expandBtn := ui.ButtonBase().Key("host-banner-expand").Style(s.Width(btnSize), s.Height(btnSize), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip("展开横幅").Label("展开服务器横幅")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if expandBtn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				expandBtn.Background(p.Hover)
			}
			expandBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconChevronD).Style(s.Width(14), s.Height(14), s.TextColor(p.TextSecondary))
			})
			expandBtn.OnClick(func() {
				st.ToggleBannerCollapsed()
			})
		})
		return
	}

	safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostBannerURL)
	fit := hostBannerFit(sess.Server.HostBannerMode)
	boxH := maxH
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if fit == ui.ScaleDown {
		_, natH := ui.ImageSize(res.Bitmap)
		if natH > 0 && float32(natH) < maxH {
			boxH = max(float32(28), float32(natH))
		}
	}

	// TODO(mygo 1.0): .Background(p.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("host-banner-strip").Style(s.Padding(padV, padH), s.Gap(8), s.Align(s.Center), s.Background(p.Surface), s.BorderColor(p.BorderSubtle), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		imgBox := ui.Box().Key("host-banner-img").Style(s.Grow(1), s.MinWidth(0), s.Height(boxH), s.Radius(6), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center))
		if hasLink {
			// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
			imgBox.Cursor(s.CursorPointer).Focusable().Role(ui.RoleLink).Tooltip(safeLink).Label("打开服务器横幅链接")
		}
		imgBox.Children(func() {
			ui.Image(res.Bitmap).Fit(fit).Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Label("服务器横幅")
		})
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if hasLink && imgBox.Clicked() {
			openSafeBBCodeURL(st, safeLink)
		}

		collapseBtn := ui.ButtonBase().Key("host-banner-collapse").Style(s.Width(btnSize), s.Height(btnSize), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).Tooltip("收起横幅").Label("收起服务器横幅")
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if collapseBtn.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			collapseBtn.Background(p.Hover)
		}
		collapseBtn.Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconChevronU).Style(s.Width(14), s.Height(14), s.TextColor(p.TextSecondary))
		})
		collapseBtn.OnClick(func() {
			st.ToggleBannerCollapsed()
		})
	})
}

func hostBannerFit(mode uint8) ui.Fit {
	switch mode {
	case service.HostBannerModeAdjustIgnoreAspect:
		return ui.FillBox
	case service.HostBannerModeAdjustKeepAspect:
		return ui.Contain
	default:
		// Use ScaleDown for NoAdjust so large banners remain legible on narrow desktop/phone windows.
		return ui.ScaleDown
	}
}

// HostButtonBadge renders the compact server HostButton icon inside the server header.
// When no image is available but HostButtonURL is valid, it falls back to a link icon.
func HostButtonBadge(st *store.AppStore, p *theme.Palette, sess *store.SessionState, size float32) {
	if sess == nil || sess.State != service.ConnectionStateConnected {
		return
	}
	safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostButtonURL)
	res := st.HostButtonMedia(sess)
	hasImg := res.Status == store.RemoteImageReady && res.Bitmap != nil
	if !hasImg && !hasLink {
		return
	}

	tip := strings.TrimSpace(sess.Server.HostButtonTooltip)
	if tip == "" {
		tip = "服务器链接"
	}
	btn := ui.ButtonBase().Key("hdr-host-btn").Style(s.Width(size), s.Height(size), s.Radius(6), s.Align(s.Center), s.Justify(s.Center)).
		Disabled(!hasLink).Tooltip(tip).Label(tip)
	if hasLink {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		btn.Cursor(s.CursorPointer)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if btn.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			btn.Background(p.Hover)
		}
	}
	btn.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hasImg {
			imgSz := max(float32(14), size-6)
			ui.Image(res.Bitmap).Fit(ui.Contain).Style(s.Width(imgSz), s.Height(imgSz), s.Radius(4))
		} else {
			// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconExternalLink).Style(s.Width(14), s.Height(14), s.TextColor(p.TextSecondary))
		}
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if hasLink && btn.Clicked() {
		openSafeBBCodeURL(st, safeLink)
	}
}

// hostButtonInspectorCard renders the server HostButton link inside the inspector,
// giving touch/phone users a visible label alongside the icon.
func hostButtonInspectorCard(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	if sess == nil || sess.State != service.ConnectionStateConnected {
		return
	}
	safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostButtonURL)
	res := st.HostButtonMedia(sess)
	hasImg := res.Status == store.RemoteImageReady && res.Bitmap != nil
	if !hasImg && !hasLink {
		return
	}
	label := strings.TrimSpace(sess.Server.HostButtonTooltip)
	if label == "" {
		label = "访问服务器主页"
	}
	inspectorCard(p, "服务器链接", func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if hasImg {
				ui.Image(res.Bitmap).Fit(ui.Contain).Style(s.Width(24), s.Height(24), s.Radius(4), s.NoShrink(true))
			} else {
				// TODO(mygo 1.0): .TextColor(p.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(theme.IconExternalLink).Style(s.Width(16), s.Height(16), s.TextColor(p.Accent), s.NoShrink(true))
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(12.5), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hasLink {
			ui.Button("打开链接").Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
				openSafeBBCodeURL(st, safeLink)
			})
		}
	})
}
