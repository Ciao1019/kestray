package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/search"
)

type sizeLimitPreset struct {
	label string
	bytes int64
}

type fileTypeGroup struct {
	label string
	exts  []string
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
	fileTypeGroups   = []fileTypeGroup{
		{"Word", []string{".docx"}},
		{"Excel", []string{".xlsx"}},
		{"PPT", []string{".pptx"}},
		{"PDF", []string{".pdf"}},
		{"Markdown / 文本", []string{".md", ".mdx", ".markdown", ".txt"}},
		{"电子书", []string{".epub"}},
		{"图片 OCR", []string{".png", ".jpg", ".jpeg", ".webp", ".heic", ".bmp", ".tif", ".tiff"}},
		{"音频", []string{".mp3", ".wav", ".m4a", ".flac", ".ogg", ".aac", ".opus", ".wma"}},
		{"视频", []string{".mp4", ".mov", ".mkv", ".avi", ".webm", ".m4v"}},
		{"代码与数据", []string{".json", ".csv", ".yaml", ".yml", ".xml", ".sql", ".log", ".go", ".py", ".js", ".ts", ".rs"}},
	}
	commonOfficeExts = []string{".docx", ".xlsx", ".pptx", ".pdf", ".md", ".mdx", ".markdown", ".txt"}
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
	if p.filterMode.Get() == search.FilterModeInclude {
		n = len(p.includeExts.Get())
	}
	if p.customSize.Get() {
		if strings.TrimSpace(p.customNum.Get()) != "" {
			n++
		}
	} else if p.maxBytes.Get() > 0 {
		n++
	}
	return n
}

func (p *folderPicker) scheduleBadge() int {
	if p.schedEnabled.Get() {
		return 1
	}
	return 0
}

func (p *folderPicker) groupAllIncluded(g fileTypeGroup) bool {
	cur := p.includeExts.Get()
	for _, ext := range g.exts {
		if !slices.Contains(cur, ext) {
			return false
		}
	}
	return len(g.exts) > 0
}

func (p *folderPicker) toggleIncludeGroup(g fileTypeGroup) {
	p.clearProblem()
	cur := p.includeExts.Peek()
	allPresent := true
	for _, ext := range g.exts {
		if !slices.Contains(cur, ext) {
			allPresent = false
			break
		}
	}
	if allPresent {
		next := make([]string, 0, len(cur))
		for _, ext := range cur {
			if !slices.Contains(g.exts, ext) {
				next = append(next, ext)
			}
		}
		p.includeExts.Set(next)
		return
	}
	seen := make(map[string]bool, len(cur)+len(g.exts))
	next := make([]string, 0, len(cur)+len(g.exts))
	for _, ext := range cur {
		if !seen[ext] {
			seen[ext] = true
			next = append(next, ext)
		}
	}
	for _, ext := range g.exts {
		if !seen[ext] {
			seen[ext] = true
			next = append(next, ext)
		}
	}
	slices.Sort(next)
	p.includeExts.Set(next)
}

func (p *folderPicker) removeIncludeExt(ext string) {
	p.clearProblem()
	cur := p.includeExts.Peek()
	next := make([]string, 0, len(cur))
	for _, existing := range cur {
		if existing != ext {
			next = append(next, existing)
		}
	}
	p.includeExts.Set(next)
}

func (p *folderPicker) addIncludeRule() {
	raw := strings.TrimSpace(p.addIncludeExt.Peek())
	if raw == "" {
		p.problem.Set("请先输入文件扩展名，例如 .docx 或 .xlsx")
		return
	}
	parsed, err := search.ParseIncludeExts(raw)
	if err != nil {
		p.problem.Set(err.Error())
		return
	}
	cur := p.includeExts.Peek()
	seen := make(map[string]bool, len(cur)+len(parsed))
	next := make([]string, 0, len(cur)+len(parsed))
	for _, ext := range cur {
		if !seen[ext] {
			seen[ext] = true
			next = append(next, ext)
		}
	}
	for _, ext := range parsed {
		if !seen[ext] {
			seen[ext] = true
			next = append(next, ext)
		}
	}
	slices.Sort(next)
	p.includeExts.Set(next)
	p.addIncludeExt.Set("")
	p.clearProblem()
}

func (p *folderPicker) applyCommonOfficeExts() {
	p.clearProblem()
	next := slices.Clone(commonOfficeExts)
	slices.Sort(next)
	p.includeExts.Set(next)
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
		p.problem.Set("请先输入文件扩展名，例如 .json 或 pdf")
		return
	}
	expr := rawExt
	if p.addHasSize.Peek() {
		num := strings.TrimSpace(p.addSizeNum.Peek())
		if num == "" {
			p.problem.Set("请输入大小上限数值，例如 500")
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
			tabBtn("dirs", "索引目录", nil)
			tabBtn("filter", "索引过滤", p.activeFilterCount)
			tabBtn("schedule", "计划更新", p.scheduleBadge)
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
						ui.Text("单文件大小上限").Style(stTitle, s.FontSize(13.5))
						ui.Text("超过此大小的文件仅索引文件名。选「默认」时，数据与代码上限 512 KB，纯文本 8 MB。").Style(stDetail, s.FontSize(12))
					})
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
						for _, preset := range sizeLimitPresets {
							pr := preset
							active := func() bool { return !p.customSize.Get() && p.maxBytes.Get() == pr.bytes }
							p.pillButton(pr.label, active, func() {
								p.clearProblem()
								p.customSize.Set(false)
								p.maxBytes.Set(pr.bytes)
							}, func() {
								ui.Text(pr.label).Style(s.NoWrap(true))
							})
						}
						customActive := p.customSize.Get
						p.pillButton("自定义", customActive, func() {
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
							ui.Text("自定义").Style(s.NoWrap(true))
						})
					})
					ui.Show(p.customSize.Get, func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8), s.PaddingTop(2)).Children(func() {
							ui.Text("超过").Style(s.FontSize(12.5), s.TextColor(stSub), s.NoWrap(true))
							ui.TextInput(p.customNum).Placeholder("如 200").
								ReadOnly(p.saving).
								OnChange(p.clearProblem).
								OnSubmit(p.save).
								Label("自定义大小上限数值").
								Style(stField, s.Width(96))
							p.unitPicker("上限单位", p.customUnit)
							ui.Text("仅索引文件名").Style(s.FontSize(12.5), s.TextColor(stSub), s.NoWrap(true))
						})
					})
				})
			})

			// Card 2: File type rules (exclude blacklist or include whitelist).
			isInclude := func() bool { return p.filterMode.Get() == search.FilterModeInclude }
			hasRules := func() bool { return len(p.rules.Get()) > 0 }
			hasIncludes := func() bool { return len(p.includeExts.Get()) > 0 }
			card(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(11, 15), s.Gap(8), s.When(small, s.Padding(10, 12), s.Gap(8))).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Row().Style(line, s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
							ui.Text("文件类型过滤").Style(flex, stTitle, s.FontSize(13.5))
							ui.Row().Style(
								line, s.Padding(2), s.Gap(2), s.Radius(7), s.NoShrink(true),
								s.Background(stSide), s.BorderWidth(1), s.BorderColor(stEdge),
							).Children(func() {
								modeBtn := func(mode, label string) {
									active := func() bool { return p.filterMode.Get() == mode }
									ui.ButtonBase().Label(label).AccessSelected(active).Disabled(p.saving).OnClick(func() {
										p.clearProblem()
										p.filterMode.Set(mode)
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
								modeBtn(search.FilterModeExclude, "排除指定类型")
								modeBtn(search.FilterModeInclude, "仅索引指定类型")
							})
						})
						ui.Show(isInclude, func() {
							ui.Row().Style(line, s.Width(s.Fill), s.Gap(8)).Children(func() {
								ui.Text("仅对勾选或添加的类型建立正文、OCR 与语义索引，其余文件仍可搜文件名。").Style(flex, stDetail, s.FontSize(12))
								ui.Button("常用办公").Style(stLink, s.Height(22), s.FontSize(12)).Disabled(p.saving).OnClick(p.applyCommonOfficeExts)
								ui.Show(hasIncludes, func() {
									ui.Button("清空全部").Style(stLink, s.Height(22), s.FontSize(12)).Disabled(p.saving).OnClick(func() {
										p.clearProblem()
										p.includeExts.Set(nil)
									})
								})
							})
						}, func() {
							ui.Row().Style(line, s.Width(s.Fill), s.Gap(8)).Children(func() {
								ui.Text("点击常见类型一键排除全文索引，或添加自定义扩展名与单类型大小阈值（仍可搜文件名）。").Style(flex, stDetail, s.FontSize(12))
								ui.Show(hasRules, func() {
									ui.Button("清空全部").Style(stLink, s.Height(22), s.FontSize(12)).Disabled(p.saving).OnClick(func() {
										p.clearProblem()
										p.rules.Set(nil)
									})
								})
							})
						})
					})

					ui.Show(isInclude, func() {
						// Category quick-toggle pills (Word, Excel, PPT, PDF, etc.).
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
							for _, grp := range fileTypeGroups {
								g := grp
								active := func() bool { return p.groupAllIncluded(g) }
								p.pillButton(g.label, active, func() {
									p.toggleIncludeGroup(g)
								}, func() {
									ui.Show(active, func() {
										ui.Icon(iconCheck).Style(s.FontSize(12), s.NoShrink(true))
									})
									ui.Text(g.label).Style(s.NoWrap(true))
								})
							}
						})

						divider()

						// Active include extensions chip list.
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Text("已选择索引的类型").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stSub))
							ui.Show(hasIncludes, func() {
								ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
									ui.For(p.includeExts, func(ext string) string {
										return ext
									}, func(ext string) {
										ui.ButtonBase().Label("移除类型 "+ext).Disabled(p.saving).OnClick(func() {
											p.removeIncludeExt(ext)
										}).Style(
											line, s.Height(24), s.Padding(0, 7, 0, 9), s.Gap(4), s.Radius(999),
											s.BorderWidth(1), s.BorderColor(stPillActiveEdge), s.NoShrink(true),
											s.Background(stPillActiveBg), s.TextColor(stPillActiveText),
											s.FontSize(12), s.FontWeight(s.Medium),
											s.Hover(s.BorderColor(stBlue)),
											ui.Animate(stEase),
										).Children(func() {
											ui.Text(ext).Style(s.NoWrap(true))
											ui.Icon(iconX).Style(s.FontSize(12), s.NoShrink(true))
										})
									})
								})
							}, func() {
								ui.Text("暂未选择文件类型，请点击上方分类或手动添加扩展名").Style(s.FontSize(12), s.TextColor(stFaint))
							})
						})

						divider()

						// Custom extension input for include mode.
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Text("添加自定义扩展名").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stSub))
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.TextInput(p.addIncludeExt).Placeholder("扩展名，如 .docx, .java").
									ReadOnly(p.saving).
									OnChange(p.clearProblem).
									OnSubmit(p.addIncludeRule).
									Label("添加索引扩展名").
									Style(stField, s.Width(200), s.When(small, s.Width(150)))
								ui.Button("添加类型").Style(stButton, s.Height(30)).Disabled(p.saving).OnClick(p.addIncludeRule)
							})
							ui.Text("Word 对应 .docx、Excel 对应 .xlsx、PPT 对应 .pptx；其余文件仍可按文件名搜索。").Style(stDetail, s.FontSize(11.5))
						})
					}, func() {
						// Preset quick-toggle pills.
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
							for _, ext := range filterExtPresets {
								e := ext
								active := func() bool { return p.hasRule(e) }
								p.pillButton("快捷过滤 "+e, active, func() {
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
							ui.Text("已生效规则").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stSub))
							ui.Show(hasRules, func() {
								ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
									ui.For(p.rules, func(r search.ExtRule) string {
										return fmt.Sprintf("%s:%d", r.Ext, r.MaxBytes)
									}, func(r search.ExtRule) {
										label := formatRuleChip(r)
										ui.ButtonBase().Label("移除规则 "+label).Disabled(p.saving).OnClick(func() {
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
								ui.Text("暂未添加类型规则，当前按默认规则索引内容").Style(s.FontSize(12), s.TextColor(stFaint))
							})
						})

						divider()

						// Visual composer for custom extension rules.
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Text("添加自定义规则").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stSub))
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.TextInput(p.addExt).Placeholder("扩展名，如 .parquet").
									ReadOnly(p.saving).
									OnChange(p.clearProblem).
									OnSubmit(p.addRule).
									Label("自定义扩展名").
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
									modeBtn("全部跳过", false)
									modeBtn("超过大小", true)
								})

								ui.Show(p.addHasSize.Get, func() {
									ui.Row().Style(line, s.Gap(6), s.NoShrink(true)).Children(func() {
										ui.TextInput(p.addSizeNum).Placeholder("500").
											ReadOnly(p.saving).
											OnChange(p.clearProblem).
											OnSubmit(p.addRule).
											Label("规则大小数值").
											Style(stField, s.Width(76))
										p.unitPicker("规则单位", p.addSizeUnit)
									})
								})

								ui.Button("添加规则").Style(stButton, s.Height(30)).Disabled(p.saving).OnClick(p.addRule)
							})
						})
					})
				})
			})
		})
	})
}
