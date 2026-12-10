package pine

import (
	"math"
	"slices"
	"time"

	"candle/lang"
	"candle/market"
)

// Script is a compiled indicator: what it declares, and its code.
type Script struct {
	Title, Short string
	Overlay      bool
	Precision    int    // decimals of its values, -1 as the chart's
	Format       string // "inherit", "price", "volume" or "percent"
	Version      int
	Inputs       []Input
	Plots        []Plot
	Hlines       []Hline
	Fills        []Fill
	Bgs          []Bg
	Barcolors    []Barcolor
	Shapes       []Shape
	Alerts       []AlertCond
	HasAlertCall bool
	// ForceOverlay is that something it draws is drawn over the candles,
	// though the script has a pane of its own: see the items' ForceOverlay.
	ForceOverlay bool
	HasLines     bool
	HasBoxes     bool
	HasLabels    bool
	HasPolylines bool
	HasLineFills bool
	HasTables    bool
	MaxLabels    int // the labels, lines and boxes it keeps: see obj.go
	MaxLines     int
	MaxBoxes     int
	MaxPolylines int
	IsStrategy   bool
	Strategy     StrategyConfig
	Warnings     []*Error // what OpenBar skips

	src      string
	declared bool
	run      []func(*Machine)
	carry    []bool // by buffer: a var's, which a bar starts with as the last one ended
	nstr     int
	arrays   bool  // it makes arrays
	arrSlots []int // the var buffers that hold arrays: what they reach lives on to the next bar
	objects  bool  // it makes labels, lines, boxes, points or objects of its own types
	points   bool  // points
	udts     bool  // objects of its own types
	objSlots []int // the var buffers that hold points or objects of its own types
	nsec     int   // its request.security calls
}

// Input is a setting the script asks for. Its value is a number: a bool's
// 1 or 0, a source's or a string's place in Sources or Options, a color
// packed as Pack does.
type Input struct {
	Kind           string // "int", "float", "bool", "source", "string", "color"
	Title          string
	Def            float64
	Min, Max, Step float64 // NaN when not given
	Options        []string
	NumOptions     []float64
	Fixed          string // a string input without options: not to be set
	Tooltip        string
	Quiet          bool // its display leaves out the status line: not listed in the legend
	// Group heads the inputs it is given to in the settings; those of one
	// Inline share a line there.
	Group, Inline string
}

// Sources are what input.source picks from.
var Sources = []string{"close", "open", "high", "low", "hl2", "hlc3", "ohlc4", "hlcc4", "volume"}

// Plot styles.
const (
	StyleLine = iota
	StyleLineBr
	StyleStep
	StyleHistogram
	StyleColumns
	StyleCircles
	StyleCross
	StyleArea
	StyleAreaBr
	StyleStepBr
)

// Plot is a series the script draws.
type Plot struct {
	Title    string
	Color    uint32 // the color it starts with, when it has one color
	Dynamic  bool   // its color changes from bar to bar
	Style    int
	Width    float64
	Histbase float64
	Hidden   bool // display.none: worked out, not drawn
	// ForceOverlay draws it over the candles, its script in a pane.
	ForceOverlay bool
}

// Line styles.
const (
	LineSolid = iota
	LineDashed
	LineDotted
)

// Hline is a level across the pane.
type Hline struct {
	Title string
	Color uint32
	Style int
	Width float64
}

// Fill shades the space between two plots, or two levels.
type Fill struct {
	Title            string
	A, B             int
	Levels, Gradient bool // Levels means A and B are hlines
	Hidden           bool
}

// Bg colors the bars' background.
type Bg struct {
	Title        string
	ForceOverlay bool // over the candles, its script in a pane
}

// Barcolor colors the candles.
type Barcolor struct{ Title string }

// AlertCond is one alertcondition declared by the script.
type AlertCond struct {
	Title, Message string
}

// AlertCall is a bar on which the script called alert().
type AlertCall struct {
	Bar       int
	Message   string
	CloseOnly bool
}

// Shape kinds, locations and sizes.
const (
	ShapeTriangleUp = iota
	ShapeTriangleDown
	ShapeCircle
	ShapeCross
	ShapeXCross
	ShapeArrowUp
	ShapeArrowDown
	ShapeLabelUp
	ShapeLabelDown
	ShapeSquare
	ShapeDiamond
	ShapeFlag
	ShapeChar
)

const (
	LocAboveBar = iota
	LocBelowBar
	LocTop
	LocBottom
	LocAbsolute
)

// Shape marks bars where its series holds, as plotshape, plotchar and
// plotarrow do.
type Shape struct {
	Title     string
	Style     int
	Char      string
	Location  int
	Size      int // 0 auto, 1 tiny … 5 huge
	Text      string
	TextColor uint32
	Arrow     bool // plotarrow's: up below the bar when positive, down above it when negative
	// ForceOverlay draws it over the candles, its script in a pane.
	ForceOverlay bool
}

// Env is what a script knows of the chart it runs on.
type Env struct {
	Tick        float64 // syminfo.mintick
	MinContract float64 // syminfo.mincontract, the exchange's minimum order unit
	FgColor     uint32  // chart.fg_color, packed RGBA; zero uses the light default
	BgColor     uint32  // chart.bg_color, packed RGBA; zero uses the light default
	Ticker      string
	IntervalMs  int64
	Period      string // timeframe.period: "1", "60", "240", "D", "W"
	Loc         *time.Location
	DayOf       func(t int64) int64 // which trading day the bar opening at t is in
	LastClosed  bool                // whether the newest bar is complete
}

// Machine runs a script on bars and holds what it worked out.
type Machine struct {
	Plots       [][]float64 // by plot then bar, NaN for none
	PlotColors  [][]float64 // packed colors, NaN for none: not drawn
	PlotOffset  []int       // bars to the right each plot is drawn
	PlotWidth   []float64
	HlinePrice  []float64
	HlineColor  []float64
	FillColors  [][]float64
	FillTopVal  [][]float64
	FillBotVal  [][]float64
	FillTopCol  [][]float64
	FillBotCol  [][]float64
	BgColors    [][]float64
	BgOff       []int // bars to the right each background is drawn
	BarColors   [][]float64
	BarColorOff []int
	ShapeVals   [][]float64
	ShapeCols   [][]float64
	// ShapeTextCols are the shapes' text colors by bar, NaN where the
	// shape's TextColor holds.
	ShapeTextCols [][]float64
	ShapeOff      []int
	AlertVals     [][]float64
	// Display is where this run shows the plots, levels, fills, backgrounds
	// and shapes whose display leaves something out, by key ("plot:0",
	// "hline:1"): bits of DisplayPane and the others. See Shows.
	Display map[string]int
	// ShowLast are the newest bars the items given show_last are drawn on,
	// by the keys of Off.
	ShowLast   map[string]int
	AlertCalls []AlertCall
	Logs       []LogEntry // the newest maxLogs, oldest first
	Strategy   *StrategyResult
	Err        error // what stopped it

	s          *Script
	bars       []market.Bar
	env        Env
	inputs     []float64
	i, n       int
	buf        [][]float64
	str        []string
	jump       int
	strat      *strategyState
	arrs       arrays // by id
	obj        objects
	saved      arrays          // arrs as the newest bar began, to run it again from
	savedOb    objects         // and obj
	savedStrat *strategyState  // and strat
	savedAt    int             // that bar
	lastFrom   int             // actual start bar of the last Run, for tests
	secs       map[int]*secRun // request.security's longer bars and values, by call
	parent     *Machine        // the script's, for request.security's expression: what it reads of it
}

// Shows is whether item key shows in where (DisplayPane, DisplayStatusLine,
// DisplayPriceScale) on this run.
func (m *Machine) Shows(key string, where int) bool {
	d, ok := m.Display[key]
	return !ok || d&where != 0
}

// Source is the script's text.
func (s *Script) Source() string { return s.src }

// Bars is how many bars the machine has run on.
func (m *Machine) Bars() int { return m.n }

// RunError is a problem met running a script, on a bar.
type RunError struct {
	Bar int
	Msg string
}

func (e *RunError) Error() string { return e.Msg }

const loopLimit = 200_000

func (m *Machine) loop(n int) {
	if n >= loopLimit {
		panic(&RunError{Bar: m.i, Msg: lang.F("循环跑了 %d 次还没停，OpenBar 把它停下了", loopLimit)})
	}
}

// Run works the script out on bars with the inputs given, from bar from on:
// the bars before it must be those m ran on last. A nil machine, or one of
// another script, starts again from the first bar.
func (s *Script) Run(m *Machine, bars []market.Bar, inputs []float64, from int, env Env) (out *Machine) {
	if m == nil || m.s != s || m.Err != nil || from < 0 || from > m.n {
		m, from = &Machine{s: s}, 0
	}
	// Arrays, objects, and strategy state change in place: the newest bar
	// runs again from them as they were saved when it began.
	keepAO := s.arrays || s.objects
	keeps := keepAO || s.IsStrategy
	if keeps && from > 0 {
		ok := from == m.savedAt &&
			(!keepAO || m.saved.byID != nil) &&
			(!s.IsStrategy || m.savedStrat != nil)
		if ok {
			if keepAO {
				m.arrs, m.obj = m.saved.clone(), m.savedOb.clone()
			}
			if s.IsStrategy {
				m.strat = m.savedStrat.clone()
			}
		} else {
			from = 0
		}
	}
	if from == 0 {
		m.arrs, m.obj = arrays{byID: map[int][]float64{}}, objects{}
		m.saved, m.savedOb, m.savedStrat, m.savedAt = arrays{}, objects{}, nil, -1
		m.Strategy = nil
		m.AlertCalls, m.Logs = nil, nil
		if m.strat != nil {
			m.strat.signals = nil
		}
		if s.IsStrategy {
			m.strat = newStrategyState(s.Strategy, len(bars))
		} else {
			m.strat = nil
		}
	} else {
		if m.strat != nil {
			m.strat.ensureLen(len(bars), from)
		}
		keep := m.AlertCalls[:0]
		for _, ac := range m.AlertCalls {
			if ac.Bar < from {
				keep = append(keep, ac)
			}
		}
		m.AlertCalls = keep
		m.Logs = slices.DeleteFunc(m.Logs, func(l LogEntry) bool { return l.Bar >= from })
		if m.strat != nil {
			m.strat.signals = slices.DeleteFunc(m.strat.signals, func(s StrategySignal) bool { return s.Bar >= from })
		}
	}
	m.lastFrom = from
	out = m
	n := len(bars)
	m.bars, m.env, m.inputs, m.n = bars, env, s.fitInputs(inputs), n
	if env.Loc == nil {
		m.env.Loc = time.UTC
	}
	if from == 0 {
		m.str = make([]string, s.nstr)
		m.secs = nil
	}
	grow := func(b []float64) []float64 {
		if cap(b) < n {
			g := make([]float64, n, n+n/4+64)
			copy(g, b[:min(from, len(b))])
			return g
		}
		return b[:n]
	}
	growAll := func(bs [][]float64, k int) [][]float64 {
		if len(bs) != k {
			bs = make([][]float64, k)
		}
		for j := range bs {
			bs[j] = grow(bs[j])
		}
		return bs
	}
	m.buf = growAll(m.buf, len(s.carry))
	m.Plots = growAll(m.Plots, len(s.Plots))
	m.PlotColors = growAll(m.PlotColors, len(s.Plots))
	m.FillColors = growAll(m.FillColors, len(s.Fills))
	m.FillTopVal = growAll(m.FillTopVal, len(s.Fills))
	m.FillBotVal = growAll(m.FillBotVal, len(s.Fills))
	m.FillTopCol = growAll(m.FillTopCol, len(s.Fills))
	m.FillBotCol = growAll(m.FillBotCol, len(s.Fills))
	m.BgColors = growAll(m.BgColors, len(s.Bgs))
	m.BarColors = growAll(m.BarColors, len(s.Barcolors))
	m.ShapeVals = growAll(m.ShapeVals, len(s.Shapes))
	m.ShapeCols = growAll(m.ShapeCols, len(s.Shapes))
	m.ShapeTextCols = growAll(m.ShapeTextCols, len(s.Shapes))
	m.AlertVals = growAll(m.AlertVals, len(s.Alerts))
	if len(m.PlotOffset) != len(s.Plots) {
		m.PlotOffset, m.PlotWidth = make([]int, len(s.Plots)), make([]float64, len(s.Plots))
		for j, p := range s.Plots {
			m.PlotWidth[j] = p.Width
		}
	}
	if len(m.HlinePrice) != len(s.Hlines) {
		m.HlinePrice = make([]float64, len(s.Hlines))
		m.HlineColor = make([]float64, len(s.Hlines))
	}
	if len(m.ShapeOff) != len(s.Shapes) {
		m.ShapeOff = make([]int, len(s.Shapes))
	}
	if len(m.BgOff) != len(s.Bgs) {
		m.BgOff = make([]int, len(s.Bgs))
	}
	if len(m.BarColorOff) != len(s.Barcolors) {
		m.BarColorOff = make([]int, len(s.Barcolors))
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*RunError); ok {
				m.Err = e
				return
			}
			m.Err = &RunError{Bar: m.i, Msg: lang.F("脚本出错：%v", r)}
		}
	}()
	for i := from; i < n; i++ {
		m.i = i
		for b, carry := range s.carry {
			if carry && i > 0 {
				m.buf[b][i] = m.buf[b][i-1]
			} else {
				m.buf[b][i] = math.NaN()
			}
		}
		for _, out := range [][][]float64{m.Plots, m.PlotColors, m.FillColors, m.FillTopVal, m.FillBotVal, m.FillTopCol, m.FillBotCol, m.BgColors, m.BarColors, m.ShapeVals, m.ShapeCols, m.ShapeTextCols, m.AlertVals} {
			for _, o := range out {
				o[i] = math.NaN()
			}
		}
		m.jump = 0
		if keeps && i == n-1 && (i != m.savedAt || (keepAO && m.saved.byID == nil) || (m.strat != nil && m.savedStrat == nil)) {
			m.savedAt = i
			if keepAO {
				m.saved, m.savedOb = m.arrs.clone(), m.obj.clone()
			}
			if m.strat != nil {
				m.savedStrat = m.strat.clone()
			}
		}
		if m.strat != nil {
			m.strat.beforeBar(i, bars[i], m.tick())
		}
		runBlock(m, s.run)
		if m.strat != nil {
			m.strat.afterBar(i, bars[i], m.tick())
		}
		if s.arrays || s.points || s.udts {
			m.sweep()
		}
	}
	if m.strat != nil {
		m.Strategy = m.strat.finalize(bars, m.env)
	}
	return m
}

// fitInputs is inputs as many as the script has, the defaults filling in.
func (s *Script) fitInputs(in []float64) []float64 {
	out := make([]float64, len(s.Inputs))
	for j, d := range s.Inputs {
		out[j] = d.Def
		if j < len(in) && !math.IsNaN(in[j]) {
			out[j] = in[j]
		}
	}
	return out
}

// Source is the series bar values key names.
func (m *Machine) source(key string) float64 {
	b := m.bars[m.i]
	return sourceOf(b, key)
}

func sourceOf(b market.Bar, key string) float64 {
	switch key {
	case "open":
		return b.O
	case "high":
		return b.H
	case "low":
		return b.L
	case "hl2":
		return (b.H + b.L) / 2
	case "hlc3":
		return (b.H + b.L + b.C) / 3
	case "ohlc4":
		return (b.O + b.H + b.L + b.C) / 4
	case "hlcc4":
		return (b.H + b.L + 2*b.C) / 4
	case "volume":
		return b.V
	}
	return b.C
}

// Pack is a color as scripts keep it.
func Pack(r, g, b, a uint8) float64 {
	return float64(uint32(r)<<24 | uint32(g)<<16 | uint32(b)<<8 | uint32(a))
}

// Unpack is a packed color's channels; ok is false for na.
func Unpack(v float64) (r, g, b, a uint8, ok bool) {
	if math.IsNaN(v) || v < 0 || v > math.MaxUint32 {
		return 0, 0, 0, 0, false
	}
	u := uint32(v)
	return uint8(u >> 24), uint8(u >> 16), uint8(u >> 8), uint8(u), true
}

// Truth is whether a value counts as true: neither 0 nor na.
func Truth(v float64) bool { return truth(v) }

// Bar is bar i the machine ran on.
func (m *Machine) Bar(i int) market.Bar { return m.bars[i] }

func (m *Machine) root() *Machine {
	for m.parent != nil {
		m = m.parent
	}
	return m
}
