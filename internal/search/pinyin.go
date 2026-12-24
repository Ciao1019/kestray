package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Common polyphonic Han characters encountered in application names, system
// commands, cities, and user filenames. The primary reading from pinyinIndex is
// supplemented with these alternate toneless readings.
var pinyinPolyphones = map[rune][]string{
	'乐': {"yue", "le"},
	'行': {"hang", "xing"},
	'重': {"chong", "zhong"},
	'长': {"chang", "zhang"},
	'调': {"tiao", "diao"},
	'传': {"chuan", "zhuan"},
	'单': {"dan", "shan"},
	'藏': {"cang", "zang"},
	'弹': {"tan", "dan"},
	'厦': {"xia", "sha"},
	'解': {"jie", "xie"},
	'朝': {"chao", "zhao"},
	'便': {"bian", "pian"},
	'率': {"lv", "lu", "shuai"},
	'省': {"sheng", "xing"},
	'角': {"jiao", "jue"},
	'会': {"hui", "kuai"},
	'度': {"du", "duo"},
	'薄': {"bao", "bo"},
	'宿': {"su", "xiu"},
	'校': {"xiao", "jiao"},
	'奇': {"qi", "ji"},
	'参': {"can", "shen"},
	'属': {"shu", "zhu"},
	'系': {"xi", "ji"},
	'曾': {"zeng", "ceng"},
	'查': {"cha", "zha"},
	'区': {"qu", "ou"},
	'秘': {"mi", "bi"},
}

func runeSyllables(r rune) []string {
	if alt, ok := pinyinPolyphones[r]; ok {
		return alt
	}
	if r >= pinyinStart && r <= pinyinEnd {
		s := pinyinSyllables[pinyinIndex[r-pinyinStart]]
		if s != "" {
			if strings.ContainsRune(s, 'v') {
				return []string{s, strings.ReplaceAll(s, "v", "u")}
			}
			return []string{s}
		}
	}
	return nil
}

// PinyinTokens returns the concatenated full toneless pinyin and initials for
// text, preserving ASCII letters and digits inline.
func PinyinTokens(text string) (full string, initials string) {
	var f, ini strings.Builder
	for _, r := range text {
		if syls := runeSyllables(r); len(syls) > 0 {
			s := syls[0]
			f.WriteString(s)
			ini.WriteByte(s[0])
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			lr := unicode.ToLower(r)
			f.WriteRune(lr)
			ini.WriteRune(lr)
		}
	}
	return f.String(), ini.String()
}

type pyToken struct {
	start, end int
	syllables  []string
	han        bool
	wordStart  bool
}

func tokenizeForPinyin(text string) ([]pyToken, bool) {
	var tokens []pyToken
	hasHan := false
	wordBoundary := true
	prevLower := false
	for pos, r := range text {
		end := pos + utf8.RuneLen(r)
		if syls := runeSyllables(r); len(syls) > 0 {
			hasHan = true
			tokens = append(tokens, pyToken{
				start:     pos,
				end:       end,
				syllables: syls,
				han:       true,
				wordStart: true,
			})
			wordBoundary = false
			prevLower = false
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			isUpper := r >= 'A' && r <= 'Z'
			ws := wordBoundary || (isUpper && prevLower)
			ch := string(unicode.ToLower(r))
			tokens = append(tokens, pyToken{
				start:     pos,
				end:       end,
				syllables: []string{ch},
				han:       false,
				wordStart: ws,
			})
			wordBoundary = false
			prevLower = r >= 'a' && r <= 'z'
			continue
		}
		wordBoundary = true
		prevLower = false
	}
	return tokens, hasHan
}

func normalizeASCIIQuery(query string) (string, bool) {
	var b strings.Builder
	for _, r := range query {
		if unicode.IsSpace(r) {
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r >= 'A' && r <= 'Z' {
			b.WriteRune(r + ('a' - 'A'))
		} else {
			return "", false
		}
	}
	return b.String(), b.Len() > 0
}

// Index all possible adjacent letters, including boundaries between full
// readings and initials. This avoids enumerating every pronunciation of a
// polyphonic name. MatchPinyin verifies the order on the small candidate set.
func pinyinPairs(name string) string {
	if !strings.ContainsFunc(name, func(r rune) bool { return r >= pinyinStart && r <= pinyinEnd }) {
		return ""
	}
	tokens, han := tokenizeForPinyin(name)
	if !han || len(tokens) > 96 {
		return ""
	}
	var pairs strings.Builder
	var tails []byte
	for _, t := range tokens {
		var next []byte
		for _, s := range t.syllables {
			for _, tail := range tails {
				pairs.WriteByte(tail)
				pairs.WriteByte(s[0])
				pairs.WriteByte(' ')
			}
			for i := 1; i < len(s); i++ {
				pairs.WriteString(s[i-1 : i+1])
				pairs.WriteByte(' ')
			}
			next = append(next, s[0])
			if s[len(s)-1] != s[0] {
				next = append(next, s[len(s)-1])
			}
		}
		tails = next
	}
	return pairs.String()
}

func pinyinExpression(aq string) string {
	var pairs []string
	seen := make(map[string]bool)
	for i := 1; i < len(aq) && len(pairs) < 16; i++ {
		pair := aq[i-1 : i+1]
		if !seen[pair] {
			pairs = append(pairs, pair)
			seen[pair] = true
		}
	}
	return strings.Join(pairs, " ")
}

// MatchName scores how well query matches a short display name (application,
// command, or filename) across literal text, Chinese Pinyin / initials, and
// multi-word English acronyms (e.g. "wx" -> "微信", "vsc" -> "Visual Studio Code").
// Lower non-negative rank is better; -1 means no match.
func MatchName(name, query string) (rank int, spans []Match) {
	q := strings.TrimSpace(query)
	if q == "" {
		return 0, nil
	}
	if name == "" {
		return -1, nil
	}
	lowerName := strings.ToLower(name)
	lowerQ := strings.ToLower(q)
	if lowerName == lowerQ {
		return 0, []Match{{0, len(name)}}
	}
	if strings.HasPrefix(lowerName, lowerQ) {
		if sp := MatchesLiteral(name, q); len(sp) > 0 {
			return 1, sp
		}
	}
	if sp := MatchesLiteral(name, q); len(sp) > 0 {
		if sp[0].Start == 0 {
			return 1, sp
		}
		prev, _ := utf8.DecodeLastRuneInString(name[:sp[0].Start])
		if !unicode.IsLetter(prev) && !unicode.IsDigit(prev) {
			return 2, sp
		}
		return 4, sp
	}
	return matchPinyinOrAcronym(name, q, true)
}

// MatchPinyin matches an ASCII pinyin / initial query against Chinese characters
// in text without loose non-contiguous English subsequence matching.
func MatchPinyin(text, query string) (rank int, spans []Match) {
	return matchPinyinOrAcronym(text, query, false)
}

func matchPinyinOrAcronym(text, query string, allowAcronym bool) (rank int, spans []Match) {
	aq, ok := normalizeASCIIQuery(query)
	if !ok {
		return -1, nil
	}
	tokens, hasHan := tokenizeForPinyin(text)
	if len(tokens) == 0 || len(tokens) > 96 {
		return -1, nil
	}

	if hasHan {
		maxStart := len(tokens) - 1
		if len(aq) == 1 {
			// Single-letter queries should only match from the beginning of a name.
			maxStart = 0
		}
		for startIdx := 0; startIdx <= maxStart; startIdx++ {
			if endIdx := matchContiguousPinyin(tokens, startIdx, aq); endIdx > startIdx {
				sp := mergeTokenSpans(tokens[startIdx:endIdx])
				switch {
				case startIdx == 0 && endIdx == len(tokens):
					return 2, sp
				case startIdx == 0:
					return 3, sp
				default:
					return 4, sp
				}
			}
		}
	}

	// Multi-word acronym match (e.g. "vsc" -> "Visual Studio Code").
	if allowAcronym && len(aq) >= 2 {
		if sp := matchWordInitials(tokens, aq); len(sp) > 0 {
			return 5, sp
		}
	}
	return -1, nil
}

// matchContiguousPinyin returns the exclusive ending token index if aq matches
// tokens[startIdx:endIdx] contiguously using each token's full pinyin, initial,
// or (on the final matched token) a syllable prefix.
func matchContiguousPinyin(tokens []pyToken, startIdx int, aq string) int {
	type state struct{ ti, qi int }
	failed := make(map[state]bool)
	var dfs func(ti, qi int) int
	dfs = func(ti, qi int) int {
		if qi == len(aq) {
			return ti
		}
		if ti >= len(tokens) {
			return -1
		}
		st := state{ti, qi}
		if failed[st] {
			return -1
		}
		tok := tokens[ti]
		rem := aq[qi:]
		for _, syl := range tok.syllables {
			if syl == "" {
				continue
			}
			// 1. Prefer full syllable match first.
			if len(syl) > 1 && strings.HasPrefix(rem, syl) {
				if end := dfs(ti+1, qi+len(syl)); end > 0 {
					return end
				}
			}
			// 2. Initial character match (or exact 1-char ASCII token).
			if rem[0] == syl[0] {
				if end := dfs(ti+1, qi+1); end > 0 {
					return end
				}
			}
			// 3. Trailing partial syllable while user is mid-typing (e.g. "weix" -> "wei"+"x[in]").
			if tok.han && len(rem) < len(syl) && strings.HasPrefix(syl, rem) {
				return ti + 1
			}
		}
		failed[st] = true
		return -1
	}
	return dfs(startIdx, 0)
}

func matchWordInitials(tokens []pyToken, aq string) []Match {
	var spans []Match
	qi := 0
	for i := 0; i < len(tokens) && qi < len(aq); i++ {
		if !tokens[i].wordStart {
			continue
		}
		for _, syl := range tokens[i].syllables {
			if len(syl) > 0 && syl[0] == aq[qi] {
				spans = append(spans, Match{tokens[i].start, tokens[i].end})
				qi++
				break
			}
		}
	}
	if qi == len(aq) {
		return mergeMatches(spans)
	}
	return nil
}

func mergeTokenSpans(tokens []pyToken) []Match {
	if len(tokens) == 0 {
		return nil
	}
	spans := make([]Match, 0, len(tokens))
	for _, t := range tokens {
		spans = append(spans, Match{t.start, t.end})
	}
	return mergeMatches(spans)
}

func mergeMatches(in []Match) []Match {
	if len(in) <= 1 {
		return in
	}
	out := make([]Match, 0, len(in))
	for _, m := range in {
		if last := len(out) - 1; last >= 0 && m.Start <= out[last].End {
			out[last].End = max(out[last].End, m.End)
		} else {
			out = append(out, m)
		}
	}
	return out
}
