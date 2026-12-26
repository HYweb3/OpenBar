package main

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"candle/lang"
	"candle/market"
)

func TestPriceAdjustmentSettingsMigration(t *testing.T) {
	for _, tc := range []struct {
		json string
		want market.PriceAdjustment
	}{
		{`{}`, market.AdjustmentForward},
		{`{"Unadjusted":false}`, market.AdjustmentForward},
		{`{"Unadjusted":true}`, market.AdjustmentNone},
		{`{"Adjustment":"hfq"}`, market.AdjustmentBackward},
		{`{"Unadjusted":true,"Adjustment":""}`, market.AdjustmentForward},
		{`{"Unadjusted":true,"Adjustment":"hfq"}`, market.AdjustmentBackward},
		{`{"Adjustment":"invalid"}`, market.AdjustmentForward},
	} {
		set := parseSettings([]byte(tc.json))
		if set.Adjustment != tc.want {
			t.Fatalf("%s: adjustment=%q want=%q", tc.json, set.Adjustment, tc.want)
		}
		file := filepath.Join(t.TempDir(), "settings.json")
		if err := saveSettings(file, set); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(file).Adjustment; got != tc.want {
			t.Fatalf("round trip %s: %q", tc.json, got)
		}
		if got := testAppFrom(set).east.Adjustment; got != tc.want {
			t.Fatalf("startup %s: %q", tc.json, got)
		}
	}
}

func TestPriceAdjustmentToolbarPicker(t *testing.T) {
	for _, language := range []string{"", "en"} {
		t.Run(language, func(t *testing.T) {
			lang.Set(language)
			t.Cleanup(func() { lang.Set("") })
			for _, tc := range []struct {
				symbol string
				source market.AShareSource
			}{
				{"SSE:600795", market.AShareAuto},
				{"SSE:600795", market.AShareEastmoney},
				{"SSE:600795", market.AShareTencent},
				{"HKEX:00700", market.AShareTDX},
			} {
				a := testApp()
				a.lang.choose(language)
				a.file = filepath.Join(t.TempDir(), "settings.json")
				a.applyAShareSource(tc.source)
				a.open(tc.symbol, "1d")
				a.loading, a.bars = false, fakeBars(100, 86_400_000)
				tt := newTester(a, true)
				for _, adjustment := range []market.PriceAdjustment{market.AdjustmentBackward, market.AdjustmentNone, market.AdjustmentForward} {
					gen := a.gen
					selectComboOption(t, tt, "复权方式", adjustment.Label())
					if a.set.Adjustment != adjustment || a.priceAdjustment(a.symbol, a.interval) != adjustment || loadSettings(a.file).Adjustment != adjustment {
						tt.Close()
						t.Fatalf("%s %s: toolbar did not apply and persist %s", tc.symbol, tc.source, adjustment.Label())
					}
					if a.gen == gen || a.east.Adjustment != adjustment {
						t.Fatalf("%s: toolbar did not reload the chosen adjustment", tc.symbol)
					}
					wantKey := tc.symbol + " 1d"
					switch adjustment {
					case market.AdjustmentBackward:
						wantKey += " hfq"
					case market.AdjustmentNone:
						wantKey += " raw"
					}
					if market.IsAShare(tc.symbol) && tc.source != market.AShareAuto {
						wantKey += " " + string(tc.source)
					}
					if a.share.key != wantKey {
						t.Fatalf("chart feed=%q, want %q", a.share.key, wantKey)
					}
					toolbarCombo(t, tt, "复权方式", adjustment.Label(), false)
					assertToolbarLanguage(t, tt, language)
				}
				tt.Close()
			}
		})
	}
}

func TestPriceAdjustmentToolbarSavedBeforeSettings(t *testing.T) {
	for _, language := range []string{"", "en"} {
		t.Run(language, func(t *testing.T) {
			lang.Set(language)
			t.Cleanup(func() { lang.Set("") })
			a := testApp()
			a.lang.choose(language)
			a.file = filepath.Join(t.TempDir(), "settings.json")
			a.open("SSE:600795", "1d")
			a.loading, a.bars = false, fakeBars(100, 86_400_000)
			tt := newTester(a, true)
			defer tt.Close()
			selectSourceInSettings(t, tt, market.AShareTencent)
			selectComboOption(t, tt, "复权方式", "后复权")
			if saved := loadSettings(a.file); saved.AShareSource != market.AShareTencent || saved.Adjustment != market.AdjustmentBackward || a.dialog {
				t.Fatalf("toolbar choices were not immediately saved: %+v", saved)
			}
			click(t, tt, lang.T("图表设置"))
			click(t, tt, lang.T("数据源"))
			for _, key := range []string{"复权方式"} {
				if _, ok := selectAccess(tt, lang.T(key)); ok {
					t.Fatalf("settings still contain %q combo", key)
				}
			}
			click(t, tt, lang.T("取消"))
			if a.set.AShareSource != market.AShareTencent || a.set.Adjustment != market.AdjustmentBackward {
				t.Fatal("canceling unrelated settings rolled back toolbar choices")
			}
			restarted := testAppFrom(loadSettings(a.file))
			if restarted.set.AShareSource != market.AShareTencent || restarted.east.AShareSource != market.AShareTencent || restarted.east.Adjustment != market.AdjustmentBackward {
				t.Fatal("restart lost toolbar source or adjustment")
			}
			toolbarCombo(t, tt, "复权方式", "后复权", false)
		})
	}
}

func TestPriceAdjustmentFeedAndCacheIdentity(t *testing.T) {
	a := testApp()
	keys, profiles := map[string]bool{}, map[string]bool{}
	for _, adj := range []market.PriceAdjustment{market.AdjustmentForward, market.AdjustmentBackward, market.AdjustmentNone} {
		a.chooseAdjustment(adj)
		key := a.feedKey("SSE:600795", "1d")
		_, _, profile := a.klineProfile("SSE:600795")
		if keys[key] || profiles[profile] {
			t.Fatalf("mixed adjustments: key=%s profile=%s", key, profile)
		}
		keys[key], profiles[profile] = true, true
		for _, tc := range []struct{ sym, iv string }{{"SSE:600795", "1m"}, {"SSE:600795", "1h"}, {"SSE:000001", "1d"}} {
			if a.priceAdjustment(tc.sym, tc.iv) != market.AdjustmentNone || !strings.Contains(a.feedKey(tc.sym, tc.iv), " raw") {
				t.Fatalf("%s %s mislabeled as adjusted", tc.sym, tc.iv)
			}
		}
	}
}

func TestPriceAdjustmentReloadsHiddenCharts(t *testing.T) {
	a := layoutApp("2h", [2]string{"SSE:600795", "1d"})
	hidden := a.cells[1]
	quickTab(a)
	a.open("BTCUSDT", "1h")
	active := a.activeCell()
	tt := newTester(a, true)
	defer tt.Close()
	before, cryptoBefore := hidden.gen, active.gen
	a.chooseAdjustment(market.AdjustmentBackward)
	tt.Frame()
	if hidden.gen == before || !strings.Contains(hidden.share.key, "hfq") || active.gen != cryptoBefore {
		t.Fatalf("hidden chart reloaded=%v key=%s crypto reloaded=%v", hidden.gen != before, hidden.share.key, active.gen != cryptoBefore)
	}
}

func TestPriceAdjustmentToolbarBackwardAndTDX(t *testing.T) {
	for _, language := range []string{"", "en"} {
		t.Run(language, func(t *testing.T) {
			lang.Set(language)
			t.Cleanup(func() { lang.Set("") })
			a := testApp()
			a.lang.choose(language)
			a.chooseAdjustment(market.AdjustmentBackward)
			a.open("SSE:600795", "1d")
			a.loading, a.bars = false, fakeBars(100, 86_400_000)
			tt := newTester(a, true)
			defer tt.Close()
			a.file = filepath.Join(t.TempDir(), "settings.json")
			toolbarCombo(t, tt, "复权方式", "后复权", false)
			selectSourceInSettings(t, tt, market.AShareTDX)
			info := toolbarCombo(t, tt, "复权方式", "不复权", true)
			gen := a.gen
			tt.ClickAt(info.Bounds.Center())
			tt.Frame()
			tt.Frame()
			if a.gen != gen || a.set.Adjustment != market.AdjustmentBackward || a.priceAdjustment(a.symbol, a.interval) != market.AdjustmentNone || loadSettings(a.file).Adjustment != market.AdjustmentBackward {
				t.Fatal("disabled TDX toolbar changed adjustment preference")
			}
			if info, _ := selectAccess(tt, lang.T("复权方式")); info.Expanded {
				t.Fatal("disabled TDX combo opened its menu")
			}
			selectSourceInSettings(t, tt, market.AShareAuto)
			toolbarCombo(t, tt, "复权方式", "后复权", false)
			if a.priceAdjustment(a.symbol, a.interval) != market.AdjustmentBackward || loadSettings(a.file).Adjustment != market.AdjustmentBackward {
				t.Fatal("switching source back lost the saved adjustment")
			}
			assertToolbarLanguage(t, tt, language)
		})
	}
}

func TestPriceAdjustmentToolbarDisabledAndRestored(t *testing.T) {
	for _, language := range []string{"", "en"} {
		t.Run(language, func(t *testing.T) {
			lang.Set(language)
			defer lang.Set("")
			for _, preference := range []market.PriceAdjustment{market.AdjustmentForward, market.AdjustmentBackward, market.AdjustmentNone} {
				a := testApp()
				a.lang.choose(language)
				a.chooseAdjustment(preference)
				a.file = filepath.Join(t.TempDir(), "settings.json")
				a.save()
				a.open("SSE:600795", "1d")
				tt := newTester(a, true)
				for _, tc := range []struct{ symbol, interval string }{
					{"SSE:600795", "1m"},
					{"SSE:600795", "1h"},
					{"SSE:000001", "1d"},
					{"SZSE:399006", "1d"},
					{"HKEX:00700", "1h"},
					{"HKEX:HSI", "1d"},
				} {
					a.open(tc.symbol, tc.interval)
					a.publishUI()
					tt.Frame()
					tt.Frame()
					info := toolbarCombo(t, tt, "复权方式", "不复权", true)
					gen := a.gen
					tt.ClickAt(info.Bounds.Center())
					tt.Frame()
					tt.Frame()
					info, _ = selectAccess(tt, lang.T("复权方式"))
					if info.Expanded || a.gen != gen || a.set.Adjustment != preference || loadSettings(a.file).Adjustment != preference || a.priceAdjustment(tc.symbol, tc.interval) != market.AdjustmentNone || !strings.Contains(a.share.key, " raw") {
						t.Fatalf("%s %s: disabled combo changed preference=%q or did not use raw prices", tc.symbol, tc.interval, preference)
					}
					a.open("SSE:600795", "1d")
					a.publishUI()
					tt.Frame()
					tt.Frame()
					toolbarCombo(t, tt, "复权方式", preference.Label(), false)
					if a.priceAdjustment(a.symbol, a.interval) != preference {
						t.Fatalf("%s %s: returning to daily stock did not restore %q", tc.symbol, tc.interval, preference)
					}
				}
				tt.Close()
			}
		})
	}
}

func TestPriceAdjustmentEffective(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	for _, language := range []string{"", "en"} {
		lang.Set(language)
		for _, source := range []market.AShareSource{market.AShareAuto, market.AShareEastmoney, market.AShareTencent, market.AShareTDX} {
			a := testApp()
			a.lang.choose(language)
			a.applyAShareSource(source)
			a.chooseAdjustment(market.AdjustmentBackward)
			for _, tc := range []struct{ sym, iv string }{{"SSE:600795", "1d"}, {"SSE:600795", "1h"}, {"SSE:000001", "1d"}, {"HKEX:00700", "1d"}} {
				a.open(tc.sym, tc.iv)
				a.loading, a.bars = false, fakeBars(100, 86_400_000)
				tt := newTester(a, true)
				want := market.AdjustmentBackward
				if tc.iv == "1h" || tc.sym == "SSE:000001" || source == market.AShareTDX && market.IsAShare(tc.sym) {
					want = market.AdjustmentNone
				}
				if got := a.priceAdjustment(tc.sym, tc.iv); got != want {
					t.Fatalf("%s %s %s: adjustment=%s want=%s", language, source, tc.iv, got, want)
				}
				toolbarCombo(t, tt, "复权方式", want.Label(), want == market.AdjustmentNone)
				for _, adjustment := range []market.PriceAdjustment{market.AdjustmentForward, market.AdjustmentBackward, market.AdjustmentNone} {
					if tip := a.feedTip(tc.sym); strings.Contains(tip, lang.T(adjustment.Label())) {
						t.Fatalf("%s %s %s: adjustment leaked into chart tooltip: %s", language, source, tc.iv, tip)
					}
				}
				tt.Close()
			}
		}
	}
	lang.Set("")
}

func TestAdjustedBarsNeverBecomeMarketQuotes(t *testing.T) {
	for _, adjustment := range []market.PriceAdjustment{market.AdjustmentForward, market.AdjustmentBackward, market.AdjustmentNone} {
		t.Run(adjustment.Label(), func(t *testing.T) {
			a := testApp()
			a.chooseAdjustment(adjustment)
			sym := "SSE:600795"
			a.open(sym, "1d")
			quote := market.Ticker{Symbol: sym, Last: 5.34, Open: 5.33}
			a.quotes[sym] = quote
			price := 1524.50
			if adjustment == market.AdjustmentNone {
				price = 5.35
			}
			bar := market.Bar{T: 86_400_000, O: price, H: price, L: price, C: price, V: 100}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a.feed(ctx, a.share, tickFeed{bars: []market.Bar{bar}, ticks: []market.Bar{bar}, stop: cancel}, sym, "1d", false)
			want := quote.Last
			if adjustment == market.AdjustmentNone {
				want = price
			}
			if q := a.quotes[sym]; q.Last != want || q.Open != quote.Open {
				t.Fatalf("chart contaminated market quote: %+v", q)
			}
			if last, _, chg, ok, moved := a.lastPrice(); last != want || !ok || !moved || math.Abs(chg-(want/quote.Open-1)) > 1e-12 {
				t.Fatalf("market details: last=%f change=%f ok=%v moved=%v", last, chg, ok, moved)
			}
			if last, _, ok, _ := a.tabMove(a.set.Tab); !ok || last != want {
				t.Fatalf("tab used adjusted prices: %f", last)
			}
			if last, ok := a.livePrice(); !ok || last != want {
				t.Fatalf("trading used adjusted prices: %f", last)
			}
			if adjustment != market.AdjustmentNone && a.alertPrev[sym] != 0 {
				t.Fatal("adjusted stream reached market-price alerts")
			}
			a.set.Watch = []string{sym}
			tt := newTester(a, true)
			defer tt.Close()
			if !tt.HasText(a.commaPrice(sym, want)) {
				t.Fatal("market quote missing from watchlist")
			}
			if a.live()[len(a.live())-1].C != price {
				t.Fatal("market quote replaced the chart's adjusted candles")
			}
			delete(a.quotes, sym)
			if adjustment != market.AdjustmentNone {
				if _, _, _, ok, _ := a.lastPrice(); ok {
					t.Fatal("missing quote was fabricated from adjusted candles")
				}
				if _, ok := a.livePrice(); ok {
					t.Fatal("missing trading price was fabricated from adjusted candles")
				}
			}
		})
	}
}
