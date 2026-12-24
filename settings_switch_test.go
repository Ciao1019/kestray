package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSettingsSwitchMotion(t *testing.T) {
	on, disabled := ui.NewSignal(false), ui.NewSignal(false)
	tt := ui.NewTester(func() {
		toggle("开关", on, disabled, func() { on.Set(!on.Peek()) })
	}, 80, 48)
	defer tt.Close()
	tt.SetScale(2)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "开关")
	if !ok || sw.Checked {
		t.Fatal(sw)
	}
	center := sw.Bounds.Center()
	// Count the white thumb and the blue track along the horizontal center.
	sample := func() (white, blue int) {
		img := tt.Image()
		for x := int(center.X*2) - 44; x < int(center.X*2)+44; x++ {
			c := img.RGBAAt(x, int(center.Y*2))
			if c.R > 240 && c.G > 240 && c.B > 240 {
				white++
			}
			if int(c.B)-int(c.R) > 90 {
				blue++
			}
		}
		return
	}
	rest, _ := sample()
	tt.Press(center, 0)
	tt.Advance(140 * time.Millisecond)
	held, blue := sample()
	if on.Peek() || held <= rest || blue != 0 {
		t.Fatal("press should stretch the thumb without switching", rest, held, blue)
	}
	tt.Release(center)
	tt.Advance(50 * time.Millisecond)
	if w, b := sample(); !on.Peek() || w <= held || b != 0 {
		t.Fatal("thumb should stretch across the track before the fill", w, b)
	}
	tt.Advance(220 * time.Millisecond)
	_, partial := sample()
	if partial == 0 {
		t.Fatal("missing pixel fill")
	}
	tt.ClickAt(center)
	tt.Advance(time.Second)
	if w, b := sample(); on.Peek() || b != 0 || w != rest {
		t.Fatal("reversing the wipe left a stale switch", w, b)
	}

	// A quick second activation during the delay must cancel the pending fill.
	tt.ClickAt(center)
	tt.Advance(60 * time.Millisecond)
	tt.ClickAt(center)
	tt.Advance(time.Second)
	if w, b := sample(); on.Peek() || b != 0 || w != rest {
		t.Fatal("a cancelled fill restarted", w, b)
	}

	tt.SetDark(true)
	tt.SetReduceMotion(true)
	if err := tt.Focus("开关"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySpace)
	if w, b := sample(); !on.Peek() || w != rest || b <= partial {
		t.Fatal("reduced motion should immediately show the checked state", w, b)
	}
	disabled.Set(true)
	tt.Frame()
	tt.ClickAt(center)
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, "开关"); !ok || !sw.Checked || !sw.Disabled || !on.Peek() {
		t.Fatal("disabled switch changed or lost its accessibility state", sw)
	}
}
