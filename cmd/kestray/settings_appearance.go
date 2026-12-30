package main

import (
	"context"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
)

var appearances = []struct {
	mode  mygo.ThemeSource
	label string
	icon  *ui.SVG
}{
	{mygo.ThemeLight, "浅色模式", iconSun},
	{mygo.ThemeDark, "深色模式", iconMoon},
	{mygo.ThemeSystem, "跟随系统", iconMonitor},
}

// Override only the settings window. The launcher has its own HUD material.
func (a *client) settingsAppearance(c *ui.Context) *ui.Signal[mygo.ThemeSource] {
	initial := mygo.ThemeSystem
	if a.index != nil {
		saved, err := a.index.Appearance(a.ctx)
		if err != nil {
			a.notice.Set(i18n.T("无法读取外观设置 · ") + err.Error())
		} else if mode := mygo.ThemeSource(saved); mode == mygo.ThemeLight || mode == mygo.ThemeDark {
			initial = mode
		}
	}
	mode := ui.NewSignal(initial)
	light, dark := settingsThemes()
	var pending chan struct{}
	ui.Watch(mode.Get, func(next, prev mygo.ThemeSource) {
		switch next {
		case mygo.ThemeLight:
			c.SetTheme(light)
		case mygo.ThemeDark:
			c.SetTheme(dark)
		default:
			c.SetThemes(light, dark)
		}
		if a.settingsWin != nil {
			a.settingsWin.SetWindowButtonsTheme(next)
		}
		if prev == "" || a.index == nil {
			return
		}
		// Keep rapid keyboard selections in order even if the index is busy.
		before, done := pending, make(chan struct{})
		pending = done
		a.workers.Go(func() {
			defer close(done)
			if before != nil {
				<-before
			}
			if err := a.index.SetAppearance(context.WithoutCancel(a.ctx), string(next)); err != nil {
				a.post(a.ctx, func() { a.notice.Set(i18n.T("无法保存外观设置 · ") + err.Error()) })
			}
		})
	})
	return mode
}

const appearanceWidth = 96

func appearancePicker(c *ui.Context, mode *ui.Signal[mygo.ThemeSource]) {
	bar := c.TitleBar()
	ui.RadioGroup(func() {
		// One moving highlight keeps the selected mode visible in both themes.
		ui.Box().Style(s.Position(s.Absolute), s.Top(3), s.Left(3),
			s.Width(30), s.Height(24), s.Radius(7), s.Background(stCard), stCardShadow,
			s.X(func() float32 {
				for i, option := range appearances {
					if option.mode == mode.Get() {
						return 30 * float32(i)
					}
				}
				return 0
			}),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motionPress, Ease: motionEase}, Pose: true}),
		).PassThrough(true).AccessHidden(true)
		for _, option := range appearances {
			ui.RadioBase(mode, option.mode).Label(i18n.T(option.label)).Tooltip(i18n.T(option.label)).Style(
				s.Width(30), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Radius(7),
				s.TextColor(stSub), s.Hover(s.TextColor(stInk), s.Background(stHover)),
				s.Checked(s.TextColor(stHeading)), s.Pressed(s.Scale(.9)), ui.Animate(stEase),
			).Children(func() {
				ui.Icon(option.icon).Style(s.FontSize(16))
			})
		}
	}).Label(i18n.T("外观")).Style(
		s.Position(s.Absolute), s.Top(func() float32 { return (max(toolbarHeight, bar.Get().Height) - 30) / 2 }),
		s.Right(func() float32 { return max(20, bar.Get().Right+12) }),
		s.Direction(s.Horizontal), s.Width(appearanceWidth), s.Height(30), s.Padding(3), s.Gap(0),
		s.Radius(10), s.Background(stSide),
	)
}
