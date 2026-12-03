<div align="center">

<img src="work/assets/icon.png" width="128" height="128" alt="OpenBar app icon">

# OpenBar

**The Best Open-Source Native TradingView Alternative for Desktop Charting (Windows &amp; macOS)**

**English** · [简体中文](README.zh-CN.md) · [Website](https://margbug01.github.io/OpenBar/) · [中文官网](https://margbug01.github.io/OpenBar/zh.html) · [Download Latest](https://github.com/margbug01/OpenBar/releases/latest) · [Changelog](CHANGELOG.md)

[![Windows 10 / 11](https://img.shields.io/badge/Windows-10%20%2F%2011-23272e?style=flat-square&logo=windows&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![macOS 12+ Apple Silicon](https://img.shields.io/badge/macOS-12%2B%20Apple%20Silicon-23272e?style=flat-square&logo=apple&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-23272e?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![UI MyGo](https://img.shields.io/badge/UI-MyGo-15624a?style=flat-square)](https://github.com/egoist/mygo)
[![License MIT](https://img.shields.io/badge/license-MIT-15624a?style=flat-square)](LICENSE)
[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/candle)

<img src="docs/screenshots/en/hero.webp" width="900" alt="OpenBar v0.10.0 light and dark desktop interface showing BTC/USDT candlesticks, MA, Volume, MACD, alerts, bar replay, and watchlist">

</div>

> **OpenBar** (formerly Candle through v0.6.1) is built to be **the best free, open-source native desktop alternative to TradingView** for Windows 10/11 and macOS 12+ (Apple Silicon). Written directly in **Go + MyGo** with zero Electron or WebView overhead, no login wall, no subscription paywall, and no API key requirement, OpenBar gives you TradingView-grade charting ergonomics, 28 built-in indicators, Pine Script v5/v6 support, full drawing & risk/reward tools, all 41 multi-chart layouts, background desktop price alerts, and all-timeframe K-line bar replay inside a single lightweight binary (5.5 MB macOS DMG / 7.2 MB Windows ZIP).

## Contents

- [Why OpenBar Is the Best Desktop TradingView Alternative](#why-openbar-is-the-best-desktop-tradingview-alternative)
- [Supported Markets & Data Feeds](#supported-markets--data-feeds)
- [Core Capabilities](#core-capabilities)
- [OpenBar vs. TradingView Desktop](#openbar-vs-tradingview-desktop)
- [Screenshots](#screenshots)
- [Download & Quick Start](#download--quick-start)
- [Keyboard Shortcuts & Controls](#keyboard-shortcuts--controls)
- [Built-in Indicators & Pine Script](#built-in-indicators--pine-script)
- [Known Limitations](#known-limitations)
- [FAQ](#faq)
- [Development, Testing & Release](#development-testing--release)
- [Acknowledgments & License](#acknowledgments--license)

---

## Why OpenBar Is the Best Desktop TradingView Alternative

Most "TradingView alternatives" either wrap a heavy browser tab in Electron, lock basic features (multi-chart layouts, >2 indicators, intraday bar replay, multiple alerts) behind monthly subscriptions, or drop Pine Script compatibility altogether. **OpenBar** solves all three directly at the native desktop level:

- **Zero paywalls on core charting**: All **41 multi-chart layouts** (2–8 panes), unlimited simultaneous indicators, all **12 timeframes** (`1m` to `1M`) plus any custom one (`6m`, `90m`, `2D`…), full-history **Bar Replay**, and background **Desktop Price Alerts** work out of the box for free under the MIT license.
- **True native performance**: Compiled in Go + MyGo with no Chromium/WebView runtime. In headless benchmarks across 3,000 bars with all 28 built-in indicators enabled simultaneously, full recomputation takes **~9 ms** and each live tick updates incrementally in **~5 µs**.
- **Pine Script v5/v6 + TradingView muscle memory**: Pan, wheel zoom, crosshair sync, risk/reward position sizing, 5-color watchlist flags, custom watchlists, global <kbd>⌘K</kbd> search, Shift-drag measure ruler, and Object Tree match TradingView workflows, and you can paste TradingView Pine Script indicators directly from your clipboard.
- **Tiny, private, local-first**: **5.5 MB** macOS Apple Silicon DMG and **7.2 MB** Windows x64 ZIP, zero accounts, zero API keys, zero telemetry, and Ed25519-signed delta updates (~1.3–1.6 MB per release).

---

## Supported Markets & Data Feeds

OpenBar combines **10 global asset classes** in one instant symbol search (<kbd>⌘K</kbd> or start typing anywhere on the chart) and one customizable watchlist:

| Market | Example symbols | Public data source | Latency & behavior |
|---|---|---|---|
| **Crypto Spot** | `BTCUSDT`, `BYBIT:ETHUSDT`, `MEXC:SOLUSDT` | Binance (`data-api.binance.vision`), Bybit v5, MEXC | Real-time WebSocket, 1,300+ Binance spot pairs, configurable daily open anchor |
| **USDT Perpetuals** | `BTCUSDT.P`, `BYBIT:BTCUSDT.P`, `MEXC:ETHUSDT.P` | Binance (`fapi.binance.com`), Bybit, MEXC | Real-time stream with mark price, funding rate, and settlement countdown |
| **CME Futures** | `CME:NQ`, `CME:MNQ`, `CME:ES`, `CME:MES`, `CME:MGC`, `CME:MCL`, `CME:SI` | Yahoo Finance public feed | Real exchange prints (10-min delayed) with **ETH / RTH** session switching |
| **China Futures** | `SHFE:au`, `DCE:i`, `CZCE:SA`, `CFFEX:IF`, `INE:sc`, `GFEX:si`; months like `SHFE:au2606` | Shinnytech market data (TqSdk's DIFF) | Real time, 77 products of all six exchanges with their night sessions; needs a free Shinnytech (快期) account, entered in Settings › Data source |
| **Forex (18 pairs)** | `FX:EURUSD`, `FX:USDJPY`, `FX:USDCNH` | Yahoo Finance (majors, crosses, CNH/CNY/HKD) | London midnight day boundary, daily bars built from hourly feed (730 days), no volume bars |
| **US Stocks & ETFs** | `US:NVDA`, `US:AAPL`, `US:QQQ` | Local Nasdaq symbol list + Yahoo Finance | Intraday market quotes, instant local search, public company icons |
| **China A-Shares & Indices** | `SSE:600795`, `SSE:000001`, `SZSE:399006` | **Eastmoney primary + automatic Tencent failover** | Forward-adjusted prices, per-host cooldown gates, seamless backup when throttled |
| **Hong Kong Equities** | `HKEX:00700`, `HKEX:HSI`, `HKEX:HSTECH` | **Eastmoney primary + automatic Tencent failover** | Forward-adjusted prices aligned to HKEX trading sessions |
| **Korea KOSPI & VIX** | `KRX:000660`, `CBOE:VIX` | Yahoo Finance | KOSPI 20-min delayed, Cboe VIX 15-min delayed |
| **Japan Stocks & Nikkei 225** | `TSE:7203`, `TSE:130A`, `TVC:NI225` | Yahoo Finance + Eastmoney search | Tokyo Stock Exchange 20-min delayed, Nikkei 225 30-min delayed; found by Chinese name (`丰田`) or code (`7203`) |

<details>
<summary>Expand data source notes, proxy handling, and local storage paths</summary>

- **System proxy support**: OpenBar automatically picks up OS system proxy settings (Windows Network Proxy / macOS System Settings › Proxy) and `HTTPS_PROXY` / `HTTP_PROXY` environment variables without restarting.
- **US stocks & logos**: Full Nasdaq ticker list refreshes weekly from `www.nasdaqtrader.com` into local cache; company icons load once from Financial Modeling Prep public logos; crypto icons cache locally from Binance public assets.
- **China & HK dual-source failover**: Eastmoney `push2` (quotes) and `push2his` (K-lines) use independent host-level cooldown gates. Whenever Eastmoney rejects connections or enters cooldown, OpenBar transparently switches to Tencent (`web.ifzq.gtimg.cn` / `ifzq.gtimg.cn` / `qt.gtimg.cn`) for K-lines, live polling, quotes, and symbol metadata, and switches back once Eastmoney recovers.
- **China futures**: OpenBar logs in to Shinnytech's market data with your free [Shinnytech account](https://www.shinnytech.com/register-intro/) (Settings › Data source), as their TqSdk does. `SHFE:au` follows the main contract as it rolls over (`KQ.m@SHFE.au`); `SHFE:au2606` is that month. The account is kept in `settings.json` as typed.
- **Local storage paths**:
  - Settings, watchlists, drawings, alerts, layouts: Windows `%APPDATA%\OpenBar\settings.json`, macOS `~/Library/Application Support/OpenBar/settings.json`.
  - Icon & symbol cache: Windows `%LOCALAPPDATA%\OpenBar`, macOS `~/Library/Caches/OpenBar`.

</details>

---

## Core Capabilities

### 1. TradingView-Grade Charting, 12 Timeframes & Intraday Drill-Down
- **All 12 timeframes plus custom ones**: `1m`, `3m`, `5m`, `15m`, `30m`, `1h`, `2h`, `4h`, `12h`, `1d`, `1w`, and `1M` in one top-bar menu with starred favorites on top. Type a number or `3h`, `2D`, `2W`, `3M` over the chart to switch to any interval, as in TradingView (minutes 1–1440, hours 1–24, days 1–365, weeks 1–52, months 1–12); one the menu lacks is added to it on Enter and removed with its ×. Digits starting with 0, five or more digits, or more than 1440 (as `6007`) open Symbol Search.
- **Narrow windows stay tidy**: As the window narrows, the top bar folds by measured width (button words, the stream's word, undo/redo, the unchosen ETH/RTH, the market's long name), always keeping empty room to drag the window by.
- **Global UI zoom & quick navigation bars**: Scale the entire desktop interface with <kbd>⌘=</kbd>, <kbd>⌘-</kbd>, <kbd>⌘0</kbd>, the View menu, or live preview in Settings. Includes bottom range presets (`1D 5D 1M 3M 6M YTD 1Y All`), Go to Date (<kbd>Alt+G</kbd>), live timezone clock switcher, chart type selector, drawing undo/redo, and one-click **2× PNG snapshots** (copy to clipboard or save).
- **Multi-day intraday chart**: Double-click any daily bar column (or single-click if enabled in Settings) to open an intraday overlay with VWAP, previous close, price/percent axes, <kbd>PageUp</kbd>/<kbd>PageDown</kbd> day stepping, and wheel-expanded multi-day stitching (up to 10 days). Visible range high/low prices label directly beside their wicks.

### 2. TradingView-Style Watchlist, 5-Color Flags & Global Symbol Search
- **Resizable watchlist & symbol details panel**: Defaults to 380px with drag resizing (280–640px), dockable on the right, multi-column below the chart, or hidden. Includes 4-column click sorting (Symbol / Last price / Change / Change %), thousands commas, remove with <kbd>Delete</kbd> after clicking a row or from the right-click menu (nothing covers the numbers on hover), 22px asset badges, CME/CN/HK badges, delayed `D` indicators, and a collapsible bottom symbol details card.
- **5-color flags & custom watchlists**: Flag rows in red, blue, green, orange, or purple and filter from the header; copy the default list or create multiple custom watchlists with named sections and drag reordering; step through symbols with <kbd>Space</kbd>/<kbd>↓</kbd> and <kbd>Shift+Space</kbd>/<kbd>↑</kbd>.
- **Global symbol search modal**: Click the top-left symbol title, press <kbd>⌘K</kbd>, or start typing letters directly on the chart even when the watchlist is hidden.

### 3. 28 Built-in Indicators & Pine Script v5/v6 Engine
- **TradingView-aligned formulas**: Covers moving averages, channels, trend, oscillators, volatility, and volume (SMA-seeded EMA, Wilder RSI, population standard deviation Bollinger Bands). Stack multiple instances of the same indicator and save or append reusable indicator templates.
- **Hot-reloading Pine Script v5/v6**: Paste scripts via "Import from clipboard", write in the built-in syntax-highlighted editor, or drop `.pine` files into your local `indicators/` folder for automatic 1.5-second hot reload.

### 4. Full Drawing Suite, Risk/Reward Sizer, Measure Ruler & Object Tree
- **Persisted drawing tools**: Trendline, ray, horizontal/vertical lines, parallel channel, 8-grip rectangle, customizable Fibonacci retracement, price range, text, Arrow Up, Arrow Down, Callout bubble, freehand Brush, and **Long/Short risk-reward position tools** (computing quantity and target/stop PnL from account equity and risk percent). Anchored by timestamp across intervals, with hover endpoint dragging, magnet mode, favorites toolbar, and Save as Default. Hold Command on macOS or Ctrl on Windows to temporarily invert the magnet while placing a point or dragging a handle.
- **Measure ruler & Object Tree**: Click the left-rail ruler or hold <kbd>Shift</kbd>+click/drag in cursor mode to measure price delta, bar count, duration, and cumulative volume transiently. Left rail adds Stay in Drawing Mode, Lock All Drawings, and **Object Tree** (<kbd>Alt+O</kbd> or context menu) to manage indicators, drawings, and alerts in one dialog.

### 5. Background Desktop Price Alerts & 41 Multi-Chart Layouts
- **Desktop price alerts**: Add alerts via price-axis hover `⊕`, chart right-click, or <kbd>Alt+A</kbd>. Draws amber dashed lines and bell price tags on the chart, monitors alerted symbols in the background even when switched away, and fires native OS desktop notifications.
- **41 multi-chart layouts**: All 41 TradingView grid templates (2 to 8 panes) with draggable splitters, single-pane maximize, crosshair/time/symbol/interval sync, shared feeds for duplicate panes, and named saved layouts.

### 6. Interactive K-line Bar Replay
- Click **Replay** on the top bar to preview a cutoff bar with washed-out future candles, then click to slice history. The floating Replay Control Bar supports re-cutting, stepping back, stepping forward (<kbd>Shift+→</kbd>), `0.5x`–`10x` playback, and exiting.
- During replay, the top-bar status shows amber **Replay** and hides the countdown while live incoming candles buffer silently into the full history without mutating the replay chart or triggering false alerts.

---

## OpenBar vs. TradingView Desktop

| Criterion | OpenBar (v0.12.10) | TradingView Desktop (Free tier) |
|---|---|---|
| **Runtime & package size** | Native Go + MyGo binary (5.5 MB macOS DMG / 7.2 MB Windows ZIP) | Electron / Chromium wrapper with larger footprint |
| **Account & pricing** | MIT open-source, free, no login, no API key, no ads | Account required; paid plans unlock core charting limits |
| **Multi-chart & indicators** | All 41 layouts (up to 8 panes) and unlimited indicators locally | Free plan caps charts per tab and indicators per chart |
| **Pine Script support** | Pine v5/v6 indicators with local folder hot-reload | Full official Pine runtime, strategies, and community library |
| **Bar Replay & Price Alerts** | Included across all timeframes with local desktop notifications | Intraday replay and multiple server alerts require paid tiers |
| **Market coverage** | 8 public market feeds including Eastmoney + Tencent China/HK failover | Broader global exchanges and paid real-time exchange licenses |
| **Broker trading & cloud sync** | Not supported; all state remains strictly local | Integrated brokers and cross-device cloud sync |

---

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/en/indicators-dark.webp" alt="OpenBar dark mode: Bollinger Bands, RSI, and KDJ multi-pane indicators"></td>
    <td width="50%"><img src="docs/screenshots/en/drawings-light.webp" alt="OpenBar light mode: trend ray, support line, and long risk/reward position sizing"></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/en/settings-light.webp" alt="OpenBar Scales and chart settings dialog"></td>
    <td width="50%"><img src="docs/screenshots/en/indicators-list-dark.webp" alt="OpenBar Indicators search, Pine Script import, and templates"></td>
  </tr>
</table>

---

## Download & Quick Start

Download `v0.12.10` from [GitHub Releases](https://github.com/margbug01/OpenBar/releases/latest):

- **macOS 12+ (Apple Silicon)**: Download `OpenBar-v0.12.10-macos-arm64.dmg` and drag `OpenBar.app` into **Applications** before opening.
- **Windows 10 / 11 (x64)**: Download `OpenBar-v0.12.10-windows-x64.zip`, extract to a user-writable folder (avoid `Program Files` so in-app updates can replace the binary), and launch `OpenBar.exe`.
- **Language & self-updates**: Follows OS locale automatically (English or Simplified Chinese; switchable under **Settings › Canvas › Language**). Checks GitHub on startup and every 12 hours, applying Ed25519-verified binary delta patches via **Settings › About**.

### Build from Source

Requires [Go](https://go.dev/dl/) (Go downloads toolchain 1.27.3 automatically if needed):

```sh
git clone https://github.com/margbug01/OpenBar
cd OpenBar/work
go test ./...

# Windows (x64)
go build -trimpath -ldflags="-H windowsgui -s -w" -o ../outputs/OpenBar.exe .

# macOS (Apple Silicon)
go run github.com/egoist/mygo/cmd/mygo@v0.6.4 build -skip-dmg
```

---

## Keyboard Shortcuts & Controls

| Area | Action / Shortcut | Result |
|---|---|---|
| **Chart navigation** | Drag / Scroll wheel | Pan time / Zoom anchored at cursor across all panes |
| **Price scale** | Wheel or drag price axis / Double-click axis | Manual price scaling / Reset to auto scale |
| **Latest & intraday** | Double-click empty chart / Double-click daily bar column | Jump to latest bar / Open intraday chart (<kbd>PageUp</kbd>/<kbd>PageDown</kbd> changes day, wheel stitches up to 10 days) |
| **Timeframes & date** | Keys <kbd>1</kbd>–<kbd>9</kbd> / <kbd>Alt+G</kbd> | Quick interval switcher; an interval the menu lacks (`6`, `90`, `2D`) joins it on Enter; digits starting with 0, 5+ digits or over 1440 open Symbol Search / Go to Date |
| **UI zoom** | <kbd>⌘=</kbd> / <kbd>⌘-</kbd> / <kbd>⌘0</kbd> | Zoom interface in, out, or reset to 100% |
| **Search & watchlist** | <kbd>⌘K</kbd> / Click symbol title / Type letters | Open global symbol search; <kbd>Space</kbd>/<kbd>↓</kbd>/<kbd>↑</kbd> steps through watchlist |
| **Watchlist layout** | Drag left edge / Top-bar watchlist button | Resize width / Dock right, bottom multi-column, or hide; click left ribbon to flag & filter |
| **Drawings** | Top-bar Draw button / Double-click drawing / <kbd>Esc</kbd> | Toggle left rail / Open style dialog / Exit tool & deselect; <kbd>⌘Z</kbd>/<kbd>⇧⌘Z</kbd>, <kbd>⌘C</kbd>/<kbd>⌘V</kbd>, <kbd>Delete</kbd> |
| **Measure & tree** | <kbd>Shift</kbd>+click or drag / <kbd>Alt+O</kbd> | Transient measure ruler / Open Object Tree (indicators, drawings, alerts) |
| **Alerts & replay** | <kbd>Alt+A</kbd> / Price-axis hover `⊕` / Top-bar Replay | Create & manage price alerts / Pick bar to start Replay (<kbd>Shift+→</kbd> steps forward) |
| **Layouts & sessions** | Top-bar Layout / `ETH` `RTH` / <kbd>⌘,</kbd> | Switch 1–8 pane layouts & sync / Toggle CME session / Open Settings |

---

## Built-in Indicators & Pine Script

<details>
<summary>Expand all 28 built-in indicator formulas and default parameters</summary>

| Indicator | Defaults | Formula |
|---|---|---|
| MA | 5 | Simple moving average of source (default close) |
| EMA | 12 | α = 2/(n+1), first value seeded by SMA(n) |
| BOLL | 20, 2 | Basis = SMA(20); upper/lower = basis ± 2 × population standard deviation |
| MACD | 12, 26, 9 | DIF = EMA(12) − EMA(26); DEA = EMA(DIF, 9); Histogram = DIF − DEA |
| RSI | 14 | Wilder smoothing (RMA, α = 1/n, SMA seed) on gains and losses |
| KDJ | 9, 3, 3 | RSV over 9-bar high/low; K and D smoothed from 0 (TradingView community convention); J = 3K − 2D |
| VOL | 20 | Volume bars with 20-bar moving average |

The remaining 21 built-in indicators are written in Pine Script (`work/indicators`) with TradingView default parameters:
- **Moving averages**: WMA (9), HMA (9), VWMA (20)
- **Channels**: Keltner Channels KC (20, 2, ATR 10), Donchian Channels DC (20)
- **Trend**: Ichimoku Cloud (9, 26, 52, 26), Parabolic SAR (0.02, 0.02, 0.2), SuperTrend (10, 3), DMI (14, 14), Aroon (14), Pivots HL (10, 10)
- **Oscillators**: StochRSI (3, 3, 14, 14), CCI (20), Williams %R (14), ROC (9), TRIX (18), BIAS (6, 12, 24)
- **Volatility**: ATR (14, RMA)
- **Volume**: Session VWAP (optional std-dev bands), OBV, MFI (14), CMF (20)

</details>

### Custom Pine Script Folder & Scope

Place `.pine` files in `%APPDATA%\OpenBar\indicators` (Windows) or `~/Library/Application Support/OpenBar/indicators` (macOS). OpenBar watches the directory every 1.5s, writes parse/runtime diagnostics into `_status.json`, and ships an agent-friendly `README.md` inside the folder.

- **Supported**: `indicator`/`study`, `input.*`, `var`, `:=`, `if`/`for`/`while`/`switch`, user functions, user-defined types (`type`) and methods (`method`), `x[n]`, `ta.*`, `math.*`, `color.*`, `plot`, `hline`, `fill`, `bgcolor`, `plotshape`, `plotchar`, `plotarrow`, `array.*`, `label`, `line`, `box` (`new`, `delete`, `copy`, `get_*`, `set_*`, styles, extend, arrows, `max_*_count`), `linefill`, and `chart.point`.
- **Not yet supported**: `request.security`, strategy backtesting, `map`/`matrix`, string arrays, `enum`; `table` and `polyline` are skipped with a notice.

---

## Known Limitations

- **Analysis only**: Not a brokerage or order-execution terminal; no investment advice.
- **Feed delays & caps**: CME futures are 10-min delayed, Korean KOSPI and Tokyo stocks 20-min delayed, Cboe VIX 15-min and the Nikkei 225 30-min delayed. Yahoo's Tokyo minutes start a few minutes after the 9:00 open. Forex comes from Yahoo without volume and covers up to 730 daily bars. China/HK intraday history depth is bounded by Eastmoney (~1.5 months) or Tencent failover windows (320–800 bars / 5 HK trading days).
- **Platform coverage**: Prebuilt macOS releases target Apple Silicon (arm64) only; Intel Macs are not packaged.

---

## FAQ

<details>
<summary><b>Why do macOS Gatekeeper or Windows SmartScreen warn on first run?</b></summary>

OpenBar is an MIT-licensed personal project without commercial code-signing certificates. On macOS, drag `OpenBar.app` into **Applications**, open **System Settings › Privacy & Security**, and click **Open Anyway** (or run `xattr -dr com.apple.quarantine /Applications/OpenBar.app`). On Windows, click **More info** then **Run anyway**.

</details>

<details>
<summary><b>Why aren't candles loading behind a restricted network?</b></summary>

Verify your browser can reach `https://data-api.binance.vision/api/v3/ping`. If blocked, enable your proxy's **System Proxy** and retry; OpenBar reloads OS proxy settings automatically (PAC scripts are not supported; SOCKS proxy is macOS-only).

</details>

<details>
<summary><b>Why are indicator values slightly different on the earliest bars?</b></summary>

Recursive indicators (EMA, RSI, MACD) depend on warmup depth and converge as more history loads to the left. KDJ follows the TradingView community seed (K/D start at 0 rather than 50).

</details>

---

<details>
<summary><b>How are custom intervals (6m, 90m, 2D) made?</b></summary>

From the longest bar size the exchange has that divides them: Binance's 6 minutes from its 3, 7 minutes from its 1. Crypto minutes and hours restart at midnight UTC each day, the day's last bar shorter where they do not divide a day (7m, 5h), as in TradingView; stocks and futures count from the start of each trading session. Multi-day bars: calendar days for crypto, trading days for stocks and futures (a 2D bar is two sessions, one short over a holiday); weeks count from Monday, months from January. How far back they go is how far back their source goes: CN/HK 1- and 5-minute bars cover days to about six weeks, Yahoo's 1-minute bars 30 days. Binance's 8h, 3D and 6h bars built this way match Binance's own bar for bar, OHLC and volume.

</details>

## Development, Testing & Release

- **Headless UI tests**: `cd work && go test ./...` drives real clicks and drags via MyGo `ui.Tester` offline.
- **Live feed tests**: `CANDLE_LIVE=1 go test -run TestLive .`, `TestExchangesLive`, `TestYahooForexLive`, and `TestTencentLive` in `./market`.
- **Refresh screenshots**:
  ```sh
  # English screenshots -> docs/screenshots/en
  cd work && CANDLE_README=/tmp/shots-en CANDLE_README_LANG=en go test -run TestReadmeShots .
  cd .. && uv run --with pillow python tools/shots.py /tmp/shots-en docs/screenshots/en

  # Chinese screenshots -> docs/screenshots
  cd work && CANDLE_README=/tmp/shots-zh go test -run TestReadmeShots .
  cd .. && uv run --with pillow python tools/shots.py /tmp/shots-zh docs/screenshots
  ```
- **Signed multi-platform release**: Full step-by-step instructions for `go-winres`, `Candle.exe` shim, `mygo build` with Ed25519 updater key, and draft GitHub Release publishing are maintained in [README.zh-CN.md](README.zh-CN.md#构建开发与发版).
- **Website maintenance**: GitHub Pages publishes directly from `docs/` on `main` (zero build step). Keep [docs/index.html](docs/index.html) (English default), [docs/zh.html](docs/zh.html) (Chinese), [docs/llms.txt](docs/llms.txt), and [docs/sitemap.xml](docs/sitemap.xml) in sync.

---

## Acknowledgments & License

Built with [MyGo](https://github.com/egoist/mygo) and [coder/websocket](https://github.com/coder/websocket), using public market endpoints from Binance, Bybit, MEXC, Yahoo Finance, Eastmoney, and Tencent. Released under the [MIT License](LICENSE); third-party license notices are bundled in [`licenses/`](licenses/).

OpenBar is an independent project with no affiliation with TradingView, Binance, Bybit, or MEXC.

**More MyGo apps by the same author**: [Mami](https://github.com/margbug01/mami) · [MySpotify](https://github.com/margbug01/MySpotify) · [MyShoes](https://github.com/margbug01/ShoesGUI) · [OpenBar](https://github.com/margbug01/OpenBar)
