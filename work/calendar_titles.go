package main

import (
	"strings"

	"candle/lang"
)

// ForexFactory writes its events in English only. Most titles are put
// together the same way, "German Prelim CPI m/m" or "FOMC Member Waller
// Speaks", so calendarTitle takes them apart and says each part in Chinese,
// as Chinese calendars do: 德国CPI月率初值, 美联储委员沃勒讲话.

type calendarWord struct{ en, zh string }

// calendarPeriods end a title: what its figure is compared with.
var calendarPeriods = []calendarWord{
	{" 3m/3m", "三个月环比"}, {" 3m/y", "三个月年率"}, {" ytd/y", "年初至今年率"},
	{" m/m", "月率"}, {" q/q", "季率"}, {" q/y", "年率"}, {" y/y", "年率"},
}

// calendarStages begin a title in English, after the country, and end it in
// Chinese: which reading of the figure it is.
var calendarStages = []calendarWord{
	{"Prelim Flash ", "初步预估值"}, {"Second Estimate ", "第二次估值"},
	{"Prelim ", "初值"}, {"Flash ", "初值"}, {"Advance ", "预估值"}, {"Revised ", "修正值"}, {"Final ", "终值"},
}

// calendarPrefixes go before the indicator in both languages.
var calendarPrefixes = []calendarWord{
	{"German ", "德国"}, {"French ", "法国"}, {"Italian ", "意大利"}, {"Spanish ", "西班牙"}, {"Belgian ", "比利时"},
	{"Greek ", "希腊"}, {"Dutch ", "荷兰"}, {"Irish ", "爱尔兰"}, {"Portuguese ", "葡萄牙"}, {"Austrian ", "奥地利"}, {"European ", "欧洲"},
	{"Core ", "核心"}, {"Trimmed Mean ", "截尾均值"}, {"Trimmed ", "截尾均值"}, {"Median ", "中位数"}, {"Common ", "共同"},
	{"1-y ", "1年期"}, {"2-y ", "2年期"}, {"5-y ", "5年期"}, {"10-y ", "10年期"}, {"20-y ", "20年期"}, {"30-y ", "30年期"}, {"40-y ", "40年期"},
}

// calendarOffices are who speaks, before their name.
var calendarOffices = []calendarWord{
	{"FOMC Member ", "美联储委员"}, {"Fed Chairman ", "美联储主席"}, {"Fed Chair ", "美联储主席"}, {"Fed Vice Chair ", "美联储副主席"},
	{"President ", "美国总统"}, {"Treasury Sec ", "美国财政部长"},
	{"ECB President ", "欧洲央行行长"}, {"ECB Vice President ", "欧洲央行副行长"}, {"German Buba President ", "德国央行行长"},
	{"BOE Gov ", "英国央行行长"}, {"BOE Deputy Gov ", "英国央行副行长"}, {"MPC Member ", "英国央行货币政策委员"},
	{"Prime Minister ", "英国首相"}, {"Chancellor ", "英国财政大臣"},
	{"BOJ Gov ", "日本央行行长"}, {"BOJ Deputy Gov ", "日本央行副行长"},
	{"BOC Gov ", "加拿大央行行长"}, {"Gov Council Member ", "加拿大央行管理委员"},
	{"RBA Gov ", "澳洲联储主席"}, {"RBA Deputy Gov ", "澳洲联储副主席"}, {"RBA Assist Gov ", "澳洲联储助理主席"},
	{"RBNZ Gov ", "新西兰联储主席"}, {"RBNZ Deputy Gov ", "新西兰联储副主席"}, {"RBNZ Assist Gov ", "新西兰联储助理主席"},
	{"SNB Chairman ", "瑞士央行行长"}, {"Gov Board Member ", "瑞士央行管理委员"},
}

// calendarNames are those in office who speak most; another name stays as it
// is written.
var calendarNames = map[string]string{
	"Powell": "鲍威尔", "Warsh": "沃什", "Williams": "威廉姆斯", "Waller": "沃勒", "Bowman": "鲍曼", "Barr": "巴尔", "Cook": "库克",
	"Jefferson": "杰斐逊", "Miran": "米兰", "Goolsbee": "古尔斯比", "Collins": "柯林斯", "Musalem": "穆萨莱姆", "Schmid": "施密德",
	"Hammack": "哈马克", "Kashkari": "卡什卡利", "Logan": "洛根", "Paulson": "保尔森", "Daly": "戴利", "Barkin": "巴尔金", "Bostic": "博斯蒂克",
	"Trump": "特朗普", "Bessent": "贝森特", "Lagarde": "拉加德", "Nagel": "内格尔",
	"Bailey": "贝利", "Pill": "皮尔", "Mann": "曼恩", "Greene": "格林", "Breeden": "布里登", "Lombardelli": "隆巴德利", "Taylor": "泰勒",
	"Ramsden": "拉姆斯登", "Dhingra": "丁格拉", "Starmer": "斯塔默", "Reeves": "里夫斯",
	"Ueda": "植田和男", "Macklem": "麦克勒姆", "Bullock": "布洛克", "Hauser": "豪泽", "Hunter": "亨特", "Kent": "肯特",
	"Breman": "布雷曼", "Schlegel": "施莱格尔", "Tschudin": "丘丁", "Martin": "马丁",
}

// calendarTitles are the indicators and events themselves.
var calendarTitles = map[string]string{
	// 就业
	"Unemployment Rate": "失业率", "Monthly Unemployment Rate": "月度失业率", "Quarterly Unemployment Rate": "季度失业率",
	"Unemployment Claims": "初请失业金人数", "Unemployment Change": "失业人数变化", "Claimant Count Change": "失业金申请人数变化",
	"Employment Change": "就业人数变化", "Non-Farm Employment Change": "非农就业人数变化", "ADP Non-Farm Employment Change": "ADP非农就业人数变化",
	"ADP Weekly Employment Change": "ADP每周就业人数变化", "Average Hourly Earnings": "平均时薪", "Average Earnings Index": "平均薪资指数",
	"Average Cash Earnings": "平均现金收入", "Employment Cost Index": "就业成本指数", "Labor Cost Index": "劳动力成本指数",
	"Wage Price Index": "工资价格指数", "Unit Labor Costs": "单位劳动力成本", "Nonfarm Productivity": "非农生产率", "Labor Productivity": "劳动生产率",
	"JOLTS Job Openings": "JOLTS职位空缺", "Challenger Job Cuts": "挑战者企业裁员人数", "ANZ Job Advertisements": "澳新银行招聘广告",
	"Private Payrolls": "私营部门就业人数", "Employment Level": "就业人数",

	// 物价
	"CPI": "CPI", "PPI": "PPI", "RPI": "零售物价指数", "WPI": "批发物价指数", "SPPI": "企业服务价格指数", "IPPI": "工业品价格指数",
	"RMPI": "原材料价格指数", "FPI": "食品价格指数", "PPI Input": "PPI投入", "PPI Output": "PPI产出", "BOJ Core CPI": "日本央行核心CPI",
	"Tokyo Core CPI": "东京核心CPI", "National Core CPI": "全国核心CPI", "PCE Price Index": "PCE物价指数", "GDP Price Index": "GDP平减指数",
	"Import Prices": "进口物价指数", "BRC Shop Price Index": "BRC商店物价指数", "Commodity Prices": "商品价格指数",
	"ANZ Commodity Prices": "澳新银行商品价格指数", "GDT Price Index": "全球乳制品拍卖价格指数", "MI Inflation Gauge": "墨尔本研究所通胀指标",
	"MI Inflation Expectations": "墨尔本研究所通胀预期", "UoM Inflation Expectations": "密歇根大学通胀预期", "Consumer Inflation Expectations": "消费者通胀预期",
	"Inflation Expectations": "通胀预期", "Cleveland Fed Inflation Expectations": "克利夫兰联储通胀预期", "ISM Manufacturing Prices": "ISM制造业物价指数",
	"Overseas Trade Index": "贸易条件指数",

	// 增长、工业、消费和贸易
	"GDP": "GDP", "NIESR GDP Estimate": "NIESR GDP预估", "Industrial Production": "工业产出", "Manufacturing Production": "制造业产出",
	"Construction Output": "建筑业产出", "Index of Services": "服务业指数", "Tertiary Industry Activity": "第三产业活动指数",
	"Capacity Utilization Rate": "产能利用率", "Factory Orders": "工厂订单", "Durable Goods Orders": "耐用品订单", "Machinery Orders": "机械订单",
	"Machine Tool Orders": "机床订单", "Business Inventories": "商业库存", "Wholesale Inventories": "批发库存", "Wholesale Sales": "批发销售",
	"Manufacturing Sales": "制造业销售", "Retail Sales": "零售销售", "BRC Retail Sales Monitor": "BRC零售销售", "CBI Realized Sales": "CBI零售销售差值",
	"CBI Industrial Order Expectations": "CBI工业订单差值", "Consumer Spending": "消费者支出", "Household Spending": "家庭支出",
	"Personal Income": "个人收入", "Personal Spending": "个人支出", "Credit Card Spending": "信用卡支出", "Visitor Arrivals": "入境游客人数",
	"Trade Balance": "贸易帐", "Goods Trade Balance": "商品贸易帐", "USD-Denominated Trade Balance": "贸易帐（美元计价）", "Current Account": "经常帐",
	"Business Investment": "商业投资", "Private Capital Expenditure": "私人资本支出", "Capital Spending": "资本支出",
	"Fixed Asset Investment": "固定资产投资", "Foreign Direct Investment": "外商直接投资", "Construction Work Done": "已完成建筑工程",
	"Company Operating Profits": "企业营业利润", "Corporate Profits": "企业利润", "Total Vehicle Sales": "汽车总销量", "Wards Total Vehicle Sales": "Wards汽车总销量",
	"New Motor Vehicle Sales": "新车销量",

	// 房地产
	"Building Permits": "营建许可", "Building Approvals": "营建许可", "Building Consents": "营建许可", "Housing Starts": "新屋开工", "Construction Spending": "营建支出",
	"New Home Sales": "新屋销售", "Existing Home Sales": "成屋销售", "Pending Home Sales": "成屋签约销售", "New Home Prices": "新建住宅价格",
	"HPI": "房价指数", "NHPI": "新屋价格指数", "Halifax HPI": "Halifax房价指数", "Nationwide HPI": "Nationwide房价指数", "Rightmove HPI": "Rightmove房价指数",
	"S&P/CS Composite-20 HPI": "标普/CS 20城房价指数", "RICS House Price Balance": "RICS房价差值", "NAHB Housing Market Index": "NAHB房产市场指数",
	"Mortgage Approvals": "抵押贷款批准件数", "Mortgage Delinquencies": "抵押贷款拖欠率", "Housing Equity Withdrawal": "房屋净值提取", "Home Loans": "房屋贷款",

	// PMI、信心和景气
	"Manufacturing PMI": "制造业PMI", "Services PMI": "服务业PMI", "Construction PMI": "建筑业PMI", "Non-Manufacturing PMI": "非制造业PMI", "Composite PMI": "综合PMI",
	"Caixin Manufacturing PMI": "财新制造业PMI", "Caixin Services PMI": "财新服务业PMI", "RatingDog Manufacturing PMI": "RatingDog制造业PMI", "RatingDog Services PMI": "RatingDog服务业PMI",
	"ISM Manufacturing PMI": "ISM制造业PMI", "ISM Services PMI": "ISM服务业PMI", "Chicago PMI": "芝加哥PMI", "Ivey PMI": "Ivey PMI",
	"BusinessNZ Manufacturing Index": "BusinessNZ制造业指数", "BusinessNZ Services Index": "BusinessNZ服务业指数",
	"Empire State Manufacturing Index": "纽约联储制造业指数", "Philly Fed Manufacturing Index": "费城联储制造业指数", "Richmond Manufacturing Index": "里士满联储制造业指数",
	"BSI Manufacturing Index": "BSI大型制造业景气判断指数", "Tankan Manufacturing Index": "短观大型制造业景气判断指数", "Tankan Non-Manufacturing Index": "短观大型非制造业景气判断指数",
	"Consumer Confidence": "消费者信心指数", "CB Consumer Confidence": "谘商会消费者信心指数", "GfK Consumer Confidence": "GfK消费者信心指数", "GfK Consumer Climate": "GfK消费者信心指数",
	"SECO Consumer Climate": "SECO消费者信心指数", "UoM Consumer Sentiment": "密歇根大学消费者信心指数", "Westpac Consumer Sentiment": "西太平洋银行消费者信心指数",
	"ZEW Economic Sentiment": "ZEW经济景气指数", "ifo Business Climate": "IFO商业景气指数", "NBB Business Climate": "央行商业景气指数", "Sentix Investor Confidence": "Sentix投资者信心指数",
	"UBS Economic Expectations": "瑞银经济预期", "KOF Economic Barometer": "KOF经济领先指标", "RCM/TIPP Economic Optimism": "RCM/TIPP经济乐观指数", "NFIB Small Business Index": "NFIB小型企业信心指数",
	"NAB Business Confidence": "NAB商业信心指数", "NAB Quarterly Business Confidence": "NAB季度商业信心指数", "ANZ Business Confidence": "澳新银行商业信心指数",
	"NZIER Business Confidence": "NZIER商业信心指数", "Economy Watchers Sentiment": "经济观察家现况指数",
	"CB Leading Index": "谘商会领先指标", "MI Leading Index": "墨尔本研究所领先指标", "Leading Indicators": "领先指标",

	// 货币、信贷和财政
	"M2 Money Supply": "M2货币供应", "M2 Money Stock": "M2货币存量", "M3 Money Supply": "M3货币供应", "M4 Money Supply": "M4货币供应", "Monetary Base": "基础货币",
	"New Loans": "新增人民币贷款", "Bank Lending": "银行贷款", "Private Loans": "私人贷款", "Private Sector Credit": "私营部门信贷", "Consumer Credit": "消费信贷",
	"Net Lending to Individuals": "个人净贷款", "TIC Long-Term Purchases": "TIC长期资本净流入", "Foreign Securities Purchases": "外国投资者净买入证券",
	"Foreign Currency Reserves": "外汇储备", "Public Sector Net Borrowing": "公共部门净借款", "Federal Budget Balance": "联邦预算余额", "Gov Budget Balance": "政府预算余额",
	"Bond Auction": "国债拍卖", "Loan Officer Survey": "高级信贷员调查", "Bank Stress Test Results": "银行压力测试结果", "Treasury Currency Report": "财政部汇率报告",
	"Annual Budget Release": "年度预算公布", "Autumn Forecast Statement": "秋季预算报告", "Mid-Year Economic and Fiscal Outlook": "年中经济与财政展望",

	// 能源
	"Crude Oil Inventories": "EIA原油库存", "Natural Gas Storage": "EIA天然气库存", "API Weekly Statistical Bulletin": "API每周原油库存",

	// 央行
	"Federal Funds Rate": "联邦基金利率", "Main Refinancing Rate": "主要再融资利率", "Official Bank Rate": "央行基准利率", "MPC Official Bank Rate Votes": "MPC利率决议投票",
	"Cash Rate": "现金利率", "Official Cash Rate": "官方现金利率", "Overnight Rate": "隔夜利率", "BOJ Policy Rate": "日本央行政策利率", "SNB Policy Rate": "瑞士央行政策利率",
	"Loan Prime Rate": "贷款市场报价利率（LPR）",
	"FOMC Statement":  "美联储利率声明", "FOMC Press Conference": "美联储新闻发布会", "FOMC Meeting Minutes": "美联储会议纪要", "FOMC Economic Projections": "美联储经济预测",
	"FOMC Financial Stability Report": "美联储金融稳定报告", "Fed Monetary Policy Report": "美联储货币政策报告", "Fed Announcement": "美联储公告", "Beige Book": "美联储褐皮书",
	"Monetary Policy Statement": "货币政策声明", "Monetary Policy Meeting Minutes": "货币政策会议纪要", "Monetary Policy Summary": "货币政策摘要", "Monetary Policy Report Hearings": "货币政策报告听证会",
	"ECB Press Conference": "欧洲央行新闻发布会", "ECB Monetary Policy Meeting Accounts": "欧洲央行货币政策会议纪要", "ECB Economic Bulletin": "欧洲央行经济公报", "ECB Financial Stability Review": "欧洲央行金融稳定评估",
	"Buba Monthly Report":        "央行月报",
	"BOE Monetary Policy Report": "英国央行货币政策报告", "BOE Credit Conditions Survey": "英国央行信贷状况调查", "BOE Quarterly Bulletin": "英国央行季度公报",
	"BOE Financial Stability Report": "英国央行金融稳定报告", "BOE Inflation Letter": "英国央行通胀公开信", "FPC Statement": "英国央行金融政策委员会声明", "FPC Meeting Minutes": "英国央行金融政策委员会会议纪要",
	"BOJ Press Conference": "日本央行新闻发布会", "BOJ Outlook Report": "日本央行展望报告", "BOJ Summary of Opinions": "日本央行意见摘要",
	"BOC Rate Statement": "加拿大央行利率声明", "BOC Press Conference": "加拿大央行新闻发布会", "BOC Monetary Policy Report": "加拿大央行货币政策报告",
	"BOC Summary of Deliberations": "加拿大央行会议纪要", "BOC Business Outlook Survey": "加拿大央行商业前景调查", "BOC Financial System Review": "加拿大央行金融体系评估", "BOC Financial Stability Report": "加拿大央行金融稳定报告",
	"RBA Rate Statement": "澳洲联储利率声明", "RBA Press Conference": "澳洲联储新闻发布会", "RBA Monetary Policy Statement": "澳洲联储货币政策声明", "RBA Bulletin": "澳洲联储公报",
	"RBA Financial Stability Review": "澳洲联储金融稳定评估", "RBA Annual Report": "澳洲联储年报",
	"RBNZ Rate Statement": "新西兰联储利率声明", "RBNZ Press Conference": "新西兰联储新闻发布会", "RBNZ Monetary Policy Statement": "新西兰联储货币政策声明",
	"RBNZ Financial Stability Report": "新西兰联储金融稳定报告", "RBNZ Statement of Intent": "新西兰联储意向声明",
	"SNB Monetary Policy Assessment": "瑞士央行货币政策评估", "SNB Press Conference": "瑞士央行新闻发布会", "SNB Quarterly Bulletin": "瑞士央行季度公报", "SNB Financial Stability Report": "瑞士央行金融稳定报告",
	"SECO Economic Forecasts": "SECO经济预测", "EU Economic Forecasts": "欧盟经济预测", "NBS Press Conference": "国家统计局新闻发布会", "Jackson Hole Symposium": "杰克逊霍尔全球央行年会",

	// 会议、选举和假日
	"Eurogroup Meetings": "欧元集团会议", "ECOFIN Meetings": "欧盟财长会议", "EU Economic Summit": "欧盟经济峰会", "Euro Summit": "欧元区峰会",
	"G7 Meetings": "G7会议", "G20 Meetings": "G20会议", "IMF Meetings": "IMF会议", "WEF Annual Meetings": "世界经济论坛年会", "BRICS Summit": "金砖国家峰会",
	"OPEC Meetings": "OPEC会议", "OPEC-JMMC Meetings": "OPEC联合部长级监督委员会会议",
	"Parliamentary Elections": "议会选举", "Parliamentary Election": "议会选举", "Presidential Election": "总统选举", "Presidential Elections": "总统选举",
	"Federal Election": "联邦大选", "Federal Elections": "联邦大选", "Congressional Elections": "国会选举", "Upper House Elections": "参议院选举", "Lower House Elections": "众议院选举",
	"Bank Holiday": "银行假日", "Daylight Saving Time Shift": "夏令时切换",
}

// calendarTitle is an event's title in the language shown. In Chinese, one
// with a part not known stays as the feed writes it.
func calendarTitle(title string) string {
	if !lang.Chinese() {
		return title
	}
	if who, ok := strings.CutSuffix(title, " Speaks"); ok {
		return calendarSpeaker(title, who, "讲话")
	}
	if who, ok := strings.CutSuffix(title, " Testifies"); ok {
		return calendarSpeaker(title, who, "作证词陈述")
	}
	rest, before, period, stage := title, "", "", ""
	for _, w := range calendarPeriods {
		if r, ok := strings.CutSuffix(rest, w.en); ok {
			rest, period = r, w.zh
			break
		}
	}
	if r, ok := strings.CutSuffix(rest, " Flash Estimate"); ok {
		rest, stage = r, "初值"
	}
	for {
		if zh, ok := calendarTitles[rest]; ok {
			return before + zh + period + stage
		}
		if r, zh, ok := cutCalendarPrefix(rest, calendarPrefixes); ok {
			rest, before = r, before+zh
		} else if r, zh, ok := cutCalendarPrefix(rest, calendarStages); ok && stage == "" {
			rest, stage = r, zh
		} else {
			return title
		}
	}
}

func calendarSpeaker(title, who, does string) string {
	name, office, ok := cutCalendarPrefix(who, calendarOffices)
	if !ok {
		return title
	}
	if zh, ok := calendarNames[name]; ok {
		return office + zh + does
	}
	return office + " " + name + " " + does
}

func cutCalendarPrefix(s string, words []calendarWord) (rest, zh string, ok bool) {
	for _, w := range words {
		if rest, ok := strings.CutPrefix(s, w.en); ok {
			return rest, w.zh, true
		}
	}
	return s, "", false
}
