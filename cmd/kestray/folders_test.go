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
