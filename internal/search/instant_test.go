package search

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kestray/internal/embedding"
)

func TestInstantSearchAsYouType(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.WriteFile(filepath.Join(root, "编程.md"), []byte("讨论 项 目 进度 abc\"def 100%_ 输出"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "项目"), nil, 0600))
	check(t, os.WriteFile(filepath.Join(root, "项目进度.txt"), nil, 0600))
	_, err := scan(ctx, x)
	check(t, err)
	for _, c := range []struct {
		query, kind string
		want        int
	}{
		{"", "", 3}, {"项", "", 3}, {"项 目", "", 3}, {"项目", "doc", 2},
		{"项目进度", "", 2}, {"项目进度.txt", "", 1}, {"项目", "video", 0},
		{"a", "", 1}, {"Ab", "", 1}, {"AbC\"dEf", "", 1}, {"\"", "", 1}, {"%_", "", 1},
	} {
		hits, err := x.SearchInstant(ctx, c.query, c.kind)
		check(t, err)
		if len(hits) != c.want || (c.query == "项 目" && hits[0].Name() != "项目") {
			t.Fatalf("instant %q (%s) = %v", c.query, c.kind, hits)
		}
		for _, h := range hits {
			if fold(c.query) != "" && !strings.Contains(fold(h.Body), fold(c.query)) {
				t.Fatalf("%q returned a false positive: %v", c.query, h)
			}
		}
	}
	check(t, x.SetRoots(ctx, []string{t.TempDir()}))
	for _, q := range []string{"", "项", "项目"} {
		hits, err := x.SearchInstant(ctx, q, "")
		check(t, err)
		if len(hits) != 0 {
			t.Fatalf("offline hit: %v", hits)
		}
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := x.SearchInstant(done, "项", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled input: %v", err)
	}
}

func TestShortQueriesBeyondRecentWindow(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	var batch []item
	for i := range 200 {
		name := fmt.Sprintf("file-%03d.dat", i)
		if i == 0 {
			name = "文档库-abcxyz"
		}
		batch = append(batch, item{path: filepath.Join(root, name), kind: "other", modified: int64(i), state: ready})
	}
	check(t, x.saveNames(ctx, directory{root: root, path: root}, batch))
	for _, q := range []string{"档", "ab", "bc"} {
		hits, err := x.SearchInstant(ctx, q, "")
		check(t, err)
		if len(hits) != 1 || hits[0].Name() != "文档库-abcxyz" {
			t.Fatalf("no vocabulary match for %q: %v", q, hits)
		}
	}
	// A two-letter suffix by itself has no following character with
	// which to form a trigram. The follow-up search must recover it.
	if !NeedsFullSearch("yz") || NeedsFullSearch(" ") {
		t.Fatal("unexpected follow-up pass")
	}
	matches(t, x, "yz", "", 1)
}

func TestMergeTimedResults(t *testing.T) {
	name := Hit{ID: 1, Path: "movie.mp4", Source: "name"}
	voice := Hit{ID: 2, Path: name.Path, Source: "transcript", End: 9500}
	frame := Hit{ID: 3, Path: name.Path, Source: "frame", End: 5000, Semantic: true}
	next := Hit{ID: 4, Path: name.Path, Source: "frame", Start: 5000, End: 10000, Semantic: true}
	exact := []Hit{name, voice, {ID: 42}}
	out := MergeRelated(exact[:2], []Hit{frame, next, next})
	if len(out) != 3 || out[0] != name || out[1] != voice || out[2] != next || exact[2].ID != 42 {
		t.Fatalf("unexpected merge: %v (exact %v)", out, exact)
	}
	if voice.Location() != "语音文字 · 00:00 – 00:09" || next.Location() != "视频画面 · 00:05 – 00:10" {
		t.Fatal(voice.Location(), next.Location())
	}
}

type countingEncoder struct {
	fakeModel
	queries int
}

func (e *countingEncoder) Query(ctx context.Context, q string) (embedding.Vector, error) {
	e.queries++
	return e.fakeModel.Query(ctx, q)
}

func TestRelatedReadsNewPagesWithCachedQuery(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	files := []item{{path: filepath.Join(root, "clip.wav"), kind: "audio", state: ready, semantic: true}}
	check(t, x.saveNames(ctx, directory{root: root, path: root}, files))
	clips := make([]encoded, 257)
	for i := range clips {
		clips[i] = encoded{source: "clip", start: int64(i) * 1000, end: int64(i+1) * 1000, value: embedding.Vector{0, 1}}
	}
	clips[256].value = embedding.Vector{1}
	check(t, x.saveVectors(ctx, []fileVectors{{file: files[0].id, items: clips}}))
	model := new(countingEncoder)
	for _, kind := range []string{"", "audio"} {
		hits, err := x.Related(ctx, model, "声音", kind, nil)
		check(t, err)
		if len(hits) != 1 || hits[0].Start != 256000 || model.queries != 1 {
			t.Fatal(hits, model.queries)
		}
	}
	check(t, x.SetRoots(ctx, []string{t.TempDir()}))
	hits, err := x.Related(ctx, model, "声音", "", nil)
	check(t, err)
	if len(hits) != 0 || model.queries != 1 {
		t.Fatalf("cached query reused stale hits: %v (%d calls)", hits, model.queries)
	}
}
