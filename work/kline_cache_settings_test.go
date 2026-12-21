package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

func TestKlineCacheSettingsParse(t *testing.T) {
	for _, tc := range []struct {
		data string
		want int
	}{
		{`{}`, 10},
		{`{"Symbol":"ETHUSDT","Interval":"4h"}`, 10},
		{`{"KlineCacheMB":0}`, 10},
		{`{"KlineCacheMB":-1}`, 10},
		{`{"KlineCacheMB":1025}`, 10},
		{`{"KlineCacheMB":1.5}`, 10},
		{`{"KlineCacheMB":"32"}`, 10},
		{`{"KlineCacheMB":null}`, 10},
		{`{"KlineCacheMB":1}`, 1},
		{`{"KlineCacheMB":32}`, 32},
		{`{"KlineCacheMB":1024}`, 1024},
	} {
		t.Run(tc.data, func(t *testing.T) {
			if got := parseSettings([]byte(tc.data)).KlineCacheMB; got != tc.want {
				t.Fatalf("KlineCacheMB = %d, want %d", got, tc.want)
			}
		})
	}
}

func cacheSettingsApp(t *testing.T) *application {
	t.Helper()
	a := testApp()
	a.set.KlineCacheMB = 24
	a.klines.setLimitMB(24)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	if err := saveSettings(a.file, a.set); err != nil {
		t.Fatal(err)
	}
	return a
}

func typeCacheLimit(t *testing.T, tt *ui.Tester, label, input string) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no cache limit field %q", label)
	}
	tt.ClickAt(field.Bounds.Center())
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type(input)
	tt.Frame()
	tt.Frame()
}

func checkCacheLimit(t *testing.T, a *application, want int) {
	t.Helper()
	if saved, limit := loadSettings(a.file).KlineCacheMB, a.klines.maxBytes(); a.set.KlineCacheMB != want || saved != want || limit != int64(want)*1024*1024 {
		t.Fatalf("cache limit: setting %d, saved %d, running %d bytes; want %d MiB", a.set.KlineCacheMB, saved, limit, want)
	}
}

func TestKlineCacheSettingsConfirm(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  int
	}{{"1", 1}, {"1024", 1024}, {" 32 ", 32}, {"", 10}, {"   ", 10}} {
		t.Run(strconv.Quote(tc.input), func(t *testing.T) {
			a := cacheSettingsApp(t)
			tt := newTester(a, true)
			openSettings(t, tt, "缓存管理")
			if a.klineCacheInput != "24" || !tt.HasText("本地K线缓存") || !tt.HasText("MiB") {
				t.Fatalf("cache settings not initialized: input %q, texts %v", a.klineCacheInput, tt.Texts())
			}
			typeCacheLimit(t, tt, "单文件上限", tc.input)
			checkCacheLimit(t, a, 24)
			click(t, tt, "确认")
			checkCacheLimit(t, a, tc.want)
			if a.dialog || a.editing {
				t.Fatal("confirmation left the settings open")
			}
			openSettings(t, tt, "缓存管理")
			if a.klineCacheInput != strconv.Itoa(tc.want) {
				t.Fatalf("reopened input %q, want %d", a.klineCacheInput, tc.want)
			}
			click(t, tt, "取消")
		})
	}
}

func TestKlineCacheSettingsCancel(t *testing.T) {
	for _, how := range []string{"取消", "关闭设置", "Escape", "backdrop"} {
		t.Run(how, func(t *testing.T) {
			a := cacheSettingsApp(t)
			before, err := os.ReadFile(a.file)
			if err != nil {
				t.Fatal(err)
			}
			tt := newTester(a, false)
			openSettings(t, tt, "缓存管理")
			typeCacheLimit(t, tt, "单文件上限", "1")
			checkCacheLimit(t, a, 24)
			switch how {
			case "Escape":
				tt.Key(0, ui.KeyEscape)
			case "backdrop":
				tt.ClickAt(testPoint(5, 400))
			default:
				click(t, tt, how)
			}
			tt.Frame()
			tt.Frame()
			checkCacheLimit(t, a, 24)
			after, err := os.ReadFile(a.file)
			if err != nil || !bytes.Equal(before, after) || a.dialog || a.editing {
				t.Fatalf("dismissal changed the file or left settings open: error %v, dialog %v, editing %v", err, a.dialog, a.editing)
			}
			openSettings(t, tt, "缓存管理")
			if a.klineCacheInput != "24" {
				t.Fatalf("reopened cancelled draft %q", a.klineCacheInput)
			}
			click(t, tt, "取消")
		})
	}
}

func TestKlineCacheSettingsInvalidInput(t *testing.T) {
	for _, input := range []string{"0", "-1", "1025", "1.5", "abc", "10 MiB", "999999999999999999999999"} {
		t.Run(input, func(t *testing.T) {
			a := cacheSettingsApp(t)
			tt := newTester(a, true)
			openSettings(t, tt, "缓存管理")
			typeCacheLimit(t, tt, "单文件上限", input)
			if !tt.HasText("请输入 1–1024 的整数") {
				t.Fatalf("no input validation: %v", tt.Texts())
			}
			click(t, tt, "确认")
			checkCacheLimit(t, a, 24)
			if !noticeHas(a, "缓存上限无效，已保留原值") {
				t.Fatalf("no invalid-limit notice: %v", a.notices)
			}
		})
	}
}

func TestKlineCacheSettingsOpenNormalizesDraft(t *testing.T) {
	for _, value := range []int{0, -1, 1025} {
		t.Run(strconv.Itoa(value), func(t *testing.T) {
			a := testApp()
			a.set.KlineCacheMB = value
			tt := newTester(a, true)
			openSettings(t, tt, "缓存管理")
			if a.klineCacheInput != "10" || a.set.KlineCacheMB != value {
				t.Fatalf("opened input %q, changed setting to %d", a.klineCacheInput, a.set.KlineCacheMB)
			}
			click(t, tt, "取消")
		})
	}
}

func TestKlineCacheSettingsEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	for _, dark := range []bool{false, true} {
		a := cacheSettingsApp(t)
		tt := newTester(a, dark)
		click(t, tt, "Chart settings")
		click(t, tt, "Cache manager")
		for _, text := range []string{"Local bar cache", "Per-file limit", "MiB", "1–1024 MiB; blank uses 10 MiB"} {
			if !tt.HasText(text) {
				t.Errorf("missing English cache setting %q", text)
			}
		}
		if !dark {
			shot(t, tt, "cache-limit-settings")
		}
		typeCacheLimit(t, tt, "Per-file limit", "0")
		if !tt.HasText("Enter an integer from 1 to 1024") {
			t.Fatalf("no English validation: %v", tt.Texts())
		}
		for _, text := range tt.Texts() {
			if han(text) {
				t.Errorf("English cache settings showed Chinese: %q", text)
			}
		}
		click(t, tt, "OK")
		checkCacheLimit(t, a, 24)
		if !noticeHas(a, "Invalid cache limit; kept previous value") {
			t.Fatalf("no English invalid-limit notice: %v", a.notices)
		}
	}
}

func TestKlineCacheSettingsPageMove(t *testing.T) {
	for _, language := range []string{"zh-Hans", "en"} {
		t.Run(language, func(t *testing.T) {
			lang.Set(language)
			defer lang.Set("")
			a := cacheSettingsApp(t)
			tt := newTester(a, true)
			click(t, tt, lang.T("图表设置"))
			click(t, tt, lang.T("数据源"))
			if _, ok := tt.AccessByRole(ui.RoleTextField, lang.T("单文件上限")); ok || tt.HasText(lang.T("本地K线缓存")) {
				t.Fatal("cache settings remain on the data source page")
			}
			click(t, tt, lang.T("缓存管理"))
			typeCacheLimit(t, tt, lang.T("单文件上限"), "32")
			click(t, tt, lang.T("刷新缓存列表"))
			click(t, tt, lang.T("数据源"))
			click(t, tt, lang.T("缓存管理"))
			field, ok := tt.AccessByRole(ui.RoleTextField, lang.T("单文件上限"))
			if !ok || field.Value != "32" {
				t.Fatalf("cache limit draft lost after refresh or navigation: %+v", field)
			}
			click(t, tt, lang.T("确认"))
			checkCacheLimit(t, a, 32)
		})
	}
}
