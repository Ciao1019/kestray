package main

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"kestray/internal/embedding"
	"kestray/internal/search"
)

func capture(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("KESTRAY_TEST_SNAPSHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

// Check the inset navigation, selected row, and the chart's live data in both themes.
func checkSettingsPalette(t *testing.T, tt *ui.Tester, dark bool) {
	t.Helper()
	img := tt.Image()
	canvas := img.RGBAAt(3, 140)
	side := img.RGBAAt(14, 140)
	if canvas == side || (canvas.R > side.R) == dark {
		t.Fatalf("unexpected canvas %v and sidebar %v", canvas, side)
	}
	colored := 0
	for y := 90; y < 300; y++ {
		for x := 270; x < 920; x++ {
			c := img.RGBAAt(x, y)
			hi := max(c.R, c.G, c.B)
			lo := min(c.R, c.G, c.B)
			if int(hi)-int(lo) > 35 {
				colored++
			}
		}
	}
	if colored < 400 {
		t.Fatalf("index progress chart is missing (colored pixels=%d)", colored)
	}
}

func TestSettingsDashboard(t *testing.T) {
	a := newClient(context.Background(), nil, "", t.TempDir(), nil)
	a.desktop = true
	a.folders = []string{"/Users/Local/Documents", "/Users/Local/Desktop"}
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.SetTitleBar(ui.TitleBar{Height: 56, Left: 84, Bottom: 34, ControlsLeft: 20})

	if !tt.HasText("Kestray") || tt.HasText("打开搜索框") || !tt.HasText("概览") || !tt.HasText("快捷键") || !tt.HasText("搜索与识别") {
		t.Fatal(tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyK)
	if !a.popupVisible.Peek() {
		t.Fatal("expected Cmd+K shortcut to summon popup")
	}
	a.drives.Set([]search.Drive{{Path: "/", Files: 48210}, {Path: "/Volumes/Archive", Files: 3208}})
	a.totals.Set(search.Totals{Entries: 51418, Texts: 1632, Read: 1162, Eligible: 2133, Encoded: 763})
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("Archive") || !tt.HasText("48,210 项") || !tt.HasText("51,418") {
		t.Fatalf("disks or hero total hidden: %q", tt.Texts())
	}
	capture(t, tt, "dashboard")
	checkSettingsPalette(t, tt, false)
	tt.SetDark(true)
	tt.Advance(250 * time.Millisecond)
	capture(t, tt, "dashboard-dark")
	checkSettingsPalette(t, tt, true)
	tt.SetDark(false)
	tt.Advance(250 * time.Millisecond)

	tt.Resize(600, 560)
	tt.Advance(250 * time.Millisecond)
	capture(t, tt, "dashboard-narrow")
	tt.Resize(960, 650)
	tt.Advance(250 * time.Millisecond)

	// Switch to "快捷键" section.
	if err := tt.Click("快捷键"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("呼出搜索框") || !tt.HasText("开机自动启动") {
		t.Fatalf("launcher tab missing content: %v", tt.Texts())
	}
	capture(t, tt, "dashboard-launcher")

	tt.SetDark(true)
	tt.Advance(250 * time.Millisecond)
	capture(t, tt, "dashboard-launcher-dark")
	tt.SetDark(false)

	if err := tt.Click("搜索与识别"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleHeading, "搜索与识别"); !ok || !tt.HasText("下载并开启") || !tt.HasText("图片、扫描件与视频字幕") || !tt.HasText("音频语音转写") {
		t.Fatalf("search and recognition tab missing content: %v", tt.Texts())
	}
	capture(t, tt, "dashboard-ai")
	tt.SetDark(true)
	tt.Advance(250 * time.Millisecond)
	capture(t, tt, "dashboard-ai-dark")
	tt.SetDark(false)

	a.scope = search.Scope{"": false}
	if err := tt.Click("索引范围"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("保存范围") {
		t.Fatalf("scope tab missing content: %v", tt.Texts())
	}
	capture(t, tt, "dashboard-scope")

	a.desktop = false
	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestSemanticSearchIndicators(t *testing.T) {
	a, tt := launcherFixture(t)
	tt.SetReduceMotion(true)
	tt.SetScale(2)
	a.loading.Set("准备模型")
	tt.Frame()
	if !tt.HasExactText("加载中") {
		t.Fatal(tt.Texts())
	}
	a.server.Set(&embedding.Server{})
	a.loading.Set("")
	tt.Type("上周讨论的配色")
	a.setHits([]search.Hit{{ID: 1, Kind: "doc", Source: "text", Path: "/Documents/设计评审.md", Semantic: true}})
	tt.Advance(300 * time.Millisecond)
	tt.Resize(popupWidth, a.popupHeight.Peek())
	if !tt.HasExactText("语义") || !tt.HasExactText("语义匹配") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "semantic-result")
	if err := tt.Click("筛选与引擎"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Resize(popupWidth, a.popupHeight.Peek())
	if option, ok := tt.AccessByRole(ui.RoleButton, "语义检索"); !ok || !option.Selected {
		t.Fatal("engine selector lost the active semantic search mode")
	}
	capture(t, tt, "semantic-picker")
}

// Check the glass composer, filter grid, results and in-place file preview.
func TestPopupComposerAndSearch(t *testing.T) {
	a := newClient(context.Background(), nil, "", t.TempDir(), nil)
	a.popupVisible.Set(true)
	tt := ui.NewTester(a.popupView, popupWidth, popupBarWindowHeight)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.SetScale(2)
	if a.popupExpandedPeek() || tt.HasText("PDF") || !tt.HasText("最近修改") ||
		!tt.HasText("固定搜索框") || !tt.HasText("设置与进度") || !tt.HasText("筛选与引擎") || !tt.HasText("随时呼出") {
		t.Fatalf("unexpected search composer: %v", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "popup-compact")
	tt.SetScale(1)

	// Background indexing activity must NOT show progress bars or counters inside the search popup.
	a.names.Set("增量扫描 · 已处理 12345 项")
	a.content.Set("正文与 OCR")
	tt.Frame()
	if tt.HasText("12345") || tt.HasText("增量扫描") || tt.HasText("暂停索引") {
		t.Fatalf("indexing progress leaked into search popup: %v", tt.Texts())
	}
	a.names.Set("")
	a.content.Set("")

	// Pressing Tab opens the 5-column Grid Picker; arrow keys navigate 2D grid; Escape closes picker.
	tt.Resize(720, 610)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !a.pickerOpen.Peek() || !tt.HasText("检索类型") || !tt.HasText("检索引擎") || !tt.HasText("PDF") || !tt.HasText("语义检索") {
		t.Fatalf("Tab did not open 5-column Grid Picker: %v", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "popup-picker")
	checkPopupSurface(t, tt)
	tt.SetDark(true)
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "popup-picker-dark")
	checkPopupSurface(t, tt)
	tt.SetDark(false)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyDown)
	if a.pickerActive.Peek() != 5 { // Row 0 col 1 ("应用") -> Down -> Row 1 col 1 ("音频", index 5)
		t.Fatalf("2D grid Down navigation expected index 5, got %d", a.pickerActive.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.pickerOpen.Peek() || a.popupExpandedPeek() {
		t.Fatal("Escape should close Grid Picker back to search composer")
	}

	// Typing expands the single-column results list automatically.
	a.drives.Set([]search.Drive{{Path: "/", Files: 1200}})
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("项目")
	if !a.popupExpandedPeek() || a.query.Peek() != "项目" || !tt.HasText("筛选") {
		t.Fatalf("popup did not expand on typing: %v", tt.Texts())
	}

	a.setHits([]search.Hit{
		{ID: 1, Kind: "pdf", Source: "text", Path: "/Users/Local/Documents/Design/项目 · 产品设计评审.pdf", Page: 12, Size: 1651216, Modified: 1797201180000000000, Body: "本次项目设计采用了新的图形与更易读的字号。项目评审时需要关注紧凑窗口下的可用空间。"},
		{ID: 2, Kind: "doc", Source: "text", Path: "/Users/Local/Documents/Design/项目开发记录.md", Body: "今天完成了项目的文档整理工作。"},
		{ID: 3, Kind: "image", Source: "ocr", Path: "/Users/Local/Documents/Design/画板 02.png", Body: "项目时间表和参与人员"},
		{ID: 4, Kind: "audio", Source: "clip", Path: "/Users/Local/Downloads/录音.m4a", Semantic: true, Start: 20000, End: 30000},
		{ID: 5, Kind: "folder", Source: "name", Path: "/Users/Local/Documents/Design/" + strings.Repeat("往期归档", 10) + "项目资料"},
	})
	tt.Frame()
	// Hits of one kind sit under one header; the selected row shows its key.
	if !tt.HasText("PDF") || !tt.HasText("文档") || !tt.HasText("文件夹") || !tt.HasText("↵") || !tt.HasText("打开") || !tt.HasText("移动") {
		t.Fatal(tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "popup-results")
	if !tt.HasText("…归档往期归档往期归档项目资料") {
		t.Fatal("long title hid the match", tt.Texts())
	}
	tt.SetDark(true)
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "popup-dark")
	tt.SetDark(false)
	tt.Advance(300 * time.Millisecond)

	// Cyclic Up/Down navigation in results list.
	tt.Key(0, ui.KeyDown)
	if a.chosen.Peek() != 2 {
		t.Fatalf("down did not select second row: %d", a.chosen.Peek())
	}
	tt.Key(0, ui.KeyUp)
	if a.chosen.Peek() != 1 {
		t.Fatal("up did not select first row")
	}

	// ArrowRight at end of input opens in-place Petrichor Peek Card (top bar gets ← back + context pill).
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !a.inPeekPeek() || !tt.HasText("打开文件") || !tt.HasText("快捷操作") || !tt.HasText("返回列表") {
		t.Fatalf("ArrowRight did not open in-place Peek Card: %v", tt.Texts())
	}
	if tt.HasExactText("路径") {
		t.Fatalf("copy path chip should not display redundant hint: %v", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "popup-peek")
	if peekPanel, ok := tt.Find("Kestray 搜索面板"); !ok || peekPanel.H >= popupBarWindowHeight+414 {
		t.Fatalf("short Peek panel should shrink to content instead of leaving blank space: %+v", peekPanel)
	}
	tt.Key(0, ui.KeyRight)
	if a.peekFocus.Peek() != 0 {
		t.Fatalf("Right arrow inside Peek should focus first action, got %d", a.peekFocus.Peek())
	}
	tt.Key(0, ui.KeyRight)
	if a.peekFocus.Peek() != 1 {
		t.Fatalf("Right arrow inside Peek should advance action focus, got %d", a.peekFocus.Peek())
	}
	tt.Key(0, ui.KeyLeft)
	if a.peekFocus.Peek() != 0 {
		t.Fatalf("Left arrow inside Peek should move action focus back, got %d", a.peekFocus.Peek())
	}
	if err := tt.Click("复制路径"); err != nil || !strings.Contains(tt.Clipboard(), "产品设计评审") {
		t.Fatalf("copy path inside Peek Card failed: %v", err)
	}
	// First Escape exits Peek Card back to results list without losing query.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.inPeekPeek() || a.query.Peek() != "项目" {
		t.Fatalf("Escape from Peek Card should return to results list with query intact: inPeek=%v query=%q", a.inPeekPeek(), a.query.Peek())
	}

	// Next Escape clears query and collapses back to search composer; final Escape hides popup.
	tt.Key(0, ui.KeyEscape)
	if a.query.Peek() != "" || a.popupExpandedPeek() || !a.popupVisible.Peek() {
		t.Fatalf("Escape on results should collapse to search composer: query=%q expanded=%v visible=%v", a.query.Peek(), a.popupExpandedPeek(), a.popupVisible.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	if a.popupVisible.Peek() {
		t.Fatal("Escape on empty search composer should hide popup")
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// Drain posted completions and the search debounce without sleeping.
func settle(a *client, tt *ui.Tester) {
	for range 9 {
		a.workers.Wait()
		tt.Advance(200 * time.Millisecond)
	}
}

func TestDesktopFlow(t *testing.T) {
	root := t.TempDir()
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "notes.md")
	if err := os.WriteFile(path, []byte("收据和发票"), 0600); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "远程会议记录.md"), []byte("外接硬盘内容"), 0600); err != nil {
		t.Fatal(err)
	}
	roots := []string{root, external}
	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return roots, nil })
	var opened string
	a.openFile = func(path string) error { opened = filepath.Base(path); return nil }
	a.popupVisible.Set(true)
	tt := ui.NewTester(a.popupView, 760, 520)
	defer tt.Close()
	settle(a, tt)

	// Press Down arrow from search composer to browse recent files on demand.
	tt.Key(0, ui.KeyDown)
	settle(a, tt)
	if !tt.HasText("远程会议记录.md") || len(a.drives.Peek()) != 2 || !tt.HasText("notes.md") {
		t.Fatal(tt.Texts())
	}

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("收据")
	settle(a, tt)
	if !tt.HasText("文档正文") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	// A completed action only shows green once opening the file succeeded.
	if opened != "" || a.running.Peek() == 0 || a.lastRun.Peek() != "" {
		t.Fatalf("expected pending run: opened=%q running=%d", opened, a.running.Peek())
	}
	tt.Advance(popupRunDelay + 50*time.Millisecond)
	if opened != "notes.md" || !a.popupVisible.Peek() || !tt.HasText("已打开：notes.md") {
		t.Fatalf("missing successful run: opened=%q visible=%v ran=%q", opened, a.popupVisible.Peek(), a.lastRun.Peek())
	}
	tt.Advance(400 * time.Millisecond)
	if a.popupVisible.Peek() {
		t.Fatal("unpinned window should dismiss after feedback")
	}
	a.showPopup()
	tt.Type("xyz")
	settle(a, tt)
	if !tt.HasText("没有找到匹配的文件") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyDown)
	roots = roots[:1]
	tt.Key(ui.Cmd, ui.KeyR)
	settle(a, tt)
	if len(a.drives.Peek()) != 1 || tt.HasText("远程会议记录.md") || !tt.HasText("notes.md") {
		t.Fatal(tt.Texts())
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestIndexProgressAndShortcutPersistence(t *testing.T) {
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.drives.Set([]search.Drive{{Path: "/", Files: 42198}, {Path: "/Volumes/Archive", Files: 2102}})
	a.totals.Set(search.Totals{Entries: 44300, Texts: 5000, Read: 3500, Eligible: 7500, Encoded: 1275})
	a.content.Set("正文与 OCR")
	a.vectors.Set("语义索引")
	a.server.Set(&embedding.Server{})
	tt := ui.NewTester(a.settingsView, 920, 660)
	defer tt.Close()
	tt.SetReduceMotion(true)
	if !tt.HasText("3,500 / 5,000") || !tt.HasText("70%") || !tt.HasText("1,275 / 7,500") || !tt.HasText("17%") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "index-active")
	a.content.Set("")
	a.totals.Set(search.Totals{Entries: 44300, Texts: 5000, Read: 5000, Eligible: 7500, Encoded: 7500, Refining: 2064})
	tt.Frame()
	if !tt.HasText("2064 个长文档") {
		t.Fatal(tt.Texts())
	}
	a.denied.Set(8)
	a.failed.Set(2)
	a.names.Set("增量扫描 · 已处理 44300 项")
	tt.Frame()
	if !tt.HasText("8 项无访问权限") || !tt.HasText("已处理 44300 项") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("暂停索引"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("继续索引") {
		t.Fatal(tt.Texts())
	}

	// Verify shortcut switching in "快捷键" section persists to SQLite preferences.
	a.index = idx
	if err := tt.Click("快捷键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	nextLabel := shortcutDisplay("Alt+Shift+Space")
	if err := tt.Click("快捷键 " + nextLabel); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	saved, err := idx.Shortcut(t.Context())
	if err != nil || saved != "Alt+Shift+Space" {
		t.Fatalf("shortcut not persisted: got %q, err=%v", saved, err)
	}
}

func TestSettingsSeparatesSkippedFromPending(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.server.Set(&embedding.Server{})
	a.speechEnabled.Set(true)
	stats := search.Totals{Entries: 400195, Texts: 5721, Read: 5721, Eligible: 4437, Encoded: 4433,
		Audio: 649, PendingSpeech: 3, Spoken: 406, SkippedVectors: 3, SkippedSpeech: 2}
	a.totals.Set(stats)
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetReduceMotion(true)
	if !tt.HasText("4,436 / 4,437") || !tt.HasText("648 / 649") || !tt.HasText("99%") {
		t.Fatal("real work is still pending", tt.Texts())
	}
	stats.SkippedVectors++
	stats.SkippedSpeech++
	a.totals.Set(stats)
	tt.Frame()
	if tt.HasText("99%") || !tt.HasText("4,437 / 4,437") || !tt.HasText("649 / 649") ||
		!tt.HasExactText("跳过 4 项") || !tt.HasExactText("跳过 3 项") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "index-skipped")
	tt.SetDark(true)
	tt.Resize(540, 480)
	tt.Advance(time.Second)
	capture(t, tt, "index-skipped-small")
	a.selectSection("ai")
	tt.Frame()
	if !tt.HasText("音频已处理 649 / 649 个，406 个含人声或歌词，跳过 3 个") {
		t.Fatal(tt.Texts())
	}
}

func TestPauseAndResume(t *testing.T) {
	root := t.TempDir()
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.md"), []byte("暂停后继续"), 0600); err != nil {
		t.Fatal(err)
	}
	unblock := make(chan struct{})
	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { <-unblock; return []string{root}, nil })
	tt := ui.NewTester(a.settingsView, 860, 540)
	defer tt.Close()
	tt.Frame()
	err = tt.Click("暂停索引")
	close(unblock)
	settle(a, tt)
	if err != nil || !a.paused.Peek() {
		t.Fatal(err, tt.Texts())
	}
	if err = tt.Click("继续索引"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if a.totals.Peek().Read != 1 {
		t.Fatal(tt.Texts(), a.totals.Peek())
	}
}

func TestTypingUpdatesBeforeDeferredSearch(t *testing.T) {
	root := t.TempDir()
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err = idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"项目会议.txt", "项目计划.txt", "项目简报.txt", "项链.txt", "无关.txt"} {
		if err = os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
	tt := ui.NewTester(a.popupView, 760, 520)
	defer tt.Close()
	settle(a, tt)
	tt.Key(ui.Cmd, ui.KeyK)
	for _, step := range []struct {
		input string
		n     int
	}{{"项", 4}, {"目", 3}, {"会", 1}} {
		tt.Type(step.input)
		a.workers.Wait()
		tt.Frame()
		if len(a.hits.Peek()) != step.n || !a.searching.Peek() || !tt.HasText("项目会议.txt") {
			t.Fatalf("first results for %q: %v", a.query.Peek(), tt.Texts())
		}
	}
	// Leave several completions in flight, including the slower full pass.
	tt.Advance(135 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Type("无")
	tt.Type("关")
	settle(a, tt)
	if a.selected().Name() != "无关.txt" || len(a.hits.Peek()) != 1 || tt.HasText("项目会议.txt") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if err = tt.Click("视频"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if a.kind.Peek() != "video" || len(a.hits.Peek()) != 0 {
		t.Fatal(tt.Texts())
	}

	// Verify the speech toggle in the search and recognition tab.
	ttSettings := ui.NewTester(a.settingsView, 960, 650)
	defer ttSettings.Close()
	if err = ttSettings.Click("搜索与识别"); err != nil {
		t.Fatal(err)
	}
	ttSettings.Frame()
	if err = ttSettings.Click("音频语音转写"); err != nil {
		t.Fatal(err)
	}
	settle(a, ttSettings)
	enabled, err := idx.SpeechEnabled(t.Context())
	if err != nil || enabled || a.speechEnabled.Peek() || !ttSettings.HasText("已暂停识别新音频") {
		t.Fatal(err, ttSettings.Texts())
	}
}

func TestSettingsNavigation(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.folders = []string{"/Users/Local/Documents", "/Users/Local/Desktop", "/Users/Local/Music", "/Users/Local/Photos"}
	a.scope = search.Scope{"": true}
	a.drives.Set([]search.Drive{{Path: "/", Files: 154320}, {Path: "/Volumes/Archive", Files: 30000}})
	a.totals.Set(search.Totals{Entries: 184320, Texts: 20000, Read: 18200, Eligible: 10000, Encoded: 9700, Audio: 600, PendingSpeech: 102})
	a.server.Set(&embedding.Server{})
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetScale(2)
	tt.SetTitleBar(ui.TitleBar{Height: 56, Left: 84, Bottom: 34, ControlsLeft: 20})
	tt.SetReduceMotion(true)
	tt.Advance(2 * time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(250 * time.Millisecond)
	}
	if !tt.HasText("91%") || !tt.HasText("97%") || !tt.HasText("83%") || tt.HasExactText("视频字幕") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "overview")
	tt.SetDark(true)
	tt.Advance(2 * time.Second)
	capture(t, tt, "overview-dark")
	tt.SetDark(false)
	tt.Advance(250 * time.Millisecond)
	click("磁盘")
	if !tt.HasText("在线磁盘") || !tt.HasText("Archive") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "disks")
	click("维护")
	if !tt.HasText("索引维护") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "maintenance")
	click("后退")
	if !tt.HasText("在线磁盘") {
		t.Fatal("back lost the previous page", tt.Texts())
	}
	click("前进")
	if !tt.HasText("索引维护") {
		t.Fatal("forward lost the next page", tt.Texts())
	}
	click("后退")
	click("索引范围")
	if next, ok := tt.AccessByRole(ui.RoleButton, "前进"); !ok || !next.Disabled {
		t.Fatal("a new visit must clear forward history", next)
	}
	click("全不选")
	click("收起侧栏")
	if tt.HasText("索引进度") || !tt.HasText("仅索引文件名和文件夹名") {
		t.Fatal(tt.Texts())
	}
	click("展开侧栏")
	if !tt.HasText("仅索引文件名和文件夹名") {
		t.Fatal("sidebar toggle reset the unsaved scope")
	}
	click("返回")
	click("Kestray")
	capture(t, tt, "settings-menu")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if x, ok := tt.AccessByRole(ui.RoleMenuButton, "Kestray"); !ok || x.Expanded {
		t.Fatal(x)
	}
	click("快捷键")
	if err := tt.Focus("快捷键 " + shortcutDisplay("Alt+Space")); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.shortcut.Peek() != "Alt+Shift+Space" {
		t.Fatal("keyboard radio selection failed", tt.Texts())
	}
	click("搜索与识别")
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, "音频语音转写"); !ok || !sw.Checked {
		t.Fatal(sw)
	}
	click("概览")
	stats := a.totals.Peek()
	stats.Videos = 20
	stats.PendingScreen = 5
	a.totals.Set(stats)
	tt.Frame()
	if !tt.HasText("75%") || !tt.HasExactText("视频字幕") {
		t.Fatal(tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestSettingsWindowSizes(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.folders = []string{"/Users/Local/Documents"}
	a.scope = search.Scope{"": false}
	a.totals.Set(search.Totals{Entries: 123456789, Texts: 11111111, Read: 10788931, Videos: 500000, PendingScreen: 51337})
	a.content.Set("正在提取正文")
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.SetTitleBar(ui.TitleBar{Height: 44, Right: 138, Bottom: 44})
	for _, size := range []struct{ w, h int }{{540, 440}, {740, 440}, {880, 560}, {1360, 830}} {
		w, h := size.w, size.h
		tt.MoveTo(ui.Point{X: 2, Y: 2})
		tt.Resize(float32(w), float32(h))
		tt.Advance(time.Second)
		if w >= 740 {
			title, hasTitle := tt.AccessByRole(ui.RoleHeading, "概览")
			sectionTitle, hasSection := tt.AccessByRole(ui.RoleHeading, "内容处理")
			if !hasTitle || !hasSection || title.Bounds.X != sectionTitle.Bounds.X {
				t.Fatalf("%dx%d: title and processing heading misaligned: %v %v", w, h, title.Bounds, sectionTitle.Bounds)
			}
			video, ok := tt.Find("视频字幕")
			if !ok || video.X > sidebarWidth || video.Y+video.H > float32(h)-sidebarInset {
				t.Fatalf("%dx%d: last progress row clipped: %+v", w, h, video)
			}
		}
		for _, label := range []string{"重新扫描", "暂停索引", "索引范围", "搜索与识别", "维护"} {
			button, ok := tt.AccessByRole(ui.RoleButton, label)
			r := button.Bounds
			if !ok || button.Offscreen || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > float32(w) || r.Y+r.H > float32(h) || (r.Y < 44 && r.X+r.W > float32(w)-138) {
				t.Fatalf("%dx%d: %s out of bounds: %+v", w, h, label, r)
			}
		}
		if picker, ok := tt.AccessByRole(ui.RoleRadioGroup, "外观"); !ok || picker.Bounds.W != appearanceWidth || picker.Bounds.X+picker.Bounds.W > float32(w)-138 {
			t.Fatalf("%dx%d: appearance control overlaps window buttons: %+v", w, h, picker.Bounds)
		}
		capture(t, tt, fmt.Sprintf("settings-%d", w))
		if err := tt.Click("索引范围"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		save, ok := tt.Find("保存范围")
		if !ok || save.Y+save.H > float32(h) {
			t.Fatalf("save clipped at %dx%d: %+v", w, h, save)
		}
		if w == 540 || w == 740 {
			capture(t, tt, fmt.Sprintf("scope-%d", w))
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.choosing.Peek() {
			t.Fatal("Escape did not leave the folder picker")
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestWarmStartupScanIsSilent(t *testing.T) {
	root := t.TempDir()
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := idx.SetScope(t.Context(), search.Scope{"": true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "existing.md"), []byte("已有索引内容"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := idx.SetRoots(t.Context(), []string{root}); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.ScanNames(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Extract(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	before, err := idx.Totals(t.Context())
	if err != nil || before.Entries == 0 {
		t.Fatalf("expected pre-populated index entries, got %+v err=%v", before, err)
	}

	unblock := make(chan struct{})
	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) {
		<-unblock
		return []string{root}, nil
	})
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.Frame()

	if !a.scanningNames || !a.silentScan || a.names.Peek() != "" || a.shortStatus() != "自动同步中" {
		t.Fatalf("expected silent background scan on warm start: scanning=%v silent=%v names=%q status=%q",
			a.scanningNames, a.silentScan, a.names.Peek(), a.shortStatus())
	}
	if tt.HasText("正在扫描文件") || tt.HasText("正在检查本机磁盘") || !tt.HasText("100%") {
		t.Fatalf("warm start leaked scan banner or hid percentages: %v", tt.Texts())
	}

	if err := tt.Click("重新扫描"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.names.Peek() == "" || a.silentScan {
		t.Fatalf("manual rescan did not promote silent scan to visible: names=%q silent=%v", a.names.Peek(), a.silentScan)
	}

	if err := os.WriteFile(filepath.Join(root, "new.md"), []byte("重启期间新增"), 0600); err != nil {
		t.Fatal(err)
	}
	close(unblock)
	settle(a, tt)
	if a.scanningNames || a.silentScan {
		t.Fatalf("scan did not clear flags on finish: scanning=%v silent=%v", a.scanningNames, a.silentScan)
	}
	if after := a.totals.Peek(); after.Entries <= before.Entries {
		t.Fatalf("expected new file to be indexed: before=%+v after=%+v", before, after)
	}
}

func TestScrollKeepsFrameClockWarmBriefly(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.drives.Set([]search.Drive{{Path: "/", Files: 100}})
	a.totals.Set(search.Totals{Entries: 100, Texts: 50, Read: 50, Eligible: 50, Encoded: 50})
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.Frame()

	if tt.Animating() {
		t.Fatal("expected idle frame clock before scrolling")
	}
	tt.Scroll(ui.Point{X: 500, Y: 300}, 0, 40)
	if !tt.Animating() {
		t.Fatal("expected scrolling to warm frame clock briefly")
	}
	tt.Advance(350 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected frame clock to stop after scroll warm window")
	}
}
