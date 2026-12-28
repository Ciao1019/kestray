package search

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContentFilterParseAndFormat(t *testing.T) {
	rules, err := ParseExtRules(".JSON, csv；.pdf > 50MB\n.json>10MB, .log ＞ 1kb")
	if err != nil {
		t.Fatal(err)
	}
	want := ".csv, .json, .log>1KB, .pdf>50MB"
	if got := FormatExtRules(rules); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if empty, err := ParseExtRules("  , ； "); err != nil || len(empty) != 0 {
		t.Fatalf("expected empty rules, got %v %v", empty, err)
	}
	for _, bad := range []string{".123", ".json>", ".json>500", ".json>-1mb", ".json>10tb", "foo bar>"} {
		if _, err := ParseExtRules(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}

	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{"", 0},
		{"0", 0},
		{"无", 0},
		{"不限", 0},
		{"none", 0},
		{"512B", 512},
		{"10KB", 10 << 10},
		{"50 MB", 50 << 20},
		{"1.5gb", int64(1.5 * float64(1<<30))},
	} {
		got, err := ParseSizeLimit(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("ParseSizeLimit(%q) = (%d, %v), want %d", tc.raw, got, err, tc.want)
		}
	}
	for _, bad := range []string{"500", "-1MB", "0MB", "10TB", "abc"} {
		if _, err := ParseSizeLimit(bad); err == nil {
			t.Fatalf("expected error for size limit %q", bad)
		}
	}
	if got := FormatSizeLimit(0); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := FormatSizeLimit(50 << 20); got != "50MB" {
		t.Fatalf("got %q", got)
	}
	if got := FormatSizeLimit(2 << 30); got != "2GB" {
		t.Fatalf("got %q", got)
	}
	if got := FormatSizeLimit(1024); got != "1KB" {
		t.Fatalf("got %q", got)
	}
	if got := FormatSizeLimit(1500); got != "1500B" {
		t.Fatalf("got %q", got)
	}
}

func TestContentFilterExcludes(t *testing.T) {
	f := ContentFilter{
		Rules:    []ExtRule{{Ext: ".json"}, {Ext: ".pdf", MaxBytes: 10 << 20}},
		MaxBytes: 50 << 20,
	}
	if !f.Excludes("/a/b.JSON", 10) {
		t.Fatal("expected .json to be excluded")
	}
	if f.Excludes("/a/b.pdf", 10<<20) {
		t.Fatal("expected pdf at threshold to stay included")
	}
	if !f.Excludes("/a/b.pdf", (10<<20)+1) {
		t.Fatal("expected pdf above threshold to be excluded")
	}
	if !f.Excludes("/a/b.md", (50<<20)+1) {
		t.Fatal("expected file above global max to be excluded")
	}
	if f.Excludes("/a/b.md", 1024) {
		t.Fatal("expected small markdown to stay included")
	}
}

func TestContentFilterBuiltInPreSkip(t *testing.T) {
	ctx := t.Context()
	x, root := tempIndex(t)
	bigJSON := filepath.Join(root, "huge.json")
	content := strings.Repeat(`{"key":"value"}`+"\n", (512<<10)/16+64)
	check(t, os.WriteFile(bigJSON, []byte(content), 0600))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Entries != 1 || totals.Texts != 0 {
		t.Fatalf("expected oversized json to skip content queue at scan time, got %+v", totals)
	}
	p, err := x.Extract(ctx, nil)
	check(t, err)
	if p.Processed != 0 {
		t.Fatalf("expected Extract to skip pre-filtered file, got %+v", p)
	}
	matches(t, x, "huge.json", "", 1)
}

func TestContentFilterExtAndRetroactiveDrop(t *testing.T) {
	ctx := t.Context()
	x, root := tempIndex(t)
	jsonPath := filepath.Join(root, "payload.json")
	mdPath := filepath.Join(root, "notes.md")
	check(t, os.WriteFile(jsonPath, []byte(`{"marker":"json独有令牌"}`), 0600))
	check(t, os.WriteFile(mdPath, []byte("markdown独有令牌"), 0600))

	// First index both without filters.
	_, err := scan(ctx, x)
	check(t, err)
	matches(t, x, "json独有令牌", "", 1)
	matches(t, x, "markdown独有令牌", "", 1)

	// Retroactively exclude .json even while Scope has "": true.
	filter := ContentFilter{Rules: []ExtRule{{Ext: ".json"}}}
	check(t, x.SetScopeConfig(ctx, Scope{"": true}, false, filter))
	after, err := x.Totals(ctx)
	check(t, err)
	if after.Entries != 2 || after.Texts != 1 || after.Read != 1 {
		t.Fatalf("unexpected totals after retroactive filter: %+v", after)
	}
	matches(t, x, "json独有令牌", "", 0)
	matches(t, x, "payload.json", "", 1)
	matches(t, x, "markdown独有令牌", "", 1)

	// Removing filter and rescanning promotes .json back to full-text searchable.
	check(t, x.SetScopeConfig(ctx, Scope{"": true}, false, ContentFilter{}))
	_, err = scan(ctx, x)
	check(t, err)
	matches(t, x, "json独有令牌", "", 1)
}

func TestContentFilterPerExtAndGlobalSizeAndPersistence(t *testing.T) {
	ctx := t.Context()
	x, root := tempIndex(t)
	check(t, os.WriteFile(filepath.Join(root, "small.json"), []byte(`{"v":"小JSON内容"}`), 0600))
	check(t, os.WriteFile(filepath.Join(root, "large.json"), []byte(`{"v":"大JSON内容"}`+strings.Repeat(" ", 1200)), 0600))
	check(t, os.WriteFile(filepath.Join(root, "mid.md"), []byte("中MD内容"+strings.Repeat(" ", 1500)), 0600))
	check(t, os.WriteFile(filepath.Join(root, "huge.md"), []byte("超大MD内容"+strings.Repeat(" ", 2500)), 0600))
	check(t, os.WriteFile(filepath.Join(root, "tiny.md"), []byte("小MD内容"), 0600))

	filter := ContentFilter{
		Rules:    []ExtRule{{Ext: ".json", MaxBytes: 1024}},
		MaxBytes: 2048,
	}
	check(t, x.SetContentFilter(ctx, filter))
	_, err := scan(ctx, x)
	check(t, err)
	matches(t, x, "小JSON内容", "", 1)
	matches(t, x, "大JSON内容", "", 0)
	matches(t, x, "large.json", "", 1)
	matches(t, x, "中MD内容", "", 1)
	matches(t, x, "超大MD内容", "", 0)
	matches(t, x, "huge.md", "", 1)
	matches(t, x, "小MD内容", "", 1)

	// Persistence across reopen.
	check(t, x.Close())
	y, err := Open(x.private)
	check(t, err)
	defer y.Close()
	if !y.ContentFilter().Equal(filter) {
		t.Fatalf("filter lost on restart: got %+v want %+v", y.ContentFilter(), filter)
	}
}
