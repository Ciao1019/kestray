package extract

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// SubtitleCue holds a single timed subtitle line in milliseconds.
type SubtitleCue struct {
	Start, End int64
	Text       string
}

var (
	srtArrowRe = regexp.MustCompile(`(\d{1,2}:)?(\d{2}):(\d{2})[,.](\d{3})\s*-->\s*(\d{1,2}:)?(\d{2}):(\d{2})[,.](\d{3})`)
	assTimeRe  = regexp.MustCompile(`^(\d+):(\d{2}):(\d{2})\.(\d{1,3})$`)
	lrcTagRe   = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)
	htmlTagRe  = regexp.MustCompile(`<[^>]+>`)
	assTagRe   = regexp.MustCompile(`\{\\[^}]*\}`)
)

// AudioLyrics checks for a sidecar .lrc (or .srt / .vtt) lyrics/transcript file
// next to audioPath and returns timed cues in milliseconds.
func AudioLyrics(ctx context.Context, audioPath string) ([]SubtitleCue, error) {
	audioPath, err := mediaPath(ctx, audioPath)
	if err != nil {
		return nil, err
	}
	sidecar := lookupSidecar(audioPath, audioExts)
	if sidecar == "" {
		return nil, nil
	}
	f, err := os.Open(sidecar)
	if err != nil {
		return nil, nil
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, 2<<20))
	f.Close()
	if readErr != nil || !utf8.Valid(raw) {
		return nil, nil
	}
	ext := strings.ToLower(filepath.Ext(sidecar))
	if ext == ".lrc" {
		return parseLRC(string(raw)), ctx.Err()
	}
	return parseSubtitles(string(raw), ext), ctx.Err()
}

// VideoSubtitles reads external sidecar subtitle files (.srt, .vtt, .ass, .ssa)
// next to videoPath, falling back to an embedded soft subtitle track via FFmpeg.
func VideoSubtitles(ctx context.Context, videoPath string) ([]SubtitleCue, error) {
	videoPath, err := mediaPath(ctx, videoPath)
	if err != nil {
		return nil, err
	}
	if sidecar := lookupSidecar(videoPath, videoExts); sidecar != "" {
		f, err := os.Open(sidecar)
		if err == nil {
			raw, readErr := io.ReadAll(io.LimitReader(f, 4<<20))
			f.Close()
			if readErr == nil && utf8.Valid(raw) {
				ext := strings.ToLower(filepath.Ext(sidecar))
				if cues := parseSubtitles(string(raw), ext); len(cues) > 0 {
					return cues, nil
				}
			}
		}
	}
	bin := ffmpegPath()
	if bin == "" {
		return nil, nil
	}
	subCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := ffmpegCommand(subCtx, bin, videoPath, -1, "-map", "0:s:0", "-f", "srt", "pipe:1")
	var raw bytes.Buffer
	err = ffmpegStream(subCtx, cmd, func(r io.Reader) error {
		_, copyErr := io.Copy(&raw, io.LimitReader(r, 4<<20))
		return copyErr
	})
	if err != nil || raw.Len() == 0 {
		return nil, ctx.Err()
	}
	return parseSRTOrVTT(raw.String()), ctx.Err()
}

// Sidecars is an immutable directory snapshot. A name such as a.b.zh.srt
// can belong to both a.mp4 and a.b.mp4. Keep the directory's stable order
// for ties and check file metadata afresh on each lookup.
type Sidecars map[string][]string

func NewSidecars(entries []os.DirEntry) Sidecars {
	files := make(Sidecars)
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		ext := filepath.Ext(name)
		switch strings.ToLower(ext) {
		case ".lrc", ".srt", ".vtt", ".ass", ".ssa":
		default:
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(name, ext))
		for i, r := range stem {
			if r == '.' {
				files[stem[:i]] = append(files[stem[:i]], name)
			}
		}
		files[stem] = append(files[stem], name)
	}
	return files
}

var audioExts = []string{".lrc", ".srt", ".vtt"}
var videoExts = []string{".srt", ".vtt", ".ass", ".ssa"}

func (files Sidecars) lookup(path string, exts []string) (string, os.FileInfo) {
	base := filepath.Base(path)
	stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
	var best string
	var info os.FileInfo
	bestScore := 0
	for _, name := range files[stem] {
		lower := strings.ToLower(name)
		ext := filepath.Ext(lower)
		index := slices.Index(exts, ext)
		if index < 0 {
			continue
		}
		noExt := strings.TrimSuffix(lower, ext)
		score := 10 - index
		if noExt == stem {
			score += 20
		} else if lang := strings.TrimPrefix(noExt, stem+"."); strings.Contains(lang, "zh") || strings.Contains(lang, "ch") || strings.Contains(lang, "cn") {
			score += 10
		}
		if score > bestScore {
			candidate := filepath.Join(filepath.Dir(path), name)
			fi, err := os.Lstat(candidate)
			if err == nil && fi.Mode().IsRegular() && !Placeholder(fi) {
				best, info, bestScore = candidate, fi, score
			}
		}
	}
	return best, info
}

// Fingerprint tracks the selected sidecar rather than just the media file.
func (files Sidecars) Fingerprint(path, kind string) string {
	exts := audioExts
	if kind == Video {
		exts = videoExts
	}
	name, fi := files.lookup(path, exts)
	if fi == nil {
		return ""
	}
	return strconv.FormatInt(fi.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(fi.Size(), 10) + ":" + filepath.Base(name)
}

var sidecarCache struct {
	sync.Mutex
	dir   string
	info  os.FileInfo
	files Sidecars
}

func directorySidecars(dir string) Sidecars {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || Placeholder(info) {
		return nil
	}
	c := &sidecarCache
	c.Lock()
	defer c.Unlock()
	if c.dir == dir && os.SameFile(c.info, info) && c.info.ModTime().Equal(info.ModTime()) {
		return c.files
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	c.dir, c.info, c.files = dir, info, NewSidecars(entries)
	return c.files
}

func lookupSidecar(path string, exts []string) string {
	name, _ := directorySidecars(filepath.Dir(path)).lookup(path, exts)
	return name
}

func parseSubtitles(content, ext string) []SubtitleCue {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	if ext == ".ass" || ext == ".ssa" {
		return parseASS(content)
	}
	return parseSRTOrVTT(content)
}

func cleanSubtitleLine(s string) string {
	s = strings.ReplaceAll(s, `\N`, " ")
	s = strings.ReplaceAll(s, `\n`, " ")
	s = assTagRe.ReplaceAllString(s, "")
	s = htmlTagRe.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

func parseCueMillis(hCol, mStr, sStr, msStr string) int64 {
	var h int64
	if hCol != "" {
		h, _ = strconv.ParseInt(strings.TrimSuffix(hCol, ":"), 10, 64)
	}
	m, _ := strconv.ParseInt(mStr, 10, 64)
	s, _ := strconv.ParseInt(sStr, 10, 64)
	ms, _ := strconv.ParseInt(msStr, 10, 64)
	return h*3600000 + m*60000 + s*1000 + ms
}

func parseSRTOrVTT(content string) []SubtitleCue {
	var cues []SubtitleCue
	lines := strings.Split(content, "\n")
	for i := 0; i < len(lines); i++ {
		m := srtArrowRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		start := parseCueMillis(m[1], m[2], m[3], m[4])
		end := parseCueMillis(m[5], m[6], m[7], m[8])
		var textParts []string
		for i++; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed == "" {
				break
			}
			if cleaned := cleanSubtitleLine(trimmed); cleaned != "" {
				textParts = append(textParts, cleaned)
			}
		}
		body := strings.Join(textParts, " ")
		if body != "" && end > start {
			if n := len(cues); n > 0 && cues[n-1].Text == body && start <= cues[n-1].End+200 {
				cues[n-1].End = max(cues[n-1].End, end)
			} else {
				cues = append(cues, SubtitleCue{Start: start, End: end, Text: body})
			}
		}
	}
	return cues
}

func parseASS(content string) []SubtitleCue {
	var cues []SubtitleCue
	for line := range strings.SplitSeq(content, "\n") {
		text, ok := strings.CutPrefix(strings.TrimSpace(line), "Dialogue:")
		if !ok {
			continue
		}
		// Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
		parts := strings.SplitN(text, ",", 10)
		if len(parts) < 10 {
			continue
		}
		start, ok1 := parseASSMillis(strings.TrimSpace(parts[1]))
		end, ok2 := parseASSMillis(strings.TrimSpace(parts[2]))
		body := cleanSubtitleLine(parts[9])
		if ok1 && ok2 && end > start && body != "" {
			cues = append(cues, SubtitleCue{Start: start, End: end, Text: body})
		}
	}
	return cues
}

func parseASSMillis(ts string) (int64, bool) {
	m := assTimeRe.FindStringSubmatch(ts)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.ParseInt(m[1], 10, 64)
	minN, _ := strconv.ParseInt(m[2], 10, 64)
	sec, _ := strconv.ParseInt(m[3], 10, 64)
	frac := m[4]
	for len(frac) < 3 {
		frac += "0"
	}
	ms, _ := strconv.ParseInt(frac[:3], 10, 64)
	return h*3600000 + minN*60000 + sec*1000 + ms, true
}

func parseLRC(content string) []SubtitleCue {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	type stamped struct {
		ms   int64
		text string
	}
	var items []stamped
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		matches := lrcTagRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		lastEnd := matches[len(matches)-1][1]
		body := cleanSubtitleLine(line[lastEnd:])
		for _, idx := range matches {
			minN, _ := strconv.ParseInt(line[idx[2]:idx[3]], 10, 64)
			secN, _ := strconv.ParseInt(line[idx[4]:idx[5]], 10, 64)
			var msN int64
			if idx[6] >= 0 && idx[7] > idx[6] {
				frac := line[idx[6]:idx[7]]
				switch len(frac) {
				case 1:
					msN, _ = strconv.ParseInt(frac, 10, 64)
					msN *= 100
				case 2:
					msN, _ = strconv.ParseInt(frac, 10, 64)
					msN *= 10
				default:
					msN, _ = strconv.ParseInt(frac[:3], 10, 64)
				}
			}
			items = append(items, stamped{ms: minN*60000 + secN*1000 + msN, text: body})
		}
	}
	if len(items) == 0 {
		return nil
	}
	// Sort by timestamp in case multi-tag chorus lines were expanded out of order.
	slices.SortStableFunc(items, func(a, b stamped) int { return cmp.Compare(a.ms, b.ms) })
	cues := make([]SubtitleCue, 0, len(items))
	for i, it := range items {
		if it.text == "" {
			continue
		}
		end := it.ms + 5000
		if i+1 < len(items) && items[i+1].ms > it.ms {
			end = min(items[i+1].ms, it.ms+15000)
		}
		cues = append(cues, SubtitleCue{Start: it.ms, End: end, Text: it.text})
	}
	return cues
}
