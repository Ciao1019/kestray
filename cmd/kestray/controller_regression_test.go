package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"kestray/internal/search"
)

// These tests exercise only the controller. No native window, tray, app
// launcher, dialog, disk discovery or system action is invoked.
func TestRegressionFirstRunRefresh(t *testing.T) {
	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	a := newClient(t.Context(), idx, "", "", func() ([]string, error) {
		t.Error("discovery started without a saved scope")
		return nil, errors.New("unexpected discovery")
	})
	a.folders = []string{}
	a.start()
	a.refresh()
	a.workers.Wait()
	if !a.choosing.Peek() || a.catalog != nil || a.scope != nil {
		t.Fatal("first-run scan was not blocked")
	}
	a.folders = nil
	a.desktop = true
	if !a.needsScope() {
		t.Fatal("desktop requires consent even without known folders")
	}
}

func TestRegressionPopupCancellationAndPreview(t *testing.T) {
	a := newClient(t.Context(), nil, "", "", nil)
	a.popupVisible.Set(true)
	a.query.Set("retained")
	a.searching.Set(true)
	a.searchAgain = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.cancelSearch = cancel
	cancelled := false
	a.cancelTimer = func() { cancelled = true }
	a.setHits([]search.Hit{{ID: 1, Path: t.TempDir(), Kind: search.Directory}})
	called := false
	a.openFile = func(string) error { t.Fatal("preview attempted to open a file"); return nil }
	a.previewFile = func(string) error { called = true; return errors.ErrUnsupported }
	a.previewSelectedFromPopup()
	if !called || !a.keepPopupOpenUntil.IsZero() {
		t.Fatal("preview failure was not handled")
	}
	a.hidePopup()
	a.updateResults(true)
	if a.popupExpandedPeek() || !cancelled || ctx.Err() == nil || a.searching.Peek() || a.searchAgain || len(a.hits.Peek()) != 0 || a.query.Peek() != "retained" {
		t.Fatal("hidden popup retained search work or lost the query")
	}
}

func TestRegressionCommandDefaultsAndResultBudget(t *testing.T) {
	options := trashConfirmation()
	if options.DefaultButton != options.CancelButton || slices.Contains(options.DestructiveButtons, options.DefaultButton) || options.Buttons[options.DefaultButton] != "取消" {
		t.Fatal("trash confirmation must default to cancel")
	}
	a := newClient(t.Context(), nil, "", "", nil)
	if runtime.GOOS == "darwin" {
		found := false
		for _, cmd := range a.builtinCommands() {
			if cmd.id == "lock_screen" || slices.Contains(cmd.aliases, "锁屏") {
				t.Fatal("sleep advertised as lock")
			}
			if cmd.id == "display_sleep" {
				found = true
			}
		}
		if !found {
			t.Fatal("missing display sleep command")
		}
	} else if a.previewFile != nil {
		t.Fatal("native preview unavailable on this platform")
	}
	var files, semantic []search.Hit
	for i := range 100 {
		files = append(files, search.Hit{ID: int64(i + 1), Path: fmt.Sprintf("f-%d", i)})
	}
	for i := range 15 {
		semantic = append(semantic, search.Hit{ID: int64(i + 101), Path: fmt.Sprintf("s-%d", i), Semantic: true})
	}
	out := mergeWithLauncherHits(nil, map[string]bool{filepath.Join("unused", "App"): true}, search.MergeRelated(files, semantic))
	if len(out) != 112 || !out[111].Semantic {
		t.Fatalf("semantic budget lost, got %d hits", len(out))
	}
}
