// Command stratcheck runs a shipped strategy script over real Binance
// history and prints its backtest statistics. It is a development tool for
// validating that a built-in strategy actually works before shipping it.
//
//	go run ./cmd/stratcheck -proxy -file ../work/indicators/strat_trend.pine -symbol BTCUSDT -interval 4h -pages 3
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"candle/market"
	"candle/pine"
	"candle/trading"
)

func main() {
	proxy := flag.Bool("proxy", false, "use the system proxy")
	file := flag.String("file", "", "strategy .pine file")
	symbol := flag.String("symbol", "BTCUSDT", "Binance symbol")
	interval := flag.String("interval", "4h", "kline interval")
	pages := flag.Int("pages", 3, "pages of 1000 bars")
	flag.Parse()
	if *file == "" {
		fmt.Fprintln(os.Stderr, "stratcheck: -file is required")
		os.Exit(2)
	}
	src, err := os.ReadFile(*file)
	if err != nil {
		fail(err)
	}
	script, err := pine.Compile(string(src))
	if err != nil {
		fail(err)
	}
	if !script.IsStrategy {
		fail(fmt.Errorf("%s is not a strategy", *file))
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	if *proxy {
		tr.Proxy = market.SystemProxy
	}
	b := market.Binance{HTTP: &http.Client{Transport: tr}}
	var bars []market.Bar
	ctx := context.Background()
	for page, end := 1, int64(0); page <= *pages; page++ {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		got, err := b.Klines(c, *symbol, *interval, end, 1000)
		cancel()
		if err != nil {
			fail(err)
		}
		if len(got) == 0 {
			break
		}
		bars = append(got, bars...)
		end = got[0].T - 1
		if len(got) < 1000 {
			break
		}
	}
	if len(bars) < 300 {
		fail(fmt.Errorf("only %d bars", len(bars)))
	}
	ivms := int64(4 * 3600_000)
	if iv, ok := market.ParseInterval(*interval); ok {
		ivms = iv.Ms()
	}
	minContract := 0.0
	if sp, ok := trading.OrderSpec(trading.Binance, *symbol); ok {
		minContract = sp.MinQty
	}
	env := pine.Env{Tick: 0.01, MinContract: minContract, Ticker: *symbol, IntervalMs: ivms, Period: *interval, Loc: time.UTC, LastClosed: true}
	res := script.Run(nil, bars, nil, 0, env).Strategy
	if res == nil {
		fail(fmt.Errorf("no strategy result"))
	}
	fmt.Printf("strategy=%s  symbol=%s  interval=%s  bars=%d\n", script.Title, *symbol, *interval, len(bars))
	fmt.Printf("range=%s .. %s\n", time.UnixMilli(bars[0].T).Format("2006-01-02"), time.UnixMilli(bars[len(bars)-1].T).Format("2006-01-02"))
	fmt.Printf("net=%+.2f%%  equity=%.2f  trades=%d  win=%.1f%%  PF=%.2f  maxDD=%.2f%%  sharpe=%.2f\n",
		res.NetProfitPct, res.Equity, res.TotalTrades, res.WinRate, res.ProfitFactor, res.MaxDrawdownPct, res.SharpeRatio)
	fmt.Printf("signals=%d\n", len(res.Signals))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "stratcheck:", err)
	os.Exit(1)
}
