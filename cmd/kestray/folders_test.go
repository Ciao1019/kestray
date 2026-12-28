package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
