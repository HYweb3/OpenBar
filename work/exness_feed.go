package main

import (
	"context"
	"time"

	"candle/exness"
	"candle/market"
	"candle/trading"
)

// Exness's market data reads the Exness trading account kept with the other
// exchange accounts (the 交易所 API dialog): its credentials never go into
// settings.json, so no export or share link carries them, and the sync folder
// only sealed (sync_secrets.go).

// exnessProfile is the Exness account the charts read: the default
// exchange account when it is Exness's, else the first Exness one.
func (a *application) exnessProfile() (trading.Config, bool) {
	profiles := a.realAccountProfiles()
	if cfg, ok := trading.DefaultConfig(profiles); ok && cfg.Exchange == trading.Exness {
		return cfg, true
	}
	for _, p := range profiles {
		if p.Exchange == trading.Exness {
			return p, true
		}
	}
	return trading.Config{}, false
}

// exnessFeed is the feed of the EXNESS: markets; with no account its every
// call says how to set one up.
func (a *application) exnessFeed() market.Exness {
	cfg, ok := a.exnessProfile()
	if !ok {
		return market.Exness{}
	}
	return market.Exness{API: &exness.Client{HTTP: a.bin.HTTP, Creds: trading.ExnessCredentials(cfg)}}
}

// resetExness drops the instruments read with the account before, for an
// account added, changed or deleted, and reads the new one's.
func (a *application) resetExness() {
	a.exnessGen++
	a.exnessList, a.exnessByID, a.exnessLoading, a.exnessTries = nil, nil, false, 0
	a.searchGen++
	a.loadExness()
}

// exnessLoadRetries bounds the automatic retries after a failed instrument
// read. A signature can be stale for a moment (a slow route, a clock a few
// seconds behind) and the client already re-signs once; one more attempt a
// few seconds later keeps a transient failure from hiding the venue forever.
const exnessLoadRetries = 2

// exnessLoadWait backs off between failed reads; a variable so tests can
// exercise the retry without waiting in real time.
var exnessLoadWait = 3 * time.Second

// loadExness reads the instruments the Exness account may trade, for the
// search, once there is an account.
func (a *application) loadExness() {
	if a.exnessList != nil || a.exnessLoading {
		return
	}
	feed := a.exnessFeed()
	if feed.API == nil {
		return
	}
	a.exnessLoading = true
	gen := a.exnessGen
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		list, err := market.ExnessList(ctx, feed)
		cancel()
		a.post(func() {
			if gen != a.exnessGen {
				return
			}
			a.exnessLoading = false
			if err != nil {
				if a.exnessTries < exnessLoadRetries {
					a.exnessTries++
					wait := time.Duration(a.exnessTries) * exnessLoadWait
					a.spawn(func() {
						timer := time.NewTimer(wait)
						defer timer.Stop()
						<-timer.C
						a.post(func() {
							if gen == a.exnessGen {
								a.loadExness()
							}
						})
					})
				}
				return
			}
			a.exnessTries = 0
			byID := make(map[string]int, len(list))
			for i, in := range list {
				byID[in.ID] = i
			}
			a.exnessList, a.exnessByID = list, byID
			a.searchGen++
			a.publishUI()
		})
	})
}
