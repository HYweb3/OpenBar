package lang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// says are the functions that say an argument in the language shown, by its
// index: T and F, and the helpers that hand theirs to T.
var says = map[string][]int{
	"T": {0}, "F": {0}, "errAt": {1}, "warn": {1}, "runErr": {0},
	"row": {1}, "checkRow": {2}, "section": {2}, "triCheck": {2}, "boolCheck": {2},
	"dialogHeader": {3, 4}, "dropdown": {1}, "formLabel": {2}, "intChoice": {1}, "well": {1},
	"legendButton": {4}, "toolButton": {4}, "barButton": {4, 5}, "cornerButton": {2, 3},
	"zoomBarButton": {3},
	"header":        {2, 3}, "link": {1, 2}, "lineRow": {0}, "margin": {0, 3},
	"replayIconButton": {4, 5}, "replayTextButton": {4, 5},
}

// Every Chinese text the code hands T, F or a helper saying it has its
// English, taking the same arguments.
func TestEnglishForEveryText(t *testing.T) {
	verbs := regexp.MustCompile(`%[-+# 0]*[0-9.*]*[a-zA-Z%]`)
	seen := 0
	filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "signalbot" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			var name string
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				name = fn.Sel.Name
				if x, ok := fn.X.(*ast.Ident); (name == "T" || name == "F") && (!ok || x.Name != "lang") {
					return true
				}
			}
			format := name == "F" || name == "errAt" || name == "warn" || name == "runErr"
			for _, i := range says[name] {
				if i >= len(call.Args) {
					continue
				}
				lit, ok := call.Args[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				s, _ := strconv.Unquote(lit.Value)
				if !hasHan(s) {
					continue
				}
				seen++
				e, ok := en[s]
				switch {
				case !ok:
					t.Errorf("%s: no English for %q", fset.Position(lit.Pos()), s)
				case format && !slices.Equal(sortedVerbs(verbs, s), sortedVerbs(verbs, e)):
					t.Errorf("%s: %q and %q take different arguments", fset.Position(lit.Pos()), s, e)
				}
			}
			return true
		})
		return nil
	})
	if seen == 0 {
		t.Fatal("found no texts")
	}
}

// Spanish has words of OpenBar's only, taking the same arguments. -v lists
// those it lacks.
func TestSpanish(t *testing.T) { testWords(t, "Spanish", es) }

// Arabic too; and its words start with one of Arabic, which has the line read
// from the right: not with API or VWAP.
func TestArabic(t *testing.T) {
	testWords(t, "Arabic", ar)
	for s, w := range ar {
		i := strings.IndexFunc(w, unicode.IsLetter)
		if r, _ := utf8.DecodeRuneInString(w[max(i, 0):]); i >= 0 && w[0] != '%' && !unicode.Is(unicode.Arabic, r) {
			t.Errorf("%q: %q starts from the left", s, w)
		}
	}
}

func testWords(t *testing.T, name string, words map[string]string) {
	verbs := regexp.MustCompile(`%[-+# 0]*[0-9.*]*[a-zA-Z%]`)
	for s, w := range words {
		if e, ok := en[s]; !ok || !slices.Equal(sortedVerbs(verbs, e), sortedVerbs(verbs, w)) {
			t.Errorf("%q: %q in %s, %q in English", s, w, name, e)
		}
	}
	for _, s := range slices.Sorted(maps.Keys(en)) {
		if _, ok := words[s]; !ok && !t.Failed() {
			t.Logf("missing: %q: %q", s, en[s])
		}
	}
}

// A number keeps its sign before it in a text read from the right.
func TestSignedNumbers(t *testing.T) {
	defer Set("")
	for _, c := range []struct{ tag, signed, bars string }{
		{"en", "-1.5%", "-20 bars · 3h"},
		{"ar", "\u200e-1.5%", "\u200f\u200e-20 شموع · \u200e3h"},
	} {
		Set(c.tag)
		if s, b := Signed("-1.5%"), F("%d 根K线 · %s", -20, "3h"); s != c.signed || b != c.bars {
			t.Errorf("%s: %q and %q, want %q and %q", c.tag, s, b, c.signed, c.bars)
		}
	}
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// sortedVerbs are the verbs of a format, sorted: English may put them in
// another order only with explicit indexes, %[2]s, which this reads as one
// verb.
func sortedVerbs(re *regexp.Regexp, s string) []string {
	v := re.FindAllString(regexp.MustCompile(`\[\d+\]`).ReplaceAllString(s, ""), -1)
	slices.Sort(v)
	return v
}

func TestSet(t *testing.T) {
	defer Set("")
	for _, c := range []struct {
		tag  string
		want string
	}{{"zh-Hans", "zh"}, {"zh-CN", "zh"}, {"zh-Hans-HK", "zh"}, {"zh-Hant", "zh-Hant"}, {"zh-Hant-TW", "zh-Hant"}, {"zh-TW", "zh-Hant"}, {"zh-HK", "zh-Hant"}, {"en", "en"}, {"", "zh"}, {"es", "es"}, {"es-MX", "es"}, {"ar", "ar"}, {"ar-SA", "ar"}, {"de", "en"}} {
		Set(c.tag)
		if Shown() != c.want {
			t.Errorf("Set(%q) shows %s, want %s", c.tag, Shown(), c.want)
		}
	}
	Set("es")
	ok := es["确认"]
	delete(es, "确认")
	defer func() { es["确认"] = ok }()
	if T("取消") != "Cancelar" || T("确认") != en["确认"] {
		t.Errorf("T in Spanish: %q, and %q for one it lacks", T("取消"), T("确认"))
	}
	Set("en")
	if T("取消") != "Cancel" || T("比特币之外的名字") != "比特币之外的名字" {
		t.Errorf("T in English: %q, %q", T("取消"), T("比特币之外的名字"))
	}
}

// Traditional Chinese has every text English has, of the same arguments, in
// traditional characters. tools/hant.go writes them.
func TestTraditional(t *testing.T) {
	Set("zh-Hant")
	defer Set("")
	verbs := regexp.MustCompile(`%[-+# 0]*[0-9.*]*[a-zA-Z%]`)
	missing := 0
	for s := range en {
		if !hasHan(s) {
			continue
		}
		w, ok := hant[s]
		plain, _, _ := strings.Cut(s, "|")
		if !ok {
			missing++
		} else if !slices.Equal(verbs.FindAllString(plain, -1), verbs.FindAllString(w, -1)) {
			t.Errorf("%q: %q has other arguments", s, w)
		}
	}
	if missing > 0 {
		t.Errorf("%d texts have no traditional Chinese: run go run tools/hant.go at the root", missing)
	}
	for s, want := range map[string]string{"设置": "設定", "止盈止损": "停利停損", "警报": "警示", "画线设置": "畫線設定", "闪存": "閃存", "坐标|画线": "座標"} {
		if got := T(s); got != want {
			t.Errorf("%q is %q, want %q", s, got, want)
		}
	}
}
