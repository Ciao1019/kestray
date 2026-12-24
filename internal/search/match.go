package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func fold(text string) string { return foldText(text, nil) }

// Keep the index and the highlighter on the same normalization rules.
// Only visible text needs a map from folded byte offsets to original ones.
func foldText(text string, offsets *[]int) string {
	var out strings.Builder
	write := func(r rune, pos int) {
		out.WriteRune(r)
		if offsets != nil {
			for len(*offsets) < out.Len() {
				*offsets = append(*offsets, pos)
			}
		}
	}
	var prev rune
	gap := -1
	for pos, r := range text {
		if unicode.IsSpace(r) {
			if prev != 0 && gap < 0 {
				gap = pos
			}
			continue
		}
		// Make adjacent Han characters a searchable trigram, whether or
		// not OCR inserted whitespace. The separator isn't displayed.
		if unicode.Is(unicode.Han, prev) && unicode.Is(unicode.Han, r) {
			if gap < 0 {
				gap = pos
			}
			write('\u200b', gap)
		} else if gap >= 0 {
			write(' ', gap)
		}
		write(unicode.ToLower(r), pos)
		prev, gap = r, -1
	}
	if offsets != nil {
		if gap < 0 {
			gap = len(text)
		}
		*offsets = append(*offsets, gap)
	}
	return out.String()
}

// Match is a half-open byte range in the original UTF-8 text.
type Match struct{ Start, End int }

func Matches(text, query string) []Match {
	qText := StripQueryFilters(query)
	if qText == "" {
		qText = query
	}
	if found := MatchesLiteral(text, qText); len(found) > 0 {
		return found
	}
	if _, spans := MatchPinyin(text, qText); len(spans) > 0 {
		return spans
	}
	return nil
}

func MatchesLiteral(text, query string) []Match {
	q := fold(query)
	if q == "" || text == "" {
		return nil
	}
	offsets := make([]int, 0, len(text)+1)
	source := foldText(text, &offsets)
	var found []Match
	_, step := utf8.DecodeRuneInString(q)
	for from := 0; from < len(source); {
		i := strings.Index(source[from:], q)
		if i < 0 {
			break
		}
		i += from
		from = i + step
		m := Match{offsets[i], offsets[i+len(q)]}
		if m.Start == m.End {
			continue
		}
		if last := len(found) - 1; last >= 0 && m.Start <= found[last].End {
			found[last].End = m.End
		} else {
			found = append(found, m)
		}
	}
	return found
}
