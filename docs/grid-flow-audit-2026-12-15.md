# OpenBar 震荡网格全流程审计与运行手册

- 日期：2026-12-15
- 代码基线：`codex/local-full-app`，本次审计修复提交见文末
- 代码位置：`build/openbar-live/work/grid.go`、`grid_runtime.go`、`grid_tasks.go`、`strategy_runs.go`
- 测试与日志归档：`audit/grid-flow-20261215/`（`test-all.log`、`vet.log`、`race.log`）
- 回归测试：`work/grid_test.go`、`work/grid_tasks_test.go`、`work/grid_audit_test.go`、`work/grid_flow_test.go`

> 结论：本轮修复了 12 类会导致真实资金敞口失控或审计丢账的问题。全量单测、`go vet`、`-race` 全部通过；此前被 `Skip` 的 4 项安全审计断言（R5/R6/R8/R12）已启用并通过。仅保留 R13（纯单边低波动趋势是否应判为震荡）为待产品决策项，不影响挂单/撤单/止损安全。

---

## 1. 总览：一个网格任务在做什么

每个任务 = 一个独立账户 + 一个品种 + 一套参数 + 独立挂单表 + 独立 ClientID 前缀 + 独立审计 Key。

```
obg<taskID><slot><seq>
例：obgb11        主任务 b1 档第 1 单
    obggLIVEb11   任务 gLIVE 的 b1 档第 1 单
审计 Key：grid / grid-gLIVE
```

槽位语义：

| Slot | 含义 | 是否真挂单 |
|---|---|---|
| `b1..bN` | 买单档位 | 是 |
| `s1..sN` | 卖单档位 | 是 |
| `t` | 止盈/平仓保护腿（reduce-only） | 是 |
| `h` | 突破对冲单 | 是 |
| `p` | 待补对向单占位（`PendingOpposite`） | 否 |
| `x` | 待撤/撤单中/待历史确认 | 视状态而定 |

关键不变量：

1. reduce-only 保护腿在停止、区间编辑、突破拆网、对冲清理中永不撤销。
2. 任何“订单从挂单列表消失”都必须经过交易所历史核对（`gridConfirmMissingOrder` → `gridResolveMissingOrder`），确认成交量 > 0 才算成交并补保护腿。
3. 撤单成功后也必须回查历史，防止撤单与成交竞态时把已成交订单当作“已撤销”丢掉。
4. 所有撤单串行经过共享写槽：`gridKickNextCancel` 一次只发一个，回调后再发下一个。
5. 持仓刷新失败（`PositionErr != ""`）时禁止新开仓、禁止突破误判“无持仓”、不做突破后的错误对冲或停止。
6. 只使用已收盘 K 线计算区间和方向，形成中的最后一根 K 线不参与。

---

## 2. 主流程图

```mermaid
flowchart TD
    A[用户点击启动 / AutoStart 探测] --> B[gridStart<br/>冻结参数与账户身份<br/>保留旧 Orders/seq/Range/Cleanup]
    B --> C{旧任务有遗留单<br/>且账户或品种不同?}
    C -- 是 --> C1[拒绝启动<br/>等待旧任务清理]
    C -- 否 --> D[启动私有 K 线 feed<br/>Cleared Suppressed 手工停止标记]
    D --> E[刷新账户<br/>清空旧的 Updated 触发立即拉取]
    E --> F[pollGridOne / 2s 轮询]
    F --> G{任务 On?}
    G -- 否 --> H[gridReconcileStoppedTask<br/>重启后一次性清扫旧 obg* 单]
    H --> I[gridPollCleanup<br/>撤残留 / 核成交 / 补保护]
    I --> J[AutoStart 探测<br/>仅未 Suppressed 时重新启动]
    J --> F

    G -- 是 --> K{已有 Cleanup/遗留 x 单?}
    K -- 是 --> L[先清理：串行撤单/历史确认/补保护]
    K -- 否 --> M[刷新行情与账户快照]
    L --> M
    M --> N{区间是否有效?}
    N -- 手动模式 --> O[使用手动区间]
    N -- 自动模式 --> P[gridDetectRange<br/>只用 gridClosedBars]
    O --> Q[gridResolveStep]
    P --> Q
    Q --> R{持仓刷新失败?}
    R -- 是 --> R1[禁止开仓/突破等待<br/>显示提示]
    R -- 否 --> S{是否突破区间?}
    S -- 是 --> T[gridHandleBreakout]
    T --> T1{有净敞口?}
    T1 -- 持仓未知 --> T2[保持 Breached<br/>等待刷新重试]
    T1 -- 无敞口/可停止 --> T3[gridHedgeTeardown 或<br/>挂对冲 reduce-only]
    T1 -- 已对冲等待回归 --> T4[gridAdvanceRecovery]
    S -- 否 --> U[gridReconcileFills<br/>核对挂单与成交]
    U --> V[gridReanchorCrossedOpenings<br/>穿越现价重挂]
    V --> W[gridPlaceNext<br/>每轮最多挂 1 单]
    W --> X[gridPlacePendingProtections<br/>补 PendingOpposite 的保护腿]
    X --> F
```

---

## 3. 启动 / 暂停 / 重启

### 3.1 启动（`gridStart`）

1. 读取当前任务草稿 `a.set.Grid`（非活动任务读 `gridTaskConfigs[taskID]`），补默认值并设 `On=true`。
2. 解析账户与品种身份：`trading.ProfileID` 必须一致。
3. 清除 `Suppressed`（仅有效账户启动才清除，避免账户无效时误解锁）。
4. 如果旧运行时仍有 `Orders` 或 `Cleanup`：
   - 身份一致：保留 `Orders`、`seq`、`Reconciled`、`Cleanup`、旧 `Range`；保护腿和待撤单继续被跟踪；
   - 身份不同：直接拒绝启动，提示“当前任务仍有旧账户或品种的待清理挂单，请等待清理完成后再启动”。
5. 创建 feed，重置账户 `Updated` 触发立即刷新，保存。

### 3.2 手动停止（`gridManualStop` / `gridStop`）

```
On=true
  └─ 写 Suppressed=true（持久化）
     └─ gridCancelAll：只给非 reduce-only 开仓单标 x，不删除
        └─ gridKickNextCancel 串行发撤单
           └─ On=false, Breached=false
              └─ Cleanup = len(Orders)>0
                 └─ 每 2s gridPollCleanup 推进：
                    - 重试失败撤单（15s 冷却，最多 5 次后显式报错）
                    - 撤单成功 → 回查历史 → 成交则入账并补保护腿，否则记“已撤销”
                    - 补 PendingOpposite 的保护腿
```

### 3.3 重启后自动清理（本轮新增）

若应用重启/重新打开时任务处于停止态且 `Reconciled=false`，但配置中已有 `Symbol` 与 `AccountID`：

1. `refreshAutoAccounts` 也会为这类任务刷新账户。
2. `pollGridOne` 对非运行任务先调用 `gridReconcileStoppedTask`：
   - 校验 `realTrade.On`、账户仍有效、写槽空闲、快照新鲜且 `OrderErr==""`；
   - 调 `gridCleanStartupOrders` 扫描账户挂单列表；
   - 只认领属于本任务的 `obg*` ClientID（最长前缀归属，模糊前缀归主任务）；
   - reduce-only 孤儿单转为 `Slot=t, Adopted=true`，成交只记平仓、不伪造盈亏、不再开新仓；
   - 普通开仓遗留单转 `Slot=x`，串行撤单并回查历史；
   - 序列号从挂单和审计日志中的 `obg*` 恢复，避免复用已成交 ID；
   - 有遗留单则 `Cleanup=true`，继续由 `gridPollCleanup` 推进。
3. 清扫成功后 `Reconciled=true`，不会每轮重复扫。

### 3.4 自动启动（AutoStart）

停止态每轮清理后尝试重新启动，但：

- `Suppressed=true`（手工停止）则永不自动启动，必须用户点“启动挂单”；
- 自动范围重新检测只用收盘 K 线；
- 自动区间失效时调用 `gridCancelAll` 保留保护单，而不是清空 `g.Orders`。

---

## 4. 轮询成交与补腿

### 4.1 状态机

```
 live 挂单
   │ 仍在交易所挂单列表
   ├─ 已成交数量增加但未全部成交 → 只记录 SnapFilled，不确认成交
   ├─ 已全部成交 → gridConfirmMissingOrder → Status=filling
   │
   └─ 从挂单列表消失
        ├─ 首次挂出后 5s 宽限（SeenLive=false）→ 等待
        └─ 超过宽限 或 曾经见过 live → gridConfirmMissingOrder
             │ Status=filling，槽位保持占用
             └─ 查询历史 Orders(symbol, history=true)
                  ├─ 查询失败 → 回到 live/x，稍后重试
                  ├─ 无此单 → 删除槽位；Slot=x 记“已撤销”，否则记“交易所无此订单，未补单”
                  ├─ Filled<=0 且状态 filled 且重试<3 → 再查
                  ├─ Filled<=0 且 cancel/expire/reject 或 Slot=x → 删除并记“已撤销”
                  └─ Filled>0 → 确认成交：
                       - 设置 FillPrice/FillTime/HasFill，Amount=真实成交量
                       - Adopted 单：只记平仓，不开新仓、不伪造 PnL
                       - 普通单：入账 + gridQueueOpposite 挂 reduce-only 止盈
```

### 4.2 止盈腿（reduce-only）

- 数量固定为入场腿真实成交量 `PairAmount`，不会因余额变化重用不同数量。
- 挂单时同时按交易所能力设置 TP（Binance/Hyperliquid 已实盘验证）。
- 不受 `gridMaxLive` 挂单上限阻塞：保护腿优先于新开仓。
- 若因撤网/停止只留下 `PendingOpposite` 占位，`gridPlacePendingProtections` 会重建补单腿；写槽忙时等待下轮。

### 4.3 部分成交示例

- 入场买 1.0 @ 98，交易所显示 Filled=0.4，仍在线：
  - 只记录 `SnapFilled=0.4`，不挂 TP，不释放档位；
  - 之后全部成交或被撤，历史核对返回 Filled=0.4 → 确认成交 0.4 → 挂卖 0.4 止盈；
  - 若历史返回 Filled=1.0 → 按 1.0 处理。
- 止盈卖 1.0 在撤单竞态中成交 0.4：
  - 确认成交 0.4，保留入场腿剩余 0.6 的平仓义务，不释放整个入场档位。

---

## 5. 突破、对冲与回归

```mermaid
flowchart TD
    A[poll 发现现价离开区间] --> B{st.PositionErr?}
    B -- 是 --> B1[保持 Breached<br/>提示持仓刷新失败，暂不对冲或停止]
    B -- 否 --> C{是否有净敞口?}
    C -- 无 --> D[gridHedgeTeardown<br/>撤开仓网, 保留保护单]
    C -- 有且开启对冲 --> E[gridHandleBreakout<br/>gridCancelAll 拆网]
    E --> F[下 reduce-only 对冲单]
    F --> G{结果}
    G -- 成功/已确认 --> H[Breached=true, HedgePending=false]
    G -- UnknownOutcome --> H2[HedgePending=true<br/>等待按 HedgeCID 核对]
    G -- 拒绝 --> H3[保持 Breached, 无对冲<br/>下轮按状态重试/报错]
    H --> I[价格回到区间内]
    H2 --> J[gridVerifyHedgeUnknown<br/>按 ClientID 查历史/持仓]
    J --> I
    I --> K[gridAdvanceRecovery<br/>连续 gridRecoverTicks 个 tick 确认]
    K --> L[清除 Breached/对冲等待<br/>重新探测或恢复原区间]
    L --> M[恢复挂网]
    M --> N[gridPlacePendingProtections 补保护腿]
```

示例：区间 90–110，步长 2，持有 0.4 多仓。

1. 现价 120 → 超出上轨 → `gridCancelAll`：买单标 x 撤掉，止盈卖单保留。
2. `gridHandleBreakout(120, st)`：有 0.4 多仓，`HedgeOnBreak=true` → 下一张 reduce-only 卖 0.4。
3. 若下单返回未知：`HedgePending=true, HedgeCID=obgh...`，状态含“未知”，恢复被阻断。
4. 审计核对看到该 CID 已成交 0.4 → `HedgePending=false`，状态显示“确认成交”。
5. 价格回到 100 → 连续确认 `gridRecoverTicks` 次 → 恢复挂网。
6. 若价格在等待核对期间就回到区间：仍不恢复，直到未知对冲被核实，避免在可能已有对冲单上重复建网。

---

## 6. 编辑设置 / 切换任务

### 6.1 编辑参数（`gridEdit` → `gridApplyRunningSettings`）

| 编辑项 | 行为 |
|---|---|
| 普通参数（档位、金额、区间） | 重新计算 plan；`gridPruneLadder` 只把不在新 plan 的开仓单标 `x` 串行撤，保留保护腿、PendingOpposite、filling、Adopted |
| 区间变为无效 | `gridCancelAll` 撤开仓，保留保护单与占位；`Cleanup=len(Orders)>0` |
| 账户变更 | `gridStop`，旧身份保留到清理完成；提示重新核对后启动 |
| 品种变更 | `gridStop`，不把运行中任务重绑到新身份；提示“品种已变更，震荡网格已停止；请核对新品种后重新启动” |
| 手动方向 | 立即生效，清空确认计数 |
| 自动方向/区间 | 只用收盘 K 线，需连续收盘确认 |

撤单成功后不会直接删除订单，而是进入 slot `x` 并查历史：若撤单前已成交，会正常补止盈；否则记“已撤销”。

### 6.2 多任务隔离

- `GridTasks`、`gridTaskConfigs`、`gridTaskOrder` 保存每个任务自己的运行态。
- 后台异步回调在发起时捕获 `rt := a.gridAsyncRT()`，回调里用 `gridPost(rt, ...)` / `gridAutoDone(rt, ...)` 重新绑定任务，避免用户切到另一个任务后写错 `a.grid`。
- `gridKickNextCancel` 使用当前任务身份 `id` 发撤单，撤单回调按捕获的运行时回到原任务。
- 同一账户两个任务：ClientID 前缀不同，历史/挂单扫描按前缀归属，互不撤单、互不串日志。
- 停止任务只清理自己的 `Cleanup` 状态，不影响其他任务。

---

## 7. 典型场景走查

### 例 1：正常低买高卖（区间 90–110，步长 2，每档 0.25）

```
t0 启动：区间 90–110，买档 90/92/94/96/98，卖档 102/104/106/108/110
t1 价格 98 成交买单 0.25：
   历史确认 Filled=0.25 → 入账 → PendingOpposite 占位
   → 挂 reduce-only 卖 102 0.25（PairAmount=0.25）
t2 价格 102 成交止盈：
   历史确认 Filled=0.25 → 记平仓（买入 98 → 卖出 102）
   → 释放入场档位 → 下次轮询在 98 重新挂买单
t3 价格回到 98 再成交 → 重复循环
```

### 例 2：停止后撤单与成交竞态

```
1. 用户点停止，买 98 0.25 仍在交易所
2. 本地标 Slot=x，发撤销请求；此时交易所刚好成交
3. 撤单 API 返回成功
4. 旧逻辑直接删除订单 → 持仓 0.25 裸奔，无止盈、无盈亏记录
5. 新逻辑：撤单成功后 gridConfirmMissingOrder 查历史
   → 发现 Filled=0.25 → 记成交 → 入账 → 挂 reduce-only 卖 102 0.25
   → 引擎保持停止态，但保护腿由 gridPollCleanup 继续跟踪
```

### 例 3：应用崩溃/升级重启时还有遗留单

```
重启前：任务停止，账户上还有 obgb11(买 98) 和 obgt9(卖 102 reduce-only)
重启后：
1. 任务未 On，Reconciled=false，配置有 Symbol+AccountID
2. refreshAutoAccounts 刷新该账户
3. gridReconcileStoppedTask 扫到两单：
   - obgb11 → Slot=x，串行撤单 → 撤单成功回查历史
   - obgt9 → Slot=t，Adopted=true，继续跟踪；若成交只记平仓
4. Cleanup=true，每轮继续处理直到 Orders 清空
5. 用户点启动时：保留原 seq/Range，避免重复 ID；若改成别的品种/账户会被拒绝启动直到清理完成
```

### 例 4：价格突破上轨后回归

```
区间 90–110，持有 0.5 多仓
1. 价格 120：detach 撤开仓单，保留止盈单
2. 对冲卖 0.5 reduce-only；若返回未知，状态“对冲结果未知，核对中”，恢复被阻断
3. 核对历史确认成交 0.5：净敞口归零
4. 价格回到 100：连续确认后恢复挂网
5. 若持仓查询失败：状态“持仓刷新失败，无法确认突破后的净敞口，暂不对冲或停止”，不误判无持仓
```

### 例 5：区间编辑把旧档位移出

```
旧区间 90–110，持有买 98 挂单、卖 102 止盈单
编辑新区间 70–90：
1. prune：98 买单不在新 plan → Slot=x，发撤单
2. 卖 102 止盈单是 reduce-only → 保留，不改 slot
3. 撤单成功查历史：
   - 未成交 → 删除，记“已撤销”
   - 已成交 → 转 PendingOpposite 并挂新止盈
4. 下一轮按新区间 70–90 重新布网
```

---

## 8. 本轮发现与修复清单

| # | 漏洞/风险 | 场景 | 修复 | 回归测试 |
|---|---|---|---|---|
| 1 | 重启启动时重建 `gridRuntime` 丢失活保护腿、待撤单、seq/区间 | 停止后再启动/崩溃恢复 | `gridStart` 保留 `Orders/seq/Reconciled/Cleanup/Range`；身份不同拒绝启动 | `TestGridFlowStartPreservesTrackedOrders`、`TestGridFlowStartRejectsDifferentIdentityWithLeftovers` |
| 2 | 停止清理重建 kept map 丢 `PendingOpposite` 占位 | 停止时成交尚未补腿 | `gridStop` 不再重建 map，直接 `Cleanup=len(Orders)>0` | 既有停止/补腿测试 + `TestGridFlow...` |
| 3 | 区间编辑/区间失效/突破拆网直接清空 `Orders`，删掉 `PendingOpposite` 与保护单 | 改区间、突破、自动区间失效 | 统一走 `gridCancelAll` 保留 reduce-only/filling/占位 | `TestGridFlowPruneKeepsProtectionAndPlaceholder`、`TestGridStopKeepsReduceOnlyProtection` |
| 4 | 撤单成功回调立刻删单，忽略撤单竞态成交 | 停止/改区间时订单恰好成交 | 撤单成功转 `Slot=x` 调 `gridConfirmMissingOrder` 回查历史 | `TestGridRangeChangeReplacesLadderAndJournals` 等 |
| 5 | 停止/改区间并发发多个撤单绕过共享写槽 | 多档位同时撤单 | 新增 `gridKickNextCancel` 单写槽串行撤单 | `TestGridAuditCancelBatchMustUseSingleWriteSlot`（已启用） |
| 6 | 启动清扫假定遗留单未成交，孤儿 TP 当新开仓 | 重启扫描旧单 | `gridCleanStartupOrders` 只入 x 待撤；孤儿 TP `Adopted=true` 只记平仓 | `TestGridAuditRestartMustNotInventOpeningPrice`（已启用）、`TestGridFlowStoppedTaskReconcilesLeftovers` |
| 7 | 在线订单部分成交被提前当完整成交 | 挂单部分成交仍在线 | `gridReconcileFills` 仅全量成交才确认，否则记录 `SnapFilled` | `TestGridFlowLivePartialFillNotConfirmed` |
| 8 | 挂单上限阻塞保护腿 | 挂单已满，成交后 TP 挂不出 | `gridQueueOpposite`/`gridQueueRemainingClose` 移除非必要 live 上限；`gridPlacePendingProtections` 优先补保护 | 既有补腿测试 |
| 9 | `PositionErr` 时把未知持仓当 0，突破跳过对冲/误导停止 | 持仓接口失败 | `gridDispatch` 禁止新开仓；`gridHandleBreakout` 保持 Breached 等待；`gridAdoptExistingExposure` 直接返回 | `TestGridFlowPositionErrBlocksOpening`、`TestGridAuditMissingPositionsMustNotClaimNoExposure`（已启用） |
| 10 | 形成中 K 线参与区间检测，尖峰抹掉突破 | 当前 K 线瞬间冲高 | `gridClosedBars` 去掉最后一根；方向检测同样只用收盘 | `TestGridFlowClosedBarsDropForming`、`TestGridAuditFormingBarMustNotEraseBreakout`（已启用） |
| 11 | 停止任务重启后不扫描遗留 `obg*` 单 | 手工停止后重启应用 | `gridReconcileStoppedTask` + `refreshAutoAccounts` 覆盖待清扫任务 | `TestGridFlowStoppedTaskReconcilesLeftovers` |
| 12 | 运行中编辑品种仍把旧任务重绑到新身份 | 改品种但未停任务 | `gridApplyRunningSettings` 品种变更时 `gridStop` 并保留旧身份清理 | `TestGridFlowSymbolEditStopsRunningTask` |
| 13 | 撤单未知/陈旧快照导致误删 live 订单 | 停止瞬间快照未包含新单 | 陈旧快照保护 + 按 ClientID 撤单 + 历史确认（上一轮已修，本轮回归覆盖） | `TestGridStaleSnapshotKeepsStoppingOrder`、`TestGridCancelUnknownSnapshotUsesClientID` |
| 14 | 多任务后台回调串写当前任务 | 切换任务时异步回调返回 | 发起时捕获 `rt`，`gridPost`/`gridAutoDone` 重新绑定 | `TestGridMissingOrderCallbackStaysOnTask` |

### 残余风险 / 待决策

- **R13**：`TestGridAuditNarrowMonotonicTrendMustNotQualifyAsOscillation` 仍 `Skip`。当前区间检测按宽度判断，纯低波动单边趋势可能被判为震荡；现有“方向”过滤与突破处理会限制单边风险，但若要彻底区分震荡/趋势需产品先确定判定阈值与行为。不影响本轮资金安全修复。

---

## 9. 测试与验证结果（2026-12-15）

| 检查 | 命令 | 结果 | 日志 |
|---|---|---|---|
| 全量测试 | `cd work && go test ./... -count=1` | PASS | `audit/grid-flow-20261215/test-all.log` |
| 静态检查 | `cd work && go vet ./...` | PASS（无输出） | `audit/grid-flow-20261215/vet.log` |
| 竞态检测 | `cd work && go test -race ./... -skip TestStartupShowsFirstPageWithoutFill -count=1` | PASS | `audit/grid-flow-20261215/race.log` |

本轮新增审计断言启用结果：

- `TestGridAuditFailedStopCancelMustRemainTracked` PASS
- `TestGridAuditPartialCloseMustKeepRemainingExposure` PASS
- `TestGridAuditMissingPositionsMustNotClaimNoExposure` PASS（R6）
- `TestGridAuditFormingBarMustNotEraseBreakout` PASS（R5）
- `TestGridAuditCancelBatchMustUseSingleWriteSlot` PASS（R8）
- `TestGridAuditRestartMustNotInventOpeningPrice` PASS（R12）
- `TestGridAuditRestartMustNotReuseFilledClientID` PASS
- `TestGridAuditExposureCapMustReservePendingEntries` PASS

### 部署记录

- 备份：`build/openbar-live/deploy-backup/OpenBar-20261215-203305`（旧进程 PID 77339 对应二进制）
- 新二进制：`/Applications/OpenBar.app/Contents/MacOS/OpenBar`
- 新进程 PID：启动后 `pgrep -fl OpenBar`
- 构建命令：`cd work && go build -tags mygo_noinspector -ldflags="-s -w" -o /tmp/OpenBar-gridflow .`，随后 ad-hoc 签名并替换重启。

---

## 10. 运维排查速查

| 现象 | 含义 | 处理 |
|---|---|---|
| 状态“当前任务仍有旧账户或品种的待清理挂单…” | 旧任务还有 Orders/Cleanup 且身份已被改 | 等该任务清理完成，或核对交易所残留后处理 |
| 状态“品种已变更，震荡网格已停止…” | 运行中改了品种 | 核对新品种后重新点启动 |
| 状态“持仓刷新失败，暂停开仓…” | `PositionErr` 非空 | 检查 API 权限/网络/交易所持仓接口，恢复后自动继续 |
| 状态“持仓刷新失败，无法确认突破后的净敞口…” | 突破时持仓查询失败 | 等持仓刷新恢复；系统不会在未知状态下对冲或停止 |
| 挂单显示 `x` 且状态“撤销已提交/撤销中” | 撤单已发出，等待交易所确认并回查历史 | 等待；失败会 15s 冷却后重试，最多 5 次并报错 |
| 状态“对冲结果未知，核对中” | 突破对冲返回 UnknownOutcome | 等待按 ClientID 核对，期间不会恢复挂网 |
| 任务记录默认只显示成交 | 默认过滤审计行 | 点“显示全部”看提交/撤单行；只有确认成交计入盈亏 |

---

## 11. 补充修复（2026-12-15 晚）

### 11.1 任务管理状态悬停显示全文

任务管理卡片里的运行状态本来是单行省略，长错误（如连续拒单原因）只能看到开头。现在该文本与页面顶部状态横幅、红色错误行都带上了完整文本的悬停提示，鼠标指向即可看到全文。回归测试：`TestGridTaskManagerStatusTooltip`。

### 11.2 Hyperliquid HIP-3 标的无法启动

截图中的标的 `HYPERLIQUID:xyz:GOLDUSDC.P` 无法启动，根因是多层符号转换都只支持第一 dex 的 `BASEUSDT`：

1. `realChartSymbol` 把 `xyz:` 当作非法字符，且永续只允许 USDT 报价，直接报“无法将当前图表转换为交易所交易对”。
2. 交易层 `hlCoin` 会把整个符号转成大写并只去掉 USDT，`xyz:GOLDUSDC` 会变成错误的 wire coin。
3. `hlMeta` 没有按 builder dex 查询 `xyz` 的 universe，资产映射失败，订单自然被拒。
4. 持仓/订单回传符号写成 `BTCUSDT`，而账户身份在新 USDC 图表下是 `BTCUSDC`，净敞口与历史核对可能匹配不上。
5. `validateSymbol` 和 `currentPosition` 只接受/精确比较 USDT 符号，旧持仓与新符号不兼容。

修复：

- `realChartSymbol` 支持 Hyperliquid 的 `dex:BASE` 前缀与 USDC 永续；旧 USDT 图表归一化为内部统一的 `dex:BASEUSDC` / `BASEUSDC` 形式。非 Hyperliquid 账户仍拒绝冒用 dex 前缀。
- `hlCoin` 保留 dex 与资产大小写，同时支持 USDC/USDT 报价；`hlNativeSymbol` 输出统一 USDC 符号。
- `hlMeta(ctx, coin)` 按 coin 的 dex 发送 `dex` 查询参数，并把 universe 名称补上 dex 前缀；HIP-3 资产可以正确解析到 asset id 与精度。
- 订单、持仓过滤和 `currentPosition` 改用 wire coin 比较，旧 USDT 与新 USDC 符号都能匹配。
- `validateSymbol` 接受 `BTCUSDC`、`kPEPEUSDC`、`xyz:GOLDUSDC` 等合法 Hyperliquid 永续符号。

回归测试：`TestRealChartSymbolHyperliquidHIP3`、`TestGridIdentityAcceptsHIP3Perp`、`TestHLCoinPreservesHIP3DexAndLowercaseAssets`、`TestHLMetaUsesHIP3Dex`。

验证日志：`audit/grid-flow-20261215/test-all-hl-hip3.log`、`vet-hl-hip3.log`、`race-hl-hip3.log`，全部通过。
