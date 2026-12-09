# PR #41 以来的完整改动说明

> 本文档汇总从 PR #41（策略自动交易真钱安全加固）开始至今的全部改动，供团队集中查阅。
> 基线：`upstream/main` v0.14.2（commit `b5d24ff`）。
> 整理日期：2026-12-09。

---

## 目录

1. [总览与时间线](#1-总览与时间线)
2. [PR #41：策略自动交易真钱安全加固](#2-pr-41策略自动交易真钱安全加固)
3. [PR #41 拆分出的独立主题 PR](#3-pr-41-拆分出的独立主题-pr)
4. [PR #49：完整 0.16.6 功能集集成](#4-pr-49完整-0166-功能集集成)
5. [0.16.6 功能对比与缺失修复](#5-0166-功能对比与缺失修复)
6. [P1 真钱安全问题的核实与修复](#6-p1-真钱安全问题的核实与修复)
7. [手动下单在账户切换后的回归验证](#7-手动下单在账户切换后的回归验证)
8. [P2：图表可见范围影响后台策略的修复](#8-p2图表可见范围影响后台策略的修复)
9. [版本演进与分支对照](#9-版本演进与分支对照)
10. [再次全面复审与 0.16.12 / 0.16.13](#10-再次全面复审与-01612--01613)
11. [验证结果汇总](#11-验证结果汇总)
12. [合并建议](#12-合并建议)

---

## 1. 总览与时间线

本轮工作以 PR #41 为起点，围绕「策略自动交易 + 真钱安全」持续完善，期间经历了 PR 拆分、功能对比、集成合并、P1 安全修复与回归验证几个阶段。

| 阶段 | 内容 | 对应 PR / 分支 |
| --- | --- | --- |
| ① 自动交易加固 | 多 run 独立配置、持久化、订单记录、Webhook、真钱安全 | **PR #41** `codex/multi-exchange-trading` |
| ② 主题拆分 | 规格表 / Bitget 行情 / 磁盘缓存 / Excel 导出拆为独立 PR | PR #45 / #46 / #47 / #48 |
| ③ 功能集成 | 把全部拆分 PR 合并到上游 main，解决 i18n 冲突 | **PR #49** `codex/pr-union-check` |
| ④ 版本对比 | 对比 0.16.6 与各分支，恢复缺失功能 | `codex/local-full-app` |
| ⑤ P1 安全修复 | 账户缓存隔离 + 开仓上限不阻断平仓 | PR #49 + `codex/local-full-app` |
| ⑥ 回归验证 | 手动下单在账户切换后仍正常 | PR #49 + `codex/local-full-app` |
| ⑦ P2 可见范围修复 | 后台 run 跨标签查找绑定图表、多图表按指标 ID 精确定位 | PR #49 + `codex/local-full-app` |

累计代码量（相对上游 v0.14.2）：约 **8,000+ 行新增、1,200 行删除、75 个文件**，详见各阶段说明。

---

## 2. PR #41：策略自动交易真钱安全加固

**PR**：https://github.com/margbug01/OpenBar/pull/41
**分支**：`codex/multi-exchange-trading`（head `bdeadb138d62c190d37264aee0a0a7a562b996f7`）
**提交**（相对 v0.14.2）：

- `0ea46d7` feat(strategy): harden multi-run auto trading with per-run config
- `b7de326` docs: note the split scope in the changelog
- `bdeadb1` docs: remove leftover conflict marker from changelog

**改动规模**：16 个文件，+4,153 / -189 行。

### 2.1 真钱安全加固（核心）

- **重启不自动复武装**：`autoRunState` 移除 `On` 字段，落盘只保存静态绑定；程序重启、打开真实交易工具栏都不会恢复下单，用户必须逐条手动点击「启动」。
- **每 run 冻结独立配置**：启动时通过 `snapshotAutoRunCfg()` 冻结下单数量、止损止盈、是否允许做空、下单上限和账户。此后修改设置弹窗或切换工具栏默认账户都不会重定向正在运行的实例；账户凭据变更会使该 run 失效。
- **同一品种只允许一个 run**：避免两个策略共享同一持仓、一方平仓把另一方仓位一起平掉。
- **失败订单不计数、不记为成功**：只有交易所受理的订单才写入成功订单日志并计入 `Orders`；被拒绝的订单记录失败状态，不会伪装成成功单。

### 2.2 功能完善

- **多 run 管理**：主策略 + 附加策略可独立启停，各自维护状态、持仓与市场。
- **订单记录表格**：时间、标的、方向、价格、数量、盈亏等字段表格化展示，并支持 CSV 导出。
- **Webhook 可观测**：每个 run 的 Webhook 启用状态、推送内容（payload）、推送结果均可在运行管理/订单记录中查看。
- **信号测试发送**：可编辑的信号消息模板 + 模拟发送按钮，便于上线前验证。

### 2.3 拆分说明

最初的单一大分支包含多个独立主题。为便于评审，已把非自动交易主题拆分为独立 PR（见第 3 节），PR #41 现只聚焦策略自动交易。拆分前的完整分支在本地保留为 `backup/pr41-all-topics`（`2491f54`）。

---

## 3. PR #41 拆分出的独立主题 PR

| PR | 主题 | 分支 | 主要内容 |
| --- | --- | --- | --- |
| [#45](https://github.com/margbug01/OpenBar/pull/45) | 合约规格表 | `codex/split-market-specs` | 加密货币与 RWA 品种的下单规格（`spec_crypto.go` / `spec_rwa.go`），含 Bitget `QQQUSDT`：step 0.01、min 0.01、最低名义 5 USDT |
| [#46](https://github.com/margbug01/OpenBar/pull/46) | Bitget 行情 | `codex/split-bitget-feed` | Bitget 行情源（`market/bitget.go`）与交易栏 UI 细化 |
| [#47](https://github.com/margbug01/OpenBar/pull/47) | 行情磁盘缓存 | `codex/split-market-cache` | 品种元数据与 tick size 的本地磁盘缓存（`market_cache.go`），含回调初始化修复 |
| [#48](https://github.com/margbug01/OpenBar/pull/48) | Excel 导出 | `codex/split-excel-export` | 回测报告、真实/模拟交易记录导出为 Excel（`xlsx.go` / `strategy_export.go` / `trading_export.go`），含 i18n 翻译补齐 |

> 说明：#41 / #46 / #47 的 CI 全部通过；#45 / #48 的非 macOS 检查通过，macOS job 曾被 GitHub runner 取消（属 runner 问题，非代码失败），已通过空提交重触发。

---

## 4. PR #49：完整 0.16.6 功能集集成

**PR**：https://github.com/margbug01/OpenBar/pull/49
**分支**：`codex/pr-union-check`

在 `upstream/main` v0.14.2 基础上依次合并 #41 / #45 / #46 / #47 / #48，形成完整功能集。合并过程中解决了各分支 `work/lang/en.go` 的翻译重复/冲突，去重后编译、测试、race 全部通过。PR 描述中注明：合并后可将拆分 PR 关闭，因为 #49 已覆盖其全部内容。

---

## 5. 0.16.6 功能对比与缺失修复

用户反馈：本地 0.16.7 相比 0.16.6 出现两处异常。排查结论如下。

### 5.1 交易栏状态文字 hover 提示丢失

- **现象**：0.16.6 中状态文字保持单行截断，鼠标悬停上方显示完整内容；0.16.7 变成普通文本，无 tooltip。
- **根因**：0.16.7 由裁剪后的 `codex/auto-trading-runs` 构建，`realHintText` 实现缺失。
- **修复**：恢复 hover 提示实现。

### 5.2 Bitget `QQQUSDT` 报「此品种的下单规格未知」

- **根因**：`work/trading/spec_rwa.go` 在 0.16.7 构建源码中缺失，导致 `OrderSpec(Bitget, "QQQUSDT")` 失败并返回 `ErrNoSpec`。
- **修复**：恢复完整 RWA 规格表；补跑 `TestRWAOrderSpecs` 专项测试，覆盖 Bitget `QQQUSDT`。

### 5.3 全量对比结论

对 0.16.6（`f77605a`）、本地完整集成分支、PR 合并树做文件清单、函数符号、`lang.T/F` 文案键三层对比：

- 0.16.6 的源码文件在集成分支与 PR 合并树中**全部存在**；
- 用户可见文案键 **0 缺失**；
- 函数符号差异仅为被安全修复刻意替换的旧测试、已删除的死代码 `newAutoRun`、以及上游 v0.14.2 重构掉的旧 UI（均有等价新实现）。

**结论：无 0.16.6 功能缺失。** 相关功能已合并进本地完整分支 `codex/local-full-app` 与 PR #49。

---

## 6. P1 真钱安全问题的核实与修复

用户提出两条 P1（可能影响真实交易方向、数量、退出或重复执行）。核实结论：**两条均成立**，且本地 0.16.8 与 PR #49 的对应代码完全一致。

### 6.1 问题一：账户绑定与账户缓存没有完全隔离

- **核实**：原代码只冻结「发到哪个账户」（`Cfg.Account` / `autoIdentityFor`），没有冻结「用哪个账户的数据算数量/找持仓」。`reviewAutoEntry` 借用共享 `a.realTrade` 并调用 `realOrderAmount`，读取共享 `Balances/Positions/AccountLeverages/PositionMode`；`autoExit` 从共享持仓匹配。切换工具栏账户后，run 仍用原身份下单，却用新账户数据决策。
- **修复**：
  - 在策略自动交易页新增独立 **API 账户** 选择器，可任意选择已保存账户，或「跟随交易工具栏（启动时冻结）」；单独持久化，有运行中策略时禁止改选。
  - 新增 `autoAccountState`，按 profile ID 独立缓存余额、持仓、杠杆、持仓模式、保护单。自动开仓数量、杠杆、positionSide、MarginMode、平仓持仓匹配全部改读该缓存；工具栏切换账户只改工具栏自身。
  - `confirmRealTrade` 自动单分支改为校验 `autoAccountReady` + `autoAccountStillValid`（原代码仅校验冻结账户仍有效）。
- **回归测试**：`TestAutoAccountIgnoresToolbarSwitch`、`TestAutoExitUsesAutoAccountPositions`、`TestAutoAccountIDPersists`。

### 6.2 问题二：订单上限阻断后续平仓

- **核实**：`pollOneAuto` 在任何信号处理前检查 `at.Orders >= at.Cfg.MaxOrders`，达到即停 run 并清空队列；`Orders++` 对开仓和平仓都计数。上限为 1 时，首笔开仓后策略退出信号没有机会处理。
- **修复**：`MaxOrders` 改为只限制**新增开仓**。新增 `autoTradeRuntime.Entries` 独立计数，达到上限时只丢弃 entry 信号、保留 exit，run 保持 armed；exit 仍计入 `Orders` 展示但不占开仓额度。交易所侧 SL/TP 保护 guardian 本就独立于 run，不受影响。
- **回归测试**：`TestAutoEntryCapKeepsExits`。

### 6.3 修复提交

- 本地完整分支 `codex/local-full-app`：`3ab7bda`（修复）+ `3309800`（版本号）
- PR #49 分支 `codex/pr-union-check`：`d42f33a`（修复）+ `b1f7361`（测试）

---

## 7. 手动下单在账户切换后的回归验证

用户关注：账户隔离后，交易工具栏的手动下单是否仍正常。

**结论：正常，未受影响。**

- 手动下单仍走工具栏自身的 `a.realTrade`：`syncRealIdentity` / `bindRealIdentity` 在切换账户时清空并重载工具栏缓存；`reviewRealEntry` 使用 `a.realOrderAmount` / `realLeverage` / `realEntryPositionSide`（均读 `a.realTrade`）。
- `confirmRealTrade` 非自动单分支仍要求 `realCanWrite()` 且 `action.Identity == s.identity`（当前工具栏身份）；新增的 `autoAccounts` 缓存只在自动单分支读取。
- 唯一共享点是下单串行锁 `Writing` / `Pending`（自动单与手动单共用，同一时刻只允许一笔提交）——属原有设计，未改变。

**新增回归测试**：`TestToolbarAccountSwitchKeepsManualOrdersWorking`——切换默认账户后，手动单重新绑定新账户、按新账户余额估算、Pending 使用新账户身份，同时策略账户缓存保持不变。测试通过。

---

## 8. P2：图表可见范围影响后台策略的修复

用户反馈两条 P2（运行完整性与观测问题），核实均成立并已修复。

### 8.1 问题一：切换标签后后台 run 找不到绑定图表

- **核实**：`runBarTimes` / `runSignals` / `autoPrice` / `autoRunEntry` / `autoCandidates` 原先只遍历当前标签的 `a.cells`。`a.cells` 在切换标签时会被换成目标标签的图表集合，原标签的图表仍在 `a.tabs[i].cells` 且行情订阅仍更新，但后台查找看不到它，于是 `runBarTimes` 返回 `ok=false`，`pollOneAuto` 报「绑定图表周期不可用，已暂停下单」。
- **修复**：仓库已有 `allCells()` 辅助函数可遍历所有标签的图表。新增 `autoRunCell(run)`：跨所有标签按「品种 + 周期 + 指标 ID」定位 run 的绑定图表；上述 5 处遍历全部改为 `allCells()` / `autoRunCell(run)`。`pollOneAuto` 移除重复的活动图表前置门槛，统一由 `runBarTimes` 决定 bar 时间（唯一数据源）。

### 8.2 问题二：同品种多图表取错图表导致空信号

- **核实**：`runSignals` 按品种 + 周期匹配到第一个图表即 `break`，随后在该图表的指标里找 run 的 `IndID`。若同品种同周期存在多个图表、目标指标只在第二个图表上，第一个图表没有该脚本，`script == nil`，函数返回空信号。
- **修复**：`autoRunCell(run)` 在品种 + 周期都匹配的多个图表中，继续按 `run.IndID` 匹配指标 ID，选中真正承载该 run 策略的那个图表。`runSignals` 改为从 `autoRunCell` 返回的图表取 bars 与 script，不再"第一个匹配就停"。

### 8.3 回归测试

- `TestAutoRunSurvivesTabSwitch`：切到新标签并把当前 `a.cells` 清空后，`runBarTimes` 仍能拿到该 run 的收盘 bar，`autoRunCell` / `autoRunEntry` 仍能定位到隐藏标签上的绑定图表与策略。
- `TestAutoRunPicksChartByIndicator`：构造两个同品种同周期图表（第一个用不同指标 ID、第二个才是目标指标），验证 `autoRunCell` 选中第二个，`runSignals` 产出非空信号，`autoRunEntry` 指向正确策略。

---

## 9. 版本演进与分支对照

| 版本 / 提交 | 分支 | 说明 |
| --- | --- | --- |
| v0.14.2 `b5d24ff` | `upstream/main` | 基线 |
| 0.16.6 `f77605a` | `backup/pr41-all-topics` | 拆分前完整功能集（用户此前使用的版本） |
| 0.16.7 `bdeadb1` | `codex/auto-trading-runs` / `codex/multi-exchange-trading` | PR #41 分支；构建版曾缺失 hover 提示与 RWA 规格 |
| 0.16.8 `21f3ec6` | `codex/local-full-app` | 恢复完整功能集 |
| 0.16.9 `3ab7bda` | `codex/local-full-app` | P1 账户隔离 + 开仓上限修复 |
| 0.16.10 `3309800` | `codex/local-full-app` | 手动下单回归测试 |
| 0.16.11 `3a28ef7` | `codex/local-full-app` | P2 跨标签图表查找修复 |
| — `1157937` | `codex/pr-union-check`（PR #49） | 同一 P2 修复同步到集成分支 |
| 0.16.12 `69f7ed0` | `codex/local-full-app` | 二次复审：应用到实盘停运行、运行管理启动冻结、账户查询竞态、停止全部实例、Webhook 双出口提示 |
| 0.16.13 `b4a0458` | `codex/local-full-app` | 运行管理笔数不再把被拒订单算作已成交 |

**本地 App**：已升级安装 0.16.13，旧版备份于 `outputs/OpenBar-0.16.12-backup-20261209-091954.app`，签名验签通过；运行中的旧进程不重启，下次启动生效。PR #49 集成分支已同步 0.16.12 / 0.16.13 的代码、翻译与版本号，自动交易核心文件与本地完整分支逐字节一致。

**PR 分支对应关系**：

- PR #41 → `codex/multi-exchange-trading`（本文件所在分支）
- PR #45 → `codex/split-market-specs`
- PR #46 → `codex/split-bitget-feed`
- PR #47 → `codex/split-market-cache`
- PR #48 → `codex/split-excel-export`
- PR #49 → `codex/pr-union-check`（集成分支，包含全部修复）

---

## 10. 再次全面复审与 0.16.12 / 0.16.13

在 0.16.11 基础上再次对「信号 → 下单 → 记录」全链路做独立复审，确认此前的账户隔离、开仓上限、跨标签运行、重启不自动下单均已闭环；本次又发现并修复 5 个真钱风险与 1 个记录显示错误。

### 10.1 修复内容

| # | 问题 | 修复 |
| --- | --- | --- |
| 1 | 回测报告「应用到实盘」直接改全局 `IndID`，运行中实例的信号源被悄悄换成新策略，但名字/品种/仓位仍是旧的 | 改为走 `chooseStrategy(..., true)`：运行中先停止并提示「策略已切换，请重新启动」；`runResultSignals` 按 run 启动时冻结的指标 ID 兜底重算 |
| 2 | 运行管理 `armRun` 不应用设置页的开仓上限、不重置开仓计数、不校验独立 API 账户、不强制刷新账户状态 | 与设置页启动路径统一；`Entries` 重置，首单前强制刷新该账户缓存 |
| 3 | 下单后只清 `Updated`，早于订单发出的余额/持仓查询晚到会覆盖交易后状态，下一笔按旧数据算数量或判断平仓 | 下单递增账户快照代际 `gen` 并取消在途查询；停止 run 只清理无人再用的账户缓存，不影响共用账户的兄弟 run |
| 4 | 设置页「停止自动交易」只停主实例，后台附加策略继续下单，界面却显示已停止 | `disarmAutoTrade` 停止全部运行实例，通知改为「策略自动交易已全部停止」 |
| 5 | 信号 Webhook 与直接下单是两个独立出口，接收端若会自动下单会产生两笔订单 | 界面新增明确风险提示，不做强制互斥以免破坏既有推送工作流 |
| 6 | 运行管理「N 笔」与最后活动文字把被拒/未提交订单也算作已成交 | `autoRunActivity` 按 `Status` 过滤，失败单仍完整保留在「自动交易记录」页供核对 |

### 10.2 回归测试

新增 5 项：`TestStaleAutoAccountSnapshotDiscardedAfterOrder`、`TestArmRunAppliesCapAndResetsEntries`、`TestApplyToLiveStopsArmedRun`、`TestDisarmStopsAllRuns`、`TestAutoRunActivityIgnoresRejectedOrders`。

### 10.3 残余边界

- 离线测试不能替代真实撮合；建议先在专用模拟账户核对订单、成交与止盈止损。
- 平仓后旧保护单是否由交易所自动撤销尚未在线验证。
- 订单/Webhook 记录落盘失败目前只被忽略，不影响下单，但会缺少审计记录。

---

## 11. 验证结果汇总

以下验证在**本地完整分支**与 **PR #49 分支**上均执行：

| 检查项 | 结果 |
| --- | --- |
| `go test ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race -count=1 .` | 通过（`ok candle`） |
| Bitget `QQQUSDT` 规格专项 `TestRWAOrderSpecs` | 通过 |
| 账户隔离 / 开仓上限 / 手动下单回归测试 | 通过 |
| P2 跨标签 / 多图表选择回归测试（`TestAutoRunSurvivesTabSwitch`、`TestAutoRunPicksChartByIndicator`） | 通过 |
| 二次复审 5 项回归测试（含拒单不计入笔数） | 通过 |
| PR #41 文档提交 CI | 6 项全通过 |
| PR #49 GitHub CI | 6 项全通过（Cross-compile、PR Preview darwin/windows、Test macos/ubuntu/windows），0 失败 / 0 取消 |

说明：本次 P1 / P2 修复与验证均通过源码路径修改与自动化测试完成，**未通过真实下单制造故障**。

---

## 12. 合并建议

- **PR #49 为当前最完整的集成分支**，包含 #41 / #45 / #46 / #47 / #48 的全部功能以及后续 P1 安全修复、P2 可见范围修复与回归测试。建议以 #49 为合并入口；合并后关闭被其覆盖的 #41 / #45 / #46 / #47 / #48。
- 若团队希望逐主题评审与合并，可按 #45 → #46 → #47 → #48 → #41 的顺序逐个合并；但需注意各分支合并时 `work/lang/en.go` 可能出现翻译重复/冲突，需按 #49 中的去重结果处理。
- 涉及真钱安全的改动（账户隔离、开仓上限、重启不复武装、失败不计数）**建议优先合入**，避免旧行为下的账户数据混用与平仓阻断风险。

---

## 13. 0.16.14–0.16.19：下单口径、余额链路、运行编辑与警报设置

本轮同步把本地完整分支 `codex/local-full-app` 的 0.16.14–0.16.19 全部改动带入 PR #41 说明分支与 PR #49 集成分支。按主题归纳如下。

| 版本 | 提交 | 主题 | 关键改动 |
| --- | --- | --- | --- |
| 0.16.14 | `4a8e518` | 杠杆与 Webhook 数量 | 下单杠杆优先取持仓杠杆、同模式账户设置，读不到按 1x 保守估算；`live_amount` / `live_position_size` 改用真实账户可开仓数量，不再把脚本回测数量发给跟单机器人。 |
| 0.16.15 | `539de62` | 可开仓保证金 | Bitget 解析 `crossedMaxAvailable` / `isolatedMaxAvailable`；按品种保证金模式选值，持仓自身模式优先，缺失回退钱包余额；订单记录与 CSV 增加 `size_basis`。 |
| 0.16.16 | — | 余额页面展示 | 交易页余额与真实交易工具栏同时显示可用余额和合约可开仓保证金，便于与下单数量核对。 |
| 0.16.17 | `835f872` | 余额失败可见 + Webhook 安全 | 运行管理显示具体等待原因；余额失败/过期时 `live_*` 输出 0，不再退回脚本数量。 |
| 0.16.18 | `e2d5553` | 运行编辑 / 删除 | 每条运行记录可内联编辑 API 账户、仓位、止损止盈、做空与开仓上限，重启后生效；已停止记录可删除。Webhook 未推送原因写入订单记录和 CSV，设置取消时回滚消息模板。 |
| 0.16.19 | `c38abb1` | 运行级通知与警报 | 编辑器新增并保存桌面通知、成交通知 Webhook、信号警报开关/地址/消息模板；显式保存后按 run 冻结，未编辑过的旧运行继续跟随全局设置。 |

### 13.1 与真钱安全直接相关的细节

- 两条数量通道统一按**当前最新可开仓保证金**计算：自动交易按 run 冻结账户，手动工具栏按当前账户；任一余额/持仓/订单查询失败都不推进数据时间，5 秒内余额才允许百分比下单。
- 账户缓存按 API 账户隔离，`gen` 代际丢弃下单后迟到的旧查询；下单前统一失效两侧缓存。
- 杠杆读不到按 1x，不再静默按 10x；步长/最小名义金额校验后才提交。
- 运行中策略暂停该策略的信号 Webhook，避免 API 下单与跟单机器人双通道重复成交；停止后恢复，并记录具体暂停原因。
- 运行级通知与警报只在用户显式保存后才脱离全局设置，避免升级后旧 run 的推送行为突变。

### 13.2 本轮验证

以下验证在本地完整分支、PR #49 与 PR #41 三个工作树分别执行：

| 检查项 | 结果 |
| --- | --- |
| `go test ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race -count=1 .` | 通过（`ok candle`） |
| 余额刷新失败、杠杆 sizing、Webhook 数量、运行编辑/删除、运行级通知警报专项测试 | 通过 |
| PR #49 代码同步 | 含 0.16.14–0.16.19，`go test` / `go vet` 通过 |
| PR #41 代码与本文档同步 | 含 0.16.14–0.16.19，`go test` / `go vet` 通过 |

本地 App 已构建安装到 **0.16.19**，旧版备份于 `outputs/OpenBar-0.16.18-backup-20261209-124008.app`，`codesign --verify --deep --strict` 验签通过；运行中的旧进程不重启，下次启动生效。
