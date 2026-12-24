package main

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The launcher stays dark in either appearance with a flush borderless input row.
func checkPopupSurface(t *testing.T, tt *ui.Tester) {
	t.Helper()
	img := tt.Image()
	x := img.Bounds().Dx() / 2
	// Sample the padding above the input so the placeholder cannot tint the pixel.
	outer, inner := img.RGBAAt(x, popupHeaderHeight/2), img.RGBAAt(x, popupHeaderHeight+4)
	if outer.R > 90 || inner.R > 90 || outer.A != 255 || inner.A != 255 {
		t.Fatalf("unexpected launcher tones, frame %v and input %v", outer, inner)
	}
}

func TestTrayIconTemplate(t *testing.T) {
	data, template := trayIcon("darwin")
	if !template {
		t.Fatal("macOS must tint the menu bar icon")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 36, 36) {
		t.Fatalf("unexpected tray size %v", img.Bounds())
	}
	var ink, clear bool
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			r, g, b, a := img.At(x, y).RGBA()
			if r|g|b != 0 {
				t.Fatal("tray template must use black with transparency")
			}
			ink = ink || a == 0xffff
			clear = clear || a == 0
		}
	}
	if !ink || !clear {
		t.Fatal("tray template needs both visible and transparent pixels")
	}
}

func TestKestrelIcon(t *testing.T) {
	data, template := trayIcon("windows")
	if template || !bytes.Equal(data, kestrelPNG) {
		t.Fatal("the Windows tray should use the full-color in-window icon")
	}
	if kestrel == nil {
		t.Fatal("could not decode the in-window icon")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 64, 64) {
		t.Fatalf("unexpected icon size %v", img.Bounds())
	}
	if _, _, _, alpha := img.At(0, 0).RGBA(); alpha != 0 {
		t.Fatal("the in-window icon must have a transparent background")
	}
	var blue, gold bool
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			r, _, b, a := img.At(x, y).RGBA()
			blue = blue || (a > 0xc000 && b > r+0x2000)
			gold = gold || (a > 0xc000 && r > b+0x6000)
		}
	}
	if !blue || !gold {
		t.Fatal("missing the blue crown or golden beak")
	}
}

func TestSearchTypeIcons(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	seen := make(map[string]string)
	for _, f := range filters {
		a.kind.Set(f.kind)
		icon, _ := a.currentCapsuleMeta()
		if icon == nil || icon != f.icon || (f.kind != "" && kindGlyph(f.kind) != icon) {
			t.Fatalf("mismatched picker, capsule or result icon for %s", f.name)
		}
		checkTypeIcon(t, seen, f.name, icon)
	}
	a.kind.Set("")
	a.loading.Set("准备模型")
	if icon, _ := a.currentCapsuleMeta(); icon != iconBrainCircuit {
		t.Fatal("loading indicator lost the semantic search icon")
	}
}

// Even at small sizes every option in a group needs its own visible silhouette.
func checkTypeIcon(t *testing.T, seen map[string]string, name string, icon *ui.SVG) {
	t.Helper()
	if icon == nil || len(icon.Unsupported()) != 0 {
		t.Fatalf("unsupported %s icon: %v", name, icon.Unsupported())
	}
	pixels := icon.Image(16, 16, nil).Pix
	if bytes.Equal(pixels, make([]byte, len(pixels))) {
		t.Fatalf("empty %s icon", name)
	}
	if other, ok := seen[string(pixels)]; ok {
		t.Fatalf("%s and %s have the same icon", name, other)
	}
	seen[string(pixels)] = name
}

func TestSettingsIcons(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.desktop = true
	nav := make(map[string]string)
	for _, page := range a.settingsPages() {
		checkTypeIcon(t, nav, page.label, page.icon)
	}
	stages := make(map[string]string)
	for _, stage := range indexStages {
		checkTypeIcon(t, stages, stage.label, stage.icon)
	}
	modes := make(map[string]string)
	for _, option := range appearances {
		checkTypeIcon(t, modes, option.label, option.icon)
	}
	roots := make(map[string]string)
	for _, path := range []string{"Documents", "Pictures", "Movies", "Music", "Desktop", "Downloads", "", "Other"} {
		n := newFolderNode(path)
		checkTypeIcon(t, roots, n.label, scopeIcon(n, 0))
		if path != "" && scopeIcon(n, 1) != iconFolder {
			t.Fatalf("nested %s should be a normal folder", path)
		}
	}
}
