package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
)

func toolbarGlyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linejoin="round" stroke-linecap="round">` + path + `</svg>`))
}

var (
	recentGlyph  = toolbarGlyph(`<circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2.5"/>`)
	pinGlyph     = toolbarGlyph(`<path d="M3 21l6-6m-5-4 6 .4 6-6-.3-3L22 8.7l-3-.3-6 6 .4 6Z"/>`)
	expandGlyph  = toolbarGlyph(`<path d="M14 10l7-7m-6 0h6v6m-11 5-7 7m0-6v6h6"/>`)
	restoreGlyph = toolbarGlyph(`<path d="M21 3l-7 7m6 0h-6V4M3 21l7-7m0 6v-6H4"/>`)
	centerGlyph  = toolbarGlyph(`<rect x="3" y="4" width="18" height="16" rx="3"/><rect x="7" y="9" width="10" height="6" rx="2"/>`)
	popupPress   = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motionPress, Ease: motionEase},
		Colors: true, Pose: true, Shadow: true})
)

func panelButton(label string, click func()) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).KeepFocus().Style(
		s.Width(28), s.Height(28), s.Radius(14), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		s.TextColor(qaSubtle), s.Hover(s.Background(qaChipBg), s.TextColor(qaText)),
		s.Pressed(s.Scale(.93), s.Background(qaRowActive)), popupPress,
	).OnClick(click)
}

func buttonGlyph(button ui.Element, icon *ui.SVG) {
	button.Children(func() { ui.Icon(icon).Style(s.FontSize(15.5)) })
}

func (a *client) startQuery(kind string, recent bool) {
	a.cancelPopupRun()
	a.closePeek()
	a.pickerOpen.Set(false)
	a.kind.Set(kind)
	a.browsingRecent.Set(recent)
	a.focusActiveInput()
}

func (a *client) popupToolbar(compact func() bool, height func() float32) {
	body := func() {
		brandIcon()
		ui.Text("Kestray").Style(s.TextColor(qaSubtle), s.FontSize(13), s.FontWeight(s.Semibold), s.NoWrap(true))
		ui.Box().Style(flex, s.MinWidth(func() float32 {
			if a.islandSearchOpen() && a.popupNotch.Get().HasNotch {
				return float32(a.popupNotch.Get().NotchWidth + 16)
			}
			return 0
		}))
		ui.Row().Style(line, s.Gap(2)).Children(func() {
			if islandSupported {
				ui.Show(a.islandSearchOpen, func() {
					buttonGlyph(panelButton(i18n.T("在居中搜索框打开"), a.showPopup).Tooltip(func() string {
						return i18n.T("在居中搜索框打开 (") + shortcutDisplay(a.shortcut.Get()) + ")"
					}), centerGlyph)
				})
			}
			recent := func() bool {
				return a.browsingRecent.Get() && a.query.Get() == "" && a.kind.Get() == "" && a.imageQuery.Get() == nil
			}
			buttonGlyph(panelButton(i18n.T("最近修改"), func() {
				show := !ui.Untrack(recent)
				a.query.Set("")
				a.imageQuery.Set(nil)
				a.startQuery("", show)
			}).AccessSelected(recent).Style(s.When(recent, s.Background(qaChipBg), s.TextColor(qaText))), recentGlyph)
			buttonGlyph(panelButton(i18n.T("固定搜索框"), func() {
				a.pinned.Set(!a.pinned.Peek())
			}).AccessSelected(a.pinned.Get).Tooltip(func() string {
				if a.pinned.Get() {
					return i18n.T("取消固定")
				}
				return i18n.T("固定搜索框，切换应用时保持显示")
			}).Style(s.When(a.pinned.Get, s.Background(qaChipBg), s.TextColor(qaText))), pinGlyph)
			panelButton(i18n.T("切换窗口大小"), a.toggleWidePopup).AccessSelected(a.widePopup.Get).Tooltip(func() string {
				if a.widePopup.Get() {
					return i18n.T("恢复窗口大小")
				}
				return i18n.T("放大搜索框")
			}).Children(func() {
				ui.Icon(func() *ui.SVG {
					if a.widePopup.Get() {
						return restoreGlyph
					}
					return expandGlyph
				}).Style(s.FontSize(15.5))
			})
			buttonGlyph(panelButton(i18n.T("设置与进度"), a.showSettings).Tooltip(i18n.T("设置与进度 (")+modKeySymbol()+",)"), iconSettings2)
		})
	}
	rowStyle := s.Of(
		line, s.Width(s.Fill), s.Height(height), s.NoShrink(true),
		s.Padding(4, 12, 0, 18), s.Gap(7), s.When(compact, s.Gap(4), s.Padding(4, 8, 0, 12)),
	)
	ui.Show(a.islandSearchOpen, func() {
		ui.Row().Style(rowStyle).Children(body)
	}, func() {
		ui.Row().Style(rowStyle).DragWindow().Children(body)
	})
}

func (a *client) popupTextInput(value *ui.Signal[string], label, placeholder string) *ui.TextInputElement {
	inp := ui.TextInput(value).Placeholder(placeholder)
	inp.Label(label).Style(
		flex, s.Width(0), s.Height(38), s.FontSize(16.5), s.Padding(0, 4),
		s.TextColor(qaText), s.PlaceholderColor(s.RGBA(242, 245, 244, .45)), s.CaretColor(qaMarkText),
		s.Background(s.Transparent), s.BorderWidth(0),
	).FocusRing(false).OnKey(a.onPopupKey).AutoFocus()
	return inp
}

func (a *client) popupComposer(height func() float32, compact func() bool) {
	ui.Row().Style(
		line, s.Width(s.Fill), s.Height(height), s.NoShrink(true),
		s.Padding(0, 18), s.Gap(9),
		s.When(compact, s.Padding(0, 12), s.Gap(6)),
		s.When(a.popupExpanded, s.BorderWidth(0, 0, 1, 0), s.BorderColor(qaLine)),
	).Children(func() {
		ui.Icon(func() *ui.SVG {
			if a.semanticSelected() {
				return iconBrainCircuit
			}
			return iconSearch
		}).Style(
			s.FontSize(17), s.NoShrink(true), s.TextColor(qaSubtle),
			s.When(func() bool { return a.server.Get() != nil }, s.TextColor(qaMarkText)),
		)
		ui.Show(func() bool { return a.kind.Get() != "" }, func() {
			ui.Row().Style(
				s.Align(s.Center), s.Height(26), s.Radius(8), s.Padding(0, 4, 0, 8), s.Gap(4),
				s.Background(qaChipBg), s.NoShrink(true),
				s.Enter(s.Opacity(0.01), s.X(-6)),
				s.Exit(s.Opacity(0), s.X(-6)),
				ui.Animate(motionPop),
			).Children(func() {
				ui.Icon(func() *ui.SVG { return kindGlyph(a.kind.Get()) }).Style(s.FontSize(14), s.TextColor(qaText), s.NoShrink(true))
				ui.Text(func() string { return kindLabel(a.kind.Get()) }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(qaText), s.NoWrap(true))
				ui.ButtonBase().Label(i18n.T("清除筛选")).Tooltip(i18n.T("清除类型筛选")).KeepFocus().Style(
					s.Width(20), s.Height(20), s.Radius(10), s.NoShrink(true),
					s.Align(s.Center), s.Justify(s.Center), s.TextColor(qaSubtle),
					s.Hover(s.Background(qaRowActive), s.TextColor(qaText)), popupPress,
				).OnClick(func() {
					a.kind.Set("")
					if strings.TrimSpace(a.query.Peek()) == "" && a.imageQuery.Peek() == nil {
						a.browsingRecent.Set(false)
					}
					a.focusActiveInput()
				}).Children(func() {
					ui.Icon(iconX).Style(s.FontSize(12))
				})
			})
		})
		ui.DynamicOn(a.imageQuery.Get, func(iq *queryImage) {
			if iq == nil {
				return
			}
			ui.Row().Style(
				s.Align(s.Center), s.Height(26), s.Radius(8), s.Padding(0, 4, 0, 5), s.Gap(5),
				s.Background(s.RGBA(113, 185, 255, 0.16)),
				s.BorderWidth(1), s.BorderColor(s.RGBA(113, 185, 255, 0.34)),
				s.NoShrink(true), s.MaxWidth(150),
				s.Enter(s.Opacity(0.01), s.X(-6)),
				s.Exit(s.Opacity(0), s.X(-6)),
				ui.Animate(motionPop),
			).Children(func() {
				if iq.thumb != nil {
					ui.Box().Style(s.Width(18), s.Height(18), s.Radius(4), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
						ui.Image(iq.thumb).Fit(ui.Cover).Style(s.Width(18), s.Height(18))
					})
				} else {
					ui.Icon(iconImage).Style(s.FontSize(14), s.TextColor(qaMarkText), s.NoShrink(true))
				}
				ui.Text(iq.name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(qaText), s.SingleLine(true), s.MinWidth(0))
				ui.ButtonBase().Label(i18n.T("清除参考图")).Tooltip(i18n.T("移除参考图片")).KeepFocus().Style(
					s.Width(20), s.Height(20), s.Radius(10), s.NoShrink(true),
					s.Align(s.Center), s.Justify(s.Center), s.TextColor(qaSubtle),
					s.Hover(s.Background(qaRowActive), s.TextColor(qaText)), popupPress,
				).OnClick(a.clearQueryImage).Children(func() {
					ui.Icon(iconX).Style(s.FontSize(12))
				})
			})
		})
		a.input = a.popupTextInput(a.query, i18n.T("搜索本地文件"), i18n.T("搜索应用、文件或正文…"))
		a.input.Placeholder(func() string {
			if a.fileDropOver.Get() {
				return i18n.T("松开鼠标即可以图搜图…")
			}
			if a.imageQuery.Get() != nil {
				return i18n.T("可叠加筛选（如 video:、in:目录）或补充词…")
			}
			return i18n.T("搜索应用、文件或正文…")
		})
		ui.OnCleanup(func() { a.input = nil })
		ui.Show(func() bool { return a.query.Get() != "" }, func() {
			ui.ButtonBase().Label(i18n.T("清除搜索")).Tooltip(i18n.T("清除输入")).KeepFocus().Style(
				s.Width(24), s.Height(24), s.Radius(12), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.Center), s.TextColor(qaMuted),
				s.Hover(s.Background(qaChipBg), s.TextColor(qaText)),
				s.Pressed(s.Scale(.92)),
				s.Enter(s.Opacity(0.01), s.Scale(0.8)),
				s.Exit(s.Opacity(0), s.Scale(0.8)),
				ui.Animate(motionPop),
			).OnClick(func() {
				a.query.Set("")
				if a.kind.Peek() == "" && a.imageQuery.Peek() == nil {
					a.browsingRecent.Set(false)
				}
				a.focusActiveInput()
			}).Children(func() {
				ui.Icon(iconX).Style(s.FontSize(13))
			})
		})
		buttonGlyph(panelButton(i18n.T("以图搜图"), a.chooseImageForSearch).
			Tooltip(i18n.T("以图搜图（也可直接粘贴或拖入图片）")).
			AccessSelected(func() bool { return a.imageQuery.Get() != nil }).
			Style(
				s.Width(26), s.Height(26), s.Radius(8),
				s.When(func() bool { return a.imageQuery.Get() != nil }, s.Background(s.RGBA(113, 185, 255, 0.18)), s.TextColor(qaMarkText)),
			), iconImage)
		a.filterTrigger(compact)
	})
}

func (a *client) submitQuery() {
	switch {
	case a.pickerOpen.Peek():
		a.activatePicker(a.pickerActive.Peek())
	case !a.searchActivePeek():
		a.browsingRecent.Set(true)
	case a.chosen.Peek() != 0:
		a.openSelectedFromPopup()
	case !a.searching.Peek():
		a.requestSearch()
	}
	a.focusActiveInput()
}

func (a *client) filterTrigger(compact func() bool) {
	semActive := func() bool { return a.server.Get() != nil }
	ui.ButtonBase().Label(i18n.T("筛选与引擎")).Expanded(a.pickerOpen.Get).Tooltip(i18n.T("切换检索类型与引擎 (Tab)")).
		KeepFocus().Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
		s.Height(30), s.Radius(9), s.Padding(0, 9), s.Gap(5),
		s.When(compact, s.Padding(0, 8), s.Gap(4)),
		s.Background(qaTagBg), s.BorderWidth(1), s.BorderColor(qaLine), s.TextColor(qaSubtle),
		s.Hover(s.Background(qaChipBg), s.TextColor(qaText)),
		s.When(a.pickerOpen.Get, s.Background(qaRowActive), s.BorderColor(qaSubtle), s.TextColor(qaText)),
		s.When(semActive, s.Background(s.RGBA(113, 185, 255, 0.14)), s.BorderColor(s.RGBA(113, 185, 255, 0.34)), s.TextColor(qaText)),
		popupPress,
	).OnClick(a.togglePicker).Children(func() {
		ui.Icon(func() *ui.SVG {
			if a.semanticSelected() {
				return iconBrainCircuit
			}
			return iconLayers
		}).Style(
			s.FontSize(14.5), s.NoShrink(true), s.TextColor(qaSubtle),
			s.When(semActive, s.TextColor(qaMarkText)),
		)
		ui.Text(func() string {
			if a.loading.Get() != "" {
				return i18n.T("加载中")
			}
			if a.server.Get() != nil {
				return i18n.T("语义")
			}
			return i18n.T("筛选")
		}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true))
		ui.Show(func() bool { return !compact() && a.loading.Get() == "" }, func() {
			kbdKey("Tab")
		})
	})
}

func (a *client) popupIdleFooter(compact func() bool) {
	ui.Row().Style(
		line, s.Width(s.Fill), s.Height(popupFooterHeight), s.NoShrink(true),
		s.Padding(0, 18), s.Gap(12),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(qaLine),
	).Children(func() {
		ui.Show(func() bool { return !compact() }, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
				ui.DynamicOn(a.shortcut.Get, func(shortcut string) {
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						for _, key := range strings.Fields(shortcutDisplay(shortcut)) {
							if key != "+" {
								kbdKey(key)
							}
						}
					})
				})
				ui.Text(i18n.T("随时呼出")).Style(s.FontSize(11.5), s.TextColor(qaMuted), s.NoWrap(true))
			})
		})
		ui.Box().Style(flex)
		footerItem(func() string { return i18n.T("最近") }, "↓")
		ui.Show(compact, func() {
			footerItem(func() string { return i18n.T("筛选") }, "Tab")
		})
	})
}

func (a *client) peekInputBar() {
	ui.Row().Style(
		line, s.Width(s.Fill), s.Height(popupInputHeight), s.NoShrink(true),
		s.Padding(0, 18, 0, 12),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(qaLine),
	).Children(func() {
		buttonGlyph(panelButton(i18n.T("返回列表"), a.closePeek), iconArrowLeft)
		ui.Row().Style(line, s.Gap(5), s.Padding(0, 4, 0, 8), s.Height(28), s.Radius(10), s.MaxWidth(s.Percent(42)), s.Background(qaChipBg)).Children(func() {
			ui.Image(func() ui.ImageSource { return kindGlyph(a.currentPeekHit().Kind) }).Style(s.Width(15), s.Height(15), s.TextColor(qaText), s.NoShrink(true))
			ui.Text(func() string { return a.currentPeekHit().Name() }).Style(s.FontSize(12), s.TextColor(qaText), s.SingleLine(true), s.MinWidth(0))
			buttonGlyph(panelButton(i18n.T("关闭预览"), a.closePeek).Style(s.Width(20), s.Height(20)), iconX)
		})
		a.peekInput = a.popupTextInput(a.peekDraft, i18n.T("预览内查找"), i18n.T("查找当前内容…"))
		ui.OnCleanup(func() { a.peekInput = nil })
	})
}
