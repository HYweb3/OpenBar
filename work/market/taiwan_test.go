package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTaiwanMarkets(t *testing.T) {
	for id, ticker := range map[string]string{"TWSE:2330": "2330.TW", "TWSE:00631L": "00631L.TW", "TPEX:6488": "6488.TWO", "TWSE:TAIEX": "^TWII"} {
		in, ok := InstrumentOf(id)
		if !ok || in.Ticker != ticker || in.Currency != "TWD" || in.Minutes() != 270 || !IsListed(id) || in.Index != (id == "TWSE:TAIEX") {
			t.Errorf("%s: %+v, %v", id, in, ok)
		}
	}
	for _, id := range []string{"TWSE:ABC", "TWSE:233", "TPEX:TAIEX", "TWSE:2330.TW"} {
		if in, ok := InstrumentOf(id); ok {
			t.Errorf("%s is %+v", id, in)
		}
	}
}

func TestTaiwanList(t *testing.T) {
	data, err := os.ReadFile("testdata/taiwan_list.json")
	if err != nil {
		t.Fatal(err)
	}
	list, err := ParseTaiwanList(data)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, in := range list {
		got = append(got, in.ID+" "+in.Name+" "+in.Alias)
	}
	want := []string{"TWSE:0050 元大台灣50 元大台湾50", "TPEX:006201 元大富櫃50 元大富柜50", "TWSE:00631L 元大台灣50正2 元大台湾50正2",
		"TWSE:00878 國泰永續高股息 国泰永续高股息", "TWSE:1301 台塑 台塑", "TWSE:2317 鴻海 鸿海", "TWSE:2330 台積電 台积电",
		"TPEX:3105 穩懋 稳懋", "TPEX:6488 環球晶 环球晶", "TPEX:8069 元太 元太"} // no warrant
	if !slices.Equal(got, want) {
		t.Errorf("the list is\n%s", strings.Join(got, "\n"))
	}
	if _, err := ParseTaiwanList([]byte(`{"TWSE":[],"TPEX":[]}`)); err == nil {
		t.Error("empty lists taken")
	}
}

// misServer answers with rows, one request after another, the last again and
// again.
func misServer(t *testing.T, rows ...string) (*httptest.Server, *[]string) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("ex_ch"))
		fmt.Fprintf(w, `{"msgArray":[%s]}`, rows[min(len(asked), len(rows))-1])
	}))
	t.Cleanup(srv.Close)
	return srv, &asked
}

func TestTaiwanQuotes(t *testing.T) {
	srv, asked := misServer(t, `
		{"ex":"tse","ch":"2330.tw","d":"20261228","t":"13:30:00","z":"2120.0000","y":"2110.0000","o":"2100.0000","h":"2135.0000","l":"2090.0000","v":"17762"},
		{"ex":"otc","ch":"6488.tw","d":"20261228","t":"10:00:05","z":"-","y":"524.0000","o":"519.0000","h":"565.0000","l":"513.0000","v":"8759","b":"531.0000_530.0000_","trade":{"z":"532.0000","t":"10:00:00"}},
		{"ex":"otc","ch":"8069.tw","d":"20261228","t":"08:59:00","z":"-","y":"250.0000","o":"-","h":"-","l":"-","v":"0","b":"300.0000_"},
		{"ex":"tse","ch":"t00.tw","d":"20261228","t":"13:33:00","z":"37870.34","y":"38040.02","o":"37965.71","h":"38220.84","l":"37208.29"},
		{"c":"","z":"-"}`)
	tw := Taiwan{Yahoo: Yahoo{HTTP: srv.Client()}, MIS: srv.URL}
	got, err := tw.Quotes(context.Background(), []string{"TWSE:2330", "TPEX:6488", "TPEX:8069", "TWSE:TAIEX", "TWSE:9999"})
	want := []Ticker{
		{Symbol: "TWSE:2330", Open: 2110, Last: 2120, QuoteVolume: 2120 * 17762 * 1000},
		{Symbol: "TPEX:6488", Open: 524, Last: 532, QuoteVolume: 532 * 8759 * 1000}, // the trade before, not the bid
		{Symbol: "TPEX:8069", Open: 250, Last: 250},                                 // not open yet
		{Symbol: "TWSE:TAIEX", Open: 38040.02, Last: 37870.34},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("quotes %+v, %v", got, err)
	}
	if ch := (*asked)[0]; ch != "tse_2330.tw|otc_6488.tw|otc_8069.tw|tse_t00.tw|tse_9999.tw" {
		t.Errorf("asked for %s", ch)
	}
}

// The bars since Yahoo's last are made of the exchange's prices: the first
// has none of the volume traded before it was seen, and gives way to Yahoo's.
func TestTaiwanBarsOfThePrices(t *testing.T) {
	in, _ := InstrumentOf("TWSE:2330")
	at := func(clock string) time.Time {
		v, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-28 "+clock, taipei)
		return v
	}
	ms := func(clock string) int64 { return at(clock).UnixMilli() }
	l := twBars{in: in, size: 60_000}
	l.trust([]Bar{{T: ms("10:00:00"), O: 90, H: 91, L: 89, C: 90, V: 5000}})
	for _, q := range []struct {
		clock       string
		last, total float64
		want        Bar
	}{
		{"10:20:10", 100, 9_000_000, Bar{T: ms("10:20:00"), O: 100, H: 100, L: 100, C: 100}},
		{"10:20:40", 102, 9_003_000, Bar{T: ms("10:20:00"), O: 100, H: 102, L: 100, C: 102, V: 3000}},
		{"10:20:40", 102, 9_003_000, Bar{}}, // nothing new
		{"10:21:05", 101, 9_004_000, Bar{T: ms("10:21:00"), O: 101, H: 101, L: 101, C: 101, V: 1000}},
	} {
		got := l.take(twQuote{at: at(q.clock), last: q.last, open: 95, total: q.total})
		if q.want == (Bar{}) {
			if len(got) != 0 {
				t.Errorf("%s again: %+v", q.clock, got)
			}
		} else if len(got) != 1 || got[0] != q.want {
			t.Errorf("%s: %+v, want %+v", q.clock, got, q.want)
		}
	}
	yahoos := Bar{T: ms("10:21:00"), O: 99, H: 101, L: 98, C: 99, V: 800}
	l.trust([]Bar{{T: ms("10:20:00")}, yahoos})
	if got, want := l.over(yahoos), (Bar{T: ms("10:21:00"), O: 99, H: 101, L: 98, C: 101, V: 1000}); got != want || len(l.bars) != 1 {
		t.Errorf("Yahoo's bar with ours in it: %+v, want %+v; %d kept", got, want, len(l.bars))
	}
	// The closing auction's trade is the last bar's.
	if got := l.take(twQuote{at: at("13:30:00"), last: 103, open: 95, total: 9_500_000}); len(got) != 1 || got[0].T != ms("13:29:00") {
		t.Errorf("the close: %+v", got)
	}
	d := twBars{in: in, size: 86_400_000}
	want := Bar{T: ms("09:00:00"), O: 95, H: 104, L: 94, C: 103, V: 9_500_000}
	if got := d.take(twQuote{at: at("13:30:00"), last: 103, open: 95, high: 104, low: 94, total: 9_500_000}); len(got) != 1 || got[0] != want {
		t.Errorf("the day: %+v, want %+v", got, want)
	}
}

// A chart hears Yahoo's bars, then the exchange's day; with Yahoo away, the
// exchange's still.
func TestTaiwanStream(t *testing.T) {
	mis, _ := misServer(t, `{"ex":"tse","ch":"2330.tw","d":"20261228","t":"11:00:00","z":"2125","y":"2110","o":"2100","h":"2130","l":"2095","v":"100"}`)
	day := time.Date(2026, 12, 28, 9, 0, 0, 0, taipei)
	for _, up := range []bool{true, false} {
		yahoo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !up {
				http.Error(w, "away", http.StatusInternalServerError)
				return
			}
			w.Write(chartBody("1d", []int64{day.AddDate(0, 0, -3).Unix(), day.Unix()}, []float64{2110, 2105}, []float64{900, 50}, `,"exchangeTimezoneName":"Asia/Taipei"`))
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		tw := Taiwan{Yahoo: Yahoo{HTTP: mis.Client(), Base: yahoo.URL}, MIS: mis.URL, Every: time.Millisecond}
		want := Bar{T: day.UnixMilli(), O: 2100, H: 2130, L: 2095, C: 2125, V: 100_000}
		var heard []Bar
		tw.Stream(ctx, "TWSE:2330", "1d", func(b Bar, _ bool, _ int64) {
			if heard = append(heard, b); b == want {
				cancel()
			}
		})
		if len(heard) == 0 || heard[len(heard)-1] != want {
			t.Errorf("Yahoo up %v: heard %+v", up, heard)
		}
		cancel()
		yahoo.Close()
	}
}

// The week so far is its days', today's volume in it.
func TestTaiwanWeek(t *testing.T) {
	mis, _ := misServer(t, `{"ex":"tse","ch":"2330.tw","d":"20261229","t":"11:00:00","z":"2125","y":"2110","o":"2100","h":"2130","l":"2095","v":"100"}`)
	monday := time.Date(2026, 12, 28, 9, 0, 0, 0, taipei)
	yahoo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gran := r.URL.Query().Get("interval")
		ts := []int64{monday.AddDate(0, 0, -4).Unix(), monday.Unix(), monday.AddDate(0, 0, 1).Unix()}
		w.Write(chartBody(gran, ts, []float64{2150, 2110, 2105}, []float64{900, 7000, 50}, `,"exchangeTimezoneName":"Asia/Taipei"`))
	}))
	defer yahoo.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tw := Taiwan{Yahoo: Yahoo{HTTP: mis.Client(), Base: yahoo.URL}, MIS: mis.URL, Every: time.Millisecond}
	want := Bar{T: monday.UnixMilli(), O: 2110, H: 2130, L: 2095, C: 2125, V: 107_000}
	var last Bar
	tw.Stream(ctx, "TWSE:2330", "1w", func(b Bar, _ bool, _ int64) {
		if last = b; b == want {
			cancel()
		}
	})
	if last != want {
		t.Errorf("the week is %+v, want %+v", last, want)
	}
}

// A day Yahoo has no prices for is the exchange's, in the TAIEX's days and
// weeks; a holiday stays out, and the month is asked for once.
func TestTaiwanIndexDayYahooLacks(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, taipei) }
	yahoo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(chartBody("1d", []int64{day(23).Unix(), day(24).Unix(), day(29).Unix()}, []float64{37271, 38040, 38528}, []float64{4, 3, 0}, `,"exchangeTimezoneName":"Asia/Taipei"`))
	}))
	defer yahoo.Close()
	var asked []string
	twse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("date"))
		fmt.Fprint(w, `{"stat":"OK","data":[["115/12/24","37,460.48","38,215.63","37,460.48","38,040.02"],["115/12/28","37,965.71","38,220.84","37,208.29","37,870.34"]]}`)
	}))
	defer twse.Close()
	tw := Taiwan{Yahoo: Yahoo{HTTP: twse.Client(), Base: yahoo.URL}, Days: twse.URL}
	monday := Bar{T: day(28).UnixMilli(), O: 37965.71, H: 38220.84, L: 37208.29, C: 37870.34}
	bars, err := tw.Klines(context.Background(), "TWSE:TAIEX", "1d", day(29).UnixMilli(), 100)
	if err != nil || len(bars) != 4 || bars[2] != monday || bars[3].T != day(29).UnixMilli() {
		t.Errorf("days %+v, %v", bars, err)
	}
	weeks, err := tw.Klines(context.Background(), "TWSE:TAIEX", "1w", day(29).UnixMilli(), 100)
	if want := (Bar{T: monday.T, O: monday.O, H: 38528, L: monday.L, C: 38528}); err != nil || len(weeks) != 2 || weeks[1] != want {
		t.Errorf("weeks %+v, %v, want the last %+v", weeks, err, want)
	}
	if !slices.Equal(asked, []string{"20261201"}) {
		t.Errorf("asked the exchange for %v", asked)
	}
}

// Taiwan's exchanges and Yahoo, asked: CANDLE_LIVE=1.
func TestTaiwanLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("set CANDLE_LIVE=1 to ask the exchanges")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	c := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	tw := Taiwan{Yahoo: Yahoo{HTTP: c}}
	data, err := TaiwanList(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := ParseTaiwanList(data)
	t.Logf("%d shares and funds, %d KB", len(list), len(data)>>10)
	ids := []string{"TWSE:2330", "TPEX:6488", "TWSE:0050", "TWSE:TAIEX"}
	got, err := tw.Quotes(ctx, ids)
	if err != nil || len(got) != len(ids) {
		t.Errorf("quotes %+v, %v", got, err)
	}
	for _, q := range got {
		t.Logf("%+v", q)
	}
	for _, id := range ids {
		for _, iv := range []string{"1m", "1h", "1d", "1w", "1M"} {
			bars, err := tw.Klines(ctx, id, iv, time.Now().UnixMilli(), 500)
			if err != nil || len(bars) < 50 {
				t.Errorf("%s %s: %d bars, %v", id, iv, len(bars), err)
				continue
			}
			b := bars[len(bars)-1]
			var seen []string
			sctx, stop := context.WithTimeout(ctx, 4*time.Second)
			tw.Stream(sctx, id, iv, func(b Bar, _ bool, _ int64) {
				seen = append(seen, fmt.Sprintf("%s C%v V%.0f", time.UnixMilli(b.T).In(taipei).Format("01-02 15:04"), b.C, b.V))
			})
			stop()
			t.Logf("%s %s: %d from %s, last %s C%v V%.0f; stream %v", id, iv, len(bars), time.UnixMilli(bars[0].T).In(taipei).Format("2006-01-02 15:04"),
				time.UnixMilli(b.T).In(taipei).Format("01-02 15:04"), b.C, b.V, seen)
		}
	}
}
