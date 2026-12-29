package main

import (
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// twelveSettings are the user's own Twelve Data account (#136): its API key,
// this machine's alone (machineOwn), and whether the currency pairs and the
// markets the free sources have late come from it.
type twelveSettings struct {
	Key   string `json:",omitempty"` // in the vault where there is one, as TqPass is
	KeyIn string `json:",omitempty"`
	First bool   `json:",omitempty"` // 优先用于外汇与延迟市场
}

// key is what Twelve Data is asked with: the user's key while they prefer
// it, else "", which leaves every market on its free source.
func (t twelveSettings) key() string {
	if !t.First {
		return ""
	}
	return strings.TrimSpace(t.Key)
}

// twelveCheck is the settings' 测试连接: asking, and what came back.
type twelveCheck struct {
	busy bool
	ok   bool
	text string
}

// twelveServes is whether sym's bars and prices come from Twelve Data: a key
// in use, and a market it is asked for.
func (a *application) twelveServes(sym string) bool {
	return a.twelve.Key != "" && market.TwelveServes(sym)
}

// feedMeta is where sym's prices come from as the chart has them, and how
// late: Twelve Data's as they trade where it serves sym, else the free
// source's.
func (a *application) feedMeta(sym string) market.FeedMeta {
	if a.twelveServes(sym) {
		return market.TwelveMeta
	}
	if market.IsAShare(sym) {
		if a.east.AShareSource == market.AShareAuto {
			return market.FeedMeta{Source: "自动（东方财富 / 腾讯 / 通达信）"}
		}
		return market.FeedMeta{Source: a.east.AShareSource.Label()}
	}
	return market.FeedMetaOf(sym)
}

// feedGroups are names by the feed each comes from, as byFeed parts them,
// those Twelve Data serves apart.
func (a *application) feedGroups(names []string) [][]string {
	var out [][]string
	for _, g := range byFeed(names) {
		rest := slices.DeleteFunc(slices.Clone(g), a.twelveServes)
		twelve := slices.DeleteFunc(slices.Clone(g), func(n string) bool { return !a.twelveServes(n) })
		for _, part := range [][]string{rest, twelve} {
			if len(part) > 0 {
				out = append(out, part)
			}
		}
	}
	return out
}

// applyTwelve puts the settings' Twelve Data account to use: the quotes
// follow again, and the charts it now serves, or no longer does, load again.
func (a *application) applyTwelve() {
	a.twelve.Key = a.set.TwelveData.key()
	a.searchGen++
	a.watchQuotes()
	for _, cl := range a.allCells() {
		if market.TwelveServes(cl.symbol) {
			a.on(cl, func() { a.open(cl.symbol, cl.interval) })
		}
	}
}

// checkTwelve asks Twelve Data whether the key typed is good, spending none
// of its credits, and says so beside the button.
func (a *application) checkTwelve() {
	td := a.twelve
	td.Key = strings.TrimSpace(a.set.TwelveData.Key)
	if td.Key == "" {
		a.twelveCheck = twelveCheck{text: lang.T("先填上 API Key")}
		return
	}
	a.twelveCheck = twelveCheck{busy: true, text: lang.T("正在连接 Twelve Data…")}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		u, err := td.Usage(ctx)
		a.post(func() {
			defer a.publishUI()
			if strings.TrimSpace(a.set.TwelveData.Key) != td.Key { // typed on meanwhile
				return
			}
			if err != nil {
				a.twelveCheck = twelveCheck{text: errText(err)}
				return
			}
			text := lang.F("已连接 · %s 套餐", u.Plan)
			if u.DayLimit > 0 {
				text += " · " + lang.F("今天用了 %d / %d 次", u.UsedToday, u.DayLimit)
			}
			a.twelveCheck = twelveCheck{ok: true, text: text}
		})
	})
}

// twelveSection is the settings' Twelve Data account, under 国内期货's, in
// the same shape: the key, masked, whether to prefer it, and its test.
func (a *application) twelveSection(t *ui.Theme, k palette) {
	section(t, "Twelve Data（自带 API Key）")
	sectionNote(t, "填上你自己的 Twelve Data API Key，外汇和免费源晚到的市场（欧股、日股、韩股、巴西股）就改从 Twelve Data 取：实时价格和更长的历史 K 线。不填或不勾选时，一切照旧用免费行情源。")
	row("API Key", func() {
		key := ui.NewSignal(a.set.TwelveData.Key)
		ui.TextInput(key).OnChange(func() {
			a.set.TwelveData.Key = key.Peek()
			a.twelveCheck = twelveCheck{}
		}).Password(true).Key("twelve-key").
			Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T("Twelve Data API Key"))
	})
	a.checkRow(&a.set.TwelveData.First, "优先用于外汇与延迟市场", nil)
	row("连接", func() {
		ui.DynamicOn(modelValue(a, func() twelveCheck { return a.twelveCheck }).Get, func(c twelveCheck) {
			b := ui.Button(lang.T("测试连接")).Key("twelve-check").OnClick(a.checkTwelve)
			if c.busy {
				b.Disabled(true)
			}
			if c.text == "" {
				return
			}
			col := k.down
			switch {
			case c.ok:
				col = paletteFor(t.Dark).up
			case c.busy:
				col = t.TextMuted
			}
			ui.Text(c.text).Style(s.FontSize(12), s.TextColor(col), s.Grow(1), s.MinWidth(0))
		})
	})
	rowHint(func() {
		ui.Text(lang.T("Key 只存在这台电脑的系统凭据库里（没有时存在设置文件里），导出不带走它，设了同步密码才会加密同步。免费套餐有外汇的实时行情，每天 800 次额度；欧股等交易所要 Twelve Data 的付费套餐。")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		ui.Link(lang.T("没有 Key？到 Twelve Data 免费注册"), "https://twelvedata.com/register")
	})
}
