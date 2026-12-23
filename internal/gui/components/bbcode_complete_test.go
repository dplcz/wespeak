package components

import (
	"slices"
	"strings"
	"testing"
)

func applyCompletionForTest(text string, item bbCompletionItem) (string, int) {
	runes := []rune(text)
	next := make([]rune, 0, len(runes)+len([]rune(item.snippet)))
	next = append(next, runes[:item.replaceStart]...)
	next = append(next, []rune(item.snippet)...)
	next = append(next, runes[item.replaceEnd:]...)
	return string(next), item.replaceStart + item.caretOffset
}

func TestBBCodeCatalogMatchesParser(t *testing.T) {
	catalogTags := make(map[string]bool)
	for _, spec := range bbTagCatalog {
		if !isKnownBBTag(spec.name) {
			t.Fatalf("catalog tag %q is not recognized by isKnownBBTag", spec.name)
		}
		if strings.ContainsAny(spec.snippet, "\r\n") {
			t.Fatalf("catalog snippet %q for %q contains newline", spec.snippet, spec.name)
		}
		catalogTags[spec.name] = true
	}

	known := []string{"b", "i", "u", "s", "color", "size", "url", "img", "code", "noparse", "quote", "center", "left", "right", "hr"}
	for _, name := range known {
		if !catalogTags[name] {
			t.Fatalf("known BBCode tag %q missing from bbTagCatalog", name)
		}
		if name == "hr" {
			continue
		}
		foundClose := false
		for _, entry := range bbPairedTagOrder {
			if entry.name == name {
				foundClose = true
				break
			}
		}
		if !foundClose {
			t.Fatalf("paired BBCode tag %q missing from bbPairedTagOrder", name)
		}
	}
	if len(catalogTags) != len(known) {
		t.Fatalf("catalog unique tag count = %d, want %d", len(catalogTags), len(known))
	}
	if len(bbPairedTagOrder) != len(known)-1 {
		t.Fatalf("paired close catalog count = %d, want %d", len(bbPairedTagOrder), len(known)-1)
	}

	if len(orderedBBColors) != len(namedBBColors) {
		t.Fatalf("orderedBBColors count = %d, namedBBColors count = %d", len(orderedBBColors), len(namedBBColors))
	}
	seenColors := make(map[string]bool, len(orderedBBColors))
	for _, spec := range orderedBBColors {
		if seenColors[spec.name] {
			t.Fatalf("duplicate color %q in orderedBBColors", spec.name)
		}
		seenColors[spec.name] = true
		want, ok := namedBBColors[spec.name]
		if !ok {
			t.Fatalf("color %q not present in namedBBColors", spec.name)
		}
		if spec.color != want {
			t.Fatalf("color %q RGB = %+v, want %+v", spec.name, spec.color, want)
		}
	}

	for _, s := range orderedBBSizes {
		size, delta, ok := parseBBSize(s.value)
		if !ok {
			t.Fatalf("size %q rejected by parseBBSize", s.value)
		}
		if delta == 0 && (size < minBBFontSize || size > maxBBFontSize) {
			t.Fatalf("absolute size %q parsed to %v outside [%v,%v]", s.value, size, minBBFontSize, maxBBFontSize)
		}
	}
}

func TestDetectBBCompletionOpenAndRanking(t *testing.T) {
	// Typing "[" immediately shows all 16 templates starting with [b].
	ctx, ok := detectBBCompletion("[", 1)
	if !ok {
		t.Fatal("expected completion on bare '['")
	}
	if ctx.mode != bbCompleteOpen || len(ctx.items) != len(bbTagCatalog) {
		t.Fatalf("got mode=%v len=%d, want open len=%d", ctx.mode, len(ctx.items), len(bbTagCatalog))
	}
	if ctx.items[0].display != "[b]" {
		t.Fatalf("first item = %q, want [b]", ctx.items[0].display)
	}

	// Exact match "s" ranks before prefix match "size".
	ctx, ok = detectBBCompletion("[s", 2)
	if !ok || len(ctx.items) != 2 {
		t.Fatalf("expected 2 matches for '[s', got ok=%v len=%d", ok, len(ctx.items))
	}
	if ctx.items[0].snippet != "[s][/s]" || ctx.items[1].snippet != "[size=][/size]" {
		t.Fatalf("unexpected ordering for '[s': %+v", ctx.items)
	}

	// "url" exposes both parameterized and plain URL templates.
	ctx, ok = detectBBCompletion("[url", 4)
	if !ok || len(ctx.items) != 2 {
		t.Fatalf("expected 2 matches for '[url', got ok=%v len=%d", ok, len(ctx.items))
	}
	got, caret := applyCompletionForTest("[url", ctx.items[0])
	if got != "[url=][/url]" || caret != 5 {
		t.Fatalf("got %q caret=%d, want [url=][/url] caret=5", got, caret)
	}
	got, caret = applyCompletionForTest("[url", ctx.items[1])
	if got != "[url][/url]" || caret != 5 {
		t.Fatalf("got %q caret=%d, want [url][/url] caret=5", got, caret)
	}

	// Self-closing [hr] places caret after ']'.
	ctx, ok = detectBBCompletion("[hr", 3)
	if !ok || len(ctx.items) != 1 {
		t.Fatalf("expected 1 match for '[hr', got ok=%v len=%d", ok, len(ctx.items))
	}
	got, caret = applyCompletionForTest("[hr", ctx.items[0])
	if got != "[hr]" || caret != 4 {
		t.Fatalf("got %q caret=%d, want [hr] caret=4", got, caret)
	}

	// Case-insensitive query normalizes cleanly.
	ctx, ok = detectBBCompletion("[IM", 3)
	if !ok || len(ctx.items) != 1 {
		t.Fatalf("expected 1 match for '[IM', got ok=%v len=%d", ok, len(ctx.items))
	}
	got, caret = applyCompletionForTest("[IM", ctx.items[0])
	if got != "[img][/img]" || caret != 5 {
		t.Fatalf("got %q caret=%d, want [img][/img] caret=5", got, caret)
	}

	// Whitespace or unknown characters suppress completion.
	for _, tc := range []string{"[b ", "[hello world", "[123", "[url=https://", "plain text"} {
		if _, ok := detectBBCompletion(tc, len([]rune(tc))); ok {
			t.Fatalf("expected no completion for %q", tc)
		}
	}
}

func TestDetectBBCompletionAttributesAndDedupe(t *testing.T) {
	// Color value after initial [color=|][/color] does not duplicate ']' or '[/color]'.
	text := "[color=][/color]"
	ctx, ok := detectBBCompletion(text, 7)
	if !ok || ctx.mode != bbCompleteAttr || ctx.tagName != "color" {
		t.Fatalf("expected attr color completion, got ok=%v ctx=%+v", ok, ctx)
	}
	if len(ctx.items) != len(orderedBBColors) {
		t.Fatalf("color count = %d, want %d", len(ctx.items), len(orderedBBColors))
	}
	got, caret := applyCompletionForTest(text, ctx.items[0]) // "red"
	if got != "[color=red][/color]" || caret != 11 {
		t.Fatalf("got %q caret=%d, want [color=red][/color] caret=11", got, caret)
	}

	// Hex color input does not trigger named color popup.
	if _, ok := detectBBCompletion("[color=#ff", 10); ok {
		t.Fatal("expected hex color prefix to suppress named color completion")
	}

	// Standalone [color=re without closing tag appends '][/color]'.
	ctx, ok = detectBBCompletion("[color=re", 9)
	if !ok || len(ctx.items) != 1 || ctx.items[0].display != "red" {
		t.Fatalf("expected single match 'red', got ok=%v items=%+v", ok, ctx.items)
	}
	got, caret = applyCompletionForTest("[color=re", ctx.items[0])
	if got != "[color=red][/color]" || caret != 11 {
		t.Fatalf("got %q caret=%d, want [color=red][/color] caret=11", got, caret)
	}

	// Existing closing tag later in text only inserts 'red]'.
	text = "[color=re警告[/color]"
	ctx, ok = detectBBCompletion(text, 9)
	if !ok {
		t.Fatal("expected completion for [color=re")
	}
	got, caret = applyCompletionForTest(text, ctx.items[0])
	if got != "[color=red]警告[/color]" || caret != 11 {
		t.Fatalf("got %q caret=%d, want [color=red]警告[/color] caret=11", got, caret)
	}

	// Size values filter cleanly.
	ctx, ok = detectBBCompletion("[size=+", 7)
	if !ok || len(ctx.items) != 2 {
		t.Fatalf("expected 2 relative + size suggestions, got ok=%v items=%+v", ok, ctx.items)
	}
	got, caret = applyCompletionForTest("[size=+", ctx.items[0])
	if got != "[size=+2][/size]" || caret != 9 {
		t.Fatalf("got %q caret=%d, want [size=+2][/size] caret=9", got, caret)
	}

	// Open tag before existing ']' skips duplicate bracket and close tag.
	text = "[b]hi"
	ctx, ok = detectBBCompletion(text, 2)
	if !ok {
		t.Fatal("expected open completion before existing ']'")
	}
	got, caret = applyCompletionForTest(text, ctx.items[0])
	if got != "[b]hi" || caret != 3 {
		t.Fatalf("got %q caret=%d, want [b]hi caret=3", got, caret)
	}
}

func TestDetectBBCompletionClosingStackAndLiteralSuppression(t *testing.T) {
	// Nested unclosed tags prioritize LIFO stack order when "[/" is preceded by whitespace.
	text := "[b][color=red]hi [/"
	ctx, ok := detectBBCompletion(text, len([]rune(text)))
	if !ok || ctx.mode != bbCompleteClose {
		t.Fatalf("expected close completion, got ok=%v ctx=%+v", ok, ctx)
	}
	wantDisplays := []string{"[/color]", "[/b]"}
	var gotDisplays []string
	for _, it := range ctx.items {
		gotDisplays = append(gotDisplays, it.display)
	}
	if !slices.Equal(gotDisplays, wantDisplays) {
		t.Fatalf("close items = %v, want %v", gotDisplays, wantDisplays)
	}

	// "[/" embedded directly after text without preceding whitespace is suppressed.
	if _, ok := detectBBCompletion("[b][color=red]hi[/", 18); ok {
		t.Fatal("expected no completion when '[/' is not preceded by whitespace")
	}

	// Empty stack with bare "[/" shows nothing; explicit prefix "[/b" still offers [/b].
	if _, ok := detectBBCompletion("hello [/", 8); ok {
		t.Fatal("expected no completion on bare '[/' with empty stack")
	}
	ctx, ok = detectBBCompletion("hello [/b", 9)
	if !ok || len(ctx.items) != 1 || ctx.items[0].display != "[/b]" {
		t.Fatalf("expected [/b], got ok=%v items=%+v", ok, ctx.items)
	}

	// Inside [code] or [noparse], opening tags are suppressed; matching closing tag still completes.
	for _, lit := range []string{"code", "noparse"} {
		openInside := "[" + lit + "] [b"
		if _, ok := detectBBCompletion(openInside, len([]rune(openInside))); ok {
			t.Fatalf("expected opening tag suppressed inside [%s]", lit)
		}
		wrongClose := "[" + lit + "] [/b"
		if _, ok := detectBBCompletion(wrongClose, len([]rune(wrongClose))); ok {
			t.Fatalf("expected non-matching closing tag suppressed inside [%s]", lit)
		}
		rightClose := "[" + lit + "] [/" + lit[:2]
		ctx, ok := detectBBCompletion(rightClose, len([]rune(rightClose)))
		if !ok || len(ctx.items) != 1 || ctx.items[0].display != "[/"+lit+"]" {
			t.Fatalf("expected closing [/%s], got ok=%v items=%+v", lit, ok, ctx.items)
		}
	}

	// Once [code]...[/code] closes, opening tag completion resumes.
	after := "[code][b][/code] [i"
	ctx, ok = detectBBCompletion(after, len([]rune(after)))
	if !ok || len(ctx.items) != 2 || ctx.items[0].display != "[i]" {
		t.Fatalf("expected [i] after closing code block, got ok=%v items=%+v", ok, ctx.items)
	}
}

func TestDetectBBCompletionSlashAndEmptyBeforeGuard(t *testing.T) {
	// Bare '/' and '/b' trigger at start of text or after whitespace/newline.
	for _, tc := range []struct {
		text  string
		want  string
		caret int
	}{
		{"/", "[b][/b]", 3},
		{"/b", "[b][/b]", 3},
		{"你好 /url", "你好 [url=][/url]", 8},
		{"第一行\n/i", "第一行\n[i][/i]", 7},
		{"/color=re", "[color=red][/color]", 11},
		{"前缀 /size=+2", "前缀 [size=+2][/size]", 12},
	} {
		ctx, ok := detectBBCompletion(tc.text, len([]rune(tc.text)))
		if !ok {
			t.Fatalf("expected completion for %q", tc.text)
		}
		got, caret := applyCompletionForTest(tc.text, ctx.items[0])
		if got != tc.want || caret != tc.caret {
			t.Fatalf("for %q: got %q caret=%d, want %q caret=%d", tc.text, got, caret, tc.want, tc.caret)
		}
	}

	// Characters embedded inside words, URLs, paths, or comments never trigger completion.
	for _, tc := range []string{
		"foo[b",
		"你好[b",
		"arr[",
		"[b][i",
		"foo/b",
		"你好/b",
		"https://example.com/",
		"https://example.com/blog",
		"C:/Users/b",
		"a/b",
		"//",
		"//b",
		"[code] /b",
		"[noparse] /url",
	} {
		if _, ok := detectBBCompletion(tc, len([]rune(tc))); ok {
			t.Fatalf("expected embedded trigger suppressed for %q", tc)
		}
	}
}

func TestDetectBBCompletionRuneOffsetsWithUnicodeAndEmoji(t *testing.T) {
	text := "你好😀世界 [b"
	caret := len([]rune(text)) // 8 runes, not byte len
	ctx, ok := detectBBCompletion(text, caret)
	if !ok {
		t.Fatal("expected completion after Chinese/emoji prefix")
	}
	if ctx.start != 6 || ctx.caret != 8 {
		t.Fatalf("start=%d caret=%d, want 6 and 8", ctx.start, ctx.caret)
	}
	got, nextCaret := applyCompletionForTest(text, ctx.items[0])
	want := "你好😀世界 [b][/b]"
	if got != want || nextCaret != 9 {
		t.Fatalf("got %q caret=%d, want %q caret=9", got, nextCaret, want)
	}
}
