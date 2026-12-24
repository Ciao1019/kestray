package main

import (
	"context"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/search"
)

// TestLocalModel uses a real launcher, weights and native Vision. It never
// downloads weights and only indexes throwaway fixtures generated here.
func TestLocalModel(t *testing.T) {
	bundle := os.Getenv("KESTRAY_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set KESTRAY_TEST_BUNDLE for the on-device test")
	}
	resources := filepath.Join(bundle, "Contents", "Resources")
	models := modelDir(resources, t.TempDir())
	if !embedding.Installed(models) {
		t.Fatal("missing local weights", models)
	}
	dir := t.TempDir()
	run := func(tool string, args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), tool, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("swift", "testdata/samples.swift", dir)
	speech := filepath.Join(t.TempDir(), "speech.aiff")
	run("say", "-v", "Samantha", "-o", speech, "Today we will visit the zoo. I am excited to see the elephants, giraffes, and the monkeys.")
	run("afconvert", "-f", "WAVE", "-d", "LEI16@16000", "-c", "1", speech, speech+".wav")
	addIntro(t, speech+".wav", filepath.Join(dir, "voice.wav"))
	for name, body := range map[string]string{
		"notes.txt": "飞机晚点了三个小时。机场工作人员帮我重新安排了前往上海的航班。",
		"menu.md":   "将番茄切块，放进锅里加水煮汤，起锅前拌入鸡蛋。",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	index, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err := index.SetScope(t.Context(), search.Scope{"": true}.WithFolders([]string{dir})); err != nil {
		t.Fatal(err)
	}
	a := newClient(t.Context(), index, resources, models, func() ([]string, error) { return []string{dir}, nil })
	a.folders = []string{dir}
	defer func() {
		if srv := a.server.Peek(); srv != nil {
			srv.Close()
		}
	}()
	tt := ui.NewTester(a.popupView, 760, 520)
	tt.SetReduceMotion(true)
	settle(a, tt)
	if a.notice.Peek() != "" {
		t.Fatal(tt.Texts())
	}
	if totals := a.totals.Peek(); a.server.Peek() == nil || totals.Eligible != 7 || totals.Encoded != totals.Eligible || totals.Read != 6 || a.failed.Peek() != 0 {
		t.Fatalf("automatic index incomplete: %+v, %v", totals, tt.Texts())
	}
	for _, tc := range []struct {
		query, filter, file, source string
		page                        int
	}{
		{"产品需求", "PDF", "pages.pdf", "text", 1},
		{"全文搜索", "PDF", "pages.pdf", "ocr", 2},
		{"全文搜索", "图片", "vision.png", "ocr", 0},
		{"航班延误导致行程变更", "全部", "notes.txt", "text", 0},
		{"如何做一道西红柿蛋花汤", "全部", "menu.md", "text", 0},
		{"红色的圆形", "全部", "alpha.png", "visual", 0},
		{"蓝色正方形", "全部", "beta.png", "visual", 0},
		{"a voice talking about zoo animals", "全部", "voice.wav", "clip", 0},
	} {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if err := tt.Click(tc.filter); err != nil {
			t.Fatal(err)
		}
		tt.Key(ui.Cmd, ui.KeyK)
		if a.query.Peek() != "" {
			tt.Key(0, ui.KeyEscape)
		}
		tt.Type(tc.query)
		settle(a, tt)
		hits := a.hits.Peek()
		if len(hits) == 0 {
			t.Errorf("%s: %v", tc.query, tt.Texts())
			continue
		}
		h := hits[0]
		t.Logf("%q -> %s (%s, cosine %.3f, %d results)", tc.query, h.Name(), h.Location(), h.Score, len(hits))
		voiceText := tc.source == "clip" && h.Source == "transcript"
		if h.Name() != tc.file || (!voiceText && h.Source != tc.source) || h.Page != tc.page {
			t.Errorf("wrong result: %+v", h)
		}
		if tc.file == "alpha.png" {
			capture(t, tt, "image-query")
		}
		if tc.file == "voice.wav" {
			if !h.Semantic || h.End <= h.Start || (!voiceText && h.Start != 10000) ||
				(voiceText && (h.Start < 9500 || h.Start > 10500 || !strings.Contains(strings.ToLower(h.Body), "zoo"))) {
				t.Errorf("expected speech after the intro, got %+v", h)
			}
			if a.mediaNotice.Peek() == "" {
				spoken, err := index.SearchInstant(t.Context(), "giraffes", "audio")
				if err != nil || len(spoken) != 1 || spoken[0].Source != "transcript" || spoken[0].Start < 9500 {
					t.Fatalf("missing spoken keywords: %v, %v", spoken, err)
				}
			}
			capture(t, tt, "audio-query")
		}
	}
	ttSettings := ui.NewTester(a.settingsView, 960, 650)
	defer ttSettings.Close()
	if err := ttSettings.Click("搜索与识别"); err != nil {
		t.Fatal(err)
	}
	ttSettings.Frame()
	if err := ttSettings.Click("关闭语义搜索"); err != nil {
		t.Fatal(err)
	}
	settle(a, ttSettings)
	tt.Frame()
	if a.server.Peek() != nil || len(a.hits.Peek()) != 0 {
		t.Fatal("model was not disabled")
	}
	if enabled, err := index.AutoModel(t.Context()); err != nil || enabled {
		t.Fatal("manual preference not saved", err)
	}
}

// Prepend a pure tone to ensure the spoken query locates the second clip.
func addIntro(t *testing.T, input, output string) {
	t.Helper()
	f, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, _, err := audio.NewDecoder(f)
	if err != nil {
		t.Fatal(err)
	}
	const intro = 16000 * 10
	samples := make([]float32, intro+int(d.Len()))
	for i := range intro {
		samples[i] = float32(0.15 * math.Sin(2*math.Pi*440*float64(i)/16000))
	}
	for i := intro; i < len(samples); {
		n, err := d.Read(samples[i:])
		if err != nil && err != io.EOF || n == 0 {
			t.Fatal("invalid speech sample", err)
		}
		i += n
	}
	out, err := os.Create(output)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := audio.NewSound(16000, 1, samples).WriteWAV(out); err != nil {
		t.Fatal(err)
	}
}

// A real FSEvents stream, scoped to temporary files, exercises the whole
// path from a Finder-style rename through a background search refresh.
func TestLocalWatch(t *testing.T) {
	if os.Getenv("KESTRAY_TEST_WATCH") == "" {
		t.Skip("set KESTRAY_TEST_WATCH for native file notifications")
	}
	roots, err := search.LocalRoots()
	if err != nil || len(roots) == 0 || roots[0] != "/" {
		t.Fatalf("disk discovery: %v", err)
	}
	t.Logf("macOS reports %d local volumes", len(roots))
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	index, err := search.Open(filepath.Join(root, "index"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	a := newClient(ctx, index, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
	defer func() { cancel(); a.workers.Wait(); index.Close() }()
	if err := index.SetAutoModel(ctx, false); err != nil {
		t.Fatal(err)
	}
	a.live = true
	tt := ui.NewTester(a.popupView, 760, 520)
	wait := func(want func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			tt.Advance(100 * time.Millisecond)
			if a.notice.Peek() != "" {
				t.Fatal(a.notice.Peek())
			}
			if want() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("file change did not reach UI: %v", tt.Texts())
	}
	wait(func() bool { return len(a.drives.Peek()) == 1 && a.names.Peek() == "" })
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("现场验证")
	dir := filepath.Join(root, "新的子目录")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	one, two := filepath.Join(dir, "first.md"), filepath.Join(dir, "renamed.md")
	if err := os.WriteFile(one, []byte("现场验证更新流程"), 0600); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return tt.HasText("first.md") })
	if err := os.Rename(one, two); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !tt.HasText("first.md") && tt.HasText("renamed.md") })
	if err := os.Remove(two); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !tt.HasText("renamed.md") && tt.HasText("没有找到匹配的文件") })
}

// Exercise the install branch without a second internet download. Serve the
// original GGUF bytes through the HTTP transport and gate the second file
// so that the test can inspect the partial progress actually shown by MyGo.
type localMirror struct {
	dir  string
	next chan struct{}
}

func (m localMirror) RoundTrip(r *http.Request) (*http.Response, error) {
	name := filepath.Base(r.URL.Path)
	if r.URL.Host != "hf-mirror.com" {
		return nil, os.ErrPermission
	}
	if strings.HasPrefix(name, "mmproj-") {
		select {
		case <-m.next:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	f, err := os.Open(filepath.Join(m.dir, name))
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: f}, nil
}

func TestModelDownloadFlow(t *testing.T) {
	bundle := os.Getenv("KESTRAY_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set KESTRAY_TEST_BUNDLE for a local replay of model installation")
	}
	resources := filepath.Join(bundle, "Contents", "Resources")
	mirror := localMirror{modelDir(resources, t.TempDir()), make(chan struct{})}
	original := http.DefaultTransport
	http.DefaultTransport = mirror
	defer func() { http.DefaultTransport = original }()
	root, models := t.TempDir(), t.TempDir()
	var folders []string
	for _, name := range []string{"Documents", "Pictures", "Movies", "Music", "Desktop", "Downloads"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		folders = append(folders, dir)
	}
	if err := os.WriteFile(filepath.Join(folders[0], "food.md"), []byte("用番茄和鸡蛋做一道家常汤"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.md"), []byte("未选中的内容"), 0600); err != nil {
		t.Fatal(err)
	}
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	a := newClient(ctx, idx, resources, models, func() ([]string, error) { return []string{root}, nil })
	a.folders = folders
	a.access = pendingDiskAccess()
	defer func() {
		cancel()
		a.workers.Wait()
		if server := a.server.Peek(); server != nil {
			server.Close()
		}
		idx.Close()
	}()
	tt := ui.NewTester(a.view, 980, 660)
	tt.SetDark(true)
	deadline := time.Now().Add(20 * time.Second)
	for a.downloaded.Peek() < 309855456 && time.Now().Before(deadline) {
		tt.Advance(time.Second / 20)
		if a.notice.Peek() != "" {
			t.Fatal(a.notice.Peek())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !tt.HasText("35%") || !tt.HasText("下载模型") || !tt.HasText("Documents") || !tt.HasText("打开隐私设置") || len(a.drives.Peek()) != 0 {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "download-progress")
	if err := tt.Click("开始索引"); err != nil {
		t.Fatal(err)
	}
	close(mirror.next)
	settle(a, tt)
	if a.server.Peek() == nil || a.totals.Peek().Encoded != 1 || a.totals.Peek().Texts != 1 || a.notice.Peek() != "" {
		t.Fatalf("download did not start automatic indexing: %v, %+v", tt.Texts(), a.totals.Peek())
	}
}
