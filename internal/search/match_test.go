package search

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMatches(t *testing.T) {
	for _, tc := range []struct {
		text, query string
		want        []string
	}{
		{"第一项  目进度，第二项目", " 项目 ", []string{"项  目", "项目"}},
		{"🙂KeStRay，kestray.pdf", "KESTRAY", []string{"KeStRay", "kestray"}},
		{"  Kelvin\n  temp   ", "kelvin temp", []string{"Kelvin\n  temp"}},
		{"😀甲乙 丙", "乙", []string{"乙"}},
		{"abababa…aba", "aba", []string{"abababa", "aba"}},
		{"嘿嘿嘿", "嘿嘿", []string{"嘿嘿嘿"}},
		{"没有字面命中", "海边的风景", nil},
		{"空白", "   \n", nil},
		{"", "a", nil},
	} {
		var got []string
		for _, m := range Matches(tc.text, tc.query) {
			part := tc.text[m.Start:m.End]
			if !utf8.ValidString(part) {
				t.Fatalf("invalid UTF-8 for %v", tc)
			}
			got = append(got, part)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q in %q got %q, want %q", tc.query, tc.text, got, tc.want)
		}
	}
}

func TestExcerptKeepsWholeMatch(t *testing.T) {
	h := Hit{Source: "ocr", Body: strings.Repeat("前文", 100) + "重 要 的 内 容 结 尾"}
	for _, limit := range []int{6, 30} {
		got := h.Excerpt("重要的内容结尾", limit)
		if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "重 要 的 内 容 结 尾") {
			t.Fatal(got)
		}
	}
}
