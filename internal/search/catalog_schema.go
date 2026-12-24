package search

import (
	"database/sql/driver"
	"path/filepath"
	"strings"

	"modernc.org/sqlite"
)

// Use Go's case conversion for non-ASCII paths too. No stored index
// or trigger depends on a Go function being available to SQLite.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("kestray_ext", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		return strings.ToLower(filepath.Ext(args[0].(string))), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("kestray_pinyin", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		return pinyinPairs(args[0].(string)), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("kestray_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		return strings.ToLower(args[0].(string)), nil
	})
}

// Before the disk schema, files could be nested without having indexed
// ancestor folders. Include those paths when looking up a path component.
const detachedPaths = `parent IS NULL AND
 (instr(substr(path,length(rtrim(root,'/\'))+2),'/') OR instr(substr(path,length(rtrim(root,'/\'))+2),'\'))`

// Keep the indexes for short suffixes separate from the trigram dictionary.
// Only names containing Han need a secondary pronunciation index.
const catalogSchema = `BEGIN;
ALTER TABLE files ADD COLUMN ext TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN sidecar TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN ocr_skipped INTEGER NOT NULL DEFAULT 0;
ALTER TABLE files ADD COLUMN retry_after INTEGER NOT NULL DEFAULT 0;
UPDATE files SET ext=kestray_ext(path) WHERE instr(path,'.')!=0;
CREATE INDEX by_ext ON files(ext,modified DESC) WHERE ext!='';
CREATE INDEX by_bytes ON files(bytes);
CREATE INDEX detached_paths ON files(id) WHERE ` + detachedPaths + `;
DROP INDEX IF EXISTS recent_content;
CREATE INDEX recent_content ON files(modified DESC,path);
DROP INDEX IF EXISTS recent_by_kind;
CREATE INDEX recent_by_kind ON files(kind,modified DESC,path);
CREATE INDEX recent_body ON files(modified DESC,path) WHERE state!=0 AND kind NOT IN ('other','folder');
CREATE INDEX skipped_ocr ON files(id) WHERE ocr_skipped=1;
CREATE INDEX last_one ON parts(substr(folded,-1)) WHERE source='name';
CREATE INDEX last_two ON parts(substr(folded,-2)) WHERE source='name';
CREATE VIRTUAL TABLE pinyin_terms USING fts5(pairs,content='',contentless_delete=1,detail=none,tokenize='ascii');
INSERT INTO pinyin_terms(rowid,pairs) SELECT file,kestray_pinyin(body) FROM parts
 WHERE source='name' AND body GLOB '*[一-龥]*';
CREATE TRIGGER drop_pinyin AFTER DELETE ON parts WHEN old.source='name' AND old.body GLOB '*[一-龥]*' BEGIN
 DELETE FROM pinyin_terms WHERE rowid=old.file;
END;
-- A sidecar may have disappeared since the previous scan. Only recheck
-- plausible pairs so unrelated Whisper transcripts and frames survive.
CREATE TEMP TABLE old_sidecars(path TEXT PRIMARY KEY,ext TEXT NOT NULL);
INSERT OR IGNORE INTO old_sidecars SELECT kestray_lower(path),ext FROM files
 WHERE ext IN ('.lrc','.srt','.vtt','.ass','.ssa');
UPDATE files SET sidecar='legacy' WHERE kind IN ('audio','video') AND state=2 AND EXISTS(
 SELECT 1 FROM old_sidecars s WHERE s.path >= kestray_lower(substr(files.path,1,length(files.path)-length(files.ext)))||'.'
 AND s.path < kestray_lower(substr(files.path,1,length(files.path)-length(files.ext)))||'/'
 AND (s.ext IN ('.srt','.vtt') OR (files.kind='audio' AND s.ext='.lrc') OR (files.kind='video' AND s.ext IN ('.ass','.ssa'))));
DROP TABLE old_sidecars;
-- Old indexes have no per-page skip history. If the setting has been
-- changed before, recheck once, keeping text until successful extraction.
UPDATE files SET ocr_skipped=1 WHERE state=2 AND kind IN ('pdf','image')
 AND EXISTS(SELECT 1 FROM preferences WHERE key='ocr')
 AND NOT EXISTS(SELECT 1 FROM parts WHERE file=files.id AND source='ocr');
UPDATE files SET state=1 WHERE state=2 AND ocr_skipped=1 AND (SELECT value FROM preferences WHERE key='ocr')=1;
PRAGMA user_version=9;
COMMIT;`
