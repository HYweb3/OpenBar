package market

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type backupTransport func(*http.Request) (*http.Response, error)

func (f backupTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func backupReply(status int, body []byte) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}
}

func backupClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *http.Client {
	t.Helper()
	return &http.Client{Transport: backupTransport(func(r *http.Request) (*http.Response, error) {
		res, err := fn(r)
		if res != nil {
			res.Request = r
		}
		return res, err
	})}
}

func gbkBytes(s string) []byte {
	b, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(s))
	return b
}

func TestBackupMarketMapping(t *testing.T) {
	for _, id := range []string{"US:AAPL", "CME:NQ", "CME:ES", "FX:EURUSD", "KRX:000660", "TSE:7203", "CBOE:VIX", "TVC:NI225"} {
		if _, ok := backupMarketOf(id); !ok {
			t.Errorf("%s has no backup source", id)
		}
	}
	// Micro contracts really are different products: do not quietly serve
	// the main contract's price under the micro's symbol.
	for _, id := range []string{"CME:MNQ", "CME:MES", "CME:MGC", "SSE:000001"} {
		if ok := (Backup{}).Has(id); ok {
			t.Errorf("%s should have no backup source", id)
		}
	}
}

func TestBackupQuotesSina(t *testing.T) {
	client := backupClient(t, func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.String(), "https://hq.sinajs.cn/list=") {
			t.Fatalf("unexpected quote URL %s", r.URL)
		}
		if r.Header.Get("Referer") != sinaRef {
			t.Fatalf("Sina needs its Referer, got %q", r.Header.Get("Referer"))
		}
		us := make([]string, 27)
		us[0], us[1], us[26] = "苹果", "345.8700", "346.8500"
		s := `var hq_str_gb_aapl="` + strings.Join(us, ",") + `";` + "\n" +
			`var hq_str_hf_NQ="26771.920,,26784.500,26786.250,27120.000,26621.500,12:52:19,26937.750,26923.750,0,1,1,2026-12-07,纳斯达克指数期货,0";` + "\n" +
			`var hq_str_fx_seurusd="12:52:10,1.081900,1.082000,1.082600,21,1.081500,1.083500,1.081400,1.081900,欧元兑美元即期汇率,-0.060000,-0.000700,0.001942,,1.207800,1.079100,,2026-12-07";`
		return backupReply(200, gbkBytes(s)), nil
	})
	b := Backup{HTTP: client}
	got, err := b.Quotes(context.Background(), []string{"US:AAPL", "CME:NQ", "FX:EURUSD"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]float64{
		"US:AAPL":   {346.85, 345.87},
		"CME:NQ":    {26937.75, 26771.92},
		"FX:EURUSD": {1.0826, 1.0819},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d quotes: %+v", len(got), got)
	}
	for _, q := range got {
		w := want[q.Symbol]
		if q.Open != w[0] || q.Last != w[1] {
			t.Errorf("%s: open/last %g/%g, want %g/%g", q.Symbol, q.Open, q.Last, w[0], w[1])
		}
	}
}

func TestBackupQuotesNaver(t *testing.T) {
	client := backupClient(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Path, "worldstock"):
			return backupReply(200, []byte(`{"datas":[{"reutersCode":"7203.T","closePrice":"3,506.0","compareToPreviousClosePrice":"32.0"}]}`)), nil
		case strings.Contains(r.URL.Path, "domestic"):
			return backupReply(200, []byte(`{"datas":[{"itemCode":"000660","closePrice":"1,245,000","compareToPreviousClosePrice":"-8,000"}]}`)), nil
		case strings.Contains(r.URL.Path, "/index/"):
			return backupReply(200, []byte(`{"closePrice":"21.67","compareToPreviousClosePrice":"3.21"}`)), nil
		}
		t.Fatalf("unexpected Naver URL %s", r.URL)
		return nil, nil
	})
	b := Backup{HTTP: client}
	got, err := b.Quotes(context.Background(), []string{"TSE:7203", "KRX:000660", "CBOE:VIX"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]float64{
		"TSE:7203":   {3474, 3506},
		"KRX:000660": {1253000, 1245000},
		"CBOE:VIX":   {18.46, 21.67},
	}
	for _, q := range got {
		w := want[q.Symbol]
		if q.Open != w[0] || q.Last != w[1] {
			t.Errorf("%s: open/last %g/%g, want %g/%g", q.Symbol, q.Open, q.Last, w[0], w[1])
		}
	}
}

func TestBackupUSMinuteBars(t *testing.T) {
	client := backupClient(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.String(), "reinstatement/AAPL_qfq.js") {
			return backupReply(200, []byte(`var AAPL_qfq= {"data":[{"d":"2026-11-12","f":"1","c":"0"}]};`)), nil
		}
		if !strings.Contains(r.URL.String(), "US_MinKService.getMinK") || r.URL.Query().Get("type") != "60" {
			t.Fatalf("unexpected Sina URL %s", r.URL)
		}
		body := `/*<script>location.href='//sina.com';</script>*/` + "\n" +
			`var _x=([{"d":"2026-12-04 15:00:00","o":"344.595","h":"346.750","l":"344.490","c":"345.690","v":"3740597"},` +
			`{"d":"2026-12-04 16:00:00","o":"345.700","h":"346.000","l":"345.000","c":"345.870","v":"100"}]);`
		return backupReply(200, []byte(body)), nil
	})
	b := Backup{HTTP: client}
	bars, err := b.Klines(context.Background(), "US:AAPL", "1h", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 {
		t.Fatalf("got %d bars: %+v", len(bars), bars)
	}
	// Sina stamps a bar at its end, New York time: 16:00 is the 15:00 open.
	want := time.Date(2026, 12, 4, 15, 0, 0, 0, newYork).UnixMilli()
	if bars[1].T != want || bars[1].C != 345.87 {
		t.Fatalf("last bar %+v, want T %d C 345.87", bars[1], want)
	}
	if bars[1].V != 100 {
		t.Fatalf("volume %g, want 100", bars[1].V)
	}
}

// Sina's daily lines are raw prices; the backup fetches its qfq factors and
// puts the bars on the same 前复权 basis as Eastmoney and Yahoo's adjclose.
func TestBackupUSDaysApplyQfq(t *testing.T) {
	client := backupClient(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.String(), "reinstatement/AAPL_qfq.js") {
			return backupReply(200, []byte(`var AAPL_qfq= {"data":[`+
				`{"d":"2026-11-12","f":"1","c":"0"},`+
				`{"d":"2026-08-10","f":"1","c":"-0.27"}]};`)), nil
		}
		if !strings.Contains(r.URL.String(), "US_MinKService.getDailyK") {
			t.Fatalf("unexpected Sina URL %s", r.URL)
		}
		body := `var _x=([` +
			`{"d":"2026-08-01","o":"100","h":"110","l":"90","c":"105","v":"500"},` +
			`{"d":"2026-12-04","o":"100","h":"110","l":"90","c":"105","v":"1000"}]);`
		return backupReply(200, []byte(body)), nil
	})
	b := Backup{HTTP: client}
	bars, err := b.Klines(context.Background(), "US:AAPL", "1d", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 {
		t.Fatalf("got %d bars: %+v", len(bars), bars)
	}
	if bars[0].C != 104.73 || bars[0].O != 99.73 || bars[0].H != 109.73 || bars[0].L != 89.73 {
		t.Fatalf("old bar not 前复权: %+v", bars[0])
	}
	if bars[1].C != 105 || bars[1].V != 1000 {
		t.Fatalf("latest bar changed: %+v", bars[1])
	}
}

func TestBackupFutureGrouping(t *testing.T) {
	client := backupClient(t, func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.String(), "GlobalService.getMink") || r.URL.Query().Get("symbol") != "NQ" {
			t.Fatalf("unexpected Sina URL %s", r.URL)
		}
		if r.URL.Query().Get("type") != "60" {
			t.Fatalf("a 2h chart should be built from hourly bars, got %s", r.URL)
		}
		// Sina stamps the end; after shifting back these open at 00:00
		// and 01:00 New York, inside the same 2-hour bucket.
		body := `var _x=([{"d":"2026-12-07 14:00:00","o":"100","h":"110","l":"90","c":"105","v":"0"},` +
			`{"d":"2026-12-07 15:00:00","o":"105","h":"115","l":"100","c":"110","v":"0"}]);`
		return backupReply(200, []byte(body)), nil
	})
	b := Backup{HTTP: client}
	bars, err := b.Klines(context.Background(), "CME:NQ", "2h", 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 || bars[0].O != 100 || bars[0].H != 115 || bars[0].L != 90 || bars[0].C != 110 {
		t.Fatalf("2h bar %+v", bars)
	}
}

// yahooStub is a Feed that stands in for the backup in the fallback test.
type yahooStub struct {
	called int
	bars   []Bar
}

func (s *yahooStub) Has(string) bool { return true }
func (s *yahooStub) Klines(context.Context, string, string, int64, int) ([]Bar, error) {
	s.called++
	return s.bars, nil
}
func (s *yahooStub) Stream(context.Context, string, string, func(Bar, bool, int64)) error {
	return nil
}
func (s *yahooStub) Quotes(context.Context, []string) ([]Ticker, error) {
	s.called++
	return []Ticker{{Symbol: "US:AAPL", Last: 1}}, nil
}
func (s *yahooStub) Watch(context.Context, []string, func(Ticker)) error { return nil }
func (s *yahooStub) Symbols(context.Context, ...string) ([]Symbol, error) {
	return nil, nil
}
func (s *yahooStub) Search(context.Context, string) ([]Instrument, error) { return nil, nil }

func TestYahooFallsBackAndRests(t *testing.T) {
	var asked int
	y := Yahoo{
		Base: "https://yahoo.test",
		HTTP: backupClient(t, func(r *http.Request) (*http.Response, error) {
			asked++
			return backupReply(429, []byte("Too Many Requests")), nil
		}),
		rest: &yahooRest{},
	}
	stub := &yahooStub{bars: []Bar{{T: 1000, C: 2}}}
	y.Backup = stub

	got, err := y.Klines(context.Background(), "US:AAPL", "1d", 0, 1)
	if err != nil || len(got) != 1 || got[0].C != 2 {
		t.Fatalf("fallback bars %+v, err %v", got, err)
	}
	if asked != 1 || stub.called != 1 {
		t.Fatalf("Yahoo asked %d times, backup %d times", asked, stub.called)
	}
	// After a failure all chart copies go straight to the backup for a while.
	copy := y
	copy.RTH = true
	if _, err := copy.Klines(context.Background(), "US:AAPL", "1d", 0, 1); err != nil {
		t.Fatal(err)
	}
	if asked != 1 || stub.called != 2 {
		t.Fatalf("cool-off failed: Yahoo asked %d times, backup %d times", asked, stub.called)
	}
	if _, err := y.Quotes(context.Background(), []string{"US:AAPL"}); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("quotes asked Yahoo during the cool-off: %d", asked)
	}
}

// A request the app gave up on (a chart switched away, cancelling its
// stream) is not Yahoo failing: it must not send every chart to the
// backup for the cool-off.
func TestYahooCancelIsNotAFailure(t *testing.T) {
	y := Yahoo{
		Base: "https://yahoo.test",
		HTTP: backupClient(t, func(r *http.Request) (*http.Response, error) {
			return nil, r.Context().Err()
		}),
		rest: &yahooRest{},
	}
	stub := &yahooStub{}
	y.Backup = stub
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = y.Stream(ctx, "US:AAPL", "1d", func(Bar, bool, int64) {})
	_, _ = y.Klines(ctx, "US:AAPL", "1d", 0, 1)
	if y.onBackup() || stub.called != 0 {
		t.Fatalf("a cancelled request switched to the backup: resting=%v backup calls=%d", y.onBackup(), stub.called)
	}
}

func TestYahooUsesBackupSearchOnFailure(t *testing.T) {
	asked := 0
	y := Yahoo{
		HTTP: backupClient(t, func(r *http.Request) (*http.Response, error) {
			asked++
			return backupReply(429, []byte("Too Many Requests")), nil
		}),
	}
	stub := &yahooStub{}
	y.Backup = stub
	got, err := y.Search(context.Background(), "AAPL")
	if err != nil || got != nil || asked != 1 {
		t.Fatalf("search %v, err %v, Yahoo asked %d times", got, err, asked)
	}
	_ = stub
}
