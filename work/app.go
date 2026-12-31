package main

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The stream's state, for the toolbar.
const (
	connecting = iota
	live
	reconnecting
)

// What the pointer drags.
const (
	dragNone = iota
	dragChart
	dragAxis     // the price axis
	dragCreate   // a drawing being drawn
	dragDrawing  // a drawing, or one of its points
	dragSep      // the line above an indicator's pane
	dragPaneAxis // an indicator's pane's price axis
	dragMeasure  // the measure being stretched
	dragPaper    // a paper position's stop-loss or take-profit (grab)
	dragAlert    // an alert's line (alertGrab)
)

// application is the window's state. Everything here belongs to the main
// thread: background work hands its results over with post.
type application struct {
	bin       market.Binance
	yahoo     market.Yahoo      // CME futures and US stocks
	tv        market.TVScan     // the market map's boards and logos
	east      market.Eastmoney  // the search by Chinese names
	oanda     market.Oanda      // OANDA's account: forex, metals and CFDs
	bq        market.Biquote    // biquote.io: forex, metals and CFDs, and coins
	tq        *market.TqSdk     // China's futures, with a 快期 account
	twelve    market.TwelveData // the pairs and the late markets, with the user's key in use
	dps       market.PSX        // Pakistan's shares and indices, from the PSX's Data Portal
	iss       market.MOEX       // Russia's shares and indices, from the Moscow Exchange's ISS
	tw        market.Taiwan     // Taiwan's two exchanges' shares and the TAIEX, from them and Yahoo
	tdw       market.Tadawul    // the Saudi Exchange's shares and TASI, from CNBC
	caps      market.CryptoCap  // the coins' market caps, from CoinMarketCap
	dse       market.DSE        // Dhaka's shares and indices, from DSE Intelligence
	postModel func(func())      // dispatch on the main thread without requesting a window frame
	post      func(func())      // runs fn on the main thread
	spawn     func(func())      // starts background work; the tests drop it
	file      string
	set       settings
	// saveErr is why the settings last failed to save, "" once they do;
	// while it is not, the chart says so and saving is tried again.
	saveErr   string
	saveRetry bool

	// The windows of charts, the main one first, the one last used and the
	// one being built, drawn or handled; cell is that one's chart. See
	// windows.go.
	*chartWindow
	windows  []*chartWindow
	front    *chartWindow
	panels   []*panelWindow
	openOS   func(osWindowOptions) osWindow // nil in tests, which render the windows themselves
	nested   int                            // how many calls of in are running
	linking  bool                           // the linked windows are taking a market
	quitting bool                           // the windows close with the app: kept for the next start
	*cell
	feeds            map[string]*sharedFeed           // by feedKey
	compareFeed      func(string) market.Feed         // optional feed override for compare tests
	backgroundFeedFn func(sym, iv string) market.Feed // optional feed override for background-run tests
	cross            crossPoint                       // where the crosshair is, this frame
	layoutMenu       bool                             // the layout menu is open
	tabMenu          bool                             // the menu a new tab starts from is open
	tabMiddle        int                              // 1 + the tab the middle button went down on, 0 for none
	tabsSub          bool                             // the layout menu shows the ways a new tab starts
	pendTab          *tabSettings                     // the tab the search makes once it picks a market
	watchMenu        bool                             // the menu of where the watchlist goes is open
	ivMenu           bool                             // the menu of every bar size is open
	typeMenu         bool                             // the menu of chart types is open
	zoneMenu         bool                             // the bottom bar's menu of time zones is open
	shotMenu         bool                             // the snapshot's menu is open
	toolsMenu        bool                             // the tools popover menu is open
	pal              palette                          // the colors the last frame drew with, for a snapshot
	ivq              ivQuick                          // the box a digit typed opens, to switch the bar size
	ivNew            ivNew                            // the bar size being made at the foot of the menu of them
	naming           naming                           // a list's or a section's name being typed
	openTickers      func() ([]byte, error)           // a file of markets to add to the watchlist, nil for none
	reveal           string                           // the market the watchlist scrolls to, stepped to by the keys
	// The symbol search over the charts: open, shown last frame, and whether
	// it is adding a comparison overlay instead of switching the main symbol.
	symSearch, symShown, symSearchCompare bool
	exMenu                                bool    // the symbol search's menu of exchanges is open
	winW                                  float32 // the window's width in the content's DIPs, as the last frame had it
	mobile                                bool    // on iOS or Android, taken in by finger
	island                                islandSide
	edges                                 phoneEdges // as the chart drawn has them: chartEdges
	phone                                 bool       // the window is laid out as a phone's
	phoneWatch                            bool       // a phone's screen shows the watchlist, not the chart
	phoneDraw                             bool       // a phone's row of drawing tools is up
	watchBand                             ui.Rect    // the watchlist's band under the charts, as the last frame had it
	clock                                 int64      // Binance's clock minus this machine's, ms

	// The watchlist and the search.
	infos          map[string]market.Symbol
	quotes         map[string]market.Ticker
	all            []market.Ticker
	allState       int             // 0 not asked, 1 loading, 2 loaded, 3 failed
	perps          []market.Ticker // every perpetual, for the search
	perpState      int             // as allState
	others         []market.Ticker // the other exchanges' markets, for the search
	searchKind     string          // the watchlist search's section shown whole, empty for every one
	query          string          // what is typed in the search box
	qb             searchBox       // the box's caret, selection and composition
	stopWatch      context.CancelFunc
	icons          icons // the coins' icons
	klines         klineCache
	stopKlineCache context.CancelFunc
	klineView      klineCacheView
	usFound        map[string][]market.Instrument // Yahoo's answers for US stocks, by query, until usList is in
	usNames        map[string]string              // the stocks' names, from those answers
	usAsking       string                         // the query being asked
	zhFound        map[string][]market.Instrument // what Eastmoney's search found for queries in Chinese, by query
	zhNames        map[string]string              // the US stocks' Chinese names, from those answers
	zhAsking       string                         // the query being asked
	us             stockDir                       // the US stocks and ETFs, from Nasdaq's list
	nse            stockDir                       // India's NSE shares, from the NSE's list
	psx            stockDir                       // Pakistan's shares and funds, from the PSX's list
	moex           stockDir                       // the Moscow Exchange's TQBR shares, from ISS's list
	taiwan         stockDir                       // Taiwan's shares and funds, from its two exchanges' lists
	saudi          stockDir                       // the Saudi Exchange's stocks, from stockanalysis.com's list
	// oandaList are the markets the OANDA account has, read with its token;
	// oandaKinds is the section of the search each is filed under.
	oandaList    []market.Instrument
	oandaByID    map[string]int
	oandaKinds   map[string]string
	oandaLoading bool
	oandaGen     int // grows when the account changes; a load from before it is dropped
	oandaFailed  time.Time
	oandaFetch   func(context.Context) ([]byte, error)
	// exnessList are the instruments the Exness trading account may trade,
	// read with its API key: see exness_feed.go.
	exnessList    []market.Instrument
	exnessByID    map[string]int
	exnessLoading bool
	exnessGen     int                 // grows as the account changes; a load from before it is dropped
	exnessTries   int                 // failed loads, retried a few times; a stale signature must not hide the account forever
	bqList        []market.Instrument // biquote's markets, quoted in the last week
	bqByID        map[string]int      // where in bqList each ID is
	bqKinds       map[string]string   // each of them's section in the search: bq_forex…
	bqLoading     bool
	bqFailed      time.Time // when the list last did not come
	bqFetch       func(context.Context) ([]byte, error)

	// mt5List are the symbols of the MetaTrader 5 terminal, read through its
	// bridge: see mt5_feed.go.
	mt5List    []market.Instrument
	mt5ByID    map[string]int
	mt5Loading bool
	mt5Err     string // why the last load did not come

	// The search's instrument lists, cached on disk so it works before they
	// come. The fetchers are fields so it can be tested without a network.
	allFetch, perpFetch, othersFetch func(context.Context) ([]market.Ticker, error)
	searchGen                        int // grows as what the search looks through changes
	watchRevision                    *ui.Signal[int]
	popupSignals                     map[popupKey]*ui.Signal[bool]
	uiReaders                        map[any]uiReader
	foldSignal                       *ui.Signal[int]
	found                            foundCache
	dayOpens                         map[string]dayOpen  // Binance's markets' prices as the day began, by symbol
	ext                              map[string]extState // US stocks' pre-market and after-hours prices, by symbol
	sizes                            watchSizes          // the watchlist's turnovers and market caps
	paper                            paperForm           // the live paper trading bar's order being made
	trading                          tradingState
	realTrade                        realTradingState
	autoAccounts                     map[string]*autoAccountState // strategy accounts, keyed by profile ID
	secFeeds                         map[string]*securityFeed     // request.security's bars of other markets and bar sizes, by "symbol interval"
	secRev                           int                          // grows as any of them changes

	searchIdx         int
	searchReveal      bool
	searchShown       searchFilter
	visibleSearchHits []market.Ticker

	// tradesOf is where a footprint's trades come from: false for a market
	// without them. A field, for the tests.
	tradesOf func(sym string) (tradeFeed, bool)
	// derivsOf is where a perpetual's open interest comes from: false for a
	// market without it. A field, for the tests.
	derivsOf func(sym string) (derivSource, bool)
	// liqsOf is where a perpetual's liquidations come from, as derivsOf; liqs
	// are those followed, by market.
	liqsOf func(sym string) (liqSource, bool)
	liqs   map[string]*liqFeed
	// booksOf is where a market's whole order book streams from: false for
	// one without, whose panel polls. A field, for the tests.
	booksOf func(sym string) (bookStreamer, bool)
	// books are the order books streaming, by market: the panel's, and
	// those of the charts showing an order book kind.
	books map[string]*bookFeed

	// The drawings: the tool in hand, what is copied and on which market.
	tool    string
	nextID  int64
	clip    *drawing // what Ctrl+C copied, and on which market
	clipSym string
	// The column's text tools under 文字: their menu.
	textMenu                      bool
	lineMenu, projMenu            bool
	brushMenu, fibMenu, shapeMenu bool // and those under 画笔, 斐波那契回撤 and 矩形
	magnetMenu                    bool // the magnet's: weak, strong, to indicators
	accountMenu                   bool // the Google account's panel
	// The object tree: open.
	treeOpen bool

	// The indicators: the list to add them from and the dialog setting one,
	// with it as it was, for 取消.
	indList    bool
	indQuery   string
	indSeen    string
	indIdx     int
	indReveal  bool
	indFocus   bool
	indPage    string // the dialog's page: indPageFav, a category…; "" until it opens
	indDialog  bool
	indEditing bool
	indEdit    int64
	indBefore  indicator
	indTab     int // the settings dialog's tab: indTabs's place
	stratOpen  bool
	stratMenu  bool
	stratID    int64
	stratRange strategyRangeState // backtest date range and its cached result
	stratPick  *strategyPick      // the trade picked in the report
	scr        screenerState
	mkt        mktState
	ob         orderBookState
	gex        gexState

	// A template or a workspace being named, to keep.
	tplNaming, tplFocus bool
	tplName             string
	wsNaming, wsFocus   bool
	wsName              string

	// A drawing's settings: the dialog, the drawing and its market's
	// drawings as they were, for 取消 and 撤销, the tab, and its points'
	// times as typed.
	drawDialog  bool
	drawEditing bool
	drawEdit    int64
	drawBefore  []drawing
	drawOpened  []drawing // and as the dialog opened, its defaults made plain
	drawTab     int
	ptTimes     map[string]*string

	// The user's scripts: the folder they are in (beside the settings
	// unless set), the words on the chart about them, those OpenBar saved
	// itself, and the editor.
	indDir  string
	notices []notice
	ownSave map[string]bool
	ed      *scriptEditor

	// The settings dialog: open, and the style and the language as they
	// were, for 取消, the 快期 account's and local API's too.
	dialog, editing  bool
	before           style
	oandaBefore      oandaSettings // the OANDA account as the settings opened, for 取消
	beforeTq         [2]string
	ashareBefore     market.AShareSource
	twelveBefore     twelveSettings // the Twelve Data account as the settings opened, for 取消
	twelveCheck      twelveCheck
	beforeAPI        bool
	beforeAPIPort    int
	aiScriptsBefore  bool
	apiPortInput     string
	klineCacheInput  string
	keysBefore       keyBinds
	settingsRevision int

	// The settings dialog's 下单确认 switches are inverted from the stored
	// skip flags; they are written back only when 确认 keeps the settings.
	confirmAll, confirmBuy, confirmSell, confirmClose, confirmStop, confirmCancel bool
	signalHookBefore                                                              bool
	signalWebhookBefore, signalMessageBefore                                      string
	proxyBefore                                                                   proxySettings
	proxyTest                                                                     proxyTest
	mailBefore                                                                    mailSettings
	mailTest                                                                      mailTest
	langBefore                                                                    string
	lang                                                                          language
	page                                                                          int

	upd updates

	// The chart area's tabs: the one shown is a.cells, with set.Layout,
	// set.Active and set.Sync; the others keep their own charts and feeds
	// (see tabs.go). symTab is the tab the symbol search was opened for, -1
	// for the chart itself; opening is while the tabs' charts first ask for
	// their bars.
	tabs    []*tab
	symTab  int
	opening bool

	intra *intraday // the days' minutes, double-clicked open; nil closed
	// menuDrawing is the drawing right-clicked, 0 for none: the menu puts it
	// over or under the others and the candles.
	menuDrawing int64

	// The price alerts: the dialog and its form, the ⊕ by the price axis,
	// each market's last price heard, for telling a crossing, and the
	// last alert's ID.
	alertsOpen bool
	af         alertForm

	// 转到日期: open, the date typed, what is wrong with it, and whether
	// its field takes the focus.
	gotoOpen        bool
	gotoText        string
	gotoErr         string
	gotoFocus       bool
	plus            plusState
	alertPrev       map[string]float64
	indAlertPrev    map[int64]float64
	indAlertSeen    map[int64]bool
	alertBars       map[int64]alertBar
	evaluatedAlerts []priceAlert
	indAlertSeries  map[int64][]*series
	listAlerts      map[int64]*listAlert
	alertID         int64
	webhookHTTP     *http.Client // posts the alerts' webhooks
	openBrowser     func(url string) error
	toFront         func() // brings the main window back over the browser

	// Per-symbol chart notes / trade journal: see notes.go.
	notesOpen  bool
	notesInput string
	notesFocus bool
	noteID     int64

	// The chart's sharing, its market's news and the week's economic
	// calendar: see share.go, news.go and calendar.go.
	sharing shareState
	news    newsState
	cal     calendarState

	// Scripts taken from a link: see script_import.go.
	urlImport scriptImport
	scripts   *scriptFetcher

	// Loopback-only local AI / agent HTTP JSON bridge: see agent_api.go.
	api     *localAPIServer
	apiErr  string
	apiAddr string

	// Strategy → live auto trading: see strategy_live.go. The arm flag is
	// per session only; seen holds the signal ids already mirrored.
	autoTrade           autoTradeRuntime
	autoRuns            []autoTradeRuntime      // additional armed strategies (the primary is autoTrade)
	grid                gridRuntime             // active oscillation grid task; see grid.go
	gridTasks           map[string]*gridRuntime // all grid task runtimes, by task id
	gridTaskConfigs     map[string]gridSettings // persisted draft of every task
	gridTaskOrder       []string                // stable display/poll order of task ids
	activeGridTask      string                  // task the grid settings panel edits
	gridBound           *gridRuntime            // task bound to the current synchronous operation
	gridPollCursor      int                     // round-robin start index so tasks share the global write slot fairly
	gridClose           *gridCloseDraft         // manual close pending confirmation in the grid status panel
	autoOrders          []autoOrderLog          // persisted strategy-mirrored orders, newest first
	autoOrdersLoaded    bool
	autoOrdersErr       string
	autoOrdersReadErr   bool
	autoArchiveDate     string         // selected dated archive, empty = active journal
	autoArchiveOrders   []autoOrderLog // rows loaded from the selected archive
	autoArchiveErr      string         // archive failures warn only; they never block entries
	autoArchiveCalOpen  bool           // the archive date-picker calendar popover is open
	autoArchiveCalMonth time.Time      // first day of the month the calendar shows
	autoHooks           []autoHookLog  // persisted webhook pushes, newest first
	autoHooksLoaded     bool
	autoHooksErr        string
	autoHooksReadErr    bool
	autoHookSeen        map[string]bool // signals already posted, deduped across frame and poll
	autoTab             int             // active tab of the strategy auto-trade dialog
	gridSubTab          int             // 0 settings, 1 running status, 2 task manager, 3 task journal
	gridJournalAll      bool            // show every grid task's rows in the journal tab
	gridJournalShowAll  bool            // task journal: show submitted/cancelled rows too; default only exchange-confirmed fills
	autoShowGrid        bool            // auto-trade records: include oscillation-grid rows; default hides them so strategy records stay readable
	autoAddAccountID    string          // selected API account in the manager's add-strategy pane
	autoAddInterval     string          // interval filter in that pane, "" = all
	autoScrollTop       bool            // scroll the auto-trade dialog body back to the top on the next build (e.g. after adding a strategy)
	autoAlert           string          // last start/save refusal, shown prominently inside the auto-trade dialog
	tradeNotifyOn       bool

	// What leaves the window, main.go's: a desktop notification, text and
	// a PNG put on the clipboard, and files saved where the user picks, name
	// suggested ("" when canceled). The tests keep them in.
	notifyDesktop func(title, body string)
	alertSound    func()
	sendMail      func(m mailSettings, subject, body string) error
	haptic        func() // the tick of a finger held
	penInk        bool   // the pen drew with the tool in hand: fingers only pan
	copyText      func(text string)
	copyImage     func(png []byte) error
	saveImage     func(name string, png []byte) (string, error)
	saveCSV       func(name string, data []byte) (string, error)
	openCSV       func() ([]byte, error) // a strategy's inputs to load, nil for none
	saveXLSX      func(name string, data []byte) (string, error)
	syncer        syncer
}

func newApplication(set settings, file string, bin market.Binance, post func(func())) *application {
	set.AShareSource = set.AShareSource.Normalized()
	set.Adjustment = set.Adjustment.Normalized()
	set.Tabs = tabsOf(set) // settings from before the tabs have the one chart area
	tq := &market.TqSdk{HTTP: bin.HTTP}
	tq.SetLogin(set.TqUser, set.TqPass)
	a := &application{
		bin: bin, yahoo: market.NewYahoo(bin.HTTP), east: market.Eastmoney{HTTP: bin.HTTP, AShareSource: set.AShareSource, Adjustment: set.Adjustment}, tv: market.TVScan{HTTP: bin.HTTP},
		oanda:  market.Oanda{HTTP: bin.HTTP, Token: set.Oanda.Token, Account: set.Oanda.Account, Live: set.Oanda.Live},
		bq:     market.Biquote{HTTP: bin.HTTP},
		twelve: market.TwelveData{HTTP: bin.HTTP, Key: set.TwelveData.key()},
		dps:    market.PSX{HTTP: bin.HTTP},
		dse:    market.DSE{HTTP: bin.HTTP},
		caps:   market.CryptoCap{HTTP: bin.HTTP},
		iss:    market.MOEX{HTTP: bin.HTTP},
		tw:     market.Taiwan{},
		tdw:    market.Tadawul{HTTP: bin.HTTP},
		tq:     tq, post: post, file: file, set: set,
		usFound: map[string][]market.Instrument{}, usNames: map[string]string{}, dayOpens: map[string]dayOpen{}, ext: map[string]extState{},
		zhFound: map[string][]market.Instrument{}, zhNames: map[string]string{},
		us: stockDir{file: "us-symbols.txt", parse: market.ParseUSList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.USList(ctx, bin.HTTP) }},
		nse: stockDir{file: "nse-symbols.csv", parse: market.ParseNSEList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.NSEList(ctx, bin.HTTP) }},
		psx: stockDir{file: "psx-symbols.json", parse: market.ParsePSXList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.PSXList(ctx, bin.HTTP) }},
		moex: stockDir{file: "moex-symbols.json", parse: market.ParseMOEXList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.MOEXList(ctx, bin.HTTP) }},
		taiwan: stockDir{file: "taiwan-symbols.json", parse: market.ParseTaiwanList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.TaiwanList(ctx, bin.HTTP) }, known: market.TaiwanKnown},
		saudi: stockDir{file: "tadawul-symbols.json", parse: market.ParseTadawulList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.TadawulList(ctx, bin.HTTP) }},
		bqFetch:        func(ctx context.Context) ([]byte, error) { return market.BiquoteList(ctx, bin.HTTP) },
		spawn:          func(f func()) { go f() },
		infos:          map[string]market.Symbol{},
		quotes:         map[string]market.Ticker{},
		ptTimes:        map[string]*string{},
		feeds:          map[string]*sharedFeed{},
		nextID:         maxDrawingID(set.Drawings, set.Alerts),
		alertID:        maxAlertID(set.Alerts),
		noteID:         maxNoteID(set.Notes),
		alertPrev:      map[string]float64{},
		liqs:           map[string]*liqFeed{},
		indAlertPrev:   map[int64]float64{},
		indAlertSeen:   map[int64]bool{},
		alertBars:      map[int64]alertBar{},
		indAlertSeries: map[int64][]*series{},
		webhookHTTP:    &http.Client{Timeout: 15 * time.Second},
		openBrowser:    func(string) error { return errors.New("no browser") },
		scripts:        newScriptFetcher(),
		news:           newsState{HTTP: bin.HTTP, URL: yahooNewsURL},
		cal:            calendarState{HTTP: bin.HTTP, URL: calendarURL},
		notifyDesktop:  func(string, string) {},
		alertSound:     func() {},
		sendMail:       func(mailSettings, string, string) error { return nil },
		copyText:       func(string) {},
		copyImage:      func([]byte) error { return errors.New("no clipboard") },
		saveImage:      func(string, []byte) (string, error) { return "", nil },
		saveCSV:        func(string, []byte) (string, error) { return "", nil },
		openCSV:        func() ([]byte, error) { return nil, nil },
		saveXLSX:       func(string, []byte) (string, error) { return "", nil },
		icons: newIcons("", func(ctx context.Context, kept map[string]string) (map[string]string, error) {
			return market.CoinIcons(ctx, bin.HTTP, kept)
		}, bin.Icon),
		lang:   ownLanguage(),
		mobile: onDevice,
		haptic: func() {},
	}
	// Read the clients at call time: tests and proxies can replace them after
	// the application is built.
	a.icons.gate = market.Gate{HTTP: bin.HTTP}.Info
	a.allFetch = func(ctx context.Context) ([]market.Ticker, error) { return a.bin.Tickers(ctx) }
	a.oandaFetch = func(ctx context.Context) ([]byte, error) { return market.OandaList(ctx, bin.HTTP, a.oanda) }
	a.perpFetch = func(ctx context.Context) ([]market.Ticker, error) {
		return market.Exchanges[0].Perp(a.bin.HTTP).Tickers(ctx)
	}
	a.othersFetch = func(ctx context.Context) ([]market.Ticker, error) { return fetchOtherTickers(ctx, a.bin.HTTP) }
	a.tradesOf = func(sym string) (tradeFeed, bool) {
		tf, ok := a.feedOf(sym).(tradeFeed)
		return tf, ok
	}
	a.derivsOf = func(sym string) (derivSource, bool) {
		if !supportsPerpDerivatives(sym) {
			return nil, false
		}
		src, ok := a.feedOf(sym).(derivSource)
		return src, ok
	}
	a.liqsOf = func(sym string) (liqSource, bool) {
		if !supportsPerpDerivatives(sym) {
			return nil, false
		}
		src, ok := a.feedOf(sym).(liqSource)
		return src, ok
	}
	a.booksOf = func(sym string) (bookStreamer, bool) {
		bs, ok := a.feedOf(sym).(bookStreamer)
		return bs, ok
	}
	a.books = map[string]*bookFeed{}
	for _, ts := range set.Tabs {
		t := &tab{tabSettings: ts}
		if len(ts.Charts) == 0 { // a tab the file left empty
			t.Charts = []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}}
		}
		for _, cs := range t.Charts {
			t.cells = append(t.cells, newCell(cloneChart(cs), set.Chart))
		}
		a.tabs = append(a.tabs, t)
	}
	cells := a.tabs[set.Tab].cells
	a.chartWindow = &chartWindow{cells: cells, active: min(max(set.Active, 0), len(cells)-1), maxed: -1}
	a.windows, a.front = []*chartWindow{a.chartWindow}, a.chartWindow
	for _, ws := range set.Windows {
		var cells []*cell
		for _, cs := range ws.Charts {
			cells = append(cells, newCell(cloneChart(cs), set.Chart))
		}
		a.windows = append(a.windows, windowFrom(ws, cells))
	}
	a.symTab = -1
	a.cell = a.activeCell()
	a.syncer.http, a.syncer.google = &http.Client{Timeout: time.Minute}, googleLive
	a.restoreAutoRuns()
	a.armGridAfterRestore()
	a.post = func(fn func()) { post(func() { a.in(a.mainWindow(), fn); a.publishUI() }) }
	return a
}

// maxDrawingID is the newest drawing's ID, that of a deleted line an alert
// still names too, for no new drawing to take its place.
func maxDrawingID(all map[string][]drawing, alerts []priceAlert) (id int64) {
	for _, al := range alerts {
		id = max(id, al.Drawing)
	}
	for _, ds := range all {
		for _, d := range ds {
			id = max(id, d.ID)
		}
	}
	return id
}

func (a *application) start() {
	a.startKlineCache()
	// A day-old price step is still right. Load them before the charts and
	// the quotes start so neither asks the exchange for symbols we know.
	if refresh := a.loadSymbolInfoCache(); len(refresh) > 0 {
		a.spawn(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			a.lookup(ctx, refresh)
		})
	}
	// Load the tab on screen first. The other tabs' charts wait until it has
	// its first bars: opening sixteen charts at once crowds the connection and
	// holds back the four the user is actually looking at. A tab still loads
	// the moment it is shown, through keepTabFed.
	a.opening = true
	if a.set.Tab >= 0 && a.set.Tab < len(a.tabs) {
		a.openTab(a.tabs[a.set.Tab])
	}
	for _, w := range a.windows[1:] {
		a.in(w, func() {
			for _, c := range a.cells[:a.shownCells()] {
				a.on(c, func() { a.open(c.symbol, c.interval) })
			}
		})
		a.showWindow(w)
	}
	a.opening = false
	a.syncPanels()
	a.openHiddenTabs()
	a.watchQuotes()
	a.loadAll()
	a.loadPerps()
	a.loadExchanges()
	a.loadStocks()
	a.loadOanda()
	a.loadBiquote()
	a.loadExness()
	a.loadIcons(false)
	a.spawn(a.syncClock)
	a.spawn(a.watchListAlerts)
	a.watchUpdates()
	a.watchScripts()
	a.watchSync()
	a.resumeRealTradingProtection()
	// Opt-in only: re-arm the runs saved as live, after charts and account
	// polls are wired. Post it so the first frame shows their restored state.
	a.post(a.autoStartRuns)
	if a.set.LocalAPI {
		a.syncLocalAPI()
	}
}

// openTab asks for the bars of a tab's charts, the tabs not shown too: they
// follow their markets while another shows.
func (a *application) openTab(t *tab) {
	for _, c := range t.cells[:min(len(t.cells), layoutCells(t.Layout))] {
		if c.symbol == "" { // a blank tab, its market not chosen yet
			continue
		}
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
}

// hiddenTabDelay staggers the startup feeds of the tabs behind the one on
// screen, letting the visible charts ask for their bars first.
var hiddenTabDelay = 150 * time.Millisecond

// openHiddenTabs feeds the tabs that were not on screen at startup, a little
// apart, so their requests do not crowd out the tab the user sees first. Each
// chart is checked when its turn comes: a tab the user has since switched to
// is already fed by keepTabFed, and a chart whose market changed is left to
// whatever the user did with it.
func (a *application) openHiddenTabs() {
	shown := a.set.Tab
	var pending []*cell
	for i, t := range a.tabs {
		if i == shown {
			continue
		}
		for _, c := range t.cells[:min(len(t.cells), layoutCells(t.Layout))] {
			if c.symbol != "" && c.share == nil {
				pending = append(pending, c)
			}
		}
	}
	for i, c := range pending {
		a.spawn(func() {
			// Stagger by a fraction of a second per chart, after the shown
			// tab's first request has had time to go out.
			time.Sleep(time.Duration(i+1) * hiddenTabDelay)
			a.post(func() {
				if c.share != nil || c.symbol == "" {
					return // the user got here first
				}
				a.on(c, func() { a.open(c.symbol, c.interval) })
			})
		})
	}
}

// shutdown cancels background scans, compare streams, order book polling, and the local API server when the window closes.
func (a *application) shutdown() {
	saveSettings(a.file, a.current()) // the charts' zoom and right margin are not saved as they change
	if a.stopKlineCache != nil {
		a.stopKlineCache()
	}
	for _, cl := range a.allCells() {
		a.on(cl, a.park)
	}
	for sym, f := range a.books {
		f.stop()
		delete(a.books, sym)
	}
	for sym, f := range a.liqs {
		f.stop()
		delete(a.liqs, sym)
	}
	if a.stopWatch != nil {
		a.stopWatch()
		a.stopWatch = nil
	}
	a.closeScreener()
	a.stopOrderBook()
	a.stopGEX()
	a.stopLocalAPI()
	a.stopTrading()
	a.shutdownRealTrading()
}

// refreshQuoteContext follows the markets whose session opens or extended prices are shown.
func (a *application) refreshQuoteContext() {
	if a.chartWindow != a.mainWindow() {
		a.in(a.mainWindow(), a.refreshQuoteContext)
		return
	}
	sym := a.activeCell().symbol
	syms := append(append(a.watchedSymbols(), sym), a.tabSymbols()...)
	day := a.dayStart(time.Now())
	maps.DeleteFunc(a.dayOpens, func(_ string, o dayOpen) bool { return o.day != day })
	a.askDayOpens(syms)
	a.askExtended()
	a.askSizes()
	const extLimit = 128
	if len(a.ext) > extLimit {
		keep := make(map[string]bool, len(syms))
		for _, s := range syms {
			keep[s] = true
		}
		for _, c := range a.allCells() {
			keep[c.symbol] = true
		}
		maps.DeleteFunc(a.ext, func(s string, _ extState) bool { return !keep[s] })
	}
}

// save writes the settings, the charts' as they are. While the settings
// dialog is open the chart is saved as it was: what the dialog shows is
// 确认's to keep.
func (a *application) save() {
	a.syncKlinePolicy()
	a.syncIndicatorAlerts()
	if a.chartContext != nil {
		a.refreshQuoteContext()
		a.in(a.mainWindow(), func() { a.on(a.activeCell(), a.strategySignalHook) })
		a.syncBooks()
		a.syncLiqs()
		a.syncPanels()
		for _, cl := range a.windowCells() {
			if cl.chartEl.Valid() {
				a.on(cl, a.syncChart)
				cl.legendRevision.Set(cl.legendRevision.Peek() + 1)
				cl.repaintData()
			}
		}
	}
	defer a.publishUI()
	a.refreshWatch()
	if err := saveSettings(a.file, a.current()); err != nil {
		a.saveErr = err.Error()
		if !a.saveRetry {
			a.saveRetry = true
			a.spawn(func() {
				time.Sleep(5 * time.Second)
				a.post(func() {
					a.saveRetry = false
					if a.saveErr != "" {
						a.save()
					}
				})
			})
		}
		return
	}
	a.saveErr = ""
	a.pushSoon()
}

// current are the settings to keep, the charts' as they are.
func (a *application) current() (s settings) {
	if a.chartWindow != a.mainWindow() { // the settings' own fields are the main window's
		a.in(a.mainWindow(), func() { s = a.current() })
		return s
	}
	if a.opening {
		return a.set
	}
	a.set.Windows = nil
	for _, w := range a.windows[1:] {
		a.set.Windows = append(a.set.Windows, a.savedWindow(w))
	}
	a.set.Charts = make([]chartSettings, len(a.cells))
	for i, c := range a.cells {
		a.set.Charts[i] = c.saved()
	}
	a.set.Active = a.active
	a.captureTab()
	a.captureAutoRuns()
	a.rememberRealStops()
	a.rememberRealSize()
	s = a.set
	if a.editing {
		s.Chart = a.before
		s.AShareSource = a.ashareBefore
		s.AIScripts = a.aiScriptsBefore
		s.Proxy, s.Mail = a.proxyBefore, a.mailBefore
	}
	if i := slices.Index(a.windows, a.front) - 1; a.indEditing && i >= 0 {
		s.Windows = slices.Clone(s.Windows)
		s.Windows[i].Charts = a.chartsBeforeEdit(s.Windows[i].Charts, s.Windows[i].Active)
	} else if a.indEditing {
		s.Charts = a.chartsBeforeEdit(s.Charts, s.Active)
		s.Tabs = slices.Clone(s.Tabs)
		s.Tabs[s.Tab].Charts = s.Charts
	}
	if a.drawEditing {
		s.Drawings = maps.Clone(s.Drawings)
		s.Drawings[a.front.cells[a.front.active].symbol] = cloneDrawings(a.drawBefore)
	}
	return s
}

// chartsBeforeEdit is charts with the indicator being edited, on the chart
// active, as it was before.
func (a *application) chartsBeforeEdit(charts []chartSettings, active int) []chartSettings {
	charts = slices.Clone(charts)
	inds := slices.Clone(charts[active].Indicators)
	for i, ind := range inds {
		if ind.ID == a.indEdit {
			inds[i] = cloneIndicator(a.indBefore)
			break
		}
	}
	charts[active].Indicators = inds
	return charts
}

// open shows sym in bars of iv, keeping the chart's own zoom; the bars come
// from the feed another cell has for them, if one does.
func (a *application) open(sym, iv string) {
	switch {
	case a.hasBarsOf(sym, iv):
	case market.DaysOnly(sym):
		iv = "1d"
	case market.IsCryptoCap(sym):
		iv = "5m"
	default: // a market without seconds' bars shows minutes'
		iv = "1m"
	}
	// A replay of the market left, or come to, is followed or let go of.
	defer a.syncReplays()
	a.park()
	a.ctx, a.stop = context.WithCancel(context.Background())
	if sym != a.symbol { // undo stays with the market it was done on
		a.undo, a.redo, a.lastEdit = nil, nil, ""
	}
	a.followHome()
	offset := a.home()
	// The room on the right stays for the next market, and for a chart with no
	// bars yet, as one the settings file brought back.
	if sym != a.symbol || len(a.bars) == 0 {
		offset = a.margin()
	}
	var replay replayState // a replay is of the market it cut, kept to another bar size of it
	if sym == a.symbol && iv != a.interval && a.replay.active && a.replay.lead == nil {
		replay = a.carriedReplay(iv)
	}
	a.awayZoom = a.ownZoom()
	a.view.spacing = a.awayZoom
	a.symbol, a.interval = sym, iv
	a.bars, a.loading, a.older, a.atStart, a.err, a.stream, a.drag = nil, true, false, false, "", connecting, dragNone
	a.markBarsChanged(0) // local incremental-bar revision tracking
	// Keep the author's carried replay across timeframe changes while
	// preserving the local bar revision bump above.
	a.replay, a.ruler, a.glide = replay, ruler{}, glide{}
	// Held, the axis is fixed with no range yet: the first frame with bars gives it.
	a.scale = prices{manual: a.set.Chart.HoldScale}
	clear(a.paneViews)
	a.sel, a.creating = 0, nil
	a.olderFailed, a.olderFails = time.Time{}, 0
	a.resetPineHistory()
	a.pendingFit, a.gotoAt = "", 0
	a.view.offset = offset
	beforeCompares := len(a.compares)
	a.compares = slices.DeleteFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
	if beforeCompares > 0 && len(a.compares) == 0 {
		a.restoreCompareScale()
	}
	if !a.opening { // starting up: the settings on disk are already this
		a.save()
	}
	a.loadCompares()
	if a.trades() {
		a.syncOrderBook()
		a.syncGEX()
	}
	key := a.feedKey(sym, iv)
	cacheDeleted := false
	var cacheGroup uint64
	if a.icons.dir != "" {
		source, kind, profile := a.klineProfile(sym)
		cacheKey := klineCacheKey{Source: source, Market: kind, Symbol: sym, Interval: intradayOf(iv), Profile: profile}
		root := filepath.Join(a.icons.dir, "klines")
		cacheDeleted = a.klines.wasCached(cacheKey, root) && !a.klines.has(cacheKey, root)
		cacheGroup = a.klines.ticket(cacheKey.group()).Group
		if existing := a.feeds[key]; existing != nil && existing.cacheGroup != cacheGroup {
			cacheDeleted = true
		}
	}
	if !cacheDeleted && a.joinFeed(key) {
		if a.share.preview && a.replay.restoring() { // cut once the live bars come, as for its own feed
			a.bars, a.loading = nil, true
		} else {
			a.resumeReplay()
		}
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	f := &sharedFeed{key: key, stop: stop, cells: []*cell{a.cell}, cacheGroup: cacheGroup}
	a.feeds[key], a.share = f, f
	feed := a.barFeed(sym)
	_, known := a.infos[sym]
	a.spawn(func() { a.feed(ctx, f, feed, sym, iv, !known) })
	if fu, ok := a.barFeedOf(sym).(market.Funder); ok && market.IsPerp(sym) {
		a.spawn(func() { a.followFunding(ctx, f, fu, sym) })
	}
}

// park stops the cell's requests: what is on its way, and its feed unless
// another cell takes it. The cell keeps its market, for showing it again.
func (a *application) park() {
	a.gen++ // Discard callbacks already posted by the old subscriptions.
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
	a.stopCompares()
	a.stopLiqMap()
	a.stopDerivs()
	if a.fp != nil {
		a.saveFootprint(a.fp)
		a.fp.stop()
		a.fp = nil
	}
	if a.sp != nil {
		a.sp.stop()
		a.sp = nil
	}
	a.leaveFeed()
}

// followFunding asks for the perpetual's mark price and funding every half
// minute while it is on a chart.
func (a *application) followFunding(ctx context.Context, f *sharedFeed, perp market.Funder, sym string) {
	var hours float64 // how many hours apart it settles, where the exchange tells it
	if fh, ok := perp.(interface {
		FundingHours(context.Context, string) (float64, error)
	}); ok {
		hours, _ = fh.FundingHours(ctx, sym)
	}
	for {
		got, err := perp.Funding(ctx, sym)
		got.Hours = hours
		if err == nil {
			a.postStream(sym, nil, func() {
				a.each(f, func() { a.funding, a.fundingOf = got, sym })
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// Startup asks the venue for a short first page so the chart appears quickly,
// then fills older bars from the local K-line cache and background pages.
// firstPageBars stays at the author's 300 because the new cache/replay path
// assumes a short first page; the local olderLookahead below still keeps a
// generous reserve of history ahead of the view as it approaches the edge.
const (
	firstPageBars = 300
	fullPageBars  = 1000
	// olderReserve is the fewest bars of history kept ahead of the view's
	// left edge: the previous page is fetched before panning or zooming can
	// reach the first bar loaded. olderMaxAhead bounds that reserve when the
	// chart is zoomed so far out that a screen holds thousands of bars, so a
	// single gesture cannot start an unbounded chain of page requests.
	olderReserve  = 400
	olderMaxAhead = 3000
)

// olderLookahead is how close the view's left edge must come to the first
// loaded bar before the page before it is fetched. It grows with the bars in
// sight: zoomed out, a whole screen of history is kept in reserve, so that
// pulling the chart right or zooming out never runs into the start of the
// loaded data while the page is still on its way.
func (a *application) olderLookahead() int {
	if a.plotW <= 0 || a.view.spacing <= 0 {
		return olderReserve
	}
	visible := int(math.Ceil(float64(a.plotW / a.view.spacing)))
	return min(olderMaxAhead, max(olderReserve, visible))
}

// feed loads the newest page, then follows the live bar, reconnecting with a
// growing pause and filling in what it missed meanwhile, for the cells f
// feeds. A first page that does not come ends it, and the next cell to
// show the market starts another.
func (a *application) feed(ctx context.Context, f *sharedFeed, feed market.Feed, sym, iv string, needInfo bool) {
	if needInfo {
		go a.lookup(ctx, []string{sym})
	}
	previewed := false
	bars, err := initialKlines(ctx, feed, sym, iv, firstPageBars, func(cached []market.Bar) {
		previewed = true
		a.postStream(sym, nil, func() {
			f.preview = true
			page := &feedPage{bars: cached}
			a.each(f, func() {
				a.feedPage = page
				if a.replay.restoring() { // its cut waits for the live bars: the cached go past it
					return
				}
				a.bars, a.loading, a.atStart = page.bars, false, len(cached) < firstPageBars
				a.historyChanged()
			})
		})
	})
	if ctx.Err() != nil {
		return
	}
	// more has the older bars asked for again after a page that came in part:
	// its fewer bars are not the market's first.
	more := func(err error) {
		if err != nil {
			a.each(f, func() { a.atStart = false })
		}
	}
	initialBars, initialErr := bars, err
	a.postStream(sym, nil, func() {
		if previewed && initialErr != nil && len(initialBars) == 0 {
			a.each(f, func() { a.stream = reconnecting })
			return
		}
		if initialErr != nil && len(initialBars) == 0 && a.feeds[f.key] == f {
			delete(a.feeds, f.key)
		}
		if previewed {
			a.refreshPreview(f, initialBars, sym, iv)
			more(initialErr)
			return
		}
		page := &feedPage{bars: slices.Clone(initialBars)}
		a.each(f, func() {
			a.loading = false
			if initialErr != nil {
				a.err = shorten(errText(initialErr), 160)
				if len(initialBars) == 0 {
					return
				}
			}
			a.feedPage, a.bars, a.atStart = page, page.bars, initialErr == nil && len(initialBars) < firstPageBars
			a.resumeReplay()
			a.historyChanged()
			if initialErr == nil && a.trades() {
				a.strategySignalHook()
			}
		})
		if initialErr == nil {
			a.seedIndicatorAlerts(sym, iv, initialBars)
		}
	})
	if err != nil && !previewed && len(bars) == 0 {
		return
	}
	for wait := time.Second; previewed && len(bars) == 0; wait = min(wait*2, 30*time.Second) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		bars, err = initialKlines(ctx, feed, sym, iv, firstPageBars, nil)
		if ctx.Err() != nil {
			return
		}
		if len(bars) > 0 {
			got, err := bars, err
			a.postStream(sym, nil, func() {
				a.refreshPreview(f, got, sym, iv)
				more(err)
			})
		}
	}
	pause := time.Second
	for {
		heard := false
		feed.Stream(ctx, sym, iv, func(bar market.Bar, closed bool, _ int64) {
			heard = true
			a.postStream(sym, nil, func() {
				a.receiveBars(f, []market.Bar{bar}, false)
				var liveBars []market.Bar
				a.each(f, func() {
					a.stream = live
					if a.trades() {
						a.strategySignalHook()
					}
					liveBars = a.live()
				})
				// Refresh once, after a.each has restored the embedded cell.
				// Doing it inside a.each ran every UI reader while a.cell was
				// a hidden tab, which made the market detail show that tab's
				// price; it also repeated the whole UI refresh for every
				// chart sharing the feed.
				if q, ok := a.quotes[sym]; ok && len(liveBars) > 0 &&
					bar.T == liveBars[len(liveBars)-1].T && a.fresherThanQuoteOf(sym, iv, bar) {
					q.Last = bar.C
					a.quotes[sym] = q
					a.refreshWatch()
				}
				if a.barPricesAreQuotes(sym, iv) {
					a.onPrice(sym, bar.C)
				}
				if len(liveBars) > 0 {
					a.checkIndicatorAlerts(sym, iv, liveBars, closed)
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		if heard {
			pause = time.Second
		}
		a.postStream(sym, nil, func() {
			a.each(f, func() { a.stream = reconnecting })
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
		got, err := initialKlines(ctx, feed, sym, iv, fullPageBars, nil)
		if len(got) > 0 {
			a.postStream(sym, nil, func() {
				a.receiveBars(f, got, true)
				more(err)
			})
		}
	}
}

func (a *application) refreshPreview(f *sharedFeed, bars []market.Bar, sym, iv string) {
	if len(bars) == 0 {
		return
	}
	a.each(f, func() {
		if a.feedPage != nil && revisedKlines(a.feedPage.bars, bars) { // the cached are of another adjustment
			a.feedPage.bars = nil
		}
	})
	a.receiveBars(f, bars, true)
	f.preview = false
	a.each(f, func() {
		a.err, a.loading = "", false
		a.historyChanged()
		if a.trades() {
			at := a.autoState()
			live, _ := a.displayBarsOf(a.live())
			closed, _, _ := a.closedBarTimesOf(live)
			at.SignalT = max(at.SignalT, closed)
		}
	})
	for _, run := range a.allAutoRuns() {
		if !run.On {
			continue
		}
		cl := a.autoRunCell(run)
		if cl == nil || cl.share != f {
			continue
		}
		a.expireAutoQueue(run, lang.T("策略数据已重新同步，等待中的信号未下单"))
		closed, _, ok := a.runBarTimes(run)
		run.resync = !ok
		if ok {
			run.LastBarT = max(run.LastBarT, closed)
		}
	}
	a.seedIndicatorAlerts(sym, iv, bars)
}

// receiveBars merges each feed-owned page once. A cell that loaded an older
// page has a different start, and a replay displays its own cut of the page.
func (a *application) receiveBars(f *sharedFeed, got []market.Bar, refetch bool) {
	var bricks map[*cell]int
	if a.set.Chart.Type == "renko" {
		for _, c := range f.cells {
			if c.view.offset < 0 && !c.replay.active && (c.feedPage != nil || refetch) {
				if bricks == nil {
					bricks = make(map[*cell]int)
				}
				a.on(c, func() { before, _ := a.displayBars(); bricks[c] = len(before) })
			}
		}
	}
	pageSize := fullPageBars
	if f.preview {
		pageSize = firstPageBars
	}
	f.revision++
	reset := false
	defer func() {
		if reset { // a replay ended by the refetch: the charts following it, or one that followed, sync again
			a.inEachWindow(a.syncReplays)
		}
	}()
	for _, c := range f.cells {
		a.on(c, func() {
			p := c.feedPage
			if p == nil && !refetch {
				a.addBars(got)
			} else {
				if p == nil {
					p = &feedPage{bars: c.live()}
					c.feedPage = p
				}
				p.update(f.revision, got, refetch)
				switch {
				case c.replay.ahead != nil: // the replay's own bars are far back
					c.replay.ahead = p.bars
				case p.reset && c.replay.restoring(): // a timeframe switched to in a replay
					c.replay.full, c.atStart = p.bars, len(got) < pageSize
					a.restoreReplay()
				case p.reset:
					reset = reset || c.replay.active
					c.replay, c.glide = replayState{}, glide{}
					c.bars, c.atStart, c.view.offset = p.bars, len(got) < pageSize, a.margin()
				case c.replay.active:
					c.replay.full = p.bars
					a.restoreReplay()
				default:
					c.bars = p.bars
					a.scrollAfterMerge(p.added, bricks[c])
				}
			}
			if a.set.Chart.Type == "renko" && c.view.offset < 0 && !slices.Contains(a.windowCells(), c) {
				c.dispCache = displayBarCache{}
			}
		})
	}
}

// addBars merges bars from the stream or a refetch. Looking at the past, the
// view stays put; looking at the newest bar, it follows new ones. In a
// replay they go behind the cut, shown once it ends.
func (a *application) addBars(got []market.Bar) {
	if a.replay.ahead != nil {
		a.replay.ahead, _ = merge(a.replay.ahead, got)
		return
	}
	if a.replay.active {
		a.replay.full, _ = merge(a.replay.full, got)
		a.restoreReplay()
		return
	}
	renkoScrolled := a.view.offset < 0 && a.set.Chart.Type == "renko"
	beforeN := 0
	if renkoScrolled {
		beforeBars, _ := a.displayBars()
		beforeN = len(beforeBars)
	}
	var added int
	a.bars, added = merge(a.bars, got)
	a.scrollAfterMerge(added, beforeN)
}

func (a *application) scrollAfterMerge(added, beforeN int) {
	if a.view.offset < 0 {
		if a.set.Chart.Type == "renko" {
			if beforeN > 0 {
				afterBars, _ := a.displayBars()
				added = len(afterBars) - beforeN
			} else {
				added = 0
			}
		}
		a.view.offset -= float32(added)
	}
}

// manualScale fixes the price axis at the prices on screen, for scaling or
// moving them by hand; false before a frame has shown any.
func (a *application) manualScale() bool { return holdPrices(&a.scale, a.shown) }

// holdPrices fixes sc, unless set by hand already, at shown, the prices on
// screen; false before a frame has shown any.
func holdPrices(sc *prices, shown prices) bool {
	if !sc.manual {
		if shown.hi <= shown.lo {
			return false
		}
		*sc = prices{manual: true, lo: shown.lo, hi: shown.hi}
	}
	return true
}

// olderPause is how long a page that did not come is not asked for again
// (overridable in tests).
var olderPause = 5 * time.Second

// loadOlder fetches the page before the first bar once the view nears it, or
// while something on the chart needs it.
func (a *application) loadOlder() {
	a.loadOlderCompares()
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.loading || a.older || a.atStart || a.plotW <= 0 || time.Since(a.olderFailed) < olderPause {
		return
	}
	v := a.view
	a.clampView(&v, a.plotW, n)
	if from, _ := v.span(a.plotW, n); from > a.olderLookahead() && !a.wantsOlder() {
		return
	}
	a.older = true
	c, ctx, gen, sym, iv, end, feed := a.cell, a.ctx, a.gen, a.symbol, a.interval, a.bars[0].T-1, a.barFeed(a.symbol)
	a.spawn(func() {
		got, err := feed.Klines(ctx, sym, iv, end, fullPageBars)
		a.postStream(sym, c, func() {
			if gen != c.gen {
				return
			}
			a.on(c, func() {
				if bars := a.loaded(); len(bars) == 0 || bars[0].T != end+1 {
					a.older = false
					a.restoreReplay()
					a.historyChanged()
					return
				}
				a.olderCame(got, err)

			})
		})
	})
}

// olderCame puts the page before the first bar in front of it, a replay's cut
// moving along.
func (a *application) olderCame(got []market.Bar, err error) {
	a.older = false
	if err == nil || len(got) > 0 {
		defer a.historyChanged()
	}
	defer a.restoreReplay() // one that waited for the page
	if err != nil {
		a.olderFailed = time.Now()
		a.olderFails++
		a.retryOlder()
		if len(got) == 0 {
			return
		}
	} else {
		a.olderFails = 0
	}
	a.atStart = err == nil && len(got) < fullPageBars
	if bars := a.loaded(); len(bars) > 0 {
		got = got[:sort.Search(len(got), func(i int) bool { return got[i].T >= bars[0].T })]
	}
	if len(got) == 0 { // a full page of bars already here is no older one, and would be asked for again without end
		a.atStart = err == nil
		return
	}
	var edgeT int64
	pinRenko := a.set.Chart.Type == "renko" && a.view.offset < 0 && len(a.bars) > 0
	if pinRenko {
		if before, _ := a.displayBars(); len(before) > 0 {
			v := a.view
			if a.plotW > 0 {
				a.clampView(&v, a.plotW, len(before))
			}
			edgeT = timeAt(before, v.right(len(before)), a.intervalMs())
		} else {
			pinRenko = false
		}
	}
	if r := &a.replay; r.active {
		r.full = slices.Concat(got, r.full)
		r.cut += len(got)
	}
	if !a.replay.active || len(a.bars) > 0 { // a replay not reached back to yet shows none
		a.bars = slices.Concat(got, a.bars)
	}
	if a.share != nil && a.replay.ahead == nil {
		a.feedPage = &feedPage{bars: a.live()}
	}
	if pinRenko {
		if after, _ := a.displayBars(); len(after) > 0 {
			a.view.offset = indexAt(after, edgeT, a.intervalMs()) - float32(len(after)-1)
			if a.plotW > 0 {
				a.clampView(&a.view, a.plotW, len(after))
			}
		}
	}
}

// watchQuotes follows the watchlist's prices and those alerts watch,
// restarting when they change: Binance's pairs on its stream, futures and
// stocks from Yahoo.
func (a *application) watchQuotes() {
	if a.stopWatch != nil {
		a.stopWatch()
	}
	ctx, stop := context.WithCancel(context.Background())
	a.stopWatch = stop
	list := a.quotedSymbols()
	if len(list) == 0 {
		return
	}
	var missing []string
	for _, s := range list {
		if _, ok := a.infos[s]; !ok {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		a.spawn(func() { a.lookup(ctx, missing) })
	}
	for _, group := range a.feedGroups(list) {
		feed := a.feedOf(group[0])
		a.spawn(func() { a.follow(ctx, feed, group) })
	}
}

// follow passes on the quotes of list at most twice a second, each time
// all that came in since, reconnecting with
// a growing pause until ctx ends.
// Timers for quote batching and search debouncing (overridable in tests).
var (
	followFlushDelay = 500 * time.Millisecond
	searchUSDelay    = 200 * time.Millisecond
	searchZhDelay    = 150 * time.Millisecond
)

func (a *application) follow(ctx context.Context, feed market.Feed, list []string) {
	var mu sync.Mutex
	pending := map[string]market.Ticker{}
	var timer *time.Timer
	send := func() {
		mu.Lock()
		batch := pending
		pending, timer = map[string]market.Ticker{}, nil
		mu.Unlock()
		if len(batch) > 0 {
			a.post(func() {
				if ctx.Err() != nil {
					return
				}
				maps.Copy(a.quotes, batch)
				a.refreshWatch()
				for _, t := range batch {
					a.onPrice(t.Symbol, t.Last)
				}
			})
		}
	}
	pause := time.Second
	for {
		heard := false
		feed.Watch(ctx, list, func(t market.Ticker) {
			heard = true
			mu.Lock()
			pending[t.Symbol] = t
			if timer == nil {
				timer = time.AfterFunc(followFlushDelay, send)
			}
			mu.Unlock()
		})
		if heard {
			pause = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
	}
}

// findings are what the search shows for query: Binance's pairs, the
// futures and the US stocks. Asked every frame, it searches once a query.
func (a *application) findings(query string, limit int) []market.Ticker {
	hits := a.foundFor(query).hits
	return hits[:min(len(hits), limit)]
}

// taiwanNamed is 1 for a Taiwan share by the name name, else 0.
func (a *application) taiwanNamed(sym, name string) int {
	if i, ok := a.taiwan.byID[sym]; ok && a.taiwan.list[i].Name == name {
		return 1
	}
	return 0
}

// foundFor is what the search finds for query, all of it best first and by
// section, searched once a query.
func (a *application) foundFor(query string) *foundCache {
	typed := strings.TrimSpace(query)
	q := market.Simplified(typed) // as the names are looked through
	f := &a.found
	var watch []string
	if q == "" {
		watch = a.watchedSymbols()
	}
	if !f.done || f.q != typed || f.gen != a.searchGen || !slices.Equal(f.watch, watch) {
		pairs := slices.Concat(a.all, a.perps, a.others)
		if q == "" {
			hits := browseHits(pairs, watch, a.oandaList, a.bqList, a.exnessList, a.mt5List)
			*f = foundCache{done: true, gen: a.searchGen, watch: slices.Clone(watch), hits: hits, groups: groupHits(hits, a.oandaKinds, a.bqKinds)}
			return f
		}
		local := localMarkets
		if in, ok := market.CnContract(q); ok { // a month of China's futures: au2606
			local = slices.Concat(local, []market.Instrument{in})
		}
		if in, ok := market.B3Share(q); ok { // a B3 ticker: petr4
			local = slices.Concat(local, []market.Instrument{in})
		}
		if in, ok := market.EuShare(q); ok { // a European ticker: sap.de, XETR:SAP
			in.Alias = q // found by the ticker as it was written
			local = slices.Concat(local, []market.Instrument{in})
		}
		hits := searchAll(q, pairs, slices.Concat(local, a.oandaList, a.bqList, a.exnessList, a.mt5List, a.history().Markets(), a.taiwan.list, a.nse.list, a.psx.list, a.moex.list, a.saudi.list, market.Dhaka), a.stocksFor(q), a.zhFound[q], math.MaxInt)
		if typed != q { // 台積電, as Taipei lists it, before New York's
			slices.SortStableFunc(hits, func(x, y market.Ticker) int { return a.taiwanNamed(y.Symbol, typed) - a.taiwanNamed(x.Symbol, typed) })
		}
		*f = foundCache{done: true, q: typed, gen: a.searchGen, hits: hits, groups: groupHits(hits, a.oandaKinds, a.bqKinds)}
	}
	return f
}

// stocksFor is the stocks the search looks through: Nasdaq's list, or
// until it is in, the popular ones and what Yahoo found for q; and the
// shares and funds of other exchanges found for q (Europe's, Tokyo's).
func (a *application) stocksFor(q string) []market.Instrument {
	if a.us.list != nil {
		abroad := slices.DeleteFunc(slices.Clone(a.usFound[q]), func(in market.Instrument) bool { return market.IsUSStock(in.ID) })
		return slices.Concat(a.us.list, abroad)
	}
	return market.WithPopular(slices.Clone(a.usFound[q]))
}

// loadSymbolInfoCache puts yesterday's price steps in place before the first
// quote request. It reports the watched symbols that need a background
// refresh when the file is older than a day; a fresh file needs none.
func (a *application) loadSymbolInfoCache() []string {
	cached, ok, fresh := a.readSymbolCache(a.marketCacheFile("symbol-info.json"))
	if !ok {
		return nil
	}
	for name, sym := range cached {
		a.infos[name] = sym
	}
	if fresh {
		return nil
	}
	var refresh []string
	for _, name := range a.quotedSymbols() {
		if _, ok := cached[name]; ok {
			refresh = append(refresh, name)
		}
	}
	return refresh
}

// A stockDir is an exchange's list of stocks the search looks through on
// the computer, kept in the cache folder.
type stockDir struct {
	file    string // its copy's name in the cache folder
	fetch   func(context.Context) ([]byte, error)
	parse   func([]byte) ([]market.Instrument, error)
	known   func() []market.Instrument // what is shown until it comes, nil for nothing
	list    []market.Instrument
	byID    map[string]int // where in list each ID is
	loading bool
	failed  time.Time // when the list last did not come
}

// loadStocks reads the lists of stocks: Nasdaq's, the NSE's, the PSX's, the
// Moscow Exchange's and the Saudi Exchange's.
func (a *application) loadStocks() {
	for _, d := range a.stockDirs() {
		a.loadDir(d)
	}
}

func (a *application) stockDirs() []*stockDir {
	return []*stockDir{&a.us, &a.nse, &a.psx, &a.moex, &a.saudi, &a.taiwan}
}

// loadDir reads d's list from the cache folder or, a week old or missing,
// from the exchange, keeping the old one if the exchange does not answer.
func (a *application) loadDir(d *stockDir) {
	if d.list != nil && d.failed.IsZero() || d.loading || time.Since(d.failed) < iconRetry {
		return
	}
	d.loading = true
	file, fetch, parse, known := "", d.fetch, d.parse, d.known
	if a.icons.dir != "" {
		file = filepath.Join(a.icons.dir, d.file)
	}
	a.spawn(func() {
		var list []market.Instrument
		fresh := false
		if fi, err := os.Stat(file); file != "" && err == nil {
			if data, err := os.ReadFile(file); err == nil {
				list, _ = parse(data)
				fresh = list != nil && time.Since(fi.ModTime()) < iconListAge
			}
		}
		if !fresh {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			data, err := fetch(ctx)
			cancel()
			if err == nil {
				if got, err := parse(data); err == nil {
					list = got
					if file != "" {
						writeFile(file, data)
					}
				}
			}
		}
		missed := list == nil && known != nil
		if missed {
			list = known()
		}
		byID := make(map[string]int, len(list))
		for i, in := range list {
			byID[in.ID] = i
		}
		a.post(func() {
			defer a.publishUI()
			d.loading = false
			d.failed = time.Time{}
			if list == nil {
				d.failed = time.Now()
				return
			}
			if missed {
				d.failed = time.Now()
			}
			d.list, d.byID = list, byID
			a.searchGen++
		})
	})
}

// applyOanda takes the settings' token, account and hosts. A list read with
// the one before is dropped: another account has other markets.
func (a *application) applyOanda() {
	a.oanda.Token, a.oanda.Account, a.oanda.Live = a.set.Oanda.Token, strings.TrimSpace(a.set.Oanda.Account), a.set.Oanda.Live
	a.oandaList, a.oandaByID, a.oandaKinds = nil, nil, nil
	a.oandaFailed = time.Time{}
	// A load for the old account may still be out: let the new one run, and
	// ignore the old answer when it comes back.
	a.oandaGen++
	a.oandaLoading = false
	a.searchGen++
	a.loadOanda()
	a.watchQuotes()
}

// oandaAccountOK tells an account number OANDA hands out from anything else:
// digits and dashes, as 101-001-1234567-001 reads. The account names a cache
// file and rides in OANDA's URLs, so nothing else is taken: a ".." in it would
// write the cache outside the folder it belongs in. Its groups are not fixed,
// so the shape is not either: accounts run from seven digits to eight between
// the dashes.
func oandaAccountOK(s string) bool {
	if len(s) < 12 || len(s) > 24 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// loadOanda reads the markets the OANDA account has from the cache folder or,
// a day old or missing, from OANDA, keeping the old one if it does not answer.
// With no token, or an account that does not read as one, there is nothing to
// ask.
func (a *application) loadOanda() {
	if a.oandaList != nil || a.oandaLoading || a.oanda.Token == "" || !oandaAccountOK(a.oanda.Account) || time.Since(a.oandaFailed) < iconRetry {
		return
	}
	a.oandaLoading = true
	gen := a.oandaGen
	file, fetch := "", a.oandaFetch
	if a.icons.dir != "" {
		file = filepath.Join(a.icons.dir, "oanda-symbols-"+a.oanda.Account+".json")
	}
	a.spawn(func() {
		var list []market.Instrument
		var kinds map[string]string
		fresh := false
		if fi, err := os.Stat(file); file != "" && err == nil {
			if data, err := os.ReadFile(file); err == nil {
				list, kinds, _ = market.ParseOandaList(data)
				fresh = list != nil && time.Since(fi.ModTime()) < iconListAge
			}
		}
		if !fresh {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			data, err := fetch(ctx)
			cancel()
			if err == nil {
				if got, gotKinds, err := market.ParseOandaList(data); err == nil {
					list, kinds = got, gotKinds
					if file != "" {
						writeFile(file, data)
					}
				}
			}
		}
		byID := make(map[string]int, len(list))
		for i, in := range list {
			byID[in.ID] = i
		}
		a.post(func() {
			if gen != a.oandaGen { // the account changed while this was loading
				return
			}
			a.oandaLoading = false
			if list == nil {
				a.oandaFailed = time.Now()
				return
			}
			a.oandaList, a.oandaByID, a.oandaKinds = list, byID, kinds
			a.searchGen++
		})
	})
}

// loadBiquote reads the markets biquote quotes from the cache folder or, a
// day old or missing, from biquote, keeping the old one if it does not answer.
func (a *application) loadBiquote() {
	if a.bqList != nil || a.bqLoading || time.Since(a.bqFailed) < iconRetry {
		return
	}
	a.bqLoading = true
	file, fetch := "", a.bqFetch
	if a.icons.dir != "" {
		file = filepath.Join(a.icons.dir, "biquote-symbols.json")
	}
	a.spawn(func() {
		var list []market.Instrument
		var kinds map[string]string
		fresh := false
		if fi, err := os.Stat(file); file != "" && err == nil {
			if data, err := os.ReadFile(file); err == nil {
				list, kinds, _ = market.ParseBiquoteList(data)
				fresh = list != nil && time.Since(fi.ModTime()) < iconListAge
			}
		}
		if !fresh {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			data, err := fetch(ctx)
			cancel()
			if err == nil {
				if got, gotKinds, err := market.ParseBiquoteList(data); err == nil {
					list, kinds = got, gotKinds
					if file != "" {
						writeFile(file, data)
					}
				}
			}
		}
		byID := make(map[string]int, len(list))
		for i, in := range list {
			byID[in.ID] = i
		}
		a.post(func() {
			a.bqLoading = false
			if list == nil {
				a.bqFailed = time.Now()
				return
			}
			a.bqList, a.bqByID, a.bqKinds = list, byID, bqSectionsOf(kinds)
			a.searchGen++
		})
	})
}

// searchUS asks Yahoo for the US stocks and the European shares query
// names, a moment after the typing stops, while Nasdaq's list is not in, or
// once it is, for a query nothing on the computer finds (nestle, adyen) or
// one that is a share's whole code, which other exchanges may list too; and
// Twelve Data's search too, with the user's key in use. Answers are kept by
// query.
func (a *application) searchUS(query string) {
	q := strings.TrimSpace(query)
	if q == "" || a.usFound[q] != nil || a.usAsking == q || a.us.list != nil && len(a.findings(q, 1)) > 0 && !a.wholeCode(q) {
		return
	}
	a.usAsking = q
	a.spawn(func() {
		time.Sleep(searchUSDelay)
		a.post(func() {
			defer a.publishUI()
			if market.Simplified(strings.TrimSpace(a.searchQuery())) != q { // typed on: that query asks
				if a.usAsking == q {
					a.usAsking = ""
				}
				return
			}
			td := a.twelve
			a.spawn(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				found, err := a.yahoo.Search(ctx, q)
				if td.Key != "" {
					if more, terr := td.Search(ctx, q); terr == nil {
						for _, in := range more {
							if !slices.ContainsFunc(found, func(f market.Instrument) bool { return f.ID == in.ID }) {
								found = append(found, in)
							}
						}
						err = nil
					}
				}
				a.post(func() {
					defer a.publishUI()
					if a.usAsking == q {
						a.usAsking = ""
					}
					if err != nil {
						return // asked again when the query changes back
					}
					if len(a.usFound) > 200 {
						clear(a.usFound)
					}
					a.usFound[q] = append([]market.Instrument{}, found...)
					for _, in := range found {
						a.usNames[in.ID] = in.Name
					}
					a.searchGen++
				})
			})
		})
	})
}

// wholeCode is whether q is the code of a US or European share or fund the
// search found: EXUS is one in New York, and others on Xetra and in London.
func (a *application) wholeCode(q string) bool {
	return slices.ContainsFunc(a.foundFor(q).hits, func(t market.Ticker) bool {
		_, code, _ := strings.Cut(t.Symbol, ":")
		return strings.EqualFold(code, q) && (market.IsUSStock(t.Symbol) || market.IsEurope(t.Symbol))
	})
}

// searchZh asks Eastmoney's search for the stocks a query in Chinese names
// (闪迪, 海力士, 国电电力, 丰田) or digits (600795, 00700, 7203) finds, US
// stocks, A shares, Hong Kong's, Korea's and Japan's, a moment after the
// typing stops. Answers
// are kept by query; one that did not come is asked again when the query
// comes back.
func (a *application) searchZh(query string) {
	q := market.Simplified(strings.TrimSpace(query))
	if !market.HasHan(q) && !codeQuery(q) || a.zhFound[q] != nil || a.zhAsking == q {
		return
	}
	a.zhAsking = q
	a.spawn(func() {
		time.Sleep(searchZhDelay)
		a.post(func() {
			defer a.publishUI()
			if market.Simplified(strings.TrimSpace(a.searchQuery())) != q { // typed on: that query asks
				if a.zhAsking == q {
					a.zhAsking = ""
				}
				return
			}
			a.spawn(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				got, err := a.east.Suggest(ctx, q, 30)
				a.post(func() {
					defer a.publishUI()
					if a.zhAsking == q {
						a.zhAsking = ""
					}
					if err != nil {
						return
					}
					if len(a.zhFound) > 200 {
						clear(a.zhFound)
					}
					found := append([]market.Instrument{}, market.Found(got)...)
					a.zhFound[q] = found
					for _, in := range found {
						if in.Alias != "" {
							a.zhNames[in.ID] = in.Alias
						}
					}
					a.searchGen++
				})
			})
		})
	})
}

// codeQuery is whether q is a stock's code in digits, three or more: an A
// share's 600795, Hong Kong's 00700.
func codeQuery(q string) bool {
	return len(q) >= 3 && !strings.ContainsFunc(q, func(r rune) bool { return r < '0' || r > '9' })
}

// foundCache is the search's last results, for the query, the generation of
// what it looked through and how many it wanted.
type foundCache struct {
	done   bool
	q      string
	gen    int
	watch  []string
	hits   []market.Ticker
	groups []hitGroup
}

// A hitGroup is the search's findings in a section of the watchlist's.
type hitGroup struct {
	sec  watchSection
	hits []market.Ticker // best first
}

// groupHits parts hits, best first, by section, the section of the best
// first: typing btc puts the coins first, nvda the stocks. kinds file a
// venue's markets under its own sections: OANDA's pairs, indices and CFDs,
// Biquote's kinds.
func groupHits(hits []market.Ticker, kinds ...map[string]string) []hitGroup {
	var out []hitGroup
	at := map[string]int{}
	for _, h := range hits {
		key := sectionOf(h.Symbol)
		for _, m := range kinds {
			if kind := m[h.Symbol]; kind != "" {
				key = kind
			}
		}
		i, ok := at[key]
		if !ok {
			i, at[key] = len(out), len(out)
			sec := watchSection{key: key, label: sectionLabel(key)}
			if j := slices.IndexFunc(sections, func(s watchSection) bool { return s.key == key }); j >= 0 {
				sec = sections[j]
			}
			out = append(out, hitGroup{sec: sec})
		}
		out[i].hits = append(out[i].hits, h)
	}
	return out
}

// popularByID are the popular US markets by ID, for their names before
// Nasdaq's list is in.
var popularByID = func() map[string]market.Instrument {
	m := map[string]market.Instrument{}
	for _, in := range market.PopularOnly() {
		m[in.ID] = in
	}
	return m
}()

// localMarkets are the markets the search finds without asking anyone,
// beside the pairs and the stocks: the futures, the currency pairs and the
// indices, by code and by Chinese name.
var localMarkets = slices.Concat(market.Futures, market.CnFutures, market.Forex, market.Indices, market.Europe)

// feedOf is where sym's bars come from: Twelve Data, with the user's key,
// for the pairs and the markets Yahoo has late; Yahoo for CME futures, US, Korean
// and Japanese stocks, the VIX, the Nikkei 225 and currency pairs, Eastmoney for A shares and Hong
// Kong's, Shinnytech's (TqSdk) for China's futures, the PSX's Data Portal
// for Pakistan's, the Moscow Exchange's ISS for Russia's, CNBC for Saudi
// Arabia's, DSE Intelligence for Bangladesh's, CoinMarketCap for the coins'
// market caps, its exchange for a coin's.
func (a *application) feedOf(sym string) market.Feed {
	switch {
	case a.twelveServes(sym):
		return a.twelve
	case market.IsTaiwan(sym):
		return a.taiwanFeed()
	case market.IsYahoo(sym):
		return a.yahoo
	case market.IsEastmoney(sym):
		return a.east
	case market.IsCnFuture(sym):
		return a.tq
	case market.IsOanda(sym):
		return a.oanda
	case market.IsBiquote(sym):
		return a.bq
	case market.IsExness(sym):
		return a.exnessFeed()
	case market.IsMT5(sym):
		return a.mt5Feed()
	case market.IsHistory(sym):
		return a.history()
	case market.IsPSX(sym):
		return a.dps
	case market.IsMOEX(sym):
		return a.iss
	case market.IsTadawul(sym):
		return a.tdw
	case market.IsDSE(sym):
		return a.dse
	case market.IsCryptoCap(sym):
		return a.caps
	}
	ex, _ := market.ExchangeOf(sym)
	return ex.Feed(a.bin.HTTP, sym)
}

// taiwanFeed is Taiwan's markets', with Yahoo as the rest of the app asks it.
func (a *application) taiwanFeed() market.Taiwan {
	t := a.tw
	t.Yahoo = a.yahoo
	return t
}

// hasSeconds is whether sym's feed has bars of seconds: Binance's spot
// pairs, China's futures once a 快期 account opens Shinnytech's (TqSdk)
// to them, which sends bars of any number of seconds (#113), and Exness's
// markets, whose candles start at S1, S5 and S15 (#112).
func (a *application) hasSeconds(sym string) bool {
	if market.IsExness(sym) {
		return true
	}
	switch f := a.feedOf(sym).(type) {
	case market.Binance:
		return true
	case *market.TqSdk:
		return f.HasLogin()
	}
	return false
}

// hasBarsOf is whether sym's feed has bars of key: of seconds not every one
// has, and one of days alone has none shorter.
func (a *application) hasBarsOf(sym, key string) bool {
	iv, ok := market.ParseInterval(key)
	if market.DaysOnly(sym) && (key == intradayKey || ok && iv.Intraday()) {
		return false
	}
	if market.IsCryptoCap(sym) && (key == intradayKey || ok && !market.HasBars(sym, iv)) {
		return false
	}
	return !secondsKey(key) || a.hasSeconds(sym)
}

// secondsKey is whether key is a bar size of seconds.
func secondsKey(key string) bool {
	m, ok := market.ParseInterval(key)
	return ok && m.Unit == 's'
}

// barFeed is where sym's bars come from, asking for minutes in place of
// 分时: its own bar size, and the feed as it is, for every other.
func (a *application) barFeed(sym string) market.Feed {
	return a.barFeedFor(sym, a.interval)
}

func (a *application) barFeedFor(sym, iv string) market.Feed {
	f := a.barFeedOf(sym)
	// MT5's are on this computer already, and what is kept of them would
	// outlive a change of broker or of its server time; so are HIST:'s.
	if a.icons.dir != "" && !market.IsMT5(sym) && !market.IsHistory(sym) {
		a.syncKlinePolicy()
		a.klines.setLimitMB(a.set.KlineCacheMB)
		source, kind, profile := a.klineProfile(sym)
		key := klineCacheKey{Source: source, Market: kind, Symbol: sym, Profile: profile}
		f = &cachedBarFeed{Feed: f, cache: &a.klines, root: filepath.Join(a.icons.dir, "klines"), identity: key, ticket: a.klines.ticket(key.group())}
	}
	return intradayFeedOf(f, iv)
}

// barFeedOf is where sym's bars come from, as the chart shows them: a
// future's in the regular trading hours only when the settings say. It reads
// the settings, so it is called on the main thread and the feed handed on.
func (a *application) barFeedOf(sym string) market.Feed {
	if market.IsYahoo(sym) && !market.IsTaiwan(sym) && !a.twelveServes(sym) {
		y := a.yahoo
		y.RTH, y.ETH = a.set.FuturesRTH, a.set.StocksETH
		return y
	}
	if market.IsEastmoney(sym) {
		e := a.east
		e.Adjustment = a.set.Adjustment
		return e
	}
	return a.feedOf(sym)
}

// rth is whether the chart shows a CME future's regular trading hours only:
// the setting is on, and the bars are shorter than a day.
func (a *application) rth() bool {
	return strings.HasPrefix(a.symbol, "CME:") && a.set.FuturesRTH && a.intervalMs() < 86_400_000
}

// byFeed splits names by where they come from, keeping their order: each
// exchange's pairs and perpetuals, then Yahoo's, then Eastmoney's.
func byFeed(names []string) (groups [][]string) {
	source := func(n string) string {
		switch {
		case market.IsTaiwan(n):
			return "taiwan"
		case market.IsYahoo(n):
			return "yahoo"
		case market.IsEastmoney(n):
			return "east"
		case market.IsCnFuture(n):
			return "cnfuture"
		case market.IsOanda(n):
			return "oanda"
		case market.IsBiquote(n):
			return "biquote"
		case market.IsExness(n):
			return "exness"
		case market.IsMT5(n):
			return "mt5"
		case market.IsHistory(n):
			return "history"
		case market.IsPSX(n):
			return "psx"
		case market.IsMOEX(n):
			return "moex"
		case market.IsTadawul(n):
			return "tadawul"
		case market.IsDSE(n):
			return "dse"
		case market.IsCryptoCap(n):
			return "cryptocap"
		}
		ex, _ := market.ExchangeOf(n)
		if market.IsPerp(n) {
			return ex.Name + ".P"
		}
		return ex.Name
	}
	by := map[string][]string{}
	for _, n := range names {
		by[source(n)] = append(by[source(n)], n)
	}
	var order []string
	for _, ex := range market.Exchanges {
		order = append(order, ex.Name, ex.Name+".P")
	}
	for _, s := range append(order, "yahoo", "taiwan", "east", "cnfuture", "oanda", "biquote", "exness", "mt5", "psx", "moex", "tadawul", "dse", "cryptocap") {
		if g := by[s]; len(g) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

// lookup fetches names and price steps. One delisted name fails a batch, so
// then it asks one by one. The UI thread alone keeps a.infos and its copy on
// disk, so lookups running at once never write the file over each other.
func (a *application) lookup(ctx context.Context, names []string) {
	var syms []market.Symbol
	for _, group := range a.feedGroups(names) {
		feed := a.feedOf(group[0])
		got, err := feed.Symbols(ctx, group...)
		if err != nil && len(group) > 1 {
			for _, n := range group {
				if s, err := feed.Symbols(ctx, n); err == nil {
					got = append(got, s...)
				}
			}
		}
		syms = append(syms, got...)
	}
	if len(syms) == 0 {
		return
	}
	a.post(func() {
		defer a.publishUI()
		for _, s := range syms {
			a.infos[s.Name] = s
		}
		a.searchGen++
		a.refreshWatch()
		a.writeSymbolCache(a.marketCacheFile("symbol-info.json"), a.infos)
	})
}

// loadPerps fetches every perpetual once, for the search, the last
// session's list searchable until it comes. It takes a proxy from mainland
// China; without one the search has no perpetuals' prices.
func (a *application) loadPerps() {
	if a.perpState == 1 || a.perpState == 2 {
		return
	}
	a.perpState = 1
	file := a.marketCacheFile("search-perps.json")
	if cached, ok := a.readTickerCache(file); ok {
		a.perps = cached
		a.searchGen++
	}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		all, err := a.perpFetch(ctx)
		a.post(func() {
			defer a.publishUI()
			if err != nil {
				a.perpState = 3
				return
			}
			a.perps, a.perpState = all, 2
			a.searchGen++
			a.writeTickerCache(file, all)
		})
	})
}

// fetchOtherTickers is the default feed for the exchanges after Binance.
// Each list comes on its own; a venue that is down is simply left out.
func fetchOtherTickers(ctx context.Context, h *http.Client) ([]market.Ticker, error) {
	feeds := make([]market.Crypto, 0, 2*(len(market.Exchanges)-1))
	for _, ex := range market.Exchanges[1:] {
		if ex.Spot != nil {
			feeds = append(feeds, ex.Spot(h))
		}
		feeds = append(feeds, ex.Perp(h))
	}
	got, errs := make([][]market.Ticker, len(feeds)), make([]error, len(feeds))
	var wg sync.WaitGroup
	for i, feed := range feeds {
		wg.Add(1)
		go func(i int, f market.Crypto) {
			defer wg.Done()
			got[i], errs[i] = f.Tickers(ctx)
		}(i, feed)
	}
	wg.Wait()
	var out []market.Ticker
	seen := make(map[string]bool)
	for i := range feeds {
		if errs[i] == nil {
			for _, t := range got[i] {
				// Hyperliquid's feed serves both names of its perpetual;
				// keep one copy of a symbol in the search list.
				if seen[t.Symbol] {
					continue
				}
				seen[t.Symbol] = true
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no exchange lists")
	}
	return out, nil
}

// loadExchanges fetches every market of the exchanges after Binance once,
// for the search, the last session's list searchable until it comes.
// Binance's are loadAll's and loadPerps'. Without a proxy the other venues
// may not answer.
func (a *application) loadExchanges() {
	file := a.marketCacheFile("search-others.json")
	if cached, ok := a.readTickerCache(file); ok {
		a.others = cached
		a.searchGen++
	}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		all, err := a.othersFetch(ctx)
		a.post(func() {
			defer a.publishUI()
			if err != nil {
				return // the old list stays, without prices, until the venues answer
			}
			a.others = all
			a.searchGen++
			a.writeTickerCache(file, all)
		})
	})
}

// loadAll fetches every Binance market once, for the search, the last
// session's list searchable until it comes.
func (a *application) loadAll() {
	if a.allState == 1 || a.allState == 2 {
		return
	}
	a.allState = 1
	file := a.marketCacheFile("search-all.json")
	if cached, ok := a.readTickerCache(file); ok {
		a.all = cached
		a.searchGen++
	}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		all, err := a.allFetch(ctx)
		a.post(func() {
			defer a.publishUI()
			if err != nil {
				a.allState = 3
				return
			}
			a.all, a.allState = all, 2
			a.searchGen++
			a.writeTickerCache(file, all)
		})
	})
}

// syncClock measures Binance's clock against ours, for the bar countdown.
func (a *application) syncClock() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t0 := time.Now()
	server, err := a.bin.ServerTime(ctx)
	if err != nil {
		return
	}
	off := server - t0.Add(time.Since(t0)/2).UnixMilli()
	a.post(func() { a.clock = off })
}

// watch keeps sym on the watchlist shown, new at the bottom of its market's
// section, or in a list of the user's own of its first, as the import adds
// them, and opens the section it is in and scrolls to it, to show where it
// went.
func (a *application) watch(sym string) {
	sec := sectionOf(sym)
	d := a.deck()
	if d != nil {
		if len(d.Groups) == 0 {
			d.Groups = []watchGroup{{Name: lang.T("自选")}}
		}
		sec = d.Groups[0].Name
		for _, g := range d.Groups {
			if slices.Contains(g.Symbols, sym) {
				sec = g.Name
				break
			}
		}
	}
	if f := a.foldedList(); slices.Contains(*f, sec) {
		*f = slices.DeleteFunc(slices.Clone(*f), func(s string) bool { return s == sec })
		a.save()
	}
	if a.watched(sym) {
		return
	}
	if d != nil {
		groups := cloneGroups(d.Groups)
		groups[0].Symbols = append(groups[0].Symbols, sym)
		d.Groups = groups
	} else {
		a.set.Watch = append(slices.Clone(a.set.Watch), sym)
	}
	a.reveal = sym
	a.save()
	a.watchQuotes()
}

// unwatch takes sym off the watchlist shown, from every section of it.
func (a *application) unwatch(sym string) {
	drop := func(s string) bool { return s == sym }
	if d := a.deck(); d != nil {
		groups := cloneGroups(d.Groups)
		for i := range groups {
			groups[i].Symbols = slices.DeleteFunc(groups[i].Symbols, drop)
		}
		d.Groups = groups
	} else {
		a.set.Watch = slices.DeleteFunc(slices.Clone(a.set.Watch), drop)
	}
	a.save()
	a.watchQuotes()
}

// openSymSearch opens the symbol search over the charts, typed seed in it.
func (a *application) openSymSearch(seed string) {
	defer a.publishUI()
	if a.symSearch {
		return
	}
	a.clearSearch()
	a.setSearchQuery(seed)
	a.symSearch, a.symSearchCompare = true, false
	a.qb.seed, a.qb.seeded = seed, time.Now()
	// An Exness read that failed at startup (a signature just outside the
	// venue's window) must not leave its markets absent from every later
	// search: opening the search is a free, bounded extra attempt.
	a.exnessTries = 0
	a.loadExness()
}

// choose shows sym on the chart from the symbol search, which closes,
// leaving the watchlist as it is. In compare mode it overlays sym instead.
func (a *application) choose(sym string) {
	defer a.publishUI()
	compare := a.symSearchCompare
	tab := a.symTab
	a.symSearch, a.symSearchCompare, a.symTab = false, false, -1
	a.clearSearch()
	a.phoneWatch = false // what was picked shows on the chart
	if compare {
		a.addCompare(sym)
		return
	}
	if ts := a.pendTab; ts != nil { // the new tab the search was asked for, made now
		a.pendTab = nil
		a.addTab(*ts)
		if sym != a.symbol {
			a.openSynced(sym, a.interval)
		}
		a.watchQuotes()
		return
	}
	if tab >= 0 && tab < len(a.tabs) {
		a.showTab(tab)
	}
	if sym != a.symbol {
		a.openSynced(sym, a.interval)
	}
	if tab >= 0 { // the tab's new market is followed, as tabSymbols says
		a.watchQuotes()
	}
}

// names splits a market's name into what it trades and what it is priced in,
// guessing from common quote assets until Binance says. A future or a stock
// is its code, priced in dollars: "NQ", "AAPL".
func (a *application) names(sym string) (base, quote string) {
	if s, ok := a.infos[sym]; ok && s.Base != "" {
		return s.Base, s.Quote
	}
	if in, ok := market.InstrumentOf(sym); ok {
		return in.Code, ""
	}
	if code, ok := strings.CutPrefix(sym, "EXNESS:"); ok { // the account's own code: XAUUSD, XAUUSDm
		return code, ""
	}
	if code, ok := strings.CutPrefix(sym, "MT5:"); ok { // the terminal's own code: EURUSD.a, #AAPL
		return code, ""
	}
	return splitPair(market.Code(sym)) // a perpetual: as its pair
}

// priceDecimals is how many decimals sym's prices show; sample stands in until
// its step is known.
func (a *application) priceDecimals(sym string, sample float64) int {
	if tick := a.tick(sym); tick > 0 {
		return decimals(tick)
	}
	return autoDecimals(sample)
}

// home is where the newest bar rests: as many bars from the right edge as
// the settings leave room for.
func (a *application) home() float32 { return float32(a.set.Chart.RightBars) }

// followHome moves a chart resting at the settings' margin along as it changes:
// homeShown is that margin as the chart last had it.
func (a *application) followHome() {
	h := a.home()
	if a.view.offset == a.homeShown {
		a.view.offset = h
	}
	a.homeShown = h
}

// margin is the room now right of the newest bar, in bars: home's when the
// view is back in the past, or on 分时, whose room is what its session has
// left to trade.
func (a *application) margin() float32 {
	if a.view.offset < 0 || a.interval == intradayKey {
		return a.home()
	}
	return a.view.offset
}

// clampView is clamp for the chart's view v in a plot w wide, its edges
// locked when the settings say.
func (a *application) clampView(v *view, w float32, n int) {
	v.clamp(w, n, a.widest())
	if a.set.Chart.LockEdges && n > 0 && w > 0 {
		v.lock(w, n, a.home(), a.atStart)
	}
}

// chartDecimals is how many decimals the chart's prices show: as the settings
// say, else the market's step.
func (a *application) chartDecimals(sample float64) int {
	if d := a.set.Chart.Precision; d >= 0 {
		return d
	}
	return a.priceDecimals(a.symbol, sample)
}

// tick is sym's price step, 0 until known. A future's is known at once.
func (a *application) tick(sym string) float64 {
	if s, ok := a.infos[sym]; ok && s.Tick > 0 {
		return s.Tick
	}
	if i, ok := a.oandaByID[sym]; ok && a.oandaList[i].Tick > 0 {
		return a.oandaList[i].Tick
	}
	if i, ok := a.exnessByID[sym]; ok && a.exnessList[i].Tick > 0 {
		return a.exnessList[i].Tick
	}
	if i, ok := a.mt5ByID[sym]; ok && a.mt5List[i].Tick > 0 {
		return a.mt5List[i].Tick
	}
	if i, ok := a.bqByID[sym]; ok && a.bqList[i].Tick > 0 {
		return a.bqList[i].Tick // the search knows its markets' steps before they are opened
	}
	in, _ := market.InstrumentOf(sym)
	return in.Tick
}

// after is what reads, muted, after a market's name: "/USDT" for a pair,
// what it is for a future or a stock: " 纳指 E-mini", " Apple Inc.". In
// English a US stock goes by its own name, not the Chinese one.
func (a *application) after(sym string) string {
	_, quote := a.names(sym)
	if market.IsPerp(sym) {
		return suffix(quote) + " " + a.perpKind(sym)
	}
	if market.IsExness(sym) { // what the account calls it
		if s, ok := a.infos[sym]; ok && s.Desc != "" {
			return " " + s.Desc
		}
		return ""
	}
	if market.IsMT5(sym) { // what the broker calls it: "Euro vs US Dollar"
		desc := a.infos[sym].Desc
		if i, ok := a.mt5ByID[sym]; ok && desc == "" {
			desc = a.mt5List[i].Name
		}
		if desc == "" || market.MT5Name(desc) == sym { // Deriv's "Volatility 75 Index" is described as itself
			return ""
		}
		return " " + desc
	}
	if market.IsOanda(sym) { // what it is, as OANDA names it: "Gold/USD"
		if s, ok := a.infos[sym]; ok && s.Desc != "" {
			return " " + lang.T(s.Desc)
		}
		if i, ok := a.oandaByID[sym]; ok && a.oandaList[i].Name != "" {
			return " " + lang.T(a.oandaList[i].Name)
		}
		return ""
	}
	if !market.IsListed(sym) {
		return suffix(quote)
	}
	in := popularByID[sym]
	for _, d := range a.stockDirs() {
		if i, ok := d.byID[sym]; ok {
			in = d.list[i]
		}
	}
	if market.IsTaiwan(sym) && lang.Traditional() && in.Name != "" { // its own: 台積電
		return " " + lang.T(in.Name)
	}
	if zh, _, _ := strings.Cut(in.Alias, " "); zh != "" && lang.Chinese() { // 英伟达, as the futures read in Chinese
		return " " + lang.T(zh)
	}
	if zh := a.zhNames[sym]; zh != "" && lang.Chinese() { // 闪迪, as Eastmoney calls it
		return " " + lang.T(zh)
	}
	if s, ok := a.infos[sym]; ok && s.Desc != "" {
		return " " + lang.T(s.Desc)
	}
	if in.Name != "" {
		return " " + lang.T(in.Name)
	}
	if n := a.usNames[sym]; n != "" {
		return " " + n
	}
	if in, _ := market.InstrumentOf(sym); in.Name != "" {
		return " " + lang.T(in.Name)
	}
	return ""
}

// countsDown is whether the newest bar's close is a bar's length after it
// opened, for the countdown: not for a stock's or a future's day, which
// closes with its session.
func (a *application) countsDown(ivMs int64) bool {
	return !market.IsListed(a.symbol) || ivMs < 86_400_000
}

// delay is how late the market on the chart comes.
func (a *application) delay() time.Duration { return a.feedMeta(a.symbol).Delay }

// dayOf is when the day holding a time began, for the day lines: a stock's
// or a future's session (9:30 or 18:00 the evening before, New York time),
// a metal's quoted by OANDA or biquote (18:00 in New York too), a pair's
// midnight as the settings say.
func (a *application) dayOf() func(int64) int64 {
	if a.interval == intradayKey {
		return a.intradayDayOf() // 分时's day is the one its bars are of
	}
	if in, ok := daySession(a.symbol); ok {
		return in.SessionStart
	}
	return midnights(a.set.Chart.breakLoc())
}

// daySession is the market's session, for the day lines and 分时: the
// exchanges OpenBar knows, and the metals, index CFDs and pairs OANDA and
// biquote quote.
func daySession(sym string) (market.Instrument, bool) {
	if in, ok := market.InstrumentOf(sym); ok {
		return in, true
	}
	return market.SpotSession(sym)
}

// perpKind is what a perpetual is: 永续, or for one on a stock or gold,
// 股票永续 or 商品永续. A Gate perpetual's symbol info is not in yet in the
// search: Gate's contract kinds say it then.
func (a *application) perpKind(sym string) string {
	if s := a.infos[sym]; s.Desc != "" {
		return lang.T(s.Desc)
	}
	if ex, ok := market.ExchangeOf(sym); ok && ex.Name == "Gate" && market.IsPerp(sym) {
		base, _ := a.names(sym)
		if a.icons.gateInfo == nil {
			a.loadGate()
		} else {
			switch a.icons.gateInfo.Perps[iconCoin(base)] {
			case "stocks":
				return lang.T("股票永续")
			case "metals", "commodities":
				return lang.T("商品永续")
			}
		}
	}
	return lang.T("永续")
}

// venue is where sym trades, what in, and how late its prices are, for the
// legend: 上交所, 港交所, Cboe · 晚 15 分钟, Xetra · EUR · 晚 15 分钟.
func (a *application) venue(sym string) string {
	if market.IsOanda(sym) {
		return "Oanda"
	}
	if market.IsExness(sym) {
		return "Exness"
	}
	if market.IsMT5(sym) {
		return "MT5"
	}
	if market.IsBiquote(sym) {
		return "Biquote"
	}
	in, ok := market.InstrumentOf(sym)
	where := lang.T(cmp.Or(in.Venue, "美股"))
	ex, _ := market.ExchangeOf(sym)
	switch {
	case !ok && market.IsPerp(sym) && ex.Prefix != "":
		return lang.F("%s 永续", ex.Name)
	case !ok && market.IsPerp(sym):
		return lang.T("币安永续")
	case !ok:
		return ex.Name
	case in.Future && strings.HasPrefix(sym, "CME:"):
		where = "CME"
	case in.Future && in.Venue != "":
		where = lang.T(in.Venue)
	}
	if in.Currency != "" {
		where += " · " + lang.T(in.Currency)
	}
	if d := a.feedMeta(sym).Delay; d > 0 {
		return lang.F("%s · 晚 %d 分钟", where, int(d.Minutes()))
	}
	return where
}

// exchangeTag is the exchange a coin's market is on, after its name in its
// row and the top bar, when it is not Binance's, which one without a tag
// is: "Bybit".
func exchangeTag(sym string) string {
	if market.IsOanda(sym) {
		return "Oanda"
	}
	if market.IsExness(sym) {
		return "Exness"
	}
	if market.IsMT5(sym) {
		return "MT5"
	}
	if market.IsBiquote(sym) {
		return "Biquote"
	}
	if ex, ok := market.ExchangeOf(sym); ok && ex.Prefix != "" {
		return ex.Name
	}
	return ""
}

// lateWhat is what comes late, for the top bar's word on it.
func lateWhat(sym string) string {
	in, _ := market.InstrumentOf(sym)
	switch {
	case in.Future:
		return lang.T("CME 期货")
	case in.Index:
		return lang.F("%s 指数", lang.T(in.Venue))
	}
	return lang.F("%s股票", lang.T(in.Venue))
}

// hasVolume is whether sym's bars count what traded: a currency pair's, from
// Yahoo, are all 0.
func hasVolume(sym string) bool {
	in, _ := market.InstrumentOf(sym)
	return !in.FX
}

// volumeUnit is what a bar's volume counts: coins, contracts or shares.
func (a *application) volumeUnit(sym string) string {
	base, _ := a.names(sym)
	if in, ok := market.InstrumentOf(sym); ok {
		switch {
		case in.Future:
			return lang.T("手")
		case in.Index:
			return ""
		}
		return lang.T("股")
	}
	return base
}

func (a *application) intervalMs() int64 {
	iv, _ := intervalOf(a.interval)
	return iv.ms
}

// errText is what a feed's error says, for people: Eastmoney's resting and
// an exchange's throttle in the language shown, the rest as the source put
// it.
func errText(err error) string {
	for _, known := range []error{market.ErrEastmoneyResting, market.ErrThrottled, market.ErrTqLogin, market.ErrTqRefused, market.ErrTwelveKey, market.ErrTwelveCredits, market.ErrTwelvePlan} {
		if errors.Is(err, known) {
			return lang.T(known.Error())
		}
	}
	return err.Error()
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
