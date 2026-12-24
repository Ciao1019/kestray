package search

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"kestray/internal/embedding"
	"kestray/internal/extract"
)

func TestSearchDuringWrite(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("可用的正文"), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	model := new(fakeModel)
	_, err = x.Encode(ctx, model, nil)
	check(t, err)
	tx, err := x.db.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("DELETE FROM files")
	check(t, err)
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	hits, err := x.Search(read, "可用的正文", "")
	check(t, err)
	if len(hits) != 1 {
		t.Fatal("missing committed text")
	}
	hits, err = x.Related(read, model, "概念查询", "", nil)
	check(t, err)
	if len(hits) != 1 {
		t.Fatal("missing committed vector")
	}
	check(t, tx.Commit())
	matches(t, x, "可用的正文", "", 0)
}

func TestUpgradeSearchableIndex(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "index.sqlite"))
	check(t, err)
	db.SetMaxOpenConns(1)
	for _, migration := range []string{schema, diskSchema, progressSchema, semanticSchema, scopeSchema} {
		_, err := db.Exec(migration)
		check(t, err)
	}
	_, err = db.Exec("INSERT INTO folders(path,online) VALUES(?,1)", root)
	check(t, err)
	_, err = db.Exec(`INSERT INTO files(root,path,kind,bytes,modified,problem,model,state,semantic)
		VALUES(?,?,'doc',0,0,'',?,2,1)`, root, filepath.Join(root, "note.md"), embedding.ModelID)
	check(t, err)
	_, err = db.Exec(`INSERT INTO parts(file,source,body,folded) VALUES (1,'text','sample','sample');
		INSERT INTO vectors VALUES (1,zeroblob(3072)); INSERT INTO content_scope VALUES ('',0)`)
	check(t, err)
	check(t, db.Close())
	x, err := Open(dir)
	check(t, err)
	defer x.Close()
	matches(t, x, "sample", "", 1)
	scope, err := x.Scope(t.Context())
	check(t, err)
	totals, err := x.Totals(t.Context())
	check(t, err)
	var n int
	check(t, x.db.QueryRow("SELECT count(*) FROM vectors").Scan(&n))
	if scope.Includes(root) || totals.Encoded != 1 || totals.Refining != 0 || n != 1 {
		t.Fatal("upgrade lost existing data", scope, totals, n)
	}
}

func TestDependencyNamesAndPruning(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	deps := filepath.Join(root, "node_modules")
	sub := filepath.Join(deps, "pkg")
	for _, dir := range []string{sub, filepath.Join(root, ".cache"), filepath.Join(root, "node_modules-old")} {
		check(t, os.MkdirAll(dir, 0700))
	}
	keep := filepath.Join(root, "node_modules-old", "kept.txt")
	check(t, os.WriteFile(keep, []byte("正常文件"), 0600))
	check(t, os.WriteFile(filepath.Join(root, ".cache", "cached.bin"), nil, 0600))
	for i := range scanBatchSize + 8 {
		check(t, os.WriteFile(filepath.Join(sub, fmt.Sprintf("dep-%03d.md", i)), []byte("依赖正文"), 0600))
	}
	// Every cleanup batch spans several directory cascades.
	for i := range 60 {
		pkg := filepath.Join(deps, fmt.Sprintf("lib-%02d", i))
		check(t, os.Mkdir(pkg, 0700))
		for j := range 10 {
			check(t, os.WriteFile(filepath.Join(pkg, fmt.Sprintf("nested-%02d.js", j)), nil, 0600))
		}
	}
	_, err := scan(ctx, x)
	check(t, err)
	if x.DependencyNames() || !x.IgnoreChange(deps) {
		t.Fatal("dependencies should be opt-in")
	}
	matches(t, x, "node_modules", Directory, 2)
	matches(t, x, "dep-000.md", "", 0)
	matches(t, x, "cached.bin", "", 0)
	matches(t, x, "kept.txt", "", 1)

	scope := Scope{"": true}
	check(t, x.SetScopeOptions(ctx, scope, true))
	check(t, x.Close())
	x, err = Open(x.private)
	check(t, err)
	defer x.Close()
	if !x.DependencyNames() || x.IgnoreChange(deps) {
		t.Fatal("lost dependencies preference")
	}
	_, err = scan(ctx, x)
	check(t, err)
	matches(t, x, "dep-000.md", "", 1)
	matches(t, x, "cached.bin", "", 1)
	matches(t, x, "依赖正文", "", 0)
	added := filepath.Join(sub, "added.md")
	check(t, os.WriteFile(added, []byte("依赖正文"), 0600))
	_, err = x.SyncDirectory(ctx, root, sub)
	check(t, err)
	matches(t, x, "added.md", "", 1)

	check(t, x.SetScopeOptions(ctx, scope, false))
	cancelCtx, stop := context.WithCancel(ctx)
	defer stop()
	_, err = x.ScanNames(cancelCtx, func(p Progress) {
		if p.Pruned > 0 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("prune should stop between batches", err)
	}
	if p, err := x.SyncDirectory(ctx, root, sub); err != nil || p.Processed != 0 {
		t.Fatal("nested change reintroduced dependency", p, err)
	}
	_, err = scan(ctx, x)
	check(t, err)
	matches(t, x, "dep-000.md", "", 0)
	matches(t, x, "added.md", "", 0)
	matches(t, x, "cached.bin", "", 0)
	matches(t, x, "kept.txt", "", 1)
	if _, err := os.Stat(added); err != nil {
		t.Fatal("source file removed", err)
	}
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Entries != 4 {
		t.Fatalf("unexpected totals after prune: %+v", totals)
	}
}

func TestSelectedDirectoriesAndTextFirst(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	other := filepath.Join(root, "a-unselected")
	selected := filepath.Join(root, "z-selected", "notes")
	for _, dir := range []string{other, selected} {
		check(t, os.MkdirAll(dir, 0700))
	}
	check(t, os.WriteFile(filepath.Join(other, "outside.txt"), nil, 0600))
	check(t, os.WriteFile(filepath.Join(selected, "a.png"), nil, 0600))
	check(t, os.WriteFile(filepath.Join(selected, "z.md"), []byte("第一批文稿"), 0600))
	check(t, x.SetScope(ctx, Scope{"": false}.With(selected, true)))
	check(t, x.SetOCREnabled(ctx, false))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	var prioritized bool
	check(t, x.db.QueryRow(`SELECT (SELECT id FROM files WHERE path=?) < (SELECT id FROM files WHERE path=?)`,
		filepath.Join(selected, "z.md"), filepath.Join(other, "outside.txt")).Scan(&prioritized))
	if !prioritized {
		t.Fatal("unrelated directory scanned first")
	}
	ctx1, stop := context.WithCancel(ctx)
	defer stop()
	_, err = x.Extract(ctx1, func(Progress) { stop() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	matches(t, x, "第一批文稿", "", 1)
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Read != 1 || totals.Texts != 2 {
		t.Fatal(totals)
	}
	_, err = x.Extract(ctx, nil)
	check(t, err)
}

func sampleCatalog(t *testing.T, x *Index, root string, m Encoder) int {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	path := filepath.Join(root, "a-long.md")
	check(t, os.WriteFile(path, []byte("begin "+strings.Repeat("word ", 3500)+" final"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "short.md"), []byte("简短文档"), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	p, err := x.Encode(ctx, m, func(p Progress) {
		if p.Updated == 2 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) || p.Refined != 0 {
		t.Fatalf("expected pause after samples, got %+v %v", p, err)
	}
	totals, err := x.Totals(t.Context())
	check(t, err)
	if totals.Encoded != 2 || totals.Refining != 1 {
		t.Fatal(totals)
	}
	hits, err := x.Related(t.Context(), m, "概念查询", "", nil)
	check(t, err)
	if len(hits) != 2 {
		t.Fatalf("first pass not searchable: %v", hits)
	}
	var count, sampled, first, last int
	check(t, x.db.QueryRow(`SELECT count(*), count(v.part),sum(v.part IS NOT NULL AND p.body LIKE 'begin%'),
		sum(v.part IS NOT NULL AND p.body LIKE '%final') FROM parts p LEFT JOIN vectors v ON v.part=p.id
		WHERE p.source='text' AND p.file=(SELECT id FROM files WHERE path=?)`, path).Scan(&count, &sampled, &first, &last))
	if count <= previewChunks || sampled != previewChunks || first != 1 || last != 1 {
		t.Fatalf("invalid sample: %d of %d, endpoints %d %d", sampled, count, first, last)
	}
	return count
}

func TestSemanticSampleResume(t *testing.T) {
	for _, batched := range []bool{false, true} {
		t.Run(fmt.Sprint(batched), func(t *testing.T) {
			x, root := tempIndex(t)
			model := &batchFakeModel{}
			var m Encoder = model
			if !batched {
				m = &model.fakeModel
			}
			count := sampleCatalog(t, x, root, m)
			if model.calls != previewChunks+1 {
				t.Fatalf("first pass %d calls", model.calls)
			}
			check(t, x.Close())
			y, err := Open(x.private)
			check(t, err)
			defer y.Close()
			ctx := t.Context()
			check(t, y.SetRoots(ctx, []string{t.TempDir()}))
			_, err = y.Encode(ctx, m, nil)
			check(t, err)
			if model.calls != previewChunks+1 {
				t.Fatal("processed offline work")
			}
			check(t, y.SetRoots(ctx, []string{root}))
			p, err := y.Encode(ctx, m, nil)
			check(t, err)
			if p.Refined != 1 || p.Updated != 0 || model.calls != count+1 {
				t.Fatalf("repeated or lost samples: %+v %d/%d", p, model.calls, count+1)
			}
			totals, err := y.Totals(ctx)
			check(t, err)
			if totals.Encoded != 2 || totals.Refining != 0 {
				t.Fatal(totals)
			}
		})
	}
}

func TestSampleInvalidation(t *testing.T) {
	for _, action := range []string{"replace", "scope", "model"} {
		t.Run(action, func(t *testing.T) {
			x, root := tempIndex(t)
			ctx := t.Context()
			m := new(batchFakeModel)
			sampleCatalog(t, x, root, m)
			switch action {
			case "replace":
				check(t, os.WriteFile(filepath.Join(root, "a-long.md"), []byte("新内容"), 0600))
				_, err := scan(ctx, x)
				check(t, err)
			case "scope":
				check(t, x.SetScope(ctx, Scope{"": false}))
			case "model":
				_, err := x.db.Exec("UPDATE files SET model='obsolete' WHERE model!=''")
				check(t, err)
				check(t, x.prepareModel(ctx))
			}
			totals, err := x.Totals(ctx)
			check(t, err)
			var n int
			check(t, x.db.QueryRow("SELECT count(*) FROM vectors").Scan(&n))
			if totals.Refining != 0 || n != totals.Encoded || (action != "replace" && n != 0) {
				t.Fatalf("stale sample after %s: %+v vectors=%d", action, totals, n)
			}
		})
	}
}

func TestStaleVectorWriteDoesNotAbortBatch(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.WriteFile(filepath.Join(root, "good.md"), []byte("短文档"), 0600))
	_, err := scan(ctx, x)
	check(t, err)
	var id, part int64
	check(t, x.db.QueryRow("SELECT file,id FROM parts WHERE source='text'").Scan(&id, &part))
	check(t, x.saveVectors(ctx, []fileVectors{
		{file: id + 1, items: []encoded{{part: part + 1}}, partial: true},
		{file: id, items: []encoded{{part: part, value: embedding.Vector{1}}}},
	}))
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Encoded != 1 || totals.Refining != 0 {
		t.Fatal(totals)
	}
}

func TestPDFSamplePreservesPageMatches(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.WriteFile(filepath.Join(root, "paper.pdf"), nil, 0600))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	var id int64
	check(t, x.db.QueryRow("SELECT id FROM files WHERE kind='pdf'").Scan(&id))
	var pages []extract.Page
	for i := 1; i <= 7; i++ {
		pages = append(pages, extract.Page{Number: i, Text: fmt.Sprintf("测试页面%d", i), OCR: i%2 == 0})
	}
	check(t, x.storePages(ctx, id, "", pages))
	m := new(batchFakeModel)
	sampled := false
	_, err = x.Encode(ctx, m, func(p Progress) {
		if !sampled && p.Updated == 1 && p.Refined == 0 {
			hits, err := x.Related(ctx, m, "概念查询", "", nil)
			check(t, err)
			if len(hits) != 3 {
				t.Fatalf("expected three pages before backfill, got %v", hits)
			}
			sampled = true
		}
	})
	check(t, err)
	hits, err := x.Related(ctx, m, "概念查询", "", nil)
	check(t, err)
	if !sampled || len(hits) != len(pages) || m.calls != len(pages) {
		t.Fatal("missing PDF page or duplicate work", len(hits), m.calls)
	}
}

func TestSystemContainerAndDotCachePruning(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	mkFile := func(rel, body string) string {
		p := filepath.Join(root, rel)
		check(t, os.MkdirAll(filepath.Dir(p), 0700))
		check(t, os.WriteFile(p, []byte(body), 0600))
		return p
	}
	mkFile("Users/alice/Documents/report.md", "年度工作总结")
	mkFile("Users/alice/Library/Mobile Documents/icloud-note.md", "云端同步笔记")
	mkFile("Users/alice/Library/CloudStorage/Dropbox/shared.md", "共享资料")
	mkFile("Users/alice/project/pkg/helper.go", "package pkg")
	containerFile := mkFile("Users/alice/Library/Containers/com.app/data.txt", "内部容器缓存")
	appDataFile := mkFile("Users/alice/AppData/Local/Temp/cache.txt", "Windows应用缓存")
	bunFile := mkFile("Users/alice/.bun/install/cache/pkg.tgz", "")
	goModFile := mkFile("Users/alice/go/pkg/mod/lib.go", "package mod")

	// Simulate a legacy index that previously indexed container and hidden cache files.
	check(t, x.SetScopeOptions(ctx, Scope{"": true}, true))
	_, err := scan(ctx, x)
	check(t, err)
	// Inject legacy container rows directly as an older version would have done.
	_, err = x.db.Exec(`INSERT INTO files(root,path,kind,bytes,modified,problem,state,semantic) VALUES
		(?,?,'folder',0,0,'',0,0),(?,?,'doc',5,1,'',0,0)`,
		root, filepath.Join(root, "Users/alice/Library/Containers"),
		root, containerFile)
	check(t, err)

	// Switching back to default smart exclusions must prune hidden caches, go/pkg, and containers.
	check(t, x.SetScopeOptions(ctx, Scope{"": true}, false))
	p, err := scan(ctx, x)
	check(t, err)
	if p.Pruned == 0 {
		t.Fatalf("expected legacy cache entries to be pruned, got %+v", p)
	}

	// User documents, iCloud Drive, CloudStorage, and ordinary project/pkg remain searchable.
	matches(t, x, "年度工作总结", "", 1)
	matches(t, x, "云端同步笔记", "", 1)
	matches(t, x, "共享资料", "", 1)
	matches(t, x, "helper.go", "", 1)

	// Containers, AppData, .bun, and ~/go/pkg contents are excluded and pruned.
	for _, hidden := range []string{"data.txt", "cache.txt", "pkg.tgz", "lib.go"} {
		matches(t, x, hidden, "", 0)
	}
	for _, ignored := range []string{filepath.Dir(containerFile), filepath.Dir(appDataFile), filepath.Dir(bunFile), filepath.Dir(goModFile)} {
		if !x.IgnoreChange(ignored) {
			t.Fatalf("watcher should ignore background cache dir %s", ignored)
		}
	}
	if x.IgnoreChange(filepath.Join(root, "Users/alice/Library/Mobile Documents")) {
		t.Fatal("watcher must not ignore iCloud Drive")
	}
}

func TestMidFilenameSurvivesLargeBodyPool(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	// Insert >2,048 body chunks matching "预算方案" before a mid-filename match.
	check(t, os.WriteFile(filepath.Join(root, "00-archive.md"), []byte("无关"), 0600))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	var archiveID int64
	check(t, x.db.QueryRow("SELECT id FROM files LIMIT 1").Scan(&archiveID))
	tx, err := x.db.BeginTx(ctx, nil)
	check(t, err)
	stmt, err := tx.Prepare("INSERT INTO parts(file,source,page,body,folded) VALUES(?, 'text', ?, ?, ?)")
	check(t, err)
	foldedBody := fold("本段讨论年度预算方案的细节")
	for i := 1; i <= 2200; i++ {
		_, err = stmt.Exec(archiveID, i, "本段讨论年度预算方案的细节", foldedBody)
		check(t, err)
	}
	check(t, stmt.Close())
	check(t, tx.Commit())

	target := filepath.Join(root, "2026集团预算方案终版.pdf")
	check(t, os.WriteFile(target, nil, 0600))
	_, err = x.ScanNames(ctx, nil)
	check(t, err)

	hits, err := x.Search(ctx, "预算方案", "")
	check(t, err)
	if len(hits) == 0 || hits[0].Path != target {
		t.Fatalf("expected mid-filename match ranked first, got first=%+v (total %d)", hits[0], len(hits))
	}
}

type concurrentFakeModel struct {
	concurrency int
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	batchCalls  atomic.Int32
	docCalls    atomic.Int32
	mediaCalls  atomic.Int32
	delay       time.Duration
}

func (m *concurrentFakeModel) Concurrency() int { return m.concurrency }

func (m *concurrentFakeModel) track() func() {
	cur := m.inFlight.Add(1)
	for {
		prev := m.maxInFlight.Load()
		if cur <= prev || m.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	return func() { m.inFlight.Add(-1) }
}

func (m *concurrentFakeModel) Document(context.Context, string, string) (embedding.Vector, error) {
	defer m.track()()
	m.docCalls.Add(1)
	return embedding.Vector{1}, nil
}

func (m *concurrentFakeModel) Documents(_ context.Context, docs []embedding.Document) ([]embedding.Vector, error) {
	defer m.track()()
	m.batchCalls.Add(1)
	m.docCalls.Add(int32(len(docs)))
	out := make([]embedding.Vector, len(docs))
	for i := range out {
		out[i] = embedding.Vector{1}
	}
	return out, nil
}

func (m *concurrentFakeModel) Media(context.Context, string, []byte) (embedding.Vector, error) {
	defer m.track()()
	m.mediaCalls.Add(1)
	return embedding.Vector{0, 1}, nil
}

func (m *concurrentFakeModel) Query(context.Context, string) (embedding.Vector, error) {
	return embedding.Vector{1}, nil
}

func TestEncodeDeferPendingAudioPrioritizesNonAudio(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	check(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("季度规划文档"), 0600))
	check(t, os.WriteFile(filepath.Join(root, "b.md"), []byte("产品路线图"), 0600))
	var wav bytes.Buffer
	check(t, audio.NewSound(16000, 1, make([]float32, 16000*2)).WriteWAV(&wav))
	check(t, os.WriteFile(filepath.Join(root, "track.wav"), wav.Bytes(), 0600))
	_, err := scan(ctx, x)
	check(t, err)

	m := &concurrentFakeModel{concurrency: 4}
	p, err := x.EncodeWithOptions(ctx, m, EncodeOptions{DeferPendingAudio: true}, nil)
	check(t, err)
	if p.Updated != 2 || m.mediaCalls.Load() != 0 {
		t.Fatalf("expected only non-audio files encoded while audio pending: progress=%+v mediaCalls=%d", p, m.mediaCalls.Load())
	}

	// Simulate Whisper finishing track.wav with a transcript.
	fn := testSpeech(func(_ context.Context, _ string, visit func(int64, int64, string) error) error {
		return visit(0, 1000, "会议纪要转写文本")
	})
	_, err = x.IndexMedia(ctx, fn, nil)
	check(t, err)

	p, err = x.EncodeWithOptions(ctx, m, EncodeOptions{DeferPendingAudio: true}, nil)
	check(t, err)
	totals, err := x.Totals(ctx)
	check(t, err)
	if p.Updated != 1 || totals.Encoded != 3 {
		t.Fatalf("expected transcribed audio to encode immediately: progress=%+v totals=%+v", p, totals)
	}
}

func TestEncodeSeparatesTextAndMediaQueuesAndRunsConcurrently(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	// Interleave 40 documents and 4 images so naive ordering would split batches constantly.
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	check(t, png.Encode(&pngBuf, img))
	for i := range 40 {
		check(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("item-%02d.md", i)), []byte(fmt.Sprintf("并发文档正文 %d", i)), 0600))
		if i%10 == 0 {
			check(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("item-%02d-pic.png", i)), pngBuf.Bytes(), 0600))
		}
	}
	check(t, x.SetOCREnabled(ctx, false))
	_, err := scan(ctx, x)
	check(t, err)

	m := &concurrentFakeModel{concurrency: 4, delay: 20 * time.Millisecond}
	p, err := x.EncodeWithOptions(ctx, m, EncodeOptions{}, nil)
	check(t, err)
	totals, err := x.Totals(ctx)
	check(t, err)
	if p.Failed != 0 || totals.Encoded != 44 {
		t.Fatalf("expected all 44 files encoded cleanly: progress=%+v totals=%+v", p, totals)
	}
	// 40 single-chunk docs fit in 3 batches of 16/16/8; interleaved PNGs must not shatter them.
	if got := m.batchCalls.Load(); got > 3 {
		t.Fatalf("expected interleaved images not to break text batching: batchCalls=%d (want <= 3)", got)
	}
	if got := m.maxInFlight.Load(); got < 2 {
		t.Fatalf("expected concurrent embedding requests: maxInFlight=%d (want >= 2)", got)
	}
}
