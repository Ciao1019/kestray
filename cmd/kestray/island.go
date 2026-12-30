package main

import (
	"fmt"
	"math"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
	"kestray/internal/search"
)

type notchGeometry struct {
	DisplayBounds mygo.Rectangle
	HasNotch      bool
	NotchWidth    int
	NotchHeight   int
	MenuBarHeight int
}

type islandKind int

const (
	islandIdle islandKind = iota
	islandWorking
	islandModel
	islandPaused
	islandDrop
)

type islandSnapshot struct {
	kind     islandKind
	label    string
	detail   string
	progress float32
	accent   s.Color
}

type islandLayoutSpec struct {
	innerW float32
	height float32
	topR   float32
	botR   float32
}

var (
	// Opening / expanding spring (slightly bouncy, Apple-like Dynamic Island feel).
	islandOpenSpring = ui.SpringOptions{Stiffness: 380, Damping: 27}
	// Collapsing / retracting spring (crisper, zero sluggish tail).
	islandCloseSpring = ui.SpringOptions{Stiffness: 460, Damping: 35}

	islandPureBlack = s.Hex("#000000")
	islandBorder    = s.RGBA(255, 255, 255, 0.13)
	islandBlue      = s.Hex("#5C9AFF")
	islandPurple    = s.Hex("#A78BFA")
	islandOrange    = s.Hex("#FF9A63")
	islandAmber     = s.Hex("#F59E0B")
)

// buildNotchPath produces the concave-ear silhouette popularized by boring.notch:
// top corners curve inward to merge flush with the hardware display bezel, while
// bottom corners curve smoothly outward.
func buildNotchPath(x0, y0, innerW, h, topR, botR float32) *ui.Path {
	if topR < 0 {
		topR = 0
	}
	if botR < 0 {
		botR = 0
	}
	if botR > h/2 {
		botR = h / 2
	}
	if botR > innerW/2 {
		botR = innerW / 2
	}
	left := x0 - topR
	right := x0 + innerW + topR
	top := y0
	bottom := y0 + h

	var p ui.Path
	p.MoveTo(left, top)
	p.QuadTo(left+topR, top, left+topR, top+topR)
	p.LineTo(left+topR, bottom-botR)
	p.QuadTo(left+topR, bottom, left+topR+botR, bottom)
	p.LineTo(right-topR-botR, bottom)
	p.QuadTo(right-topR, bottom, right-topR, bottom-botR)
	p.LineTo(right-topR, top+topR)
	p.QuadTo(right-topR, top, right, top)
	p.Close()
	return &p
}

func (a *client) isFirstRunOnboardingPeek() bool {
	return a.choosing.Peek() && a.scope == nil
}

func (a *client) hasIslandHost() bool {
	return a.islandWin != nil || a.islandCtx != nil
}

func (a *client) islandSearchOpen() bool {
	return islandSupported && a.hasIslandHost() && a.islandEnabled.Get() && a.islandExpanded.Get()
}

func (a *client) islandSearchOpenPeek() bool {
	return islandSupported && a.hasIslandHost() && a.islandEnabled.Peek() && a.islandExpanded.Peek()
}

func (a *client) islandStateFrom(dropOver bool, loading string, dl int64, names, content, vectors, media string, totals search.Totals, paused, semanticOn, speechOn, ocrOn bool) islandSnapshot {
	if dropOver {
		return islandSnapshot{
			kind:     islandDrop,
			label:    i18n.T("松手以图搜图"),
			detail:   i18n.T("支持图片以图搜图，或拖入文件检索"),
			progress: -1,
			accent:   qaMarkText,
		}
	}
	if loading != "" {
		if dl >= 0 {
			p := min(float32(1), max(float32(0), float32(dl)/float32(max(int64(1), embedding.ModelBytes()))))
			return islandSnapshot{
				kind:     islandModel,
				label:    fmt.Sprintf(i18n.T("下载 %d%%"), int(p*100)),
				progress: p,
				accent:   islandPurple,
			}
		}
		return islandSnapshot{
			kind:     islandModel,
			label:    i18n.T("准备模型"),
			progress: -1,
			accent:   islandPurple,
		}
	}
	if names != "" || content != "" || vectors != "" || media != "" {
		switch {
		case names != "":
			return islandSnapshot{kind: islandWorking, label: i18n.T("扫描中"), progress: -1, accent: islandBlue}
		case content != "":
			p := stageProgress{done: totals.Read, total: totals.Texts, enabled: true}
			return islandSnapshot{kind: islandWorking, label: fmt.Sprintf(i18n.T("正文 %d%%"), p.percent()), progress: p.fraction(), accent: islandBlue}
		case vectors != "":
			p := stageProgress{done: totals.Encoded, total: totals.Eligible, skipped: totals.SkippedVectors, enabled: semanticOn}
			return islandSnapshot{kind: islandWorking, label: fmt.Sprintf(i18n.T("语义 %d%%"), p.percent()), progress: p.fraction(), accent: islandPurple}
		case media != "":
			total := totals.Audio + totals.Videos
			done := max(0, (totals.Audio-totals.PendingSpeech)+(totals.Videos-totals.PendingScreen))
			if total > 0 && (speechOn || ocrOn) {
				frac := min(float32(1), max(float32(0), float32(done)/float32(total)))
				return islandSnapshot{kind: islandWorking, label: fmt.Sprintf(i18n.T("识别 %d%%"), int(frac*100)), progress: frac, accent: islandOrange}
			}
			return islandSnapshot{kind: islandWorking, label: i18n.T("识别中"), progress: -1, accent: islandOrange}
		}
	}
	if paused {
		return islandSnapshot{kind: islandPaused, label: i18n.T("已暂停"), progress: -1, accent: islandAmber}
	}
	return islandSnapshot{kind: islandIdle, progress: -1, accent: qaRanDot}
}

func (a *client) islandState() islandSnapshot {
	a.language.Get() // the labels follow it
	return a.islandStateFrom(
		a.islandDropOver.Get(),
		a.loading.Get(),
		a.downloaded.Get(),
		a.names.Get(),
		a.content.Get(),
		a.vectors.Get(),
		a.mediaStatus.Get(),
		a.totals.Get(),
		a.paused.Get(),
		a.server.Get() != nil,
		a.speechEnabled.Get(),
		a.ocr.Get(),
	)
}

func (a *client) islandStatePeek() islandSnapshot {
	return a.islandStateFrom(
		a.islandDropOver.Peek(),
		a.loading.Peek(),
		a.downloaded.Peek(),
		a.names.Peek(),
		a.content.Peek(),
		a.vectors.Peek(),
		a.mediaStatus.Peek(),
		a.totals.Peek(),
		a.paused.Peek(),
		a.server.Peek() != nil,
		a.speechEnabled.Peek(),
		a.ocr.Peek(),
	)
}

func islandTopStripHeight(geo notchGeometry) float32 {
	if geo.HasNotch {
		return float32(max(32, geo.NotchHeight))
	}
	return float32(max(26, geo.MenuBarHeight))
}

func islandStageSize(geo notchGeometry) (w, h int) {
	w = 820
	h = 660
	if geo.DisplayBounds.Width > 0 {
		w = min(w, geo.DisplayBounds.Width)
	}
	if geo.DisplayBounds.Height > 0 {
		h = min(h, max(240, geo.DisplayBounds.Height-24))
	}
	return w, h
}

func islandStageBounds(geo notchGeometry) mygo.Rectangle {
	w, h := islandStageSize(geo)
	centerX := geo.DisplayBounds.X + geo.DisplayBounds.Width/2
	return mygo.Rectangle{
		X:      centerX - w/2,
		Y:      geo.DisplayBounds.Y,
		Width:  w,
		Height: h,
	}
}

const (
	islandScrollIdleReset = 260 * time.Millisecond
	islandScrollCooldown  = 350 * time.Millisecond
)

// islandScrollGesture converts raw wheel/trackpad scroll events into
// open (+1) or close (-1) actions for the Dynamic Island while ignoring
// momentum tails and enforcing a short cooldown against double triggers.
type islandScrollGesture struct {
	accumY   float32
	lastAt   time.Time
	coolDown time.Time
}

func (g *islandScrollGesture) feed(now time.Time, dy float32, precise, momentum bool, phase ui.ScrollPhase, natural, expanded bool) int {
	if momentum {
		return 0
	}
	if !g.coolDown.IsZero() && now.Before(g.coolDown) {
		g.accumY = 0
		g.lastAt = now
		return 0
	}
	if phase == ui.ScrollBegan || (!g.lastAt.IsZero() && now.Sub(g.lastAt) > islandScrollIdleReset) {
		g.accumY = 0
	}
	g.lastAt = now

	pull := dy
	if natural {
		pull = -dy
	}
	if (g.accumY > 0 && pull < 0) || (g.accumY < 0 && pull > 0) {
		g.accumY = 0
	}
	g.accumY += pull

	openThresh := float32(18)
	closeThresh := float32(18)
	if precise {
		openThresh = 24
		closeThresh = 32
	}
	if !expanded && g.accumY >= openThresh {
		g.accumY = 0
		g.coolDown = now.Add(islandScrollCooldown)
		return 1
	}
	if expanded && g.accumY <= -closeThresh {
		g.accumY = 0
		g.coolDown = now.Add(islandScrollCooldown)
		return -1
	}
	return 0
}

func islandTargetSpec(geo notchGeometry, st islandSnapshot, hovered, searchOpen, wide bool, searchH float32) islandLayoutSpec {
	topH := islandTopStripHeight(geo)
	if searchOpen {
		w := float32(popupWidth)
		if wide {
			w = float32(popupWideWidth)
		}
		stageW, stageH := islandStageSize(geo)
		w = min(w, float32(stageW-44))
		h := min(searchH, float32(stageH-20))
		if h < topH+popupInputHeight+popupFooterHeight+2 {
			h = topH + popupInputHeight + popupFooterHeight + 2
		}
		return islandLayoutSpec{innerW: w, height: h, topR: 18, botR: 26}
	}
	if geo.HasNotch {
		nw := float32(geo.NotchWidth)
		switch st.kind {
		case islandDrop:
			return islandLayoutSpec{innerW: max(nw+190, 380), height: topH + 84, topR: 15, botR: 22}
		case islandModel, islandWorking, islandPaused:
			w := nw + 156
			if hovered {
				w += 24
			}
			return islandLayoutSpec{innerW: w, height: topH, topR: 8, botR: 13}
		default:
			if hovered {
				return islandLayoutSpec{innerW: nw + 224, height: topH + 6, topR: 11, botR: 16}
			}
			return islandLayoutSpec{innerW: nw + 64, height: topH, topR: 6, botR: 11}
		}
	}
	switch st.kind {
	case islandDrop:
		return islandLayoutSpec{innerW: 360, height: topH + 86, topR: 15, botR: 22}
	case islandModel, islandWorking, islandPaused:
		w := float32(216)
		if hovered {
			w = 236
		}
		return islandLayoutSpec{innerW: w, height: topH, topR: 8, botR: 13}
	default:
		if hovered {
			return islandLayoutSpec{innerW: 188, height: topH + 2, topR: 9, botR: 14}
		}
		return islandLayoutSpec{innerW: 116, height: topH, topR: 7, botR: 12}
	}
}

func (a *client) initIslandWindow() {
	if !islandSupported || a.islandWin != nil {
		return
	}
	geo := detectNotchGeometry(preferredIslandDisplay())
	a.islandNotch.Set(geo)
	bounds := islandStageBounds(geo)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         i18n.T("Kestray 灵动岛"),
		Panel:         true,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		DisableResize: true,
		DisableMove:   true,
		DisableShadow: true,
		X:             bounds.X,
		Y:             bounds.Y,
		Width:         bounds.Width,
		Height:        bounds.Height,
		Content:       ui.View(a.islandView),
	})
	a.islandWin = win
	configureIslandNSWindow(win)
	startIslandRouter(win, func(hov bool) {
		a.uiPost(func() {
			if !a.popupVisible.Peek() && a.islandHover.Peek() != hov {
				a.islandHover.Set(hov)
			}
		})
	}, func(over bool) {
		a.uiPost(func() {
			if a.islandDropOver.Peek() != over {
				a.islandDropOver.Set(over)
			}
		})
	})
	win.OnBlur(func() {
		if !a.islandSearchOpenPeek() {
			return
		}
		if a.pinned.Peek() || a.dragging || a.pickingImage || time.Now().Before(a.keepPopupOpenUntil) {
			return
		}
		a.hidePopup()
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		if !e.Quitting {
			e.PreventDefault()
			a.hidePopup()
		}
	})
	if a.offDisplays != nil {
		a.offDisplays()
	}
	a.offDisplays = mygo.Screen.OnDisplaysChanged(func() {
		refreshIslandScreenMetrics()
		a.uiPost(func() {
			a.syncIslandWindow()
			if a.popupWin != nil && a.popupVisible.Peek() && !a.islandSearchOpenPeek() {
				a.positionPopup()
			}
		})
	})
}

func (a *client) pushIslandHitRects(geo notchGeometry, innerW, h, topR float32, expanded bool) {
	if a.islandWin == nil {
		return
	}
	stageW, _ := islandStageSize(geo)
	stageX := geo.DisplayBounds.X + (geo.DisplayBounds.Width-stageW)/2
	topY := geo.DisplayBounds.Y
	leftX := stageX + int(math.Round(float64(float32(stageW)/2-innerW/2-topR)))
	hitW := int(math.Round(float64(innerW + topR*2)))
	hitH := int(math.Round(float64(h)))
	hitRect := mygo.Rectangle{X: leftX, Y: topY, Width: hitW, Height: hitH}

	// Generous top drag-trigger zone centered on the notch so Finder drags catch effortlessly.
	topH := int(math.Round(float64(islandTopStripHeight(geo))))
	trigW := max(hitW+120, 320)
	trigX := geo.DisplayBounds.X + geo.DisplayBounds.Width/2 - trigW/2
	dragTrigger := mygo.Rectangle{X: trigX, Y: topY, Width: trigW, Height: topH + 14}

	dropW := max(420, int(math.Round(float64(geo.NotchWidth+220))))
	dropX := geo.DisplayBounds.X + geo.DisplayBounds.Width/2 - dropW/2
	dropZone := mygo.Rectangle{X: dropX, Y: topY, Width: dropW, Height: topH + 116}

	updateIslandHitRects(hitRect, dragTrigger, dropZone, expanded)
}

func (a *client) syncIslandDisplay(d mygo.Display) {
	if !islandSupported || a.islandWin == nil {
		return
	}
	a.islandDisplayID = d.ID
	geo := detectNotchGeometry(d)
	if a.islandNotch.Peek() != geo {
		a.islandNotch.Set(geo)
	}
	bounds := islandStageBounds(geo)
	if a.islandWin.Bounds() != bounds {
		a.islandWin.SetBounds(bounds)
	}
	expanded := a.islandSearchOpenPeek()
	spec := islandTargetSpec(geo, a.islandStatePeek(), a.islandHover.Peek(), expanded, a.widePopup.Peek(), float32(popupBarWindowHeight))
	a.pushIslandHitRects(geo, spec.innerW, spec.height, spec.topR, expanded)
}

func (a *client) syncIslandWindow() {
	if !islandSupported || a.islandWin == nil {
		return
	}
	shouldShow := a.desktop && a.islandEnabled.Peek() && !a.isFirstRunOnboardingPeek()
	if !shouldShow {
		a.islandHover.Set(false)
		a.islandDropOver.Set(false)
		if a.islandWin.IsVisible() {
			a.islandWin.Hide()
		}
		return
	}
	// Keep the island on the active search display while open, else on the notched/preferred display.
	d := preferredIslandDisplay()
	if a.islandSearchOpenPeek() {
		d = mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	}
	a.syncIslandDisplay(d)
	if !a.islandWin.IsVisible() {
		a.islandWin.ShowInactive()
	}
	configureIslandNSWindow(a.islandWin)
}

func (a *client) handleIslandDroppedFiles(files []string) {
	if len(files) == 0 {
		return
	}
	for _, p := range files {
		if normalized, _, err := search.LoadQueryImage(p); err == nil {
			a.setQueryImageBytes(filepath.Base(p), p, normalized)
			a.showIslandPopup()
			return
		}
	}
	a.cancelPopupRun()
	a.closePeek()
	a.pickerOpen.Set(false)
	a.imageQuery.Set(nil)
	a.query.Set(filepath.Base(files[0]))
	a.showIslandPopup()
}

func (a *client) islandView() {
	c := ui.Current()
	a.islandCtx = c
	c.SetTheme(ui.DarkTheme().WithAccent(s.Hex("#70B3FF")))
	c.Root().Style(s.Background(s.Transparent)).ObserveInput(func(e ui.InputEvent) {
		if a.islandSearchOpenPeek() && a.cancelRun != nil && a.running.Peek() == 0 && (e.Kind == ui.InputKeyDown || e.Kind == ui.InputPointerDown) {
			a.cancelPopupRun()
		}
	})
	a.bindPopupShortcuts(c, a.islandSearchOpenPeek)
	ui.Watch(a.choosing.Get, func(_, _ bool) {
		c.Post(a.syncIslandWindow)
	})
	a.islandStage(c)
}

func (a *client) islandStage(c *ui.Context) {
	if a.listScroll == nil {
		a.listScroll = ui.NewScrollState()
	}
	var scrollGesture islandScrollGesture
	searchOpen := a.islandSearchOpen
	isNotch := func() bool { return a.islandNotch.Get().HasNotch }
	isDrop := func() bool { return !searchOpen() && a.islandState().kind == islandDrop }
	isBusy := func() bool {
		if searchOpen() {
			return false
		}
		k := a.islandState().kind
		return k == islandWorking || k == islandModel || k == islandPaused
	}
	headerHeight := func() float32 {
		return max(popupHeaderHeight, islandTopStripHeight(a.islandNotch.Get()))
	}
	searchBase := func() float32 { return headerHeight() + popupInputHeight + popupFooterHeight + 2 }
	searchH := ui.NewSignal(ui.Untrack(searchBase))
	drawer := ui.NewAnimated(0, ui.Animation{Duration: motionEnter, Ease: ui.Linear})
	searchReveal := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut})
	ui.Watch(func() bool { return searchOpen() && a.popupExpanded() }, func(open, _ bool) {
		if open {
			drawer.Jump(0)
			drawer.Set(1)
		}
	})
	ui.Watch(searchOpen, func(open, _ bool) {
		if !open {
			searchH.Set(searchBase())
			searchReveal.Jump(0)
		} else {
			a.popupCtx = c
			a.popupNotch.Set(a.islandNotch.Peek())
			if c.Preferences().ReduceMotion {
				searchReveal.Jump(1)
			} else {
				searchReveal.Jump(0.01)
				searchReveal.Set(1)
			}
		}
	})

	specFn := func() islandLayoutSpec {
		return islandTargetSpec(
			a.islandNotch.Get(),
			a.islandState(),
			a.islandHover.Get(),
			searchOpen(),
			a.widePopup.Get(),
			searchH.Get(),
		)
	}
	initSpec := ui.Untrack(specFn)
	animW := ui.NewAnimated(initSpec.innerW, ui.Animation{Spring: islandOpenSpring})
	animH := ui.NewAnimated(initSpec.height, ui.Animation{Spring: islandOpenSpring})
	animTopR := ui.NewAnimated(initSpec.topR, ui.Animation{Spring: islandOpenSpring})
	animBotR := ui.NewAnimated(initSpec.botR, ui.Animation{Spring: islandOpenSpring})

	ui.Watch(specFn, func(next, prev islandLayoutSpec) {
		if c.Preferences().ReduceMotion {
			animW.Jump(next.innerW)
			animH.Jump(next.height)
			animTopR.Jump(next.topR)
			animBotR.Jump(next.botR)
			return
		}
		sp := islandOpenSpring
		if next.innerW < prev.innerW || next.height < prev.height {
			sp = islandCloseSpring
		}
		anim := ui.Animation{Spring: sp}
		animW.Animate(next.innerW, anim)
		animH.Animate(next.height, anim)
		animTopR.Animate(next.topR, anim)
		animBotR.Animate(next.botR, anim)
	})

	targetSearchW := func() float32 {
		w := float32(popupWidth)
		if a.widePopup.Get() {
			w = float32(popupWideWidth)
		}
		stageW, _ := islandStageSize(a.islandNotch.Get())
		return min(w, float32(stageW-44))
	}

	// Transparent fixed-size stage: paint the concave-ear NotchShape directly on GPU
	// as the FIRST child inside root so content always renders on top of it.
	root := ui.Box().Style(fill, s.Align(s.Center), s.Justify(s.Start))
	var backdrop ui.Element
	syncTargetHits := func(spec islandLayoutSpec) {
		a.pushIslandHitRects(a.islandNotch.Peek(), spec.innerW, spec.height, spec.topR, a.islandSearchOpenPeek())
	}

	root.Children(func() {
		backdrop = ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Draw(func(p *ui.Painter, r ui.Rect) {
			w := animW.Peek()
			h := animH.Peek()
			topR := animTopR.Peek()
			botR := animBotR.Peek()
			x0 := (r.W - w) / 2
			path := buildNotchPath(x0, 0, w, h, topR, botR)

			open := a.islandSearchOpenPeek()
			drop := !open && a.islandStatePeek().kind == islandDrop
			hov := !open && !drop && a.islandHover.Peek()
			if open || drop {
				// Soft layered drop shadows beneath the expanded island.
				p.FillPath(buildNotchPath(x0, 4, w, h+2, topR, botR), s.RGBA(0, 0, 0, 0.22))
				p.FillPath(buildNotchPath(x0, 10, w, h+4, topR, botR), s.RGBA(0, 0, 0, 0.14))
			}
			p.FillPath(path, islandPureBlack)
			if drop {
				p.StrokePath(path, 1.5, qaMarkText)
			} else if open {
				p.StrokePath(path, 1, islandBorder)
			} else if hov {
				p.StrokePath(path, 1, s.RGBA(255, 255, 255, 0.12))
			}
		})

		// Initialize hit-test region immediately on mount (ui.Watch only fires on change).
		syncTargetHits(initSpec)

		// Per-frame animation tick: ONLY repaint the GPU path (zero ObjC / hit-test calls).
		ui.Watch(func() [4]float32 {
			return [4]float32{animW.Get(), animH.Get(), animTopR.Get(), animBotR.Get()}
		}, func(_, _ [4]float32) {
			if backdrop.Valid() {
				backdrop.Repaint()
			}
		})
		// Update hit-test rects only when target geometry or screen/mode changes.
		ui.Watch(specFn, func(next, _ islandLayoutSpec) {
			syncTargetHits(next)
			if backdrop.Valid() {
				backdrop.Repaint()
			}
		})
		ui.Watch(a.islandNotch.Get, func(_, _ notchGeometry) {
			syncTargetHits(ui.Untrack(specFn))
		})
		ui.Watch(searchOpen, func(_, _ bool) {
			syncTargetHits(ui.Untrack(specFn))
			if backdrop.Valid() {
				backdrop.Repaint()
			}
		})

		// Interactive container matching the current NotchShape inner bounds.
		ui.Box().
			Label(i18n.T("Kestray 灵动岛")).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(animW.Get),
				s.Height(animH.Get),
				s.Overflow(s.Clip),
				s.Cursor(func() s.CursorShape {
					if searchOpen() {
						return s.CursorDefault
					}
					return s.CursorPointer
				}),
			).
			OnHover(func(in bool) {
				if !searchOpen() {
					a.islandHover.Set(in)
				}
			}).
			OnFileDragOver(func(over bool) {
				if !searchOpen() {
					a.islandDropOver.Set(over)
				}
			}).
			OnFileDrop(func(files []string) {
				a.islandDropOver.Set(false)
				if searchOpen() {
					a.handleDroppedFiles(files)
				} else {
					a.handleIslandDroppedFiles(files)
				}
			}).
			OnScroll(func(e ui.ScrollEvent) bool {
				expanded := a.islandSearchOpenPeek()
				if expanded {
					inHeader := e.Y <= headerHeight()+popupInputHeight
					atListTop := !a.pickerOpen.Peek() && !a.inPeekPeek() && (a.listScroll == nil || ui.Untrack(a.listScroll.Y) <= 0.5)
					if !inHeader && a.popupExpandedPeek() && !atListTop {
						return false
					}
					act := scrollGesture.feed(time.Now(), e.DY, e.Precise, e.Momentum, e.Phase, islandNaturalScrolling(), true)
					if act == -1 {
						suppressIslandHover(260 * time.Millisecond)
						a.hidePopup()
						return true
					}
					return false
				}
				act := scrollGesture.feed(time.Now(), e.DY, e.Precise, e.Momentum, e.Phase, islandNaturalScrolling(), false)
				if act == 1 {
					a.showIslandPopup()
				}
				return true
			}).
			Children(func() {
				// Collapsed / Drop mode capsule content.
				ui.Show(func() bool { return !searchOpen() }, func() {
					ui.ButtonBase().
						Label(i18n.T("Kestray 灵动岛开关")).
						Style(
							s.Direction(s.Vertical),
							s.Align(s.Stretch),
							s.Justify(s.Start),
							s.Width(s.Fill),
							s.Height(s.Fill),
							s.Background(s.Transparent),
							s.BorderWidth(0),
						).
						OnClick(func() { a.showIslandPopup() }).
						Children(func() {
							topStripH := func() float32 { return islandTopStripHeight(a.islandNotch.Get()) }
							ui.Row().Style(
								s.Width(s.Fill),
								s.Height(topStripH),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Padding(0, 14),
								s.Gap(6),
							).Children(func() {
								// Left wing: brand icon + status dot (+ name on hover)
								ui.Row().Style(
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(5),
									s.When(isNotch, flex),
								).Children(func() {
									ui.Image(kestrel).Style(s.Width(14), s.Height(14), s.NoShrink(true)).AccessHidden(true)
									ui.Show(func() bool { return !isNotch() || a.islandHover.Get() || isBusy() || isDrop() }, func() {
										ui.Box().Style(
											s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
											s.Background(func() s.Color {
												st := a.islandState()
												if st.kind == islandIdle && a.server.Get() != nil {
													return islandPurple
												}
												return st.accent
											}),
										)
									})
									ui.Show(func() bool { return isNotch() && a.islandHover.Get() && !isBusy() && !isDrop() }, func() {
										ui.Text("Kestray").Style(
											s.FontSize(11),
											s.FontWeight(s.Medium),
											s.TextColor(qaText),
											s.NoWrap(true),
										)
									})
								})

								// Hardware camera cutout spacer
								ui.Show(isNotch, func() {
									ui.Box().Style(s.Width(func() float32 { return float32(a.islandNotch.Get().NotchWidth) }), s.NoShrink(true))
								}, func() {
									ui.Box().Style(flex)
								})

								// Right wing: live progress bar or search icon + shortcut hint
								ui.Row().Style(
									s.Align(s.Center),
									s.Justify(s.End),
									s.Gap(5),
									s.When(isNotch, flex),
									s.MinWidth(0),
								).Children(func() {
									ui.Show(isBusy, func() {
										ui.Column().Style(s.Align(s.End), s.Gap(2), s.MinWidth(0)).Children(func() {
											ui.Text(func() string { return a.islandState().label }).Style(
												s.FontSize(10.5),
												s.FontWeight(s.Medium),
												s.TextColor(qaText),
												s.SingleLine(true),
											)
											ui.Show(func() bool { return a.islandState().progress >= 0 }, func() {
												ui.Box().Style(
													s.Width(42), s.Height(2), s.Radius(1),
													s.Background(s.RGBA(255, 255, 255, 0.16)),
													s.Overflow(s.Clip),
												).Children(func() {
													ui.Box().Style(
														s.Height(2), s.Radius(1),
														s.Width(func() float32 {
															return 42 * min(1, max(0, a.islandState().progress))
														}),
														s.Background(func() s.Color { return a.islandState().accent }),
													)
												})
											})
										})
									}, func() {
										ui.Icon(iconSearch).Style(s.FontSize(12), s.TextColor(qaSubtle), s.NoShrink(true))
										ui.Show(func() bool { return a.islandHover.Get() && !isDrop() }, func() {
											ui.Text(i18n.T("展开")).Style(
												s.FontSize(10.5),
												s.TextColor(qaSubtle),
												s.NoWrap(true),
											)
										})
									})
								})
							})

							// Drop zone panel revealed beneath the notch.
							ui.Show(isDrop, func() {
								ui.Row().Style(
									flex,
									s.Width(s.Fill),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Padding(6, 18, 14, 18),
									s.Gap(12),
									s.Enter(s.Opacity(0.01), s.Y(-6)),
									ui.Animate(motionPop),
								).Children(func() {
									ui.Box().Style(
										s.Width(36), s.Height(36), s.Radius(10), s.NoShrink(true),
										s.Align(s.Center), s.Justify(s.Center),
										s.Background(s.RGBA(113, 185, 255, 0.18)),
										s.BorderWidth(1), s.BorderColor(s.RGBA(113, 185, 255, 0.42)),
									).Children(func() {
										ui.Icon(iconImage).Style(s.FontSize(18), s.TextColor(qaMarkText))
									})
									ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
										ui.Text(func() string { return a.islandState().label }).Style(
											s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(qaText), s.SingleLine(true),
										)
										ui.Text(func() string { return a.islandState().detail }).Style(
											s.FontSize(11), s.TextColor(qaSubtle), s.SingleLine(true),
										)
									})
								})
							})
						})
				})

				// Single-window expanded search panel inside the exact same NotchShape.
				// Use a fixed target-width inner container centered inside the animated clip
				// so text and toolbar controls never reflow mid-spring.
				ui.Show(searchOpen, func() {
					a.popupCtx = c
					room := func() int {
						_, h := islandStageSize(a.islandNotch.Get())
						return h - 20
					}
					compact := func() bool { return false }
					bodyMax := func() float32 {
						limit := float32(popupBodyMaxHeight)
						if a.pickerOpen.Get() {
							limit = 344
						} else if a.inPeek() {
							limit = 414
						}
						if a.widePopup.Get() {
							limit += 112
						}
						return min(limit, max(0, float32(room())-searchBase()))
					}
					ui.Box().Style(
						s.Width(s.Fill), flex, s.Height(0),
						s.Align(s.Center), s.Justify(s.Start), s.Overflow(s.Clip),
					).Children(func() {
						ui.Column().Style(
							s.Width(targetSearchW), s.NoShrink(true), flex, s.Height(0),
							s.Opacity(searchReveal.Get),
							s.Y(func() float32 { return (1 - searchReveal.Get()) * -6 }),
						).Children(func() {
							a.renderSearchContent(c, compact, headerHeight, bodyMax, drawer, func(bodyH float32) {
								searchH.Set(searchBase() + bodyH)
							})
						})
					})
				})
			})
	})
}
