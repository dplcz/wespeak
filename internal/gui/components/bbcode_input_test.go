package components

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

func hasText(tester *ui.Tester, target string) bool {
	return slices.Contains(tester.Texts(), target)
}

func TestBBCodeTextInputKeyboardAndClickAndUndo(t *testing.T) {
	p := theme.ForDark(true)
	draft := ""
	submitted := 0

	tester := ui.NewTester(func() {
		ui.Column().Style(s.Padding(16), s.Gap(8)).Children(func() {
			in := bbcodeTextInput("test-bb", &draft, p, bbcodeInputOptions{
				placeholder: "输入内容",
				autoFocus:   true,
				widthPct:    100,
			})
			// TODO(mygo 1.0): this handler changes submitted, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			in.OnSubmit(func() {
				submitted++
			})
		})
	}, 640, 480)
	tester.Frame()

	// Typing "[" shows the popup; "[b" filters to [b] and Enter completes with caret inside.
	tester.Type("[b")
	tester.Frame()
	if !hasText(tester, "粗体") {
		t.Fatalf("expected BBCode popup with 粗体, got texts: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if submitted != 0 {
		t.Fatalf("Enter while popup open must not submit, submitted=%d", submitted)
	}
	if draft != "[b][/b]" {
		t.Fatalf("draft = %q, want [b][/b]", draft)
	}
	tester.Type("你好")
	tester.Frame()
	if draft != "[b]你好[/b]" {
		t.Fatalf("draft after typing inside tags = %q, want [b]你好[/b]", draft)
	}

	// Undo reverts typed text then the entire completion in one step.
	tester.Key(ui.Cmd, ui.KeyZ)
	tester.Frame()
	if draft != "[b][/b]" {
		t.Fatalf("draft after first undo = %q, want [b][/b]", draft)
	}
	tester.Key(ui.Cmd, ui.KeyZ)
	tester.Frame()
	if draft != "[b" {
		t.Fatalf("draft after second undo = %q, want [b", draft)
	}

	// Down arrow moves to second item ([i]) when popup is open for "["; Tab accepts it.
	draft = ""
	tester.Frame()
	tester.Type("[")
	tester.Frame()
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	tester.Key(0, ui.KeyTab)
	tester.Frame()
	if draft != "[i][/i]" {
		t.Fatalf("draft after Down+Tab = %q, want [i][/i]", draft)
	}

	// Clicking a popup item keeps focus on the input so subsequent typing lands inside tags.
	draft = ""
	tester.Frame()
	tester.Type("前缀😀 [co")
	tester.Frame()
	if err := tester.Click("文字颜色"); err != nil {
		t.Fatalf("click 文字颜色 option: %v", err)
	}
	tester.Frame()
	if draft != "前缀😀 [color=][/color]" {
		t.Fatalf("draft after clicking [color=…] = %q, want '前缀😀 [color=][/color]'", draft)
	}
	// Color value popup opens immediately inside [color=|][/color].
	if !hasText(tester, "命名颜色") {
		t.Fatalf("expected color value popup immediately after [color=…], got texts: %v", tester.Texts())
	}
	tester.Type("re")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if draft != "前缀😀 [color=red][/color]" {
		t.Fatalf("draft after accepting red = %q, want '前缀😀 [color=red][/color]'", draft)
	}
	tester.Type("警告")
	tester.Frame()
	if draft != "前缀😀 [color=red]警告[/color]" {
		t.Fatalf("draft after typing inside color tag = %q, want '前缀😀 [color=red]警告[/color]'", draft)
	}
}

func TestBBCodeChatComposerEnterCompletesInsteadOfSending(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	tab := sess.ActiveChatTab()
	initialMsgs := len(tab.Messages)

	tester := ui.NewTester(func() {
		ChatStage(st)
	}, 960, 640)
	tester.Frame()

	// Click chat input to focus it.
	if err := tester.Click("聊天消息输入框"); err != nil {
		t.Fatalf("focus chat input: %v (texts=%v)", err, tester.Texts())
	}
	tester.Type("[b")
	tester.Frame()
	if !hasText(tester, "粗体") {
		t.Fatalf("expected chat composer BBCode popup, got texts: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if len(tab.Messages) != initialMsgs {
		t.Fatalf("Enter while BBCode popup open sent message: got %d, want %d", len(tab.Messages), initialMsgs)
	}
	if tab.Draft != "[b][/b]" {
		t.Fatalf("chat draft = %q, want [b][/b]", tab.Draft)
	}

	tester.Type("hi")
	tester.Frame()
	if tab.Draft != "[b]hi[/b]" {
		t.Fatalf("chat draft = %q, want [b]hi[/b]", tab.Draft)
	}
}

func TestBBCodePokeModalEscapeAndEnterDoNotCloseOrSend(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	st.OpenPokeModal(service.ClientDTO{ID: 2, Name: "队友"})

	tester := ui.NewTester(func() {
		pokeModal(st)
	}, 800, 600)
	tester.Frame()

	tester.Type("[u")
	tester.Frame()
	if !hasText(tester, "下划线") {
		t.Fatalf("expected poke modal BBCode popup, got texts: %v", tester.Texts())
	}

	// First Escape dismisses only the BBCode popup, keeping the modal open.
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !st.PokeModal.Open {
		t.Fatal("Escape closed PokeModal instead of dismissing BBCode popup")
	}
	if hasText(tester, "下划线") {
		t.Fatal("expected BBCode popup to stay dismissed after Escape")
	}

	// Second Escape closes the modal itself.
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.PokeModal.Open {
		t.Fatal("expected second Escape to close PokeModal")
	}

	// Re-open and verify Enter completes without closing/sending the poke modal.
	st.OpenPokeModal(service.ClientDTO{ID: 2, Name: "队友"})
	tester.Frame()
	tester.Type("[b")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !st.PokeModal.Open {
		t.Fatal("Enter while BBCode popup open submitted/closed PokeModal")
	}
	if st.PokeModal.Message != "[b][/b]" {
		t.Fatalf("PokeModal.Message = %q, want [b][/b]", st.PokeModal.Message)
	}
}

func TestBBCodeServerEditModalSetsDirtyOnCompletion(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	st.ServerEditModal.Open = true
	st.ServerEditModal.Page = 0
	st.ServerEditModal.Dirty = false
	st.ServerEditModal.WelcomeMessage = ""
	st.ServerEditModal.HostMessage = ""

	tester := ui.NewTester(func() {
		serverEditModal(st)
	}, 900, 700)
	tester.Frame()

	// Keyboard completion in WelcomeMessage sets Dirty = true.
	if err := tester.Click("欢迎消息输入框"); err != nil {
		t.Fatalf("focus welcome input: %v", err)
	}
	tester.Type("[b")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if st.ServerEditModal.WelcomeMessage != "[b][/b]" {
		t.Fatalf("WelcomeMessage = %q, want [b][/b]", st.ServerEditModal.WelcomeMessage)
	}
	if !st.ServerEditModal.Dirty {
		t.Fatal("expected ServerEditModal.Dirty == true after keyboard BBCode completion")
	}

	// Click completion in HostMessage also sets Dirty = true.
	st.ServerEditModal.Dirty = false
	tester.Frame()
	if err := tester.Click("服务器公告输入框"); err != nil {
		t.Fatalf("focus hostmsg input: %v", err)
	}
	tester.Type("[im")
	tester.Frame()
	if err := tester.Click("远程图片"); err != nil {
		t.Fatalf("click 远程图片 option: %v", err)
	}
	tester.Frame()
	if st.ServerEditModal.HostMessage != "[img][/img]" {
		t.Fatalf("HostMessage = %q, want [img][/img]", st.ServerEditModal.HostMessage)
	}
	if !st.ServerEditModal.Dirty {
		t.Fatal("expected ServerEditModal.Dirty == true after click BBCode completion")
	}
}

func TestBBCodePhoneModeKeyBackDismissesPopupOnly(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	st.PhoneMode = true
	st.OpenPokeModal(service.ClientDTO{ID: 2, Name: "队友"})

	backHandledByWindow := false
	tester := ui.NewTester(func() {
		// TODO(mygo 1.0): this handler changes backHandledByWindow, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Shortcut(0, ui.KeyBack, func() {
			backHandledByWindow = true
		})
		pokeModal(st)
	}, 390, 844)
	tester.Frame()

	tester.Type("[c")
	tester.Frame()
	if !hasText(tester, "文字颜色") {
		t.Fatalf("expected phone BBCode popup, got texts: %v", tester.Texts())
	}

	tester.Key(0, ui.KeyBack)
	tester.Frame()
	if backHandledByWindow {
		t.Fatal("expected KeyBack to be consumed by BBCode overlay before window shortcut")
	}
	if !st.PokeModal.Open {
		t.Fatal("KeyBack closed PokeModal instead of dismissing BBCode popup")
	}
	if hasText(tester, "文字颜色") {
		t.Fatal("expected BBCode popup dismissed after KeyBack")
	}
}

func TestBBCodeChatComposerHistoryNavigation(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	st.Prefs.ChatHistoryLimit = 3
	tab := sess.ActiveChatTab()
	// Record 4 messages with limit 4 first, then verify ChatHistoryLimit=3 caps recall to the latest 3.
	tab.RecordSentMessage("oldest-hidden", 4)
	tab.RecordSentMessage("[b", 4) // incomplete BBCode tag should not hijack repeated Up navigation
	tab.RecordSentMessage("msg-2", 4)
	tab.RecordSentMessage("msg-3", 4)

	tester := ui.NewTester(func() {
		ChatStage(st)
	}, 960, 640)
	tester.Frame()

	if err := tester.Click("聊天消息输入框"); err != nil {
		t.Fatalf("focus chat input: %v", err)
	}
	tester.Type("草稿")
	tester.Frame()

	// Up cycles msg-3 -> msg-2 -> [b (does not open BBCode popup) and stops before oldest-hidden.
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if tab.Draft != "msg-3" {
		t.Fatalf("1st Up draft = %q, want msg-3", tab.Draft)
	}
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if tab.Draft != "msg-2" {
		t.Fatalf("2nd Up draft = %q, want msg-2", tab.Draft)
	}
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if tab.Draft != "[b" {
		t.Fatalf("3rd Up draft = %q, want [b", tab.Draft)
	}
	if hasText(tester, "粗体") {
		t.Fatal("recalling '[b' from history should not auto-open BBCode popup")
	}
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if tab.Draft != "[b" {
		t.Fatalf("4th Up exceeded ChatHistoryLimit=3: draft = %q, want [b", tab.Draft)
	}

	// Down returns msg-2 -> msg-3 -> saved unsent draft.
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if tab.Draft != "msg-2" {
		t.Fatalf("1st Down draft = %q, want msg-2", tab.Draft)
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if tab.Draft != "msg-3" {
		t.Fatalf("2nd Down draft = %q, want msg-3", tab.Draft)
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if tab.Draft != "草稿" {
		t.Fatalf("3rd Down draft = %q, want 草稿", tab.Draft)
	}

	// When BBCode popup is open, Up/Down navigate the popup instead of history.
	tester.Type(" [")
	tester.Frame()
	if !hasText(tester, "粗体") {
		t.Fatalf("expected BBCode popup open, got texts: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if tab.Draft != "草稿 [" {
		t.Fatalf("Down while BBCode popup open changed draft to %q", tab.Draft)
	}
	tester.Key(0, ui.KeyTab)
	tester.Frame()
	if tab.Draft != "草稿 [i][/i]" {
		t.Fatalf("Down+Tab selected wrong item: %q", tab.Draft)
	}

	// Recording a new message resets history position so Up starts at the newest message again.
	tab.Draft = ""
	tab.RecordSentMessage("msg-3", st.Prefs.ChatHistoryLimit) // duplicate of latest
	tester.Frame()
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if tab.Draft != "msg-3" {
		t.Fatalf("Up after duplicate send = %q, want msg-3", tab.Draft)
	}

	// Setting ChatHistoryLimit to 0 disables history navigation.
	st.Prefs.ChatHistoryLimit = 0
	tab.Draft = "fresh"
	tester.Frame()
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if tab.Draft != "fresh" {
		t.Fatalf("Up with ChatHistoryLimit=0 modified draft to %q", tab.Draft)
	}
}

func TestBBCodeSlashTriggerAndEmbeddedSuppression(t *testing.T) {
	p := theme.ForDark(true)
	draft := ""
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Padding(16)).Children(func() {
			bbcodeTextInput("slash-bb", &draft, p, bbcodeInputOptions{
				autoFocus: true,
				widthPct:  100,
			})
		})
	}, 640, 480)
	tester.Frame()

	// Embedded '/' in URL and embedded '[' in text must not open the popup.
	tester.Type("https://example.com/b")
	tester.Frame()
	if hasText(tester, "粗体") {
		t.Fatalf("embedded '/' inside URL unexpectedly opened popup: %v", tester.Texts())
	}
	draft = ""
	tester.Frame()
	tester.Type("说明[b")
	tester.Frame()
	if hasText(tester, "粗体") {
		t.Fatalf("embedded '[' after text unexpectedly opened popup: %v", tester.Texts())
	}

	// Leading '/' or whitespace + '/' opens popup and replaces '/b' with '[b][/b]'.
	draft = ""
	tester.Frame()
	tester.Type("/b")
	tester.Frame()
	if !hasText(tester, "粗体") {
		t.Fatalf("expected leading '/b' to open popup, got texts: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if draft != "[b][/b]" {
		t.Fatalf("draft after '/b' + Enter = %q, want [b][/b]", draft)
	}
	tester.Type("高亮")
	tester.Frame()
	if draft != "[b]高亮[/b]" {
		t.Fatalf("draft after typing inside tags = %q, want [b]高亮[/b]", draft)
	}
}
