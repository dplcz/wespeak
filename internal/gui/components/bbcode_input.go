package components

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
)

type bbcodeInputOptions struct {
	label       string
	placeholder string
	popupAbove  bool
	autoFocus   bool
	grow        float32
	hasMinWidth bool
	minWidth    float32
	widthPct    float32
	phoneMode   bool
	history     []string           // oldest->newest sent messages for Up/Down recall when popup is closed
	historyRev  uint64
	syncRev     *ui.Signal[uint64] // optional: pulls external *value changes into the input signal
	getHistory  func() []string    // optional: dynamic sent-history reader for retained mode
	getHistRev  func() uint64      // optional: dynamic sent-history revision reader
}

type bbcodeInputState struct {
	dismissedStart int
	dismissedMode  bbCompleteMode
	lastTriggerKey string
	triggerStart   int
	triggerMode    bbCompleteMode
	ctx            bbCompletionContext

	history        []string
	historyIdx     int // -1 = fresh draft, 0 = latest sent, len-1 = oldest
	historySaved   string
	lastHistoryRev uint64
	needEval       bool
}

type indexedBBItem struct {
	idx  int
	item bbCompletionItem
}

type bbEvalKey struct {
	text      string
	composing bool
	focused   bool
}

func sameBBContext(a, b bbCompletionContext) bool {
	if a.mode != b.mode || a.start != b.start || a.caret != b.caret ||
		a.query != b.query || a.tagName != b.tagName || a.triggerKey != b.triggerKey ||
		len(a.items) != len(b.items) {
		return false
	}
	for i := range a.items {
		if a.items[i] != b.items[i] {
			return false
		}
	}
	return true
}

// bbcodeTextInput wraps a single-line ui.TextInput with live BBCode tag,
// attribute value, and closing-tag autocomplete while preserving undo history,
// OnChange/OnSubmit notifications, IME composition safety, and modal Escape handling.
func bbcodeTextInput(key string, value *string, p *theme.Palette, opts bbcodeInputOptions) *ui.TextInputElement {
	initial := ""
	if value != nil {
		initial = *value
	}
	sig := ui.NewSignal(initial)
	openSig := ui.NewSignal(false)
	ctxSig := ui.NewSignalFunc(bbCompletionContext{}, sameBBContext)
	activeIdxSig := ui.NewSignal(0)
	navigatedSig := ui.NewSignal(false)

	ps := &bbcodeInputState{
		dismissedStart: -1,
		historyIdx:     -1,
		history:        opts.history,
		lastHistoryRev: opts.historyRev,
	}

	in := ui.TextInput(sig)
	in.Key(key)
	if opts.label != "" {
		in.Label(opts.label)
	}
	if opts.placeholder != "" {
		in.Placeholder(opts.placeholder)
	}
	if opts.autoFocus {
		in.AutoFocus()
	}
	var attrs []s.Attr
	if opts.grow > 0 {
		attrs = append(attrs, s.Grow(opts.grow))
	}
	if opts.hasMinWidth {
		attrs = append(attrs, s.MinWidth(opts.minWidth))
	}
	if opts.widthPct > 0 {
		attrs = append(attrs, s.Width(s.Percent(opts.widthPct)))
	}
	if len(attrs) > 0 {
		in.Style(attrs...)
	}

	syncHistory := func() {
		hist := opts.history
		rev := opts.historyRev
		if opts.getHistory != nil {
			hist = opts.getHistory()
		}
		if opts.getHistRev != nil {
			rev = opts.getHistRev()
		}
		ps.history = hist
		if rev != ps.lastHistoryRev || len(hist) == 0 {
			ps.lastHistoryRev = rev
			ps.historyIdx = -1
			ps.historySaved = ""
		}
		if ps.historyIdx >= len(hist) {
			ps.historyIdx = len(hist) - 1
		}
	}

	evaluate := func(recalled bool) {
		text := sig.Peek()
		selStart, selEnd := in.TextSelection()
		composing := in.Composing()
		focused := in.Focused()

		var ctx bbCompletionContext
		ok := false
		if !composing && focused && selStart == selEnd {
			ctx, ok = detectBBCompletion(text, selEnd)
		}

		// Do not auto-open BBCode suggestions right after recalling a history message
		// that happens to end in an incomplete tag (e.g. "[b"), so repeated Up keeps scrolling.
		if recalled {
			if ok {
				ps.dismissedStart = ctx.start
				ps.dismissedMode = ctx.mode
			} else {
				ps.dismissedStart = -1
				ps.dismissedMode = bbCompleteNone
			}
		} else if !ok || ctx.start != ps.dismissedStart || ctx.mode != ps.dismissedMode {
			ps.dismissedStart = -1
			ps.dismissedMode = bbCompleteNone
		}

		isDismissed := ok && ctx.start == ps.dismissedStart && ctx.mode == ps.dismissedMode
		open := ok && !isDismissed && len(ctx.items) > 0

		if open {
			if ctx.triggerKey != ps.lastTriggerKey {
				activeIdxSig.Set(0)
				ps.lastTriggerKey = ctx.triggerKey
				navigatedSig.Set(false)
			} else {
				cur := activeIdxSig.Peek()
				clamped := min(max(cur, 0), len(ctx.items)-1)
				if clamped != cur {
					activeIdxSig.Set(clamped)
				}
			}
		} else {
			activeIdxSig.Set(0)
			ps.lastTriggerKey = ""
			navigatedSig.Set(false)
		}

		ps.ctx = ctx
		ps.triggerStart = ctx.start
		ps.triggerMode = ctx.mode
		ctxSig.Set(ctx)
		openSig.Set(open)
	}

	applyItem := func(item bbCompletionItem) {
		in.ReplaceText(item.replaceStart, item.replaceEnd, item.snippet)
		caret := item.replaceStart + item.caretOffset
		in.SetTextSelection(caret, caret)
		if value != nil {
			*value = sig.Peek()
		}
		ps.dismissedStart = -1
		ps.dismissedMode = bbCompleteNone
		ps.lastTriggerKey = ""
		activeIdxSig.Set(0)
		navigatedSig.Set(false)
		evaluate(false)
	}

	// Keep external *value synchronized with sig in both directions.
	ui.Watch(sig.Get, func(v, _ string) {
		if value != nil && *value != v {
			*value = v
		}
	})
	in.OnChange(func() {
		if value != nil {
			*value = sig.Peek()
		}
		evaluate(false)
	})
	if opts.syncRev != nil {
		ui.Watch(opts.syncRev.Get, func(_, _ uint64) {
			if value != nil && *value != sig.Peek() {
				sig.Set(*value)
			}
			syncHistory()
		})
	}

	// Re-evaluate completion state whenever text, IME composition, or focus changes.
	ui.Watch(func() bbEvalKey {
		return bbEvalKey{
			text:      sig.Get(),
			composing: in.Composing(),
			focused:   in.Focused(),
		}
	}, func(_, _ bbEvalKey) {
		evaluate(false)
	})

	// Also catch caret-only moves (arrow keys / pointer clicks) after layout.
	in.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress || ev.Kind == ui.PointerRelease {
			ps.needEval = true
		}
	})
	ui.AfterFrame(func() {
		if ps.needEval {
			ps.needEval = false
			evaluate(false)
		}
	})

	in.OnTextKey(func(k ui.TextKey) bool {
		if in.Composing() || k.Mods != 0 {
			return false
		}
		if openSig.Peek() && len(ps.ctx.items) > 0 {
			switch k.Key {
			case ui.KeyDown:
				activeIdxSig.Set((activeIdxSig.Peek() + 1) % len(ps.ctx.items))
				navigatedSig.Set(true)
				return true
			case ui.KeyUp:
				activeIdxSig.Set((activeIdxSig.Peek() - 1 + len(ps.ctx.items)) % len(ps.ctx.items))
				navigatedSig.Set(true)
				return true
			case ui.KeyTab, ui.KeyEnter:
				idx := min(max(activeIdxSig.Peek(), 0), len(ps.ctx.items)-1)
				applyItem(ps.ctx.items[idx])
				return true
			case ui.KeyEscape:
				ps.dismissedStart = ps.triggerStart
				ps.dismissedMode = ps.triggerMode
				openSig.Set(false)
				return true
			}
		}
		syncHistory()
		if len(ps.history) > 0 {
			switch k.Key {
			case ui.KeyUp:
				if ps.historyIdx == -1 {
					ps.historySaved = k.Text()
					ps.historyIdx = 0
				} else if ps.historyIdx < len(ps.history)-1 {
					ps.historyIdx++
				} else {
					return true
				}
				target := ps.history[len(ps.history)-1-ps.historyIdx]
				in.ReplaceText(0, math.MaxInt, target)
				end := len([]rune(target))
				in.SetTextSelection(end, end)
				if value != nil {
					*value = sig.Peek()
				}
				ps.lastTriggerKey = ""
				activeIdxSig.Set(0)
				navigatedSig.Set(false)
				evaluate(true)
				return true
			case ui.KeyDown:
				if ps.historyIdx < 0 {
					return false
				}
				var target string
				if ps.historyIdx == 0 {
					ps.historyIdx = -1
					target = ps.historySaved
					ps.historySaved = ""
				} else {
					ps.historyIdx--
					target = ps.history[len(ps.history)-1-ps.historyIdx]
				}
				in.ReplaceText(0, math.MaxInt, target)
				end := len([]rune(target))
				in.SetTextSelection(end, end)
				if value != nil {
					*value = sig.Peek()
				}
				ps.lastTriggerKey = ""
				activeIdxSig.Set(0)
				navigatedSig.Set(false)
				evaluate(true)
				return true
			}
		}
		if k.Key == ui.KeyLeft || k.Key == ui.KeyRight || k.Key == ui.KeyHome || k.Key == ui.KeyEnd {
			ps.needEval = true
		}
		return false
	})

	renderBBCodeCompletionOverlay(key, p, in.Element, ps, openSig, ctxSig, activeIdxSig, navigatedSig, opts, applyItem)
	return in
}

func renderBBCodeCompletionOverlay(
	key string,
	p *theme.Palette,
	anchor ui.Element,
	ps *bbcodeInputState,
	openSig *ui.Signal[bool],
	ctxSig *ui.Signal[bbCompletionContext],
	activeIdxSig *ui.Signal[int],
	navigatedSig *ui.Signal[bool],
	opts bbcodeInputOptions,
	applyItem func(bbCompletionItem),
) {
	c := ui.Current()
	place := ui.Placement{
		Side:       ui.SideBottom,
		Align:      s.Start,
		Offset:     4,
		EdgeMargin: 8,
	}
	if opts.popupAbove {
		place.Side = ui.SideTop
	}

	maxHBase := float32(216)
	rowMinH := float32(28)
	rowPadV := float32(4)
	if opts.phoneMode {
		maxHBase = 176
		rowMinH = 36
		rowPadV = 6
	}

	winSize := c.Size()
	anchorSize := anchor.Size()
	panelWidth := func() s.Length {
		winW := winSize.Get().Width
		aw := anchorSize.Get().Width
		w := min(max(aw, float32(220)), float32(360))
		if winW > 24 && w > winW-16 {
			w = winW - 16
		}
		return s.Px(w)
	}
	scrollMaxH := func() s.Length {
		winH := winSize.Get().Height
		mh := maxHBase
		if winH > 0 {
			capH := max(float32(88), winH*0.35)
			if mh > capH {
				mh = capH
			}
		}
		return s.Px(mh)
	}

	dismiss := func() {
		ps.dismissedStart = ps.triggerStart
		ps.dismissedMode = ps.triggerMode
		openSig.Set(false)
	}

	ui.Show(openSig, func() {
		ui.AttachTo(anchor, place, func(panel ui.Element) {
			panel.Key(key + "-bbcode-popup").
				Style(
					s.Width(panelWidth),
					s.Padding(4),
					s.Radius(8),
					s.Background(p.Elevated),
					s.BorderWidth(1),
					s.BorderColor(p.Border),
					s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: s.RGBA(0, 0, 0, 0.35)}),
				).
				Role(ui.RoleListBox).
				KeepFocus().
				OverlayShortcut(0, ui.KeyBack, dismiss).
				OnPressOutside(dismiss)

			panel.Children(func() {
				ui.ScrollView().Key(key+"-bbcode-scroll").Style(
					s.Width(s.Percent(100)),
					s.MaxHeight(scrollMaxH),
					s.MinHeight(0),
					s.Gap(2),
				).Children(func() {
					ui.For(func() []indexedBBItem {
						items := ctxSig.Get().items
						out := make([]indexedBBItem, len(items))
						for i, it := range items {
							out[i] = indexedBBItem{idx: i, item: it}
						}
						return out
					}, func(it indexedBBItem) string {
						return fmt.Sprintf("%s-bb-%d-%s", key, it.idx, it.item.display)
					}, func(it indexedBBItem) {
						isActive := func() bool { return activeIdxSig.Get() == it.idx }
						row := ui.Row().Key(fmt.Sprintf("%s-bb-%d-%s", key, it.idx, it.item.display)).
							Style(
								s.Width(s.Percent(100)),
								s.MinHeight(rowMinH),
								s.Padding(rowPadV, 8),
								s.Gap(8),
								s.Align(s.Center),
								s.Radius(6),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(p.Hover)),
								s.When(isActive, s.Background(p.AccentSoft)),
							).
							Role(ui.RoleOption).
							Checked(isActive)

						ui.Watch(func() bool {
							return isActive() && navigatedSig.Get()
						}, func(scroll, _ bool) {
							if scroll {
								row.ScrollIntoView(ui.ScrollIntoViewOptions{})
								navigatedSig.Set(false)
							}
						})

						row.Children(func() {
							if it.item.hasColor {
								ui.Box().Style(
									s.Width(12),
									s.Height(12),
									s.Radius(3),
									s.Background(it.item.color),
									s.BorderWidth(1),
									s.BorderColor(p.Border),
									s.NoShrink(true),
								)
							}
							ui.Text(it.item.display).Style(
								s.Font("monospace"),
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.TextColor(p.Text),
								s.SingleLine(true),
								s.NoShrink(true),
							)
							ui.Text(it.item.description).Style(
								s.FontSize(11.5),
								s.TextColor(p.TextSecondary),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.Grow(1),
								s.MinWidth(0),
							)
							if !opts.phoneMode {
								ui.Show(isActive, func() {
									ui.Text("Tab").Style(
										s.FontSize(10.5),
										s.TextColor(p.TextMuted),
										s.SingleLine(true),
										s.NoShrink(true),
									)
								})
							}
						})

						row.OnClick(func() {
							applyItem(it.item)
						})
					})
				})
			})
		})
	})
}
