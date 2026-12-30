package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"kestray/internal/extract"
	"kestray/internal/i18n"
)

// Media text remains searchable when the embedding service is off. Each
// track has its own durable pending bit. Clearing one cannot hide another
// when a codec or the speech model is unavailable. Completed rows remain
// in the small recent-media index, outside the partial pending index.
const mediaSchema = `BEGIN;
ALTER TABLE folders ADD COLUMN videos INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN pending_speech INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN pending_screen INTEGER NOT NULL DEFAULT 0;
CREATE TABLE media_work(
 file INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
 todo INTEGER NOT NULL, root TEXT NOT NULL, kind TEXT NOT NULL, modified INTEGER NOT NULL
);
CREATE INDEX pending_media ON media_work(file) WHERE todo!=0;
CREATE INDEX recent_media ON media_work(kind,modified DESC,file);
CREATE TRIGGER media_add AFTER INSERT ON media_work BEGIN
 UPDATE folders SET pending_speech=pending_speech+(new.todo&1),
 pending_screen=pending_screen+((new.todo&2)!=0) WHERE path=new.root;
END;
CREATE TRIGGER media_progress AFTER UPDATE OF todo ON media_work BEGIN
 UPDATE folders SET pending_speech=pending_speech+(new.todo&1)-(old.todo&1),
 pending_screen=pending_screen+((new.todo&2)!=0)-((old.todo&2)!=0) WHERE path=new.root;
END;
CREATE TRIGGER media_remove AFTER DELETE ON media_work WHEN old.todo!=0 BEGIN
 UPDATE folders SET pending_speech=pending_speech-(old.todo&1),
 pending_screen=pending_screen-((old.todo&2)!=0) WHERE path=old.root;
END;
CREATE TRIGGER video_remove AFTER DELETE ON files WHEN old.kind='video' AND old.state!=0 BEGIN
 UPDATE folders SET videos=videos-1 WHERE path=old.root;
END;
CREATE TRIGGER enqueue_media AFTER INSERT ON files
 WHEN new.state=2 AND new.kind IN ('audio','video') BEGIN
 INSERT INTO media_work VALUES(new.id,CASE WHEN new.kind='video' THEN 3 ELSE 1 END,new.root,new.kind,new.modified);
 UPDATE folders SET videos=videos+1 WHERE new.kind='video' AND path=new.root;
END;
CREATE TRIGGER remove_media AFTER UPDATE OF state ON files
 WHEN new.state=0 AND old.kind IN ('audio','video') BEGIN
 DELETE FROM media_work WHERE file=old.id;
 UPDATE folders SET videos=videos-1 WHERE old.state!=0 AND old.kind='video' AND path=old.root;
END;
INSERT INTO media_work SELECT id,1,root,kind,modified FROM files INDEXED BY recent_content
 WHERE state!=0 AND kind='audio' AND EXISTS (SELECT 1 FROM folders WHERE audio>0);
PRAGMA user_version=5;
COMMIT;`

// The same file can finish transcription long after its initial vectors.
// Promote its text ahead of long-document refinement without sorting the
// entire queue on every poll. Count files with actual speech separately
// from files that were inspected but contained no recognized words.
const mediaPrioritySchema = `BEGIN;
ALTER TABLE vector_backfill ADD COLUMN media INTEGER NOT NULL DEFAULT 0;
UPDATE vector_backfill SET media=1 WHERE file IN (SELECT file FROM media_work);
CREATE INDEX backfill_priority ON vector_backfill(media DESC,file);
ALTER TABLE folders ADD COLUMN spoken INTEGER NOT NULL DEFAULT 0;
CREATE TABLE spoken_files(
 file INTEGER PRIMARY KEY REFERENCES media_work(file) ON DELETE CASCADE,
 root TEXT NOT NULL
);
CREATE TRIGGER track_speech_add AFTER INSERT ON spoken_files BEGIN
 UPDATE folders SET spoken=spoken+1 WHERE path=new.root;
END;
CREATE TRIGGER track_speech_remove AFTER DELETE ON spoken_files BEGIN
 UPDATE folders SET spoken=spoken-1 WHERE path=old.root;
END;
INSERT INTO spoken_files SELECT w.file,w.root FROM media_work w
 WHERE EXISTS(SELECT 1 FROM parts WHERE file=w.file AND source='transcript');
PRAGMA user_version=6;
COMMIT;`

// Videos only extract subtitles and screen text (todo=2). Whisper speech
// transcription and spoken counts apply exclusively to audio files (todo=1).
const videoSubtitleOnlySchema = `BEGIN;
DROP TRIGGER IF EXISTS enqueue_media;
CREATE TRIGGER enqueue_media AFTER INSERT ON files
 WHEN new.state=2 AND new.kind IN ('audio','video') BEGIN
 INSERT INTO media_work VALUES(new.id,CASE WHEN new.kind='video' THEN 2 ELSE 1 END,new.root,new.kind,new.modified);
 UPDATE folders SET videos=videos+1 WHERE new.kind='video' AND path=new.root;
END;
DELETE FROM spoken_files WHERE file IN (SELECT id FROM files WHERE kind='video');
DELETE FROM parts WHERE source='transcript' AND file IN (SELECT id FROM files WHERE kind='video');
UPDATE media_work SET todo=todo & ~1 WHERE kind='video' AND (todo & 1)!=0;
PRAGMA user_version=8;
COMMIT;`

const (
	speechTrack      = 1
	screenTrack      = 2
	videoSpeechTrack = 4
)

const videoSpeechSchema = `CREATE TRIGGER IF NOT EXISTS enqueue_video_speech AFTER INSERT ON media_work
 WHEN new.kind='video' AND coalesce((SELECT value FROM preferences WHERE key='video_speech'),0)=1 BEGIN
 UPDATE media_work SET todo=todo|4 WHERE file=new.file;
END;`

type Transcriber interface {
	Transcribe(context.Context, string, func(int64, int64, string) error) error
}

type BatchTranscriber interface {
	TranscribeFiles(ctx context.Context, paths []string, visit func(fileIndex int, start, end int64, text string) error) ([]error, error)
}

func (x *Index) SpeechEnabled(ctx context.Context) (bool, error) {
	var enabled bool
	err := x.db.QueryRowContext(ctx, "SELECT coalesce((SELECT value FROM preferences WHERE key='speech'),1)").Scan(&enabled)
	return enabled, err
}

func (x *Index) SetSpeechEnabled(ctx context.Context, enabled bool) error {
	_, err := x.db.ExecContext(ctx, "INSERT OR REPLACE INTO preferences VALUES('speech',?)", enabled)
	return err
}

func (x *Index) VideoSpeechEnabled(ctx context.Context) (bool, error) {
	var enabled bool
	err := x.db.QueryRowContext(ctx, "SELECT coalesce((SELECT value FROM preferences WHERE key='video_speech'),0)").Scan(&enabled)
	return enabled, err
}

func (x *Index) SetVideoSpeechEnabled(ctx context.Context, enabled bool) error {
	return x.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO preferences VALUES('video_speech',?)", enabled); err != nil {
			return err
		}
		if enabled {
			if _, err := tx.ExecContext(ctx, "UPDATE retry_media SET failed=failed & ~4 WHERE (failed & 4)!=0"); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE media_work SET todo=todo|4
				WHERE kind='video' AND (todo & 4)=0
				AND NOT EXISTS (SELECT 1 FROM parts p WHERE p.file=media_work.file AND p.source IN ('subtitle','transcript'))`)
			return err
		}
		return nil
	})
}

type timedText struct {
	start, end int64
	body       string
	source     string
}

func (x *Index) nextMedia(ctx context.Context, mask int, after int64, lyricsOnly bool) (fileRow, int, error) {
	var f fileRow
	var todo int
	err := x.db.QueryRowContext(ctx, `SELECT f.id,f.path,f.kind,f.modified,f.bytes,
   w.todo & ?1 & ~coalesce(r.failed,0) AS available
   FROM media_work w INDEXED BY pending_media CROSS JOIN files f ON f.id=w.file LEFT JOIN retry_media r ON r.file=w.file
   WHERE w.todo!=0 AND w.file>?2 AND available!=0 AND f.state=2 AND f.root IN (SELECT path FROM folders WHERE online=1)
   AND (?3=0 OR w.kind!='audio' OR f.sidecar!='')
   ORDER BY w.file LIMIT 1`, mask, after, lyricsOnly).Scan(&f.id, &f.path, &f.kind, &f.modified, &f.size, &todo)
	if errors.Is(err, sql.ErrNoRows) {
		return f, 0, nil
	}
	return f, todo, err
}

func (x *Index) nextMediaBatch(ctx context.Context, mask, limit int) ([]fileRow, []int, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT f.id,f.path,f.kind,f.modified,f.bytes,
   w.todo & ?1 & ~coalesce(r.failed,0) AS available
   FROM media_work w INDEXED BY pending_media CROSS JOIN files f ON f.id=w.file LEFT JOIN retry_media r ON r.file=w.file
   WHERE w.todo!=0 AND available!=0 AND f.state=2 AND f.root IN (SELECT path FROM folders WHERE online=1)
   ORDER BY w.file LIMIT ?2`, mask, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var files []fileRow
	var todos []int
	for rows.Next() {
		var f fileRow
		var todo int
		if err := rows.Scan(&f.id, &f.path, &f.kind, &f.modified, &f.size, &todo); err != nil {
			return nil, nil, err
		}
		files = append(files, f)
		todos = append(todos, todo)
	}
	return files, todos, rows.Err()
}

// Avoid touching the model files on machines with no pending audio or video speech.
func (x *Index) PendingSpeech(ctx context.Context) (bool, error) {
	speech, err := x.SpeechEnabled(ctx)
	if err != nil {
		return false, err
	}
	videoSpeech, err := x.VideoSpeechEnabled(ctx)
	if err != nil {
		return false, err
	}
	mask := 0
	if speech {
		mask |= speechTrack
	}
	if videoSpeech {
		mask |= videoSpeechTrack
	}
	if mask == 0 {
		return false, nil
	}
	_, todo, err := x.nextMedia(ctx, mask, 0, false)
	return todo != 0, err
}

// One track at a time, independently of visual embeddings and short
// document reads. A paused or failed job leaves its bit set for a retry.
func (x *Index) IndexMedia(ctx context.Context, engine Transcriber, report func(Progress)) (Progress, error) {
	var p Progress
	speech, err := x.SpeechEnabled(ctx)
	if err != nil {
		return p, err
	}
	ocr, err := x.OCREnabled(ctx)
	if err != nil {
		return p, err
	}
	videoSpeech, err := x.VideoSpeechEnabled(ctx)
	if err != nil {
		return p, err
	}
	mask := 0
	if speech {
		mask |= speechTrack
	}
	if ocr {
		mask |= screenTrack
	}
	if videoSpeech && engine != nil {
		mask |= videoSpeechTrack
	}
	batcher, hasBatch := engine.(BatchTranscriber)
	var after int64
	for mask != 0 {
		if hasBatch && (mask&speechTrack) != 0 {
			wave, todos, err := x.nextMediaBatch(ctx, mask, 16)
			if err != nil || len(wave) == 0 {
				return p, err
			}
			if todos[0]&(screenTrack|videoSpeechTrack) == 0 {
				var speechWave []fileRow
				for i, f := range wave {
					if todos[i]&(screenTrack|videoSpeechTrack) != 0 {
						break
					}
					speechWave = append(speechWave, f)
				}
				if err := x.runSpeechWave(ctx, speechWave, batcher, &p, report); err != nil {
					return p, err
				}
				continue
			}
		}
		f, todo, err := x.nextMedia(ctx, mask, after, engine == nil)
		if err != nil || todo == 0 {
			return p, err
		}
		track := speechTrack
		if todo&screenTrack != 0 {
			track = screenTrack
		} else if todo&speechTrack == 0 {
			track = videoSpeechTrack
		}
		parts, err := readTrack(ctx, f, track, engine)
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		if engine == nil {
			after = f.id
			// Missing or invalid lyrics still need speech recognition.
			if track == speechTrack && err == nil && len(parts) == 0 {
				continue
			}
		}
		p.Processed++
		if err != nil {
			p.fail(fmt.Errorf("%s · %w", filepath.Base(f.path), err))
			_, err = x.db.ExecContext(ctx, `INSERT INTO retry_media VALUES(?,?)
    ON CONFLICT(file) DO UPDATE SET failed=failed|excluded.failed`, f.id, track)
			if err != nil {
				return p, err
			}
		} else {
			if err = x.saveTrack(ctx, f.id, track, parts); err != nil {
				return p, err
			}
			p.Updated++
		}
		if report != nil {
			report(p)
		}
	}
	return p, nil
}

func (x *Index) runSpeechWave(ctx context.Context, wave []fileRow, batcher BatchTranscriber, p *Progress, report func(Progress)) error {
	changed := errors.New(i18n.T("媒体已变更或暂时不可读"))
	var needWhisper []fileRow
	var whisperPaths []string
	for _, f := range wave {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !CanRead(f.path, f.size, f.modified) {
			p.Processed++
			p.fail(fmt.Errorf("%s · %w", filepath.Base(f.path), changed))
			if _, err := x.db.ExecContext(ctx, `INSERT INTO retry_media VALUES(?,?)
				ON CONFLICT(file) DO UPDATE SET failed=failed|excluded.failed`, f.id, speechTrack); err != nil {
				return err
			}
			continue
		}
		if cues, err := extract.AudioLyrics(ctx, f.path); err == nil && len(cues) > 0 {
			parts := make([]timedText, 0, len(cues))
			for _, cue := range cues {
				body := strings.Join(strings.Fields(cue.Text), " ")
				if body != "" && cue.Start >= 0 && cue.End > cue.Start {
					parts = append(parts, timedText{start: cue.Start, end: cue.End, body: body, source: "transcript"})
				}
			}
			if err := x.saveTrack(ctx, f.id, speechTrack, parts); err != nil {
				return err
			}
			p.Processed++
			p.Updated++
			if report != nil {
				report(*p)
			}
			continue
		}
		needWhisper = append(needWhisper, f)
		whisperPaths = append(whisperPaths, f.path)
	}
	if len(needWhisper) == 0 {
		return ctx.Err()
	}
	collected := make([][]timedText, len(needWhisper))
	fileErrs, err := batcher.TranscribeFiles(ctx, whisperPaths, func(idx int, start, end int64, body string) error {
		body = strings.Join(strings.Fields(body), " ")
		if body != "" && start >= 0 && end > start {
			collected[idx] = append(collected[idx], timedText{start: start, end: end, body: body, source: "transcript"})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i, f := range needWhisper {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.Processed++
		fErr := fileErrs[i]
		if fErr == nil && !CanRead(f.path, f.size, f.modified) {
			fErr = changed
		}
		if fErr != nil {
			p.fail(fmt.Errorf("%s · %w", filepath.Base(f.path), fErr))
			if _, dbErr := x.db.ExecContext(ctx, `INSERT INTO retry_media VALUES(?,?)
				ON CONFLICT(file) DO UPDATE SET failed=failed|excluded.failed`, f.id, speechTrack); dbErr != nil {
				return dbErr
			}
		} else {
			if dbErr := x.saveTrack(ctx, f.id, speechTrack, collected[i]); dbErr != nil {
				return dbErr
			}
			p.Updated++
		}
		if report != nil {
			report(*p)
		}
	}
	return ctx.Err()
}

func readTrack(ctx context.Context, f fileRow, track int, engine Transcriber) ([]timedText, error) {
	changed := errors.New(i18n.T("媒体已变更或暂时不可读"))
	if !CanRead(f.path, f.size, f.modified) {
		return nil, changed
	}
	var parts []timedText
	appendPart := func(source string, start, end int64, body string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		body = strings.Join(strings.Fields(body), " ")
		if body == "" || start < 0 || end <= start {
			return nil
		}
		if source == "frame_ocr" && len(parts) > 0 {
			last := &parts[len(parts)-1]
			if last.source == "frame_ocr" && last.end == start && last.body == body {
				last.end = end
				return nil
			}
		}
		parts = append(parts, timedText{start: start, end: end, body: body, source: source})
		return nil
	}
	var err error
	switch track {
	case screenTrack:
		if cues, subErr := extract.VideoSubtitles(ctx, f.path); subErr == nil {
			for _, cue := range cues {
				if err = appendPart("subtitle", cue.Start, cue.End, cue.Text); err != nil {
					return nil, err
				}
			}
		}
		var reader extract.Reader
		defer reader.Close()
		ocrErr := extract.VideoFrames(ctx, f.path, func(start, end int64, jpeg []byte) error {
			body, err := reader.FrameOCR(ctx, jpeg)
			if err != nil {
				return err
			}
			return appendPart("frame_ocr", start, end, body)
		})
		if ocrErr != nil && len(parts) == 0 {
			err = ocrErr
		}
	case videoSpeechTrack:
		// Only transcribe videos without external or embedded soft subtitles.
		if cues, subErr := extract.VideoSubtitles(ctx, f.path); subErr == nil && len(cues) > 0 {
			return nil, nil
		}
		if engine != nil {
			err = engine.Transcribe(ctx, f.path, func(start, end int64, body string) error {
				return appendPart("transcript", start, end, body)
			})
			if errors.Is(err, extract.ErrNoAudio) {
				err = nil
			}
		}
	default:
		if cues, lrcErr := extract.AudioLyrics(ctx, f.path); lrcErr == nil && len(cues) > 0 {
			for _, cue := range cues {
				if err = appendPart("transcript", cue.Start, cue.End, cue.Text); err != nil {
					return nil, err
				}
			}
		} else if engine != nil {
			err = engine.Transcribe(ctx, f.path, func(start, end int64, body string) error {
				return appendPart("transcript", start, end, body)
			})
		}
	}
	if err != nil {
		return nil, err
	}
	if !CanRead(f.path, f.size, f.modified) {
		return nil, changed
	}
	return parts, ctx.Err()
}

func (x *Index) saveTrack(ctx context.Context, id int64, track int, parts []timedText) error {
	defaultSource := "transcript"
	clearMask := track
	if track == screenTrack {
		defaultSource = "frame_ocr"
		for _, part := range parts {
			if part.source == "subtitle" {
				clearMask |= videoSpeechTrack
				break
			}
		}
	}
	return x.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE media_work SET todo=todo & ~?1 WHERE file=?2 AND (todo & ?3)!=0", clearMask, id, track)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if len(parts) == 0 {
			return nil
		}
		stmt, err := tx.PrepareContext(ctx, "INSERT INTO parts(file,source,start,end,body,folded) VALUES(?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, part := range parts {
			src := part.source
			if src == "" {
				src = defaultSource
			}
			if _, err = stmt.ExecContext(ctx, id, src, part.start, part.end, part.body, fold(part.body)); err != nil {
				return err
			}
		}
		if track == speechTrack {
			if _, err = tx.ExecContext(ctx, "INSERT INTO spoken_files SELECT file,root FROM media_work WHERE file=?", id); err != nil {
				return err
			}
		}
		// If the media vectors won the race, add a text-only follow-up.
		// Otherwise the encoder checks for new text in its own transaction.
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO vector_backfill(file,root,media)
     SELECT id,root,1 FROM files WHERE id=? AND model!=''`, id)
		return err
	})
}
