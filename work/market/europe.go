package market

import (
	"slices"
	"strings"
	"time"
)

// Europe's exchanges, from Yahoo, each 15 minutes late (#135). OpenBar names
// a share or a UCITS ETF by its exchange's prefix and its code, Yahoo by the
// code and its exchange's suffix: XETR:SAP is SAP.DE, LSE:CSPX is CSPX.L.
// Euronext's markets each keep a prefix of their own, Paris's TradingView's
// EURONEXT and the others their MIC, so that a code listed on two of them
// (IWDA in Amsterdam, IWDA in London) names one market only.
type euExchange struct {
	prefix, suffix string // "XETR", ".DE"
	venue          string // for the legend and the exchange filter
	section        string // the watchlist's: "eu", London's "uk"
	loc            *time.Location
	opens, closes  time.Duration // its continuous trading, on its clock
	currency       string        // what most of its markets are priced in
	mic            string        // its ISO 10383 code, as Twelve Data names it: "XETR"
}

var euExchanges = []euExchange{
	{"EURONEXT", ".PA", "泛欧交易所巴黎", "eu", zone("Europe/Paris", 1), hm(9, 0), hm(17, 30), "EUR", "XPAR"},
	{"XAMS", ".AS", "泛欧交易所阿姆斯特丹", "eu", zone("Europe/Amsterdam", 1), hm(9, 0), hm(17, 30), "EUR", "XAMS"},
	{"XBRU", ".BR", "泛欧交易所布鲁塞尔", "eu", zone("Europe/Brussels", 1), hm(9, 0), hm(17, 30), "EUR", "XBRU"},
	{"XLIS", ".LS", "泛欧交易所里斯本", "eu", zone("Europe/Lisbon", 0), hm(8, 0), hm(16, 30), "EUR", "XLIS"},
	{"XETR", ".DE", "Xetra", "eu", zone("Europe/Berlin", 1), hm(9, 0), hm(17, 30), "EUR", "XETR"},
	{"LSE", ".L", "伦敦证券交易所", "uk", london, hm(8, 0), hm(16, 30), "GBX", "XLON"}, // most in pence
	{"SIX", ".SW", "瑞士证券交易所", "eu", zone("Europe/Zurich", 1), hm(9, 0), hm(17, 30), "CHF", "XSWX"},
	{"MIL", ".MI", "意大利证券交易所", "eu", zone("Europe/Rome", 1), hm(9, 0), hm(17, 30), "EUR", "XMIL"},
	{"BME", ".MC", "马德里证券交易所", "eu", zone("Europe/Madrid", 1), hm(9, 0), hm(17, 30), "EUR", "XMAD"},
}

// euDelay is how late Yahoo shows Europe's exchanges.
const euDelay = 15 * time.Minute

func euByPrefix(prefix string) (euExchange, bool) {
	i := slices.IndexFunc(euExchanges, func(e euExchange) bool { return e.prefix == prefix })
	if i < 0 {
		return euExchange{}, false
	}
	return euExchanges[i], true
}

// euCode is whether code can be a European share's on Yahoo: capitals and
// digits, a class after a dash (BT-A), as long as twelve.
func euCode(code string) bool {
	return code != "" && len(code) <= 12 && isAlnumUpper(code[0]) && code[len(code)-1] != '-' &&
		!strings.ContainsFunc(code, func(r rune) bool { return r > 0x7f || !isAlnumUpper(byte(r)) && r != '-' })
}

func (e euExchange) stock(code string) Instrument {
	return Instrument{ID: e.prefix + ":" + code, Code: code, Ticker: code + e.suffix, Tick: 0.01, Loc: e.loc, Opens: e.opens, Closes: e.closes,
		Delay: euDelay, Venue: e.venue, Currency: e.currency}
}

// euOf is the European market OpenBar names id: EURONEXT:MC, XETR:SAP.
func euOf(id string) (Instrument, bool) {
	prefix, code, _ := strings.Cut(id, ":")
	e, ok := euByPrefix(prefix)
	if !ok || !euCode(code) {
		return Instrument{}, false
	}
	if i := slices.IndexFunc(Europe, func(in Instrument) bool { return in.ID == id }); i >= 0 {
		return Europe[i], true
	}
	return e.stock(code), true
}

// euOfTicker is the European market Yahoo names ticker: MC.PA, ASML.AS.
func euOfTicker(ticker string) (Instrument, bool) {
	for _, e := range euExchanges {
		if code, ok := strings.CutSuffix(ticker, e.suffix); ok && euCode(code) {
			return euOf(e.prefix + ":" + code)
		}
	}
	return Instrument{}, false
}

// IsEurope is whether id is a market of Europe's exchanges.
func IsEurope(id string) bool {
	prefix, _, _ := strings.Cut(id, ":")
	_, ok := euByPrefix(prefix)
	return ok
}

// EuropeSection is the watchlist's section id goes in: "uk" for London's,
// "eu" for the others; "" for a market of no European exchange.
func EuropeSection(id string) string {
	prefix, _, _ := strings.Cut(id, ":")
	e, _ := euByPrefix(prefix)
	return e.section
}

// A EuropeVenue is one of Europe's exchanges as the search's filter shows it.
type EuropeVenue struct{ Prefix, Name, Section string }

// EuropeVenues are the exchanges, in the order the table has them.
func EuropeVenues() []EuropeVenue {
	out := make([]EuropeVenue, len(euExchanges))
	for i, e := range euExchanges {
		out[i] = EuropeVenue{e.prefix, e.venue, e.section}
	}
	return out
}

// EuShare is the European market a search for q names, written as Yahoo
// writes it (sap.de, MC.PA) or as OpenBar does (XETR:SAP).
func EuShare(q string) (Instrument, bool) {
	q = strings.ToUpper(strings.TrimSpace(q))
	if strings.Contains(q, ":") {
		return euOf(q)
	}
	return euOfTicker(q)
}

// Europe are the European shares and UCITS ETFs the search finds without
// asking anyone: the blue chips and the funds looked up most.
var Europe = []Instrument{
	euNamed("EURONEXT", "MC", "路威酩轩", "LVMH Moet Hennessy Louis Vuitton", "lu wei ming xuan", ""),
	euNamed("EURONEXT", "AIR", "空中客车", "Airbus", "kong zhong ke che", ""),
	euNamed("EURONEXT", "OR", "欧莱雅", "L'Oreal", "ou lai ya", ""),
	euNamed("EURONEXT", "TTE", "道达尔能源", "TotalEnergies", "dao da er neng yuan", ""),
	euNamed("EURONEXT", "RMS", "爱马仕", "Hermes International", "ai ma shi", ""),
	euNamed("XAMS", "ASML", "阿斯麦", "ASML Holding", "a si mai", ""),
	euNamed("XAMS", "ADYEN", "Adyen", "Adyen", "", ""),
	euNamed("XAMS", "IWDA", "iShares 核心 MSCI 世界 UCITS ETF", "iShares Core MSCI World UCITS ETF", "", ""),
	euNamed("XBRU", "ABI", "百威英博", "Anheuser-Busch InBev", "bai wei ying bo", ""),
	euNamed("XLIS", "EDP", "葡萄牙电力", "EDP Energias de Portugal", "pu tao ya dian li", ""),
	euNamed("XETR", "SAP", "思爱普", "SAP SE", "si ai pu", ""),
	euNamed("XETR", "SIE", "西门子", "Siemens", "xi men zi", ""),
	euNamed("XETR", "ALV", "安联", "Allianz", "an lian", ""),
	euNamed("XETR", "DTE", "德国电信", "Deutsche Telekom", "de guo dian xin", ""),
	euNamed("XETR", "VWCE", "Vanguard 富时全球 UCITS ETF（累积）", "Vanguard FTSE All-World UCITS ETF Acc", "", ""),
	euNamed("XETR", "EUNL", "iShares 核心 MSCI 世界 UCITS ETF", "iShares Core MSCI World UCITS ETF", "", ""),
	euNamed("XETR", "SXR8", "iShares 核心标普500 UCITS ETF", "iShares Core S&P 500 UCITS ETF", "", ""),
	euNamed("LSE", "AZN", "阿斯利康", "AstraZeneca", "a si li kang", ""),
	euNamed("LSE", "SHEL", "壳牌", "Shell", "ke pai", ""),
	euNamed("LSE", "HSBA", "汇丰控股", "HSBC Holdings", "hui feng kong gu", ""),
	euNamed("LSE", "VWRL", "Vanguard 富时全球 UCITS ETF", "Vanguard FTSE All-World UCITS ETF", "", "GBP"),
	euNamed("LSE", "CSPX", "iShares 核心标普500 UCITS ETF", "iShares Core S&P 500 UCITS ETF", "", "USD"),
	euNamed("LSE", "VUAA", "Vanguard 标普500 UCITS ETF（累积）", "Vanguard S&P 500 UCITS ETF Acc", "", "USD"),
	euNamed("SIX", "NESN", "雀巢", "Nestle", "que chao", ""),
	euNamed("SIX", "NOVN", "诺华", "Novartis", "nuo hua", ""),
	euNamed("SIX", "ROG", "罗氏", "Roche Holding", "luo shi", ""),
	euNamed("SIX", "UBSG", "瑞银集团", "UBS Group", "rui yin", ""),
	euNamed("MIL", "ENI", "埃尼集团", "Eni", "ai ni", ""),
	euNamed("MIL", "ISP", "联合圣保罗银行", "Intesa Sanpaolo", "lian he sheng bao luo", ""),
	euNamed("MIL", "UCG", "裕信银行", "UniCredit", "yu xin yin hang", ""),
	euNamed("MIL", "RACE", "法拉利", "Ferrari", "fa la li", ""),
	euNamed("MIL", "VWCE", "Vanguard 富时全球 UCITS ETF（累积）", "Vanguard FTSE All-World UCITS ETF Acc", "", ""),
	euNamed("BME", "SAN", "桑坦德银行", "Banco Santander", "sang tan de yin hang", ""),
	euNamed("BME", "ITX", "印第纺织", "Inditex", "yin di fang zhi", ""),
	euNamed("BME", "BBVA", "西班牙对外银行", "BBVA Banco Bilbao Vizcaya Argentaria", "xi ban ya dui wai yin hang", ""),
	euNamed("BME", "IBE", "伊维尔德罗拉", "Iberdrola", "yi wei er de luo la", ""),
}

// euNamed is a market of the catalog, found by its Chinese name, its
// pinyin and its English name; currency, where it is not its exchange's.
func euNamed(prefix, code, name, english, pinyin, currency string) Instrument {
	e, _ := euByPrefix(prefix)
	in := e.stock(code)
	in.Name, in.Alias, in.Pinyin = name, english, pinyin
	if currency != "" {
		in.Currency = currency
	}
	return in
}
