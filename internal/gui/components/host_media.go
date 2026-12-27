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
	safeArea := c.SafeArea()
	ui.Dynamic(func() {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if sess == nil || sess.State != service.ConnectionStateConnected {
			return
		}
		if st.PhoneMode && safeArea.Get().Bottom > mobileKeyboardInsetThreshold {
			return
		}
		res := st.HostBannerMedia(sess)
		if res.Status != store.RemoteImageReady || res.Bitmap == nil {
			return
		}
		curP := st.PaletteTokens()
		if curP == nil {
			curP = p
		}

		btnSize := float32(24)
		padV, padH := float32(6), float32(12)
		maxH := float32(80)
		if st.PhoneMode {
			btnSize = 32
			padV, padH = 4, 10
			maxH = 58
		}

		if sess.BannerCollapsed {
			ui.Row().Key("host-banner-collapsed").Style(
				s.Padding(3, padH),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(curP.Surface),
				s.BorderColor(curP.BorderSubtle),
				s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				ui.Text("服务器横幅").Style(s.FontSize(11.5), s.TextColor(curP.TextMuted), s.Grow(1), s.SingleLine(true))
				ui.ButtonBase().Key("host-banner-expand").Style(
					s.Width(btnSize),
					s.Height(btnSize),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(curP.Hover)),
				).Tooltip("展开横幅").Label("展开服务器横幅").Children(func() {
					ui.Icon(theme.IconChevronD).Style(s.Width(14), s.Height(14), s.TextColor(curP.TextSecondary))
				}).OnClick(func() {
					st.ToggleBannerCollapsed()
					st.Bump()
				})
			})
			return
		}

		safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostBannerURL)
		fit := hostBannerFit(sess.Server.HostBannerMode)
		boxH := maxH
		if fit == ui.ScaleDown {
			_, natH := ui.ImageSize(res.Bitmap)
			if natH > 0 && natH < maxH {
				boxH = max(float32(28), natH)
			}
		}

		ui.Row().Key("host-banner-strip").Style(
			s.Padding(padV, padH),
			s.Gap(8),
			s.Align(s.Center),
			s.Background(curP.Surface),
			s.BorderColor(curP.BorderSubtle),
			s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			imgAttrs := []s.Attr{
				s.Grow(1),
				s.MinWidth(0),
				s.Height(boxH),
				s.Radius(6),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
			}
			if hasLink {
				imgAttrs = append(imgAttrs, s.Cursor(s.CursorPointer))
			}
			imgBox := ui.Box().Key("host-banner-img").Style(imgAttrs...)
			if hasLink {
				imgBox.Focusable().Role(ui.RoleLink).Tooltip(safeLink).Label("打开服务器横幅链接").OnClick(func() {
					openSafeBBCodeURL(st, safeLink)
				})
			}
			imgBox.Children(func() {
				ui.Image(res.Bitmap).Fit(fit).Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Label("服务器横幅")
			})

			ui.ButtonBase().Key("host-banner-collapse").Style(
				s.Width(btnSize),
				s.Height(btnSize),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(curP.Hover)),
			).Tooltip("收起横幅").Label("收起服务器横幅").Children(func() {
				ui.Icon(theme.IconChevronU).Style(s.Width(14), s.Height(14), s.TextColor(curP.TextSecondary))
			}).OnClick(func() {
				st.ToggleBannerCollapsed()
				st.Bump()
			})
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
	ui.Dynamic(func() {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if sess == nil || sess.State != service.ConnectionStateConnected {
			return
		}
		safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostButtonURL)
		res := st.HostButtonMedia(sess)
		hasImg := res.Status == store.RemoteImageReady && res.Bitmap != nil
		if !hasImg && !hasLink {
			return
		}
		curP := st.PaletteTokens()
		if curP == nil {
			curP = p
		}

		tip := strings.TrimSpace(sess.Server.HostButtonTooltip)
		if tip == "" {
			tip = "服务器链接"
		}
		attrs := []s.Attr{
			s.Width(size),
			s.Height(size),
			s.Radius(6),
			s.Align(s.Center),
			s.Justify(s.Center),
		}
		if hasLink {
			attrs = append(attrs, s.Cursor(s.CursorPointer), s.Hover(s.Background(curP.Hover)))
		}
		btn := ui.ButtonBase().Key("hdr-host-btn").Style(attrs...).Disabled(!hasLink).Tooltip(tip).Label(tip)
		btn.Children(func() {
			if hasImg {
				imgSz := max(float32(14), size-6)
				ui.Image(res.Bitmap).Fit(ui.Contain).Style(s.Width(imgSz), s.Height(imgSz), s.Radius(4))
			} else {
				ui.Icon(theme.IconExternalLink).Style(s.Width(14), s.Height(14), s.TextColor(curP.TextSecondary))
			}
		})
		if hasLink {
			btn.OnClick(func() {
				openSafeBBCodeURL(st, safeLink)
			})
		}
	})
}

// hostButtonInspectorCard renders the server HostButton link inside the inspector,
// giving touch/phone users a visible label alongside the icon.
func hostButtonInspectorCard(st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	ui.Dynamic(func() {
		if st.Revision != nil {
			st.Revision.Get()
		}
		if sess == nil || sess.State != service.ConnectionStateConnected {
			return
		}
		safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostButtonURL)
		res := st.HostButtonMedia(sess)
		hasImg := res.Status == store.RemoteImageReady && res.Bitmap != nil
		if !hasImg && !hasLink {
			return
		}
		curP := st.PaletteTokens()
		if curP == nil {
			curP = p
		}
		label := strings.TrimSpace(sess.Server.HostButtonTooltip)
		if label == "" {
			label = "访问服务器主页"
		}
		inspectorCard(curP, "服务器链接", func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				if hasImg {
					ui.Image(res.Bitmap).Fit(ui.Contain).Style(s.Width(24), s.Height(24), s.Radius(4), s.NoShrink(true))
				} else {
					ui.Icon(theme.IconExternalLink).Style(s.Width(16), s.Height(16), s.TextColor(curP.Accent), s.NoShrink(true))
				}
				ui.Text(label).Style(s.FontSize(12.5), s.TextColor(curP.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			})
			if hasLink {
				ui.Button("打开链接").Style(s.Width(s.Percent(100)), s.Height(30)).OnClick(func() {
					openSafeBBCodeURL(st, safeLink)
				})
			}
		})
	})
}
