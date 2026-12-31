package market

import "time"

// FeedMeta is where a market's prices come from and how late they are, for
// the badge beside the chart's status: "Yahoo Finance", 15 minutes (#136).
type FeedMeta struct {
	Source string        // the data source's name, "东方财富" read in the language shown
	Delay  time.Duration // 0: as they trade
	Days   bool          // of days alone, the newest hours old or a day
}

// TwelveMeta is a market's from Twelve Data with the user's key: as it
// trades.
var TwelveMeta = FeedMeta{Source: "Twelve Data"}

// FeedMetaOf is where id's prices come from by default, the free sources:
// Yahoo, late by the market's Delay (the CME's 10 minutes; Cboe's, the
// LSE's, B3's and Europe's 15; Seoul's and Tokyo's 20; the Nikkei 225's and
// the dollar index's 30), the PSX's Data Portal 5, the Moscow Exchange's
// shares from ISS 15, the Saudi Exchange's from CNBC 15, and the others as
// they trade.
func FeedMetaOf(id string) FeedMeta {
	switch {
	case IsTaiwan(id):
		return FeedMeta{Source: "TWSE MIS, Yahoo Finance"}
	case IsYahoo(id):
		in, _ := InstrumentOf(id)
		return FeedMeta{Source: "Yahoo Finance", Delay: in.Delay}
	case IsEastmoney(id):
		return FeedMeta{Source: "东方财富"}
	case IsCnFuture(id):
		return FeedMeta{Source: "信易科技（天勤）"}
	case IsOanda(id):
		return FeedMeta{Source: "OANDA"}
	case IsBiquote(id):
		return FeedMeta{Source: "Biquote"}
	case IsExness(id):
		return FeedMeta{Source: "Exness"}
	case IsMT5(id):
		return FeedMeta{Source: "MT5"}
	case IsHistory(id):
		return FeedMeta{Source: "HIST"}
	case IsPSX(id):
		in, _ := InstrumentOf(id)
		return FeedMeta{Source: "PSX Data Portal", Delay: in.Delay}
	case IsMOEX(id):
		in, _ := InstrumentOf(id)
		return FeedMeta{Source: "MOEX ISS", Delay: in.Delay}
	case IsTadawul(id):
		in, _ := InstrumentOf(id)
		return FeedMeta{Source: "CNBC", Delay: in.Delay}
	case IsCryptoCap(id):
		return FeedMeta{Source: "CoinMarketCap", Delay: capDelay}
	case IsDSE(id):
		return FeedMeta{Source: "DSE Intelligence (dsebd.org)", Days: true}
	}
	ex, _ := ExchangeOf(id)
	return FeedMeta{Source: ex.Name}
}
