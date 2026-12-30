package search

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"kestray/internal/i18n"
)

const CalcHitID int64 = -1

// EvalCalc evaluates an inline arithmetic expression (such as "128*45",
// "(350+120)*0.8", "= 2^10", or "sqrt(144)") and returns a synthetic Calc Hit
// when the query is a genuine calculation.
func EvalCalc(raw string) (Hit, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Hit{}, false
	}
	explicit := false
	if strings.HasPrefix(s, "=") {
		explicit = true
		s = strings.TrimSpace(s[1:])
		if s == "" {
			return Hit{}, false
		}
	}
	// Do not hijack plain ISO calendar dates like "2026-12-19" or "2026-05" unless prefixed with "=".
	if !explicit && looksLikePlainDate(s) {
		return Hit{}, false
	}

	p := calcParser{src: normalizeMathSymbols(s)}
	val, err := p.parseExpr()
	if err != nil {
		return Hit{}, false
	}
	p.skipSpaces()
	if p.pos != len(p.src) || math.IsNaN(val) || math.IsInf(val, 0) {
		return Hit{}, false
	}
	if !explicit && p.ops == 0 {
		return Hit{}, false
	}

	rawValue := formatCalcRaw(val)
	prettyValue := formatCalcThousands(rawValue)
	return Hit{
		ID:       CalcHitID,
		Kind:     Calc,
		Source:   "calc",
		Title:    "= " + prettyValue,
		Subtitle: strings.TrimSpace(raw) + i18n.T(" · 按 ↵ 复制计算结果"),
		Body:     rawValue,
	}, true
}

func looksLikePlainDate(s string) bool {
	// e.g. 2026-12-19 or 2026/12/19 without spaces
	if strings.ContainsAny(s, " \t") {
		return false
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '/' })
	if len(parts) != 3 || len(parts[0]) != 4 {
		return false
	}
	y, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	d, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	return y >= 1970 && y <= 2100 && m >= 1 && m <= 12 && d >= 1 && d <= 31
}

func normalizeMathSymbols(s string) string {
	r := strings.NewReplacer(
		"×", "*",
		"÷", "/",
		"（", "(",
		"）", ")",
		"，", ",",
	)
	return r.Replace(s)
}

type calcParser struct {
	src string
	pos int
	ops int
}

func (p *calcParser) skipSpaces() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

func (p *calcParser) parseExpr() (float64, error) {
	left, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			return left, nil
		}
		op := p.src[p.pos]
		if op != '+' && op != '-' {
			return left, nil
		}
		p.pos++
		p.ops++
		right, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
}

func (p *calcParser) parseTerm() (float64, error) {
	left, err := p.parseUnary()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			return left, nil
		}
		op := p.src[p.pos]
		if op != '*' && op != '/' && op != '%' {
			return left, nil
		}
		p.pos++
		p.ops++
		right, err := p.parseUnary()
		if err != nil {
			return 0, err
		}
		if op == '*' {
			left *= right
		} else {
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			if op == '%' {
				left = math.Mod(left, right)
			} else {
				left /= right
			}
		}
	}
}

func (p *calcParser) parsePower() (float64, error) {
	base, err := p.parsePostfix()
	if err != nil {
		return 0, err
	}
	p.skipSpaces()
	if p.pos < len(p.src) && p.src[p.pos] == '^' {
		p.pos++
		p.ops++
		exp, err := p.parseUnary()
		if err != nil {
			return 0, err
		}
		return math.Pow(base, exp), nil
	}
	return base, nil
}

func (p *calcParser) parseUnary() (float64, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return 0, fmt.Errorf("unexpected end")
	}
	if p.src[p.pos] == '+' {
		p.pos++
		return p.parseUnary()
	}
	if p.src[p.pos] == '-' {
		p.pos++
		v, err := p.parseUnary()
		return -v, err
	}
	return p.parsePower()
}

func (p *calcParser) parsePostfix() (float64, error) {
	v, err := p.parsePrimary()
	if err != nil {
		return 0, err
	}
	p.skipSpaces()
	if p.pos < len(p.src) && p.src[p.pos] == '%' {
		// Suffix percentage: e.g. "15% * 200" -> 0.15 * 200, unless followed by a number (modulo).
		next := p.pos + 1
		for next < len(p.src) && (p.src[next] == ' ' || p.src[next] == '\t') {
			next++
		}
		if next < len(p.src) {
			r := rune(p.src[next])
			if unicode.IsDigit(r) || unicode.IsLetter(r) || r == '(' || r == '.' {
				return v, nil // Binary remainder belongs to parseTerm.
			}
		}
		p.pos++
		p.ops++
		v /= 100
	}
	return v, nil
}

func (p *calcParser) parsePrimary() (float64, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return 0, fmt.Errorf("unexpected end")
	}
	if p.src[p.pos] == '(' {
		p.pos++
		v, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return 0, fmt.Errorf("unclosed paren")
		}
		p.pos++
		return v, nil
	}

	// Identifier: constant (pi, e) or function (sqrt, abs, round, ceil, floor, sin, cos, tan, log, ln)
	if (p.src[p.pos] >= 'a' && p.src[p.pos] <= 'z') || (p.src[p.pos] >= 'A' && p.src[p.pos] <= 'Z') {
		start := p.pos
		for p.pos < len(p.src) && ((p.src[p.pos] >= 'a' && p.src[p.pos] <= 'z') || (p.src[p.pos] >= 'A' && p.src[p.pos] <= 'Z')) {
			p.pos++
		}
		ident := strings.ToLower(p.src[start:p.pos])
		switch ident {
		case "pi":
			return math.Pi, nil
		case "e":
			return math.E, nil
		}
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] != '(' {
			return 0, fmt.Errorf("unknown identifier")
		}
		p.pos++
		arg, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return 0, fmt.Errorf("unclosed func")
		}
		p.pos++
		p.ops++
		switch ident {
		case "sqrt":
			return math.Sqrt(arg), nil
		case "abs":
			return math.Abs(arg), nil
		case "round":
			return math.Round(arg), nil
		case "floor":
			return math.Floor(arg), nil
		case "ceil":
			return math.Ceil(arg), nil
		case "sin":
			return math.Sin(arg), nil
		case "cos":
			return math.Cos(arg), nil
		case "tan":
			return math.Tan(arg), nil
		case "ln":
			return math.Log(arg), nil
		case "log":
			return math.Log10(arg), nil
		default:
			return 0, fmt.Errorf("unknown func")
		}
	}

	// Number literal (with optional thousands commas like 1,250.50).
	start := p.pos
	var numBuf strings.Builder
	hasDigit := false
	dots := 0
	groupStart := start
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c >= '0' && c <= '9' {
			hasDigit = true
			numBuf.WriteByte(c)
			p.pos++
		} else if c == ',' && dots == 0 {
			width := p.pos - groupStart
			if width == 0 || width > 3 || groupStart != start && width != 3 {
				return 0, fmt.Errorf("invalid digit grouping")
			}
			p.pos++
			groupStart = p.pos
		} else if c == '.' && dots == 0 {
			if groupStart != start && p.pos-groupStart != 3 {
				return 0, fmt.Errorf("invalid digit grouping")
			}
			dots++
			numBuf.WriteByte(c)
			p.pos++
		} else {
			break
		}
	}
	if !hasDigit || dots == 0 && groupStart != start && p.pos-groupStart != 3 {
		return 0, fmt.Errorf("expected number")
	}
	return strconv.ParseFloat(numBuf.String(), 64)
}

func formatCalcRaw(v float64) string {
	if math.Abs(v) < 1e15 && v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	// 12 significant digits avoids IEEE-754 binary noise like 0.30000000000000004.
	if math.Abs(v) >= 1e15 || (v != 0 && math.Abs(v) < 1e-6) {
		return strconv.FormatFloat(v, 'g', 10, 64)
	}
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 12, 64), 64)
	if err == nil {
		v = rounded
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func formatCalcThousands(raw string) string {
	if strings.ContainsAny(raw, "eE") {
		return raw
	}
	sign := ""
	s := raw
	if strings.HasPrefix(s, "-") {
		sign = "-"
		s = s[1:]
	}
	intPart, decPart, hasDec := strings.Cut(s, ".")
	if len(intPart) <= 3 {
		return raw
	}
	var b strings.Builder
	b.WriteString(sign)
	rem := len(intPart) % 3
	if rem > 0 {
		b.WriteString(intPart[:rem])
		if len(intPart) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(intPart); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+3])
	}
	if hasDec {
		b.WriteByte('.')
		b.WriteString(decPart)
	}
	return b.String()
}
