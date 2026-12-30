package search

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
)

type Hit struct {
	ID, Size, Modified                int64
	Path, Kind, Source, Body, Problem string
	Title, Subtitle, AppID            string
	Page                              int
	Start, End                        int64
	Semantic                          bool
	Score                             float32
}

func (h Hit) Name() string {
	if h.Title != "" {
		return h.Title
	}
	return filepath.Base(h.Path)
}

func (h Hit) Location() string {
	switch h.Kind {
	case App:
		return i18n.T("应用程序")
	case Calc:
		return i18n.T("计算器")
	case Command:
		return i18n.T("快捷指令")
	case Directory:
		return i18n.T("文件夹")
	}
	if h.Page > 0 {
		switch strings.ToLower(filepath.Ext(h.Path)) {
		case ".xlsx":
			return fmt.Sprintf(i18n.T("第 %d 张表"), h.Page)
		case ".epub":
			return fmt.Sprintf(i18n.T("第 %d 章"), h.Page)
		default:
			return fmt.Sprintf(i18n.T("第 %d 页"), h.Page)
		}
	}
	if h.timed() {
		span := fmt.Sprintf("%02d:%02d – %02d:%02d", h.Start/60000, h.Start/1000%60, h.End/60000, h.End/1000%60)
		switch h.Source {
		case "frame":
			return i18n.T("视频画面 · ") + span
		case "frame_ocr":
			return i18n.T("画面文字 · ") + span
		case "transcript":
			return i18n.T("语音文字 · ") + span
		case "subtitle":
			return i18n.T("视频字幕 · ") + span
		default:
			return span
		}
	}
	switch h.Source {
	case "visual":
		return i18n.T("图片画面")
	case "ocr":
		return i18n.T("图片文字")
	case "text":
		return i18n.T("文档正文")
	default:
		return i18n.T("文件名")
	}
}

func (h Hit) Excerpt(query string, limit int) string {
	if h.Subtitle != "" {
		return h.Subtitle
	}
	if h.Source == "name" || h.Body == "" {
		return filepath.Dir(h.Path)
	}
	runes := []rune(h.Body)
	if len(runes) <= limit {
		return h.Body
	}
	start := 0
	if hits := Matches(h.Body, query); len(hits) > 0 {
		first := hits[0]
		before := utf8.RuneCountInString(h.Body[:first.Start])
		width := utf8.RuneCountInString(h.Body[first.Start:first.End])
		limit = max(limit, width)
		start = max(0, min(before-min(limit/3, limit-width), len(runes)-limit))
	}
	excerpt := string(runes[start : start+limit])
	if start > 0 {
		excerpt = "…" + excerpt
	}
	if start+limit < len(runes) {
		excerpt += "…"
	}
	return excerpt
}

const columns = `p.id,f.path,f.kind,f.bytes,f.modified,f.problem,p.source,p.page,p.start,p.end,p.body`

func readHit(row interface{ Scan(...any) error }) (Hit, error) {
	var h Hit
	err := row.Scan(&h.ID, &h.Path, &h.Kind, &h.Size, &h.Modified, &h.Problem, &h.Source, &h.Page, &h.Start, &h.End, &h.Body)
	return h, err
}

// Search includes isolated short substrings and a wider pool of FTS
// candidates than SearchInstant. It runs only once typing settles.
func (x *Index) Search(ctx context.Context, query, kind string) ([]Hit, error) {
	return x.lexical(ctx, query, kind, false)
}

func (x *Index) lexical(ctx context.Context, query, kind string, instant bool) ([]Hit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pq := ParseQuery(query, kind, time.Now())
	if pq.Conflict || pq.Kind == App || pq.Kind == Command || pq.Kind == Calc {
		return nil, nil
	}
	q := fold(pq.Text)
	var args []any
	if q != "" {
		args = append(args, q, q+string(utf8.MaxRune))
	}
	filter := pq.fileConditions(&args)
	sqlText := "SELECT " + columns
	index := pq.fileIndex()
	// Avoid scanning millions of unrelated FTS hits for a rare filter.
	// For broad filters prefer reading in result order over sorting every
	// matching file. A probe that fills its budget is never a result cap.
	small := false
	if component := fold(pq.PathMatch); utf8.RuneCountInString(component) >= 3 && !strings.ContainsAny(component, `/\`) {
		ids, err := x.pathCandidates(ctx, component, pq.PathMatch)
		if err != nil || len(ids) == 0 {
			return nil, err
		}
		if len(ids) <= 256 {
			small = true
			index = " NOT INDEXED"
			var params []string
			for _, id := range ids {
				params = append(params, bindArg(&args, id))
			}
			filter += " AND f.id IN (" + strings.Join(params, ",") + ")"
		}
	}
	if !small && index != "" && (q != "" || index == sizeIndex) {
		var count int
		var probeArgs []any
		probe := pq
		probe.PathMatch = ""
		where := probe.fileConditions(&probeArgs)
		err := x.reader.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM files f"+index+
			" WHERE 1"+where+" LIMIT 257)", probeArgs...).Scan(&count)
		if err != nil || count == 0 {
			return nil, err
		}
		small = count <= 256
	}
	if q == "" {
		if !small && (index == "" || index == sizeIndex) {
			index = recentIndex
		}
		if !pq.HasFilter {
			filter += " AND f.state!=0"
		}
		if pq.Kind == "" {
			filter += " AND f.kind!='folder'"
		}
		sqlText += " FROM files f" + index + ` CROSS JOIN parts p ON f.id=p.file
			WHERE p.source='name'` + filter + " ORDER BY f.modified DESC,f.path LIMIT 100"
	} else {
		if small {
			sqlText += " FROM files f" + index + " CROSS JOIN parts p ON p.file=f.id WHERE instr(p.folded,?1)>0" + filter
		} else {
			ids, err := x.lexicalIDs(ctx, q, filter, instant, &args)
			if err != nil {
				return nil, err
			}
			sqlText += " FROM parts p CROSS JOIN files f ON f.id=p.file WHERE p.id IN (" + ids + ")" + filter
		}
		sqlText += ` ORDER BY (p.source='name') DESC,(p.folded=?1) DESC,(f.state!=0) DESC,
			(p.folded>=?1 AND p.folded<?2) DESC,f.modified DESC,f.path,p.page,p.start,p.id LIMIT 500`
	}
	rows, err := x.reader.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	seen := map[location]bool{}
	for rows.Next() {
		h, err := readHit(rows)
		if err != nil {
			return nil, err
		}
		if !seen[h.loc()] {
			hits = append(hits, h)
			seen[h.loc()] = true
			if len(hits) == 100 {
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Supplement with full or initial Pinyin matches from all indexed names.
	if pq.Text != "" && len(hits) < 100 {
		if aq, ok := normalizeASCIIQuery(pq.Text); ok && len(aq) >= 2 {
			pyHits, err := x.pinyinFiles(ctx, pq, aq, seen, 100-len(hits), instant)
			if err != nil {
				return nil, err
			}
			hits = append(hits, pyHits...)
		}
	}
	x.rerankByFrecency(ctx, hits, q == "")
	return hits, nil
}

// A single path component must appear in a filename, a directory, a root
// or a legacy path with no indexed parents. Bound both names and descendants.
func (x *Index) pathCandidates(ctx context.Context, component, literal string) ([]int64, error) {
	rows, err := x.reader.QueryContext(ctx, `WITH names AS MATERIALIZED (
			SELECT n.id,n.path,n.kind FROM words CROSS JOIN parts s ON s.id=words.rowid
			CROSS JOIN files n ON n.id=s.file WHERE words MATCH ?1 AND s.source='name' LIMIT 257
		)
		SELECT id FROM names
		UNION ALL SELECT child.id FROM names d CROSS JOIN files child
			WHERE d.kind='folder' AND child.path>=d.path||?3 AND child.path<d.path||?4
		UNION ALL SELECT child.id FROM folders r CROSS JOIN files child ON child.root=r.path
			WHERE r.online=1 AND instr(kestray_lower(r.path),?2)>0
		UNION ALL SELECT id FROM files INDEXED BY detached_paths WHERE `+detachedPaths+` LIMIT 257`,
		phrase(component), literal, string(filepath.Separator), string(filepath.Separator+1))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (x *Index) lexicalIDs(ctx context.Context, q, filter string, instant bool, args *[]any) (string, error) {
	end := q + string(utf8.MaxRune)
	n := utf8.RuneCountInString(q)
	ids := `SELECT id FROM (SELECT id FROM parts INDEXED BY exact_name
		WHERE source='name' AND folded>=?1 AND folded<?2 LIMIT 96)`
	match := phrase(q)
	if n < 3 {
		limit := 64
		if instant {
			limit = 16
		}
		var err error
		match, err = x.shortTerms(ctx, q, end, limit)
		if err != nil {
			return "", err
		}
	}
	if instant {
		// Keep the first pass bounded even for a very common phrase.
		if n < 3 {
			ids += ` UNION ALL SELECT id FROM (
				SELECT p.id,p.folded FROM files f INDEXED BY recent_content CROSS JOIN parts p ON p.file=f.id
				WHERE f.state!=0 ORDER BY f.modified DESC,f.path LIMIT 160
			) WHERE instr(folded,?1)>0`
		}
		if match != "" {
			ids += " UNION ALL SELECT rowid FROM (SELECT rowid FROM words WHERE words MATCH " + bindArg(args, match) + " LIMIT 128)"
		}
		return ids, nil
	}
	ids += ` UNION ALL SELECT id FROM (
		SELECT p.id FROM parts p INDEXED BY exact_name CROSS JOIN files f ON f.id=p.file
		WHERE p.source='name' AND p.folded=?1` + filter + " LIMIT 100)"
	if n < 3 {
		// FTS trigrams cannot begin in the final two positions of a name.
		suffix := "substr(p.folded,-2)=?1"
		if n == 1 {
			ids += ` UNION ALL SELECT id FROM (
				SELECT p.id FROM parts p INDEXED BY last_one CROSS JOIN files f ON f.id=p.file
				WHERE p.source='name' AND substr(p.folded,-1)=?1` + filter + " LIMIT 256)"
			suffix = "substr(p.folded,-2)>=?1 AND substr(p.folded,-2)<?2"
		}
		ids += ` UNION ALL SELECT id FROM (
			SELECT p.id FROM parts p INDEXED BY last_two CROSS JOIN files f ON f.id=p.file
			WHERE p.source='name' AND ` + suffix + filter + ` LIMIT 256)
			UNION ALL SELECT id FROM (
				SELECT p.id FROM (
					SELECT f.id FROM files f INDEXED BY recent_body
					WHERE f.state!=0 AND f.kind NOT IN ('other','folder')` + filter + `
					ORDER BY f.modified DESC,f.path LIMIT 400
				) rf CROSS JOIN parts p INDEXED BY by_file ON p.file=rf.id
				WHERE p.source!='name' AND instr(p.folded,?1)>0 LIMIT 256)`
	}
	if match != "" {
		ref := bindArg(args, match)
		fts := ` UNION ALL SELECT id FROM (
			SELECT p.id FROM words CROSS JOIN parts p ON p.id=words.rowid CROSS JOIN files f ON f.id=p.file
			WHERE words MATCH ` + ref + filter
		// Reserve mid-filename hits even when thousands of page chunks match.
		if n >= 3 {
			ids += fts + " AND p.source='name' LIMIT 256)"
		}
		ids += fts + " LIMIT 2048)"
	}
	return ids, nil
}

func (x *Index) pinyinFiles(ctx context.Context, pq ParsedQuery, aq string, seen map[location]bool, need int, instant bool) ([]Hit, error) {
	args := []any{pinyinExpression(aq)}
	where := pq.fileConditions(&args)
	sqlText := "SELECT " + columns + ` FROM pinyin_terms CROSS JOIN files f ON f.id=pinyin_terms.rowid
		CROSS JOIN parts p ON p.file=f.id WHERE pinyin_terms MATCH ?1 AND p.source='name'` + where
	if instant {
		sqlText += " LIMIT 128"
	}
	rows, err := x.reader.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type ranked struct {
		hit  Hit
		rank int
	}
	var matched []ranked
	for rows.Next() {
		h, err := readHit(rows)
		if err != nil {
			return nil, err
		}
		if seen[h.loc()] || !pq.MatchHit(h) {
			continue
		}
		if r, _ := MatchPinyin(filepath.Base(h.Path), pq.Text); r >= 0 {
			seen[h.loc()] = true
			matched = append(matched, ranked{hit: h, rank: r})
			if len(matched) == 500 {
				break
			}
		}
	}
	if err := rows.Err(); err != nil || len(matched) == 0 {
		return nil, err
	}
	slices.SortStableFunc(matched, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(b.hit.Modified, a.hit.Modified))
	})
	if len(matched) > need {
		matched = matched[:need]
	}
	out := make([]Hit, len(matched))
	for i, m := range matched {
		out[i] = m.hit
	}
	return out, nil
}

type location struct {
	path  string
	page  int
	start int64
	timed bool
}

func (h Hit) timed() bool {
	switch h.Source {
	case "frame", "frame_ocr", "transcript", "subtitle", "clip":
		return true
	}
	return false
}

// A timed hit at zero is distinct from a filename. OCR, captions, voice
// and visuals pointing to the same instant share one result.
func (h Hit) loc() location { return location{h.Path, h.Page, h.Start, h.timed()} }

// A speech detector can pad an utterance a fraction of a second before
// the corresponding audio window. Keep the higher-ranked one, while
// retaining different utterances and adjacent clips.
func overlapsAudio(h Hit, hits []Hit) bool {
	if h.Source != "clip" && h.Source != "transcript" {
		return false
	}
	for _, prev := range hits {
		if h.Path != prev.Path || h.Source == prev.Source || (prev.Source != "clip" && prev.Source != "transcript") {
			continue
		}
		delta := h.Start - prev.Start
		overlap := min(h.End, prev.End) - max(h.Start, prev.Start)
		if delta >= -500 && delta <= 500 && overlap > 0 && overlap*5 >= 4*min(h.End-h.Start, prev.End-prev.Start) {
			return true
		}
	}
	return false
}

// MergeRelated always preserves lexical ordering, independent of which
// asynchronous search finishes first. Never mutate a slice held by the UI.
func MergeRelated(exact, semantic []Hit) []Hit {
	if len(semantic) == 0 {
		return exact
	}
	seen := make(map[location]bool, len(exact)+12)
	for _, h := range exact {
		seen[h.loc()] = true
	}
	out := slices.Clone(exact)
	for _, h := range semantic {
		if !h.Semantic || seen[h.loc()] || overlapsAudio(h, out) {
			continue
		}
		seen[h.loc()] = true
		out = append(out, h)
		if len(out) >= len(exact)+12 {
			break
		}
	}
	return out
}

type vectorMatch struct {
	id    int64
	score float32
}

// Restrict the vector scan before picking its best candidates. Otherwise
// high-scoring unrelated files can crowd all filtered results out of the top K.
func (x *Index) matchingVectorIDs(ctx context.Context, pq ParsedQuery) (map[int64]bool, error) {
	args := []any{embedding.ModelID}
	where := pq.fileConditions(&args)
	index := pq.fileIndex()
	if index == "" {
		index = " INDEXED BY previous_model"
	}
	rows, err := x.reader.QueryContext(ctx, "SELECT p.id FROM files f"+index+
		` CROSS JOIN parts p ON p.file=f.id CROSS JOIN vectors v ON v.part=p.id
		WHERE f.model!='' AND f.model=?1`+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	allowed := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		allowed[id] = true
	}
	return allowed, rows.Err()
}

func (x *Index) Related(ctx context.Context, encoder Encoder, query, kind string, exact []Hit) ([]Hit, error) {
	pq := ParseQuery(query, kind, time.Now())
	if pq.Conflict || pq.Kind == App || pq.Kind == Command || pq.Kind == Calc || strings.TrimSpace(pq.Text) == "" {
		return exact, nil
	}
	kind = pq.Kind
	// Bound the pass even if new vectors keep arriving in the background.
	var until int64
	if err := x.reader.QueryRowContext(ctx, "SELECT coalesce(max(part),0) FROM vectors").Scan(&until); err != nil || until == 0 {
		return exact, err
	}
	var allowed map[int64]bool
	if pq.HasFilePredicates() {
		var err error
		allowed, err = x.matchingVectorIDs(ctx, pq)
		if err != nil || len(allowed) == 0 {
			return exact, err
		}
	}
	v, err := x.queries.embed(ctx, encoder, pq.Text)
	if err != nil {
		return exact, err
	}
	candIDs, err := x.filteredCandidates(ctx, &v, kind, until, 256, allowed)
	if err != nil || len(candIDs) == 0 {
		return exact, err
	}
	// Revalidate current visibility and compute exact float32 cosine on the
	// top quantized candidates in a single SQLite round-trip.
	args := make([]any, 0, len(candIDs)+2)
	args = append(args, embedding.ModelID, kind)
	for _, id := range candIDs {
		args = append(args, id)
	}
	ids := strings.TrimSuffix(strings.Repeat("?,", len(candIDs)), ",")
	rows, err := x.reader.QueryContext(ctx, "SELECT "+columns+`,v.value FROM parts p
		CROSS JOIN files f ON p.file=f.id CROSS JOIN vectors v ON v.part=p.id
		WHERE f.model=?1 AND (?2='' OR f.kind=?2) AND f.root IN (SELECT path FROM folders WHERE online=1)
		AND p.id IN (`+ids+`)`, args...)
	if err != nil {
		return exact, err
	}
	defer rows.Close()
	const candidates = 64
	top := make([]vectorMatch, 0, candidates+1)
	found := make(map[int64]Hit, len(candIDs))
	hasPred := pq.HasFilePredicates()
	for rows.Next() {
		var h Hit
		var blob sql.RawBytes
		if err := rows.Scan(&h.ID, &h.Path, &h.Kind, &h.Size, &h.Modified, &h.Problem, &h.Source, &h.Page, &h.Start, &h.End, &h.Body, &blob); err != nil {
			return exact, err
		}
		if hasPred && !pq.MatchHit(h) {
			continue
		}
		score := cosine(blob, &v)
		if score < 0.65 || (len(top) == candidates && score <= top[len(top)-1].score) {
			continue
		}
		found[h.ID] = h
		i, _ := slices.BinarySearchFunc(top, score, func(m vectorMatch, s float32) int { return cmp.Compare(s, m.score) })
		top = slices.Insert(top, i, vectorMatch{h.ID, score})
		if len(top) > candidates {
			top = top[:candidates]
		}
	}
	if err := rows.Err(); err != nil || len(top) == 0 {
		return exact, err
	}
	semantic := make([]Hit, 0, len(top))
	for _, m := range top {
		if m.score < top[0].score-0.08 {
			break
		}
		if h, ok := found[m.id]; ok {
			h.Score, h.Semantic = m.score, true
			semantic = append(semantic, h)
		}
	}
	return MergeRelated(exact, semantic), nil
}

// SearchImage finds visually or semantically similar indexed images, video
// frames, and multimodal documents for a query image, optionally narrowed by
// inline filter syntax (e.g. "video:", "in:Design", "7d") and text hints.
func (x *Index) SearchImage(ctx context.Context, encoder Encoder, imageData []byte, query, kind string) ([]Hit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	normalized, mime, err := PrepareQueryImage(imageData)
	if err != nil {
		return nil, err
	}
	pq := ParseQuery(query, kind, time.Now())
	if pq.Conflict || pq.Kind == App || pq.Kind == Command || pq.Kind == Calc {
		return nil, nil
	}
	kind = pq.Kind

	var until int64
	if err := x.reader.QueryRowContext(ctx, "SELECT coalesce(max(part),0) FROM vectors").Scan(&until); err != nil || until == 0 {
		return nil, err
	}
	var allowed map[int64]bool
	if pq.HasFilePredicates() {
		allowed, err = x.matchingVectorIDs(ctx, pq)
		if err != nil || len(allowed) == 0 {
			return nil, err
		}
	}

	v, err := x.imageQueries.embed(ctx, encoder, mime, normalized)
	if err != nil {
		return nil, err
	}
	if textHint := strings.TrimSpace(pq.Text); textHint != "" {
		vt, tErr := x.queries.embed(ctx, encoder, textHint)
		if tErr == nil {
			var norm float64
			for i := range v {
				blended := 0.70*float64(v[i]) + 0.30*float64(vt[i])
				v[i] = float32(blended)
				norm += blended * blended
			}
			if norm > 0 && !math.IsNaN(norm) && !math.IsInf(norm, 0) {
				scale := math.Sqrt(norm)
				for i := range v {
					v[i] = float32(float64(v[i]) / scale)
				}
			}
		}
	}

	candIDs, err := x.filteredCandidates(ctx, &v, kind, until, 256, allowed)
	if err != nil || len(candIDs) == 0 {
		return nil, err
	}
	args := make([]any, 0, len(candIDs)+2)
	args = append(args, embedding.ModelID, kind)
	for _, id := range candIDs {
		args = append(args, id)
	}
	ids := strings.TrimSuffix(strings.Repeat("?,", len(candIDs)), ",")
	rows, err := x.reader.QueryContext(ctx, "SELECT "+columns+`,v.value FROM parts p
		CROSS JOIN files f ON p.file=f.id CROSS JOIN vectors v ON v.part=p.id
		WHERE f.model=?1 AND (?2='' OR f.kind=?2) AND f.root IN (SELECT path FROM folders WHERE online=1)
		AND p.id IN (`+ids+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	const candidates = 64
	top := make([]vectorMatch, 0, candidates+1)
	found := make(map[int64]Hit, len(candIDs))
	hasPred := pq.HasFilePredicates()
	for rows.Next() {
		var h Hit
		var blob sql.RawBytes
		if err := rows.Scan(&h.ID, &h.Path, &h.Kind, &h.Size, &h.Modified, &h.Problem, &h.Source, &h.Page, &h.Start, &h.End, &h.Body, &blob); err != nil {
			return nil, err
		}
		if hasPred && !pq.MatchHit(h) {
			continue
		}
		score := cosine(blob, &v)
		if score < 0.40 || (len(top) == candidates && score <= top[len(top)-1].score) {
			continue
		}
		found[h.ID] = h
		i, _ := slices.BinarySearchFunc(top, score, func(m vectorMatch, s float32) int { return cmp.Compare(s, m.score) })
		top = slices.Insert(top, i, vectorMatch{h.ID, score})
		if len(top) > candidates {
			top = top[:candidates]
		}
	}
	if err := rows.Err(); err != nil || len(top) == 0 {
		return nil, err
	}

	seen := make(map[location]bool, 24)
	out := make([]Hit, 0, min(24, len(top)))
	for _, m := range top {
		if m.score < top[0].score-0.18 {
			break
		}
		h, ok := found[m.id]
		if !ok || seen[h.loc()] || overlapsAudio(h, out) {
			continue
		}
		seen[h.loc()] = true
		h.Score, h.Semantic = m.score, true
		out = append(out, h)
		if len(out) >= 24 {
			break
		}
	}
	return out, nil
}
