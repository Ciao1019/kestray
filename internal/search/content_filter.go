package search

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ExtRule skips content indexing for files matching Ext when MaxBytes is zero
// (all sizes) or when the file size strictly exceeds MaxBytes.
type ExtRule struct {
	Ext      string
	MaxBytes int64
}

const (
	FilterModeExclude = "exclude"
	FilterModeInclude = "include"
)

// ContentFilter restricts full-text, OCR, media transcription, and semantic
// indexing while keeping matching files searchable by filename.
type ContentFilter struct {
	Mode        string
	Rules       []ExtRule
	IncludeExts []string
	MaxBytes    int64
}

func (f ContentFilter) EffectiveMode() string {
	if strings.EqualFold(strings.TrimSpace(f.Mode), FilterModeInclude) {
		return FilterModeInclude
	}
	return FilterModeExclude
}

func parsePositiveByteSize(raw string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.Join(strings.Fields(s), "")
	unitIdx := -1
	for i, r := range s {
		if unicode.IsLetter(r) {
			unitIdx = i
			break
		}
	}
	if unitIdx <= 0 {
		return 0, errors.New("大小格式无效")
	}
	num, err := strconv.ParseFloat(s[:unitIdx], 64)
	if err != nil || math.IsNaN(num) || math.IsInf(num, 0) || num <= 0 {
		return 0, errors.New("大小格式无效")
	}
	var mult float64
	switch s[unitIdx:] {
	case "b":
		mult = 1
	case "k", "kb":
		mult = 1024
	case "m", "mb":
		mult = 1024 * 1024
	case "g", "gb":
		mult = 1024 * 1024 * 1024
	default:
		return 0, errors.New("大小单位无效")
	}
	n := num * mult
	if n >= 1<<63 || n < 1 {
		return 0, errors.New("大小超出有效范围")
	}
	return int64(math.Round(n)), nil
}

// ParseSizeLimit parses a global max file size limit such as "50MB" or "500KB".
// Empty, "0", "none", "无", and "不限" mean no extra global limit (0).
func ParseSizeLimit(raw string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "0", "none", "无", "不限":
		return 0, nil
	}
	val, err := parsePositiveByteSize(s)
	if err != nil {
		return 0, errors.New("单文件大小上限格式无效，请填写如 50MB、500KB 或留空")
	}
	return val, nil
}

func normalizeFilterExt(raw string) (string, bool) {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "."))
	if len(ext) < 1 || len(ext) > 15 {
		return "", false
	}
	if ext[0] < 'a' || ext[0] > 'z' {
		return "", false
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return "", false
		}
	}
	return "." + ext, true
}

func splitExtRuleTokens(raw string) []string {
	// Normalize full-width separators and spaces around ">" so inputs like
	// ".json > 500MB, .csv" tokenize cleanly into [".json>500MB", ".csv"].
	replacer := strings.NewReplacer("，", ",", "；", ";", "＞", ">")
	s := replacer.Replace(raw)
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	})
	var tokens []string
	for _, p := range parts {
		if p == ">" {
			if len(tokens) > 0 {
				tokens[len(tokens)-1] += ">"
				continue
			}
		} else if strings.HasPrefix(p, ">") && len(tokens) > 0 && !strings.Contains(tokens[len(tokens)-1], ">") {
			tokens[len(tokens)-1] += p
			continue
		} else if len(tokens) > 0 && strings.HasSuffix(tokens[len(tokens)-1], ">") {
			tokens[len(tokens)-1] += p
			continue
		}
		tokens = append(tokens, p)
	}
	return tokens
}

// ParseExtRules parses comma/space-separated extension exclusion rules such as
// ".json, .csv, .pdf>50MB". Rules are deduplicated and sorted by extension.
func ParseExtRules(raw string) ([]ExtRule, error) {
	tokens := splitExtRuleTokens(raw)
	if len(tokens) == 0 {
		return nil, nil
	}
	merged := make(map[string]int64, len(tokens))
	for _, tok := range tokens {
		extPart, sizePart, hasSize := strings.Cut(tok, ">")
		ext, ok := normalizeFilterExt(extPart)
		if !ok {
			return nil, fmt.Errorf("文件类型过滤规则无效：%s（示例：.json, .csv, .pdf>50MB）", tok)
		}
		var maxBytes int64
		if hasSize {
			if strings.TrimSpace(sizePart) == "" {
				return nil, fmt.Errorf("文件类型过滤规则无效：%s（示例：.json, .csv, .pdf>50MB）", tok)
			}
			var err error
			maxBytes, err = parsePositiveByteSize(sizePart)
			if err != nil {
				return nil, fmt.Errorf("文件类型过滤规则无效：%s（示例：.json, .csv, .pdf>50MB）", tok)
			}
		}
		if prev, exists := merged[ext]; exists {
			if prev == 0 || maxBytes == 0 {
				merged[ext] = 0
			} else if maxBytes < prev {
				merged[ext] = maxBytes
			}
		} else {
			merged[ext] = maxBytes
		}
	}
	rules := make([]ExtRule, 0, len(merged))
	for ext, maxBytes := range merged {
		rules = append(rules, ExtRule{Ext: ext, MaxBytes: maxBytes})
	}
	slices.SortFunc(rules, func(a, b ExtRule) int {
		return cmp.Compare(a.Ext, b.Ext)
	})
	return rules, nil
}

// FormatSizeLimit formats a byte threshold back into a compact user-facing string.
func FormatSizeLimit(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	const (
		kb = 1 << 10
		mb = 1 << 20
		gb = 1 << 30
	)
	switch {
	case bytes%gb == 0:
		return strconv.FormatInt(bytes/gb, 10) + "GB"
	case bytes%mb == 0:
		return strconv.FormatInt(bytes/mb, 10) + "MB"
	case bytes%kb == 0:
		return strconv.FormatInt(bytes/kb, 10) + "KB"
	default:
		return strconv.FormatInt(bytes, 10) + "B"
	}
}

// FormatExtRules formats normalized extension rules for display and storage.
func FormatExtRules(rules []ExtRule) string {
	if len(rules) == 0 {
		return ""
	}
	parts := make([]string, len(rules))
	for i, r := range rules {
		if r.MaxBytes > 0 {
			parts[i] = r.Ext + ">" + FormatSizeLimit(r.MaxBytes)
		} else {
			parts[i] = r.Ext
		}
	}
	return strings.Join(parts, ", ")
}

// ParseIncludeExts parses comma/space-separated extensions for whitelist mode.
// Extensions are normalized with a leading dot, deduplicated, and sorted.
func ParseIncludeExts(raw string) ([]string, error) {
	replacer := strings.NewReplacer("，", ",", "；", ";")
	s := replacer.Replace(raw)
	tokens := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	})
	if len(tokens) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		ext, ok := normalizeFilterExt(tok)
		if !ok {
			return nil, fmt.Errorf("文件类型扩展名无效：%s（示例：.docx, .xlsx, .pptx）", tok)
		}
		if !seen[ext] {
			seen[ext] = true
			out = append(out, ext)
		}
	}
	slices.Sort(out)
	return out, nil
}

// FormatIncludeExts formats normalized include extensions for display and storage.
func FormatIncludeExts(exts []string) string {
	if len(exts) == 0 {
		return ""
	}
	return strings.Join(exts, ", ")
}

func (f ContentFilter) Normalized() ContentFilter {
	var out ContentFilter
	if f.EffectiveMode() == FilterModeInclude {
		out.Mode = FilterModeInclude
	}
	if f.MaxBytes > 0 {
		out.MaxBytes = f.MaxBytes
	}
	if len(f.IncludeExts) > 0 {
		seen := make(map[string]bool, len(f.IncludeExts))
		for _, raw := range f.IncludeExts {
			ext, ok := normalizeFilterExt(raw)
			if !ok || seen[ext] {
				continue
			}
			seen[ext] = true
			out.IncludeExts = append(out.IncludeExts, ext)
		}
		slices.Sort(out.IncludeExts)
	}
	if len(f.Rules) == 0 {
		return out
	}
	merged := make(map[string]int64, len(f.Rules))
	for _, r := range f.Rules {
		ext, ok := normalizeFilterExt(r.Ext)
		if !ok {
			continue
		}
		limit := r.MaxBytes
		if limit < 0 {
			limit = 0
		}
		if prev, exists := merged[ext]; exists {
			if prev == 0 || limit == 0 {
				merged[ext] = 0
			} else if limit < prev {
				merged[ext] = limit
			}
		} else {
			merged[ext] = limit
		}
	}
	if len(merged) == 0 {
		return out
	}
	out.Rules = make([]ExtRule, 0, len(merged))
	for ext, limit := range merged {
		out.Rules = append(out.Rules, ExtRule{Ext: ext, MaxBytes: limit})
	}
	slices.SortFunc(out.Rules, func(a, b ExtRule) int {
		return cmp.Compare(a.Ext, b.Ext)
	})
	return out
}

func (f ContentFilter) IsZero() bool {
	return f.EffectiveMode() == FilterModeExclude && f.MaxBytes <= 0 && len(f.Rules) == 0
}

func (f ContentFilter) Equal(other ContentFilter) bool {
	a := f.Normalized()
	b := other.Normalized()
	if a.Mode != b.Mode || a.MaxBytes != b.MaxBytes {
		return false
	}
	if a.EffectiveMode() == FilterModeInclude {
		return slices.Equal(a.IncludeExts, b.IncludeExts)
	}
	return slices.Equal(a.Rules, b.Rules)
}

func (f ContentFilter) Excludes(path string, size int64) bool {
	if f.MaxBytes > 0 && size > f.MaxBytes {
		return true
	}
	if f.EffectiveMode() == FilterModeInclude {
		ext := strings.ToLower(filepath.Ext(path))
		return !slices.Contains(f.IncludeExts, ext)
	}
	if len(f.Rules) > 0 {
		ext := strings.ToLower(filepath.Ext(path))
		for _, r := range f.Rules {
			if r.Ext == ext {
				return r.MaxBytes == 0 || size > r.MaxBytes
			}
		}
	}
	return false
}

func writeContentFilter(ctx context.Context, tx *sql.Tx, filter ContentFilter) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('content_filter_mode',?)`, filter.Mode); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('content_filter_exts',?)`, FormatExtRules(filter.Rules)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('content_filter_include_exts',?)`, FormatIncludeExts(filter.IncludeExts)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('content_filter_max_bytes',?)`, strconv.FormatInt(filter.MaxBytes, 10)); err != nil {
		return err
	}
	return nil
}

func (x *Index) loadContentFilter(ctx context.Context) (ContentFilter, error) {
	if err := x.ensureSettings(ctx); err != nil {
		return ContentFilter{}, err
	}
	var rawMode, rawExts, rawInclude, rawMax string
	err := x.db.QueryRowContext(ctx, `SELECT
		coalesce((SELECT value FROM settings WHERE key='content_filter_mode'),''),
		coalesce((SELECT value FROM settings WHERE key='content_filter_exts'),''),
		coalesce((SELECT value FROM settings WHERE key='content_filter_include_exts'),''),
		coalesce((SELECT value FROM settings WHERE key='content_filter_max_bytes'),'0')`).Scan(&rawMode, &rawExts, &rawInclude, &rawMax)
	if err != nil {
		return ContentFilter{}, err
	}
	var f ContentFilter
	f.Mode = rawMode
	if rules, err := ParseExtRules(rawExts); err == nil {
		f.Rules = rules
	}
	if exts, err := ParseIncludeExts(rawInclude); err == nil {
		f.IncludeExts = exts
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(rawMax), 10, 64); err == nil && v > 0 {
		f.MaxBytes = v
	}
	return f.Normalized(), nil
}

// ContentFilter returns the active content indexing filter.
func (x *Index) ContentFilter() ContentFilter {
	if p := x.contentFilter.Load(); p != nil {
		return *p
	}
	return ContentFilter{}
}

// SetContentFilter persists filter rules and immediately drops content,
// vectors, and pending work for newly excluded files while keeping filenames.
func (x *Index) SetContentFilter(ctx context.Context, filter ContentFilter) error {
	filter = filter.Normalized()
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	scope, err := x.Scope(ctx)
	if err != nil {
		return err
	}
	err = x.write(ctx, func(tx *sql.Tx) error {
		if err := writeContentFilter(ctx, tx, filter); err != nil {
			return err
		}
		if filter.IsZero() {
			return nil
		}
		return dropExcludedContent(ctx, tx, scope, filter)
	})
	if err == nil {
		cloned := filter
		x.contentFilter.Store(&cloned)
		x.vectors.invalidate()
	}
	return err
}

func dropExcludedContent(ctx context.Context, tx *sql.Tx, scope Scope, filter ContentFilter) error {
	var after int64
	for {
		rows, err := tx.QueryContext(ctx, `SELECT id,path,kind,bytes FROM files WHERE id>? AND state!=0
			AND kind IN ('doc','pdf','image','audio','video') ORDER BY id LIMIT 512`, after)
		if err != nil {
			return err
		}
		var drop []any
		count := 0
		for rows.Next() {
			var path, kind string
			var size int64
			if err := rows.Scan(&after, &path, &kind, &size); err != nil {
				rows.Close()
				return err
			}
			count++
			if !scope.IncludesForKind(filepath.Dir(path), kind) || filter.Excludes(path, size) {
				drop = append(drop, after)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(drop) > 0 {
			ids := "(" + strings.TrimSuffix(strings.Repeat("?,", len(drop)), ",") + ")"
			if _, err := tx.ExecContext(ctx, "DELETE FROM parts WHERE source!='name' AND file IN "+ids, drop...); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE files SET state=0,semantic=0,model='',problem='' WHERE id IN "+ids, drop...); err != nil {
				return err
			}
		}
		if count < 512 {
			return nil
		}
	}
}
