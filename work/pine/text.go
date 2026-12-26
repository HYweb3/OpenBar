package pine

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// The str.* functions that look into a text or change it, as TradingView's
// manual has them. Positions count characters, from 0, and a text that is na
// is "", as everywhere in the machine.

// maxText is Pine's limit on a text's characters.
const maxText = 40_960

// needText is need for the arguments that are texts; na becomes the text
// that is na.
func needText(x *callX, a []cx, params []string, names ...string) error {
	for _, n := range names {
		switch i := slices.Index(params, n); {
		case !given(a[i]):
			return errAt(x.t, "%s 少了参数 %s", x.fn, n)
		case isNaX(a[i]):
			a[i] = strX("")
		case a[i].k != kStr:
			return errAt(a[i].tok, "%s 的参数 %s 要是文字", x.fn, n)
		}
	}
	return nil
}

// textPairFn is a number, or a truth, about a text and another looked for in
// it.
func textPairFn(f func(s, sub string) float64) *bfn {
	params := []string{"source", "str"}
	return &bfn{params: params, pure: true, compile: func(c *compiler, a []cx, x *callX) (cx, error) {
		if err := needText(x, a, params, params...); err != nil {
			return cx{}, err
		}
		return numX(func(m *Machine) float64 { return f(a[0].s(m), a[1].s(m)) }), nil
	}}
}

// textPos is where sub first is in s, na when it is not.
func textPos(s, sub string) float64 {
	i := strings.Index(s, sub)
	if i < 0 {
		return nan
	}
	return float64(utf8.RuneCountInString(s[:i]))
}

var plainNumber = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)$`)

// textNumber is the number s writes in digits, with a sign and a point at
// most, na for anything else: "1,234" and "1e5" too, as in TradingView.
func textNumber(s string) float64 {
	if !plainNumber.MatchString(s) {
		return nan
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nan
	}
	return v
}

// substring is s from the character at begin (na, the first) up to the one
// at end, or to its last when end is na or past it.
func (m *Machine) substring(s string, begin, end float64) string {
	r := []rune(s)
	from, to := length(begin), len(r)
	if from < 0 || from > len(r) {
		m.runErr("str.substring 的起点 %d 超出了文字的长度 %d", from, len(r))
	}
	if end < float64(len(r)) {
		to = length(end)
	}
	if to < from {
		m.runErr("str.substring 的终点 %d 在起点 %d 前面", to, from)
	}
	return string(r[from:to])
}

// replaceNth is s with target's nth occurrence, from 0, replaced; s itself
// when it has no such one. An empty target is between any two characters,
// and at both ends, as for strings.ReplaceAll.
func replaceNth(s, target, replacement string, n int) string {
	if n < 0 {
		return s
	}
	for at := 0; ; n-- {
		i := strings.Index(s[at:], target)
		if i < 0 {
			return s
		}
		at += i
		if n == 0 {
			return s[:at] + replacement + s[at+len(target):]
		}
		step := len(target)
		if step == 0 {
			if at == len(s) {
				return s
			}
			_, step = utf8.DecodeRuneInString(s[at:])
		}
		at += step
	}
}

func (m *Machine) repeatText(s string, n int, separator string) string {
	if n < 0 {
		m.runErr("str.repeat 的次数 %d 不能是负数", n)
	}
	if n == 0 {
		return ""
	}
	if size := utf8.RuneCountInString(s + separator); size > 0 && n > (maxText+utf8.RuneCountInString(separator))/size {
		m.runErr("str.repeat 的结果超过了 %d 个字", maxText)
	}
	return strings.Repeat(s+separator, n-1) + s
}

// compileMatch is str.match: the first part of the text its regular
// expression matches, "" for none. Go's expressions have no lookaround,
// backreferences or possessive quantifiers, which TradingView's do; one of
// those stops the script, saying so.
func compileMatch(c *compiler, a []cx, x *callX) (cx, error) {
	if err := needText(x, a, []string{"source", "regex"}, "source", "regex"); err != nil {
		return cx{}, err
	}
	var last atomic.Pointer[regexp.Regexp] // it seldom changes from bar to bar
	return cx{k: kStr, s: func(m *Machine) string {
		pattern := a[1].s(m)
		re := last.Load()
		if re == nil || re.String() != pattern {
			var err error
			if re, err = regexp.Compile(pattern); err != nil {
				m.runErr("str.match 用不了正则表达式 %q（不支持前后断言、反向引用和占有量词）", pattern)
			}
			last.Store(re)
		}
		return re.FindString(a[0].s(m))
	}}, nil
}
