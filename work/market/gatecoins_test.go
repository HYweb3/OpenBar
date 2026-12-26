package market

import (
	"context"
	"net/http"
	"testing"
)

// Cut down from Gate's currencies: a leveraged token named in English, an
// index's whose digits run into its name, one named in Chinese, tokenized
// stocks whose codes differ from their tickers or are them, a plain coin and
// an ordinary coin whose tokenized info names itself.
func TestParseGateCoins(t *testing.T) {
	body := `[
		{"currency":"SOXL5L","name":"SOXL5xLong","tokenized_security_info":{"underlying":"SOXL5L"},"category":[]},
		{"currency":"JPN2253S","name":"JPN2253xShort","tokenized_security_info":{"underlying":"JPN2253S"}},
		{"currency":"PENGU3S","name":"三倍空PENGU","tokenized_security_info":{"underlying":"PENGU3S"}},
		{"currency":"AAPLG","name":"Apple","tokenized_security_info":{"underlying":"AAPL"},"category":["gstocks","stocks"]},
		{"currency":"MUG","name":"Micron Technology,","tokenized_security_info":{"underlying":"MU"},"category":["gstocks","stocks"]},
		{"currency":"V","name":"Visa","tokenized_security_info":{"underlying":"V"},"category":["stocks"]},
		{"currency":"BTC","name":"Bitcoin","tokenized_security_info":{"underlying":"BTC"},"category":[]},
		{"currency":"ETH","name":"Ethereum"},
		{"currency":"","name":"Empty"}
	]`
	got, err := parseGateCoins([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]GateCoin{
		"SOXL5L":   {Underlying: "SOXL", Leveraged: "5L"},
		"JPN2253S": {Underlying: "JPN225", Leveraged: "3S"},
		"PENGU3S":  {Underlying: "PENGU", Leveraged: "3S"},
		"AAPLG":    {Underlying: "AAPL"},
		"MUG":      {Underlying: "MU"},
		"V":        {Underlying: "V"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for code, w := range want {
		if got[code] != w {
			t.Errorf("%s = %+v, want %+v", code, got[code], w)
		}
	}
	for _, bad := range []string{`[]`, `[{"currency":"BTC","name":"Bitcoin"}]`, `<html>`} {
		if _, err := parseGateCoins([]byte(bad)); err == nil {
			t.Fatalf("%s parsed", bad)
		}
	}
}

// Cut down from Gate's contracts: a stock, an index, a metal, an oil, a
// currency, a coin, and one being delisted.
func TestParseGatePerps(t *testing.T) {
	body := `[
		{"name":"NVDA_USDT","contract_type":"stocks"},
		{"name":"NAS100_USDT","contract_type":"indices"},
		{"name":"XAU_USDT","contract_type":"metals"},
		{"name":"CL_USDT","contract_type":"commodities"},
		{"name":"EURUSD_USDT","contract_type":"forex"},
		{"name":"BTC_USDT","contract_type":""},
		{"name":"OLD_USDT","contract_type":"stocks","in_delisting":true}
	]`
	got, err := parseGatePerps([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"NVDA": "stocks", "NAS100": "indices", "XAU": "metals", "CL": "commodities", "EURUSD": "forex"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for base, kind := range want {
		if got[base] != kind {
			t.Errorf("%s = %q, want %q", base, got[base], kind)
		}
	}
	for _, bad := range []string{`[]`, `[{"name":"BTC_USDT"}]`, `<html>`} {
		if _, err := parseGatePerps([]byte(bad)); err == nil {
			t.Fatalf("%s parsed", bad)
		}
	}
}

func TestGateInfo(t *testing.T) {
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v4/spot/currencies":
			return reply(200, `[{"currency":"AAPLG","name":"Apple","tokenized_security_info":{"underlying":"AAPL"},"category":["stocks"]}]`), nil
		case "/api/v4/futures/usdt/contracts":
			return reply(200, `[{"name":"NVDA_USDT","contract_type":"stocks"}]`), nil
		}
		return reply(404, "no"), nil
	})}
	info, err := Gate{HTTP: client}.Info(context.Background())
	if err != nil || info.Coins["AAPLG"].Underlying != "AAPL" || info.Perps["NVDA"] != "stocks" {
		t.Fatalf("info: %+v, %v", info, err)
	}
	if _, err := (Gate{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return reply(500, "no"), nil
	})}}).Info(context.Background()); err == nil {
		t.Fatal("a failing list gave info")
	}
}
