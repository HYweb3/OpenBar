package pine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestFormatLabels(t *testing.T) {
	for _, tt := range []struct {
		name, format, args, want string
	}{
		{"sample", "Value={0,number,#.#}; count={1,number,integer}", "12.34, 1234.6", "Value=12.3; count=1,235"},
		{"integer rounding", "{0,number,integer} {1,number,integer}", "1.34, 1.52", "1 2"},
		{"default", "{0} {0,number}", "12345.6789", "12,345.679 12,345.679"},
		{"non-number formats", "{0,date,yyyy} {0,time,HH:mm} {0,choice,0#zero|1#one}", "1234.5", "1234.5 1234.5 1234.5"},
		{"non-number string", "{0,date,yyyy}", "\"date text\"", "date text"},
		{"nested choice fallback", "{0,choice,0#zero|1#{1}}", "1, \"one\"", "1}"},
		{"date quote fallback", "{0,date,yyyy 'o'clock'}", "1234.5", "1234.5"},
		{"literal opening brace", "{0", "1", "{0"},
		{"literal closing brace", "0}", "1", "0}"},
		{"negative placeholder", "{-1}", "1", "{-1}"},
		{"currency", "{0,number,currency} {1,number,currency}", "1340000, -1234.56", "$1,340,000.00 -$1,234.56"},
		{"percent", "{0,number,percent} {1,number,#,###.###%}", "0.1, 12.34567", "10% 1,234.567%"},
		{"digits", "{0,number,00000.00##} {1,number,#.##} {2,number,#.000}", "12.3, 0.5, 1", "00012.30 0.5 1.000"},
		{"grouping", "{0,number,#,##0.00} {1,number,0000,000.##}", "1234567.89, 12.5", "1,234,567.89 0,000,012.5"},
		{"round carry", "{0,number,#,##0.0} {1,number,#.##}", "999.96, 1.999", "1,000.0 2"},
		{"zero", "{0,number,#.#} {0,number,0.00}", "0", "0 0.00"},
		{"negative", "{0,number,#.##} {1,number,#.0}", "-12.345, -0.01", "-12.35 0.0"},
		{"unknown placeholder", "{x}", "1", "{x}"},
		{"per mille", "{0,number,0.0‰}", "0.123", "123.0‰"},
		{"quoted currency", "{0,number,'$',###.0000}", "1234.5", "$1,234.5000"},
		{"quoted numeric tokens", "{0,number,'#'0.0'%'}", "2", "#2.0%"},
		{"reordered repeated", "{1} {0,number,#.#} {1} {0,number,integer}", "12.34, \"Value\"", "Value 12.3 Value 12"},
		{"injection", "{0} {1}", "\"{1}\", \"safe\"", "{1} safe"},
		{"quotes", "'{0}' ''{0}'' '{'x'}'", "7", "{0} '7' {x}"},
		{"argument quote", "{1}{0}{1}", "\"Value\", \"'\"", "'Value'"},
		{"missing argument", "{2} {2,number,#.#} {0}", "7", "{2} {2,number,#.#} 7"},
		{"whitespace", "{0, number, integer}", "1234.6", "1,235"},
		{"nan", "{0} {0,number,currency}", "float(na)", "NaN NaN"},
		{"negative subpattern", "{0,number,0.0;(0.0)} {1,number,0.0;(0.0)} {1,number,+#.#;-#.#} {0,number,+#.#;-#.#}", "1.26, -1.26", "1.3 (1.3) -1.3 +1.3"},
		{"quoted semicolon", "{0,number,0';'}", "-2", "-2;"},
		{"pattern built by str.format", "OHLC4: '{'0,number,{0}'}'", "\"0.00##\"", "OHLC4: {0,number,0.00##}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := fmt.Sprintf("//@version=6\nindicator(\"format\")\ntext = str.format(%s, %s)\nlabel.new(bar_index, high, text)\nlog.info(text)\n", strconv.Quote(tt.format), tt.args)
			_, m := run(t, src, closes(1))
			labels := m.Labels()
			if len(labels) != 1 || labels[0].Text != tt.want {
				t.Fatalf("labels = %+v, want text %q", labels, tt.want)
			}
			if len(m.Logs) != 1 || m.Logs[0].Msg != tt.want {
				t.Fatalf("logs = %+v, want message %q", m.Logs, tt.want)
			}
		})
	}
}

func TestFormatErrors(t *testing.T) {
	for _, tt := range []struct{ format, args string }{
		{"{0,number,0.0E0}", "1"},
		{"{0,number,0;-0;-0}", "1"},
		{"{0,number,#.##.##}", "1"},
		{"{0,number,#.0#0}", "1"},
		{"{0,number,0#}", "1"},
		{"{0,number,foo}", "1"},
		{"{0,number,}", "1"},
		{"{0,number,#,}", "1"},
		{"{0,number,0.0}", "\"12\""},
	} {
		t.Run(tt.format+tt.args, func(t *testing.T) {
			s, err := Compile(fmt.Sprintf("//@version=6\nindicator(\"format\")\nlabel.new(bar_index, high, str.format(%s, %s))\n", strconv.Quote(tt.format), tt.args))
			if err != nil {
				t.Fatal(err)
			}
			m := s.Run(nil, closes(1), nil, 0, testEnv)
			var re *RunError
			if !errors.As(m.Err, &re) || re.Bar != 0 || !strings.Contains(re.Msg, "format") {
				t.Fatalf("error = %v, want format RunError on bar 0", m.Err)
			}
		})
	}
}

func TestFormatLogs(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("format logs")
log.info("{1}: {0,number,#.#}", 12.34, "Value")
log.warning("{0,number,integer}", 1234.6)
log.error("{0} {1}", "{1}", "safe")
log.info("It's {plain text}")
log.info("{0}", 12345.6789)
`, closes(1))
	want := []string{"Value: 12.3", "1,235", "{1} safe", "It's {plain text}", "12,345.679"}
	if len(m.Logs) != len(want) {
		t.Fatalf("logs = %+v", m.Logs)
	}
	for i, text := range want {
		if m.Logs[i].Msg != text {
			t.Errorf("log %d = %q, want %q", i, m.Logs[i].Msg, text)
		}
	}
}

func TestFormatEvaluatesArgumentsOnce(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("format arguments")
a = array.from(1.0, 2.0, 3.0)
text = str.format("{1} {0} {1}", array.shift(a), array.shift(a))
label.new(bar_index, high, text)
plot(array.size(a))
log.info(str.format("'{0}' ''"))
`, closes(1))
	labels := m.Labels()
	if len(labels) != 1 || labels[0].Text != "2 1 2" {
		t.Fatalf("labels = %+v, want text %q", labels, "2 1 2")
	}
	checkPlot(t, m, 0, 1)
	if len(m.Logs) != 1 || m.Logs[0].Msg != "{0} '" {
		t.Fatalf("logs = %+v", m.Logs)
	}
}
