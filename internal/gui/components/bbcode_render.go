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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !hasBBCodeOrURL(raw) {
		// TODO(mygo 1.0): .FontSize(fontSize) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(textColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(p.Accent.Alpha(0.6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Padding(6, 10), style.Gap(4), style.Radius(6), style.MinWidth(0), style.Width(style.Fill), style.Align(alignItem), style.Background(p.Elevated), style.BorderColor(p.Accent.Alpha(0.6)), style.BorderWidth(0, 0, 0, 3)).
			Children(body)
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
	para := ui.RichText(func() {}).Style(style.FontSize(baseSize), style.TextColor(baseColor)).Selectable()
	switch align {
	case bbAlignCenter:
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .TextAlign is an attribute now: put s.TextAlign(…) in the element's Style, given a signal or a function of the state
		para.TextAlign(style.Center).FillWidth()
	case bbAlignRight:
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .TextAlign is an attribute now: put s.TextAlign(…) in the element's Style, given a signal or a function of the state
		para.TextAlign(style.End).FillWidth()
	}
	para.Children(func() {
		for _, it := range items {
			if it.Text == "" {
				continue
			}
			el := ui.Text(it.Text)
			applyBBStyle(el, it.Style, baseSize, p)
			if it.Style.LinkURL != "" {
				safeURL, ok := store.ValidateBBCodeURL(it.Style.LinkURL)
				if !ok {
					continue
				}
				if !it.Style.HasColor {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					el.TextColor(p.Accent)
				}
				// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
				el.Cursor(style.CursorPointer).Focusable().Role(ui.RoleLink).Tooltip(safeURL)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if el.Hovered() {
					// TODO(mygo 1.0): .Underline is an attribute now: put s.Underline(true) in the element's Style, given a signal or a function of the state
					el.Underline()
				}
				el.OnClick(func() {
					openSafeBBCodeURL(st, safeURL)
				})
			}
		}
	})
}

func applyBBStyle(el ui.Element, s bbSpanStyle, baseSize float32, p *theme.Palette) {
	if s.Bold {
		// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
		el.Bold()
	}
	if s.Italic {
		// TODO(mygo 1.0): .Italic is an attribute now: put s.Italic(true) in the element's Style, given a signal or a function of the state
		el.Italic()
	}
	if s.Underline {
		// TODO(mygo 1.0): .Underline is an attribute now: put s.Underline(true) in the element's Style, given a signal or a function of the state
		el.Underline()
	}
	if s.Strike {
		// TODO(mygo 1.0): .Strikethrough is an attribute now: put s.Strikethrough(true) in the element's Style, given a signal or a function of the state
		el.Strikethrough()
	}
	if s.Code {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Font is an attribute now: put s.Font(…) in the element's Style, given a signal or a function of the state
		el.Font("monospace").Background(p.Elevated).Radius(4).Padding(0, 4)
	}
	if s.HasColor {
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		el.TextColor(s.Color)
	}
	if s.Size > 0 {
		// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
		el.FontSize(s.Size)
	} else if s.SizeDelta != 0 {
		sz := baseSize + s.SizeDelta
		if sz < minBBFontSize {
			sz = minBBFontSize
		} else if sz > maxBBFontSize {
			sz = maxBBFontSize
		}
		// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
		el.FontSize(sz)
	}
}

func renderBBImage(st *store.AppStore, p *theme.Palette, it bbInline, maxW, maxH float32, useModalCache bool) {
	if it.Blocked || it.ImageURL == "" {
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Gap(6), style.Padding(4, 8), style.Radius(6), style.Align(style.Center), style.Background(p.Elevated), style.BorderWidth(1), style.BorderColor(p.BorderSubtle)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconImage).Style(style.Width(13), style.Height(13), style.TextColor(p.TextMuted), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("已屏蔽不安全的图片链接").Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
		})
		return
	}
	if st == nil {
		renderBBImageFallback(st, p, it.ImageURL, "图片未加载")
		return
	}

	var res store.RemoteImageResult
	if useModalCache {
		res = st.HostMessageBBCodeImage(it.ImageURL)
	} else {
		res = st.BBCodeImage(it.ImageURL)
	}
	renderBBImageResult(st, p, it, res, maxW, maxH)
}

func renderBBImageResult(st *store.AppStore, p *theme.Palette, it bbInline, res store.RemoteImageResult, maxW, maxH float32) {
	switch res.Status {
	case store.RemoteImageReady:
		if res.Bitmap == nil {
			renderBBImageFallback(st, p, it.ImageURL, "图片加载失败")
			return
		}
		natW, natH := ui.ImageSize(res.Bitmap)
		dw, dh := fitFloatBounds(float32(natW), float32(natH), maxW, maxH)
		// TODO(mygo 1.0): .Size(dw) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		img := ui.Image(res.Bitmap).Style(style.Width(dw), style.Height(dh), style.Radius(6)).Label("图片")
		if it.Style.LinkURL != "" {
			if safeURL, ok := store.ValidateBBCodeURL(it.Style.LinkURL); ok {
				// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
				img.Cursor(style.CursorPointer).Role(ui.RoleLink).Focusable().Tooltip(safeURL)
				img.OnClick(func() {
					openSafeBBCodeURL(st, safeURL)
				})
			}
		}
	case store.RemoteImageLoading:
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Gap(6), style.Padding(6, 10), style.Radius(6), style.Align(style.Center), style.Background(p.Elevated), style.BorderWidth(1), style.BorderColor(p.BorderSubtle)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("正在加载图片…").Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
		})
	case store.RemoteImageTooLarge:
		renderBBImageFallback(st, p, it.ImageURL, "图片超过 2 MB 限制")
	case store.RemoteImageBlocked:
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Gap(6), style.Padding(4, 8), style.Radius(6), style.Align(style.Center), style.Background(p.Elevated), style.BorderWidth(1), style.BorderColor(p.BorderSubtle)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(theme.IconImage).Style(style.Width(13), style.Height(13), style.TextColor(p.TextMuted), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("已屏蔽不安全的图片链接").Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
		})
	default:
		renderBBImageFallback(st, p, it.ImageURL, "图片加载失败")
	}
}

func renderBBImageFallback(st *store.AppStore, p *theme.Palette, rawURL, label string) {
	safeURL, canOpen := store.ValidateBBCodeImageURL(rawURL)
	// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	pill := ui.Row().Style(style.Gap(6), style.Padding(4, 8), style.Radius(6), style.Align(style.Center), style.Background(p.Elevated), style.BorderWidth(1), style.BorderColor(p.BorderSubtle))
	if canOpen {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		pill.Cursor(style.CursorPointer).Role(ui.RoleLink).Focusable().Tooltip(safeURL)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if pill.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			pill.Background(p.Hover)
		}
	}
	pill.Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(theme.IconImage).Style(style.Width(13), style.Height(13), style.TextColor(p.TextMuted), style.NoShrink(true))
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(12), style.TextColor(p.TextMuted), style.SingleLine(true))
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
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
