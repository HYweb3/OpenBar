package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"candle/market"
	"candle/secret"
)

// settings are kept between runs in %APPDATA%\OpenBar\settings.json, and on
// macOS in ~/Library/Application Support/OpenBar/settings.json.
type settings struct {
	// Layout is which of TradingView's layouts shows the charts, "" for one
	// chart. Charts are the layout's charts, in TradingView's order, those a
	// layout with fewer hides too; Active is the one the toolbar acts on.
	Layout string `json:",omitempty"`
	Charts []chartSettings
	Active int
	Sync   syncSettings
	// Splits are the shares of the parts of each layout as dragged, by
	// layout and its splits' node: nil for alike.
	Splits map[string][][]float64 `json:",omitempty"`
	// Tabs are the chart area's tabs, each a layout with its charts, and Tab
	// is the one shown: the fields above are that one's. A file from before
	// the tabs has none, and the fields above make the one tab.
	Tabs []tabSettings `json:",omitempty"`
	Tab  int           `json:",omitzero"`
	// Windows are the windows of charts open beside the main one.
	Windows    []windowSettings `json:",omitempty"`
	Watch      []string
	Chart      style
	Drawings   map[string][]drawing // by market
	DrawColors []hexColor           `json:",omitempty"`
	// Magnet snaps drawings' points to prices, weak or, with StrongMagnet,
	// strong; SnapIndicators to the overlays' values too. Both are kept
	// with the magnet off, for when it comes back on.
	Magnet         bool
	StrongMagnet   bool `json:",omitempty"`
	SnapIndicators bool `json:",omitempty"`
	AutoUpdate     bool // check for a new version now and then
	KlineCacheMB   int  // per data.json, in MiB
	// FuturesRTH shows futures' intraday bars in the regular trading hours
	// only (RTH), not the whole electronic session (ETH).
	FuturesRTH bool `json:",omitempty"`
	// StocksETH shows US stocks' intraday bars with the pre-market and the
	// after-hours (ETH), not the regular hours only (RTH).
	StocksETH bool `json:",omitempty"`
	// Adjustment prices A shares' and Hong Kong's daily and longer bars.
	Adjustment   market.PriceAdjustment `json:",omitempty"`
	AShareSource market.AShareSource    `json:",omitempty"`
	// TqUser and TqPass are the 快期 account China's futures come with.
	// With a credential store (vault) the file keeps the password there:
	// TqPassIn names it, TqPass blank. In memory TqPassIn is set only while
	// the store could not give the password back, so a save keeps the entry.
	TqUser, TqPass string `json:",omitempty"`
	TqPassIn       string `json:",omitempty"`
	// Proxy is the app's own, in place of the system's.
	Proxy proxySettings `json:",omitzero"`
	// TwelveData is the user's own Twelve Data account, for the currency
	// pairs and the markets the free sources have late.
	TwelveData twelveSettings `json:",omitzero"`
	// Sections are the watchlist's sections in the order they show, by key
	// (crypto, futures, us); Folded those folded away.
	Sections []string `json:",omitempty"`
	Folded   []string `json:",omitempty"`
	// Flags are the colored flags on the watchlist's markets, by market:
	// a key of flagColors. WatchDecks are the watchlists of the user's own
	// sections, ActiveDeck the one shown, "" for Watch by market. It is the
	// tab shown's: see tabSettings.Deck.
	Flags      map[string]string `json:",omitempty"`
	WatchDecks []watchDeck       `json:",omitempty"`
	ActiveDeck string            `json:",omitempty"`
	// SearchKind and SearchExchange are the symbol search's filters, a
	// section's key and an exchange, as last picked: "" for every one.
	SearchKind, SearchExchange string        `json:",omitempty"`
	Screener                   screenerPrefs `json:",omitzero"`
	Market                     mktPrefs      `json:",omitzero"`
	// The choices kept from one run to the next, as last made: the
	// watchlist's sort and flag filter ("" all, "any" or a flag's key),
	// drawings hidden, the text, brush and Fibonacci tools the column shows,
	// the order book open, the notes and the alerts of every market, the
	// replay's speed.
	WatchSort    sortBy  `json:",omitzero"`
	FlagFilter   string  `json:",omitempty"`
	HideDrawings bool    `json:",omitempty"`
	TextTool     string  `json:",omitempty"`
	BrushTool    string  `json:",omitempty"`
	ShapeTool    string  `json:",omitempty"`
	FibTool      string  `json:",omitempty"`
	LineTool     string  `json:",omitempty"`
	ProjTool     string  `json:",omitempty"`
	OrderBook    bool    `json:",omitempty"`
	GEX          bool    `json:",omitempty"` // the options gamma panel open
	NotesAll     bool    `json:",omitempty"`
	AlertsEvery  bool    `json:",omitempty"`
	ReplaySpeed  float64 `json:",omitempty"`
	// WatchCols are the watchlist's columns of numbers as set from its
	// header, nil as they start: see watchcols.go.
	WatchCols []watchColPref `json:",omitempty"`
	// FavTools are the drawing tools on the bar of favorites, which floats
	// over the chart, its top left FavX and FavY of the way across and down
	// it, or with FavTop sits in the top bar; FavBar shows it.
	FavTools   []string
	FavBar     bool
	FavTop     bool
	FavX, FavY float64
	// DrawTools shows the column of drawing tools left of the charts,
	// switched by 画图 beside the market's name; it starts folded away.
	DrawTools bool `json:",omitempty"`

	// StayDrawing keeps a drawing tool in hand once it has drawn, for the
	// next one; LockDrawings keeps every drawing put, each one's own lock
	// kept for when it is off. Both are switched in the column of tools.
	StayDrawing  bool `json:",omitzero"`
	LockDrawings bool `json:",omitzero"`
	// ClearLocked has the bin remove the drawings with a lock of their own too.
	ClearLocked bool `json:",omitzero"`

	// DrawDefaults are how the tools draw, by kind: the look a drawing of
	// the kind was last given, not its points.
	DrawDefaults map[string]drawing `json:",omitempty"`

	DrawBarX, DrawBarY float64

	// Keys are the keys the user bound to commands in place of theirs: see
	// keys.go.
	Keys keyBinds `json:",omitempty"`

	// Templates are indicators kept by name, Workspaces layouts with their
	// charts: see workspace.go.
	Templates  []indTemplate `json:",omitempty"`
	Workspaces []workspace   `json:",omitempty"`
	Workspace  string        `json:",omitempty"` // the one opened or saved last
	// FavIntervals are the bar sizes starred in the menu, the ones the top
	// bar keeps a click away, in its order; CustomIntervals those of the
	// user's own, typed over the chart, which the menu has too.
	FavIntervals []string
	// FavKinds are the indicators starred in their dialog, by key, its 收藏.
	FavKinds        []string `json:",omitempty"`
	CustomIntervals []string `json:",omitempty"`
	// Alerts are the price alerts, of every market: see alerts.go.
	Alerts []priceAlert `json:",omitempty"`
	// Oanda is the user's OANDA account: its token and account, and whether
	// it is the live one. Its markets' bars and prices come with them.
	Oanda oandaSettings `json:",omitempty"`
	// Notes are the per-symbol trade journal notes: see notes.go.
	Notes map[string][]chartNote `json:",omitempty"`
	// LocalAPI enables the loopback-only HTTP JSON bridge (127.0.0.1) for local
	// AI / agent control and snapshots: see agent_api.go. Strictly opt-in.
	LocalAPI     bool `json:",omitempty"`
	LocalAPIPort int  `json:",omitempty"`
	// LocalAPIKey is what an MCP client shows to use the script tools, and
	// AIScripts lets those save: see mcp_scripts.go.
	LocalAPIKey string `json:",omitempty"`
	AIScripts   bool   `json:",omitempty"`
	// SyncDir is the folder, as one iCloud Drive, OneDrive or Dropbox
	// syncs, through which this machine shares its setup with others;
	// SyncAt the stamp of the bundle there it last wrote or took: see
	// bundle.go.
	// SyncTo is googleTarget to sync through Google Drive in its place.
	SyncDir string    `json:",omitempty"`
	SyncTo  string    `json:",omitempty"`
	SyncAt  time.Time `json:",omitzero"`
	// Paper is the live paper trading's: see paper_live.go.
	Paper paperSettings
	// RealBarX and RealBarY keep the real-trading toolbar where it was
	// dragged, as a fraction of the room across and down the chart; the
	// defaults (0.5, 1) dock it bottom-centre. See real_trading_view.go.
	RealBarX, RealBarY float64
	// PaperBarX, PaperBarY and ReplayBarX, ReplayBarY keep the paper
	// trading and the replay bars where they were dragged, as fractions of
	// the room the chart leaves them; (0.5, 1) docks them bottom-centre.
	PaperBarX, PaperBarY   float64
	ReplayBarX, ReplayBarY float64
	// RealTagsHidden hides the chart's live order/PnL pills while keeping
	// their price lines. The zero value keeps them visible for old settings.
	RealTagsHidden bool `json:",omitempty"`
	// RealStopPresets holds the toolbar's entry stop/target levels per venue
	// and symbol, so switching charts never borrows another market's prices.
	RealStopPresets map[string]realStopPreset `json:",omitempty"`

	// RealSizePresets holds the toolbar's order size (mode, fixed amount and
	// percent) per venue and symbol, keeping quantities isolated by market.
	RealSizePresets map[string]realSizePreset `json:",omitempty"`

	// TradeProfileOrder is the user's drag-saved order of saved API accounts,
	// by profile ID. Accounts not listed (e.g. added later) are placed by the
	// top exchange tab order. Empty keeps the default exchange-tab grouping.
	TradeProfileOrder []string `json:",omitempty"`

	// AutoTrade mirrors a strategy chart's signals onto the connected live
	// API account. See strategy_live.go. The webhook is this machine's alone.
	AutoTrade autoTradeSettings `json:",omitempty"`

	// Grid is the oscillation/range grid trader. It keeps buy limit orders
	// below the range mid and sell limit orders above it on a perpetual
	// account, refilling the opposite side on each fill. See grid.go.
	Grid gridSettings `json:",omitempty"`

	// GridTasks are independent oscillation-grid tasks. Each has its own
	// settings, runtime and audit key, so several accounts/symbols can run at
	// the same time. Grid mirrors the selected task for older code paths.
	GridTasks []gridTaskConfig `json:",omitempty"`

	// GridTaskSeq is the monotonic counter for numeric grid task ids. Each
	// newly created task gets the next integer ("1", "2", ...), and the counter
	// never rewinds on delete so a removed task's id and journal rows are never
	// reused by a later task. Legacy g<base36> ids are left untouched.
	GridTaskSeq int `json:",omitempty"`

	// TradeNotify sends a desktop notification and an optional webhook for
	// every live order's result. See strategy_live.go.
	TradeNotify notifySettings `json:",omitempty"`

	// Mail is the account alerts are mailed through: see mail.go.
	Mail mailSettings `json:",omitzero"`

	// OrderConfirm holds the per-action switches for live trade review
	// dialogs. They are stored as "skip" flags so a settings file written by
	// an older build keeps the old behaviour: every order asks first.
	OrderConfirm orderConfirmSettings `json:",omitempty"`
}

// oandaSettings are what OpenBar needs to ask OANDA: the token and the
// account it belongs to, and whether that account is the live one.
type oandaSettings struct {
	Token   string `json:",omitempty"` // in the vault where there is one, as TqPass is
	TokenIn string `json:",omitempty"`
	Account string `json:",omitempty"`
	Live    bool   `json:",omitempty"`
}

// orderConfirmSettings: each true skips that action's confirmation and
// submits at once. The zero value keeps every confirmation on.
type orderConfirmSettings struct {
	SkipAll    bool `json:",omitempty"` // master: skip every action below
	SkipBuy    bool `json:",omitempty"`
	SkipSell   bool `json:",omitempty"`
	SkipClose  bool `json:",omitempty"`
	SkipStop   bool `json:",omitempty"` // set / cancel protection
	SkipCancel bool `json:",omitempty"`
}

// notifySettings is the live order notification config, shared by manual and
// strategy-mirrored orders. The webhook stays on this machine.
type notifySettings struct {
	On      bool   `json:",omitempty"` // desktop notification on each result
	Webhook string `json:",omitempty"` // JSON POST on each result
}

// autoTradeSettings is the strategy → live bridge's persisted configuration.
// By default a saved On never starts placing real orders on its own after a
// restart: the user opts in with AutoStart in Settings → Trade to keep runs
// armed across launches.
type autoTradeSettings struct {
	// AutoStart is the explicit opt-in that persists armed runs and re-arms
	// them at the next launch. The zero value keeps the safe default: every
	// run comes back stopped and must be armed by hand.
	AutoStart  bool    `json:",omitempty"`
	IndID      int64   `json:",omitempty"` // the strategy's chart indicator id
	AccountID  string  `json:",omitempty"` // saved API profile used by auto runs; blank follows the toolbar only at arm time
	SizeMode   string  `json:",omitempty"` // "percent" or "fixed"
	SizePct    float64 `json:",omitempty"` // fraction of equity, 0..1
	Amount     string  `json:",omitempty"` // fixed base quantity
	SL, TP     string  `json:",omitempty"` // absolute overrides, blank to use the strategy's
	AllowShort bool    `json:",omitempty"` // mirror short entries too; off unless the user turns it on
	MaxOrders  int     `json:",omitempty"` // per session, 0 for unlimited

	// SignalHook posts a TradingView-style alert when the armed strategy
	// produces a signal on a newly closed bar. The URL and message stay local.
	SignalHook    bool   `json:",omitempty"`
	SignalWebhook string `json:",omitempty"`
	SignalMessage string `json:",omitempty"` // message template, {{placeholders}} filled on send

	// Runs keeps the manager's bindings across a restart. Account credentials,
	// per-run parameters and poll cursors are not stored. The armed flag is
	// stored only while AutoStart is on; otherwise runs come back stopped.
	Runs []autoRunState `json:",omitempty"`
}

// autoRunState is the durable binding of an autoTradeRuntime. Credentials,
// per-run parameters and transient poll state are deliberately absent. On is
// kept only while autoTradeSettings.AutoStart is on: the user has to opt in
// before a restart may re-arm a real-money strategy.
type autoRunState struct {
	RunID       string           `json:",omitempty"` // stable binding id for in-flight callbacks
	Key         string           `json:",omitempty"`
	IndID       int64            `json:",omitempty"`
	Symbol      string           `json:",omitempty"`
	Interval    string           `json:",omitempty"`
	Strategy    string           `json:",omitempty"`
	Native      string           `json:",omitempty"`
	Orders      int              `json:",omitempty"`
	LastAt      time.Time        `json:",omitzero"`
	LastMessage string           `json:",omitempty"`
	Primary     bool             `json:",omitempty"`
	On          bool             `json:",omitempty"` // armed when saved; restored only with AutoStart enabled
	AccountID   string           `json:",omitempty"` // selected API account; blank runs migrate to the default account
	Edit        *autoRunSettings `json:",omitempty"` // per-run settings for the next arm; credentials are never stored
	// Background runs persist armed regardless of the global AutoStart switch
	// and rebuild their script from BgKind/BgParams when no chart is open.
	Background bool      `json:",omitempty"`
	BgKind     string    `json:",omitempty"`
	BgParams   []float64 `json:",omitempty"`
}

// chartSettings are a chart's: its market, its bars, its indicators and its comparisons.
type chartSettings struct {
	Symbol string
	// Interval is the bar size shown; it is this machine's own: see
	// intervalPrefix.
	Interval   string `json:",omitempty"`
	Indicators []indicator
	Compares   []compareSpec `json:",omitempty"`
	// IndCollapsed folds away the rows of the indicators over the candles;
	// CompareAutoPct is that a comparison switched the scale to percent,
	// which taking the last one off switches back.
	IndCollapsed   bool `json:",omitempty"`
	CompareAutoPct bool `json:",omitempty"`
	// Spacing is the zoom, how many DIPs a bar takes; 0 for the default. It is
	// this machine's own: see tabItem.
	Spacing float32 `json:",omitempty"`
	// Offset is the room right of the newest bar, in bars, as the chart was
	// left; nil for the settings' own margin (Chart.RightBars), which is not
	// the same as 0, the newest bar at the right edge. Like Spacing it is
	// this machine's own: see tabItem.
	Offset *float32 `json:",omitempty"`
}

// tabSettings are a tab of the chart area: a layout with its charts, the
// one the toolbar acts on, what they sync and the splits as dragged. It is
// the settings' own fields, one tab's worth: see tabs.go.
type tabSettings struct {
	// ID tells the tab whose indicators are its on the user's other machines.
	// Those from before it are numbered from 1, so that the first tab of each
	// machine is one tab; a new one is this machine's alone.
	ID     int64  `json:",omitzero"`
	Layout string `json:",omitempty"`
	Charts []chartSettings
	Active int
	Sync   syncSettings
	Splits [][]float64 `json:",omitempty"`
	// Name is what the user calls the tab, nil if never named and "" for its
	// name taken off again: a machine of before the names syncs none, which
	// leaves the one here.
	Name *string `json:",omitempty"`
	// Deck is the watchlist the tab shows, "" for the one by market and nil in
	// a file from before each tab had its own. It is this machine's own: see
	// tabItem.
	Deck *string `json:",omitempty"`
}

// savedSettings are what the file holds: the settings, and the active
// chart as versions before the layouts kept the one chart.
type savedSettings struct {
	settings
	Symbol     string
	Interval   string
	Indicators []indicator
}

func defaultSettings() settings {
	return settings{
		Charts:       []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}},
		Sync:         syncSettings{Crosshair: true},
		Watch:        []string{"BTCUSDT", "ETHUSDT", "SOLUSDT", "BNBUSDT", "XRPUSDT", "DOGEUSDT", "SUIUSDT", "ADAUSDT"},
		Chart:        defaultStyle(),
		Magnet:       true,
		AutoUpdate:   true,
		KlineCacheMB: defaultKlineCacheMB,
		FavTools:     []string{"trend", "hline", "rect", "fib", "long", "short"},
		FavBar:       true,
		FavX:         1,
		FavY:         0.01,
		DrawBarX:     0.5,
		FavIntervals: slices.Clone(defaultFavIntervals),
		Paper:        paperSettings{Acct: newPaperAccount(paperDefaultCapital, 1)},
		RealBarX:     0.5,
		RealBarY:     1,
		PaperBarX:    0.5,
		PaperBarY:    1,
		ReplayBarX:   0.5,
		ReplayBarY:   1,
		AutoTrade: autoTradeSettings{
			SizeMode: "percent", SizePct: 0.5,
			SignalMessage: defaultSignalMessage,
		},
	}
}

func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(appDir(dir), "settings.json")
}

// appDir is OpenBar's folder in base. OpenBar was Candle up to 0.6.1: the
// first time, Candle's folder becomes OpenBar's, with the settings, the
// drawings, the indicators and the window's place; if it cannot be moved it
// stays in use, so nothing saved is lost.
func appDir(base string) string {
	dir, old := filepath.Join(base, "OpenBar"), filepath.Join(base, "Candle")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	if _, err := os.Stat(old); err != nil {
		return dir
	}
	if os.Rename(old, dir) != nil {
		return old
	}
	return dir
}

// vault is the system's credential store, where the settings' secrets
// (vaulted) and the exchanges' keys are kept; nil, as in the tests, keeps them in their files,
// which only the user can read. main sets it.
var vault secret.Store

// vaultedSecret is one of the settings' secrets: its key in the vault, the
// field it is in, and the one that names the vault, the secret's blank, where
// the file leaves it there.
type vaultedSecret struct {
	key        string
	secret, in *string
}

func (s *settings) vaulted() []vaultedSecret {
	return []vaultedSecret{
		{"tq-pass", &s.TqPass, &s.TqPassIn},
		{"proxy-pass", &s.Proxy.Pass, &s.Proxy.PassIn},
		{"oanda-token", &s.Oanda.Token, &s.Oanda.TokenIn},
		{"twelve-key", &s.TwelveData.Key, &s.TwelveData.KeyIn},
		{"mail-pass", &s.Mail.Pass, &s.Mail.PassIn},
	}
}

// loadSettings reads the file; what is missing or damaged keeps its default.
// The secrets come from the vault, and a file from before the vault had them
// has them moved there, and out of the file, as it is read.
func loadSettings(file string) settings {
	data, _ := os.ReadFile(file)
	s := parseSettings(data)
	if vault == nil {
		return s
	}
	plain := false
	for _, v := range s.vaulted() {
		if *v.in == "" {
			plain = plain || *v.secret != ""
		} else if secret, err := vault.Get(v.key); err == nil {
			*v.secret, *v.in = secret, ""
		}
	}
	if plain {
		saveSettings(file, s)
	}
	return s
}

// parseSettings are the settings data holds, as a settings file or a
// bundle has them; what is missing or damaged keeps its default. Data from
// before the layouts has the one chart.
func parseSettings(data []byte) settings {
	saved := savedSettings{settings: defaultSettings()}
	saved.Charts = nil
	json.Unmarshal(data, &saved)
	s := saved.settings
	s.AShareSource = s.AShareSource.Normalized()
	var legacy struct {
		Unadjusted bool
		Adjustment *market.PriceAdjustment
	}
	json.Unmarshal(data, &legacy)
	if legacy.Adjustment == nil && legacy.Unadjusted {
		s.Adjustment = market.AdjustmentNone
	}
	s.Adjustment = s.Adjustment.Normalized()
	s.KlineCacheMB = normalizedKlineCacheMB(s.KlineCacheMB)
	if len(s.Charts) == 0 {
		s.Charts = []chartSettings{{Symbol: saved.Symbol, Interval: saved.Interval, Indicators: saved.Indicators}}
	}
	s.Charts = s.Charts[:min(len(s.Charts), maxCells)]
	for i := range s.Charts {
		s.Charts[i].fix()
	}
	s.Active = min(max(s.Active, 0), len(s.Charts)-1)
	s.Chart.fix()
	for sym, ds := range s.Drawings { // what a damaged file holds that cannot be drawn
		s.Drawings[sym] = slices.DeleteFunc(ds, func(d drawing) bool {
			t, ok := toolOf(d.Kind)
			if t.points <= 0 { // a brush's stroke, a path: two points at least
				return !ok || len(d.Pts) < 2
			}
			return !ok || len(d.Pts) != t.points
		})
	}
	seen := map[string]bool{}
	s.FavTools = slices.DeleteFunc(s.FavTools, func(k string) bool {
		_, ok := starToolOf(k)
		drop := !ok || seen[k]
		seen[k] = true
		return drop
	})
	for _, f := range []*float64{&s.FavX, &s.FavY, &s.DrawBarX, &s.DrawBarY, &s.RealBarX, &s.RealBarY, &s.PaperBarX, &s.PaperBarY, &s.ReplayBarX, &s.ReplayBarY} {
		*f = min(max(*f, 0), 1)
	}
	s.CustomIntervals = slices.DeleteFunc(s.CustomIntervals, func(k string) bool {
		iv, ok := intervalOf(k)
		return !ok || !iv.custom()
	})
	slices.Sort(s.CustomIntervals)
	s.CustomIntervals = slices.Compact(s.CustomIntervals)
	s.FavIntervals = favIntervals(s.FavIntervals, s.CustomIntervals)
	s.Alerts = slices.DeleteFunc(s.Alerts, func(al priceAlert) bool { return !al.valid() })
	for sym, ns := range s.Notes {
		ns = slices.DeleteFunc(ns, func(n chartNote) bool { return !n.valid() })
		if len(ns) == 0 {
			delete(s.Notes, sym)
		} else {
			s.Notes[sym] = ns
		}
	}
	if s.LocalAPIPort != 0 && (s.LocalAPIPort < 1 || s.LocalAPIPort > 65535) {
		s.LocalAPIPort = defaultLocalAPIPort
	}
	if strings.TrimSpace(s.AutoTrade.SignalMessage) == "" {
		s.AutoTrade.SignalMessage = defaultSignalMessage
	}
	s.Paper.Acct.fix()
	fixKept(&s)
	fixTabs(&s)
	fixWindows(&s)
	return s
}

// favIntervals is keys as the top bar shows them: bar sizes of intervals
// or custom, once each, in the menu's order; none starred, the default
// ones.
func favIntervals(keys, custom []string) []string {
	var out []string
	for _, iv := range intervalsWith(custom) {
		if slices.Contains(keys, iv.key) {
			out = append(out, iv.key)
		}
	}
	if len(out) == 0 {
		return slices.Clone(defaultFavIntervals)
	}
	return out
}

// fix gives a chart missing its market or its bars the default ones.
func (cs *chartSettings) fix() {
	if _, ok := intervalOf(cs.Interval); !ok {
		cs.Interval = "1h"
	}
	if cs.Symbol == "" {
		cs.Symbol = "BTCUSDT"
	}
	cs.Indicators = fixIndicators(cs.Indicators)
	cs.Compares = fixCompares(cs.Compares, cs.Symbol)
	if cs.Spacing != 0 {
		cs.Spacing = min(max(cs.Spacing, minSpacing), fpMaxSpacing)
	}
	if cs.Offset != nil && *cs.Offset < 0 {
		cs.Offset = nil // a view of the past opens at the newest bar
	}
}

var settingsJSON = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// saveSettings writes beside the file and renames over it, so a crash halfway
// leaves the old one. An empty name saves nothing, for the tests. On Windows
// an antivirus or a synced folder can hold the file a moment, failing the
// rename: it is tried a few more times, 150ms in all. The file and its
// folder are the user's alone (0600, 0700), whatever they were before, and
// the secrets go into the vault when there is one.
func saveSettings(file string, s settings) error {
	if file == "" {
		return nil
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	saved := savedSettings{settings: s}
	if vault != nil {
		for _, v := range saved.vaulted() {
			switch {
			case *v.secret != "":
				if vault.Set(v.key, *v.secret) == nil {
					*v.secret, *v.in = "", vault.BackendName()
				}
			case *v.in == "":
				vault.Delete(v.key)
			}
		}
	}
	if len(s.Charts) > 0 {
		cs := s.Charts[min(max(s.Active, 0), len(s.Charts)-1)]
		saved.Symbol, saved.Interval, saved.Indicators = cs.Symbol, cs.Interval, cs.Indicators
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	buf := settingsJSON.Get().(*bytes.Buffer)
	buf.Reset()
	if err = json.Indent(buf, data, "", "  "); err == nil {
		err = writeAtomic(file, buf.Bytes(), 0o600)
	}
	settingsJSON.Put(buf)
	return err
}

// writeAtomic writes data beside file and renames it over file, tried a few
// times as saveSettings says. The file ends with perm, a tmp left behind
// by a crash with other bits included.
func writeAtomic(file string, data []byte, perm os.FileMode) error {
	tmp := file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if err = f.Chmod(perm); err == nil {
		_, err = f.Write(data)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		err := os.Rename(tmp, file)
		if err == nil {
			return nil
		}
		if wait > 80*time.Millisecond {
			os.Remove(tmp)
			return err
		}
		time.Sleep(wait)
	}
}
