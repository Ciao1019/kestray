package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/search"
)

func islandFixture(t *testing.T, geo notchGeometry) (*client, *ui.Tester) {
	t.Helper()
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.desktop = true
	a.islandEnabled.Set(true)
	a.islandNotch.Set(geo)
	a.popupNotch.Set(geo)
	w, h := islandStageSize(geo)
	tt := ui.NewTester(a.islandView, float32(w), float32(h))
	t.Cleanup(tt.Close)
	tt.Frame()
	return a, tt
}

func TestNotchShapePathGeometry(t *testing.T) {
	const (
		x0     float32 = 100
		y0     float32 = 0
		innerW float32 = 240
		h      float32 = 34
		topR   float32 = 8
		botR   float32 = 13
	)
	p := buildNotchPath(x0, y0, innerW, h, topR, botR)
	b := p.Bounds()
	wantX := x0 - topR
	wantW := innerW + topR*2
	if b.X != wantX || b.Y != y0 || b.W != wantW || b.H != h {
		t.Fatalf("path bounds = %+v, want X=%.1f Y=%.1f W=%.1f H=%.1f", b, wantX, y0, wantW, h)
	}
}

func TestIslandCapsuleNotchAndHover(t *testing.T) {
	if !islandSupported {
		t.Skip("island mode is macOS-only in v1")
	}
	geo := notchGeometry{
		DisplayBounds: mygo.Rectangle{X: 0, Y: 0, Width: 1470, Height: 956},
		HasNotch:      true,
		NotchWidth:    179,
		NotchHeight:   32,
		MenuBarHeight: 32,
	}
	a, tt := islandFixture(t, geo)
	tt.SetReduceMotion(true)
	tt.Frame()

	idle, ok := tt.Find("Kestray 灵动岛")
	if !ok {
		t.Fatal("missing island capsule")
	}
	want := islandTargetSpec(geo, a.islandStatePeek(), false, false, false, 0)
	if idle.W != want.innerW || idle.H != want.height {
		t.Fatalf("idle size = (%.1f, %.1f), want (%.1f, %.1f)", idle.W, idle.H, want.innerW, want.height)
	}

	tt.MoveTo(idle.Center())
	tt.Advance(200 * time.Millisecond)
	hov, ok := tt.Find("Kestray 灵动岛")
	if !ok {
		t.Fatal("missing hovered island capsule")
	}
	if hov.W <= idle.W {
		t.Fatalf("hover should subtly expand width: idle=%.1f hovered=%.1f", idle.W, hov.W)
	}
	if a.popupVisible.Peek() {
		t.Fatal("hovering the capsule must not open popup")
	}

	if err := tt.Click("Kestray 灵动岛开关"); err != nil {
		t.Fatalf("click island: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if !a.popupVisible.Peek() || !a.islandExpanded.Peek() {
		t.Fatalf("clicking the capsule should open single-window island search: visible=%v expanded=%v", a.popupVisible.Peek(), a.islandExpanded.Peek())
	}
	expanded, ok := tt.Find("Kestray 灵动岛")
	if !ok {
		t.Fatal("missing expanded single-window island")
	}
	if expanded.W < float32(popupWidth) || expanded.H < float32(popupBarWindowHeight) {
		t.Fatalf("expanded island = (%.1f, %.1f), want >= (%d, %d)", expanded.W, expanded.H, popupWidth, popupBarWindowHeight)
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestIslandCapsuleProgressStates(t *testing.T) {
	geo := notchGeometry{
		DisplayBounds: mygo.Rectangle{X: 0, Y: 0, Width: 1470, Height: 956},
		HasNotch:      true,
		NotchWidth:    179,
		NotchHeight:   32,
		MenuBarHeight: 32,
	}
	a, tt := islandFixture(t, geo)
	tt.SetReduceMotion(true)

	idle, _ := tt.Find("Kestray 灵动岛")

	a.names.Set("扫描文稿")
	tt.Frame()
	if !tt.HasText("扫描中") {
		t.Fatalf("expected scanning label, got %v", tt.Texts())
	}
	scanning, _ := tt.Find("Kestray 灵动岛")
	if scanning.W <= idle.W {
		t.Fatalf("busy island should expand width: idle=%.1f scanning=%.1f", idle.W, scanning.W)
	}

	a.names.Set("")
	a.content.Set("提取正文")
	a.totals.Set(search.Totals{Texts: 100, Read: 45})
	tt.Frame()
	if !tt.HasText("正文 45%") {
		t.Fatalf("expected content progress label, got %v", tt.Texts())
	}

	a.content.Set("")
	a.loading.Set("正在下载模型…")
	a.downloaded.Set(embedding.ModelBytes() / 2)
	tt.Frame()
	if !tt.HasText("下载 50%") {
		t.Fatalf("expected model download progress label, got %v", tt.Texts())
	}

	a.loading.Set("")
	a.downloaded.Set(-1)
	a.paused.Set(true)
	tt.Frame()
	if !tt.HasText("已暂停") {
		t.Fatalf("expected paused label, got %v", tt.Texts())
	}
}

func TestIslandCapsuleDropZone(t *testing.T) {
	geo := notchGeometry{
		DisplayBounds: mygo.Rectangle{X: 0, Y: 0, Width: 1470, Height: 956},
		HasNotch:      true,
		NotchWidth:    179,
		NotchHeight:   32,
		MenuBarHeight: 32,
	}
	a, tt := islandFixture(t, geo)
	tt.SetReduceMotion(true)

	a.islandDropOver.Set(true)
	tt.Frame()
	dropRect, ok := tt.Find("Kestray 灵动岛")
	if !ok {
		t.Fatal("missing island drop zone")
	}
	if !tt.HasText("松手以图搜图") {
		t.Fatalf("expected drop zone prompt, got %v", tt.Texts())
	}
	if dropRect.H < float32(geo.NotchHeight+70) {
		t.Fatalf("drop zone should expand below notch, got height %.1f", dropRect.H)
	}
	a.islandDropOver.Set(false)

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	a.handleIslandDroppedFiles([]string{imgPath})
	if a.imageQuery.Peek() == nil {
		t.Fatal("dropping an image should set imageQuery")
	}
	if !a.popupVisible.Peek() {
		t.Fatal("dropping an image should open search")
	}

	docPath := filepath.Join(dir, "季度总结.pdf")
	if err := os.WriteFile(docPath, []byte("not-an-image"), 0600); err != nil {
		t.Fatal(err)
	}
	a.handleIslandDroppedFiles([]string{docPath})
	if a.imageQuery.Peek() != nil {
		t.Fatal("dropping a non-image file should clear imageQuery")
	}
	if a.query.Peek() != "季度总结.pdf" {
		t.Fatalf("query = %q, want %q", a.query.Peek(), "季度总结.pdf")
	}
	if !a.popupVisible.Peek() {
		t.Fatal("dropping a file should open search")
	}
}

func TestIslandAndShortcutPopupDecoupled(t *testing.T) {
	if !islandSupported {
		t.Skip("island mode is macOS-only in v1")
	}
	geo := notchGeometry{
		DisplayBounds: mygo.Rectangle{X: 0, Y: 0, Width: 1470, Height: 956},
		HasNotch:      true,
		NotchWidth:    179,
		NotchHeight:   32,
		MenuBarHeight: 32,
	}
	a, tt := islandFixture(t, geo)
	tt.SetReduceMotion(true)

	// Open the island independently via click/scroll path.
	a.showIslandPopup()
	tt.Advance(400 * time.Millisecond)
	if !a.islandExpanded.Peek() || !a.popupVisible.Peek() {
		t.Fatalf("expected island expanded, got visible=%v expanded=%v", a.popupVisible.Peek(), a.islandExpanded.Peek())
	}

	// Global shortcut togglePopup() must open the centered popup and collapse the island.
	a.togglePopup()
	tt.Advance(400 * time.Millisecond)
	if !a.popupVisible.Peek() || a.islandExpanded.Peek() {
		t.Fatalf("shortcut should open centered popup and collapse island, got visible=%v expanded=%v", a.popupVisible.Peek(), a.islandExpanded.Peek())
	}

	// Pressing shortcut again closes the centered popup.
	a.togglePopup()
	tt.Advance(400 * time.Millisecond)
	if a.popupVisible.Peek() || a.islandExpanded.Peek() {
		t.Fatalf("second shortcut should close centered popup, got visible=%v expanded=%v", a.popupVisible.Peek(), a.islandExpanded.Peek())
	}

	// From an expanded island, clicking "在居中搜索框打开" transfers to centered popup.
	a.showIslandPopup()
	tt.Advance(400 * time.Millisecond)
	if err := tt.Click("在居中搜索框打开"); err != nil {
		t.Fatalf("click open in center popup: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if !a.popupVisible.Peek() || a.islandExpanded.Peek() {
		t.Fatalf("expected centered popup after transfer, got visible=%v expanded=%v", a.popupVisible.Peek(), a.islandExpanded.Peek())
	}
}

func TestIslandBackdropDoesNotCoverContent(t *testing.T) {
	geo := notchGeometry{
		DisplayBounds: mygo.Rectangle{X: 0, Y: 0, Width: 1470, Height: 956},
		HasNotch:      true,
		NotchWidth:    179,
		NotchHeight:   32,
		MenuBarHeight: 32,
	}
	a, tt := islandFixture(t, geo)
	tt.SetReduceMotion(true)
	a.content.Set("提取正文")
	a.totals.Set(search.Totals{Texts: 100, Read: 45})
	tt.Frame()

	img := tt.Image()
	// Transparent stage corners must remain fully transparent.
	if a1 := img.RGBAAt(4, 4).A; a1 != 0 {
		t.Fatalf("top-left transparent pixel alpha = %d, want 0", a1)
	}
	if a2 := img.RGBAAt(4, 400).A; a2 != 0 {
		t.Fatalf("lower-left transparent pixel alpha = %d, want 0", a2)
	}
	// Center of notch must be pure black opaque.
	center := img.RGBAAt(img.Bounds().Dx()/2, 16)
	if center != (color.RGBA{R: 0, G: 0, B: 0, A: 255}) {
		t.Fatalf("notch center pixel = %+v, want pure opaque black", center)
	}
	// Foreground text "正文 45%" must have visible bright pixels (not covered by backdrop).
	r, ok := tt.Find("正文 45%")
	if !ok {
		t.Fatalf("missing progress text, got %v", tt.Texts())
	}
	bright := 0
	for y := int(r.Y); y <= int(r.Y+r.H); y++ {
		for x := int(r.X); x <= int(r.X+r.W); x++ {
			c := img.RGBAAt(x, y)
			if c.R > 120 || c.G > 120 || c.B > 120 {
				bright++
			}
		}
	}
	if bright == 0 {
		t.Fatalf("progress text rect %+v appears completely obscured by backdrop", r)
	}
}

func TestIslandHoverRightWingNotClipped(t *testing.T) {
	if !islandSupported {
		t.Skip("island mode is macOS-only in v1")
	}
	geo := notchGeometry{
		DisplayBounds: mygo.Rectangle{X: 0, Y: 0, Width: 1470, Height: 956},
		HasNotch:      true,
		NotchWidth:    179,
		NotchHeight:   32,
		MenuBarHeight: 32,
	}
	a, tt := islandFixture(t, geo)
	tt.SetReduceMotion(true)
	a.islandHover.Set(true)
	tt.Frame()

	islandRect, ok := tt.Find("Kestray 灵动岛")
	if !ok {
		t.Fatal("missing island capsule")
	}
	labelRect, ok := tt.Find("展开")
	if !ok {
		t.Fatalf("missing hover hint %q, got %v", "展开", tt.Texts())
	}
	if labelRect.X+labelRect.W > islandRect.X+islandRect.W-8 {
		t.Fatalf("hover hint %+v clipped by island right edge (%.1f)", labelRect, islandRect.X+islandRect.W)
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestIslandScrollGestureOpenAndClose(t *testing.T) {
	now := time.Unix(1000, 0)

	// Classic scroll wheel (natural=false): DY > 0 scrolls down to open, DY < 0 scrolls up to close.
	var g islandScrollGesture
	if act := g.feed(now, 40, false, false, ui.ScrollNoPhase, false, false); act != 1 {
		t.Fatalf("classic wheel down should open, got %d", act)
	}
	// Cooldown blocks immediate re-trigger.
	if act := g.feed(now.Add(100*time.Millisecond), -40, false, false, ui.ScrollNoPhase, false, true); act != 0 {
		t.Fatalf("cooldown should suppress trigger, got %d", act)
	}
	// Momentum scroll must be ignored even after cooldown.
	if act := g.feed(now.Add(500*time.Millisecond), -80, false, true, ui.ScrollNoPhase, false, true); act != 0 {
		t.Fatalf("momentum event should be ignored, got %d", act)
	}
	if act := g.feed(now.Add(600*time.Millisecond), -40, false, false, ui.ScrollNoPhase, false, true); act != -1 {
		t.Fatalf("classic wheel up should close, got %d", act)
	}

	// Natural scrolling (natural=true): DY < 0 pulls down to open, DY > 0 pushes up to close.
	var ng islandScrollGesture
	if act := ng.feed(now, -16, true, false, ui.ScrollBegan, true, false); act != 0 {
		t.Fatalf("small trackpad pull should not open yet, got %d", act)
	}
	if act := ng.feed(now.Add(40*time.Millisecond), -14, true, false, ui.ScrollNoPhase, true, false); act != 1 {
		t.Fatalf("accumulated natural pull down should open, got %d", act)
	}
	if act := ng.feed(now.Add(500*time.Millisecond), 36, true, false, ui.ScrollBegan, true, true); act != -1 {
		t.Fatalf("natural push up should close, got %d", act)
	}
}
