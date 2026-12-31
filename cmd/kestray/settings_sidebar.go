package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var navControl = s.Of(s.Width(28), s.Height(28), s.Radius(7), s.TextColor(stFaint),
	s.Hover(s.Background(stHover), s.TextColor(stInk)), s.Pressed(s.Background(stFillHover)),
	ui.Animate(stEase))

func navRow() s.Attr {
	c := ui.Current()
	return s.Of(s.Width(s.Fill), s.Height(33), s.Gap(0), s.Padding(0, 6), s.Radius(8), s.Justify(s.Start),
		s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(stHover)),
		s.When(func() bool { return c.Size().Get().Height < 500 }, s.Height(27)))
}

// A visit can also come from a page action or a folder-picker dismissal.
// Keep the history outside the sidebar so collapsing it doesn't reset it.
type settingsVisits struct {
	ids []string
	at  int
}

func (a *client) settingsHistory() *ui.Signal[settingsVisits] {
	history := ui.NewSignalFunc(settingsVisits{at: -1}, nil)
	ui.Watch(a.activeSection, func(id, _ string) {
		h := history.Peek()
		if h.at >= 0 && h.ids[h.at] == id {
			return
		}
		h.ids = append(h.ids[:h.at+1], id)
		h.at++
		history.Set(h)
	})
	return history
}

func (a *client) historyButton(history *ui.Signal[settingsVisits], step int, label string) {
	move := func(h settingsVisits) bool { return h.at+step >= 0 && h.at+step < len(h.ids) }
	ui.ButtonBase().Label(label).Tooltip(label).Style(navControl).
		Disabled(func() bool { return !move(history.Get()) }).
		OnClick(func() {
			h := history.Peek()
			if move(h) {
				h.at += step
				history.Set(h)
				a.selectSection(h.ids[h.at])
			}
		}).Children(func() {
		icon := ui.Icon(iconChevronRight).Style(s.FontSize(16))
		if step < 0 {
			icon.Style(s.Rotate(180))
		}
	})
}

type settingsSidebar struct {
	width     *ui.Animated
	narrow    func() bool
	collapsed *ui.Signal[bool]
	overlay   *ui.Signal[bool]
}

func newSettingsSidebar(c *ui.Context) *settingsSidebar {
	side := &settingsSidebar{
		narrow:    func() bool { return c.Size().Get().Width < 740 },
		collapsed: ui.NewSignal(false),
		overlay:   ui.NewSignal(false),
	}
	target := func() float32 {
		if side.expanded() {
			return sidebarWidth
		}
		return sidebarRail
	}
	side.width = ui.NewAnimated(ui.Untrack(target), ui.Animation{
		Duration: motionResize, Ease: motionEase,
	})
	ui.Watch(side.narrow, func(bool, bool) { side.overlay.Set(false) })
	ui.Watch(target, func(width, _ float32) { side.width.Set(width) })
	return side
}

func (side *settingsSidebar) expanded() bool {
	if side.narrow() {
		return side.overlay.Get()
	}
	return !side.collapsed.Get()
}

// At small widths, open over the page instead of squeezing its controls.
func (side *settingsSidebar) occupied() float32 {
	if side.narrow() {
		return sidebarInset + sidebarRail
	}
	return sidebarInset + side.width.Get()
}

func (side *settingsSidebar) toggleButton() {
	label := func() string {
		if side.expanded() {
			return "收起侧栏"
		}
		return "展开侧栏"
	}
	ui.ButtonBase().Label(label).Tooltip(label).Expanded(side.expanded).Style(navControl).
		OnClick(func() {
			if side.narrow() {
				side.overlay.Set(!side.overlay.Peek())
			} else {
				side.collapsed.Set(!side.collapsed.Peek())
			}
		}).Children(func() { ui.Icon(iconPanelLeft).Style(s.FontSize(16)) })
}

// Fade the labels before the rail gets too narrow to fit them. Icons stay
// mounted at the same x coordinate, including during a mid-flight reversal.
func (side *settingsSidebar) opacity() float32 {
	return min(1, max(0, (side.width.Get()-132)/100))
}

func (side *settingsSidebar) labelsVisible() bool { return side.opacity() > 0 }

func (side *settingsSidebar) details(content func()) {
	ui.Show(side.labelsVisible, func() {
		ui.Row().Style(line, flex, s.Padding(0, 3, 0, 9), s.Opacity(side.opacity), s.Overflow(s.Clip)).Children(content)
	})
}

func (a *client) sidebar(pages []settingsPage, side *settingsSidebar) {
	bar := ui.Current().TitleBar()
	top := func() float32 {
		// Keep the first icon anchored below the traffic lights.
		if side.narrow() {
			return max(toolbarHeight, bar.Get().Height) - sidebarInset
		}
		return sidebarInset + (1-side.opacity())*(max(toolbarHeight, bar.Get().Height)-2*sidebarInset)
	}
	ui.Show(side.overlay.Get, func() {
		ui.Shortcut(0, ui.KeyEscape, func() { side.overlay.Set(false) })
	})
	ui.Show(side.narrow, func() {
		ui.Box().Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(1), s.Background(s.RGBA(0, 0, 0, .09)),
			s.Opacity(func() float32 { return (side.width.Get() - sidebarRail) / (sidebarWidth - sidebarRail) }),
		).AccessHidden(true).PassThrough(func() bool { return !side.overlay.Get() }).
			OnClick(func() { side.overlay.Set(false) })
	})
	ui.Column().Style(s.Position(s.Absolute), s.Left(sidebarInset), s.Top(top), s.Bottom(sidebarInset), s.ZIndex(1),
		s.Width(side.width.Get), s.Radius(18), s.Background(stSide), s.Overflow(s.Clip),
		s.PaddingTop(func() float32 { return max(toolbarHeight, bar.Get().Height) - top() }),
	).Role(ui.RoleNavigation).Label("设置导航").Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.Height(0)).Children(func() {
			ui.Column().Style(s.Padding(0, 12, 14, 12)).Children(func() {
				a.workspaceMenu(side)
				ui.Column().Style(s.Gap(1), s.PaddingTop(8)).Children(func() {
					for _, p := range pages {
						a.navItem(p, side)
					}
				})
				ui.Show(func() bool { return side.width.Get() > 172 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Opacity(func() float32 {
						return (side.width.Get() - 172) / (sidebarWidth - 172)
					})).Children(a.sidebarProgress)
				})
			})
		})
	})
}

func (a *client) workspaceMenu(side *settingsSidebar) {
	open := ui.NewSignal(false)
	menu := ui.MenuBase(open)
	menu.Trigger.Label("Kestray").Tooltip("Kestray").Style(navRow(), s.Height(34), s.When(open.Get, s.Background(stHover))).Children(func() {
		ui.Box().Style(s.Width(18), s.NoShrink(true), s.Align(s.Center)).Children(brandIcon)
		side.details(func() {
			ui.Text("Kestray").Style(flex, stTitle, s.NoWrap(true))
			ui.Icon(iconChevronsUpDown).Style(s.FontSize(14), s.TextColor(stMuted))
		})
	})
	menu.Popup(func(panel ui.Element) {
		panel.Style(s.Width(218), s.Radius(12), s.Padding(5), s.Background(stCard),
			s.BorderWidth(1), s.BorderColor(stEdge), s.Shadow(s.BoxShadow{Y: 5, Blur: 18, Color: s.RGBA(0, 0, 0, 0.12)}))
		action := func(icon *ui.SVG, label func() string, key string, run func()) ui.Element {
			return menu.Item().Label(label).Style(line, s.Padding(0, 8), s.Height(31), s.Radius(6),
				s.Focused(s.Background(stSelect))).OnClick(run).Children(func() {
				settingIcon(icon, 16)
				ui.Text(label).Style(flex, s.FontSize(13), s.TextColor(stInk))
				ui.Text(modKeySymbol()+" "+key).Style(s.FontSize(12), s.TextColor(stMuted))
			})
		}
		action(iconSearch, func() string { return "打开搜索框" }, "K", a.showPopup)
		action(iconRotateCW, a.refreshLabel, "R", a.refresh).Disabled(a.working)
	})
}

func (a *client) enabledServices() int {
	n := 0
	if a.server.Get() != nil {
		n++
	}
	if a.ocr.Get() {
		n++
	}
	if a.speechEnabled.Get() {
		n++
	}
	return n
}

func (a *client) navItem(p settingsPage, side *settingsSidebar) {
	active := func() bool { return a.activeSection() == p.id }
	tooltip := func() string {
		if !side.expanded() {
			return p.label
		}
		return ""
	}
	btn := ui.ButtonBase().Label(p.label).Tooltip(tooltip).AccessSelected(active).
		Style(navRow(), s.When(active, s.Background(stCard), s.BorderColor(stEdge), stCardShadow, s.Hover(s.Background(stCard))),
			ui.Animate(stEase)).OnClick(func() {
		side.overlay.Set(false)
		a.selectSection(p.id)
	})
	btn.Children(func() {
		ui.Box().Style(s.Width(18), s.Height(18), s.NoShrink(true)).Children(func() {
			ui.Icon(p.icon).Style(s.FontSize(18), s.TextColor(stIcon), s.When(active, s.TextColor(stHeading)))
			if p.id == "ai" {
				// The expanded row already shows the enabled service count.
				ui.Show(func() bool { return !side.labelsVisible() && a.enabledServices() > 0 }, func() {
					ui.Box().Style(s.Position(s.Absolute), s.Top(-3), s.Right(-2), s.Width(6), s.Height(6),
						s.Radius(3), s.Background(stBlue), s.BorderWidth(1), s.BorderColor(stSide))
				})
			}
		})
		side.details(func() {
			ui.Text(p.label).Style(flex, s.FontSize(13), s.TextColor(stInk), s.NoWrap(true), s.When(active, s.FontWeight(s.Semibold)))
			switch p.id {
			case "disks":
				ui.Text(func() string { return formatIntComma(len(a.drives.Get())) }).Style(stNumber)
			case "scope":
				ui.Text(func() string {
					// Returning from the picker publishes a newly saved scope.
					a.choosing.Get()
					n := 0
					for _, path := range a.folders {
						if a.scope.Includes(path) || a.scope.Mixed(path) {
							n++
						}
					}
					for _, path := range customScopeFolders(a.scope, a.folders) {
						if a.scope.Includes(path) || a.scope.Mixed(path) {
							n++
						}
					}
					return formatIntComma(n)
				}).Style(stNumber).Tooltip("已选的索引目录")
			case "ai":
				ui.Text(func() string { return formatIntComma(a.enabledServices()) }).Style(stNumber,
					s.When(func() bool { return a.enabledServices() > 0 }, s.FontWeight(s.Medium), s.TextColor(stBlue))).Tooltip("已开启的搜索与识别功能数")
			}
		})
	})
}

func (a *client) sidebarProgress() {
	c := ui.Current()
	ui.Column().Style(s.PaddingTop(26), s.When(func() bool { return c.Size().Get().Height < 500 }, s.PaddingTop(13))).Children(func() {
		ui.Text("索引进度").Style(s.Padding(0, 10, 8, 8), s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(stFaint))
		a.eachStage(func(stage indexStage) {
			progress := func() stageProgress { return stage.progress(a) }
			ui.Row().Style(navRow(), s.Gap(10), s.Padding(0, 9, 0, 7)).Role(ui.RoleGroup).Tooltip(func() string { return progress().description() }).Children(func() {
				ring := ui.Box().Style(s.Width(16), s.Height(16), s.Rotate(-90))
				var current stageProgress
				// The arc creeps to a new share rather than jumping there.
				shown := ui.Spring(func() float32 { return progress().fraction() }, motionDrift)
				ui.Watch(progress, func(v, _ stageProgress) { current = v; ring.Repaint() })
				ui.Watch(shown.Get, func(float32, float32) { ring.Repaint() })
				ring.Draw(func(p *ui.Painter, r ui.Rect) {
					var circle ui.Path
					circle.Circle(r.X+r.W/2, r.Y+r.H/2, 6)
					p.StrokePath(&circle, 2, stIcon.Alpha(0.11))
					if n := shown.Peek(); n > 0 {
						tint := stGreen
						if current.useOrange() {
							tint = stOrange
						}
						p.StrokePath(circle.Trim(0, n), 2, tint)
					}
				})
				ui.Text(stage.label).Style(flex, s.FontSize(13), s.TextColor(stInk), s.SingleLine(true))
				ui.Text(func() string {
					m := progress()
					if !m.enabled {
						return "未开启"
					}
					if m.total == 0 {
						return "—"
					}
					if m.skipped > 0 && m.processed() == m.total {
						return fmt.Sprintf("跳过 %s 项", formatIntComma(m.skipped))
					}
					return fmt.Sprintf("%d%%", m.percent())
				}).Style(stNumber, s.FontSize(12), s.When(func() bool { return progress().useOrange() }, s.TextColor(stWarning), s.FontWeight(s.Medium)))
			})
		})
	})
}
