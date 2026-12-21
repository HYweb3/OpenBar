package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeISS answers as the Moscow Exchange's ISS did on 2026-12-21, whatever
// the bars asked end at, and notes what was asked.
type fakeISS struct {
	mu    sync.Mutex
	asked []*url.URL
}

func (f *fakeISS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL)
	f.mu.Unlock()
	q := r.URL.Query()
	var file string
	switch {
	case strings.HasSuffix(r.URL.Path, "/candles.json"):
		file = map[string]string{"60": "moex_SBER_1h.json", "24": "moex_SBER_1d.json"}[q.Get("interval")]
	case r.URL.Path == "/engines/stock/markets/index/securities.json":
		file = "moex_index_quotes.json"
	case r.URL.Path == "/engines/stock/markets/shares/boards/TQBR/securities.json" && q.Get("iss.only") == "securities":
		file = "moex_symbols.json"
	case r.URL.Path == "/engines/stock/markets/shares/boards/TQBR/securities.json":
		file = "moex_quotes.json"
	}
	body, err := os.ReadFile("testdata/" + file)
	if file == "" || err != nil || q.Get("iss.meta") != "off" {
		http.NotFound(w, r)
		return
	}
	w.Write(body)
}

func (f *fakeISS) last() *url.URL {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[len(f.asked)-1]
}

func newFakeISS(t *testing.T) (*fakeISS, MOEX) {
	f := &fakeISS{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, MOEX{HTTP: srv.Client(), Base: srv.URL}
}

// Bars come newest first from ISS, on Moscow's clock: hours as ISS has
// them, a day opening at 6:50; the page before a bar asks for those up to
// the second before it, a day's up to the midnight before; 4 hours are
// hours by Moscow's, the first group left out where its hours are missing;
// an index's are under the indices (#158).
func TestMOEXKlines(t *testing.T) {
	f, m := newFakeISS(t)
	ctx := context.Background()
	hours, err := m.Klines(ctx, "MOEX:SBER", "1h", 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := times(hours, moscow); !slices.Equal(got, []string{"12-20 14:00", "12-20 15:00", "12-20 16:00", "12-20 17:00", "12-20 18:00"}) ||
		hours[4] != (Bar{T: localAt(moscow, "2026-12-20 18:00"), O: 270.7, H: 270.76, L: 270.54, C: 270.76, V: 151959}) {
		t.Fatalf("hours: %v %+v", got, hours)
	}
	a := f.last()
	if a.Path != "/engines/stock/markets/shares/boards/TQBR/securities/SBER/candles.json" || a.Query().Get("interval") != "60" ||
		a.Query().Get("iss.reverse") != "true" || a.Query().Has("till") {
		t.Fatalf("asked %s", a)
	}
	m.Klines(ctx, "MOEX:SBER", "1h", hours[2].T-1, 5)
	if till := f.last().Query().Get("till"); till != "2026-12-20 15:59:59" {
		t.Fatalf("the page before 16:00 till %q", till)
	}
	days, err := m.Klines(ctx, "MOEX:SBER", "1d", 0, 3)
	if err != nil || !slices.Equal(times(days, moscow), []string{"12-18 06:50", "12-19 06:50", "12-20 06:50"}) || days[2].C != 270.76 {
		t.Fatalf("days: %v %+v %v", times(days, moscow), days, err)
	}
	m.Klines(ctx, "MOEX:SBER", "1d", days[0].T-1, 3)
	if a := f.last(); a.Query().Get("interval") != "24" || a.Query().Get("till") != "2026-12-17 23:59:59" {
		t.Fatalf("the page before Dec 18 asked %s", a)
	}
	four, err := m.Klines(ctx, "MOEX:SBER", "4h", 0, 10)
	if err != nil || !slices.Equal(times(four, moscow), []string{"12-20 08:00", "12-20 12:00", "12-20 16:00"}) ||
		four[0] != (Bar{T: localAt(moscow, "2026-12-20 08:00"), O: 270.27, H: 270.52, L: 270.27, C: 270.48, V: 1414 + 203892 + 64427}) {
		t.Fatalf("4 hours: %v %+v %v", times(four, moscow), four, err)
	}
	if _, err := m.Klines(ctx, "MOEX:IMOEX", "1d", 0, 3); err != nil || f.last().Path != "/engines/stock/markets/index/securities/IMOEX/candles.json" {
		t.Fatalf("the index asked %s, %v", f.last(), err)
	}
	if _, err := m.Klines(ctx, "US:AAPL", "1d", 0, 3); err == nil {
		t.Fatal("a US stock from MOEX")
	}
}

// A share's price moves from the day before's official close, an index's
// from its close; each with what it traded today in roubles.
func TestMOEXQuotes(t *testing.T) {
	_, m := newFakeISS(t)
	q, err := m.Quotes(context.Background(), []string{"MOEX:SBER", "MOEX:GAZP", "MOEX:IMOEX"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Ticker{
		{Symbol: "MOEX:SBER", Open: 270.02, Last: 270.76, QuoteVolume: 1014387279},
		{Symbol: "MOEX:GAZP", Open: 90.11, Last: 90, QuoteVolume: 748822527},
		{Symbol: "MOEX:IMOEX", Open: 2176.56, Last: 2175.28, QuoteVolume: 484185849},
	} {
		if !slices.Contains(q, want) {
			t.Errorf("no %+v in %+v", want, q)
		}
	}
}

// A share's step and English name are ISS's; an index keeps its own name.
func TestMOEXSymbols(t *testing.T) {
	_, m := newFakeISS(t)
	got, err := m.Symbols(context.Background(), "MOEX:SBER", "MOEX:YDEX", "MOEX:IMOEX")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Symbol{
		{Name: "MOEX:SBER", Base: "SBER", Tick: 0.01, Desc: "Sberbank"},
		{Name: "MOEX:YDEX", Base: "YDEX", Tick: 0.5, Desc: "YANDEX"},
		{Name: "MOEX:IMOEX", Base: "IMOEX", Tick: 0.01, Desc: "俄罗斯 MOEX 指数"},
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %+v in %+v", want, got)
		}
	}
}

// ISS's list gives the TQBR board's shares trading, by code, English name
// and step; those it lists as not trading are left out.
func TestParseMOEXList(t *testing.T) {
	body, _ := os.ReadFile("testdata/moex_tqbr.json")
	list, err := ParseMOEXList(body)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, in := range list {
		ids = append(ids, in.ID)
	}
	if !slices.Equal(ids, []string{"MOEX:GAZP", "MOEX:SBER", "MOEX:VEON-RX", "MOEX:YDEX"}) {
		t.Fatalf("listed: %v", ids)
	}
	if y := list[3]; y.Name != "YANDEX" || y.Tick != 0.5 || y.Loc != moscow || y.Delay == 0 {
		t.Fatalf("YDEX: %+v", y)
	}
	if _, err := ParseMOEXList([]byte(`{"securities":{"columns":["SECID"],"data":[]}}`)); err == nil {
		t.Fatal("an empty list taken")
	}
}
