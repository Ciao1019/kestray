package search

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPinyinAndAcronymMatching(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		wantMatch bool
		wantSpan  string
	}{
		{"微信", "wx", true, "微信"},
		{"微信", "weixin", true, "微信"},
		{"微信", "weix", true, "微信"},
		{"系统设置", "xtsz", true, "系统设置"},
		{"系统设置", "xitong", true, "系统"},
		{"网易云音乐", "wyyyy", true, "网易云音乐"},
		{"网易云音乐", "yinyue", true, "音乐"},
		{"重庆银行", "cqyh", true, "重庆银行"},
		{"Visual Studio Code", "vsc", true, ""},
		{"年度采购合同2026.pdf", "cght", true, "采购合同"},
		{"微信", "zfb", false, ""},
	}
	for _, tc := range cases {
		rank, spans := MatchName(tc.name, tc.query)
		if tc.wantMatch && rank < 0 {
			t.Errorf("MatchName(%q, %q) did not match, expected match", tc.name, tc.query)
			continue
		}
		if !tc.wantMatch && rank >= 0 {
			t.Errorf("MatchName(%q, %q) matched with rank %d, expected no match", tc.name, tc.query, rank)
			continue
		}
		if tc.wantSpan != "" {
			if len(spans) == 0 {
				t.Errorf("MatchName(%q, %q) returned empty spans", tc.name, tc.query)
				continue
			}
			got := tc.name[spans[0].Start:spans[0].End]
			if got != tc.wantSpan {
				t.Errorf("MatchName(%q, %q) span = %q, want %q", tc.name, tc.query, got, tc.wantSpan)
			}
		}
	}

	// Verify Matches() highlights Chinese text when queried via Pinyin initials.
	sp := Matches("年度采购合同.pdf", ".pdf cght")
	if len(sp) != 1 || "年度采购合同.pdf"[sp[0].Start:sp[0].End] != "采购合同" {
		t.Fatalf("Matches pinyin highlight failed: %+v", sp)
	}
}

func TestInlineFilterParsingAndSearch(t *testing.T) {
	now := time.Now()
	pq := ParseQuery(".pdf today >1mb in:contracts 采购", "", now)
	if pq.Text != "采购" || len(pq.Exts) != 1 || pq.Exts[0] != ".pdf" || pq.MinBytes != 1024*1024 || pq.PathMatch != "contracts" || pq.AfterNano == 0 {
		t.Fatalf("unexpected ParsedQuery: %+v", pq)
	}

	// Dotfile names must not be hijacked as bare extensions.
	dot := ParseQuery(".hidden", "", now)
	if dot.Text != ".hidden" || len(dot.Exts) != 0 {
		t.Fatalf("dotfile hijacked as extension: %+v", dot)
	}

	// End-to-end SQLite search with inline filters and Pinyin filenames.
	root := t.TempDir()
	contracts := filepath.Join(root, "Contracts")
	if err := os.MkdirAll(contracts, 0755); err != nil {
		t.Fatal(err)
	}
	recentDoc := filepath.Join(contracts, "年度采购合同.md")
	oldDoc := filepath.Join(contracts, "旧备忘录.txt")
	if err := os.WriteFile(recentDoc, []byte("甲乙双方签署年度采购协议"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldDoc, []byte("历史记录"), 0600); err != nil {
		t.Fatal(err)
	}
	oldTime := now.AddDate(0, -2, 0)
	if err := os.Chtimes(oldDoc, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	idx, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetRoots(t.Context(), []string{root}); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.ScanNames(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Extract(t.Context(), nil); err != nil {
		t.Fatal(err)
	}

	// 1. Pinyin initials match on indexed Chinese filename ("cght" -> "年度采购合同.md").
	hits, err := idx.Search(t.Context(), "cght", "")
	if err != nil || len(hits) != 1 || filepath.Base(hits[0].Path) != "年度采购合同.md" {
		t.Fatalf("pinyin filename search failed: hits=%+v err=%v", hits, err)
	}

	// 2. Date filter "today" excludes 2-month-old file.
	hits, err = idx.Search(t.Context(), "today", "")
	if err != nil || len(hits) != 1 || filepath.Base(hits[0].Path) != "年度采购合同.md" {
		t.Fatalf("today filter failed: hits=%+v err=%v", hits, err)
	}

	// 3. Extension filter ".txt" finds only .txt file.
	hits, err = idx.Search(t.Context(), ".txt", "")
	if err != nil || len(hits) != 1 || filepath.Base(hits[0].Path) != "旧备忘录.txt" {
		t.Fatalf(".txt filter failed: hits=%+v err=%v", hits, err)
	}
}

func TestFrecencyPersistenceAndReranking(t *testing.T) {
	root := t.TempDir()
	dbDir := t.TempDir()
	f1 := filepath.Join(root, "项目方案A.md")
	f2 := filepath.Join(root, "项目方案B.md")
	if err := os.WriteFile(f1, []byte("内容A"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("内容B"), 0600); err != nil {
		t.Fatal(err)
	}
	// Make f1 newer on disk so f1 normally ranks first before usage tracking.
	older := time.Now().Add(-time.Hour)
	if err := os.Chtimes(f2, older, older); err != nil {
		t.Fatal(err)
	}

	idx, err := Open(dbDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := idx.SetRoots(t.Context(), []string{root}); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.ScanNames(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	hits, err := idx.Search(t.Context(), "项目方案", "")
	if err != nil || len(hits) != 2 || hits[0].Path != f1 {
		t.Fatalf("initial order unexpected: %+v", hits)
	}

	// Open f2 three times and verify it bubbles above f1 and survives restart.
	for range 3 {
		if err := idx.RecordUse(t.Context(), f2); err != nil {
			t.Fatal(err)
		}
	}
	idx.Close()

	idx2, err := Open(dbDir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx2.Close()
	if err := idx2.SetRoots(t.Context(), []string{root}); err != nil {
		t.Fatal(err)
	}
	hits, err = idx2.Search(t.Context(), "项目方案", "")
	if err != nil || len(hits) != 2 || hits[0].Path != f2 {
		t.Fatalf("frecency did not promote frequently opened file after reopen: %+v", hits)
	}
}

func TestInlineCalculator(t *testing.T) {
	cases := []struct {
		expr      string
		wantValid bool
		wantBody  string
		wantTitle string
	}{
		{"128*45", true, "5760", "= 5,760"},
		{"(350 + 120) * 0.8", true, "376", "= 376"},
		{"0.1 + 0.2", true, "0.3", "= 0.3"},
		{"= 2^10", true, "1024", "= 1,024"},
		{"sqrt(144) + 8", true, "20", "= 20"},
		{"15% * 200", true, "30", "= 30"},
		{"1,250 + 3,750", true, "5000", "= 5,000"},
		{"2026", false, "", ""},
		{"2026-12-19", false, "", ""},
		{"项目合同", false, "", ""},
		{">10mb", false, "", ""},
	}
	for _, tc := range cases {
		hit, ok := EvalCalc(tc.expr)
		if ok != tc.wantValid {
			t.Errorf("EvalCalc(%q) ok=%v, want %v (hit=%+v)", tc.expr, ok, tc.wantValid, hit)
			continue
		}
		if ok && (hit.Body != tc.wantBody || hit.Title != tc.wantTitle) {
			t.Errorf("EvalCalc(%q) = (%q, %q), want (%q, %q)", tc.expr, hit.Body, hit.Title, tc.wantBody, tc.wantTitle)
		}
	}
}
