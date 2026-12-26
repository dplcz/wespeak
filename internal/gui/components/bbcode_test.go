package components

import (
	"image"
	"image/color"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/service"
)

func TestParseBBCodeFormattingAndNesting(t *testing.T) {
	blocks := parseBBCode(`[b]Bold [i]BI[/b] Italic[/i] [u]Under[/u] [s]Strike[/s] [color=#0f0]Lime[/color] [color="red"]Red[/color] [size=18]Big[/size]`)
	if len(blocks) != 1 {
		t.Fatalf("expected 1 block, got %d: %+v", len(blocks), blocks)
	}
	find := func(text string) bbInline {
		t.Helper()
		for _, it := range blocks[0].Items {
			if strings.Contains(it.Text, text) {
				return it
			}
		}
		t.Fatalf("text %q not found in items: %+v", text, blocks[0].Items)
		return bbInline{}
	}

	if got := find("Bold "); !got.Style.Bold || got.Style.Italic {
		t.Fatalf("unexpected Bold style: %+v", got.Style)
	}
	if got := find("BI"); !got.Style.Bold || !got.Style.Italic {
		t.Fatalf("unexpected BI style: %+v", got.Style)
	}
	if got := find("Italic"); got.Style.Bold || !got.Style.Italic {
		t.Fatalf("unexpected Italic style after interleaved [/b]: %+v", got.Style)
	}
	if got := find("Under"); !got.Style.Underline {
		t.Fatalf("expected underline: %+v", got.Style)
	}
	if got := find("Strike"); !got.Style.Strike {
		t.Fatalf("expected strike: %+v", got.Style)
	}
	if got := find("Lime"); !got.Style.HasColor || got.Style.Color != s.RGB(0, 255, 0) {
		t.Fatalf("expected #0f0 color, got %+v", got.Style)
	}
	if got := find("Red"); !got.Style.HasColor || got.Style.Color != s.RGB(255, 0, 0) {
		t.Fatalf("expected red color, got %+v", got.Style)
	}
	if got := find("Big"); got.Style.Size != 18 {
		t.Fatalf("expected size 18, got %+v", got.Style)
	}
}

func TestParseBBCodeURLsSecurityAndBlocks(t *testing.T) {
	// 1. Safe explicit URL, empty-label URL, bare URL with CJK punctuation, and case-insensitive tag.
	blocks := parseBBCode(`[URL=https://example.com/docs]Docs[/URL] [url=https://example.com/bare][/url] [url]https://example.org/a[/url] visit https://wespeak.test/hi！`)
	if len(blocks) != 1 {
		t.Fatalf("expected 1 block, got %d", len(blocks))
	}
	wantLinks := map[string]string{
		"Docs":                     "https://example.com/docs",
		"https://example.com/bare": "https://example.com/bare",
		"https://example.org/a":    "https://example.org/a",
		"https://wespeak.test/hi":  "https://wespeak.test/hi",
	}
	for label, wantURL := range wantLinks {
		matched := false
		for _, it := range blocks[0].Items {
			if it.Text == label && it.Style.LinkURL == wantURL {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("expected link (%q -> %q) in %+v", label, wantURL, blocks[0].Items)
		}
	}

	// 2. Unsafe URLs (scripts, data, file, local paths) must be inert (no LinkURL), even nested inside a safe [url].
	unsafe := `[url=https://good.example][url=javascript:alert(1)]bad-js[/url] safe-outer[/url] [url=file:///etc/passwd]bad-file[/url] [url]javascript:alert(2)[/url] [url=C:\Windows\cmd.exe]bad-win[/url]`
	ub := parseBBCode(unsafe)
	for _, blk := range ub {
		for _, it := range blk.Items {
			if it.Text == "bad-js" || it.Text == "bad-file" || it.Text == "javascript:alert(2)" || it.Text == "bad-win" {
				if it.Style.LinkURL != "" {
					t.Fatalf("unsafe item %q unexpectedly had LinkURL=%q", it.Text, it.Style.LinkURL)
				}
			}
			if strings.Contains(it.Text, "safe-outer") && it.Style.LinkURL != "https://good.example" {
				t.Fatalf("expected outer safe link restored for %q, got %q", it.Text, it.Style.LinkURL)
			}
		}
	}

	// 3. [img] safety validation and [url][img]...[/img][/url].
	imgBlocks := parseBBCode(`[url=https://example.com][img]https://cdn.example.com/pic.png[/img][/url][img]file:///C:/secret.png[/img][img]http://127.0.0.1/a.png[/img]`)
	var imgs []bbInline
	for _, blk := range imgBlocks {
		for _, it := range blk.Items {
			if it.Kind == bbNodeImage {
				imgs = append(imgs, it)
			}
		}
	}
	if len(imgs) != 3 {
		t.Fatalf("expected 3 image nodes, got %d: %+v", len(imgs), imgs)
	}
	if imgs[0].Blocked || imgs[0].ImageURL != "https://cdn.example.com/pic.png" || imgs[0].Style.LinkURL != "https://example.com" {
		t.Fatalf("unexpected safe linked image: %+v", imgs[0])
	}
	if !imgs[1].Blocked || imgs[1].ImageURL != "" {
		t.Fatalf("expected file:// image blocked: %+v", imgs[1])
	}
	if !imgs[2].Blocked || imgs[2].ImageURL != "" {
		t.Fatalf("expected loopback image blocked: %+v", imgs[2])
	}

	// 4. [code], [noparse], [quote], [center], [hr], unknown tags, and size clamping.
	rich := parseBBCode(`[code][b]raw[/b][/code] [noparse][i]literal[/i][/noparse] [unknown]keep[/unknown] [size=9999]cap[/size][hr][quote]Quoted[/quote][center]Mid[/center]`)
	if len(rich) < 4 {
		t.Fatalf("expected multiple blocks with hr/quote/center, got %+v", rich)
	}
	if rich[0].Items[0].Text != "[b]raw[/b]" || !rich[0].Items[0].Style.Code {
		t.Fatalf("expected [code] literal text, got %+v", rich[0].Items[0])
	}
	if !strings.Contains(rich[0].Items[1].Text, "[i]literal[/i]") || !strings.Contains(rich[0].Items[1].Text, "[unknown]keep[/unknown]") {
		t.Fatalf("expected noparse/unknown tags preserved literally, got %+v", rich[0].Items)
	}
	foundSizeCap := false
	for _, it := range rich[0].Items {
		if it.Text == "cap" {
			foundSizeCap = it.Style.Size == maxBBFontSize
		}
	}
	if !foundSizeCap {
		t.Fatalf("expected [size=9999] clamped to %v in %+v", maxBBFontSize, rich[0].Items)
	}
	if rich[1].Items[0].Kind != bbNodeDivider {
		t.Fatalf("expected divider block, got %+v", rich[1])
	}
	if !rich[2].Quote || rich[2].Items[0].Text != "Quoted" {
		t.Fatalf("expected quote block, got %+v", rich[2])
	}
	if rich[3].Align != bbAlignCenter || rich[3].Items[0].Text != "Mid" {
		t.Fatalf("expected center block, got %+v", rich[3])
	}

	// 5. Image count cap prevents spam flooding.
	spamImgs := strings.Repeat("[img]https://cdn.example.com/x.png[/img]", maxBBImages+5)
	sb := parseBBCode(spamImgs)
	count := 0
	for _, blk := range sb {
		for _, it := range blk.Items {
			if it.Kind == bbNodeImage {
				count++
			}
		}
	}
	if count != maxBBImages {
		t.Fatalf("expected image nodes capped at %d, got %d", maxBBImages, count)
	}
}

func TestBBCodeRendersInChatAndInspectorAndValidatesClicks(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	var opened []string
	st.OpenExternalURL = func(raw string) {
		opened = append(opened, raw)
	}

	// Populate chat tab with safe link, unsafe script link, formatting, and blocked image.
	chTab := sess.ActiveChatTab()
	sess.ChatTabs[0].Messages = []store.ChatMessage{
		{
			ID:         1,
			SenderID:   2,
			SenderName: "Alice",
			Text:       `[b]Hello[/b] [url=https://example.com/guide]打开指南[/url] [url=javascript:alert(1)]危险脚本[/url] [img]file:///etc/passwd[/img]`,
			TargetMode: service.ChatTargetChannel,
		},
	}
	_ = chTab

	chatTester := ui.NewTester(func() {
		ChatStage(st)
	}, 720, 480)
	chatTester.Frame()

	for _, want := range []string{"Hello", "打开指南", "危险脚本", "已屏蔽不安全的图片链接"} {
		if !chatTester.HasText(want) {
			t.Fatalf("expected chat text %q, texts=%v", want, chatTester.Texts())
		}
	}
	if _, isLink := chatTester.AccessByRole(ui.RoleLink, "危险脚本"); isLink {
		t.Fatal("unsafe javascript text must not expose RoleLink")
	}
	if _, isLink := chatTester.AccessByRole(ui.RoleLink, "打开指南"); !isLink {
		t.Fatal("expected safe [url] to expose RoleLink")
	}
	if err := chatTester.Click("打开指南"); err != nil {
		t.Fatalf("click safe link: %v", err)
	}
	if len(opened) != 1 || opened[0] != "https://example.com/guide" {
		t.Fatalf("expected safe link click to open https://example.com/guide, got %v", opened)
	}

	// Populate server welcome + host message and channel description with BBCode.
	opened = nil
	sess.Server.WelcomeMessage = `欢迎访问 [url=https://wespeak.example/welcome]官网[/url]`
	sess.Server.HostMessage = `[color=#ff6600][b]维护公告[/b][/color]`
	st.InspectServer()
	st.Bump()

	inspTester := ui.NewTester(func() {
		InspectorPane(st)
	}, 320, 640)
	inspTester.Frame()
	for _, want := range []string{"官网", "维护公告"} {
		if !inspTester.HasText(want) {
			t.Fatalf("expected server inspector BBCode text %q, texts=%v", want, inspTester.Texts())
		}
	}
	if err := inspTester.Click("官网"); err != nil {
		t.Fatalf("click welcome link: %v", err)
	}
	if len(opened) != 1 || opened[0] != "https://wespeak.example/welcome" {
		t.Fatalf("expected welcome link click to open https://wespeak.example/welcome, got %v", opened)
	}

	// Switch inspector to channel with BBCode description + unsafe image.
	ch := sess.ChannelsByID[1]
	ch.Description = `[u]频道规则[/u] [img]http://127.0.0.1/internal.png[/img]`
	sess.ChannelsByID[1] = ch
	st.InspectChannel(ch.ID)
	st.Bump()
	inspTester.Frame()
	for _, want := range []string{"频道规则", "已屏蔽不安全的图片链接"} {
		if !inspTester.HasText(want) {
			t.Fatalf("expected channel description BBCode text %q, texts=%v", want, inspTester.Texts())
		}
	}
}

func TestBBCodeImageRenderStates(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	var opened []string
	st.OpenExternalURL = func(raw string) {
		opened = append(opened, raw)
	}

	rawImg := image.NewNRGBA(image.Rect(0, 0, 320, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 320; x++ {
			rawImg.SetNRGBA(x, y, color.NRGBA{R: 40, G: 180, B: 100, A: 255})
		}
	}
	bmp := ui.NewBitmap(rawImg)

	state := ui.NewSignal(store.RemoteImageResult{Bitmap: bmp, Status: store.RemoteImageReady})
	item := bbInline{
		Kind:     bbNodeImage,
		ImageURL: "https://cdn.example.com/banner.png",
		Style:    bbSpanStyle{LinkURL: "https://example.com/target"},
	}

	tester := ui.NewTester(func() {
		p := st.PaletteTokens()
		ui.Column().Style(s.Padding(8)).Children(func() {
			ui.Dynamic(func() {
				renderBBImageResult(st, p, item, state.Get(), 200, 150)
			})
		})
	}, 320, 240)
	tester.Frame()

	rect, ok := tester.AccessByRole(ui.RoleLink, "图片")
	if !ok {
		t.Fatal("expected ready linked image with RoleLink")
	}
	tester.ClickAt(ui.Point{X: rect.Bounds.X + rect.Bounds.W/2, Y: rect.Bounds.Y + rect.Bounds.H/2})
	if len(opened) != 1 || opened[0] != "https://example.com/target" {
		t.Fatalf("expected clicking linked image to open target URL, got %v", opened)
	}

	for _, tc := range []struct {
		res  store.RemoteImageResult
		want string
	}{
		{store.RemoteImageResult{Status: store.RemoteImageLoading}, "正在加载图片…"},
		{store.RemoteImageResult{Status: store.RemoteImageTooLarge}, "图片超过 2 MB 限制"},
		{store.RemoteImageResult{Status: store.RemoteImageFailed}, "图片加载失败"},
		{store.RemoteImageResult{Status: store.RemoteImageBlocked}, "已屏蔽不安全的图片链接"},
	} {
		state.Set(tc.res)
		tester.Frame()
		if !tester.HasText(tc.want) {
			t.Fatalf("status %v: expected text %q, got %v", tc.res.Status, tc.want, tester.Texts())
		}
	}
}
