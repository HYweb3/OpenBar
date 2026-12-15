package main

import (
	"sort"
	"strconv"
	"strings"
	"time"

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
	// textInput goes through gridEdit so a number typed while the grid is live
	// reaches the engine and the diagram in the same frame.
	textInput := func(key, placeholder, value string, set func(*gridSettings, string), width float32) {
		v := ui.NewSignal(value)
		ui.TextInput(v).OnChange(func() { a.gridEdit(func(cfg *gridSettings) { set(cfg, v.Peek()) }) }).Placeholder(placeholder).Key(key).
			Style(mygostyle.Width(width), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T(placeholder))
	}
	// defaults reads the live config at build/rebuild time instead of freezing
	// a snapshot when the dialog first opens.
	defaults := func() gridSettings { return gridDefaults(*cfg) }
	// segments rebuild their selected state from the live config. A plain
	// tradeSegments call freezes `cur` at build time, so clicking the other
	// choice changed the setting but left the old button raised — the two
	// direction buttons looked unclickable. Reading the model inside ui.Dynamic
	// makes the highlight follow the first publish after an edit.
	segments := func(key string, modes []tradeOption, current func() string, choose func(string)) {
		value := modelValue(a, current)
		ui.Dynamic(func() {
			tradeSegments(t, k, key, modes, value.Get(), false, choose)
		})
	}

	ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(14, 22, 24, 22)).Style(mygostyle.Gap(8)).Children(func() {
		ui.Text(lang.T("震荡网格在识别到的区间内，于中线下方挂买单、上方挂卖单；每档成交后在另一侧补一档，反复赚取区间波动。仅支持永续合约账户。")).
			Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

		// Status banner reflects the live engine state.
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(8, 10)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(6)).Children(func() {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				banner := func() string {
					prefix := lang.T("未运行")
					if g.On {
						prefix = lang.T("运行中")
					}
					dir := g.gridEffectiveDirection()
					src := lang.T("自动识别")
					if gridDefaults(g.Cfg).DirectionMode == gridDirManual {
						src = lang.T("手动指定")
					}
					// g.Status already carries the running direction after the
					// first poll. Prepending it again produced the duplicated
					// “方向 … · 方向 …” banner in the running-status tab.
					if strings.Contains(g.Status, gridDirectionLabel(dir)) {
						return prefix + " · " + g.Status
					}
					return prefix + " · " + lang.F("方向 %s（%s）", gridDirectionLabel(dir), src) + " · " + g.Status
				}
				ui.Text(modelValue(a, banner)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true)).Tooltip(modelValue(a, banner))
				ui.Show(modelValue(a, func() bool { return g.Error != "" }), func() {
					errText := modelValue(a, func() string { return g.Error })
					ui.Text(errText).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.down), mygostyle.SingleLine(true)).Tooltip(errText)
				})
			})
		})

		// The grid page has two sub-tabs. Settings keeps the whole configuration
		// form and the ladder; running status holds the account tables.
		subTab := modelValue(a, func() int { return a.gridSubTab })
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 0, 2, 0)).Children(func() {
			ui.Tabs(subTab, lang.T("设置"), lang.T("运行状态"), lang.T("任务管理"), lang.T("任务记录")).OnChange(func() {
				a.gridSubTab = subTab.Peek()
				a.publishUI()
			}).Key("grid-sub-tabs")
		})
		ui.Show(modelValue(a, func() bool { return a.gridSubTab == 0 }), func() {
			rule()
			ui.Text(lang.T("品种与账户")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

			// menuButton keeps both the chosen value and the button label bound to
			// the live config, so a pick repaints the button in the same frame.
			menuButton := func(key, emptyLabel string, current, display func() string, open *bool, items []gridChoice, pick func(*gridSettings, string)) {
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
								paperChoice(t, k, key+"-"+it.value, it.label, it.value == current(), false).OnClick(func() {
									*open = false
									a.gridEdit(func(cfg *gridSettings) { pick(cfg, it.value) })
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
					&g.SymbolMenu, items, func(c *gridSettings, v string) { c.Symbol = v })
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
					&g.IntervalMenu, items, func(c *gridSettings, v string) { c.Interval = v })
			})
			field("账户", func() {
				ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
					ui.Button(modelValue(a, func() string { return a.autoAccountLabelForID(cfg.AccountID) })).Key("grid-account").Style(mygostyle.Height(32), mygostyle.FontSize(12.5)).OnClick(func() { g.AccountMenu = !g.AccountMenu; a.publishUI() })
					ui.Show(modelValue(a, func() bool { return g.AccountMenu }), func() {
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2), mygostyle.Padding(4), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
							paperChoice(t, k, "grid-account-default", lang.T("API 默认账户"), strings.TrimSpace(cfg.AccountID) == "", false).OnClick(func() {
								g.AccountMenu = false
								a.gridEdit(func(c *gridSettings) { c.AccountID = "" })
							})
							for _, p := range a.realAccountProfiles() {
								pid := trading.ProfileID(p)
								paperChoice(t, k, "grid-account-"+pid, tradingProfileLabel(p), cfg.AccountID == pid, false).OnClick(func() {
									g.AccountMenu = false
									a.gridEdit(func(c *gridSettings) { c.AccountID = pid })
								})
							}
						})
					})
				})
			})

			rule()
			ui.Text(lang.T("方向")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
			field("判定方式", func() {
				modes := []tradeOption{{gridAuto, lang.T("自动判定")}, {gridDirManual, lang.T("人工设定")}}
				segments("grid-dir-mode", modes, func() string { return defaults().DirectionMode }, func(m string) {
					a.gridEdit(func(c *gridSettings) { c.DirectionMode = m })
				})
			})
			tradeRegion(a, func() bool { return defaults().DirectionMode == gridDirManual }, func() {
				if defaults().DirectionMode == gridDirManual {
					field("方向", func() {
						modes := []tradeOption{{gridBoth, lang.T("震荡（对称）")}, {gridShort, lang.T("偏空")}, {gridLong, lang.T("偏多")}}
						segments("grid-direction", modes, func() string { return defaults().Direction }, func(m string) {
							a.gridEdit(func(c *gridSettings) { c.Direction = m })
						})
					})
				} else {
					ui.Text(lang.T("自动识别：根据已收盘K线的趋势强度在震荡、偏空、偏多之间切换，连续两根K线确认后生效。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				}
			})

			rule()
			ui.Text(lang.T("震荡区间")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

			// The mode selects which fields exist; key the region on that mode so
			// the fields are rebuilt the moment the user switches segments.
			tradeRegion(a, func() string { return defaults().RangeMode }, func() {
				field("模式", func() {
					modes := []tradeOption{{gridAuto, lang.T("自动识别")}, {gridManual, lang.T("手动指定")}}
					segments("grid-range-mode", modes, func() string { return defaults().RangeMode }, func(m string) {
						a.gridEdit(func(c *gridSettings) { c.RangeMode = m })
					})
				})
				if defaults().RangeMode == gridManual {
					field("下沿", func() {
						textInput("grid-low", lang.T("区间下沿"), numberOr(g.LowText, cfg.ManualLow), func(c *gridSettings, v string) { g.LowText = v; c.ManualLow = realValue(v) }, 120)
					})
					field("上沿", func() {
						textInput("grid-high", lang.T("区间上沿"), numberOr(g.HighText, cfg.ManualHigh), func(c *gridSettings, v string) { g.HighText = v; c.ManualHigh = realValue(v) }, 120)
					})
				} else {
					field("回看根数", func() {
						textInput("grid-lookback", "20", strconv.Itoa(defaults().Lookback), func(c *gridSettings, v string) {
							if n, e := strconv.Atoi(v); e == nil && n > 0 {
								c.Lookback = n
							}
						}, 90)
					})
					field("宽度上限%", func() {
						textInput("grid-width", "3", strconv.FormatFloat(defaults().WidthPct, 'f', -1, 64), func(c *gridSettings, v string) {
							if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
								c.WidthPct = n
							}
						}, 90)
					})
					ui.Text(lang.T("最近 N 根 K 线的高低点，宽度不超过上限才算震荡；趋势行情不会挂单。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				}
			})

			rule()
			ui.Text(lang.T("挂单设置")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

			field("每侧档数", func() {
				textInput("grid-levels", "3", strconv.Itoa(defaults().Levels), func(c *gridSettings, v string) {
					if n, e := strconv.Atoi(v); e == nil && n > 0 {
						c.Levels = n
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
					segments("grid-step-mode", modes, func() string { return cur }, func(m string) {
						a.gridEdit(func(c *gridSettings) {
							if m == gridFixed {
								c.Step, c.StepPct = max(c.Step, g.Range.Step), 0
								if c.Step <= 0 {
									c.Step = defaults().Step
								}
								if c.Step <= 0 {
									c.Step = 1
								}
							} else {
								c.StepPct, c.Step = max(c.StepPct, 0.3), 0
							}
						})
					})
				})
				if cfg.Step > 0 {
					field("间隔价", func() {
						textInput("grid-step", "0", strconv.FormatFloat(cfg.Step, 'f', -1, 64), func(c *gridSettings, v string) { c.Step = realValue(v) }, 120)
					})
				} else {
					field("间隔%", func() {
						textInput("grid-step-pct", "0.3", strconv.FormatFloat(defaults().StepPct, 'f', -1, 64), func(c *gridSettings, v string) {
							if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
								c.StepPct = n
							}
						}, 90)
					})
				}
			})
			tradeRegion(a, func() string { return defaults().SizeMode }, func() {
				field("每档数量", func() {
					modes := []tradeOption{{gridPercent, lang.T("余额百分比")}, {gridFixed, lang.T("固定数量")}}
					segments("grid-size-mode", modes, func() string { return defaults().SizeMode }, func(m string) {
						a.gridEdit(func(c *gridSettings) { c.SizeMode = m })
					})
				})
				if defaults().SizeMode == gridFixed {
					field("数量", func() {
						textInput("grid-amount", "0", cfg.Amount, func(c *gridSettings, v string) { c.Amount = v }, 140)
					})
				} else {
					field("每档%", func() {
						textInput("grid-size-pct", "2", numberOr(g.SizePctText, defaults().SizePct*100), func(c *gridSettings, v string) {
							g.SizePctText = v
							if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
								c.SizePct = n / 100
							}
						}, 90)
					})
				}
			})

			field("单边费率%", func() {
				textInput("grid-fee", "0", strconv.FormatFloat(defaults().FeeRatePct, 'f', -1, 64), func(c *gridSettings, v string) {
					if n, e := strconv.ParseFloat(v, 64); e == nil && n >= 0 {
						c.FeeRatePct = n
					}
				}, 90)
			})
			ui.Text(lang.T("仅用于估算记录中的费用与盈亏，不向交易所收费；挂单零手续费账户请保持 0。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))

			rule()
			ui.Text(lang.T("中轴加密与底仓")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

			microValue := ui.NewSignal(cfg.CenterMicro)
			ui.Checkbox(microValue, lang.T("中轴微档：在中线上下各加两档（间隔 1/4），覆盖波动最频繁的中段")).OnChange(func() {
				v := microValue.Peek()
				a.gridEdit(func(c *gridSettings) { c.CenterMicro = v })
			}).Key("grid-center-micro").Style(mygostyle.NoShrink(true))
			ui.Text(lang.T("中段价格最常经过。开启后中轴附近挂单更密，成交更频繁，手续费与来回震荡次数也会上升。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))

			field("常驻底仓数量", func() {
				textInput("grid-base-qty", "0", cfg.BaseQty, func(c *gridSettings, v string) { c.BaseQty = strings.TrimSpace(v) }, 120)
			})
			if gridBaseQty(*cfg) > 0 {
				field("底仓方向", func() {
					modes := []tradeOption{{gridBoth, lang.T("跟随方向")}, {gridLong, lang.T("做多")}, {gridShort, lang.T("做空")}}
					cur := strings.ToLower(strings.TrimSpace(cfg.BaseSide))
					if cur != gridLong && cur != gridShort {
						cur = gridBoth
					}
					segments("grid-base-side", modes, func() string { return cur }, func(m string) {
						a.gridEdit(func(c *gridSettings) { c.BaseSide = m })
					})
				})
				ui.Text(lang.T("底仓在中轴附近以市价建立一次并长期持有，不设止盈、不随撤单平掉；留空 0 表示关闭。突破对冲仍会对冲净敞口。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
			}

			rule()
			ui.Text(lang.T("启动与风控")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

			autoValue := ui.NewSignal(cfg.AutoStart)
			ui.Checkbox(autoValue, lang.T("全自动：识别到震荡自动挂单，突破自动撤单停止")).OnChange(func() {
				v := autoValue.Peek()
				a.gridEdit(func(c *gridSettings) { c.AutoStart = v })
			}).Key("grid-auto").Style(mygostyle.NoShrink(true))
			hedgeValue := ui.NewSignal(cfg.HedgeOnBreak)
			ui.Checkbox(hedgeValue, lang.T("突破时按同等仓位对冲净持仓（可防止趋势亏损）")).OnChange(func() {
				v := hedgeValue.Peek()
				a.gridEdit(func(c *gridSettings) { c.HedgeOnBreak = v })
			}).Key("grid-hedge").Style(mygostyle.NoShrink(true))
			ui.Text(lang.T("对冲以市价 reduce-only 反向单锁定当前净持仓；不勾选则突破时只撤单停止。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
			recoverValue := ui.NewSignal(!gridDefaults(*cfg).StopOnBreak)
			ui.Checkbox(recoverValue, lang.T("突破后价格回到区间时自动恢复挂单（撤单等待，连续 3 次确认）")).OnChange(func() {
				v := recoverValue.Peek()
				a.gridEdit(func(c *gridSettings) { c.StopOnBreak = !v })
			}).Key("grid-recover").Style(mygostyle.NoShrink(true))
			ui.Text(lang.T("开启时突破只撤单不停机；价格回到原区间后自动重建挂单。关闭则沿用突破即停止。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
			ui.Text(lang.T("运行中修改配置即时生效：档位/方向/止盈按新设置重建；切换账户或品种会先停止当前任务，止盈保护单保留。自动方向需连续两根收盘 K 线确认。")).
				Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))

			// Start/stop swaps on g.On; key the row so the button flips immediately.
			tradeRegion(a, func() bool { return g.On }, func() {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(10), mygostyle.Padding(6, 0)).Children(func() {
					if g.On {
						ui.Button(lang.T("停止挂单")).Key("grid-stop").Style(mygostyle.Height(34), mygostyle.FontSize(13)).OnClick(func() { a.gridManualStop(); a.publishUI() })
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

		ui.Show(modelValue(a, func() bool { return a.gridSubTab == 1 }), func() {
			// Repeat the ladder at the top of running status so the live
			// price/order picture stays visible without switching tabs. This
			// uses the same gridDiagram (and state key) as the settings tab,
			// so both stay in sync while only one tab is mounted at a time.
			rule()
			ui.Text(lang.T("区间与挂单示意图")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
			a.gridDiagram(t, k, cfg)
			rule()
			a.gridAccountView(t, k, cfg)
		})

		ui.Show(modelValue(a, func() bool { return a.gridSubTab == 2 }), func() {
			a.gridTaskManagerView(t, k)
		})
		ui.Show(modelValue(a, func() bool { return a.gridSubTab == 3 }), func() {
			a.gridTaskJournalView(t, k)
		})
	})
}

// gridDiagramStateKey folds every setting and every live order/position into
// one key. The diagram is mounted inside ui.Dynamic, so a changed key rebuilds
// it on the next publishUI() instead of freezing the values from first paint.
func (a *application) gridDiagramStateKey(cfg *gridSettings) string {
	c := a.activeCell()
	sym, iv := "", ""
	if c != nil {
		sym, iv = c.symbol, c.interval
	}
	sc := gridDefaults(*cfg)
	r := a.gridPreviewRange(*cfg)
	parts := []string{
		sym, iv, cfg.Symbol, cfg.Interval, cfg.AccountID,
		sc.RangeMode, strconv.Itoa(sc.Lookback), strconv.FormatFloat(sc.WidthPct, 'f', -1, 64),
		strconv.FormatFloat(sc.ManualLow, 'f', -1, 64), strconv.FormatFloat(sc.ManualHigh, 'f', -1, 64),
		strconv.FormatFloat(sc.Step, 'f', -1, 64), strconv.FormatFloat(sc.StepPct, 'f', -1, 64),
		strconv.Itoa(sc.Levels), sc.SizeMode, strconv.FormatFloat(sc.SizePct, 'f', -1, 64), sc.Amount,
		sc.DirectionMode, sc.Direction, strconv.FormatFloat(sc.FeeRatePct, 'f', -1, 64),
		strconv.FormatBool(sc.CenterMicro), sc.BaseQty, sc.BaseSide,
		a.grid.Dir,
		strconv.FormatBool(sc.AutoStart), strconv.FormatBool(sc.HedgeOnBreak), strconv.Itoa(sc.MaxOrders),
		strconv.FormatBool(cfg.On),
		formatGridPrice(r.Low, r.Step), formatGridPrice(r.High, r.Step),
		formatGridPrice(r.Mid, r.Step), formatGridPrice(r.Step, r.Step),
		a.grid.LowText, a.grid.HighText, a.grid.StepText, a.grid.StepPctText, a.grid.SizePctText,
	}
	parts = append(parts, a.gridRuntimeDiagramKey(r)...)
	parts = append(parts, a.gridDiagramHeader(*cfg))
	return strings.Join(parts, "|")
}

// gridDiagramHeader identifies whose ladder the operator is looking at. With
// several accounts and grid tasks open, a bare price ladder is ambiguous: the
// same range on two tasks can mean different positions and orders. The header
// follows the selected task and the account that actually owns the orders.
func (a *application) gridDiagramHeader(cfg gridSettings) string {
	account, symbol := lang.T("未配置账户"), strings.TrimSpace(cfg.Symbol)
	id, err := a.gridViewIdentity(cfg)
	if err == nil {
		account = tradingProfileLabel(id.Config)
		if symbol == "" {
			symbol = id.Chart
		}
		if symbol == "" {
			symbol = id.Symbol
		}
	}
	task := strings.TrimSpace(a.grid.TaskName)
	if task == "" {
		task = a.gridTaskName(a.activeGridTask)
	}
	return lang.F("账户 %s · 网格任务 %s · 标的 %s", account, task, symbol)
}

// gridRuntimeDiagramKey adds live state that has no counterpart in settings:
// the current quote, open orders with their amounts, net position and the
// breakout/hedge outcome. Without these the ladder would ignore fills and
// risk-control changes after the grid was armed.
func (a *application) gridRuntimeDiagramKey(r gridRange) []string {
	g := &a.grid
	parts := []string{
		strconv.FormatBool(g.On), g.Status, g.Error,
		strconv.FormatBool(g.Breached), g.HedgeSide, g.BreachAt.Format(time.RFC3339Nano),
		trading.ProfileID(g.Identity.Config), g.Identity.Symbol, g.Identity.Chart,
	}
	if !g.On {
		return parts
	}
	orders := make([]string, 0, len(g.Orders))
	for cid, o := range g.Orders {
		if o == nil {
			continue
		}
		orders = append(orders, strings.Join([]string{
			cid, o.Slot, o.Side, o.Status, o.Amount,
			strconv.FormatBool(o.ReduceOnly), strconv.FormatBool(o.Submitted),
			formatGridPrice(o.Price, r.Step), formatGridPrice(o.PnL, r.Step),
			strconv.FormatBool(o.HasPnL), o.PairSig,
		}, ","))
	}
	sort.Strings(orders)
	parts = append(parts, strings.Join(orders, ";"))
	long, short, ok := a.gridPositions(g.Cfg)
	parts = append(parts, strconv.FormatFloat(long, 'f', -1, 64), strconv.FormatFloat(short, 'f', -1, 64), strconv.FormatBool(ok))
	parts = append(parts, formatGridPrice(a.gridDiagramPrice(g.Cfg), r.Step))
	return parts
}

// gridPositions totals the grid symbol's long and short exposure from the
// account snapshot. It is read-only and never mutates the cached state.
func (a *application) gridPositions(cfg gridSettings) (long, short float64, ok bool) {
	id, err := a.gridIdentity(cfg)
	if err != nil {
		return 0, 0, false
	}
	st := a.autoAccountStateFor(id.Config)
	long, short = gridPositionTotals(id, st)
	return long, short, true
}

// gridDiagramPrice prefers the live quote for the configured chart symbol and
// falls back to the position mark price when no quote is available.
func (a *application) gridDiagramPrice(cfg gridSettings) float64 {
	if q, ok := a.quotes[cfg.Symbol]; ok && validPrice(q.Last) {
		return q.Last
	}
	id, err := a.gridIdentity(cfg)
	if err != nil {
		return 0
	}
	st := a.autoAccountStateFor(id.Config)
	for _, p := range st.Positions {
		if p.Symbol == id.Symbol && validPrice(realValue(p.MarkPrice)) {
			return realValue(p.MarkPrice)
		}
	}
	return 0
}

func formatGridAmount(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// gridDiagram draws the price ladder the grid will hang: range edges, mid,
// each buy/sell level with its live amount and status, and the exact breakout
// action. It uses the live range/orders when running and a preview otherwise.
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
		dir := gridBoth
		if a.grid.On {
			dir = a.grid.gridEffectiveDirection()
		} else if sc.DirectionMode == gridDirManual {
			dir = sc.Direction
		}
		rungs := gridLadderRungs(r, sc.Levels, dir, sc.CenterMicro)
		orders := map[string]*gridOrder{}
		for _, o := range a.grid.Orders {
			if o == nil || o.Slot == "h" {
				continue
			}
			orders[gridOrderKey(o.Side, o.Price, gridRungStep(o, r.Step))] = o
		}
		// Opposite legs need not sit on a planned rung, so list any that are
		// not already shown as regular ladder orders.
		shown := map[*gridOrder]bool{}
		for _, rung := range rungs {
			if o := orders[gridRungKey(rung, r.Step)]; o != nil {
				shown[o] = true
			}
		}
		extra := make([]*gridOrder, 0)
		for _, o := range a.grid.Orders {
			if o == nil || o.Slot == "h" || shown[o] {
				continue
			}
			extra = append(extra, o)
		}
		sort.Slice(extra, func(i, j int) bool { return extra[i].Price > extra[j].Price })

		long, short, posOK := a.gridPositions(sc)
		net := long - short
		price := a.gridDiagramPrice(sc)
		stopPrefix := lang.T("撤单等待回区间自动恢复")
		if sc.StopOnBreak {
			stopPrefix = lang.T("撤单停止")
		}
		breakAction := stopPrefix
		if sc.HedgeOnBreak {
			if !posOK || mathAbs(net) <= 1e-12 {
				breakAction = stopPrefix + lang.T("（无净持仓，无需对冲）")
			} else if net > 0 {
				breakAction = stopPrefix + lang.F("，市价卖出 %s 对冲净多", formatGridAmount(net))
			} else {
				breakAction = stopPrefix + lang.F("，市价买入 %s 对冲净空", formatGridAmount(-net))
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
		priceRow := func(label, side string, price, step float64, o *gridOrder, planned bool) {
			tint, ink := k.field, t.Text
			if side == gridBuy {
				tint, ink = k.up.Alpha(0.16), k.upInk
			} else if side == gridSell {
				tint, ink = k.down.Alpha(0.16), k.downInk
			}
			amount, status := "", ""
			if o != nil {
				amount, status = o.Amount, lang.T("已挂单")
				if strings.TrimSpace(o.ClientID) == "" {
					status = lang.T("待提交")
				} else if o.Status == "filling" {
					status += " · " + lang.T("成交处理中")
				}
				if o.ReduceOnly {
					status += " · " + lang.T("补单")
				}
			} else if planned && a.grid.On {
				status = lang.T("未挂单")
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(22), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Padding(1, 6), mygostyle.Background(k.bg), mygostyle.Radius(4)).Children(func() {
				ui.Box().Style(mygostyle.Width(44)).Children(func() {
					if side != "" {
						tag(label, tint, ink, o != nil)
					}
				})
				ui.Text(formatGridPrice(price, step)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.Width(58), mygostyle.SingleLine(true))
				ui.Text(amount).Style(mygostyle.FontSize(10.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(62), mygostyle.SingleLine(true))
				ui.Text(status).Style(mygostyle.FontSize(10), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
			})
		}
		breakRow := func(label string, price float64) {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Padding(1, 6)).Children(func() {
				ui.Text(label).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.downInk), mygostyle.Width(44), mygostyle.SingleLine(true))
				ui.Text(formatGridPrice(price, r.Step)).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(58), mygostyle.SingleLine(true))
				ui.Text("→").Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				ui.Text(breakAction).Style(mygostyle.FontSize(10), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
			})
		}

		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 10, 10, 10), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
			header := modelValue(a, func() string { return a.gridDiagramHeader(*cfg) })
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 4, 0)).Children(func() {
				ui.Text(header).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600),
					mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0)).Tooltip(header)
			})
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2)).Children(func() {
				// Top-down: upper breakout, upper edge, sells (high to low), mid,
				// buys (high to low), lower edge, lower breakout. Micro rungs are
				// interleaved by price so the mid zone shows its real density.
				breakRow(lang.T("上突破"), r.High+r.Step)
				priceRow(lang.T("上沿"), "", r.High, r.Step, nil, false)
				sellRungs := make([]gridRung, 0)
				buyRungs := make([]gridRung, 0)
				for _, rung := range rungs {
					if rung.Side == gridSell {
						sellRungs = append(sellRungs, rung)
					} else {
						buyRungs = append(buyRungs, rung)
					}
				}
				sort.Slice(sellRungs, func(i, j int) bool { return sellRungs[i].Price > sellRungs[j].Price })
				sort.Slice(buyRungs, func(i, j int) bool { return buyRungs[i].Price > buyRungs[j].Price })
				sellNo, buyNo := 0, 0
				for _, rung := range sellRungs {
					sellNo++
					label := lang.F("卖%d", sellNo)
					if rung.Step > 0 {
						label = lang.F("微卖%d", sellNo)
					}
					priceRow(label, rung.Side, rung.Price, gridRungStep(&gridOrder{RungStep: rung.Step}, r.Step),
						orders[gridRungKey(rung, r.Step)], true)
				}
				priceRow(lang.T("中线"), "", r.Mid, r.Step, nil, false)
				for _, rung := range buyRungs {
					buyNo++
					label := lang.F("买%d", buyNo)
					if rung.Step > 0 {
						label = lang.F("微买%d", buyNo)
					}
					priceRow(label, rung.Side, rung.Price, gridRungStep(&gridOrder{RungStep: rung.Step}, r.Step),
						orders[gridRungKey(rung, r.Step)], true)
				}
				priceRow(lang.T("下沿"), "", r.Low, r.Step, nil, false)
				for _, o := range extra {
					label := lang.T("补单")
					side := o.Side
					if o.ReduceOnly {
						label = lang.T("补单")
					}
					priceRow(label, side, o.Price, gridRungStep(o, r.Step), o, false)
				}
				breakRow(lang.T("下突破"), r.Low-r.Step)
			})
		})

		summary := []string{lang.F("区间 %s – %s，中线 %s，间隔 %s",
			formatGridPrice(r.Low, r.Step), formatGridPrice(r.High, r.Step),
			formatGridPrice(r.Mid, r.Step), formatGridPrice(r.Step, r.Step))}
		if price > 0 {
			summary = append(summary, lang.F("当前价 %s", formatGridPrice(price, r.Step)))
		}
		if posOK {
			summary = append(summary, lang.F("多 %s / 空 %s", formatGridAmount(long), formatGridAmount(short)))
			if mathAbs(net) <= 1e-12 {
				summary = append(summary, lang.T("净持仓 0"))
			} else if net > 0 {
				summary = append(summary, lang.F("净多 %s", formatGridAmount(net)))
			} else {
				summary = append(summary, lang.F("净空 %s", formatGridAmount(-net)))
			}
		}
		if a.grid.On {
			summary = append(summary, lang.F("当前挂单 %d", a.grid.liveCount()))
		}
		ui.Text(modelValue(a, func() string { return strings.Join(summary, " · ") })).
			Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))

		if a.grid.On && a.grid.Breached {
			ui.Text(lang.F("已触发突破：%s", a.grid.Status)).Style(mygostyle.FontSize(11), mygostyle.TextColor(k.downInk))
		}
		buysTxt, sellsTxt := []string{}, []string{}
		for _, rung := range rungs {
			text := formatGridPrice(rung.Price, gridRungStep(&gridOrder{RungStep: rung.Step}, r.Step))
			if rung.Side == gridBuy {
				buysTxt = append(buysTxt, text)
			} else {
				sellsTxt = append(sellsTxt, text)
			}
		}
		ui.Text(modelValue(a, func() string {
			return lang.F("区间 %s – %s，中线 %s，间隔 %s；买单 %s；卖单 %s。突破处理：%s。",
				formatGridPrice(r.Low, r.Step), formatGridPrice(r.High, r.Step),
				formatGridPrice(r.Mid, r.Step), formatGridPrice(r.Step, r.Step),
				strings.Join(buysTxt, " / "), strings.Join(sellsTxt, " / "), breakAction)
		})).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
	})
}

// gridViewIdentity follows the live engine when the grid is armed, otherwise
// it resolves the draft account. The account panel must show the account that
// actually owns the orders, not a later toolbar selection.
func (a *application) gridViewIdentity(cfg gridSettings) (realIdentity, error) {
	if a.grid.On && strings.TrimSpace(trading.ProfileID(a.grid.Identity.Config)) != "" {
		return a.grid.Identity, nil
	}
	return a.gridIdentity(cfg)
}

type gridOpenRow struct {
	// timeText is the human-readable placement time shown in the first column.
	// sortKey is its epoch-ms value used for a newest-first, stable ordering:
	// the rows come from a map, so without a deterministic tie-break orders
	// with the same timestamp would shuffle on every repaint.
	timeText                          string
	sortKey                           int64
	slot, side, price, amount, status string
}

// gridOpenRows collects the ladder orders that belong to the grid. While
// running it uses the engine's own slots; when stopped it falls back to the
// account's open orders carrying the grid client-id prefix.
func (a *application) gridOpenRows(id realIdentity, st *autoAccountState) []gridOpenRow {
	rows := make([]gridOpenRow, 0)
	if a.grid.On {
		for _, o := range a.grid.Orders {
			if o == nil {
				continue
			}
			status := lang.T("已挂单")
			if !o.Submitted {
				status = lang.T("待提交")
			} else if o.Status == "filling" {
				status = lang.T("核对成交中")
			}
			if o.ReduceOnly {
				status += " · " + lang.T("补单")
			}
			// PlacedAt is set when the engine queues/sends the order. Local
			// time keeps the column compact and consistent with the venue
			// timestamps shown in the stopped-state branch below.
			tsText, tsKey := gridOrderTime(o.PlacedAt)
			rows = append(rows, gridOpenRow{
				timeText: tsText, sortKey: tsKey,
				slot: o.Slot, side: o.Side, price: formatGridPrice(o.Price, 0.00000001), amount: o.Amount, status: status,
			})
		}
	} else if st != nil {
		for _, o := range st.Orders {
			if !strings.HasPrefix(o.ClientID, "obg") || !a.gridClientIDInTask(o.ClientID, a.grid.TaskID) {
				continue
			}
			rows = append(rows, gridOpenRow{
				timeText: trading.OrderTimeCompact(o.Time), sortKey: trading.OrderTimeValue(o.Time),
				slot: o.ClientID, side: o.Side, price: o.Price, amount: o.Amount, status: o.Status,
			})
		}
	}
	// Newest first. Tie-break on slot so rows sharing a millisecond never
	// swap positions between repaints — the source is an unordered map.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].sortKey != rows[j].sortKey {
			return rows[i].sortKey > rows[j].sortKey
		}
		return rows[i].slot < rows[j].slot
	})
	return rows
}

// gridOrderTime renders a local placement time for the grid order table and
// returns its epoch-ms sort key. A zero timestamp (an order not yet sent)
// renders as a dash and sorts to the bottom.
func gridOrderTime(t time.Time) (string, int64) {
	if t.IsZero() {
		return "—", 0
	}
	return t.Local().Format("01-02 15:04:05"), t.UnixMilli()
}

// gridAccountViewKey is the refresh key for the balance/position/order/PnL
// panels. Every displayed value is projected into a comparable string so the
// panels repaint on the same publishUI() as the ladder diagram.
func (a *application) gridAccountViewKey(cfg gridSettings) string {
	id, err := a.gridViewIdentity(cfg)
	if err != nil {
		return "err|" + err.Error()
	}
	st := a.autoAccountStateFor(id.Config)
	parts := []string{
		trading.ProfileID(id.Config), id.Symbol, id.Chart,
		strconv.FormatBool(a.grid.On), st.Updated.Format(time.RFC3339Nano),
		st.BalanceErr, st.PositionErr, st.OrderErr,
	}
	for _, b := range st.Balances {
		parts = append(parts, b.Asset+":"+b.Total+":"+b.Free+":"+b.Locked+":"+b.CrossOpen+":"+b.IsoOpen)
	}
	for _, p := range st.Positions {
		parts = append(parts, p.Symbol+":"+p.Side+":"+p.PositionSide+":"+p.Amount+":"+p.EntryPrice+":"+p.MarkPrice+":"+p.UnrealizedPnL+":"+p.Leverage)
	}
	for _, r := range a.gridOpenRows(id, st) {
		parts = append(parts, strings.Join([]string{r.timeText, r.slot, r.side, r.price, r.amount, r.status}, ","))
	}
	// The manual-close draft is part of the view: opening it, changing its
	// percentage or cancelling it must rebuild the retained-mode tree.
	if d := a.gridClose; d != nil {
		parts = append(parts, "close:"+d.Key+":"+strconv.Itoa(d.Percent))
	} else {
		parts = append(parts, "close:none")
	}
	a.loadAutoOrders()
	for _, o := range a.autoOrders {
		if o.Key == a.gridJournalKey() {
			parts = append(parts, strings.Join([]string{
				o.Sig, o.Time, o.Status, strconv.FormatFloat(o.PnL, 'f', -1, 64),
				strconv.FormatBool(o.HasPnL), strconv.FormatFloat(o.FillPrice, 'f', -1, 64),
				o.FillTime, strconv.FormatBool(o.HasFill),
			}, ","))
		}
	}
	return strings.Join(parts, "|")
}

func (a *application) gridAccountView(t *ui.Theme, k palette, cfg *gridSettings) {
	key := modelValue(a, func() string { return a.gridAccountViewKey(*cfg) })
	ui.Dynamic(func() {
		key.Get()
		a.buildGridAccountView(t, k, *cfg)
	})
}

// gridExchangeConfirmed reports whether a journal row is an actual fill from
// the venue's order history. Submit/cancel rows are kept in the audit trail
// but must never be presented as trades. The status fallback covers rows
// written before the explicit confirmation flag existed.
func gridExchangeConfirmed(o autoOrderLog) bool {
	if o.HasFill {
		return true
	}
	return strings.Contains(o.Status, lang.T("已成交")) && !strings.Contains(o.Status, lang.T("提交"))
}

// gridFillTimeText shows the exchange's fill time when present, otherwise the
// journal time. Both render as a complete local date and time.
func gridFillTimeText(o autoOrderLog) string {
	if strings.TrimSpace(o.FillTime) != "" {
		if s := trading.OrderTimeText(o.FillTime); s != "—" {
			return s
		}
	}
	return trading.OrderTimeText(o.Time)
}

// gridVisibleBalances keeps USDT plus any asset with a non-zero amount. Empty
// dust rows from the exchange would otherwise bury the margin balance.
func gridVisibleBalances(balances []trading.Balance) []trading.Balance {
	out := make([]trading.Balance, 0, len(balances))
	for _, b := range balances {
		if strings.EqualFold(b.Asset, "USDT") || realValue(b.Total) != 0 || realValue(b.Free) != 0 || realValue(b.Locked) != 0 {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.EqualFold(out[i].Asset, "USDT") && !strings.EqualFold(out[j].Asset, "USDT")
	})
	return out
}

// gridSlotLabel renders an internal ladder slot id as a human-readable label.
// The engine stores "b1"/"s2"/"t"/"h" internally, but "t" means the opposite
// (take-profit) leg and is meaningless to the operator. Keep every audit row
// readable without changing the stored key used for upsert.
func gridSlotLabel(slot string) string {
	switch slot {
	case "t":
		return lang.T("补单")
	case "h":
		return lang.T("突破对冲")
	}
	if len(slot) >= 2 {
		if n, err := strconv.Atoi(slot[1:]); err == nil && n > 0 {
			switch slot[0] {
			case 'b':
				return lang.F("买%d", n)
			case 's':
				return lang.F("卖%d", n)
			}
		}
	}
	return slot
}

// gridTableCol is the shared definition of one column: the header and every
// data row consume the same widths and alignment, so they cannot drift apart.
type gridTableCol struct {
	text  string
	width float32
	end   bool
}

func (a *application) buildGridAccountView(t *ui.Theme, k palette, cfg gridSettings) {
	id, err := a.gridViewIdentity(cfg)
	if err != nil {
		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 10), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
			ui.Text(err.Error()).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.down))
		})
		return
	}
	st := a.autoAccountStateFor(id.Config)
	var unreal float64
	for _, p := range st.Positions {
		unreal += realValue(p.UnrealizedPnL)
	}
	labelText := func(text string, width float32, ink mygostyle.Color, alignEnd bool) {
		s := []mygostyle.Attr{mygostyle.FontSize(10.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.SingleLine(true)}
		if width > 0 {
			s = append(s, mygostyle.Width(width), mygostyle.NoShrink(true))
		} else {
			s = append(s, mygostyle.Grow(1), mygostyle.MinWidth(0))
		}
		if alignEnd {
			s = append(s, mygostyle.TextAlign(mygostyle.End))
		}
		ui.Text(text).Style(s...)
	}
	section := func(title string, build func()) {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(4), mygostyle.Padding(6, 8, 8, 8), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
			ui.Text(title).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
			build()
		})
	}
	header := func(cols []gridTableCol) {
		cells := make([]string, len(cols))
		for i, c := range cols {
			cells[i] = c.text
		}
		a.gridTableRow(t, labelText, cols, cells, nil, true, k)
	}
	row := func(cols []gridTableCol, cells []string, inks []mygostyle.Color) {
		a.gridTableRow(t, labelText, cols, cells, inks, false, k)
	}

	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
		section(lang.T("账户余额")+" · "+tradingProfileLabel(id.Config), func() {
			if st.Updated.IsZero() {
				ui.Text(lang.T("账户余额未刷新，等待下一次轮询")).Style(mygostyle.FontSize(11), mygostyle.TextColor(k.down))
			}
			if st.BalanceErr != "" {
				ui.Text(st.BalanceErr).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.down))
			}
			balCols := []gridTableCol{
				{lang.T("币种"), 62, false}, {lang.T("总额"), 0, true},
				{lang.T("可用"), 0, true}, {lang.T("冻结"), 0, true},
			}
			balances := gridVisibleBalances(st.Balances)
			if len(balances) == 0 {
				ui.Text(lang.T("暂无余额数据")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
			} else {
				header(balCols)
				for _, b := range balances {
					row(balCols, []string{b.Asset, b.Total, b.Free, b.Locked}, nil)
				}
			}
			ui.Text(lang.F("未实现盈亏 %s", signedAmountNoUnit(unreal))).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.TextColor(k.move(unreal)))
		})

		orders := a.gridOpenRows(id, st)
		section(lang.F("挂单情况 · %d 档", len(orders)), func() {
			cols := []gridTableCol{
				{lang.T("时间"), 92, false}, {lang.T("档位"), 62, false}, {lang.T("方向"), 48, false},
				{lang.T("价格"), 68, true}, {lang.T("数量"), 64, true}, {lang.T("状态"), 0, true},
			}
			if len(orders) == 0 {
				ui.Text(lang.T("暂无网格挂单")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				return
			}
			header(cols)
			for _, r := range orders {
				row(cols, []string{r.timeText, gridSlotLabel(r.slot), r.side, r.price, r.amount, r.status},
					[]mygostyle.Color{t.TextMuted, t.Text, k.move(mapSideValue(r.side)), t.Text, t.Text, t.TextMuted})
			}
		})

		positions := st.Positions
		section(lang.F("持仓 · %d 个", len(positions)), func() {
			cols := []gridTableCol{
				{lang.T("标的"), 88, false}, {lang.T("方向"), 48, false},
				{lang.T("数量"), 60, true}, {lang.T("开仓价"), 68, true},
				{lang.T("标记价"), 68, true}, {lang.T("盈亏"), 0, true},
			}
			if st.PositionErr != "" {
				ui.Text(st.PositionErr).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.down))
			}
			if len(positions) == 0 {
				ui.Text(lang.T("暂无持仓")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				return
			}
			header(cols)
			for _, p := range positions {
				pnl := realValue(p.UnrealizedPnL)
				row(cols, []string{p.Symbol, p.Side, p.Amount, p.EntryPrice, p.MarkPrice, signedAmountNoUnit(pnl)},
					[]mygostyle.Color{t.Text, k.move(mapSideValue(p.Side)), t.Text, t.TextMuted, t.TextMuted, k.move(pnl)})
				a.gridCloseActions(t, k, id, p)
			}
		})

		logs := make([]autoOrderLog, 0)
		for _, o := range a.autoOrders {
			// Only show fills with a real, non-zero quantity. A zero amount is
			// either a stale journal row or an order the venue never actually
			// filled, so keep it out of the trade history (and its P&L totals).
			if o.Key == a.gridJournalKey() && gridExchangeConfirmed(o) && o.Amount > 0 {
				logs = append(logs, o)
			}
		}
		cum := autoOrderCumulativePnL(logs)
		section(lang.F("网格成交明细 · %d 笔", len(logs)), func() {
			cols := []gridTableCol{
				{lang.T("时间"), 124, false}, {lang.T("档位"), 48, false},
				{lang.T("方向"), 44, false}, {lang.T("成交价"), 68, true},
				{lang.T("数量"), 60, true}, {lang.T("盈亏"), 64, true}, {lang.T("累计"), 0, true},
			}
			if len(logs) == 0 {
				ui.Text(lang.T("暂无交易所确认的成交")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				return
			}
			ui.Text(lang.T("仅列出交易所历史订单确认的实际成交；时间、成交价来自交易所，盈亏为按成交价估算并扣除预估手续费。")).
				Style(mygostyle.FontSize(10), mygostyle.TextColor(t.TextMuted))
			header(cols)
			for i, o := range logs {
				price := o.Price
				if o.FillPrice > 0 {
					price = o.FillPrice
				}
				pnlText, cumText := "", ""
				pnlInk, cumInk := t.TextMuted, t.TextMuted
				if o.HasPnL {
					pnlText, pnlInk = signedAmountNoUnit(o.PnL), k.move(o.PnL)
				}
				if cum[i] != 0 || o.HasPnL {
					cumText, cumInk = signedAmountNoUnit(cum[i]), k.move(cum[i])
				}
				row(cols, []string{gridFillTimeText(o), gridSlotLabel(o.Signal), o.Action, fmtFloat(price), fmtFloat(o.Amount), pnlText, cumText},
					[]mygostyle.Color{t.TextMuted, t.Text, k.move(mapSideValue(o.Action)), t.Text, t.Text, pnlInk, cumInk})
			}
		})
	})
}

// gridTableRow draws one aligned row from a shared column definition.
func (a *application) gridTableRow(t *ui.Theme, labelText func(string, float32, mygostyle.Color, bool), cols []gridTableCol, cells []string, inks []mygostyle.Color, isHeader bool, k palette) {
	s := []mygostyle.Attr{mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center), mygostyle.MinHeight(18)}
	if isHeader {
		s = append(s, mygostyle.BorderWidth(0, 0, 1, 0), mygostyle.BorderColor(k.line))
	}
	ui.Row().Style(s...).Children(func() {
		for i, c := range cols {
			text := ""
			if i < len(cells) {
				text = cells[i]
			}
			if !isHeader && c.text == lang.T("方向") {
				gridSideBadge(text, k, 10.5, c.width)
				continue
			}
			ink := t.Text
			if isHeader {
				ink = t.TextMuted
			} else if i < len(inks) {
				ink = inks[i]
			}
			labelText(text, c.width, ink, c.end)
		}
	})
}

// gridSideBadge renders a buy/sell direction as a coloured background tag,
// matching the real-trade order/fill tables. width <= 0 grows to fill.
func gridSideBadge(text string, k palette, size, width float32) {
	tint, ink := k.up, k.upInk
	if mapSideValue(text) < 0 {
		tint, ink = k.down, k.downInk
	}
	attrs := []mygostyle.Attr{mygostyle.NoShrink(true)}
	if width > 0 {
		attrs = append(attrs, mygostyle.Width(width))
	} else {
		attrs = append(attrs, mygostyle.Grow(1), mygostyle.MinWidth(0))
	}
	ui.Row().Style(append(attrs, mygostyle.Align(mygostyle.Center))...).Children(func() {
		ui.Box().Style(mygostyle.Padding(2, 6), mygostyle.Radius(4), mygostyle.Background(tint.Alpha(0.16))).Children(func() {
			ui.Text(text).Style(mygostyle.FontSize(size), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
		})
	})
}

// mapSideValue gives a stable colour sign for buy/sell/long/short labels.
func mapSideValue(side string) float64 {
	s := strings.ToLower(side)
	if strings.Contains(s, "sell") || strings.Contains(s, lang.T("卖出")) || strings.Contains(s, "short") || strings.Contains(s, lang.T("空")) {
		return -1
	}
	return 1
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
