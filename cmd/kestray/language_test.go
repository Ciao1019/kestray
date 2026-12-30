package main

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
	"kestray/internal/search"
)

func onlyEnglish(t *testing.T, tt *ui.Tester, where string) {
	t.Helper()
	for _, text := range tt.Texts() {
		// The choice of Chinese is named in Chinese.
		if text != "\u7b80\u4f53\u4e2d\u6587" && strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			t.Errorf("%s is not in English: %q", where, text)
		}
	}
}

func TestEnglishInterface(t *testing.T) {
	i18n.SetLanguage(i18n.English)
	defer i18n.SetLanguage(i18n.Chinese)
	a := newClient(context.Background(), nil, "", t.TempDir(), nil)
	a.desktop = true
	a.scope = search.Scope{"": true}
	a.folders = []string{"/Users/Local/Documents", "/Users/Local/Desktop"}
	a.drives.Set([]search.Drive{{Path: "/", Files: 48210}, {Path: "/Volumes/Archive", Files: 3208}})
	a.totals.Set(search.Totals{Entries: 51418, Texts: 1632, Read: 1162, Eligible: 2133, Encoded: 763, Audio: 40, Videos: 12, PendingSpeech: 9, PendingScreen: 5, SkippedSpeech: 2})
	tt := ui.NewTester(a.settingsView, 960, 650)
	defer tt.Close()
	tt.SetReduceMotion(true)
	for _, width := range []float32{960, 600} {
		tt.Resize(width, 900)
		for _, page := range a.settingsPages() {
			a.selectSection(page.id)
			tt.Advance(300 * time.Millisecond)
			onlyEnglish(t, tt, page.id)
			name := "english-" + page.id
			if width == 600 {
				name += "-narrow"
			}
			capture(t, tt, name)
		}
	}
	a.selectSection("scope")
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("Filters"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	onlyEnglish(t, tt, "filters")
	capture(t, tt, "english-filters-narrow")
	tt.Resize(960, 650)
	tt.Advance(300 * time.Millisecond)
	capture(t, tt, "english-filters")
}

func TestEnglishOnboardingAndPopup(t *testing.T) {
	i18n.SetLanguage(i18n.English)
	defer i18n.SetLanguage(i18n.Chinese)
	a := newClient(context.Background(), nil, "", t.TempDir(), nil)
	a.folders = []string{"/Users/Local/Documents", "/Users/Local/Desktop"}
	a.choosing.Set(true)
	tt := ui.NewTester(a.settingsView, 960, 650)
	tt.SetReduceMotion(true)
	tt.Advance(300 * time.Millisecond)
	onlyEnglish(t, tt, "onboarding")
	capture(t, tt, "english-onboarding")
	tt.Close()

	b := newClient(context.Background(), nil, "", t.TempDir(), nil)
	b.enableCommands = true
	pt := ui.NewTester(b.popupView, popupWidth, 560)
	defer pt.Close()
	pt.SetReduceMotion(true)
	b.togglePicker()
	pt.Advance(300 * time.Millisecond)
	onlyEnglish(t, pt, "picker")
	capture(t, pt, "english-picker")
	b.togglePicker()
	top, _ := b.launcherHits("lock", "")
	if len(top) == 0 || top[0].Title != "Lock Screen" && top[0].Title != "Turn Off Display" {
		t.Errorf("no English command: %+v", top)
	}
	b.query.Set("report")
	b.browsingRecent.Set(true)
	b.setHits([]search.Hit{
		{ID: 1, Path: "/Users/Local/Documents/report.pdf", Kind: "pdf", Source: "text", Body: "Annual report", Page: 3},
		{ID: 2, Path: "/Users/Local/Documents/plan.mp4", Kind: "video", Source: "transcript", Body: "The report is due", Start: 1000, End: 4000},
	})
	pt.Advance(300 * time.Millisecond)
	onlyEnglish(t, pt, "results")
	capture(t, pt, "english-results")
}

// The language picked shows at once and is kept in the index.
func TestPickLanguage(t *testing.T) {
	defer i18n.SetLanguage(i18n.Chinese)
	index, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	a := newClient(context.Background(), index, "", t.TempDir(), nil)
	a.started = true
	a.scope = search.Scope{"": true}
	tt := ui.NewTester(a.settingsView, 960, 900)
	defer tt.Close()
	tt.SetReduceMotion(true)
	a.selectSection("launcher")
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("English"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("Shortcuts and startup") {
		t.Fatalf("the page did not change language: %q", tt.Texts())
	}
	onlyEnglish(t, tt, "after the choice")
	a.workers.Wait()
	if tag, err := index.Language(t.Context()); err != nil || tag != i18n.English {
		t.Fatalf("saved %q, %v", tag, err)
	}
	i18n.SetLanguage(i18n.Chinese)
	a.loadLanguage()
	if i18n.Language() != i18n.English {
		t.Fatal("the saved language is not shown")
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("\u7b80\u4f53\u4e2d\u6587"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("快捷键与启动") {
		t.Fatalf("the page did not change back: %q", tt.Texts())
	}
	a.workers.Wait()
}
