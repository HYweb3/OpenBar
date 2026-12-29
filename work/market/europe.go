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
	{"XDUB", ".IR", "泛欧交易所都柏林", "eu", dublin, hm(8, 0), hm(16, 30), "EUR", "XDUB"},
	{"XOSL", ".OL", "泛欧交易所奥斯陆", "eu", oslo, hm(9, 0), hm(16, 20), "NOK", "XOSL"},
	{"XETR", ".DE", "Xetra", "eu", zone("Europe/Berlin", 1), hm(9, 0), hm(17, 30), "EUR", "XETR"},
	{"LSE", ".L", "伦敦证券交易所", "uk", london, hm(8, 0), hm(16, 30), "GBX", "XLON"}, // most in pence
	{"SIX", ".SW", "瑞士证券交易所", "eu", zone("Europe/Zurich", 1), hm(9, 0), hm(17, 30), "CHF", "XSWX"},
	{"MIL", ".MI", "意大利证券交易所", "eu", zone("Europe/Rome", 1), hm(9, 0), hm(17, 30), "EUR", "XMIL"},
	{"BME", ".MC", "马德里证券交易所", "eu", zone("Europe/Madrid", 1), hm(9, 0), hm(17, 30), "EUR", "XMAD"},
	{"BVB", ".RO", "布加勒斯特证券交易所", "eu", zone("Europe/Bucharest", 2), hm(10, 0), hm(18, 0), "RON", "XBSE"},
	{"GPW", ".WA", "华沙证券交易所", "eu", warsaw, hm(9, 0), hm(17, 5), "PLN", "XWAR"},      // to the end of trading at the close
	{"ATHEX", ".AT", "雅典证券交易所", "eu", athens, hm(10, 30), hm(17, 20), "EUR", "ASEX"}, // to the end of trading at the close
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
	if i := slices.IndexFunc(Indices, func(in Instrument) bool { return in.ID == id }); i >= 0 {
		return Indices[i], true
	}
	if i := slices.IndexFunc(Europe, func(in Instrument) bool { return in.ID == id }); i >= 0 {
		return Europe[i], true
	}
	return e.stock(code), true
}

// euOfTicker is the European market Yahoo names ticker: MC.PA, ASML.AS, and
// an index's with its caret (^BET.RO), with or without the caret.
func euOfTicker(ticker string) (Instrument, bool) {
	for _, try := range []string{ticker, "^" + ticker} {
		if i := slices.IndexFunc(Indices, func(in Instrument) bool { return strings.EqualFold(in.Ticker, try) }); i >= 0 && IsEurope(Indices[i].ID) {
			return Indices[i], true
		}
	}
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
var Europe = slices.Concat([]Instrument{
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
	euNamed("XETR", "EXUS", "Xtrackers MSCI 世界（除美国）UCITS ETF", "Xtrackers MSCI World ex USA UCITS ETF", "", ""),
	euNamed("LSE", "AZN", "阿斯利康", "AstraZeneca", "a si li kang", ""),
	euNamed("LSE", "SHEL", "壳牌", "Shell", "ke pai", ""),
	euNamed("LSE", "HSBA", "汇丰控股", "HSBC Holdings", "hui feng kong gu", ""),
	euNamed("LSE", "VWRL", "Vanguard 富时全球 UCITS ETF", "Vanguard FTSE All-World UCITS ETF", "", "GBP"),
	euNamed("LSE", "CSPX", "iShares 核心标普500 UCITS ETF", "iShares Core S&P 500 UCITS ETF", "", "USD"),
	euNamed("LSE", "VUAA", "Vanguard 标普500 UCITS ETF（累积）", "Vanguard S&P 500 UCITS ETF Acc", "", "USD"),
	euNamed("LSE", "EXUS", "Xtrackers MSCI 世界（除美国）UCITS ETF", "Xtrackers MSCI World ex USA UCITS ETF", "", "USD"),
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
	euNamed("XDUB", "RYA", "瑞安航空", "Ryanair", "rui an hang kong", ""),
	euNamed("XDUB", "A5G", "爱尔兰联合银行", "AIB Group", "ai er lan lian he yin hang", ""),
	euNamed("XDUB", "BIRG", "爱尔兰银行", "Bank of Ireland", "ai er lan yin hang", ""),
	euNamed("XDUB", "KRZ", "凯里集团", "Kerry Group", "kai li ji tuan", ""),
	euNamed("XDUB", "KRX", "金斯潘", "Kingspan", "jin si pan", ""),
	euNamed("XDUB", "GL9", "Glanbia", "Glanbia", "", ""),
	euNamed("XDUB", "PTSB", "PTSB", "Permanent TSB", "", ""),
	euNamed("XDUB", "C5H", "Cairn Homes", "Cairn Homes", "", ""),
	euNamed("XDUB", "GVR", "Glenveagh Properties", "Glenveagh Properties", "", ""),
	euNamed("XDUB", "UPR", "Uniphar", "Uniphar", "", ""),
	euNamed("XDUB", "IRES", "Irish Residential Properties REIT", "Irish Residential Properties REIT", "", ""),
	euNamed("XDUB", "GRP", "Greencoat Renewables", "Greencoat Renewables", "", ""),
	euNamed("XDUB", "OIZ", "Origin Enterprises", "Origin Enterprises", "", ""),
	euNamed("XOSL", "EQNR", "挪威国家石油 Equinor", "Equinor Statoil", "nuo wei guo jia shi you", ""),
	euNamed("XOSL", "DNB", "挪威银行 DNB", "DNB Bank", "nuo wei yin hang", ""),
	euNamed("XOSL", "TEL", "挪威电信 Telenor", "Telenor", "nuo wei dian xin", ""),
	euNamed("XOSL", "NHY", "海德鲁", "Norsk Hydro", "hai de lu", ""),
	euNamed("XOSL", "YAR", "雅苒国际", "Yara International", "ya ran guo ji", ""),
	euNamed("XOSL", "MOWI", "美威", "Mowi", "mei wei", ""),
	euNamed("XOSL", "ORK", "Orkla", "Orkla", "", ""),
	euNamed("XOSL", "AKRBP", "Aker BP", "Aker BP", "", ""),
	euNamed("XOSL", "KOG", "康士伯", "Kongsberg Gruppen", "kang shi bo", ""),
	euNamed("XOSL", "VAR", "Var Energi", "Var Energi", "", ""),
	euNamed("XOSL", "GJF", "Gjensidige Forsikring", "Gjensidige Forsikring", "", ""),
	euNamed("XOSL", "STB", "Storebrand", "Storebrand", "", ""),
	euNamed("XOSL", "SALM", "SalMar", "SalMar", "", ""),
	euNamed("XOSL", "LSG", "Leroy Seafood", "Leroy Seafood", "", ""),
	euNamed("XOSL", "BAKKA", "Bakkafrost", "Bakkafrost", "", ""),
	euNamed("XOSL", "SUBC", "Subsea 7", "Subsea 7", "", ""),
	euNamed("XOSL", "AKSO", "Aker Solutions", "Aker Solutions", "", ""),
	euNamed("XOSL", "AKER", "Aker", "Aker", "", ""),
	euNamed("XOSL", "TGS", "TGS", "TGS", "", ""),
	euNamed("XOSL", "TOM", "陶朗", "Tomra Systems", "tao lang", ""),
	euNamed("XOSL", "NOD", "Nordic Semiconductor", "Nordic Semiconductor", "", ""),
	euNamed("XOSL", "FRO", "Frontline", "Frontline", "", ""),
	euNamed("XOSL", "HAFNI", "Hafnia", "Hafnia", "", ""),
	euNamed("XOSL", "BWLPG", "BW LPG", "BW LPG", "", ""),
	euNamed("XOSL", "WAWI", "华轮威尔森", "Wallenius Wilhelmsen", "hua lun wei er sen", ""),
	euNamed("XOSL", "HAUTO", "Hoegh Autoliners", "Hoegh Autoliners", "", ""),
	euNamed("XOSL", "NAS", "挪威航空", "Norwegian Air Shuttle", "nuo wei hang kong", ""),
	euNamed("XOSL", "AUTO", "AutoStore", "AutoStore", "", ""),
	euNamed("XOSL", "VEND", "Vend Marketplaces", "Vend Marketplaces Schibsted", "", ""),
	euNamed("XOSL", "NEL", "Nel", "Nel Hydrogen", "", ""),
	euNamed("ATHEX", "ETE", "希腊国家银行", "National Bank of Greece", "xi la guo jia yin hang", ""),
	euNamed("ATHEX", "EUROB", "Eurobank", "Eurobank", "", ""),
	euNamed("ATHEX", "ALPHA", "阿尔法银行", "Alpha Bank", "a er fa yin hang", ""),
	euNamed("ATHEX", "TPEIR", "比雷埃夫斯银行", "Piraeus Bank", "bi lei ai fu si yin hang", ""),
	euNamed("ATHEX", "BOCHGR", "塞浦路斯银行", "Bank of Cyprus Holdings", "sai pu lu si yin hang", ""),
	euNamed("ATHEX", "OPTIMA", "Optima Bank", "Optima Bank", "", ""),
	euNamed("ATHEX", "HTO", "希腊电信", "Hellenic Telecommunications OTE", "xi la dian xin", ""),
	euNamed("ATHEX", "PPC", "希腊公共电力", "Public Power Corporation", "xi la gong gong dian li", ""),
	euNamed("ATHEX", "ADMIE", "ADMIE Holding", "ADMIE Holding", "", ""),
	euNamed("ATHEX", "ALWN", "Allwyn（原 OPAP）", "Allwyn OPAP", "", ""),
	euNamed("ATHEX", "MTLN", "Metlen Energy & Metals", "Metlen Energy & Metals Mytilineos", "", ""),
	euNamed("ATHEX", "GEKTERNA", "GEK Terna", "GEK Terna", "", ""),
	euNamed("ATHEX", "TITC", "泰坦水泥", "Titan", "tai tan shui ni", ""),
	euNamed("ATHEX", "MOH", "Motor Oil Hellas", "Motor Oil Hellas", "", ""),
	euNamed("ATHEX", "ELPE", "HELLENiQ ENERGY", "HELLENiQ ENERGY", "", ""),
	euNamed("ATHEX", "BELA", "Jumbo", "Jumbo", "", ""),
	euNamed("ATHEX", "EEE", "可口可乐 HBC", "Coca-Cola HBC", "ke kou ke le", ""),
	euNamed("ATHEX", "AEGN", "爱琴航空", "Aegean Airlines", "ai qin hang kong", ""),
	euNamed("ATHEX", "PPA", "比雷埃夫斯港务局", "Piraeus Port Authority", "bi lei ai fu si gang wu ju", ""),
	euNamed("ATHEX", "LAMDA", "LAMDA Development", "LAMDA Development", "", ""),
	euNamed("ATHEX", "CENER", "Cenergy Holdings", "Cenergy Holdings", "", ""),
	euNamed("ATHEX", "VIO", "Viohalco", "Viohalco", "", ""),
	euNamed("ATHEX", "ELHA", "ElvalHalcor", "ElvalHalcor", "", ""),
	euNamed("ATHEX", "SAR", "Sarantis", "Sarantis", "", ""),
	euNamed("ATHEX", "EYDAP", "EYDAP", "Athens Water Supply and Sewerage", "", ""),
	euNamed("ATHEX", "OTOEL", "Autohellas", "Autohellas", "", ""),
	euNamed("ATHEX", "KRI", "Kri-Kri", "Kri-Kri Milk Industry", "", ""),
	euNamed("BVB", "TLV", "Banca Transilvania", "Banca Transilvania", "", ""),
	euNamed("BVB", "SNP", "OMV Petrom", "OMV Petrom", "", ""),
	euNamed("BVB", "H2O", "Hidroelectrica", "Hidroelectrica", "", ""),
	euNamed("BVB", "BRD", "BRD - Groupe Societe Generale", "BRD - Groupe Societe Generale", "", ""),
	euNamed("BVB", "BVB", "Bursa de Valori Bucuresti", "Bursa de Valori Bucuresti", "", ""),
	euNamed("BVB", "FP", "Fondul Proprietatea", "Fondul Proprietatea", "", ""),
	euNamed("BVB", "SNG", "Romgaz", "Romgaz", "", ""),
	euNamed("BVB", "TGN", "Transgaz", "Transgaz", "", ""),
	euNamed("BVB", "EL", "Electrica", "Electrica", "", ""),
	euNamed("BVB", "DIGI", "Digi Communications", "Digi Communications", "", ""),
	euNamed("BVB", "ATB", "Antibiotice", "Antibiotice", "", ""),
	euNamed("BVB", "ONE", "One United Properties", "One United Properties", "", ""),
	euNamed("BVB", "TVBETETF", "ETF BET Patria-Tradeville", "ETF BET Patria-Tradeville", "", ""),
}, bvbShares, gpwShares)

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
