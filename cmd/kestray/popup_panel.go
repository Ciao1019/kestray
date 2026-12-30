package main

import (
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
	"kestray/internal/search"
)

const (
	popupWidth           = 600
	popupWideWidth       = 780
	popupRadius          = 22
	popupHeaderHeight    = 36
	popupInputHeight     = 52
	popupFooterHeight    = 38
	popupBarWindowHeight = popupHeaderHeight + popupInputHeight + popupFooterHeight + 2
	popupBodyMaxHeight   = 408
	popupExpandedHeight  = popupBarWindowHeight + popupBodyMaxHeight
)

// Size the *window* to the panel. A transparent stage around the card
// would blur a rectangle of desktop outside its corners and eat clicks.
func (a *client) positionPopup() {
	d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	a.popupWin.SetVibrancy(mygo.VibrancyHUD)
	elevateIslandWindow(a.popupWin, false)
	wa := d.WorkArea
	width := popupWidth
	if a.widePopup.Peek() {
		width = popupWideWidth
	}
	w := min(width, wa.Width)
	top := max(0, min(int(float64(wa.Height)*0.20), wa.Height-popupExpandedHeight))
	a.popupRoom.Set(wa.Height - top)
	h := popupBarWindowHeight
	if a.popupHeight != nil {
		h = int(math.Round(float64(a.popupHeight.Peek())))
	}
	a.popupWin.SetBounds(mygo.Rectangle{
		X: wa.X + (wa.Width-w)/2, Y: wa.Y + top, Width: w,
		Height: min(wa.Height-top, h),
	})
}

// If the user drags the title bar, re-evaluate the available drawer space
// on that display rather than growing off the bottom of it.
func (a *client) updatePopupRoom() {
	if !a.popupVisible.Peek() {
		return
	}
	b := a.popupWin.Bounds()
	d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: b.X + b.Width/2, Y: b.Y + popupHeaderHeight/2}).WorkArea
	a.popupRoom.Set(max(popupBarWindowHeight, d.Y+d.Height-b.Y))
}

func (a *client) toggleWidePopup() {
	a.widePopup.Set(!a.widePopup.Peek())
	if win := a.popupWin; win != nil {
		b := win.Bounds()
		center := b.X + b.Width/2
		d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: center, Y: b.Y}).WorkArea
		b.Width = min(popupWidth, d.Width)
		if a.widePopup.Peek() {
			b.Width = min(popupWideWidth, d.Width)
		}
		b.X = max(d.X, min(center-b.Width/2, d.X+d.Width-b.Width))
		win.SetBounds(b)
	}
	a.focusActiveInput()
}

// The input sharpens first. The section headings, rows and key hints
// follow it lightly on a short 240 ms timeline without offscreen blur.
func drawerReveal(clock *ui.Animated, delayMS float32) s.Attr {
	const ramp = 130
	progress := ui.NewMemo(func() float32 {
		return ui.EaseInOut(min(1, max(0, (clock.Get()*float32(motionEnter/time.Millisecond)-delayMS)/ramp)))
	})
	return s.Of(s.Opacity(progress.Get),
		s.Y(func() float32 { return (1 - progress.Get()) * 3 }))
}

func (a *client) popupDismissing() bool {
	return a.popupFade != nil && a.popupFade.Target() == 0
}

func (a *client) dismissPopup() {
	a.cancelPopupRun()
	if a.islandExpanded.Peek() {
		a.hidePopup()
		return
	}
	if a.popupWin == nil || a.popupFade == nil || a.popupCtx.Preferences().ReduceMotion {
		a.hidePopup()
		return
	}
	a.popupFade.Animate(0, ui.Animation{Duration: motionExit, Ease: ui.EaseInOut})
}

var (
	// Lift the rim towards the two light-facing corners.
	glassRim = ui.LinearGradient{Angle: 140, Stops: []ui.GradientStop{
		{At: 0, Color: s.RGBA(255, 255, 255, .32)},
		{At: .3, Color: s.RGBA(255, 255, 255, .09)},
		{At: .7, Color: s.RGBA(255, 255, 255, .08)},
		{At: 1, Color: s.RGBA(255, 255, 255, .28)},
	}}
	glassFallback = ui.LinearGradient{Angle: 125, Stops: []ui.GradientStop{
		{At: 0, Color: s.Hex("#353B39")}, {At: .28, Color: s.Hex("#202423")},
		{At: .65, Color: s.Hex("#333534")}, {At: 1, Color: s.Hex("#242827")},
	}}
)

func popupMaterial(c *ui.Context) s.Attr {
	vibrant := c.Vibrancy()
	return s.Dynamic(func() s.Attr {
		p := c.Preferences()
		switch {
		case p.HighContrast || p.ReduceTransparency:
			return s.Background(qaSurface)
		case !vibrant.Get():
			return ui.GradientFill(glassFallback)
		case runtime.GOOS == "darwin":
			// NSVisualEffectView's HUD already tints the backdrop.
			return s.Background(s.RGBA(17, 20, 19, .30))
		default:
			// Windows acrylic may be light even with a dark UI theme.
			return s.Background(s.RGBA(19, 22, 21, .78))
		}
	})
}

// renderSearchContent mounts the single active search UI tree (either inside the
// centered popup panel or directly inside the single-window Dynamic Island).
func (a *client) renderSearchContent(c *ui.Context, compact func() bool, headerHeight, bodyMax func() float32, drawer *ui.Animated, onBodyHeight func(float32)) {
	type queryState struct {
		q, k   string
		img    *queryImage
		recent bool
	}
	ui.Watch(func() queryState {
		return queryState{a.query.Get(), a.kind.Get(), a.imageQuery.Get(), a.browsingRecent.Get()}
	}, func(state, prev queryState) {
		if state != prev {
			a.cancelPopupRun()
		}
		searchOpen := strings.TrimSpace(state.q) != "" || state.k != "" || state.img != nil || state.recent
		_, hasCalc := search.EvalCalc(state.q)
		if !searchOpen {
			a.clearSearch()
		} else if state != prev && (a.index != nil || a.listApps != nil || a.enableCommands || hasCalc || state.img != nil) {
			a.requestSearch()
		}
	})

	composerHeight := func() float32 { return popupInputHeight }
	ui.Column().Style(s.Width(s.Fill), flex, s.Height(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
			a.popupToolbar(compact, headerHeight)
			ui.Show(a.inPeek, a.peekInputBar, func() { a.popupComposer(composerHeight, compact) })
		})

		ui.Column().Style(s.Width(s.Fill), flex, s.Height(0), s.Overflow(s.Clip)).Children(func() {
			body := ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.MaxHeight(bodyMax))
			body.Children(func() {
				ui.Show(a.popupExpanded, func() {
					ui.Show(a.pickerOpen, func() {
						a.pickerPanel(bodyMax)
					}, func() {
						ui.Show(a.inPeek, func() {
							a.peekPanel(bodyMax)
						}, func() {
							ui.Show(func() bool { return len(a.hits.Get()) > 0 }, func() {
								a.results(bodyMax, drawer)
							}, a.popupEmpty)
						})
					})
				})
			})
			size := body.Size()
			ui.Watch(func() float32 {
				if !a.popupExpanded() {
					return 0
				}
				return min(bodyMax(), size.Get().Height)
			}, func(h, _ float32) {
				onBodyHeight(h)
			})
		})
		ui.Show(a.popupExpanded, func() {
			ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), drawerReveal(drawer, 100)).Children(func() { a.popupFooter(compact) })
		}, func() { a.popupIdleFooter(compact) })
	})
}

// Keep the top edge fixed and let the measured drawer drive both the
// clipping viewport and the native window. No guessed height per result.
func (a *client) popupPanel(c *ui.Context) {
	keepScrollFluid(c, c.Root())
	room := func() int {
		if a.desktop {
			return a.popupRoom.Get()
		}
		return int(c.Size().Get().Height)
	}
	compact := func() bool { return c.Size().Get().Width < 520 }
	headerHeight := func() float32 { return popupHeaderHeight }
	composerHeight := func() float32 { return popupInputHeight }
	base := func() float32 { return headerHeight() + composerHeight() + popupFooterHeight + 2 }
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
		return min(limit, max(0, float32(room())-base()))
	}

	fade := ui.NewAnimated(1, ui.Animation{Duration: motionWindow, Ease: ui.EaseOut})
	a.popupFade = fade
	a.listScroll = ui.NewScrollState()
	ui.OnCleanup(func() { a.popupFade, a.popupHeight, a.listScroll = nil, nil, nil })
	ui.Watch(a.shownSeq.Get, func(n, _ int) {
		if n == 0 || c.Preferences().ReduceMotion {
			fade.Jump(1)
			return
		}
		fade.Jump(.01)
		fade.Set(1)
	})
	ui.Watch(fade.Get, func(alpha, _ float32) {
		if win := a.popupWin; win != nil && a.popupVisible.Peek() && !a.islandSearchOpenPeek() {
			if alpha == 0 {
				a.hidePopup()
			} else {
				win.SetOpacity(float64(alpha))
			}
		}
	})

	// All groups share the same clock. A second batch of hits or scrolling
	// the list must not start the entrance sequence again.
	drawer := ui.NewAnimated(0, ui.Animation{Duration: motionEnter, Ease: ui.Linear})
	ui.Watch(func() bool { return a.popupVisible.Get() && a.popupExpanded() }, func(open, _ bool) {
		if open {
			drawer.Jump(0)
			drawer.Set(1)
		}
	})
	height := ui.NewAnimated(ui.Untrack(base), ui.Animation{Duration: motionResize, Ease: motionEase})
	a.popupHeight = height
	ui.Watch(func() int { return int(math.Round(float64(height.Get()))) }, func(h, _ int) {
		if win := a.popupWin; win != nil && a.popupVisible.Peek() && !a.islandSearchOpenPeek() {
			b := win.Bounds()
			if b.Height != h {
				b.Height = h
				win.SetBounds(b)
			}
		}
	})

	ui.Column().Style(fill, s.Align(s.Center)).Children(func() {
		ui.Column().Label(i18n.T("Kestray 搜索面板")).Style(
			s.Width(s.Fill), s.MaxWidth(func() float32 {
				if a.widePopup.Get() {
					return popupWideWidth
				}
				return popupWidth
			}),
			s.Height(height.Get), s.NoShrink(true),
			s.Radius(popupRadius),
			s.BorderWidth(1),
			ui.BorderGradient(glassRim),
			popupMaterial(c),
			s.When(a.fileDropOver.Get, s.BorderWidth(1.5), s.BorderColor(qaMarkText)),
			s.Overflow(s.Clip),
		).OnFileDragOver(func(over bool) {
			a.fileDropOver.Set(over)
		}).OnFileDrop(func(files []string) {
			a.fileDropOver.Set(false)
			a.handleDroppedFiles(files)
		}).Children(func() {
			ui.Column().Style(fill, s.Y(func() float32 { return 4 * (1 - fade.Get()) })).Children(func() {
				a.renderSearchContent(c, compact, headerHeight, bodyMax, drawer, func(bodyH float32) {
					var target float32
					if !a.popupExpanded() {
						target = base()
					} else if bodyH == 0 {
						target = height.Target()
					} else {
						target = base() + bodyH
					}
					if !a.popupVisible.Peek() || a.inPeekPeek() {
						height.Jump(target)
					} else {
						height.Set(target)
					}
				})
			})
		})
	})
}
