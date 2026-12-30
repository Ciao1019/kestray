package search

import (
	"context"
	"database/sql"

	"kestray/internal/embedding"
)

// Durable counts are updated with their rows. Polling only needs to read
// volumes and this scan's retry sets, never the full catalog.
// State 1 means a pending document, PDF or image. Audio skips that step.
const progressSchema = `BEGIN;
ALTER TABLE folders ADD COLUMN entries INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN texts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN pending INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN audio INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN encoded INTEGER NOT NULL DEFAULT 0;
UPDATE folders SET (entries,texts,pending,audio,encoded) = (
 SELECT count(*),
 count(*) FILTER (WHERE state!=0 AND kind IN ('doc','pdf','image')),
 count(*) FILTER (WHERE state=1),
 count(*) FILTER (WHERE state!=0 AND kind='audio'),
 count(*) FILTER (WHERE model!='') FROM files WHERE root=folders.path
);
CREATE TRIGGER track_add AFTER INSERT ON files BEGIN
 UPDATE folders SET entries=entries+1,
 texts=texts+(new.state!=0 AND new.kind IN ('doc','pdf','image')),
 pending=pending+(new.state=1),audio=audio+(new.state!=0 AND new.kind='audio'),
 encoded=encoded+(new.model!='') WHERE path=new.root;
END;
CREATE TRIGGER track_remove AFTER DELETE ON files BEGIN
 UPDATE folders SET entries=entries-1,
 texts=texts-(old.state!=0 AND old.kind IN ('doc','pdf','image')),
 pending=pending-(old.state=1),audio=audio-(old.state!=0 AND old.kind='audio'),
 encoded=encoded-(old.model!='') WHERE path=old.root;
END;
CREATE TRIGGER track_progress AFTER UPDATE OF state,model ON files BEGIN
 UPDATE folders SET pending=pending+(new.state=1)-(old.state=1),
 encoded=encoded+(new.model!='')-(old.model!='') WHERE path=new.root;
END;
CREATE TABLE preferences(key TEXT PRIMARY KEY,value INTEGER NOT NULL);
PRAGMA user_version=2;
COMMIT;`

const semanticSchema = `BEGIN;
ALTER TABLE files ADD COLUMN semantic INTEGER NOT NULL DEFAULT 1;
ALTER TABLE folders ADD COLUMN eligible INTEGER NOT NULL DEFAULT 0;
UPDATE files SET semantic=(state!=0 AND kind IN ('doc','pdf','image','audio'));
UPDATE folders SET eligible=(SELECT count(*) FROM files WHERE root=folders.path AND state!=0 AND semantic=1);
DROP TRIGGER IF EXISTS track_add;
DROP TRIGGER IF EXISTS track_remove;
DROP TRIGGER IF EXISTS track_progress;
CREATE TRIGGER track_add AFTER INSERT ON files BEGIN
 UPDATE folders SET entries=entries+1,
 texts=texts+(new.state!=0 AND new.kind IN ('doc','pdf','image')),
 pending=pending+(new.state=1),audio=audio+(new.state!=0 AND new.kind='audio'),
 eligible=eligible+(new.state!=0 AND new.semantic=1),
 encoded=encoded+(new.model!='') WHERE path=new.root;
END;
CREATE TRIGGER track_remove AFTER DELETE ON files BEGIN
 UPDATE folders SET entries=entries-1,
 texts=texts-(old.state!=0 AND old.kind IN ('doc','pdf','image')),
 pending=pending-(old.state=1),audio=audio-(old.state!=0 AND old.kind='audio'),
 eligible=eligible-(old.state!=0 AND old.semantic=1),
 encoded=encoded-(old.model!='') WHERE path=old.root;
END;
CREATE TRIGGER track_progress AFTER UPDATE OF state,model,semantic ON files BEGIN
 UPDATE folders SET pending=pending+(new.state=1)-(old.state=1),
 eligible=eligible+(new.state!=0 AND new.semantic=1)-(old.state!=0 AND old.semantic=1),
 encoded=encoded+(new.model!='')-(old.model!='') WHERE path=new.root;
END;
DROP INDEX IF EXISTS encodable;
CREATE INDEX IF NOT EXISTS encodable_v3 ON files(id) WHERE state=2 AND semantic=1 AND model='';
PRAGMA user_version=3;
COMMIT;`

// A file is searchable as soon as its sample is committed. Keep the rest
// of the work across restarts without rewriting any existing file rows.
const refinementSchema = `BEGIN;
ALTER TABLE folders ADD COLUMN refining INTEGER NOT NULL DEFAULT 0;
CREATE TABLE vector_backfill(
 file INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE, root TEXT NOT NULL
);
CREATE TRIGGER backfill_add AFTER INSERT ON vector_backfill BEGIN
 UPDATE folders SET refining=refining+1 WHERE path=new.root;
END;
CREATE TRIGGER backfill_remove AFTER DELETE ON vector_backfill BEGIN
 UPDATE folders SET refining=refining-1 WHERE path=old.root;
END;
CREATE TRIGGER invalidate_vectors AFTER UPDATE OF model ON files
 WHEN old.model!='' AND new.model='' BEGIN
 DELETE FROM vector_backfill WHERE file=old.id;
 DELETE FROM vectors WHERE part IN (SELECT id FROM parts WHERE file=old.id);
END;
PRAGMA user_version=4;
COMMIT;`

const querySpeedSchema = `BEGIN;
CREATE INDEX IF NOT EXISTS recent_by_kind ON files(kind,modified DESC,path) WHERE state!=0;
CREATE INDEX IF NOT EXISTS body_parts ON parts(file) WHERE source!='name';
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
PRAGMA user_version=7;
COMMIT;`

type Totals struct {
	Entries, Texts, Read, Eligible, Encoded, Refining   int
	Audio, Videos, PendingSpeech, PendingScreen, Spoken int
	PendingVideoSpeech                                  int
	// Skips are a subset of the durable queues, deferred until the next scan.
	SkippedVectors, SkippedRefining, SkippedSpeech, SkippedScreen int
	SkippedVideoSpeech                                            int
}

func (t Totals) VectorWorkPending() bool {
	return t.Encoded+t.SkippedVectors < t.Eligible || t.Refining > t.SkippedRefining
}

func (x *Index) Totals(ctx context.Context) (Totals, error) {
	var t Totals
	// Only the writer can see the temporary retry sets. Drive the joins from
	// those sets so replaced files disappear without scanning the catalog.
	err := x.db.QueryRowContext(ctx, `WITH online AS (SELECT * FROM folders WHERE online=1)
		SELECT * FROM (
			SELECT coalesce(sum(entries),0),coalesce(sum(texts),0),coalesce(sum(texts-pending),0),
				coalesce(sum(eligible),0),coalesce(sum(encoded),0),coalesce(sum(refining),0),
				coalesce(sum(audio),0),coalesce(sum(videos),0),coalesce(sum(pending_speech),0),
				coalesce(sum(pending_screen),0),coalesce(sum(spoken),0) FROM online
		) CROSS JOIN (
			SELECT count(*) FROM media_work w INDEXED BY pending_media
			WHERE w.todo!=0 AND (w.todo & 4)!=0 AND w.root IN (SELECT path FROM online)
		) CROSS JOIN (
			SELECT count(*) FILTER (WHERE f.model=''),count(b.file)
			FROM retry_vectors r CROSS JOIN files f ON f.id=r.file
			LEFT JOIN vector_backfill b ON b.file=f.id
			WHERE f.state=2 AND f.semantic=1 AND f.root IN (SELECT path FROM online)
		) CROSS JOIN (
			SELECT count(*) FILTER (WHERE (w.todo & r.failed & 1)!=0),
				count(*) FILTER (WHERE (w.todo & r.failed & 2)!=0),
				count(*) FILTER (WHERE (w.todo & r.failed & 4)!=0)
			FROM retry_media r CROSS JOIN media_work w ON w.file=r.file
			WHERE w.root IN (SELECT path FROM online)
		)`).
		Scan(&t.Entries, &t.Texts, &t.Read, &t.Eligible, &t.Encoded, &t.Refining,
			&t.Audio, &t.Videos, &t.PendingSpeech, &t.PendingScreen, &t.Spoken,
			&t.PendingVideoSpeech,
			&t.SkippedVectors, &t.SkippedRefining, &t.SkippedSpeech, &t.SkippedScreen,
			&t.SkippedVideoSpeech)
	return t, err
}

func (x *Index) Shortcut(ctx context.Context) (string, error) {
	if err := x.ensureSettings(ctx); err != nil {
		return "", err
	}
	var shortcut string
	err := x.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM settings WHERE key='shortcut'),'Alt+Space')`).Scan(&shortcut)
	return shortcut, err
}

func (x *Index) SetShortcut(ctx context.Context, shortcut string) error {
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	_, err := x.db.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('shortcut',?)`, shortcut)
	return err
}

func (x *Index) Appearance(ctx context.Context) (string, error) {
	if err := x.ensureSettings(ctx); err != nil {
		return "", err
	}
	var mode string
	err := x.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM settings WHERE key='appearance'),'system')`).Scan(&mode)
	return mode, err
}

func (x *Index) SetAppearance(ctx context.Context, mode string) error {
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	_, err := x.db.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('appearance',?)`, mode)
	return err
}

// Language is the tag of the interface language picked in the settings, or
// "" to follow the system.
func (x *Index) Language(ctx context.Context) (string, error) {
	if err := x.ensureSettings(ctx); err != nil {
		return "", err
	}
	var tag string
	err := x.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM settings WHERE key='language'),'')`).Scan(&tag)
	return tag, err
}

func (x *Index) SetLanguage(ctx context.Context, tag string) error {
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	_, err := x.db.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('language',?)`, tag)
	return err
}

func (x *Index) IslandEnabled(ctx context.Context) (bool, error) {
	if err := x.ensureSettings(ctx); err != nil {
		return false, err
	}
	var raw string
	err := x.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM settings WHERE key='island_enabled'),'1')`).Scan(&raw)
	if err != nil {
		return false, err
	}
	return raw != "0", nil
}

func (x *Index) SetIslandEnabled(ctx context.Context, enabled bool) error {
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	raw := "0"
	if enabled {
		raw = "1"
	}
	_, err := x.db.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('island_enabled',?)`, raw)
	return err
}

func (x *Index) ensureSettings(ctx context.Context) error {
	_, err := x.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY,value TEXT NOT NULL)`)
	return err
}

func (x *Index) AutoModel(ctx context.Context) (bool, error) {
	var enabled bool
	err := x.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM preferences WHERE key='auto_model'),1)`).Scan(&enabled)
	return enabled, err
}

func (x *Index) SetAutoModel(ctx context.Context, enabled bool) error {
	_, err := x.db.ExecContext(ctx, `INSERT OR REPLACE INTO preferences VALUES('auto_model',?)`, enabled)
	return err
}

func (x *Index) OCREnabled(ctx context.Context) (bool, error) {
	var enabled bool
	err := x.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM preferences WHERE key='ocr'),1)`).Scan(&enabled)
	return enabled, err
}

func (x *Index) SetOCREnabled(ctx context.Context, enabled bool) error {
	return x.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO preferences VALUES('ocr',?)`, enabled); err != nil {
			return err
		}
		if enabled {
			_, err := tx.ExecContext(ctx, `UPDATE files SET state=1,problem='',retry_after=0
				WHERE state=2 AND ocr_skipped=1`)
			return err
		}
		return nil
	})
}

func (x *Index) prepareModel(ctx context.Context) error {
	res, err := x.db.ExecContext(ctx, `UPDATE files INDEXED BY previous_model SET model='' WHERE state=2 AND semantic=1 AND model!='' AND model!=?`, embedding.ModelID)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			x.vectors.invalidate()
		}
	}
	return err
}
