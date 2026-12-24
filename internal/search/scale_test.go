package search

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kestray/internal/embedding"
)

// Exercise real SQLite writes and lookups at scale without scanning a
// developer's disk. These timings omit filesystem traversal, OCR and UI.
func TestLargeCatalog(t *testing.T) {
	if os.Getenv("KESTRAY_TEST_SCALE") == "" {
		t.Skip("set KESTRAY_TEST_SCALE for 100,000 synthetic names")
	}
	x, root := tempIndex(t)
	start := time.Now()
	for i := 0; i < 100000; i += 250 {
		items := make([]item, 250)
		for j := range items {
			name := fmt.Sprintf("project-file-%06d.dat", i+j)
			if j == 123 && i%1000 == 0 {
				name = fmt.Sprintf("项目资料-%06d.dat", i+j)
			}
			items[j] = item{path: filepath.Join(root, name), kind: "other", modified: int64(i + j), state: ready}
		}
		check(t, x.saveNames(t.Context(), directory{root: root, path: root}, items))
	}
	t.Logf("100,000 filenames in %v", time.Since(start))
	// Poll the empty queues after the catalog has grown. A plan that
	// scans the drive instead of the partial indexes is expensive here.
	for range 3 {
		start = time.Now()
		p, err := x.Extract(t.Context(), nil)
		check(t, err)
		ocr := time.Since(start)
		start = time.Now()
		v, err := x.Encode(t.Context(), new(fakeModel), nil)
		check(t, err)
		if p.Processed != 0 || v.Processed != 0 {
			t.Fatal("unexpected pending work", p, v)
		}
		t.Logf("empty queues: extraction %v, embeddings %v", ocr, time.Since(start))
	}
	for _, q := range []string{"", "项目", "资料-099123", "file-090003", "project"} {
		n := 100
		if q == "资料-099123" || q == "file-090003" {
			n = 1
		}
		start = time.Now()
		matches(t, x, q, "", n)
		t.Logf("query %q %v", q, time.Since(start))
	}
}

// Use a packaged runtime and synthetic long documents. Measure how quickly
// every document becomes searchable separately from the cost of all vectors.
func TestLongDocumentCoverage(t *testing.T) {
	bundle := os.Getenv("KESTRAY_TEST_BUNDLE")
	if os.Getenv("KESTRAY_TEST_SCALE") == "" || bundle == "" {
		t.Skip("set KESTRAY_TEST_SCALE and KESTRAY_TEST_BUNDLE to measure real embeddings")
	}
	ctx := t.Context()
	x, root := tempIndex(t)
	const files = 12
	for i := range files {
		var body strings.Builder
		for j := range 160 {
			fmt.Fprintf(&body, "Item %d, paragraph %d. The team reviewed the budget and agreed to inspect the new equipment.\n", i, j)
		}
		check(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("note-%02d.md", i)), []byte(body.String()), 0600))
	}
	_, err := scan(ctx, x)
	check(t, err)
	bin, err := embedding.ServerPath(filepath.Join(bundle, "Contents", "Resources"))
	check(t, err)
	server, err := embedding.Start(ctx, bin, filepath.Join(filepath.Dir(bundle), "models"), io.Discard)
	check(t, err)
	defer server.Close()
	start := time.Now()
	covered := false
	p, err := x.Encode(ctx, server, func(p Progress) {
		if !covered && p.Updated == files {
			elapsed := time.Since(start)
			var docs, vectors int
			check(t, x.db.QueryRow("SELECT count(DISTINCT p.file),count(*) FROM vectors v JOIN parts p ON p.id=v.part").Scan(&docs, &vectors))
			if docs != files {
				t.Fatalf("only %d of %d files have vectors", docs, files)
			}
			covered = true
			t.Logf("all %d documents searchable at %v with %d vectors", docs, elapsed, vectors)
		}
	})
	check(t, err)
	if !covered || p.Failed > 0 {
		t.Fatal(p)
	}
	var vectors, parts int
	check(t, x.db.QueryRow("SELECT count(*) FROM vectors").Scan(&vectors))
	check(t, x.db.QueryRow("SELECT count(*) FROM parts WHERE source='text'").Scan(&parts))
	if vectors != parts {
		t.Fatalf("got %d vectors for %d text parts", vectors, parts)
	}
	t.Logf("all %d vectors complete in %v", vectors, time.Since(start))
}

// Measure the foreground path against an existing database, including
// contention with a cancelled substring scan. No migrations, writes, user
// paths, result bodies or document names are needed in the benchmark log.
func TestReadOnlyTyping(t *testing.T) {
	name := os.Getenv("KESTRAY_TEST_READONLY_INDEX")
	if name == "" {
		t.Skip("set KESTRAY_TEST_READONLY_INDEX to a local index.sqlite")
	}
	if !filepath.IsAbs(name) {
		t.Fatal("expected an absolute path")
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(name), RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)"}
	db, err := sql.Open("sqlite", uri.String())
	check(t, err)
	db.SetMaxOpenConns(3)
	db.SetMaxIdleConns(3)
	defer db.Close()
	x := &Index{reader: db}
	var entries int
	check(t, db.QueryRow("SELECT coalesce(sum(entries),0) FROM folders WHERE online=1").Scan(&entries))
	t.Logf("online entries: %d", entries)
	ctx := t.Context()
	var times []time.Duration
	for round := range 3 {
		for _, q := range []string{"项", "项目", "项目会", "项", "文", "文件", "全文", "搜索", "视频", "a", "ab", "pr", "pro", "proj", "proje", "projec", "project", "兀"} {
			start := time.Now()
			_, err := x.SearchInstant(ctx, q, "")
			check(t, err)
			elapsed := time.Since(start)
			times = append(times, elapsed)
			if round == 0 {
				t.Logf("input %q in %v", q, elapsed)
			}
		}
	}
	slices.Sort(times)
	t.Logf("%d first passes, p50 %v p95 %v max %v", len(times), times[len(times)/2], times[(len(times)-1)*95/100], times[len(times)-1])
	slow, stop := context.WithTimeout(ctx, 25*time.Millisecond)
	defer stop()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = x.Search(slow, "兀", "") }()
	select {
	case <-slow.Done():
	case <-done:
	}
	start := time.Now()
	_, err = x.SearchInstant(ctx, "项目", "")
	check(t, err)
	t.Logf("first pass after cancelling a short substring query: %v", time.Since(start))
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled query still running")
	}

	start = time.Now()
	_, err = x.Search(ctx, "兀", "")
	check(t, err)
	t.Logf("full Search for rare 1-char query \"兀\": %v", time.Since(start))

	var until int64
	if err := db.QueryRowContext(ctx, "SELECT coalesce(max(part),0) FROM vectors").Scan(&until); err == nil && until > 0 {
		q := embedding.Vector{0.25, -0.25, 0.5}
		coldStart := time.Now()
		_, err := x.searchCandidates(ctx, &q, "", until, 256)
		check(t, err)
		t.Logf("vectorCache initial load + scan (%d vectors): %v", len(x.vectors.parts), time.Since(coldStart))

		warmStart := time.Now()
		const runs = 20
		for range runs {
			_, err = x.searchCandidates(ctx, &q, "", until, 256)
			check(t, err)
		}
		t.Logf("vectorCache warm scan avg over %d queries (%d vectors): %v", runs, len(x.vectors.parts), time.Since(warmStart)/runs)
	}
}
