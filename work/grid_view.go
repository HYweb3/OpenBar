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
func (a *application) gridView(t *ui.Theme, k palette) {
	cfg := &a.set.Grid
	g := &a.grid
	s := gridDefaults(*cfg)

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
		ui.TextInput(v).OnChange(func() { set(v.Peek()) }).Placeholder(placeholder).Key(key).
			Style(mygostyle.Width(width), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T(placeholder))
	}

	ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(14, 22, 24, 22)).Style(mygostyle.Gap(8)).Children(func() {
		ui.Text(lang.T("震荡网格在识别到的区间内，于中线下方挂买单、上方挂卖单；每档成交后在另一侧补一档，反复赚取区间波动。仅支持永续合约账户。")).
			Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

		// Status banner reflects the live engine state.
		status := g.Status
		if !g.On && status == "" {
			status = lang.T("未运行")
		}
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(8, 10)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(6)).Children(func() {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.Text(modelValue(a, func() string {
					if g.On {
						return lang.T("运行中") + " · " + g.Status
					}
					return lang.T("未运行") + " · " + g.Status
				})).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
				if g.Error != "" {
					ui.Text(modelValue(a, func() string { return g.Error })).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.down), mygostyle.SingleLine(true))
				}
			})
		})

		rule()
		ui.Text(lang.T("品种与账户")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		// Symbol and interval inherit from the active chart when left blank.
		field("品种", func() {
			v := ui.NewSignal(cfg.Symbol)
			ui.TextInput(v).OnChange(func() { cfg.Symbol = v.Peek() }).Placeholder(lang.T("图表品种")).Key("grid-symbol").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("品种"))
		})
		field("周期", func() {
			v := ui.NewSignal(cfg.Interval)
			ui.TextInput(v).OnChange(func() { cfg.Interval = v.Peek() }).Placeholder("1h").Key("grid-interval").Style(mygostyle.Width(120), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("周期"))
		})
		field("账户", func() {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.Button(modelValue(a, func() string { return a.autoAccountLabelForID(cfg.AccountID) })).Key("grid-account").Style(mygostyle.Height(32), mygostyle.FontSize(12.5)).OnClick(func() { g.AccountMenu = !g.AccountMenu })
				ui.Show(modelValue(a, func() bool { return g.AccountMenu }), func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2), mygostyle.Padding(4), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
						paperChoice(t, k, "grid-account-default", lang.T("API 默认账户"), strings.TrimSpace(cfg.AccountID) == "", false).OnClick(func() { cfg.AccountID = ""; g.AccountMenu = false; a.save() })
						for _, p := range a.realAccountProfiles() {
							pid := trading.ProfileID(p)
							paperChoice(t, k, "grid-account-"+pid, tradingProfileLabel(p), cfg.AccountID == pid, false).OnClick(func() { cfg.AccountID = pid; g.AccountMenu = false; a.save() })
						}
					})
				})
			})
		})

		rule()
		ui.Text(lang.T("震荡区间")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		field("模式", func() {
			modes := []tradeOption{{gridAuto, lang.T("自动识别")}, {gridManual, lang.T("手动指定")}}
			cur := cfg.RangeMode
			if cur == "" {
				cur = gridAuto
			}
			tradeSegments(t, k, "grid-range-mode", modes, cur, g.On, func(m string) {
				cfg.RangeMode = m
				a.publishUI()
				a.save()
			})
		})
		if cfg.RangeMode == gridManual {
			field("下沿", func() {
				textInput("grid-low", lang.T("区间下沿"), numberOr(g.LowText, cfg.ManualLow), func(v string) { g.LowText = v; cfg.ManualLow = realValue(v) }, 120)
			})
			field("上沿", func() {
				textInput("grid-high", lang.T("区间上沿"), numberOr(g.HighText, cfg.ManualHigh), func(v string) { g.HighText = v; cfg.ManualHigh = realValue(v) }, 120)
			})
		} else {
			field("回看根数", func() {
				textInput("grid-lookback", "20", strconv.Itoa(s.Lookback), func(v string) {
					if n, e := strconv.Atoi(v); e == nil && n > 0 {
						cfg.Lookback = n
					}
				}, 90)
			})
			field("宽度上限%", func() {
				textInput("grid-width", "3", strconv.FormatFloat(s.WidthPct, 'f', -1, 64), func(v string) {
					if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
						cfg.WidthPct = n
					}
				}, 90)
			})
			ui.Text(lang.T("最近 N 根 K 线的高低点，宽度不超过上限才算震荡；趋势行情不会挂单。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
		}

		rule()
		ui.Text(lang.T("挂单设置")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		field("每侧档数", func() {
			textInput("grid-levels", "3", strconv.Itoa(s.Levels), func(v string) {
				if n, e := strconv.Atoi(v); e == nil && n > 0 {
					cfg.Levels = n
				}
			}, 90)
		})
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
						cfg.Step = s.Step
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
				textInput("grid-step-pct", "0.3", strconv.FormatFloat(s.StepPct, 'f', -1, 64), func(v string) {
					if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
						cfg.StepPct = n
					}
				}, 90)
			})
		}
		field("每档数量", func() {
			modes := []tradeOption{{gridPercent, lang.T("余额百分比")}, {gridFixed, lang.T("固定数量")}}
			cur := cfg.SizeMode
			if cur == "" {
				cur = gridPercent
			}
			tradeSegments(t, k, "grid-size-mode", modes, cur, g.On, func(m string) {
				cfg.SizeMode = m
				a.publishUI()
				a.save()
			})
		})
		if cfg.SizeMode == gridFixed {
			field("数量", func() {
				textInput("grid-amount", "0", cfg.Amount, func(v string) { cfg.Amount = v }, 140)
			})
		} else {
			field("每档%", func() {
				textInput("grid-size-pct", "2", numberOr(g.SizePctText, s.SizePct*100), func(v string) {
					g.SizePctText = v
					if n, e := strconv.ParseFloat(v, 64); e == nil && n > 0 {
						cfg.SizePct = n / 100
					}
				}, 90)
			})
		}

		rule()
		ui.Text(lang.T("启动与风控")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))

		autoValue := ui.NewSignal(cfg.AutoStart)
		ui.Checkbox(autoValue, lang.T("全自动：识别到震荡自动挂单，突破自动撤单停止")).OnChange(func() { cfg.AutoStart = autoValue.Peek(); a.save() }).Key("grid-auto").Style(mygostyle.NoShrink(true))
		hedgeValue := ui.NewSignal(cfg.HedgeOnBreak)
		ui.Checkbox(hedgeValue, lang.T("突破时按同等仓位对冲净持仓（可防止趋势亏损）")).OnChange(func() { cfg.HedgeOnBreak = hedgeValue.Peek(); a.save() }).Key("grid-hedge").Style(mygostyle.NoShrink(true))
		ui.Text(lang.T("对冲以市价 reduce-only 反向单锁定当前净持仓；不勾选则突破时只撤单停止。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))

		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(10), mygostyle.Padding(6, 0)).Children(func() {
			if g.On {
				ui.Button(lang.T("停止挂单")).Key("grid-stop").Style(mygostyle.Height(34), mygostyle.FontSize(13)).OnClick(func() { a.gridStop(lang.T("已手动停止")); a.publishUI() })
			} else {
				ui.Button(lang.T("启动挂单")).Key("grid-start").Style(mygostyle.Height(34), mygostyle.FontSize(13)).OnClick(func() {
					reason := a.gridStart()
					if reason != "" {
						g.Error = reason
					}
					a.publishUI()
				})
			}
			ui.Text(modelValue(a, func() string { return lang.F("当前挂单 %d", a.grid.liveCount()) })).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Align(mygostyle.Center))
		})
		if g.Range.Valid {
			ui.Text(modelValue(a, func() string {
				return lang.F("生效区间 %s – %s，中线 %s，间隔 %s",
					formatGridPrice(g.Range.Low, g.Range.Step), formatGridPrice(g.Range.High, g.Range.Step),
					formatGridPrice(g.Range.Mid, g.Range.Step), formatGridPrice(g.Range.Step, g.Range.Step))
			})).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
		}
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
