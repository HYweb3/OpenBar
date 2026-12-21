package pine

import (
	"math"
	"strconv"
	"strings"
)

// The number patterns str.format's {0,number,…} and str.tostring's format
// take, as Java's DecimalFormat: 0 a digit always shown, # one shown when
// there is one, . the decimal point, , the grouping, % times 100 and ‰
// times 1000 with their sign, text in '…' as it is, and after a ; the
// prefix and suffix negative numbers take instead of a minus. Unlike Java,
// a number under 1 keeps its 0 before the point, as TradingView shows it.

// messageStyles are the named styles of str.format's number placeholders.
var messageStyles = map[string]string{"": "#,##0.###", "integer": "#,##0", "percent": "#,##0%", "currency": "$#,##0.00"}

// patternText is v written by pattern, or pattern itself where it is no
// pattern decimalText takes.
func patternText(v float64, pattern string) string {
	if text, ok := decimalText(v, pattern); ok {
		return text
	}
	return pattern
}

// subpattern is one side of a number pattern, its quotes undone.
type subpattern struct {
	prefix, body, suffix string
	multiplier           float64
}

// parseSubpattern reads p up to its first unquoted ;, giving what follows
// it as negative. ok is false where p is no pattern.
func parseSubpattern(p string) (sp subpattern, negative string, hasNegative, ok bool) {
	var prefix, body, suffix strings.Builder
	quoted, started, ended := false, false, false
	sp.multiplier = 1
	for i := 0; i < len(p); i++ {
		ch := p[i]
		if ch == '\'' {
			if i+1 < len(p) && p[i+1] == '\'' {
				i++
			} else {
				quoted = !quoted
				continue
			}
		} else if !quoted {
			switch {
			case strings.IndexByte("#0.,", ch) >= 0:
				if ended {
					return sp, "", false, false
				}
				started = true
				body.WriteByte(ch)
				continue
			case ch == '%' || strings.HasPrefix(p[i:], "‰"):
				if sp.multiplier != 1 {
					return sp, "", false, false
				}
				sp.multiplier = 100
				if ch != '%' {
					sp.multiplier = 1000
				}
			case ch == ';':
				negative, hasNegative = p[i+1:], true
				i = len(p)
				continue
			}
		}
		if started {
			ended = true
			suffix.WriteByte(ch)
		} else {
			prefix.WriteByte(ch)
		}
	}
	sp.prefix, sp.body, sp.suffix = prefix.String(), body.String(), suffix.String()
	return sp, negative, hasNegative, !quoted
}

// decimalText is v written by pattern; ok is false where pattern is not
// one OpenBar can write (an exponent, a misplaced 0 or #, two points).
func decimalText(v float64, pattern string) (text string, ok bool) {
	pos, negative, hasNegative, ok := parseSubpattern(pattern)
	if !ok || pos.body == "" {
		return "", false
	}
	negPrefix, negSuffix := "-"+pos.prefix, pos.suffix
	if hasNegative {
		neg, _, again, ok := parseSubpattern(negative)
		if !ok || again {
			return "", false
		}
		negPrefix, negSuffix = neg.prefix, neg.suffix
	}
	whole, fraction, decimal := strings.Cut(pos.body, ".")
	if strings.ContainsAny(fraction, ".,") || strings.HasSuffix(whole, ",") || strings.Contains(whole, ",,") {
		return "", false
	}
	group := 0
	if i := strings.LastIndexByte(whole, ','); i >= 0 {
		group = len(whole) - i - 1
	}
	whole = strings.ReplaceAll(whole, ",", "")
	if whole == "" && fraction == "" {
		return "", false
	}
	minInt, minFrac := strings.Count(whole, "0"), strings.Count(fraction, "0")
	if strings.Contains(strings.TrimLeft(whole, "#"), "#") || strings.Contains(strings.TrimLeft(fraction, "0"), "0") || len(fraction) > 100 || minInt > 100 {
		return "", false
	}
	v *= pos.multiplier
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return numText(v), true
	}
	digits := strconv.FormatFloat(math.Abs(v), 'f', len(fraction), 64)
	intPart, fracPart, _ := strings.Cut(digits, ".")
	for len(fracPart) > minFrac && strings.HasSuffix(fracPart, "0") {
		fracPart = fracPart[:len(fracPart)-1]
	}
	if len(intPart) < minInt {
		intPart = strings.Repeat("0", minInt-len(intPart)) + intPart
	}
	if group > 0 {
		var b strings.Builder
		for i, d := range intPart {
			if i > 0 && (len(intPart)-i)%group == 0 {
				b.WriteByte(',')
			}
			b.WriteRune(d)
		}
		intPart = b.String()
	}
	text = intPart
	if fracPart != "" || decimal && fraction == "" {
		text += "." + fracPart
	}
	if v < 0 && strings.Trim(intPart+fracPart, "0,") != "" { // rounded to nothing: no minus
		return negPrefix + text + negSuffix, true
	}
	return pos.prefix + text + pos.suffix, true
}

// formatNumber is str.tostring's v in format: a pattern, or one of the
// format.* kinds. tick is the market's, for format.mintick.
func formatNumber(v float64, format string, tick float64) string {
	switch format {
	case "", "inherit", "price":
		return numText(v)
	case "mintick":
		if math.IsNaN(v) {
			return "NaN"
		}
		d := max(0, int(math.Ceil(-math.Log10(tick)-1e-9)))
		return strconv.FormatFloat(math.Round(v/tick)*tick, 'f', d, 64)
	case "percent": // not times 100: 85.68 is 85.68%
		return patternText(v, "0.00") + "%"
	case "volume":
		for _, u := range []struct {
			size float64
			unit string
		}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
			if math.Abs(v) >= u.size {
				return patternText(v/u.size, "0.###") + u.unit
			}
		}
		return patternText(v, "0")
	}
	return patternText(v, format)
}
