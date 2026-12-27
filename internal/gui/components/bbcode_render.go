package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// BBCodeOptions configures typography and maximum embedded image bounds for BBCodeText.
type BBCodeOptions struct {
	FontSize                 float32
	TextColor                style.Color
	MaxImgW                  float32
	MaxImgH                  float32
	UseHostMessageImageCache bool
}

// BBCodeText safely parses and renders TS3 BBCode (bold, italic, underline, strikethrough,
// color, size, code, noparse, quote, alignment, hr, safe http/https links, and bounded remote images).
func BBCodeText(st *store.AppStore, p *theme.Palette, raw string, opts BBCodeOptions) {
	fontSize := opts.FontSize
	if fontSize <= 0 {
		fontSize = 13.5
	}
	textColor := opts.TextColor
	if !textColor.IsSet() || textColor.A == 0 {
		textColor = p.Text
	}
	maxImgW := opts.MaxImgW
	if maxImgW <= 0 {
		maxImgW = 360
	}
	maxImgH := opts.MaxImgH
	if maxImgH <= 0 {
		maxImgH = 240
	}

	if raw == "" {
		return
	}
	if !hasBBCodeOrURL(raw) {
		ui.Text(raw).Style(style.FontSize(fontSize), style.TextColor(textColor)).Selectable()
		return
	}

	blocks := cachedParseBBCode(raw)
	if len(blocks) == 0 {
		return
	}

	if len(blocks) == 1 && !blocks[0].Quote && blocks[0].Align == bbAlignLeft && !blockHasNonText(blocks[0]) {
		renderBBInlineRun(st, p, blocks[0].Items, fontSize, textColor, bbAlignLeft)
		return
	}

	ui.Column().Style(style.Gap(4), style.MinWidth(0), style.Width(style.Fill)).Children(func() {
		for _, blk := range blocks {
			renderBBBlock(st, p, blk, fontSize, textColor, maxImgW, maxImgH, opts.UseHostMessageImageCache)
		}
	})
}

func blockHasNonText(blk bbBlock) bool {
	for _, it := range blk.Items {
		if it.Kind != bbNodeText {
			return true
		}
	}
	return false
}

func renderBBBlock(st *store.AppStore, p *theme.Palette, blk bbBlock, fontSize float32, textColor style.Color, maxImgW, maxImgH float32, useModalCache bool) {
	body := func() {
		i := 0
		for i < len(blk.Items) {
			it := blk.Items[i]
			switch it.Kind {
			case bbNodeDivider:
				ui.Box().Style(style.Padding(4, 0), style.Width(style.Fill)).Children(func() {
					ui.Divider()
				})
				i++
			case bbNodeImage:
				renderBBImage(st, p, it, maxImgW, maxImgH, useModalCache)
				i++
			default:
				j := i + 1
				for j < len(blk.Items) && blk.Items[j].Kind == bbNodeText {
					j++
				}
				renderBBInlineRun(st, p, blk.Items[i:j], fontSize, textColor, blk.Align)
				i = j
			}
		}
	}

	alignItem := style.Start
	switch blk.Align {
	case bbAlignCenter:
		alignItem = style.Center
	case bbAlignRight:
		alignItem = style.End
	}

	if blk.Quote {
		ui.Column().Style(
			style.Padding(6, 10),
			style.Gap(4),
			style.Radius(6),
			style.MinWidth(0),
			style.Width(style.Fill),
			style.Align(alignItem),
			style.Background(p.Elevated),
			style.BorderColor(p.Accent.Alpha(0.6)),
			style.BorderWidth(0, 0, 0, 3),
		).Children(body)
		return
	}
	if blk.Align != bbAlignLeft || blockHasNonText(blk) {
		ui.Column().Style(style.Gap(4), style.MinWidth(0), style.Width(style.Fill), style.Align(alignItem)).Children(body)
		return
	}
	body()
}

func renderBBInlineRun(st *store.AppStore, p *theme.Palette, items []bbInline, baseSize float32, baseColor style.Color, align bbAlign) {
	if len(items) == 0 {
		return
	}
	paraAttrs := []style.Attr{style.FontSize(baseSize), style.TextColor(baseColor)}
	switch align {
	case bbAlignCenter:
		paraAttrs = append(paraAttrs, style.TextAlign(style.Center), style.Width(style.Fill))
	case bbAlignRight:
		paraAttrs = append(paraAttrs, style.TextAlign(style.End), style.Width(style.Fill))
	}

	ui.RichText(func() {
		for _, it := range items {
			if it.Text == "" {
				continue
			}
			attrs := buildBBStyleAttrs(it.Style, baseSize, p)
			if it.Style.LinkURL != "" {
				safeURL, ok := store.ValidateBBCodeURL(it.Style.LinkURL)
				if !ok {
					ui.Text(it.Text).Style(attrs...)
					continue
				}
				if !it.Style.HasColor {
					attrs = append(attrs, style.TextColor(p.Accent))
				}
				attrs = append(attrs, style.Cursor(style.CursorPointer), style.Hover(style.Underline(true)))
				ui.Text(it.Text).Style(attrs...).Focusable().Role(ui.RoleLink).Tooltip(safeURL).OnClick(func() {
					openSafeBBCodeURL(st, safeURL)
				})
				continue
			}
			ui.Text(it.Text).Style(attrs...)
		}
	}).Style(paraAttrs...).Selectable()
}

func buildBBStyleAttrs(sp bbSpanStyle, baseSize float32, p *theme.Palette) []style.Attr {
	var attrs []style.Attr
	if sp.Bold {
		attrs = append(attrs, style.FontWeight(style.Bold))
	}
	if sp.Italic {
		attrs = append(attrs, style.Italic(true))
	}
	if sp.Underline {
		attrs = append(attrs, style.Underline(true))
	}
	if sp.Strike {
		attrs = append(attrs, style.Strikethrough(true))
	}
	if sp.Code {
		attrs = append(attrs, style.Font("monospace"), style.Background(p.Elevated), style.Radius(4), style.Padding(0, 4))
	}
	if sp.HasColor {
		attrs = append(attrs, style.TextColor(sp.Color))
	}
	if sp.Size > 0 {
		attrs = append(attrs, style.FontSize(sp.Size))
	} else if sp.SizeDelta != 0 {
		sz := baseSize + sp.SizeDelta
		if sz < minBBFontSize {
			sz = minBBFontSize
		} else if sz > maxBBFontSize {
			sz = maxBBFontSize
		}
		attrs = append(attrs, style.FontSize(sz))
	}
	return attrs
}

func renderBBImage(st *store.AppStore, p *theme.Palette, it bbInline, maxW, maxH float32, useModalCache bool) {
	if it.Blocked || it.ImageURL == "" {
		renderBBBlockedImagePill(p)
		return
	}
	if st == nil {
		renderBBImageFallback(st, p, it.ImageURL, "图片未加载")
		return
	}

	ui.Dynamic(func() {
		if st.Revision != nil {
			st.Revision.Get()
		}
		curP := st.PaletteTokens()
		var res store.RemoteImageResult
		if useModalCache {
			res = st.HostMessageBBCodeImage(it.ImageURL)
		} else {
			res = st.BBCodeImage(it.ImageURL)
		}
		renderBBImageResult(st, curP, it, res, maxW, maxH)
	})
}

func renderBBBlockedImagePill(p *theme.Palette) {
	ui.Row().Style(
		style.Gap(6),
		style.Padding(4, 8),
		style.Radius(6),
		style.Align(style.Center),
		style.Background(p.Elevated),
		style.BorderWidth(1),
		style.BorderColor(p.BorderSubtle),
	).Children(func() {
		ui.Icon(theme.IconImage).Style(style.Width(13), style.Height(13), style.TextColor(p.TextMuted), style.NoShrink(true))
		ui.Text("已屏蔽不安全的图片链接").Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
	})
}

func renderBBImageResult(st *store.AppStore, p *theme.Palette, it bbInline, res store.RemoteImageResult, maxW, maxH float32) {
	switch res.Status {
	case store.RemoteImageReady:
		if res.Bitmap == nil {
			renderBBImageFallback(st, p, it.ImageURL, "图片加载失败")
			return
		}
		natW, natH := ui.ImageSize(res.Bitmap)
		dw, dh := fitFloatBounds(natW, natH, maxW, maxH)
		attrs := []style.Attr{style.Width(dw), style.Height(dh), style.Radius(6)}
		safeURL, isLink := "", false
		if it.Style.LinkURL != "" {
			safeURL, isLink = store.ValidateBBCodeURL(it.Style.LinkURL)
			if isLink {
				attrs = append(attrs, style.Cursor(style.CursorPointer))
			}
		}
		img := ui.Image(res.Bitmap).Style(attrs...).Label("图片")
		if isLink {
			img.Role(ui.RoleLink).Focusable().Tooltip(safeURL).OnClick(func() {
				openSafeBBCodeURL(st, safeURL)
			})
		}
	case store.RemoteImageLoading:
		ui.Row().Style(
			style.Gap(6),
			style.Padding(6, 10),
			style.Radius(6),
			style.Align(style.Center),
			style.Background(p.Elevated),
			style.BorderWidth(1),
			style.BorderColor(p.BorderSubtle),
		).Children(func() {
			ui.Spinner()
			ui.Text("正在加载图片…").Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
		})
	case store.RemoteImageTooLarge:
		renderBBImageFallback(st, p, it.ImageURL, "图片超过 2 MB 限制")
	case store.RemoteImageBlocked:
		renderBBBlockedImagePill(p)
	default:
		renderBBImageFallback(st, p, it.ImageURL, "图片加载失败")
	}
}

func renderBBImageFallback(st *store.AppStore, p *theme.Palette, rawURL, label string) {
	safeURL, canOpen := store.ValidateBBCodeImageURL(rawURL)
	attrs := []style.Attr{
		style.Gap(6),
		style.Padding(4, 8),
		style.Radius(6),
		style.Align(style.Center),
		style.Background(p.Elevated),
		style.BorderWidth(1),
		style.BorderColor(p.BorderSubtle),
	}
	if canOpen {
		attrs = append(attrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Palette.SurfaceHover)))
	}
	pill := ui.Row().Style(attrs...)
	if canOpen {
		pill.Role(ui.RoleLink).Focusable().Tooltip(safeURL).OnClick(func() {
			openSafeBBCodeURL(st, safeURL)
		})
	}
	pill.Children(func() {
		ui.Icon(theme.IconImage).Style(style.Width(13), style.Height(13), style.TextColor(p.TextMuted), style.NoShrink(true))
		ui.Text(label).Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
	})
}

func fitFloatBounds(w, h, maxW, maxH float32) (float32, float32) {
	if w <= 0 || h <= 0 {
		return maxW, maxH
	}
	if w <= maxW && h <= maxH {
		return w, h
	}
	scale := min(maxW/w, maxH/h)
	dw := w * scale
	dh := h * scale
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	return dw, dh
}

func openSafeBBCodeURL(st *store.AppStore, rawURL string) {
	if st == nil || st.OpenExternalURL == nil {
		return
	}
	safeURL, ok := store.ValidateBBCodeURL(rawURL)
	if !ok {
		return
	}
	st.OpenExternalURL(safeURL)
}
