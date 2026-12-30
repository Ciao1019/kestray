package search

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"kestray/internal/i18n"
)

// OpenReadOnly opens an existing Kestray SQLite catalog strictly in read-only,
// query_only mode so CLI commands and MCP servers can query concurrently with
// the running desktop app without acquiring any SQLite write lock.
func OpenReadOnly(dir string) (*Index, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New(i18n.T("未指定索引目录"))
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	dbFile := filepath.Join(abs, "index.sqlite")
	info, err := os.Stat(dbFile)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New(i18n.T("未找到本机索引库 (") + dbFile + i18n.T(")，请先启动 Kestray 桌面端完成初始化"))
	}

	slash := filepath.ToSlash(dbFile)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	uri := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)",
	}
	reader, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	reader.SetMaxOpenConns(3)
	reader.SetMaxIdleConns(3)

	x := &Index{reader: reader, private: abs}
	drives, err := x.Drives(context.Background())
	if err != nil {
		_ = reader.Close()
		return nil, errors.New(i18n.T("无法读取索引库，请确认 Kestray 索引版本兼容: ") + err.Error())
	}
	roots := make([]string, len(drives))
	for i, d := range drives {
		roots[i] = d.Path
	}
	x.activeRoots.Store(&roots)
	return x, nil
}

// ReadTotals returns durable catalog counters using only the read-only SQLite
// connection (omitting transient per-session retry tables held by a writer).
func (x *Index) ReadTotals(ctx context.Context) (Totals, error) {
	var t Totals
	src := x.reader
	if src == nil {
		src = x.db
	}
	err := src.QueryRowContext(ctx, `WITH online AS (SELECT * FROM folders WHERE online=1)
		SELECT * FROM (
			SELECT coalesce(sum(entries),0),coalesce(sum(texts),0),coalesce(sum(texts-pending),0),
				coalesce(sum(eligible),0),coalesce(sum(encoded),0),coalesce(sum(refining),0),
				coalesce(sum(audio),0),coalesce(sum(videos),0),coalesce(sum(pending_speech),0),
				coalesce(sum(pending_screen),0),coalesce(sum(spoken),0) FROM online
		) CROSS JOIN (
			SELECT count(*) FROM media_work w INDEXED BY pending_media
			WHERE w.todo!=0 AND (w.todo & 4)!=0 AND w.root IN (SELECT path FROM online)
		)`).
		Scan(&t.Entries, &t.Texts, &t.Read, &t.Eligible, &t.Encoded, &t.Refining,
			&t.Audio, &t.Videos, &t.PendingSpeech, &t.PendingScreen, &t.Spoken,
			&t.PendingVideoSpeech)
	return t, err
}

// ReadFileParts returns indexed content chunks (document text, PDF/slide/sheet
// pages, OCR text, audio transcripts, and video subtitles) for a specific file
// path using only the read-only SQLite connection.
func (x *Index) ReadFileParts(ctx context.Context, filePath string, page int, startMS, endMS int64, limit int) ([]Hit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cleanPath := filepath.Clean(filePath)
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)

	args := []any{cleanPath}
	cond := " AND p.source!='name' AND p.body!=''"
	if page > 0 {
		cond += " AND p.page=" + bindArg(&args, page)
	}
	if endMS > 0 {
		cond += " AND p.end>=" + bindArg(&args, max(int64(0), startMS)) + " AND p.start<=" + bindArg(&args, endMS)
	} else if startMS > 0 {
		cond += " AND p.end>=" + bindArg(&args, startMS)
	}
	args = append(args, limit)

	sqlText := "SELECT " + columns + ` FROM files f CROSS JOIN parts p ON p.file=f.id
		WHERE f.path=?1` + onlineFile + cond + " ORDER BY p.page,p.start,p.id LIMIT ?" + itoaArg(len(args))
	rows, err := x.reader.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		h, err := readHit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func itoaArg(n int) string {
	const digits = "0123456789"
	if n < 10 {
		return string(digits[n])
	}
	if n < 100 {
		return string([]byte{digits[n/10], digits[n%10]})
	}
	return string([]byte{digits[n/100], digits[(n/10)%10], digits[n%10]})
}
