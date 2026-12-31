package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// hangUp is an Eastmoney that answers nothing, as it does an address it
// shuts out.
func hangUp(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { eastGates.Delete(srv.URL) }) // a later server may get this port, and would be left to rest
	return srv
}

// push2 hanging up does not rest push2his: a watchlist's prices failing
// leaves the chart's bars coming.
func TestEastmoneyServersRestApart(t *testing.T) {
	his := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"rc":0,"data":{"klines":["2026-10-29,5.26,5.38,5.40,5.25,300"]}}`)
	}))
	defer his.Close()
	e := Eastmoney{HTTP: his.Client(), His: his.URL, Push: hangUp(t).URL}
	if _, err := e.Quotes(context.Background(), []string{"SSE:600795"}); err == nil {
		t.Fatal("quotes from a server hanging up")
	}
	if _, err := e.Symbols(context.Background(), "SSE:600795"); !errors.Is(err, ErrEastmoneyResting) {
		t.Fatalf("push2 not resting: %v", err)
	}
	if bars, err := e.Klines(context.Background(), "SSE:600795", "1d", 0, 10); err != nil || len(bars) != 1 {
		t.Fatalf("bars while push2 rests: %v %v", bars, err)
	}
}

// fakeTencent answers as Tencent's servers do, from the rows given: bars by
// code and unit (days generated, a weekday each back from the end asked,
// 640 a request at most), Hong Kong's minutes by code, prices by code.
type fakeTencent struct {
	mu      sync.Mutex
	asked   []string
	mkline  map[string][][]string // "sh600795/m5"
	minutes map[string]string     // "hk00700": day/query's days
	quotes  map[string]string     // "sh600795": the line's value
}

func (f *fakeTencent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL.Path+"?"+r.URL.RawQuery)
	f.mu.Unlock()
	reply := func(code string, fields map[string]any) {
		b, _ := json.Marshal(map[string]any{"code": 0, "msg": "", "data": map[string]any{code: fields}})
		w.Write(b)
	}
	switch p := strings.Split(r.URL.Query().Get("param"), ","); r.URL.Path {
	case "/appstock/app/fqkline/get", "/appstock/app/hkfqkline/get":
		code, unit, end, n := p[0], p[1], p[3], 0
		fmt.Sscan(p[4], &n)
		if end == "" {
			end = "2026-12-02"
		}
		d, _ := time.Parse("2006-01-02", end)
		var rows [][]string
		for ; len(rows) < min(n, 640) && d.Year() >= 2020; d = d.AddDate(0, 0, -1) {
			weekday := d.Weekday() != time.Saturday && d.Weekday() != time.Sunday
			lastOfMonth := weekday && (d.Format("2006-01-02") == end || d.AddDate(0, 0, 1).Month() != d.Month() ||
				d.Weekday() == time.Friday && d.AddDate(0, 0, 3).Month() != d.Month())
			if unit == "week" && d.Weekday() == time.Friday || unit == "day" && weekday || unit == "month" && lastOfMonth {
				rows = append([][]string{{d.Format("2006-01-02"), "5.000", "5.100", "5.200", "4.900", "1000.000"}}, rows...)
			}
		}
		key := "qfq" + unit
		if code == "sh000001" || code == "hkHSI" || p[5] != "qfq" { // an index's are not adjusted
			key = unit
		}
		reply(code, map[string]any{key: rows, "qt": map[string]any{code: []string{"1", "国电电力", code[2:], "5.42", "5.46"}, "market": "x"}})
	case "/appstock/app/kline/mkline": // the n stamped before p[2], 800 at most
		rows, n := f.mkline[p[0]+"/"+p[1]], 0
		fmt.Sscan(p[3], &n)
		if p[2] != "" {
			rows = rows[:sort.Search(len(rows), func(i int) bool { return rows[i][0] >= p[2] })]
		}
		reply(p[0], map[string]any{p[1]: rows[max(len(rows)-min(n, 800), 0):]})
	case "/appstock/app/day/query":
		code := r.URL.Query().Get("code")
		fmt.Fprintf(w, `{"code":0,"msg":"","data":{%q:{"data":%s}}}`, code, f.minutes[code])
	default:
		codes, ok := strings.CutPrefix(r.URL.Path, "/q=")
		if !ok {
			http.NotFound(w, r)
			return
		}
		for _, c := range strings.Split(codes, ",") {
			if v, ok := f.quotes[c]; ok {
				fmt.Fprintf(w, "v_%s=\"%s\";\n", c, v)
			}
		}
	}
}

func (f *fakeTencent) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(f.asked), func(s string) bool { return !strings.HasPrefix(s, path) }))
}

// While Eastmoney hangs up, Tencent answers: its bars as Eastmoney's would
// be (opening at their beginnings, A shares' volumes in shares), Hong Kong's
// minutes made of its prices each minute, the prices and names.
func TestTencentAnswersForEastmoney(t *testing.T) {
	f := &fakeTencent{
		mkline: map[string][][]string{
			// The opening auction's minute, then the first.
			"sh600795/m1": {{"202612020930", "5.46", "5.46", "5.46", "5.46", "3644.00"}, {"202612020931", "5.45", "5.41", "5.45", "5.41", "25560.00"}},
			"sh600795/m5": {{"202612020935", "5.46", "5.44", "5.47", "5.43", "60000.00"}, {"202612021450", "5.42", "5.42", "5.43", "5.42", "7219.00"}},
			"sh600795/m60": {
				{"202612011030", "5.33", "5.40", "5.41", "5.30", "100"}, {"202612011130", "5.40", "5.42", "5.44", "5.39", "100"},
				{"202612011400", "5.42", "5.45", "5.50", "5.41", "100"}, {"202612011500", "5.45", "5.46", "5.48", "5.44", "100"},
				{"202612021030", "5.46", "5.44", "5.47", "5.40", "100"}, {"202612021130", "5.44", "5.42", "5.45", "5.38", "100"},
				{"202612021400", "5.42", "5.43", "5.44", "5.41", "100"}},
		},
		minutes: map[string]string{"hk00700": `[
			{"date":"20261202","data":["0930 347.200 732401 1","0931 349.600 1041811 1","0932 349.000 1245403 1","0935 350.000 1300000 1"]},
			{"date":"20261201","data":["1559 350.200 20000000 1","1600 350.000 20595458 1"]}]`},
		quotes: map[string]string{
			"sh600795": "1~国电电力~600795~5.42~5.46~5.46~928190",
			"hkHSI":    "100~恒生指数~HSI~22648.750~22800.890~22635.020",
			"hk00005":  "100~汇丰控股~00005~0.000~98.000~0",
		},
	}
	tc := httptest.NewServer(f)
	defer tc.Close()
	east := hangUp(t)
	e := Eastmoney{HTTP: tc.Client(), His: east.URL, Push: east.URL, Tencent: tc.URL, Every: 10 * time.Millisecond}
	ctx := context.Background()
	get := func(sym, iv string, end int64, limit int) []Bar {
		t.Helper()
		bars, err := e.Klines(ctx, sym, iv, end, limit)
		if err != nil {
			t.Fatalf("%s %s: %v", sym, iv, err)
		}
		return bars
	}

	days := get("SSE:600795", "1d", 0, 3)
	if got := times(days, shanghai); !slices.Equal(got, []string{"11-30 09:30", "12-01 09:30", "12-02 09:30"}) || days[2].V != 100000 || days[2].C != 5.1 {
		t.Errorf("days: %v %+v", got, days[2])
	}
	if got := times(get("SSE:000001", "1d", 0, 1), shanghai); !slices.Equal(got, []string{"12-02 09:30"}) {
		t.Errorf("an index's days: %v", got)
	}
	if got := times(get("SSE:600795", "1w", 0, 2), shanghai); !slices.Equal(got, []string{"11-16 09:30", "11-23 09:30"}) { // the weeks to Friday 11-20 and 11-27
		t.Errorf("weeks, at their Mondays: %v", got)
	}
	// A page of 1,000 days takes two of Tencent's, the second before the
	// first's.
	end := localAt(shanghai, "2026-11-20 15:00")
	if page := get("SSE:600795", "1d", end, 1000); len(page) != 1000 || page[999].T != localAt(shanghai, "2026-11-20 09:30") || f.count("/appstock/app/fqkline/get?param=sh600795,day,,2") != 2 {
		t.Errorf("a page of 1000 days: %d, last %v, asked %v", len(page), times(page[max(len(page)-1, 0):], shanghai), f.asked)
	}

	one := get("SSE:600795", "1m", 0, 10)
	if got := times(one, shanghai); !slices.Equal(got, []string{"12-02 09:30"}) || one[0].O != 5.46 || one[0].C != 5.41 || one[0].V != (3644+25560)*100 {
		t.Errorf("1 minute, the auction's in the first: %v %+v", got, one)
	}
	if got := times(get("SSE:600795", "5m", 0, 10), shanghai); !slices.Equal(got, []string{"12-02 09:30", "12-02 14:45"}) {
		t.Errorf("5 minutes: %v", got)
	}
	four := get("SSE:600795", "4h", 0, 10)
	if got := times(four, shanghai); !slices.Equal(got, []string{"12-01 09:30", "12-02 09:30"}) || four[0].O != 5.33 || four[0].C != 5.46 || four[0].H != 5.50 || four[0].V != 40000 {
		t.Errorf("4 hours of hours: %v %+v", got, four)
	}

	hk := get("HKEX:00700", "1m", 0, 10)
	if got := times(hk, hongKong); !slices.Equal(got, []string{"12-01 15:58", "12-01 15:59", "12-02 09:30", "12-02 09:31", "12-02 09:34"}) {
		t.Fatalf("Hong Kong's minutes: %v", got)
	}
	if b := hk[2]; b.O != 347.2 || b.C != 349.6 || b.H != 349.6 || b.L != 347.2 || b.V != 1041811 {
		t.Errorf("9:30, the auction's in it: %+v", b)
	}
	if b := hk[3]; b.O != 349.6 || b.C != 349 || b.V != 1245403-1041811 {
		t.Errorf("9:31, from the minute before's price: %+v", b)
	}
	if got := times(get("HKEX:00700", "5m", 0, 10), hongKong); !slices.Equal(got, []string{"12-02 09:30"}) {
		t.Errorf("Hong Kong's 5 minutes, the one from 15:55 not whole: %v", got)
	}

	q, err := e.Quotes(ctx, []string{"SSE:600795", "HKEX:HSI", "HKEX:00005"})
	if err != nil || !slices.Equal(q, []Ticker{{Symbol: "SSE:600795", Last: 5.42, Open: 5.46}, {Symbol: "HKEX:HSI", Last: 22648.75, Open: 22800.89}}) {
		t.Errorf("quotes, a suspended one left out: %+v %v", q, err)
	}
	s, err := e.Symbols(ctx, "SSE:600795", "HKEX:HSI")
	if err != nil || s[0].Desc != "国电电力" || s[0].Tick != 0.01 || s[1].Desc != "恒生指数" || s[1].Tick != 0.01 {
		t.Errorf("symbols: %+v %v", s, err)
	}

	sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var streamed []Bar
	err = e.Stream(sctx, "SSE:600795", "5m", func(b Bar, closed bool, at int64) {
		if streamed = append(streamed, b); len(streamed) == 4 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(streamed) != 4 || streamed[3].C != 5.42 {
		t.Errorf("stream, twice: %v, %d bars", err, len(streamed))
	}
}

// aShareStamps are the stamps, at their ends, of an A share's bars of m
// minutes on the weekdays from..to: 0935 to 1130 and 1305 to 1500 of 5, and
// of 1 the opening auction's 0930 first when auction says.
func aShareStamps(from, to string, m int, auction bool) (out []string) {
	d0, _ := time.Parse(time.DateOnly, from)
	d1, _ := time.Parse(time.DateOnly, to)
	for d := d0; !d.After(d1); d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		day := d.Format("20060102")
		if m == 1 && auction {
			out = append(out, day+"0930")
		}
		for _, s := range [][2]int{{9*60 + 30, 11*60 + 30}, {13 * 60, 15 * 60}} {
			for t := s[0] + m; t <= s[1]; t += m {
				out = append(out, fmt.Sprintf("%s%02d%02d", day, t/60, t%60))
			}
		}
	}
	return out
}

// Eastmoney keeps an A share's newest minutes only: the bars before its
// first are Tencent's, pages of 800 back, a page asked for from before the
// one already had, and grouped bars only of whole days.
func TestTencentKeepsTheOlderMinutes(t *testing.T) {
	f := &fakeTencent{mkline: map[string][][]string{}}
	for unit, stamps := range map[string][]string{
		"m5": aShareStamps("2026-10-01", "2026-12-02", 5, true), // 45 days, 2,160 bars
		"m1": aShareStamps("2026-11-25", "2026-12-02", 1, true),
	} {
		for _, s := range stamps {
			f.mkline["sh600795/"+unit] = append(f.mkline["sh600795/"+unit], []string{s, "5.00", "5.00", "5.00", "5.00", "1.00"})
		}
	}
	tc := httptest.NewServer(f)
	defer tc.Close()
	his := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		klt, _ := strconv.Atoi(r.URL.Query().Get("klt"))
		var lines []string
		for _, s := range aShareStamps("2026-12-02", "2026-12-02", klt, false) {
			lines = append(lines, fmt.Sprintf("%s-%s-%s %s:%s,5.00,5.00,5.00,5.00,7", s[:4], s[4:6], s[6:8], s[8:10], s[10:]))
		}
		json.NewEncoder(w).Encode(map[string]any{"rc": 0, "data": map[string]any{"klines": lines}})
	}))
	defer his.Close()
	e := Eastmoney{HTTP: tc.Client(), His: his.URL, Push: his.URL, Tencent: tc.URL}
	ctx := context.Background()
	steady := func(bars []Bar, step time.Duration) error {
		for i := 1; i < len(bars); i++ {
			d := time.Duration(bars[i].T-bars[i-1].T) * time.Millisecond
			if d != step && d != 90*time.Minute+step && d < 17*time.Hour { // noon, nights
				return fmt.Errorf("%v after %v", times(bars[i:i+1], shanghai), times(bars[i-1:i], shanghai))
			}
		}
		return nil
	}

	page, err := e.Klines(ctx, "SSE:600795", "5m", 0, 1000)
	if err != nil || len(page) != 1000 || steady(page, 5*time.Minute) != nil {
		t.Fatalf("1,000 of 5 minutes: %d %v %v", len(page), err, steady(page, 5*time.Minute))
	}
	if page[951].V != 100 || page[952].V != 700 || times(page[952:953], shanghai)[0] != "12-02 09:30" {
		t.Errorf("Tencent's to 12-01, Eastmoney's 12-02: %+v %+v", page[951], page[952])
	}
	if f.count("/appstock/app/kline/mkline?param=sh600795,m5,202612020935,800") != 1 || f.count("/appstock/app/kline/mkline") != 2 {
		t.Errorf("Tencent asked %v", f.asked)
	}
	older, err := e.Klines(ctx, "SSE:600795", "5m", page[0].T-1, 1000)
	if err != nil || len(older) != 1000 || steady(append(older, page[0]), 5*time.Minute) != nil {
		t.Fatalf("the page before: %d %v, last %v, first had %v", len(older), err, times(older[max(len(older)-1, 0):], shanghai), times(page[:1], shanghai))
	}
	if first, err := e.Klines(ctx, "SSE:600795", "5m", older[0].T-1, 1000); err != nil || len(first) != 2160-2000 || times(first[:1], shanghai)[0] != "10-01 09:30" {
		t.Fatalf("the first page: %d %v", len(first), err)
	}

	// 3 minutes of Tencent's 1: 800 of them begin inside a day, left out.
	three, err := e.Klines(ctx, "SSE:600795", "3m", 0, 200)
	if err != nil || len(three) != 200 || steady(three, 3*time.Minute) != nil {
		t.Fatalf("200 of 3 minutes: %d %v %v", len(three), err, steady(three, 3*time.Minute))
	}
	for _, b := range three {
		if b.V != 300 && b.V != 400 && b.V != 2100 { // 3 of Tencent's, the auction's in 9:30's; 3 of Eastmoney's
			t.Fatalf("a short 3 minutes: %v %+v", times([]Bar{b}, shanghai), b)
		}
	}
}

// Unadjusted prices ask for an A share's days as traded (不复权), from Eastmoney and,
// while it hangs up, from Tencent; adjusted (前复权) otherwise.
func TestRawDays(t *testing.T) {
	ctx := context.Background()
	f, e := newFakeEast(t)
	for _, raw := range []bool{false, true} {
		e.Adjustment = AdjustmentForward
		if raw {
			e.Adjustment = AdjustmentNone
		}
		if _, err := e.Klines(ctx, "SSE:600795", "1d", 0, 3); err != nil {
			t.Fatal(err)
		}
		if a, want := f.last(), map[bool]string{false: "fqt=1", true: "fqt=0"}[raw]; !strings.Contains(a, want) {
			t.Errorf("raw %v asked Eastmoney %s, want %s", raw, a, want)
		}
	}

	tc := &fakeTencent{}
	srv := httptest.NewServer(tc)
	defer srv.Close()
	east := hangUp(t)
	te := Eastmoney{HTTP: srv.Client(), His: east.URL, Push: east.URL, Tencent: srv.URL, Adjustment: AdjustmentNone}
	days, err := te.Klines(ctx, "SSE:600795", "1d", 0, 3)
	if err != nil || len(days) != 3 || days[2].C != 5.1 {
		t.Fatalf("raw days from Tencent: %+v %v", days, err)
	}
	if a := tc.asked[len(tc.asked)-1]; !strings.HasSuffix(a, ",") {
		t.Errorf("raw asked Tencent %s, want no qfq", a)
	}
}
