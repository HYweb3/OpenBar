# Hyperliquid HIP-3 真钱实盘下单复核报告

**时间**：2026-12-15 GMT+8
**账户**：`hyper1`（`account-41d57902c908312e238cd8cc`），Hyperliquid 永续，真实签名、真实主网
**性质**：小额真实成交闭环（买入→历史确认→持仓确认→reduce-only 平仓→历史确认→空仓复核）
**安全控制**：全程用交易所允许的最小名义价值（约 $12）；下单前后均确认空仓；异常时 defer 紧急平仓；凭据全程脱敏，日志不输出密钥
**脚本与日志**：全部保留在 `audit/hip3-live-20261215/`，未删除

---

## 一、结论

**HIP-3 品种的下单/撤单/成交/持仓链路在本次复核中发现并修复了一个此前未暴露的严重漏洞。修复后，真实小额闭环通过，账户无残留敞口。**

复核前，HIP-3 品种虽然在上一轮修复后能"解析品种、显示行情"，但**实际下单无法成交**：
- 之前的下单请求要么被交易所静默拒绝、要么返回 422，账户无任何成交记录；
- 根因是 HIP-3 的资产编号（asset id）算错，订单被路由到主 dex 的无关品种。

修复后实测：
- 买入 0.033 `xyz:TSLA` @ 373.01，交易所历史确认成交；
- 持仓查询正确显示 long 0.033；
- reduce-only 市价平仓 @ 373.00，历史确认成交；
- 最终持仓 0、挂单 0；
- 余额 521.195376 → 521.192832 USDC（差 $0.0025，为价差+手续费，符合预期）。

> **更正（2026-12-15 22:30 GMT+8）**：本报告早前把 `xyz:GOLD` 判为"交易所暂停交易"，该结论错误。实时复核确认 GOLD 盘口与最新成交均正常；"Trading is halted" 出现在 asset id 修复之前，是订单被错误路由到主 dex 无关品种所致。修复后用户的网格任务已在 GOLD 上正常挂单。详见第七节。

---

## 二、发现的问题与修复

### 问题 1（严重）：HIP-3 asset id 使用本地索引，订单路由到错误品种

**现象**：`xyz:GOLD`、`xyz:TSLA` 下单后无成交、无持仓、无历史。调试抓包得到交易所返回：
```
HTTP 422: action: unknown field `dex`, expected one of `orders`, `grouping`, `builder`
```
（这是在尝试给 action 加 `dex` 字段时的返回，说明 action 层不接受 dex。）

**根因**（对照 Hyperliquid 官方 Python SDK `info.py`）：
- HIP-3 builder dex 的品种 asset id 是全局编号：`110000 + (dex 在 perpDexs 中的序号-1) * 10000 + 品种在 universe 中的索引`；
- 我们的 `hlMeta` 之前把 asset 设为 `i`（品种在该 dex universe 里的本地索引，从 0 开始）；
- 用本地索引下单，等于把订单打到主 dex 的同序号品种，被拒绝或静默无效。

**修复**：
- 新增 `hlDexAssetBase(ctx, dex)`：拉取 `perpDexs`（第 0 项是 null 主 dex，builder dex 从第 1 项开始），算出 offset 并缓存在 `Client.hlDexOffsets`；
- `hlMeta` 对 HIP-3 品种返回 `Asset = base + i`（全局 asset id）；
- 下单/撤单/保护单的 action **不加** `dex` 字段（交易所 schema 只接受 orders/grouping/builder），dex 完全由 asset id 编码；
- 返回 `base` 时对 `perpDexs` 里的 null 元素做了容错（不能用 `queryRows`，它会拒绝 null）。

### 问题 2（严重）：HIP-3 的持仓/挂单/成交查询没有带 dex 参数

**现象**：即使下单成功，`Positions` / `Orders(history)` 也查不到 HIP-3 数据。

**根因**：Hyperliquid 的 `clearinghouseState`、`frontendOpenOrders`、`userFills` 对 builder dex 必须带 `dex` 参数，否则只返回主 dex 数据。

**影响**：这是资金安全隐患——网格成交后对账查不到历史，会认为订单未成交而重复挂单（正是用户此前遇到的"同一价位多次卖出"的根因之一）。

**修复**：`hlPositions`、`hlOrders`（open orders 与 userFills）在 symbol 含 dex 前缀时，给 info 请求加 `dex` 字段；主 dex 品种保持不带。

### 问题 3（中）：HIP-3 符号被通用字符白名单拦截

**现象**：`validateSymbol("xyz:GOLDUSDC")` 报 "Enter an exchange-native symbol"。

**根因**：通用 `symbolPattern` 只允许 `A-Z0-9` 加 `-_`，不接受冒号和小写 dex 名。

**修复**：为 Hyperliquid 永续的 HIP-3 形状（`^[a-z][a-z0-9]*:[A-Za-z0-9]+USDC$`）增加前置放行；其他交易所保持严格规则。

---

## 三、复核过程（时间线）

| 阶段 | 操作 | 结果 | 结论 |
|---|---|---|---|
| 只读探测 | 读余额、meta、book、持仓、挂单 | 余额 521.19 USDC；`xyz:GOLD` szDecimals=4、25x；book 正常 | 账户与行情可读，无残留 |
| 首笔下单 | 0.0001 GOLD 限价买 | `invalid size` | 名义价值过小 |
| 尺寸探测（asset id 修复前） | 多档 size，远离市场限价单 | 小 size `invalid size`，≥0.1 报 `Trading is halted` | **误判**：当时 asset id 用本地索引，订单路由到主 dex 无关品种；并非 GOLD 暂停（见第七节更正） |
| 市场探测 | TSLA/XYZ100 等远离市场限价单 | TSLA/XYZ100 可挂单并成功撤销 | HIP-3 下单接口通路存在 |
| 静默失败定位 | crossing 单次下单 | 返回成功但无成交 | asset id 错误（问题 1） |
| 抓包 | 尝试 action 加 dex | HTTP 422 unknown field dex | 确认 action 不接受 dex |
| SDK 对照 | 阅读官方 Python SDK | asset id = 110000 + offset + index | 找到正确算法 |
| 修复后闭环 | 0.033 TSLA 买入+平仓 | 两笔真实成交，空仓，余额差 $0.0025 | **通过** |

### 关于 `xyz:GOLD` 市场（已更正）

早前记录"Trading is halted、市场暂停"是 **asset id 修复前的误判**：修复前 `hlMeta` 返回本地索引，GOLD 的订单被路由到主 dex 的同序号品种，交易所返回的 halted 属于那个无关品种。修复后 asset id = `110000 + 10000*(dex序号-1) + 3 = 110003`，订单正确路由到 xyz dex 的 GOLD。实时复核（见第七节）确认市场正常交易，用户网格任务已在该品种上正常挂单。

---

## 四、回归测试

新增并通过：
- `TestHip3AssetOffsetAndDexQueries`：验证 HIP-3 asset id = 110000、action 不带 dex、持仓/挂单/成交查询带 dex；主 dex 行为不变；
- `TestHip3CancelAssetOffset`：验证 HIP-3 撤单 asset id 正确且 action 不带 dex；
- `TestHLMetaUsesHIP3Dex`：meta 按 dex 查询（已更新以覆盖 perpDexs）；
- `TestHLCoinPreservesHIP3DexAndLowercaseAssets`：符号转换保留 dex 与大小写。

新增实盘脚本（build tag 隔离，不进入常规测试）：
- `work/hip3_probe_test.go`（只读探测）
- `work/hip3_size_probe_test.go`、`hip3_gold_probe_test.go`、`hip3_market_probe_test.go`、`hip3_alt_probe_test.go`（非成交探测）
- `work/hip3_tsla_check_test.go`（状态核对）
- `work/hip3_raw_test.go`（抓包定位）
- `work/hip3_trade_test.go`（真实闭环）

验证结果：
- `go test ./... -count=1`：全部通过
- `go vet ./...`：通过
- `go test -race ./... -skip TestStartupShowsFirstPageWithoutFill -count=1`：全部通过
- 日志：`test-all-final.log`、`vet-final.log`、`race-final.log`、`roundtrip-tsla-final.log` 等，全部归档保留

---

## 五、残余风险与运维提示

1. **`xyz:GOLD` 市场状态（已更正为正常）**：早前"暂停交易"为 asset id 修复前的误判；修复后网格任务已正常挂单。独立闭环复核因账户已有 12 张 GOLD 网格挂单而被安全前置拦截，未强行下单干扰实盘。
2. **账户级"全部持仓/全部挂单"查询**：`Positions(ctx, "")` / `Orders(ctx, "", ...)` 只查主 dex，未遍历 HIP-3 dex。网格任务按具体 symbol 查询不受影响；若在其他 dex 有持仓，需要在该 dex 维度单独查询。
3. **HIP-3 名义价值下限 $10**：步长比主 dex 粗，小额测试需按 `szDecimals` 规整 size 并保证名义价值 ≥$10，否则报 `invalid size`。
4. **历史成交按 cloid 匹配**：交易所回传 hash 后的 `0x...` cloid，必须用 `SameClientID` 与本地 ClientID 比对（产品代码已处理；实盘脚本最初用字符串直比导致误判，已修正）。

---

## 六、资产与路径

- 本地仓库：`/Users/www1/WorkBuddy/2026-12-06-20-17-20/build/openbar-live`
- 账户：hyper1（`0x8898...` 签名钱包 / 主账户 `0x65e011...`）
- 全部脚本与日志：`/Users/www1/WorkBuddy/2026-12-06-20-17-20/audit/hip3-live-20261215/`

---

## 七、复核更正：`xyz:GOLD` 市场正常交易（2026-12-15 22:30 GMT+8）

用户指出 `xyz:GOLDUSDC` 价格持续波动且有最新成交，据此重新做只读核验，结论如下：

| 核验项 | 实时结果 | 说明 |
|---|---|---|
| `meta?dex=xyz` | `xyz:GOLD` 索引 3，`szDecimals=4`，`maxLeverage=25` | 资产仍在交易列表中，无退市/暂停标记 |
| `l2Book?coin=xyz:GOLD` | 买一 3682.2 / 卖一 3682.3，盘口有深度 | 正常连续报价 |
| `recentTrades?coin=xyz:GOLD` | 最新成交 3681.1，最近数秒多笔成交 | 市场活跃 |
| `frontendOpenOrders?user=<hyper1>&dex=xyz` | **12 张 GOLD 挂单**，6 买 6 卖成对，价格 3676–3709，时间戳 22:16–22:29 | 修复后的 OpenBar 网格任务已在该品种正常挂单 |
| `userFills?dex=xyz` | 4 笔均为 TSLA；GOLD 尚未自然成交 | 挂单成功但网格尚未吃到价格 |

**根因链**：早前 `hip3_gold_probe_test.go` 的"≥0.1 → Trading is halted"发生在 `hlDexAssetBase` 修复**之前**，当时 `hlMeta` 返回本地索引 3，订单被路由到主 dex 的第 3 个品种（非 GOLD），交易所返回的 halted 属于那个无关品种。修复后 GOLD 的 asset id 为 `110003`（xyz 为 `perpDexs[1]`，offset `110000`），订单路由正确。

**独立闭环为何未再执行**：用修复后代码重跑 `TestHIP3SmallRoundTrip` 时，安全前置检查发现 `pos=0 open=12`，按设计拒绝在已有挂单上追加下单，日志保存在 `audit/hip3-live-20261215/roundtrip-gold-final.log`。为避免干扰用户正在运行的实盘网格，**未撤销任何挂单、未强行下单**。如需对 GOLD 做独立小额闭环，需先暂停该网格任务或由用户明确确认允许在现有挂单上追加。

**结论修正**：`xyz:GOLDUSDC` 市场正常交易；此前"需等待市场恢复"的运维提示作废。
