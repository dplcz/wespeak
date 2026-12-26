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
	history     []string // oldest->newest sent messages for Up/Down recall when popup is closed
	historyRev  uint64
}

type bbcodeInputLocalKey struct{ id string }

type bbcodeInputState struct {
	activeIdx      int
	dismissedStart int
	dismissedMode  bbCompleteMode
	lastTriggerKey string
	pendingAccept  bool
	pendingIdx     int
	open           bool
	itemCount      int
	triggerStart   int
	triggerMode    bbCompleteMode
	composing      bool
	navigated      bool

	history        []string
	historyIdx     int // -1 = fresh draft, 0 = latest sent, len-1 = oldest
	historySaved   string
	historyPending bool
	historyTarget  string
	lastHistoryRev uint64
}

// bbcodeTextInput wraps a single-line ui.TextInput with live BBCode tag,
// attribute value, and closing-tag autocomplete while preserving undo history,
// Changed() notifications, IME composition, and modal Escape handling.
func bbcodeTextInput(key string, value *string, p *theme.Palette, opts bbcodeInputOptions) ui.Element {
	c := ui.Current()
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	ps := ui.Local(c.Root(), bbcodeInputLocalKey{id: key}, func() bbcodeInputState {
		return bbcodeInputState{dismissedStart: -1, historyIdx: -1}
	})

	in := ui.TextInput(value).Key(key)
	if opts.label != "" {
		in.Label(opts.label)
	}
	if opts.placeholder != "" {
		in.Placeholder(opts.placeholder)
	}
	if opts.autoFocus {
		in.AutoFocus()
	}
	if opts.grow > 0 {
		// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
		in.Grow(opts.grow)
	}
	if opts.hasMinWidth {
		// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
		in.MinWidth(opts.minWidth)
	}
	if opts.widthPct > 0 {
		// TODO(mygo 1.0): .WidthPercent is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		in.WidthPercent(opts.widthPct)
	}

	selStart, selEnd := in.TextSelection()
	composing := in.Composing()

	applyItem := func(item bbCompletionItem) {
		in.ReplaceText(item.replaceStart, item.replaceEnd, item.snippet)
		caret := item.replaceStart + item.caretOffset
		in.SetTextSelection(caret, caret)
		ps.dismissedStart = -1
		ps.dismissedMode = bbCompleteNone
		ps.activeIdx = 0
		ps.lastTriggerKey = ""
		ps.navigated = false
	}

	// Reset history navigation state when a message is sent or history is disabled.
	if opts.historyRev != ps.lastHistoryRev || len(opts.history) == 0 {
		ps.lastHistoryRev = opts.historyRev
		ps.historyIdx = -1
		ps.historySaved = ""
		ps.historyPending = false
		ps.historyTarget = ""
	}
	if ps.historyIdx >= len(opts.history) {
		ps.historyIdx = len(opts.history) - 1
	}

	// Execute queued Up/Down history recall before checking autocomplete/Changed().
	recalled := false
	if ps.historyPending {
		ps.historyPending = false
		in.ReplaceText(0, math.MaxInt, ps.historyTarget)
		end := len([]rune(ps.historyTarget))
		in.SetTextSelection(end, end)
		selStart, selEnd = in.TextSelection()
		ps.activeIdx = 0
		ps.lastTriggerKey = ""
		ps.navigated = false
		recalled = true
	}

	// Execute queued keyboard accept before checking Changed()/open state so
	// ReplaceText forms an atomic undo step and triggers Changed() immediately.
	if ps.pendingAccept {
		ps.pendingAccept = false
		if !composing && selStart == selEnd {
			if ctx, ok := detectBBCompletion(*value, selEnd); ok && len(ctx.items) > 0 {
				idx := min(max(ps.pendingIdx, 0), len(ctx.items)-1)
				applyItem(ctx.items[idx])
				selStart, selEnd = in.TextSelection()
			}
		}
	}

	var ctx bbCompletionContext
	ok := false
	if !composing && in.Focused() && selStart == selEnd {
		ctx, ok = detectBBCompletion(*value, selEnd)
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
			ps.activeIdx = 0
			ps.lastTriggerKey = ctx.triggerKey
			ps.navigated = false
		} else {
			ps.activeIdx = min(max(ps.activeIdx, 0), len(ctx.items)-1)
		}
	} else {
		ps.activeIdx = 0
		ps.lastTriggerKey = ""
		ps.navigated = false
	}

	ps.open = open
	ps.itemCount = len(ctx.items)
	ps.triggerStart = ctx.start
	ps.triggerMode = ctx.mode
	ps.composing = composing
	ps.history = opts.history

	in.OnTextKey(func(k ui.TextKey) bool {
		if ps.composing || k.Mods != 0 {
			return false
		}
		if ps.open && ps.itemCount > 0 {
			switch k.Key {
			case ui.KeyDown:
				ps.activeIdx = (ps.activeIdx + 1) % ps.itemCount
				ps.navigated = true
				return true
			case ui.KeyUp:
				ps.activeIdx = (ps.activeIdx - 1 + ps.itemCount) % ps.itemCount
				ps.navigated = true
				return true
			case ui.KeyTab, ui.KeyEnter:
				ps.pendingAccept = true
				ps.pendingIdx = ps.activeIdx
				return true
			case ui.KeyEscape:
				ps.dismissedStart = ps.triggerStart
				ps.dismissedMode = ps.triggerMode
				ps.open = false
				return true
			}
		}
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
				ps.historyTarget = ps.history[len(ps.history)-1-ps.historyIdx]
				ps.historyPending = true
				return true
			case ui.KeyDown:
				if ps.historyIdx < 0 {
					return false
				}
				if ps.historyIdx == 0 {
					ps.historyIdx = -1
					ps.historyTarget = ps.historySaved
					ps.historySaved = ""
				} else {
					ps.historyIdx--
					ps.historyTarget = ps.history[len(ps.history)-1-ps.historyIdx]
				}
				ps.historyPending = true
				return true
			}
		}
		return false
	})

	if open {
		renderBBCodeCompletionOverlay(key, p, in, ps, ctx, opts, applyItem)
	}
	return in
}

func renderBBCodeCompletionOverlay(

	key string,
	p *theme.Palette,
	anchor ui.Element,
	ps *bbcodeInputState,
	ctx bbCompletionContext,
	opts bbcodeInputOptions,
	applyItem func(bbCompletionItem),
) {
	c := ui.Current()
	at, self := s.AnchorBottomStart, s.AnchorTopStart
	if opts.popupAbove {
		at, self = s.AnchorTopStart, s.AnchorBottomStart
	}

	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	winW, winH := c.Size()
	panelW := min(max(anchor.Bounds().W, float32(220)), float32(360))
	if winW > 24 && panelW > winW-16 {
		panelW = winW - 16
	}

	maxH := float32(216)
	rowMinH := float32(28)
	rowPadV := float32(4)
	if opts.phoneMode {
		maxH = 176
		rowMinH = 36
		rowPadV = 6
	}
	if winH > 0 {
		capH := max(float32(88), winH*0.35)
		if maxH > capH {
			maxH = capH
		}
	}

	ui.Overlay(func() {
		// TODO(mygo 1.0): .Width(panelW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(p.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .AttachTo is not in 1.0: see docs/ui/migration.md
		panel := ui.Box().Key(key+"-bbcode-popup").
			Style(s.Width(panelW), s.Padding(4), s.Radius(8), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.Border), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: s.RGBA(0, 0, 0, 0.35)}), s.Margin(4)).
			Role(ui.RoleListBox).
			AttachTo(anchor, at, self).
			KeepFocus()

		panel.Children(func() {
			ui.ScrollView().Key(key+"-bbcode-scroll").Style(s.Width(s.Percent(100)), s.MaxHeight(maxH), s.MinHeight(0), s.Gap(2)).Children(func() {
				for i, item := range ctx.items {
					active := i == ps.activeIdx
					row := ui.Row().Key(fmt.Sprintf("%s-bb-%d-%s", key, i, item.display)).
						Style(s.Width(s.Percent(100)), s.MinHeight(rowMinH), s.Padding(rowPadV, 8), s.Gap(8), s.Align(s.Center), s.Radius(6), s.Cursor(s.CursorPointer)).
						Role(ui.RoleOption).
						Checked(active)

					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if active {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(p.AccentSoft)
					} else if row.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(p.Hover)
					}

					if ps.navigated && active {
						// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
						row.ScrollIntoView()
						ps.navigated = false
					}

					row.Children(func() {
						if item.hasColor {
							// TODO(mygo 1.0): .Background(item.color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Box().Style(s.Width(12), s.Height(12), s.Radius(3), s.Background(item.color), s.BorderWidth(1), s.BorderColor(p.Border), s.NoShrink(true))
						}
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(item.display).
							Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true), s.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(p.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(item.description).
							Style(s.FontSize(11.5), s.TextColor(p.TextSecondary), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if active && !opts.phoneMode {
							// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("Tab").
								Style(s.FontSize(10.5), s.TextColor(p.TextMuted), s.SingleLine(true), s.NoShrink(true))
						}
					})

					row.OnClick(func() {
						applyItem(item)
					})
				}
			})
		})

		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		if panel.OverlayShortcut(0, ui.KeyBack) || panel.PressedOutside() {
			ps.dismissedStart = ctx.start
			ps.dismissedMode = ctx.mode
			ps.open = false
		}
	})
}
