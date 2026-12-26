package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"kestray/internal/search"
)

func launcherFixture(t *testing.T) (*client, *ui.Tester) {
	t.Helper()
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.desktop = true
	a.popupRoom.Set(750)
	tt := ui.NewTester(a.popupView, popupWidth, 720)
	t.Cleanup(tt.Close)
	a.showPopup()
	tt.Advance(380 * time.Millisecond)
	return a, tt
}

func TestPopupFilterMotion(t *testing.T) {
	a, tt := launcherFixture(t)
	rect := func() ui.Rect {
		r, ok := tt.Find("Kestray 搜索面板")
		if !ok {
			t.Fatal("missing panel")
		}
		return r
	}
	empty := rect()
	hits := []search.Hit{
		{ID: 1, Source: "name", Path: "/Documents/项目计划.md", Kind: "doc"},
		{ID: 2, Source: "name", Path: "/Documents/项目周报.docx", Kind: "doc"},
		{ID: 3, Source: "name", Path: "/Documents/项目会议.txt", Kind: "doc"},
		{ID: 4, Source: "name", Path: "/Documents/项目归档", Kind: "folder"},
		{ID: 5, Source: "name", Path: "/Documents/项目资料", Kind: "folder"},
	}
	tt.Type("项目")
	a.setHits(hits)
	tt.Advance(64 * time.Millisecond)
	opening := rect()
	tt.Advance(650 * time.Millisecond)
	full := rect()
	tt.Type("会议")
	a.setHits(hits[2:3])
	tt.Advance(66 * time.Millisecond)
	filtering := rect()
	tt.Advance(650 * time.Millisecond)
	one := rect()
	t.Logf("idle, opening, full, narrowing, one %v %v %v %v %v, content=%.2f", empty, opening, full, filtering, one, a.list.ContentHeight())
	capture(t, tt, "filtered")
	if empty.H != popupBarWindowHeight || opening.H <= empty.H || opening.H >= full.H ||
		one.H <= empty.H || one.H >= filtering.H || filtering.H >= full.H || one.Y != empty.Y || one.H > empty.H+125 {
		t.Error("panel should grow from the top and contract with its filtered list")
	}
	if r, ok := tt.Find("项目会议.txt"); !ok || r.Y < popupHeaderHeight+popupInputHeight || r.Y+r.H > one.H-popupFooterHeight {
		t.Errorf("filtered item at %v outside panel %v", r, one)
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Error(u)
	}
}

func TestPopupCancelPendingRun(t *testing.T) {
	a, tt := launcherFixture(t)
	h := search.Hit{ID: 1, Path: filepath.Join(t.TempDir(), "notes.md"), Kind: "doc", Source: "name"}
	if err := os.WriteFile(h.Path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.openFile = func(path string) error { t.Errorf("unexpected open of %q", path); return nil }
	tt.Type("notes")
	a.setHits([]search.Hit{h})
	tt.Key(0, ui.KeyEnter)
	if a.running.Peek() == 0 {
		t.Fatal("missing run feedback")
	}
	tt.Type("2")
	if a.running.Peek() != 0 {
		t.Fatal("typing did not cancel pending action")
	}
	tt.Key(0, ui.KeyEnter)
	a.hidePopup()
	a.showPopup()
	tt.Advance(time.Second)
	if a.lastRun.Peek() != "" || a.running.Peek() != 0 {
		t.Fatalf("stale completion %q", a.lastRun.Peek())
	}
}

func TestPopupToolbarAndFilters(t *testing.T) {
	a, tt := launcherFixture(t)
	tt.SetReduceMotion(true)
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("最近修改")
	if !a.browsingRecent.Peek() {
		t.Fatal("recent button did not expand results")
	}
	click("最近修改")
	if a.popupExpandedPeek() {
		t.Fatal("toggling recent off did not collapse results")
	}
	click("筛选与引擎")
	if !a.pickerOpen.Peek() {
		t.Fatal("missing filter panel")
	}
	click("应用")
	if a.kind.Peek() != search.App {
		t.Fatal("missing app filter")
	}
	tt.Type("图")
	if a.query.Peek() != "图" {
		t.Fatal("app switch lost input focus")
	}
	click("清除筛选")
	if a.kind.Peek() != "" || a.query.Peek() != "图" {
		t.Fatal("clearing filter lost query")
	}
	click("筛选与引擎")
	if !a.pickerOpen.Peek() {
		t.Fatal("missing filter panel")
	}
	click("文档")
	if a.kind.Peek() != "doc" || a.query.Peek() != "图" {
		t.Fatal("filter lost query")
	}
	click("筛选与引擎")
	if !a.pickerOpen.Peek() {
		t.Fatal("missing filter panel")
	}
	tt.Key(0, ui.KeyEscape)
	click("清除搜索")
	if a.query.Peek() != "" || a.kind.Peek() != "doc" {
		t.Fatal("clear search button did not preserve active filter")
	}
	click("清除筛选")
	if a.kind.Peek() != "" || a.popupExpandedPeek() {
		t.Fatal("clearing last filter did not collapse popup")
	}
	click("切换窗口大小")
	tt.Resize(popupWideWidth, 720)
	if r, _ := tt.Find("Kestray 搜索面板"); r.W != popupWideWidth {
		t.Fatalf("wide panel %v", r)
	}
	click("固定搜索框")
	tt.Type("18*32")
	tt.Key(0, ui.KeyEnter)
	if !a.pinned.Peek() || tt.Clipboard() != "576" || !tt.HasText("计算结果已复制") || !a.popupVisible.Peek() {
		t.Fatalf("pinned calculator: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	if a.popupVisible.Peek() {
		t.Fatal("cannot explicitly dismiss a pin")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestPopupNativeTransparencyAndNarrowLayout(t *testing.T) {
	a, tt := launcherFixture(t)
	tt.SetVibrancy(true)
	image := tt.Image()
	outer, inner := image.RGBAAt(310, popupHeaderHeight/2), image.RGBAAt(310, popupHeaderHeight+4)
	if outer.A == 0 || outer.A == 255 || inner.A == 0 || inner.A == 255 || image.RGBAAt(0, 0).A != 0 {
		t.Fatalf("unexpected material frame %v, inner %v", outer, inner)
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, ReduceTransparency: true})
	if tt.Image().RGBAAt(310, popupHeaderHeight/2).A != 255 {
		t.Fatal("reduced transparency must mask the desktop")
	}
	a.popupRoom.Set(440)
	tt.Resize(390, 440)
	tt.Type("审稿")
	tt.Advance(250 * time.Millisecond)
	for _, label := range []string{"搜索本地文件", "最近修改", "固定搜索框", "切换窗口大小", "设置与进度", "筛选与引擎", "筛选"} {
		if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 390 || r.Y+r.H > 440 || r.W <= 0 {
			t.Errorf("%q outside small display: %v", label, r)
		}
	}
	capture(t, tt, "narrow")
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Advance(time.Millisecond * 300)
	if r, ok := tt.Find("关键词检索"); !ok || r.Y+r.H > 440-popupFooterHeight {
		t.Errorf("picker selection below viewport: %v", r)
	}
	capture(t, tt, "narrow-picker")
}

func TestPopupRowCursorAndSlidingHighlight(t *testing.T) {
	a, tt := launcherFixture(t)
	hits := []search.Hit{
		{ID: 1, Source: "name", Path: "/Documents/项目计划.md", Kind: "doc"},
		{ID: 2, Source: "name", Path: "/Documents/项目周报.docx", Kind: "doc"},
		{ID: 3, Source: "name", Path: "/Documents/项目归档", Kind: "folder"},
	}
	tt.Type("项目")
	a.setHits(hits)
	tt.Advance(350 * time.Millisecond)

	row1, ok := tt.Find("项目计划.md")
	if !ok {
		t.Fatal("missing first row title")
	}
	row2, ok := tt.Find("项目周报.docx")
	if !ok {
		t.Fatal("missing second row title")
	}

	// Hovering over a filename must keep the native default arrow cursor (no hand, no I-beam).
	tt.MoveTo(row1.Center())
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Fatalf("cursor over filename = %v, want CursorDefault", got)
	}

	// Sample a vertical column inside the highlight pill's right empty area (clear of icons/text/return cap).
	pillTop := func() int {
		img := tt.Image()
		x := int(popupWidth - listPadX - 70)
		baseY := popupHeaderHeight + popupInputHeight + 2
		bestY, bestDiff := -1, 0
		bg := img.RGBAAt(x, baseY+4)
		for y := baseY; y < img.Bounds().Dy()-popupFooterHeight; y++ {
			c := img.RGBAAt(x, y)
			d := int(c.R) - int(bg.R)
			if d > 8 && d > bestDiff-2 {
				if bestY == -1 || d > bestDiff {
					bestY, bestDiff = y, d
				}
				return y
			}
		}
		return bestY
	}
	y1 := pillTop()
	if y1 < 0 {
		t.Fatal("could not locate sliding highlight pill on row 1")
	}

	// Move pointer to row 2 and verify mid-transition position and settled alignment.
	tt.MoveTo(row2.Center())
	tt.Advance(40 * time.Millisecond)
	yMid := pillTop()
	tt.Advance(250 * time.Millisecond)
	y2 := pillTop()
	expectedY2 := int(popupHeaderHeight + popupInputHeight + 1 + listPadY + groupHeaderFirstH + resultRowMarginY + resultRowH + resultRowMarginY*2)
	if yMid <= y1 || yMid >= y2 {
		t.Fatalf("sliding highlight did not glide smoothly: y1=%d yMid=%d y2=%d", y1, yMid, y2)
	}
	if diff := y2 - expectedY2; diff < -2 || diff > 2 {
		t.Fatalf("settled highlight pill y2=%d deviates from row 2 expected y=%d", y2, expectedY2)
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatal(u)
	}
}

func TestSearchPrefilterKeepsFilenameHits(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"项目计划.md", "项目会议.md", "无关文件.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) { return []string{root}, nil })
	tt := ui.NewTester(a.popupView, popupWidth, 520)
	defer tt.Close()
	settle(a, tt)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("项目")
	settle(a, tt)
	if len(a.hits.Peek()) != 2 {
		t.Fatalf("expected 2 initial hits, got %d", len(a.hits.Peek()))
	}
	// Narrow query synchronously; matching filename hit must stay visible before worker returns.
	tt.Type("会")
	tt.Frame()
	hits := a.hits.Peek()
	if len(hits) != 1 || hits[0].Name() != "项目会议.md" {
		t.Fatalf("prefilter dropped matching filename hit before worker completed: %+v", hits)
	}
}

func TestSemanticHitsAppendWithoutReorderingLexical(t *testing.T) {
	a, tt := launcherFixture(t)
	tt.SetReduceMotion(true)
	tt.Type("设计")
	lexical := []search.Hit{
		{ID: 1, Kind: "pdf", Source: "name", Path: "/Documents/设计规范.pdf"},
		{ID: 2, Kind: "doc", Source: "name", Path: "/Documents/设计周报.md"},
		{ID: 3, Kind: "folder", Source: "name", Path: "/Documents/设计归档"},
	}
	a.setHits(lexical)
	tt.Frame()
	if got := a.hits.Peek(); len(got) != 3 || got[0].ID != 1 || got[1].ID != 2 || got[2].ID != 3 {
		t.Fatalf("unexpected initial lexical order: %+v", got)
	}

	combined := append(append([]search.Hit(nil), lexical...),
		search.Hit{ID: 10, Kind: "doc", Source: "text", Path: "/Documents/视觉语言.md", Semantic: true},
		search.Hit{ID: 11, Kind: "pdf", Source: "text", Path: "/Documents/排版指南.pdf", Semantic: true},
	)
	a.setHits(combined)
	tt.Frame()
	got := a.hits.Peek()
	if len(got) != 5 || got[0].ID != 1 || got[1].ID != 2 || got[2].ID != 3 || got[3].ID != 10 || got[4].ID != 11 {
		t.Fatalf("semantic hits shuffled lexical rows: %+v", got)
	}
	if !tt.HasText("语义相关") {
		t.Fatalf("missing bottom semantic group header: %v", tt.Texts())
	}
	y10, ok10 := hitRowY(got, 10)
	y11, ok11 := hitRowY(got, 11)
	if !ok10 || !ok11 || y11-y10 != resultRowH+resultRowMarginY*2 {
		t.Fatalf("unexpected semantic group row offsets: y10=%v(%v) y11=%v(%v)", y10, ok10, y11, ok11)
	}
}

func TestDeletingQueryCharStaysAtTop(t *testing.T) {
	a, tt := launcherFixture(t)
	tt.SetReduceMotion(true)
	tt.Type("后视镜")
	anchor := search.Hit{ID: 100, Kind: "doc", Source: "name", Path: "/Documents/后视镜说明.md"}
	a.setHits([]search.Hit{anchor})
	tt.Frame()
	if !tt.HasText("后视镜说明.md") {
		t.Fatal(tt.Texts())
	}

	// Simulate deleting one character ("后视镜" -> "后视") where 15 new matches rank above the old anchor.
	tt.Key(0, ui.KeyBackspace)
	expanded := make([]search.Hit, 0, 16)
	for i := range 15 {
		expanded = append(expanded, search.Hit{ID: int64(i + 1), Kind: "doc", Source: "name", Path: fmt.Sprintf("/Documents/后视资料_%02d.md", i+1)})
	}
	expanded = append(expanded, anchor)
	a.setHits(expanded)
	a.scrollListToTop()
	tt.Advance(200 * time.Millisecond)

	firstRect, ok := tt.Find("后视资料_01.md")
	if !ok {
		t.Fatalf("expected top match visible after deleting char, got %v", tt.Texts())
	}
	listTop := float32(popupHeaderHeight + popupInputHeight + 1)
	if firstRect.Y < listTop || firstRect.Y > listTop+60 {
		t.Fatalf("top result not anchored at top of list: rect=%+v listTop=%.1f", firstRect, listTop)
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatal(u)
	}
}

func TestPopupImageSearchPastePickerAndClear(t *testing.T) {
	a, tt := launcherFixture(t)
	tt.SetReduceMotion(true)

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(t.TempDir(), "mockup.png")
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Paste image from clipboard via Cmd/Ctrl+V.
	a.popupCtx.Clipboard().SetData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBuf.Bytes()))))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if a.imageQuery.Peek() == nil || a.imageQuery.Peek().name != "剪贴板图片" || !a.popupExpandedPeek() {
		t.Fatalf("expected pasted clipboard image chip, got %+v", a.imageQuery.Peek())
	}
	if !tt.HasText("剪贴板图片") || !tt.HasText("以图搜图需要开启本地语义搜索") {
		t.Fatalf("expected image chip and model guidance in popup, got %v", tt.Texts())
	}

	// Escape with empty text clears the reference image chip before hiding the popup.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.imageQuery.Peek() != nil || !a.popupVisible.Peek() {
		t.Fatalf("expected Escape to clear image chip while keeping popup visible")
	}

	// 2. Pick image via the "以图搜图" button.
	a.pickImageFile = func() (string, error) { return imgPath, nil }
	if err := tt.Click("以图搜图"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for a.imageQuery.Peek() == nil && time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
	}
	if a.imageQuery.Peek() == nil || a.imageQuery.Peek().name != "mockup.png" {
		t.Fatalf("expected picked image mockup.png, got %+v", a.imageQuery.Peek())
	}

	// Clear via the chip button.
	if err := tt.Click("清除参考图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.imageQuery.Peek() != nil {
		t.Fatal("expected image chip cleared")
	}

	// 3. Dropped image file attaches immediately.
	a.handleDroppedFiles([]string{imgPath})
	tt.Frame()
	if a.imageQuery.Peek() == nil || a.imageQuery.Peek().path != imgPath {
		t.Fatalf("expected dropped image attached, got %+v", a.imageQuery.Peek())
	}
}
