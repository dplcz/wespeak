package components

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
)

type bbcodeInputOptions struct {
	label        string
	placeholder  string
	popupAbove   bool
	autoFocus    bool
	grow         float32
	hasMinWidth  bool
	minWidth     float32
	widthPct     float32
	phoneMode    bool
	history      []string // oldest->newest sent messages for Up/Down recall when popup is closed
	historyRev   uint64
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
func bbcodeTextInput(c *ui.Context, key string, value *string, p *theme.Palette, opts bbcodeInputOptions) ui.Element {
	ps := ui.Local(c.Root(), bbcodeInputLocalKey{id: key}, func() bbcodeInputState {
		return bbcodeInputState{dismissedStart: -1, historyIdx: -1}
	})

	in := ui.TextInput(c.Key(key), value)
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
		in.Grow(opts.grow)
	}
	if opts.hasMinWidth {
		in.MinWidth(opts.minWidth)
	}
	if opts.widthPct > 0 {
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
		renderBBCodeCompletionOverlay(c, key, p, in, ps, ctx, opts, applyItem)
	}
	return in
}

func renderBBCodeCompletionOverlay(
	c *ui.Context,
	key string,
	p *theme.Palette,
	anchor ui.Element,
	ps *bbcodeInputState,
	ctx bbCompletionContext,
	opts bbcodeInputOptions,
	applyItem func(bbCompletionItem),
) {
	at, self := ui.AnchorBottomStart, ui.AnchorTopStart
	if opts.popupAbove {
		at, self = ui.AnchorTopStart, ui.AnchorBottomStart
	}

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

	ui.Overlay(c, func() {
		panel := ui.Box(c.Key(key+"-bbcode-popup")).
			Width(panelW).
			Padding(4).
			Radius(8).
			Background(p.Elevated).
			Border(1, p.Border).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.35)).
			Margin(4).
			Role(ui.RoleListBox).
			AttachTo(anchor, at, self).
			KeepFocus()

		panel.Children(func() {
			ui.Scroll(c.Key(key+"-bbcode-scroll")).WidthPercent(100).MaxHeight(maxH).MinHeight(0).Gap(2).Children(func() {
				for i, item := range ctx.items {
					active := i == ps.activeIdx
					row := ui.Row(c.Key(fmt.Sprintf("%s-bb-%d-%s", key, i, item.display))).
						WidthPercent(100).
						MinHeight(rowMinH).
						Padding(rowPadV, 8).
						Gap(8).
						AlignItems(ui.Center).
						Radius(6).
						Cursor(ui.CursorPointer).
						Role(ui.RoleOption).
						Checked(active)

					if active {
						row.Background(p.AccentSoft)
					} else if row.Hovered() {
						row.Background(p.Hover)
					}

					if ps.navigated && active {
						row.ScrollIntoView()
						ps.navigated = false
					}

					row.Children(func() {
						if item.hasColor {
							ui.Box(c).Size(12, 12).Radius(3).Background(item.color).Border(1, p.Border).Shrink(0)
						}
						ui.Text(c, item.display).
							Font("monospace").
							FontSize(12).
							FontWeight(600).
							TextColor(p.Text).
							SingleLine().
							Shrink(0)
						ui.Text(c, item.description).
							FontSize(11.5).
							TextColor(p.TextSecondary).
							SingleLine().
							Ellipsis("…").
							Grow(1).
							MinWidth(0)
						if active && !opts.phoneMode {
							ui.Text(c, "Tab").
								FontSize(10.5).
								TextColor(p.TextMuted).
								SingleLine().
								Shrink(0)
						}
					})

					if row.Clicked() {
						applyItem(item)
					}
				}
			})
		})

		if panel.OverlayShortcut(0, ui.KeyBack) || panel.PressedOutside() {
			ps.dismissedStart = ctx.start
			ps.dismissedMode = ctx.mode
			ps.open = false
		}
	})
}
