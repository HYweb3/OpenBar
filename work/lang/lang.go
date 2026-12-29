// Package lang says OpenBar's words in the language it shows. The code
// writes them in simplified Chinese, as OpenBar first spoke; hant has them in
// Taiwan's traditional Chinese, en in English, es in Spanish, ar in Arabic.
package lang

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// A language has its words in the first of words with them.
type language struct {
	tag   string
	words []map[string]string
}

var languages = [...]language{{"zh", nil}, {"en", []map[string]string{en}}, {"es", []map[string]string{es, en}}, {"ar", []map[string]string{ar, en}},
	{hantTag, []map[string]string{hant}}}

const hantTag = "zh-Hant"

var shown atomic.Int32 // of languages

// Set shows the language of tag, as mygo.App.Locale names it: Chinese for
// any of Chinese ("zh-Hans", "zh-CN") and for none, traditional where the tag
// or its region writes so ("zh-Hant", "zh-TW", "zh-HK"), Spanish for any of
// Spanish ("es-MX") and Arabic for any of Arabic, English for the rest.
func Set(tag string) {
	base, rest, _ := strings.Cut(tag, "-")
	if base == "zh" && (strings.HasPrefix(rest, "Hant") || rest == "TW" || rest == "HK" || rest == "MO") {
		base = hantTag
	}
	i := slices.IndexFunc(languages[:], func(l language) bool { return l.tag == base })
	switch {
	case tag == "":
		i = 0
	case i < 0:
		i = 1
	}
	shown.Store(int32(i))
}

// Shown is the language OpenBar shows: "zh", "zh-Hant", "en", "es" or "ar".
func Shown() string { return languages[shown.Load()].tag }

// Chinese is whether OpenBar shows Chinese, simplified or traditional: where it does not, dates, large
// numbers and names are written as in English.
func Chinese() bool { return shown.Load() == 0 || Traditional() }

// Traditional is whether it is in traditional characters.
func Traditional() bool { return Shown() == hantTag }

// English is whether OpenBar shows English (a local helper kept for the
// callers written before the language list grew).
func English() bool { return Shown() == "en" }

// T is s, written in Chinese, in the language shown, or in English where it
// has no word for it: s itself where en has none either, as for a stock's
// own Chinese name. A word that says two things in English carries which
// after a bar, "坐标|画线": the bar and what follows it never show.
func T(s string) string {
	for _, words := range languages[shown.Load()].words {
		if w, ok := words[s]; ok {
			return w
		}
	}
	if i := strings.IndexByte(s, '|'); i >= 0 {
		s = s[:i]
	}
	return Hant(s)
}

// Hant is s, in simplified Chinese, in traditional characters where OpenBar
// shows those, one for one: a stock's name, which hant does not have.
func Hant(s string) string {
	if !Traditional() {
		return s
	}
	return strings.Map(func(r rune) rune {
		if t, ok := hantOf()[r]; ok {
			return t
		}
		return r
	}, s)
}

var hantOf = sync.OnceValue(func() map[rune]rune {
	to, m := []rune(hantChars), map[rune]rune{}
	for i, r := range []rune(hansChars) {
		m[r] = to[i]
	}
	return m
})

// F is fmt.Sprintf of format, written in Chinese, in the language shown.
func F(format string, args ...any) string {
	format = T(format)
	if RightToLeft() {
		format = markVerbs(format)
	}
	return fmt.Sprintf(format, args...)
}

// RightToLeft is whether the language shown is written right to left.
func RightToLeft() bool { return Shown() == "ar" }

// Marks that show nothing but read as a letter of their direction: next to
// right-to-left text, a number's sign goes to its other side, 20- for -20,
// without a left-to-right one before it.
const (
	ltrMark = "\u200e"
	rtlMark = "\u200f"
)

// Signed is s, a number with its sign or its unit, to stand in a text of the
// language shown: its sign stays before it in one written right to left.
func Signed(s string) string {
	if RightToLeft() {
		return ltrMark + s
	}
	return s
}

var verb = regexp.MustCompile(`%[-+# 0]*[0-9.*]*[a-zA-Z%]`)

// markVerbs is format, of a language written right to left, with each of its
// arguments kept as it is written. The text still starts from the right where
// it has words of the language, though it starts with an argument.
func markVerbs(format string) string {
	marked := verb.ReplaceAllStringFunc(format, func(v string) string {
		if v == "%%" {
			return v
		}
		return ltrMark + v
	})
	if strings.ContainsFunc(format, func(r rune) bool { return unicode.Is(unicode.Arabic, r) }) {
		return rtlMark + marked
	}
	return marked
}
