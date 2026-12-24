package components

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// HostBannerStrip renders the connected server's HostBanner above the chat tab bar.
// It collapses cleanly, respects the server's HostBannerMode, hides when empty/failed
// or when the mobile soft keyboard is open, and opens validated http/https URLs on click.
func HostBannerStrip(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
	if sess == nil || sess.State != service.ConnectionStateConnected {
		return
	}
	if st.PhoneMode {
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

	if sess.BannerCollapsed {
		ui.Row(c.Key("host-banner-collapsed")).Padding(3, padH).Gap(8).AlignItems(ui.Center).
			Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Text(c, "服务器横幅").FontSize(11.5).TextColor(p.TextMuted).Grow(1).SingleLine()
			expandBtn := ui.ButtonBase(c.Key("host-banner-expand")).Size(btnSize, btnSize).Radius(6).Center().
				Cursor(ui.CursorPointer).Tooltip("展开横幅").Label("展开服务器横幅")
			if expandBtn.Hovered() {
				expandBtn.Background(p.Hover)
			}
			expandBtn.Children(func() {
				ui.Icon(c, theme.IconChevronD).Size(14, 14).TextColor(p.TextSecondary)
			})
			if expandBtn.Clicked() {
				st.ToggleBannerCollapsed()
			}
		})
		return
	}

	safeLink, hasLink := store.ValidateBBCodeURL(sess.Server.HostBannerURL)
	fit := hostBannerFit(sess.Server.HostBannerMode)
	boxH := maxH
	if fit == ui.ScaleDown {
		_, natH := ui.ImageSize(res.Bitmap)
		if natH > 0 && float32(natH) < maxH {
			boxH = max(float32(28), float32(natH))
		}
	}

	ui.Row(c.Key("host-banner-strip")).Padding(padV, padH).Gap(8).AlignItems(ui.Center).
		Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
		imgBox := ui.Box(c.Key("host-banner-img")).Grow(1).MinWidth(0).Height(boxH).Radius(6).Clip().Center()
		if hasLink {
			imgBox.Cursor(ui.CursorPointer).Focusable().Role(ui.RoleLink).Tooltip(safeLink).Label("打开服务器横幅链接")
		}
		imgBox.Children(func() {
			ui.Image(c, res.Bitmap).Fill().Fit(fit).Clip().Label("服务器横幅")
		})
		if hasLink && imgBox.Clicked() {
			openSafeBBCodeURL(st, safeLink)
		}

		collapseBtn := ui.ButtonBase(c.Key("host-banner-collapse")).Size(btnSize, btnSize).Radius(6).Center().
			Shrink(0).Cursor(ui.CursorPointer).Tooltip("收起横幅").Label("收起服务器横幅")
		if collapseBtn.Hovered() {
			collapseBtn.Background(p.Hover)
		}
		collapseBtn.Children(func() {
			ui.Icon(c, theme.IconChevronU).Size(14, 14).TextColor(p.TextSecondary)
		})
		if collapseBtn.Clicked() {
			st.ToggleBannerCollapsed()
		}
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
func HostButtonBadge(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState, size float32) {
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
	btn := ui.ButtonBase(c.Key("hdr-host-btn")).Size(size, size).Radius(6).Center().
		Disabled(!hasLink).Tooltip(tip).Label(tip)
	if hasLink {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Background(p.Hover)
		}
	}
	btn.Children(func() {
		if hasImg {
			imgSz := max(float32(14), size-6)
			ui.Image(c, res.Bitmap).Size(imgSz, imgSz).Radius(4).Fit(ui.Contain)
		} else {
			ui.Icon(c, theme.IconExternalLink).Size(14, 14).TextColor(p.TextSecondary)
		}
	})
	if hasLink && btn.Clicked() {
		openSafeBBCodeURL(st, safeLink)
	}
}

// hostButtonInspectorCard renders the server HostButton link inside the inspector,
// giving touch/phone users a visible label alongside the icon.
func hostButtonInspectorCard(c *ui.Context, st *store.AppStore, p *theme.Palette, sess *store.SessionState) {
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
	inspectorCard(c, p, "服务器链接", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if hasImg {
				ui.Image(c, res.Bitmap).Size(24, 24).Radius(4).Fit(ui.Contain).Shrink(0)
			} else {
				ui.Icon(c, theme.IconExternalLink).Size(16, 16).TextColor(p.Accent).Shrink(0)
			}
			ui.Text(c, label).FontSize(12.5).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
		})
		if hasLink {
			if ui.Button(c, "打开链接").WidthPercent(100).Height(30).Clicked() {
				openSafeBBCodeURL(st, safeLink)
			}
		}
	})
}
