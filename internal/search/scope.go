package search

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"kestray/internal/extract"
)

// The empty key is the policy outside explicitly selected directories.
// No rows means the user has not yet configured this installation.
const scopeSchema = `
CREATE TABLE IF NOT EXISTS content_scope(path TEXT PRIMARY KEY, enabled INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS track_scope AFTER UPDATE OF state ON files
 WHEN old.state!=0 AND new.state=0 BEGIN
 UPDATE folders SET texts=texts-(old.kind IN ('doc','pdf','image')),
 audio=audio-(old.kind='audio') WHERE path=old.root;
END;`

type Scope map[string]bool

func scopeKey(path string) string {
	if path == "" {
		return ""
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func (s Scope) Includes(dir string) bool {
	if len(s) == 0 {
		return true
	}
	dir = scopeKey(dir)
	for dir != "" {
		if on, ok := s[dir]; ok {
			return on
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return s[""]
}

func (s Scope) HasAnyEnabled() bool {
	if len(s) == 0 {
		return true
	}
	for _, on := range s {
		if on {
			return true
		}
	}
	return false
}

func (s Scope) ExplicitlyExcludes(dir string) bool {
	if len(s) == 0 {
		return false
	}
	for cur := scopeKey(dir); cur != ""; {
		if on, ok := s[cur]; ok {
			return !on
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

// IncludesForKind enables audio transcription across all non-excluded user
// directories on the machine whenever content indexing is active, while keeping
// documents, images, PDFs and videos strictly within checked folders.
func (s Scope) IncludesForKind(dir, kind string) bool {
	if kind == extract.Audio {
		return s.HasAnyEnabled() && !s.ExplicitlyExcludes(dir)
	}
	return s.Includes(dir)
}

func (s Scope) Mixed(dir string) bool {
	if dir != "" {
		on := s.Includes(dir)
		for path, selected := range s {
			if path != "" && selected != on && inside(dir, path) {
				return true
			}
		}
	}
	return false
}

// PathInside reports whether path is equal to or nested inside dir.
func PathInside(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	return inside(filepath.Clean(dir), filepath.Clean(path))
}

// Changing a parent replaces its exceptions, including collapsed children.
// The "other locations" switch leaves the individual top-level choices alone.
func (s Scope) With(dir string, on bool) Scope {
	next := maps.Clone(s)
	if next == nil {
		next = Scope{"": true}
	}
	if dir != "" {
		for path := range next {
			if path != "" && inside(dir, path) {
				delete(next, path)
			}
		}
	}
	next[scopeKey(dir)] = on
	return next
}

// Without removes an explicit scope entry and any nested exceptions under it.
func (s Scope) Without(dir string) Scope {
	next := maps.Clone(s)
	if dir == "" || next == nil {
		return next
	}
	key := scopeKey(dir)
	delete(next, key)
	for path := range next {
		if path != "" && inside(key, path) {
			delete(next, path)
		}
	}
	return next
}

// Pin the displayed top-level folders independently of the fallback policy.
func (s Scope) WithFolders(paths []string) Scope {
	next := maps.Clone(s)
	if next == nil {
		next = Scope{"": true}
	}
	for _, path := range paths {
		next[scopeKey(path)] = s.Includes(path)
	}
	return next
}

func (x *Index) Scope(ctx context.Context) (Scope, error) {
	rows, err := x.db.QueryContext(ctx, "SELECT path,enabled FROM content_scope")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var scope Scope
	for rows.Next() {
		var path string
		var enabled bool
		if err := rows.Scan(&path, &enabled); err != nil {
			return nil, err
		}
		if scope == nil {
			scope = make(Scope)
		}
		scope[path] = enabled
	}
	return scope, rows.Err()
}

// Call after stopping the old scan. Remove stale content, vectors and pending
// work in the same transaction as the preference, including on offline disks.
// A subsequent disk pass can promote newly opted-in names for extraction.
func (x *Index) SetScope(ctx context.Context, scope Scope) error {
	return x.SetScopeOptions(ctx, scope, x.DependencyNames())
}

func (x *Index) DependencyNames() bool { return x.dependencyNames.Load() }

// Dependency files can be searched by name only, independently of content scope.
func (x *Index) SetScopeOptions(ctx context.Context, scope Scope, dependencyNames bool) error {
	return x.SetScopeConfig(ctx, scope, dependencyNames, x.ContentFilter())
}

// SetScopeConfig atomically updates content scope, dependency-name indexing,
// and content filter rules, dropping content and pending work for newly
// excluded files while keeping filenames searchable.
func (x *Index) SetScopeConfig(ctx context.Context, scope Scope, dependencyNames bool, filter ContentFilter) error {
	if _, ok := scope[""]; !ok {
		return errors.New("缺少默认索引范围")
	}
	filter = filter.Normalized()
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	err := x.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO preferences VALUES('dependency_names',?)", dependencyNames); err != nil {
			return err
		}
		if err := writeContentFilter(ctx, tx, filter); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM content_scope"); err != nil {
			return err
		}
		all := true
		for path, enabled := range scope {
			if path != "" && !filepath.IsAbs(path) {
				return errors.New("文件夹路径无效")
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO content_scope VALUES(?,?)", scopeKey(path), enabled); err != nil {
				return err
			}
			all = all && enabled
		}
		if all && filter.IsZero() {
			return nil
		}
		return dropExcludedContent(ctx, tx, scope, filter)
	})
	if err == nil {
		x.dependencyNames.Store(dependencyNames)
		clonedScope := maps.Clone(scope)
		x.activeScope.Store(&clonedScope)
		clonedFilter := filter
		x.contentFilter.Store(&clonedFilter)
		x.vectors.invalidate()
	}
	return err
}

func (x *Index) explicitlyScoped(path string) bool {
	sp := x.activeScope.Load()
	if sp == nil {
		return false
	}
	return hasExplicitScope(*sp, path, nil)
}

func hasExplicitScope(s Scope, path string, parents map[string]bool) bool {
	if len(s) == 0 || path == "" {
		return false
	}
	key := scopeKey(path)
	if parents != nil && parents[key] {
		return true
	}
	if s[key] {
		return true
	}
	// Inherit normal content choices, never an exception to cache pruning.
	// Watchers don't have the scan's precomputed paths to selected children.
	if parents == nil {
		for selected, enabled := range s {
			if enabled && selected != "" && inside(key, selected) {
				return true
			}
		}
	}
	return false
}

// FolderChildren reads a single level for the picker. Never walk the whole
// tree to calculate counts or hydrate files merely to show a checkbox.
func (x *Index) FolderChildren(ctx context.Context, path string) ([]string, int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.IsDir() || extract.Placeholder(info) || x.IgnoreChange(path) {
		return nil, 0, errors.New("不可用")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, 0, err
	}
	var dirs []string
	var count int
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		name := strings.ToLower(entry.Name())
		child := filepath.Join(path, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 || x.excluded(child, name, entry.IsDir()) ||
			metadataOnly(directory{path: path, id: 1}, child, name, entry.IsDir()) {
			continue
		}
		if entry.IsDir() {
			if strings.HasSuffix(name, ".app") {
				continue
			}
			if info, err := entry.Info(); err != nil || extract.Placeholder(info) {
				continue
			}
			dirs = append(dirs, child)
		}
		count++
	}
	return dirs, count, nil
}
