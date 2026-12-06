// Command pinecheck compiles and runs Pine Script v5/v6 snippets on synthetic
// bars to reproduce compatibility issues offline.
//
// Usage:
//
//	go run ./cmd/pinecheck script.pine
//	go run ./cmd/pinecheck -markdown < issue.md
//	go run ./cmd/pinecheck - < script.pine
package main

import (
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"candle/market"
	"candle/pine"
)

func main() {
	barsN := flag.Int("bars", 600, "number of synthetic 1h bars to run on")
	markdown := flag.Bool("markdown", false, "extract fenced ```pine / ```pinescript code blocks from input")
	flag.Parse()

	src, err := readInput(flag.Args())
	if err != nil {
		fmt.Fprintf(os.Stderr, "pinecheck: %v\n", err)
		os.Exit(2)
	}

	var snippets []string
	if *markdown {
		snippets = extractPineBlocks(src)
		if len(snippets) == 0 {
			fmt.Println("No ```pine / ```pinescript code blocks found.")
			return
		}
	} else {
		snippets = []string{src}
	}

	bars := syntheticBars(*barsN)
	failed := false
	for i, code := range snippets {
		if len(snippets) > 1 {
			fmt.Printf("### Snippet %d\n\n", i+1)
		}
		res := checkSnippet(code, bars)
		fmt.Print(res.format())
		if len(snippets) > 1 && i < len(snippets)-1 {
			fmt.Println()
		}
		if res.compileErr != nil || res.runErr != nil {
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

type result struct {
	title      string
	version    int
	isStrategy bool
	plots      int
	shapes     int
	tables     int
	logs       []pine.LogEntry
	warnings   []string
	compileErr error
	runErr     error
	compileDur time.Duration
	runDur     time.Duration
	bars       int
}

func checkSnippet(src string, bars []market.Bar) result {
	t0 := time.Now()
	s, err := pine.Compile(src)
	res := result{compileDur: time.Since(t0), bars: len(bars)}
	if err != nil {
		res.compileErr = err
		return res
	}
	res.title = s.Title
	res.version = s.Version
	res.isStrategy = s.IsStrategy
	res.plots = len(s.Plots)
	res.shapes = len(s.Shapes)
	for _, w := range s.Warnings {
		res.warnings = append(res.warnings, w.Error())
	}
	t1 := time.Now()
	env := pine.Env{
		Tick:       0.01,
		Ticker:     "BTCUSDT",
		IntervalMs: 3_600_000,
		Period:     "60",
		Loc:        time.UTC,
		LastClosed: true,
	}
	m := s.Run(nil, bars, nil, 0, env)
	res.runDur = time.Since(t1)
	res.runErr = m.Err
	res.logs, res.tables = m.Logs, len(m.Tables())
	return res
}

func (r result) format() string {
	var b strings.Builder
	if r.compileErr != nil {
		fmt.Fprintf(&b, "Status: COMPILE ERROR (%s)\n", r.compileDur.Round(time.Microsecond))
		fmt.Fprintf(&b, "Error: %s\n", r.compileErr.Error())
		return b.String()
	}
	kind := "indicator"
	if r.isStrategy {
		kind = "strategy"
	}
	if r.runErr != nil {
		fmt.Fprintf(&b, "Status: RUNTIME ERROR (%s compile, %s run on %d bars)\n",
			r.compileDur.Round(time.Microsecond), r.runDur.Round(time.Microsecond), r.bars)
		fmt.Fprintf(&b, "Script: %q (v%d %s)\n", r.title, r.version, kind)
		if e, ok := r.runErr.(*pine.RunError); ok {
			fmt.Fprintf(&b, "Error (bar %d): %s\n", e.Bar, e.Msg)
		} else {
			fmt.Fprintf(&b, "Error: %s\n", r.runErr.Error())
		}
	} else {
		fmt.Fprintf(&b, "Status: OK (%s compile, %s run on %d bars)\n",
			r.compileDur.Round(time.Microsecond), r.runDur.Round(time.Microsecond), r.bars)
		fmt.Fprintf(&b, "Script: %q (v%d %s, %d plots, %d shapes, %d tables)\n",
			r.title, r.version, kind, r.plots, r.shapes, r.tables)
	}
	if len(r.logs) > 0 {
		const shown = 20
		fmt.Fprintf(&b, "Logs (%d, newest %d):\n", len(r.logs), min(shown, len(r.logs)))
		for _, l := range r.logs[max(0, len(r.logs)-shown):] {
			fmt.Fprintf(&b, "- [%s] bar %d: %s\n", l.Level, l.Bar, l.Msg)
		}
	}
	if len(r.warnings) > 0 {
		fmt.Fprintf(&b, "Warnings (%d):\n", len(r.warnings))
		for _, w := range r.warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	return b.String()
}

func readInput(args []string) (string, error) {
	if len(args) == 0 || args[0] == "-" {
		data, err := io.ReadAll(os.Stdin)
		return string(data), err
	}
	data, err := os.ReadFile(args[0])
	return string(data), err
}

// extractPineBlocks pulls fenced ```pine / ```pinescript / ```pinescript5 /
// ```pinescript6 blocks (or any fenced block containing //@version=) out of Markdown.
func extractPineBlocks(md string) []string {
	var blocks []string
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	inBlock := false
	langTag := ""
	var cur []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inBlock {
			if rest, ok := strings.CutPrefix(trimmed, "```"); ok {
				inBlock = true
				langTag = strings.ToLower(strings.TrimSpace(rest))
				cur = cur[:0]
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") {
			code := strings.TrimSpace(strings.Join(cur, "\n"))
			isPineLang := langTag == "pine" || strings.HasPrefix(langTag, "pinescript")
			hasPineHeader := strings.Contains(code, "//@version=")
			if code != "" && (isPineLang || (langTag == "" && hasPineHeader)) {
				blocks = append(blocks, code)
			}
			inBlock = false
			continue
		}
		cur = append(cur, line)
	}
	return blocks
}

func syntheticBars(n int) []market.Bar {
	if n < 10 {
		n = 10
	}
	r := rand.New(rand.NewPCG(1, 2))
	const ivMs int64 = 3_600_000
	end := int64(1760000000000) / ivMs * ivMs
	bars := make([]market.Bar, n)
	price := 80000.0
	for i := range bars {
		o := price
		c := o * (1 + (r.Float64()-0.5)*0.012)
		bars[i] = market.Bar{
			T: end - int64(n-1-i)*ivMs,
			O: o, C: c,
			H: max(o, c) * (1 + r.Float64()*0.004),
			L: min(o, c) * (1 - r.Float64()*0.004),
			V: 200 + r.Float64()*1800,
		}
		price = c
	}
	return bars
}
