package main

import (
	"strconv"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// gridView renders the oscillation grid panel inside the auto-trade dialog.
// It edits a.set.Grid directly and saves on start/stop and on explicit edits.
//
// Retained-mode note: plain Go values captured here are frozen until the tree
// rebuilds. Anything the user can change must therefore either bind to a
// modelValue signal (button labels, status, diagram) or live inside a
// tradeRegion keyed on the value that selects the branch. Every control calls
// publishUI() so those signals and regions refresh in the same frame.
func (a *application) gridView(t *ui.Theme, k palette) {
	cfg := &a.set.Grid
	g := &a.grid

	rule := func() {
		ui.Box().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Height(1)).Style(mygostyle.Margin(4, 0)).Style(mygostyle.Background(k.line))
	}
	field := func(label string, controls func()) {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.MinHeight(34)).Style(mygostyle.Gap(10)).Style(mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T(label)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(76), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
			ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(controls)
		})
	}
	textInput := func(key, placeholder, value string, set func(string), width float32) {
		v := ui.NewSignal(value)
		ui.TextInput(v).OnChange(func() { set(v.Peek()); a.publishUI() }).Placeholder(placeholder).Key(key).
			Style(mygostyle.Width(width), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T(placeholder))
	}
	// defaults reads the live config at build/rebuild time instead of freezing
	// a snapshot when the dialog first opens.
	defaults := func() gridSettings { return gridDefaults(*cfg) }

	ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(14, 22, 24, 22)).Style(mygostyle.Gap(8)).Children(func() {
		ui.Text(lang.T("震荡网格在识别到的区间内，于中线下方挂买单、上方挂卖单；每档成交后在另一侧补一档，反复赚取区间波动。仅支持永续合约账户。")).
			Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

		// Status banner reflects the live engine state.
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(8, 10)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(6)).Children(func() {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.Text(modelValue(a, func() string {
					if g.On {
						return lang.T("运行中") + " · " + g.Status
					}
					return lang.T("未运行") + " · " + g.Status
				})).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
				ui.Show(modelValue(a, func() bool { return g.Error != "" }), func() {
					ui.Text(modelValue(a, func() string { return g.Error })).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.down), mygostyle.SingleLine(true))
				})
			})
		})

		rule()
		ui.Text(lang.T("品种与账户")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		// menuButton keeps both the chosen value and the button label bound to
		// the live config, so a pick repaints the button in the same frame.
		menuButton := func(key, emptyLabel string, current, display func() string, open *bool, items []gridChoice, pick func(string)) {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.Button(modelValue(a, func() string {
					if strings.TrimSpace(display()) == "" {
						return emptyLabel
					}
					return display()
				})).Key(key).Style(mygostyle.Height(32), mygostyle.FontSize(12.5)).OnClick(func() { *open = !*open; a.publishUI() })
				ui.Show(modelValue(a, func() bool { return *open }), func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2), mygostyle.Padding(4), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
						for _, it := range items {
							it := it
							paperChoice(t, k, key+"-"+it.value, it.label, it.value == current(), g.On).OnClick(func() {
								pick(it.value)
								*open = false
								a.save()
								a.publishUI()
							})
						}
					})
				})
			})
		}
		field("品种", func() {
			items := []gridChoice{{"", lang.T("跟随图表品种")}}
			seen := map[string]bool{"": true}
			if c := a.activeCell(); c != nil && strings.TrimSpace(c.symbol) != "" && !seen[c.symbol] {
				items = append(items, gridChoice{c.symbol, c.symbol})
				seen[c.symbol] = true
			}
			for _, sym := range a.watchedSymbols() {
				if seen[sym] {
					continue
				}
				items = append(items, gridChoice{sym, sym})
				seen[sym] = true
			}
			if v := strings.TrimSpace(cfg.Symbol); v != "" && !seen[v] {
				items = append(items, gridChoice{v, v})
			}
			menuButton("grid-symbol", lang.T("跟随图表品种"),
				func() string { return cfg.Symbol }, func() string { return cfg.Symbol },
				&g.SymbolMenu, items, func(v string) { cfg.Symbol = v })
		})
		field("周期", func() {
			items := []gridChoice{{"", lang.T("跟随图表周期")}}
			seen := map[string]bool{"": true}
			for _, iv := range a.allIntervals() {
				if seen[iv.key] {
					continue
				}
				items = append(items, gridChoice{iv.key, iv.name()})
				seen[iv.key] = true
			}
			labelOf := func(v string) string {
				if iv, ok := intervalOf(v); ok {
					return iv.name()
				}
				return v
			}
			if v := strings.TrimSpace(cfg.Interval); v != "" && !seen[v] {
				items = append(items, gridChoice{v, labelOf(v)})
			}
			menuButton("grid-interval", lang.T("跟随图表周期"),
				func() string { return cfg.Interval }, func() string { return labelOf(cfg.Interval) },
				&g.IntervalMenu, items, func(v string) { cfg.Interval = v })
		})
		field("账户", func() {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.Button(modelValue(a, func() string { return a.autoAccountLabelForID(cfg.AccountID) })).Key("grid-account").Style(mygostyle.Height(32), mygostyle.FontSize(12.5)).OnClick(func() { g.AccountMenu = !g.AccountMenu; a.publishUI() })
				ui.Show(modelValue(a, func() bool { return g.AccountMenu }), func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2), mygostyle.Padding(4), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
						paperChoice(t, k, "grid-account-default", lang.T("API 默认账户"), strings.TrimSpace(cfg.AccountID) == "", false).OnClick(func() { cfg.AccountID = ""; g.AccountMenu = false; a.save(); a.publishUI() })
						for _, p := range a.realAccountProfiles() {
							pid := trading.ProfileID(p)
							paperChoice(t, k, "grid-account-"+pid, tradingProfileLabel(p), cfg.AccountID == pid, false).OnClick(func() { cfg.AccountID = pid; g.AccountMenu = false; a.save(); a.publishUI() })
						}
					})
				})
			})
		})

		rule()
		ui.Text(lang.T("震荡区间")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		// The mode selects which fields exist; key the region on that mode so
		// the fields are rebuilt the moment the user switches segments.
		tradeRegion(a, func() string { return defaults().RangeMode }, func() {
			field("模式", func() {
				modes := []tradeOption{{gridAuto, lang.T("自动识别")}, {gridManual, lang.T("手动指定")}}
				tradeSegments(t, k, "grid-range-mode", modes, defaults().RangeMode, g.On, func(m string) {
					cfg.RangeMode = m
					a.publishUI()
					a.save()
				})
			})
			if defaults().RangeMode == gridManual {
				field("下沿", func() {
					textInput("grid-low", lang.T("区间下沿"), numberOr(g.LowText, cfg.ManualLow), func(v string) { g.LowText = v; cfg.ManualLow = realValue(v) }, 120)
				})
				field("上沿", func() {
					textInput("grid-high", lang.T("区间上沿"), numberOr(g.HighText, cfg.ManualHigh), func(v string) { g.HighText = v; cfg.ManualHigh = realValue(v) }, 120)
				})
			} else {
				field("回看根数", func() {
					textInput("grid-lookback", "20", strconv.Itoa(defaults().Lookback), func(v string) {
						if n, e := strconv.Atoi(v); e == nil && n > 0 {
							cfg.Lookback = n
						}
					}, 90)
				})
				field("宽度上限%", func() {
					textInput("grid-width", "3", strconv.FormatFloat(defaults().WidthPct, 'f', -1, 64), func(v string) {
						if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
							cfg.WidthPct = n
						}
					}, 90)
				})
				ui.Text(lang.T("最近 N 根 K 线的高低点，宽度不超过上限才算震荡；趋势行情不会挂单。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
			}
		})

		rule()
		ui.Text(lang.T("挂单设置")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		field("每侧档数", func() {
			textInput("grid-levels", "3", strconv.Itoa(defaults().Levels), func(v string) {
				if n, e := strconv.Atoi(v); e == nil && n > 0 {
					cfg.Levels = n
				}
			}, 90)
		})
		tradeRegion(a, func() bool { return cfg.Step > 0 }, func() {
			field("间隔方式", func() {
				modes := []tradeOption{{gridPercent, lang.T("按百分比")}, {gridFixed, lang.T("按价格")}}
				cur := gridPercent
				if cfg.Step > 0 {
					cur = gridFixed
				}
				tradeSegments(t, k, "grid-step-mode", modes, cur, g.On, func(m string) {
					if m == gridFixed {
						cfg.Step, cfg.StepPct = max(cfg.Step, g.Range.Step), 0
						if cfg.Step <= 0 {
							cfg.Step = defaults().Step
						}
						if cfg.Step <= 0 {
							cfg.Step = 1
						}
					} else {
						cfg.StepPct, cfg.Step = max(cfg.StepPct, 0.3), 0
					}
					a.publishUI()
					a.save()
				})
			})
			if cfg.Step > 0 {
				field("间隔价", func() {
					textInput("grid-step", "0", strconv.FormatFloat(cfg.Step, 'f', -1, 64), func(v string) { cfg.Step = realValue(v) }, 120)
				})
			} else {
				field("间隔%", func() {
					textInput("grid-step-pct", "0.3", strconv.FormatFloat(defaults().StepPct, 'f', -1, 64), func(v string) {
						if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
							cfg.StepPct = n
						}
					}, 90)
				})
			}
		})
		tradeRegion(a, func() string { return defaults().SizeMode }, func() {
			field("每档数量", func() {
				modes := []tradeOption{{gridPercent, lang.T("余额百分比")}, {gridFixed, lang.T("固定数量")}}
				tradeSegments(t, k, "grid-size-mode", modes, defaults().SizeMode, g.On, func(m string) {
					cfg.SizeMode = m
					a.publishUI()
					a.save()
				})
			})
			if defaults().SizeMode == gridFixed {
				field("数量", func() {
					textInput("grid-amount", "0", cfg.Amount, func(v string) { cfg.Amount = v }, 140)
				})
			} else {
				field("每档%", func() {
					textInput("grid-size-pct", "2", numberOr(g.SizePctText, defaults().SizePct*100), func(v string) {
						g.SizePctText = v
						if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
							cfg.SizePct = n / 100
						}
					}, 90)
				})
			}
		})

		rule()
		ui.Text(lang.T("启动与风控")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		autoValue := ui.NewSignal(cfg.AutoStart)
		ui.Checkbox(autoValue, lang.T("全自动：识别到震荡自动挂单，突破自动撤单停止")).OnChange(func() { cfg.AutoStart = autoValue.Peek(); a.publishUI(); a.save() }).Key("grid-auto").Style(mygostyle.NoShrink(true))
		hedgeValue := ui.NewSignal(cfg.HedgeOnBreak)
		ui.Checkbox(hedgeValue, lang.T("突破时按同等仓位对冲净持仓（可防止趋势亏损）")).OnChange(func() { cfg.HedgeOnBreak = hedgeValue.Peek(); a.publishUI(); a.save() }).Key("grid-hedge").Style(mygostyle.NoShrink(true))
		ui.Text(lang.T("对冲以市价 reduce-only 反向单锁定当前净持仓；不勾选则突破时只撤单停止。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))

		// Start/stop swaps on g.On; key the row so the button flips immediately.
		tradeRegion(a, func() bool { return g.On }, func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(10), mygostyle.Padding(6, 0)).Children(func() {
				if g.On {
					ui.Button(lang.T("停止挂单")).Key("grid-stop").Style(mygostyle.Height(34), mygostyle.FontSize(13)).OnClick(func() { a.gridStop(lang.T("已手动停止")); a.publishUI() })
				} else {
					ui.Button(lang.T("启动挂单")).Key("grid-start").Style(mygostyle.Height(34), mygostyle.FontSize(13)).OnClick(func() {
						if reason := a.gridStart(); reason != "" {
							g.Error = reason
						}
						a.publishUI()
					})
				}
				ui.Text(modelValue(a, func() string { return lang.F("当前挂单 %d", a.grid.liveCount()) })).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Align(mygostyle.Center))
			})
		})
		rule()
		ui.Text(lang.T("区间与挂单示意图")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
		a.gridDiagram(t, k, cfg)
	})
}

// gridDiagramStateKey is the refresh key for the ladder diagram. It folds in
// every setting that can move a price level or change the drawn range, so any
// edit repaints the diagram on the next publishUI().
func (a *application) gridDiagramStateKey(cfg *gridSettings) string {
	c := a.activeCell()
	sym, iv := "", ""
	if c != nil {
		sym, iv = c.symbol, c.interval
	}
	sc := gridDefaults(*cfg)
	r := a.gridPreviewRange(*cfg)
	return strings.Join([]string{
		strconv.Itoa(len(a.grid.Orders)),
		sym, iv, cfg.Symbol, cfg.Interval,
		sc.RangeMode, strconv.Itoa(sc.Lookback), strconv.FormatFloat(sc.WidthPct, 'f', -1, 64),
		strconv.FormatFloat(sc.ManualLow, 'f', -1, 64), strconv.FormatFloat(sc.ManualHigh, 'f', -1, 64),
		strconv.FormatFloat(sc.Step, 'f', -1, 64), strconv.FormatFloat(sc.StepPct, 'f', -1, 64),
		strconv.Itoa(sc.Levels),
		formatGridPrice(r.Low, r.Step), formatGridPrice(r.High, r.Step),
		formatGridPrice(r.Mid, r.Step), formatGridPrice(r.Step, r.Step),
		a.grid.LowText, a.grid.HighText,
	}, "|")
}

// gridDiagram draws the price ladder the grid will hang: range edges, mid,
// each buy/sell level and the breakout lines, plus a short explanation. It
// uses the live range when running and a preview otherwise, so the operator
// can check the plan before arming real orders.
func (a *application) gridDiagram(t *ui.Theme, k palette, cfg *gridSettings) {
	stateKey := modelValue(a, func() string { return a.gridDiagramStateKey(cfg) })
	ui.Dynamic(func() {
		stateKey.Get()
		sc := gridDefaults(*cfg)
		r := a.gridPreviewRange(*cfg)
		if !r.Valid || r.Step <= 0 {
			ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 12), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
				ui.Text(lang.T("尚未形成区间：请设置有效的手动上下沿，或等待自动识别到震荡行情后查看示意图。")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
			})
			return
		}
		buys, sells := gridPlanPrices(r, sc.Levels)
		liveBuys, liveSells := map[float64]bool{}, map[float64]bool{}
		for _, o := range a.grid.Orders {
			if o != nil && o.Status != "" && o.Slot != "h" {
				p := roundPriceForGrid(o.Price, r.Step)
				if o.Side == gridBuy {
					liveBuys[p] = true
				} else {
					liveSells[p] = true
				}
			}
		}

		tag := func(text string, tint, ink mygostyle.Color, filled bool) {
			bg := k.field
			if filled {
				bg = tint
			}
			ui.Box().Style(mygostyle.Padding(1, 6), mygostyle.Radius(4), mygostyle.Background(bg)).Children(func() {
				ui.Text(text).Style(mygostyle.FontSize(10.5), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
			})
		}
		priceRow := func(label, side string, price float64, filled bool) {
			tint, ink := k.field, t.Text
			if side == gridBuy {
				tint, ink = k.up.Alpha(0.16), k.upInk
			} else if side == gridSell {
				tint, ink = k.down.Alpha(0.16), k.downInk
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(22), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Padding(1, 6), mygostyle.Background(k.bg), mygostyle.Radius(4)).Children(func() {
				ui.Box().Style(mygostyle.Width(44)).Children(func() {
					if side != "" {
						tag(label, tint, ink, filled)
					}
				})
				ui.Text(formatGridPrice(price, r.Step)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
				if filled {
					ui.Text(lang.T("已挂单")).Style(mygostyle.FontSize(10), mygostyle.TextColor(t.TextMuted))
				}
			})
		}

		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 10, 10, 10), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2)).Children(func() {
				// Top-down: upper breakout, upper edge, sells (high to low), mid,
				// buys (high to low), lower edge, lower breakout.
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Padding(1, 6)).Children(func() {
					ui.Text(lang.T("上突破")).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.downInk), mygostyle.Width(44), mygostyle.SingleLine(true))
					ui.Text(formatGridPrice(r.High+r.Step, r.Step)).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				})
				priceRow(lang.T("上沿"), "", r.High, false)
				for i := len(sells) - 1; i >= 0; i-- {
					priceRow(lang.F("卖%d", i+1), gridSell, sells[i], liveSells[roundPriceForGrid(sells[i], r.Step)])
				}
				priceRow(lang.T("中线"), "", r.Mid, false)
				// buys are built nearest-to-mid first, i.e. descending
				// (98, 96, 94...). Draw them top-down in that order so 买1 sits
				// just under the mid and the lowest rung hugs the lower edge —
				// mirroring the sell ladder above.
				for i := 0; i < len(buys); i++ {
					priceRow(lang.F("买%d", i+1), gridBuy, buys[i], liveBuys[roundPriceForGrid(buys[i], r.Step)])
				}
				priceRow(lang.T("下沿"), "", r.Low, false)
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Padding(1, 6)).Children(func() {
					ui.Text(lang.T("下突破")).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.downInk), mygostyle.Width(44), mygostyle.SingleLine(true))
					ui.Text(formatGridPrice(r.Low-r.Step, r.Step)).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				})
			})
		})

		buysTxt, sellsTxt := []string{}, []string{}
		for _, p := range buys {
			buysTxt = append(buysTxt, formatGridPrice(p, r.Step))
		}
		for _, p := range sells {
			sellsTxt = append(sellsTxt, formatGridPrice(p, r.Step))
		}
		ui.Text(modelValue(a, func() string {
			return lang.F("区间 %s – %s，中线 %s，间隔 %s；买单 %s；卖单 %s。价格越过上突破或下突破即撤单停止。",
				formatGridPrice(r.Low, r.Step), formatGridPrice(r.High, r.Step),
				formatGridPrice(r.Mid, r.Step), formatGridPrice(r.Step, r.Step),
				strings.Join(buysTxt, " / "), strings.Join(sellsTxt, " / "))
		})).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
	})
}

func numberOr(text string, value float64) string {
	if text != "" {
		return text
	}
	if value == 0 {
		return ""
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}
