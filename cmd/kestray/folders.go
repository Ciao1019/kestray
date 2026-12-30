package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
	"kestray/internal/search"
)

type folderNode struct {
	path, label string
	started     bool
	status      *ui.Signal[string]
	children    *ui.Signal[[]*folderNode]
}

func newFolderNode(path string) *folderNode {
	n := &folderNode{
		path: path, label: filepath.Base(path), status: ui.NewSignal(""),
		// Non-nil, empty children keep an unread folder expandable.
		children: ui.NewSignalFunc([]*folderNode{}, nil),
	}
	if path == "" {
		n.label = i18n.T("其他本机位置")
		n.status.Set(i18n.T("含其他本机磁盘"))
		n.children.Set(nil)
	}
	return n
}

type folderPicker struct {
	app *client
	ctx context.Context
	*folderDraft
}

// Keep unsaved choices across settings navigation. File readers
// remain scoped to the mounted picker and stop when it disappears.
type folderDraft struct {
	draft        *ui.Signal[search.Scope]
	dependencies *ui.Signal[bool]
	tab          *ui.Signal[string]
	rules        *ui.Signal[[]search.ExtRule]
	maxBytes     *ui.Signal[int64]
	customSize   *ui.Signal[bool]
	customNum    *ui.Signal[string]
	customUnit   *ui.Signal[string]
	addExt       *ui.Signal[string]
	addHasSize   *ui.Signal[bool]
	addSizeNum   *ui.Signal[string]
	addSizeUnit  *ui.Signal[string]
	saving       *ui.Signal[bool]
	problem      *ui.Signal[string]
}

func (p *folderPicker) load(n *folderNode) {
	if n.started || n.path == "" || p.app.index == nil {
		return
	}
	n.started = true
	n.status.Set(i18n.T("读取中…"))
	p.app.workers.Go(func() {
		paths, count, err := p.app.index.FolderChildren(p.ctx, n.path)
		p.app.post(p.ctx, func() {
			var children []*folderNode
			for _, path := range paths {
				children = append(children, newFolderNode(path))
			}
			switch {
			case errors.Is(err, os.ErrPermission):
				n.started = false
				n.status.Set(i18n.T("无访问权限"))
			case errors.Is(err, os.ErrNotExist):
				n.status.Set(i18n.T("未找到"))
			case err != nil:
				n.status.Set(i18n.T("暂不可用"))
			default:
				n.status.Set(fmt.Sprintf(i18n.T("%s 项"), formatIntComma(count)))
			}
			n.children.Set(children)
		})
	})
}

func (p *folderPicker) save() {
	a := p.app
	if a.index == nil {
		a.choosing.Set(false)
		return
	}
	scope := p.draft.Peek()
	include := p.dependencies.Peek()
	if p.saving.Peek() {
		return
	}
	if strings.TrimSpace(p.addExt.Peek()) != "" {
		p.addRule()
		if p.problem.Peek() != "" {
			return
		}
	}
	var maxBytes int64
	if p.customSize.Peek() {
		num := strings.TrimSpace(p.customNum.Peek())
		if num != "" {
			parsed, err := search.ParseSizeLimit(num + p.customUnit.Peek())
			if err != nil {
				p.problem.Set(err.Error())
				return
			}
			maxBytes = parsed
		}
	} else {
		maxBytes = p.maxBytes.Peek()
	}
	filter := (search.ContentFilter{
		Rules:    slices.Clone(p.rules.Peek()),
		MaxBytes: maxBytes,
	}).Normalized()
	if maps.Equal(scope, a.scope) && include == a.index.DependencyNames() && filter.Equal(a.index.ContentFilter()) {
		a.choosing.Set(false)
		return
	}
	p.saving.Set(true)
	a.savingScope = true
	p.problem.Set("")
	a.pause()
	// An old result may contain text from a folder that was just removed.
	a.drives.Set(nil)
	a.requestSearch()
	a.workers.Go(func() {
		err := a.index.SetScopeConfig(a.ctx, scope, include, filter)
		a.post(a.ctx, func() {
			a.savingScope = false
			p.saving.Set(false)
			if err != nil {
				p.problem.Set(i18n.T("保存失败 · ") + err.Error())
				return
			}
			a.scope = scope
			a.choosing.Set(false)
			a.refresh()
		})
	})
}

func (a *client) folderPicker() {
	c := ui.Current()
	ctx, cancel := context.WithCancel(a.ctx)
	ui.OnCleanup(cancel)
	initial := a.scope.WithFolders(a.folders)
	if a.scope == nil {
		initial = search.Scope{"": false}
		for _, path := range a.folders {
			initial = initial.With(path, true)
		}
	}
	depInit := false
	var rulesInit []search.ExtRule
	var maxInit int64
	customInit := false
	customNumInit := ""
	customUnitInit := "MB"
	if a.index != nil {
		depInit = a.index.DependencyNames()
		f := a.index.ContentFilter()
		rulesInit = slices.Clone(f.Rules)
		if isPresetSizeLimit(f.MaxBytes) {
			maxInit = f.MaxBytes
		} else {
			customInit = true
			customNumInit, customUnitInit = splitSizeNumberUnit(f.MaxBytes)
		}
	}
	if a.scopeDraft == nil {
		a.scopeDraft = &folderDraft{
			draft: ui.NewSignalFunc(initial, nil), dependencies: ui.NewSignal(depInit),
			tab: ui.NewSignal("dirs"), rules: ui.NewSignalFunc(rulesInit, nil),
			maxBytes: ui.NewSignal(maxInit), customSize: ui.NewSignal(customInit),
			customNum: ui.NewSignal(customNumInit), customUnit: ui.NewSignal(customUnitInit),
			addExt: ui.NewSignal(""), addHasSize: ui.NewSignal(false),
			addSizeNum: ui.NewSignal(""), addSizeUnit: ui.NewSignal("MB"),
			saving: ui.NewSignal(false), problem: ui.NewSignal(""),
		}
	}
	p := &folderPicker{app: a, ctx: ctx, folderDraft: a.scopeDraft}
	roots := make([]*folderNode, 0, len(a.folders)+1)
	for _, path := range a.folders {
		n := newFolderNode(path)
		roots = append(roots, n)
		if a.access == nil {
			p.load(n)
		} else {
			// Listing Desktop, Documents or Downloads can itself cause a
			// macOS consent prompt. Let the user open one, or grant access.
			n.status.Set(i18n.T("展开查看"))
		}
	}
	if a.access != nil {
		ui.Watch(a.access.granted, func(granted, _ bool) {
			if granted {
				for _, n := range roots {
					p.load(n)
				}
			}
		})
	}
	roots = append(roots, newFolderNode(""))
	first := a.scope == nil
	back := func() {
		if !first && !p.saving.Peek() {
			a.choosing.Set(false)
		}
	}
	ui.Shortcut(0, ui.KeyEscape, back)
	small := func() bool { return c.Size().Get().Height < 560 || c.Size().Get().Width < 740 }
	gutter := settingsGutter(c)
	// tight first-run windows let the folder list take the room left over
	// instead of centering a column taller than the window.
	tight := func() bool { return small() || (first && c.Size().Get().Height < 720) }
	maxW := float32(contentWidth)
	if first {
		maxW = onboardingWidth
	}

	ui.Column().Style(
		fill, s.Align(s.Center),
		s.PaddingTop(31), s.PaddingBottom(24), s.PaddingLeft(gutter), s.PaddingRight(gutter),
		s.When(func() bool { return first }, s.Justify(s.Center), s.PaddingTop(8)),
		s.When(func() bool { return !first && p.tab.Get() == "filter" }, s.PaddingTop(20), s.PaddingBottom(16)),
		s.When(small, s.PaddingTop(10), s.PaddingBottom(14)),
	).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MaxWidth(maxW),
			s.When(func() bool { return !first }, s.Grow(1), s.Height(0)),
			s.When(tight, s.Grow(1), s.Height(0)),
			s.Gap(20), s.When(func() bool { return !first && p.tab.Get() == "filter" }, s.Gap(12)), s.When(small, s.Gap(12)),
		).Children(func() {
			if first {
				ui.Column().Style(s.Gap(8)).Children(func() {
					ui.Row().Style(line, s.Gap(12)).Children(func() {
						ui.Show(func() bool { return !small() }, func() {
							itemIcon(iconSearch)
						})
						ui.Text(i18n.T("选择索引范围")).Role(ui.RoleHeading).Style(s.FontSize(26), s.FontWeight(s.Semibold), s.LetterSpacing(-0.5), s.TextColor(stHeading), s.When(small, s.FontSize(20)))
					})
					ui.Show(func() bool { return !small() }, func() {
						ui.Text(i18n.T("电脑里所有文件名都能直接搜。勾选下面文件夹后，连里面的正文、图片文字和音视频内容也能搜到。")).Style(stDetail)
					})
				})
				a.pickerModel()
			} else {
				pageHeader(i18n.T("索引范围"), i18n.T("所有文件名都能直接搜。勾选文件夹后可同时搜索正文、图片文字和音视频内容。"))
				p.scopeTabs()
			}

			ui.Show(func() bool { return first || p.tab.Get() == "dirs" }, func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Gap(8),
					s.When(func() bool { return !first }, s.Grow(1), s.Height(0)),
					s.When(tight, s.Grow(1), s.Height(0)),
				).Children(func() {
					ui.Row().Style(line, s.Gap(2), s.NoShrink(true), s.MinHeight(24)).Children(func() {
						ui.Text(i18n.T("索引目录")).Role(ui.RoleHeading).Style(flex, stSection, s.When(small, s.FontSize(16)))
						for _, opt := range []struct {
							label string
							on    bool
						}{{i18n.T("全选"), true}, {i18n.T("全不选"), false}} {
							o := opt
							ui.Button(o.label).Style(stLink, s.Height(22), s.FontSize(12)).Disabled(p.saving).OnClick(func() {
								p.draft.Set(search.Scope{"": o.on}.WithFolders(a.folders))
							})
						}
					})
					treeH := float32(len(roots)*folderRowHeight + 2)
					ui.Column().Style(
						s.Width(s.Fill), s.BorderWidth(1, 0, 0, 0), s.BorderColor(stHair),
						s.Height(treeH), s.MaxHeight(360), s.MinHeight(98), s.When(small, s.MinHeight(48)),
						s.When(func() bool { return !first }, s.Grow(1), s.Height(0), s.MaxHeight(10000)),
						s.When(tight, s.Grow(1), s.Height(0), s.MaxHeight(10000)),
					).Children(func() {
						tree := ui.TreeBase(roots, func(n *folderNode) *folderNode { return n },
							func(n *folderNode) []*folderNode { return n.children.Get() }, p.row)
						tree.Select(ui.NewSignal[*folderNode](nil)).SelectionColor(s.Transparent)
						tree.OnActivate(func(n *folderNode) {
							if !p.saving.Peek() {
								scope := p.draft.Peek()
								p.draft.Set(scope.With(n.path, !scope.Includes(n.path) || scope.Mixed(n.path)))
							}
						})
						tree.RowLabel(func(n *folderNode) string { return n.label }).RowHeight(folderRowHeight).
							Overscan(6).
							Style(s.Grow(1), s.Height(0), s.MinHeight(0), s.Overflow(s.Scroll), s.Background(s.Transparent), s.BorderWidth(0)).
							Label(i18n.T("索引文件夹"))
					})
					ui.Row().Style(line, s.Padding(4, 0, 0, 0)).Children(func() {
						ui.Checkbox(p.dependencies, i18n.T("也搜程序依赖和缓存里的文件名")).Style(s.FontSize(12.5), s.TextColor(stSub)).
							Tooltip(i18n.T("包含代码依赖（如 node_modules）和软件缓存里的文件，平时一般不用开。")).Disabled(p.saving)
					})
				})
			}, func() {
				p.filterPanel(small)
			})

			ui.Row().Style(line, s.Gap(10), s.NoShrink(true)).Children(func() {
				settingIcon(iconLock, 14)
				ui.Text(func() string {
					if msg := p.problem.Get(); msg != "" {
						return msg
					}
					scope := p.draft.Get()
					for _, on := range scope {
						if on {
							return i18n.T("所有文件都在这台电脑上本地处理，不会上传")
						}
					}
					return i18n.T("仅索引文件名和文件夹名")
				}).Style(flex, s.FontSize(12), s.TextColor(stSub), s.SingleLine(true),
					s.When(func() bool { return p.problem.Get() != "" }, s.TextColor(stWarning))).TooltipTruncated()
				if !first {
					ui.Button(i18n.T("返回")).Style(stButton, s.Height(30)).OnClick(back).Disabled(p.saving)
				}
				ui.Button(func() string {
					if p.saving.Get() {
						return i18n.T("正在应用…")
					}
					if first {
						return i18n.T("开始索引")
					}
					return i18n.T("保存范围")
				}).Style(stPrimary, s.Height(30), s.Padding(0, 16)).OnClick(p.save).Disabled(p.saving)
			})
		})
	})
}

const folderRowHeight = 46

var stField = s.Of(
	s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Radius(7),
	s.FontSize(12.5), s.TextColor(stInk), s.PlaceholderColor(stFaint), s.CaretColor(stBlue),
	s.Background(stButtonBg), s.BorderWidth(1), s.BorderColor(stButtonEdge),
	s.Focused(s.BorderColor(stBlue)),
)

// Only the standard roots represent content types. A nested folder called
// "Music", for example, should still look like a regular folder.
func scopeIcon(n *folderNode, depth int) *ui.SVG {
	if n.path == "" {
		return iconHardDrive
	}
	if depth == 0 {
		switch strings.ToLower(n.label) {
		case "documents", "文稿", "文档":
			return iconFileText
		case "pictures", "photos", "图片", "照片":
			return iconImage
		case "movies", "videos", "影片", "视频":
			return iconVideo
		case "music", "音乐":
			return iconMusic
		case "desktop", "桌面":
			return iconMonitor
		case "downloads", "下载":
			return iconDownload
		}
	}
	return iconFolder
}

func (p *folderPicker) row(n *folderNode, row ui.TreeRow) {
	checked := ui.NewSignal(ui.CheckOff)
	ui.Watch(func() ui.CheckState {
		scope := p.draft.Get()
		if scope.Mixed(n.path) {
			return ui.CheckMixed
		}
		if scope.Includes(n.path) {
			return ui.CheckOn
		}
		return ui.CheckOff
	}, func(state, _ ui.CheckState) { checked.Set(state) })

	row.Element().AccessMixed(func() bool { return checked.Get() == ui.CheckMixed }).Description(func() string {
		switch checked.Get() {
		case ui.CheckOn:
			return i18n.T("已勾选，按回车取消")
		case ui.CheckMixed:
			return i18n.T("部分勾选，按回车全选")
		default:
			return i18n.T("未勾选，按回车选择")
		}
	})
	if row.HasChildren() {
		ui.Watch(row.Expanded, func(open, _ bool) {
			if open {
				p.load(n)
			}
		})
	}
	depth := row.Depth()
	indent := float32(min(8, depth) * 20)
	ui.Row().Style(s.Height(folderRowHeight), s.Width(s.Fill), s.PaddingLeft(indent), s.BorderWidth(0, 0, 1, 0), s.BorderColor(stHair)).Children(func() {
		ui.Row().Style(
			line, flex, s.Height(s.Fill), s.Padding(0, 4), s.Gap(6),
			s.Radius(7), s.Background(s.Transparent),
			s.Hover(s.Background(stHover)),
			s.When(row.Selected, s.Background(stSelect)),
		).Children(func() {
			ui.CheckboxState(checked, "").Label(n.label).Style(flex, s.Width(0), s.Gap(10)).
				Tooltip(n.path).Disabled(p.saving).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), flex).Children(func() {
					itemIcon(scopeIcon(n, depth))
					ui.Text(n.label).Style(flex, s.FontSize(13.5), s.TextColor(stInk), s.SingleLine(true))
				})
			}).OnChange(func() {
				p.draft.Set(p.draft.Peek().With(n.path, checked.Peek() == ui.CheckOn))
			})
			ui.Show(func() bool { return row.HasChildren() && n.status.Get() == i18n.T("展开查看") }, func() {
				ui.Button(i18n.T("展开查看")).Label(i18n.T("查看 ")+n.label+i18n.T(" 的子文件夹")).OnClick(row.Toggle).
					Style(stLink, s.Height(22), s.FontSize(12))
			}, func() {
				ui.Text(n.status).Style(s.FontSize(12), s.FontFeatures(`"tnum"`), s.TextColor(stFaint), s.NoWrap(true), s.NoShrink(true))
			})
			if row.HasChildren() {
				ui.Button("").Label(i18n.T("展开或收起 ")+n.label).Style(
					s.Width(22), s.Height(22), s.Padding(0), s.Radius(6), s.BorderWidth(0), s.NoShrink(true),
					s.Background(s.Transparent), s.TextColor(stFaint),
					s.Hover(s.Background(stFill), s.TextColor(stInk)),
				).Expanded(row.Expanded).OnClick(row.Toggle).Children(func() {
					ui.Icon(iconChevronRight).Style(s.FontSize(15), s.When(row.Expanded, s.Rotate(90)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motionPress, Ease: motionEase}, Pose: true}))
				})
			}
		})
	})
}

func (a *client) pickerModel() {
	c := ui.Current()
	card(func() {
		ui.Column().Style(s.Padding(12, 14, 12, 14), s.Gap(10)).Children(func() {
			ui.Row().Style(line, s.Gap(12)).Children(func() {
				itemIcon(iconBrainCircuit)
				ui.Column().Style(flex, s.Gap(2)).Children(func() {
					ui.Text(i18n.T("本地语义搜索")).Style(stTitle, s.NoWrap(true))
					ui.Show(func() bool { return a.loading.Get() != "" }, func() {
						ui.Text(a.loading).Style(stDetail, s.FontFeatures(`"tnum"`), s.SingleLine(true))
					}, func() {
						ui.Text(i18n.T("忘了原话也能按意思找文件 · 需下载约 865 MB 离线包")).Style(stDetail, s.SingleLine(true)).
							Tooltip(i18n.T("EmbeddingGemma 2，来自 hf-mirror.com"))
					})
				})
				ui.Show(func() bool { return a.loading.Get() != "" }, func() {
					ui.Button(func() string {
						if a.downloaded.Get() >= 0 {
							return i18n.T("取消下载")
						}
						return i18n.T("取消")
					}).Style(stButton).OnClick(a.cancelModel)
				}, func() {
					ui.Show(func() bool { return a.server.Get() != nil }, func() {
						ui.Row().Style(line, s.Gap(4), s.NoShrink(true)).Children(func() {
							settingIcon(iconCheck, 14)
							ui.Text(i18n.T("模型已就绪")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(stInk))
						})
					}, func() {
						ui.Text(func() string {
							if a.modelError.Get() != "" {
								return i18n.T("模型暂不可用")
							}
							return i18n.T("语义搜索已关闭")
						}).Style(s.FontSize(12), s.TextColor(stFaint), s.NoWrap(true)).Tooltip(a.modelError.Peek())
						ui.Button(func() string {
							if a.modelError.Get() != "" {
								return i18n.T("重试")
							}
							return i18n.T("开启")
						}).Style(stButton).
							OnClick(func() { a.toggleModel(!embedding.Installed(a.models)) })
					})
				})
			})
			ui.Show(func() bool {
				return a.loading.Get() != "" && (a.downloaded.Get() >= 0 || !c.Preferences().ReduceMotion)
			}, func() {
				progressBar(a.fraction, i18n.T("模型下载进度"))
			})
		})
	})
}
