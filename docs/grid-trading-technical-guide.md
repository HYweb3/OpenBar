# 震荡网格（Grid Trader）技术文档与运行逻辑审计

- 适用版本：`0.18.44`（分支 `codex/local-full-app`）
- 核心源码：`work/grid.go`（配置/纯逻辑）、`work/grid_runtime.go`（运行时状态机）、`work/grid_view.go`（界面）、`work/grid_test.go`（回归测试）
- 依赖共享链路：`work/strategy_live.go`（自动交易账户/下单）、`work/real_trading.go`（真实下单串行化）、`work/strategy_runs.go`（订单审计历史）、`work/strategy_journal.go`（归档）
- 本文覆盖：数据结构、状态机、下单与成交核实、审计记录、风险管理、已知边界、运行流程图。

> 结论先行：本轮完整审计了识别→挂单→成交→补单→突破→记录→归档全链路，修复了 5 个问题（详见「审计发现与修复」），并补齐回归测试。全部离线测试与静态检查通过。**尚未在真实交易所逐笔验收**；实盘前请按「上线前检查清单」执行。

---

## 1. 功能概述

震荡网格在自动识别（或手动指定）的横盘区间内，于中线上下按固定间距挂出限价买单与卖单。每档成交后在反方向挂一张 reduce-only 补单，锁定价差循环获利；价格突破区间上沿+一格或下沿−一格时，撤销全部挂单并停止，可选按净持仓反向市价对冲。

- 仅支持**永续合约**账户（`gridIdentity` 校验 `Market == Perpetual`）。
- 账户凭据不落盘，`gridSettings` 只保存 `AccountID`，启动时解析为冻结的 `trading.Config`。
- 所有写操作（挂单/撤单/对冲）复用自动交易的同一串行写槽（`submitRealAction` + `a.realTrade` 的 `Writing` 标志），同一时刻最多一笔网格订单在途。

---

## 2. 核心数据结构

### 2.1 `gridSettings`（持久化配置）
| 字段 | 含义 |
|---|---|
| `Symbol` / `Interval` | 图表品种与 K 线周期；自动模式用其私有行情源识别区间 |
| `AccountID` | 保存的 API 配置 ID；启动时冻结为 `realIdentity` |
| `RangeMode` | `auto` 自动识别 / `manual` 手动上下沿 |
| `Lookback` / `WidthPct` | 自动识别的回看根数与区间宽度上限（%）；`(high-low)/mid > WidthPct` 判为趋势，不成区间 |
| `ManualLow` / `ManualHigh` | 手动区间 |
| `Step` / `StepPct` | 档位间距：绝对值或区间中线的百分比 |
| `Levels` | 每侧档数 |
| `SizeMode` / `SizePct` / `Amount` | 每档数量：按可用保证金百分比或固定数量 |
| `AutoStart` | 开启后由自动探测在震荡出现时启停网格 |
| `HedgeOnBreak` | 突破时是否按净持仓市价反向对冲 |
| `MaxOrders` | 最大同时在场挂单数，0 = `Levels*4` |
| `On` | 运行中，启动时恢复 |

### 2.2 `gridRuntime`（内存中运行状态）
- `Cfg`：冻结后的配置（运行中不随草稿漂移，`gridEdit` 会同步改写它）。
- `Identity`：冻结账户 + 原生品种符号。
- `feed` / `probe`：私有行情源（运行 K 线 / 自动探测 K 线），不依赖当前图表。
- `Orders`：`clientID -> *gridOrder`，跟踪在场挂单与待提交补单。
- `Range`：当前生效区间（`Low/High/Mid/Step/Valid/Source`）。
- `Breached` / `HedgeSide` / `BreachAt`：突破处理状态。
- `manualStop`：**手动停止抑制位**，置位后自动探测不得重启（本轮新增）。

### 2.3 `gridOrder`（单张网格订单）
- `Slot`：`b1..` 买单档、`s1..` 卖单档、`t` 补单腿、`h` 突破对冲。
- `ClientID` / `JournalSig`：稳定订单号与审计 upsert 键，跨轮询、跨重启不变。
- `PairSig` / `PairSide` / `PairPrice` / `PairAmount`：补单腿记录的入场腿信息，用于结算已实现盈亏。
- `Submitted` / `Status`：是否已写出发出；`filling` 表示正在核对交易所历史。
- `FillPrice` / `FillTime` / `HasFill`：**仅当交易所历史按 clientID 核实存在非零成交量后填充**，是区分「真实成交」与「本地提交/撤单事件」的唯一依据。

### 2.4 审计 `autoOrderLog`（`work/strategy_runs.go`）
网格用 `Key = gridJournalKey`、`Sig = JournalSig` 写入共享订单日志，**同 sig upsert 为一行**，持久化到 `trading/auto-orders.json`。这也意味着「挂单提交 / 已撤销 / 已成交 / 对冲提交 / 对冲失败」都进同一份审计历史，程序重启后保留；超过 1000 条按整日归档（`autoOrdersArchiveLimit`）。

---

## 3. 状态机与运行流程

### 3.1 主循环（每 2 秒由自动交易定时器驱动）

```
pollAutoTrade() → pollGrid()
  ├─ 未运行(!On)
  │    └─ AutoStart 且未 manualStop → gridAutoProbe() → 识别到震荡 → gridStart()
  └─ 运行中(On)
       ├─ 账户不可用/已变更      → gridStop()
       ├─ 余额未刷新            → 本轮等待
       ├─ 新收盘K线/手动区间    → 重算 Range
       ├─ 价格突破区间          → gridHandleBreakout() → 撤单 + 可选对冲 + gridStop()
       ├─ gridReconcileFills()  → 核对消失订单是否真成交 → 成交则记盈亏 + 挂补单
       └─ gridPlaceNext()       → 补一张挂单（每次轮询最多一笔写）
```

### 3.2 运行流程图（Mermaid）

```mermaid
flowchart TD
    A[每2秒 pollGrid] --> B{On?}
    B -- 否 --> C{AutoStart 且 未manualStop?}
    C -- 是 --> D[gridAutoProbe 私有行情]
    D --> E{识别到震荡区间?}
    E -- 是 --> F[gridStart 冻结配置/账户, 启动私有feed]
    E -- 否 --> Z[等待下一轮]
    C -- 否 --> Z

    B -- 是 --> G{账户有效且余额已刷新?}
    G -- 否 --> H[显示错误/等待] --> Z
    G -- 是 --> I{新K线或手动区间?}
    I -- 是 --> J[重算 Range 与 Step]
    I -- 否 --> K[沿用 Range]
    J --> L{价格突破上沿+格 或 下沿-格?}
    K --> L
    L -- 是 --> M[gridHandleBreakout: 撤全部挂单]
    M --> N{HedgeOnBreak?}
    N -- 是 --> O[按净持仓反向市价 reduce-only 对冲]
    N -- 否 --> P[gridStop 仅撤单停止]
    O --> Q[记录对冲审计(失败则 upsert 为失败)] --> P

    L -- 否 --> R[gridReconcileFills]
    R --> S{跟踪订单从在场列表消失?}
    S -- 是 --> T[查交易所历史按clientID核实]
    T -- 确认成交 --> U[回填真实数量/时间/价格, 记已成交]
    U --> V{是补单腿t?}
    V -- 是 --> W[结算配对盈亏, 结束循环]
    V -- 否 --> X[queueOpposite: 挂反向补单, 数量=入场实际量]
    T -- 撤单/查无此单 --> Y[记撤销/未补单, 不挂补单]
    S -- 否 --> AA[gridPlaceNext: 补一张挂单]
    X --> AA
    Y --> AA
    W --> AA
    AA --> Z
```

### 3.3 区间识别与档位规划
- `gridDetectRange`：取最近 `Lookback` 根已收盘 K 线的最高/最低价，宽度超 `WidthPct` 视为趋势，不成区间。
- `gridPlanPrices`：买档 = 中线 − `Step*i`，卖档 = 中线 + `Step*i`，全部落在区间内；买档按降序排列，使买1紧贴中线。
- 订单按方向+价格生成 `gridOrderKey`，改配置时据此判断哪些旧单仍属于新阶梯。

---

## 4. 下单与成交核实链路

1. **挂单**：`gridPlaceNext` 找到缺口档 → `gridDispatch` 计算数量（百分比模式按最新余额与杠杆）→ `submitRealAction(Kind:"entry", Type:"limit", KeepClientID:true)`。
2. **审计先行**：`gridDispatch` 先 upsert「挂单已提交」审计行，再异步下单；下单失败经 `AutoDone` 把同一行改为失败原因。
3. **成交核实**：`gridReconcileFills` 发现跟踪订单从在场列表消失后，**不直接判成交**，而是 `client.Orders(ctx, symbol, true)` 查交易所历史：
   - 按 `clientID` 找到且有非零 `Filled` → 真实成交，回填 `FillPrice/FillTime/Amount`，挂补单；
   - 查无此单或状态非成交 → 记撤销/未补单，绝不挂补单（防外部撤单造成幽灵持仓）。
   - 新下单有 `gridFillGrace` 宽限期，避免刚发出就被误判成交。
4. **补单**：`gridQueueOpposite` 生成 `t` 腿，`ReduceOnly=true`，`Pair*` 字段记录入场腿；**数量沿用入场腿实际成交量**（本轮修复），避免余额/杠杆变化导致开平不匹配。
5. **盈亏**：补单成交时按 `autoOrderPnL(入场价, 平仓价, 数量, 方向)` 估算并扣预估手续费（`autoTradeFeeRate`），写入审计行；界面明确标注为估算值，以交易所成交为准。

---

## 5. 审计记录与查看

- 成交明细（运行状态子标签页）：只列 `gridExchangeConfirmed` 为真的行（交易所历史确认的非零成交），显示完整本地时间、档位（**`t` 显示为中文"补单"**，`h` 显示"突破对冲"）、方向、成交价、数量、估算盈亏与累计。标题显示总笔数，**列出全部记录**（本轮放开原先仅最近 8 条的限制）。
- 挂单情况：显示每档价格/数量/状态；余额只显示 USDT 及非零资产；持仓与成交明细均以对齐表格展示。
- 自动交易记录标签页：`策略自动交易订单记录（含震荡网格）`，含挂单/撤单/成交/对冲全事件，按时间倒序，重启保留，超 1000 条整日归档，支持 CSV 导出与历史存档切换。

### 用户常见问题解答
- **档位显示 `t` 是什么？** 历史上是补单腿（take-profit 对侧平仓单）的内部槽位名。现已显示为「补单」，含义不变：开仓成交后用于锁定价差的反向 reduce-only 单。
- **历史记录没显示全？** 原先成交明细只显示最近 8 条；现已全部列出并在标题标注笔数。
- **改区间后会自动重新挂单吗？** 会。`gridEdit` → `gridApplyRunningSettings` 撤销不属于新阶梯的旧单、状态置「设置已更新，正在重新规划挂单」，下一轮 `pollGrid` 的 `gridPlaceNext` 按新区间补挂。补单腿在区间内会被保留以免打断循环。
- **挂单/成交自动记入历史吗？** 会。所有事件经 `gridJournalOrder` upsert 进 `auto-orders.json`，重启保留，超额归档。成交明细只筛确认成交，提交/撤单事件在「自动交易记录」里可见。

---

## 6. 审计发现与修复（本轮）

| # | 环节 | 问题 | 风险 | 修复 |
|---|---|---|---|---|
| 1 | 成交明细 | `t` 等内部槽位名直接显示，且盈亏列数量为 0 | 可读性差；误解为成交数量为零 | 显示时映射「补单/突破对冲/买N/卖N」；确认成交时用交易所 `Filled` 回填数量 |
| 2 | 成交明细 | 硬编码只显示最近 8 条 | 历史看不全，无法核对累计 | 列出全部并标题标注笔数；持仓也放开 8 条限制 |
| 3 | 启停 | 手动「停止挂单」后 `AutoStart` 仍开时，自动探测会立即重启 | **真钱风险**：用户已停手，系统背着他重新挂单 | 新增 `manualStop` 抑制位，仅显式 `gridStart` 解除；UI 停止按钮改用 `gridManualStop` |
| 4 | 补单 | 补单腿数量按当前余额重算，未沿用入场实际成交量 | **真钱风险**：余额/杠杆变化后开平不匹配，残留敞口 | `gridDispatch` 对 `ReduceOnly && PairAmount>0` 直接用 `PairAmount` |
| 5 | 对冲 | 突破对冲提交失败无回调，网格已停但审计仍显示「已提交」 | **真钱风险**：净敞口裸露且不可见 | 先记提交、再异步提交；`AutoDone` 失败时 upsert 同 sig 为失败原因并写 `Error` |

新增回归测试：`TestGridSlotLabelHumanReadable`、`TestGridDetailShowsAllFillsWithReadableSlot`、`TestGridFillBackfillsExchangeQuantity`、`TestGridManualStopSuppressesAutoProbe`、`TestGridOppositeLegReusesEntryQuantity`、`TestGridBreakoutHedgeFailureIsJournaled`、`TestGridRangeChangeReplacesLadderAndJournals`。全量 `go test ./...` 与 `go vet ./...` 通过。

---

## 7. 风险管理

### 7.1 已内建的保护
- **写串行化**：挂单/撤单/对冲共用 `Writing` 写槽，避免并发错单。
- **账户冻结与变更检测**：启动时冻结账户配置；运行中账户键/凭据变化立即停止（`autoAccountStillValid`）。
- **成交核实**：消失订单必须经交易所历史确认才补单，杜绝外部撤单造成幽灵仓位。
- **手动停止优先**（本轮）：显式停止后自动探测不得重启。
- **对冲失败可见**（本轮）：失败写入审计与错误状态。
- **区间有效性**：趋势行情不成区间时不挂单；突破立即撤单停止。
- **审计持久化**：所有事件落盘并超额归档，可追溯、可导出。

### 7.2 操作层面的风险控制建议
1. **先用小资金/固定数量试运行**：`SizeMode=fixed`、`Amount` 设为交易所最小可用量，观察完整开平循环与突破处理后再调大或切百分比。
2. **百分比模式注意杠杆**：数量 = 可用保证金 × 百分比 × 杠杆 ÷ 价格；杠杆由账户快照推断，未知时按 1× 保守估算。切换杠杆后应重设区间并观察首笔补单量。
3. **务必理解突破行为**：未勾选对冲时突破只撤单停止，已有净持仓会保留；勾选对冲才按市价锁定净敞口（会产生一次市价滑点）。
4. **确认自动探测语义**：`AutoStart` 开启且未手动停止时，突破停止后若行情再次进入震荡会自动重新挂单；需要长期停机请用「停止挂单」（现在会真正抑制自动重启）。
5. **定期检查审计**：尤其关注「已撤销」「交易所无此订单」「对冲失败」状态，及时核对交易所实际持仓。
6. **区间参数**：`WidthPct` 过大可能在趋势初期挂单，`Lookback` 过短易受噪声影响；建议以能容纳 3–5 个档位间距的区间为宜，避免档位被 `gridPlanPrices` 边界过滤掉。

### 7.3 已知边界（非本轮缺陷，使用时留意）
- **对冲单不在成交明细里**：对冲是市价 reduce-only 单，`Slot=h` 不进入常规成交核实的补单循环；其提交/失败在审计记录中体现，实际成交价以交易所为准。
- **补单盈亏为估算**：按成交价与预估双边手续费计算，未计滑点、资金费率与交易所实际费率档位。
- **历史核实依赖交易所历史深度**：若订单在极久之后才被核对且已超出交易所历史返回窗口，可能被判为「查无此单」而不补单（保守行为，不会误开仓）。
- **`manualStop` 为进程内状态**：重启程序后该抑制位不持久；若 `AutoStart` 仍开且识别到震荡，会在重启后重新挂单。需长期停机请同时关闭 `AutoStart`。
- **自动探测只在 `AutoStart` 开时运行**，且要求真实交易开关打开、账户有效。

---

## 8. 上线前检查清单（真钱）
- [ ] 使用专用 API Key，权限仅交易，禁止提币；IP 白名单按交易所支持情况配置。
- [ ] 确认账户为永续合约、`AccountID` 指向正确账户；核对 `Symbol` 映射到交易所原生品种。
- [ ] 首轮用固定数量与最小可用量，验证挂单→成交→补单→盈亏全链路。
- [ ] 明确 `HedgeOnBreak` 选择，理解突破后的持仓归属。
- [ ] 手动停止一次，确认网格不再被自动探测重启（本轮修复点）。
- [ ] 抽查审计记录与交易所订单一致，确认成交数量非零、时间完整。
- [ ] 运行全量测试与静态检查后再构建安装。

---

## 9. 维护提示
- 修改档位/数量逻辑时，同步更新 `grid.go`（纯函数）、`grid_runtime.go`（状态机）与 `grid_test.go`（含 `TestGridPlanPricesAroundMid`、`TestGridOppositeLegReusesEntryQuantity`）。
- 修改界面标签时，`gridSlotLabel` 是档位可读化的唯一入口；新增 `lang.F("买%d")` 等带占位符的完整键必须入 `work/lang/en.go` 字典，否则英文翻译测试失败。
- 任何新增的运行态字段若要驱动界面刷新，需加入 `gridDiagramStateKey` 或 `gridAccountViewKey`。
- 审计行的字段（`autoOrderLog`）变动需保证 JSON 兼容旧记录（新字段用 `omitempty`），否则历史文件读取会失败并暂停开仓。
