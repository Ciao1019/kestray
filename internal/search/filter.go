package search

import (
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"kestray/internal/extract"
)

const (
	App     = "app"
	Calc    = "calc"
	Command = "command"
)

// ParsedQuery holds structured filter predicates extracted from an inline
// search string alongside the remaining literal/semantic query text.
type ParsedQuery struct {
	Text       string
	Kind       string
	Exts       []string
	PathMatch  string
	MinBytes   int64
	MaxBytes   int64
	MinStrict  bool
	MaxStrict  bool
	HasMin     bool
	HasMax     bool
	AfterNano  int64
	BeforeNano int64
	HasFilter  bool
	Conflict   bool
}

var kindAliases = map[string]string{
	"app":      App,
	"apps":     App,
	"应用":       App,
	"cmd":      Command,
	"command":  Command,
	"命令":       Command,
	"doc":      extract.Document,
	"docs":     extract.Document,
	"document": extract.Document,
	"文档":       extract.Document,
	"pdf":      extract.PDF,
	"img":      extract.Image,
	"image":    extract.Image,
	"pic":      extract.Image,
	"photo":    extract.Image,
	"图片":       extract.Image,
	"audio":    extract.Audio,
	"music":    extract.Audio,
	"voice":    extract.Audio,
	"音频":       extract.Audio,
	"语音":       extract.Audio,
	"video":    extract.Video,
	"movie":    extract.Video,
	"视频":       extract.Video,
	"folder":   Directory,
	"dir":      Directory,
	"文件夹":      Directory,
	"目录":       Directory,
}

// StripQueryFilters returns only the free-text portion of raw with inline
// filter tokens (.pdf, audio:, today, >10mb, in:Downloads) removed.
func StripQueryFilters(raw string) string {
	return ParseQuery(raw, "", time.Now()).Text
}

// ParseQuery extracts inline filter syntax while keeping ordinary natural
// language and math expressions intact.
func ParseQuery(raw, uiKind string, now time.Time) ParsedQuery {
	pq := ParsedQuery{Kind: uiKind}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return pq
	}
	// Keep explicit "=" calculator formulas untouched.
	if strings.HasPrefix(trimmed, "=") {
		pq.Text = trimmed
		return pq
	}

	fields := strings.Fields(trimmed)
	var kept []string
	var inlineKind string
	applyKind := func(k string) {
		pq.HasFilter = true
		if inlineKind != "" && inlineKind != k {
			pq.Conflict = true
		}
		inlineKind = k
	}
	applyTime := func(token string) bool {
		from, until, ok := parseTimeKeyword(token, now)
		if ok {
			pq.HasFilter = true
			pq.AfterNano = max(pq.AfterNano, from)
			if until != 0 && (pq.BeforeNano == 0 || until < pq.BeforeNano) {
				pq.BeforeNano = until
			}
		}
		return ok
	}

	for i := 0; i < len(fields); i++ {
		tok := fields[i]
		lower := strings.ToLower(tok)

		// 1. Standalone or prefixed kind filter: "audio:", "pdf:合同", "应用:微信"
		if idx := strings.IndexAny(tok, ":："); idx > 0 {
			var prefix, rest string
			if strings.ContainsRune(tok[:idx+1], ':') {
				prefix = strings.ToLower(tok[:idx])
				rest = tok[idx+1:]
			} else {
				// Full-width colon "：" (3 bytes in UTF-8)
				fullIdx := strings.Index(tok, "：")
				if fullIdx > 0 {
					prefix = strings.ToLower(tok[:fullIdx])
					rest = tok[fullIdx+len("："):]
				}
			}
			if k, ok := kindAliases[prefix]; ok {
				applyKind(k)
				if rest != "" {
					kept = append(kept, rest)
				}
				continue
			}
			switch prefix {
			case "ext", "type", "后缀":
				if exts := parseExtList(rest); len(exts) > 0 {
					pq.HasFilter = true
					for _, e := range exts {
						if !slices.Contains(pq.Exts, e) {
							pq.Exts = append(pq.Exts, e)
						}
					}
					continue
				}
			case "in", "path", "位置":
				if rest != "" {
					pq.HasFilter = true
					pq.PathMatch = strings.ToLower(rest)
					continue
				}
			case "date", "time", "时间":
				if applyTime(strings.ToLower(rest)) {
					continue
				}
			}
		}

		// 2. Bare dot extension token: ".pdf", ".flac", ".mp3", ".docx", ".xlsx"
		// (only recognized file extensions so dotfiles like ".hidden" or ".zshrc" search literally;
		// arbitrary custom extensions can always use "ext:foo").
		if isBareDotExt(lower) {
			pq.HasFilter = true
			if !slices.Contains(pq.Exts, lower) {
				pq.Exts = append(pq.Exts, lower)
			}
			continue
		}

		// 3. Time window keywords: "today", "今天", "yesterday", "昨天", "7d", "30d"
		// "today"/"今天"/"yesterday"/"昨天"/"本周"/"本月" work anywhere; "7d"/"30d"/"week"/"month"
		// also work as quick date filters.
		if applyTime(lower) {
			continue
		}

		// 4. Size comparison token: ">10mb", "<500kb", ">=1gb"
		if op, bytesVal, strict, ok := parseSizeFilter(lower); ok {
			pq.HasFilter = true
			if op == '>' {
				pq.HasMin = true
				if bytesVal > pq.MinBytes || (bytesVal == pq.MinBytes && strict) {
					pq.MinBytes, pq.MinStrict = bytesVal, strict
				}
			} else if !pq.HasMax || bytesVal < pq.MaxBytes || (bytesVal == pq.MaxBytes && strict) {
				pq.MaxBytes, pq.MaxStrict, pq.HasMax = bytesVal, strict, true
			}
			continue
		}

		kept = append(kept, tok)
	}

	if inlineKind != "" {
		if uiKind != "" && uiKind != inlineKind {
			pq.Conflict = true
		} else {
			pq.Kind = inlineKind
		}
	}
	pq.Text = strings.Join(kept, " ")
	if pq.HasMax && (pq.MinBytes > pq.MaxBytes || pq.MinBytes == pq.MaxBytes && (pq.MinStrict || pq.MaxStrict)) ||
		pq.BeforeNano != 0 && pq.AfterNano >= pq.BeforeNano {
		pq.Conflict = true
	}
	return pq
}

var extraDotExts = map[string]bool{
	".xlsx": true, ".xls": true, ".pptx": true, ".ppt": true, ".key": true, ".numbers": true, ".pages": true,
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true, ".bz2": true, ".xz": true,
	".dmg": true, ".pkg": true, ".iso": true, ".exe": true, ".msi": true, ".apk": true, ".ipa": true,
	".epub": true, ".mobi": true, ".srt": true, ".vtt": true, ".ass": true, ".ssa": true, ".lrc": true,
}

func isBareDotExt(lower string) bool {
	if !isDotExtToken(lower) {
		return false
	}
	if extraDotExts[lower] {
		return true
	}
	return extract.Kind("sample"+lower) != extract.Other
}

func isDotExtToken(lower string) bool {
	if len(lower) < 3 || len(lower) > 8 || lower[0] != '.' {
		return false
	}
	ext := lower[1:]
	// Must start with an ASCII letter so ".5" is never treated as an extension.
	if ext[0] < 'a' || ext[0] > 'z' {
		return false
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func parseExtList(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(strings.ToLower(raw), ",") {
		part = strings.TrimSpace(strings.TrimPrefix(part, "."))
		if part == "" {
			continue
		}
		dot := "." + part
		if isDotExtToken(dot) {
			out = append(out, dot)
		}
	}
	return out
}

func parseTimeKeyword(lower string, now time.Time) (int64, int64, bool) {
	loc := now.Location()
	y, m, d := now.In(loc).Date()
	startOfToday := time.Date(y, m, d, 0, 0, 0, 0, loc)
	switch lower {
	case "today", "今天":
		return startOfToday.UnixNano(), startOfToday.AddDate(0, 0, 1).UnixNano(), true
	case "yesterday", "昨天":
		return startOfToday.AddDate(0, 0, -1).UnixNano(), startOfToday.UnixNano(), true
	case "week", "本周":
		monday := startOfToday.AddDate(0, 0, -(int(now.Weekday())+6)%7)
		return monday.UnixNano(), monday.AddDate(0, 0, 7).UnixNano(), true
	case "month", "本月":
		first := time.Date(y, m, 1, 0, 0, 0, 0, loc)
		return first.UnixNano(), first.AddDate(0, 1, 0).UnixNano(), true
	case "7d", "近7天":
		return now.Add(-7 * 24 * time.Hour).UnixNano(), now.UnixNano() + 1, true
	case "30d", "近30天":
		return now.Add(-30 * 24 * time.Hour).UnixNano(), now.UnixNano() + 1, true
	}
	return 0, 0, false
}

func parseSizeFilter(lower string) (op byte, bytesVal int64, strict bool, ok bool) {
	if len(lower) < 3 || (lower[0] != '>' && lower[0] != '<') {
		return 0, 0, false, false
	}
	op = lower[0]
	rest, inclusive := strings.CutPrefix(lower[1:], "=")
	unitIdx := -1
	for i, r := range rest {
		if unicode.IsLetter(r) {
			unitIdx = i
			break
		}
	}
	if unitIdx <= 0 {
		return 0, 0, false, false
	}
	num, err := strconv.ParseFloat(rest[:unitIdx], 64)
	if err != nil || num < 0 {
		return 0, 0, false, false
	}
	var mult float64
	switch rest[unitIdx:] {
	case "b":
		mult = 1
	case "k", "kb":
		mult = 1024
	case "m", "mb":
		mult = 1024 * 1024
	case "g", "gb":
		mult = 1024 * 1024 * 1024
	default:
		return 0, 0, false, false
	}
	n := num * mult
	if n >= 1<<63 {
		return 0, 0, false, false
	}
	if n != math.Trunc(n) {
		// Sizes are whole bytes. For a fractional threshold both forms agree.
		return op, int64(n), op == '>', true
	}
	return op, int64(n), !inclusive, true
}

func (pq ParsedQuery) HasFilePredicates() bool {
	return len(pq.Exts) > 0 || pq.PathMatch != "" || pq.HasMin || pq.MinBytes > 0 || pq.MinStrict || pq.HasMax || pq.AfterNano != 0 || pq.BeforeNano != 0
}

func (pq ParsedQuery) MatchHit(h Hit) bool {
	if pq.Conflict {
		return false
	}
	if pq.Kind != "" && h.Kind != pq.Kind {
		return false
	}
	if len(pq.Exts) > 0 {
		ext := strings.ToLower(filepath.Ext(h.Path))
		if !slices.Contains(pq.Exts, ext) {
			return false
		}
	}
	if pq.PathMatch != "" && !strings.Contains(strings.ToLower(h.Path), pq.PathMatch) {
		return false
	}
	if h.Size < pq.MinBytes || pq.MinStrict && h.Size == pq.MinBytes {
		return false
	}
	if pq.HasMax && (h.Size > pq.MaxBytes || pq.MaxStrict && h.Size == pq.MaxBytes) {
		return false
	}
	if pq.AfterNano != 0 && h.Modified < pq.AfterNano || pq.BeforeNano != 0 && h.Modified >= pq.BeforeNano {
		return false
	}
	return true
}

// Bind values once so the same predicates can be reused inside every
// candidate query, before its LIMIT, and again for final visibility.
func bindArg(args *[]any, value any) string {
	*args = append(*args, value)
	return "?" + strconv.Itoa(len(*args))
}

const (
	onlineFile  = " AND f.root IN (SELECT path FROM folders WHERE online=1)"
	sizeIndex   = " INDEXED BY by_bytes"
	recentIndex = " INDEXED BY recent_content"
)

func (pq ParsedQuery) fileConditions(args *[]any) string {
	sql := onlineFile
	if pq.Kind != "" {
		sql += " AND f.kind=" + bindArg(args, pq.Kind)
	}
	if len(pq.Exts) > 0 {
		var names []string
		for _, ext := range pq.Exts {
			names = append(names, bindArg(args, ext))
		}
		sql += " AND f.ext!='' AND f.ext IN (" + strings.Join(names, ",") + ")"
	}
	if pq.AfterNano != 0 {
		sql += " AND f.modified>=" + bindArg(args, pq.AfterNano)
	}
	if pq.BeforeNano != 0 {
		sql += " AND f.modified<" + bindArg(args, pq.BeforeNano)
	}
	if pq.MinStrict {
		sql += " AND f.bytes>" + bindArg(args, pq.MinBytes)
	} else if pq.MinBytes > 0 {
		sql += " AND f.bytes>=" + bindArg(args, pq.MinBytes)
	}
	if pq.HasMax {
		op := "<="
		if pq.MaxStrict {
			op = "<"
		}
		sql += " AND f.bytes" + op + bindArg(args, pq.MaxBytes)
	}
	if pq.PathMatch != "" {
		sql += " AND instr(kestray_lower(f.path)," + bindArg(args, pq.PathMatch) + ")>0"
	}
	return sql
}

func (pq ParsedQuery) fileIndex() string {
	switch {
	case len(pq.Exts) > 0:
		return " INDEXED BY by_ext"
	case pq.Kind != "":
		return " INDEXED BY recent_by_kind"
	case pq.MinStrict || pq.MinBytes > 0 || pq.HasMax:
		return sizeIndex
	case pq.AfterNano != 0 || pq.BeforeNano != 0:
		return recentIndex
	}
	return ""
}
