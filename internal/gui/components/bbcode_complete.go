package components

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
)

type bbCompleteMode uint8

const (
	bbCompleteNone bbCompleteMode = iota
	bbCompleteOpen
	bbCompleteAttr
	bbCompleteClose
)

type bbTagSpec struct {
	name        string
	display     string
	description string
	snippet     string
	caretOffset int // rune offset from start of snippet
	rank        int
	selfClosing bool
	hasArg      bool
}

type bbColorSpec struct {
	name  string
	color style.Color
}

type bbSizeSpec struct {
	value       string
	description string
}

type bbCompletionItem struct {
	display     string
	description string
	hasColor    bool
	color       style.Color
	// insert details relative to the computed replacement span
	replaceStart int // rune offset in text
	replaceEnd   int // rune offset in text
	snippet      string
	caretOffset  int // rune offset from replaceStart
}

type bbCompletionContext struct {
	mode       bbCompleteMode
	start      int // rune offset of '['
	caret      int // rune offset of caret
	query      string
	tagName    string
	triggerKey string
	items      []bbCompletionItem
}

// bbTagCatalog mirrors the exact 15 tags supported by isKnownBBTag in bbcode.go.
// url offers two templates (with parameter and plain URL). quote intentionally has
// no parameter template because FEAT-014 rejects [quote=...].
var bbTagCatalog = []bbTagSpec{
	{name: "b", display: "[b]", description: "粗体", snippet: "[b][/b]", caretOffset: 3, rank: 1},
	{name: "i", display: "[i]", description: "斜体", snippet: "[i][/i]", caretOffset: 3, rank: 2},
	{name: "u", display: "[u]", description: "下划线", snippet: "[u][/u]", caretOffset: 3, rank: 3},
	{name: "s", display: "[s]", description: "删除线", snippet: "[s][/s]", caretOffset: 3, rank: 4},
	{name: "color", display: "[color=…]", description: "文字颜色", snippet: "[color=][/color]", caretOffset: 7, rank: 5, hasArg: true},
	{name: "url", display: "[url=…]", description: "带标题链接", snippet: "[url=][/url]", caretOffset: 5, rank: 6, hasArg: true},
	{name: "url", display: "[url]", description: "链接地址", snippet: "[url][/url]", caretOffset: 5, rank: 7},
	{name: "img", display: "[img]", description: "远程图片", snippet: "[img][/img]", caretOffset: 5, rank: 8},
	{name: "size", display: "[size=…]", description: "文字大小", snippet: "[size=][/size]", caretOffset: 6, rank: 9, hasArg: true},
	{name: "code", display: "[code]", description: "等宽代码", snippet: "[code][/code]", caretOffset: 6, rank: 10},
	{name: "quote", display: "[quote]", description: "引用内容", snippet: "[quote][/quote]", caretOffset: 7, rank: 11},
	{name: "center", display: "[center]", description: "居中对齐", snippet: "[center][/center]", caretOffset: 8, rank: 12},
	{name: "left", display: "[left]", description: "左对齐", snippet: "[left][/left]", caretOffset: 6, rank: 13},
	{name: "right", display: "[right]", description: "右对齐", snippet: "[right][/right]", caretOffset: 7, rank: 14},
	{name: "noparse", display: "[noparse]", description: "原样显示", snippet: "[noparse][/noparse]", caretOffset: 9, rank: 15},
	{name: "hr", display: "[hr]", description: "分隔线", snippet: "[hr]", caretOffset: 4, rank: 16, selfClosing: true},
}

// bbPairedTagOrder lists the 14 paired tags in display priority order for closing completions.
var bbPairedTagOrder = []struct {
	name        string
	description string
}{
	{name: "b", description: "结束粗体"},
	{name: "i", description: "结束斜体"},
	{name: "u", description: "结束下划线"},
	{name: "s", description: "结束删除线"},
	{name: "color", description: "结束文字颜色"},
	{name: "url", description: "结束链接"},
	{name: "img", description: "结束远程图片"},
	{name: "size", description: "结束文字大小"},
	{name: "code", description: "结束等宽代码"},
	{name: "quote", description: "结束引用内容"},
	{name: "center", description: "结束居中对齐"},
	{name: "left", description: "结束左对齐"},
	{name: "right", description: "结束右对齐"},
	{name: "noparse", description: "结束原样显示"},
}

// orderedBBColors keeps a deterministic, common-first ordering of the 40 named
// colors defined in namedBBColors (avoids map iteration in UI code).
var orderedBBColors = []bbColorSpec{
	{name: "red", color: style.RGB(255, 0, 0)},
	{name: "orange", color: style.RGB(255, 165, 0)},
	{name: "yellow", color: style.RGB(255, 255, 0)},
	{name: "green", color: style.RGB(0, 128, 0)},
	{name: "blue", color: style.RGB(0, 0, 255)},
	{name: "purple", color: style.RGB(128, 0, 128)},
	{name: "pink", color: style.RGB(255, 192, 203)},
	{name: "cyan", color: style.RGB(0, 255, 255)},
	{name: "gold", color: style.RGB(255, 215, 0)},
	{name: "white", color: style.RGB(255, 255, 255)},
	{name: "gray", color: style.RGB(128, 128, 128)},
	{name: "black", color: style.RGB(0, 0, 0)},
	{name: "aqua", color: style.RGB(0, 255, 255)},
	{name: "brown", color: style.RGB(165, 42, 42)},
	{name: "coral", color: style.RGB(255, 127, 80)},
	{name: "crimson", color: style.RGB(220, 20, 60)},
	{name: "darkblue", color: style.RGB(0, 0, 139)},
	{name: "darkgray", color: style.RGB(169, 169, 169)},
	{name: "darkgreen", color: style.RGB(0, 100, 0)},
	{name: "darkgrey", color: style.RGB(169, 169, 169)},
	{name: "darkred", color: style.RGB(139, 0, 0)},
	{name: "fuchsia", color: style.RGB(255, 0, 255)},
	{name: "grey", color: style.RGB(128, 128, 128)},
	{name: "indigo", color: style.RGB(75, 0, 130)},
	{name: "lightblue", color: style.RGB(173, 216, 230)},
	{name: "lightgray", color: style.RGB(211, 211, 211)},
	{name: "lightgreen", color: style.RGB(144, 238, 144)},
	{name: "lightgrey", color: style.RGB(211, 211, 211)},
	{name: "lime", color: style.RGB(0, 255, 0)},
	{name: "magenta", color: style.RGB(255, 0, 255)},
	{name: "maroon", color: style.RGB(128, 0, 0)},
	{name: "navy", color: style.RGB(0, 0, 128)},
	{name: "olive", color: style.RGB(128, 128, 0)},
	{name: "orangered", color: style.RGB(255, 69, 0)},
	{name: "salmon", color: style.RGB(250, 128, 114)},
	{name: "silver", color: style.RGB(192, 192, 192)},
	{name: "skyblue", color: style.RGB(135, 206, 235)},
	{name: "steelblue", color: style.RGB(70, 130, 180)},
	{name: "teal", color: style.RGB(0, 128, 128)},
	{name: "violet", color: style.RGB(238, 130, 238)},
}

// orderedBBSizes stays within [minBBFontSize, maxBBFontSize] (10..26) and relative deltas.
var orderedBBSizes = []bbSizeSpec{
	{value: "12", description: "小号文字"},
	{value: "14", description: "常规偏小"},
	{value: "16", description: "放大显示"},
	{value: "18", description: "醒目标题"},
	{value: "20", description: "大号标题"},
	{value: "24", description: "超大文字"},
	{value: "26", description: "最大字号"},
	{value: "10", description: "最小字号"},
	{value: "+2", description: "相对放大 2 号"},
	{value: "+4", description: "相对放大 4 号"},
	{value: "-2", description: "相对缩小 2 号"},
}

func bbTagDescription(name string) string {
	for _, entry := range bbPairedTagOrder {
		if entry.name == name {
			return entry.description
		}
	}
	return "结束标签"
}

func isASCIILetters(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

func isBBSizeQuery(s string) bool {
	if s == "" {
		return true
	}
	start := 0
	if s[0] == '+' || s[0] == '-' {
		start = 1
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// scanUnclosedBBTags scans runes before limit and returns the LIFO stack of unclosed
// paired tags plus the active literal tag ("code" or "noparse") if any.
func scanUnclosedBBTags(runes []rune, limit int) (stack []string, literalTag string) {
	if limit > len(runes) {
		limit = len(runes)
	}
	start := 0
	if limit > maxBBInputBytes {
		start = limit - maxBBInputBytes
	}
	i := start
	for i < limit {
		if runes[i] != '[' {
			i++
			continue
		}
		tokEnd := -1
		maxEnd := min(limit, i+maxBBTagLen+2)
		for j := i + 1; j < maxEnd; j++ {
			if runes[j] == '[' || runes[j] == '\n' || runes[j] == '\r' {
				break
			}
			if runes[j] == ']' {
				tokEnd = j
				break
			}
		}
		if tokEnd < 0 {
			i++
			continue
		}
		inner := string(runes[i+1 : tokEnd])
		i = tokEnd + 1
		if inner == "" {
			continue
		}
		closing := false
		if inner[0] == '/' {
			closing = true
			inner = inner[1:]
		}
		hasArg := false
		name := inner
		if eq := strings.IndexByte(inner, '='); eq >= 0 {
			hasArg = true
			name = inner[:eq]
		}
		name = strings.ToLower(name)
		if name == "" || !isASCIILetters(name) || !isKnownBBTag(name) {
			continue
		}
		if literalTag != "" {
			if closing && !hasArg && name == literalTag {
				popBBTag(&stack, name)
				literalTag = ""
			}
			continue
		}
		if closing {
			if !hasArg {
				popBBTag(&stack, name)
			}
			continue
		}
		switch name {
		case "hr":
			// self-closing
		case "code", "noparse":
			if !hasArg {
				stack = append(stack, name)
				literalTag = name
			}
		case "color", "size":
			if hasArg {
				stack = append(stack, name)
			}
		case "url":
			stack = append(stack, name)
		default:
			if !hasArg {
				stack = append(stack, name)
			}
		}
	}
	return stack, literalTag
}

func popBBTag(stack *[]string, name string) {
	s := *stack
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == name {
			*stack = s[:i]
			return
		}
	}
}

func detectBBCompletion(text string, caret int) (bbCompletionContext, bool) {
	runes := []rune(text)
	if caret < 0 {
		caret = 0
	}
	if caret > len(runes) {
		caret = len(runes)
	}
	if caret == 0 {
		return bbCompletionContext{}, false
	}

	// Scan left from caret for the nearest '[' or '/' without crossing ']', whitespace, or newlines.
	openIdx := -1
	triggerChar := rune(0)
	minIdx := max(0, caret-maxBBTagLen-1)
	for i := caret - 1; i >= minIdx; i-- {
		r := runes[i]
		if r == '[' {
			openIdx = i
			triggerChar = '['
			break
		}
		if r == '/' {
			// Treat "[/" as a closing-tag trigger anchored at '['.
			if i > 0 && runes[i-1] == '[' {
				openIdx = i - 1
				triggerChar = '['
			} else {
				openIdx = i
				triggerChar = '/'
			}
			break
		}
		if r == ']' || r == '\n' || r == '\r' || unicode.IsSpace(r) {
			return bbCompletionContext{}, false
		}
	}
	if openIdx < 0 {
		return bbCompletionContext{}, false
	}
	// Require start of text or whitespace before '[' or '/' so characters already
	// embedded inside words, URLs, or paths never pop up BBCode suggestions.
	if openIdx > 0 && !unicode.IsSpace(runes[openIdx-1]) {
		return bbCompletionContext{}, false
	}

	inside := string(runes[openIdx+1 : caret])
	tail := string(runes[caret:])
	stack, literalTag := scanUnclosedBBTags(runes, openIdx)
	trig := string(triggerChar)

	if triggerChar == '[' && strings.HasPrefix(inside, "/") {
		query := strings.ToLower(inside[1:])
		if !isASCIILetters(query) {
			return bbCompletionContext{}, false
		}
		items := buildCloseCompletions(openIdx, caret, query, tail, stack, literalTag)
		if len(items) == 0 {
			return bbCompletionContext{}, false
		}
		return bbCompletionContext{
			mode:       bbCompleteClose,
			start:      openIdx,
			caret:      caret,
			query:      query,
			triggerKey: "close:" + trig + ":" + itoaSimple(openIdx) + ":" + query,
			items:      items,
		}, true
	}

	if eq := strings.IndexByte(inside, '='); eq >= 0 {
		if literalTag != "" {
			return bbCompletionContext{}, false
		}
		tagName := strings.ToLower(inside[:eq])
		if tagName != "color" && tagName != "size" {
			return bbCompletionContext{}, false
		}
		attrStart := openIdx + 1 + len([]rune(inside[:eq])) + 1
		attrQuery := strings.ToLower(inside[eq+1:])
		items := buildAttrCompletions(triggerChar, openIdx, attrStart, caret, tagName, attrQuery, tail)
		if len(items) == 0 {
			return bbCompletionContext{}, false
		}
		return bbCompletionContext{
			mode:       bbCompleteAttr,
			start:      openIdx,
			caret:      caret,
			query:      attrQuery,
			tagName:    tagName,
			triggerKey: "attr:" + trig + ":" + itoaSimple(openIdx) + ":" + tagName + ":" + attrQuery,
			items:      items,
		}, true
	}

	if literalTag != "" {
		return bbCompletionContext{}, false
	}
	query := strings.ToLower(inside)
	if !isASCIILetters(query) {
		return bbCompletionContext{}, false
	}
	items := buildOpenCompletions(openIdx, caret, query, tail)
	if len(items) == 0 {
		return bbCompletionContext{}, false
	}
	return bbCompletionContext{
		mode:       bbCompleteOpen,
		start:      openIdx,
		caret:      caret,
		query:      query,
		triggerKey: "open:" + trig + ":" + itoaSimple(openIdx) + ":" + query,
		items:      items,
	}, true
}

func buildOpenCompletions(openIdx, caret int, query, tail string) []bbCompletionItem {
	tailHasBracket := strings.HasPrefix(tail, "]")
	var exact, prefix []bbCompletionItem
	for _, spec := range bbTagCatalog {
		if query != "" && !strings.HasPrefix(spec.name, query) {
			continue
		}
		snippet := spec.snippet
		caretOff := spec.caretOffset
		if tailHasBracket {
			if spec.hasArg {
				snippet = "[" + spec.name + "="
				caretOff = len([]rune(snippet))
			} else {
				snippet = "[" + spec.name
				caretOff = len([]rune(snippet)) + 1 // jump past existing ']'
			}
		}
		item := bbCompletionItem{
			display:      spec.display,
			description:  spec.description,
			replaceStart: openIdx,
			replaceEnd:   caret,
			snippet:      snippet,
			caretOffset:  caretOff,
		}
		if query != "" && spec.name == query {
			exact = append(exact, item)
		} else {
			prefix = append(prefix, item)
		}
	}
	return append(exact, prefix...)
}

func buildAttrCompletions(triggerChar rune, openIdx, attrStart, caret int, tagName, query, tail string) []bbCompletionItem {
	tailHasBracket := strings.HasPrefix(tail, "]")
	tailHasClose := strings.Contains(strings.ToLower(tail), "[/"+tagName+"]")

	makeItem := func(val, desc string, hasColor bool, col style.Color) bbCompletionItem {
		valRunes := len([]rune(val))
		replaceStart := attrStart
		prefix := ""
		if triggerChar == '/' {
			// Replace the leading '/' token as well so the result is valid "[tag=val]".
			replaceStart = openIdx
			prefix = "[" + tagName + "="
		}
		prefixRunes := len([]rune(prefix))
		var snippet string
		var caretOff int
		switch {
		case tailHasBracket:
			snippet = prefix + val
			caretOff = prefixRunes + valRunes + 1 // jump past existing ']'
		case tailHasClose:
			snippet = prefix + val + "]"
			caretOff = prefixRunes + valRunes + 1
		default:
			snippet = prefix + val + "][/" + tagName + "]"
			caretOff = prefixRunes + valRunes + 1
		}
		return bbCompletionItem{
			display:      val,
			description:  desc,
			hasColor:     hasColor,
			color:        col,
			replaceStart: replaceStart,
			replaceEnd:   caret,
			snippet:      snippet,
			caretOffset:  caretOff,
		}
	}

	var items []bbCompletionItem
	switch tagName {
	case "color":
		if strings.HasPrefix(query, "#") || !isASCIILetters(query) {
			return nil
		}
		for _, c := range orderedBBColors {
			if query != "" && !strings.HasPrefix(c.name, query) {
				continue
			}
			items = append(items, makeItem(c.name, "命名颜色", true, c.color))
		}
	case "size":
		if !isBBSizeQuery(query) {
			return nil
		}
		for _, s := range orderedBBSizes {
			if query != "" && !strings.HasPrefix(s.value, query) {
				continue
			}
			items = append(items, makeItem(s.value, s.description, false, style.Color{}))
		}
	}
	return items
}

func buildCloseCompletions(openIdx, caret int, query, tail string, stack []string, literalTag string) []bbCompletionItem {
	tailHasBracket := strings.HasPrefix(tail, "]")
	makeClose := func(name, desc string) bbCompletionItem {
		snippet := "[/" + name + "]"
		caretOff := len([]rune(snippet))
		if tailHasBracket {
			snippet = "[/" + name
			caretOff = len([]rune(snippet)) + 1
		}
		return bbCompletionItem{
			display:      "[/" + name + "]",
			description:  desc,
			replaceStart: openIdx,
			replaceEnd:   caret,
			snippet:      snippet,
			caretOffset:  caretOff,
		}
	}

	if literalTag != "" {
		if strings.HasPrefix(literalTag, query) {
			return []bbCompletionItem{makeClose(literalTag, bbTagDescription(literalTag))}
		}
		return nil
	}

	seen := make(map[string]bool, len(bbPairedTagOrder))
	var items []bbCompletionItem
	// Prioritize unclosed tags from innermost to outermost.
	for i := len(stack) - 1; i >= 0; i-- {
		name := stack[i]
		if seen[name] || (query != "" && !strings.HasPrefix(name, query)) {
			continue
		}
		seen[name] = true
		items = append(items, makeClose(name, bbTagDescription(name)+"（未闭合）"))
	}
	// When the user explicitly typed a prefix after "[/", also include other paired tags.
	if query != "" {
		for _, entry := range bbPairedTagOrder {
			if seen[entry.name] || !strings.HasPrefix(entry.name, query) {
				continue
			}
			seen[entry.name] = true
			items = append(items, makeClose(entry.name, entry.description))
		}
	}
	return items
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
