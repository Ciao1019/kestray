package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

func TestPick(t *testing.T) {
	for _, tc := range []struct {
		preferred []string
		want      string
	}{
		{[]string{"zh-Hans-CN", "en-US"}, Chinese},
		{[]string{"en-GB", "zh-Hans"}, English},
		{[]string{"fr-FR", "zh-TW"}, Chinese},
		{[]string{"fr-FR"}, English},
		{nil, English},
	} {
		if got := Pick(tc.preferred); got != tc.want {
			t.Errorf("Pick(%v) = %q, want %q", tc.preferred, got, tc.want)
		}
	}
}

func TestLanguages(t *testing.T) {
	defer SetLanguage(Chinese)
	if got := T("取消"); got != "取消" {
		t.Errorf("Chinese is not the default: %q", got)
	}
	SetLanguage("en-GB")
	if got := T("取消"); got != "Cancel" {
		t.Errorf("T = %q", got)
	}
	if action, group := T("启动"), TC("settings", "启动"); action != "Launch" || group != "Startup" {
		t.Errorf("启动 = %q, %q", action, group)
	}
	if got := T("没有译文"); got != "没有译文" {
		t.Errorf("no fallback: %q", got)
	}
}

func han(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

// TestEverythingIsTranslated reads the source of every platform for the
// messages it says, and the table for those nothing says any more.
func TestEverythingIsTranslated(t *testing.T) {
	said := map[string]bool{}
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(filepath.Dir(path)) == "i18n" {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						said[s] = true
					}
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				fn, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				if pkg, ok := fn.X.(*ast.Ident); !ok || pkg.Name != "i18n" || fn.Sel.Name != "T" && fn.Sel.Name != "TC" {
					return true
				}
				lit, ok := call.Args[len(call.Args)-1].(*ast.BasicLit)
				if !ok {
					return true // a table's, looked up by name below
				}
				zh, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := en[zh]; !ok {
					t.Errorf("%s: no English for %q", fset.Position(lit.Pos()), zh)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	verbs := regexp.MustCompile(`%[0-9.]*[a-z%]`)
	for zh, text := range en {
		if !said[zh] {
			t.Errorf("nothing says %q any more", zh)
		}
		if han(text) {
			t.Errorf("Chinese in the English for %q: %q", zh, text)
		}
		if want, got := verbs.FindAllString(zh, -1), verbs.FindAllString(text, -1); !slices.Equal(want, got) {
			t.Errorf("%q has the verbs %v, its English %v", zh, want, got)
		}
	}
	for context, table := range enIn {
		for zh := range table {
			if !said[zh] {
				t.Errorf("nothing says %q (%s) any more", zh, context)
			}
		}
	}
}
