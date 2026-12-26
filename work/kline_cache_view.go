package main

import (
	"fmt"
	"strconv"
	"strings"

	"candle/lang"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type klineCacheView struct {
	rows     []klineCacheRow
	loading  bool
	err      string
	confirm  *klineCacheIdentity
	revision int
}

func (a *application) refreshKlineCache() {
	if a.klineView.loading {
		return
	}
	a.syncKlinePolicy()
	a.klineView.loading = true
	a.klineView.confirm = nil
	a.klineView.revision++
	a.spawn(func() {
		rows, err := a.klines.scan()
		a.post(func() {
			a.klineView.rows, a.klineView.loading, a.klineView.err = rows, false, ""
			if err != nil {
				a.klineView.err = err.Error()
			}
			a.klineView.revision++
		})
	})
}

func (a *application) clearKlineCache(id klineCacheIdentity) {
	if a.klineView.loading {
		return
	}
	a.klineView.loading = true
	a.klineView.confirm = nil
	a.klineView.revision++
	a.publishUI()
	a.spawn(func() {
		err := a.klines.clear(id)
		a.post(func() {
			a.klineView.loading = false
			if err != nil {
				a.klineView.err = err.Error()
				a.klineView.revision++
				return
			}
			a.notify(lang.T("缓存已清理，立即生效"), id.Symbol)
			a.refreshKlineCache()
		})
	})
}

func (a *application) klineCachePage(t *ui.Theme, k palette) {
	section(t, "本地 K 线缓存")
	sectionNote(t, "上限按每个品种、每个周期的文件分别算，不是整个缓存目录的总上限。超出时保留最新的 K 线，淘汰的历史仍可按需下载。")
	cacheInput := ui.NewSignal(a.klineCacheInput)
	row("单文件上限", func() {
		ui.TextInput(cacheInput).OnChange(func() { a.klineCacheInput = cacheInput.Peek() }).
			Placeholder(strconv.Itoa(defaultKlineCacheMB)).Key("kline-cache-limit").
			Style(s.Width(120), s.Height(32), s.FontSize(13), s.FontFeatures("tnum"), s.Background(k.field)).Label(lang.T("单文件上限"))
		ui.Text("MiB").Style(s.FontSize(13), s.TextColor(t.TextMuted))
		ui.Show(func() bool { _, ok := validateKlineCacheInput(cacheInput.Get()); return !ok }, func() {
			ui.Text(lang.F("请输入 1–%d 的整数", maxKlineCacheMB)).Style(s.FontSize(12), s.TextColor(k.down), s.Grow(1), s.MinWidth(0))
		}, func() {
			ui.Text(lang.F("1–%d，留空默认 %d", maxKlineCacheMB, defaultKlineCacheMB)).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Grow(1), s.MinWidth(0))
		})
	})

	section(t, "已缓存的品种")
	sectionNote(t, "只保存自选列表里的品种，移出所有列表 24 小时后清理，重新加入会取消。手动清理马上生效，不受「确认」和「取消」影响。")
	revision := modelValue(a, func() int { return a.klineView.revision })
	ui.DynamicOn(revision.Get, func(int) {
		v := a.klineView
		var total int64
		for _, r := range v.rows {
			total += r.Bytes
		}
		title, desc := lang.F("%d 个品种，共 %s", len(v.rows), klineBytes(total)), ""
		switch {
		case v.loading:
			title = lang.T("正在读取缓存…")
		case v.err != "":
			title, desc = lang.T("缓存读取或清理失败，请重试"), v.err
		case len(v.rows) == 0:
			title = lang.T("暂无 K 线缓存")
		}
		infoRow(t, title, desc, func() {
			ui.Button(lang.T("刷新")).Label(lang.T("刷新缓存列表")).Key("kline-cache-refresh").Disabled(v.loading).OnClick(func() { a.refreshKlineCache(); a.publishUI() })
		})
		if v.loading {
			return
		}
		for _, r := range v.rows {
			a.klineCacheRow(t, r)
		}
	})
}

// klineCacheRow is a market's cached bars and the button clearing them,
// which asks first in the same row.
func (a *application) klineCacheRow(t *ui.Theme, r klineCacheRow) {
	id := r.Identity
	ask := func(confirm *klineCacheIdentity) {
		a.klineView.confirm = confirm
		a.klineView.revision++
		a.publishUI()
	}
	if c := a.klineView.confirm; c != nil && *c == id {
		infoRow(t, id.Symbol, lang.T("清理这个品种所有周期的缓存？"), func() {
			ui.Button(lang.T("取消")).Label(lang.T("取消清理")).OnClick(func() { ask(nil) })
			ui.Button(lang.T("确认清理")).OnClick(func() { a.clearKlineCache(id) })
		})
		return
	}
	periods := make([]string, 0, len(r.Intervals))
	for _, period := range r.Intervals {
		periods = append(periods, klinePeriodName(period))
	}
	desc := id.Source + " / " + id.Market + " · " + klineBytes(r.Bytes) + " · " + strings.Join(periods, ", ")
	switch {
	case r.Watched:
	case r.Deadline.IsZero():
		desc += "\n" + lang.T("清理时间待确认")
	default:
		desc += "\n" + lang.F("已移出自选，%s 后清理", r.Deadline.Local().Format("2006-01-02 15:04"))
	}
	infoRow(t, id.Symbol, desc, func() {
		ui.Button(lang.T("清理")).Label(lang.F("清理 %s 缓存", id.Symbol)).OnClick(func() { ask(&id) })
	})
}

func klinePeriodName(part string) string {
	n, unit, ok := strings.Cut(part, "-")
	if ok {
		suffix := map[string]string{"second": "s", "minute": "m", "hour": "h", "day": "d", "week": "w", "month": "M"}[unit]
		if iv, valid := intervalOf(n + suffix); suffix != "" && valid {
			return iv.name()
		}
	}
	return part
}

func klineBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}
