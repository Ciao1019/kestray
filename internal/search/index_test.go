package search

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/audio"
	"kestray/internal/embedding"
	"kestray/internal/extract"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tempIndex(t *testing.T) (*Index, string) {
	t.Helper()
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	check(t, err)
	idx, err := Open(t.TempDir())
	check(t, err)
	t.Cleanup(func() { idx.Close() })
	check(t, idx.SetRoots(t.Context(), []string{root}))
	return idx, root
}

func matches(t *testing.T, x *Index, q, kind string, n int) []Hit {
	t.Helper()
	hits, err := x.Search(t.Context(), q, kind)
	check(t, err)
	if len(hits) != n {
		t.Fatalf("%q (%s) got %d hits, want %d: %v", q, kind, len(hits), n, hits)
	}
	return hits
}

func scan(ctx context.Context, x *Index) (Progress, error) {
	p, err := x.ScanNames(ctx, nil)
	if err != nil {
		return p, err
	}
	content, err := x.Extract(ctx, nil)
	p.Failed += content.Failed
	return p, err
}

func TestPrivateLicensingDirectory(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	private := filepath.Join(root, "licensing")
	index, err := Open(filepath.Join(root, "index"), private)
	check(t, err)
	defer index.Close()
	check(t, os.Mkdir(private, 0700))
	path := filepath.Join(private, "state.json")
	check(t, os.WriteFile(path, []byte("internalRecord"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "visible.txt"), []byte("sample"), 0600))
	check(t, index.SetRoots(ctx, []string{root}))
	check(t, index.SetScope(ctx, Scope{"": true, root: true, private: true}))
	_, err = scan(ctx, index)
	check(t, err)
	matches(t, index, "visible", "", 1)
	matches(t, index, "state.json", "", 0)
	if !index.IgnoreChange(path) {
		t.Fatal("private file visible to watcher")
	}
	if (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && !index.IgnoreChange(filepath.Join(root, "Licensing", "state.json")) {
		t.Fatal("case variant exposed private file to watcher")
	}
	if _, err = index.SyncDirectory(ctx, root, private); err != nil {
		t.Fatal(err)
	}
	matches(t, index, "internalRecord", "", 0)
	if err := index.SetRoots(ctx, []string{private}); err == nil {
		t.Fatal("private license directory became an index root")
	}
}

func TestRefreshAndRemove(t *testing.T) {
	ctx := t.Context()
	x, root := tempIndex(t)
	write := func(name, content string) { check(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0600)) }
	write("笔记.md", strings.Repeat("a", 896)+"CrossBoundary 切 换 状 态 中文 100%_ abc\"def")
	write("Ticket-03.dat", "not text")
	write(".hidden.txt", "隐藏文件")
	check(t, os.Mkdir(filepath.Join(root, "sub"), 0700))
	if err := x.SetRoots(ctx, []string{x.private}); err == nil {
		t.Fatal("index must not index itself")
	}
	p, err := scan(ctx, x)
	check(t, err)
	if p.Updated != 4 || p.Failed != 0 {
		t.Fatal(p)
	}
	matches(t, x, "", "", 2)
	matches(t, x, "笔记", "", 1)
	matches(t, x, "状态", "doc", 1)
	matches(t, x, "切换状态", "", 1)
	matches(t, x, "文", "", 1)
	matches(t, x, "状态", "pdf", 0)
	matches(t, x, "100%_", "", 1)
	matches(t, x, "abc\"def", "", 1)
	matches(t, x, "隐藏", "", 0)
	matches(t, x, "ticket-03", "", 1)
	matches(t, x, "not text", "", 0)
	h := matches(t, x, "crossboundary", "", 1)[0]
	if !strings.Contains(h.Excerpt("CrossBoundary", 45), "CrossBoundary") {
		t.Fatal(h)
	}
	p, err = scan(ctx, x)
	check(t, err)
	if p.Updated != 0 {
		t.Fatal(p)
	}
	write("笔记.md", "修改后的正文")
	check(t, os.Remove(filepath.Join(root, "Ticket-03.dat")))
	_, err = scan(ctx, x)
	check(t, err)
	matches(t, x, "票据", "", 0)
	matches(t, x, "ticket-03", "", 0)
	matches(t, x, "切换状态", "", 0)
	matches(t, x, "修改后的正文", "", 1)
	check(t, x.SetRoots(ctx, []string{t.TempDir()}))
	matches(t, x, "", "", 0)
	matches(t, x, "修改后", "", 0)
	if _, err := os.Stat(filepath.Join(root, "笔记.md")); err != nil {
		t.Fatal("removed original file")
	}
}

func TestOfflineAndCancelledScan(t *testing.T) {
	x, root := tempIndex(t)
	check(t, os.WriteFile(filepath.Join(root, "file.txt"), []byte("原有索引"), 0600))
	_, err := scan(t.Context(), x)
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := scan(ctx, x); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	offline := filepath.Join(t.TempDir(), "offline")
	check(t, os.Rename(root, offline))
	p, err := scan(t.Context(), x)
	check(t, err)
	if p.Failed != 1 {
		t.Fatal(p)
	}
	matches(t, x, "原有索引", "", 1)
}

func TestPageLocationsAndPersistence(t *testing.T) {
	x, root := tempIndex(t)
	path := filepath.Join(root, "notes.pdf")
	check(t, os.WriteFile(path, nil, 0600))
	_, err := x.ScanNames(t.Context(), nil)
	check(t, err)
	pages := []extract.Page{{Number: 1, Text: "另一页"}, {Number: 2, Text: "收货地址"}, {Number: 3, Text: "收货地址", OCR: true}}
	var id int64
	check(t, x.db.QueryRow("SELECT id FROM files WHERE path=?", path).Scan(&id))
	check(t, x.storePages(t.Context(), id, "", pages))
	check(t, x.Close())
	index, err := Open(x.private)
	check(t, err)
	defer index.Close()
	hits := matches(t, index, "收货地址", "pdf", 2)
	if hits[0].Page != 2 || hits[1].Location() != "第 3 页" || hits[1].Source != "ocr" {
		t.Fatal(hits)
	}
}

type fakeModel struct{ calls int }

func (f *fakeModel) Document(context.Context, string, string) (embedding.Vector, error) {
	f.calls++
	return embedding.Vector{1}, nil
}
func (f *fakeModel) Query(_ context.Context, q string) (embedding.Vector, error) {
	if q == "音乐" {
		return embedding.Vector{0, 1}, nil
	}
	if q == "无关" {
		return embedding.Vector{0, 0, 1}, nil
	}
	return embedding.Vector{1}, nil
}
func (f *fakeModel) Media(_ context.Context, mime string, data []byte) (embedding.Vector, error) {
	f.calls++
	if mime != "audio/wav" || string(data[:4]) != "RIFF" {
		return embedding.Vector{}, errors.New("bad media request")
	}
	if f.calls == 2 {
		return embedding.Vector{0, 0, 0, 1}, nil
	}
	return embedding.Vector{0, 1}, nil
}

func TestVectorsAndSegments(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("项目预算和明细表"), 0600))
	var wav bytes.Buffer
	check(t, audio.NewSound(16000, 1, make([]float32, 16000*12)).WriteWAV(&wav))
	check(t, os.WriteFile(filepath.Join(root, "b.wav"), wav.Bytes(), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	model := new(fakeModel)
	p, err := x.Encode(ctx, model, nil)
	check(t, err)
	if p.Updated != 2 || p.Failed != 0 || model.calls != 3 {
		t.Fatal(p, model.calls)
	}
	_, err = x.Encode(ctx, model, nil)
	check(t, err)
	if model.calls != 3 {
		t.Fatal("unchanged files re-encoded")
	}
	hits, err := x.Related(ctx, model, "明年要花多少钱", "", nil)
	check(t, err)
	if len(hits) != 1 || !hits[0].Semantic || hits[0].Kind != "doc" {
		t.Fatal(hits)
	}
	hits, err = x.Related(ctx, model, "音乐", "audio", nil)
	check(t, err)
	if len(hits) != 1 || hits[0].Location() != "00:10 – 00:12" {
		t.Fatal(hits)
	}
	hits, err = x.Related(ctx, model, "无关", "", nil)
	check(t, err)
	if len(hits) != 0 {
		t.Fatal(hits)
	}
	hits, err = x.Related(ctx, model, "预算", "", matches(t, x, "预算", "", 1))
	check(t, err)
	if len(hits) != 1 || hits[0].Semantic {
		t.Fatal(hits)
	}
	check(t, x.SetRoots(ctx, []string{t.TempDir()}))
	hits, err = x.Related(ctx, model, "音乐", "audio", nil)
	check(t, err)
	if len(hits) != 0 {
		t.Fatal("offline volume in semantic results")
	}
	check(t, x.SetRoots(ctx, []string{root}))
	check(t, os.Remove(filepath.Join(root, "a.md")))
	check(t, os.Remove(filepath.Join(root, "b.wav")))
	_, err = scan(ctx, x)
	check(t, err)
	var n int
	check(t, x.db.QueryRow("SELECT count(*) FROM vectors").Scan(&n))
	if n != 0 {
		t.Fatal("orphan vectors", n)
	}
}

func TestWholeMachine(t *testing.T) {
	ctx := t.Context()
	x, root := tempIndex(t)
	external, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	write := func(dir, name, body string) {
		path := filepath.Join(dir, name)
		check(t, os.MkdirAll(filepath.Dir(path), 0700))
		check(t, os.WriteFile(path, []byte(body), 0600))
	}
	write(root, "Users/local/Documents/合同.md", "甲方委托乙方")
	write(external, "任意目录/报价单.txt", "最终价格")
	write(root, "Windows/Drivers/driver.txt", "系统内容")
	write(root, ".ssh/密钥.txt", "机密信息")
	write(root, ".hidden.txt", "隐藏内容")
	write(root, ".env.local", "secret")
	if err := os.Symlink(external, filepath.Join(root, "shortcut")); err != nil {
		t.Log(err)
	}
	// A previous manual selection must not hide the rest of the computer.
	check(t, x.SetRoots(ctx, []string{filepath.Join(root, "Users/local/Documents")}))
	_, err = scan(ctx, x)
	check(t, err)
	check(t, x.SetRoots(ctx, []string{root, external}))
	_, err = x.ScanNames(ctx, nil)
	check(t, err)
	matches(t, x, "合同.md", "", 1)
	matches(t, x, "报价单", "", 1)
	matches(t, x, "任意目录", Directory, 1)
	matches(t, x, "最终价格", "", 0)
	matches(t, x, "driver", "doc", 1)
	matches(t, x, "密钥", "", 0)
	matches(t, x, ".env", "", 0)
	matches(t, x, ".hidden", "", 1)
	// No new filename work on the next pass, but pending content is resumed.
	p, err := scan(ctx, x)
	check(t, err)
	if p.Updated != 0 || p.Failed != 0 {
		t.Fatal(p)
	}
	matches(t, x, "甲方委托乙方", "", 1)
	matches(t, x, "最终价格", "", 1)
	matches(t, x, "系统内容", "", 0)
	matches(t, x, "隐藏内容", "", 0)
	m := new(fakeModel)
	p, err = x.Encode(ctx, m, nil)
	check(t, err)
	if m.calls != 2 {
		t.Fatal("metadata-only file leaked into inference", p, m.calls)
	}
	check(t, x.SetRoots(ctx, []string{root}))
	matches(t, x, "最终价格", "", 0)
	matches(t, x, "报价单", "", 0)
	check(t, x.SetRoots(ctx, []string{root, external}))
	matches(t, x, "最终价格", "", 1)
}

func TestDirectoryChanges(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	sub := filepath.Join(root, "项目A")
	check(t, os.Mkdir(sub, 0700))
	check(t, os.WriteFile(filepath.Join(sub, "新建.txt"), []byte("原始文案"), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	syncDir := func(path string) {
		_, err = x.SyncDirectory(ctx, root, path)
		check(t, err)
		_, err = x.Extract(ctx, nil)
		check(t, err)
	}
	check(t, os.Rename(sub, filepath.Join(root, "项目B")))
	syncDir(root)
	matches(t, x, "项目A", "", 0)
	matches(t, x, "原始文案", "", 1)
	sub = filepath.Join(root, "项目B")
	path := filepath.Join(sub, "新建.txt")
	check(t, os.WriteFile(path, []byte("新文案已经完成"), 0600))
	syncDir(sub)
	matches(t, x, "原始文案", "", 0)
	matches(t, x, "新文案已经完成", "", 1)
	check(t, os.Remove(path))
	syncDir(sub)
	matches(t, x, "新文案已经完成", "", 0)
	matches(t, x, "新建.txt", "", 0)
}

func TestPartialIndexSearchAndResume(t *testing.T) {
	x, root := tempIndex(t)
	for i := range 300 {
		check(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("样本%03d.md", i)), []byte("后续正文"), 0600))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := x.ScanNames(ctx, func(p Progress) {
		if p.Processed >= 256 {
			matches(t, x, "样本001.md", "", 1)
			matches(t, x, "后续正文", "", 0)
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p, err := scan(t.Context(), x)
	check(t, err)
	if p.Updated != 44 {
		t.Fatal(p)
	}
	matches(t, x, "样本299.md", "", 1)
	matches(t, x, "后续正文", "", 100)
}

func TestDurableTotals(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	checkTotals := func(want Totals) {
		t.Helper()
		got, err := x.Totals(ctx)
		check(t, err)
		if got != want {
			t.Fatalf("progress %+v, want %+v", got, want)
		}
	}
	checkTotals(Totals{})
	dir := filepath.Join(root, "测试目录")
	check(t, os.Mkdir(dir, 0700))
	path := filepath.Join(dir, "笔记.md")
	check(t, os.WriteFile(path, []byte("笔记正文"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "other.dat"), nil, 0600))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	checkTotals(Totals{Entries: 3, Texts: 1, Eligible: 1})
	_, err = x.Extract(ctx, nil)
	check(t, err)
	checkTotals(Totals{Entries: 3, Texts: 1, Read: 1, Eligible: 1})
	_, err = x.Encode(ctx, &fakeModel{}, nil)
	check(t, err)
	checkTotals(Totals{Entries: 3, Texts: 1, Read: 1, Eligible: 1, Encoded: 1})
	check(t, x.SetAutoModel(ctx, false))
	check(t, x.Close())
	x, err = Open(x.private)
	check(t, err)
	defer x.Close()
	if enabled, err := x.AutoModel(ctx); err != nil || enabled {
		t.Fatal("auto model setting lost", err)
	}
	if enabled, err := x.IslandEnabled(ctx); err != nil || !enabled {
		t.Fatalf("default IslandEnabled = (%v, %v), want (true, nil)", enabled, err)
	}
	check(t, x.SetIslandEnabled(ctx, false))
	if enabled, err := x.IslandEnabled(ctx); err != nil || enabled {
		t.Fatalf("saved IslandEnabled = (%v, %v), want (false, nil)", enabled, err)
	}
	check(t, x.SetIslandEnabled(ctx, true))
	if enabled, err := x.IslandEnabled(ctx); err != nil || !enabled {
		t.Fatalf("re-enabled IslandEnabled = (%v, %v), want (true, nil)", enabled, err)
	}
	checkTotals(Totals{Entries: 3, Texts: 1, Read: 1, Eligible: 1, Encoded: 1})
	check(t, os.WriteFile(path, []byte("笔记正文修改后"), 0600))
	_, err = x.ScanNames(ctx, nil)
	check(t, err)
	checkTotals(Totals{Entries: 3, Texts: 1, Eligible: 1})
	check(t, os.Remove(path))
	check(t, os.Remove(dir))
	_, err = x.ScanNames(ctx, nil)
	check(t, err)
	checkTotals(Totals{Entries: 1})
}

func TestAccessDeniedKeepsOtherDirectoriesCurrent(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires ordinary POSIX permissions")
	}
	x, root := tempIndex(t)
	blocked := filepath.Join(root, "受限目录")
	check(t, os.Mkdir(blocked, 0700))
	path := filepath.Join(root, "old.md")
	check(t, os.WriteFile(path, []byte("待删除文本"), 0600))
	_, err := scan(t.Context(), x)
	check(t, err)
	check(t, os.Chmod(blocked, 0))
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	check(t, os.Remove(path))
	check(t, os.WriteFile(filepath.Join(root, "new.md"), []byte("可访问的文档"), 0600))
	p, err := scan(t.Context(), x)
	check(t, err)
	if p.Denied != 1 {
		t.Fatalf("expected one denied directory, got %+v", p)
	}
	matches(t, x, "待删除文本", "", 0)
	matches(t, x, "可访问的文档", "", 1)
}

type batchFakeModel struct {
	fakeModel
	batchCalls int
	failName   string
}

func (b *batchFakeModel) Document(ctx context.Context, name, body string) (embedding.Vector, error) {
	if b.failName != "" && name == b.failName {
		return embedding.Vector{}, errors.New("bad document")
	}
	return b.fakeModel.Document(ctx, name, body)
}

func (b *batchFakeModel) Documents(ctx context.Context, docs []embedding.Document) ([]embedding.Vector, error) {
	b.batchCalls++
	out := make([]embedding.Vector, len(docs))
	for i, d := range docs {
		if b.failName != "" && d.Name == b.failName {
			return nil, errors.New("batch failure")
		}
		v, err := b.fakeModel.Document(ctx, d.Name, d.Body)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func TestEncodeBatching(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	// Two normal text files, one multi-chunk file, and one file whose encoding fails.
	for name, body := range map[string]string{
		"a.md":    "预算方案",
		"b.md":    "项目进度",
		"long.md": strings.Repeat("长文本片段 ", 200),
		"bad.md":  "触发批内单文件失败",
	} {
		check(t, os.WriteFile(filepath.Join(root, name), []byte(body), 0600))
	}
	_, err := scan(ctx, x)
	check(t, err)
	m := &batchFakeModel{failName: "bad.md"}
	p, err := x.Encode(ctx, m, nil)
	check(t, err)
	if p.Updated != 3 || p.Failed != 1 {
		t.Fatalf("unexpected progress: %+v", p)
	}
	if m.batchCalls == 0 {
		t.Fatal("expected batched Documents calls")
	}
	// Only bad.md should be isolated into retry_vectors; healthy siblings must remain searchable.
	hits, err := x.Related(ctx, m, "概念查询", "", nil)
	check(t, err)
	if len(hits) != 3 {
		t.Fatalf("expected 3 encoded sibling hits, got %d: %+v", len(hits), hits)
	}
}

func TestCrossDirectoryBatchScan(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	for i := range 12 {
		dir := filepath.Join(root, fmt.Sprintf("dir-%02d", i))
		check(t, os.MkdirAll(filepath.Join(dir, "nested"), 0700))
		check(t, os.WriteFile(filepath.Join(dir, "note.md"), []byte(fmt.Sprintf("跨目录正文-%02d", i)), 0600))
		check(t, os.WriteFile(filepath.Join(dir, "nested", "leaf.txt"), []byte(fmt.Sprintf("叶子内容-%02d", i)), 0600))
	}
	p, err := scan(ctx, x)
	check(t, err)
	if p.Updated != 48 || p.Failed != 0 {
		t.Fatalf("expected 48 updated entries (12*4), got %+v", p)
	}
	matches(t, x, "跨目录正文-05", "", 1)
	matches(t, x, "叶子内容-11", "", 1)

	// Incremental re-scan with no changes must do zero writes.
	p, err = scan(ctx, x)
	check(t, err)
	if p.Updated != 0 {
		t.Fatalf("expected 0 updates on unchanged re-scan, got %+v", p)
	}

	// Modify one file and delete one nested directory.
	check(t, os.WriteFile(filepath.Join(root, "dir-03", "note.md"), []byte("修改后的跨目录正文"), 0600))
	check(t, os.RemoveAll(filepath.Join(root, "dir-07", "nested")))
	_, err = scan(ctx, x)
	check(t, err)
	matches(t, x, "修改后的跨目录正文", "", 1)
	matches(t, x, "跨目录正文-03", "", 0)
	matches(t, x, "叶子内容-07", "", 0)
}

func TestBuildDirExclusions(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	for _, dir := range []string{"build", "dist", "venv"} {
		check(t, os.Mkdir(filepath.Join(root, dir), 0700))
		check(t, os.WriteFile(filepath.Join(root, dir, dir+"-artifact.txt"), []byte("禁止索引此正文-"+dir), 0600))
	}
	check(t, os.WriteFile(filepath.Join(root, "keep.txt"), []byte("保留的正常正文"), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	// Filenames remain searchable, while content inside excluded build dirs is skipped.
	matches(t, x, "build-artifact.txt", "", 1)
	matches(t, x, "dist-artifact.txt", "", 1)
	matches(t, x, "venv-artifact.txt", "", 1)
	matches(t, x, "禁止索引此正文", "", 0)
	matches(t, x, "保留的正常正文", "", 1)
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Texts != 1 || totals.Read != 1 {
		t.Fatalf("expected only keep.txt to enter content extraction, got %+v", totals)
	}
}

func TestOCRToggle(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	// Empty .png still enters pending image queue on ScanNames.
	check(t, os.WriteFile(filepath.Join(root, "photo.png"), nil, 0600))
	check(t, x.SetOCREnabled(ctx, false))
	if enabled, err := x.OCREnabled(ctx); err != nil || enabled {
		t.Fatalf("expected OCR disabled, got %v %v", enabled, err)
	}
	_, err := scan(ctx, x)
	check(t, err)
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Texts != 1 || totals.Read != 1 {
		t.Fatalf("expected skipped OCR image to mark read, got %+v", totals)
	}
	var problem string
	check(t, x.db.QueryRow("SELECT problem FROM files WHERE path=?", filepath.Join(root, "photo.png")).Scan(&problem))
	if problem != "" {
		t.Fatalf("expected no error when skipping OCR, got %q", problem)
	}
	// Turning OCR back on must re-queue the skipped image for extraction.
	check(t, x.SetOCREnabled(ctx, true))
	totals, err = x.Totals(ctx)
	check(t, err)
	if totals.Texts != 1 || totals.Read != 0 {
		t.Fatalf("expected skipped image to be re-queued, got %+v", totals)
	}
}

func TestEncodeChunkCapAndGroupFlush(t *testing.T) {
	parts := make([]textPart, 300)
	for i := range parts {
		parts[i] = textPart{id: int64(i + 1), body: fmt.Sprintf("p-%d", i)}
	}
	sampled := sampleParts(parts, maxFileVectorChunks)
	if len(sampled) != maxFileVectorChunks || sampled[0].id != 1 || sampled[len(sampled)-1].id != 300 {
		t.Fatalf("unexpected sample result: len=%d first=%v last=%v", len(sampled), sampled[0], sampled[len(sampled)-1])
	}

	x, root := tempIndex(t)
	ctx := t.Context()
	// Create one huge Markdown file (~150 chunks) plus two small Markdown files.
	largePath := filepath.Join(root, "huge.md")
	check(t, os.WriteFile(largePath, []byte(strings.Repeat("word ", 26000)), 0600))
	check(t, os.WriteFile(filepath.Join(root, "s1.md"), []byte("短文档一"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "s2.md"), []byte("短文档二"), 0600))

	_, err := scan(ctx, x)
	check(t, err)
	m := &batchFakeModel{}
	p, err := x.Encode(ctx, m, nil)
	check(t, err)
	if p.Updated != 3 || p.Failed != 0 {
		t.Fatalf("unexpected encode progress: %+v", p)
	}
	var allChunks, vecChunks int
	check(t, x.db.QueryRow("SELECT count(*) FROM parts p JOIN files f ON f.id=p.file WHERE f.path=? AND p.source='text'", largePath).Scan(&allChunks))
	check(t, x.db.QueryRow("SELECT count(*) FROM vectors v JOIN parts p ON p.id=v.part JOIN files f ON f.id=p.file WHERE f.path=?", largePath).Scan(&vecChunks))
	if allChunks <= maxFileVectorChunks {
		t.Fatalf("expected huge.md to have >%d FTS chunks, got %d", maxFileVectorChunks, allChunks)
	}
	if vecChunks != maxFileVectorChunks {
		t.Fatalf("expected huge.md to be capped at %d vectors, got %d", maxFileVectorChunks, vecChunks)
	}
	// One batch covers the sample and both short documents. The remaining
	// 125 chunks fit 13 per 12000-rune request, requiring 10 more calls.
	if m.batchCalls != 11 {
		t.Fatalf("expected 11 batched Documents calls, got %d", m.batchCalls)
	}
}

func TestCodeFilesLexicalOnly(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.MkdirAll(filepath.Join(root, "third_party"), 0700))
	check(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("架构设计文档"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc handleSearch() {}\n"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"endpoint":"kestray-api"}`), 0600))
	check(t, os.WriteFile(filepath.Join(root, "third_party", "lib.md"), []byte("第三方库文档"), 0600))

	_, err := scan(ctx, x)
	check(t, err)
	m := &batchFakeModel{}
	p, err := x.Encode(ctx, m, nil)
	check(t, err)
	if p.Updated != 1 || p.Failed != 0 {
		t.Fatalf("expected only note.md encoded, got %+v", p)
	}

	// Code and config remain full-text searchable via FTS5.
	matches(t, x, "架构设计", "", 1)
	matches(t, x, "handleSearch", "", 1)
	matches(t, x, "kestray-api", "", 1)
	// Vendor directory is searchable by filename only.
	matches(t, x, "lib.md", "", 1)
	matches(t, x, "第三方库文档", "", 0)

	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Texts != 3 || totals.Read != 3 || totals.Eligible != 1 || totals.Encoded != 1 {
		t.Fatalf("unexpected totals: %+v", totals)
	}
	hits, err := x.Related(ctx, m, "概念查询", "", nil)
	check(t, err)
	if len(hits) != 1 || hits[0].Name() != "note.md" {
		t.Fatalf("expected only note.md in semantic hits, got %+v", hits)
	}
}

func TestOfficeEPUBAndExtendedCodeIndexing(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()

	writeZip := func(name string, entries map[string]string) string {
		path := filepath.Join(root, name)
		f, err := os.Create(path)
		check(t, err)
		z := zip.NewWriter(f)
		for k, v := range entries {
			w, err := z.Create(k)
			check(t, err)
			_, err = w.Write([]byte(v))
			check(t, err)
		}
		check(t, z.Close())
		check(t, f.Close())
		return path
	}

	writeZip("财务报表.xlsx", map[string]string{
		"xl/sharedStrings.xml":       `<sst><si><t>总营收</t></si><si><t>海外增长目标</t></si></sst>`,
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="汇总" sheetId="1" r:id="rId1"/><sheet name="分地区" sheetId="2" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="worksheets/sheet2.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c t="s"><v>0</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml":   `<worksheet><sheetData><row><c t="s"><v>1</v></c></row></sheetData></worksheet>`,
	})
	writeZip("发布演讲.pptx", map[string]string{
		"ppt/slides/slide3.xml": `<p:sld xmlns:p="p" xmlns:a="a"><a:p><a:r><a:t>多模态毫秒直达</a:t></a:r></a:p></p:sld>`,
	})
	writeZip("架构手册.epub", map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>`,
		"content.opf":            `<package><manifest><item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/><item id="c2" href="c2.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/><itemref idref="c2"/></spine></package>`,
		"c1.xhtml":               `<html><body><p>序言章节</p></body></html>`,
		"c2.xhtml":               `<html><body><p>量化向量检索引擎</p></body></html>`,
	})
	check(t, os.WriteFile(filepath.Join(root, "SearchEngine.swift"), []byte("final class LocalVectorIndex { func runCosineQuery() {} }\n"), 0600))

	_, err := scan(ctx, x)
	check(t, err)

	xlsxHits := matches(t, x, ".xlsx 海外增长目标", "", 1)
	if xlsxHits[0].Page != 2 || xlsxHits[0].Location() != "第 2 张表" {
		t.Fatalf("unexpected xlsx hit location: %+v (%s)", xlsxHits[0], xlsxHits[0].Location())
	}
	pptxHits := matches(t, x, ".pptx 多模态毫秒直达", "", 1)
	if pptxHits[0].Page != 3 || pptxHits[0].Location() != "第 3 页" {
		t.Fatalf("unexpected pptx hit location: %+v (%s)", pptxHits[0], pptxHits[0].Location())
	}
	epubHits := matches(t, x, ".epub 量化向量检索引擎", "", 1)
	if epubHits[0].Page != 2 || epubHits[0].Location() != "第 2 章" {
		t.Fatalf("unexpected epub hit location: %+v (%s)", epubHits[0], epubHits[0].Location())
	}
	matches(t, x, ".swift runCosineQuery", "", 1)
}

type visualFakeModel struct {
	mediaCalls int
}

func (m *visualFakeModel) colorVector(data []byte) embedding.Vector {
	var v embedding.Vector
	img, _, err := image.Decode(bytes.NewReader(data))
	if err == nil && img != nil {
		r, g, b, _ := img.At(0, 0).RGBA()
		if r >= b {
			v[0] = 1
		} else {
			v[1] = 1
		}
		_ = g
		return v
	}
	v[2] = 1
	return v
}

func (m *visualFakeModel) Document(_ context.Context, _, _ string) (embedding.Vector, error) {
	var v embedding.Vector
	v[2] = 1
	return v, nil
}

func (m *visualFakeModel) Query(_ context.Context, _ string) (embedding.Vector, error) {
	var v embedding.Vector
	v[0] = 1
	return v, nil
}

func (m *visualFakeModel) Media(_ context.Context, _ string, data []byte) (embedding.Vector, error) {
	m.mediaCalls++
	return m.colorVector(data), nil
}

func TestSearchImageAndFilters(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, x.SetOCREnabled(ctx, false))

	makePNG := func(c color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 160, 160))
		for y := range 160 {
			for x := range 160 {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		check(t, png.Encode(&buf, img))
		return buf.Bytes()
	}

	designDir := filepath.Join(root, "Design")
	archiveDir := filepath.Join(root, "Archive")
	check(t, os.MkdirAll(designDir, 0700))
	check(t, os.MkdirAll(archiveDir, 0700))

	redBytes := makePNG(color.RGBA{R: 240, G: 40, B: 40, A: 255})
	blueBytes := makePNG(color.RGBA{R: 30, G: 80, B: 240, A: 255})
	check(t, os.WriteFile(filepath.Join(designDir, "hero_red.png"), redBytes, 0600))
	check(t, os.WriteFile(filepath.Join(archiveDir, "old_red.png"), redBytes, 0600))
	check(t, os.WriteFile(filepath.Join(designDir, "ocean_blue.png"), blueBytes, 0600))

	_, err := scan(ctx, x)
	check(t, err)
	m := &visualFakeModel{}
	_, err = x.Encode(ctx, m, nil)
	check(t, err)
	baseCalls := m.mediaCalls

	hits, err := x.SearchImage(ctx, m, redBytes, "", "")
	check(t, err)
	if len(hits) != 2 {
		t.Fatalf("expected 2 visually matching red images, got %d: %+v", len(hits), hits)
	}
	for _, h := range hits {
		if !h.Semantic || strings.Contains(h.Path, "ocean_blue.png") {
			t.Fatalf("unexpected image search hit: %+v", h)
		}
	}

	// Filtering the same query image by directory must reuse the cached query image vector.
	filtered, err := x.SearchImage(ctx, m, redBytes, "in:Design", extract.Image)
	check(t, err)
	if len(filtered) != 1 || filepath.Base(filtered[0].Path) != "hero_red.png" {
		t.Fatalf("expected filtered visual hit hero_red.png, got %+v", filtered)
	}
	if m.mediaCalls != baseCalls+1 {
		t.Fatalf("expected query image vector cache hit (1 Media call), got %d new calls", m.mediaCalls-baseCalls)
	}
}
