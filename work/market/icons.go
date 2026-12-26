package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Binance's website lists every coin with its icon; the market-data mirror
// has neither. Like binance.com itself, it needs a proxy from mainland China:
// without one there are no icons, and the rest works as before.
const binanceAssets = "https://www.binance.com/bapi/asset/v2/public/asset/asset/get-all-asset"

// CoinMarketCap's website maps every coin it follows to its id, and a coin's
// icon is at a fixed address for the id. Binance lists a little over a
// thousand coins; CoinMarketCap some seven thousand, among them most of the
// ones Gate trades and Binance does not.
const cmcMap = "https://api.coinmarketcap.com/data-api/v3/map/all?listing_status=active"

// maxIcon bounds an icon's download: they are a few KB.
const maxIcon = 1 << 20

// cmcIconURL is the icon of the coin with id on CoinMarketCap: 64 pixels
// across, a PNG.
func cmcIconURL(id int) string {
	return "https://s2.coinmarketcap.com/static/img/coins/64x64/" + strconv.Itoa(id) + ".png"
}

// Icons maps each coin Binance lists, as "BTC", to its icon's address. The
// list is about 100 KB compressed.
func (b Binance) Icons(ctx context.Context) (map[string]string, error) {
	body, err := get(ctx, b.HTTP, binanceAssets)
	if err != nil {
		return nil, fmt.Errorf("binance icons: %w", err)
	}
	return parseIcons(body)
}

func parseIcons(body []byte) (map[string]string, error) {
	var r struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    []struct {
			Code string `json:"assetCode"`
			Logo string `json:"logoUrl"`
			Full string `json:"fullLogoUrl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("binance icons: %w", err)
	}
	if !r.Success || len(r.Data) == 0 {
		return nil, fmt.Errorf("binance icons: %d coins, %q", len(r.Data), r.Message)
	}
	out := make(map[string]string, len(r.Data))
	for _, d := range r.Data {
		u := d.Logo
		if u == "" {
			u = d.Full
		}
		if d.Code != "" && iconURL(u) {
			out[d.Code] = u
		}
	}
	return out, nil
}

// iconURL is whether u is an address to fetch an icon from: https, with a host.
func iconURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && p.Scheme == "https" && p.Host != ""
}

// cmcIcons maps every coin CoinMarketCap follows to its icon's address.
func cmcIcons(ctx context.Context, client *http.Client) (map[string]string, error) {
	body, err := get(ctx, client, cmcMap)
	if err != nil {
		return nil, fmt.Errorf("coinmarketcap icons: %w", err)
	}
	return parseCMC(body)
}

// parseCMC keeps the best ranked coin of each code CoinMarketCap lists: a
// code can stand for more than one coin, and the one with the best rank is
// the one a market's code most likely is. Coins without a rank are kept too,
// after the ranked ones of the same code. Tokenized stocks and ETFs and
// derivatives on them are left out: their icons are the issuers' marks and
// their codes real tickers', which OpenBar draws as stocks (StockLogo).
func parseCMC(body []byte) (map[string]string, error) {
	var r struct {
		Data struct {
			Coins []struct {
				ID     int    `json:"id"`
				Name   string `json:"name"`
				Symbol string `json:"symbol"`
				Slug   string `json:"slug"`
				Rank   int    `json:"rank"`
			} `json:"cryptoCurrencyMap"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("coinmarketcap icons: %w", err)
	}
	const unranked = 1 << 30
	best := map[string]int{} // code -> the rank of the icon kept
	out := map[string]string{}
	for _, c := range r.Data.Coins {
		code := strings.ToUpper(strings.TrimSpace(c.Symbol))
		if c.ID <= 0 || !coinCode(code) || cmcWrapper(c.Name, c.Slug) {
			continue
		}
		rank := c.Rank
		if rank <= 0 {
			rank = unranked
		}
		if old, ok := best[code]; ok && old <= rank {
			continue
		}
		best[code] = rank
		out[code] = cmcIconURL(c.ID)
	}
	if len(out) == 0 {
		return nil, errors.New("coinmarketcap icons: no coins")
	}
	return out, nil
}

// cmcWrapper is whether CoinMarketCap's entry is a tokenized stock or ETF,
// or a derivative on one: its icon is the issuer's mark and its code a real
// ticker's, as "NVDA" for NVIDIA's share or "MU" for Micron's.
func cmcWrapper(name, slug string) bool {
	n, s := strings.ToLower(name), strings.ToLower(slug)
	for _, w := range []string{"tokenized", "tokenised", "derivative"} {
		if strings.Contains(n, w) || strings.Contains(s, w) {
			return true
		}
	}
	return strings.HasSuffix(n, "(backpack)") || strings.Contains(n, "pre-ipo stock")
}

// coinCode is whether s can be a coin's code: a short run of letters and
// digits, as "BTC", "1000SATS" or "A8".
func coinCode(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	for i := range len(s) {
		if !(s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9') {
			return false
		}
	}
	return true
}

// CoinIcons maps each coin it finds to an icon's address: Binance's list
// first, CoinMarketCap's for the coins Binance does not list. With one of
// them out of reach the icons kept, of an older answer, stand in for it:
// they give way to Binance's and not to CoinMarketCap's. Only both failing is
// an error.
func CoinIcons(ctx context.Context, client *http.Client, kept map[string]string) (map[string]string, error) {
	bin, binErr := Binance{HTTP: client}.Icons(ctx)
	cmc, cmcErr := cmcIcons(ctx, client)
	if binErr != nil && cmcErr != nil {
		return nil, fmt.Errorf("%w; %w", binErr, cmcErr)
	}
	out := make(map[string]string, len(bin)+len(cmc))
	maps.Copy(out, cmc)
	if binErr != nil || cmcErr != nil {
		maps.Copy(out, kept)
	}
	maps.Copy(out, bin)
	return out, nil
}

// Icon downloads an icon from an address Icons gave: PNG, JPEG or WebP.
// ErrNoIcon is Icon's answer for an address with no picture.
var ErrNoIcon = errors.New("no such icon")

// StockLogo is where a US stock's or ETF's logo is: Financial Modeling
// Prep's, free and without a key, reached from mainland China without a
// proxy. Its logos are PNGs of 100 or 250 pixels, drawn on nothing.
func StockLogo(code string) string {
	return "https://financialmodelingprep.com/image-stock/" + url.PathEscape(code) + ".png"
}

func (b Binance) Icon(ctx context.Context, u string) ([]byte, error) {
	if !iconURL(u) {
		return nil, fmt.Errorf("icon %q: not an https address", u)
	}
	c := b.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("icon: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("icon %s: %w", u, ErrNoIcon)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("icon %s: %s", u, res.Status)
	}
	if ct := res.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "image/") && !strings.HasPrefix(ct, "application/octet-stream") {
		return nil, fmt.Errorf("icon %s: %s", u, ct)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxIcon+1))
	if err != nil {
		return nil, fmt.Errorf("icon: %w", err)
	}
	if len(data) > maxIcon {
		return nil, fmt.Errorf("icon %s: over %d bytes", u, maxIcon)
	}
	return data, nil
}
