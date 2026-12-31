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

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/search"
)

type folderNode struct {
	path, label string
	started     bool
	custom      bool
	status      *ui.Signal[string]
	children    *ui.Signal[[]*folderNode]
}

func customScopeFolders(scope search.Scope, standard []string) []string {
	if len(scope) == 0 {
		return nil
	}
	var candidates []string
	for path := range scope {
		if path == "" {
			continue
		}
		clean := filepath.Clean(path)
		covered := false
		for _, std := range standard {
			if search.PathInside(std, clean) {
				covered = true
				break
			}
		}
		if !covered {
			candidates = append(candidates, clean)
		}
	}
	slices.SortFunc(candidates, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	var kept []string
	for _, path := range candidates {
		nested := false
		for _, parent := range kept {
			if search.PathInside(parent, path) {
				nested = true
				break
			}
		}
		if !nested {
			kept = append(kept, path)
		}
	}
	slices.Sort(kept)
	return kept
}

func newFolderNode(path string) *folderNode {
	n := &folderNode{
		path: path, label: filepath.Base(path), status: ui.NewSignal(""),
		// Non-nil, empty children keep an unread folder expandable.
		children: ui.NewSignalFunc([]*folderNode{}, nil),
	}
	if path == "" {
		n.label = "其他本机位置"
		n.status.Set("含其他本机磁盘")
		n.children.Set(nil)
	}
	return n
}

type folderPicker struct {
	app          *client
	ctx          context.Context
	nodeCache    map[string]*folderNode
	roots        *ui.Signal[[]*folderNode]
	rebuildRoots func()
	*folderDraft
}

// Keep unsaved choices across settings navigation. File readers
// remain scoped to the mounted picker and stop when it disappears.
type folderDraft struct {
	draft         *ui.Signal[search.Scope]
	customFolders *ui.Signal[[]string]
	dependencies  *ui.Signal[bool]
	tab           *ui.Signal[string]
	filterMode    *ui.Signal[string]
	rules         *ui.Signal[[]search.ExtRule]
	includeExts   *ui.Signal[[]string]
	addIncludeExt *ui.Signal[string]
	maxBytes      *ui.Signal[int64]
	customSize    *ui.Signal[bool]
	customNum     *ui.Signal[string]
	customUnit    *ui.Signal[string]
	addExt        *ui.Signal[string]
	addHasSize    *ui.Signal[bool]
	addSizeNum    *ui.Signal[string]
	addSizeUnit   *ui.Signal[string]
	schedEnabled  *ui.Signal[bool]
	schedStart    *ui.Signal[string]
	schedEnd      *ui.Signal[string]
	saving        *ui.Signal[bool]
	problem       *ui.Signal[string]
}

func (p *folderPicker) load(n *folderNode) {
	if n.started || n.path == "" || p.app.index == nil {
		return
	}
	n.started = true
	n.status.Set("读取中…")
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
				n.status.Set("无访问权限")
			case errors.Is(err, os.ErrNotExist):
				n.status.Set("未找到")
			case err != nil:
				n.status.Set("暂不可用")
			default:
				n.status.Set(fmt.Sprintf("%s 项", formatIntComma(count)))
			}
			n.children.Set(children)
		})
	})
}

func (p *folderPicker) allDisplayedFolders() []string {
	out := make([]string, 0, len(p.app.folders)+len(p.customFolders.Peek()))
	out = append(out, p.app.folders...)
	out = append(out, p.customFolders.Peek()...)
	return out
}

func (p *folderPicker) chooseCustomFolders() {
	a := p.app
	if a.pickingFolders || p.saving.Peek() {
		return
	}
	picker := a.pickFolders
	if picker == nil {
		if !a.desktop {
			return
		}
		picker = func() ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:      a.settingsWin,
				Title:       "添加自定义索引文件夹",
				ButtonLabel: "添加",
				Directory:   true,
				Multiple:    true,
			})
		}
	}
	a.pickingFolders = true
	a.workers.Go(func() {
		paths, err := picker()
		a.uiPost(func() {
			a.pickingFolders = false
			if p.ctx.Err() != nil {
				return
			}
			if err != nil {
				p.problem.Set("选择文件夹失败 · " + err.Error())
				return
			}
			if len(paths) > 0 {
				p.addCustomFolders(paths)
			}
		})
	})
}

func (p *folderPicker) addCustomFolders(paths []string) {
	p.clearProblem()
	custom := slices.Clone(p.customFolders.Peek())
	scope := p.draft.Peek()
	changed := false
	for _, raw := range paths {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var clean string
		if p.app.index != nil {
			validated, err := p.app.index.ValidateCustomScopeDir(raw)
			if err != nil {
				p.problem.Set(err.Error())
				continue
			}
			clean = validated
		} else {
			c := filepath.Clean(raw)
			if !filepath.IsAbs(c) {
				p.problem.Set("文件夹路径无效：" + raw)
				continue
			}
			canon, err := filepath.EvalSymlinks(c)
			if err != nil {
				p.problem.Set("无法访问文件夹：" + c)
				continue
			}
			info, err := os.Lstat(canon)
			if err != nil || !info.IsDir() {
				p.problem.Set("无法访问文件夹：" + c)
				continue
			}
			clean = filepath.Clean(canon)
		}
		inStandard := false
		for _, std := range p.app.folders {
			if search.PathInside(std, clean) {
				inStandard = true
				break
			}
		}
		if inStandard {
			scope = scope.With(clean, true)
			changed = true
			continue
		}
		covered := false
		nextCustom := make([]string, 0, len(custom)+1)
		for _, existing := range custom {
			if search.PathInside(existing, clean) {
				covered = true
				nextCustom = append(nextCustom, existing)
				continue
			}
			if search.PathInside(clean, existing) {
				continue
			}
			nextCustom = append(nextCustom, existing)
		}
		if covered {
			scope = scope.With(clean, true)
			changed = true
			continue
		}
		nextCustom = append(nextCustom, clean)
		slices.Sort(nextCustom)
		custom = nextCustom
		scope = scope.With(clean, true)
		changed = true
	}
	if changed {
		p.draft.Set(scope)
		p.customFolders.Set(custom)
		if p.rebuildRoots != nil {
			p.rebuildRoots()
		}
		for _, path := range custom {
			if n := p.nodeCache[path]; n != nil {
				p.load(n)
			}
		}
	}
}

func (p *folderPicker) removeCustomFolder(path string) {
	if p.saving.Peek() {
		return
	}
	p.clearProblem()
	cur := p.customFolders.Peek()
	next := make([]string, 0, len(cur))
	for _, existing := range cur {
		if existing != path {
			next = append(next, existing)
		}
	}
	p.customFolders.Set(next)
	before := p.draft.Peek()
	nextDraft := before.Without(path)
	for _, std := range p.app.folders {
		if search.PathInside(path, std) {
			nextDraft = nextDraft.With(std, before.Includes(std))
		}
	}
	p.draft.Set(nextDraft)
	if p.rebuildRoots != nil {
		p.rebuildRoots()
	}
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
	mode := p.filterMode.Peek()
	if mode == search.FilterModeInclude {
		if strings.TrimSpace(p.addIncludeExt.Peek()) != "" {
			p.addIncludeRule()
			if p.problem.Peek() != "" {
				return
			}
		}
		if len(p.includeExts.Peek()) == 0 {
			p.problem.Set("请至少选择一种要索引的文件类型，或切换为排除模式")
			return
		}
	} else {
		if strings.TrimSpace(p.addExt.Peek()) != "" {
			p.addRule()
			if p.problem.Peek() != "" {
				return
			}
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
		Mode:        mode,
		Rules:       slices.Clone(p.rules.Peek()),
		IncludeExts: slices.Clone(p.includeExts.Peek()),
		MaxBytes:    maxBytes,
	}).Normalized()

	nextSched := a.index.UpdateSchedule()
	startMin, err := search.ParseClockTime(p.schedStart.Peek())
	if err != nil {
		if p.schedEnabled.Peek() {
			p.problem.Set("开始时间无效：" + err.Error())
			return
		}
		startMin = nextSched.StartMinute
	}
	endMin, err := search.ParseClockTime(p.schedEnd.Peek())
	if err != nil {
		if p.schedEnabled.Peek() {
			p.problem.Set("结束时间无效：" + err.Error())
			return
		}
		endMin = nextSched.EndMinute
	}
	nextSched = search.UpdateSchedule{
		Enabled:     p.schedEnabled.Peek(),
		StartMinute: startMin,
		EndMinute:   endMin,
	}
	if err := nextSched.Validate(); err != nil {
		p.problem.Set(err.Error())
		return
	}
	nextSched = nextSched.Normalized()

	scopeChanged := !maps.Equal(scope, a.scope) || include != a.index.DependencyNames() || !filter.Equal(a.index.ContentFilter())
	schedChanged := nextSched != a.index.UpdateSchedule()
	if !scopeChanged && !schedChanged {
		a.choosing.Set(false)
		return
	}
	wasPaused := a.paused.Peek()
	wasScheduleWaiting := a.scheduleWaiting.Peek()
	p.saving.Set(true)
	a.savingScope = true
	p.problem.Set("")
	a.stopWork()
	a.paused.Set(true)
	if scopeChanged {
		// An old result may contain text from a folder that was just removed.
		a.drives.Set(nil)
		a.requestSearch()
	}
	a.workers.Go(func() {
		var saveErr error
		scopeSaved := false
		if scopeChanged {
			saveErr = a.index.SetScopeConfig(a.ctx, scope, include, filter)
			if saveErr == nil {
				scopeSaved = true
			}
			a.publishDrives(a.ctx, true)
		}
		if saveErr == nil && schedChanged {
			saveErr = a.index.SetUpdateSchedule(a.ctx, nextSched)
		}
		a.post(a.ctx, func() {
			a.savingScope = false
			p.saving.Set(false)
			if scopeSaved {
				a.scope = scope
			}
			if saveErr != nil {
				p.problem.Set("保存失败 · " + saveErr.Error())
				if wasScheduleWaiting {
					a.pauseForSchedule()
				} else if !wasPaused {
					a.refresh()
				}
				return
			}
			a.schedule.Set(nextSched)
			a.choosing.Set(false)
			a.restartScheduler()
			if nextSched.Enabled && !nextSched.Contains(a.currentTime()) {
				a.pauseForSchedule()
				a.toast("设置已保存，将在计划时段自动更新索引")
				return
			}
			a.scheduleWaiting.Set(false)
			a.userPaused = false
			a.manualOverride = false
			a.refresh()
		})
	})
}

func (a *client) folderPicker() {
	c := ui.Current()
	ctx, cancel := context.WithCancel(a.ctx)
	ui.OnCleanup(cancel)
	initialTab := "dirs"
	if a.pendingScopeTab != "" {
		initialTab = a.pendingScopeTab
		a.pendingScopeTab = ""
	}
	initial := a.scope.WithFolders(a.folders)
	if a.scope == nil {
		initial = search.Scope{"": false}
		for _, path := range a.folders {
			initial = initial.With(path, true)
		}
	}
	customInit := customScopeFolders(a.scope, a.folders)
	depInit := false
	filterModeInit := search.FilterModeExclude
	var rulesInit []search.ExtRule
	var includeInit []string
	var maxInit int64
	customInitSize := false
	customNumInit := ""
	customUnitInit := "MB"
	schedInit := a.schedule.Peek()
	if a.index != nil {
		depInit = a.index.DependencyNames()
		f := a.index.ContentFilter()
		filterModeInit = f.EffectiveMode()
		rulesInit = slices.Clone(f.Rules)
		includeInit = slices.Clone(f.IncludeExts)
		if isPresetSizeLimit(f.MaxBytes) {
			maxInit = f.MaxBytes
		} else {
			customInitSize = true
			customNumInit, customUnitInit = splitSizeNumberUnit(f.MaxBytes)
		}
		schedInit = a.index.UpdateSchedule()
	}
	if a.scopeDraft == nil {
		a.scopeDraft = &folderDraft{
			draft: ui.NewSignalFunc(initial, nil), customFolders: ui.NewSignalFunc(customInit, nil),
			dependencies:  ui.NewSignal(depInit),
			tab:           ui.NewSignal(initialTab),
			filterMode:    ui.NewSignal(filterModeInit),
			rules:         ui.NewSignalFunc(rulesInit, nil),
			includeExts:   ui.NewSignalFunc(includeInit, nil),
			addIncludeExt: ui.NewSignal(""),
			maxBytes:      ui.NewSignal(maxInit), customSize: ui.NewSignal(customInitSize),
			customNum: ui.NewSignal(customNumInit), customUnit: ui.NewSignal(customUnitInit),
			addExt: ui.NewSignal(""), addHasSize: ui.NewSignal(false),
			addSizeNum: ui.NewSignal(""), addSizeUnit: ui.NewSignal("MB"),
			schedEnabled: ui.NewSignal(schedInit.Enabled),
			schedStart:   ui.NewSignal(search.FormatClockTime(schedInit.StartMinute)),
			schedEnd:     ui.NewSignal(search.FormatClockTime(schedInit.EndMinute)),
			saving:       ui.NewSignal(false), problem: ui.NewSignal(""),
		}
	} else if initialTab != "dirs" {
		a.scopeDraft.tab.Set(initialTab)
	}
	p := &folderPicker{
		app:         a,
		ctx:         ctx,
		nodeCache:   make(map[string]*folderNode),
		roots:       ui.NewSignalFunc[[]*folderNode](nil, nil),
		folderDraft: a.scopeDraft,
	}
	getNode := func(path string, isCustom bool) *folderNode {
		if existing, ok := p.nodeCache[path]; ok {
			existing.custom = isCustom
			return existing
		}
		n := newFolderNode(path)
		n.custom = isCustom
		p.nodeCache[path] = n
		return n
	}
	var stdNodes []*folderNode
	for _, path := range a.folders {
		n := getNode(path, false)
		stdNodes = append(stdNodes, n)
		if a.access == nil {
			p.load(n)
		} else {
			// Listing Desktop, Documents or Downloads can itself cause a
			// macOS consent prompt. Let the user open one, or grant access.
			n.status.Set("展开查看")
		}
	}
	if a.access != nil {
		ui.Watch(a.access.granted, func(granted, _ bool) {
			if granted {
				for _, n := range stdNodes {
					p.load(n)
				}
			}
		})
	}
	otherNode := getNode("", false)
	p.rebuildRoots = func() {
		customPaths := p.customFolders.Peek()
		list := make([]*folderNode, 0, len(stdNodes)+len(customPaths)+1)
		list = append(list, stdNodes...)
		for _, path := range customPaths {
			n := getNode(path, true)
			list = append(list, n)
			if !n.started && a.access == nil {
				p.load(n)
			} else if !n.started && a.access != nil {
				n.status.Set("展开查看")
			}
		}
		list = append(list, otherNode)
		p.roots.Set(list)
	}
	p.rebuildRoots()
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
		s.When(func() bool { return !first && p.tab.Get() != "dirs" }, s.PaddingTop(20), s.PaddingBottom(16)),
		s.When(small, s.PaddingTop(10), s.PaddingBottom(14)),
	).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MaxWidth(maxW),
			s.When(func() bool { return !first }, s.Grow(1), s.Height(0)),
			s.When(tight, s.Grow(1), s.Height(0)),
			s.Gap(20), s.When(func() bool { return !first && p.tab.Get() != "dirs" }, s.Gap(12)), s.When(small, s.Gap(12)),
		).Children(func() {
			if first {
				ui.Column().Style(s.Gap(8)).Children(func() {
					ui.Row().Style(line, s.Gap(12)).Children(func() {
						ui.Show(func() bool { return !small() }, func() {
							itemIcon(iconSearch)
						})
						ui.Text("选择索引范围").Role(ui.RoleHeading).Style(s.FontSize(26), s.FontWeight(s.Semibold), s.LetterSpacing(-0.5), s.TextColor(stHeading), s.When(small, s.FontSize(20)))
					})
					ui.Show(func() bool { return !small() }, func() {
						ui.Text("电脑里所有文件名都能直接搜。勾选下面文件夹后，连里面的正文、图片文字和音视频内容也能搜到。").Style(stDetail)
					})
				})
				a.pickerModel()
			} else {
				pageHeader("索引范围", "自定义索引目录、文件类型与计划更新时段；未纳入内容索引的文件仍可搜文件名。")
				p.scopeTabs()
			}

			ui.Show(func() bool { return first || p.tab.Get() == "dirs" }, func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Gap(8),
					s.When(func() bool { return !first }, s.Grow(1), s.Height(0)),
					s.When(tight, s.Grow(1), s.Height(0)),
				).Children(func() {
					ui.Row().Style(line, s.Gap(2), s.NoShrink(true), s.MinHeight(24)).Children(func() {
						ui.Text("索引目录").Role(ui.RoleHeading).Style(flex, stSection, s.When(small, s.FontSize(16)))
						if a.desktop || a.pickFolders != nil {
							ui.ButtonBase().Label("添加目录").Disabled(p.saving).OnClick(p.chooseCustomFolders).
								Style(stLink, line, s.Height(22), s.Gap(4), s.FontSize(12)).Children(func() {
								ui.Icon(iconFolderPlus).Style(s.FontSize(13), s.NoShrink(true))
								ui.Text("添加目录").Style(s.NoWrap(true))
							})
						}
						for _, opt := range []struct {
							label string
							on    bool
						}{{"全选", true}, {"全不选", false}} {
							o := opt
							ui.Button(o.label).Style(stLink, s.Height(22), s.FontSize(12)).Disabled(p.saving).OnClick(func() {
								p.draft.Set(search.Scope{"": o.on}.WithFolders(p.allDisplayedFolders()))
							})
						}
					})
					treeH := func() float32 { return float32(len(p.roots.Get())*folderRowHeight + 2) }
					ui.Column().Style(
						s.Width(s.Fill), s.BorderWidth(1, 0, 0, 0), s.BorderColor(stHair),
						s.Height(treeH), s.MaxHeight(360), s.MinHeight(98), s.When(small, s.MinHeight(48)),
						s.When(func() bool { return !first }, s.Grow(1), s.Height(0), s.MaxHeight(10000)),
						s.When(tight, s.Grow(1), s.Height(0), s.MaxHeight(10000)),
					).Children(func() {
						tree := ui.TreeBase(p.roots, func(n *folderNode) *folderNode { return n },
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
							Label("索引文件夹")
					})
					ui.Row().Style(line, s.Padding(4, 0, 0, 0)).Children(func() {
						ui.Checkbox(p.dependencies, "也搜程序依赖和缓存里的文件名").Style(s.FontSize(12.5), s.TextColor(stSub)).
							Tooltip("包含代码依赖（如 node_modules）和软件缓存里的文件，平时一般不用开。").Disabled(p.saving)
					})
				})
			})
			ui.Show(func() bool { return !first && p.tab.Get() == "filter" }, func() {
				p.filterPanel(small)
			})
			ui.Show(func() bool { return !first && p.tab.Get() == "schedule" }, func() {
				p.schedulePanel(small)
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
							return "所有文件都在这台电脑上本地处理，不会上传"
						}
					}
					return "仅索引文件名和文件夹名"
				}).Style(flex, s.FontSize(12), s.TextColor(stSub), s.SingleLine(true),
					s.When(func() bool { return p.problem.Get() != "" }, s.TextColor(stWarning))).TooltipTruncated()
				if !first {
					ui.Button("返回").Style(stButton, s.Height(30)).OnClick(back).Disabled(p.saving)
				}
				ui.Button(func() string {
					if p.saving.Get() {
						return "正在应用…"
					}
					if first {
						return "开始索引"
					}
					return "保存范围"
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
			return "已勾选，按回车取消"
		case ui.CheckMixed:
			return "部分勾选，按回车全选"
		default:
			return "未勾选，按回车选择"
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
			ui.Show(func() bool { return row.HasChildren() && n.status.Get() == "展开查看" }, func() {
				ui.Button("展开查看").Label("查看 "+n.label+" 的子文件夹").OnClick(row.Toggle).
					Style(stLink, s.Height(22), s.FontSize(12))
			}, func() {
				ui.Text(n.status).Style(s.FontSize(12), s.FontFeatures(`"tnum"`), s.TextColor(stFaint), s.NoWrap(true), s.NoShrink(true))
			})
			if n.custom {
				ui.Button("").Label("移除目录 "+n.label).Tooltip("移除自定义目录").Style(
					s.Width(22), s.Height(22), s.Padding(0), s.Radius(6), s.BorderWidth(0), s.NoShrink(true),
					s.Background(s.Transparent), s.TextColor(stFaint),
					s.Hover(s.Background(stFill), s.TextColor(stInk)),
				).Disabled(p.saving).OnClick(func() {
					p.removeCustomFolder(n.path)
				}).Children(func() {
					ui.Icon(iconX).Style(s.FontSize(13))
				})
			}
			if row.HasChildren() {
				ui.Button("").Label("展开或收起 "+n.label).Style(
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
					ui.Text("本地语义搜索").Style(stTitle, s.NoWrap(true))
					ui.Show(func() bool { return a.loading.Get() != "" }, func() {
						ui.Text(a.loading).Style(stDetail, s.FontFeatures(`"tnum"`), s.SingleLine(true))
					}, func() {
						ui.Text("忘了原话也能按意思找文件 · 需下载约 865 MB 离线包").Style(stDetail, s.SingleLine(true)).
							Tooltip("EmbeddingGemma 2，来自 hf-mirror.com")
					})
				})
				ui.Show(func() bool { return a.loading.Get() != "" }, func() {
					ui.Button(func() string {
						if a.downloaded.Get() >= 0 {
							return "取消下载"
						}
						return "取消"
					}).Style(stButton).OnClick(a.cancelModel)
				}, func() {
					ui.Show(func() bool { return a.server.Get() != nil }, func() {
						ui.Row().Style(line, s.Gap(4), s.NoShrink(true)).Children(func() {
							settingIcon(iconCheck, 14)
							ui.Text("模型已就绪").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(stInk))
						})
					}, func() {
						ui.Text(func() string {
							if a.modelError.Get() != "" {
								return "模型暂不可用"
							}
							return "语义搜索已关闭"
						}).Style(s.FontSize(12), s.TextColor(stFaint), s.NoWrap(true)).Tooltip(a.modelError.Peek())
						ui.Button(func() string {
							if a.modelError.Get() != "" {
								return "重试"
							}
							return "开启"
						}).Style(stButton).
							OnClick(func() { a.toggleModel(!embedding.Installed(a.models)) })
					})
				})
			})
			ui.Show(func() bool {
				return a.loading.Get() != "" && (a.downloaded.Get() >= 0 || !c.Preferences().ReduceMotion)
			}, func() {
				progressBar(a.fraction, "模型下载进度")
			})
		})
	})
}
