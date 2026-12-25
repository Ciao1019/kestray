package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"kestray/internal/search"
)

func TestSidebarAnimation(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.folders = []string{"/Documents"}
	a.totals.Set(search.Totals{Entries: 51418, Texts: 1632, Read: 1162, Eligible: 2133, Encoded: 763})
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 56, Left: 84, Bottom: 34, ControlsLeft: 20})
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	width := func() float32 {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleNavigation, "设置导航")
		if !ok || n.Offscreen {
			t.Fatal("navigation disappeared")
		}
		return n.Bounds.W
	}
	original, _ := tt.AccessByRole(ui.RoleButton, "磁盘")
	click("收起侧栏")
	tt.Advance(65 * time.Millisecond)
	mid := width()
	capture(t, tt, "sidebar-mid")
	if mid <= sidebarRail || mid >= sidebarWidth {
		t.Fatalf("sidebar did not animate: %g", mid)
	}
	click("展开侧栏")
	tt.Advance(350 * time.Millisecond)
	if width() != sidebarWidth {
		t.Fatal("interrupted collapse did not reverse")
	}
	click("收起侧栏")
	tt.Advance(350 * time.Millisecond)
	if width() != sidebarRail || tt.HasText("索引进度") {
		t.Fatal("sidebar did not collapse")
	}
	if disk, ok := tt.AccessByRole(ui.RoleButton, "磁盘"); !ok || disk.Bounds.X != original.Bounds.X || disk.Bounds.Y != original.Bounds.Y || disk.Bounds.W > sidebarRail {
		t.Fatalf("icon moved from %v to %v", original.Bounds, disk.Bounds)
	}
	click("搜索与识别")
	click("深色模式")
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Advance(400 * time.Millisecond)
	capture(t, tt, "sidebar-dark")
	if page, ok := tt.AccessByRole(ui.RoleButton, "搜索与识别"); !ok || !page.Selected || !tt.HasText("音频语音转写") {
		t.Fatal("collapsed navigation lost selection")
	}
	click("后退")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("可搜索条目") || width() != sidebarRail {
		t.Fatal("history failed in icon mode")
	}
	tt.SetReduceMotion(true)
	click("展开侧栏")
	tt.Frame()
	if width() != sidebarWidth {
		t.Fatal("reduced motion must skip the slide")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

func TestNarrowSettingsSidebar(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.folders = []string{"/Documents"}
	a.scope = search.Scope{"": true}
	tt := ui.NewTester(a.settingsView, 540, 440)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.SetTitleBar(ui.TitleBar{Height: 44, Right: 138, Bottom: 44})
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("索引范围")
	click("全不选")
	click("展开侧栏")
	capture(t, tt, "sidebar-overlay")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.HasText("展开侧栏") || !tt.HasText("仅索引文件名和文件夹名") || !a.choosing.Peek() {
		t.Fatalf("closing sidebar lost the draft: %v", tt.Texts())
	}
	click("展开侧栏")
	click("快捷键")
	if !tt.HasText("展开侧栏") || !tt.HasText("呼出搜索框") {
		t.Fatalf("navigation failed: %v", tt.Texts())
	}
}

func TestSettingsAppearance(t *testing.T) {
	index, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	open := func() (*client, *ui.Tester) {
		a := newClient(t.Context(), index, "", t.TempDir(), nil)
		a.started = true // Avoid running the indexer in a settings test.
		tt := ui.NewTester(a.settingsView, 960, 650)
		tt.SetDark(false)
		return a, tt
	}
	a, tt := open()
	defer tt.Close()
	defer a.workers.Wait()
	if choice, ok := tt.AccessByRole(ui.RoleRadio, "跟随系统"); !ok || !choice.Checked {
		t.Fatal("expected system appearance by default")
	}
	if err := tt.Click("浅色模式"); err != nil {
		t.Fatal(err)
	}
	tt.SetDark(true)
	if a.settingsCtx.Theme().Dark {
		t.Fatal("system overrode explicit light appearance")
	}
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatal(err)
	}
	if !a.settingsCtx.Theme().Dark {
		t.Fatal("did not rejoin current system theme")
	}
	tt.SetDark(false)
	if err := tt.Focus("跟随系统"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyLeft)
	settle(a, tt)
	if !a.settingsCtx.Theme().Dark {
		t.Fatal("keyboard selection did not switch appearance")
	}
	b, other := open()
	defer other.Close()
	if dark, ok := other.AccessByRole(ui.RoleRadio, "深色模式"); !ok || !dark.Checked || !b.settingsCtx.Theme().Dark {
		t.Fatal("appearance was not restored")
	}
}
