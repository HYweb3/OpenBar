# OpenBar 本地真实交易定制升级说明

> 适用版本：本地 **0.13.12**（基于官方 **v0.13.1** 合并本地真实交易定制）
> 源码仓库：`/Users/www1/Documents/ChatGPT/openbar`，分支 `codex/multi-exchange-trading`
> 安装位置：`/Applications/OpenBar.app`（已替换为 0.13.12 并 ad-hoc 签名）

## 一、升级总览

本次升级把本地定制的**多交易所真实交易**能力完整整合进官方 v0.13.1，覆盖菜单入口、下单工具栏、仓位计算、杠杆/仓位模式、止盈止损、交易统计与设置界面，并修复若干会在实盘直接导致拒单或计算错误的缺陷。

| 项目 | 内容 |
| --- | --- |
| 基线版本 | 官方 v0.13.1（警报/Webhook、自定义大周期、平滑缩放、Pine table 等） |
| 本地版本 | 0.13.2 → 0.13.8 → 0.13.9 → 0.13.10 → 0.13.11 → 0.13.12（逐步叠加） |
| 支持交易所 | Binance USDⓈ-M、OKX SWAP、Bitget USDT-FUTURES（经典 v2 / UTA v3） |
| 支持市场 | 现货、USDT 永续；实盘与模拟盘分别配置 |
| 主要入口 | 工具 › 真实交易；工具 › 交易所 API（原「交易所交易」） |
| 提交 | `987db58`、`48dee27`、`0573b08`、`14bbb44`（另含 `e6f70ce` 与合并提交 `23e12de`） |

## 二、功能升级明细

### 1. 真实交易入口与下单工具栏

- 「工具 › 真实交易」提供与模拟交易一致的下单工具栏：**单行可拖动**，拖动位置写入设置并重启保留，默认底部居中。
- 工具栏显示账户盈亏胶囊（点开真实交易统计）、交易所杠杆、市价/限价、固定数量或百分比（默认百分比 50%，可选 10% / 25% / 50% / 80% / 100%）、买入/卖出、止盈止损、挂单菜单、持仓平仓；状态与消息合并到同一行以压低高度，刷新改为小图标。
- 图表持仓标签改为左右分色胶囊，显示「多/空 · 开仓价 | 盈亏金额（百分比）」；左侧文字按胶囊背景反色，盈利或亏损、多单或空单都保持开仓价清晰可见；“快速平仓”统一改为“平仓”。
- 同一交易所可保存多组命名 API Key 并设默认账户；密钥独立保存在本机账户文件（`~/Library/Application Support/OpenBar/trading/accounts.json`），不参与图表配置导出与同步。

### 2. 仓位计算、合约单位与精度

- 新增统一规格表 `work/trading/spec.go`，集中维护三所常见品种的**面值、数量步长、最小数量、最小名义金额**；UI 与实盘校验共用 `PercentAmount` / `FloorToStep` / `FormatQty`。
- 百分比下单按交易所步长取整并检查下限，低于最小数量或最小名义金额时直接拒绝并提示，不再提交必然被拒的单。
- 修复 OKX 合约面值硬编码错误（BNB 0.1→0.01、AVAX 0.1→1、DOGE 100→1000、TRX 1→1000），此前这些品种数量会偏差 10~1000 倍。
- 实测单位：Binance 为基础币（BTC/ETH 步长 0.001、XRP 0.1）；OKX 为张（BTC 每张 0.01、ETH 0.1、XRP 100，步长 0.01 张）；Bitget 为基础币（BTC 0.0001、ETH 0.01、XRP 整数）。

### 3. 杠杆与仓位模式

- 新增 `Client.AccountLeverages(ctx, symbol)` 读取交易所账户杠杆设置：
  - Binance：`/fapi/v2/positionRisk`
  - OKX：`/api/v5/account/leverage-info`（区分 cross / isolated）
  - Bitget 经典：`/api/v2/mix/account/account`
  - Bitget UTA：`/api/v3/account/settings.symbolConfigList`
- 杠杆优先级：**当前持仓设置 → 当前品种账户设置（匹配保证金模式与方向）→ 默认 10×**；现货返回 0；不再借用其他品种杠杆。设置只在首次/手动刷新/超过 1 分钟时拉取，避免浪费限频，读取失败不影响交易。
- 新增 `Client.PositionMode(ctx)` 自动读取三所仓位模式（Binance `positionSide/dual`、OKX `account/config.posMode`、Bitget `posMode` / UTA `holdMode`），据此发送 `positionSide` / `posSide` / `tradeSide`，不再手选 net/long/short。

### 4. 止盈止损与图表线

- 买入/卖出按钮后新增「止盈 止损」：无持仓时设置入场预设 SL/TP，有持仓时进入保护单编辑，可撤销与修改。
- 图表止损线为**红色**、止盈线为**绿色**，标签只显示价位（去掉“真实止损/真实止盈”文字）；价位标签改在绘制阶段与虚线使用同一个价格→像素映射同帧绘制，缩放、平移、切换周期或任意图表操作都不会偏离线，overlay 只保留透明点击热区。
- 修复 Bitget 入场预设止盈止损传 `presetStopLossExecutePrice / presetStopSurplusExecutePrice = 0` 导致的 `[40808] exeTakeProfitPrice gt 0` 报错：只传触发价、省略执行价（按市价成交）。

### 5. 真实交易统计

- 订单历史改为与模拟盘成交记录一致的表格：加宽时间列完整显示、新增**平仓收益**列，方向用彩色胶囊，支持撤单。
- 新增胜率、盈亏比、最大回撤、胜负笔数、资金曲线与两行 KPI 卡；统计弹窗加宽至 880px。
- 统计逻辑在 `work/real_stats.go`：取当前品种近 100 条历史订单按 FIFO 配对，双向持仓按 long/short 分账，单向按净仓账本，ReduceOnly 优先判平仓；OKX 张数按面值换算为币数（避免收益放大 100 倍）；初始权益 = 当前余额 − 已实现盈亏，界面标注口径。

### 6. 交易所 API 设置界面

- 工具菜单「交易所交易」改名为「**交易所 API**」，弹窗标题与英文（Exchange API）同步，内部 key 不变。
- 交易所、页面 Tab、市场（现货 / USDT 永续）、Bitget 账户类型（经典 v2 / UTA v3）、已保存账户列表改为**带选中态的分段控件**。
- 配置页分为三张带标题与说明的卡片：①已保存的交易账户（选择 / 新增 / 设为默认）②账户参数（名称 / 市场 / 账户类型 / 模拟盘）③API 密钥（Key / Secret / Passphrase + 主色保存按钮）。
- 修复英文小窗口（960×560）下 “Exchange” 与 “Account type” 标签折行，补齐新增文案的英文翻译。

### 8. 策略回测区间
- 策略回测报告新增「回测区间」控制：最近 30 天 / 60 天 / 180 天、默认最近 1 年，并可输入开始/结束日期（YYYY-MM-DD）自定义。
- 区间基于当前加载 K 线的最新一根日期计算；切换区间会在该子集上重新运行 Pine 策略，KPI、资金曲线、回撤和成交明细同步更新，图表上的成交标记仍保留完整范围。
- 成交明细第一列新增开仓时间（`YYYY-MM-DD HH:mm`）；新增区间重算与界面回归测试。

### 9. Yahoo 不可用时的备用数据源

参考 [SnowView](https://github.com/kaitoX2024/snowview) 使用的公开接口，新增 `market/backup.go`：Yahoo 报价或 K 线请求失败（本机当前为 429 限流）时自动切换到备用源，无需手工设置或 API Key。

| 市场 | 备用源 | 覆盖范围 |
| --- | --- | --- |
| `US:代码`（美股 / ETF） | 新浪 `US_MinKService` + `hq.sinajs.cn` | 分钟 1/5/15/30/60 分钟、日线；报价取收盘价与前收 |
| `CME:NQ/ES/YM/GC/SI/CL` | 新浪 `GlobalService` / `GlobalFuturesService` | 5/15/60 分钟与日线；只覆盖主力合约 |
| `FX:货币对` | 新浪 `NewForexService` | 5/15/60 分钟与日线；无成交量 |
| `KRX:六位代码` | Naver 韩国本土接口 | 分钟与日线、报价 |
| `TSE:四位代码` | Naver 海外股票接口 | 日线、报价 |
| `CBOE:VIX`、`TVC:NI225` | Naver 指数接口，VIX 另备 Cboe CSV | 日线（指数无分钟备用），报价 |

- **自动切换**：`market.NewYahoo` 装配备用源；Yahoo 的 K 线、报价、品种信息、搜索任一请求失败即改用备用源，并在 15 分钟内让所有图表副本直接走备用源，避免反复打限流接口；备用源成功后保持该状态，Yahoo 恢复成功则自动切回。
- **一致性**：仍使用原来的 OpenBar 品种代码、价格精度与周期键；周/月线由日线按交易日历合成，非 1/5/15/30/60 分钟的周期由可用分钟线聚合；新浪分钟线按北京时间（外汇/期货）或纽约时间（美股）换算为开盘时间，Naver 分钟线按首尔时间换算。
- **不覆盖**：CME 微型合约（MNQ/MES/MGC/MYM/M2K/MCL）与罗素 2000（RTY）在新浪没有独立行情，仍只能依赖 Yahoo；备用源不按 RTH / ETH 开关裁切时段，CME 分钟线为完整电子盘、美股分钟线按新浪自己的时段口径，也不提供盘前/盘后底色。
- **排查命令**：`go run ./cmd/probe backup -symbol US:AAPL -interval 1h` 只测备用源；`go run ./cmd/probe fallback -symbol CME:NQ -interval 1h` 测「Yahoo 失败 → 备用源」整条链路。两者都支持 `-proxy` 走系统代理。

## 三、缺陷修复清单

| 问题 | 修复 |
| --- | --- |
| Bitget 单向持仓下单报 40774 | 开仓发 `tradeSide=open`，ReduceOnly 平仓发 `tradeSide=close` |
| 币安双向持仓报 `order's position side does not match` | 读取账户仓位模式后按买卖方向发 LONG/SHORT，单向发 BOTH |
| OKX 张数精度/面值错误、限价偏离 10% 被拒 | 规格表统一面值与步长，限价贴近市价（约 1% 内） |
| 百分比统一 6 位小数被拒单 | 按交易所步长取整并校验最小数量/名义金额 |
| Bitget 入场预设止盈止损报 40808 | 省略执行价字段，只传触发价 |
| 真实交易统计收益放大 100 倍 | OKX 张数按面值换算 |
| 缩放/平移时止盈止损价位标签偏离线 | 标签改在绘制阶段与线同帧绘制，移除下推与边界 clamp |
| 英文小窗口标签折行 | 标签加宽并禁止折行 |

## 四、验证结果

- **单元测试**：每轮改动后均运行 `go test ./...`，全部通过；新增覆盖仓位规格与百分比、杠杆解析、仓位模式、入场止盈止损、统计计算、工具栏高度与拖动、价位标签贴线、交易界面中英文与小窗口等测试。
- **小额实盘全链路**（用户授权，约 10 USDT/笔）：限价挂单 → 撤单 → 市价开仓 → 持仓数量核对 → 设置止盈止损 → 撤销/修改 → 市价平仓 → 复查；Binance、OKX、Bitget 三所均 PASS，无残留订单或持仓。
- **BTC/ETH 六组**与**百分比九组**（3 所 × BTC/ETH/XRP）实盘验证数量精确、止盈止损与平仓正常。
- **只读验证**：杠杆设置、仓位模式、历史订单时间与均价解析三所通过；报告见工作区 `build/` 下的 `leverage-validation-real.*`、`position-mode-validation-real.*`、`position-sizing-validation.json`、`real-stats-validation.*` 等文件。
- **界面目视检查**：截图 `build/shots/exchange-trading-{credentials,small-english}.png`，布局清晰、无截断或溢出。

## 五、构建、安装与回滚

```
cd /Users/www1/Documents/ChatGPT/openbar/work
go build -trimpath -tags 'mygo_nodownload,mygo_noinspector' \
  -ldflags '-s -w \
    -X github.com/egoist/mygo.packageName=OpenBar \
    -X github.com/egoist/mygo.packageVersion=0.13.8 \
    -X github.com/egoist/mygo.packageIdentifier=dev.margbug.candle \
    -X github.com/egoist/mygo.packageUpdateFeed=https://github.com/margbug01/OpenBar/releases/latest/download/update-darwin-arm64.json \
    -X github.com/egoist/mygo.packageUpdateKey=a02RsNUjs3R+Dutl5itxgaAErsY9JDRnij90mtMWObI= \
    -X github.com/egoist/mygo.production=1' \
  -o OpenBar .
```

替换 `OpenBar.app/Contents/MacOS/OpenBar`、更新 Info.plist 版本号后执行 `codesign --force --deep --sign - /Applications/OpenBar.app` 并重启。历史二进制备份位于 `build/OpenBar-*`，完整 app 备份位于 `build/OpenBar.app.backup-v0.13.*`；需要回滚时复制回对应版本二进制与 plist 即可。

## 六、已知限制与注意事项

- **Bitget UTA**：当前 API Key 对应的账户实际为经典模式，查询 UTA 配置会返回 40084；这是账户配置不匹配，不是代码缺陷，需在 Bitget 后台开通/切换 UTA 后使用。
- 止盈止损与杠杆设置依赖交易所接口，接口失败时交易仍可进行但杠杆回退为 10×，界面会显示来源。
- 真实交易直接操作交易所账户，请先用模拟盘或最小金额验证；历史小额实盘测试均已平仓，无残留仓位或挂单。
- 统计口径为「近 100 笔按先进先出配对」，仅供复盘参考，不替代交易所账单。

## 七、相关提交

| Commit | 说明 |
| --- | --- |
| `e6f70ce` | 本地多交易所真实交易、UI 对齐与修复 |
| `23e12de` | 合并官方 v0.13.1，保留本地交易定制 |
| `987db58` | 统一仓位规格与百分比计算，修正精度/门槛 |
| `48dee27` | 完成三所真实交易定制（杠杆、仓位模式、止盈止损、统计、工具栏与翻译） |
| `0573b08` | 止盈止损价位标签始终贴线 |
| `14bbb44` | 菜单改名「交易所 API」并整理设置界面 |
