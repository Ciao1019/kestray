package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	switchFill  = ui.Animation{Duration: 550 * time.Millisecond, Delay: 185 * time.Millisecond, Ease: ui.CubicBezier(.33, .5, .54, 1)}
	switchClear = ui.Animation{Duration: 480 * time.Millisecond, Ease: ui.CubicBezier(.42, 0, .54, .9)}
)

// A press stretches the thumb in place. Only a committed setting moves it,
// so cancelling a press or failing to save never leaves the switch flipped.
func toggle(title string, on, disabled *ui.Signal[bool], fn func()) {
	target := func() float32 {
		if on.Get() {
			return 1
		}
		return 0
	}
	position := ui.Spring(target, ui.SpringOptions{Stiffness: 420, Damping: 40})
	press := ui.NewAnimated(0, ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.CubicBezier(.25, .5, .45, 1)})
	wipe := ui.NewAnimated(position.Peek(), switchClear)
	ui.Watch(target, func(to, _ float32) {
		from := wipe.Peek()
		if from == to {
			// A second click can cancel the fill before its delay expires.
			wipe.Jump(to)
			return
		}
		animation := switchClear
		if to == 1 {
			animation = switchFill
		}
		// Reverse a partial wipe from its current edge without a second delay.
		if from > 0 && from < 1 {
			animation.Delay = 0
			animation.Duration = time.Duration(float32(animation.Duration) * max(to-from, from-to))
		}
		wipe.Animate(to, animation)
	})

	btn := ui.ButtonBase().Role(ui.RoleSwitch).Label(title).Checked(on).
		Disabled(func() bool { return disabled != nil && disabled.Get() }).
		Style(s.Width(50), s.Height(32), s.Radius(16), s.NoShrink(true),
			s.Disabled(s.Opacity(.55)), ui.Animate(stEase)).
		OnPress(func(down bool) {
			if down {
				press.Set(1)
			} else {
				press.Set(0)
			}
		}).OnClick(fn)
	ui.Effect(func() {
		position.Get()
		press.Get()
		wipe.Get()
		btn.Repaint()
	})
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		track := ui.Rect{X: r.X + 3, Y: r.Y + 3, W: r.W - 6, H: r.H - 6}
		drawSwitchTrack(p, track, wipe.Peek())

		// Peak stretch occurs halfway along the travel, in either direction.
		x := min(1, max(0, position.Peek()))
		stretch := 4 * x * (1 - x)
		held := press.Peek()
		if p.ReduceMotion() {
			held = 0
		}
		size := track.H - 4
		w := size + max(4*held, 8*stretch)
		h := size - max(held, 3.5*stretch)
		left := (track.W-track.H)*x - (w-size)/2
		thumb := ui.Rect{
			X: track.X + 2 + max(0, min(left, track.W-w-4)),
			Y: track.Y + (track.H-h)/2, W: w, H: h,
		}
		shadow := float32(.16)
		if p.Hovered() && !p.Disabled() {
			shadow = .23
		}
		p.Shadow(thumb, h/2, 0, 2, 5, 0, s.RGBA(0, 0, 0, shadow))
		p.Shadow(thumb, h/2, 0, 1, 2, 0, s.RGBA(0, 0, 0, .1))
		p.Fill(thumb, stWhite, h/2)
	})
}

// Ordered dithering keeps each square stable as the blue edge passes it.
// Using the same thresholds in reverse also makes interrupted wipes seamless.
func drawSwitchTrack(p *ui.Painter, r ui.Rect, progress float32) {
	if progress >= 1 {
		p.Fill(r, stSwitchOn, r.H/2)
		return
	}
	p.Fill(r, stSwitchOff, r.H/2)
	if progress <= 0 {
		return
	}
	const cols, rows, band = 21, 13, 8
	bayer := [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}
	dx, dy := r.W/cols, r.H/rows
	edge := progress * (cols - 1 + band)
	p.Clip(r, r.H/2, func() {
		// Paint the solid area once. Only the eight leading columns need cells.
		solid := max(0, int(edge)-band+1)
		if solid > 0 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: float32(solid) * dx, H: r.H}, stSwitchOn, 0)
		}
		for col := solid; col < min(cols, solid+band); col++ {
			for row := range rows {
				if float32(col)+float32(bayer[row%4][col%4])*(band/16.0) < edge {
					p.Fill(ui.Rect{X: r.X + float32(col)*dx, Y: r.Y + float32(row)*dy, W: dx, H: dy}, stSwitchOn, 0)
				}
			}
		}
	})
}
