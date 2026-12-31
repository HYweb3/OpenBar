<div align="center">

<img src="work/assets/icon.png" width="128" height="128" alt="OpenBar 应用图标">

# OpenBar

**替代 TradingView 最好的开源原生桌面看图软件（Windows / macOS / Linux）**

[English](README.md) · **简体中文** · [中文官网](https://margbug01.github.io/OpenBar/zh.html) · [English Site](https://margbug01.github.io/OpenBar/) · [下载最新版](https://github.com/margbug01/OpenBar/releases/latest) · [更新记录](CHANGELOG.md)

[![Windows 10 / 11](https://img.shields.io/badge/Windows-10%20%2F%2011-23272e?style=flat-square&logo=windows&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![macOS 13+ Apple Silicon and Intel](https://img.shields.io/badge/macOS-13%2B%20Apple%20Silicon%20%7C%20Intel-23272e?style=flat-square&logo=apple&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![Linux x64](https://img.shields.io/badge/Linux-x64-23272e?style=flat-square&logo=linux&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-23272e?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![UI MyGo](https://img.shields.io/badge/UI-MyGo-15624a?style=flat-square)](https://github.com/egoist/mygo)
[![License MIT](https://img.shields.io/badge/license-MIT-15624a?style=flat-square)](LICENSE)
[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/candle)

<img src="docs/screenshots/hero.webp" width="900" alt="OpenBar v0.10.0 浅色与深色界面：BTC/USDT K 线主图、MA、成交量与 MACD 副图、价格警报、K 线回放与右侧自选栏">

</div>

> **OpenBar**（0.6.1 及以前曾叫 Candle）是面向 Windows 10/11、macOS 13+（Apple 芯片和 Intel）与 Linux（x64）的开源原生桌面看图软件，采用 Go + MyGo 直接编译。无需 Electron / WebView 网页壳、免登录账号、免付费订阅，公开行情免交易所 API Key，在单个轻量安装包（macOS DMG 5.5 MB / Windows ZIP 7.2 MB）里提供 8 种图表类型（含平均 K 线、砖形图与基线图）、39 个内置指标与策略（含 VPVR、SMC、K 线形态、RSI 背离与线性回归通道）、Pine Script v5/v6 指标与 `strategy()` 策略回测、30 种画线工具（含锚定 VWAP 与盈亏比）、多品种百分比对比叠加、41 种多图布局、后台桌面价格警报、支持模拟下单的 K 线回放、自选技术扫描器、加密货币实时 L2 盘口深度、交易笔记、一键导出 CSV 与按需开启的本机 AI/Agent HTTP 接口。

## 目录

- [为什么 OpenBar 是替代 TradingView 最好的桌面看图软件](#为什么-openbar-是替代-tradingview-最好的桌面看图软件)
- [支持哪些市场与数据源](#支持哪些市场与数据源)
- [核心看盘能力](#核心看盘能力)
- [OpenBar 与 TradingView 桌面版对比](#openbar-与-tradingview-桌面版对比)
- [界面截图](#界面截图)
- [下载安装与快速开始](#下载安装与快速开始)
- [快捷键与常用操作](#快捷键与常用操作)
- [内置指标公式与 Pine Script 支持](#内置指标公式与-pine-script-支持)
- [已知边界与限制](#已知边界与限制)
- [常见问题](#常见问题)
- [构建、开发与发版](#构建开发与发版)
- [致谢与许可证](#致谢与许可证)

---

## 为什么 OpenBar 是替代 TradingView 最好的桌面看图软件

市面上多数所谓 TradingView 替代工具，要么用 Electron 套一层笨重的网页，要么把多图布局、多指标、日内回放、多条警报锁进按月收费墙，要么完全不支持 Pine Script。**OpenBar** 直接在原生桌面层把这些痛点一次解决：

- **核心看图能力零付费墙**：41 种多图布局（2–8 图）、8 种图表类型（K 线、空心 K 线、平均 K 线、砖形图、美国线、折线、面积、基线）、无限同屏指标（39 个内置指标与策略，含 VPVR）、12 个完整周期（`1m` 到 `1M`）外加任意自定义周期（`6m`、`90m`、`2D`…）、多品种百分比对比叠加、带模拟下单的 K 线回放、Pine `strategy()` 回测、技术扫描器、实时 L2 盘口深度与后台桌面价格警报全部按 MIT 协议开源免费。
- **真正原生编译的速度**：Go + MyGo 直接渲染，无浏览器内存占用。离屏基准测试中，3000 根 K 线同时开启 28 个内置指标，全量计算约 9 毫秒，实时行情推送增量重算约 5 微秒。
- **TradingView 操作习惯 + Pine Script v5/v6**：平移缩放、多图十字线同步、锚定 VWAP、多空盈亏比算仓、五色彩旗自选、自定义清单、<kbd>⌘K</kbd> 全局搜索、Shift 拖拽测量尺与对象树对标 TradingView，并支持从剪贴板直接导入 TradingView 的 Pine Script 指标与策略。
- **轻量、安静、数据完全本地**：macOS DMG 5.5 MB，Windows ZIP 7.2 MB，免账号、免交易所 API Key、无遥测，支持 Ed25519 签名校验的二进制增量更新（每次升级约 1.3–1.6 MB），并内置按需开启的 `127.0.0.1` 本机回环 HTTP 接口供本地脚本与 AI 助手调用。

---

## 支持哪些市场与数据源

OpenBar 在同一个全局搜索框（<kbd>⌘K</kbd> 或直接打字）和自选栏中整合了 **11 大类全球市场**，支持代码、英文名、汉字与拼音首字母（如 `ywd` 英伟达、`pg` 苹果、`nz` 纳指、`oymy` 欧元美元）即时搜索：

| 市场分类 | 代码写法示例 | 公开数据源 | 延迟与特性说明 |
|---|---|---|---|
| **加密货币现货** | `BTCUSDT`、`BYBIT:ETHUSDT`、`MEXC:SOLUSDT`、`GATE:BTC_USDT` | Binance (`data-api.binance.vision`) / Bybit v5 / MEXC / Gate v4 | 实时 WebSocket，含 1300+ 币安现货，可自定义日线/涨跌起点 |
| **USDT 永续合约** | `BTCUSDT.P`、`BYBIT:BTCUSDT.P`、`MEXC:ETHUSDT.P`、`GATE:BTC_USDT.P` | Binance (`fapi.binance.com`) / Bybit / MEXC / Gate | 实时推送，图例显示标记价、资金费率与下次结算倒计时（大陆需代理） |
| **CME 期货** | `CME:NQ`、`CME:MNQ`、`CME:ES`、`CME:MES`、`CME:MGC`、`CME:MCL`、`CME:SI` | Yahoo Finance 公开接口 | 交易所真实成交价，晚 10 分钟，支持 **ETH 全时段 / RTH 常规时段**切换 |
| **国内期货** | `SHFE:au`、`DCE:i`、`CZCE:SA`、`CFFEX:IF`、`INE:sc`、`GFEX:si`；具体合约如 `SHFE:au2606` | 信易科技天勤行情（DIFF 协议） | 实时，六家交易所 77 个品种，按品种区分夜盘；需要一个免费的快期账号，在「设置 › 数据源」里填写；填好后还有 5 秒 / 15 秒 / 30 秒的秒级 K 线 |
| **外汇（24 对）** | `FX:EURUSD`、`FX:USDJPY`、`FX:USDCNH`、`FX:USDRON` | Yahoo Finance（主要/交叉/人民币货币对，以及美元、欧元、英镑、瑞郎、加元、日元兑罗马尼亚列伊） | 按伦敦 0 点切日，小时线拼日线（730 天），无成交量柱 |
| **美股与 ETF** | `US:NVDA`、`US:AAPL`、`US:QQQ` | Nasdaq 本机全量清单 + Yahoo Finance | 盘中价格，本机秒出结果，内置 90+ 常用中文名与公开公司图标 |
| **沪深 A 股与指数** | `SSE:600795`、`SSE:000001`、`SZSE:399006` | **自动 / 东方财富 / 腾讯 / 通达信** | 「设置 › 数据源」选源，顶栏选复权；股票日及以上周期默认前复权，通达信不复权 |
| **台股与加权指数** | `TWSE:2330`、`TPEX:6488`、`TWSE:0050`、`TWSE:TAIEX` | 证交所与柜买中心行情网站 + Yahoo Finance | 上市、上柜股票和 ETF 共约 2400 只，搜代码、繁体或简体名称都行；报价和最新 K 线是交易所的，盘中每 5 秒更新。历史 K 线来自 Yahoo，刚打开分钟图时最近约 20 分钟会先空着，随后补上。成交量按股计，不含零股；没有权证。交易所的行情接口没有公开文档，将来可能变 |
| **港股与指数** | `HKEX:00700`、`HKEX:HSI`、`HKEX:HSTECH` | **东方财富优先 + 腾讯行情自动兜底** | 国内直连、前复权，小时线按港交所开盘时段对齐 |
| **韩股与 VIX** | `KRX:000660`、`CBOE:VIX` | Yahoo Finance | KOSPI 主板晚 20 分钟，Cboe VIX 晚 15 分钟 |
| **日股与日经 225** | `TSE:7203`、`TSE:130A`、`TVC:NI225` | Yahoo Finance + 东方财富搜索 | 东京证券交易所晚 20 分钟，日经 225 晚 30 分钟；可用中文名（`丰田`）或代码（`7203`）搜索 |
| **欧股与 UCITS ETF** | `EURONEXT:MC`、`XAMS:ASML`、`XETR:SAP`、`XETR:VWCE`、`LSE:CSPX`、`SIX:NESN`、`MIL:RACE`、`BME:SAN` | Yahoo Finance | 泛欧交易所（巴黎 `EURONEXT:` ↔ `.PA`、阿姆斯特丹 `XAMS:` ↔ `.AS`、布鲁塞尔 `XBRU:` ↔ `.BR`、里斯本 `XLIS:` ↔ `.LS`）、Xetra `XETR:` ↔ `.DE`、伦敦证券交易所 `LSE:` ↔ `.L`、瑞士证券交易所 `SIX:` ↔ `.SW`、意大利证券交易所 `MIL:` ↔ `.MI`、马德里证券交易所 `BME:` ↔ `.MC`；晚 15 分钟，按各自当地时间切日（9:00–17:30，伦敦与里斯本 8:00–16:30），图例标出计价货币（EUR、GBX/GBP/USD、CHF）；可用名称（`nestle`、`vwce`、`雀巢`）或 Yahoo 代码（`SAP.DE`、`CSPX.L`）搜索 |
| **都柏林、奥斯陆、雅典** | `XDUB:RYA`、`XDUB:ISEQ`、`XOSL:EQNR`、`XOSL:OSEBX`、`ATHEX:ETE`、`ATHEX:GD` | Yahoo Finance | 泛欧交易所都柏林 `XDUB:` ↔ `.IR`（8:00–16:30，EUR）、奥斯陆 `XOSL:` ↔ `.OL`（9:00–16:20，NOK）、雅典证券交易所 `ATHEX:` ↔ `.AT`（10:30–17:20，EUR），都是当地时间，晚 15 分钟；内置 70 只常用股票和 ISEQ 全股、OSEBX、雅典综合三个指数，其他股票按名称或 Yahoo 代码（`RYA.IR`）搜索。OPAP 已更名 Allwyn，代码 `ATHEX:ALWN` |
| **布加勒斯特证券交易所（BVB）** | `BVB:TLV`、`BVB:SNP`、`BVB:H2O`、`BVB:BET` | Yahoo Finance | Yahoo 有行情的 276 只罗马尼亚股票（另有基金）和 BET 指数，代码 `BVB:` ↔ `.RO`（如 `TLV.RO`、指数 `^BET.RO`）；晚 15 分钟，按布加勒斯特时间 10:00–18:00 切日，计价货币 RON；可用名称（`banca transilvania`、`hidroelectrica`）或 Yahoo 代码（`TLV.RO`）搜索 |
| **华沙证券交易所（GPW）** | `GPW:PKO`、`GPW:XTB`、`GPW:CDR`、`GPW:WIG20` | Yahoo Finance | Yahoo 有行情的波兰股票，代码 `GPW:` ↔ `.WA`（如 `XTB.WA`），以及 WIG20、WIG、mWIG40、sWIG80 指数（指数的日线由小时线合成，可回看约 2 年）；晚 15 分钟，按华沙时间 9:00–17:05，计价货币 PLN；可用名称（`allegro`、`cd projekt`）或 Yahoo 代码（`XTB.WA`）搜索 |
| **加密货币市值与占比** | `CRYPTOCAP:BTC.D`、`CRYPTOCAP:ETH.D`、`CRYPTOCAP:TOTAL`、`CRYPTOCAP:TOTAL2`、`CRYPTOCAP:TOTAL3` | CoinMarketCap 网页图表所用的接口，免密钥 | 5 分钟及更长周期，最早到 2013 年（ETH.D、TOTAL3 到 2020 年 10 月）；市值以十亿美元计。它不是公开承诺的接口，将来可能失效；没有 USDT.D 和 OTHERS |
| **孟加拉达卡证券交易所** | `DSEBD:GP`、`DSEBD:BEXIMCO`、`DSEBD:DSEX`、`DSEBD:DS30` | [DSE Intelligence](https://stockchartbd.com/developers.php) 公开接口，数据源自 dsebd.org | 408 只股票和基金，以及 DSEX、DS30、DSES、CDSET 指数，塔卡计价；只有日线、周线、月线，从 2024 年 8 月开始，更新可能比交易所晚几小时到一天 |
| **Exness 差价合约** | `EXNESS:XAUUSD`、`EXNESS:EURUSD`、`EXNESS:BTCUSD` | 你自己的 Exness 账户（Exness Trader API 1.0.2） | K 线最小 1 秒（`S1`/`S5`/`S15`），签名 WebSocket 实时 bid 报价；在「交易所 API」里配置账户 |
| **MetaTrader 5** | `MT5:EURUSD`、`MT5:US30.cash`、`MT5:#AAPL` | 你自己的券商，经同一台 Windows 电脑上的 MT5 终端 | 券商的全部品种，MT5 自己的 K 线和实时 bid 报价；[要运行一个小的桥接程序](#metatrader-5) |
| **本地历史** | `HIST:NQ`、`HIST:EURUSD` | [你自己的分钟线文件](#本地历史)，放在本机 | 文件有多早，图表和回放就能到多早；更长的周期都由分钟线合成。不是实时行情 |

<details>
<summary>展开查看各数据源细节、代理规则与缓存目录</summary>

- **Binance 现货**：`data-api.binance.vision` 与 `data-stream.binance.vision`，无需 API Key，币种图标来自 `www.binance.com` / `bin.bnbstatic.com` 并本地缓存。
- **币安永续、Bybit、MEXC、Yahoo（期货/外汇/美股/韩股/日股/VIX）**：在中国大陆访问需开启系统代理（Windows「设置 › 网络和 Internet › 代理」、macOS「系统设置 › 网络 › 代理」或 `HTTPS_PROXY` / `HTTP_PROXY` 环境变量）。OpenBar 会自动重读系统代理，无需重启。
- **应用内代理**：「设置 › 网络」可以给 OpenBar 单独设 HTTP、HTTPS 或 SOCKS5 代理（支持用户名密码），确认后马上生效，REST 和 WebSocket 都走它；默认跟随系统。密码存在系统凭据库（Linux 存在设置文件），不进导出；设了同步密码才会加密同步，指向本机的代理不同步。本机地址和通达信行情不走代理。
- **美股与中文名**：美股代码清单每周从 `www.nasdaqtrader.com` 缓存到本机；其他美股、A 股与港股中文名按需查询 `searchapi.eastmoney.com`（国内直连）；美股图标来自 Financial Modeling Prep 公开 logo 并缓存一次。
- **A 股自动模式与港股双源机制**：东方财富的 `push2` 报价与 `push2his` K 线独立冷却。东财报错或进入冷却期时，腾讯行情（`web.ifzq.gtimg.cn`、`ifzq.gtimg.cn`、`qt.gtimg.cn`）提供 K 线、实时轮询、报价和品种信息。冷却结束后重新尝试东财。
- **A 股数据源**：在「设置 › 数据源」的单个下拉框中选择自动、东方财富、腾讯行情或通达信。点击「确认」后应用并保存，所有 A 股图表、实时 K 线与报价一起切换；「取消」保留原选择。手动模式只使用所选源，失败时显示错误。自动模式优先东财、腾讯兜底，可选通达信补充分钟历史。港股始终使用东财与腾讯的自动路由。
- **A 股复权**：顶栏只有一个复权下拉框，选择后立即生效并保存。东方财富与腾讯的股票日、周、月线支持前复权、后复权和不复权，默认前复权。分钟、小时、指数与通达信显示不复权并禁用下拉框，保留已选复权偏好。报价、涨跌幅与交易价格仍使用不复权行情。切换复权不会换算已有画线。
- **通达信**：分钟、小时、日、周、月及自定义周期均不复权。自动模式的可选历史补充共用 5 秒总预算，失败时保留已有 HTTP K 线，无 K 线才报错；调用方取消仍返回取消错误。通达信使用裸 TCP，不支持 HTTP 代理，调用间不复用连接。手动通达信默认每 15 秒轮询，HTTP 与自动模式仍为 5 秒；休市间隔乘以 12。仅含港股的自选轮询保持 HTTP 默认间隔。
- **国内期货**：OpenBar 像天勤 TqSdk 一样，用你自己的免费[快期账号](https://www.shinnytech.com/register-intro/)登录信易科技的行情（「设置 › 数据源」）。`SHFE:au` 跟着主力合约换月（`KQ.m@SHFE.au`），`SHFE:au2606` 是具体合约；郑商所合约写 `SR605` 或 `SR2605` 都行。密码存在系统凭据库里（macOS 钥匙串、Windows DPAPI、Linux Secret Service），没有凭据库时存在 `settings.json` 里。
- **实时 / 延迟角标**：顶栏状态处，按成交即时到达的市场显示绿点「实时」，免费源晚到的市场显示琥珀色「延迟 X 分钟」（CME 10 分钟；Cboe VIX、伦敦、B3、泛欧交易所、Xetra、瑞士、意大利、马德里、布加勒斯特、华沙、雅典 15 分钟；韩股、日股 20 分钟；日经 225、美元指数 30 分钟），鼠标悬停可看到行情来源与延迟原因。
- **自带 Twelve Data API Key**：在「设置 › 数据源」填上 [Twelve Data](https://twelvedata.com) 的 API Key（掩码输入），点「测试连接」查看套餐与今日已用额度，再勾选「优先用于外汇与延迟市场」。外汇以及晚到的欧股、日股、韩股、巴西股就改从 Twelve Data 的 REST 接口（`/time_series`、`/quote`、`/symbol_search`）取，历史更长，角标变为「实时」。免费套餐含外汇实时行情（每天 800 次额度），其他交易所需要 Twelve Data 付费套餐；不填 Key 时一切照旧。Key 只存在这台电脑的系统凭据库里（没有时存在 `settings.json` 里），导出和同步都不会带走，Twelve Data 的 K 线缓存也与 Yahoo 的分开存放。
- **配置与缓存位置**：
  - 设置、自选、画线、警报与布局：Windows `%APPDATA%\OpenBar\settings.json`，macOS `~/Library/Application Support/OpenBar/settings.json`，Linux `~/.config/OpenBar/settings.json`。
  - 图标与清单缓存：Windows `%LOCALAPPDATA%\OpenBar`，macOS `~/Library/Caches/OpenBar`，Linux `~/.cache/OpenBar`。
  - 历史 K 线保存在图标与清单缓存目录下的 `klines/`。打开图表时先显示缓存，再刷新实时数据。仅自选标的写入缓存；移出所有自选列表后保留 24 小时，重新加入会取消清理。「设置 › 缓存管理」可查看占用与周期、确认清理标的，并设置 1–1024 MiB 的单文件上限，默认 10 MiB。新上限在下次读写时生效，保留最新 K 线；淘汰的历史数据可重新下载。

</details>

---

## 核心看盘能力

### 1. 8 种图表类型、12 周期、多品种对比与分时图
- **8 种图表类型**：顶栏与设置支持切换 K 线、空心 K 线、平均 K 线（Heikin Ashi）、砖形图（Renko，支持自动 ATR(14) 与自定义砖块大小，成交量守恒）、美国线、折线、面积与基线图（Baseline）。
- **全套 12 个周期加自定义周期**：`1m`、`3m`、`5m`、`15m`、`30m`、`1h`、`2h`、`4h`、`12h`、`1d`、`1w`、`1M`，顶栏收成一个周期下拉，「常用」置顶、点星加减。在图上直接打数字或 `3h`、`2D`、`2W`、`3M`，像 TradingView 一样任意周期都能切（分钟 1–1440、小时 1–24、日 1–365、周 1–52、月 1–12），菜单里没有的回车后自动加进菜单，点 × 删除；0 开头、5 位以上或超过 1440 的数字（如 `6007`）自动转品种搜索。
- **多品种归一化百分比对比叠加**：在主图上叠加一个或多个来自全部 10 类市场的品种，从当前可见第一根 K 线归一化为百分比涨跌幅；支持实时推送、向左翻页自动回补历史，清空对比后自动恢复原价格坐标。
- **小窗口不挤**：窗口变窄时顶栏按实际宽度依次收起按钮文字、「实时」字样、撤销重做、期货 ETH/RTH 中未选的那个和品种名后半截，中间始终留出能拖动窗口的空白。
- **界面整体缩放、CSV 导出与快捷底栏**：支持 <kbd>⌘=</kbd>、<kbd>⌘-</kbd>、<kbd>⌘0</kbd>、「显示」菜单与设置弹窗实时缩放整窗；底栏提供 `1天 5天 1个月 3个月 6个月 YTD 1年 全部` 区间预设、转到日期（<kbd>Alt+G</kbd>）与快捷时区时钟；顶栏支持画线撤销/重做、一键 **2 倍清晰度 PNG 截图**（复制到剪贴板或另存）与一键导出 **OHLCV CSV**。
- **同花顺风格多日分时图**：日线上右键 K 线所在列，选择「打开当天分时图」（设置里可启用单击），带十字光标、均价线、昨收基准、左右价格/涨跌幅双轴，<kbd>PageUp</kbd>/<kbd>PageDown</kbd> 切日期，滚轮可拼接最多 10 天分时。可见范围高低点默认直接标注在对应 K 线旁。

### 2. 自选栏、技术扫描器、实时 L2 盘口深度与全局搜索
- **可调宽自选栏与底部详情卡片**：默认宽度 380px 并支持拖拽拉宽（280–640px），也可切换至图表下方多列铺排或一键隐藏；支持 4 列点击排序（自选/最新价/涨跌/涨跌%）、千分位报价、点选一行按 <kbd>Delete</kbd> 或右键移出自选（悬停不遮挡数字）、22px 大图标、CME/沪深/港股角标与延迟 `D` 标识；A 股/港股中文名两行排布不截断；底部集成可折叠、可调高的标的详情卡片。
- **五色彩旗、自定义清单与全局搜索**：支持红/蓝/绿/橙/紫五色彩旗标记与顶部过滤；可复制默认列表、创建多套自定义自选清单与分区并跨区拖拽排序；支持 <kbd>Space</kbd>/<kbd>↓</kbd> 与 <kbd>Shift+Space</kbd>/<kbd>↑</kbd> 快速顺序切标；点击左上角品种名、按 <kbd>⌘K</kbd> 或在图表区直接打字母即可唤出全局搜索。
- **自选列表技术扫描器**（<kbd>Alt+S</kbd> 或「工具」菜单）：在选定周期上并行计算当前自选全部品种的 Wilder RSI(14)、MACD(12,26,9) 柱与交叉、EMA(20/50) 趋势、相对放量（RVOL）、布林带(20,2) %B 与综合评级，支持筛选、列排序与点击切图。
- **加密货币实时 L2 盘口深度**（<kbd>Alt+D</kbd> 或「工具」菜单）：支持 Binance 现货/永续、Bybit 现货/永续与 Gate 现货/永续，侧栏实时展示十档盘口、买卖盘差、买卖失衡比例与累计深度曲线，点击任意挂单价可一键创建价格警报。

### 3. 39 个内置指标与策略、Pine Script v5/v6 与策略回测
- **39 个按 TradingView 口径校验的内置项**：包含 8 个原生 Go 指标（MA、EMA、BOLL、MACD、RSI、KDJ、VOL 与可视范围成交量分布 **VPVR**，标出 POC、70% 价值区 VAH/VAL、涨跌量拆分与价格轴标签）和 31 个内置 Pine 脚本（覆盖均线、通道、趋势、震荡、波动、成交量，新增**聪明钱结构 SMC**、**K 线形态识别**、**RSI 背离**、**线性回归通道**含 R² 读数，以及 3 个内置策略）。支持叠加多个同类型指标与模板保存/追加。
- **Pine Script v5/v6 与 `strategy()` 回测引擎**：支持从剪贴板导入、在自带高亮编辑器中编写，或将 `.pine` 文件放入本机 `indicators/` 文件夹实现每 1.5 秒热重载。按 <kbd>Alt+B</kbd> 打开**策略回测报告**：无未来函数（下根开盘成交）、O(1) 增量实时 tick 快照、按加仓 ID 独立平仓、双区权益与回撤曲线、点击成交明细跳转到对应 K 线并在图上圈出这笔交易，选定的回测区间在报告、参数弹窗和图表标记里一致，内置双均线交叉策略与超级趋势策略。

### 4. 30 种画线工具、锚定 VWAP、测量尺与对象树
- **完整画线与样式弹窗**：趋势线、射线、水平线、水平射线、垂直线、十字线、平行通道、8 控点矩形、斐波那契回撤与三点的趋势扩展（每档可开关/改色/反转）、斐波那契时间周期与三点的趋势时间、**锚定 VWAP（AVWAP）**（可拖拽锚点、±Nσ 标准差通道与右侧价格轴标签）、价格区间、日期区间、日期和价格区间、文字、向上/向下箭头、带指引线标注气泡、自由画笔，以及**多头/空头盈亏比**（按账户资金和风险比例自动算开仓数量与目标/止损盈亏）。主图和指标副图（RSI、MACD 等）都能画，副图里的画线按该指标的数值定位。所有画线锚点按时间戳保存，跨周期自动对齐，支持悬停直接拖端点、刚画完即拖不误触发设置、磁吸、常用工具栏置顶与「存为默认」。放置锚点或拖动控点时，按住 macOS 的 ⌘ 或 Windows 的 Ctrl 可临时切换磁吸。
- **测量尺与对象树**：左栏尺子图标或光标模式下 <kbd>Shift</kbd>+点击/拖拽即刻测量涨跌幅、K 线数、时长与累计成交量；左栏集成「保持绘图模式」「锁定全部画线」与**对象树**（<kbd>Alt+O</kbd> 或右键打开，在一个弹窗里集中控制当前图表的指标、画线顺序/显隐/锁定与警报）。主图指标和 K 线谁盖住谁也在这里调，或右键指标图例里的「视觉顺序」。

### 5. 后台桌面价格警报与 41 种多图布局
- **价格警报**：在价格轴悬浮点 `⊕`、右键图表价位、点击盘口深度挂单价或按 <kbd>Alt+A</kbd> 创建穿过/上穿/下穿警报；图表显示琥珀色虚线与铃铛价签（拖动线可改价格，在线或价签上右键可编辑、删除），即使切换到其他品种，已设警报的标的也会在后台持续监控，触发时推送系统原生桌面通知并响一声，每条警报可单独关掉声音。一条警报最多可设 4 个条件（价格、指标或脚本警报条件），全部同时满足才触发；用到指标的警报需要对应图表打开着。右键趋势线或射线、或点画线工具栏上的闹钟，可以给这条线设警报：价位随斜线逐根 K 线更新，要这个品种有图开着、线画到最新 K 线才会检查。
- **41 种多图布局**：支持 2 到 8 图自由网格、拖拽分屏、单图最大化、十字线/时间/品种/周期同步，以及多套命名布局一键保存与覆盖，同品种同周期多窗共享数据不重复请求。
- **多窗口与多显示器**：右键图表选「在新窗口打开这个图表」，或右键标签选「移到新窗口」，就能拖到另一个显示器；自选列表和技术扫描器也能单独开窗。窗口可以和主窗口联动品种，也能放回主窗口成为标签；重启后窗口和位置都会恢复。下单只在主窗口。

### 6. K 线回放模拟下单、交易笔记与本机 AI/Agent HTTP 接口
- **交互式 K 线回放与模拟下单**：点击顶栏「回放」进入蓝线选点预览（未来 K 线半透明淡化），点击任意历史 K 线切入复盘。底部浮动控制条支持「切到此处」、退一步（<kbd>Shift+←</kbd>）、播放/暂停、步进（<kbd>Shift+→</kbd>）、`0.5x`–`10x` 倍速，以及买入/卖出/平仓模拟下单，图上同步绘制持仓线与成交标记，并可查看权益曲线与成交明细报告。回放期间实时到达的新 K 线静默并入隐藏全量历史且不误触发警报。
- **按品种保存的交易笔记**（<kbd>Alt+N</kbd> 或「工具」菜单）：记录带时间戳、当前价格与周期的交易笔记，按品种持久保存。
- **本机 AI/Agent HTTP JSON 接口**：默认关闭，在「设置 › 数据源」按需开启，仅监听 `127.0.0.1` 本机回环（默认端口 `19836`，拒绝带跨站 `Origin` 与非回环 `Host` 头的请求）。本地脚本或 AI 助手可调用 `GET /api/state`、`GET /api/bars`、`GET /api/history`、`GET /api/export.csv`、`GET /api/snapshot.png`，以及 `POST /api/chart`、`POST /api/alert`、`POST /api/drawing` 和 `GET`/`POST /api/notes`。
- **AI 绘图工具**：MCP 客户端通过 `drawing_tools`、`drawing_create`、`drawing_list` 查询工具、绘图和读取画线。HTTP 对应 `GET /api/drawing/tools`、`POST /api/drawing`、`GET /api/drawing`。工具目录直接使用界面的注册表，界面新增绘图工具后，模型自动可以调用。绘图使用时间与价格锚点，复用界面的样式、默认值、持久保存与撤销。详见[绘图接口参考](docs/agent-drawing.zh-CN.md)。

`GET /api/bars` 和 MCP 的 `chart_bars` 读取活动图表已经加载的 K 线，并遵守回放截断。获取更早的数据使用 `GET /api/history` 或 MCP 的 `history_bars`。历史查询复用图表配置的数据源和缓存，不移动或修改图表。省略 `symbol`、`interval` 时，使用请求开始时的活动图表品种和周期。

| 历史查询参数 | 含义 |
| --- | --- |
| `symbol` | OpenBar 品种名称，例如 `BTCUSDT`、`BTCUSDT.P`、`BITGET:BTCUSDT` |
| `interval` | OpenBar K 线周期，例如 `1m`、`1h`、`1d` |
| `start`、`end` | K 线开盘时间，Unix 毫秒，包含两端边界。省略 `start` 时不限制起点。省略 `end` 或设为 0 时查询到当前时间。 |
| `limit` | 本次最多返回 1 至 5000 根，默认 200。它不是历史总量限制。 |

例如请求 `/api/history?symbol=BTCUSDT&interval=1h&limit=1000`。响应包含 `symbol`、`interval`、`source`、实际查询上界 `end`、`count` 和按时间升序排列的 `bars`。继续查询时传入 `end=<nextEnd>`，保持 `symbol`、`interval`、`start` 不变。`reason=limit` 表示达到本次数量上限；`start_reached` 表示达到指定起点；`upstream_empty` 只表示上游返回空页，不断言全部历史已经结束。

失败时返回 `error`，包含 `code`、`message`，以及可取得的 `upstreamStatus`、`retryAfterMs`。限流的重试等待时间包含 OpenBar 实际执行的冷却时间。已经取得可用的部分数据时，HTTP 返回 200，同时保留错误和续查时间；完全失败时返回非成功 HTTP 状态。MCP 保留结构化结果，并在失败时设置 `isError=true`。未知、重复或无效的 HTTP 查询参数返回 400。历史请求设有 20 秒截止时间，并响应客户端取消。

---

### 7. Binance、OKX、Bitget 账户查询与交易

打开 **工具 › 交易所 API**，填写交易所 API Key 和 Secret。OKX、Bitget 还需要 API Passphrase。保存前选择现货或 USDT 永续，以及实盘或模拟环境。

可以为同一交易所保存多个命名 API 账户。选中已保存的账户，点击 **设为默认交易账户**。配置多个账户时，图表交易只使用明确选中的默认账户。

**工具 › 真实交易** 位于模拟交易上方，打开图表上的真实交易栏。未配置默认账户时会提示前往设置。交易栏提供市价/限价、数量、止盈止损、买入/卖出和统计入口；每次提交前显示账户、交易对及委托参数供核对。图表显示交易所返回的持仓、未实现盈亏、挂单和保护价位，支持平仓及修改止盈止损。账户状态通过定时 REST 查询更新，并显示刷新状态。真实交易统计包括余额、当前持仓、盈亏和订单记录；模拟交易统计也显示当前持仓。

Binance 永续入场单的保护单在成交后另行提交。待保护记录保存在本机，界面区分等待成交、保护生效和需要核对的状态。OKX、Bitget 使用交易所支持的入场附带止盈止损。现货下单不提供合约持仓盈亏，不能将资产余额当作持仓成本。

- 查询余额、当前委托、近期历史订单与永续持仓。
- 下市价单或限价单、撤单、平掉选定的永续持仓，并提交持仓止盈止损单。
- 填写交易所原生交易对代码。Binance、Bitget 使用 `BTCUSDT`，Gate 使用 `BTC_USDT`，OKX 现货使用 `BTC-USDT`，永续使用 `BTC-USDT-SWAP`。OKX 永续数量单位是张；Bitget 现货市价买入选择计价币数量时按计价币金额下单。
- 先启用本次会话交易，再核对并确认每笔操作；可在 **设置 › 交易** 按操作关闭确认。网络请求失败时成交状态可能未知，应先刷新订单再决定是否重下。

密钥单独保存在 `settings.json` 同目录下的 `trading/accounts.json`。支持 POSIX 权限的系统上，目录权限为 `0700`，文件权限为 `0600`。密钥本身存进系统凭据库（macOS 钥匙串、Windows DPAPI、Linux Secret Service），没有凭据库时才明文留在该文件里。它不参与 OpenBar 的配置导出；只有在「设置 › 同步」设了同步密码才会同步，而且先在本机加密（Argon2id、AES-256-GCM）。账户数据按需刷新，未接入私有账户 WebSocket。交易窗口的交易对独立于图表品种。

交易所负责校验价格档位、数量精度、最小金额、API 权限与账户模式。API 需要具备相应的读取和交易权限。模拟环境使用独立的模拟 API 密钥。Bitget 支持经典账户 v2 与 UTA v3 统一交易账户，配置时须选择 API 密钥所属的账户类型。止盈止损分别提交为交易所订单，应核对每笔结果，并按需要撤销剩余保护单。

## OpenBar 与 TradingView 桌面版对比

| 对比维度 | OpenBar（v0.20.16） | TradingView 桌面版（免费档） |
|---|---|---|
| **底层架构与体积** | Go + MyGo 原生编译（DMG 5.5 MB / ZIP 7.2 MB） | Electron / Chromium 封装，体积与内存占用较大 |
| **账号与订阅费用** | MIT 开源免费，看图免登录、免 API Key、无广告 | 需注册账号，多项核心功能需按月付费订阅 |
| **多图布局与同屏指标** | 41 种布局（最多 8 图）、39 个内置项与指标数无付费限制 | 免费档限制单图与同屏指标数量 |
| **图表类型、VPVR 与对比** | 8 种图表（含平均 K 线、砖形图、基线）、VPVR（POC/VAH/VAL）、锚定 VWAP 与多品种百分比对比 | 砖形图、成交量分布（VPVR）等高级功能需付费档位 |
| **Pine Script 与策略回测** | 支持 Pine v5/v6 指标与 `strategy()` 回测（`Alt+B`），本机文件夹热加载 | 完整官方 Pine Script 与云端社区脚本库 |
| **K 线回放、模拟下单与警报** | 全周期免费本地回放、回放模拟下单与后台桌面通知警报 | 日内回放与多条云端警报需付费档位 |
| **技术扫描器与 L2 盘口** | 自选并行技术扫描器（`Alt+S`）与 Binance/Bybit 实时 L2 深度（`Alt+D`） | 网页版带扫描器；Level 2 深度需付费行情或券商接入 |
| **本地接口、CSV 导出与笔记** | 按需开启的 `127.0.0.1` Agent HTTP 接口、一键 CSV 导出与交易笔记（`Alt+N`） | 导出 CSV 需付费档位；无本地 Agent HTTP 接口 |
| **多市场与 A 股/港股稳定性** | 10 类市场，含国内期货与日股，A 股/港股支持东财+腾讯双源自动兜底 | 全球交易所更全，支持购买交易所官方实时数据 |
| **实盘下单与云端同步** | 支持 Binance、OKX、Bitget 现货及永续交易，API 密钥保存在本机；所有设备通过你自己的谷歌云端硬盘或选定的文件夹保持同一份配置和图表，设了同步密码后账户和密钥也加密同步 | 支持券商直连实盘下单与多设备云端同步 |

---

## 界面截图

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/indicators-dark.webp" alt="OpenBar 深色模式：BOLL、RSI 与 KDJ 多窗格指标联动"></td>
    <td width="50%"><img src="docs/screenshots/drawings-light.webp" alt="OpenBar 浅色模式：趋势射线、支撑线与多头盈亏比仓位计算"></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/settings-light.webp" alt="OpenBar 图表与坐标设置弹窗"></td>
    <td width="50%"><img src="docs/screenshots/indicators-list-dark.webp" alt="OpenBar 指标搜索、Pine Script 导入与模板管理"></td>
  </tr>
</table>

---

## 下载安装与快速开始

到 [GitHub Releases](https://github.com/margbug01/OpenBar/releases/latest) 下载最新版本（`v0.20.16`）：

- **macOS 13 及以上**：Apple 芯片下载 `OpenBar-v0.20.16-macos-arm64.dmg`，Intel 下载 `OpenBar-v0.20.16-macos-amd64.dmg`，将 `OpenBar.app` 拖进「应用程序」再打开。
- **Windows 10 / 11（x64）**：下载 `OpenBar-v0.20.16-windows-x64.zip`，解压到有写入权限的文件夹（如桌面或 `D:\OpenBar`，勿放 `Program Files` 以免影响自动更新），双击 `OpenBar.exe` 即可运行。
- **安卓 8 及以上（64 位，测试版）**：下载 `OpenBar-v0.20.16-android-arm64.apk` 直接安装。不会自动更新，新版本下载后覆盖安装，设置和数据都在。
- **iPhone / iPad（iOS 17 及以上，测试版）**：`OpenBar-v0.20.16-ios-unsigned.ipa` 没有签名，不能直接点开安装，要用 AltStore、Sideloadly 这类工具以你自己的 Apple 账号签名后装上。免费账号的签名 7 天到期，要重新签一次。不会自动更新。
- **Linux（x64，GTK 4.14 及以上）**：安装 `OpenBar-v0.20.16-linux-amd64.deb`（Debian 13+、Ubuntu 24.04+）或 `OpenBar-v0.20.16-linux-amd64.rpm`（Fedora、openSUSE），会自动装好 GTK 并提供 `openbar` 命令；Arch Linux 下载 `PKGBUILD` 后运行 `makepkg -si`；也可以运行 `curl -fsSL https://github.com/margbug01/OpenBar/releases/latest/download/install.sh | sh` 装到当前用户的 `~/.local`，这样应用内更新可用。deb / rpm / PKGBUILD 安装的版本不在应用内更新，随新的安装包升级。
- **界面语言与自动更新**：默认随系统语言自动切换简体中文、繁體中文或 English（「设置 › 外观 › 语言」可手动改，另有测试中的西班牙语和阿拉伯语（界面从右到左），没翻到的显示英文）。软件启动及每 12 小时自动检查 GitHub 新版，支持在「设置 › 关于」一键校验签名并增量更新重启。

### MetaTrader 5

OpenBar 通过一个只读的 Python 小程序 [`mt5_bridge.py`](tools/mt5_bridge)，从同一台 Windows 电脑上的 MT5 终端读取你券商的行情。它只监听 `127.0.0.1`，拒绝网页访问，不会下单。

1. 打开 MT5 并登录（模拟账户也可以），保持运行。
2. 安装 [Python 3.12](https://www.python.org/downloads/)（64 位），然后运行 `pip install MetaTrader5 aiohttp tzdata`。
3. 下载 [`mt5_bridge.py`](https://raw.githubusercontent.com/margbug01/OpenBar/main/tools/mt5_bridge/mt5_bridge.py)，运行 `python mt5_bridge.py`，窗口不要关。
4. 在 OpenBar 里按 `Ctrl+K`，「交易所」选 **MT5**，再选品种。

程序会从实时报价读出券商的服务器时间；休市时读不到，就用上次记住的，没有则按 UTC+2/+3（美国夏令时）算。K 线和 MT5 差几个小时的话，用 `--server-tz` 指定：`ny`（UTC+2/+3，美国夏令时）、`eu`（UTC+2/+3，欧洲夏令时）或固定时差如 `3`、`0`。

### 本地历史

想回放得比免费数据源更早，可以把自己的分钟线放进 `settings.json` 旁边的 `history` 文件夹（位置见「配置与缓存位置」），每个品种一个文件夹，每个月（UTC）一个文件：

```
history/NQ/2026-10.csv
history/NQ/2026-11.csv.gz
history/NQ/2026-12.part.csv
```

一行是一分钟：开盘时间（Unix 毫秒）、开、高、低、收、成交量，从旧到新，没有表头。没有成交的分钟可以不写。文件可以用 gzip 压缩；还没走完的月份可以命名为 `.part`，有整月的文件时以整月的为准。

```
1793629800000,25811.25,25816.5,25809,25814.75,412
```

搜 `NQ` 或 `HIST`，选 `HIST:NQ`。所有品种都和 CME 一样，从纽约时间 18:00 开始算一天。OpenBar 只读取这些文件；请确认数据来源允许你这样使用。

### 从源码编译

需要 [Go](https://go.dev/dl/)（低于 1.27.3 会自动拉取对应工具链）：

```sh
git clone https://github.com/margbug01/OpenBar
cd OpenBar/work
go test ./...

# Windows (x64)
go build -trimpath -ldflags="-H windowsgui -s -w" -o ../outputs/OpenBar.exe .

# macOS (Apple 芯片；Intel 加上 -platform darwin/amd64)
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 build -skip-dmg

# Linux (x64)：运行时需要 GTK 4.14+，编译不需要 cgo 和 GTK 头文件
go build -trimpath -ldflags="-s -w" -o ../outputs/openbar .
```

macOS 去掉 `-skip-dmg` 会一并打包 DMG；未配 Apple 开发者证书时使用 ad-hoc 签名，本机可直接运行。

---

## 快捷键与常用操作

| 分类 | 操作 / 快捷键 | 作用 |
|---|---|---|
| **图表导航** | 拖动图表 / 滚轮 | 平移时间 / 以鼠标所在 K 线为中心缩放全部窗格 |
| **坐标缩放** | 价格轴滚轮或上下拖 / 双击价格轴 | 手动缩放价格轴 / 恢复自动缩放 |
| **窗格最大化** | 双击主图或副图 | 最大化当前窗格；再双击还原原有副图布局，保留缩放与指标设置；「设置 › K线 › 双击图表」可改成重置图表（日线上打开当天分时） |
| **图表复位** | <kbd>Ctrl+R</kbd>（macOS 为 <kbd>⌘R</kbd>） / 右键「重置图表」 | 回到最新 K 线、恢复默认缩放与各窗格自动价格缩放；快捷键可在设置中修改 |
| **日线分时** | 日线上右键 K 线列，选择「打开当天分时图」 | 打开当天分时图（分时图内 <kbd>PageUp</kbd>/<kbd>PageDown</kbd> 换日期、滚轮最多连看 10 天）；设置里可启用单击打开 |
| **周期与日期** | 数字键 <kbd>1</kbd>–<kbd>9</kbd> / <kbd>Alt+G</kbd> | 快速切换 K 线周期，菜单里没有的（如 `6`、`90`、`2D`）回车后加进周期菜单；0 开头、5 位以上或超过 1440 的数字转品种搜索 / 转到指定日期；底栏支持区间预设与时区切换 |
| **界面缩放** | <kbd>⌘=</kbd> / <kbd>⌘-</kbd> / <kbd>⌘0</kbd> | 放大、缩小、重置整个应用界面缩放（Windows / macOS 均支持，也可在设置里调整） |
| **搜索与自选** | <kbd>⌘K</kbd> / 点品种名 / 直接打字 | 打开全局品种搜索弹窗；<kbd>Space</kbd>/<kbd>↓</kbd>/<kbd>↑</kbd> 在自选里顺序切标 |
| **自选栏布局** | 拖自选栏左沿 / 顶栏自选按钮 | 调整自选栏宽度 / 切换右侧、图表下方多列或隐藏；点行左侧彩旗丝带打标并筛选 |
| **画线与编辑** | 顶栏「画图」/ 双击画线 / <kbd>Esc</kbd> 或画图时右键 | 展开或收起左栏 / 打开画线设置 / 退出工具与取消选中；支持 <kbd>⌘Z</kbd>/<kbd>⇧⌘Z</kbd>、<kbd>⌘C</kbd>/<kbd>⌘V</kbd>、<kbd>Delete</kbd> |
| **线条工具** | <kbd>Alt+T</kbd> / <kbd>Alt+H</kbd> / <kbd>Alt+V</kbd> / <kbd>Alt+C</kbd>（macOS 为 <kbd>⌥</kbd>） | 选用趋势线、水平线、垂直线、十字线，与 TradingView 一致；可在设置中修改。市场热力图改为 <kbd>Alt+M</kbd> |
| **测量与对象树** | <kbd>Shift</kbd>+点击或拖拽 / <kbd>Alt+O</kbd> | 临时测量涨跌幅、K 线数、时长与成交量 / 打开对象树统一管理指标、画线与警报 |
| **警报与回放** | <kbd>Alt+A</kbd> / 价格轴悬浮 `⊕` / 顶栏「回放」 | 添加与管理价格警报 / 选点切入 K 线回放与模拟下单（<kbd>Shift+→</kbd> 步进、<kbd>Shift+←</kbd> 退一步） |
| **回测与扫描** | <kbd>Alt+B</kbd> / <kbd>Alt+S</kbd> | 打开策略回测报告（权益、回撤、成交明细）/ 打开自选技术扫描器 |
| **盘口与笔记** | <kbd>Alt+D</kbd> / <kbd>Alt+N</kbd> | 展开或收起实时 L2 盘口深度（币安与 Bybit，点价设警报）/ 打开按品种保存的交易笔记 |
| **多图与期货** | 顶栏布局按钮 / 顶栏 `ETH` `RTH` / <kbd>⌘,</kbd> | 切换 1–8 图布局与同步、保存布局 / 切换期货全时段与常规时段 / 打开设置 |

---

## 内置指标公式与 Pine Script 支持

<details>
<summary>展开查看 39 个内置指标与策略的默认参数与算法口径</summary>

其中 8 个指标以 Go 原生实现：

| 指标 | 默认参数 | 算法 |
|---|---|---|
| MA | 5 | 源（默认收盘价）的简单平均 |
| EMA | 12 | α = 2/(n+1)，第一个值是前 n 根的 SMA |
| BOLL | 20, 2 | 中轨 = SMA(20)；上下轨 = 中轨 ± 2 × 总体标准差 |
| MACD | 12, 26, 9 | DIF = EMA(12) − EMA(26)；DEA = EMA(DIF, 9)；柱 = DIF − DEA |
| RSI | 14 | 涨幅、跌幅各做 Wilder 平滑（RMA，α = 1/n，首值是 SMA） |
| KDJ | 9, 3, 3 | RSV 是收盘价在 9 根最高最低之间的位置；K、D 从 0 起逐级平滑（同 TradingView 社区脚本）；J = 3K − 2D |
| VOL | 20 | 成交量和它的 20 根均量 |
| AMO | 20 | 成交额，按成交量 × 典型价 (高+低+收)/3 估算，和它的 20 根均线 |
| VPVR | 24 行、70% 价值区、30% 宽 | 可视范围成交量分布：按价位分桶统计涨跌量，标出 POC 与 VAH/VAL 价值区 |

MA、EMA、BOLL、MACD、RSI 支持换源（开、高、低、收、hl2、hlc3、ohlc4），MA、EMA、BOLL 支持偏移。其余 31 个内置项（28 个指标与 3 个策略）以 Pine Script 实现（源码位于 `work/indicators`），默认值与 TradingView 一致：

| 分组 | 指标 / 策略 |
|---|---|
| 均线 | WMA（9）、HMA（9）、VWMA（20） |
| 通道 | 肯特纳通道 KC（20, 2, ATR 10）、唐奇安通道 DC（20）、线性回归通道 LinReg（100, 2σ，含 R² 读数）、拉斯维加斯通道 Vegas（EMA 12 过滤线，EMA 144/169 与 576/676 隧道） |
| 趋势 | 一目均衡表（9, 26, 52, 26）、SAR（0.02, 0.02, 0.2）、SuperTrend（10, 3）、波动止损 VStop（20, 2）、DMI（14, 14）、Aroon（14）、Pivots HL 枢轴高低点（10, 10，标价格）、自动趋势线 Trendlines（10，连接最近两个同类分形） |
| 震荡 | StochRSI（3, 3, 14, 14）、CCI（20）、WR（14）、ROC（9）、TRIX（18）、BIAS（6, 12, 24）、RSI 背离（14, 5/5 枢轴，常规与可选隐藏背离） |
| 波动 | ATR（14，RMA） |
| 成交量 | VWAP（按交易日重算，可开标准差带）、OBV、MFI（14）、CMF（20） |
| 形态 | 聪明钱结构 SMC（内部与大级别 BOS/CHoCH、会失效的订单块 OB、随回补变窄的 FVG、等高等低 EQH/EQL、流动性扫单、前日/前周高低、溢价折价区）、K 线形态识别（吞没、锤子/流星、启明星/黄昏星、十字星）、缠论（K 线包含处理、分型、笔（合并后至少隔 4 根）、简化线段、中枢、三类买卖点，7 个警报条件） |
| 策略 | 双均线交叉策略（9/21）、超级趋势策略（10, 3） |

VWAP、`timeframe.change("D")` 等按交易日计算的规则：加密货币按 UTC 0 点切日（与 TradingView 一致），美股/A 股/港股按开盘时间，CME 期货按纽约 18:00。

</details>

### 自定义 Pine Script 指标目录与能力边界

指标文件夹位于设置旁（Windows `%APPDATA%\OpenBar\indicators`，macOS `~/Library/Application Support/OpenBar/indicators`，Linux `~/.config/OpenBar/indicators`），一个 `.pine` 文件即一个独立指标或策略：

- **热加载与 AI 友好**：OpenBar 每 1.5 秒监听一次指标文件夹，新增或修改 `.pine` 自动生效并带语法检查；目录内附带 `README.md` 与 `_status.json`，方便让 Coding Agent 直接生成并校验自定义指标与策略。
- **已支持语法**：`indicator` / `study`、`strategy()`（`strategy.entry`、`strategy.close`、`strategy.close_all`、`strategy.exit`、`strategy.cancel`、`strategy.cancel_all`、仓位/手续费/滑点/按加仓 ID 独立平仓及 `strategy.*` 绩效变量）、`input.*`、`var`、`:=`、`if` / `for` / `while` / `switch`、自定义函数、自定义类型（`type`）与方法（`method`）、`enum` 与 `input.enum`、`x[n]`、`ta.*`、`math.*`、`color.*`、`plot`、`hline`、`fill`、`bgcolor`、`plotshape`、`plotchar`、`plotarrow`、数组（`array.*`，含字符串数组、`array.join`）、全部 `str.*` 函数、`map.*`、`matrix.*`、`label`、`line`、`box`（`new`、`delete`、`copy`、`get_*`、`set_*`、延伸、箭头、对齐、`max_*_count`）、`linefill`、`chart.point`，以及任意周期、跨品种的 `request.security`（`BINANCE:ETHUSDT`、`TVC:DXY`、`US:SPY`…，后台拉取并按 K 线收盘时间对齐，历史不重绘；支持 lookahead、gaps、多值元组与平均 K 线）。脚本可从剪贴板或 raw URL / GitHub Gist 链接导入，编辑器里一键复制代码分享。
- **暂不支持**：`import` / 库。由编译器生成的完整清单见 [docs/pine-compatibility.md](docs/pine-compatibility.md)。

---

## 已知边界与限制

- **交易范围**：交易窗口支持 Binance、OKX、Bitget 现货及 USDT 永续账户，以及通过 Exness Trader API 1.0.2 接入的 Exness 差价合约账户（Ed25519 签名；开平仓、部分平仓、限价/止损挂单、止盈止损），其余行情源仅用于看图。K 线回放模拟下单与 Pine 策略回测仍为本地模拟。
- **部分市场覆盖与延迟**：未接入北交所、韩国 KOSDAQ、币安交割/币本位合约以及 Bybit/MEXC 的 USDC 永续；CME 期货晚 10 分钟、韩股与日股晚 20 分钟、VIX 与欧洲各交易所晚 15 分钟、日经 225 晚 30 分钟，Yahoo 的日股分钟线从 9:00 开盘后几分钟才开始；外汇来自 Yahoo 公开源，无成交量，周日开盘头几小时缺失，日线最多回看 730 天。
- **A 股 / 港股分钟历史上限**：东方财富分钟线约 1.5 个月（1m 仅当日）；触发腾讯兜底时 5m/15m 最多 320 根、1h 最多 400 根、1m 最多 800 根、港股分钟线最多 5 个交易日。
- **平台范围**：macOS 预编译包有 Apple 芯片（arm64）和 Intel（amd64）两种，都需要 macOS 13 及以上。Linux 包只有 x64，需要 GTK 4.14 及以上；文字用系统字体排版，DejaVu Sans 这类偏宽的字体下少数标签会以省略号结尾。

---

## 常见问题

<details>
<summary><b>指标数值和国内软件或别的平台略有差异？</b></summary>

EMA、RSI、MACD 均为递推计算，开头几十根受起点影响，往左多加载历史后会迅速收敛。KDJ 的差异来自起点定义：同花顺/通达信的 K、D 从 50 起算，TradingView 社区脚本与 OpenBar 从 0 起算，数根之后会收拢一致。

</details>

<details>
<summary><b>K 线一直加载不出来怎么办？</b></summary>

先确认浏览器能访问 `https://data-api.binance.vision/api/v3/ping`。若访问受限，请开启代理软件的「系统代理」后重试；OpenBar 会自动重读系统代理（Windows 每次连接都读，macOS 最多隔 3 秒），无需重启。也可以在「设置 › 网络」里直接填代理（三个平台都支持 SOCKS5）并测试连接。不支持 PAC 脚本；跟随系统时，SOCKS 代理仅 macOS 支持。A 股与港股国内直连且自带腾讯兜底。

</details>

<details>
<summary><b>切换品种时报「请求太频繁 / Too many visits」，IP 会被交易所封吗？</b></summary>

切一次品种，OpenBar 只发 2–3 个 REST 请求（品种信息、K 线，永续多一个资金费率）加一条 WebSocket，远低于交易所的上限（币安每个 IP 每分钟 6000 权重，Bybit 每个 IP 每 5 秒 600 次）。交易所一旦回「太频繁」（HTTP 429/418，Bybit 的 10006、10018 或 403 access too frequent），OpenBar 会按它要求的时间停止向这个交易所发请求，至少 1 分钟，Bybit 的 403 是 10 分钟，期间图上直接提示，不会越问越多把 IP 问封。Bybit 的 Too many visits 也可能来自它整体繁忙，并不是这台电脑问多了，等一会儿就好。

</details>

<details>
<summary><b>期货为什么晚 10 分钟？ETH 和 RTH 有什么区别？</b></summary>

CME 实时行情需要交易所付费授权，公开免费源（Yahoo、TradingView 免费版）均延迟 10 分钟，OpenBar 采用 Yahoo 返回的交易所真实成交价（精确落到最小跳动，如 NQ 0.25）。看期货时顶栏可切 **ETH**（电子盘全时段，纽约 18:00–次日 17:00）和 **RTH**（常规时段，纽约 9:30–16:15，只影响日内周期）。

</details>

<details>
<summary><b>期货、美股的历史能往前拖多远？</b></summary>

取决于 Yahoo 返回上限：1m 最近 30 天，5m/15m 最近 60 天，1h/4h 最近 730 天，日线/周线/月线全量（外汇日线由小时线合成，730 天）。RTH 的 1h/4h 由半小时线拼出，最多 60 天。

</details>

<details>
<summary><b>交易日分隔线与「一天的起点」怎么设置？</b></summary>

在「设置 › 图表 › 交易日分隔线」可开关并调整颜色、线型与线宽。期货（纽约 18:00）、美股（纽约 9:30）、外汇（伦敦 0:00）按各自交易时段画线；OANDA 和 biquote 的贵金属、指数 CFD、美油和天然气（以及 OANDA 的铜）按纽约 18:00 的交易时段画线（冬令时即东八区早上 7 点），布伦特原油（UKOIL、BCOUSD）和 biquote 的 LME 工业金属（铜、铝、锌、铅、镍）按伦敦 01:00 开盘画线（冬令时即东八区 09:00），货币对按各自日线开盘切日（OANDA 伦敦 0:00、biquote UTC 0:00）；加密货币可在「设置 › 坐标 › 一天的起点」选择按图表时区 0 点或 UTC 0 点切日。

</details>

<details>
<summary><b>macOS 提示「无法打开」或 Windows 弹出 SmartScreen？</b></summary>

个人开源项目未购置商业代码签名证书。macOS 请先把 `OpenBar.app` 拖入「应用程序」，再到「系统设置 › 隐私与安全性」点击「仍要打开」，或执行 `xattr -dr com.apple.quarantine /Applications/OpenBar.app`；Windows 点击「更多信息」再点「仍要运行」即可。

如果 Windows Defender 把 `OpenBar.exe` 报成 `Wacatac.B!ml` 之类的木马：结尾的 `!ml` 表示这是机器学习模型的判断，没有签名的新程序容易被误判。先别急着放行，核对一下文件：在 PowerShell 里运行 `Get-FileHash OpenBar.exe`，结果应与 [Releases](https://github.com/margbug01/OpenBar/releases) 页面上该版本 `OpenBar.exe` 旁的 SHA-256 一致。不一致就不要运行，删掉后到 Releases 重新下载；一致但仍被拦截，请开 issue 告诉我们版本号和病毒库版本。

</details>

<details>
<summary><b>更新装不上怎么办？</b></summary>

应用内更新需要写入程序所在目录：macOS 必须拖到「应用程序」后运行（不要直接在 DMG 里启动），Windows 解压到非 `Program Files` 目录，Linux 用 `install.sh` 装到 `~/.local`（deb / rpm / PKGBUILD 装的版本随安装包升级）。连 GitHub 同样走系统代理；实在不行可直接到 Releases 下载新版覆盖，设置和画线均存放在用户数据目录不会丢失。

</details>

<details>
<summary><b>为什么不把字体打包进去？</b></summary>

样式声明了 `MiSans, system-ui`：系统装了 [MiSans](https://hyperos.mi.com/font/zh/download/) 会自动启用，未安装时使用系统默认字体，以保持安装包精简。

</details>

---

<details>
<summary><b>自己打的周期（6 分、90 分、2 日线）是怎么来的？</b></summary>

交易所没有的周期，用它有的、能整除这个周期的最大那一档拼出来：币安 6 分钟用 3 分钟拼，7 分钟用 1 分钟拼。币的分钟、小时线每天从 UTC 0 点重新起算，除不尽一天的（7 分、5 小时）当天最后一根短一些，和 TradingView 一样；股票、期货从每段交易时段的开头起算。几日线：币按自然日，股票、期货按交易日（2 日线就是两个交易日，碰上假期那根少一天）；几周从周一起算，几个月从 1 月起算。拼出来的线能看多远，取决于拼它的那一档有多远：A 股、港股的 1 分钟、5 分钟线只有最近几天到一个多月，雅虎的 1 分钟线 30 天。币安的 8 小时、3 日、6 小时线用这个办法拼出来，和币安自己的逐根对过，开高低收和成交量一致。

</details>

## 构建、开发与发版

### 测试与截图脚本

- **离屏 UI 测试**：使用 MyGo `ui.Tester` 在不联网状态下验证真实点击、拖拽与布局；设置 `CANDLE_SHOTS=<目录> go test` 可导出画面 PNG。
- **实网行情回归**：
  - `CANDLE_LIVE=1 go test -run TestLive .`（Binance 加载、推送、翻页与指标增量校验）
  - `CANDLE_LIVE=1 go test -run TestExchangesLive ./market`（Bybit / MEXC，需代理）
  - `CANDLE_LIVE=1 go test -run TestYahooForexLive ./market`（Yahoo 外汇，需代理）
  - `CANDLE_LIVE=1 go test -run TestTencentLive -v ./market`（东财/腾讯双源与自动兜底）
- **繁体中文**：改完 `work/lang/en.go` 后运行 `go run tools/hant.go` 重新生成 `work/lang/hant.go`；用词不对就改 `tools/hant_words.txt`，不要直接改生成的文件。
- **多语言校验**：所有中文文案通过 `lang.T` / `lang.F` 翻译至 `work/lang/en.go`，`go test ./lang` 与 `TestEnglishShowsNoChinese` 会强制拦截漏翻。
- **刷新官网与 README 截图**：英文截图运行 `cd work && CANDLE_README=<目录> CANDLE_README_LANG=en go test -run TestReadmeShots .` 与 `python tools/shots.py <目录> docs/screenshots/en`；中文截图去掉 `CANDLE_README_LANG=en` 输出到 `docs/screenshots`（需 Pillow，可用 `uv run --with pillow python ...`）。

### 更新 Windows 资源与 macOS 图标

图标母版位于 [docs/icon.svg](docs/icon.svg) 与 [docs/icon-macos.svg](docs/icon-macos.svg)。改版本或图标后重新生成两份 `.syso`：

```powershell
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --icon assets/icon.png --manifest gui --product-name OpenBar --file-description "OpenBar K 线图" --product-version 0.20.16 --file-version 0.20.16 --original-filename OpenBar.exe
cd cmd/candleshim
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --icon ../../assets/icon.png --manifest gui --product-name OpenBar --file-description "OpenBar（原 Candle）" --product-version 0.20.16 --file-version 0.20.16 --original-filename Candle.exe
```

重新生成 macOS 图标：

```sh
go run tools/macicon.go docs/icon-macos.svg work/assets/icon-macos.png
```

iOS 图标不能透明、圆角由系统裁，要用铺满的那张；`mygo.json` 没有单独的 iOS 图标字段，`tools/release.go` 打 iOS 包时会临时换上，自己用 `mygo build` 打包前要把 `icon` 临时改成 `assets/icon-ios.png`，否则四周会有白边：

```sh
go run tools/macicon.go docs/icon-ios.svg work/assets/icon-ios.png
```

### 构建安卓版

需要 Android SDK、NDK 和 JDK 17 以上，`mygo doctor` 会检查。在 `work/` 里运行 `mygo build -platform android/arm64`，APK 在 `outputs/android/`。没有设 `android.keystore` 时用调试密钥签名，和发布的安装包不能互相覆盖，只适合自己装。安卓图标的前景图改了之后重新生成：

```sh
go run tools/macicon.go docs/icon-android.svg work/assets/icon-android.png
```

### 发版流程

使用 [`tools/release.go`](tools/release.go) 自动完成版本同步、Windows `.syso` 与 `Candle.exe` 转接程序构建、各平台并行 `mygo build`、DMG/ZIP/deb/rpm/PKGBUILD 打包和并发上传：

1. **一次性预装工具**（装进 `GOBIN`，省去每次 `go run` 编译开销）：

   ```sh
   go run tools/release.go setup
   ```

2. 若改动了 `work/go.mod`，先在根目录运行 `go run tools/licenses.go` 同步 `licenses/`。
3. 生成或编辑 [`CHANGELOG.md`](CHANGELOG.md) 顶部的 `## <版本>` 说明：

   ```sh
   openbar-release changelog 0.20.16
   ```

4. 一键测试、改版本号、提交打 tag 并发布：

   ```sh
   # 本机全并行签名构建 + 并发上传（私钥不出本机）
   openbar-release cut 0.20.16 -mode local

   # 或仅推送 tag，由 GitHub Actions (.github/workflows/release.yml) 各平台并行构建发布
   # （需先在仓库 Secrets 配置 MYGO_UPDATER_PRIVATE_KEY）
   openbar-release cut 0.20.16 -mode tag
   ```

分步调用同样支持：`openbar-release bump <版本>`、`openbar-release build`、`openbar-release upload -publish`。私钥默认读取 `$HOME/Library/Application Support/mygo/update-keys/Candle/mygo-update.key`（权限 600，绝不提交到仓库），也可通过 `MYGO_UPDATER_PRIVATE_KEY` 传入；公钥配置在 `work/mygo.json` 的 `updates.publicKey`。

### 官网维护

GitHub Pages 官网直接从 `main` 分支的 `docs/` 发布（零构建步骤）。修改产品能力时保持 [README.md](README.md)（英文默认）、[README.zh-CN.md](README.zh-CN.md)（中文）、[docs/index.html](docs/index.html)（英文默认）、[docs/zh.html](docs/zh.html)（中文）、[docs/llms.txt](docs/llms.txt) 和 [docs/sitemap.xml](docs/sitemap.xml) 同步。

---

## 致谢与许可证

- [MyGo](https://github.com/egoist/mygo)：原生跨平台界面库
- [coder/websocket](https://github.com/coder/websocket)：实时行情 WebSocket
- [Binance](https://developers.binance.com/docs/binance-spot-api-docs)、[Bybit](https://bybit-exchange.github.io/docs/v5/intro)、[MEXC](https://mexcdevelop.github.io/apidocs/)：公开行情接口
- [TradingView](https://www.tradingview.com/)：图表交互与指标口径参照
- [MiSans](https://hyperos.mi.com/font/zh/download/)：可选字体（未随包分发）

OpenBar 以 [MIT](LICENSE) 协议开源。内置的第三方开源许可文本位于 [`licenses/`](licenses/)。本项目与 TradingView、Binance、OKX、Bitget、Bybit、MEXC 无隶属关系，不构成任何投资建议。

**同作者的其他 MyGo 应用**：[Mami](https://github.com/margbug01/mami) · [MySpotify](https://github.com/margbug01/MySpotify) · [MyShoes](https://github.com/margbug01/ShoesGUI) · [OpenBar](https://github.com/margbug01/OpenBar)
