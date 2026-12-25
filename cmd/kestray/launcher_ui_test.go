package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"kestray/internal/search"
)

func TestAppSearchPinyinFrecencyAndCommands(t *testing.T) {
	root := t.TempDir()
	docPath := filepath.Join(root, "年度采购合同.md")
	if err := os.WriteFile(docPath, []byte("采购订单明细"), 0600); err != nil {
		t.Fatal(err)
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
	a.enableCommands = true
	a.listApps = func() ([]mygo.InstalledApp, error) {
		return []mygo.InstalledApp{
			{Name: "微信", ID: "com.tencent.xinWeChat", Path: "/Applications/WeChat.app"},
			{Name: "网易云音乐", ID: "com.netease.163music", Path: "/Applications/NeteaseMusic.app"},
			{Name: "系统设置", ID: "com.apple.systempreferences", Path: "/System/Applications/System Settings.app"},
			{Name: "Visual Studio Code", ID: "com.microsoft.VSCode", Path: "/Applications/Visual Studio Code.app"},
		}, nil
	}
	a.fileIcon = func(string, int) ([]byte, error) {
		return kestrelPNG, nil
	}
	var launched mygo.InstalledApp
	a.launchApp = func(app mygo.InstalledApp) error {
		launched = app
		return nil
	}
	var previewed string
	a.previewFile = func(path string) error {
		previewed = path
		return nil
	}

	a.popupVisible.Set(true)
	tt := ui.NewTester(a.popupView, 760, 520)
	defer tt.Close()
	tt.SetReduceMotion(true)
	settle(a, tt)

	// 1. Pinyin initials search ("wx" -> "微信") in single-column Petrichor row.
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("wx")
	settle(a, tt)
	if a.selected().Title != "微信" || !tt.HasText("启动") || !tt.HasText("WeChat · /Applications") {
		t.Fatalf("wx did not match WeChat: selected=%+v texts=%v", a.selected(), tt.Texts())
	}

	// 2. English bundle stem search ("WeChat" -> "微信").
	tt.Key(0, ui.KeyEscape)
	tt.Type("WeChat")
	settle(a, tt)
	if a.selected().Title != "微信" {
		t.Fatalf("WeChat stem did not match 微信: selected=%+v", a.selected())
	}

	// 3. Polyphonic Pinyin initials ("wyyyy" -> "网易云音乐") & Launch + Frecency promotion.
	tt.Key(0, ui.KeyEscape)
	tt.Type("wyyyy")
	settle(a, tt)
	if a.selected().Title != "网易云音乐" {
		t.Fatalf("wyyyy did not match 网易云音乐: selected=%+v", a.selected())
	}
	tt.Key(0, ui.KeyEnter)
	settle(a, tt)
	if launched.ID != "com.netease.163music" || a.popupVisible.Peek() {
		t.Fatalf("expected 网易云音乐 launched and popup hidden, got %+v visible=%v", launched, a.popupVisible.Peek())
	}

	// Reopen popup and type "w": 网易云音乐 now outranks 微信 thanks to Frecency.
	a.showPopup()
	tt.Key(0, ui.KeyEscape)
	tt.Type("w")
	settle(a, tt)
	if a.selected().Title != "网易云音乐" {
		t.Fatalf("expected Frecency to rank 网易云音乐 first for 'w', got %+v", a.selected())
	}

	// 4. Inline calculator ("128 * 45" -> "= 5,760", Enter copies "5760").
	tt.Key(0, ui.KeyEscape)
	tt.Type("128 * 45")
	settle(a, tt)
	if a.selected().Kind != search.Calc || a.selected().Title != "= 5,760" || !tt.HasText("复制") {
		t.Fatalf("calculator failed: selected=%+v texts=%v", a.selected(), tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	settle(a, tt)
	if tt.Clipboard() != "5760" {
		t.Fatalf("expected calculator clipboard '5760', got %q", tt.Clipboard())
	}

	// 5. System quick command ("深色模式" -> "切换系统深色 / 浅色外观").
	a.showPopup()
	tt.Key(0, ui.KeyEscape)
	tt.Type("深色模式")
	settle(a, tt)
	if a.selected().Kind != search.Command || a.selected().AppID != "dark_mode" || !tt.HasText("执行") {
		t.Fatalf("system command not found: selected=%+v texts=%v", a.selected(), tt.Texts())
	}

	// 6. Petrichor Tab Grid Picker -> Document filter, in-place Peek via Space/ArrowRight/Cmd+Y, Quick Look inside Peek, and File Drag-Out.
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if err := tt.Click("文档"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if a.selected().Path != docPath {
		t.Fatalf("expected docPath selected in Document filter, got %+v", a.selected())
	}
	// Spacebar when query is empty opens in-place Petrichor Peek Card without inserting whitespace;
	// pressing Space again inside Peek invokes native Quick Look.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !a.inPeekPeek() || a.query.Peek() != "" || !tt.HasText("打开文件") {
		t.Fatalf("Spacebar did not open in-place Peek Card: inPeek=%v query=%q texts=%v", a.inPeekPeek(), a.query.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeySpace)
	if previewed != docPath {
		t.Fatalf("Spacebar Quick Look inside Peek failed: previewed=%q", previewed)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.inPeekPeek() {
		t.Fatal("Escape should return from Peek Card to results list")
	}
	previewed = ""
	tt.Type("cght")
	settle(a, tt)
	if a.selected().Path != docPath {
		t.Fatalf("pinyin file query 'cght' did not select docPath: %+v", a.selected())
	}
	// ArrowRight at the end of input opens in-place Peek Card; Cmd+Y inside Peek triggers Quick Look.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !a.inPeekPeek() {
		t.Fatal("ArrowRight at end of input did not open in-place Peek Card")
	}
	tt.Key(ui.Cmd, ui.KeyY)
	if previewed != docPath {
		t.Fatalf("Cmd+Y Quick Look inside Peek failed: previewed=%q", previewed)
	}
	// Backspace on empty Peek draft returns to results list while keeping query 'cght' intact.
	tt.Key(0, ui.KeyBackspace)
	settle(a, tt)
	if a.inPeekPeek() || a.query.Peek() != "cght" {
		t.Fatalf("Backspace should exit Peek and preserve query: inPeek=%v query=%q", a.inPeekPeek(), a.query.Peek())
	}

	// Direct file drag-out from result row. Move the pointer off the rows
	// first so the row's tooltip does not shadow the title.
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	settle(a, tt)
	rowRect, ok := tt.Find("年度采购合同.md")
	if !ok {
		t.Fatalf("expected result row in view, texts=%v", tt.Texts())
	}
	startPt := rowRect.Center()
	endPt := ui.Point{X: startPt.X + 25, Y: startPt.Y + 25}
	tt.Press(startPt, 0)
	tt.MoveTo(endPt)
	dd := tt.DataDrag()
	if dd == nil {
		t.Fatalf("expected native file drag to start from result row at %+v (rect=%+v)", startPt, rowRect)
	}
	files, err := dd.Data.Files()
	if err != nil || len(files) != 1 || files[0] != docPath || !a.dragging {
		t.Fatalf("unexpected dragged files=%v err=%v dragging=%v", files, err, a.dragging)
	}
	tt.Release(endPt)
	tt.FinishDataDrag(transfer.Result{Operation: transfer.Copy})
	if a.dragging {
		t.Fatal("expected dragging flag cleared after FinishDataDrag")
	}

	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}
