package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
	"kestray/internal/search"
)

type sizeLimitPreset struct {
	label string
	bytes int64
}

var (
	sizeLimitPresets = []sizeLimitPreset{
		{"默认", 0},
		{"1 MB", 1 << 20},
		{"10 MB", 10 << 20},
		{"50 MB", 50 << 20},
		{"100 MB", 100 << 20},
		{"500 MB", 500 << 20},
	}
	filterExtPresets = []string{".json", ".csv", ".log", ".xml", ".yaml", ".sql", ".tsv", ".jsonl"}
	sizeUnits        = []string{"KB", "MB", "GB"}

	stPillBg         = s.LightDark(s.RGBA(0, 0, 0, 0.045), s.RGBA(255, 255, 255, 0.08))
	stPillHover      = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.13))
	stPillEdge       = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.09))
	stPillActiveBg   = s.LightDark(s.RGBA(44, 91, 255, 0.11), s.RGBA(104, 166, 255, 0.18))
	stPillActiveEdge = s.LightDark(s.RGBA(44, 91, 255, 0.28), s.RGBA(104, 166, 255, 0.36))
	stPillActiveText = s.LightDark(s.Hex("#2451E6"), s.Hex("#89B8FF"))
)

func isPresetSizeLimit(bytes int64) bool {
	for _, preset := range sizeLimitPresets {
		if preset.bytes == bytes {
			return true
		}
	}
	return false
}

func splitSizeNumberUnit(bytes int64) (string, string) {
	if bytes <= 0 {
		return "", "MB"
	}
	const (
		kb = 1 << 10
		mb = 1 << 20
		gb = 1 << 30
	)
	switch {
	case bytes%gb == 0:
		return strconv.FormatInt(bytes/gb, 10), "GB"
	case bytes%mb == 0:
		return strconv.FormatInt(bytes/mb, 10), "MB"
	case bytes%kb == 0:
		return strconv.FormatInt(bytes/kb, 10), "KB"
	default:
		val := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", float64(bytes)/float64(kb)), "0"), ".")
		return val, "KB"
	}
}

func formatRuleChip(r search.ExtRule) string {
	if r.MaxBytes > 0 {
		return r.Ext + " > " + search.FormatSizeLimit(r.MaxBytes)
	}
	return r.Ext
}

func sortExtRules(rules []search.ExtRule) []search.ExtRule {
	out := slices.Clone(rules)
	slices.SortFunc(out, func(a, b search.ExtRule) int {
		return cmp.Compare(a.Ext, b.Ext)
	})
	return out
}

func (p *folderPicker) activeFilterCount() int {
	n := len(p.rules.Get())
	if p.customSize.Get() {
		if strings.TrimSpace(p.customNum.Get()) != "" {
			n++
		}
	} else if p.maxBytes.Get() > 0 {
		n++
	}
	return n
}

func (p *folderPicker) clearProblem() {
	if p.problem.Peek() != "" {
		p.problem.Set("")
	}
}

func (p *folderPicker) hasRule(ext string) bool {
	for _, r := range p.rules.Get() {
		if r.Ext == ext {
			return true
		}
	}
	return false
}

func (p *folderPicker) togglePresetExt(ext string) {
	p.clearProblem()
	cur := p.rules.Peek()
	for i, r := range cur {
		if r.Ext == ext {
			next := append(slices.Clone(cur[:i]), cur[i+1:]...)
			p.rules.Set(next)
			return
		}
	}
	next := append(slices.Clone(cur), search.ExtRule{Ext: ext})
	p.rules.Set(sortExtRules(next))
}

func (p *folderPicker) removeRule(ext string) {
	p.clearProblem()
	cur := p.rules.Peek()
	next := make([]search.ExtRule, 0, len(cur))
	for _, r := range cur {
		if r.Ext != ext {
			next = append(next, r)
		}
	}
	p.rules.Set(next)
}

func (p *folderPicker) addRule() {
	rawExt := strings.TrimSpace(p.addExt.Peek())
	if rawExt == "" {
		p.problem.Set(i18n.T("请先输入文件扩展名，例如 .json 或 pdf"))
		return
	}
	expr := rawExt
	if p.addHasSize.Peek() {
		num := strings.TrimSpace(p.addSizeNum.Peek())
		if num == "" {
			p.problem.Set(i18n.T("请输入大小上限数值，例如 500"))
			return
		}
		expr = rawExt + ">" + num + p.addSizeUnit.Peek()
	}
	parsed, err := search.ParseExtRules(expr)
	if err != nil {
		p.problem.Set(err.Error())
		return
	}
	merged := make(map[string]search.ExtRule, len(p.rules.Peek())+len(parsed))
	for _, r := range p.rules.Peek() {
		merged[r.Ext] = r
	}
	for _, r := range parsed {
		merged[r.Ext] = r
	}
	next := make([]search.ExtRule, 0, len(merged))
	for _, r := range merged {
		next = append(next, r)
	}
	p.rules.Set(sortExtRules(next))
	p.addExt.Set("")
	p.addSizeNum.Set("")
	p.clearProblem()
}

func (p *folderPicker) scopeTabs() {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		ui.Row().Style(
			line, s.Padding(3), s.Gap(2), s.Radius(9),
			s.Background(stSide), s.BorderWidth(1), s.BorderColor(stEdge),
		).Children(func() {
			tabBtn := func(id, label string, badge func() int) {
				active := func() bool { return p.tab.Get() == id }
				ui.ButtonBase().Label(label).AccessSelected(active).Disabled(p.saving).OnClick(func() {
					p.tab.Set(id)
				}).Style(
					line, s.Height(26), s.Padding(0, 12), s.Gap(6), s.Radius(6),
					s.BorderWidth(0), s.NoShrink(true),
					s.FontSize(12.5), s.FontWeight(s.Medium),
					s.Background(s.Transparent), s.TextColor(stSub),
					s.Hover(s.TextColor(stInk)),
					s.When(active, s.Background(stCard), stButtonShadow, s.TextColor(stInk), s.FontWeight(s.Semibold)),
					ui.Animate(stEase),
				).Children(func() {
					ui.Text(label).Style(s.NoWrap(true))
					if badge != nil {
						ui.Show(func() bool { return badge() > 0 }, func() {
							ui.Box().Style(
								s.MinWidth(17), s.Height(17), s.Padding(0, 5), s.Radius(999),
								s.Align(s.Center), s.Justify(s.Center),
								s.Background(stPillActiveBg),
							).Children(func() {
								ui.Text(func() string { return strconv.Itoa(badge()) }).Style(
									s.FontSize(10.5), s.FontWeight(s.Semibold), s.FontFeatures(`"tnum"`),
									s.TextColor(stPillActiveText), s.NoWrap(true),
								)
							})
						})
					}
				})
			}
			tabBtn("dirs", i18n.T("索引目录"), nil)
			tabBtn("filter", i18n.T("索引过滤"), p.activeFilterCount)
		})
	})
}

func (p *folderPicker) pillButton(label string, active func() bool, onClick func(), body func()) {
	ui.ButtonBase().Label(label).AccessSelected(active).Disabled(p.saving).OnClick(onClick).Style(
		line, s.Height(26), s.Padding(0, 10), s.Gap(4), s.Radius(999),
		s.BorderWidth(1), s.BorderColor(stPillEdge), s.NoShrink(true),
		s.FontSize(12), s.FontWeight(s.Medium),
		s.Background(stPillBg), s.TextColor(stSub),
		s.Hover(s.Background(stPillHover), s.TextColor(stInk)),
		s.When(active, s.Background(stPillActiveBg), s.BorderColor(stPillActiveEdge), s.TextColor(stPillActiveText), s.FontWeight(s.Semibold)),
		ui.Animate(stEase),
	).Children(body)
}

func (p *folderPicker) unitPicker(prefix string, target *ui.Signal[string]) {
	ui.Row().Style(
		line, s.Padding(2), s.Gap(2), s.Radius(7), s.NoShrink(true),
		s.Background(stSide), s.BorderWidth(1), s.BorderColor(stEdge),
	).Children(func() {
		for _, unit := range sizeUnits {
			u := unit
			active := func() bool { return target.Get() == u }
			ui.ButtonBase().Label(prefix+" "+u).AccessSelected(active).Disabled(p.saving).OnClick(func() {
				p.clearProblem()
				target.Set(u)
			}).Style(
				line, s.Height(24), s.Padding(0, 8), s.Radius(5), s.BorderWidth(0), s.NoShrink(true),
				s.FontSize(11.5), s.FontWeight(s.Medium),
				s.Background(s.Transparent), s.TextColor(stSub),
				s.Hover(s.TextColor(stInk)),
				s.When(active, s.Background(stCard), stButtonShadow, s.TextColor(stInk), s.FontWeight(s.Semibold)),
				ui.Animate(stEase),
			).Children(func() {
				ui.Text(u).Style(s.NoWrap(true))
			})
		}
	})
}

func (p *folderPicker) filterPanel(small func() bool) {
	ui.ScrollView().Style(s.Grow(1), s.Height(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.PaddingRight(2), s.PaddingBottom(2), s.When(small, s.Gap(8))).Children(func() {
			// Card 1: Global single-file size limit.
			card(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(11, 15), s.Gap(8), s.When(small, s.Padding(10, 12), s.Gap(8))).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
						ui.Text(i18n.T("单文件大小上限")).Style(stTitle, s.FontSize(13.5))
						ui.Text(i18n.T("超过此大小的文件仅索引文件名。选「默认」时，数据与代码上限 512 KB，纯文本 8 MB。")).Style(stDetail, s.FontSize(12))
					})
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
						for _, preset := range sizeLimitPresets {
							pr := preset
							active := func() bool { return !p.customSize.Get() && p.maxBytes.Get() == pr.bytes }
							p.pillButton(i18n.T(pr.label), active, func() {
								p.clearProblem()
								p.customSize.Set(false)
								p.maxBytes.Set(pr.bytes)
							}, func() {
								ui.Text(i18n.T(pr.label)).Style(s.NoWrap(true))
							})
						}
						customActive := p.customSize.Get
						p.pillButton(i18n.T("自定义"), customActive, func() {
							p.clearProblem()
							if !p.customSize.Peek() {
								if cur := p.maxBytes.Peek(); cur > 0 {
									num, unit := splitSizeNumberUnit(cur)
									p.customNum.Set(num)
									p.customUnit.Set(unit)
								}
								p.customSize.Set(true)
							}
						}, func() {
							ui.Text(i18n.T("自定义")).Style(s.NoWrap(true))
						})
					})
					ui.Show(p.customSize.Get, func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8), s.PaddingTop(2)).Children(func() {
							ui.Text(i18n.T("超过")).Style(s.FontSize(12.5), s.TextColor(stSub), s.NoWrap(true))
							ui.TextInput(p.customNum).Placeholder(i18n.T("如 200")).
								ReadOnly(p.saving).
								OnChange(p.clearProblem).
								OnSubmit(p.save).
								Label(i18n.T("自定义大小上限数值")).
								Style(stField, s.Width(96))
							p.unitPicker(i18n.T("上限单位"), p.customUnit)
							ui.Text(i18n.T("仅索引文件名")).Style(s.FontSize(12.5), s.TextColor(stSub), s.NoWrap(true))
						})
					})
				})
			})

			// Card 2: Excluded file types & per-extension size rules.
			hasRules := func() bool { return len(p.rules.Get()) > 0 }
			card(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(11, 15), s.Gap(8), s.When(small, s.Padding(10, 12), s.Gap(8))).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
						ui.Row().Style(line, s.Width(s.Fill), s.Gap(8)).Children(func() {
							ui.Text(i18n.T("排除的文件类型")).Style(flex, stTitle, s.FontSize(13.5))
							ui.Show(hasRules, func() {
								ui.Button(i18n.T("清空全部")).Style(stLink, s.Height(22), s.FontSize(12)).Disabled(p.saving).OnClick(func() {
									p.clearProblem()
									p.rules.Set(nil)
								})
							})
						})
						ui.Text(i18n.T("点击常见类型一键排除全文索引，或添加自定义扩展名与单类型大小阈值（仍可搜文件名）。")).Style(stDetail, s.FontSize(12))
					})

					// Preset quick-toggle pills.
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
						for _, ext := range filterExtPresets {
							e := ext
							active := func() bool { return p.hasRule(e) }
							p.pillButton(i18n.T("快捷过滤 ")+e, active, func() {
								p.togglePresetExt(e)
							}, func() {
								ui.Show(active, func() {
									ui.Icon(iconCheck).Style(s.FontSize(12), s.NoShrink(true))
								})
								ui.Text(e).Style(s.NoWrap(true))
							})
						}
					})

					divider()

					// Active rules chip list.
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text(i18n.T("已生效规则")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stSub))
						ui.Show(hasRules, func() {
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
								ui.For(p.rules, func(r search.ExtRule) string {
									return fmt.Sprintf("%s:%d", r.Ext, r.MaxBytes)
								}, func(r search.ExtRule) {
									label := formatRuleChip(r)
									ui.ButtonBase().Label(i18n.T("移除规则 ")+label).Disabled(p.saving).OnClick(func() {
										p.removeRule(r.Ext)
									}).Style(
										line, s.Height(24), s.Padding(0, 7, 0, 9), s.Gap(4), s.Radius(999),
										s.BorderWidth(1), s.BorderColor(stPillActiveEdge), s.NoShrink(true),
										s.Background(stPillActiveBg), s.TextColor(stPillActiveText),
										s.FontSize(12), s.FontWeight(s.Medium),
										s.Hover(s.BorderColor(stBlue)),
										ui.Animate(stEase),
									).Children(func() {
										ui.Text(label).Style(s.NoWrap(true))
										ui.Icon(iconX).Style(s.FontSize(12), s.NoShrink(true))
									})
								})
							})
						}, func() {
							ui.Text(i18n.T("暂未添加类型规则，当前按默认规则索引内容")).Style(s.FontSize(12), s.TextColor(stFaint))
						})
					})

					divider()

					// Visual composer for custom extension rules.
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text(i18n.T("添加自定义规则")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stSub))
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.TextInput(p.addExt).Placeholder(i18n.T("扩展名，如 .parquet")).
								ReadOnly(p.saving).
								OnChange(p.clearProblem).
								OnSubmit(p.addRule).
								Label(i18n.T("自定义扩展名")).
								Style(stField, s.Width(148), s.When(small, s.Width(124)))

							ui.Row().Style(
								line, s.Padding(2), s.Gap(2), s.Radius(7), s.NoShrink(true),
								s.Background(stSide), s.BorderWidth(1), s.BorderColor(stEdge),
							).Children(func() {
								modeBtn := func(label string, hasSize bool) {
									active := func() bool { return p.addHasSize.Get() == hasSize }
									ui.ButtonBase().Label(label).AccessSelected(active).Disabled(p.saving).OnClick(func() {
										p.clearProblem()
										p.addHasSize.Set(hasSize)
									}).Style(
										line, s.Height(24), s.Padding(0, 9), s.Radius(5), s.BorderWidth(0), s.NoShrink(true),
										s.FontSize(11.5), s.FontWeight(s.Medium),
										s.Background(s.Transparent), s.TextColor(stSub),
										s.Hover(s.TextColor(stInk)),
										s.When(active, s.Background(stCard), stButtonShadow, s.TextColor(stInk), s.FontWeight(s.Semibold)),
										ui.Animate(stEase),
									).Children(func() {
										ui.Text(label).Style(s.NoWrap(true))
									})
								}
								modeBtn(i18n.T("全部跳过"), false)
								modeBtn(i18n.T("超过大小"), true)
							})

							ui.Show(p.addHasSize.Get, func() {
								ui.Row().Style(line, s.Gap(6), s.NoShrink(true)).Children(func() {
									ui.TextInput(p.addSizeNum).Placeholder("500").
										ReadOnly(p.saving).
										OnChange(p.clearProblem).
										OnSubmit(p.addRule).
										Label(i18n.T("规则大小数值")).
										Style(stField, s.Width(76))
									p.unitPicker(i18n.T("规则单位"), p.addSizeUnit)
								})
							})

							ui.Button(i18n.T("添加规则")).Style(stButton, s.Height(30)).Disabled(p.saving).OnClick(p.addRule)
						})
					})
				})
			})
		})
	})
}
