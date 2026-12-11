package market

import (
	"strings"
	"time"
)

// China's futures, named as TradingView names them: SHFE:au, DCE:i,
// CZCE:SA, CFFEX:IF, INE:sc, GFEX:si. A product's id follows its main
// contract as the market rolls over (TqSdk's KQ.m@SHFE.au); a month's is
// the product's code and the month: SHFE:au2606, CZCE:SR605.
var CnFutures = []Instrument{
	cnFuture("SHFE", "au", "黄金", "huang jin", 0.02, night0230),
	cnFuture("SHFE", "ag", "白银", "bai yin", 1, night0230),
	cnFuture("SHFE", "cu", "铜", "tong", 10, night0100),
	cnFuture("SHFE", "al", "铝", "lv", 5, night0100),
	cnFuture("SHFE", "zn", "锌", "xin", 5, night0100),
	cnFuture("SHFE", "pb", "铅", "qian", 5, night0100),
	cnFuture("SHFE", "ni", "镍", "nie", 10, night0100),
	cnFuture("SHFE", "sn", "锡", "xi", 10, night0100),
	cnFuture("SHFE", "ss", "不锈钢", "bu xiu gang", 5, night0100),
	cnFuture("SHFE", "ao", "氧化铝", "yang hua lv", 1, night0100),
	cnFuture("SHFE", "ad", "铸造铝合金", "zhu zao lv he jin", 5, night0100),
	cnFuture("SHFE", "rb", "螺纹钢", "luo wen gang", 1, night2300),
	cnFuture("SHFE", "hc", "热轧卷板", "re zha juan ban", 1, night2300),
	cnFuture("SHFE", "bu", "沥青", "li qing", 1, night2300),
	cnFuture("SHFE", "ru", "天然橡胶", "tian ran xiang jiao", 5, night2300),
	cnFuture("SHFE", "br", "丁二烯橡胶", "ding er xi xiang jiao", 5, night2300),
	cnFuture("SHFE", "fu", "燃料油", "ran liao you", 1, night2300),
	cnFuture("SHFE", "sp", "纸浆", "zhi jiang", 2, night2300),
	cnFuture("SHFE", "op", "胶版印刷纸", "jiao ban yin shua zhi", 2, night2300),

	cnFuture("INE", "sc", "原油", "yuan you", 0.1, night0230),
	cnFuture("INE", "bc", "国际铜", "guo ji tong", 10, night0100),
	cnFuture("INE", "nr", "20号胶", "hao jiao", 5, night2300),
	cnFuture("INE", "lu", "低硫燃料油", "di liu ran liao you", 1, night2300),
	cnFuture("INE", "ec", "集运指数欧线", "ji yun zhi shu ou xian", 0.1, 0),

	cnFuture("DCE", "i", "铁矿石", "tie kuang shi", 0.5, night2300),
	cnFuture("DCE", "j", "焦炭", "jiao tan", 0.5, night2300),
	cnFuture("DCE", "jm", "焦煤", "jiao mei", 0.5, night2300),
	cnFuture("DCE", "a", "豆一", "dou yi", 1, night2300),
	cnFuture("DCE", "b", "豆二", "dou er", 1, night2300),
	cnFuture("DCE", "m", "豆粕", "dou po", 1, night2300),
	cnFuture("DCE", "y", "豆油", "dou you", 2, night2300),
	cnFuture("DCE", "p", "棕榈油", "zong lv you", 2, night2300),
	cnFuture("DCE", "c", "玉米", "yu mi", 1, night2300),
	cnFuture("DCE", "cs", "玉米淀粉", "yu mi dian fen", 1, night2300),
	cnFuture("DCE", "rr", "粳米", "jing mi", 1, night2300),
	cnFuture("DCE", "l", "聚乙烯", "ju yi xi", 1, night2300),
	cnFuture("DCE", "v", "聚氯乙烯", "ju lv yi xi", 1, night2300),
	cnFuture("DCE", "pp", "聚丙烯", "ju bing xi", 1, night2300),
	cnFuture("DCE", "eg", "乙二醇", "yi er chun", 1, night2300),
	cnFuture("DCE", "eb", "苯乙烯", "ben yi xi", 1, night2300),
	cnFuture("DCE", "pg", "液化石油气", "ye hua shi you qi", 1, night2300),
	cnFuture("DCE", "bz", "纯苯", "chun ben", 1, night2300),
	cnFuture("DCE", "jd", "鸡蛋", "ji dan", 1, 0),
	cnFuture("DCE", "lh", "生猪", "sheng zhu", 5, 0),
	cnFuture("DCE", "lg", "原木", "yuan mu", 0.5, 0),

	cnFuture("CZCE", "SR", "白糖", "bai tang", 1, night2300),
	cnFuture("CZCE", "CF", "棉花", "mian hua", 5, night2300),
	cnFuture("CZCE", "TA", "精对苯二甲酸", "jing dui ben er jia suan", 2, night2300),
	cnFuture("CZCE", "MA", "甲醇", "jia chun", 1, night2300),
	cnFuture("CZCE", "RM", "菜粕", "cai po", 1, night2300),
	cnFuture("CZCE", "OI", "菜油", "cai you", 1, night2300),
	cnFuture("CZCE", "FG", "玻璃", "bo li", 1, night2300),
	cnFuture("CZCE", "SA", "纯碱", "chun jian", 1, night2300),
	cnFuture("CZCE", "SH", "烧碱", "shao jian", 1, night2300),
	cnFuture("CZCE", "PX", "对二甲苯", "dui er jia ben", 2, night2300),
	cnFuture("CZCE", "PF", "短纤", "duan xian", 2, night2300),
	cnFuture("CZCE", "PR", "瓶片", "ping pian", 2, night2300),
	cnFuture("CZCE", "PL", "丙烯", "bing xi", 1, night2300),
	cnFuture("CZCE", "UR", "尿素", "niao su", 1, 0),
	cnFuture("CZCE", "SF", "硅铁", "gui tie", 2, 0),
	cnFuture("CZCE", "SM", "锰硅", "meng gui", 2, 0),
	cnFuture("CZCE", "AP", "苹果", "ping guo", 1, 0),
	cnFuture("CZCE", "CJ", "红枣", "hong zao", 5, 0),
	cnFuture("CZCE", "PK", "花生", "hua sheng", 2, 0),

	cnFuture("CFFEX", "IF", "沪深300股指", "hu shen gu zhi", 0.2, 0),
	cnFuture("CFFEX", "IH", "上证50股指", "shang zheng gu zhi", 0.2, 0),
	cnFuture("CFFEX", "IC", "中证500股指", "zhong zheng gu zhi", 0.2, 0),
	cnFuture("CFFEX", "IM", "中证1000股指", "zhong zheng gu zhi", 0.2, 0),
	cnFuture("CFFEX", "TS", "2年期国债", "nian qi guo zhai", 0.002, 0),
	cnFuture("CFFEX", "TF", "5年期国债", "nian qi guo zhai", 0.005, 0),
	cnFuture("CFFEX", "T", "10年期国债", "nian qi guo zhai", 0.005, 0),
	cnFuture("CFFEX", "TL", "30年期国债", "nian qi guo zhai", 0.01, 0),

	cnFuture("GFEX", "si", "工业硅", "gong ye gui", 5, 0),
	cnFuture("GFEX", "ps", "多晶硅", "duo jing gui", 5, 0),
	cnFuture("GFEX", "lc", "碳酸锂", "tan suan li", 50, 0),
	cnFuture("GFEX", "pt", "铂", "bo", 0.05, 0),
	cnFuture("GFEX", "pd", "钯", "ba", 0.05, 0),
}

// When a product's night session closes, from 21:00 the weekday evening
// before its day, the hours past midnight counted on: 25:00 is 1:00.
const (
	night2300 = 23 * time.Hour
	night0100 = 25 * time.Hour
	night0230 = 26*time.Hour + 30*time.Minute
)

var cnVenues = map[string]string{"SHFE": "上期所", "INE": "上期能源", "DCE": "大商所", "CZCE": "郑商所", "CFFEX": "中金所", "GFEX": "广期所"}

func cnFuture(ex, code, name, pinyin string, tick float64, night time.Duration) Instrument {
	opens := hm(9, 0)
	if ex == "CFFEX" {
		opens = hm(9, 30)
	}
	return Instrument{ID: ex + ":" + code, Code: code, Name: name, Pinyin: pinyin, Ticker: "KQ.m@" + ex + "." + code,
		Tick: tick, Future: true, Loc: shanghai, Opens: opens, Night: night, Venue: cnVenues[ex]}
}

// IsCnFuture is whether id is one of China's futures: SHFE:, INE:, DCE:,
// CZCE:, CFFEX: or GFEX:.
func IsCnFuture(id string) bool {
	ex, _, _ := strings.Cut(id, ":")
	return cnVenues[ex] != ""
}

// cnFutureOf is the instrument of a product (SHFE:au) or of one of its
// months (SHFE:au2606, CZCE:SR605). Zhengzhou writes a month with the
// year's last digit only; CZCE:SR2605 is taken for CZCE:SR605.
func cnFutureOf(id string) (Instrument, bool) {
	ex, code, _ := strings.Cut(id, ":")
	i := strings.IndexAny(code, "0123456789")
	if i < 0 {
		i = len(code)
	}
	product, month := code[:i], code[i:]
	var in Instrument
	for _, f := range CnFutures {
		if f.ID == ex+":"+product {
			in = f
		}
	}
	if in.ID == "" || strings.Trim(month, "0123456789") != "" {
		return Instrument{}, false
	}
	switch {
	case month == "":
		return in, true
	case ex == "CZCE" && len(month) == 4:
		month = month[1:]
	case ex == "CZCE" && len(month) == 3, len(month) == 4:
	default:
		return Instrument{}, false
	}
	in.ID, in.Code, in.Ticker = id, code, ex+"."+product+month
	return in, true
}

// CnContract is the month a search names, in any case, with or without
// its exchange: au2606, SHFE:au2606, SR605 or SR2605 (CZCE:SR605).
func CnContract(q string) (Instrument, bool) {
	ex, code, ok := strings.Cut(q, ":")
	if !ok {
		ex, code = "", q
	}
	i := strings.IndexAny(code, "0123456789")
	if i <= 0 {
		return Instrument{}, false
	}
	for _, f := range CnFutures {
		fex, _, _ := strings.Cut(f.ID, ":")
		if !strings.EqualFold(f.Code, code[:i]) || ex != "" && !strings.EqualFold(ex, fex) {
			continue
		}
		month := code[i:]
		if fex == "CZCE" && len(month) == 4 {
			month = month[1:]
		}
		in, ok := cnFutureOf(f.ID + month)
		in.Alias = q // what the search finds it by, written as it was
		return in, ok
	}
	return Instrument{}, false
}

// TqSymbol is the id TqSdk knows id by: KQ.m@SHFE.au, SHFE.au2606.
func TqSymbol(id string) (string, bool) {
	in, ok := cnFutureOf(id)
	return in.Ticker, ok
}

// cnSessions are the parts of a future's trading day in China: its night,
// from the evening before, then the day's three. The financial futures
// trade from 9:30, the bonds' to 15:15.
func (in Instrument) cnSessions() []session {
	if strings.HasPrefix(in.ID, "CFFEX:") {
		closes := hm(15, 0)
		if strings.HasPrefix(in.Code, "T") {
			closes = hm(15, 15)
		}
		return []session{{hm(9, 30), hm(11, 30)}, {hm(13, 0), closes}}
	}
	day := []session{{hm(9, 0), hm(10, 15)}, {hm(10, 30), hm(11, 30)}, {hm(13, 30), hm(15, 0)}}
	switch {
	case in.Night == 0:
		return day
	case in.Night <= 24*time.Hour:
		return append([]session{{hm(21, 0), in.Night}}, day...)
	}
	return append([]session{{hm(21, 0), 24 * time.Hour}, {0, in.Night - 24*time.Hour}}, day...)
}

// cnSessionStart is when the trading day holding t (Unix ms, a bar's own
// time, as a day bar's open) begins: at 21:00 the weekday evening before for
// a product trading at night (Monday's on Friday's evening), else at its
// open. A night's minutes are the day after the evening's own, so every
// minute of a day begins at the same 21:00, and 21:00 begins the day it
// opens.
//
// The evening before a holiday is no night — the exchange cancels it — but
// that is not known here, and does not need to be: the day's minutes begin
// at 21:00 for a day line's sake whether that evening traded or not, and how
// many minutes the day has is read off its first bar, the bars being the
// only place the answer is.
func (in Instrument) cnSessionStart(t int64) int64 {
	d := time.UnixMilli(t).In(shanghai)
	if in.Night == 0 {
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, shanghai).Add(in.Opens).UnixMilli()
	}
	eve := time.Date(d.Year(), d.Month(), d.Day(), 21, 0, 0, 0, shanghai)
	if d.Before(eve) { // before the evening's open: the day began one evening earlier
		eve = eve.AddDate(0, 0, -1)
	}
	for eve.Weekday() == time.Saturday || eve.Weekday() == time.Sunday {
		eve = eve.AddDate(0, 0, -1)
	}
	return eve.UnixMilli()
}
