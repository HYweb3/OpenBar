package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The 品种新闻 dialog: news on the chart's market from Yahoo Finance's
// public search, no key needed, fetched off the UI thread and kept a few
// minutes per market.

const (
	yahooNewsURL = "https://query2.finance.yahoo.com/v1/finance/search"
	newsTTL      = 5 * time.Minute
	feedTimeout  = 12 * time.Second
	maxFeedBody  = 4 << 20
)

type newsItem struct {
	Title, Publisher, Link string
	At                     time.Time
}

type newsCached struct {
	at    time.Time
	items []newsItem
}

type newsState struct {
	Open    bool
	Query   string // what the list shown was asked for
	Items   []newsItem
	Loading bool
	Err     string
	rev     int // bumped by each change the dialog shows
	gen     int // the fetch whose answer is awaited
	cache   map[string]newsCached
	HTTP    *http.Client
	URL     string
}

var newsIcon = svg("<rect x='2' y='3' width='12' height='10' rx='1.5'/><path d='M4.5 6h4M4.5 8.5h7M4.5 11h7'/><rect x='10' y='5.3' width='1.6' height='1.6'/>")

// getJSON reads a feed's JSON answer into v: a status other than 200, or
// a body past maxFeedBody, is an error.
func getJSON(ctx context.Context, client *http.Client, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (OpenBar)")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxFeedBody+1))
	if err != nil {
		return err
	}
	if len(data) > maxFeedBody {
		return errors.New("response too large")
	}
	return json.Unmarshal(data, v)
}

// fetchNews is Yahoo's news for query, newest first.
func fetchNews(ctx context.Context, client *http.Client, base, query string) ([]newsItem, error) {
	var body struct {
		News []struct {
			Title     string `json:"title"`
			Publisher string `json:"publisher"`
			Link      string `json:"link"`
			Time      int64  `json:"providerPublishTime"`
		} `json:"news"`
	}
	q := url.Values{"q": {query}, "quotesCount": {"0"}, "newsCount": {"20"}, "enableFuzzyQuery": {"false"}}
	if err := getJSON(ctx, client, base+"?"+q.Encode(), &body); err != nil {
		return nil, err
	}
	var out []newsItem
	for _, n := range body.News {
		u, err := url.Parse(n.Link)
		if strings.TrimSpace(n.Title) == "" || err != nil || u.Scheme != "https" && u.Scheme != "http" {
			continue
		}
		out = append(out, newsItem{Title: strings.TrimSpace(n.Title), Publisher: strings.TrimSpace(n.Publisher), Link: n.Link, At: time.Unix(n.Time, 0)})
	}
	return out, nil
}

// newsQuery is what Yahoo knows sym by: a listed market's own ticker, a
// coin as its dollar pair (BTCUSDT, 1000PEPE's perpetual: BTC-USD, PEPE-USD).
func (a *application) newsQuery(sym string) string {
	if in, ok := market.InstrumentOf(sym); ok && in.Ticker != "" {
		return in.Ticker
	}
	base, _ := a.names(sym)
	base = strings.ToUpper(strings.TrimSpace(base))
	if trimmed := strings.TrimLeft(base, "0123456789"); trimmed != "" {
		base = trimmed
	}
	if code, ok := strings.CutPrefix(sym, "EXNESS:"); ok {
		return code
	}
	if code, ok := strings.CutPrefix(sym, "MT5:"); ok { // without the broker's marks: #AAPL, EURUSD.a
		code, _, _ = strings.Cut(strings.TrimPrefix(code, "#"), ".")
		return code
	}
	if base == "" || market.IsOanda(sym) {
		return market.Code(sym)
	}
	return base + "-USD"
}

func (a *application) openNews() {
	defer a.publishUI()
	a.news.Open = true
	a.refreshNews(false)
}

// refreshNews asks for the active market's news, unless the list shown is
// of it and fresh, or being fetched; force asks again regardless.
func (a *application) refreshNews(force bool) {
	s := &a.news
	q := a.newsQuery(a.symbol)
	if !force && q == s.Query && (s.Loading || s.Err == "" && s.Items != nil) {
		return
	}
	if c, ok := s.cache[q]; ok && !force && time.Since(c.at) < newsTTL {
		s.Query, s.Items, s.Err, s.Loading = q, c.items, "", false
		s.rev++
		return
	}
	s.gen++
	gen, client, base := s.gen, s.HTTP, s.URL
	s.Query, s.Items, s.Err, s.Loading = q, nil, "", true
	s.rev++
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), feedTimeout)
		defer cancel()
		items, err := fetchNews(ctx, client, base, q)
		a.post(func() {
			if gen != s.gen {
				return
			}
			s.Loading = false
			if err != nil {
				s.Err = err.Error()
			} else {
				if s.cache == nil {
					s.cache = map[string]newsCached{}
				}
				s.cache[q] = newsCached{at: time.Now(), items: items}
				s.Items = items
				if s.Items == nil {
					s.Items = []newsItem{}
				}
			}
			s.rev++
			a.publishUI()
		})
	})
}

// agoText is how long before now at was, the date past a day.
func (a *application) agoText(at, now time.Time) string {
	switch d := now.Sub(at); {
	case d < time.Minute:
		return lang.T("刚刚")
	case d < time.Hour:
		return lang.F("%d 分钟前", int(d/time.Minute))
	case d < 24*time.Hour:
		return lang.F("%d 小时前", int(d/time.Hour))
	}
	local := at.In(a.set.Chart.loc())
	return local.Format(a.set.Chart.DateFormat) + " " + clockText(local, a.set.Chart.Clock12)
}

func (a *application) newsDialog(t *ui.Theme, k palette) {
	if !a.news.Open {
		return
	}
	size := ui.Current().Size()
	closeNews := func() { a.news.Open = false; a.publishUI() }
	dialogBase(&a.news.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		panel.Style(mygostyle.Width(640), mygostyle.Height(func() float32 { return min(640, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("品种新闻"))
		// The chart's market changed by any means, the list follows it.
		ui.Watch(modelValue(a, func() string { return a.symbol }).Get, func(_, _ string) { a.refreshNews(false) })
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "品种新闻", "关闭新闻", closeNews)
			ui.DynamicOn(modelValue(a, func() int { return a.news.rev }).Get, func(int) { a.newsBody(t, k) })
		})
	}, closeNews)
}

func (a *application) newsBody(t *ui.Theme, k palette) {
	s := &a.news
	ui.Row().Key("news-sub").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 20, 10, 20), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		a.symIcon(a.symbol, 20)
		ui.Text(a.alertName(a.symbol)).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
		ui.Text("Yahoo Finance · "+s.Query).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Shrink(1), mygostyle.MinWidth(0))
		ui.Box().Style(mygostyle.Grow(1))
		ui.Button(lang.T("刷新")).Key("news-refresh").Disabled(s.Loading).OnClick(func() {
			a.refreshNews(true)
			a.publishUI()
		})
	})
	// A click on one of the watchlist's markets shows it on the chart, and
	// its news here.
	ui.Row().Key("news-markets").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 20, 10, 20), mygostyle.Gap(6), mygostyle.Wrap(true)).Children(func() {
		for _, sym := range a.set.Watch[:min(len(a.set.Watch), 10)] {
			b := ui.ButtonBase().Key("news-sym-"+sym).Style(mygostyle.Height(24), mygostyle.Padding(0, 8), mygostyle.Radius(12), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("切换到 %s", a.alertName(sym)))
			ink := t.TextMuted
			if sym == a.symbol {
				b.Style(mygostyle.Background(k.chosen))
				ink = k.accent
			} else {
				b.Style(mygostyle.Background(k.field), mygostyle.Hover(mygostyle.Background(k.hover)))
			}
			b.Children(func() {
				ui.Text(a.alertName(sym)).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(500), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
			}).OnClick(func() {
				if sym != a.symbol {
					a.openSynced(sym, a.interval)
				}
				a.refreshNews(false)
				a.publishUI()
			})
		}
	})
	ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
	hint := func(title, detail string) {
		ui.Column().Key("news-state").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(24), mygostyle.Gap(6)).Children(func() {
			ui.Icon(newsIcon).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.TextColor(t.TextMuted.Alpha(0.5)))
			ui.Text(title).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.TextAlign(mygostyle.Center))
			if detail != "" {
				ui.Text(detail).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
			}
		})
	}
	switch {
	case s.Loading:
		hint(lang.T("正在加载新闻…"), "")
	case s.Err != "":
		hint(lang.T("新闻加载失败"), lang.F("%s。检查网络后点「刷新」重试。", s.Err))
	case len(s.Items) == 0:
		hint(lang.F("暂时没有 %s 的相关新闻", a.alertName(a.symbol)), "")
	default:
		now := time.Now()
		ui.ScrollView().Key("news-list").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 16, 0)).Children(func() {
				for i, n := range s.Items {
					ui.Column().Key("news-row-"+strconv.Itoa(i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(10, 20), mygostyle.Gap(4), mygostyle.BorderColor(k.line.Alpha(0.6)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
						ui.Link(n.Title, n.Link).Style(mygostyle.FontSize(13.5), mygostyle.FontWeight(500))
						ui.Row().Style(mygostyle.Gap(8)).Children(func() {
							if n.Publisher != "" {
								ui.Text(n.Publisher).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
							}
							ui.Text(a.agoText(n.At, now)).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						})
					})
				}
			})
		})
	}
}
