package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"kestray/internal/extract"
)

// A saved filename is searchable immediately. Pending work survives a stop,
// a crash, or a change to a file while its old text was being extracted.
const (
	nameOnly = iota
	pending
	ready
)

const (
	Directory     = "folder"
	scanBatchSize = 256
)

type directory struct {
	root, path string
	id         int64 // zero for a volume's root
	namesOnly  bool
	fresh      bool
	filesOnly  bool
	removeSelf bool
}

type pendingItem struct {
	root   string
	parent int64
	fresh  bool
	item   item
}

type item struct {
	path, kind         string
	size, modified, id int64
	state              int
	semantic           bool
	failed             bool
	sidecar            string
	retryAfter         int64
}

// Exclusions apply to initial scans and live updates alike. A dot prefix
// alone is not a reason to hide a filename from a whole-machine search.
func (x *Index) excluded(path, name string, dir bool) bool {
	if dir {
		if x.privateDirectory(path) || skipMount(path) {
			return true
		}
		switch name {
		case ".ssh", ".gnupg", ".aws", ".kube", ".password-store", ".git", ".trash", ".trashes", ".spotlight-v100", ".fseventsd", ".documentrevisions-v100", "$recycle.bin", "system volume information":
			return true
		}
		return false
	}
	switch name {
	case ".ds_store", "thumbs.db", ".env", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "passwords.txt", "passwords.csv", "credentials.json", ".netrc":
		return true
	}
	switch filepath.Ext(name) {
	case ".key", ".pem", ".pfx", ".p12", ".crt", ".cer", ".kdbx":
		return true
	}
	return strings.HasPrefix(name, ".env.")
}

// Keep the directory itself discoverable. Indexing its (often very large)
// subtree by name is a separate preference, never a request for full text.
func dependencyDir(name string) bool {
	switch name {
	case "node_modules", "bower_components", ".pnpm-store", ".npm", ".cache", "caches", "deriveddata", "__pycache__",
		"site-packages", "pods", "carthage", "target", "__snapshots__", ".venv":
		return true
	}
	return false
}

func dependencyPath(parentPath, name string) bool {
	if dependencyDir(name) {
		return true
	}
	if strings.HasPrefix(name, ".") && len(name) > 1 {
		return true
	}
	if name == "pkg" && strings.EqualFold(filepath.Base(parentPath), "go") {
		return true
	}
	return false
}

// Skip OS-internal trees at real volume roots (/System, /private, C:\Windows, etc.).
// Synthetic test directories are never volume roots and remain unaffected.
func isVolumeRootSystemDir(parentPath, name string) bool {
	if parentPath == "/" {
		switch name {
		case "system", "library", "private", "usr", "bin", "sbin", "opt", "etc", "var", "tmp", "cores", "dev", "net", "network", "volumes", "home", ".vol", ".file":
			return true
		}
		return false
	}
	if len(parentPath) == 3 && parentPath[1] == ':' && (parentPath[2] == '\\' || parentPath[2] == '/') {
		switch name {
		case "windows", "programdata", "perflogs", "recovery", "msocache", "$recycle.bin", "$winreagent", "system volume information", "config.msi":
			return true
		}
	}
	return false
}

// Inside ~/Library on macOS or ~\AppData on Windows, skip internal app containers
// and caches while keeping iCloud Drive (Mobile Documents) and CloudStorage.
func isSkippedUserContainer(parentPath, name string) bool {
	base := filepath.Base(parentPath)
	grand := filepath.Base(filepath.Dir(filepath.Dir(parentPath)))
	if !strings.EqualFold(grand, "users") {
		return false
	}
	if strings.EqualFold(base, "library") {
		return name != "mobile documents" && name != "cloudstorage"
	}
	if strings.EqualFold(base, "appdata") {
		return true
	}
	return false
}

func metadataOnly(d directory, path, name string, dir bool) bool {
	// Downloaded iCloud Drive and File Provider documents are user files.
	if dir && strings.EqualFold(filepath.Base(d.path), "Library") && (name == "mobile documents" || name == "cloudstorage") {
		return false
	}
	if d.namesOnly || strings.HasPrefix(name, ".") || (dir && dependencyPath(d.path, name)) {
		return true
	}
	if !dir {
		return false
	}
	switch name {
	case "appdata", "vendor", "library", "target",
		"build", "dist", "out", "venv", "pods", "carthage", "coverage", "__snapshots__", "site-packages":
		return true
	}
	if d.id == 0 {
		switch name {
		case "system", "private", "usr", "bin", "sbin", "opt", "applications", "windows", "program files", "program files (x86)", "programdata":
			return true
		}
	}
	if d.root != "" {
		if rel, err := filepath.Rel(d.root, path); err == nil && extract.IsVendorPath(rel) {
			return true
		}
	}
	return false
}

func (x *Index) children(ctx context.Context, d directory) (map[string]item, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT id,path,kind,bytes,modified,state,semantic,problem!='',retry_after,sidecar FROM files
		WHERE parent IS NULLIF(?,0) AND root=?`, d.id, d.root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	old := make(map[string]item)
	for rows.Next() {
		var f item
		if err := rows.Scan(&f.id, &f.path, &f.kind, &f.size, &f.modified, &f.state, &f.semantic, &f.failed, &f.retryAfter, &f.sidecar); err != nil {
			return nil, err
		}
		old[f.path] = f
	}
	return old, rows.Err()
}

// Compare just the direct children of a single directory. An unreadable
// directory can't invalidate the rest of its disk or cause a mass deletion.
func (x *Index) readDir(ctx context.Context, d directory, scope Scope, filter ContentFilter, parents map[string]bool, recursive bool, p *Progress, enqueue func(directory), enqueuePrune func(directory), queue *[]pendingItem, deletes *[]int64, flush func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// A queued directory may have turned into a symlink or a cloud stub.
	info, err := os.Lstat(d.path)
	if err != nil {
		p.fail(err)
		return nil
	}
	if !info.IsDir() || extract.Placeholder(info) {
		return nil
	}
	entries, err := os.ReadDir(d.path)
	if err != nil {
		p.fail(err)
		return nil
	}
	var old map[string]item
	if !d.fresh {
		old, err = x.children(ctx, d)
		if err != nil {
			return err
		}
	}
	content := scope.Includes(d.path)
	audioAllowed := scope.IncludesForKind(d.path, extract.Audio)
	var sidecars extract.Sidecars
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := strings.ToLower(entry.Name())
		path := filepath.Join(d.path, entry.Name())
		if x.excluded(path, name, entry.IsDir()) {
			continue
		}
		prev, exists := old[path]
		if entry.IsDir() && (isVolumeRootSystemDir(d.path, name) || (isSkippedUserContainer(d.path, name) && !hasExplicitScope(scope, path, parents))) {
			if exists {
				delete(old, path)
				if prev.kind == Directory {
					enqueuePrune(directory{root: d.root, path: prev.path, id: prev.id, removeSelf: true})
				} else {
					*deletes = append(*deletes, prev.id)
				}
			}
			continue
		}
		if d.filesOnly && (entry.IsDir() || prev.kind == Directory) {
			delete(old, path)
			continue
		}
		if exists {
			delete(old, path)
		}
		info, err := entry.Info()
		if err != nil {
			p.fail(err)
			continue
		}
		dir, cloud := info.IsDir(), extract.Placeholder(info)
		if !dir && !info.Mode().IsRegular() && !cloud {
			continue
		}
		f := item{path: path, kind: extract.Kind(path), size: info.Size(), modified: info.ModTime().UnixNano(), state: ready}
		if dir {
			f.kind = Directory
			if cloud {
				continue
			}
		}
		// A child can opt back in under a deselected parent. Only the
		// built-in metadata exclusions propagate through directory IDs.
		inScope := content
		if f.kind == extract.Audio {
			inScope = audioAllowed
		}
		excludedContent := !dir && f.kind != extract.Other && (filter.Excludes(path, f.size) || extract.ExceedsLimit(path, f.size))
		if cloud || metadataOnly(d, path, name, dir) || excludedContent || (!dir && !inScope && f.kind != extract.Other) {
			f.state = nameOnly
		} else if f.kind == extract.Document || f.kind == extract.PDF || f.kind == extract.Image {
			f.state = pending
		}
		f.semantic = !dir && f.state != nameOnly && f.kind != extract.Other && extract.IsSemantic(path)
		if f.semantic && (f.kind == extract.Audio || f.kind == extract.Video) {
			if sidecars == nil {
				sidecars = extract.NewSidecars(entries)
			}
			f.sidecar = sidecars.Fingerprint(path, f.kind)
		}
		p.Processed++
		// Directory IDs own their children and stay stable across writes.
		if exists && prev.kind == f.kind && (prev.state == nameOnly) == (f.state == nameOnly) && prev.semantic == f.semantic {
			if dir {
				if recursive {
					enqueue(directory{root: d.root, path: prev.path, id: prev.id, namesOnly: prev.state == nameOnly})
				}
				continue
			}
			if prev.size == f.size && prev.modified == f.modified && prev.sidecar == f.sidecar {
				// Retry transient failures in place. A negative deadline denotes
				// invalid input that cannot recover until the file changes.
				if recursive && prev.failed && f.state == pending && prev.state == ready &&
					prev.retryAfter >= 0 && prev.retryAfter <= time.Now().UnixNano() {
					if _, err := x.db.ExecContext(ctx, "UPDATE files SET state=1,problem='',retry_after=0 WHERE id=? AND state=2", prev.id); err != nil {
						return err
					}
					p.Updated++
				}
				continue
			}
		}
		*queue = append(*queue, pendingItem{root: d.root, parent: d.id, fresh: !exists, item: f})
		if len(*queue) >= scanBatchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	for _, f := range old {
		if d.filesOnly && f.kind == Directory {
			continue
		}
		if f.kind == Directory {
			lower := strings.ToLower(filepath.Base(f.path))
			if isVolumeRootSystemDir(d.path, lower) || isSkippedUserContainer(d.path, lower) {
				enqueuePrune(directory{root: d.root, path: f.path, id: f.id, removeSelf: true})
				continue
			}
		}
		*deletes = append(*deletes, f.id)
		if len(*deletes) >= scanBatchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Keep each write bounded, and compile SQL statements per batch instead of per
// directory or per entry. RETURNING rows need not be in input order.
func (x *Index) saveBatch(ctx context.Context, deletes []int64, batch []pendingItem) error {
	if len(deletes) == 0 && len(batch) == 0 {
		return nil
	}
	return x.write(ctx, func(tx *sql.Tx) error {
		for start := 0; start < len(deletes); start += scanBatchSize {
			end := min(start+scanBatchSize, len(deletes))
			args := make([]any, end-start)
			for i, id := range deletes[start:end] {
				args[i] = id
			}
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
			if _, err := tx.ExecContext(ctx, "DELETE FROM files WHERE id IN ("+placeholders+")", args...); err != nil {
				return err
			}
		}
		if len(batch) == 0 {
			return nil
		}
		values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?,?),", len(batch)), ",")
		args := make([]any, 0, 10*len(batch))
		byPath := make(map[string]int, len(batch))
		for i, entry := range batch {
			f := entry.item
			byPath[f.path] = i
			args = append(args, entry.root, entry.parent, f.path, f.kind, f.size, f.modified, f.state, f.semantic, strings.ToLower(filepath.Ext(f.path)), f.sidecar)
		}
		rows, err := tx.QueryContext(ctx, `WITH incoming(root,parent,path,kind,bytes,modified,state,semantic,ext,sidecar) AS (VALUES `+values+`)
		INSERT OR REPLACE INTO files(root,parent,path,kind,bytes,modified,problem,state,semantic,ext,sidecar)
		SELECT root,NULLIF(parent,0),path,kind,bytes,modified,'',state,semantic,ext,sidecar FROM incoming RETURNING id,path`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var path string
			if err = rows.Scan(&id, &path); err != nil {
				return err
			}
			batch[byPath[path]].item.id = id
		}
		if err = rows.Err(); err != nil {
			return err
		}
		args = args[:0]
		var pronunciations []any
		for _, entry := range batch {
			name := filepath.Base(entry.item.path)
			args = append(args, entry.item.id, name, fold(name))
			if pairs := pinyinPairs(name); pairs != "" {
				pronunciations = append(pronunciations, entry.item.id, pairs)
			}
		}
		values = strings.TrimSuffix(strings.Repeat("(?, 'name',?,?),", len(batch)), ",")
		_, err = tx.ExecContext(ctx, "INSERT INTO parts(file,source,body,folded) VALUES "+values, args...)
		if err == nil && len(pronunciations) != 0 {
			values = strings.TrimSuffix(strings.Repeat("(?,?),", len(pronunciations)/2), ",")
			_, err = tx.ExecContext(ctx, "INSERT INTO pinyin_terms(rowid,pairs) VALUES "+values, pronunciations...)
		}
		return err
	})
}

func (x *Index) saveNames(ctx context.Context, d directory, batch []item) error {
	pending := make([]pendingItem, len(batch))
	for i, f := range batch {
		pending[i] = pendingItem{root: d.root, parent: d.id, item: f}
	}
	if err := x.saveBatch(ctx, nil, pending); err != nil {
		return err
	}
	for i := range batch {
		batch[i].id = pending[i].item.id
	}
	return nil
}

// ScanNames queues each root first. Read personal directories before system
// and dependency trees. A single directory's children replace the old
// per-volume in-memory map.
func (x *Index) ScanNames(ctx context.Context, report func(Progress)) (Progress, error) {
	return x.ScanNamesLive(ctx, nil, report)
}

type DirectoryChange struct{ Root, Path string }

// During a full pass, service native hints between directories on the
// same worker. Only update regular files here: queued directories still
// own their IDs. The watcher replays coalesced tree changes after the pass.
func (x *Index) ScanNamesLive(ctx context.Context, hints <-chan DirectoryChange, report func(Progress)) (Progress, error) {
	var p Progress
	drives, err := x.Drives(ctx)
	if err != nil {
		return p, err
	}
	var roots []directory
	for _, d := range drives {
		roots = append(roots, directory{root: d.Path, path: d.Path})
	}
	return x.scanDirs(ctx, roots, true, hints, report)
}

func (x *Index) scanDirs(ctx context.Context, dirs []directory, recursive bool, hints <-chan DirectoryChange, report func(Progress)) (Progress, error) {
	var p Progress
	scope, err := x.Scope(ctx)
	if err != nil {
		return p, err
	}
	filter := x.ContentFilter()
	// Traverse paths leading to selected folders before unrelated user trees.
	parents := make(map[string]bool)
	for path, enabled := range scope {
		if !enabled || path == "" {
			continue
		}
		for dir := filepath.Dir(path); !parents[dir]; dir = filepath.Dir(dir) {
			parents[dir] = true
		}
	}
	include := x.DependencyNames()
	var other, cloud, later, prune []directory
	queue := make([]pendingItem, 0, scanBatchSize)
	var deletes []int64
	lastReport := 0
	enqueuePrune := func(d directory) {
		prune = append(prune, d)
	}
	enqueue := func(d directory) {
		name := strings.ToLower(filepath.Base(d.path))
		parentDir := filepath.Dir(d.path)
		switch {
		case strings.HasSuffix(name, ".app"):
			return
		case !include && dependencyPath(parentDir, name) && !hasExplicitScope(scope, d.path, parents):
			if !d.fresh {
				prune = append(prune, d)
			}
		case d.namesOnly:
			later = append(later, d)
		case parents[scopeKey(d.path)] || scope.Includes(d.path):
			dirs = append(dirs, d)
		case strings.EqualFold(name, "library") || strings.Contains(d.path, "/Library/"):
			cloud = append(cloud, d)
		default:
			other = append(other, d)
		}
	}
	flush := func() error {
		if len(queue) > 0 || len(deletes) > 0 {
			if err := x.saveBatch(ctx, deletes, queue); err != nil {
				return err
			}
			for _, entry := range queue {
				if entry.item.semantic && (entry.item.kind == extract.Audio || entry.item.kind == extract.Video) {
					p.Media++
				}
				if entry.item.kind == Directory {
					enqueue(directory{
						root:      entry.root,
						path:      entry.item.path,
						id:        entry.item.id,
						namesOnly: entry.item.state == nameOnly,
						fresh:     entry.fresh,
					})
				}
			}
			p.Updated += len(queue) + len(deletes)
			queue = queue[:0]
			deletes = deletes[:0]
		}
		lastReport = p.Processed
		if report != nil {
			report(p)
		}
		return ctx.Err()
	}
	touched := make(map[int64]bool)
	serviceHint := func() error {
		var hint DirectoryChange
		select {
		case next, ok := <-hints:
			if !ok {
				return nil
			}
			hint = next
		default:
			return nil
		}
		// Flush the previous snapshot before comparing the live directory.
		if len(queue)+len(deletes) > 0 {
			if err := flush(); err != nil {
				return err
			}
		}
		d, ok, err := x.changedDirectory(ctx, hint.Root, hint.Path)
		if err != nil || !ok {
			return err
		}
		d.filesOnly = true
		touched[d.id] = true
		if err := x.readDir(ctx, d, scope, filter, parents, false, &p, enqueue, enqueuePrune, &queue, &deletes, flush); err != nil {
			return err
		}
		if len(queue)+len(deletes) > 0 {
			return flush()
		}
		return nil
	}
	for len(dirs)+len(other)+len(cloud)+len(later)+len(queue)+len(deletes) > 0 {
		if err := serviceHint(); err != nil {
			return p, err
		}
		var d directory
		switch {
		case len(dirs) > 0:
			d, dirs = dirs[0], dirs[1:]
		case len(queue) > 0 || len(deletes) > 0:
			// A partial batch can contain the only route to a selected
			// directory. Publish those IDs before descending into other trees.
			if err := flush(); err != nil {
				return p, err
			}
			continue
		case len(other) > 0:
			dirs, other = other, nil
			continue
		case len(cloud) > 0:
			dirs, cloud = cloud, nil
			continue
		default:
			dirs, later = later, nil
			continue
		}
		if d.fresh && touched[d.id] {
			d.fresh = false
		}
		if err := x.readDir(ctx, d, scope, filter, parents, recursive, &p, enqueue, enqueuePrune, &queue, &deletes, flush); err != nil {
			return p, err
		}
		if report != nil && p.Processed-lastReport >= scanBatchSize {
			lastReport = p.Processed
			report(p)
		}
	}
	// A previous version or an opt-in scan may have populated these trees.
	for _, d := range prune {
		for {
			if err := serviceHint(); err != nil {
				return p, err
			}
			n, err := x.pruneBatch(ctx, d)
			if err != nil {
				return p, err
			}
			p.Updated += n
			p.Pruned += n
			if n > 0 && report != nil {
				report(p)
			}
			if n < scanBatchSize {
				break
			}
		}
		if d.removeSelf && d.id != 0 {
			if err := x.saveBatch(ctx, []int64{d.id}, nil); err != nil {
				return p, err
			}
			p.Updated++
			p.Pruned++
			if report != nil {
				report(p)
			}
		}
	}
	if report != nil && p.Processed != lastReport {
		report(p)
	}
	return p, ctx.Err()
}

// In reverse path order every descendant comes before its parent, which
// bounds each cascade. Count selected IDs because SQLite's RowsAffected
// excludes cascaded rows. Unary + keeps the planner on the path index.
func (x *Index) pruneBatch(ctx context.Context, d directory) (int, error) {
	lo, hi := d.path+string(filepath.Separator), d.path+string(filepath.Separator+1)
	rows, err := x.db.QueryContext(ctx, `SELECT id FROM files WHERE path>=? AND path<? AND +root=?
		ORDER BY path DESC LIMIT ?`, lo, hi, d.root, scanBatchSize)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return len(ids), x.saveBatch(ctx, ids, nil)
}

// MyGo collapses all nested hints into the shallowest changed directory,
// including a single root hint after event loss.
func (x *Index) SyncDirectory(ctx context.Context, root, path string) (Progress, error) {
	d, ok, err := x.changedDirectory(ctx, root, path)
	if err != nil || !ok {
		return Progress{}, err
	}
	return x.scanDirs(ctx, []directory{d}, true, nil, nil)
}

func (x *Index) changedDirectory(ctx context.Context, root, path string) (directory, bool, error) {
	d := directory{path: path, root: root}
	if !x.isRoot(root) || !inside(root, path) {
		return d, false, nil
	}
	for dir := path; dir != root; dir = filepath.Dir(dir) {
		if x.IgnoreChange(dir) || filepath.Dir(dir) == dir {
			return d, false, nil
		}
	}
	if path != root {
		err := x.db.QueryRowContext(ctx, `SELECT id,state=0 FROM files WHERE root=? AND path=? AND kind='folder'`, root, path).Scan(&d.id, &d.namesOnly)
		if errors.Is(err, sql.ErrNoRows) {
			return d, false, nil
		}
		if err != nil {
			return d, false, err
		}
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return d, false, nil
	}
	return d, true, nil
}

// CanRead prevents an indexer or an automatic preview from hydrating a
// cloud placeholder or following a newly substituted symlink.
func CanRead(path string, size, modified int64) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && !extract.Placeholder(info) && info.Size() == size && info.ModTime().UnixNano() == modified
}

type extractJob struct {
	id, size, modified int64
	path               string
}

type extractResult struct {
	id    int64
	path  string
	pages []extract.Page
	err   error
}

func (x *Index) nextExtractWave(ctx context.Context, after int64, limit int, docsOnly bool) ([]extractJob, error) {
	// The volume index is much larger and would also require a sort.
	q := `SELECT id,path,bytes,modified FROM files INDEXED BY pending_content
		WHERE id>? AND state=1 AND root IN (SELECT path FROM folders WHERE online=1)`
	if docsOnly {
		q += " AND kind='doc'"
	}
	rows, err := x.db.QueryContext(ctx, q+" ORDER BY id LIMIT ?", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []extractJob
	for rows.Next() {
		var job extractJob
		if err := rows.Scan(&job.id, &job.path, &job.size, &job.modified); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (x *Index) Extract(ctx context.Context, report func(Progress)) (Progress, error) {
	var p Progress
	ocr, err := x.OCREnabled(ctx)
	if err != nil {
		return p, err
	}
	const waveSize = 32
	workers := min(max(runtime.GOMAXPROCS(0)/2, 2), 4)
	jobs := make(chan extractJob, waveSize)
	results := make(chan extractResult, waveSize)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			reader := extract.Reader{SkipOCR: !ocr}
			defer reader.Close()
			for job := range jobs {
				var pages []extract.Page
				var readErr error
				if CanRead(job.path, job.size, job.modified) {
					pages, readErr = reader.Read(ctx, job.path)
				} else {
					readErr = errors.New("文件已更改或暂时不可读")
				}
				results <- extractResult{id: job.id, path: job.path, pages: pages, err: readErr}
			}
		})
	}
	defer func() {
		close(jobs)
		wg.Wait()
	}()

	// Finish inexpensive text before a wave of images or a scanned PDF
	// occupies the workers. Sweep the remaining queue in ID order.
	docsOnly := true
	var after int64
	for {
		wave, err := x.nextExtractWave(ctx, after, waveSize, docsOnly)
		if err != nil {
			return p, err
		}
		if len(wave) == 0 {
			if docsOnly || after > 0 {
				docsOnly = false
				after = 0
				continue
			}
			return p, nil
		}
		after = wave[len(wave)-1].id
		for _, job := range wave {
			jobs <- job
		}
		batch := make([]extractedFile, 0, 8)
		lastReport := time.Now()
		for remaining := len(wave); remaining > 0; remaining-- {
			res := <-results
			if res.err != nil {
				if ctx.Err() != nil {
					return p, ctx.Err()
				}
				p.fail(fmt.Errorf("%s · %w", filepath.Base(res.path), res.err))
			}
			item := extractedFile{id: res.id, pages: res.pages, skipOCR: !ocr}
			if res.err != nil {
				item.problem = res.err.Error()
				item.permanent = extract.Permanent(res.err)
			}
			batch = append(batch, item)
			p.Processed++
			if len(batch) >= 8 || remaining == 1 || time.Since(lastReport) >= 250*time.Millisecond {
				if ctx.Err() != nil {
					return p, ctx.Err()
				}
				if err := x.storePagesBatch(ctx, batch); err != nil {
					return p, err
				}
				batch = batch[:0]
				lastReport = time.Now()
				if report != nil {
					report(p)
				}
			}
		}
	}
}

// ValidateCustomScopeDir resolves symlinks and rejects only hard-excluded
// paths (system trees, secrets, .git, app bundles, and volume roots).
// Unsaved dot-folders or user-container subdirectories are allowed so users
// can explicitly opt them into content indexing.
func (x *Index) ValidateCustomScopeDir(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("文件夹路径无效")
	}
	clean := filepath.Clean(raw)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("文件夹路径无效：%s", raw)
	}
	canon, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("无法访问文件夹：%s", clean)
	}
	canon = filepath.Clean(canon)
	info, err := os.Lstat(canon)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("无法访问文件夹：%s", clean)
	}
	if extract.Placeholder(info) {
		return "", fmt.Errorf("云端占位目录暂不支持添加：%s", filepath.Base(canon))
	}
	if filepath.Dir(canon) == canon {
		return "", errors.New("请勾选「其他本机位置」或选择具体的子文件夹")
	}
	for cur := canon; !x.isRoot(cur); {
		name := strings.ToLower(filepath.Base(cur))
		parent := filepath.Dir(cur)
		if x.excluded(cur, name, true) || strings.HasSuffix(name, ".app") || isVolumeRootSystemDir(parent, name) {
			return "", fmt.Errorf("该目录属于系统或索引数据目录，无法添加：%s", filepath.Base(cur))
		}
		if parent == cur {
			break
		}
		cur = parent
	}
	return canon, nil
}

// IgnoreChange reports whether path or any ancestor below its indexed root is excluded.
func (x *Index) IgnoreChange(path string) bool {
	includeDeps := x.DependencyNames()
	for cur := filepath.Clean(path); !x.isRoot(cur); {
		name := strings.ToLower(filepath.Base(cur))
		parent := filepath.Dir(cur)
		if x.excluded(cur, name, true) || strings.HasSuffix(name, ".app") || (x.isRoot(parent) && isVolumeRootSystemDir(parent, name)) {
			return true
		}
		if isSkippedUserContainer(parent, name) && !x.explicitlyScoped(cur) {
			return true
		}
		if !includeDeps && dependencyPath(parent, name) && !x.explicitlyScoped(cur) {
			return true
		}
		if parent == cur {
			return false
		}
		cur = parent
	}
	return false
}
