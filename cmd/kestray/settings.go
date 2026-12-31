package main

import (
	"runtime"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	contentWidth    = 880
	onboardingWidth = 600
	sidebarWidth    = 244
	sidebarRail     = 56
	sidebarInset    = 8
	toolbarHeight   = 56
)

type settingsPage struct {
	id, label string
	icon      *ui.SVG
}

const searchRecognitionLabel = "搜索与识别"

func (a *client) settingsPages() []settingsPage {
	pages := []settingsPage{
		{"overview", "概览", iconChartPie},
		{"disks", "磁盘", iconHardDrive},
	}
	if a.folders != nil || a.desktop {
		pages = append(pages, settingsPage{"scope", "索引范围", iconFolderOpen})
	}
	shortcutIcon := iconKeyboard
	if runtime.GOOS == "darwin" {
		shortcutIcon = iconCommand
	}
	pages = append(pages,
		settingsPage{"ai", searchRecognitionLabel, iconTextSearch},
		settingsPage{"launcher", "快捷键", shortcutIcon},
		settingsPage{"maintenance", "维护", iconWrench},
	)
	return pages
}

func (a *client) shortStatus() string {
	switch {
	case a.loading.Get() != "":
		return "正在准备语义搜索"
	case a.names.Get() != "":
		return "正在扫描文件"
	case a.content.Get() != "":
		return "正在读取文件内容"
	case a.vectors.Get() != "":
		return "正在整理语义搜索"
	case a.mediaStatus.Get() != "":
		return "正在识别图片和音视频"
	case a.scheduleWaiting.Get():
		return "计划更新 · " + a.schedule.Get().WindowLabel()
	case a.paused.Get():
		return "索引已暂停"
	case a.schedule.Get().Enabled:
		return "计划时段同步中"
	}
	return "自动同步中"
}

func (a *client) settingsView() {
	c := ui.Current()
	a.settingsCtx = c
	appearance := a.settingsAppearance(c)
	c.Root().Style(s.Background(stCanvas))
	keepScrollFluid(c, c.Root())
	ui.Watch(a.choosing.Get, func(choosing, _ bool) {
		if !choosing {
			a.scopeDraft = nil
		}
	})
	a.settingsBody(c, appearance)
}

func (a *client) settingsBody(c *ui.Context, appearance *ui.Signal[mygo.ThemeSource]) {
	if a.index != nil {
		a.startOnce()
	}
	ui.Shortcut(ui.Cmd, ui.KeyR, a.refresh)
	ui.Shortcut(ui.Cmd, ui.KeyK, a.showPopup)

	ui.Column().Style(fill).Children(func() {
		if a.access != nil {
			a.watchDiskAccess()
		}
		ui.Show(a.isFirstRunOnboarding, func() {
			ui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true),
				s.Height(func() float32 { return max(toolbarHeight, c.TitleBar().Get().Height) }),
				s.Align(s.Center), s.Justify(s.Center),
			).DragWindow()
			if a.access != nil {
				a.diskAccessBanner()
			}
			ui.Column().Style(s.Grow(1), s.Height(0)).Children(a.folderPicker)
		}, func() {
			a.workbenchView(c)
		})
		appearancePicker(c, appearance)
	})
}

// Use the same gutter for the title, rows and notices.
func settingsGutter(c *ui.Context) func() float32 {
	return func() float32 {
		w := c.Size().Get().Width
		switch {
		case w < 740:
			return 24
		case w < 880:
			return 32
		default:
			return 56
		}
	}
}

func (a *client) workbenchView(c *ui.Context) {
	pages := a.settingsPages()
	bar := c.TitleBar()
	gutter := settingsGutter(c)
	side := newSettingsSidebar(c)
	ui.Row().Style(fill, s.Align(s.Stretch)).Children(func() {
		a.settingsToolbar(c, pages, side)
		a.sidebar(pages, side)
		ui.Box().Style(s.Width(side.occupied), s.NoShrink(true))
		ui.Column().Style(flex, s.Width(0), s.Height(s.Fill),
			s.PaddingTop(func() float32 { return max(toolbarHeight, bar.Get().Height) }),
		).IgnoreInput(side.overlay.Get).AccessHidden(side.overlay.Get).Children(func() {
			if a.access != nil {
				ui.Show(func() bool {
					s := a.activeSection()
					return s != "overview" && s != "maintenance"
				}, a.diskAccessBanner)
			}
			a.noticeBanner()
			// Resizing changes only the navigation, never the folder draft.
			ui.Show(a.choosing, func() {
				ui.Column().Style(s.Grow(1), s.Height(0)).Children(a.folderPicker)
			}, func() {
				ui.DynamicOn(a.settingsTab.Get, func(tab string) {
					ui.ScrollView().Style(
						s.Grow(1), s.Height(0),
						s.Enter(s.Opacity(0.01), s.Y(6)),
						s.Exit(s.Opacity(0)),
						ui.Animate(motionIn),
					).Children(func() {
						ui.Column().Style(
							s.Width(s.Fill), s.Align(s.Center), s.PaddingTop(31), s.PaddingBottom(38),
							s.PaddingLeft(gutter), s.PaddingRight(gutter),
							s.When(func() bool { return side.narrow() || c.Size().Get().Height < 560 }, s.PaddingTop(10)),
						).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth), s.Gap(32)).Children(func() {
								switch tab {
								case "disks":
									a.disksPage()
								case "maintenance":
									a.maintenancePage()
								case "launcher":
									a.launcherPage()
								case "ai":
									a.aiPage(c)
								default:
									a.overviewPage(c)
								}
							})
						})
					})
				})
			})
		})
	})
}

func (a *client) settingsToolbar(c *ui.Context, pages []settingsPage, side *settingsSidebar) {
	bar := c.TitleBar()
	gutter := settingsGutter(c)
	left := func() float32 { return max(22, bar.Get().Left+12) }
	history := a.settingsHistory()
	date := ui.NewSignal("")
	var cancel func()
	var update func()
	update = func() {
		now := time.Now()
		date.Set(now.Format("1月2日") + " 星期" + string([]rune("日一二三四五六")[now.Weekday()]))
		next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
		cancel = c.After(next.Sub(now), update)
	}
	update()
	ui.OnCleanup(func() { cancel() })
	// Window controls and history stay put while the title follows the page.
	ui.Row().Style(line, s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.ZIndex(2),
		s.Height(func() float32 { return max(toolbarHeight, bar.Get().Height) }),
		s.PaddingLeft(left), s.Gap(2),
		s.PaddingRight(func() float32 { return max(20, bar.Get().Right+12) + appearanceWidth + 12 }),
	).DragWindow().Children(func() {
		side.toggleButton()
		a.historyButton(history, -1, "后退")
		a.historyButton(history, 1, "前进")
		ui.Box().Style(s.Width(func() float32 {
			start := side.occupied()
			title := start + max(gutter(), (c.Size().Get().Width-start-contentWidth)/2)
			return max(12, title-left()-92)
		}))
		ui.Text(func() string {
			for _, page := range pages {
				if page.id == a.activeSection() {
					return page.label
				}
			}
			return pages[0].label
		}).Role(ui.RoleHeading).Style(s.FontSize(13.5), s.TextColor(stHeading), s.FontWeight(s.Semibold), s.NoWrap(true))
		ui.Show(func() bool { return !side.narrow() }, func() {
			ui.Text(date).Style(s.PaddingLeft(8), s.FontSize(13), s.TextColor(stFaint), s.SingleLine(true))
		})
	})
}

func (a *client) noticeBanner() {
	ui.Show(func() bool { return a.notice.Get() != "" }, func() {
		bannerFrame(a.bannerWidth, func() {
			ui.Text(a.notice).Style(flex, stDetail, s.Width(0), s.SingleLine(true)).Tooltip(a.notice)
			closeButton("关闭提示", func() { a.notice.Set("") })
		})
	})
}

// bannerWidth matches a banner to the page under it.
func (a *client) bannerWidth() float32 {
	if a.isFirstRunOnboarding() {
		return onboardingWidth
	}
	return contentWidth
}

// bannerFrame lines a banner up with the page under it.
func bannerFrame(width func() float32, body func()) {
	gutter := settingsGutter(ui.Current())
	ui.Column().Style(
		s.Width(s.Fill), s.Align(s.Center), s.NoShrink(true),
		s.PaddingTop(4), s.PaddingBottom(4), s.PaddingLeft(gutter), s.PaddingRight(gutter),
	).Children(func() {
		ui.Row().Style(
			line, s.Width(s.Fill), s.Gap(10),
			s.MaxWidth(width),
			s.Padding(8, 8, 8, 12), s.Radius(10),
			s.Background(stSide),
			s.Enter(s.Opacity(0.01), s.Y(-4)),
			s.Exit(s.Opacity(0)),
			ui.Animate(motionIn),
		).Children(body)
	})
}

// Keep mygo's macOS CADisplayLink warm briefly during active scrolling so
// precise scroll events arriving just after a vsync tick do not trigger a
// pause/unpause cycle that drops to half refresh rate. Clean ticks without
// dirty state return before layout, paint, or GPU presentation.
func keepScrollFluid(c *ui.Context, el ui.Element) {
	var warmUntil time.Time
	loop := ui.OnFrame(func(f ui.Frame) bool {
		return f.Now.Before(warmUntil)
	})
	loop.Stop()
	el.OnScroll(func(ui.ScrollEvent) bool {
		warmUntil = c.Now().Add(300 * time.Millisecond)
		loop.Start()
		return false
	})
}

func closeButton(label string, fn func()) {
	ui.Button("").Label(label).Tooltip(label).Style(
		s.Width(24), s.Height(24), s.Padding(0), s.Radius(6), s.BorderWidth(0), s.NoShrink(true),
		s.Background(s.Transparent), s.TextColor(stSub),
		s.Hover(s.Background(stFill), s.TextColor(stInk)),
		ui.Animate(stEase),
	).OnClick(fn).Children(func() {
		ui.Icon(iconX).Style(s.FontSize(14))
	})
}
