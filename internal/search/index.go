// Package search maintains a private, incremental index of local disks.
package search

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"kestray/internal/extract"
)

type Index struct {
	db              *sql.DB
	reader          *sql.DB
	queries         queryCache
	imageQueries    imageQueryCache
	vectors         vectorCache
	usage           usageCache
	private         string
	privateDirs     []string
	dependencyNames atomic.Bool // also read by the native watcher
	activeScope     atomic.Pointer[Scope]
	activeRoots     atomic.Pointer[[]string]
	contentFilter   atomic.Pointer[ContentFilter]
	updateSchedule  atomic.Pointer[UpdateSchedule]
}

type Drive struct {
	Path  string
	Files int
}

type Progress struct {
	Processed, Updated, Failed, Denied int
	Pruned, Refined                    int
	Media                              int
	LastError                          string
}

func (p *Progress) fail(err error) {
	p.Failed++
	if errors.Is(err, os.ErrPermission) {
		p.Denied++
	}
	p.LastError = err.Error()
}

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA cache_size=-32000;
PRAGMA temp_store=MEMORY;
PRAGMA busy_timeout=5000;
PRAGMA foreign_keys=ON;
PRAGMA recursive_triggers=ON;
CREATE TEMP TABLE IF NOT EXISTS retry_vectors(file INTEGER PRIMARY KEY);
CREATE TEMP TABLE IF NOT EXISTS retry_media(file INTEGER PRIMARY KEY, failed INTEGER NOT NULL);
PRAGMA secure_delete=ON;
CREATE TABLE IF NOT EXISTS folders(path TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS files(
 id INTEGER PRIMARY KEY AUTOINCREMENT, root TEXT NOT NULL REFERENCES folders(path) ON DELETE CASCADE,
 path TEXT NOT NULL UNIQUE, kind TEXT NOT NULL, bytes INTEGER NOT NULL, modified INTEGER NOT NULL,
 problem TEXT NOT NULL, model TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS by_root ON files(root);
CREATE TABLE IF NOT EXISTS parts(
 id INTEGER PRIMARY KEY AUTOINCREMENT, file INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
 source TEXT NOT NULL, page INTEGER NOT NULL DEFAULT 0, start INTEGER NOT NULL DEFAULT 0,
 end INTEGER NOT NULL DEFAULT 0, body TEXT NOT NULL, folded TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS by_file ON parts(file);
CREATE INDEX IF NOT EXISTS exact_name ON parts(folded) WHERE source='name';
CREATE VIRTUAL TABLE IF NOT EXISTS words USING fts5(folded,content='parts',content_rowid='id',tokenize='trigram');
CREATE VIRTUAL TABLE IF NOT EXISTS word_terms USING fts5vocab(words, 'row');
CREATE TRIGGER IF NOT EXISTS part_added AFTER INSERT ON parts BEGIN
 INSERT INTO words(rowid, folded) VALUES(new.id, new.folded);
END;
CREATE TRIGGER IF NOT EXISTS part_deleted AFTER DELETE ON parts BEGIN
 INSERT INTO words(words,rowid,folded) VALUES('delete',old.id,old.folded);
END;
CREATE TABLE IF NOT EXISTS vectors(
 part INTEGER PRIMARY KEY REFERENCES parts(id) ON DELETE CASCADE, value BLOB NOT NULL CHECK(length(value)=3072)
);
`

// Version zero was the folder-picker index. Keep its extracted text until
// the corresponding disk scan adopts or replaces each entry.
const diskSchema = `BEGIN;
ALTER TABLE folders ADD COLUMN online INTEGER NOT NULL DEFAULT 0;
ALTER TABLE files ADD COLUMN parent INTEGER REFERENCES files(id) ON DELETE CASCADE;
ALTER TABLE files ADD COLUMN state INTEGER NOT NULL DEFAULT 2;
CREATE INDEX by_parent ON files(parent,root);
CREATE INDEX pending_content ON files(id) WHERE state=1;
CREATE INDEX encodable ON files(id) WHERE state=2 AND kind NOT IN ('other','folder') AND model='';
CREATE INDEX previous_model ON files(model) WHERE model!='';
CREATE INDEX recent_content ON files(modified DESC,path) WHERE state!=0;
DROP INDEX IF EXISTS recent;
PRAGMA user_version=1;
COMMIT;`

// Additional private directories are excluded even when the user explicitly
// selects their parent as an indexing scope.
func Open(dir string, privateDirs ...string) (*Index, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	excluded := []string{dir}
	for _, path := range privateDirs {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		// The private directory may be created after the index is opened.
		parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
		if err != nil {
			return nil, err
		}
		excluded = append(excluded, filepath.Join(parent, filepath.Base(abs)))
	}
	path := filepath.Join(dir, "index.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// All indexing uses one connection for the temporary retry set and
	// foreign key enforcement. Release it during extraction and inference.
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil && version == 0 {
		_, err = db.Exec(diskSchema)
		version = 1
	}
	if err == nil && version == 1 {
		_, err = db.Exec(progressSchema)
		version = 2
	}
	if err == nil && version == 2 {
		_, err = db.Exec(semanticSchema)
		version = 3
	}
	if err == nil && version == 3 {
		_, err = db.Exec(refinementSchema)
		version = 4
	}
	if err == nil && version == 4 {
		_, err = db.Exec(mediaSchema)
		version = 5
	}
	if err == nil && version == 5 {
		_, err = db.Exec(mediaPrioritySchema)
		version = 6
	}
	if err == nil && version == 6 {
		_, err = db.Exec(querySpeedSchema)
		version = 7
	}
	if err == nil && version == 7 {
		_, err = db.Exec(videoSubtitleOnlySchema)
		version = 8
	}
	if err == nil && version == 8 {
		_, err = db.Exec(catalogSchema)
	}
	if err == nil {
		_, err = db.Exec(scopeSchema)
	}
	if err == nil {
		_, err = db.Exec(usageSchema)
	}
	if err == nil {
		_, err = db.Exec(videoSpeechSchema)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	x := &Index{db: db, private: dir, privateDirs: excluded}
	var include bool
	if err = db.QueryRow("SELECT coalesce((SELECT value FROM preferences WHERE key='dependency_names'),0)").Scan(&include); err != nil {
		db.Close()
		return nil, err
	}
	x.dependencyNames.Store(include)
	initialScope, err := x.Scope(context.Background())
	if err != nil {
		db.Close()
		return nil, err
	}
	if initialScope != nil {
		x.activeScope.Store(&initialScope)
	}
	initialFilter, err := x.loadContentFilter(context.Background())
	if err != nil {
		db.Close()
		return nil, err
	}
	x.contentFilter.Store(&initialFilter)
	initialSchedule, err := x.loadUpdateSchedule(context.Background())
	if err != nil {
		db.Close()
		return nil, err
	}
	x.updateSchedule.Store(&initialSchedule)
	if err = x.prepareModel(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(vectorJournal); err != nil {
		db.Close()
		return nil, err
	}
	// WAL readers see the last committed batch while the writer is busy.
	// A long similarity scan must not stall indexing either.
	x.reader, err = sql.Open("sqlite", path+"?_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		db.Close()
		return nil, err
	}
	x.reader.SetMaxOpenConns(3)
	x.reader.SetMaxIdleConns(3)
	drives, err := x.Drives(context.Background())
	if err != nil {
		x.Close()
		return nil, err
	}
	roots := make([]string, len(drives))
	for i, drive := range drives {
		roots[i] = drive.Path
	}
	x.activeRoots.Store(&roots)
	return x, nil
}

func (x *Index) Dir() string { return x.private }

func (x *Index) Close() error {
	var rErr, wErr error
	if x.reader != nil {
		rErr = x.reader.Close()
	}
	if x.db != nil {
		wErr = x.db.Close()
	}
	return errors.Join(rErr, wErr)
}

func (x *Index) Drives(ctx context.Context) ([]Drive, error) {
	src := x.reader
	if src == nil {
		src = x.db
	}
	rows, err := src.QueryContext(ctx, "SELECT path,entries FROM folders WHERE online=1 ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Drive
	for rows.Next() {
		var folder Drive
		if err := rows.Scan(&folder.Path, &folder.Files); err != nil {
			return nil, err
		}
		list = append(list, folder)
	}
	return list, rows.Err()
}

func inside(dir, path string) bool {
	if runtime.GOOS == "windows" {
		dir, path = strings.ToLower(dir), strings.ToLower(path)
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// User data paths can have different capitalization in volume events.
func (x *Index) privateDirectory(path string) bool {
	return slices.ContainsFunc(x.privateDirs, func(dir string) bool {
		return path == dir || (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && strings.EqualFold(path, dir)
	})
}

func (x *Index) privateRoot(path string) bool {
	for cur := filepath.Clean(path); ; cur = filepath.Dir(cur) {
		if x.privateDirectory(cur) {
			return true
		}
		if cur == filepath.Dir(cur) {
			return false
		}
	}
}

// SetRoots publishes the OS volume list atomically. Offline disks retain
// their index but cannot supply lexical results, OCR jobs or vectors.
func (x *Index) SetRoots(ctx context.Context, roots []string) error {
	if len(roots) == 0 {
		return errors.New("未发现可用的本机磁盘")
	}
	err := x.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM retry_vectors; DELETE FROM retry_media; UPDATE folders SET online=0"); err != nil {
			return err
		}
		for _, path := range roots {
			if !filepath.IsAbs(path) || x.privateRoot(path) {
				return errors.New("磁盘路径无效")
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO folders(path,online) VALUES(?,1) ON CONFLICT(path) DO UPDATE SET online=1", filepath.Clean(path)); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		cleaned := make([]string, len(roots))
		for i, r := range roots {
			cleaned[i] = filepath.Clean(r)
		}
		if previous := x.activeRoots.Swap(&cleaned); previous == nil || !slices.Equal(*previous, cleaned) {
			x.vectors.invalidate()
		}
	}
	return err
}

func (x *Index) isRoot(path string) bool {
	if roots := x.activeRoots.Load(); roots != nil {
		for _, r := range *roots {
			if r == path {
				return true
			}
		}
	}
	return false
}

// Compact reclaims unused SQLite pages after large cache/system prunes.
func (x *Index) Compact(ctx context.Context) error {
	if _, err := x.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return err
	}
	_, err := x.db.ExecContext(ctx, "VACUUM")
	return err
}

func (x *Index) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return x.vectors.commit(ctx, tx)
}

type extractedFile struct {
	id        int64
	problem   string
	pages     []extract.Page
	skipOCR   bool
	permanent bool
}

func (x *Index) storePages(ctx context.Context, id int64, problem string, pages []extract.Page) error {
	ocr, err := x.OCREnabled(ctx)
	if err != nil {
		return err
	}
	return x.storePagesBatch(ctx, []extractedFile{{id: id, problem: problem, pages: pages, skipOCR: !ocr}})
}

func (x *Index) storePagesBatch(ctx context.Context, batch []extractedFile) error {
	if len(batch) == 0 {
		return nil
	}
	return x.write(ctx, func(tx *sql.Tx) error {
		update, err := tx.PrepareContext(ctx, `UPDATE files SET state=2,problem=?1,retry_after=?2,
			ocr_skipped=(?3 AND (kind='image' OR (kind='pdf' AND ?4))),
			model=CASE WHEN ?1='' THEN '' ELSE model END WHERE id=?5 AND state=1`)
		if err != nil {
			return err
		}
		defer update.Close()
		insert, err := tx.PrepareContext(ctx, "INSERT INTO parts(file,source,page,body,folded) VALUES(?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer insert.Close()
		for _, item := range batch {
			var retryAfter int64
			if item.permanent {
				retryAfter = -1
			} else if item.problem != "" {
				retryAfter = time.Now().Add(5 * time.Minute).UnixNano()
			}
			missingPage := false
			if item.skipOCR {
				for _, page := range item.pages {
					if !page.OCR && strings.TrimSpace(page.Text) == "" {
						missingPage = true
						break
					}
				}
			}
			updated, err := update.ExecContext(ctx, item.problem, retryAfter, item.skipOCR, missingPage, item.id)
			if err != nil {
				return err
			}
			if n, err := updated.RowsAffected(); err != nil || n == 0 {
				if err != nil {
					return err
				}
				continue
			}
			// A second pass may have been queued to fill missing OCR pages.
			// Keep an existing result on failure, otherwise replace atomically.
			if item.problem != "" {
				var haveText bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM parts WHERE file=? AND source IN ('text','ocr'))", item.id).Scan(&haveText); err != nil {
					return err
				}
				if haveText {
					continue
				}
			} else if _, err := tx.ExecContext(ctx, "DELETE FROM parts WHERE file=? AND source IN ('text','ocr')", item.id); err != nil {
				return err
			}
			for _, page := range item.pages {
				source := "text"
				if page.OCR {
					source = "ocr"
				}
				// Small overlaps preserve matches spanning a chunk boundary.
				body := []rune(strings.Join(strings.Fields(page.Text), " "))
				for len(body) > 0 {
					chunk := string(body[:min(len(body), 900)])
					if _, err = insert.ExecContext(ctx, item.id, source, page.Number, chunk, fold(chunk)); err != nil {
						return err
					}
					if len(body) <= 900 {
						break
					}
					body = body[820:]
				}
			}
		}
		return nil
	})
}
