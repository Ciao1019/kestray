package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kestray/internal/embedding"
	"kestray/internal/extract"
)

func TestIndexedNamesSurviveCandidateLimits(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	d := directory{path: root, root: root}
	old := []item{
		{path: filepath.Join(root, "Archive", "only.PDF"), kind: extract.PDF, state: nameOnly, size: 1024},
		{path: filepath.Join(root, "重庆银行.md"), kind: extract.Document, state: ready},
		{path: filepath.Join(root, "z-tail-yz"), kind: extract.Other, state: ready},
	}
	check(t, x.saveNames(ctx, d, old))
	for i := 0; i < 17000; i += 250 {
		batch := make([]item, 250)
		for j := range batch {
			batch[j] = item{path: filepath.Join(root, fmt.Sprintf("common-%06d.dat", i+j)), kind: extract.Other, modified: int64(i + j + 1), state: ready}
		}
		check(t, x.saveNames(ctx, d, batch))
	}
	for _, q := range []string{".pdf", "in:archive", "in:archive >=1kb <=1kb", "pdf:only", "cqyh", "chongqingyh", "yz", "z-tail-yz"} {
		matches(t, x, q, "", 1)
	}
	for _, q := range []string{"in:archive", ".pdf", "cqyh"} {
		hits, err := x.SearchInstant(ctx, q, "")
		check(t, err)
		if len(hits) != 1 {
			t.Fatalf("instant %q missed old file: %v", q, hits)
		}
	}
	matches(t, x, ".pdf <1kb", "", 0)
	matches(t, x, ".pdf >1kb", "", 0)
	matches(t, x, "pdf:common", "", 0)
	check(t, x.saveBatch(ctx, []int64{old[1].id}, nil))
	matches(t, x, "cqyh", "", 0)
}

func TestFilterBoundsAndLocalCalendar(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	check(t, err)
	now := time.Date(2026, 3, 9, 12, 0, 0, 0, loc)
	yesterday := ParseQuery("昨天", "", now)
	if yesterday.BeforeNano-yesterday.AfterNano != int64(23*time.Hour) {
		t.Fatal("expected DST day to have 23 hours", yesterday)
	}
	for _, tc := range []struct {
		q    string
		size int64
		ok   bool
	}{
		{"昨天", 1024, false}, {"本周", 1024, true}, {"本月", 1024, true}, {"今天 昨天", 1024, false},
		{">1kb", 1024, false}, {"<1kb", 1024, false}, {">=1kb <=1kb", 1024, true}, {">1kb >=1kb", 1024, false},
		{">0b", 0, false}, {">=0.5b", 0, false}, {"<0.5b", 0, true},
	} {
		if got := ParseQuery(tc.q, "", now).MatchHit(Hit{Size: tc.size, Modified: now.UnixNano()}); got != tc.ok {
			t.Errorf("predicate %q for %d bytes: %t", tc.q, tc.size, got)
		}
	}
	x, root := tempIndex(t)
	today := ParseQuery("今天", "", time.Now()).AfterNano
	check(t, x.saveNames(t.Context(), directory{path: root, root: root}, []item{
		{path: filepath.Join(root, "first.txt"), kind: extract.Document, state: ready, modified: today - 1},
		{path: filepath.Join(root, "second.txt"), kind: extract.Document, state: ready, modified: today},
	}))
	if got := matches(t, x, "昨天", "", 1)[0].Name(); got != "first.txt" {
		t.Fatal(got)
	}
	if got := matches(t, x, "今天", "", 1)[0].Name(); got != "second.txt" {
		t.Fatal(got)
	}
}

func TestCalculatorPrecedenceAndPrecision(t *testing.T) {
	for expr, want := range map[string]string{
		"1/10000000000": "1e-10", "-2^2": "-4", "(-2)^2": "4", "2^-2": "0.25", "2^3^2": "512",
		"10*3%4": "2", "10%3*4": "4", "50% * 6": "3", "1,234,567.5 + 0.5": "1234568",
	} {
		if h, ok := EvalCalc(expr); !ok || h.Body != want {
			t.Errorf("%q = %q, want %q", expr, h.Body, want)
		}
	}
	for _, expr := range []string{"=1,2+1", "1,2,345*2", "=1,", "2%0", "=1,9999.5"} {
		if _, ok := EvalCalc(expr); ok {
			t.Errorf("accepted %q", expr)
		}
	}
}

func TestCollapsedHintsRetainScopeAndNestedChanges(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	docs := filepath.Join(root, "Documents")
	child := filepath.Join(docs, "Ärchive", "notes")
	blocked := filepath.Join(docs, "node_modules", "lib")
	cache := filepath.Join(docs, ".cache")
	for _, d := range []string{child, blocked, cache} {
		check(t, os.MkdirAll(d, 0700))
	}
	for _, d := range []string{blocked, cache} {
		check(t, os.WriteFile(filepath.Join(d, "blocked.txt"), nil, 0600))
	}
	path := filepath.Join(child, "meeting.md")
	check(t, os.WriteFile(path, []byte("original-body"), 0600))
	check(t, x.SetScopeOptions(ctx, Scope{"": false}.With(docs, true), true))
	_, err := scan(ctx, x)
	check(t, err)
	matches(t, x, "blocked.txt", "", 2)
	check(t, x.SetScopeOptions(ctx, Scope{"": false}.With(docs, true), false))
	for i, dir := range []string{docs, root} {
		text := fmt.Sprintf("changed-meeting-%d-more", i)
		check(t, os.WriteFile(path, []byte(text), 0600))
		check(t, os.Chtimes(path, time.Now(), time.Now().Add(time.Duration(i+1)*time.Second)))
		check(t, os.WriteFile(filepath.Join(docs, "agenda.txt"), nil, 0600))
		_, err = x.SyncDirectory(ctx, root, dir)
		check(t, err)
		_, err = x.Extract(ctx, nil)
		check(t, err)
		matches(t, x, "original-body", "", 0)
		matches(t, x, text, "", 1)
		matches(t, x, "in:ärchive", "", 1)
		matches(t, x, "blocked.txt", "", 0)
		if !x.IgnoreChange(blocked) || !x.IgnoreChange(cache) {
			t.Fatal("excluded change was accepted")
		}
	}
}

func TestOCRResumeAndFailedDocumentRetry(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, x.SetOCREnabled(ctx, false))
	path := filepath.Join(root, "mixed.pdf")
	check(t, os.WriteFile(path, nil, 0600))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	var id int64
	check(t, x.db.QueryRow("SELECT id FROM files WHERE path=?", path).Scan(&id))
	pages := []extract.Page{{Number: 1, Text: "first-page"}, {Number: 2}}
	check(t, x.storePages(ctx, id, "", pages))
	check(t, x.SetOCREnabled(ctx, true))
	matches(t, x, "first-page", "", 1)
	jobs, err := x.nextExtractWave(ctx, 0, 10, false)
	check(t, err)
	if len(jobs) != 1 || jobs[0].id != id {
		t.Fatal(jobs)
	}
	pages[1] = extract.Page{Number: 2, Text: "scanned-page", OCR: true}
	check(t, x.storePages(ctx, id, "", pages))
	matches(t, x, "scanned-page", "", 1)
	var count int
	check(t, x.db.QueryRow("SELECT count(*) FROM parts WHERE file=? AND source!='name'", id).Scan(&count))
	if count != 2 {
		t.Fatal("duplicate parts", count)
	}
	check(t, x.SetOCREnabled(ctx, true))
	bad := filepath.Join(root, "invalid.txt")
	check(t, os.WriteFile(bad, []byte{0xff, 0xfe}, 0600))
	p, err := scan(ctx, x)
	check(t, err)
	if p.Failed != 1 {
		t.Fatal(p)
	}
	p, err = scan(ctx, x)
	check(t, err)
	if p.Updated != 0 || p.Failed != 0 {
		t.Fatal("reprocessed unchanged files", p)
	}
	check(t, os.WriteFile(bad, []byte("fixed-encoding"), 0600))
	_, err = scan(ctx, x)
	check(t, err)
	matches(t, x, "fixed-encoding", "", 1)
}

func TestVectorCacheCommitRollbackAndFilter(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	d := directory{root: root, path: root}
	files := []item{
		{kind: extract.Video, path: filepath.Join(root, "first.mp4"), state: ready, semantic: true},
		{kind: extract.Video, path: filepath.Join(root, "second.mov"), state: ready, semantic: true},
	}
	check(t, x.saveNames(ctx, d, files))
	frames := make([]encoded, 300)
	for i := range frames {
		frames[i] = encoded{source: "frame", start: int64(i * 1000), end: int64(i+1) * 1000, value: embedding.Vector{1}}
	}
	check(t, x.saveVectors(ctx, []fileVectors{{file: files[0].id, media: true, items: frames}}))
	x.WarmVectors(ctx)
	check(t, x.saveVectors(ctx, []fileVectors{{file: files[1].id, media: true, items: frames[:1]}}))
	model := new(fakeModel)
	verify := func(n int) {
		t.Helper()
		hits, err := x.Related(ctx, model, ".mov concept", "", nil)
		check(t, err)
		if len(hits) != n {
			t.Fatalf("filtered semantic hits: %+v", hits)
		}
	}
	verify(1)
	stop := errors.New("cancel transaction")
	err := x.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM files WHERE id=?", files[1].id); err != nil {
			return err
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	verify(1)
	check(t, x.saveNames(ctx, d, files[1:]))
	verify(0)
	x.WarmVectors(ctx)
	if len(x.vectors.parts) != 300 || len(x.vectors.slots) != 300 {
		t.Fatal("stale replacement", len(x.vectors.parts))
	}
}

func TestSidecarChangeAndRemoval(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	song := filepath.Join(root, "song.mp3")
	lyrics := filepath.Join(root, "song.lrc")
	check(t, os.WriteFile(song, []byte("stub"), 0600))
	check(t, os.WriteFile(lyrics, []byte("[00:01.00]original-song"), 0600))
	refresh := func() {
		t.Helper()
		_, err := x.SyncDirectory(ctx, root, root)
		check(t, err)
		_, err = x.IndexMedia(ctx, nil, nil)
		check(t, err)
	}
	refresh()
	matches(t, x, "original-song", extract.Audio, 1)
	check(t, os.WriteFile(lyrics, []byte("[00:02.00]replacement-song"), 0600))
	refresh()
	matches(t, x, "original-song", extract.Audio, 0)
	matches(t, x, "replacement-song", extract.Audio, 1)
	check(t, os.Remove(lyrics))
	refresh()
	matches(t, x, "replacement-song", extract.Audio, 0)
	pending, err := x.PendingSpeech(ctx)
	check(t, err)
	if !pending {
		t.Fatal("missing lyrics should leave speech work pending")
	}
	engine := testSpeech(func(_ context.Context, _ string, emit func(int64, int64, string) error) error {
		return emit(10, 100, "fallback-transcript")
	})
	_, err = x.IndexMedia(ctx, engine, nil)
	check(t, err)
	matches(t, x, "fallback-transcript", extract.Audio, 1)
}

func TestCatalogV8Migration(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "index.sqlite"))
	check(t, err)
	db.SetMaxOpenConns(1)
	defer db.Close()
	for _, migration := range []string{schema, diskSchema, progressSchema, semanticSchema, refinementSchema, mediaSchema, mediaPrioritySchema, querySpeedSchema, videoSubtitleOnlySchema} {
		_, err = db.Exec(migration)
		check(t, err)
	}
	_, err = db.Exec("INSERT INTO folders(path,online) VALUES(?,1)", root)
	check(t, err)
	_, err = db.Exec("INSERT INTO preferences VALUES('ocr',0)")
	check(t, err)
	for _, name := range []string{"课程计划.PDF", "audio.mp3", "audio.zh.lrc", "untouched.mp3"} {
		res, err := db.Exec("INSERT INTO files(root,path,kind,bytes,modified,problem,state) VALUES(?,?,?,1,1,'',2)", root, filepath.Join(root, name), extract.Kind(name))
		check(t, err)
		id, err := res.LastInsertId()
		check(t, err)
		_, err = db.Exec("INSERT INTO parts(file,source,body,folded) VALUES(?,'name',?,?)", id, name, fold(name))
		check(t, err)
	}
	_, err = db.Exec("INSERT INTO parts(file,source,page,body,folded) VALUES(1,'text',1,'happy','happy'),(4,'transcript',0,'speech','speech')")
	check(t, err)
	check(t, db.Close())
	x, err := Open(dir)
	check(t, err)
	defer x.Close()
	matches(t, x, ".pdf kcjh", "", 1)
	matches(t, x, "happy", "", 1)
	matches(t, x, "speech", "", 1)
	var old, untouched string
	check(t, x.db.QueryRow("SELECT (SELECT sidecar FROM files WHERE id=2),(SELECT sidecar FROM files WHERE id=4)").Scan(&old, &untouched))
	if old == "" || untouched != "" {
		t.Fatalf("migrated sidecar markers: %q %q", old, untouched)
	}
	check(t, x.SetOCREnabled(t.Context(), true))
	jobs, err := x.nextExtractWave(t.Context(), 0, 10, false)
	check(t, err)
	if len(jobs) != 1 || jobs[0].id != 1 {
		t.Fatal(jobs)
	}
	matches(t, x, "happy", "", 1)
}

func TestSubtitleSelectionInvalidatesFinishedVideo(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	video := filepath.Join(root, "course.part.mkv")
	check(t, os.WriteFile(video, []byte("stub"), 0600))
	srt := func(name, body string) {
		t.Helper()
		check(t, os.WriteFile(filepath.Join(root, "course.part"+name), []byte("1\n00:00:01,000 --> 00:00:02,000\n"+body+"\n"), 0600))
	}
	srt(".en.srt", "english")
	for _, text := range []string{"english", "chinese", "exact"} {
		switch text {
		case "chinese":
			srt(".zh.srt", text)
		case "exact":
			srt(".srt", text)
		}
		_, err := x.SyncDirectory(ctx, root, root)
		check(t, err)
		row, todo, err := x.nextMedia(ctx, screenTrack, 0, false)
		check(t, err)
		if todo != screenTrack {
			t.Fatal("video was not requeued")
		}
		cues, err := extract.VideoSubtitles(ctx, row.path)
		check(t, err)
		if len(cues) != 1 || cues[0].Text != text {
			t.Fatal(cues)
		}
		check(t, x.saveTrack(ctx, row.id, screenTrack, []timedText{{body: text, source: "subtitle", start: 1000, end: 2000}}))
		var n int
		check(t, x.db.QueryRow("SELECT count(*) FROM parts WHERE source='subtitle'").Scan(&n))
		if n != 1 {
			t.Fatal("stale subtitles", n)
		}
		matches(t, x, text, extract.Video, 1)
	}
}
