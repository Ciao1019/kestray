package search

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"kestray/internal/extract"
)

func TestScopeRules(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	pics := filepath.Join(root, "pics")
	sub := filepath.Join(docs, "Archive")
	base := Scope(nil).WithFolders([]string{docs, pics})
	s := base.With("", false).With(sub, false)
	if !s.Mixed(docs) || s.Mixed(pics) || s.Includes(sub) || s.Includes(root) || !s.Includes(pics) || !s.Includes(sub+"2") || !base.Includes(sub) {
		t.Fatal(s)
	}
	s = s.With(docs, false).With(sub, true)
	if s.Includes(docs) || !s.Includes(filepath.Join(sub, "child")) || !s.Mixed(docs) || s.Includes(sub+"2") {
		t.Fatal(s)
	}
	s = s.With(docs, false)
	if s.Mixed(docs) || s.Includes(sub) || !s.Includes(pics) {
		t.Fatal(s)
	}
	if !PathInside(docs, docs) || !PathInside(docs, sub) || PathInside(sub, sub+"2") || PathInside("", docs) || PathInside(docs, "") {
		t.Fatal("unexpected PathInside result")
	}
	s = s.With(docs, true).With(sub, false).Without(docs)
	if _, ok := s[scopeKey(docs)]; ok {
		t.Fatal("expected docs removed", s)
	}
	if _, ok := s[scopeKey(sub)]; ok {
		t.Fatal("expected nested sub removed", s)
	}
	if !s.Includes(pics) {
		t.Fatal("expected unrelated pics preserved", s)
	}
}

func TestScopeRemovesOldContentAndPendingWork(t *testing.T) {
	ctx := t.Context()
	x, root := tempIndex(t)
	dir := filepath.Join(root, "Docs")
	check(t, os.Mkdir(dir, 0700))
	check(t, os.WriteFile(filepath.Join(dir, "note.md"), []byte("摘录内容"), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	m := new(fakeModel)
	_, err = x.Encode(ctx, m, nil)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, "pending.pdf"), nil, 0600))
	check(t, os.WriteFile(filepath.Join(dir, "clip.wav"), nil, 0600))
	check(t, os.WriteFile(filepath.Join(root, "pending.txt"), []byte("仍可检索"), 0600))
	_, err = x.ScanNames(ctx, nil)
	check(t, err)
	before, err := x.Totals(ctx)
	check(t, err)
	if before.Encoded != 1 || before.Texts != 3 || before.Eligible != 4 || before.Read != 1 {
		t.Fatal(before)
	}
	scope := Scope{"": true}.With(dir, false)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := x.SetScope(canceled, scope); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	matches(t, x, "摘录内容", "", 1)
	check(t, x.SetRoots(ctx, []string{t.TempDir()}))
	check(t, x.SetScope(ctx, scope))
	check(t, x.SetRoots(ctx, []string{root}))
	after, err := x.Totals(ctx)
	check(t, err)
	if after != (Totals{Entries: 5, Texts: 1, Eligible: 1}) {
		t.Fatal(after)
	}
	var vectors int
	check(t, x.db.QueryRow("SELECT count(*) FROM vectors").Scan(&vectors))
	if vectors != 0 {
		t.Fatal("vectors survived scope change")
	}
	matches(t, x, "摘录内容", "", 0)
	matches(t, x, "note.md", extract.Document, 1)
	p, err := x.Extract(ctx, nil)
	check(t, err)
	if p.Processed != 1 || p.Failed != 0 {
		t.Fatal(p)
	}
	matches(t, x, "仍可检索", "", 1)
	check(t, x.Close())
	y, err := Open(x.private)
	check(t, err)
	defer y.Close()
	got, err := y.Scope(ctx)
	check(t, err)
	if !maps.Equal(got, scope) {
		t.Fatal("scope lost on restart", got)
	}
	_, err = scan(ctx, y)
	check(t, err)
	matches(t, y, "摘录内容", "", 0)
	check(t, y.SetScope(ctx, scope.With(dir, true)))
	check(t, os.Remove(filepath.Join(dir, "pending.pdf")))
	_, err = scan(ctx, y)
	check(t, err)
	matches(t, y, "摘录内容", "", 1)
}

func TestScopeAppliesToLiveChanges(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	dir := filepath.Join(root, "parent")
	child := filepath.Join(dir, "child")
	check(t, os.MkdirAll(child, 0700))
	check(t, x.SetScope(ctx, Scope{"": false}.With(child, true)))
	_, err := scan(ctx, x)
	check(t, err)
	for _, path := range []string{dir, child} {
		check(t, os.WriteFile(filepath.Join(path, "new.md"), []byte("增量更新"), 0600))
		_, err = x.SyncDirectory(ctx, root, path)
		check(t, err)
	}
	_, err = x.Extract(ctx, nil)
	check(t, err)
	matches(t, x, "new.md", "", 2)
	if h := matches(t, x, "增量更新", "", 1)[0]; filepath.Dir(h.Path) != child {
		t.Fatal(h)
	}
}

func TestValidateCustomScopeDir(t *testing.T) {
	x, root := tempIndex(t)
	realDir := filepath.Join(root, "real")
	dotDir := filepath.Join(root, ".notes")
	gitDir := filepath.Join(root, ".git")
	linkDir := filepath.Join(root, "link")
	check(t, os.Mkdir(realDir, 0700))
	check(t, os.Mkdir(dotDir, 0700))
	check(t, os.Mkdir(gitDir, 0700))
	check(t, os.Symlink(realDir, linkDir))

	got, err := x.ValidateCustomScopeDir(linkDir)
	check(t, err)
	if got != realDir {
		t.Fatalf("expected symlink resolved to %q, got %q", realDir, got)
	}
	gotDot, err := x.ValidateCustomScopeDir(dotDir)
	check(t, err)
	if gotDot != dotDir {
		t.Fatalf("expected unsaved dot-folder allowed, got %q", gotDot)
	}
	if _, err := x.ValidateCustomScopeDir(gitDir); err == nil {
		t.Fatal("expected .git directory rejected")
	}
	fsRoot := filepath.VolumeName(root) + string(filepath.Separator)
	if _, err := x.ValidateCustomScopeDir(fsRoot); err == nil {
		t.Fatalf("expected filesystem root %q rejected", fsRoot)
	}
}
