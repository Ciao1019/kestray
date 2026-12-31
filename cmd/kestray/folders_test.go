package main

import (
	"archive/zip"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"kestray/internal/embedding"
	"kestray/internal/search"
)

func folderFixture(t *testing.T) (string, []string, *search.Index) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for i, name := range []string{"Documents", "Pictures", "Movies", "Music", "Desktop", "Downloads"} {
		path := filepath.Join(root, name)
		paths = append(paths, path)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		for j := range (i + 1) * 3 {
			if err := os.WriteFile(filepath.Join(path, fmt.Sprintf("dummy%d.bin", j)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range []string{"Archive", "Projects", ".git", strings.Repeat("较长的文件夹名称", 8)} {
		if err := os.Mkdir(filepath.Join(paths[0], name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(paths[0], "Projects", "work.md"): "项目资料",
		filepath.Join(paths[0], "Archive", "old.md"):   "归档内容",
		filepath.Join(paths[1], "other.md"):            "别处内容",
		filepath.Join(root, "outside.md"):              "其他位置",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { idx.Close() })
	return root, paths, idx
}

func TestFolderPicker(t *testing.T) {
	root, folders, idx := folderFixture(t)
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	launch := func() (*client, *ui.Tester) {
		a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
		a.folders = folders
		tt := ui.NewTester(a.view, 980, 660)
		tt.SetReduceMotion(true)
		settle(a, tt)
		return a, tt
	}
	a, tt := launch()
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := tt.Click(label); err != nil {
				t.Fatal(err, tt.Texts())
			}
			settle(a, tt)
		}
	}
	if !tt.HasText("Documents") || !tt.HasText("Downloads") || len(a.drives.Peek()) > 0 || a.loading.Peek() != "" {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "folders")
	tt.SetDark(true)
	capture(t, tt, "folders-dark")
	if err := tt.Focus("索引文件夹"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyRight)
	settle(a, tt)
	if !tt.HasText("Projects") || tt.HasText(".git") {
		t.Fatal(tt.Texts())
	}
	click("全不选", "Projects")
	if row, ok := tt.AccessByRole(ui.RoleTreeItem, "Projects"); !ok || !strings.Contains(row.Description, "已勾选") {
		t.Fatal("screen reader missing selection", row)
	}
	capture(t, tt, "folders-expanded")
	tt.Resize(540, 410)
	capture(t, tt, "folders-small")
	click("开始索引")
	if a.choosing.Peek() || a.totals.Peek().Texts != 1 || a.totals.Peek().Read != 1 {
		t.Fatalf("partial selection not applied: %v, %+v", tt.Texts(), a.totals.Peek())
	}
	for q, want := range map[string]int{"项目资料": 1, "归档内容": 0, "old.md": 1, "别处内容": 0, "其他位置": 0, "outside.md": 1} {
		if hits, err := idx.Search(t.Context(), q, ""); err != nil || len(hits) != want {
			t.Fatalf("%s got %v %v", q, hits, err)
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
	a, tt = launch()
	if a.choosing.Peek() || a.totals.Peek().Texts != 1 {
		t.Fatal(tt.Texts())
	}
	tt.Resize(540, 440)
	capture(t, tt, "scope-settings-small")
	click("索引范围", "全选", "保存范围")
	if a.totals.Peek().Read != 4 {
		t.Fatal(tt.Texts())
	}
	const dependencies = "也搜程序依赖和缓存里的文件名"
	click("索引范围", "全不选", dependencies, "返回")
	if a.totals.Peek().Read != 4 || a.choosing.Peek() || idx.DependencyNames() {
		t.Fatal(tt.Texts())
	}
	click("索引范围", dependencies, "保存范围")
	if !idx.DependencyNames() || a.totals.Peek().Read != 4 {
		t.Fatal("dependency-only change not applied", tt.Texts())
	}
	click("索引范围", "全不选", "保存范围")
	if a.totals.Peek().Texts != 0 || a.scope.Includes(folders[0]) {
		t.Fatal(tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

func TestFolderPickerContentFilter(t *testing.T) {
	root, folders, idx := folderFixture(t)
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := idx.SetScope(t.Context(), search.Scope{"": true}); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(folders[0], "data.json"): `{"token":"过滤JSON正文"}`,
		filepath.Join(folders[0], "big.txt"):   "超大TXT正文" + strings.Repeat(" ", 2500),
		filepath.Join(folders[0], "small.md"):  "保留MD正文",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	launch := func() (*client, *ui.Tester) {
		a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
		a.folders = folders
		tt := ui.NewTester(a.view, 980, 660)
		tt.SetReduceMotion(true)
		settle(a, tt)
		return a, tt
	}
	a, tt := launch()
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q failed: %v\ntexts: %v", label, err, tt.Texts())
		}
		settle(a, tt)
	}

	click("索引范围")
	if !tt.HasText("索引过滤") {
		t.Fatal(tt.Texts())
	}
	click("索引过滤")
	if !tt.HasText("暂未添加类型规则，当前按默认规则索引内容") {
		t.Fatal(tt.Texts())
	}

	// 1. Toggle preset .json pill -> active rule chip appears.
	click("快捷过滤 .json")
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除规则 .json"); !ok {
		t.Fatalf("expected .json rule chip, got %v", tt.Texts())
	}

	// 2. Add custom per-extension size rule via visual controls (.log > 1KB).
	a.scopeDraft.addExt.Set("log")
	tt.Frame()
	click("超过大小")
	a.scopeDraft.addSizeNum.Set("1")
	tt.Frame()
	click("规则单位 KB")
	click("添加规则")
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除规则 .log > 1KB"); !ok {
		t.Fatalf("expected .log > 1KB rule chip, got %v", tt.Texts())
	}
	if a.scopeDraft.addExt.Peek() != "" || a.scopeDraft.addSizeNum.Peek() != "" {
		t.Fatalf("expected composer inputs cleared after add")
	}

	// 3. Invalid custom global size limit shows error and keeps picker open.
	click("自定义")
	a.scopeDraft.customNum.Set("-5")
	tt.Frame()
	click("保存范围")
	if !a.choosing.Peek() || !tt.HasText("单文件大小上限格式无效，请填写如 50MB、500KB 或留空") {
		t.Fatalf("expected validation error to keep picker open, got %v", tt.Texts())
	}

	// 4. Valid custom global size limit (2 KB) + capture light/dark/small snapshots.
	a.scopeDraft.customNum.Set("2")
	tt.Frame()
	click("上限单位 KB")
	tt.SetDark(false)
	tt.Resize(980, 660)
	tt.Frame()
	capture(t, tt, "scope-filter-visual-light")
	tt.SetDark(true)
	tt.Frame()
	capture(t, tt, "scope-filter-visual-dark")
	tt.SetDark(false)
	tt.Resize(540, 440)
	tt.Frame()
	capture(t, tt, "scope-filter-visual-small")
	tt.Resize(980, 660)
	tt.Frame()

	// 5. Save and verify search index behavior.
	click("保存范围")
	if a.choosing.Peek() {
		t.Fatalf("expected picker to close after save, got %v", tt.Texts())
	}
	want := search.ContentFilter{
		Rules:    []search.ExtRule{{Ext: ".json"}, {Ext: ".log", MaxBytes: 1024}},
		MaxBytes: 2048,
	}
	if !idx.ContentFilter().Equal(want) {
		t.Fatalf("unexpected filter saved: %+v", idx.ContentFilter())
	}
	for q, n := range map[string]int{
		"过滤JSON正文":  0,
		"data.json": 1,
		"超大TXT正文":   0,
		"big.txt":   1,
		"保留MD正文":    1,
	} {
		if hits, err := idx.Search(t.Context(), q, ""); err != nil || len(hits) != n {
			t.Fatalf("query %q got %d hits (%v), want %d", q, len(hits), err, n)
		}
	}

	// 6. Reopen and verify active count badge + restored visual chips/inputs.
	click("索引范围")
	if !tt.HasText("3") {
		t.Fatalf("expected active filter count badge 3, got %v", tt.Texts())
	}
	click("索引过滤")
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除规则 .json"); !ok {
		t.Fatalf("expected restored .json chip")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除规则 .log > 1KB"); !ok {
		t.Fatalf("expected restored .log > 1KB chip")
	}
	if !a.scopeDraft.customSize.Peek() || a.scopeDraft.customNum.Peek() != "2" || a.scopeDraft.customUnit.Peek() != "KB" {
		t.Fatalf("expected restored custom size 2KB, got custom=%v num=%q unit=%q",
			a.scopeDraft.customSize.Peek(), a.scopeDraft.customNum.Peek(), a.scopeDraft.customUnit.Peek())
	}

	// 7. Remove .json chip and reset size limit to 默认.
	click("移除规则 .json")
	click("默认")
	click("保存范围")
	if !idx.ContentFilter().Equal(search.ContentFilter{Rules: []search.ExtRule{{Ext: ".log", MaxBytes: 1024}}}) {
		t.Fatalf("expected updated filter after chip removal, got %+v", idx.ContentFilter())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

func writeTestZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFolderPickerCustomDirectories(t *testing.T) {
	root, folders, idx := folderFixture(t)
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := idx.SetScope(t.Context(), search.Scope{"": false}); err != nil {
		t.Fatal(err)
	}
	customDir := filepath.Join(root, "CustomWork")
	if err := os.Mkdir(customDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customDir, "spec.md"), []byte("自定义目录令牌"), 0600); err != nil {
		t.Fatal(err)
	}
	launch := func() (*client, *ui.Tester) {
		a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
		a.folders = folders
		a.pickFolders = func() ([]string, error) { return []string{customDir}, nil }
		tt := ui.NewTester(a.view, 980, 660)
		tt.SetReduceMotion(true)
		settle(a, tt)
		return a, tt
	}
	a, tt := launch()
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q failed: %v\ntexts: %v", label, err, tt.Texts())
		}
		settle(a, tt)
	}

	click("索引范围")
	click("添加目录")
	if !tt.HasText("CustomWork") {
		t.Fatalf("expected added custom directory CustomWork, got %v", tt.Texts())
	}
	click("保存范围")
	if a.choosing.Peek() {
		t.Fatalf("expected picker closed after saving custom folder, got %v", tt.Texts())
	}
	if !a.scope.Includes(customDir) {
		t.Fatalf("expected customDir included in scope, got %v", a.scope)
	}
	for q, want := range map[string]int{"自定义目录令牌": 1, "其他位置": 0} {
		if hits, err := idx.Search(t.Context(), q, ""); err != nil || len(hits) != want {
			t.Fatalf("query %q got %d (%v), want %d", q, len(hits), err, want)
		}
	}

	// Reopen and verify CustomWork is restored and can be removed.
	click("索引范围")
	if !tt.HasText("CustomWork") {
		t.Fatalf("expected CustomWork persisted in picker, got %v", tt.Texts())
	}
	click("移除目录 CustomWork")
	if tt.HasText("CustomWork") {
		t.Fatalf("expected CustomWork removed from list, got %v", tt.Texts())
	}
	click("保存范围")
	if a.scope.Includes(customDir) {
		t.Fatalf("expected customDir removed from scope, got %v", a.scope)
	}
	for q, want := range map[string]int{"自定义目录令牌": 0, "spec.md": 1} {
		if hits, err := idx.Search(t.Context(), q, ""); err != nil || len(hits) != want {
			t.Fatalf("after removal query %q got %d (%v), want %d", q, len(hits), err, want)
		}
	}

	// Symlinked custom directory resolves to canonical target and indexes content.
	realTarget := filepath.Join(root, "RealTarget")
	linkDir := filepath.Join(root, "LinkTarget")
	if err := os.Mkdir(realTarget, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realTarget, "linked.md"), []byte("软链接目录令牌"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, linkDir); err != nil {
		t.Fatal(err)
	}
	a.pickFolders = func() ([]string, error) { return []string{linkDir}, nil }
	click("索引范围")
	click("添加目录")
	click("保存范围")
	if !a.scope.Includes(realTarget) {
		t.Fatalf("expected symlink target %q included in scope, got %v", realTarget, a.scope)
	}
	if hits, err := idx.Search(t.Context(), "软链接目录令牌", ""); err != nil || len(hits) != 1 {
		t.Fatalf("expected symlinked folder content indexed, got %v %v", hits, err)
	}

	// Adding then removing a parent of standard folders preserves standard folder scope entries.
	a.pickFolders = func() ([]string, error) { return []string{root}, nil }
	click("索引范围")
	click("全不选")
	click("Documents")
	click("添加目录")
	if !tt.HasText(filepath.Base(root)) {
		t.Fatalf("expected parent dir %q added, got %v", filepath.Base(root), tt.Texts())
	}
	click("移除目录 " + filepath.Base(root))
	if !a.scopeDraft.draft.Peek().Includes(folders[0]) {
		t.Fatalf("expected standard folder Documents preserved after removing parent, got %v", a.scopeDraft.draft.Peek())
	}
	click("返回")

	// Closing the picker while the OS folder dialog is pending still resets pickingFolders.
	unblock := make(chan struct{})
	a.pickFolders = func() ([]string, error) {
		<-unblock
		return []string{customDir}, nil
	}
	click("索引范围")
	if err := tt.Click("添加目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.pickingFolders {
		t.Fatal("expected pickingFolders=true while dialog pending")
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	close(unblock)
	settle(a, tt)
	if a.pickingFolders {
		t.Fatal("expected pickingFolders reset after picker unmounted")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

func TestFolderPickerIncludeFileTypes(t *testing.T) {
	root, folders, idx := folderFixture(t)
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := idx.SetScope(t.Context(), search.Scope{"": true}); err != nil {
		t.Fatal(err)
	}
	writeTestZip(t, filepath.Join(folders[0], "doc.docx"), map[string]string{
		"word/document.xml": `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>办公Word令牌</w:t></w:r></w:p></w:body></w:document>`,
	})
	writeTestZip(t, filepath.Join(folders[0], "book.xlsx"), map[string]string{
		"xl/worksheets/sheet1.xml": `<?xml version="1.0"?><worksheet><sheetData><row><c t="inlineStr"><is><t>办公Excel令牌</t></is></c></row></sheetData></worksheet>`,
	})
	writeTestZip(t, filepath.Join(folders[0], "deck.pptx"), map[string]string{
		"ppt/slides/slide1.xml": `<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>办公PPT令牌</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
	})
	if err := os.WriteFile(filepath.Join(folders[0], "plain.txt"), []byte("忽略TXT令牌"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folders[0], "data.json"), []byte(`{"k":"忽略JSON令牌"}`), 0600); err != nil {
		t.Fatal(err)
	}

	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
	a.folders = folders
	tt := ui.NewTester(a.view, 980, 660)
	defer tt.Close()
	tt.SetReduceMotion(true)
	settle(a, tt)

	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q failed: %v\ntexts: %v", label, err, tt.Texts())
		}
		settle(a, tt)
	}

	click("索引范围")
	click("索引过滤")
	click("仅索引指定类型")
	// Empty include list must fail validation and keep picker open.
	click("保存范围")
	if !a.choosing.Peek() || !tt.HasText("请至少选择一种要索引的文件类型，或切换为排除模式") {
		t.Fatalf("expected empty include validation error, got %v", tt.Texts())
	}
	click("Word")
	click("Excel")
	click("PPT")
	click("保存范围")
	if a.choosing.Peek() {
		t.Fatalf("expected picker closed after saving include mode, got %v", tt.Texts())
	}
	for q, want := range map[string]int{
		"办公Word令牌":  1,
		"办公Excel令牌": 1,
		"办公PPT令牌":   1,
		"忽略TXT令牌":   0,
		"plain.txt": 1,
		"忽略JSON令牌":  0,
		"data.json": 1,
	} {
		if hits, err := idx.Search(t.Context(), q, ""); err != nil || len(hits) != want {
			t.Fatalf("query %q got %d (%v), want %d", q, len(hits), err, want)
		}
	}
	click("索引范围")
	click("索引过滤")
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除类型 .docx"); !ok {
		t.Fatalf("expected restored .docx chip, got %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除类型 .xlsx"); !ok {
		t.Fatalf("expected restored .xlsx chip, got %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除类型 .pptx"); !ok {
		t.Fatalf("expected restored .pptx chip, got %v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

func TestFolderPickerUpdateSchedule(t *testing.T) {
	root, folders, idx := folderFixture(t)
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := idx.SetScope(t.Context(), search.Scope{"": true}); err != nil {
		t.Fatal(err)
	}
	var current atomic.Pointer[time.Time]
	setTime := func(ts time.Time) { current.Store(&ts) }
	setTime(time.Date(2026, 12, 31, 14, 0, 0, 0, time.Local))
	ctx, cancel := context.WithCancel(t.Context())
	a := newClient(ctx, idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
	a.folders = folders
	a.now = func() time.Time { return *current.Load() }
	defer func() {
		a.stopSchedulerLoop()
		cancel()
		a.workers.Wait()
	}()
	tt := ui.NewTester(a.view, 980, 660)
	defer tt.Close()
	tt.SetReduceMotion(true)
	settle(a, tt)

	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q failed: %v\ntexts: %v", label, err, tt.Texts())
		}
		settle(a, tt)
	}

	click("索引范围")
	click("计划更新")
	click("计划时段更新")
	click("夜间 22:00 - 06:00")
	click("保存范围")
	if a.choosing.Peek() {
		t.Fatalf("expected picker closed after saving schedule, got %v", tt.Texts())
	}
	if !a.scheduleWaiting.Peek() || !a.paused.Peek() || !strings.Contains(a.shortStatus(), "22:00") {
		t.Fatalf("expected waiting for schedule outside window: waiting=%v paused=%v status=%q",
			a.scheduleWaiting.Peek(), a.paused.Peek(), a.shortStatus())
	}
	wantSched := search.UpdateSchedule{Enabled: true, StartMinute: 22 * 60, EndMinute: 6 * 60}
	if got := idx.UpdateSchedule(); got != wantSched {
		t.Fatalf("persisted schedule = %+v, want %+v", got, wantSched)
	}

	// Manual refresh outside the window runs once and returns to waiting.
	a.refresh()
	settle(a, tt)
	if !a.scheduleWaiting.Peek() || !a.paused.Peek() {
		t.Fatalf("expected manual refresh outside window to return to waiting: waiting=%v paused=%v",
			a.scheduleWaiting.Peek(), a.paused.Peek())
	}

	// Saving a scope/filter change outside the window must keep drives populated and update totals.
	click("索引范围")
	click("索引过滤")
	click("快捷过滤 .json")
	click("保存范围")
	if len(a.drives.Peek()) == 0 {
		t.Fatal("expected drives to stay populated after saving scope outside schedule window")
	}
	if !a.scheduleWaiting.Peek() || !a.paused.Peek() {
		t.Fatalf("expected still waiting after saving scope outside window: waiting=%v paused=%v",
			a.scheduleWaiting.Peek(), a.paused.Peek())
	}

	// Explicit manual pause outside the window must not be overwritten by evaluateSchedule.
	a.pause()
	a.evaluateSchedule()
	if !a.userPaused || a.scheduleWaiting.Peek() {
		t.Fatalf("expected evaluateSchedule to respect userPaused outside window: userPaused=%v waiting=%v",
			a.userPaused, a.scheduleWaiting.Peek())
	}
	a.userPaused = false

	// Entering the window starts automatic sync.
	setTime(time.Date(2026, 12, 31, 23, 0, 0, 0, time.Local))
	a.evaluateSchedule()
	settle(a, tt)
	if a.scheduleWaiting.Peek() || a.paused.Peek() {
		t.Fatalf("expected active sync inside schedule window: waiting=%v paused=%v",
			a.scheduleWaiting.Peek(), a.paused.Peek())
	}

	// Leaving the window pauses again.
	setTime(time.Date(2027, 1, 1, 7, 0, 0, 0, time.Local))
	a.evaluateSchedule()
	tt.Frame()
	if !a.scheduleWaiting.Peek() || !a.paused.Peek() {
		t.Fatalf("expected paused after leaving schedule window: waiting=%v paused=%v",
			a.scheduleWaiting.Peek(), a.paused.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

// A blocked request lets the UI exercise cancellation without touching the network.
type blockedDownload struct{ started chan struct{} }

func (d blockedDownload) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case d.started <- struct{}{}:
		<-r.Context().Done()
		return nil, r.Context().Err()
	default:
		return nil, os.ErrPermission
	}
}

func TestAutomaticDownload(t *testing.T) {
	root, folders, idx := folderFixture(t)
	t.Setenv("KESTRAY_LLAMA_SERVER", filepath.Join(root, "test-server"))
	transport := http.DefaultTransport
	d := blockedDownload{make(chan struct{}, 1)}
	http.DefaultTransport = d
	defer func() { http.DefaultTransport = transport }()
	ctx, cancel := context.WithCancel(t.Context())
	a := newClient(ctx, idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
	a.folders = folders
	a.access = pendingDiskAccess()
	defer func() { cancel(); a.workers.Wait() }()
	tt := ui.NewTester(a.view, 980, 660)
	tt.SetDark(true)
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for (len(d.started) == 0 || !tt.HasText("打开隐私设置")) && time.Now().Before(deadline) {
		tt.Advance(time.Second / 10)
		time.Sleep(time.Millisecond * 5)
	}
	if len(d.started) == 0 || !tt.HasText("取消下载") || !tt.HasText("Documents") {
		t.Fatal(tt.Texts())
	}
	a.downloaded.Set(embedding.ModelBytes() * 35 / 100)
	a.loading.Set("下载模型 · 309.9 / 864.7 MB  35%")
	tt.Frame()
	capture(t, tt, "setup-download")
	tt.SetDark(false)
	capture(t, tt, "setup-download-light")
	tt.SetDark(true)
	tt.Resize(540, 410)
	capture(t, tt, "setup-download-small")
	if err := tt.Click("取消下载"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if !tt.HasText("语义搜索已关闭") || a.notice.Peek() != "" {
		t.Fatal(tt.Texts())
	}
	if auto, err := idx.AutoModel(t.Context()); err != nil || auto {
		t.Fatal(err, "canceled automatic download must stay off")
	}
	if err := tt.Click("开启"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if !tt.HasText("重试") || !tt.HasText("模型暂不可用") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("开始索引"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if a.totals.Peek().Read != 3 || a.server.Peek() != nil {
		t.Fatal(tt.Texts())
	}
}
