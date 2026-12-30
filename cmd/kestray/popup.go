package main

import (
	"math"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
	"kestray/internal/search"
)

const (
	pickerGridColumns = 4
	popupRunDelay     = 380 * time.Millisecond
)

// The launcher always uses light ink over a smoked glass surface. The
// settings window continues to follow the platform appearance independently.
var (
	qaEase      = ui.CubicBezier(0.16, 1, 0.3, 1)
	qaSurface   = s.Hex("#222625")
	qaBorder    = s.RGBA(255, 255, 255, 0.15)
	qaText      = s.Hex("#FAFAFC")
	qaMuted     = s.RGBA(249, 250, 252, 0.58)
	qaSubtle    = s.RGBA(249, 250, 252, 0.72)
	qaHeader    = s.RGBA(249, 250, 252, 0.65)
	qaLine      = s.RGBA(255, 255, 255, 0.085)
	qaRowActive = s.RGBA(255, 255, 255, 0.135)
	qaRowBorder = s.RGBA(255, 255, 255, 0.16)
	qaRowHover  = s.RGBA(255, 255, 255, 0.065)
	qaMarkText  = s.Hex("#71B9FF")
	qaChipBg    = s.RGBA(255, 255, 255, 0.12)
	qaTagBg     = s.RGBA(255, 255, 255, 0.065)
	qaKbdBg     = s.RGBA(255, 255, 255, 0.08)
	qaKbdText   = s.RGBA(250, 250, 252, 0.76)
	qaKbdOnRow  = s.RGBA(255, 255, 255, 0.14)
	qaRanText   = s.Hex("#E4EAE7")
	qaRanDot    = s.Hex("#46D47F")
)

func modKeySymbol() string {
	if runtime.GOOS == "darwin" {
		return "⌘"
	}
	return "Ctrl"
}

func (a *client) inPeek() bool {
	return a.peekID.Get() != 0
}

func (a *client) inPeekPeek() bool {
	return a.peekID.Peek() != 0
}

func (a *client) activeInputValuePeek() string {
	if a.inPeekPeek() {
		return a.peekDraft.Peek()
	}
	return a.query.Peek()
}

func (a *client) currentPeekHit() search.Hit {
	id := a.peekID.Get()
	if id == 0 {
		return search.Hit{}
	}
	for _, h := range a.hits.Get() {
		if h.ID == id {
			return h
		}
	}
	return a.peekSnapshot.Get()
}

func (a *client) currentPeekHitPeek() search.Hit {
	id := a.peekID.Peek()
	if id == 0 {
		return search.Hit{}
	}
	for _, h := range a.hits.Peek() {
		if h.ID == id {
			return h
		}
	}
	return a.peekSnapshot.Peek()
}

func (a *client) openPeek(h search.Hit) {
	if h.ID == 0 {
		return
	}
	a.cancelPopupRun()
	a.pickerOpen.Set(false)
	a.peekBack = false
	a.peekDraft.Set("")
	a.peekExpanded.Set(false)
	a.peekFocus.Set(-1)
	a.peekSnapshot.Set(h)
	a.peekID.Set(h.ID)
	if a.popupCtx != nil {
		a.popupCtx.Post(a.focusActiveInput)
	}
}

func (a *client) closePeek() {
	if a.peekID.Peek() == 0 {
		return
	}
	a.peekBack = true
	a.peekDraft.Set("")
	a.peekExpanded.Set(false)
	a.peekFocus.Set(-1)
	a.peekID.Set(0)
	a.peekSnapshot.Set(search.Hit{})
	if a.popupCtx != nil {
		a.popupCtx.Post(func() {
			if a.input != nil {
				q := []rune(a.query.Peek())
				a.input.Focus()
				a.input.SetTextSelection(len(q), len(q))
			}
		})
	}
}

func (a *client) searchActive() bool {
	return strings.TrimSpace(a.query.Get()) != "" || a.kind.Get() != "" || a.imageQuery.Get() != nil || a.browsingRecent.Get()
}

func (a *client) searchActivePeek() bool {
	return a.popupVisible.Peek() && (strings.TrimSpace(a.query.Peek()) != "" || a.kind.Peek() != "" || a.imageQuery.Peek() != nil || a.browsingRecent.Peek())
}

func (a *client) popupExpanded() bool {
	return a.searchActive() || a.pickerOpen.Get() || a.inPeek()
}

func (a *client) popupExpandedPeek() bool {
	return a.popupVisible.Peek() && (strings.TrimSpace(a.query.Peek()) != "" || a.kind.Peek() != "" || a.imageQuery.Peek() != nil || a.browsingRecent.Peek() || a.pickerOpen.Peek() || a.inPeekPeek())
}

func (a *client) collapseOrHidePopup() {
	if a.pickerOpen.Peek() {
		a.pickerOpen.Set(false)
		a.focusActiveInput()
		return
	}
	if a.inPeekPeek() {
		a.closePeek()
		return
	}
	if a.query.Peek() != "" {
		a.query.Set("")
		if a.kind.Peek() == "" && a.imageQuery.Peek() == nil {
			a.browsingRecent.Set(false)
		}
		a.focusActiveInput()
		return
	}
	if a.imageQuery.Peek() != nil {
		a.imageQuery.Set(nil)
		if a.kind.Peek() == "" {
			a.browsingRecent.Set(false)
		}
		a.focusActiveInput()
		return
	}
	if a.popupExpandedPeek() {
		a.kind.Set("")
		a.browsingRecent.Set(false)
		a.focusActiveInput()
		return
	}
	a.dismissPopup()
}

type pickerOption struct {
	id, label, subtitle string
	icon                *ui.SVG

	checked func(*client) bool
	pick    func(*client)
}

type pickerGroup struct {
	title string
	cols  int
	items []pickerOption
}

type gridPos struct {
	row, col int
}

func (a *client) semanticSelected() bool {
	return a.server.Get() != nil || a.loading.Get() != ""
}

func (a *client) pickerGroups() []pickerGroup {
	types := make([]pickerOption, 0, len(filters))
	for _, f := range filters {
		cat := f
		types = append(types, pickerOption{
			id:       "kind:" + cat.kind,
			label:    i18n.TC("filter", cat.name),
			subtitle: i18n.T(cat.subtitle),
			icon:     cat.icon,

			checked: func(c *client) bool { return c.kind.Get() == cat.kind },
			pick: func(c *client) {
				c.kind.Set(cat.kind)
				if cat.kind != "" {
					c.browsingRecent.Set(true)
				}
				c.closePeek()
			},
		})
	}
	engines := []pickerOption{
		{
			id:       "engine:lexical",
			label:    i18n.T("关键词检索"),
			subtitle: i18n.T("按文件名和正文匹配"),
			icon:     iconSearch,

			checked: func(c *client) bool { return !c.semanticSelected() },
			pick: func(c *client) {
				if c.loading.Peek() != "" {
					c.cancelModel()
				} else if c.server.Peek() != nil {
					c.toggleModel(false)
				}
			},
		},
		{
			id:       "engine:semantic",
			label:    i18n.T("语义检索"),
			subtitle: i18n.T("按意思找文件"),
			icon:     iconBrainCircuit,

			checked: (*client).semanticSelected,
			pick: func(c *client) {
				if c.server.Peek() == nil && c.loading.Peek() == "" {
					c.toggleModel(!embedding.Installed(c.models))
				}
			},
		},
	}
	return []pickerGroup{
		{title: i18n.T("检索类型"), cols: pickerGridColumns, items: types},
		{title: i18n.T("检索引擎"), cols: 2, items: engines},
	}
}

func (a *client) flatPickerOptions() ([]pickerOption, []gridPos) {
	groups := a.pickerGroups()
	var flat []pickerOption
	var pos []gridPos
	row := 0
	for _, g := range groups {
		cols := g.cols
		if cols <= 0 {
			cols = pickerGridColumns
		}
		colSpan := max(1, pickerGridColumns/cols)
		for i, item := range g.items {
			flat = append(flat, item)
			pos = append(pos, gridPos{row: row + i/cols, col: (i % cols) * colSpan})
		}
		if len(g.items) > 0 {
			row += (len(g.items) + cols - 1) / cols
		}
	}
	return flat, pos
}

func (a *client) togglePicker() {
	a.cancelPopupRun()
	if a.pickerOpen.Peek() {
		a.pickerOpen.Set(false)
		a.focusActiveInput()
		return
	}
	curKind := a.kind.Peek()
	idx := 0
	for i, f := range filters {
		if f.kind == curKind {
			idx = i
			break
		}
	}
	a.pickerActive.Set(idx)
	a.peekBack = false
	a.pickerOpen.Set(true)
	a.focusActiveInput()
}

func (a *client) movePicker(key ui.Key) {
	_, positions := a.flatPickerOptions()
	if len(positions) == 0 {
		return
	}
	idx := max(0, min(a.pickerActive.Peek(), len(positions)-1))
	switch key {
	case ui.KeyLeft:
		a.pickerActive.Set(max(0, idx-1))
	case ui.KeyRight:
		a.pickerActive.Set(min(len(positions)-1, idx+1))
	case ui.KeyUp, ui.KeyDown:
		step := 1
		if key == ui.KeyUp {
			step = -1
		}
		cur := positions[idx]
		targetRow := cur.row + step
		best := idx
		bestDist := math.MaxInt
		for cand, p := range positions {
			if p.row != targetRow {
				continue
			}
			d := p.col - cur.col
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				best = cand
			}
		}
		a.pickerActive.Set(best)
	}
}

func (a *client) activatePicker(index int) {
	flat, _ := a.flatPickerOptions()
	if index < 0 || index >= len(flat) {
		return
	}
	a.pickerOpen.Set(false)
	flat[index].pick(a)
	if a.popupVisible.Peek() {
		a.focusActiveInput()
	}
}

func (a *client) currentCapsuleMeta() (*ui.SVG, string) {
	k := a.kind.Get()
	sem := a.server.Get() != nil
	if k == "" {
		if a.loading.Get() != "" {
			return iconBrainCircuit, i18n.T("加载模型…")
		}
		if sem {
			return iconBrainCircuit, i18n.T("全部 · 语义")
		}
		return iconLayers, i18n.T("全部类型")
	}
	for _, f := range filters {
		if f.kind == k {
			if sem {
				return f.icon, i18n.TC("filter", f.name) + i18n.T(" · 语义")
			}
			return f.icon, i18n.TC("filter", f.name)
		}
	}
	return iconLayers, i18n.T("全部类型")
}

func (a *client) onPopupKey(e ui.KeyEvent) bool {
	if inp := a.activeInput(); inp != nil && inp.Composing() {
		return false
	}
	if (e.Key == ui.KeyTab && e.Mods == 0) || (e.Key == ui.KeySlash && e.Mods == ui.Cmd) {
		a.togglePicker()
		return true
	}
	if a.pickerOpen.Peek() {
		switch e.Key {
		case ui.KeyEscape:
			if e.Mods == 0 {
				a.pickerOpen.Set(false)
				return true
			}
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
			if e.Mods == 0 {
				a.movePicker(e.Key)
				return true
			}
		case ui.KeyEnter:
			if e.Mods == 0 {
				a.activatePicker(a.pickerActive.Peek())
				return true
			}
		}
		return false
	}
	if a.inPeekPeek() {
		return a.onPeekKey(e)
	}
	switch {
	case e.Key == ui.KeyV && e.Mods == ui.Cmd:
		if a.tryPasteImageFromClipboard() {
			return true
		}
	case e.Key == ui.KeyBackspace && e.Mods == 0:
		if a.query.Peek() == "" && a.imageQuery.Peek() != nil {
			a.clearQueryImage()
			return true
		}
	case e.Key == ui.KeyRight && e.Mods == 0:
		if a.input != nil && a.popupExpandedPeek() {
			start, end := a.input.TextSelection()
			qLen := utf8.RuneCountInString(a.query.Peek())
			if start == qLen && end == qLen {
				if h := a.selected(); h.ID != 0 {
					a.openPeek(h)
					return true
				}
			}
		}
	case e.Key == ui.KeySpace && e.Mods == 0:
		if a.query.Peek() == "" && a.popupExpandedPeek() {
			if h := a.selected(); h.ID != 0 {
				a.openPeek(h)
				return true
			}
		}
	case e.Key == ui.KeyY && e.Mods == ui.Cmd:
		if h := a.selected(); h.ID != 0 {
			a.openPeek(h)
			return true
		}
	case e.Key == ui.KeyO && e.Mods == ui.Cmd:
		a.openSelectedFromPopup()
		return true
	case e.Key == ui.KeyEnter && e.Mods == ui.Cmd:
		a.revealSelectedFromPopup()
		return true
	case e.Key == ui.KeyEnter && e.Mods == 0:
		a.submitQuery()
		return true
	case e.Key == ui.KeyUp && e.Mods == 0:
		if a.popupExpandedPeek() {
			a.move(-1)
			return true
		}
	case e.Key == ui.KeyDown && e.Mods == 0:
		if !a.popupExpandedPeek() {
			a.browsingRecent.Set(true)
			return true
		}
		a.move(1)
		return true
	case e.Key == ui.KeyEscape && e.Mods == 0:
		a.collapseOrHidePopup()
		return true
	}
	return false
}

func (a *client) onPeekKey(e ui.KeyEvent) bool {
	h := a.currentPeekHitPeek()
	switch {
	case e.Key == ui.KeyEscape && e.Mods == 0:
		a.closePeek()
		return true
	case e.Key == ui.KeyBackspace && e.Mods == 0 && a.peekDraft.Peek() == "":
		a.closePeek()
		return true
	case e.Key == ui.KeyO && e.Mods == ui.Cmd:
		if h.ID != 0 {
			a.openFromPopup(h)
		}
		return true
	case e.Key == ui.KeyEnter && e.Mods == ui.Cmd:
		if h.ID != 0 && canPreviewOrDragFile(h) {
			a.hidePopup()
			a.showErrorOn(a.popupCtx, a.revealFile(h.Path))
		}
		return true
	case (e.Key == ui.KeyY && e.Mods == ui.Cmd) || (e.Key == ui.KeySpace && e.Mods == 0 && a.peekDraft.Peek() == ""):
		if a.previewFile != nil {
			a.previewHitFromPopup(h)
			return true
		}
	case (e.Key == ui.KeyLeft || e.Key == ui.KeyRight) && e.Mods == 0 && a.peekDraft.Peek() == "":
		actions := a.peekActions(h)
		if len(actions) > 0 {
			cur := a.peekFocus.Peek()
			if e.Key == ui.KeyRight {
				a.peekFocus.Set((cur + 1) % len(actions))
			} else if cur <= 0 {
				a.peekFocus.Set(len(actions) - 1)
			} else {
				a.peekFocus.Set(cur - 1)
			}
			return true
		}
	case (e.Key == ui.KeyDown || e.Key == ui.KeyUp) && e.Mods == 0:
		actions := a.peekActions(h)
		if len(actions) > 0 {
			cur := a.peekFocus.Peek()
			if e.Key == ui.KeyDown {
				a.peekFocus.Set((cur + 1) % len(actions))
			} else if cur <= 0 {
				a.peekFocus.Set(len(actions) - 1)
			} else {
				a.peekFocus.Set(cur - 1)
			}
			return true
		}
	case e.Key == ui.KeyEnter && e.Mods == 0:
		actions := a.peekActions(h)
		if f := a.peekFocus.Peek(); f >= 0 && f < len(actions) {
			actions[f].run()
			return true
		}
		if h.ID != 0 {
			a.openFromPopup(h)
		}
		return true
	}
	return false
}

func (a *client) bindPopupShortcuts(c *ui.Context, active func() bool) {
	ui.Shortcut(ui.Cmd, ui.KeyV, func() {
		if active() {
			_ = a.tryPasteImageFromClipboard()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if active() {
			a.focusActiveInput()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if active() {
			a.showSettings()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyR, func() {
		if active() {
			a.refresh()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeySlash, func() {
		if active() {
			a.togglePicker()
		}
	})
	ui.Shortcut(0, ui.KeyTab, func() {
		if active() {
			a.togglePicker()
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !active() {
			return
		}
		if a.pickerOpen.Peek() {
			a.pickerOpen.Set(false)
			return
		}
		if a.inPeekPeek() {
			a.closePeek()
			return
		}
		a.collapseOrHidePopup()
	})
	ui.Shortcut(0, ui.KeyUp, func() {
		if !active() {
			return
		}
		if a.pickerOpen.Peek() {
			a.movePicker(ui.KeyUp)
		} else if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyUp})
		} else if a.popupExpandedPeek() {
			a.move(-1)
		}
	})
	ui.Shortcut(0, ui.KeyDown, func() {
		if !active() {
			return
		}
		if a.pickerOpen.Peek() {
			a.movePicker(ui.KeyDown)
		} else if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyDown})
		} else if !a.popupExpandedPeek() {
			a.browsingRecent.Set(true)
		} else {
			a.move(1)
		}
	})
	ui.Shortcut(0, ui.KeyLeft, func() {
		if !active() {
			return
		}
		if a.pickerOpen.Peek() {
			a.movePicker(ui.KeyLeft)
		} else if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyLeft})
		}
	})
	ui.Shortcut(0, ui.KeyRight, func() {
		if !active() {
			return
		}
		if a.pickerOpen.Peek() {
			a.movePicker(ui.KeyRight)
		} else if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyRight})
		}
	})
	ui.Shortcut(0, ui.KeyEnter, func() {
		if !active() {
			return
		}
		if a.pickerOpen.Peek() {
			a.activatePicker(a.pickerActive.Peek())
		} else if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyEnter})
		} else {
			a.submitQuery()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
		if !active() {
			return
		}
		if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyEnter, Mods: ui.Cmd})
		} else {
			a.revealSelectedFromPopup()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyO, func() {
		if !active() {
			return
		}
		if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyO, Mods: ui.Cmd})
		} else {
			a.openSelectedFromPopup()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyY, func() {
		if !active() {
			return
		}
		if a.inPeekPeek() {
			_ = a.onPeekKey(ui.KeyEvent{Key: ui.KeyY, Mods: ui.Cmd})
		} else if h := a.selected(); h.ID != 0 {
			a.openPeek(h)
		}
	})
}

func (a *client) popupView() {
	c := ui.Current()
	if !a.islandSearchOpenPeek() {
		a.popupCtx = c
	}
	if !a.desktop {
		a.popupVisible.Set(true)
	}
	c.SetTheme(ui.DarkTheme().WithAccent(s.Hex("#70B3FF")))
	c.Root().Style(s.Background(s.Transparent)).ObserveInput(func(e ui.InputEvent) {
		if a.islandSearchOpenPeek() {
			return
		}
		// Continuing to work in the panel cancels the pending dismissal.
		if a.cancelRun != nil && a.running.Peek() == 0 && (e.Kind == ui.InputKeyDown || e.Kind == ui.InputPointerDown) {
			a.cancelPopupRun()
		}
	})
	if a.index != nil {
		a.startOnce()
	} else if a.listApps != nil {
		a.refreshApps(true)
	}

	a.bindPopupShortcuts(c, func() bool { return !a.islandSearchOpenPeek() })

	ui.Show(func() bool { return !a.islandSearchOpen() }, func() {
		a.popupCtx = c
		ui.DynamicOn(a.language.Get, func(string) { a.popupPanel(c) })
	})
}

func (a *client) pickerPanel(maxH func() float32) {
	groups := a.pickerGroups()
	// Both enter and exit sit on the root of the panel: tiles inside a
	// freshly built grid do not run Enter, and cannot hold an Exit after
	// the ScrollView is gone.
	ui.ScrollView().Style(
		s.Width(s.Fill),
		s.MaxHeight(maxH),
		s.Padding(2, 0, 12, 0),
		s.Enter(s.Opacity(0.01), s.Y(4)),
		s.Exit(s.Opacity(0)),
		ui.Animate(motionIn),
	).KeepFocus().Children(func() {
		offset := 0
		for gi, group := range groups {
			g := group
			cols := g.cols
			if cols <= 0 {
				cols = pickerGridColumns
			}
			horizontal := cols == 2
			start := offset
			offset += len(g.items)
			topPad := float32(10)
			if gi == 0 {
				topPad = 6
			}
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Text(g.title).Style(
					s.Padding(topPad, 18, 6, 18),
					s.FontSize(11), s.FontWeight(s.Semibold),
					s.LetterSpacing(0.4), s.TextColor(qaMuted),
				)
				ui.Box().Style(
					s.Width(s.Fill),
					s.Columns(s.Repeat(cols, s.Fr(1))),
					s.GapX(6), s.GapY(6),
					s.Padding(0, 16),
				).Children(func() {
					for itemIdx, option := range g.items {
						idx := start + itemIdx
						opt := option
						checked := func() bool { return opt.checked(a) }
						focused := func() bool { return a.pickerActive.Get() == idx }
						tileStyle := s.Of(
							s.Direction(s.Vertical),
							s.Align(s.Center), s.Justify(s.Center),
							s.Gap(6), s.MinWidth(0), s.MinHeight(62),
							s.Padding(10, 6, 8, 6),
						)
						if horizontal {
							tileStyle = s.Of(
								s.Direction(s.Horizontal),
								s.Align(s.Center), s.Justify(s.Start),
								s.Gap(10), s.MinWidth(0), s.MinHeight(54),
								s.Padding(10, 12),
							)
						}
						tile := ui.ButtonBase().
							Label(opt.label).
							Tooltip(opt.label+" · "+opt.subtitle).
							Style(
								tileStyle,
								s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Transparent),
								s.Background(s.Transparent),
								s.Hover(s.Background(qaRowHover)),
								s.When(checked, s.Background(qaChipBg)),
								s.When(focused, s.BorderColor(qaSubtle)),
								ui.Animate(stEase),
							).
							OnHover(func(in bool) {
								if in {
									a.pickerActive.Set(idx)
								}
							}).
							OnClick(func() { a.activatePicker(idx) })
						tile.KeepFocus().AccessSelected(checked)
						ui.Watch(focused, func(active, _ bool) {
							if active {
								tile.ScrollIntoView(ui.ScrollIntoViewOptions{})
							}
						})
						tile.Children(func() {
							ui.Icon(opt.icon).Style(
								s.FontSize(20), s.TextColor(qaSubtle), s.NoShrink(true),
								s.When(checked, s.TextColor(qaMarkText)),
							)
							if horizontal {
								ui.Column().Style(flex, s.Gap(2)).Children(func() {
									ui.Text(opt.label).Style(
										s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(qaText),
										s.When(checked, s.FontWeight(s.Semibold)), s.SingleLine(true),
									)
									ui.Text(opt.subtitle).Style(
										s.FontSize(11), s.TextColor(qaMuted),
										s.SingleLine(true),
									)
								})
							} else {
								ui.Text(opt.label).Style(
									s.Width(s.Fill), s.TextAlign(s.Center),
									s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(qaText),
									s.When(checked, s.FontWeight(s.Semibold)), s.SingleLine(true),
								)
							}
						})
					}
				})
			})
		}
	})
}

func (a *client) popupEmpty() {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(28, 20),
		s.Gap(8),
		s.Enter(s.Opacity(0.01)),
		s.Exit(s.Opacity(0)),
		ui.Animate(motionInAfter),
	).Children(func() {
		ui.Text(func() string {
			if a.searching.Get() {
				if a.imageQuery.Get() != nil {
					return i18n.T("正在按画面检索…")
				}
				return i18n.T("正在检索…")
			}
			if a.imageQuery.Get() != nil {
				if m := a.loading.Get(); m != "" {
					return m
				}
				if a.server.Get() == nil {
					return i18n.T("以图搜图需要开启本地语义搜索")
				}
				return i18n.T("没有找到画面相近的文件")
			}
			if a.kind.Get() == search.App {
				return i18n.T("没有找到匹配的应用程序")
			}
			if a.choosing.Get() {
				return i18n.T("尚未完成索引范围设置")
			}
			if len(a.drives.Get()) == 0 && a.working() {
				return i18n.T("正在初始化索引，请稍候…")
			}
			return i18n.T("没有找到匹配的文件")
		}).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(qaText))
		ui.Text(func() string {
			if a.searching.Get() {
				if a.imageQuery.Get() != nil {
					return i18n.T("正在比对本机图片与视频画面向量")
				}
				return i18n.T("正在查询本机索引")
			}
			if a.imageQuery.Get() != nil {
				if a.server.Get() == nil {
					return i18n.T("在「设置 › 搜索与识别」中开启语义搜索后，即可粘贴、拖入或选图检索")
				}
				return i18n.T("可尝试切换类型筛选，或等待目标文件夹完成语义向量生成")
			}
			if a.choosing.Get() {
				return i18n.T("打开设置与索引进度窗口即可选择文件夹并开始索引")
			}
			if a.working() && a.totals.Get().Read < a.totals.Get().Texts {
				return i18n.T("部分文档正文仍在后台提取，也可按 Tab 切换为全部类型")
			}
			return i18n.T("试试更短的关键词，或按 Tab 切换检索类型")
		}).Style(s.FontSize(12), s.TextColor(qaSubtle))
		ui.Show(func() bool {
			return a.choosing.Get() || (a.imageQuery.Get() != nil && a.server.Get() == nil && a.loading.Get() == "")
		}, func() {
			btn := ui.Button(i18n.T("打开设置与索引进度")).
				Style(
					s.Padding(5, 12), s.Radius(9),
					s.BorderWidth(1), s.BorderColor(qaBorder),
					s.Background(qaKbdBg), s.TextColor(qaText), s.FontSize(12),
				).
				OnClick(func() {
					a.selectSection("ai")
					a.showSettings()
				})
			btn.KeepFocus()
		})
	})
}

func kbdKey(label string) {
	kbdKeyOn(label, qaKbdBg)
}

// kbdKeyOn draws a key cap. Rows pass a lighter cap so it stays visible on
// the selected row's fill.
func kbdKeyOn(label string, bg s.Color) {
	ui.Box().Style(
		s.MinWidth(21), s.Height(19), s.Padding(0, 5), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
		s.Radius(5), s.Background(bg), s.BorderWidth(1), s.BorderColor(qaBorder),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(qaKbdText), s.NoWrap(true))
	})
}

func footerItem(text StringReader, keys ...string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
			for _, k := range keys {
				kbdKey(k)
			}
		})
		ui.Text(text).Style(s.FontSize(12), s.TextColor(qaMuted), s.NoWrap(true))
	})
}

type StringReader = func() string

// ranStatus is the reference's "● Ran: …" line. Each run rebuilds it, so the
// new line blurs in again.
func (a *client) ranStatus() {
	ui.DynamicOn(a.lastRun.Get, func(msg string) {
		if msg == "" {
			return
		}
		ui.Row().Style(
			s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1),
			s.Enter(s.Opacity(0.01), s.Blur(6), s.X(-4)),
			s.Exit(s.Opacity(0)),
			ui.Animate(motionIn),
		).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.NoShrink(true), s.Background(qaRanDot))
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(qaRanText), s.SingleLine(true), s.MinWidth(0))
		})
	})
}

func (a *client) popupFooter(compact func() bool) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(popupFooterHeight),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Padding(0, 18),
		s.Gap(12),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(qaLine),
	).Children(func() {
		ui.Row().Style(flex, s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return !a.pickerOpen.Get() && !a.inPeek() }, a.ranStatus)
		})
		ui.Show(a.pickerOpen, func() {
			footerItem(func() string { return i18n.T("移动") }, "←", "↑", "↓", "→")
			footerItem(func() string { return i18n.T("切换") }, "↵")
			footerItem(func() string { return i18n.T("返回") }, "Esc")
		}, func() {
			ui.Show(a.inPeek, func() {
				footerItem(func() string { return i18n.T("操作") }, "←", "→")
				footerItem(func() string { return i18n.T("返回列表") }, "Esc")
			}, func() {
				ui.Show(func() bool { return len(a.hits.Get()) > 0 }, func() {
					footerItem(func() string { return i18n.T("移动") }, "↑", "↓")
					ui.Show(func() bool { return !compact() }, func() {
						footerItem(func() string { return i18n.T("预览") }, "→")
					})
					footerItem(func() string { return hitVerb(a.selected().Kind) }, "↵")
				}, func() {
					footerItem(func() string { return i18n.T("筛选") }, "Tab")
					footerItem(func() string { return i18n.T("返回") }, "Esc")
				})
			})
		})
	})
}
