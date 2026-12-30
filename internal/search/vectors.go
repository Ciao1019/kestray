package search

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"kestray/internal/embedding"
	"kestray/internal/extract"
	"kestray/internal/i18n"
)

type Encoder interface {
	Document(context.Context, string, string) (embedding.Vector, error)
	Media(context.Context, string, []byte) (embedding.Vector, error)
	Query(context.Context, string) (embedding.Vector, error)
}

type documentBatcher interface {
	Documents(context.Context, []embedding.Document) ([]embedding.Vector, error)
}

type concurrentEncoder interface {
	Concurrency() int
}

// EncodeOptions controls optional scheduling behavior during vector encoding.
type EncodeOptions struct {
	// DeferPendingAudio skips audio files that still have pending media_work
	// rows so documents, PDFs, images, videos, and already-transcribed audio
	// can make progress while Whisper is still running.
	DeferPendingAudio bool
}

var errNoVectorContent = errors.New("没有可生成向量的内容")

const (
	embedBatchFiles     = 64
	embedBatchLimit     = 16
	embedBatchRunes     = 12000
	embedGroupChunks    = 32
	embedMaxWorkers     = 4
	embedMediaWorkers   = 2
	previewChunks       = 3
	maxFileVectorChunks = 128
)

func sampleParts(parts []textPart, limit int) []textPart {
	if len(parts) <= limit || limit <= 0 {
		return parts
	}
	if limit == 1 {
		return parts[:1]
	}
	out := make([]textPart, limit)
	span := len(parts) - 1
	for i := range limit {
		out[i] = parts[i*span/(limit-1)]
	}
	return out
}

type encoded struct {
	part       int64
	source     string
	start, end int64
	value      embedding.Vector
}

type fileRow struct {
	id             int64
	path, kind     string
	modified, size int64
}

type textPart struct {
	id   int64
	body string
}

type fileVectors struct {
	file              int64
	items             []encoded
	partial, refining bool
	media             bool
	through           int64
}

// The queue is tiny compared with the filename table. The unhinted root
// index makes SQLite scan and sort the drive on every poll, even when empty.
func (x *Index) pendingVectors(ctx context.Context, after int64, refining bool) ([]fileRow, error) {
	return x.pendingVectorsWith(ctx, after, refining, false)
}

func (x *Index) pendingVectorsWith(ctx context.Context, after int64, refining, deferPendingAudio bool) ([]fileRow, error) {
	q := `SELECT id,path,kind,modified,bytes FROM files INDEXED BY encodable_v3
		WHERE id>? AND state=2 AND semantic=1 AND model='' AND id NOT IN (SELECT file FROM retry_vectors)
		AND root IN (SELECT path FROM folders WHERE online=1)`
	if deferPendingAudio {
		q += ` AND NOT (kind='audio' AND id IN (SELECT file FROM media_work WHERE todo!=0))`
	}
	q += ` ORDER BY id LIMIT ?`
	if refining {
		q = `SELECT f.id,f.path,f.kind,f.modified,f.bytes
			FROM vector_backfill b INDEXED BY backfill_priority CROSS JOIN files f ON f.id=b.file
			WHERE b.file>? AND b.root IN (SELECT path FROM folders WHERE online=1)
			AND b.file NOT IN (SELECT file FROM retry_vectors)`
		if deferPendingAudio {
			q += ` AND NOT (f.kind='audio' AND f.id IN (SELECT file FROM media_work WHERE todo!=0))`
		}
		q += ` ORDER BY b.media DESC,b.file LIMIT ?`
	}
	rows, err := x.db.QueryContext(ctx, q, after, embedBatchFiles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []fileRow
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.id, &f.path, &f.kind, &f.modified, &f.size); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

type pendingText struct {
	file    fileRow
	parts   []textPart
	partial bool
}

type chunkRef struct {
	fileIdx int
	partID  int64
	doc     embedding.Document
}

type textGroup struct {
	items []pendingText
	refs  []chunkRef
}

type textGroupResult struct {
	group   textGroup
	results [][]encoded
	err     error
}

type mediaJob struct {
	file    fileRow
	entry   fileVectors
	parts   []textPart
	partial bool
	prepErr error
}

type mediaJobResult struct {
	job   mediaJob
	items []encoded
	err   error
}

func splitTextGroups(files []pendingText) []textGroup {
	if len(files) == 0 {
		return nil
	}
	var groups []textGroup
	var cur textGroup
	curRunes := 0
	flush := func() {
		if len(cur.items) == 0 {
			return
		}
		groups = append(groups, cur)
		cur = textGroup{}
		curRunes = 0
	}
	for _, g := range files {
		name := filepath.Base(g.file.path)
		fileRunes := 0
		for _, part := range g.parts {
			fileRunes += utf8.RuneCountInString(part.body)
		}
		// Keep a large single file in its own group so inferTextGroup can
		// slice it across multiple Documents calls without blocking siblings.
		if len(g.parts) > embedBatchLimit {
			flush()
			single := textGroup{items: []pendingText{g}}
			for _, part := range g.parts {
				single.refs = append(single.refs, chunkRef{fileIdx: 0, partID: part.id, doc: embedding.Document{Name: name, Body: part.body}})
			}
			groups = append(groups, single)
			continue
		}
		if len(cur.items) > 0 && (len(cur.refs)+len(g.parts) > embedBatchLimit || curRunes+fileRunes > embedBatchRunes) {
			flush()
		}
		fileIdx := len(cur.items)
		cur.items = append(cur.items, g)
		for _, part := range g.parts {
			cur.refs = append(cur.refs, chunkRef{fileIdx: fileIdx, partID: part.id, doc: embedding.Document{Name: name, Body: part.body}})
		}
		curRunes += fileRunes
	}
	flush()
	return groups
}

func inferTextGroup(ctx context.Context, batcher documentBatcher, g textGroup) textGroupResult {
	results := make([][]encoded, len(g.items))
	for start := 0; start < len(g.refs); {
		end, runes := start, 0
		for end < len(g.refs) && end-start < embedBatchLimit {
			n := utf8.RuneCountInString(g.refs[end].doc.Body)
			if end > start && runes+n > embedBatchRunes {
				break
			}
			runes += n
			end++
		}
		docs := make([]embedding.Document, end-start)
		for i, ref := range g.refs[start:end] {
			docs[i] = ref.doc
		}
		vecs, err := batcher.Documents(ctx, docs)
		if err != nil {
			return textGroupResult{group: g, err: err}
		}
		for i, ref := range g.refs[start:end] {
			results[ref.fileIdx] = append(results[ref.fileIdx], encoded{part: ref.partID, value: vecs[i]})
		}
		start = end
	}
	return textGroupResult{group: g, results: results}
}

// Encode runs separately from lexical indexing. Enabling the model later
// never repeats OCR or page extraction for unchanged files.
func (x *Index) Encode(ctx context.Context, encoder Encoder, report func(Progress)) (Progress, error) {
	return x.EncodeWithOptions(ctx, encoder, EncodeOptions{}, report)
}

// EncodeWithOptions encodes pending vectors using separate text and media
// queues, running up to encoder.Concurrency() (capped) requests in parallel
// while keeping all SQLite reads/writes on the coordinator goroutine.
func (x *Index) EncodeWithOptions(ctx context.Context, encoder Encoder, opts EncodeOptions, report func(Progress)) (Progress, error) {
	var p Progress
	var after int64
	batcher, hasBatch := encoder.(documentBatcher)
	workers := 1
	if ce, ok := encoder.(concurrentEncoder); ok && ce.Concurrency() > 1 {
		workers = min(ce.Concurrency(), embedMaxWorkers)
	}
	recordError := func(id int64, path string, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Empty documents have no embedding, but they were read successfully.
		if !errors.Is(err, errNoVectorContent) {
			p.fail(fmt.Errorf("%s · %w", filepath.Base(path), err))
		}
		// An unsupported file should not be retried on each new batch.
		// A new scan clears this temporary set.
		if _, dbErr := x.db.ExecContext(ctx, "INSERT OR IGNORE INTO retry_vectors VALUES(?)", id); dbErr != nil {
			return dbErr
		}
		return nil
	}
	runSingle := func(f fileRow, refining bool) error {
		if !refining {
			p.Processed++
		}
		var err error
		if !CanRead(f.path, f.size, f.modified) {
			err = errors.New(i18n.T("文件已变更，请刷新"))
		} else {
			err = x.encodeFile(ctx, encoder, batcher, f, refining)
		}
		if err != nil {
			if recErr := recordError(f.id, f.path, err); recErr != nil {
				return recErr
			}
		} else if refining {
			p.Refined++
		} else {
			p.Updated++
		}
		if report != nil {
			report(p)
		}
		return nil
	}
	commitTextResult := func(res textGroupResult, refining bool) error {
		if res.err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Fall back per-file so one bad file does not block healthy siblings.
			for _, g := range res.group.items {
				if err := runSingle(g.file, refining); err != nil {
					return err
				}
			}
			return nil
		}
		batch := make([]fileVectors, len(res.group.items))
		for i, g := range res.group.items {
			batch[i] = fileVectors{file: g.file.id, items: res.results[i], partial: g.partial, refining: refining}
		}
		if err := x.saveVectors(ctx, batch); err != nil {
			return err
		}
		if refining {
			p.Refined += len(res.group.items)
		} else {
			p.Processed += len(res.group.items)
			p.Updated += len(res.group.items)
		}
		if report != nil {
			report(p)
		}
		return nil
	}
	commitMediaResult := func(res mediaJobResult, refining bool) error {
		if !refining {
			p.Processed++
		}
		err := res.err
		if err == nil && res.job.entry.media && !CanRead(res.job.file.path, res.job.file.size, res.job.file.modified) {
			err = errors.New(i18n.T("媒体已变更，请刷新"))
		}
		if err != nil {
			if recErr := recordError(res.job.file.id, res.job.file.path, err); recErr != nil {
				return recErr
			}
		} else {
			entry := res.job.entry
			entry.items = res.items
			if !refining {
				entry.partial = res.job.partial
			}
			if err := x.saveVectors(ctx, []fileVectors{entry}); err != nil {
				return err
			}
			if refining {
				p.Refined++
			} else {
				p.Updated++
			}
		}
		if report != nil {
			report(p)
		}
		return nil
	}
	for {
		files, err := x.pendingVectorsWith(ctx, after, false, opts.DeferPendingAudio)
		if err != nil {
			return p, err
		}
		refining := len(files) == 0
		if refining {
			// Extraction may have finished lower IDs while we were encoding.
			// Recheck new work after each group of backfill requests.
			if after != 0 {
				after = 0
				continue
			}
			files, err = x.pendingVectorsWith(ctx, 0, true, opts.DeferPendingAudio)
			if err != nil || len(files) == 0 {
				return p, err
			}
		} else {
			after = files[len(files)-1].id
		}

		if !hasBatch && workers == 1 {
			for _, f := range files {
				if err := runSingle(f, refining); err != nil {
					return p, err
				}
				if refining {
					break
				}
			}
			continue
		}

		// Split the wave into a text queue and a media queue on the coordinator
		// so interleaved images/audio never break text batching.
		var textFiles []pendingText
		var mediaFiles []fileRow
		groupChunks := 0
		textCap := embedGroupChunks * workers
		for _, f := range files {
			if hasBatch && (f.kind == extract.Document || f.kind == extract.PDF) && CanRead(f.path, f.size, f.modified) {
				parts, partial, err := x.textParts(ctx, f, refining)
				if err != nil {
					return p, err
				}
				if len(parts) > 0 {
					if refining && len(textFiles) > 0 && groupChunks+len(parts) > textCap {
						break
					}
					textFiles = append(textFiles, pendingText{file: f, parts: parts, partial: partial})
					groupChunks += len(parts)
					if refining && groupChunks >= textCap {
						break
					}
					continue
				}
			}
			if refining && len(textFiles) > 0 {
				break
			}
			mediaFiles = append(mediaFiles, f)
			if refining && workers == 1 {
				break
			}
		}

		// Execute text groups first so batched document embeddings finish cleanly.
		if len(textFiles) > 0 {
			groups := splitTextGroups(textFiles)
			if workers <= 1 || len(groups) <= 1 {
				for _, g := range groups {
					res := inferTextGroup(ctx, batcher, g)
					if err := commitTextResult(res, refining); err != nil {
						return p, err
					}
					if ctx.Err() != nil {
						return p, ctx.Err()
					}
				}
			} else {
				runCtx, cancel := context.WithCancel(ctx)
				jobs := make(chan textGroup, len(groups))
				for _, g := range groups {
					jobs <- g
				}
				close(jobs)
				results := make(chan textGroupResult, len(groups))
				nWorkers := min(workers, len(groups))
				var wg sync.WaitGroup
				wg.Add(nWorkers)
				for range nWorkers {
					go func() {
						defer wg.Done()
						for g := range jobs {
							if runCtx.Err() != nil {
								return
							}
							results <- inferTextGroup(runCtx, batcher, g)
						}
					}()
				}
				go func() {
					wg.Wait()
					close(results)
				}()
				var loopErr error
				for res := range results {
					if loopErr != nil {
						continue
					}
					if err := commitTextResult(res, refining); err != nil {
						loopErr = err
						cancel()
						continue
					}
					if ctx.Err() != nil {
						loopErr = ctx.Err()
						cancel()
					}
				}
				cancel()
				if loopErr != nil {
					return p, loopErr
				}
			}
		}

		if len(mediaFiles) == 0 {
			continue
		}
		// Keep single-worker execution strictly sequential for determinism.
		if workers <= 1 || len(mediaFiles) <= 1 {
			for _, f := range mediaFiles {
				if err := runSingle(f, refining); err != nil {
					return p, err
				}
				if ctx.Err() != nil {
					return p, ctx.Err()
				}
			}
			continue
		}

		// Phase 1: prepare all SQLite reads on the coordinator goroutine.
		prepared := make([]mediaJob, 0, len(mediaFiles))
		for _, f := range mediaFiles {
			job, err := x.prepareMediaJob(ctx, f, refining)
			if err != nil {
				return p, err
			}
			prepared = append(prepared, job)
		}
		// Phase 2: run file I/O and HTTP inference concurrently (no SQLite access).
		runCtx, cancel := context.WithCancel(ctx)
		jobs := make(chan mediaJob, len(prepared))
		for _, j := range prepared {
			jobs <- j
		}
		close(jobs)
		results := make(chan mediaJobResult, len(prepared))
		nWorkers := min(workers, embedMediaWorkers, len(prepared))
		var wg sync.WaitGroup
		wg.Add(nWorkers)
		for range nWorkers {
			go func() {
				defer wg.Done()
				for j := range jobs {
					if runCtx.Err() != nil {
						return
					}
					results <- inferMediaJob(runCtx, encoder, batcher, j)
				}
			}()
		}
		go func() {
			wg.Wait()
			close(results)
		}()
		// Phase 3: commit results and report progress on the coordinator goroutine.
		var loopErr error
		for res := range results {
			if loopErr != nil {
				continue
			}
			if err := commitMediaResult(res, refining); err != nil {
				loopErr = err
				cancel()
				continue
			}
			if ctx.Err() != nil {
				loopErr = ctx.Err()
				cancel()
			}
		}
		cancel()
		if loopErr != nil {
			return p, loopErr
		}
	}
}

// Sample IDs before loading bodies. Even an 8 MiB document only needs
// three small text reads on the first pass. Both passes use the same
// capped ID set, so the second never repeats a preview embedding.
func (x *Index) textParts(ctx context.Context, f fileRow, refining bool) ([]textPart, bool, error) {
	rows, err := x.db.QueryContext(ctx, "SELECT id FROM parts WHERE file=? AND source IN ('text','ocr','frame_ocr','subtitle','transcript') ORDER BY id", f.id)
	if err != nil {
		return nil, false, err
	}
	var parts []textPart
	for rows.Next() {
		var text textPart
		if err := rows.Scan(&text.id); err != nil {
			rows.Close()
			return nil, false, err
		}
		parts = append(parts, text)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(parts) == 0 {
		return nil, false, nil
	}
	parts = sampleParts(parts, maxFileVectorChunks)
	partial := !refining && (f.kind == extract.Document || f.kind == extract.PDF) && len(parts) > previewChunks
	if partial {
		parts = sampleParts(parts, previewChunks)
	}
	args := make([]any, len(parts))
	for i, part := range parts {
		args[i] = part.id
	}
	q := "SELECT id,body FROM parts WHERE id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + ")"
	if refining {
		q += " AND NOT EXISTS (SELECT 1 FROM vectors WHERE part=parts.id)"
	}
	rows, err = x.db.QueryContext(ctx, q+" ORDER BY id", args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	parts = parts[:0]
	for rows.Next() {
		var text textPart
		if err := rows.Scan(&text.id, &text.body); err != nil {
			return nil, false, err
		}
		parts = append(parts, text)
	}
	return parts, partial, rows.Err()
}

func encodeParts(ctx context.Context, encoder Encoder, batcher documentBatcher, name string, parts []textPart) ([]encoded, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	items := make([]encoded, 0, len(parts))
	if batcher != nil && len(parts) > 1 {
		for start := 0; start < len(parts); {
			end, runes := start, 0
			for end < len(parts) && end-start < embedBatchLimit {
				n := utf8.RuneCountInString(parts[end].body)
				if end > start && runes+n > embedBatchRunes {
					break
				}
				runes += n
				end++
			}
			docs := make([]embedding.Document, end-start)
			for i, part := range parts[start:end] {
				docs[i] = embedding.Document{Name: name, Body: part.body}
			}
			vecs, err := batcher.Documents(ctx, docs)
			if err != nil {
				return nil, err
			}
			for i, part := range parts[start:end] {
				items = append(items, encoded{part: part.id, value: vecs[i]})
			}
			start = end
		}
		return items, nil
	}
	for _, part := range parts {
		v, err := encoder.Document(ctx, name, part.body)
		if err != nil {
			return nil, err
		}
		items = append(items, encoded{part: part.id, value: v})
	}
	return items, nil
}

func (x *Index) prepareMediaJob(ctx context.Context, f fileRow, refining bool) (mediaJob, error) {
	job := mediaJob{
		file:  f,
		entry: fileVectors{file: f.id, refining: refining, media: f.kind == extract.Video || f.kind == extract.Audio},
	}
	if !CanRead(f.path, f.size, f.modified) {
		job.prepErr = errors.New(i18n.T("文件已变更，请刷新"))
		return job, nil
	}
	// OCR and transcription can append new text during inference. Capture
	// the high watermark before reading any sampled parts.
	if job.entry.media {
		if err := x.db.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM parts WHERE file=?", f.id).Scan(&job.entry.through); err != nil {
			return job, err
		}
	}
	parts, partial, err := x.textParts(ctx, f, refining)
	if err != nil {
		return job, err
	}
	job.parts, job.partial = parts, partial
	return job, nil
}

func inferMediaJob(ctx context.Context, encoder Encoder, batcher documentBatcher, job mediaJob) mediaJobResult {
	if job.prepErr != nil {
		return mediaJobResult{job: job, err: job.prepErr}
	}
	f := job.file
	items, err := encodeParts(ctx, encoder, batcher, filepath.Base(f.path), job.parts)
	if err != nil {
		return mediaJobResult{job: job, err: err}
	}
	if job.entry.refining {
		return mediaJobResult{job: job, items: items}
	}
	switch f.kind {
	case extract.Video:
		err = extract.VideoFrames(ctx, f.path, func(start, end int64, jpeg []byte) error {
			v, err := encoder.Media(ctx, "image/jpeg", jpeg)
			if err == nil {
				items = append(items, encoded{source: "frame", start: start, end: end, value: v})
			}
			return err
		})
		if err != nil {
			return mediaJobResult{job: job, err: err}
		}
	case extract.Image:
		if extract.IsSmallImage(f.path) {
			return mediaJobResult{job: job, items: items}
		}
		data, err := picture(f.path)
		if err != nil {
			return mediaJobResult{job: job, err: err}
		}
		v, err := encoder.Media(ctx, http.DetectContentType(data), data)
		if err != nil {
			return mediaJobResult{job: job, err: err}
		}
		items = append(items, encoded{source: "visual", value: v})
	case extract.Audio:
		// Large music/speech files that already have .lrc lyrics or Whisper
		// transcripts rely on their text embeddings instead of 20+ raw WAV calls.
		// Untitled audio clips are sampled up to the first 30 seconds (3 windows).
		if len(items) == 0 || f.size <= 1<<20 {
			clips := 0
			err = extract.MediaAudio(ctx, f.path, func(start, end int64, wav []byte) error {
				v, err := encoder.Media(ctx, "audio/wav", wav)
				if err == nil {
					items = append(items, encoded{source: "clip", start: start, end: end, value: v})
					clips++
					if clips >= 3 {
						return io.EOF
					}
				}
				return err
			})
			if err != nil && !errors.Is(err, io.EOF) {
				return mediaJobResult{job: job, err: err}
			}
		}
	}
	if len(items) == 0 {
		return mediaJobResult{job: job, err: errNoVectorContent}
	}
	return mediaJobResult{job: job, items: items}
}

func (x *Index) encodeFile(ctx context.Context, encoder Encoder, batcher documentBatcher, f fileRow, refining bool) error {
	job, err := x.prepareMediaJob(ctx, f, refining)
	if err != nil {
		return err
	}
	res := inferMediaJob(ctx, encoder, batcher, job)
	if res.err != nil {
		return res.err
	}
	entry := res.job.entry
	if entry.media && !CanRead(f.path, f.size, f.modified) {
		return errors.New(i18n.T("媒体已变更，请刷新"))
	}
	entry.items = res.items
	if !refining {
		entry.partial = res.job.partial
	}
	return x.saveVectors(ctx, []fileVectors{entry})
}

func (x *Index) saveVectors(ctx context.Context, batch []fileVectors) error {
	return x.write(ctx, func(tx *sql.Tx) error {
		upsert, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO vectors VALUES(?,?)")
		if err != nil {
			return err
		}
		defer upsert.Close()
		mark, err := tx.PrepareContext(ctx, "UPDATE files SET model=? WHERE id=? AND state=2 AND semantic=1 AND model=''")
		if err != nil {
			return err
		}
		defer mark.Close()
		buf := make([]byte, embedding.Dimensions*4)
		for _, entry := range batch {
			// A rescan can replace or remove a file during inference. Only
			// commit if this job still owns the corresponding queue row.
			var result sql.Result
			if entry.refining {
				result, err = tx.ExecContext(ctx, "DELETE FROM vector_backfill WHERE file=?", entry.file)
			} else {
				result, err = mark.ExecContext(ctx, embedding.ModelID, entry.file)
			}
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				continue
			}
			if entry.media {
				// A new track may have arrived after we loaded the text.
				// Leave exactly one more text-only pass in that case.
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO vector_backfill(file,root,media)
                  SELECT id,root,1 FROM files WHERE id=?1 AND EXISTS (
                    SELECT 1 FROM parts WHERE file=?1 AND id>?2 AND source IN ('frame_ocr','subtitle','transcript'))`, entry.file, entry.through); err != nil {
					return err
				}
			}
			if entry.partial {
				if _, err := tx.ExecContext(ctx, "INSERT INTO vector_backfill(file,root) SELECT id,root FROM files WHERE id=?", entry.file); err != nil {
					return err
				}
			}
			for _, item := range entry.items {
				if item.part == 0 {
					if _, err := tx.ExecContext(ctx, "DELETE FROM parts WHERE file=? AND source IN ('visual','clip','frame')", entry.file); err != nil {
						return err
					}
					break
				}
			}
			for _, item := range entry.items {
				if item.part == 0 {
					row, err := tx.ExecContext(ctx, "INSERT INTO parts(file,source,start,end,body,folded) VALUES(?,?,?,?,'','')", entry.file, item.source, item.start, item.end)
					if err != nil {
						return err
					}
					item.part, err = row.LastInsertId()
					if err != nil {
						return err
					}
				}
				for i, v := range item.value {
					binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(v))
				}
				if _, err := upsert.ExecContext(ctx, item.part, buf); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// errImageFormat reports an image the model cannot take. It is a type, not a
// value, so that it says itself in the language shown.
type errImageFormat struct{}

func (errImageFormat) Error() string {
	return i18n.T("暂不支持该图片格式，请使用 PNG、JPEG、WebP 或 BMP")
}

// PrepareQueryImage validates raw image bytes (PNG, JPEG, BMP, or static WebP)
// and converts WebP to JPEG in memory so llama.cpp can encode it directly.
func PrepareQueryImage(data []byte) ([]byte, string, error) {
	const limit = 24 << 20
	if len(data) == 0 {
		return nil, "", errors.New(i18n.T("图片内容为空"))
	}
	if len(data) > limit {
		return nil, "", errors.New(i18n.T("图片超过 24 MiB，无法用于以图搜图"))
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/jpeg", "image/png", "image/bmp":
		return data, mime, nil
	case "image/webp":
		// The bundled llama.cpp image loader rejects WebP. Decode with the
		// same Go codec as OCR and pass an in-memory JPEG to the model.
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, "", err
		}
		if int64(cfg.Width)*int64(cfg.Height) > 24_000_000 {
			return nil, "", errors.New(i18n.T("WebP 超过 2400 万像素，跳过画面向量"))
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, "", err
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "image/jpeg", nil
	}
	return nil, "", errImageFormat{}
}

// LoadQueryImage reads a local image file and normalizes it for visual search.
func LoadQueryImage(path string) ([]byte, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	const limit = 24 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > limit {
		return nil, "", errors.New(i18n.T("图片超过 24 MiB，跳过画面向量"))
	}
	return PrepareQueryImage(data)
}

func picture(path string) ([]byte, error) {
	data, _, err := LoadQueryImage(path)
	if errors.Is(err, errImageFormat{}) {
		return nil, errors.New(i18n.T("当前格式仅支持 OCR"))
	}
	return data, err
}

// Stored vectors and query vectors are unit length. Compute cosine directly
// over SQLite bytes without retaining the full index in process memory.
func cosine(blob []byte, q *embedding.Vector) float32 {
	if len(blob) != 4*len(q) {
		return -1
	}
	var sum float32
	for i, v := range q {
		sum += v * math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
	}
	return sum
}
