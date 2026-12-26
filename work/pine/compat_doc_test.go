package pine

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// docs/pine-compatibility.md is made by compiling each name of TradingView's
// Pine v5/v6 reference below and reading what the compiler says: rerun with
// -update-compat after a change to the language, and this test fails until
// the file says what the code does.

var updateCompat = flag.Bool("update-compat", false, "rewrite docs/pine-compatibility.md from the compiler")

const compatDoc = "../../docs/pine-compatibility.md"

// pineReference are names of TradingView's Pine reference, by namespace: a
// function's ends with "(".
var pineReference = []struct{ ns, names string }{
	{"ta", "accdist alma( atr( barssince( bb( bbw( cci( change( cmo( cog( correlation( cross( crossover( crossunder( cum( dev( dmi( ema( falling( highest( highestbars( hma( iii kc( kcw( linreg( lowest( lowestbars( macd( max( median( mfi( min( mode( mom( nvi obv percentile_linear_interpolation( percentile_nearest_rank( percentrank( pivot_point_levels( pivothigh( pivotlow( pvi pvt range( rising( rma( roc( rsi( sar( sma( stdev( stoch( supertrend( swma( tr tr( tsi( valuewhen( variance( vwap vwap( vwma( wad wma( wpr( wvad"},
	{"math", "abs( acos( asin( atan( avg( ceil( cos( e exp( floor( log( log10( max( min( phi pi pow( random( round( round_to_mintick( rphi sign( sin( sqrt( sum( tan( todegrees( toradians("},
	{"str", "contains( endswith( format( format_time( length( lower( match( pos( repeat( replace( replace_all( split( startswith( substring( tonumber( tostring( trim( upper("},
	{"array", "abs( avg( binary_search( clear( concat( copy( covariance( every( fill( first( from( get( includes( indexof( insert( join( last( lastindexof( max( median( min( mode( new_bool( new_box( new_color( new_float( new_int( new_label( new_line( new_string( percentile_linear_interpolation( percentrank( pop( push( range( remove( reverse( set( shift( size( slice( some( sort( sort_indices( standardize( stdev( sum( unshift( variance("},
	{"matrix", "add_row( columns( det( get( inv( mult( new( rows( set( transpose("},
	{"map", "clear( contains( get( keys( new( put( remove( size( values("},
	{"request", "currency_rate( dividends( earnings( economic( financial( quandl( security( security_lower_tf( seed( splits("},
	{"strategy", "cancel( cancel_all( close( close_all( closedtrades closedtrades.entry_price( entry( equity exit( grossloss grossprofit initial_capital losstrades max_drawdown netprofit openprofit opentrades opentrades.entry_price( order( position_avg_price position_size risk.allow_entry_in( wintrades"},
	{"line", "all copy( delete( get_price( get_x1( get_x2( get_y1( get_y2( new( set_color( set_extend( set_style( set_width( set_xy1( set_xy2("},
	{"box", "all copy( delete( get_bottom( get_left( get_right( get_top( new( set_bgcolor( set_border_color( set_lefttop( set_rightbottom( set_text("},
	{"label", "all copy( delete( get_text( get_x( get_y( new( set_color( set_size( set_style( set_text( set_textcolor( set_tooltip( set_xy("},
	{"table", "all cell( cell_set_bgcolor( cell_set_text( clear( delete( merge_cells( new( set_position("},
	{"polyline", "all delete( new("},
	{"linefill", "all delete( get_line1( new( set_color("},
	{"chart.point", "copy( from_index( from_time( new( now("},
	{"input", "bool( color( enum( float( int( price( session( source( string( symbol( text_area( time( timeframe("},
	{"timeframe", "change( from_seconds( in_seconds( isdaily isintraday isminutes ismonthly isseconds isticks isweekly main_period multiplier period"},
	{"ticker", "heikinashi( inherit( kagi( linebreak( modify( new( pointfigure( renko( standard("},
	{"syminfo", "basecurrency currency description mintick pointvalue prefix root session ticker tickerid timezone type"},
	{"barstate", "isconfirmed isfirst ishistory islast islastconfirmedhistory isnew isrealtime"},
	{"color", "b( from_gradient( g( new( r( rgb( t("},
}

// pineSyntax are pieces of the language, each a script body that uses it.
var pineSyntax = []struct{ name, body string }{
	{"var / varip", "var float a = 0.\nvarip float b = 0.\nplot(a + b)"},
	{"if / else", "x = if close > open\n    1\nelse\n    0\nplot(x)"},
	{"switch", "x = switch\n    close > open => 1\n    => 0\nplot(x)"},
	{"for / for…in / while", "s = 0.\nfor i = 0 to 3\n    s += i\nfor v in array.from(1, 2)\n    s += v\nwhile s > 100\n    s -= 1\nplot(s)"},
	{"functions and tuples", "f(x) => [x, x * 2]\n[a, b] = f(close)\nplot(a + b)"},
	{"methods", "type pivot\n    float price\nmethod twice(pivot p) => p.price * 2\np = pivot.new(close)\nplot(p.twice())"},
	{"types (UDT)", "type pivot\n    float price\np = pivot.new(close)\nplot(p.price)"},
	{"array<float> generics", "a = array.new<float>()\nplot(a.size())"},
	{"array<string>", "a = array.new<string>()\nplot(a.size())"},
	{"matrix<float>", "m = matrix.new<float>(2, 2)\nplot(0)"},
	{"map<string, float>", "m = map.new<string, float>()\nplot(0)"},
	{"enum", "enum Side\n    long\n    short\nplot(0)"},
	{"import", "import TradingView/ta/7 as t\nplot(0)"},
	{"export (libraries)", "export f(float x) => x\nplot(0)"},
}

type compatStatus int

const (
	compatYes compatStatus = iota
	compatSkipped
	compatNo
)

// probe is what the compiler makes of a script: unknown or refused names
// are not supported; warnings that it skips something are skipped.
func probe(src string) compatStatus {
	s, err := Compile(src)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "不认识") || strings.Contains(msg, "不支持") {
			return compatNo
		}
		return compatYes // known, only its arguments wrong
	}
	for _, w := range s.Warnings {
		if strings.Contains(w.Msg, "跳过") {
			return compatSkipped
		}
	}
	return compatYes
}

func probeName(ns, name string) compatStatus {
	head := "//@version=6\nindicator(\"probe\")\n"
	if ns == "strategy" {
		head = "//@version=6\nstrategy(\"probe\")\n"
	}
	full := ns + "." + name
	if fn, ok := strings.CutSuffix(full, "("); ok {
		return probe(head + "x = " + fn + "()\nplot(0)")
	}
	return probe(head + "x = " + full + "\nplot(0)")
}

func compatibilityDoc() string {
	var b strings.Builder
	b.WriteString(`# Pine Script compatibility

This file is generated by ` + "`go test ./pine -run TestCompatibilityDoc -update-compat`" + `,
which compiles every name below with OpenBar's Pine compiler (` + "`work/pine/`" + `) and
records what it says. ` + "`go test ./pine`" + ` fails while this file and the compiler disagree.

- **Supported**: the compiler knows the name (a call may still need its arguments).
- **Skipped**: the script runs; OpenBar warns and leaves that call out.
- **Not supported**: the script does not compile; the error names the call.

## Syntax

| Feature | Status |
|---|---|
`)
	label := map[compatStatus]string{compatYes: "Supported", compatSkipped: "Skipped", compatNo: "Not supported"}
	for _, f := range pineSyntax {
		fmt.Fprintf(&b, "| %s | %s |\n", f.name, label[probe("//@version=6\nindicator(\"probe\")\n"+f.body)])
	}
	b.WriteString("\n## Namespaces\n\n| Namespace | Supported | Skipped | Not supported |\n|---|---|---|---|\n")
	for _, ref := range pineReference {
		var by [3][]string
		for _, name := range strings.Fields(ref.names) {
			st := probeName(ref.ns, name)
			by[st] = append(by[st], "`"+name+"`")
		}
		cell := func(xs []string) string {
			if len(xs) == 0 {
				return "—"
			}
			return strings.Join(xs, " ")
		}
		fmt.Fprintf(&b, "| `%s.*` | %s | %s | %s |\n", ref.ns, cell(by[compatYes]), cell(by[compatSkipped]), cell(by[compatNo]))
	}
	b.WriteString(`
## Known differences from TradingView

- ` + "`request.security`" + ` on another market or a shorter interval loads those bars in
  the app and aligns them by close time: with ` + "`barmerge.lookahead_off`" + ` a chart bar
  sees only the bars closed by its own close, never a forming one; with
  ` + "`lookahead_on`" + ` it takes the bar holding its open; ` + "`gaps_on`" + ` shows a value only
  where a new bar arrives. Without a data source (` + "`pinecheck`" + `) such a call
  stops the script with an error instead of falling back to the chart's bars.
- Symbols follow OpenBar's names: ` + "`BINANCE:ETHUSDT`" + ` is ` + "`ETHUSDT`" + `,
  ` + "`NASDAQ:AAPL`" + ` is ` + "`US:AAPL`" + `, ` + "`OANDA:XAUUSD`" + ` is ` + "`Oanda:XAUUSD`" + `;
  ` + "`TVC:DXY`" + ` and ` + "`US:SPY`" + ` are used as written.
- A Bar Replay gives ` + "`request.security`" + ` only the bars closed by the replay's bar.
- ` + "`request.security_lower_tf`" + ` evaluates a scalar number, bool, color or string,
  or a numeric tuple, on real requested bars. It returns one array per expression
  component, ordered by opening time, containing only intrabars wholly within
  that chart bar. Numeric tuples returned by user functions are supported;
  collections and object IDs cannot cross machines. Strings are interned in the
  parent machine. Dynamic timeframes are supported; an empty or equal timeframe
  on the chart's own symbol uses the chart's bars.
- A larger timeframe stops ` + "`request.security_lower_tf`" + ` with an error unless
  ` + "`ignore_invalid_timeframe=true`" + `, which returns ` + "`na`" + ` array IDs, including
  each component of a tuple. Missing intrabars, an empty feed or a pending feed
  produce empty arrays. A missing data source is an error; source failures are
  errors unless ` + "`ignore_invalid_symbol=true`" + `, which produces empty arrays.
- Lower-timeframe realtime results follow OpenBar's closed-only alignment:
  the newest external bar is excluded while it has no following bar and closes
  after the developing chart bar's open. An equal timeframe excludes the current
  developing chart bar. This differs from TradingView's realtime behavior.
  External data revisions invalidate cached history before incremental execution.
- ` + "`currency`" + ` and ` + "`calc_bars_count`" + ` are accepted but ignored by
  ` + "`request.security_lower_tf`" + `: it does not convert currencies or limit the
  requested history. Intrabar availability depends on OpenBar's data source.

## Every name the compiler registers

<details>
<summary>Functions (ending in <code>(</code>) and variables from the registry</summary>

`)
	names := Names()
	slices.Sort(names)
	for i, n := range names {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "`%s`", n)
	}
	b.WriteString("\n\n</details>\n")
	return b.String()
}

func TestCompatibilityDoc(t *testing.T) {
	got := compatibilityDoc()
	if *updateCompat {
		if err := os.WriteFile(compatDoc, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(compatDoc)
	// Git on Windows checks the file out with CRLF line endings.
	if err != nil || strings.ReplaceAll(string(want), "\r\n", "\n") != got {
		t.Fatalf("%s does not match the compiler: run go test ./pine -run TestCompatibilityDoc -update-compat (%v)", compatDoc, err)
	}
}
