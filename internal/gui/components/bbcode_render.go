package components

import (
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
)

// BBCodeOptions configures typography and maximum embedded image bounds for BBCodeText.
type BBCodeOptions struct {
	FontSize                 float32
	TextColor                ui.Color
	MaxImgW                  float32
	MaxImgH                  float32
	UseHostMessageImageCache bool
}

// BBCodeText safely parses and renders TS3 BBCode (bold, italic, underline, strikethrough,
// color, size, code, noparse, quote, alignment, hr, safe http/https links, and bounded remote images).
func BBCodeText(c *ui.Context, st *store.AppStore, p *theme.Palette, raw string, opts BBCodeOptions) {
	fontSize := opts.FontSize
	if fontSize <= 0 {
		fontSize = 13.5
	}
	textColor := opts.TextColor
	if textColor.A == 0 {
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
		ui.Text(c, raw).FontSize(fontSize).TextColor(textColor).Selectable()
		return
	}

	blocks := cachedParseBBCode(raw)
	if len(blocks) == 0 {
		return
	}

	if len(blocks) == 1 && !blocks[0].Quote && blocks[0].Align == bbAlignLeft && !blockHasNonText(blocks[0]) {
		renderBBInlineRun(c, st, p, blocks[0].Items, fontSize, textColor, bbAlignLeft)
		return
	}

	ui.Column(c).Gap(4).MinWidth(0).FillWidth().Children(func() {
		for _, blk := range blocks {
			renderBBBlock(c, st, p, blk, fontSize, textColor, maxImgW, maxImgH, opts.UseHostMessageImageCache)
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

func renderBBBlock(c *ui.Context, st *store.AppStore, p *theme.Palette, blk bbBlock, fontSize float32, textColor ui.Color, maxImgW, maxImgH float32, useModalCache bool) {
	body := func() {
		i := 0
		for i < len(blk.Items) {
			it := blk.Items[i]
			switch it.Kind {
			case bbNodeDivider:
				ui.Box(c).Padding(4, 0).FillWidth().Children(func() {
					ui.Divider(c)
				})
				i++
			case bbNodeImage:
				renderBBImage(c, st, p, it, maxImgW, maxImgH, useModalCache)
				i++
			default:
				j := i + 1
				for j < len(blk.Items) && blk.Items[j].Kind == bbNodeText {
					j++
				}
				renderBBInlineRun(c, st, p, blk.Items[i:j], fontSize, textColor, blk.Align)
				i = j
			}
		}
	}

	alignItem := ui.Start
	switch blk.Align {
	case bbAlignCenter:
		alignItem = ui.Center
	case bbAlignRight:
		alignItem = ui.End
	}

	if blk.Quote {
		ui.Column(c).Padding(6, 10).Gap(4).Radius(6).MinWidth(0).FillWidth().
			AlignItems(alignItem).Background(p.Elevated).
			BorderWidth(0, 0, 0, 3).BorderColor(p.Accent.Alpha(0.6)).
			Children(body)
		return
	}
	if blk.Align != bbAlignLeft || blockHasNonText(blk) {
		ui.Column(c).Gap(4).MinWidth(0).FillWidth().AlignItems(alignItem).Children(body)
		return
	}
	body()
}

func renderBBInlineRun(c *ui.Context, st *store.AppStore, p *theme.Palette, items []bbInline, baseSize float32, baseColor ui.Color, align bbAlign) {
	if len(items) == 0 {
		return
	}
	para := ui.RichText(c).FontSize(baseSize).TextColor(baseColor).Selectable()
	switch align {
	case bbAlignCenter:
		para.TextAlign(ui.Center).FillWidth()
	case bbAlignRight:
		para.TextAlign(ui.End).FillWidth()
	}
	para.Children(func() {
		for _, it := range items {
			if it.Text == "" {
				continue
			}
			el := ui.Text(c, it.Text)
			applyBBStyle(el, it.Style, baseSize, p)
			if it.Style.LinkURL != "" {
				safeURL, ok := store.ValidateBBCodeURL(it.Style.LinkURL)
				if !ok {
					continue
				}
				if !it.Style.HasColor {
					el.TextColor(p.Accent)
				}
				el.Cursor(ui.CursorPointer).Focusable().Role(ui.RoleLink).Tooltip(safeURL)
				if el.Hovered() {
					el.Underline()
				}
				if el.Clicked() {
					openSafeBBCodeURL(st, safeURL)
				}
			}
		}
	})
}

func applyBBStyle(el ui.Element, s bbSpanStyle, baseSize float32, p *theme.Palette) {
	if s.Bold {
		el.Bold()
	}
	if s.Italic {
		el.Italic()
	}
	if s.Underline {
		el.Underline()
	}
	if s.Strike {
		el.Strikethrough()
	}
	if s.Code {
		el.Font("monospace").Background(p.Elevated).Radius(4).Padding(0, 4)
	}
	if s.HasColor {
		el.TextColor(s.Color)
	}
	if s.Size > 0 {
		el.FontSize(s.Size)
	} else if s.SizeDelta != 0 {
		sz := baseSize + s.SizeDelta
		if sz < minBBFontSize {
			sz = minBBFontSize
		} else if sz > maxBBFontSize {
			sz = maxBBFontSize
		}
		el.FontSize(sz)
	}
}

func renderBBImage(c *ui.Context, st *store.AppStore, p *theme.Palette, it bbInline, maxW, maxH float32, useModalCache bool) {
	if it.Blocked || it.ImageURL == "" {
		ui.Row(c).Gap(6).Padding(4, 8).Radius(6).AlignItems(ui.Center).
			Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
			ui.Icon(c, theme.IconImage).Size(13, 13).TextColor(p.TextMuted).Shrink(0)
			ui.Text(c, "已屏蔽不安全的图片链接").FontSize(12).TextColor(p.TextMuted).SingleLine()
		})
		return
	}
	if st == nil {
		renderBBImageFallback(c, st, p, it.ImageURL, "图片未加载")
		return
	}

	var res store.RemoteImageResult
	if useModalCache {
		res = st.HostMessageBBCodeImage(it.ImageURL)
	} else {
		res = st.BBCodeImage(it.ImageURL)
	}
	renderBBImageResult(c, st, p, it, res, maxW, maxH)
}

func renderBBImageResult(c *ui.Context, st *store.AppStore, p *theme.Palette, it bbInline, res store.RemoteImageResult, maxW, maxH float32) {
	switch res.Status {
	case store.RemoteImageReady:
		if res.Bitmap == nil {
			renderBBImageFallback(c, st, p, it.ImageURL, "图片加载失败")
			return
		}
		natW, natH := ui.ImageSize(res.Bitmap)
		dw, dh := fitFloatBounds(float32(natW), float32(natH), maxW, maxH)
		img := ui.Image(c, res.Bitmap).Size(dw, dh).Radius(6).Label("图片")
		if it.Style.LinkURL != "" {
			if safeURL, ok := store.ValidateBBCodeURL(it.Style.LinkURL); ok {
				img.Cursor(ui.CursorPointer).Role(ui.RoleLink).Focusable().Tooltip(safeURL)
				if img.Clicked() {
					openSafeBBCodeURL(st, safeURL)
				}
			}
		}
	case store.RemoteImageLoading:
		ui.Row(c).Gap(6).Padding(6, 10).Radius(6).AlignItems(ui.Center).
			Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
			ui.Spinner(c)
			ui.Text(c, "正在加载图片…").FontSize(12).TextColor(p.TextMuted).SingleLine()
		})
	case store.RemoteImageTooLarge:
		renderBBImageFallback(c, st, p, it.ImageURL, "图片超过 2 MB 限制")
	case store.RemoteImageBlocked:
		ui.Row(c).Gap(6).Padding(4, 8).Radius(6).AlignItems(ui.Center).
			Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
			ui.Icon(c, theme.IconImage).Size(13, 13).TextColor(p.TextMuted).Shrink(0)
			ui.Text(c, "已屏蔽不安全的图片链接").FontSize(12).TextColor(p.TextMuted).SingleLine()
		})
	default:
		renderBBImageFallback(c, st, p, it.ImageURL, "图片加载失败")
	}
}

func renderBBImageFallback(c *ui.Context, st *store.AppStore, p *theme.Palette, rawURL, label string) {
	safeURL, canOpen := store.ValidateBBCodeImageURL(rawURL)
	pill := ui.Row(c).Gap(6).Padding(4, 8).Radius(6).AlignItems(ui.Center).
		Background(p.Elevated).Border(1, p.BorderSubtle)
	if canOpen {
		pill.Cursor(ui.CursorPointer).Role(ui.RoleLink).Focusable().Tooltip(safeURL)
		if pill.Hovered() {
			pill.Background(p.Hover)
		}
	}
	pill.Children(func() {
		ui.Icon(c, theme.IconImage).Size(13, 13).TextColor(p.TextMuted).Shrink(0)
		ui.Text(c, label).FontSize(12).TextColor(p.TextMuted).SingleLine()
	})
	if canOpen && pill.Clicked() {
		openSafeBBCodeURL(st, safeURL)
	}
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
