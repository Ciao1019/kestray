package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/search"
)

type schedulePreset struct {
	label       string
	startMinute int
	endMinute   int
}

var schedulePresets = []schedulePreset{
	{"夜间 22:00 - 06:00", 22 * 60, 6 * 60},
	{"凌晨 00:00 - 06:00", 0, 6 * 60},
	{"午休 12:00 - 14:00", 12 * 60, 14 * 60},
	{"晚间 20:00 - 23:00", 20 * 60, 23 * 60},
}

func (p *folderPicker) schedulePreviewText() string {
	startMin, err := search.ParseClockTime(p.schedStart.Get())
	if err != nil {
		return "请输入有效的开始时间（格式 HH:MM）"
	}
	endMin, err := search.ParseClockTime(p.schedEnd.Get())
	if err != nil {
		return "请输入有效的结束时间（格式 HH:MM）"
	}
	sched := search.UpdateSchedule{
		Enabled:     true,
		StartMinute: startMin,
		EndMinute:   endMin,
	}
	if err := sched.Validate(); err != nil {
		return err.Error()
	}
	now := p.app.currentTime()
	if sched.Contains(now) {
		return "每天 " + sched.WindowLabel() + " 自动更新 · 当前处于计划时段内，保存后立即同步"
	}
	return "每天 " + sched.WindowLabel() + " 自动更新 · 当前不在计划时段内，将在下一个时段开始时自动更新"
}

func (p *folderPicker) schedulePanel(small func() bool) {
	ui.ScrollView().Style(s.Grow(1), s.Height(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.PaddingRight(2), s.PaddingBottom(2), s.When(small, s.Gap(8))).Children(func() {
			// Card 1: Update mode selector.
			card(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(11, 15), s.Gap(8), s.When(small, s.Padding(10, 12), s.Gap(6))).Children(func() {
					ui.Text("索引更新方式").Style(stTitle, s.FontSize(13.5))
					modeOption := func(title, desc string, scheduled bool) {
						active := func() bool { return p.schedEnabled.Get() == scheduled }
						ui.ButtonBase().Label(title).AccessSelected(active).Disabled(p.saving).OnClick(func() {
							p.clearProblem()
							p.schedEnabled.Set(scheduled)
						}).Style(
							line, s.Width(s.Fill), s.Padding(10, 12), s.Gap(12), s.Radius(9),
							s.BorderWidth(1), s.BorderColor(stHair), s.Background(s.Transparent),
							s.Hover(s.Background(stHover)),
							s.When(active, s.Background(stPillActiveBg), s.BorderColor(stPillActiveEdge)),
							ui.Animate(stEase),
						).Children(func() {
							ui.Box().Style(
								s.Width(16), s.Height(16), s.Radius(8), s.NoShrink(true),
								s.BorderWidth(1.5), s.BorderColor(stButtonEdge),
								s.Align(s.Center), s.Justify(s.Center),
								s.When(active, s.BorderColor(stBlue)),
							).Children(func() {
								ui.Show(active, func() {
									ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(stBlue))
								})
							})
							ui.Column().Style(flex, s.Width(0), s.Gap(2)).Children(func() {
								ui.Text(title).Style(stTitle, s.FontSize(13))
								ui.Text(desc).Style(stDetail, s.FontSize(12))
							})
						})
					}
					modeOption("实时自动更新", "监听文件变动并及时更新索引，搜索结果始终保持最新。", false)
					modeOption("计划时段更新", "仅在选定时间段内自动扫描与更新索引，非计划时段暂停后台任务以节省资源。", true)
				})
			})

			// Card 2: Time window settings (only visible in scheduled mode).
			ui.Show(p.schedEnabled.Get, func() {
				card(func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(11, 15), s.Gap(10), s.When(small, s.Padding(10, 12), s.Gap(8))).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
							ui.Text("计划更新时间段").Style(stTitle, s.FontSize(13.5))
							ui.Text("支持跨零点设置（如 22:00 - 06:00）。使用 24 小时制 HH:MM 格式。").Style(stDetail, s.FontSize(12))
						})

						// Preset window pills.
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
							for _, pr := range schedulePresets {
								preset := pr
								startStr := search.FormatClockTime(preset.startMinute)
								endStr := search.FormatClockTime(preset.endMinute)
								active := func() bool {
									sMin, sErr := search.ParseClockTime(p.schedStart.Get())
									eMin, eErr := search.ParseClockTime(p.schedEnd.Get())
									return sErr == nil && eErr == nil && sMin == preset.startMinute && eMin == preset.endMinute
								}
								p.pillButton(preset.label, active, func() {
									p.clearProblem()
									p.schedStart.Set(startStr)
									p.schedEnd.Set(endStr)
								}, func() {
									ui.Show(active, func() {
										ui.Icon(iconCheck).Style(s.FontSize(12), s.NoShrink(true))
									})
									ui.Text(preset.label).Style(s.NoWrap(true))
								})
							}
						})

						divider()

						// Custom HH:MM inputs.
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(10)).Children(func() {
							ui.Row().Style(line, s.Gap(6), s.NoShrink(true)).Children(func() {
								ui.Text("开始时间").Style(s.FontSize(12.5), s.TextColor(stSub), s.NoWrap(true))
								ui.TextInput(p.schedStart).Placeholder("22:00").
									ReadOnly(p.saving).
									OnChange(p.clearProblem).
									OnSubmit(p.save).
									Label("计划开始时间").
									Style(stField, s.Width(86), s.FontFeatures(`"tnum"`))
							})
							ui.Text("至").Style(s.FontSize(12.5), s.TextColor(stFaint), s.NoWrap(true))
							ui.Row().Style(line, s.Gap(6), s.NoShrink(true)).Children(func() {
								ui.Text("结束时间").Style(s.FontSize(12.5), s.TextColor(stSub), s.NoWrap(true))
								ui.TextInput(p.schedEnd).Placeholder("06:00").
									ReadOnly(p.saving).
									OnChange(p.clearProblem).
									OnSubmit(p.save).
									Label("计划结束时间").
									Style(stField, s.Width(86), s.FontFeatures(`"tnum"`))
							})
						})

						ui.Column().Style(
							s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Gap(2),
							s.Background(stSide),
						).Children(func() {
							ui.Text(p.schedulePreviewText).Style(s.FontSize(12), s.TextColor(stInk), s.FontFeatures(`"tnum"`))
							ui.Text("非计划时段内，已有索引仍可随时搜索，你也可以随时点击「刷新索引」手动更新一次。").Style(stDetail, s.FontSize(11.5))
						})
					})
				})
			})
		})
	})
}
