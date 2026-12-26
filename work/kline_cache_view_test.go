package main

import (
	"os"
	"path/filepath"
	"testing"

	"candle/lang"
)

func TestKlineCacheManagerUI(t *testing.T) {
	for _, language := range []string{"zh-Hans", "en"} {
		t.Run(language, func(t *testing.T) {
			lang.Set(language)
			defer lang.Set("")
			a := testApp()
			a.icons.dir = t.TempDir()
			a.syncKlinePolicy()
			key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
			root := filepath.Join(a.icons.dir, "klines")
			seedPolicyCache(t, &a.klines, root, key, 10)
			key.Interval = "1h"
			seedPolicyCache(t, &a.klines, root, key, 10)
			var pending []func()
			a.spawn = func(fn func()) { pending = append(pending, fn) }
			flush := func() {
				t.Helper()
				for len(pending) > 0 {
					fn := pending[0]
					pending = pending[1:]
					fn()
				}
			}
			tt := newTester(a, true)
			a.openSettingsPage("缓存管理")
			tt.Frame()
			tt.Frame()
			if !tt.HasText(lang.T("正在读取缓存…")) {
				t.Fatalf("loading state: %v", tt.Texts())
			}
			flush()
			tt.Frame()
			tt.Frame()
			if !tt.HasText("BTCUSDT") || !tt.HasText(map[string]string{"zh-Hans": "Binance / spot · 2.9 KiB · 1小时, 1分", "en": "Binance / spot · 2.9 KiB · 1h, 1m"}[language]) {
				t.Fatalf("inventory: %v", tt.Texts())
			}
			shot(t, tt, "kline-cache-manager-"+language)
			click(t, tt, lang.F("清理 %s 缓存", key.Symbol))
			if !tt.HasText(lang.T("清理这个品种所有周期的缓存？")) {
				t.Fatal("missing confirmation")
			}
			click(t, tt, lang.T("取消清理"))
			expectCacheExists(t, key.path(root), true)
			click(t, tt, lang.F("清理 %s 缓存", key.Symbol))
			shot(t, tt, "kline-cache-confirm-"+language)
			click(t, tt, lang.T("确认清理"))
			flush()
			tt.Frame()
			tt.Frame()
			expectCacheExists(t, key.group().dir(root), false)
			if !tt.HasText(lang.T("暂无 K 线缓存")) {
				t.Fatalf("empty state: %v", tt.Texts())
			}
			a.closeSettings(false)
			tt.Frame()
			expectCacheExists(t, key.group().dir(root), false)
			a.openSettingsPage("缓存管理")
			flush()
			tt.Frame()
			tt.Frame()
			seedPolicyCache(t, &a.klines, root, key, 10)
			click(t, tt, lang.T("刷新缓存列表"))
			flush()
			tt.Frame()
			tt.Frame()
			if len(a.klineView.rows) != 1 {
				t.Fatal("refresh did not discover cache")
			}
			a.set.Watch = nil
			a.syncKlinePolicy()
			click(t, tt, lang.T("刷新缓存列表"))
			flush()
			tt.Frame()
			tt.Frame()
			if a.klineView.rows[0].Deadline.IsZero() {
				t.Fatal("missing removal deadline")
			}
			shot(t, tt, "kline-cache-grace-"+language)
			if language == "en" {
				for _, text := range tt.Texts() {
					if han(text) {
						t.Fatalf("untranslated text %q", text)
					}
				}
			}
		})
	}
}

func TestKlineCacheManagerErrorAndHealthyRows(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.syncKlinePolicy()
	root := filepath.Join(a.icons.dir, "klines")
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	seedPolicyCache(t, &a.klines, root, key, 10)
	policyRows(t, &a.klines)
	bad := key
	bad.Symbol = "UNKNOWN"
	if err := atomicKlineWrite(bad.path(root), []byte("corrupt")); err != nil {
		t.Fatal(err)
	}
	var pending []func()
	a.spawn = func(fn func()) { pending = append(pending, fn) }
	tt := newTester(a, true)
	a.openSettingsPage("缓存管理")
	for len(pending) > 0 {
		fn := pending[0]
		pending = pending[1:]
		fn()
	}
	tt.Frame()
	tt.Frame()
	if a.klineView.err == "" || len(a.klineView.rows) != 1 || !tt.HasText(lang.T("缓存读取或清理失败，请重试")) {
		t.Fatalf("error hid healthy rows: %+v", a.klineView)
	}
	click(t, tt, lang.F("清理 %s 缓存", key.Symbol))
	click(t, tt, lang.T("确认清理"))
	for len(pending) > 0 {
		fn := pending[0]
		pending = pending[1:]
		fn()
	}
	expectCacheExists(t, key.path(root), false)
	if _, err := os.Stat(bad.path(root)); err != nil {
		t.Fatal("corrupt legacy data was deleted")
	}
}

func TestKlineCacheManagerSeconds(t *testing.T) {
	lang.Set("en")
	defer lang.Set("")
	a := testApp()
	a.icons.dir = t.TempDir()
	a.syncKlinePolicy()
	root := filepath.Join(a.icons.dir, "klines")
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Profile: "default"}
	for _, iv := range []string{"5s", "15s", "30s"} {
		key.Interval = iv
		seedPolicyCache(t, &a.klines, root, key, 10)
	}
	a.spawn = func(fn func()) { fn() }
	tt := newTester(a, true)
	defer tt.Close()
	a.openSettingsPage("缓存管理")
	tt.Frame()
	tt.Frame()
	if len(a.klineView.rows) != 1 {
		t.Fatalf("seconds inventory: %+v", a.klineView.rows)
	}
	want := "Binance / spot · " + klineBytes(a.klineView.rows[0].Bytes) + " · 15s, 30s, 5s"
	if !tt.HasText(want) {
		t.Fatalf("seconds labels: want %q, got %v", want, tt.Texts())
	}
}
