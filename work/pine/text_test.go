package pine

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The values are TradingView's manual's and reference's, which the names
// after the expressions quote where a call's edges are not plain.
func TestTextFunctions(t *testing.T) {
	texts := []struct{ expr, want string }{
		{`str.substring("TradingView", 0, 7)`, "Trading"},
		{`str.substring("TradingView", 7)`, "View"},
		{`str.substring("TradingView", 7, 100)`, "View"}, // past the end: all of it
		{`str.substring("TradingView", na, 1)`, "T"},     // na begins at 0
		{`str.substring("TradingView", 11)`, ""},
		{`str.substring("上证指数", 1, 3)`, "证指"},
		{`str.substring(source = "a:b", begin_pos = str.pos("a:b", ":") + 1)`, "b"},
		{`str.replace("FTX:BTCUSD / FTX:BTCEUR", "FTX", "BINANCE", 0)`, "BINANCE:BTCUSD / FTX:BTCEUR"},
		{`str.replace("FTX:BTCUSD / FTX:BTCEUR", "FTX", "BINANCE", 1)`, "FTX:BTCUSD / BINANCE:BTCEUR"},
		{`str.replace("aaaa", "aa", "b", 1)`, "aab"}, // occurrences do not overlap
		{`str.replace("abc", "b", "x", 1)`, "abc"},   // no such occurrence
		{`str.replace("证券", "", "-", 1)`, "证-券"},
		{`str.replace("ab", "", "-", 3)`, "ab"},
		{`str.replace_all("a, b, c", ", ", "")`, "abc"},
		{`str.replace_all("012", "", "-")`, "-0-1-2-"},
		{`str.repeat("?", 3, ",")`, "?,?,?"},
		{`str.repeat("ab", 2)`, "abab"},
		{`str.repeat("ab", 0, ",")`, ""},
		{`str.trim(" \t ABC DEF\n ")`, "ABC DEF"},
		{`str.match("It's time to sell some NASDAQ:AAPL!", "[\\w]+:[\\w]+")`, "NASDAQ:AAPL"},
		{`str.match("abc", "[0-9]+")`, ""},
	}
	numbers := []struct {
		expr string
		want float64
	}{
		{`str.pos("TradingView", "View")`, 7},
		{`str.pos("上证指数", "指数")`, 2},
		{`str.pos("TradingView", "view")`, na},
		{`str.pos("TradingView", na)`, 0},
		{`str.startswith("BINANCE:BTCUSDT", "BINANCE") ? 1 : 0`, 1},
		{`str.startswith("BINANCE:BTCUSDT", "BTC") ? 1 : 0`, 0},
		{`str.endswith("BINANCE:BTCUSDT", "USDT") ? 1 : 0`, 1},
		{`str.endswith("BINANCE:BTCUSDT", "BINANCE") ? 1 : 0`, 0},
		{`str.tonumber("1234.50")`, 1234.5},
		{`str.tonumber("-.5")`, -0.5},
		{`str.tonumber("$1,234.50")`, na},
		{`str.tonumber("1e5")`, na},
		{`str.tonumber("")`, na},
	}
	var b strings.Builder
	b.WriteString("//@version=6\nindicator(\"x\")\n")
	for _, c := range texts {
		fmt.Fprintf(&b, "plot(%s == %q ? 1 : 0)\n", c.expr, c.want)
	}
	for _, c := range numbers {
		fmt.Fprintf(&b, "plot(%s)\n", c.expr)
	}
	_, m := run(t, b.String(), closes(1, 2))
	for i, c := range texts {
		t.Run(c.expr, func(t *testing.T) { checkPlot(t, m, i, 1, 1) })
	}
	for i, c := range numbers {
		t.Run(c.expr, func(t *testing.T) { checkPlot(t, m, len(texts)+i, c.want, c.want) })
	}
}

// Arguments that change from bar to bar are read on each.
func TestTextFunctionsByBar(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("x")
s = str.tostring(close)
plot(str.tonumber(str.substring(s, bar_index)))
plot(str.length(str.match("a12b345", close > 200 ? "[0-9]{3}" : "[0-9]+")))
`, closes(123, 456))
	checkPlot(t, m, 0, 123, 56)
	checkPlot(t, m, 1, 2, 3)
}

func TestTextFunctionErrors(t *testing.T) {
	for expr, want := range map[string]string{
		`str.substring("abc", 4)`:         "str.substring 的起点 4 超出了文字的长度 3",
		`str.substring("abc", -1)`:        "str.substring 的起点 -1 超出了文字的长度 3",
		`str.substring("abc", 2, 1)`:      "str.substring 的终点 1 在起点 2 前面",
		`str.repeat("ab", -1)`:            "str.repeat 的次数 -1 不能是负数",
		`str.repeat("ab", 2000000000)`:    "str.repeat 的结果超过了 40960 个字",
		`str.match("abc", "a(?=b)")`:      `str.match 用不了正则表达式 "a(?=b)"（不支持前后断言、反向引用和占有量词）`,
		`str.repeat("", 2000000000, ",")`: "str.repeat 的结果超过了 40960 个字",
	} {
		s, err := Compile("//@version=6\nindicator(\"x\")\nplot(str.length(" + expr + "))\n")
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		var re *RunError
		if m := s.Run(nil, closes(1), nil, 0, testEnv); !errors.As(m.Err, &re) || re.Msg != want {
			t.Errorf("%s: error %v, want %s", expr, m.Err, want)
		}
	}
	for expr, want := range map[string]string{
		`str.substring(close, 1)`:   "str.substring 的参数 source 要是文字",
		`str.substring("abc")`:      "str.substring 少了参数 begin_pos",
		`str.substring("abc", "b")`: "str.substring 的参数 begin_pos 要是数值",
		`str.repeat("a", 2, 3)`:     "str.repeat 的参数 separator 要是文字",
	} {
		if _, err := Compile("//@version=6\nindicator(\"x\")\nplot(str.length(" + expr + "))\n"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %s", expr, err, want)
		}
	}
}
