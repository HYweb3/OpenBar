package main

import (
	"cmp"
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// allPositionRow is one held position together with the account it came from.
// The overview never mutates a position: closing and protective orders stay on
// the account's own 持仓 page, where the action can be tied to one credential.
type allPositionRow struct {
	Config   trading.Config
	Position trading.Position
}

// refreshAllPositions queries every saved API account, not the toolbar's
// current selection. One account failing never hides the others' positions.
func (a *application) refreshAllPositions() {
	defer a.publishUI()
	s := &a.trading
	if s.Busy {
		return
	}
	profiles := append([]trading.Config(nil), s.Profiles...)
	if len(profiles) == 0 {
		if saved, err := trading.LoadConfigs(a.tradingPath(), vault); err == nil {
			profiles = saved
		}
	}
	a.stopTrading()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	s.stop, s.Busy, s.operation = cancel, true, "portfolio"
	s.AutoAllPositions = true
	s.AllPositionDone = false
	s.AllPositionRows, s.AllPositionErrs = nil, nil
	gen := s.gen

	type result struct {
		cfg       trading.Config
		positions []trading.Position
		err       error
	}
	results := make([]result, len(profiles))
	a.spawn(func() {
		defer cancel()
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4) // stay gentle on shared API rate limits
		for i, cfg := range profiles {
			if strings.TrimSpace(cfg.APIKey) == "" {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(i int, cfg trading.Config) {
				defer wg.Done()
				defer func() { <-sem }()
				call, done := context.WithTimeout(ctx, 20*time.Second)
				defer done()
				client, err := a.tradingClient(cfg)
				if err != nil {
					results[i] = result{cfg: cfg, err: err}
					return
				}
				positions, err := client.Positions(call, "")
				results[i] = result{cfg: cfg, positions: positions, err: err}
			}(i, cfg)
		}
		wg.Wait()
		a.post(func() {
			defer a.publishUI()
			if gen != s.gen || !s.Open {
				return
			}
			s.Busy, s.stop = false, nil
			rows := make([]allPositionRow, 0)
			errs := make([]string, 0)
			for _, r := range results {
				if r.err != nil {
					errs = append(errs, tradingAccountName(r.cfg)+"："+friendlyTradeError(r.err))
					continue
				}
				for _, p := range r.positions {
					rows = append(rows, allPositionRow{Config: r.cfg, Position: p})
				}
			}
			s.AllPositionRows, s.AllPositionErrs, s.AllPositionDone = rows, errs, true
		})
	})
}

type portfolioViewState struct {
	done, busy bool
	rows       int
	errs       string
}

func (a *application) tradePortfolioView(t *ui.Theme, k palette) {
	s := &a.trading
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T("汇总所有已保存账户的持仓与未实现盈亏；点击刷新会重新查询每一个账户")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0))
		ui.Button(lang.T("刷新查询")).Key("trade-portfolio-refresh").Disabled(s.Busy).OnClick(func() { a.refreshAllPositions() })
	})
	tradeRegion(a, func() portfolioViewState {
		return portfolioViewState{s.AllPositionDone, s.Busy, len(s.AllPositionRows), strings.Join(s.AllPositionErrs, "；")}
	}, func() {
		if len(s.AllPositionErrs) > 0 {
			ui.Text(lang.F("查询不完整：%s", strings.Join(s.AllPositionErrs, "；"))).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(k.down), mygostyle.MaxWidth(820))
		}
		if !s.AllPositionDone {
			tradeEmpty(t, k, lang.T("点击刷新查询所有账户持仓"))
			return
		}
		if len(s.AllPositionRows) == 0 {
			tradeEmpty(t, k, lang.T("没有持仓"))
			return
		}
		cols := []tradeCol{{"账户", 0, false}, {"品种", 120, false}, {"方向", 40, false}, {"数量", 54, true}, {"杠杆", 42, true},
			{"开仓价", 58, true}, {"标记价", 58, true}, {"强平价", 58, true}, {"未实现盈亏", 64, true},
			{"", tradeButtonsW(t, "平仓"), true}}
		a.tradeTable(t, k, "trade-portfolio", cols, len(s.AllPositionRows), func(i int, cell func(int, func())) {
			r := s.AllPositionRows[i]
			p := r.Position
			cell(0, func() {
				ui.Column().Style(mygostyle.Gap(2), mygostyle.MinWidth(0)).Children(func() {
					ui.Text(tradingAccountName(r.Config)).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
					env := lang.T("实盘")
					if r.Config.Demo {
						env = lang.T("模拟盘")
					}
					ui.Text(brokerName(r.Config.Exchange)+" · "+marketName(r.Config)+" · "+env).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				})
			})
			cell(1, func() { tradeCellText(p.Symbol, t.Text) })
			cell(2, func() { tradeCellText(tradeWord(p.Side), tradeSideInk(t, k, p.Side)) })
			cell(3, func() {
				tradeCellText(trading.BaseAmount(r.Config.Exchange, r.Config.Market, p.Symbol, p.Amount), t.Text)
			})
			cell(4, func() { tradeCellText(tradeLeverageText(p.Leverage), t.Text) })
			cell(5, func() { tradeCellText(p.EntryPrice, t.Text) })
			cell(6, func() { tradeCellText(p.MarkPrice, t.Text) })
			cell(7, func() { tradeCellText(cmp.Or(p.LiquidationPrice, "—"), t.TextMuted) })
			ink := t.Text
			if v, err := strconv.ParseFloat(p.UnrealizedPnL, 64); err == nil && v != 0 {
				ink = k.move(v)
			}
			cell(8, func() { tradeCellText(p.UnrealizedPnL, ink) })
			cell(9, func() {
				ui.Button(lang.T("平仓")).Key("trade-portfolio-close-" + strconv.Itoa(i)).Disabled(modelValue(a, func() bool { return !s.Enabled || s.Busy })).OnClick(func() {
					a.tradeReviewUI(tradeAction{
						Kind:       "close",
						OwnAccount: true,
						Position:   p,
						Identity: tradingIdentity{
							Config: r.Config, Symbol: p.Symbol, OrderSymbol: p.Symbol, PositionSymbol: p.Symbol,
						},
					})
				})
			})
		})
		totals := allPositionTotals(s.AllPositionRows)
		if len(totals) > 0 {
			parts := make([]string, 0, len(totals))
			for _, total := range totals {
				sign := ""
				if total.value > 0 {
					sign = "+"
				}
				parts = append(parts, total.quote+" "+sign+fmtFloat(total.value))
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Padding(6, 14), mygostyle.Radius(8), mygostyle.Background(k.field)).Children(func() {
				ui.Text(lang.T("未实现盈亏合计（按计价币）")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
				ui.Text(strings.Join(parts, "  ·  ")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.Grow(1))
			})
		}
	})
	ui.Text(lang.T("平仓使用各持仓所属账户；下单、撤单与止盈止损请到对应交易所账户的持仓页")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.MaxWidth(820))
}

type positionPnLTotal struct {
	quote string
	value float64
}

// positionQuoteAsset normalizes venue symbol spellings onto their quote coin
// so totals are never added across unlike currencies.
func positionQuoteAsset(symbol string) string {
	norm := strings.ToUpper(strings.TrimSpace(symbol))
	norm = strings.TrimSuffix(norm, ".P")
	parts := strings.FieldsFunc(norm, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	quote := ""
	if len(parts) > 0 {
		quote = parts[len(parts)-1]
		switch quote {
		case "SWAP", "PERP", "PERPETUAL", "FUTURE", "FUTURES":
			if len(parts) > 1 {
				quote = parts[len(parts)-2]
			}
		}
	}
	assets := []string{"USDT", "USDC", "FDUSD", "BUSD", "TUSD", "USD"}
	for _, asset := range assets {
		if quote == asset {
			return asset
		}
	}
	// TUSD is only accepted as a whole quote part: XBTUSD ends in "TUSD"
	// but Kraken quotes that instrument in USD.
	for _, asset := range []string{"USDT", "USDC", "FDUSD", "BUSD", "USD"} {
		if strings.HasSuffix(norm, asset) {
			return asset
		}
	}
	return ""
}

func allPositionTotals(rows []allPositionRow) []positionPnLTotal {
	sums := map[string]float64{}
	for _, r := range rows {
		v, err := strconv.ParseFloat(strings.ReplaceAll(r.Position.UnrealizedPnL, ",", ""), 64)
		if err != nil {
			continue
		}
		quote := positionQuoteAsset(r.Position.Symbol)
		if quote == "" {
			quote = "—"
		}
		sums[quote] += v
	}
	out := make([]positionPnLTotal, 0, len(sums))
	for quote, value := range sums {
		out = append(out, positionPnLTotal{quote: quote, value: value})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].quote == "—" {
			return false
		}
		if out[j].quote == "—" {
			return true
		}
		return out[i].quote < out[j].quote
	})
	return out
}
