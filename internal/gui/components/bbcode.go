package components

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	mygostyle "github.com/egoist/mygo/style"

	"ts3client/internal/gui/store"
)

const (
	maxBBInputBytes   = 64 * 1024
	maxBBNestingDepth = 16
	maxBBNodes        = 1024
	maxBBImages       = 8
	maxBBTagLen       = 2048
	maxBBCacheEntries = 256
	maxBBCacheTextLen = 8 * 1024

	minBBFontSize float32 = 10
	maxBBFontSize float32 = 26
)

type bbAlign int

const (
	bbAlignLeft bbAlign = iota
	bbAlignCenter
	bbAlignRight
)

type bbSpanStyle struct {
	Bold      bool
	Italic    bool
	Underline bool
	Strike    bool
	Code      bool
	HasColor  bool
	Color     mygostyle.Color
	Size      float32 // 0 = inherit; otherwise clamped [minBBFontSize, maxBBFontSize]
	SizeDelta float32 // relative adjustment from [size=+N] / [size=-N]
	LinkURL   string  // non-empty only after store.ValidateBBCodeURL succeeds
}

type bbNodeKind int

const (
	bbNodeText bbNodeKind = iota
	bbNodeImage
	bbNodeDivider
)

type bbInline struct {
	Kind     bbNodeKind
	Text     string
	Style    bbSpanStyle
	ImageURL string
	Blocked  bool
}

type bbBlock struct {
	Align bbAlign
	Quote bool
	Items []bbInline
}

type bbFrame struct {
	tag       string
	hasArg    bool
	arg       string
	prevStyle bbSpanStyle
	prevAlign bbAlign
	prevQuote bool
	isBlock   bool
}

var (
	bbParseCacheMu sync.Mutex
	bbParseCache   = make(map[string][]bbBlock)
)

func hasBBCodeOrURL(raw string) bool {
	return strings.ContainsRune(raw, '[') || strings.Contains(raw, "://")
}

func cachedParseBBCode(raw string) []bbBlock {
	if len(raw) <= maxBBCacheTextLen {
		bbParseCacheMu.Lock()
		if cached, ok := bbParseCache[raw]; ok {
			bbParseCacheMu.Unlock()
			return cached
		}
		bbParseCacheMu.Unlock()
	}

	blocks := parseBBCode(raw)
	if len(raw) <= maxBBCacheTextLen {
		bbParseCacheMu.Lock()
		if len(bbParseCache) >= maxBBCacheEntries {
			clear(bbParseCache)
		}
		bbParseCache[raw] = blocks
		bbParseCacheMu.Unlock()
	}
	return blocks
}

func parseBBCode(raw string) []bbBlock {
	if raw == "" {
		return nil
	}
	if len(raw) > maxBBInputBytes {
		return []bbBlock{{Items: []bbInline{{Kind: bbNodeText, Text: raw[:maxBBInputBytes]}}}}
	}
	s := normalizeNewlines(raw)
	if !hasBBCodeOrURL(s) {
		return []bbBlock{{Items: []bbInline{{Kind: bbNodeText, Text: s}}}}
	}

	p := &bbParser{
		input: s,
		align: bbAlignLeft,
	}
	p.run()
	return p.finish()
}

func normalizeNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

type bbParser struct {
	input     string
	stack     []bbFrame
	style     bbSpanStyle
	align     bbAlign
	quote     bool
	blocks    []bbBlock
	cur       bbBlock
	hasCur    bool
	nodeCount int
	imgCount  int
	trimNL    bool
	noClose   [4]bool // img, code, noparse, url (tracks tags confirmed unclosed to stay linear-time)
}

func (p *bbParser) ensureCur() {
	if !p.hasCur {
		p.cur = bbBlock{Align: p.align, Quote: p.quote}
		p.hasCur = true
	}
}

func (p *bbParser) flushBlock() {
	if !p.hasCur {
		return
	}
	if len(p.cur.Items) > 0 {
		p.blocks = append(p.blocks, p.cur)
	}
	p.cur = bbBlock{}
	p.hasCur = false
}

func (p *bbParser) emitText(text string, style bbSpanStyle) {
	if text == "" || p.nodeCount >= maxBBNodes {
		return
	}
	if p.trimNL {
		text = strings.TrimPrefix(text, "\n")
		p.trimNL = false
		if text == "" {
			return
		}
	}
	if style.LinkURL == "" && !style.Code {
		p.emitTextWithAutoLinks(text, style)
		return
	}
	p.appendTextNode(text, style)
}

func (p *bbParser) appendTextNode(text string, style bbSpanStyle) {
	if text == "" || p.nodeCount >= maxBBNodes {
		return
	}
	p.ensureCur()
	// Merge adjacent text spans with identical styles to keep UI node counts small.
	if n := len(p.cur.Items); n > 0 && p.cur.Items[n-1].Kind == bbNodeText && p.cur.Items[n-1].Style == style {
		p.cur.Items[n-1].Text += text
		return
	}
	p.cur.Items = append(p.cur.Items, bbInline{
		Kind:  bbNodeText,
		Text:  text,
		Style: style,
	})
	p.nodeCount++
}

func (p *bbParser) emitTextWithAutoLinks(text string, style bbSpanStyle) {
	pos := 0
	for pos < len(text) {
		idx := findNextBareURL(text[pos:])
		if idx < 0 {
			p.appendTextNode(text[pos:], style)
			return
		}
		start := pos + idx
		if start > pos {
			p.appendTextNode(text[pos:start], style)
		}
		rawURL, end := scanBareURL(text, start)
		if safeURL, ok := store.ValidateBBCodeURL(rawURL); ok {
			linkStyle := style
			linkStyle.LinkURL = safeURL
			p.appendTextNode(rawURL, linkStyle)
		} else {
			p.appendTextNode(text[start:end], style)
		}
		pos = end
	}
}

func findNextBareURL(s string) int {
	httpIdx := indexFoldASCII(s, "http://")
	httpsIdx := indexFoldASCII(s, "https://")
	switch {
	case httpIdx < 0:
		return httpsIdx
	case httpsIdx < 0:
		return httpIdx
	case httpIdx < httpsIdx:
		return httpIdx
	default:
		return httpsIdx
	}
}

func scanBareURL(s string, start int) (string, int) {
	end := start
	for end < len(s) {
		b := s[end]
		if b <= 0x20 || b == 0x7f || b == '<' || b == '>' || b == '"' || b == '\'' || b == '[' || b == ']' {
			break
		}
		end++
	}
	// Strip trailing sentence punctuation unless parentheses are balanced inside the URL.
	for end > start {
		r, sz := utf8.DecodeLastRuneInString(s[start:end])
		switch r {
		case '.', ',', ';', ':', '!', '?', '。', '，', '；', '：', '！', '？':
			end -= sz
		case ')':
			cand := s[start:end]
			if strings.Count(cand, "(") < strings.Count(cand, ")") {
				end -= sz
			} else {
				return cand, end
			}
		default:
			return s[start:end], end
		}
	}
	return s[start:end], end
}

func (p *bbParser) emitImage(rawTarget string) {
	if p.nodeCount >= maxBBNodes || p.imgCount >= maxBBImages {
		return
	}
	p.trimNL = false
	p.ensureCur()
	safeURL, ok := store.ValidateBBCodeImageURL(rawTarget)
	node := bbInline{
		Kind:    bbNodeImage,
		Style:   p.style,
		Blocked: !ok,
	}
	if ok {
		node.ImageURL = safeURL
	}
	p.cur.Items = append(p.cur.Items, node)
	p.nodeCount++
	p.imgCount++
}

func (p *bbParser) emitDivider() {
	if p.nodeCount >= maxBBNodes {
		return
	}
	p.flushBlock()
	p.blocks = append(p.blocks, bbBlock{
		Items: []bbInline{{Kind: bbNodeDivider}},
	})
	p.nodeCount++
	p.trimNL = true
}

func (p *bbParser) run() {
	s := p.input
	n := len(s)
	pos := 0
	for pos < n && p.nodeCount < maxBBNodes {
		openIdx := strings.IndexByte(s[pos:], '[')
		if openIdx < 0 {
			p.emitText(s[pos:], p.style)
			break
		}
		tagStart := pos + openIdx
		if tagStart > pos {
			p.emitText(s[pos:tagStart], p.style)
		}

		tok, tagEnd, ok := parseTagToken(s, tagStart)
		if !ok {
			p.emitText("[", p.style)
			pos = tagStart + 1
			continue
		}

		if tok.closing {
			if p.handleClosingTag(tok.name) {
				pos = tagEnd
				continue
			}
			p.emitText(s[tagStart:tagEnd], p.style)
			pos = tagEnd
			continue
		}

		nextPos, handled := p.handleOpeningTag(tok, s, tagEnd)
		if handled {
			pos = nextPos
			continue
		}
		p.emitText(s[tagStart:tagEnd], p.style)
		pos = tagEnd
	}
}

func (p *bbParser) finish() []bbBlock {
	p.flushBlock()
	// Trim trailing whitespace-only text inside final block? Preserve literal spaces/newlines carefully.
	if len(p.blocks) == 0 && p.input != "" {
		return []bbBlock{{Items: []bbInline{{Kind: bbNodeText, Text: p.input}}}}
	}
	return p.blocks
}

type bbToken struct {
	closing bool
	name    string
	hasArg  bool
	arg     string
}

func parseTagToken(s string, start int) (bbToken, int, bool) {
	if start >= len(s) || s[start] != '[' {
		return bbToken{}, start, false
	}
	limit := min(len(s), start+maxBBTagLen)
	closeIdx := -1
	for i := start + 1; i < limit; i++ {
		ch := s[i]
		if ch == '\n' || ch == '[' {
			return bbToken{}, start, false
		}
		if ch == ']' {
			closeIdx = i
			break
		}
	}
	if closeIdx <= start+1 {
		return bbToken{}, start, false
	}
	inner := s[start+1 : closeIdx]
	closing := false
	if strings.HasPrefix(inner, "/") {
		closing = true
		inner = inner[1:]
	}
	if inner == "" {
		return bbToken{}, start, false
	}

	name := inner
	hasArg := false
	arg := ""
	if !closing {
		if eq := strings.IndexByte(inner, '='); eq >= 0 {
			name = inner[:eq]
			arg = inner[eq+1:]
			hasArg = true
		}
	}
	name = strings.ToLower(name)
	for i := 0; i < len(name); i++ {
		if name[i] < 'a' || name[i] > 'z' {
			return bbToken{}, start, false
		}
	}
	if !isKnownBBTag(name) {
		return bbToken{}, start, false
	}
	return bbToken{closing: closing, name: name, hasArg: hasArg, arg: arg}, closeIdx + 1, true
}

func isKnownBBTag(name string) bool {
	switch name {
	case "b", "i", "u", "s", "color", "size", "url", "img", "code", "noparse", "quote", "center", "left", "right", "hr":
		return true
	default:
		return false
	}
}

func (p *bbParser) handleOpeningTag(tok bbToken, s string, afterTag int) (int, bool) {
	switch tok.name {
	case "hr":
		if tok.hasArg {
			return afterTag, false
		}
		p.emitDivider()
		return afterTag, true

	case "img":
		if tok.hasArg {
			return afterTag, false
		}
		endIdx, nextPos, found := p.findClosingTagCached(s, afterTag, "img", 0)
		if !found {
			return afterTag, false
		}
		p.emitImage(s[afterTag:endIdx])
		return nextPos, true

	case "code":
		if tok.hasArg {
			return afterTag, false
		}
		endIdx, nextPos, found := p.findClosingTagCached(s, afterTag, "code", 1)
		if !found {
			return afterTag, false
		}
		codeStyle := p.style
		codeStyle.Code = true
		p.emitText(s[afterTag:endIdx], codeStyle)
		return nextPos, true

	case "noparse":
		if tok.hasArg {
			return afterTag, false
		}
		endIdx, nextPos, found := p.findClosingTagCached(s, afterTag, "noparse", 2)
		if !found {
			return afterTag, false
		}
		p.appendTextNode(s[afterTag:endIdx], p.style)
		return nextPos, true

	case "url":
		if !tok.hasArg {
			endIdx, nextPos, found := p.findClosingTagCached(s, afterTag, "url", 3)
			if !found {
				return afterTag, false
			}
			inner := strings.TrimSpace(s[afterTag:endIdx])
			if inner == "" {
				return nextPos, true
			}
			if safeURL, ok := store.ValidateBBCodeURL(inner); ok {
				linkStyle := p.style
				linkStyle.LinkURL = safeURL
				p.appendTextNode(inner, linkStyle)
			} else {
				// Unsafe URL scheme or local path: render inert plain text only.
				p.appendTextNode(inner, p.style)
			}
			return nextPos, true
		}
		if len(p.stack) >= maxBBNestingDepth {
			return afterTag, false
		}
		safeURL, ok := store.ValidateBBCodeURL(tok.arg)
		frame := bbFrame{tag: "url", hasArg: true, arg: tok.arg, prevStyle: p.style, prevAlign: p.align, prevQuote: p.quote}
		p.stack = append(p.stack, frame)
		if ok {
			p.style.LinkURL = safeURL
		} else {
			// Clear any outer valid link so unsafe inner [url=...] never inherits clickability.
			p.style.LinkURL = ""
		}
		// If [url=https://...]...[/url] is immediately empty, emit the safe URL as its visible label.
		if ok {
			if endIdx, _, found := p.findClosingTagCached(s, afterTag, "url", 3); found && endIdx == afterTag {
				linkStyle := p.style
				linkStyle.LinkURL = safeURL
				p.appendTextNode(safeURL, linkStyle)
			}
		}
		return afterTag, true

	case "b", "i", "u", "s":
		if tok.hasArg || len(p.stack) >= maxBBNestingDepth {
			return afterTag, false
		}
		p.pushStyleFrame(tok)
		p.applyFrameEffect(tok.name, tok.arg)
		return afterTag, true

	case "color":
		if !tok.hasArg || len(p.stack) >= maxBBNestingDepth {
			return afterTag, false
		}
		p.pushStyleFrame(tok)
		p.applyFrameEffect(tok.name, tok.arg)
		return afterTag, true

	case "size":
		if !tok.hasArg || len(p.stack) >= maxBBNestingDepth {
			return afterTag, false
		}
		p.pushStyleFrame(tok)
		p.applyFrameEffect(tok.name, tok.arg)
		return afterTag, true

	case "quote", "center", "left", "right":
		if tok.hasArg || len(p.stack) >= maxBBNestingDepth {
			return afterTag, false
		}
		p.flushBlock()
		frame := bbFrame{
			tag:       tok.name,
			prevStyle: p.style,
			prevAlign: p.align,
			prevQuote: p.quote,
			isBlock:   true,
		}
		p.stack = append(p.stack, frame)
		p.applyFrameEffect(tok.name, "")
		p.trimNL = true
		return afterTag, true
	}
	return afterTag, false
}

func (p *bbParser) pushStyleFrame(tok bbToken) {
	p.stack = append(p.stack, bbFrame{
		tag:       tok.name,
		hasArg:    tok.hasArg,
		arg:       tok.arg,
		prevStyle: p.style,
		prevAlign: p.align,
		prevQuote: p.quote,
	})
}

func (p *bbParser) applyFrameEffect(tag, arg string) {
	switch tag {
	case "b":
		p.style.Bold = true
	case "i":
		p.style.Italic = true
	case "u":
		p.style.Underline = true
	case "s":
		p.style.Strike = true
	case "color":
		if col, ok := parseBBColor(arg); ok {
			p.style.HasColor = true
			p.style.Color = col
		}
	case "size":
		if abs, delta, ok := parseBBSize(arg); ok {
			if abs > 0 {
				p.style.Size = abs
				p.style.SizeDelta = 0
			} else {
				p.style.SizeDelta += delta
			}
		}
	case "url":
		if safeURL, ok := store.ValidateBBCodeURL(arg); ok {
			p.style.LinkURL = safeURL
		} else {
			p.style.LinkURL = ""
		}
	case "quote":
		p.quote = true
	case "center":
		p.align = bbAlignCenter
	case "left":
		p.align = bbAlignLeft
	case "right":
		p.align = bbAlignRight
	}
}

func (p *bbParser) handleClosingTag(name string) bool {
	matchIdx := -1
	for i := len(p.stack) - 1; i >= 0; i-- {
		if p.stack[i].tag == name {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		return false
	}
	matched := p.stack[matchIdx]
	if matched.isBlock {
		p.flushBlock()
		p.trimNL = true
	}

	// Preserve interleaved inner inline tags (e.g. [b]hi [i]there[/b]![/i]).
	var reopen []bbFrame
	if !matched.isBlock && matchIdx < len(p.stack)-1 {
		for _, f := range p.stack[matchIdx+1:] {
			if !f.isBlock {
				reopen = append(reopen, f)
			}
		}
	}
	p.style = matched.prevStyle
	p.align = matched.prevAlign
	p.quote = matched.prevQuote
	p.stack = p.stack[:matchIdx]
	for _, f := range reopen {
		f.prevStyle = p.style
		f.prevAlign = p.align
		f.prevQuote = p.quote
		p.stack = append(p.stack, f)
		p.applyFrameEffect(f.tag, f.arg)
	}
	return true
}

func (p *bbParser) findClosingTagCached(s string, from int, name string, slot int) (contentEnd, nextPos int, found bool) {
	if p.noClose[slot] {
		return 0, 0, false
	}
	end, next, ok := findClosingTag(s, from, name)
	if !ok {
		p.noClose[slot] = true
		return 0, 0, false
	}
	return end, next, true
}

func findClosingTag(s string, from int, name string) (contentEnd, nextPos int, found bool) {
	needle := "[/" + name + "]"
	idx := indexFoldASCII(s[from:], needle)
	if idx < 0 {
		return 0, 0, false
	}
	end := from + idx
	return end, end + len(needle), true
}

func indexFoldASCII(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 || len(s) < n {
		return -1
	}
	for i := 0; i <= len(s)-n; i++ {
		if strings.EqualFold(s[i:i+n], lowerNeedle) {
			return i
		}
	}
	return -1
}

func stripMatchingQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func parseBBColor(raw string) (mygostyle.Color, bool) {
	v := strings.ToLower(stripMatchingQuotes(raw))
	if v == "" {
		return mygostyle.Color{}, false
	}
	if strings.HasPrefix(v, "#") {
		hex := v[1:]
		switch len(hex) {
		case 3:
			r, ok1 := parseHexNibble(hex[0])
			g, ok2 := parseHexNibble(hex[1])
			b, ok3 := parseHexNibble(hex[2])
			if !ok1 || !ok2 || !ok3 {
				return mygostyle.Color{}, false
			}
			return mygostyle.RGB(r*17, g*17, b*17), true
		case 6:
			val, err := strconv.ParseUint(hex, 16, 32)
			if err != nil {
				return mygostyle.Color{}, false
			}
			return mygostyle.RGB(uint8(val>>16), uint8(val>>8), uint8(val)), true
		default:
			return mygostyle.Color{}, false
		}
	}
	col, ok := namedBBColors[v]
	return col, ok
}

func parseHexNibble(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	default:
		return 0, false
	}
}

func parseBBSize(raw string) (abs, delta float32, ok bool) {
	v := stripMatchingQuotes(raw)
	if v == "" {
		return 0, 0, false
	}
	if strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") {
		f, err := strconv.ParseFloat(v, 32)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, 0, false
		}
		if f > 12 {
			f = 12
		} else if f < -6 {
			f = -6
		}
		return 0, float32(f), true
	}
	f, err := strconv.ParseFloat(v, 32)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0, 0, false
	}
	size := float32(f)
	if size < minBBFontSize {
		size = minBBFontSize
	} else if size > maxBBFontSize {
		size = maxBBFontSize
	}
	return size, 0, true
}

var namedBBColors = map[string]mygostyle.Color{
	"aqua":       mygostyle.RGB(0, 255, 255),
	"black":      mygostyle.RGB(0, 0, 0),
	"blue":       mygostyle.RGB(0, 0, 255),
	"brown":      mygostyle.RGB(165, 42, 42),
	"coral":      mygostyle.RGB(255, 127, 80),
	"crimson":    mygostyle.RGB(220, 20, 60),
	"cyan":       mygostyle.RGB(0, 255, 255),
	"darkblue":   mygostyle.RGB(0, 0, 139),
	"darkgray":   mygostyle.RGB(169, 169, 169),
	"darkgreen":  mygostyle.RGB(0, 100, 0),
	"darkgrey":   mygostyle.RGB(169, 169, 169),
	"darkred":    mygostyle.RGB(139, 0, 0),
	"fuchsia":    mygostyle.RGB(255, 0, 255),
	"gold":       mygostyle.RGB(255, 215, 0),
	"gray":       mygostyle.RGB(128, 128, 128),
	"green":      mygostyle.RGB(0, 128, 0),
	"grey":       mygostyle.RGB(128, 128, 128),
	"indigo":     mygostyle.RGB(75, 0, 130),
	"lightblue":  mygostyle.RGB(173, 216, 230),
	"lightgray":  mygostyle.RGB(211, 211, 211),
	"lightgreen": mygostyle.RGB(144, 238, 144),
	"lightgrey":  mygostyle.RGB(211, 211, 211),
	"lime":       mygostyle.RGB(0, 255, 0),
	"magenta":    mygostyle.RGB(255, 0, 255),
	"maroon":     mygostyle.RGB(128, 0, 0),
	"navy":       mygostyle.RGB(0, 0, 128),
	"olive":      mygostyle.RGB(128, 128, 0),
	"orange":     mygostyle.RGB(255, 165, 0),
	"orangered":  mygostyle.RGB(255, 69, 0),
	"pink":       mygostyle.RGB(255, 192, 203),
	"purple":     mygostyle.RGB(128, 0, 128),
	"red":        mygostyle.RGB(255, 0, 0),
	"salmon":     mygostyle.RGB(250, 128, 114),
	"silver":     mygostyle.RGB(192, 192, 192),
	"skyblue":    mygostyle.RGB(135, 206, 235),
	"steelblue":  mygostyle.RGB(70, 130, 180),
	"teal":       mygostyle.RGB(0, 128, 128),
	"violet":     mygostyle.RGB(238, 130, 238),
	"white":      mygostyle.RGB(255, 255, 255),
	"yellow":     mygostyle.RGB(255, 255, 0),
}
