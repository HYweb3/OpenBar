package main

import (
	"bytes"
	"candle/market"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var magenta = color.RGBA{255, 0, 255, 255}

// iconPNG is a square of c, 32 pixels across, as a PNG.
func iconPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeBinance counts what is asked of it; a nil list or icon fails.
type fakeBinance struct {
	urls           map[string]string
	icon           []byte
	lists, fetches int
	got            []string        // the addresses fetched
	none           map[string]bool // addresses with no picture
}

func (f *fakeBinance) list(context.Context, map[string]string) (map[string]string, error) {
	f.lists++
	if f.urls == nil {
		return nil, errors.New("no list")
	}
	return f.urls, nil
}

func (f *fakeBinance) fetch(_ context.Context, u string) ([]byte, error) {
	f.fetches++
	f.got = append(f.got, u)
	if f.none[u] {
		return nil, fmt.Errorf("icon %s: %w", u, market.ErrNoIcon)
	}
	if f.icon == nil {
		return nil, errors.New("no icon")
	}
	return f.icon, nil
}

// iconApp is testApp with its background work done at once, its icons from
// f, kept in dir.
func iconApp(dir string, f *fakeBinance) *application {
	a := testApp()
	a.spawn = func(fn func()) { fn() }
	a.icons = newIcons(dir, f.list, f.fetch)
	return a
}

// iconOf asks for coin's icon a few times, as frames do: reading the list,
// asking Binance for it again for a coin it lacks, fetching the icon.
func iconOf(a *application, coin string) *ui.Bitmap {
	for range 5 {
		if b := a.icon(coin); b != nil {
			return b
		}
	}
	return nil
}

func TestIconsAreFetchedOnceAndKept(t *testing.T) {
	dir := t.TempDir()
	f := &fakeBinance{urls: map[string]string{"BTC": "https://x/btc.png", "币安人生": "https://x/life.png"}, icon: iconPNG(t, magenta)}
	a := iconApp(dir, f)
	if a.icon("BTC") != nil {
		t.Fatal("an icon before the list")
	}
	for _, coin := range []string{"BTC", "币安人生"} {
		if b := iconOf(a, coin); b == nil {
			t.Fatalf("no icon for %s", coin)
		} else if w, h := b.Size(); w != 32 || h != 32 {
			t.Fatalf("%s's icon is %dx%d", coin, w, h)
		}
	}
	if iconOf(a, "BTC"); f.lists != 1 || f.fetches != 2 {
		t.Fatalf("asked for the list %d times and icons %d times, want 1 and 2", f.lists, f.fetches)
	}
	if _, err := os.Stat(iconListFile(dir)); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(filepath.Join(dir, "icons"))
	var names []string
	for _, e := range files {
		names = append(names, e.Name())
	}
	if len(names) != 2 || !strings.HasPrefix(names[0], "BTC-") || !strings.HasPrefix(names[1], "x") {
		t.Fatalf("kept %v", names) // the Chinese name kept in hex, nothing half written
	}

	// Another run, Binance out of reach: all from the folder.
	off := &fakeBinance{}
	b := iconApp(dir, off)
	if iconOf(b, "BTC") == nil || iconOf(b, "币安人生") == nil || off.lists != 0 || off.fetches != 0 {
		t.Fatalf("from the folder: asked for the list %d times and icons %d times", off.lists, off.fetches)
	}
}

// A week old, the list is asked for again; Binance not answering, the old
// one stands. A coin it lacks has the list asked for once more in a run.
func TestIconListRefreshes(t *testing.T) {
	dir := t.TempDir()
	writeIconList(dir, map[string]string{"BTC": "https://x/btc.png"})
	old := time.Now().Add(-iconListAge - time.Hour)
	os.Chtimes(iconListFile(dir), old, old)

	off := &fakeBinance{icon: iconPNG(t, magenta)}
	a := iconApp(dir, off)
	if iconOf(a, "BTC") == nil || off.lists != 1 {
		t.Fatalf("a stale list and no answer: icon missing, or the list asked for %d times", off.lists)
	}

	f := &fakeBinance{urls: map[string]string{"BTC": "https://x/btc.png", "NEW": "https://x/new.png"}, icon: iconPNG(t, magenta)}
	b := iconApp(dir, f)
	if iconOf(b, "BTC") == nil || f.lists != 1 {
		t.Fatalf("a stale list: the list asked for %d times", f.lists)
	}
	if fi, err := os.Stat(iconListFile(dir)); err != nil || time.Since(fi.ModTime()) > time.Minute {
		t.Fatal("the new list was not kept")
	}

	// The list kept is fresh now, but lacks a coin listed since.
	writeIconList(dir, map[string]string{"BTC": "https://x/btc.png"})
	c := iconApp(dir, f)
	f.lists = 0
	if iconOf(c, "NEW") == nil || f.lists != 1 {
		t.Fatalf("a coin the list lacks: asked for it %d times", f.lists)
	}
	if iconOf(c, "NONE") != nil || f.lists != 1 {
		t.Fatalf("a coin Binance has no icon for: the list asked for %d times", f.lists)
	}
}

// The list v0.20.4 kept has Binance's icons still, and their files: updating
// with neither site in reach loses none of them, and in reach has the new list.
func TestIconsOutliveAnUpdate(t *testing.T) {
	dir := t.TempDir()
	btc := "https://x/btc.png"
	if err := os.WriteFile(filepath.Join(dir, "icons.json"), []byte(`{"BTC":"`+btc+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(iconFile(dir, "BTC", btc), iconPNG(t, magenta))
	off := &fakeBinance{}
	if a := iconApp(dir, off); iconOf(a, "BTC") == nil || off.lists != 1 || off.fetches != 0 {
		t.Fatalf("offline: no icon, or asked for the list %d times and icons %d times", off.lists, off.fetches)
	}
	f := &fakeBinance{urls: map[string]string{"BTC": btc, "GT": "https://x/gt.png"}, icon: iconPNG(t, magenta)}
	if a := iconApp(dir, f); iconOf(a, "GT") == nil || f.lists != 1 {
		t.Fatalf("online: no icon of the new list, asked for %d times", f.lists)
	}
}

// oneSite is a client for which binance.com is out of reach, and
// CoinMarketCap has two coins.
type oneSite struct{}

func (oneSite) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.coinmarketcap.com" {
		return nil, errors.New("out of reach")
	}
	body := `{"data":{"cryptoCurrencyMap":[{"id":1,"symbol":"BTC","rank":1},{"id":2,"symbol":"GT","rank":60}]}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

// With binance.com out of reach, CoinMarketCap's list fills in what the one
// kept lacks and takes none of its icons.
func TestIconsOfOneSiteAddToThoseKept(t *testing.T) {
	dir := t.TempDir()
	writeIconList(dir, map[string]string{"BTC": "https://x/btc.png", "币安人生": "https://x/life.png"})
	old := time.Now().Add(-iconListAge - time.Hour)
	os.Chtimes(iconListFile(dir), old, old)
	a := iconApp(dir, &fakeBinance{icon: iconPNG(t, magenta)})
	a.icons.list = func(ctx context.Context, kept map[string]string) (map[string]string, error) {
		return market.CoinIcons(ctx, &http.Client{Transport: oneSite{}}, kept)
	}
	iconOf(a, "BTC")
	want := map[string]string{"BTC": "https://x/btc.png", "币安人生": "https://x/life.png", "GT": "https://s2.coinmarketcap.com/static/img/coins/64x64/2.png"}
	if !maps.Equal(a.icons.urls, want) {
		t.Errorf("the list: %v, want %v", a.icons.urls, want)
	}
	if got, _ := readIconList(dir); !maps.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}

// An icon that did not come is asked for again after a while, not every
// frame; one kept damaged is fetched again.
func TestIconFailureWaits(t *testing.T) {
	dir := t.TempDir()
	f := &fakeBinance{urls: map[string]string{"BTC": "https://x/btc.png"}}
	a := iconApp(dir, f)
	if iconOf(a, "BTC") != nil || iconOf(a, "BTC") != nil || f.fetches != 1 {
		t.Fatalf("failing: fetched %d times", f.fetches)
	}
	f.icon = iconPNG(t, magenta)
	a.icons.failed["BTC"] = time.Now().Add(-iconRetry)
	if iconOf(a, "BTC") == nil || f.fetches != 2 {
		t.Fatalf("after the wait: fetched %d times", f.fetches)
	}

	file := iconFile(dir, "BTC", "https://x/btc.png")
	os.WriteFile(file, []byte("<html>"), 0o644)
	b := iconApp(dir, f)
	if iconOf(b, "BTC") == nil || f.fetches != 3 {
		t.Fatalf("a damaged file: fetched %d times", f.fetches)
	}
	if data, _ := os.ReadFile(file); !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Fatal("the damaged file stays")
	}
}

func TestInitial(t *testing.T) {
	for coin, want := range map[string]string{"btc": "B", "1000SATS": "S", "币安人生": "币", "1000": "1", "": "?"} {
		if got := initial(coin); got != want {
			t.Errorf("initial(%q) = %q, want %q", coin, got, want)
		}
	}
}

// count is how many pixels in r are c.
func count(img *image.RGBA, r image.Rectangle, c color.RGBA) (n int) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.RGBAAt(x, y) == c {
				n++
			}
		}
	}
	return n
}

// The icons show in the top bar, the legend unless the settings say not, the
// watchlist and the search; a coin without one has its letter.
func TestIconsShow(t *testing.T) {
	a := testApp()
	icon, err := ui.DecodeBitmap(iconPNG(t, magenta))
	if err != nil {
		t.Fatal(err)
	}
	a.icons.urls = map[string]string{}
	for _, coin := range []string{"BTC", "ETH", "SOL", "BNB", "XRP", "DOGE", "SUI", "PEPE"} { // not ADA
		a.icons.bitmaps[coin] = icon
	}
	tt := newTester(a, true)
	disc := 200 // of a 20 DIP disc's 314 pixels, at least
	top := image.Rect(0, 0, 500, topChrome)
	left := int(chartLeft(a))
	legend := image.Rect(left, topChrome, left+300, topChrome+40)
	watch := image.Rect(1320-watchW, topChrome, 1320, 820)
	img := tt.Image()
	if n := count(img, top, magenta); n < disc*3/4 { // the market's mark, one there now
		t.Fatalf("%d icon pixels in the top bar", n)
	}
	if n := count(img, legend, magenta); n < disc*3/4 {
		t.Fatalf("%d icon pixels in the legend", n)
	}
	if n, want := count(img, watch, magenta), disc*(len(a.set.Watch)-1); n < want {
		t.Fatalf("%d icon pixels in the watchlist, want %d", n, want)
	}
	if !tt.HasText("A") {
		t.Fatal("ADA has no letter")
	}
	shot(t, tt, "icons")

	a.set.Chart.Logo = false
	a.publishUI()
	tt.Frame()
	if n := count(tt.Image(), legend, magenta); n != 0 {
		t.Fatalf("the legend's icon turned off: %d of its pixels", n)
	}
	a.query = "pe"
	tt.Frame()
	tt.Frame()
	if n := count(tt.Image(), watch, magenta); n < disc*2 { // PEPE/USDT and PEPE/FDUSD
		t.Fatalf("%d icon pixels in the search", n)
	}
}

// A stock's logo comes from FMP, without Binance's list, kept like a coin's;
// a stock with none shows its letter and is not asked for again.
func TestStockLogos(t *testing.T) {
	dir := t.TempDir()
	f := &fakeBinance{icon: iconPNG(t, magenta), none: map[string]bool{market.StockLogo("ZZZZ"): true}}
	a := iconApp(dir, f)
	if iconOf(a, "US:NVDA") == nil || f.lists != 0 || len(f.got) != 1 || f.got[0] != "https://financialmodelingprep.com/image-stock/NVDA.png" {
		t.Fatalf("NVDA: lists %d, fetched %v", f.lists, f.got)
	}
	if b := iconApp(dir, f); iconOf(b, "US:NVDA") == nil || f.fetches != 1 {
		t.Fatalf("NVDA's logo not kept: %d fetches", f.fetches)
	}
	for range 3 {
		a.icon("US:ZZZZ")
	}
	a.icons.failed["US:ZZZZ"] = a.icons.failed["US:ZZZZ"].Add(-iconRetry - time.Minute) // a while later
	if a.icon("US:ZZZZ") != nil || f.fetches != 2 {
		t.Fatalf("a stock without a logo: %d fetches", f.fetches)
	}
	if a.icon("CME:NQ") != nil || f.fetches != 2 {
		t.Fatal("a future's icon asked for")
	}
}

// logoPNG is a w×h logo as a PNG: each pixel what at says.
func logoPNG(t *testing.T, w, h int, at func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, at(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A stock's logo shows as a disc of its own: the color of the tile it came
// on, no square left in it; a mark on nothing on white, or on dark when it
// is drawn in white; the mark large in it, whatever room it came with.
func TestLogoDiscs(t *testing.T) {
	white, black := color.RGBA{255, 255, 255, 255}, color.RGBA{0, 0, 0, 255}
	blue, red := color.RGBA{30, 160, 220, 255}, color.RGBA{230, 30, 20, 255}
	none := color.RGBA{}
	box := func(x, y, x0, x1 int) bool { return x >= x0 && x < x1 && y >= x0 && y < x1 }
	for _, c := range []struct {
		name       string
		png        []byte
		disc, mark color.RGBA
	}{
		{"a small mark on a white tile, as Equinix's", logoPNG(t, 250, 250, func(x, y int) color.RGBA {
			if box(x, y, 110, 140) {
				return black
			}
			return white
		}), white, black},
		{"white on a blue tile, as iShares'", logoPNG(t, 100, 100, func(x, y int) color.RGBA {
			if box(x, y, 30, 70) {
				return white
			}
			return blue
		}), blue, white},
		{"a rounded red tile on white, as PDD's", logoPNG(t, 128, 128, func(x, y int) color.RGBA {
			if dx, dy := max(0, abs(x*2-127)/2-44), max(0, abs(y*2-127)/2-44); dx*dx+dy*dy > 20*20 {
				return white
			}
			if box(x, y, 54, 74) {
				return white
			}
			return red
		}), red, white},
		{"white on nothing, as Invesco's", logoPNG(t, 100, 100, func(x, y int) color.RGBA {
			if box(x, y, 40, 60) {
				return white
			}
			return none
		}), logoDark, white},
		{"black on nothing, as Tesla's", logoPNG(t, 100, 100, func(x, y int) color.RGBA {
			if box(x, y, 45, 55) {
				return black
			}
			return none
		}), logoWhite, black},
	} {
		b, err := decodeLogo(c.png)
		if err != nil {
			t.Fatal(err)
		}
		img, _, _ := image.Decode(bytes.NewReader(c.png))
		disc := logoDisc(img)
		n := disc.Bounds().Dx()
		if w, h := b.Size(); w != n || h != n || n != iconPixels {
			t.Fatalf("%s: a disc %dx%d", c.name, w, h)
		}
		// Just inside the disc, at its top and on its diagonal where a
		// square's corner would be: the disc's color.
		r := float64(n) / 2
		for _, p := range []image.Point{{n / 2, 3}, {int(r - (r-4)*0.7071), int(r - (r-4)*0.7071)}} {
			if got := disc.RGBAAt(p.X, p.Y); !sameInk(got, c.disc) {
				t.Errorf("%s: %v at %v, want the disc's %v", c.name, got, p, c.disc)
			}
		}
		if got := disc.RGBAAt(0, 0); got.A != 0 {
			t.Errorf("%s: the corner past the disc is %v", c.name, got)
		}
		// The mark spans most of the disc, its room cut off.
		mid, span := disc.Bounds().Dy()/2, 0
		for x := range n {
			if sameInk(disc.RGBAAt(x, mid), c.mark) && !sameInk(c.mark, c.disc) {
				span++
			}
		}
		if span < n/2 {
			t.Errorf("%s: the mark %d of %d pixels across", c.name, span, n)
		}
	}
}

// A perpetual on a stock wears the stock's logo, SK hynix's Korean shares
// their US one's; one on gold the gold future's badge.
func TestPerpLogos(t *testing.T) {
	f := &fakeBinance{urls: map[string]string{}, icon: iconPNG(t, magenta)}
	a := iconApp(t.TempDir(), f)
	for _, s := range []market.Symbol{
		{Name: "MUUSDT.P", Base: "MU", Quote: "USDT", Desc: "股票永续"},
		{Name: "SKHYNIXUSDT.P", Base: "SKHYNIX", Quote: "USDT", Desc: "股票永续"},
		{Name: "XAUUSDT.P", Base: "XAU", Quote: "USDT", Desc: "商品永续"},
		{Name: "GATE:NAS100_USDT.P", Base: "NAS100", Quote: "USDT"},
	} {
		a.infos[s.Name] = s
	}
	if b, ok := a.badgeOf("GATE:NAS100_USDT.P"); !ok || b.text != "100" {
		t.Errorf("Gate's NAS100 perpetual: %+v, %v", b, ok)
	}
	a.set.Watch = []string{"MUUSDT.P", "SKHYNIXUSDT.P", "XAUUSDT.P"}
	tt := newTester(a, false)
	tt.Frame()
	tt.Frame()
	for _, code := range []string{"MU", "SKHY"} {
		if !slices.Contains(f.got, market.StockLogo(code)) {
			t.Errorf("%s's logo not asked for: %v", code, f.got)
		}
	}
	watch := image.Rect(1320-watchW, topChrome, 1320, 820)
	if n := count(tt.Image(), watch, magenta); n < 2*200 {
		t.Errorf("%d logo pixels in the watchlist, want two discs'", n)
	}
	if !tt.HasText("Au") {
		t.Error("gold's perpetual has no Au")
	}
}

// TestIconsKeptSmall checks a big logo is kept iconPixels across, its shape
// and color kept, and a small one as it came.
func TestIconsKeptSmall(t *testing.T) {
	for _, c := range []struct{ w, h, wantW, wantH int }{
		{1534, 1225, 64, 51}, // SanDisk's
		{250, 250, 64, 64},
		{100, 400, 16, 64},
		{32, 32, 32, 32},
	} {
		img := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = magenta.R, magenta.G, magenta.B, magenta.A
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		b, err := decodeIcon(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if w, h := b.Size(); w != c.wantW || h != c.wantH {
			t.Errorf("%dx%d kept as %dx%d, want %dx%d", c.w, c.h, w, h, c.wantW, c.wantH)
		}
	}
	if _, err := decodeIcon([]byte("not a picture")); err == nil {
		t.Error("no error for what is not a picture")
	}
}

func TestIconsEvictedFromMemoryReloadFromDisk(t *testing.T) {
	feed := &fakeBinance{urls: map[string]string{}, icon: iconPNG(t, magenta)}
	for i := range iconLimit + 1 {
		key := fmt.Sprint(i)
		feed.urls[key] = "https://example.invalid/" + key + ".png"
	}
	a := iconApp(t.TempDir(), feed)
	for i := range iconLimit {
		if iconOf(a, fmt.Sprint(i)) == nil {
			t.Fatal(i)
		}
	}
	hot := iconOf(a, "0")
	iconOf(a, fmt.Sprint(iconLimit))
	if len(a.icons.bitmaps) != iconLimit || a.icons.bitmaps["1"] != nil || a.icons.bitmaps["0"] != hot {
		t.Fatal("evicted the wrong icon")
	}
	if iconOf(a, "1") == nil || feed.fetches != iconLimit+1 {
		t.Fatal("evicted icon not recovered from disk")
	}
}

// Gate's tokenized stocks wear the US stock's logo, its leveraged tokens
// the coin or stock they track with a tag, and its stock perpetuals the
// stock's logo even before their symbol info is in, as in the search;
// another exchange's code is not taken for Gate's, and the codes kept are
// read on the next run.
func TestGateAliasIcons(t *testing.T) {
	dir := t.TempDir()
	f := &fakeBinance{urls: map[string]string{"ETH": "https://x/eth.png", "ONDO": "https://x/ondo.png", "NVDA": "https://x/tokenized-nvda.png"}, icon: iconPNG(t, magenta)}
	a := iconApp(dir, f)
	a.icons.gate = func(context.Context) (market.GateInfo, error) {
		return market.GateInfo{
			Coins: map[string]market.GateCoin{
				"AAPLG":   {Underlying: "AAPL"},
				"MUG":     {Underlying: "MU"},
				"SKHYNIX": {Underlying: "SKHYNIX"},
				"SOXL5L":  {Underlying: "SOXL", Leveraged: "5L"},
				"ONDO3S":  {Underlying: "ONDO", Leveraged: "3S"},
				"ETH5S":   {Underlying: "ETH", Leveraged: "5S"},
			},
			Perps: map[string]string{"NVDA": "stocks", "MU": "stocks", "SKHYNIX": "stocks"},
		}, nil
	}
	for _, s := range []market.Symbol{
		{Name: "GATE:AAPLG_USDT", Base: "AAPLG", Quote: "USDT"},
		{Name: "GATE:MUG_USDT", Base: "MUG", Quote: "USDT"},
		{Name: "GATE:SKHYNIX_USDT", Base: "SKHYNIX", Quote: "USDT"},
		{Name: "GATE:SOXL5L_USDT", Base: "SOXL5L", Quote: "USDT"},
		{Name: "GATE:ONDO3S_USDT", Base: "ONDO3S", Quote: "USDT"},
		{Name: "GATE:ETH5S_USDT", Base: "ETH5S", Quote: "USDT"},
		{Name: "GATE:NVDA_USDT.P", Base: "NVDA", Quote: "USDT", Desc: "股票永续"},
		{Name: "GATE:MU_USDT.P", Base: "MU", Quote: "USDT"}, // a search row: no symbol info yet
	} {
		a.infos[s.Name] = s
	}
	a.set.Watch = []string{"GATE:AAPLG_USDT", "GATE:MUG_USDT", "GATE:SKHYNIX_USDT", "GATE:SOXL5L_USDT", "GATE:ONDO3S_USDT", "GATE:ETH5S_USDT", "GATE:NVDA_USDT.P", "GATE:MU_USDT.P", "MUGUSDT"}
	tt := newTester(a, false)
	tt.Frame()
	tt.Frame()
	for _, u := range []string{market.StockLogo("AAPL"), market.StockLogo("MU"), market.StockLogo("SKHY"), market.StockLogo("SOXL"), market.StockLogo("NVDA"), "https://x/ondo.png", "https://x/eth.png"} {
		if !slices.Contains(f.got, u) {
			t.Errorf("%s not fetched: %v", u, f.got)
		}
	}
	// A Gate stock perpetual wears the stock's logo, not a tokenized
	// stock's icon the same ticker finds in the coin list.
	if slices.Contains(f.got, "https://x/tokenized-nvda.png") {
		t.Errorf("Gate's NVDA perpetual wore the tokenized stock's icon: %v", f.got)
	}
	if n := slices.Index(f.got, market.StockLogo("MU")); n >= 0 && slices.Contains(f.got[n+1:], market.StockLogo("MU")) {
		t.Errorf("MUGUSDT, not Gate's, wore Gate's MUG logo: %v", f.got)
	}
	if !tt.HasText("5L") || !tt.HasText("3S") || !tt.HasText("5S") {
		t.Error("a leveraged token has no tag")
	}
	if !tt.HasText("股票永续") {
		t.Error("Gate's stock perpetual has no kind")
	}
	if _, err := os.Stat(gateFile(dir)); err != nil {
		t.Fatal(err)
	}
	a.infos["GATE:SKHYNIX_USDT.P"] = market.Symbol{Name: "GATE:SKHYNIX_USDT.P", Base: "SKHYNIX", Quote: "USDT"}
	if s := a.iconSpec("GATE:SKHYNIX_USDT.P"); s.kind != iconLogo || s.key != "US:SKHY" {
		t.Errorf("Gate's SKHYNIX perpetual: %+v", s)
	}
	if s := a.iconSpec("GATE:NVDA_USDT.P"); s.kind != iconLogo || s.key != "US:NVDA" {
		t.Errorf("Gate's NVDA perpetual: %+v", s)
	}
	if s := a.iconSpec("GATE:MU_USDT.P"); s.kind != iconLogo || s.key != "US:MU" {
		t.Errorf("Gate's MU perpetual before its info is in: %+v", s)
	}

	// Another run, Gate out of reach: the codes kept are read.
	b := iconApp(dir, &fakeBinance{urls: f.urls, icon: f.icon})
	b.icons.gate = func(context.Context) (market.GateInfo, error) { return market.GateInfo{}, errors.New("offline") }
	b.set.Watch = []string{"GATE:AAPLG_USDT"}
	tb := newTester(b, false)
	tb.Frame()
	tb.Frame()
	if b.icons.gateInfo == nil || b.icons.gateInfo.Coins["AAPLG"].Underlying != "AAPL" || b.icons.gateInfo.Perps["NVDA"] != "stocks" {
		t.Fatalf("kept codes not read: %v", b.icons.gateInfo)
	}
}
