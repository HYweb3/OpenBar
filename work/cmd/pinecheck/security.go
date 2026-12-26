package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"candle/market"
	"candle/pine"
)

func readSecurityBars(path string) (func(string, string) ([]market.Bar, error), error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var feeds map[string][]market.Bar
	if err := json.Unmarshal(data, &feeds); err != nil {
		return nil, fmt.Errorf("security bars: %w", err)
	}
	for key, bars := range feeds {
		at := strings.LastIndexByte(key, ' ')
		if at <= 0 {
			return nil, fmt.Errorf("security bars key %q must be a symbol and Pine interval", key)
		}
		if _, ok := pine.IntervalKey(key[at+1:]); !ok {
			return nil, fmt.Errorf("security bars key %q has an invalid interval", key)
		}
		for i := 1; i < len(bars); i++ {
			if bars[i].T <= bars[i-1].T {
				return nil, fmt.Errorf("security bars for %q must have increasing open times", key)
			}
		}
	}
	return func(sym, tf string) ([]market.Bar, error) {
		key := sym + " " + tf
		bars, ok := feeds[key]
		if !ok {
			return nil, fmt.Errorf("no offline security bars for %s", key)
		}
		return bars, nil
	}, nil
}
