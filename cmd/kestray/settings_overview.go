package main

import (
	"fmt"
	"image"
	"math"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
)

// The rings, chart and rows all use the same live counters. Keep a disabled
// pipeline distinct from one that currently has no files to process.
type stageProgress struct {
	done, total, skipped int
	enabled              bool
}

// A skipped file is finished for this pass but hasn't been indexed successfully.
func (p stageProgress) processed() int { return min(p.total, max(0, p.done+p.skipped)) }

func (p stageProgress) fraction() float32 {
	if !p.enabled {
		return 0
	}
	return float32(ratio(p.processed(), p.total))
}

func (p stageProgress) percent() int { return 100 * p.processed() / max(1, p.total) }

func (p stageProgress) useOrange() bool {
	return p.enabled && p.total > 0 && (p.skipped > 0 || p.percent() < 90)
}

func (p stageProgress) counts() string {
	if !p.enabled {
		return i18n.T("未开启")
	}
	if p.total == 0 {
		return i18n.T("暂无文件")
	}
	return fmt.Sprintf("%s / %s", formatIntComma(p.processed()), formatIntComma(p.total))
}

func (p stageProgress) description() string {
	if p.enabled && p.skipped > 0 {
		return fmt.Sprintf(i18n.T("%s · 跳过 %s 项"), p.counts(), formatIntComma(p.skipped))
	}
	return p.counts()
}

type indexStage struct {
	label, short, hint string
	icon               *ui.SVG
	progress           func(*client) stageProgress
}

func (a *client) textProgress() stageProgress {
	t := a.totals.Get()
	return stageProgress{done: t.Read, total: t.Texts, enabled: true}
}

var indexStages = []indexStage{
	{"文档与图片文字", "正文", "读取文档、PDF 和图片里的文字内容", iconScanText, (*client).textProgress},
	{"语义搜索", "语义", "忘了原话也能按意思找文档、图片和录音", iconBrainCircuit, func(a *client) stageProgress {
		t := a.totals.Get()
		return stageProgress{done: t.Encoded, total: t.Eligible, skipped: t.SkippedVectors, enabled: a.server.Get() != nil}
	}},
	{"音频转写", "音频", "把录音和音乐里的说话声、歌词转成可搜文字", iconAudioLines, func(a *client) stageProgress {
		t := a.totals.Get()
		return stageProgress{done: t.Audio - t.PendingSpeech, total: t.Audio, skipped: t.SkippedSpeech, enabled: a.speechEnabled.Get()}
	}},
	{"视频字幕", "字幕", "识别视频画面里的文字和自带字幕", iconClosedCaption, func(a *client) stageProgress {
		t := a.totals.Get()
		return stageProgress{done: t.Videos - t.PendingScreen, total: t.Videos, skipped: t.SkippedScreen, enabled: a.ocr.Get()}
	}},
}

// Subtitle work only exists for a library containing videos. Rebuild rows
// only when this changes, never on each indexing progress report.
func (a *client) stageCount() int {
	if a.totals.Get().Videos == 0 {
		return len(indexStages) - 1
	}
	return len(indexStages)
}

func (a *client) eachStage(row func(indexStage)) {
	ui.DynamicOn(a.stageCount, func(n int) {
		for _, stage := range indexStages[:n] {
			row(stage)
		}
	})
}

var (
	ovCardSurface  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#212124"))
	ovCardFooterBg = s.LightDark(s.Hex("#F7F7F8"), s.Hex("#1B1B1D"))
	ovSubtleBg     = s.LightDark(s.Hex("#FAFAFA"), s.Hex("#1C1C1E"))
	ovCardEdge     = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.085))
	ovBlueBar      = s.LightDark(s.RGBA(47, 116, 234, 0.11), s.RGBA(106, 164, 255, 0.16))
	ovGreenSoft    = s.LightDark(s.RGBA(46, 170, 87, 0.11), s.RGBA(106, 216, 134, 0.14))
	ovGreenText    = s.LightDark(s.Hex("#1C7C3D"), s.Hex("#7EE097"))
	ovOrangeSoft   = s.LightDark(s.RGBA(233, 98, 30, 0.11), s.RGBA(255, 154, 99, 0.15))
	ovStageColors  = []s.Color{
		s.LightDark(s.Hex("#2F74EA"), s.Hex("#5C9AFF")), // 正文：蓝
		s.LightDark(s.Hex("#7C4DFF"), s.Hex("#A78BFA")), // 语义：紫
		s.LightDark(s.Hex("#E9621E"), s.Hex("#FF9A63")), // 音频：橙
		s.LightDark(s.Hex("#0F9D8A"), s.Hex("#34D3BA")), // 字幕：青
	}
	ovStageWeights = []int{56, 28, 16, 10}
	ovPillBtn      = s.Of(
		stButton, s.Height(32), s.Padding(0, 13), s.Radius(16),
		s.Pressed(s.Background(stButtonPress), s.Scale(0.98)),
	)
	ovPillBtnSm = s.Of(
		stButton, s.Height(28), s.Padding(0, 11), s.Radius(14), s.FontSize(12),
		s.Pressed(s.Background(stButtonPress), s.Scale(0.98)),
	)
)

func ovStageColor(idx int) s.Color {
	if idx >= 0 && idx < len(ovStageColors) {
		return ovStageColors[idx]
	}
	return stBlue
}

func ovStageIndex(stage indexStage) int {
	for i, st := range indexStages {
		if st.label == stage.label {
			return i
		}
	}
	return 0
}

func ovCard(body func()) {
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(14), s.Overflow(s.Clip),
		s.Background(ovCardSurface), s.BorderWidth(1), s.BorderColor(ovCardEdge),
	).Children(body)
}

func ovPill(label string, bg, fg s.Color) {
	ui.Row().Style(
		s.Align(s.Center), s.Height(22), s.Padding(0, 8), s.Radius(11),
		s.Background(bg), s.NoShrink(true),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(fg), s.NoWrap(true))
	})
}

func (a *client) overviewHasChart() bool {
	t := a.totals.Get()
	return t.Texts+t.Audio+t.Videos+t.Eligible > 0
}

func (a *client) overviewPage(c *ui.Context) {
	a.ovChartCard(c)
	if a.access != nil {
		ui.Show(func() bool { return !a.access.granted() }, a.ovPermissionCard)
	}
	a.ovProcessingSection(c)
	a.ovDisksCard()
	if a.access != nil {
		ui.Show(a.access.granted, a.ovPermissionCard)
	}
	a.ovMaintenanceCard()
}

type ovStageSnap struct {
	idx    int
	frac   float32
	on     bool
	weight int
}

func (a *client) ovChartCard(c *ui.Context) {
	hovered := ui.NewSignal(-1)
	compact := func() bool { return c.Size().Get().Height < 500 || c.Size().Get().Width < 660 }
	ovCard(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(18, 20, 16, 20), s.Gap(16),
			s.When(compact, s.Padding(12, 14, 10, 14), s.Gap(10)),
		).Children(func() {
			// Card top row: title + status pill + segmented chart switch + rescan button
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
				ui.Column().Style(flex, s.MinWidth(180), s.Gap(4)).Children(func() {
					ui.Row().Style(line, s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Text(i18n.T("索引构成与进度")).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(stHeading), s.NoWrap(true))
						ui.Row().Style(
							s.Align(s.Center), s.Gap(6), s.Height(22), s.Padding(0, 9), s.Radius(11),
							s.Background(stFill), s.NoShrink(true),
						).Children(func() {
							ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.NoShrink(true),
								s.Background(func() s.Color {
									if a.paused.Get() {
										return stOrange
									}
									if a.working() || a.loading.Get() != "" {
										return stBlue
									}
									return stGreen
								}))
							ui.Text(a.shortStatus).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stInk), s.NoWrap(true))
						})
					})
					ui.Text(func() string {
						t := a.totals.Get()
						head := fmt.Sprintf(i18n.T("可搜索条目 %s"), formatIntComma(t.Entries))
						if m := a.loading.Get(); m != "" {
							return head + " · " + m
						}
						if m := a.names.Get(); m != "" {
							return head + " · " + m
						}
						return fmt.Sprintf(i18n.T("%s · 已处理 %s 项正文"), head, formatIntComma(t.Read))
					}).Style(s.FontSize(12.5), s.FontFeatures(`"tnum"`), s.TextColor(stMuted), s.SingleLine(true)).TooltipTruncated()
				})
				ui.Row().Style(line, s.Gap(8), s.NoShrink(true)).Children(func() {
					ui.Button(i18n.T("重新扫描")).Style(ovPillBtnSm).Disabled(a.working).OnClick(a.refresh)
				})
			})

			ui.Show(func() bool {
				return (a.working() || a.loading.Get() != "") && (a.fraction() >= 0 || !c.Preferences().ReduceMotion)
			}, func() {
				progressBar(a.fraction, i18n.T("本机索引总体进度"))
			})
			ui.Show(func() bool { return a.failed.Get() > 0 || a.denied.Get() > 0 }, func() {
				ui.Text(func() string {
					return fmt.Sprintf(i18n.T("%d 项无访问权限，%d 次处理失败"), a.denied.Get(), a.failed.Get())
				}).Style(stDetail, s.TextColor(stWarning))
			})

			ui.Show(a.overviewHasChart, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(14), s.When(compact, s.Gap(8))).Children(func() {
					// Chart area
					a.ovPixelBar(hovered, compact)

					// Interactive legend tiles (monochrome icons + small colored series dot)
					ui.Show(func() bool { return !compact() }, func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true)).Children(func() {
							a.eachStage(func(stage indexStage) {
								idx := ovStageIndex(stage)
								progress := func() stageProgress { return stage.progress(a) }
								ui.Row().Style(
									flex, s.MinWidth(116), s.Align(s.Center), s.Gap(8),
									s.Padding(8, 10), s.Radius(10),
									s.Background(ovSubtleBg), s.BorderWidth(1), s.BorderColor(stHair),
									s.When(func() bool { return hovered.Get() >= 0 && hovered.Get() != idx }, s.Opacity(0.42)),
									s.When(func() bool { return hovered.Get() == idx }, s.BorderColor(ovStageColor(idx).Alpha(0.55))),
									ui.Animate(stEase),
								).OnHover(func(in bool) {
									if in {
										hovered.Set(idx)
									} else if hovered.Peek() == idx {
										hovered.Set(-1)
									}
								}).Tooltip(func() string { return i18n.T(stage.label) + " · " + progress().description() }).Children(func() {
									settingIcon(stage.icon, 14)
									ui.Column().Style(flex, s.Width(0), s.Gap(1)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
											ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
												s.Background(func() s.Color {
													if progress().enabled {
														return ovStageColor(idx)
													}
													return stFaint
												}))
											ui.Text(i18n.T(stage.short)).Style(s.FontSize(12), s.TextColor(stMuted), s.NoWrap(true))
										})
										ui.Text(func() string {
											p := progress()
											if !p.enabled {
												return i18n.T("未开启")
											}
											return fmt.Sprintf("%d%%", p.percent())
										}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.FontFeatures(`"tnum"`), s.TextColor(stHeading), s.NoWrap(true))
									})
								})
							})
						})
					})
				})
			})
		})

		// Integrated card footer bar
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Padding(11, 20), s.Wrap(true),
			s.When(compact, s.Padding(8, 14)),
			s.Background(ovCardFooterBg), s.BorderWidth(1, 0, 0, 0), s.BorderColor(stHair),
		).Children(func() {
			settingIcon(iconDatabase, 14)
			ui.Text(func() string {
				if a.paused.Get() {
					return i18n.T("索引已暂停 · 点击上方继续索引以恢复自动同步")
				}
				return fmt.Sprintf(i18n.T("索引库共收录 %s 条记录 · 定期压缩可释放多余空间"), formatIntComma(a.totals.Get().Entries))
			}).Style(flex, s.MinWidth(200), s.FontSize(12.5), s.FontFeatures(`"tnum"`), s.TextColor(stMuted), s.SingleLine(true)).TooltipTruncated()
			if a.index != nil {
				ui.Button(func() string {
					if a.compacting.Get() {
						return i18n.T("正在压缩…")
					}
					return i18n.T("压缩优化")
				}).Style(ovPillBtnSm).Disabled(func() bool { return a.working() || a.compacting.Get() }).OnClick(a.compactIndex)
			}
		})
	})
}

func (a *client) ovCaptureStageSnaps() []ovStageSnap {
	n := a.stageCount()
	out := make([]ovStageSnap, 0, n)
	for i := range n {
		p := indexStages[i].progress(a)
		w := ovStageWeights[i]
		out = append(out, ovStageSnap{idx: i, frac: p.fraction(), on: p.enabled, weight: w})
	}
	return out
}

func ovPaintDot(img *image.NRGBA, x0, y0, x1, y1 int, r, g, b, a uint8) {
	if a == 0 {
		return
	}
	bounds := img.Bounds()
	x0 = max(x0, bounds.Min.X)
	y0 = max(y0, bounds.Min.Y)
	x1 = min(x1, bounds.Max.X)
	y1 = min(y1, bounds.Max.Y)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	round := x1-x0 >= 5 && y1-y0 >= 5
	for y := y0; y < y1; y++ {
		off := (y - bounds.Min.Y) * img.Stride
		for x := x0; x < x1; x++ {
			if round && (y == y0 || y == y1-1) && (x == x0 || x == x1-1) {
				continue
			}
			i := off + (x-bounds.Min.X)*4
			img.Pix[i] = r
			img.Pix[i+1] = g
			img.Pix[i+2] = b
			img.Pix[i+3] = a
		}
	}
}

func (a *client) ovPixelBar(hovered *ui.Signal[int], compact func() bool) {
	box := ui.Box().Style(s.Width(s.Fill), s.Height(56), s.When(compact, s.Height(40))).Role(ui.RoleImage).Label(i18n.T("索引构成点阵进度图"))
	var snap []ovStageSnap
	var hoveredSnap = -1
	type segRegion struct {
		idx  int
		x, w float32
	}
	type ovBarKey struct {
		w, h    int
		dark    bool
		hovered int
		n       int
		stages  [4]ovStageSnap
	}
	var (
		regions []segRegion
		lastKey ovBarKey
		img     *image.NRGBA
		bmp     *ui.Bitmap
	)
	// Each stage's share creeps to its new value instead of jumping there,
	// so the dithered edge moves across the dots rather than teleporting.
	eased := make([]*ui.Animated, len(indexStages))
	for i := range eased {
		idx := i
		eased[i] = ui.Spring(func() float32 { return indexStages[idx].progress(a).fraction() }, motionDrift)
	}
	ui.Effect(func() {
		snap = a.ovCaptureStageSnaps()
		for i := range snap {
			if i < len(eased) {
				snap[i].frac = eased[i].Get()
			}
		}
		hoveredSnap = hovered.Get()
		box.Repaint()
	})
	box.OnPointerMove(func(x, _ float32) {
		found := -1
		for _, rg := range regions {
			if x >= rg.x && x <= rg.x+rg.w {
				found = rg.idx
				break
			}
		}
		if found != hovered.Peek() {
			hovered.Set(found)
		}
	}).OnHover(func(in bool) {
		if !in && hovered.Peek() != -1 {
			hovered.Set(-1)
		}
	})
	bayer := [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W < 40 || len(snap) == 0 {
			return
		}
		theme := p.Theme()
		dark := theme.Dark
		segBg := s.RGBA(0, 0, 0, 0.028)
		dotOff := s.RGBA(0, 0, 0, 0.075)
		borderOff := s.RGBA(0, 0, 0, 0.10)
		if dark {
			segBg = s.RGBA(255, 255, 255, 0.035)
			dotOff = s.RGBA(255, 255, 255, 0.08)
			borderOff = s.RGBA(255, 255, 255, 0.10)
		}
		const (
			totalCap = 120
			gap      = float32(4)
			cell     = float32(5)
			pad      = float32(1.5)
		)
		availW := r.W - gap*float32(len(snap))
		scale := max(float32(1), p.Scale())
		pw := max(1, int(math.Round(float64(r.W*scale))))
		ph := max(1, int(math.Round(float64(r.H*scale))))

		var key ovBarKey
		key.w, key.h, key.dark, key.hovered, key.n = pw, ph, dark, hoveredSnap, len(snap)
		for i := range min(len(snap), len(key.stages)) {
			key.stages[i] = snap[i]
		}

		// Compute segment layout & draw rounded segment backgrounds first.
		type segDraw struct {
			st    ovStageSnap
			rect  ui.Rect
			bc    s.Color
			bw    float32
			local float32
		}
		curX := r.X
		regions = regions[:0]
		draws := make([]segDraw, 0, len(snap))
		for _, st := range snap {
			sw := max(28, availW*(float32(st.weight)/totalCap))
			dim := hoveredSnap >= 0 && hoveredSnap != st.idx
			alphaMul := float32(1)
			if dim {
				alphaMul = 0.25
			}
			segRect := ui.Rect{X: curX, Y: r.Y + 1, W: sw, H: r.H - 2}
			p.Fill(segRect, segBg, 8)
			bc := borderOff.Alpha(alphaMul * 0.6)
			bw := float32(1)
			if st.on {
				bc = ovStageColor(st.idx).Alpha(alphaMul * 0.55)
			}
			if hoveredSnap == st.idx {
				bw = 1.5
			}
			local := curX - r.X
			draws = append(draws, segDraw{st: st, rect: segRect, bc: bc, bw: bw, local: local})
			regions = append(regions, segRegion{idx: st.idx, x: local, w: sw})
			curX += sw + gap
		}
		remW := (r.X + r.W) - curX
		remLocal := curX - r.X
		if remW > 12 {
			p.Fill(ui.Rect{X: curX, Y: r.Y + 1, W: remW, H: r.H - 2}, segBg, 8)
		}

		// Rasterize the Bayer pixel dots into a cached Retina bitmap; scrolling
		// then blits a single image instead of ~1,200 rounded-rect ops per frame.
		if bmp == nil || key != lastKey {
			resized := img == nil || img.Bounds().Dx() != pw || img.Bounds().Dy() != ph
			if resized {
				img = image.NewNRGBA(image.Rect(0, 0, pw, ph))
			} else {
				clear(img.Pix)
			}
			offBase := theme.Resolve(dotOff)
			for _, d := range draws {
				dim := hoveredSnap >= 0 && hoveredSnap != d.st.idx
				alphaMul := float32(1)
				if dim {
					alphaMul = 0.25
				}
				base := theme.Resolve(ovStageColor(d.st.idx))
				cols := int((d.rect.W - 8) / cell)
				rows := int((r.H - 10) / cell)
				offA := uint8(math.Round(float64(offBase.A) * float64(alphaMul*0.8)))
				for row := range rows {
					for col := range cols {
						tx := d.local + 4 + float32(col)*cell
						ty := 5 + float32(row)*cell
						x0 := int(math.Round(float64(tx * scale)))
						y0 := int(math.Round(float64(ty * scale)))
						x1 := int(math.Round(float64((tx + cell - pad) * scale)))
						y1 := int(math.Round(float64((ty + cell - pad) * scale)))
						pos := (float32(col) + 0.5) / max(1, float32(cols))
						thresh := float32(bayer[row%4][col%4]) / 16.0
						active := d.st.on && (pos <= d.st.frac-0.08 || (pos <= d.st.frac+0.06 && thresh > (pos-(d.st.frac-0.08))/0.14))
						if active {
							dist := float32(row) - float32(rows)/2
							if dist < 0 {
								dist = -dist
							}
							a := alphaMul * (0.48 + 0.52*(1-dist/(float32(rows)*0.75)))
							ovPaintDot(img, x0, y0, x1, y1, base.R, base.G, base.B, uint8(math.Round(float64(base.A)*float64(a))))
						} else {
							ovPaintDot(img, x0, y0, x1, y1, offBase.R, offBase.G, offBase.B, offA)
						}
					}
				}
			}
			if remW > 12 {
				cols := int((remW - 8) / cell)
				rows := int((r.H - 10) / cell)
				offA := uint8(math.Round(float64(offBase.A) * 0.7))
				for row := range rows {
					for col := range cols {
						tx := remLocal + 4 + float32(col)*cell
						ty := 5 + float32(row)*cell
						x0 := int(math.Round(float64(tx * scale)))
						y0 := int(math.Round(float64(ty * scale)))
						x1 := int(math.Round(float64((tx + cell - pad) * scale)))
						y1 := int(math.Round(float64((ty + cell - pad) * scale)))
						ovPaintDot(img, x0, y0, x1, y1, offBase.R, offBase.G, offBase.B, offA)
					}
				}
			}
			if resized || bmp == nil {
				bmp = ui.NewBitmap(img)
			} else {
				bmp.Update(img)
			}
			lastKey = key
		}
		p.Image(bmp, r, ui.FillBox)
		for _, d := range draws {
			p.Border(d.rect, d.bc, d.bw, 8)
		}
		if remW > 12 {
			p.Border(ui.Rect{X: curX, Y: r.Y + 1, W: remW, H: r.H - 2}, borderOff, 1, 8)
		}
	})
}

func (a *client) ovProcessingSection(c *ui.Context) {
	wide := func() bool { return c.Size().Get().Width >= 700 }
	narrow := func() bool { return c.Size().Get().Width < 600 }
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		sectionHeading(i18n.T("内容处理"), a.stageCount, func() {
			ui.Show(a.working, func() {
				ui.Button(i18n.T("暂停索引")).Style(ovPillBtn, s.When(narrow, ovPillBtnSm)).OnClick(a.pause)
			}, func() {
				ui.Show(a.paused.Get, func() {
					ui.Button(i18n.T("继续索引")).Style(ovPillBtn, s.When(narrow, ovPillBtnSm)).OnClick(a.refresh)
				})
			})
		})
		ovCard(func() {
			ui.Show(wide, func() {
				ui.Row().Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(9, 16),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(stHair),
				).Children(func() {
					ui.Text(i18n.T("处理管道")).Style(flex, s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stFaint))
					ui.Text(i18n.T("完成进度")).Style(s.Width(96), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stFaint))
					ui.Text(i18n.T("已处理")).Style(s.Width(156), s.NoShrink(true), s.TextAlign(s.End), s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stFaint))
					ui.Text(i18n.T("占比")).Style(s.Width(68), s.NoShrink(true), s.TextAlign(s.End), s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stFaint))
				})
			})
			a.eachStage(func(stage indexStage) {
				idx := ovStageIndex(stage)
				progress := func() stageProgress { return stage.progress(a) }
				if idx > 0 {
					divider()
				}
				detail := func() string {
					if p := progress(); p.enabled && p.skipped > 0 {
						return fmt.Sprintf(i18n.T("已完成 %s 项，跳过 %s 项，刷新可重试"), formatIntComma(p.done), formatIntComma(p.skipped))
					}
					if stage.icon == iconBrainCircuit && a.server.Get() != nil {
						return i18n.T("已开启 · 可按意思搜索文档、图片和录音")
					}
					return i18n.T(stage.hint)
				}
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(10, 16), s.MinHeight(50)).Tooltip(detail).Children(func() {
					itemIcon(stage.icon)
					ui.Row().Style(flex, s.Width(0), line, s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Text(i18n.T(stage.label)).Style(stTitle, s.SingleLine(true)).TooltipTruncated()
						ui.Show(func() bool { return !progress().enabled }, func() {
							ovPill(i18n.T("未开启"), stFill, stSub)
						})
						ui.Show(func() bool { return progress().enabled && progress().skipped > 0 }, func() {
							ui.Row().Style(
								s.Align(s.Center), s.Height(20), s.Padding(0, 7), s.Radius(10),
								s.Background(ovOrangeSoft), s.NoShrink(true),
							).Children(func() {
								ui.Text(func() string {
									return fmt.Sprintf(i18n.T("跳过 %s 项"), formatIntComma(progress().skipped))
								}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(stWarning), s.NoWrap(true))
							})
						})
					})
					ui.Show(wide, func() {
						ui.Box().Style(s.Width(96), s.Height(6), s.Radius(3), s.Overflow(s.Clip), s.Background(stTrack), s.NoShrink(true)).Children(func() {
							ui.Box().Style(
								s.Height(s.Fill), s.Radius(3),
								s.Background(ovStageColor(idx)),
								s.Width(func() float32 { return 96 * progress().fraction() }),
								s.When(func() bool { return !progress().enabled || progress().fraction() == 0 }, s.Background(s.Transparent)),
							)
						})
					})
					ui.Show(func() bool { return !progress().enabled }, func() {
						ui.Show(wide, func() {
							ui.Text("—").Style(stNumber, s.Width(156), s.NoShrink(true), s.TextAlign(s.End), s.TextColor(stFaint))
						})
						ui.Button(func() string {
							if stage.icon == iconBrainCircuit && a.loading.Get() != "" {
								return i18n.T("查看进度")
							}
							return i18n.T("去开启")
						}).Style(ovPillBtnSm, s.MinWidth(68)).OnClick(func() { a.selectSection("ai") })
					}, func() {
						ui.Text(func() string {
							if a.names.Get() != "" {
								return fmt.Sprintf(i18n.T("已处理 %s 项"), formatIntComma(progress().processed()))
							}
							return progress().counts()
						}).Style(stNumber, s.When(wide, s.Width(156), s.NoShrink(true)), s.SingleLine(true), s.TextAlign(s.End)).TooltipTruncated()
						ui.Show(func() bool { return a.names.Get() == "" && progress().total > 0 }, func() {
							ui.Text(func() string { return fmt.Sprintf("%d%%", progress().percent()) }).
								Style(stNumber, s.When(wide, s.Width(68), s.NoShrink(true)), s.TextAlign(s.End), s.FontWeight(s.Semibold), s.TextColor(stHeading))
						}, func() {
							ui.Show(wide, func() {
								ui.Text("—").Style(stNumber, s.Width(68), s.NoShrink(true), s.TextAlign(s.End), s.TextColor(stFaint))
							})
						})
					})
				})
			})
		})
		ui.Show(func() bool { return a.names.Get() != "" || (a.server.Get() != nil && a.totals.Get().Refining > 0) }, func() {
			footnote(func() string {
				t := a.totals.Get()
				if n := t.Refining - t.SkippedRefining; n > 0 && a.server.Get() != nil {
					if t.Audio+t.Videos > 0 {
						return fmt.Sprintf(i18n.T("还有 %d 个文件正在后台整理，完成后即可按意思搜索。"), n)
					}
					return fmt.Sprintf(i18n.T("已有 %d 个长文档可先搜索部分内容，其余部分正在后台继续整理。"), n)
				}
				if t.SkippedRefining > 0 && a.server.Get() != nil {
					return fmt.Sprintf(i18n.T("%d 个文件仅部分内容可按意思搜索，刷新索引可重试。"), t.SkippedRefining)
				}
				return i18n.T("正在后台检查文件夹变化，已收录的文件随时可以搜。")
			}).Style(s.PaddingLeft(2))
		})
	})
}

func (a *client) ovDisksCard() {
	var adjust func()
	if a.folders != nil {
		adjust = func() {
			ui.ButtonBase().Label(i18n.T("调整范围")).Style(stLink, s.Gap(3)).
				OnClick(func() { a.selectSection("scope") }).
				Children(func() {
					ui.Text(i18n.T("调整范围"))
					ui.Icon(iconChevronRight).Style(s.FontSize(14))
				})
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		sectionHeading(i18n.T("磁盘"), func() int { return len(a.drives.Get()) }, adjust)
		ovCard(func() {
			ui.Dynamic(func() {
				drives := a.drives.Get()
				if len(drives) == 0 {
					footnote(i18n.T("尚未发现可用磁盘")).Style(s.Padding(16, 18))
					return
				}
				maxFiles := 1
				for _, d := range drives {
					if d.Files > maxFiles {
						maxFiles = d.Files
					}
				}
				for i, d := range drives {
					if i > 0 {
						divider()
					}
					title, path, icon := filepath.Base(d.Path), d.Path, iconHardDrive
					if d.Path == "/" {
						title, path, icon = i18n.T("启动磁盘"), i18n.T("系统所在的磁盘"), iconLaptopMinimal
					} else if title == string(filepath.Separator) {
						title = d.Path
					}
					share := float32(d.Files) / float32(maxFiles)
					row := ui.Row().Style(
						s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Padding(12, 16), s.MinHeight(56),
					).Tooltip(d.Path)
					row.Draw(func(p *ui.Painter, r ui.Rect) {
						if share <= 0 {
							return
						}
						w := max(12, (r.W-12)*share)
						p.Fill(ui.Rect{X: r.X + 6, Y: r.Y + 6, W: w, H: r.H - 12}, ovBlueBar, 9)
					})
					row.Children(func() {
						settingIcon(icon, 16)
						ui.Column().Style(flex, s.Width(0), s.Gap(1)).Children(func() {
							ui.Text(title).Style(stTitle, s.SingleLine(true))
							ui.Text(middleTruncatePath(path, 52)).Style(s.FontSize(12), s.TextColor(stMuted), s.SingleLine(true))
						})
						ui.Text(fmt.Sprintf(i18n.T("%s 项"), formatIntComma(d.Files))).Style(stNumber, s.FontWeight(s.Medium), s.TextColor(stHeading))
					})
				}
			})
		})
	})
}

func (a *client) ovPermissionCard() {
	ovCard(func() {
		ui.Show(a.access.granted, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(14, 16)).Children(func() {
				itemIcon(iconShieldCheck)
				ui.Column().Style(flex, s.Width(0), s.Gap(2)).Children(func() {
					ui.Row().Style(line, s.Gap(8)).Children(func() {
						ui.Text(i18n.T("完全磁盘访问权限")).Style(stTitle)
						ovPill(i18n.T("已开启"), ovGreenSoft, ovGreenText)
					})
					ui.Text(i18n.T("已开启完全磁盘访问权限，系统文件和缓存目录会自动跳过。")).Style(stDetail)
				})
			})
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(14, 16), s.Wrap(true)).Children(func() {
				itemIcon(iconShield)
				ui.Column().Style(flex, s.MinWidth(200), s.Gap(2)).Children(func() {
					ui.Text(i18n.T("完全磁盘访问权限")).Style(stTitle)
					ui.Text(i18n.T("开启后可以搜索桌面、文稿、下载等系统保护文件夹里的文件。")).Style(stDetail)
				})
				ui.Button(i18n.T("打开隐私设置")).Style(ovPillBtnSm).OnClick(a.requestDiskAccess)
			})
		})
	})
}

func (a *client) ovMaintenanceCard() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		sectionHeading(i18n.T("维护"), nil, nil)
		ovCard(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(14, 16)).Children(func() {
				itemIcon(iconRotateCW)
				ui.Column().Style(flex, s.Width(0), s.Gap(2)).Children(func() {
					ui.Text(i18n.T("刷新索引")).Style(stTitle)
					ui.Text(fmt.Sprintf(i18n.T("重新扫描一遍文件夹，补齐可能漏掉的新文件（%s R）"), modKeySymbol())).Style(stDetail)
				})
				ui.Button(i18n.T("立即刷新")).Style(ovPillBtnSm).Disabled(a.working).OnClick(a.refresh)
			})
		})
	})
}

func (a *client) disksPage() {
	pageHeader(i18n.T("在线磁盘"), i18n.T("插上移动硬盘会自动加入搜索，拔掉后会自动隐藏。"))
	a.volumeList()
}

func (a *client) volumeList() {
	var adjust func()
	if a.folders != nil {
		adjust = func() {
			ui.Button(i18n.T("调整范围")).Style(stLink).OnClick(func() { a.selectSection("scope") })
		}
	}
	section(i18n.T("磁盘"), func() int { return len(a.drives.Get()) }, adjust, func() {
		ui.Dynamic(func() {
			drives := a.drives.Get()
			if len(drives) == 0 {
				footnote(i18n.T("尚未发现可用磁盘")).Style(s.Padding(16, 0))
				return
			}
			for _, d := range drives {
				title, path, icon := filepath.Base(d.Path), d.Path, iconHardDrive
				if d.Path == "/" {
					title, path, icon = i18n.T("启动磁盘"), i18n.T("系统所在的磁盘"), iconLaptopMinimal
				} else if title == string(filepath.Separator) {
					title = d.Path
				}
				settingRow(icon, title, func() string { return middleTruncatePath(path, 52) }, func() {
					ui.Text(fmt.Sprintf(i18n.T("%s 项"), formatIntComma(d.Files))).Style(stNumber).Tooltip(d.Path)
				})
			}
		})
	})
}

func (a *client) permissionRow() {
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.Show(a.access.granted, func() {
			settingRow(iconShieldCheck, i18n.T("完全磁盘访问权限"), func() string {
				return i18n.T("已开启完全磁盘访问权限，系统文件和缓存目录会自动跳过。")
			}, func() {
				ui.Text(i18n.T("已开启")).Style(stNumber)
			})
		}, func() {
			settingRow(iconShield, i18n.T("完全磁盘访问权限"), func() string {
				return i18n.T("开启后可以搜索桌面、文稿、下载等系统保护文件夹里的文件。")
			}, func() {
				ui.Button(i18n.T("打开隐私设置")).Style(stButton).OnClick(a.requestDiskAccess)
			})
		})
	})
}

func (a *client) maintenancePage() {
	pageHeader(i18n.T("索引维护"), i18n.T("新增或修改的文件会自动更新；如果没搜到最新文件，可以手动刷新一下。"))
	a.maintenanceActions()
	a.updateSection()
	if a.access != nil {
		section(i18n.T("权限"), nil, nil, a.permissionRow)
	}
}

func (a *client) maintenanceActions() {
	section(i18n.T("维护"), nil, nil, func() {
		settingRow(iconRotateCW, i18n.T("刷新索引"), func() string {
			return fmt.Sprintf(i18n.T("重新扫描一遍文件夹，补齐可能漏掉的新文件（%s R）"), modKeySymbol())
		}, func() {
			ui.Button(i18n.T("立即刷新")).Style(stButton).Disabled(a.working).OnClick(a.refresh)
		})
		if a.index != nil {
			settingRow(iconDatabase, i18n.T("清理索引空间"), func() string { return i18n.T("清理旧记录，释放多余的硬盘空间") }, func() {
				ui.Button(func() string {
					if a.compacting.Get() {
						return i18n.T("正在压缩…")
					}
					return i18n.T("压缩优化")
				}).Style(stButton).Disabled(func() bool { return a.working() || a.compacting.Get() }).OnClick(a.compactIndex)
			})
		}
	})
}
