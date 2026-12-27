package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMaintenancePageUpdateSection(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.settingsTab.Set("maintenance")
	checked := 0
	a.runUpdateCheck = func() { checked++ }

	tt := ui.NewTester(a.settingsView, 900, 720)
	t.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText("软件更新") || !tt.HasText("检查更新") {
		t.Fatalf("missing update section controls, got %v", tt.Texts())
	}
	if !tt.HasText("自动检查更新") || !tt.HasText("自动下载并安装更新") {
		t.Fatalf("missing auto-update toggles, got %v", tt.Texts())
	}

	if err := tt.Click("检查更新"); err != nil {
		t.Fatalf("click check updates: %v", err)
	}
	if checked != 1 {
		t.Fatalf("expected 1 check call, got %d", checked)
	}

	a.availableUpdate.Set("0.0.3")
	tt.Frame()
	if !tt.HasText("立即更新") || !tt.HasText("发现新版本 v0.0.3") {
		t.Fatalf("expected available update prompt, got %v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestCheckUpdateLauncherCommand(t *testing.T) {
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.enableCommands = true
	hits, _ := a.launcherHits("检查更新", "")
	found := false
	for _, h := range hits {
		if h.Title == "检查软件更新" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 检查软件更新 command in launcher hits, got %+v", hits)
	}
}
